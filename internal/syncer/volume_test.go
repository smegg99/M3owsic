// internal/syncer/volume_test.go

package syncer

import (
	"context"
	"errors"
	"os"
	"testing"

	"github.com/smegg99/m3owsic/internal/library"
	"github.com/smegg99/m3owsic/internal/store"
)

// loudWorld has a loud song, a quiet one and one in another format.
func loudWorld(t *testing.T) *world {
	w := newWorld(t)
	w.uploads("a", "b")
	w.tube.videos["a"] = upload{title: "a", channel: "X", sound: "a!-6.5"}
	w.playlist("One", "a", "b")
	return w
}

func (w *world) gains() []float64 {
	return []float64{w.track("a").Gain, w.file("X/a").Tags.Gain, w.track("b").Gain, w.file("X/b").Tags.Gain}
}

func (w *world) level() (songs int, failed []Failure) {
	w.t.Helper()
	songs, failed, err := New(w.deps).Level(w.t.Context())
	if err != nil {
		w.t.Fatal(err)
	}
	return songs, failed
}

func TestVolumeStaysWithoutALevel(t *testing.T) {
	w := loudWorld(t)
	w.sync(Options{})
	expect(t, "gains", w.gains(), []float64{0, 0, 0, 0})
	expect(t, "loudness", w.track("a").Loudness, 0.0)
}

func TestNewSongsGetTheLevel(t *testing.T) {
	w := loudWorld(t)
	w.deps.Config.Volume.Level, w.deps.Config.Volume.Balanced = "balanced", -14
	heard := &steps{}
	w.deps.Progress = heard
	w.sync(Options{})
	expect(t, "gains", w.gains(), []float64{-7.5, -7.5, 6, 6})
	expect(t, "steps", heard.kinds, []Work{Downloading})
	expect(t, "second sync", w.sync(Options{}), Result{})
}

func TestLevelChangesTheWholeLibrary(t *testing.T) {
	w := loudWorld(t)
	w.sync(Options{})
	size, before := w.track("a").Size, w.track("a").ModTime

	w.deps.Config.Volume.Level, w.deps.Config.Volume.Balanced, w.deps.Config.Volume.Loud = "balanced", -14, -11
	songs, failed := w.level()
	expect(t, "changed", []int{songs, len(failed)}, []int{2, 0})
	expect(t, "gains", w.gains(), []float64{-7.5, -7.5, 6, 6})
	songs, _ = w.level()
	expect(t, "changed again", songs, 0)
	if size == w.track("a").Size && before.Equal(w.track("a").ModTime) {
		t.Error("the new state of the file was not saved")
	}
	expect(t, "a sync sees no edits", w.sync(Options{}), Result{})
	expect(t, "names", w.track("a").Names, library.NameFinal)

	w.deps.Config.Volume.Level = "loud"
	w.level()
	expect(t, "louder", w.gains(), []float64{-4.5, -4.5, 9, 9})

	w.deps.Config.Volume.Level = "off"
	songs, _ = w.level()
	expect(t, "changed by off", songs, 2)
	expect(t, "off", w.gains(), []float64{0, 0, 0, 0})
}

func TestLevelOfAnotherFormat(t *testing.T) {
	w := loudWorld(t)
	w.sync(Options{})
	song := w.track("a")
	song.Codec = "aac" // its gain is a tag, so the file is written again
	w.tx(func(tx *store.Tx) error { return tx.SaveTrack(&song) })
	w.deps.Config.Volume.Level, w.deps.Config.Volume.Quiet = "quiet", -18
	w.level()
	expect(t, "gains", w.gains(), []float64{-11.5, -11.5, 2, 2})
}

// mutedAudio cannot measure one song.
type mutedAudio struct{ fakeAudio }

func (m mutedAudio) Loudness(ctx context.Context, path string) (loudness, peak float64, err error) {
	if file, err := readFake(path); err != nil || file.Sound == "a!-6.5" {
		return 0, 0, errors.New("cannot listen")
	}
	return m.fakeAudio.Loudness(ctx, path)
}

func TestLevelTriesAFailedSongAgain(t *testing.T) {
	w := loudWorld(t)
	w.deps.Audio = mutedAudio{}
	w.deps.Config.Volume.Level, w.deps.Config.Volume.Balanced = "balanced", -14
	expect(t, "added", len(w.sync(Options{}).Added), 2)
	expect(t, "gains", w.gains(), []float64{0, 0, 6, 6})
	songs, failed := w.level()
	expect(t, "failed", []int{songs, len(failed)}, []int{0, 1})
	w.deps.Audio = fakeAudio{}
	songs, failed = w.level()
	expect(t, "repaired", []int{songs, len(failed)}, []int{1, 0})
	expect(t, "gains", w.gains(), []float64{-7.5, -7.5, 6, 6})
}

func TestLevelLeavesAFileThatChanged(t *testing.T) {
	w := loudWorld(t)
	w.sync(Options{})
	w.deps.Config.Volume.Level, w.deps.Config.Volume.Balanced = "balanced", -14
	path := w.deps.Files.Abs(w.track("a").Path)
	// A person edits a song while the others are measured.
	w.deps.Idle = func(_ context.Context, wait func()) error {
		wait()
		file, err := readFake(path)
		if err != nil {
			return err
		}
		file.Tags.Title = "mine, a much longer title"
		return writeFake(path, file)
	}
	w.level()
	w.deps.Idle = nil
	w.sync(Options{})
	expect(t, "title", w.track("a").Title, "mine, a much longer title")
	expect(t, "gain", w.track("a").Gain, -7.5)
	if _, err := os.Stat(w.deps.Files.Abs(w.track("a").Path)); err != nil {
		t.Error(err)
	}
}
