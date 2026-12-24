// internal/syncer/queue_test.go

package syncer

import (
	"context"
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/smegg99/m3owsic/internal/library"
	"github.com/smegg99/m3owsic/internal/youtube"
)

// during runs act once, while the sync waits for the first song.
func (w *world) during(act func()) {
	w.deps.Idle = func(_ context.Context, wait func()) error {
		wait()
		if act != nil && len(w.tube.downloads) > 0 {
			act()
			act = nil
		}
		return nil
	}
}

func many(prefix string, count int) (ids []string) {
	for i := range count {
		ids = append(ids, fmt.Sprintf("%s%d", prefix, i))
	}
	return ids
}

func TestPlaylistsLoadSideBySide(t *testing.T) {
	w := newWorld(t)
	a, b := many("a", 4), many("b", 2)
	w.uploads(append(a, b...)...)
	w.playlist("One", a...)
	w.playlist("Two", b...)
	w.sync(Options{})
	expect(t, "downloads", w.tube.downloads, []string{"a0", "b0", "a1", "b1", "a2", "a3"})
}

func TestPlaylistAddedDuringASyncJoinsIt(t *testing.T) {
	w := newWorld(t)
	a, b := many("a", 4), many("b", 2)
	w.uploads(append(a, b...)...)
	w.playlist("One", a...)
	w.during(func() {
		w.playlist("Two", b...)
		list, err := w.tube.List(t.Context(), "Two")
		if err == nil {
			err = New(w.deps).Track(t.Context(), "Two", list)
		}
		if err != nil {
			t.Error(err)
		}
	})
	if r := w.sync(Options{}); len(r.Added) != 6 || len(r.Problems) > 0 {
		t.Errorf("added %d, problems %v", len(r.Added), r.Problems)
	}
	if at := slices.Index(w.tube.downloads, "b0"); at < 0 || at > 3 {
		t.Errorf("downloads = %v, the new playlist had to wait", w.tube.downloads)
	}
	expect(t, "playlist", w.lines("Playlists/Two"), []string{"X/b0", "X/b1"})
}

// The last song is on its way when the playlist comes.
func TestPlaylistAddedAtTheEndOfASync(t *testing.T) {
	w := newWorld(t)
	w.uploads("a", "b")
	w.playlist("One", "a")
	w.during(func() {
		w.playlist("Two", "b")
		if err := New(w.deps).Track(t.Context(), "Two", youtube.Listing{ID: "Two", Items: []youtube.Item{{VideoID: "b"}, {VideoID: "c", Gone: true}}}); err != nil {
			t.Error(err)
		}
	})
	expect(t, "added", len(w.sync(Options{}).Added), 2)
	expect(t, "downloads", w.tube.downloads, []string{"a", "b"})
}

func TestTrackAgainKeepsWhatWasThere(t *testing.T) {
	w := newWorld(t)
	w.uploads("a", "b", "c")
	w.playlist("One", "a", "b")
	w.sync(Options{})
	if _, err := New(w.deps).Untrack(t.Context(), "One", library.KeepSongs); err != nil {
		t.Fatal(err)
	}
	// "a" was taken out of the playlist in the meantime, so the next sync trashes it.
	w.playlist("One", "b", "c")
	list, _ := w.tube.List(t.Context(), "One")
	if err := New(w.deps).Track(t.Context(), "One", list); err != nil {
		t.Fatal(err)
	}
	expect(t, "trashed", len(w.sync(Options{}).Trashed), 1)
	expect(t, "playlist", w.lines("Playlists/One"), []string{"X/b", "X/c"})
}

func TestPlaylistRemovedDuringASync(t *testing.T) {
	w := newWorld(t)
	a, b := many("a", 8), many("b", 2)
	w.uploads(append(a, b...)...)
	w.playlist("One", a...)
	w.playlist("Two", b...)
	w.during(func() {
		w.deps.Config.Playlists = w.deps.Config.Playlists[1:]
		if _, err := New(w.deps).Untrack(t.Context(), "One", library.TrashSongs); err != nil {
			t.Error(err)
		}
	})
	w.sync(Options{})
	if len(w.tube.downloads) > 6 {
		t.Errorf("downloads = %v, the removed playlist went on", w.tube.downloads)
	}
	expect(t, "songs", w.songs(), []string{"X/b0", "X/b1"})
}

func TestDeletedSongsLeaveNothingBehind(t *testing.T) {
	w := newWorld(t)
	w.uploads("a", "b", "shared")
	w.tube.videos["again"] = upload{title: "again", channel: "Y", sound: "a"}
	w.playlist("One", "a", "again", "b", "shared")
	w.playlist("Two", "shared")
	w.sync(Options{})
	w.deps.Config.Playlists = w.deps.Config.Playlists[1:]
	r, err := New(w.deps).Untrack(t.Context(), "One", library.DeleteSongs)
	if err != nil || len(r.Deleted) != 2 || len(r.Trashed) != 0 {
		t.Errorf("deleted %d, trashed %d, %v", len(r.Deleted), len(r.Trashed), err)
	}
	expect(t, "songs", w.songs(), []string{"X/shared"})
	if left, err := os.ReadDir(w.deps.Files.Trash); err == nil && len(left) > 0 {
		t.Errorf("left in the trash: %v", left)
	}
	// A deleted song is unknown, so the playlist can bring it back.
	w.playlist("One", "a")
	expect(t, "added again", len(w.sync(Options{}).Added), 1)
}

// A killed process runs nothing at the end, so everything has to be there already.
func TestKilledSyncKeepsItsSongs(t *testing.T) {
	w := newWorld(t)
	ids := many("a", 25)
	w.uploads(ids...)
	for _, id := range ids {
		u := w.tube.videos[id]
		u.sound += "@120"
		w.tube.videos[id] = u
	}
	w.playlist("One", ids...)
	waits := 0 // the first is for the playlist
	w.deps.Idle = func(_ context.Context, wait func()) error {
		wait()
		if waits++; waits == 24 {
			panic("killed")
		}
		return nil
	}
	func() {
		defer func() {
			if recover() == nil {
				t.Fatal("the sync was not killed")
			}
		}()
		_, _ = New(w.deps).Sync(t.Context(), Options{})
	}()
	expect(t, "songs", len(w.songs()), 22)
	if got := len(w.lines("Playlists/One")); got < 20 {
		t.Errorf("the playlist file has %d songs", got)
	}
	if got := w.track("a0").Tempo; got != 120 {
		t.Errorf("tempo = %d", got)
	}
	waiting, err := New(w.deps).Waiting(t.Context())
	expect(t, "waiting", waiting["One"], 3)
	expect(t, "error", err, nil)

	w.deps.Idle = nil
	before := slices.Clone(w.tube.downloads[:22])
	expect(t, "added", len(w.sync(Options{}).Added), 3)
	for _, id := range before {
		if n := strings.Count(strings.Join(w.tube.downloads, " ")+" ", id+" "); n != 1 {
			t.Errorf("%s was downloaded %d times", id, n)
		}
	}
}
