// internal/app/app_test.go

package app

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/smegg99/m3owsic/internal/library"
	"github.com/smegg99/m3owsic/internal/store"
)

func open(t *testing.T) *App {
	t.Helper()
	path := filepath.Join(os.Getenv("HOME"), "config.yaml")
	if err := os.WriteFile(path, []byte("library: ~/music\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	a, err := Open(t.Context(), path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = a.Close() })
	return a
}

func TestLockIsExclusive(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("XDG_DATA_HOME", "")
	first, second := open(t), open(t)
	release, err := first.Lock()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := second.Lock(); !errors.Is(err, ErrBusy) {
		t.Errorf("second lock: %v, want ErrBusy", err)
	}
	release()
	release, err = second.Lock()
	if err != nil {
		t.Fatalf("lock after release: %v", err)
	}
	release()
}

func TestFindTrack(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("XDG_DATA_HOME", "")
	a := open(t)
	err := a.Store.InTx(t.Context(), func(tx *store.Tx) error {
		for _, t := range []library.Track{
			{Artist: "Kanro", Title: "Flowers", State: library.Active},
			{Artist: "Kanro", Title: "Insomnia 1", State: library.Active},
			{Artist: "Geoxor", Title: "Galaxy", State: library.Trashed},
		} {
			t.Path, t.Names, t.GenreState = t.Title, library.NameFinal, library.GenreNone
			if err := tx.SaveTrack(&t); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	for query, want := range map[string]int{
		"kanro": 2, "flowers KANRO": 1, "1": 1, "3": 0, "galaxy": 0, "": 0, "kanro - flowers": 1,
	} {
		got, err := a.FindTrack(t.Context(), query, library.Active)
		if err != nil || len(got) != want {
			t.Errorf("FindTrack(%q) = %d tracks, %v, want %d", query, len(got), err, want)
		}
	}
	if got, _ := a.FindTrack(t.Context(), "1", library.Active); len(got) != 1 || got[0].Title != "Flowers" {
		t.Errorf("a number is not read as an ID first: %+v", got)
	}
}
