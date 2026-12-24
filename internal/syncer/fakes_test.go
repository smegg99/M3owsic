// internal/syncer/fakes_test.go

package syncer

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"hash/fnv"
	"math/rand/v2"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/smegg99/m3owsic/internal/audio"
	"github.com/smegg99/m3owsic/internal/config"
	"github.com/smegg99/m3owsic/internal/library"
	"github.com/smegg99/m3owsic/internal/store"
	"github.com/smegg99/m3owsic/internal/youtube"
)

// upload is one video of the fake YouTube. Uploads with the same sound are the same recording.
// A sound such as "flowers~15" is flowers with 15 percent of its bits changed.
type upload struct {
	title, channel, album, sound string
	seconds                      int
	bitrate                      int
	live                         bool
	err                          error
}

type fakeTube struct {
	playlists map[string][]string // video IDs; "-id" means shown as deleted
	partial   map[string]bool
	listErr   map[string]error
	videos    map[string]upload
	probes    map[string]youtube.Availability // missing means Available
	covers    map[string]string               // the image of each playlist
	downloads []string
	probed    []string

	mu       sync.Mutex
	now, max int                 // downloads at the same time
	waits    map[string]chan int // a download that ends when the channel is closed
}

func (f *fakeTube) List(_ context.Context, id string) (youtube.Listing, error) {
	if err := f.listErr[id]; err != nil {
		return youtube.Listing{}, err
	}
	list := youtube.Listing{ID: id, Title: id, Partial: f.partial[id]}
	if f.covers[id] != "" {
		list.Cover = "cover of " + id
	}
	for _, video := range f.playlists[id] {
		video, gone := strings.CutPrefix(video, "-")
		list.Items = append(list.Items, youtube.Item{VideoID: video, Title: f.videos[video].title, Channel: f.videos[video].channel, Gone: gone})
	}
	return list, nil
}

func (f *fakeTube) Cover(_ context.Context, address string) ([]byte, error) {
	return []byte(f.covers[strings.TrimPrefix(address, "cover of ")]), nil
}

func (f *fakeTube) Video(_ context.Context, id string) (youtube.Video, error) {
	u, ok := f.videos[id]
	if !ok {
		return youtube.Video{}, youtube.ErrVideo
	}
	if u.err != nil {
		return youtube.Video{}, u.err
	}
	v := youtube.Video{
		ID: id, Title: u.title, Channel: u.channel, Duration: time.Duration(max(u.seconds, 200)) * time.Second, Live: u.live,
		Formats: []youtube.Format{{ID: "251", Codec: "opus", Bitrate: max(u.bitrate, 140)}},
	}
	if u.album != "" {
		v.Album, v.Track, v.Artists = u.album, u.title, []string{u.channel}
	}
	return v, nil
}

func (f *fakeTube) Download(ctx context.Context, v youtube.Video, _ youtube.Format, dir string) (string, string, error) {
	f.mu.Lock()
	f.downloads = append(f.downloads, v.ID)
	f.now++
	f.max = max(f.max, f.now)
	f.mu.Unlock()
	defer func() {
		f.mu.Lock()
		f.now--
		f.mu.Unlock()
	}()
	if wait := f.waits[v.ID]; wait != nil {
		select {
		case <-wait:
		case <-ctx.Done():
			return "", "", ctx.Err()
		}
	}
	path := filepath.Join(dir, v.ID+".webm")
	return path, "", writeFake(path, fakeFile{Sound: f.videos[v.ID].sound})
}

func (f *fakeTube) Probe(_ context.Context, id string) youtube.Availability {
	f.probed = append(f.probed, id)
	if a, ok := f.probes[id]; ok {
		return a
	}
	return youtube.Available
}

// fakeFile is what the fake tools store instead of audio.
type fakeFile struct {
	Sound string
	Tags  audio.Tags
}

func writeFake(path string, file fakeFile) error {
	body, err := json.Marshal(file)
	if err != nil {
		return err
	}
	return os.WriteFile(path, body, 0o644)
}

func readFake(path string) (file fakeFile, err error) {
	body, err := os.ReadFile(path)
	if err != nil {
		return file, err
	}
	err = json.Unmarshal(body, &file)
	return file, err
}

type fakeAudio struct{}

func (fakeAudio) Remux(_ context.Context, in, out string) error {
	file, err := readFake(in)
	if err != nil {
		return err
	}
	return writeFake(out, file)
}

func (fakeAudio) SquareCover(_ context.Context, in, out string) error {
	body, err := os.ReadFile(in)
	if err != nil {
		return err
	}
	if string(body) == "broken" {
		return errors.New("not an image")
	}
	return os.WriteFile(out, append([]byte("square "), body...), 0o600)
}

func (fakeAudio) Fingerprint(_ context.Context, path string) ([]uint32, error) {
	file, err := readFake(path)
	if err != nil {
		return nil, err
	}
	name, noise, _ := strings.Cut(file.Sound, "~")
	print := make([]uint32, 500)
	random := seeded(name)
	for i := range print {
		print[i] = random.Uint32()
	}
	if noise != "" {
		var percent int
		if _, err := fmt.Sscan(noise, &percent); err != nil {
			return nil, err
		}
		random = seeded(file.Sound)
		for i := range print {
			for bit := range 32 {
				if random.IntN(100) < percent {
					print[i] ^= 1 << bit
				}
			}
		}
	}
	return print, nil
}

// Tempo reads the tempo from a sound such as "a@128".
func (fakeAudio) Tempo(_ context.Context, path string, _ time.Duration) (int, error) {
	file, err := readFake(path)
	if err != nil {
		return 0, err
	}
	_, tempo, _ := strings.Cut(file.Sound, "@")
	bpm, _ := strconv.Atoi(tempo)
	return bpm, nil
}

// Loudness reads it from a sound such as "a!-8". Everything else is at -20 with much room.
func (fakeAudio) Loudness(_ context.Context, path string) (loudness, peak float64, err error) {
	file, err := readFake(path)
	if err != nil {
		return 0, 0, err
	}
	if _, loud, ok := strings.Cut(file.Sound, "!"); ok {
		loudness, err = strconv.ParseFloat(loud, 64)
		return loudness, 0, err
	}
	return -20, -19, nil
}

func (fakeAudio) SetGain(path string, gain float64) error {
	file, err := readFake(path)
	if err != nil {
		return err
	}
	file.Tags.Gain = gain
	return writeFake(path, file)
}

func seeded(text string) *rand.Rand {
	hash := fnv.New64()
	_, _ = hash.Write([]byte(text))
	return rand.New(rand.NewPCG(hash.Sum64(), 1))
}

func (fakeAudio) WriteTags(path string, t audio.Tags, _ []byte) error {
	file, err := readFake(path)
	if err != nil {
		return err
	}
	file.Tags = t
	return writeFake(path, file)
}

func (fakeAudio) ReadTags(path string) (audio.Tags, error) {
	file, err := readFake(path)
	return file.Tags, err
}

// world is one user with a config, a library and a YouTube account.
type world struct {
	t     *testing.T
	tube  *fakeTube
	deps  Deps
	clock time.Time
	free  uint64
}

func newWorld(t *testing.T) *world {
	t.Helper()
	dir := t.TempDir()
	db, err := store.Open(t.Context(), filepath.Join(dir, "m3owsic.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	w := &world{
		t: t, clock: time.Date(2026, 12, 24, 12, 0, 0, 0, time.UTC), free: 100 << 30,
		tube: &fakeTube{
			playlists: map[string][]string{}, partial: map[string]bool{}, listErr: map[string]error{},
			videos: map[string]upload{}, probes: map[string]youtube.Availability{}, covers: map[string]string{},
		},
	}
	w.deps = Deps{
		Store: db, YouTube: w.tube, Audio: fakeAudio{},
		Files:     library.Files{Root: filepath.Join(dir, "music"), Trash: filepath.Join(dir, "trash")},
		Work:      filepath.Join(dir, "work"),
		Covers:    filepath.Join(dir, "covers"),
		Config:    config.Config{TrashDays: 30},
		Now:       func() time.Time { return w.clock },
		Playlists: func() ([]config.Playlist, error) { return w.deps.Config.Playlists, nil },
		Sleep:     func(context.Context, time.Duration) error { return nil },
		Free:      func(string) (uint64, error) { return w.free, nil },
	}
	w.deps.Config.Duplicates.Match, w.deps.Config.Duplicates.Uncertain = 0.95, 0.80
	w.deps.Config.Download.MinFreeGB = 5
	return w
}

// playlist tracks a playlist and sets its videos.
func (w *world) playlist(id string, videos ...string) {
	w.tube.playlists[id] = videos
	for _, p := range w.deps.Config.Playlists {
		if p.Name == id {
			return
		}
	}
	w.deps.Config.Playlists = append(w.deps.Config.Playlists, config.Playlist{
		Name: id, URL: "https://music.youtube.com/playlist?list=" + id,
	})
}

func (w *world) sync(o Options) Result {
	w.t.Helper()
	result, err := New(w.deps).Sync(w.t.Context(), o)
	if err != nil {
		w.t.Fatal(err)
	}
	return result
}

// lines returns the songs of a playlist file, or nil when there is no file.
func (w *world) lines(name string) []string {
	w.t.Helper()
	body, err := os.ReadFile(w.deps.Files.Abs(name + ".m3u8"))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		w.t.Fatal(err)
	}
	var songs []string
	for line := range strings.Lines(string(body)) {
		if !strings.HasPrefix(line, "#") {
			songs = append(songs, strings.TrimSuffix(strings.TrimPrefix(strings.TrimSpace(line), "../Library/"), ".opus"))
		}
	}
	return songs
}

// songs returns every file below Library, without extensions.
func (w *world) songs() []string {
	w.t.Helper()
	var out []string
	root := w.deps.Files.Abs("Library")
	err := filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		rel, err := filepath.Rel(root, path)
		out = append(out, strings.TrimSuffix(rel, ".opus"))
		return err
	})
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		w.t.Fatal(err)
	}
	return out
}

func (w *world) file(song string) fakeFile {
	w.t.Helper()
	file, err := readFake(w.deps.Files.Abs("Library/" + song + ".opus"))
	if err != nil {
		w.t.Fatal(err)
	}
	return file
}

// track returns the track that a video belongs to.
func (w *world) track(video string) library.Track {
	w.t.Helper()
	var track library.Track
	w.tx(func(tx *store.Tx) error {
		source, err := tx.Source(video)
		if err != nil {
			return err
		}
		track, err = tx.Track(source.Track)
		return err
	})
	return track
}

func (w *world) tx(fn func(*store.Tx) error) {
	w.t.Helper()
	if err := w.deps.Store.InTx(w.t.Context(), fn); err != nil {
		w.t.Fatal(err)
	}
}

func problems(r Result) string {
	var kinds []string
	for _, p := range r.Problems {
		kinds = append(kinds, p.Kind)
	}
	return strings.Join(kinds, ",")
}

// relative returns the path of a file below root, or an error for a file outside it.
func relative(root, path string) (string, error) {
	rel, err := filepath.Rel(root, path)
	if err == nil && strings.HasPrefix(rel, "..") {
		err = os.ErrNotExist
	}
	return rel, err
}
