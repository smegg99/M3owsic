// internal/audio/calibrate_test.go

package audio

import (
	"cmp"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"sync"
	"testing"
	"time"
)

// TestCalibrate prints the closest pairs of a real music folder, which it only
// reads: M3OWSIC_CALIBRATE=~/Music go test -run Calibrate -v ./internal/audio
func TestCalibrate(t *testing.T) {
	root := os.Getenv("M3OWSIC_CALIBRATE")
	if root == "" {
		t.Skip("M3OWSIC_CALIBRATE names no folder")
	}
	type song struct {
		name   string
		print  []uint32
		length time.Duration
	}
	var songs []song
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			songs = append(songs, song{name: path})
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}

	var wg sync.WaitGroup
	slots := make(chan struct{}, runtime.NumCPU())
	for i := range songs {
		wg.Go(func() {
			slots <- struct{}{}
			defer func() { <-slots }()
			// A file fpcalc cannot read scores 0 and drops out below.
			songs[i].print, songs[i].length, _ = tools.fingerprint(t.Context(), songs[i].name)
		})
	}
	wg.Wait()

	type pair struct {
		a, b  song
		score float64
	}
	pairs := make([][]pair, len(songs))
	for i := range songs {
		wg.Go(func() {
			slots <- struct{}{}
			defer func() { <-slots }()
			for j := i + 1; j < len(songs); j++ {
				if score := Compare(songs[i].print, songs[j].print); score > 0.6 {
					pairs[i] = append(pairs[i], pair{songs[i], songs[j], score})
				}
			}
		})
	}
	wg.Wait()

	all := slices.Concat(pairs...)
	slices.SortFunc(all, func(a, b pair) int { return cmp.Compare(b.score, a.score) })
	for _, p := range all[:min(25, len(all))] {
		t.Logf("%.3f  %v / %v  %s  |  %s", p.score, p.a.length.Round(time.Second), p.b.length.Round(time.Second),
			filepath.Base(p.a.name), filepath.Base(p.b.name))
	}
}
