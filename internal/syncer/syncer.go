// internal/syncer/syncer.go

// Package syncer keeps the library equal to the tracked playlists.
package syncer

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
	"slices"
	"strconv"
	"time"

	"github.com/smegg99/m3owsic/internal/audio"
	"github.com/smegg99/m3owsic/internal/config"
	"github.com/smegg99/m3owsic/internal/library"
	"github.com/smegg99/m3owsic/internal/mix"
	"github.com/smegg99/m3owsic/internal/store"
	"github.com/smegg99/m3owsic/internal/youtube"
)

// YouTube is the part of youtube.Client that a sync uses.
type YouTube interface {
	List(ctx context.Context, playlistID string) (youtube.Listing, error)
	Cover(ctx context.Context, address string) ([]byte, error)
	Video(ctx context.Context, id string) (youtube.Video, error)
	Download(ctx context.Context, v youtube.Video, f youtube.Format, dir string) (audio, thumb string, err error)
	Probe(ctx context.Context, id string) youtube.Availability
}

// Audio is the part of audio.Tools that a sync uses.
type Audio interface {
	Remux(ctx context.Context, in, out string) error
	SquareCover(ctx context.Context, in, out string) error
	Fingerprint(ctx context.Context, path string) ([]uint32, error)
	Tempo(ctx context.Context, path string, length time.Duration) (int, error)
	Loudness(ctx context.Context, path string) (loudness, peak float64, err error)
	SetGain(path string, gain float64) error
	WriteTags(path string, t audio.Tags, cover []byte) error
	ReadTags(path string) (audio.Tags, error)
}

// Classifier improves the names and genres of new songs, and says what long recordings are. It gets every active song and
// returns the ones it changed. heard gets how many are done, first 0, from one goroutine at a time.
type Classifier interface {
	Names(ctx context.Context, tracks []library.Track, heard func(done, total int)) ([]library.Track, error)
	Kinds(ctx context.Context, tracks []library.Track, heard func(done, total int)) ([]library.Track, error)
	Genres(ctx context.Context, tracks []library.Track, heard func(done, total int)) ([]library.Track, error)
}

// classifying is one method of a Classifier.
type classifying = func(ctx context.Context, tracks []library.Track, heard func(done, total int)) ([]library.Track, error)

// Work is what a Progress counts.
type Work int

// The kinds of long work.
const (
	Downloading Work = iota
	Saving           // tags of songs
	Measuring        // the tempo of songs
	Asking           // Claude about songs
	Listening        // to how loud songs are
	Leveling         // setting the volume of songs
)

// Progress hears about long work, from one goroutine at a time.
type Progress interface {
	Start(kind Work, total int)
	Resize(total int) // there is more or less to do than Start said
	Advance()
	Done()
}

// Deps is everything a Syncer works with. Classifier, Progress and Idle can be nil.
type Deps struct {
	Store      *store.Store
	Files      library.Files
	YouTube    YouTube
	Audio      Audio
	Classifier Classifier
	Progress   Progress
	Config     config.Config
	Work       string // folder for unfinished downloads
	Covers     string // folder for the covers of playlists
	Now        func() time.Time
	// Playlists returns the playlists that the config has at this moment.
	Playlists func() ([]config.Playlist, error)
	// Idle runs wait and lets others change the library until it ends.
	Idle  func(ctx context.Context, wait func()) error
	Sleep func(ctx context.Context, d time.Duration) error
	Free  func(path string) (bytes uint64, err error)
}

// Syncer runs syncs. Only one may run at a time, which the caller ensures with a lock.
type Syncer struct {
	Deps
	titles map[string]string // of listed videos, because a lost video no longer has one
}

// New returns a Syncer.
func New(d Deps) *Syncer { return &Syncer{d, map[string]string{}} }

// Options are the confirmations a user can give in advance.
type Options struct {
	AcceptRemovals bool // more than half of a playlist disappeared
	AcceptMissing  bool // many files disappeared from the disk
}

// The kinds of problems a sync reports.
const (
	ProblemRefused   = "refused"
	ProblemPremium   = "premium"
	ProblemDownloads = "downloads"
	ProblemDisk      = "disk"
	ProblemClaude    = "claude"
	ProblemRemovals  = "removals"
	ProblemMissing   = "missing"
	ProblemDropped   = "playlist_gone"
	ProblemPartial   = "partial"
	ProblemReview    = "review"
)

// Failure is one song or playlist that could not be read. The next sync tries it again.
type Failure struct {
	VideoID, Title string
	Playlist       bool // Title is a playlist, not a song
	Err            error
}

// Result is what one run did.
type Result struct {
	Added, Duplicates, Trashed, Deleted, Restored, Unwanted, Upgraded []library.Track
	Failed                                                            []Failure
	Problems                                                          []store.Problem
}

// problem reports a kind once and joins the details.
func (r *Result) problem(kind, detail string) {
	for i := range r.Problems {
		if r.Problems[i].Kind == kind {
			r.Problems[i].Detail += ", " + detail
			return
		}
	}
	r.Problems = append(r.Problems, store.Problem{Kind: kind, Detail: detail})
}

func (r *Result) has(kind string) bool {
	return slices.ContainsFunc(r.Problems, func(p store.Problem) bool { return p.Kind == kind })
}

// Sync downloads what is new, handles what is gone and updates the playlist files.
func (s *Syncer) Sync(ctx context.Context, o Options) (Result, error) {
	var r Result
	// Only one run works at a time, so whatever is here belongs to an interrupted one.
	if err := os.RemoveAll(s.Work); err != nil {
		return r, fmt.Errorf("clean work folder: %w", err)
	}
	present, err := s.checkDisk(ctx, o, &r)
	if err != nil {
		return r, err
	}
	if !present {
		return r, s.saveProblems(ctx, r.Problems)
	}
	for _, step := range []func() error{
		func() error { return s.expireTrash(ctx) },
		func() error { return s.readPlaylists(ctx, o, &r) },
		func() error { return s.settle(ctx) },
		func() error { return s.downloadNew(ctx, &r) },
		func() error { return s.reviveAdded(ctx, &r) },
		func() error { return s.measure(ctx, &r) },
		func() error {
			_, failed, err := s.level(ctx)
			r.Failed = append(r.Failed, failed...)
			return err
		},
		func() error { return s.classify(ctx, &r) },
		func() error { return s.Rebuild(ctx) },
		func() error { return s.saveProblems(ctx, r.Problems) },
	} {
		if err := step(); err != nil {
			return r, err
		}
	}
	return r, s.Store.InTx(ctx, func(tx *store.Tx) error { return tx.SetLastSync(s.Now()) })
}

// reviveAdded brings back trashed songs of playlists that were added during the downloads.
func (s *Syncer) reviveAdded(ctx context.Context, r *Result) error {
	before := len(r.Restored)
	err := s.Store.InTx(ctx, func(tx *store.Tx) error { return s.reviveListed(tx, r) })
	if err != nil || len(r.Restored) == before {
		return err
	}
	return s.settle(ctx)
}

func (s *Syncer) saveProblems(ctx context.Context, problems []store.Problem) error {
	return s.Store.InTx(ctx, func(tx *store.Tx) error { return tx.ReplaceProblems(problems) })
}

// measure finds the tempo of every song that has none yet. A song that fails is tried
// again by the next sync.
func (s *Syncer) measure(ctx context.Context, r *Result) error {
	active, err := s.tracks(ctx, library.Active)
	if err != nil {
		return err
	}
	songs := slices.DeleteFunc(active, func(t library.Track) bool { return t.Tempo != 0 })
	s.together(ctx, Measuring, len(songs), func(i int) func() {
		song := songs[i]
		tempo, err := s.Audio.Tempo(ctx, s.Files.Abs(song.Path), song.Duration)
		if err == nil {
			_, err = s.change(ctx, song.ID, func(t *library.Track) { t.Tempo = cmp.Or(tempo, library.NoBeat) })
		}
		return func() {
			if err != nil && ctx.Err() == nil {
				r.Failed = append(r.Failed, Failure{Title: song.Artist + " - " + song.Title, Err: err})
			}
		}
	})
	return ctx.Err()
}

func (s *Syncer) classify(ctx context.Context, r *Result) error {
	if s.Classifier == nil {
		return nil
	}
	var active []library.Track
	load := func(tx *store.Tx) (err error) {
		active, err = tx.Tracks(library.Active)
		return err
	}
	// Genres are chosen by name, so names come first and the tracks are read again.
	for _, step := range []classifying{s.Classifier.Names, s.Classifier.Kinds, s.Classifier.Genres} {
		if err := s.Store.InTx(ctx, load); err != nil {
			return err
		}
		var changed []library.Track
		var err error
		if err := s.idle(ctx, func() { changed, err = s.asking(ctx, step, active) }); err != nil {
			return err
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if err != nil && !r.has(ProblemClaude) {
			r.problem(ProblemClaude, err.Error())
		}
		// What Claude answered before an error still counts.
		s.together(ctx, Saving, len(changed), func(i int) func() {
			err := s.reclassify(ctx, changed[i])
			return func() {
				if err != nil && ctx.Err() == nil {
					r.Failed = append(r.Failed, Failure{Title: changed[i].Artist + " - " + changed[i].Title, Err: err})
				}
			}
		})
		if ctx.Err() != nil {
			return ctx.Err()
		}
	}
	if err := s.Store.InTx(ctx, load); err != nil {
		return err
	}
	if waiting := library.NeedReview(active); len(waiting) > 0 {
		r.problem(ProblemReview, strconv.Itoa(len(waiting)))
	}
	return nil
}

// asking runs one step of the classifier and shows its progress.
func (s *Syncer) asking(ctx context.Context, step classifying, tracks []library.Track) ([]library.Track, error) {
	progress, shown := s.progress(), -1
	changed, err := step(ctx, tracks, func(done, total int) {
		if shown < 0 {
			progress.Start(Asking, total)
			shown = 0
		}
		for ; shown < done; shown++ {
			progress.Advance()
		}
	})
	if shown >= 0 {
		progress.Done()
	}
	return changed, err
}

func (s *Syncer) reclassify(ctx context.Context, c library.Track) error {
	_, err := s.change(ctx, c.ID, func(t *library.Track) {
		// What a person changed while Claude was asked stays.
		if t.Names != library.NameByPerson {
			t.Artist, t.Title, t.Names = c.Artist, c.Title, c.Names
		}
		t.Kind = cmp.Or(t.Kind, c.Kind)
		if t.GenreState == library.GenreNone {
			t.Genres, t.GenreState, t.Confidence = c.Genres, c.GenreState, c.Confidence
			t.Mood, t.Energy, t.Vocals, t.GoodFor = c.Mood, c.Energy, c.Vocals, c.GoodFor
		}
	})
	if errors.Is(err, ErrNoFile) || errors.Is(err, store.ErrNotFound) {
		return nil // removed in the meantime
	}
	return err
}

// Rebuild writes the playlist files that no longer match the library.
func (s *Syncer) Rebuild(ctx context.Context) error {
	files, err := s.Collect(ctx)
	if err != nil {
		return err
	}
	_, err = s.Files.WritePlaylists(files)
	return err
}

// Collect returns every playlist, genre and mix with its active songs.
func (s *Syncer) Collect(ctx context.Context) ([]library.PlaylistFile, error) {
	var files []library.PlaylistFile
	err := s.Store.InTx(ctx, func(tx *store.Tx) error {
		active, err := tx.Tracks(library.Active)
		if err != nil {
			return err
		}
		known, err := readCatalog(tx)
		if err != nil {
			return err
		}
		playlists, err := collectPlaylists(tx, known)
		if err != nil {
			return err
		}
		genres, err := tx.Genres()
		if err != nil {
			return err
		}
		saved, err := tx.Mixes()
		if err != nil {
			return err
		}
		if s.Config.LongRecordings == "hide" {
			active = library.OnlySongs(active)
		}
		files = slices.Concat(playlists, collectGenres(genres, active), s.collectMixes(genres, active, saved, known))
		return nil
	})
	return files, err
}

// collectMixes fills the mixes of the config and lists the saved ones.
func (s *Syncer) collectMixes(genres []library.Genre, active []library.Track, saved []store.Mix, known catalog) (files []library.PlaylistFile) {
	families := map[string]string{}
	for _, g := range genres {
		families[g.Name] = g.Family
	}
	for _, name := range slices.Sorted(maps.Keys(s.Config.Mixes)) {
		tracks := mix.Select(s.Config.Mixes[name], active, families, s.Now())
		files = append(files, library.PlaylistFile{Kind: library.Mixes, Name: name, Tracks: tracks})
	}
	for _, m := range saved {
		file := library.PlaylistFile{Kind: library.Mixes, Name: m.Name}
		listed := map[library.TrackID]bool{}
		for _, id := range m.Tracks {
			// Two songs of a mix can turn out to be the same recording.
			if t := known.original(id); t.State == library.Active && !listed[t.ID] {
				listed[t.ID] = true
				file.Tracks = append(file.Tracks, t)
			}
		}
		files = append(files, file)
	}
	return files
}

func collectPlaylists(tx *store.Tx, known catalog) ([]library.PlaylistFile, error) {
	playlists, err := tx.Playlists()
	if err != nil {
		return nil, err
	}
	var files []library.PlaylistFile
	for _, p := range playlists {
		if p.State != library.PlaylistTracked {
			continue
		}
		entries, err := tx.Entries(p.ID)
		if err != nil {
			return nil, err
		}
		file := library.PlaylistFile{Kind: library.Playlists, Name: p.Name}
		listed := map[library.TrackID]bool{}
		for _, e := range entries {
			// Two uploads of one recording share a file, which should play once.
			if t, ok := known.song(e.VideoID); ok && t.State == library.Active && !listed[t.ID] {
				listed[t.ID] = true
				file.Tracks = append(file.Tracks, t)
			}
		}
		files = append(files, file)
	}
	return files, nil
}

// catalog finds the song behind a video or a duplicate.
type catalog struct {
	tracks  map[library.TrackID]library.Track
	sources map[string]library.Source
}

func readCatalog(tx *store.Tx) (catalog, error) {
	c := catalog{map[library.TrackID]library.Track{}, map[string]library.Source{}}
	tracks, err := tx.Tracks()
	if err != nil {
		return c, err
	}
	for _, t := range tracks {
		c.tracks[t.ID] = t
	}
	sources, err := tx.Sources()
	for _, source := range sources {
		c.sources[source.VideoID] = source
	}
	return c, err
}

// song returns the track that stands for a video, in any state but Duplicate.
func (c catalog) song(videoID string) (library.Track, bool) {
	source, ok := c.sources[videoID]
	return c.original(source.Track), ok
}

func (c catalog) original(id library.TrackID) library.Track {
	t := c.tracks[id]
	if t.State == library.Duplicate {
		return c.tracks[t.DuplicateOf]
	}
	return t
}

// collectGenres lists songs under each of their genres, primary matches first,
// and under the family of each genre.
func collectGenres(genres []library.Genre, active []library.Track) []library.PlaylistFile {
	if len(genres) == 0 {
		return nil
	}
	families := map[string]string{}
	for _, g := range genres {
		families[g.Name] = g.Family
	}
	type match struct {
		track library.Track
		rank  int
	}
	lists := map[string][]match{}
	for _, t := range active {
		if len(t.Genres) == 0 {
			lists[library.Unsorted] = append(lists[library.Unsorted], match{t, 0})
		}
		listed := map[string]bool{}
		for rank, genre := range t.Genres {
			for _, name := range []string{genre, families[genre]} {
				if name != "" && !listed[name] {
					listed[name] = true
					lists[name] = append(lists[name], match{t, min(rank, 1)})
				}
			}
		}
	}
	files := make([]library.PlaylistFile, 0, len(lists))
	for name, matches := range lists {
		slices.SortStableFunc(matches, func(a, b match) int { return cmp.Compare(a.rank, b.rank) })
		file := library.PlaylistFile{Kind: library.Genres, Name: name}
		for _, m := range matches {
			file.Tracks = append(file.Tracks, m.track)
		}
		files = append(files, file)
	}
	// Map order is random, and names that differ only in case need a stable order.
	slices.SortFunc(files, func(a, b library.PlaylistFile) int { return cmp.Compare(a.Name, b.Name) })
	return files
}

func (s *Syncer) progress() Progress {
	if s.Progress == nil {
		return silent{}
	}
	return s.Progress
}

type silent struct{}

func (silent) Start(Work, int) {}
func (silent) Resize(int)      {}
func (silent) Advance()        {}
func (silent) Done()           {}

// watchURL is the link kept in the tags of every song.
func watchURL(videoID string) string {
	return fmt.Sprintf("https://www.youtube.com/watch?v=%s", videoID)
}
