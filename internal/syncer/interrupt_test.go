// internal/syncer/interrupt_test.go

package syncer

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/smegg99/m3owsic/internal/audio"
	"github.com/smegg99/m3owsic/internal/library"
	"github.com/smegg99/m3owsic/internal/store"
	"github.com/smegg99/m3owsic/internal/youtube"
)

// put writes a file of the user into the library.
func (w *world) put(rel, body string) {
	w.t.Helper()
	path := w.deps.Files.Abs(rel)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		w.t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		w.t.Fatal(err)
	}
}

func (w *world) read(rel string) string {
	w.t.Helper()
	body, err := os.ReadFile(w.deps.Files.Abs(rel))
	if err != nil {
		w.t.Error(err)
	}
	return string(body)
}

// brokenAudio fails on one song, as a full disk or a broken file does.
type brokenAudio struct {
	fakeAudio
	title string
}

func (b brokenAudio) WriteTags(path string, t audio.Tags, cover []byte) error {
	if t.Title == b.title {
		return errors.New("cannot write tags")
	}
	return b.fakeAudio.WriteTags(path, t, cover)
}

func TestUserFileAtAnOldPathStays(t *testing.T) {
	t.Run("trash emptied by hand", func(t *testing.T) {
		w := newWorld(t)
		w.uploads("a", "b", "c")
		w.playlist("One", "a", "b", "c")
		w.sync(Options{})
		w.playlist("One", "b", "c")
		w.sync(Options{})
		if err := os.RemoveAll(w.deps.Files.Trash); err != nil {
			t.Fatal(err)
		}
		w.put("Library/X/a.opus", "mine")
		w.sync(Options{})
		expect(t, "file", w.read("Library/X/a.opus"), "mine")
	})
	t.Run("duplicate expired", func(t *testing.T) {
		w := newWorld(t)
		w.tube.videos["a"] = upload{title: "One", channel: "X", sound: "s"}
		w.tube.videos["b"] = upload{title: "Two", channel: "X", sound: "s~12"}
		w.playlist("One", "a", "b")
		w.sync(Options{})
		if err := New(w.deps).Resolve(t.Context(), w.track("a").ID, w.track("b").ID, true); err != nil {
			t.Fatal(err)
		}
		w.clock = w.clock.AddDate(0, 0, 40)
		w.sync(Options{})
		expect(t, "in trash", w.deps.Files.InTrash(w.track("b")), false)
		w.put("Library/X/Two.opus", "mine")
		w.sync(Options{})
		expect(t, "file", w.read("Library/X/Two.opus"), "mine")
	})
}

func TestInterruptedPlacing(t *testing.T) {
	const part = ".m3owsic-26319cdae6b45bbd.part" // the unfinished copy of a.opus
	for name, tc := range map[string]struct{ left, want string }{
		"our whole file":   {"12345", ""},
		"file of the user": {"mine", "mine"},
	} {
		t.Run(name, func(t *testing.T) {
			w := newWorld(t)
			w.put("Library/X/a.opus", tc.left)
			w.put("Library/X/"+part, "ha")
			w.tx(func(tx *store.Tx) error {
				return tx.SaveLeftover(store.Leftover{Path: "Library/X/a.opus", Size: 5})
			})
			w.playlist("One")
			w.sync(Options{})
			body, err := os.ReadFile(w.deps.Files.Abs("Library/X/a.opus"))
			if string(body) != tc.want || (tc.want == "") != errors.Is(err, os.ErrNotExist) {
				t.Errorf("file = %q, %v, want %q", body, err, tc.want)
			}
			if _, err := os.Stat(w.deps.Files.Abs("Library/X/" + part)); !errors.Is(err, os.ErrNotExist) {
				t.Errorf("part file: %v", err)
			}
		})
	}
}

func TestSongWithBrokenTagsDoesNotStopSync(t *testing.T) {
	w := newWorld(t)
	w.deps.Audio = brokenAudio{title: "a"}
	w.uploads("a", "b")
	w.playlist("One", "a", "b")
	got := w.sync(Options{})
	expect(t, "added", len(got.Added), 1)
	expect(t, "failed", len(got.Failed), 1)
	expect(t, "playlist", w.lines("Playlists/One"), []string{"X/b"})
	if left, err := os.ReadDir(w.deps.Work); err == nil && len(left) != 0 {
		t.Errorf("work folder holds %v", left)
	}
}

func TestFileInPlaceOfAnArtistFolder(t *testing.T) {
	w := newWorld(t)
	w.put("Library/X", "mine")
	w.uploads("a")
	w.tube.videos["b"] = upload{title: "b", channel: "Y", sound: "b"}
	w.playlist("One", "a", "b")
	for range 2 {
		expect(t, "failed", len(w.sync(Options{}).Failed), 1)
		expect(t, "playlist", w.lines("Playlists/One"), []string{"Y/b"})
	}
	expect(t, "file", w.read("Library/X"), "mine")
}

func TestBrokenVideosDoNotBlockNewOnes(t *testing.T) {
	w := newWorld(t)
	ids := numbered(8)
	for _, id := range ids {
		w.tube.videos[id] = upload{title: id, channel: "X", err: errors.New("something new and unknown")}
	}
	w.playlist("One", ids...)
	for range 5 {
		w.sync(Options{})
	}
	w.uploads("new")
	w.playlist("One", append(ids, "new")...)
	expect(t, "added", len(w.sync(Options{}).Added), 1)
	expect(t, "problems once they are known", problems(w.sync(Options{})), "")
}

func TestStaleTrashNeverReturns(t *testing.T) {
	w := newWorld(t)
	// A run that was killed while saving a duplicate left this file behind.
	if err := os.MkdirAll(w.deps.Files.Trash, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := writeFake(filepath.Join(w.deps.Files.Trash, "1.opus"), fakeFile{Sound: "other"}); err != nil {
		t.Fatal(err)
	}
	w.uploads("a", "b", "c")
	w.playlist("One", "a", "b", "c")
	w.sync(Options{})
	w.delete("X/a")
	w.sync(Options{})
	expect(t, "songs", w.songs(), []string{"X/b", "X/c"})
}

func TestNewUploadOfASongWhoseTrashWasEmptied(t *testing.T) {
	w := newWorld(t)
	w.uploads("a", "b", "c")
	w.playlist("One", "a", "b", "c")
	w.sync(Options{})
	w.playlist("One", "b", "c")
	w.sync(Options{})
	if err := os.RemoveAll(w.deps.Files.Trash); err != nil {
		t.Fatal(err)
	}
	w.tube.videos["a2"] = upload{title: "a", channel: "X", sound: "a"}
	w.playlist("One", "b", "c", "a2")
	w.sync(Options{})
	expect(t, "playlist", w.lines("Playlists/One"), []string{"X/b", "X/c", "X/a"})
	expect(t, "result", w.sync(Options{}), Result{})
}

func TestNewUploadBringsBackATrashedSong(t *testing.T) {
	w := newWorld(t)
	w.uploads("a", "b", "c")
	w.playlist("One", "a", "b", "c")
	w.sync(Options{})
	w.playlist("One", "b", "c")
	w.sync(Options{})
	w.tube.videos["a2"] = upload{title: "a", channel: "X", sound: "a"}
	w.playlist("One", "b", "c", "a2")
	w.sync(Options{})
	expect(t, "playlist", w.lines("Playlists/One"), []string{"X/b", "X/c", "X/a"})
	expect(t, "state", w.track("a").State, library.Active)
}

func TestDeletedFileThatReturns(t *testing.T) {
	w := newWorld(t)
	w.uploads("a", "b", "c")
	w.playlist("One", "a", "b", "c")
	w.sync(Options{})
	path := w.deps.Files.Abs("Library/X/a.opus")
	if err := os.Rename(path, path+".away"); err != nil {
		t.Fatal(err)
	}
	expect(t, "unwanted", len(w.sync(Options{}).Unwanted), 1)
	if err := os.Rename(path+".away", path); err != nil {
		t.Fatal(err)
	}
	expect(t, "restored", len(w.sync(Options{}).Restored), 1)
	expect(t, "playlist", w.lines("Playlists/One"), []string{"X/a", "X/b", "X/c"})
	expect(t, "downloads", len(w.tube.downloads), 3)
}

// editedBeforeSync changes the genre of a and deletes b, as a person would.
func editedBeforeSync(t *testing.T) *world {
	t.Helper()
	w := newWorld(t)
	w.uploads("a", "b", "c")
	w.playlist("One", "a", "b", "c")
	w.sync(Options{})
	file := w.file("X/a")
	file.Tags.Genres = []string{"Riddim"}
	if err := writeFake(w.deps.Files.Abs("Library/X/a.opus"), file); err != nil {
		t.Fatal(err)
	}
	w.delete("X/b")
	return w
}

func TestChangeRespectsChangesOnDisk(t *testing.T) {
	w := editedBeforeSync(t)
	rename := func(t *library.Track) { t.Title = "new" }
	if _, err := New(w.deps).Change(t.Context(), w.track("a").ID, rename); err != nil {
		t.Fatal(err)
	}
	expect(t, "genres", w.file("X/new").Tags.Genres, []string{"Riddim"})
	if _, err := New(w.deps).Change(t.Context(), w.track("b").ID, rename); !errors.Is(err, ErrNoFile) {
		t.Errorf("changing a deleted song: %v, want ErrNoFile", err)
	}
}

func TestCommandsStopWithoutTheLibrary(t *testing.T) {
	w := newWorld(t)
	w.uploads("a", "b", "c")
	w.playlist("One", "a", "b", "c")
	w.sync(Options{})
	if err := os.Rename(w.deps.Files.Root, w.deps.Files.Root+"-away"); err != nil {
		t.Fatal(err)
	}
	s, id := New(w.deps), w.track("a").ID
	_, upgrade := s.Upgrade(t.Context())
	_, untrack := s.Untrack(t.Context(), "One", library.TrashSongs)
	_, change := s.Change(t.Context(), id, func(*library.Track) {})
	for name, err := range map[string]error{
		"upgrade": upgrade, "untrack": untrack, "change": change,
		"restore": s.Restore(t.Context(), id), "resolve": s.Resolve(t.Context(), id, id+1, true),
	} {
		if !errors.Is(err, ErrLibraryMissing) {
			t.Errorf("%s: %v, want ErrLibraryMissing", name, err)
		}
	}
	if _, err := os.Stat(w.deps.Files.Root); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("a command created the missing library: %v", err)
	}
}

func TestWholeLibraryDeletedStops(t *testing.T) {
	w := newWorld(t)
	w.uploads("a", "b", "c")
	w.playlist("One", "a", "b", "c")
	w.sync(Options{})
	for _, song := range []string{"X/a", "X/b", "X/c"} {
		w.delete(song)
	}
	expect(t, "problems", problems(w.sync(Options{})), "missing")
}

func TestMergedDuplicatesCanStillBeSplit(t *testing.T) {
	w := newWorld(t)
	w.tube.videos["a"] = upload{title: "A", channel: "X", sound: "s"}
	w.tube.videos["b"] = upload{title: "B", channel: "X", sound: "s~12"}
	w.tube.videos["c"] = upload{title: "C", channel: "X", sound: "s~12"}
	w.playlist("One", "a", "b", "c")
	w.sync(Options{})
	a, b, c := w.track("a").ID, w.track("b").ID, w.track("c").ID
	s := New(w.deps)
	if err := s.Resolve(t.Context(), a, b, true); err != nil {
		t.Fatal(err)
	}
	expect(t, "playlist", w.lines("Playlists/One"), []string{"X/A"})
	if err := s.Resolve(t.Context(), b, c, false); !errors.Is(err, ErrNoPair) {
		t.Errorf("splitting two duplicates of a third song: %v, want ErrNoPair", err)
	}
	if err := s.Resolve(t.Context(), a, c, false); err != nil {
		t.Fatal(err)
	}
	expect(t, "playlist after split", w.lines("Playlists/One"), []string{"X/A", "X/C"})
}

func TestMergeIntoAlbumVersionKeepsDecisions(t *testing.T) {
	w := newWorld(t)
	w.tube.videos["clip"] = upload{title: "Song", channel: "X", sound: "s"}
	w.tube.videos["album"] = upload{title: "Song", channel: "X", album: "LP", sound: "s~12"}
	w.playlist("One", "clip", "album")
	w.sync(Options{})
	clip, album := w.track("clip"), w.track("album")
	s := New(w.deps)
	_, err := s.Change(t.Context(), clip.ID, func(t *library.Track) {
		t.Genres, t.GenreState = []string{"Riddim"}, library.GenreByPerson
		t.Title, t.Names = "My Song", library.NameByPerson
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Resolve(t.Context(), clip.ID, album.ID, true); err != nil {
		t.Fatal(err)
	}
	now := w.track("album")
	expect(t, "state", now.State, library.Active)
	expect(t, "genres", now.Genres, []string{"Riddim"})
	expect(t, "genre state", now.GenreState, library.GenreByPerson)
	expect(t, "title", now.Title, "My Song")
	expect(t, "added", now.AddedAt, clip.AddedAt)
	expect(t, "songs", w.songs(), []string{"X/My Song (2)"})
	expect(t, "genre tag", w.file("X/My Song (2)").Tags.Genres, []string{"Riddim"})
	expect(t, "result", w.sync(Options{}), Result{})
}

func TestSplitSongIsNotMatchedAfterItWasForgotten(t *testing.T) {
	w := newWorld(t)
	w.tube.videos["a"] = upload{title: "Song", channel: "X", sound: "s"}
	w.tube.videos["b"] = upload{title: "Instrumental", channel: "X", sound: "s~1"}
	w.uploads("c", "d")
	w.playlist("One", "a", "b", "c", "d")
	w.sync(Options{})
	if err := New(w.deps).Resolve(t.Context(), w.track("a").ID, w.track("b").ID, false); err != nil {
		t.Fatal(err)
	}
	w.playlist("One", "a", "c", "d")
	w.sync(Options{})
	w.clock = w.clock.AddDate(0, 0, 40)
	w.sync(Options{})
	w.playlist("One", "a", "b", "c", "d")
	got := w.sync(Options{})
	expect(t, "added", len(got.Added), 1)
	expect(t, "songs", w.lines("Playlists/One"), []string{"X/Song", "X/Instrumental", "X/c", "X/d"})
}

// deletingTube removes a file while a download runs.
type deletingTube struct {
	*fakeTube
	path string
}

func (d deletingTube) Download(ctx context.Context, v youtube.Video, f youtube.Format, dir string) (string, string, error) {
	_ = os.Remove(d.path)
	return d.fakeTube.Download(ctx, v, f, dir)
}

func TestSongDeletedWhileItsAlbumVersionDownloads(t *testing.T) {
	w := newWorld(t)
	w.uploads("a", "b")
	w.playlist("One", "a", "b")
	w.sync(Options{})
	w.tube.videos["album"] = upload{title: "a", channel: "X", album: "LP", sound: "a"}
	w.playlist("Two", "album")
	w.deps.YouTube = deletingTube{w.tube, w.deps.Files.Abs("Library/X/a.opus")}
	w.sync(Options{})
	expect(t, "songs", w.songs(), []string{"X/b"})
	expect(t, "state", w.track("a").State, library.Unwanted)
	w.deps.YouTube = w.tube
	expect(t, "result", w.sync(Options{}), Result{})
}

func TestRefusalStopsEveryRequest(t *testing.T) {
	w := newWorld(t)
	w.uploads("a", "b")
	w.playlist("One", "a")
	w.sync(Options{})
	w.playlist("One", "a", "b")
	w.playlist("Two", "b")
	w.tube.listErr["Two"] = youtube.ErrRefused
	expect(t, "problems", problems(w.sync(Options{})), "refused")
	expect(t, "downloads", w.tube.downloads, []string{"a"})
}

func TestUpgradeRespectsChangesOnDisk(t *testing.T) {
	w := editedBeforeSync(t)
	for _, id := range []string{"a", "b", "c"} {
		w.tube.videos[id] = upload{title: id, channel: "X", sound: id, bitrate: 256}
	}
	if _, err := New(w.deps).Upgrade(t.Context()); err != nil {
		t.Fatal(err)
	}
	expect(t, "genres", w.file("X/a").Tags.Genres, []string{"Riddim"})
	expect(t, "genre state", w.track("a").GenreState, library.GenreByPerson)
	expect(t, "songs", w.songs(), []string{"X/a", "X/c"})
}
