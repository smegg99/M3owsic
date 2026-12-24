// internal/syncer/download_test.go

package syncer

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/smegg99/m3owsic/internal/library"
	"github.com/smegg99/m3owsic/internal/store"
	"github.com/smegg99/m3owsic/internal/youtube"
)

func expect(t *testing.T, what string, got, want any) {
	t.Helper()
	if !reflect.DeepEqual(got, want) {
		t.Errorf("%s = %#v, want %#v", what, got, want)
	}
}

func TestSecondSyncDoesNothing(t *testing.T) {
	w := newWorld(t)
	w.tube.videos["a"] = upload{title: "Kanro - Insomnia", channel: "Kanro", sound: "insomnia"}
	w.playlist("Weeb", "a")
	first := w.sync(Options{})
	expect(t, "added", len(first.Added), 1)
	expect(t, "songs", w.songs(), []string{"Kanro/Insomnia"})
	expect(t, "playlist", w.lines("Playlists/Weeb"), []string{"Kanro/Insomnia"})
	expect(t, "URL tag", w.file("Kanro/Insomnia").Tags.URL, "https://www.youtube.com/watch?v=a")

	before := modTimes(t, w.deps.Files.Root)
	second := w.sync(Options{})
	expect(t, "downloads", w.tube.downloads, []string{"a"})
	expect(t, "second result", second, Result{})
	expect(t, "modification times", modTimes(t, w.deps.Files.Root), before)
}

func modTimes(t *testing.T, root string) map[string]int64 {
	t.Helper()
	times := map[string]int64{}
	err := filepath.WalkDir(root, func(path string, _ os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		info, err := os.Stat(path)
		if err == nil {
			times[path] = info.ModTime().UnixNano()
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return times
}

func TestSameSongTwoUploads(t *testing.T) {
	w := newWorld(t)
	w.tube.videos["a"] = upload{title: "Kanro - Flowers", channel: "Kanro", sound: "flowers"}
	w.tube.videos["b"] = upload{title: "Flowers", channel: "Promo", sound: "flowers"}
	w.playlist("One", "a")
	w.playlist("Two", "b")
	got := w.sync(Options{})
	expect(t, "duplicates", len(got.Duplicates), 1)
	expect(t, "songs", w.songs(), []string{"Kanro/Flowers"})
	expect(t, "first playlist", w.lines("Playlists/One"), []string{"Kanro/Flowers"})
	expect(t, "second playlist", w.lines("Playlists/Two"), []string{"Kanro/Flowers"})
	dropped := w.track("b")
	expect(t, "state", dropped.State, library.Duplicate)
	expect(t, "duplicate of", dropped.DuplicateOf, w.track("a").ID)
	expect(t, "kept in trash", w.deps.Files.InTrash(dropped), true)

	w.sync(Options{})
	expect(t, "downloads", w.tube.downloads, []string{"a", "b"})
}

func TestAlbumVersionWins(t *testing.T) {
	w := newWorld(t)
	w.tube.videos["clip"] = upload{title: "Kanro - Flowers", channel: "Kanro", sound: "flowers"}
	w.playlist("One", "clip")
	w.sync(Options{})
	old := w.track("clip")
	old.Genres, old.GenreState = []string{"Riddim"}, library.GenreByPerson
	old.Title, old.Names = "My Flowers", library.NameByPerson
	w.tx(func(tx *store.Tx) error { return tx.SaveTrack(&old) })

	w.tube.videos["album"] = upload{title: "Flowers", channel: "Kanro", album: "Garden", sound: "flowers~1", bitrate: 150}
	w.playlist("Two", "album")
	w.sync(Options{})
	now := w.track("album")
	expect(t, "track", now.ID, old.ID)
	expect(t, "genres", now.Genres, []string{"Riddim"})
	expect(t, "title", now.Title, "My Flowers")
	expect(t, "album", now.Album, "Garden")
	expect(t, "added", now.AddedAt, old.AddedAt)
	expect(t, "bitrate", now.Bitrate, 150)
	expect(t, "sound", w.file("Kanro/Flowers").Sound, "flowers~1")
	expect(t, "genre tag", w.file("Kanro/Flowers").Tags.Genres, []string{"Riddim"})
	expect(t, "clip", w.track("clip").State, library.Duplicate)
	expect(t, "clip in trash", w.deps.Files.InTrash(w.track("clip")), true)
	expect(t, "first playlist", w.lines("Playlists/One"), []string{"Kanro/Flowers"})

	w.sync(Options{})
	expect(t, "downloads", w.tube.downloads, []string{"clip", "album"})
}

func TestPremiumCopyWins(t *testing.T) {
	w := newWorld(t)
	w.tube.videos["low"] = upload{title: "Flowers", channel: "Kanro", album: "Garden", sound: "flowers"}
	w.tube.videos["high"] = upload{title: "Flowers again", channel: "Kanro", sound: "flowers~1", bitrate: 258}
	w.tube.videos["album"] = upload{title: "Flowers", channel: "Kanro", album: "Other", sound: "flowers~2"}
	w.playlist("One", "low", "high", "album")
	w.sync(Options{})
	expect(t, "songs", w.songs(), []string{"Kanro/Flowers"})
	kept := w.track("high")
	expect(t, "state", kept.State, library.Active)
	expect(t, "bitrate", kept.Bitrate, 258)
	expect(t, "album", kept.Album, "Garden")
	expect(t, "sound", w.file("Kanro/Flowers").Sound, "flowers~1")
	for _, id := range []string{"low", "album"} {
		expect(t, id, w.track(id).State, library.Duplicate)
	}
}

func TestMergeKeepsThePremiumCopy(t *testing.T) {
	w := newWorld(t)
	w.tube.videos["low"] = upload{title: "Low", channel: "X", album: "Garden", sound: "s"}
	w.tube.videos["high"] = upload{title: "High", channel: "X", sound: "s~12", bitrate: 258}
	w.playlist("One", "low", "high")
	w.sync(Options{})
	if err := New(w.deps).Resolve(t.Context(), w.track("low").ID, w.track("high").ID, true); err != nil {
		t.Fatal(err)
	}
	expect(t, "songs", w.songs(), []string{"X/High"})
}

func TestUncertainKeepsBoth(t *testing.T) {
	w := newWorld(t)
	w.tube.videos["a"] = upload{title: "Galaxy", channel: "Geoxor", sound: "galaxy"}
	w.tube.videos["b"] = upload{title: "Galaxy", channel: "Geoxor", sound: "galaxy~12"}
	w.playlist("One", "a", "b")
	w.sync(Options{})
	expect(t, "songs", w.songs(), []string{"Geoxor/Galaxy (2)", "Geoxor/Galaxy"})
	w.tx(func(tx *store.Tx) error {
		pairs, err := tx.Pairs()
		if len(pairs) != 1 || pairs[0].Verdict != library.PairUncertain {
			t.Errorf("pairs = %+v, want one uncertain pair", pairs)
		}
		return err
	})
}

func TestOneBadVideoDoesNotStopSync(t *testing.T) {
	w := newWorld(t)
	w.tube.videos["old"] = upload{title: "Old", channel: "X", sound: "old", err: youtube.ErrVideo}
	w.tube.videos["live"] = upload{title: "Radio", channel: "X", sound: "radio", live: true}
	w.tube.videos["net"] = upload{title: "Net", channel: "X", sound: "net", err: errors.New("timeout")}
	w.tube.videos["a"] = upload{title: "Song", channel: "X", sound: "song"}
	w.playlist("One", "old", "live", "net", "a")
	got := w.sync(Options{})
	expect(t, "added", len(got.Added), 1)
	expect(t, "failed", len(got.Failed), 3)

	w.tube.videos["net"] = upload{title: "Net", channel: "X", sound: "net"}
	got = w.sync(Options{})
	expect(t, "added later", len(got.Added), 1)
	expect(t, "playlist order", w.lines("Playlists/One"), []string{"X/Net", "X/Song"})
}

func TestSameVideoTwiceInPlaylist(t *testing.T) {
	w := newWorld(t)
	w.tube.videos["a"] = upload{title: "Song", channel: "X", sound: "song"}
	w.playlist("One", "a", "a")
	w.sync(Options{})
	expect(t, "downloads", w.tube.downloads, []string{"a"})
	expect(t, "playlist", w.lines("Playlists/One"), []string{"X/Song"})
}

func TestTwoUploadsInOnePlaylistPlayOnce(t *testing.T) {
	w := newWorld(t)
	w.tube.videos["a"] = upload{title: "Kanro - Flowers", channel: "Kanro", sound: "flowers"}
	w.tube.videos["b"] = upload{title: "Flowers", channel: "Promo", sound: "flowers"}
	w.tube.videos["c"] = upload{title: "Song", channel: "X", sound: "song"}
	w.playlist("One", "a", "c", "b")
	w.sync(Options{})
	expect(t, "playlist", w.lines("Playlists/One"), []string{"Kanro/Flowers", "X/Song"})
}

func TestRefusedStopsDownloads(t *testing.T) {
	w := newWorld(t)
	w.tube.videos["a"] = upload{title: "A", channel: "X", sound: "a"}
	w.tube.videos["b"] = upload{title: "B", channel: "X", sound: "b", err: youtube.ErrRefused}
	w.tube.videos["c"] = upload{title: "C", channel: "X", sound: "c"}
	w.playlist("One", "a", "b", "c")
	got := w.sync(Options{})
	expect(t, "problems", problems(got), "refused")
	expect(t, "downloads", w.tube.downloads, []string{"a"})
	expect(t, "playlist", w.lines("Playlists/One"), []string{"X/A"})
}

func TestRepeatedFailuresStopDownloads(t *testing.T) {
	w := newWorld(t)
	var ids []string
	for _, id := range []string{"a", "b", "c", "d", "e", "f", "g"} {
		w.tube.videos[id] = upload{title: id, channel: "X", sound: id, err: errors.New("timeout")}
		ids = append(ids, id)
	}
	w.playlist("One", ids...)
	got := w.sync(Options{})
	expect(t, "failed", len(got.Failed), 5)
	expect(t, "problems", problems(got), "downloads")
}

func TestLowDiskStops(t *testing.T) {
	w := newWorld(t)
	w.free = 4 << 30
	w.tube.videos["a"] = upload{title: "A", channel: "X", sound: "a"}
	w.playlist("One", "a")
	got := w.sync(Options{})
	expect(t, "problems", problems(got), "disk")
	expect(t, "downloads", len(w.tube.downloads), 0)
}

func TestFileOfTheUserIsNeverReplaced(t *testing.T) {
	w := newWorld(t)
	path := w.deps.Files.Abs("Library/X/A.opus")
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("mine"), 0o644); err != nil {
		t.Fatal(err)
	}
	w.tube.videos["a"] = upload{title: "A", channel: "X", sound: "a"}
	w.playlist("One", "a")
	w.sync(Options{})
	if body, err := os.ReadFile(path); err != nil || string(body) != "mine" {
		t.Errorf("the user's file = %q, %v", body, err)
	}
	expect(t, "playlist", w.lines("Playlists/One"), []string{"X/A (2)"})
}

type brokenClassifier struct{}

func (brokenClassifier) Names(context.Context, []library.Track, func(done, total int)) ([]library.Track, error) {
	return nil, errors.New("no access")
}

func (brokenClassifier) Kinds(context.Context, []library.Track, func(done, total int)) ([]library.Track, error) {
	return nil, errors.New("no access")
}

func (brokenClassifier) Genres(context.Context, []library.Track, func(done, total int)) ([]library.Track, error) {
	return nil, errors.New("no access")
}

func TestClassifierFailureStillDownloads(t *testing.T) {
	w := newWorld(t)
	w.deps.Classifier = brokenClassifier{}
	w.tube.videos["a"] = upload{title: "A", channel: "X", sound: "a"}
	w.playlist("One", "a")
	got := w.sync(Options{})
	expect(t, "added", len(got.Added), 1)
	expect(t, "problems", problems(got), "claude")
}

func TestCancelledSyncReturnsTheReason(t *testing.T) {
	w := newWorld(t)
	w.tube.videos["a"] = upload{title: "A", channel: "X", sound: "a"}
	w.playlist("One", "a")
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := New(w.deps).Sync(ctx, Options{}); !errors.Is(err, context.Canceled) {
		t.Errorf("error = %v, want context.Canceled", err)
	}
}

// unsureClassifier cannot decide about any song.
type unsureClassifier struct{}

func (unsureClassifier) Names(context.Context, []library.Track, func(done, total int)) ([]library.Track, error) {
	return nil, nil
}

func (unsureClassifier) Kinds(context.Context, []library.Track, func(done, total int)) ([]library.Track, error) {
	return nil, nil
}

func (unsureClassifier) Genres(_ context.Context, tracks []library.Track, _ func(done, total int)) ([]library.Track, error) {
	for i := range tracks {
		tracks[i].GenreState = library.GenreReview
	}
	return tracks, nil
}

func TestSongsToReviewAreAProblem(t *testing.T) {
	w := newWorld(t)
	w.uploads("a", "b")
	w.playlist("One", "a", "b")
	w.deps.Classifier = unsureClassifier{}
	r := w.sync(Options{})
	if len(r.Problems) != 1 || r.Problems[0] != (store.Problem{Kind: ProblemReview, Detail: "2"}) {
		t.Errorf("problems = %+v", r.Problems)
	}
	w.deps.Classifier = brokenClassifier{}
	expect(t, "problems without Claude", problems(w.sync(Options{})), "claude,review")
}

// signedIn is a world whose user has Premium.
func signedIn(t *testing.T, songs ...string) *world {
	w := newWorld(t)
	w.deps.Config.Premium.Cookies, w.deps.Config.Download.Parallel = "cookies.txt", 3
	w.uploads(songs...)
	w.playlist("One", songs...)
	return w
}

func TestPremiumLoadsSeveralSongsAtOnce(t *testing.T) {
	w := signedIn(t, "a", "b", "c", "d", "e", "f", "g")
	w.deps.Sleep = func(context.Context, time.Duration) error {
		t.Error("a pause with Premium")
		return nil
	}
	// The first song ends last, and only after two others were loaded beside it.
	first := make(chan int)
	w.tube.waits = map[string]chan int{"a": first, "b": make(chan int), "c": make(chan int)}
	close(w.tube.waits["b"])
	close(w.tube.waits["c"])
	go func() {
		for {
			w.tube.mu.Lock()
			started := len(w.tube.downloads)
			w.tube.mu.Unlock()
			if started == 3 {
				close(first)
				return
			}
			time.Sleep(time.Millisecond)
		}
	}()
	r := w.sync(Options{})
	var added []string
	for _, song := range r.Added {
		added = append(added, song.Title)
	}
	expect(t, "added in the order of the playlist", added, []string{"a", "b", "c", "d", "e", "f", "g"})
	if w.tube.max > 3 {
		t.Errorf("%d downloads at once", w.tube.max)
	}
}

func TestWithoutPremiumOneSongAtATime(t *testing.T) {
	w := signedIn(t, "a", "b", "c")
	w.deps.Config.Premium.Cookies = ""
	pauses := 0
	w.deps.Sleep = func(context.Context, time.Duration) error {
		pauses++
		return nil
	}
	w.sync(Options{})
	expect(t, "pauses", pauses, 2)
	expect(t, "downloads at once", w.tube.max, 1)
}

func TestDownloadsStopWithoutPremium(t *testing.T) {
	w := signedIn(t, "a", "b", "c", "d", "e", "f")
	w.tube.videos["b"] = upload{title: "b", channel: "X", err: youtube.ErrNoPremium}
	w.tube.waits = map[string]chan int{"c": make(chan int), "d": make(chan int)} // never end by themselves
	expect(t, "problems", problems(w.sync(Options{})), "premium")
	expect(t, "songs", w.songs(), []string{"X/a"})
	if left, err := os.ReadDir(w.deps.Work); err != nil || len(left) != 0 {
		t.Errorf("left in the work folder: %v, %v", left, err)
	}
	w.uploads("b")
	w.tube.waits = nil
	expect(t, "problems", problems(w.sync(Options{})), "")
	expect(t, "songs", len(w.songs()), 6)
}

func TestLostVideosAreTriedLessOften(t *testing.T) {
	w := newWorld(t)
	w.uploads("a", "lost")
	w.playlist("One", "a", "lost")
	w.tube.videos["lost"] = upload{title: "Lost", channel: "X", err: youtube.ErrVideo}
	for range knownBroken {
		expect(t, "failed", len(w.sync(Options{}).Failed), 1)
	}
	expect(t, "right after", len(w.sync(Options{}).Failed), 0)
	w.clock = w.clock.Add(25 * time.Hour)
	failed := w.sync(Options{}).Failed
	if len(failed) != 1 || failed[0].Title != "X - Lost" {
		t.Errorf("a day later = %+v, want one song with its name", failed)
	}
	w.clock = w.clock.Add(25 * time.Hour)
	expect(t, "the wait grows", len(w.sync(Options{}).Failed), 0)
	w.uploads("lost")
	w.clock = w.clock.Add(7 * 24 * time.Hour)
	expect(t, "back on YouTube", len(w.sync(Options{}).Added), 1)
}

// counting is a classifier that says how far it is.
type counting struct{ unsureClassifier }

func (c counting) Genres(ctx context.Context, tracks []library.Track, heard func(done, total int)) ([]library.Track, error) {
	heard(0, len(tracks))
	heard(len(tracks), len(tracks))
	return c.unsureClassifier.Genres(ctx, tracks, heard)
}

func TestAskingAndSavingAreCounted(t *testing.T) {
	w := newWorld(t)
	w.uploads("a", "b")
	w.playlist("One", "a", "b")
	w.deps.Classifier = counting{}
	p := &steps{}
	w.deps.Progress = p
	w.sync(Options{})
	expect(t, "steps", p.kinds, []Work{Downloading, Asking, Saving})
	expect(t, "songs in all steps", p.done, 6)
}
