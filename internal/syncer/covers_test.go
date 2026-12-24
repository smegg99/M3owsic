// internal/syncer/covers_test.go

package syncer

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/smegg99/m3owsic/internal/library"
)

// cover returns the saved cover of a playlist, or nothing.
func (w *world) cover(id string) string {
	w.t.Helper()
	body, err := os.ReadFile(New(w.deps).CoverFile(id))
	if err != nil && !os.IsNotExist(err) {
		w.t.Fatal(err)
	}
	return string(body)
}

func TestPlaylistCovers(t *testing.T) {
	w := newWorld(t)
	w.playlist("PLa")
	w.playlist("PLb")
	w.tube.covers["PLa"] = "cat"
	w.sync(Options{})
	if a, b := w.cover("PLa"), w.cover("PLb"); a != "square cat" || b != "" {
		t.Errorf("covers = %q and %q", a, b)
	}

	w.tube.covers["PLa"] = "dog"
	w.clock = w.clock.Add(time.Hour)
	w.sync(Options{})
	if got := w.cover("PLa"); got != "square cat" {
		t.Errorf("cover after an hour = %q, want no new download", got)
	}
	w.clock = w.clock.Add(24 * time.Hour)
	w.sync(Options{})
	if got := w.cover("PLa"); got != "square dog" {
		t.Errorf("cover after a day = %q", got)
	}

	// A cover that cannot be read is no reason to lose the old one or to stop the sync.
	w.tube.covers["PLa"] = "broken"
	w.clock = w.clock.Add(48 * time.Hour)
	if r := w.sync(Options{}); len(r.Failed) > 0 || len(r.Problems) > 0 {
		t.Errorf("result = %+v", r)
	}
	if got := w.cover("PLa"); got != "square dog" {
		t.Errorf("cover after a failure = %q", got)
	}

	for _, id := range []string{"PLa", "PLb"} {
		if _, err := New(w.deps).Untrack(t.Context(), id, library.KeepSongs); err != nil {
			t.Fatal(err)
		}
	}
	if left, _ := filepath.Glob(filepath.Join(w.deps.Covers, "*")); len(left) > 0 {
		t.Errorf("left behind: %v", left)
	}
}
