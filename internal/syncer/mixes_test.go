// internal/syncer/mixes_test.go

package syncer

import (
	"errors"
	"testing"

	"github.com/smegg99/m3owsic/internal/config"
	"github.com/smegg99/m3owsic/internal/library"
)

func (w *world) mixes() map[string]string {
	w.t.Helper()
	files, err := New(w.deps).Collect(w.t.Context())
	if err != nil {
		w.t.Fatal(err)
	}
	got := map[string]string{}
	for _, file := range files {
		if file.Kind == library.Mixes {
			got[file.Name] = ""
			for _, track := range file.Tracks {
				got[file.Name] += track.Title
			}
		}
	}
	return got
}

func TestMixes(t *testing.T) {
	w := newWorld(t)
	w.uploads("a", "b", "c", "d", "e")
	w.playlist("One", "a", "b", "c", "d", "e")
	w.deps.Config.Mixes = map[string]config.Mix{"Loud": {Energy: "4-5"}}
	w.sync(Options{})
	s := New(w.deps)
	if _, err := s.Change(t.Context(), w.track("c").ID, func(t *library.Track) { t.Energy = 5 }); err != nil {
		t.Fatal(err)
	}
	if err := s.SaveMix(t.Context(), "Night", []library.Track{w.track("b"), w.track("a"), w.track("e")}); err != nil {
		t.Fatal(err)
	}
	expect(t, "mixes", w.mixes(), map[string]string{"Loud": "c", "Night": "bae"})
	for _, name := range []string{"night", "LOUD"} {
		if err := s.SaveMix(t.Context(), name, []library.Track{w.track("a")}); !errors.Is(err, ErrMixExists) {
			t.Errorf("saving %q: %v", name, err)
		}
	}

	// A saved mix keeps a song that left the playlist, and follows a merged one.
	w.playlist("One", "b", "c", "d", "e")
	w.sync(Options{})
	expect(t, "songs", w.songs(), []string{"X/a", "X/b", "X/c", "X/d", "X/e"})
	b := w.track("b")
	if err := s.merge(t.Context(), library.Pair{A: "a", B: "b"}, w.track("a"), b); err != nil {
		t.Fatal(err)
	}
	expect(t, "mixes after a merge", w.mixes(), map[string]string{"Loud": "c", "Night": "ae"})

	if _, err := s.SavedMix(t.Context(), "Loud"); !errors.Is(err, ErrNoMix) {
		t.Errorf("a mix of the config was removed: %v", err)
	}
	w.playlist("One", "c", "d", "e")
	w.sync(Options{})
	saved, err := s.SavedMix(t.Context(), "night")
	if err != nil {
		t.Fatal(err)
	}
	r, err := s.RemoveMix(t.Context(), saved, library.TrashSongs)
	if err != nil {
		t.Fatal(err)
	}
	expect(t, "trashed", len(r.Trashed), 1)
	expect(t, "songs", w.songs(), []string{"X/c", "X/d", "X/e"})
}
