// internal/syncer/download.go

package syncer

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"math/rand/v2"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/smegg99/m3owsic/internal/audio"
	"github.com/smegg99/m3owsic/internal/library"
	"github.com/smegg99/m3owsic/internal/names"
	"github.com/smegg99/m3owsic/internal/store"
	"github.com/smegg99/m3owsic/internal/youtube"
)

// maxFailures in a row mean the cause is not the songs, so more requests are pointless.
const maxFailures = 5

var errNoAudio = fmt.Errorf("%w: it is live or offers no audio that can be stored", youtube.ErrVideo)

// knownBroken is after how many failures a video itself is taken as the cause. From then
// on it waits a day longer after each failure, and at most a week.
const knownBroken = 3

func waits(a store.Attempt, now time.Time) bool {
	days := min(a.Times-knownBroken+1, 7)
	return now.Sub(a.Last) < time.Duration(days)*24*time.Hour
}

// rebuildEvery is after how many new songs the playlist files are written, so that a
// run that is killed leaves usable ones.
const rebuildEvery = 10

// downloadNew fetches every video of the tracked playlists that is not known yet.
func (s *Syncer) downloadNew(ctx context.Context, r *Result) error {
	if r.has(ProblemRefused) {
		return nil
	}
	ask := func(ctx context.Context) (b backlog, err error) {
		err = s.Store.InTx(ctx, func(tx *store.Tx) (err error) {
			b, err = readBacklog(tx, s.Now())
			return err
		})
		return b, err
	}
	return s.each(ctx, r, ask, s.load, func(l loaded) error {
		err := s.saveNew(ctx, l, r)
		if n := len(r.Added) + len(r.Duplicates); err == nil && n > 0 && n%rebuildEvery == 0 {
			_ = s.Rebuild(ctx) // the end of the sync reports what is wrong
		}
		return err
	})
}

func (s *Syncer) saveNew(ctx context.Context, l loaded, r *Result) error {
	err := l.err
	if errors.Is(err, youtube.ErrRefused) || errors.Is(err, youtube.ErrNoPremium) {
		return err
	}
	wanted, tries := false, 0
	if err := s.Store.InTx(ctx, func(tx *store.Tx) (err error) {
		wanted, tries, err = isWanted(tx, l.id)
		return err
	}); err != nil {
		return err
	}
	if !wanted {
		return nil // its playlist was removed in the meantime
	}
	if err == nil {
		err = s.keep(ctx, l.song, r)
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	return errors.Join(err, s.Store.InTx(ctx, func(tx *store.Tx) error {
		if err == nil {
			return tx.DeleteAttempts(l.id)
		}
		if tries >= knownBroken {
			err = fmt.Errorf("%w: %w", youtube.ErrVideo, err)
		}
		return tx.AddAttempt(l.id, l.title, s.Now())
	}))
}

// isWanted reports whether a tracked playlist has a video, and how often it failed.
func isWanted(tx *store.Tx, video string) (wanted bool, tries int, err error) {
	entries, err := entriesOf(tx, library.PlaylistTracked)
	if err != nil {
		return false, 0, err
	}
	failed, err := tx.Attempts()
	if i := slices.IndexFunc(failed, func(a store.Attempt) bool { return a.VideoID == video }); i >= 0 {
		tries = failed[i].Times
	}
	return slices.ContainsFunc(entries, func(e library.Entry) bool { return e.VideoID == video }), tries, err
}

func isVideo(err error) bool { return errors.Is(err, youtube.ErrVideo) }

// loaded is a video that was downloaded into a temporary folder, or why it was not.
type loaded struct {
	id, title string
	song      download
	err       error
}

func (s *Syncer) load(ctx context.Context, id string) loaded {
	video, format, err := s.look(ctx, id)
	l := loaded{id: id, title: cmp.Or(video.Title, s.titles[id]), err: err}
	if err == nil {
		l.song, l.err = s.fetch(ctx, video, format)
	}
	return l
}

// failed records why a video could not be saved. It returns true when more downloads
// are pointless.
func (r *Result) failed(l loaded, err error, failures int) (stop bool) {
	switch {
	case err == nil:
		return false
	case errors.Is(err, youtube.ErrRefused):
		r.problem(ProblemRefused, err.Error())
		return true
	case errors.Is(err, youtube.ErrNoPremium):
		r.problem(ProblemPremium, err.Error())
		return true
	}
	r.Failed = append(r.Failed, Failure{VideoID: l.id, Title: l.title, Err: err})
	if failures < maxFailures {
		return false
	}
	r.problem(ProblemDownloads, err.Error())
	return true
}

// entriesOf returns the entries of every playlist in one of these states.
func entriesOf(tx *store.Tx, states ...library.PlaylistState) ([]library.Entry, error) {
	playlists, err := tx.Playlists()
	if err != nil {
		return nil, err
	}
	var all []library.Entry
	for _, p := range playlists {
		if !slices.Contains(states, p.State) {
			continue
		}
		entries, err := tx.Entries(p.ID)
		if err != nil {
			return nil, err
		}
		all = append(all, entries...)
	}
	return all, nil
}

func (s *Syncer) enoughSpace(r *Result) (bool, error) {
	free, err := s.Free(s.Files.Root)
	if err != nil {
		return false, fmt.Errorf("read free disk space: %w", err)
	}
	if limit := uint64(s.Config.Download.MinFreeGB) << 30; free < limit {
		r.problem(ProblemDisk, fmt.Sprintf("%.1f GB", float64(free)/(1<<30)))
		return false, nil
	}
	return true, nil
}

func (s *Syncer) pause() time.Duration {
	low, high := s.Config.Download.PauseMin, s.Config.Download.PauseMax
	return time.Duration(low)*time.Second + rand.N(time.Duration(high-low)*time.Second+1)
}

// download is one song that waits in a temporary folder.
type download struct {
	dir, file string
	source    library.Source
	track     library.Track
	cover     []byte // nil when the video has none
}

// look reads the details of a video and picks its best format.
func (s *Syncer) look(ctx context.Context, id string) (youtube.Video, youtube.Format, error) {
	video, err := s.YouTube.Video(ctx, id)
	if err != nil {
		return video, youtube.Format{}, err
	}
	format, ok := youtube.Pick(video.Formats)
	if !ok || video.Live {
		return video, format, errNoAudio
	}
	return video, format, nil
}

// fetch downloads and describes one video. It changes nothing in the library.
func (s *Syncer) fetch(ctx context.Context, video youtube.Video, format youtube.Format) (d download, err error) {
	if err := os.MkdirAll(s.Work, 0o700); err != nil {
		return d, fmt.Errorf("create work folder: %w", err)
	}
	if d.dir, err = os.MkdirTemp(s.Work, "song-"); err != nil {
		return d, fmt.Errorf("create work folder: %w", err)
	}
	defer func() {
		if err != nil {
			_ = os.RemoveAll(d.dir)
		}
	}()
	raw, thumb, err := s.YouTube.Download(ctx, video, format, d.dir)
	if err != nil {
		return d, err
	}
	d.file = filepath.Join(d.dir, "clean"+audio.Extension(format.Codec))
	if err := s.Audio.Remux(ctx, raw, d.file); err != nil {
		return d, err
	}
	var print []uint32
	var tempo int
	var tempoErr error
	var listening sync.WaitGroup
	listening.Go(func() { print, err = s.Audio.Fingerprint(ctx, d.file) })
	listening.Go(func() { tempo, tempoErr = s.Audio.Tempo(ctx, d.file, video.Duration) })
	var loudness, peak float64
	if _, on := s.Config.Volume.Target(); on {
		// Without an answer the sync listens again at the end.
		listening.Go(func() { loudness, peak, _ = s.Audio.Loudness(ctx, d.file) })
	}
	d.cover = s.cover(ctx, thumb, d.dir)
	listening.Wait()
	if err != nil {
		return d, err
	}
	if tempoErr == nil { // otherwise the sync measures it at the end
		tempo = cmp.Or(tempo, library.NoBeat)
	}

	name, clear := names.Clean(video)
	now := s.Now()
	d.source = library.Source{
		VideoID: video.ID, Album: video.IsRelease(), Title: video.Title, Channel: video.Channel, Tags: video.Tags,
	}
	d.track = library.Track{
		Artist: name.Artist, Title: name.Title, Album: video.Album, Released: video.Released, Duration: video.Duration,
		Codec: format.Codec, Bitrate: format.Bitrate, Fingerprint: print,
		StateAt: now, AddedAt: now, Names: library.NameByRule, GenreState: library.GenreNone, Tempo: tempo,
		Loudness: loudness, Peak: peak,
	}
	d.track.Gain = s.gain(d.track)
	if clear {
		d.track.Names = library.NameFinal
	}
	return d, nil
}

// cover returns nothing when the image is missing or broken. A song is worth keeping without it.
func (s *Syncer) cover(ctx context.Context, thumb, dir string) []byte {
	if thumb == "" {
		return nil
	}
	square := filepath.Join(dir, "square.jpg")
	if err := s.Audio.SquareCover(ctx, thumb, square); err != nil {
		return nil
	}
	image, err := os.ReadFile(square)
	if err != nil {
		return nil
	}
	return image
}

// keep decides whether a download is a new song, a duplicate or a better copy.
func (s *Syncer) keep(ctx context.Context, d download, r *Result) error {
	same, alike, err := s.match(ctx, d)
	if err != nil {
		return err
	}
	if same == nil {
		return s.add(ctx, d, alike, r)
	}
	return s.addDuplicate(ctx, d, *same, r)
}

func (s *Syncer) add(ctx context.Context, d download, alike []library.Pair, r *Result) error {
	t := d.track
	t.State = library.Active
	err := s.Store.InTx(ctx, func(tx *store.Tx) (err error) {
		t.Path, err = s.freePath(tx, t)
		return err
	})
	if err != nil {
		return err
	}
	if err := s.Audio.WriteTags(d.file, tagsOf(t, d.source.VideoID), d.cover); err != nil {
		return err
	}
	err = s.put(ctx, d.file, &t, library.Track{}, func(tx *store.Tx) error {
		d.source.Track = t.ID
		// The ID can have belonged to a track whose file is still in the trash.
		if err := errors.Join(s.Files.EmptyTrash(t), tx.SaveSource(d.source)); err != nil {
			return err
		}
		for _, pair := range alike {
			if err := tx.SavePair(pair); err != nil {
				return err
			}
		}
		return nil
	})
	if err == nil {
		r.Added = append(r.Added, t)
	}
	return err
}

// put copies src to t.Path, saves t and runs commit with it. before is the track as it
// was, or empty for a new one. Every path is noted before its file is written or
// deleted, so the next run can finish the work of an interrupted one.
func (s *Syncer) put(ctx context.Context, src string, t *library.Track, before library.Track, commit func(*store.Tx) error) error {
	info, err := os.Stat(src)
	if err != nil {
		return fmt.Errorf("place song: %w", err)
	}
	had := before.State == library.Active
	note := store.Leftover{Path: t.Path, Size: info.Size()}
	if had && before.Path == t.Path {
		note.Track = t
	}
	if err := s.Store.InTx(ctx, func(tx *store.Tx) error { return tx.SaveLeftover(note) }); err != nil {
		return err
	}
	if had && before.Path == t.Path {
		err = s.Files.Replace(ctx, src, t.Path)
	} else {
		err = s.Files.Place(ctx, src, t.Path)
	}
	if err == nil {
		err = s.stat(t)
	}
	if err == nil {
		err = s.Store.InTx(ctx, func(tx *store.Tx) error {
			if err := errors.Join(tx.SaveTrack(t), tx.DeleteLeftover(t.Path)); err != nil {
				return err
			}
			if had && before.Path != t.Path {
				if err := tx.SaveLeftover(store.Leftover{Path: before.Path, Size: before.Size}); err != nil {
					return err
				}
			}
			return commit(tx)
		})
	}
	return errors.Join(err, s.cleanUp(context.WithoutCancel(ctx), []string{t.Path, before.Path}))
}

// cleanUp deletes the files that put noted and that no active track owns. When a file
// was replaced but its track was not saved, it saves the track. Otherwise the new file
// would look like a change of the user. Other songs can be in the middle of a put, so
// only is the paths to clean, or nil for all when nothing else runs.
func (s *Syncer) cleanUp(ctx context.Context, only []string) error {
	return s.Store.InTx(ctx, func(tx *store.Tx) error {
		left, err := tx.Leftovers()
		if err != nil {
			return err
		}
		if only != nil {
			left = slices.DeleteFunc(left, func(l store.Leftover) bool { return !slices.Contains(only, l.Path) })
		}
		if len(left) == 0 {
			return nil
		}
		active, err := tx.Tracks(library.Active)
		if err != nil {
			return err
		}
		for _, l := range left {
			size := l.Size
			if i := slices.IndexFunc(active, func(t library.Track) bool { return t.Path == l.Path }); i >= 0 {
				size = -1 // only the unfinished copy beside it goes
				if err := s.finishReplace(tx, active[i], l); err != nil {
					return err
				}
			}
			if err := errors.Join(s.Files.Discard(l.Path, size), tx.DeleteLeftover(l.Path)); err != nil {
				return err
			}
		}
		return nil
	})
}

func (s *Syncer) finishReplace(tx *store.Tx, now library.Track, l store.Leftover) error {
	info, err := os.Stat(s.Files.Abs(l.Path))
	if err != nil || l.Track == nil || unchanged(now, info) || info.Size() != l.Size {
		return nil //nolint:nilerr // refresh handles a file that is missing or cannot be read
	}
	l.Track.Size, l.Track.ModTime = info.Size(), info.ModTime()
	return tx.SaveTrack(l.Track)
}

// freePath finds a path that neither a track nor a file of the user has.
func (s *Syncer) freePath(tx *store.Tx, t library.Track) (string, error) {
	tracks, err := tx.Tracks()
	if err != nil {
		return "", err
	}
	used := map[string]bool{}
	for _, other := range tracks {
		if other.ID != t.ID {
			used[strings.ToLower(other.Path)] = true
		}
	}
	return library.TrackPath(t.Artist, t.Title, audio.Extension(t.Codec), func(path string) bool {
		if used[strings.ToLower(path)] {
			return true
		}
		_, err := os.Lstat(s.Files.Abs(path))
		own := t.State == library.Active && path == t.Path
		return err == nil && !own
	}), nil
}

// stat remembers how the file looked when M3owsic last wrote it.
func (s *Syncer) stat(t *library.Track) error {
	info, err := os.Stat(s.Files.Abs(t.Path))
	if err != nil {
		return fmt.Errorf("read song file: %w", err)
	}
	t.Size, t.ModTime = info.Size(), info.ModTime()
	return nil
}

func tagsOf(t library.Track, videoID string) audio.Tags {
	return audio.Tags{
		Artist: t.Artist, Title: t.Title, Album: t.Album, Released: t.Released, URL: watchURL(videoID),
		Mood: t.Mood, Genres: t.Genres, Energy: t.Energy, Tempo: max(0, t.Tempo),
		Gain: t.Gain,
	}
}
