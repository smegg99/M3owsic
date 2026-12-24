// internal/syncer/sweep_test.go

package syncer

import (
	"context"
	"errors"
	"os"
	"sync/atomic"
	"testing"

	"github.com/smegg99/m3owsic/internal/ask"
	"github.com/smegg99/m3owsic/internal/audio"
	"github.com/smegg99/m3owsic/internal/config"
	"github.com/smegg99/m3owsic/internal/genre"
	"github.com/smegg99/m3owsic/internal/library"
	"github.com/smegg99/m3owsic/internal/store"
)

// stopAudio cancels a run right after it wrote some tags.
type stopAudio struct {
	fakeAudio
	after  atomic.Int64
	cancel func()
}

func stopAfter(songs int64, cancel func()) *stopAudio {
	a := &stopAudio{cancel: cancel}
	a.after.Store(songs)
	return a
}

func (a *stopAudio) WriteTags(path string, tags audio.Tags, cover []byte) error {
	err := a.fakeAudio.WriteTags(path, tags, cover)
	if a.after.Add(-1) == 0 {
		a.cancel()
	}
	return err
}

type noClaude struct{}

func (noClaude) Ask(context.Context, ask.Request, any) error {
	return errors.New("no question expected")
}

var genreConfig = config.Genres{MaxSecondary: 2, ReviewBelow: 0.6}

// swept is a library of four Riddim songs that were sorted into Dubstep.
func swept(t *testing.T) *world {
	w := newWorld(t)
	w.uploads("a", "b", "c", "d")
	w.playlist("One", "a", "b", "c", "d")
	w.sync(Options{})
	w.tx(func(tx *store.Tx) error {
		tracks, err := tx.Tracks()
		for _, track := range tracks {
			err = errors.Join(err, tx.SaveDescription(library.Description{
				Track: track.ID, Styles: []string{"Riddim"}, Mood: "dark", Energy: 4, Confidence: 0.9,
			}))
		}
		return err
	})
	source := genre.Source{Store: w.deps.Store, Claude: noClaude{}}
	w.deps.Classifier = &genre.Classifier{Source: source, Config: genreConfig}
	if err := w.accept(t.Context(), "Dubstep"); err != nil {
		t.Fatal(err)
	}
	return w
}

// accept puts all Riddim songs into one genre.
func (w *world) accept(ctx context.Context, name string) error {
	w.t.Helper()
	s := genre.Sweeper{
		Source: genre.Source{Store: w.deps.Store, Claude: noClaude{}},
		Config: config.Config{Genres: genreConfig}, Library: New(w.deps),
	}
	p, err := s.Arrange(w.t.Context(), genre.Draft{Genres: []library.Genre{{Name: name, Styles: []string{"Riddim"}}}})
	if err != nil {
		w.t.Fatal(err)
	}
	return s.Accept(ctx, p)
}

func (w *world) allIn(genre string) {
	w.t.Helper()
	for _, id := range []string{"a", "b", "c", "d"} {
		track := w.track(id)
		if len(track.Genres) != 1 || track.Genres[0] != genre || track.GenreState != library.GenreAuto {
			w.t.Errorf("%s: genres %v, state %s", id, track.Genres, track.GenreState)
		}
		expect(w.t, "tag of "+id, w.file("X/"+id).Tags.Genres, []string{genre})
	}
}

func TestInterruptedSweepIsFinished(t *testing.T) {
	for after := int64(1); after <= 4; after++ {
		w := swept(t)
		ctx, cancel := context.WithCancel(t.Context())
		w.deps.Audio = stopAfter(after, cancel)
		if err := w.accept(ctx, "Bass Music"); !errors.Is(err, context.Canceled) {
			t.Errorf("accept = %v", err)
		}
		w.deps.Audio = fakeAudio{}
		expect(t, "problems", problems(w.sync(Options{})), "")
		w.allIn("Bass Music")
	}
}

func TestSweepWithoutTheLibraryChangesNothing(t *testing.T) {
	w := swept(t)
	root := w.deps.Files.Root
	if err := os.Rename(root, root+"-away"); err != nil {
		t.Fatal(err)
	}
	if err := w.accept(t.Context(), "Bass Music"); !errors.Is(err, ErrLibraryMissing) {
		t.Errorf("accept = %v", err)
	}
	if err := os.Rename(root+"-away", root); err != nil {
		t.Fatal(err)
	}
	w.sync(Options{})
	w.allIn("Dubstep")
}

func TestSweepAfterAKilledOneIsFinished(t *testing.T) {
	w := swept(t)
	old := w.track("d")
	if err := w.accept(t.Context(), "Bass Music"); err != nil {
		t.Fatal(err)
	}
	// This is what a kill between the file and the database leaves behind.
	replaced := w.track("d")
	w.tx(func(tx *store.Tx) error {
		return errors.Join(tx.SaveTrack(&old), tx.SaveLeftover(store.Leftover{Path: old.Path, Size: replaced.Size, Track: &replaced}))
	})
	// The next sweep is stopped before it reaches that song.
	ctx, cancel := context.WithCancel(t.Context())
	w.deps.Audio = stopAfter(1, cancel)
	if err := w.accept(ctx, "House"); !errors.Is(err, context.Canceled) {
		t.Errorf("accept = %v", err)
	}
	w.deps.Audio = fakeAudio{}
	w.sync(Options{})
	w.allIn("House")
}

func TestInterruptedEditKeepsOrFinishesTheChange(t *testing.T) {
	w := swept(t)
	ctx, cancel := context.WithCancel(t.Context())
	w.deps.Audio = stopAfter(1, cancel)
	if _, err := New(w.deps).change(ctx, w.track("a").ID, func(t *library.Track) { t.Artist, t.Title = "Real", "Name" }); err == nil {
		t.Error("no error")
	}
	w.deps.Audio = fakeAudio{}
	w.sync(Options{})
	expect(t, "names", w.track("a").Names, w.track("b").Names)
	expect(t, "songs", w.songs(), []string{"X/a", "X/b", "X/c", "X/d"})
}

func TestKilledBetweenFileAndDatabase(t *testing.T) {
	w := swept(t)
	before := w.track("a")
	if _, err := New(w.deps).change(t.Context(), before.ID, func(t *library.Track) { t.Genres = []string{"Riddim"}; t.GenreState = library.GenreByPerson }); err != nil {
		t.Fatal(err)
	}
	after := w.track("a")
	// The database still has the old song, and the note about the new file.
	w.tx(func(tx *store.Tx) error {
		return errors.Join(tx.SaveTrack(&before), tx.SaveLeftover(store.Leftover{Path: after.Path, Size: after.Size, Track: &after}))
	})
	w.sync(Options{})
	expect(t, "genres", w.track("a").Genres, []string{"Riddim"})
	expect(t, "state", w.track("a").GenreState, library.GenreByPerson)

	// A note whose file was never written changes nothing.
	b := w.track("b")
	planned := b
	planned.Genres = []string{"Wrong"}
	w.tx(func(tx *store.Tx) error {
		return tx.SaveLeftover(store.Leftover{Path: b.Path, Size: b.Size, Track: &planned})
	})
	w.sync(Options{})
	expect(t, "genres of b", w.track("b").Genres, []string{"Dubstep"})
}

// watchAudio fails when tags are written into a file of the library.
type watchAudio struct {
	fakeAudio
	w *world
}

func (a watchAudio) WriteTags(path string, tags audio.Tags, cover []byte) error {
	if rel, err := relative(a.w.deps.Files.Root, path); err == nil {
		a.w.t.Errorf("tags were written in place: %s", rel)
	}
	return a.fakeAudio.WriteTags(path, tags, cover)
}

func TestTagsAreNeverWrittenInPlace(t *testing.T) {
	w := swept(t)
	w.deps.Audio = watchAudio{w: w}
	if err := w.accept(t.Context(), "Bass Music"); err != nil {
		t.Fatal(err)
	}
	w.allIn("Bass Music")
}

// nameless cannot fix names, but it can sort.
type nameless struct{ unsureClassifier }

func (nameless) Names(_ context.Context, tracks []library.Track, _ func(done, total int)) ([]library.Track, error) {
	tracks[0].Title = "Fixed"
	return tracks[:1], errors.New("Claude stopped")
}

func TestNamesDoNotBlockGenres(t *testing.T) {
	w := newWorld(t)
	w.uploads("a", "b")
	w.playlist("One", "a", "b")
	w.deps.Classifier = nameless{}
	expect(t, "problems", problems(w.sync(Options{})), "claude,review")
	expect(t, "songs", w.songs(), []string{"X/Fixed", "X/b"})
}
