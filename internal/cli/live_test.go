// internal/cli/live_test.go

package cli

import (
	"bytes"
	"errors"
	"image"
	"image/png"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/smegg99/m3owsic/internal/app"
	"github.com/smegg99/m3owsic/internal/library"
	"github.com/smegg99/m3owsic/internal/messages"
	"github.com/smegg99/m3owsic/internal/syncer"
	"github.com/smegg99/m3owsic/internal/tui"
)

// opened returns what the interface works with for a synced library of two songs.
func opened(t *testing.T) *live {
	t.Helper()
	path := configOf(synced(t))
	a, err := app.Open(t.Context(), path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = a.Close() })
	return newLive(&session{words: messages.Localizer("en"), configPath: path}, a, path)
}

func (l *live) loaded(t *testing.T) tui.Library {
	t.Helper()
	lib, err := l.Load(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	return lib
}

func TestLiveShowsTheLibrary(t *testing.T) {
	l := opened(t)
	lib := l.loaded(t)
	if len(lib.Songs) != 2 || lib.LastSync.IsZero() || len(lib.Models) != 2 {
		t.Errorf("songs = %d, last sync = %v, models = %v", len(lib.Songs), lib.LastSync, lib.Models)
	}
	if len(lib.Lists) == 0 || lib.Lists[0].Name != "Weeb" || len(lib.Lists[0].Songs) != 2 || lib.Lists[0].Fixed {
		t.Errorf("lists = %+v", lib.Lists)
	}
}

func TestLiveChangesTheLibrary(t *testing.T) {
	l := opened(t)
	ctx, song := t.Context(), l.loaded(t).Songs[0]
	for name, err := range map[string]error{
		"names":    l.SetNames(ctx, song.ID, "Me", "Mine"),
		"genres":   l.SetGenres(ctx, []library.TrackID{song.ID}, []string{"Polka"}),
		"save mix": l.SaveMix(ctx, "Calm", []library.Track{song}),
		"sync":     func() error { _, err := l.Sync(ctx, func(string, int, int) {}); return err }(),
	} {
		if err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
	lib := l.loaded(t)
	at := slices.IndexFunc(lib.Songs, func(s library.Track) bool { return s.ID == song.ID })
	if got := lib.Songs[at]; got.Artist != "Me" || got.Title != "Mine" || !slices.Equal(got.Genres, []string{"Polka"}) {
		t.Errorf("song = %+v", got)
	}
	mix := slices.IndexFunc(lib.Lists, func(list tui.List) bool { return list.Name == "Calm" })
	if mix < 0 || lib.Lists[mix].Fixed {
		t.Fatalf("lists = %+v", lib.Lists)
	}
	if _, err := l.RemoveList(ctx, lib.Lists[mix], library.KeepSongs); err != nil {
		t.Error(err)
	}
	if gone, err := l.RemoveList(ctx, lib.Lists[0], library.TrashSongs); err != nil || gone != 2 {
		t.Error(gone, err)
	}
	lib = l.loaded(t)
	if len(lib.Songs) != 0 || len(lib.Lists) != 1 || lib.Lists[0].Kind != tui.Trash {
		t.Fatalf("songs = %d, lists = %+v", len(lib.Songs), lib.Lists)
	}
	if err := l.Restore(ctx, song.ID); err != nil {
		t.Error(err)
	}
	name, songs, err := l.AddPlaylist(ctx, testLink)
	if err != nil || name != "Weeb" || songs != 3 || len(l.app().Config.Playlists) != 1 {
		t.Errorf("added %q with %d songs: %v, config = %v", name, songs, err, l.app().Config.Playlists)
	}
}

func TestLiveWaitsForTheBackgroundSync(t *testing.T) {
	l := opened(t)
	song := l.loaded(t).Songs[0]
	release, err := l.app().Lock()
	if err != nil {
		t.Fatal(err)
	}
	time.AfterFunc(100*time.Millisecond, release)
	if err := l.SetNames(t.Context(), song.ID, "Me", "Mine"); err != nil {
		t.Errorf("a short wait became an error: %v", err)
	}
}

// While a sync waits for YouTube, playlists can come and songs can change.
func TestLiveChangesDuringASync(t *testing.T) {
	l := opened(t)
	ctx, lib := t.Context(), l.loaded(t)
	if _, err := l.RemoveList(ctx, lib.Lists[0], library.KeepSongs); err != nil {
		t.Fatal(err)
	}
	err := l.app().Long(ctx, nil, func(s *syncer.Syncer) error {
		return s.Idle(ctx, func() {
			if _, songs, err := l.AddPlaylist(ctx, testLink); err != nil || songs != 3 {
				t.Errorf("added %d songs, %v", songs, err)
			}
			if err := l.SetNames(ctx, lib.Songs[0].ID, "Me", "Mine"); err != nil {
				t.Error(err)
			}
			if err := l.app().Long(ctx, nil, nil); !errors.Is(err, app.ErrBusy) {
				t.Errorf("a second sync: %v", err)
			}
			if release, err := l.app().Lock(); err != nil {
				t.Error(err)
			} else {
				release()
			}
		})
	})
	if err != nil {
		t.Error(err)
	}
	if release, err := l.app().Lock(); err != nil {
		t.Errorf("the library is still locked: %v", err)
	} else {
		release()
	}
	if lib = l.loaded(t); lib.Lists[0].Name != "Weeb" {
		t.Errorf("lists = %+v", lib.Lists)
	}
}

func TestLiveExplainsErrors(t *testing.T) {
	l := opened(t)
	_, _, err := l.AddPlaylist(t.Context(), "https://example.com")
	if err == nil {
		t.Fatal("a wrong link was accepted")
	}
	if got := l.Explain(err); got == "" || strings.Contains(got, "\n") {
		t.Errorf("explained as %q", got)
	}
	if got := l.Explain(errors.New("other")); got != "other" {
		t.Errorf("explained as %q", got)
	}
}

func TestInterfaceNeedsATerminal(t *testing.T) {
	out, _ := must(t)
	if !strings.Contains(out, "sync") {
		t.Errorf("without a terminal there is no help:\n%s", out)
	}
}

func TestLiveReadsWhileThePlaylistsChange(t *testing.T) {
	l := opened(t)
	weeb, done := l.loaded(t).Lists[0], make(chan error)
	go func() {
		_, err := l.RemoveList(t.Context(), weeb, library.KeepSongs)
		done <- err
	}()
	for {
		select {
		case err := <-done:
			if err != nil {
				t.Error(err)
			}
			return
		default: // the race detector watches
			l.loaded(t)
		}
	}
}

func TestLiveHasPlaylistCovers(t *testing.T) {
	l := opened(t)
	weeb := l.loaded(t).Lists[0]
	if picture, err := l.ListCover(t.Context(), weeb); err == nil {
		t.Errorf("a playlist without a cover has %v", picture.Bounds())
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_ = png.Encode(w, image.NewRGBA(image.Rect(0, 0, 64, 36)))
	}))
	defer server.Close()
	dir, _, _ := strings.Cut(os.Getenv("PATH"), ":")
	list, err := os.ReadFile(filepath.Join(dir, "list.json"))
	if err != nil {
		t.Fatal(err)
	}
	list = bytes.Replace(list, []byte("{"), []byte(`{"thumbnails": [{"url": "`+server.URL+`", "width": 64}], `), 1)
	if err := os.WriteFile(filepath.Join(dir, "list.json"), list, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := l.RemoveList(t.Context(), weeb, library.KeepSongs); err != nil {
		t.Fatal(err)
	}
	// The cover is there as soon as the playlist is, before the first sync.
	if _, _, err := l.AddPlaylist(t.Context(), testLink); err != nil {
		t.Fatal(err)
	}
	picture, err := l.ListCover(t.Context(), weeb)
	if err != nil || picture.Bounds().Dx() != 36 || picture.Bounds().Dy() != 36 {
		t.Errorf("cover = %v, %v", picture, err)
	}
}
