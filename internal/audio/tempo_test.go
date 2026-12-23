// internal/audio/tempo_test.go

package audio

import (
	"fmt"
	"testing"
	"time"
)

func TestTempo(t *testing.T) {
	for name, tc := range map[string]struct {
		sound string
		want  int
	}{
		"100":     {clicks(100), 100},
		"128":     {clicks(128), 128},
		"150":     {clicks(150), 150},
		"silence": {"anullsrc=r=48000:d=40", 0},
		"noise":   {"anoisesrc=d=40:seed=1", 0},
		"short":   {"sine=d=1", 0},
	} {
		t.Run(name, func(t *testing.T) {
			path := generate(t, "a.opus", "-f", "lavfi", "-i", tc.sound, "-c:a", "libopus")
			if got, err := tools.Tempo(t.Context(), path, 40*time.Second); err != nil || got != tc.want {
				t.Errorf("tempo = %d, %v, want %d", got, err, tc.want)
			}
		})
	}
	if _, err := tools.Tempo(t.Context(), "missing.opus", time.Minute); err == nil {
		t.Error("a missing file has a tempo")
	}
}

// clicks is a short tone on every beat.
func clicks(bpm int) string {
	return fmt.Sprintf("aevalsrc=sin(2*PI*220*t)*exp(-30*mod(t\\,60/%d)):d=40", bpm)
}
