// internal/syncer/edit_test.go

package syncer

import (
	"context"
	"errors"
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/smegg99/m3owsic/internal/library"
	"github.com/smegg99/m3owsic/internal/store"
)

func TestChange(t *testing.T) {
	w := newWorld(t)
	w.uploads("a", "b", "c")
	w.playlist("One", "a", "b", "c")
	w.sync(Options{})
	got, err := New(w.deps).Change(t.Context(), w.track("a").ID, func(t *library.Track) {
		t.Title, t.Names, t.Genres, t.GenreState = "b", library.NameByPerson, []string{"Riddim"}, library.GenreByPerson
	})
	if err != nil {
		t.Fatal(err)
	}
	expect(t, "path", got.Path, "Library/X/b (2).opus")
	expect(t, "songs", w.songs(), []string{"X/b (2)", "X/b", "X/c"})
	expect(t, "tags", w.file("X/b (2)").Tags.Genres, []string{"Riddim"})
	expect(t, "sound", w.file("X/b (2)").Sound, "a")
	expect(t, "result", w.sync(Options{}), Result{})
	expect(t, "playlist", w.lines("Playlists/One"), []string{"X/b (2)", "X/b", "X/c"})
}

func TestGenrePlaylists(t *testing.T) {
	w := newWorld(t)
	w.uploads("a", "b", "c", "d")
	w.playlist("One", "a", "b", "c", "d")
	w.sync(Options{})
	w.tx(func(tx *store.Tx) error {
		return tx.ReplaceGenres([]library.Genre{{Name: "Riddim", Family: "Dubstep"}, {Name: "Color Bass", Family: "Dubstep"}, {Name: "House"}})
	})
	for name, genres := range map[string][]string{"a": {"House", "Riddim"}, "b": {"Riddim", "Color Bass"}, "c": {"Wonky"}} {
		if _, err := New(w.deps).Change(t.Context(), w.track(name).ID, func(t *library.Track) { t.Genres = genres }); err != nil {
			t.Fatal(err)
		}
	}
	files, err := New(w.deps).Collect(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]string{}
	for _, file := range files {
		if file.Kind != library.Genres {
			continue
		}
		for _, track := range file.Tracks {
			got[file.Name] += track.Title
		}
	}
	want := map[string]string{"Riddim": "ba", "Color Bass": "b", "Dubstep": "ba", "House": "a", "Wonky": "c", library.Unsorted: "d"}
	expect(t, "genre playlists", got, want)
}

// A mix stays in the playlist it came from, but it is no song of its genre.
func TestLongRecordingsAreNoSongsOfAGenre(t *testing.T) {
	w := newWorld(t)
	w.uploads("a", "b")
	w.playlist("One", "a", "b")
	w.sync(Options{})
	w.tx(func(tx *store.Tx) error { return tx.ReplaceGenres([]library.Genre{{Name: "House"}}) })
	for name, kind := range map[string]library.Kind{"a": library.Song, "b": library.Set} {
		if _, err := New(w.deps).Change(t.Context(), w.track(name).ID, func(t *library.Track) { t.Genres, t.Kind = []string{"House"}, kind }); err != nil {
			t.Fatal(err)
		}
	}
	for setting, want := range map[string]string{"hide": "a", "show": "ab"} {
		w.deps.Config.LongRecordings = setting
		files, err := New(w.deps).Collect(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		got := map[string]string{}
		for _, file := range files {
			for _, track := range file.Tracks {
				got[file.Name] += track.Title
			}
		}
		expect(t, setting, got, map[string]string{"One": "ab", "House": want})
	}
}

// steps records what a Progress heard.
type steps struct {
	kinds       []Work
	total, done int
}

func (s *steps) Start(kind Work, total int) { s.kinds, s.total = append(s.kinds, kind), s.total+total }
func (s *steps) Resize(total int)           { s.total = total }
func (s *steps) Advance()                   { s.done++ }
func (*steps) Done()                        {}

func TestChangeAllAtOnce(t *testing.T) {
	w := newWorld(t)
	var videos []string
	for i := range 40 { // all of one artist, so they share a folder
		videos = append(videos, fmt.Sprintf("v%d", i))
	}
	w.uploads(videos...)
	w.playlist("One", videos...)
	w.sync(Options{})
	// A song that disappeared does not stop the others.
	if err := os.Remove(w.deps.Files.Abs("Library/X/v7.opus")); err != nil {
		t.Fatal(err)
	}

	heard := &steps{}
	w.deps.Progress = heard
	var ids []library.TrackID
	for _, video := range videos {
		ids = append(ids, w.track(video).ID)
	}
	err := New(w.deps).ChangeAll(t.Context(), ids, func(t *library.Track) { t.Genres = []string{"Riddim"} })
	if err != nil {
		t.Fatal(err)
	}
	expect(t, "progress", *heard, steps{[]Work{Saving}, 40, 40})
	for _, video := range videos {
		if video != "v7" {
			expect(t, "tag of "+video, w.file("X/"+video).Tags.Genres, []string{"Riddim"})
		}
	}
	files, err := os.ReadDir(w.deps.Files.Abs("Library/X"))
	if err != nil || len(files) != 39 {
		t.Errorf("%d files are left, %v", len(files), err)
	}
	w.deps.Progress = nil
	expect(t, "sync after it", w.sync(Options{}), Result{})
}

// deafAudio cannot listen to one song.
type deafAudio struct{ fakeAudio }

func (d deafAudio) Tempo(ctx context.Context, path string, length time.Duration) (int, error) {
	if file, err := readFake(path); err != nil || file.Sound == "b@150" {
		return 0, errors.New("cannot listen")
	}
	return d.fakeAudio.Tempo(ctx, path, length)
}

func TestTempoIsMeasuredOnce(t *testing.T) {
	w := newWorld(t)
	w.uploads("a", "b", "c")
	w.tube.videos["a"] = upload{title: "a", channel: "X", sound: "a@128"}
	w.tube.videos["b"] = upload{title: "b", channel: "X", sound: "b@150"}
	w.playlist("One", "a", "b", "c")
	w.deps.Audio = deafAudio{}
	expect(t, "failed", len(w.sync(Options{}).Failed), 1)
	expect(t, "tempo", []int{w.track("a").Tempo, w.track("b").Tempo, w.track("c").Tempo}, []int{128, 0, library.NoBeat})
	expect(t, "tag", w.file("X/a").Tags.Tempo, 128)

	w.deps.Audio = fakeAudio{}
	heard := &steps{}
	w.deps.Progress = heard
	expect(t, "second sync", w.sync(Options{}), Result{})
	expect(t, "second tempo", w.track("b").Tempo, 150)
	expect(t, "progress", *heard, steps{[]Work{Measuring}, 1, 1})
}
