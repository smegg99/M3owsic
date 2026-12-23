// internal/audio/fingerprint.go

package audio

import (
	"context"
	"encoding/json"
	"fmt"
	"math/bits"
	"time"

	"github.com/smegg99/m3owsic/internal/library"
)

const (
	// fpcalc describes about 8 moments per second.
	maxOffset  = 240 // about 30 seconds, for videos with a longer intro
	minOverlap = 80  // about 10 seconds

	// Uploads of one recording differ by a few seconds of silence.
	sameLength = 15 * time.Second
)

// Fingerprint describes the sound of the first two minutes.
func (t Tools) Fingerprint(ctx context.Context, path string) ([]uint32, error) {
	print, _, err := t.fingerprint(ctx, path)
	return print, err
}

func (t Tools) fingerprint(ctx context.Context, path string) ([]uint32, time.Duration, error) {
	out, err := run(ctx, t.FPCalc, "-raw", "-json", "-length", "120", path)
	if err != nil {
		return nil, 0, err
	}
	var result struct {
		Duration    float64  `json:"duration"`
		Fingerprint []uint32 `json:"fingerprint"`
	}
	if err := json.Unmarshal(out, &result); err != nil {
		return nil, 0, fmt.Errorf("read fingerprint of %s: %w", path, err)
	}
	return result.Fingerprint, time.Duration(result.Duration * float64(time.Second)), nil
}

// Compare returns the best share of equal bits over all allowed offsets.
// Unrelated songs score about 0.5, and too little sound scores 0.
func Compare(a, b []uint32) float64 {
	best := 0.0
	for offset := -maxOffset; offset <= maxOffset; offset++ {
		x, y := skip(a, offset), skip(b, -offset)
		n := min(len(x), len(y))
		if n < minOverlap {
			continue
		}
		different := 0
		for i := range n {
			different += bits.OnesCount32(x[i] ^ y[i])
		}
		best = max(best, 1-float64(different)/float64(32*n))
	}
	return best
}

func skip(s []uint32, n int) []uint32 { return s[min(max(0, n), len(s)):] }

// Judge turns a score and two lengths into a verdict.
func Judge(score float64, a, b time.Duration, match, uncertain float64) library.Verdict {
	switch {
	case score < uncertain:
		return library.PairDifferent
	case score >= match && (a-b).Abs() <= sameLength:
		return library.PairSame
	default:
		// This includes an extended version, which can start exactly like the short one.
		return library.PairUncertain
	}
}
