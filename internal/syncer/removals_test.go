// internal/syncer/removals_test.go

package syncer

import (
	"errors"
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/smegg99/m3owsic/internal/config"
	"github.com/smegg99/m3owsic/internal/library"
	"github.com/smegg99/m3owsic/internal/store"
	"github.com/smegg99/m3owsic/internal/youtube"
)

// uploads adds uploads of different songs named after their IDs.
func (w *world) uploads(ids ...string) {
	for _, id := range ids {
		w.tube.videos[id] = upload{title: id, channel: "X", sound: id}
	}
}

func (w *world) delete(song string) {
	w.t.Helper()
	if err := os.Remove(w.deps.Files.Abs("Library/" + song + ".opus")); err != nil {
		w.t.Fatal(err)
	}
}

func numbered(n int) (ids []string) {
	for i := range n {
		ids = append(ids, fmt.Sprintf("s%02d", i))
	}
	return ids
}

func TestRemovedSongGoesToTrashAndComesBack(t *testing.T) {
	w := newWorld(t)
	w.uploads("a", "b", "c")
	w.playlist("One", "a", "b", "c")
	w.sync(Options{})
	w.playlist("One", "a", "c")
	got := w.sync(Options{})
	expect(t, "trashed", len(got.Trashed), 1)
	expect(t, "state", w.track("b").State, library.Trashed)
	expect(t, "in trash", w.deps.Files.InTrash(w.track("b")), true)
	expect(t, "songs", w.songs(), []string{"X/a", "X/c"})
	expect(t, "playlist", w.lines("Playlists/One"), []string{"X/a", "X/c"})

	w.clock = w.clock.AddDate(0, 0, 20)
	w.playlist("One", "a", "b", "c")
	got = w.sync(Options{})
	expect(t, "restored", len(got.Restored), 1)
	expect(t, "playlist after return", w.lines("Playlists/One"), []string{"X/a", "X/b", "X/c"})
	expect(t, "downloads", w.tube.downloads, []string{"a", "b", "c"})
	expect(t, "result after return", w.sync(Options{}), Result{})
}

func TestTrashExpires(t *testing.T) {
	w := newWorld(t)
	w.uploads("a", "b", "c")
	w.playlist("One", "a", "b", "c")
	w.sync(Options{})
	w.playlist("One", "a", "c")
	w.sync(Options{})
	old := w.track("b")
	w.clock = w.clock.AddDate(0, 0, 31)
	w.sync(Options{})
	expect(t, "in trash", w.deps.Files.InTrash(old), false)

	w.playlist("One", "a", "b", "c")
	w.sync(Options{})
	expect(t, "downloads", w.tube.downloads, []string{"a", "b", "c", "b"})
}

func TestFailedListingRemovesNothing(t *testing.T) {
	w := newWorld(t)
	w.uploads("a", "b")
	w.playlist("One", "a", "b")
	w.sync(Options{})
	w.tube.listErr["One"] = errors.New("timeout")
	got := w.sync(Options{AcceptRemovals: true})
	expect(t, "failed", len(got.Failed), 1)
	expect(t, "playlist", w.lines("Playlists/One"), []string{"X/a", "X/b"})
}

func TestPartialListingRemovesNothing(t *testing.T) {
	w := newWorld(t)
	w.uploads("a", "b", "c", "d")
	w.playlist("One", "a", "b", "c")
	w.sync(Options{})
	w.playlist("One", "a", "c", "d")
	w.tube.partial["One"] = true
	got := w.sync(Options{})
	expect(t, "problems", problems(got), "partial")
	expect(t, "playlist", w.lines("Playlists/One"), []string{"X/a", "X/b", "X/c", "X/d"})
	expect(t, "probes", len(w.tube.probed), 0)
}

func TestGoneVideoStaysInPlaylistFile(t *testing.T) {
	w := newWorld(t)
	w.uploads("a", "b", "c", "d", "e")
	w.playlist("One", "a", "b", "c", "d", "e")
	w.sync(Options{})
	w.tube.probes["b"] = youtube.Gone
	w.playlist("One", "a", "c", "-d", "e")
	for range 2 {
		w.sync(Options{})
		expect(t, "playlist", w.lines("Playlists/One"), []string{"X/a", "X/b", "X/c", "X/d", "X/e"})
	}
	expect(t, "probes", w.tube.probed, []string{"b"})
}

func TestGoneVideoThatWasNeverDownloadedIsSkipped(t *testing.T) {
	w := newWorld(t)
	w.uploads("a")
	w.playlist("One", "a", "-lost")
	expect(t, "failed", len(w.sync(Options{}).Failed), 0)
}

func TestUnknownAvailabilityRemovesNothing(t *testing.T) {
	w := newWorld(t)
	w.uploads("a", "b", "c")
	w.playlist("One", "a", "b", "c")
	w.sync(Options{})
	w.tube.probes["a"] = youtube.Unknown
	w.playlist("One", "b", "c")
	w.sync(Options{})
	expect(t, "playlist", w.lines("Playlists/One"), []string{"X/a", "X/b", "X/c"})
	delete(w.tube.probes, "a")
	w.sync(Options{})
	expect(t, "playlist later", w.lines("Playlists/One"), []string{"X/b", "X/c"})
}

func TestRemovedFromOnePlaylistOnly(t *testing.T) {
	w := newWorld(t)
	w.uploads("a", "b", "c")
	w.playlist("One", "a", "b", "c")
	w.playlist("Two", "a")
	w.sync(Options{})
	w.playlist("One", "b", "c")
	expect(t, "trashed", len(w.sync(Options{}).Trashed), 0)
	expect(t, "first playlist", w.lines("Playlists/One"), []string{"X/b", "X/c"})
	expect(t, "second playlist", w.lines("Playlists/Two"), []string{"X/a"})
}

func TestSongMovedToAnotherPlaylistStays(t *testing.T) {
	w := newWorld(t)
	w.uploads("a", "b", "c")
	w.playlist("One", "a", "b", "c")
	w.playlist("Two", "c")
	w.sync(Options{})
	w.playlist("One", "b", "c")
	w.playlist("Two", "c", "a")
	got := w.sync(Options{})
	expect(t, "result", got, Result{})
	expect(t, "songs", w.songs(), []string{"X/a", "X/b", "X/c"})
}

func TestHalfPlaylistGoneNeedsAccept(t *testing.T) {
	w := newWorld(t)
	ids := numbered(10)
	w.uploads(ids...)
	w.playlist("One", ids...)
	w.sync(Options{})
	w.playlist("One", ids[6:]...)
	got := w.sync(Options{})
	expect(t, "problems", problems(got), "removals")
	expect(t, "songs", len(w.lines("Playlists/One")), 10)
	expect(t, "trashed", len(w.sync(Options{AcceptRemovals: true}).Trashed), 6)
	expect(t, "songs after accept", len(w.lines("Playlists/One")), 4)

	w.playlist("One", ids[8:]...)
	expect(t, "half without accept", len(w.sync(Options{}).Trashed), 2)
}

func TestDeletedFileBecomesUnwanted(t *testing.T) {
	w := newWorld(t)
	w.uploads("a", "b")
	w.playlist("One", "a", "b")
	w.sync(Options{})
	w.delete("X/a")
	expect(t, "unwanted", len(w.sync(Options{}).Unwanted), 1)
	expect(t, "playlist", w.lines("Playlists/One"), []string{"X/b"})
	w.sync(Options{})
	expect(t, "downloads", w.tube.downloads, []string{"a", "b"})

	// Another upload of the same song does not bring it back either.
	w.tube.videos["a2"] = upload{title: "a again", channel: "X", sound: "a"}
	w.playlist("Two", "a2")
	w.sync(Options{})
	expect(t, "songs", w.songs(), []string{"X/b"})

	if err := New(w.deps).Restore(t.Context(), w.track("a").ID); err != nil {
		t.Fatal(err)
	}
	expect(t, "playlist after restore", w.lines("Playlists/One"), []string{"X/a", "X/b"})
	expect(t, "other playlist after restore", w.lines("Playlists/Two"), []string{"X/a"})
	expect(t, "result after restore", w.sync(Options{}), Result{})
}

func TestRestoredSongIsNotTrashedAgain(t *testing.T) {
	w := newWorld(t)
	w.uploads("a", "b", "c")
	w.playlist("One", "a", "b", "c")
	w.sync(Options{})
	w.playlist("One", "b", "c")
	w.sync(Options{})
	if err := New(w.deps).Restore(t.Context(), w.track("a").ID); err != nil {
		t.Fatal(err)
	}
	w.sync(Options{})
	expect(t, "songs", w.songs(), []string{"X/a", "X/b", "X/c"})
	if err := New(w.deps).Restore(t.Context(), w.track("a").ID); !errors.Is(err, ErrNotRestorable) {
		t.Errorf("restoring an active song: %v", err)
	}
}

func TestManyMissingStops(t *testing.T) {
	w := newWorld(t)
	ids := numbered(12)
	w.uploads(ids...)
	w.playlist("One", ids...)
	w.sync(Options{})
	for _, id := range ids[:11] {
		w.delete("X/" + id)
	}
	w.uploads("new")
	w.playlist("One", append(ids, "new")...)
	got := w.sync(Options{})
	expect(t, "problems", problems(got), "missing")
	expect(t, "unwanted", len(got.Unwanted), 0)
	expect(t, "playlist", len(w.lines("Playlists/One")), 12)
	expect(t, "unwanted after accept", len(w.sync(Options{AcceptMissing: true}).Unwanted), 11)
	expect(t, "playlist after accept", w.lines("Playlists/One"), []string{"X/s11", "X/new"})
}

func TestMissingLibraryFolderStops(t *testing.T) {
	w := newWorld(t)
	w.uploads("a", "b", "c")
	w.playlist("One", "a", "b", "c")
	w.sync(Options{})
	w.playlist("One", "a", "c")
	w.sync(Options{})
	away := w.deps.Files.Root + "-unmounted"
	if err := os.Rename(w.deps.Files.Root, away); err != nil {
		t.Fatal(err)
	}
	expect(t, "problems", problems(w.sync(Options{})), "missing")
	if _, err := os.Stat(w.deps.Files.Root); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("a sync created the missing library: %v", err)
	}
	if err := os.Rename(away, w.deps.Files.Root); err != nil {
		t.Fatal(err)
	}
	expect(t, "result with the folder back", w.sync(Options{}), Result{})
}

func TestExternalTagEditLocks(t *testing.T) {
	w := newWorld(t)
	w.uploads("a", "b")
	w.playlist("One", "a", "b")
	w.sync(Options{})
	file := w.file("X/a")
	file.Tags.Genres = []string{"Riddim", "Brostep"}
	if err := writeFake(w.deps.Files.Abs("Library/X/a.opus"), file); err != nil {
		t.Fatal(err)
	}
	file = w.file("X/b")
	file.Tags.Title = "Better title"
	if err := writeFake(w.deps.Files.Abs("Library/X/b.opus"), file); err != nil {
		t.Fatal(err)
	}
	w.sync(Options{})
	a, b := w.track("a"), w.track("b")
	expect(t, "genres", a.Genres, []string{"Riddim", "Brostep"})
	expect(t, "genre state", a.GenreState, library.GenreByPerson)
	expect(t, "names of a", a.Names, library.NameFinal)
	expect(t, "title", b.Title, "Better title")
	expect(t, "names of b", b.Names, library.NameByPerson)
	expect(t, "genre state of b", b.GenreState, library.GenreNone)
}

func TestSavedMixProtectsSong(t *testing.T) {
	w := newWorld(t)
	w.uploads("a", "b", "c")
	w.playlist("One", "a", "b", "c")
	w.sync(Options{})
	id := w.track("a").ID
	w.tx(func(tx *store.Tx) error { return tx.SaveMix("Night", []library.TrackID{id}) })
	w.playlist("One", "b", "c")
	w.sync(Options{})
	expect(t, "state", w.track("a").State, library.Active)
}

func TestPlaylistDeletedFromConfig(t *testing.T) {
	w := newWorld(t)
	w.uploads("a", "b")
	w.playlist("One", "a")
	w.playlist("Two", "a", "b")
	w.sync(Options{})
	w.deps.Config.Playlists = w.deps.Config.Playlists[:1]
	for range 2 {
		expect(t, "problems", problems(w.sync(Options{})), "playlist_gone")
	}
	expect(t, "playlist", w.lines("Playlists/Two"), []string(nil))
	expect(t, "songs", w.songs(), []string{"X/a", "X/b"})

	if _, err := New(w.deps).Untrack(t.Context(), "Two", library.TrashSongs); err != nil {
		t.Fatal(err)
	}
	expect(t, "songs after trashing", w.songs(), []string{"X/a"})
	expect(t, "result after trashing", w.sync(Options{}), Result{})
}

func TestUntrackKeepsSongs(t *testing.T) {
	w := newWorld(t)
	w.uploads("a", "b", "c", "d")
	w.playlist("One", "a", "b", "c", "d")
	w.playlist("Two", "a")
	w.sync(Options{})
	w.deps.Config.Playlists = w.deps.Config.Playlists[:1]
	if _, err := New(w.deps).Untrack(t.Context(), "Two", library.KeepSongs); err != nil {
		t.Fatal(err)
	}
	w.playlist("One", "b", "c", "d")
	expect(t, "result", w.sync(Options{}), Result{})
	expect(t, "songs", w.songs(), []string{"X/a", "X/b", "X/c", "X/d"})
}

func TestResolveSameMergesTracks(t *testing.T) {
	w := newWorld(t)
	w.tube.videos["a"] = upload{title: "Galaxy", channel: "Geoxor", sound: "galaxy"}
	w.tube.videos["b"] = upload{title: "Galaxy VIP", channel: "Geoxor", sound: "galaxy~12"}
	w.playlist("One", "a", "b")
	w.sync(Options{})
	a, b := w.track("a").ID, w.track("b").ID
	if err := New(w.deps).Resolve(t.Context(), b, a, true); err != nil {
		t.Fatal(err)
	}
	expect(t, "songs", w.songs(), []string{"Geoxor/Galaxy"})
	expect(t, "playlist", w.lines("Playlists/One"), []string{"Geoxor/Galaxy"})
	expect(t, "result", w.sync(Options{}), Result{})

	if err := New(w.deps).Resolve(t.Context(), a, b, false); err != nil {
		t.Fatal(err)
	}
	expect(t, "songs after split", w.songs(), []string{"Geoxor/Galaxy VIP", "Geoxor/Galaxy"})
}

func TestDifferentVerdictIsRemembered(t *testing.T) {
	for name, days := range map[string]int{"file still in trash": 0, "file expired": 40} {
		t.Run(name, func(t *testing.T) {
			w := newWorld(t)
			w.tube.videos["a"] = upload{title: "Song", channel: "X", sound: "song"}
			w.tube.videos["b"] = upload{title: "Song (Instrumental)", channel: "X", sound: "song~1"}
			w.playlist("One", "a", "b")
			w.sync(Options{})
			expect(t, "songs", w.songs(), []string{"X/Song"})
			w.clock = w.clock.AddDate(0, 0, days)
			w.sync(Options{})

			if err := New(w.deps).Resolve(t.Context(), w.track("a").ID, w.track("b").ID, false); err != nil {
				t.Fatal(err)
			}
			for range 2 {
				expect(t, "playlist", w.lines("Playlists/One"), []string{"X/Song", "X/Song (Instrumental)"})
				expect(t, "result", w.sync(Options{}), Result{})
			}
			expect(t, "sound", w.file("X/Song (Instrumental)").Sound, "song~1")
			expect(t, "title tag", w.file("X/Song (Instrumental)").Tags.Title, "Song (Instrumental)")
			w.tx(func(tx *store.Tx) error {
				pairs, err := tx.Pairs()
				if want := (library.Pair{A: "a", B: "b", Score: pairs[0].Score, Verdict: library.PairDifferent}); len(pairs) != 1 || pairs[0] != want {
					t.Errorf("pairs = %+v", pairs)
				}
				return err
			})
		})
	}
}

func TestInterruptedMovesAreFinished(t *testing.T) {
	w := newWorld(t)
	w.uploads("a", "b", "c")
	w.playlist("One", "a", "b", "c")
	w.sync(Options{})
	// Killed after the decision to trash a, before its file moved.
	a := w.track("a")
	a.State, a.StateAt = library.Trashed, w.clock
	w.tx(func(tx *store.Tx) error {
		return errors.Join(tx.SaveTrack(&a), tx.ReplaceEntries("One", []string{"b", "c"}))
	})
	w.playlist("One", "b", "c")
	w.sync(Options{})
	expect(t, "songs", w.songs(), []string{"X/b", "X/c"})
	expect(t, "in trash", w.deps.Files.InTrash(a), true)

	// Killed after the decision to bring it back.
	a.State = library.Active
	w.tx(func(tx *store.Tx) error { return tx.SaveTrack(&a) })
	expect(t, "unwanted", len(w.sync(Options{}).Unwanted), 0)
	expect(t, "songs after return", w.songs(), []string{"X/a", "X/b", "X/c"})
}

func TestRemovedPlaylistCanBeTrackedAgain(t *testing.T) {
	w := newWorld(t)
	w.uploads("a", "b")
	w.playlist("One", "a", "b")
	w.sync(Options{})
	w.deps.Config.Playlists = []config.Playlist(nil)
	if _, err := New(w.deps).Untrack(t.Context(), "One", library.TrashSongs); err != nil {
		t.Fatal(err)
	}
	expect(t, "songs", w.songs(), []string(nil))
	w.playlist("One", "a", "b")
	expect(t, "restored", len(w.sync(Options{}).Restored), 2)
	expect(t, "downloads", w.tube.downloads, []string{"a", "b"})
}

func TestSongOfADroppedPlaylistIsProtected(t *testing.T) {
	w := newWorld(t)
	w.uploads("a", "b", "c")
	w.playlist("One", "a", "b", "c")
	w.playlist("Two", "a")
	w.sync(Options{})
	w.deps.Config.Playlists = w.deps.Config.Playlists[:1]
	w.playlist("One", "b", "c")
	w.sync(Options{})
	expect(t, "songs", w.songs(), []string{"X/a", "X/b", "X/c"})
}

func TestExpiredSongTakesItsDuplicatesAlong(t *testing.T) {
	w := newWorld(t)
	w.uploads("a", "b", "c", "d", "e")
	w.tube.videos["a2"] = upload{title: "a again", channel: "X", sound: "a"}
	w.playlist("One", "a", "a2", "b", "c", "d", "e")
	w.sync(Options{})
	w.playlist("One", "b", "c", "d", "e")
	w.sync(Options{})
	w.clock = w.clock.AddDate(0, 0, 40)
	w.sync(Options{})
	w.tx(func(tx *store.Tx) error {
		tracks, err := tx.Tracks()
		expect(t, "tracks", len(tracks), 4)
		return err
	})
	w.playlist("One", "a2", "b", "c", "d", "e")
	w.sync(Options{})
	expect(t, "songs", w.songs(), []string{"X/a again", "X/b", "X/c", "X/d", "X/e"})
}

func TestAlbumDoesNotReplaceAnotherAlbum(t *testing.T) {
	w := newWorld(t)
	w.tube.videos["single"] = upload{title: "Song", channel: "X", album: "Single", sound: "s"}
	w.tube.videos["lp"] = upload{title: "Song", channel: "X", album: "LP", sound: "s~1"}
	w.playlist("One", "single", "lp")
	w.sync(Options{})
	expect(t, "album", w.track("single").Album, "Single")
	expect(t, "state", w.track("lp").State, library.Duplicate)
}

func TestTrashMoveInterruptedAfterTheCopy(t *testing.T) {
	w := newWorld(t)
	w.uploads("a", "b", "c")
	w.playlist("One", "a", "b", "c")
	w.sync(Options{})
	a := w.track("a")
	if err := w.deps.Files.CopyToTrash(t.Context(), w.deps.Files.Abs(a.Path), a); err != nil {
		t.Fatal(err)
	}
	a.State, a.StateAt = library.Trashed, w.clock
	w.tx(func(tx *store.Tx) error {
		return errors.Join(tx.SaveTrack(&a), tx.ReplaceEntries("One", []string{"b", "c"}))
	})
	w.playlist("One", "b", "c")
	w.sync(Options{})
	expect(t, "songs", w.songs(), []string{"X/b", "X/c"})
}

func TestUpgradeKeepsData(t *testing.T) {
	w := newWorld(t)
	w.uploads("a", "b", "c")
	w.playlist("One", "a", "b", "c")
	w.sync(Options{})
	old := w.track("a")
	old.Genres, old.GenreState = []string{"Riddim"}, library.GenreByPerson
	w.tx(func(tx *store.Tx) error { return tx.SaveTrack(&old) })
	w.clock = w.clock.Add(time.Hour)

	w.tube.videos["a"] = upload{title: "a", channel: "X", sound: "a~1", bitrate: 256}
	w.tube.videos["b"] = upload{title: "b", channel: "X", sound: "something else", bitrate: 256}
	got, err := New(w.deps).Upgrade(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	expect(t, "upgraded", len(got.Upgraded), 1)
	expect(t, "failed", len(got.Failed), 1)
	now := w.track("a")
	expect(t, "bitrate", now.Bitrate, 256)
	expect(t, "genres", now.Genres, old.Genres)
	expect(t, "added", now.AddedAt, old.AddedAt)
	expect(t, "genre tag", w.file("X/a").Tags.Genres, old.Genres)
	expect(t, "sound of a", w.file("X/a").Sound, "a~1")
	expect(t, "sound of b", w.file("X/b").Sound, "b")
	expect(t, "result", w.sync(Options{}), Result{})
}

func TestDiscardedSongsStayAway(t *testing.T) {
	w := newWorld(t)
	w.uploads("a", "b", "c")
	w.playlist("One", "a", "b", "c")
	w.sync(Options{})
	a, b := w.track("a"), w.track("b")
	if err := New(w.deps).Discard(t.Context(), []library.TrackID{a.ID}, library.TrashSongs); err != nil {
		t.Fatal(err)
	}
	if err := New(w.deps).Discard(t.Context(), []library.TrackID{b.ID, b.ID}, library.DeleteSongs); err != nil {
		t.Fatal(err)
	}
	expect(t, "playlist", w.lines("Playlists/One"), []string{"X/c"})
	if !w.deps.Files.InTrash(a) || w.deps.Files.InTrash(b) {
		t.Error("the trash does not hold what was asked for")
	}
	r := w.sync(Options{})
	expect(t, "songs after a sync", w.songs(), []string{"X/c"})
	expect(t, "added", len(r.Added)+len(r.Restored), 0)

	for _, id := range []library.TrackID{a.ID, b.ID} {
		if err := New(w.deps).Restore(t.Context(), id); err != nil {
			t.Errorf("restore: %v", err)
		}
	}
	expect(t, "songs after restoring", w.songs(), []string{"X/a", "X/b", "X/c"})

	// The trash is emptied after a while, and the song still does not come back.
	if err := New(w.deps).Discard(t.Context(), []library.TrackID{a.ID}, library.TrashSongs); err != nil {
		t.Fatal(err)
	}
	now := w.deps.Now()
	w.deps.Now = func() time.Time { return now.AddDate(0, 0, w.deps.Config.TrashDays+1) }
	w.sync(Options{})
	if w.deps.Files.InTrash(a) {
		t.Error("the trash is never emptied")
	}
	expect(t, "songs after the trash expired", w.songs(), []string{"X/b", "X/c"})
}
