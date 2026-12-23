// internal/audio/volume_test.go

package audio

import (
	"math"
	"os"
	"path/filepath"
	"testing"
)

// tone writes a sine that is this many dB below full scale.
func tone(t *testing.T, name, codec string) string {
	t.Helper()
	return generate(t, name, "-f", "lavfi", "-i", "sine=f=1000:d=3:r=48000", "-af", "volume=-6dB", "-ac", "2", "-c:a", codec)
}

func loudness(t *testing.T, path string) float64 {
	t.Helper()
	got, _, err := tools.Loudness(t.Context(), path)
	if err != nil {
		t.Fatal(err)
	}
	return got
}

// heard is the loudness for a player that applies the gain in the header.
func heard(t *testing.T, path string) float64 {
	t.Helper()
	wav := filepath.Join(t.TempDir(), "heard.wav")
	if err := tools.ffmpeg(t.Context(), "-i", path, "-map", "0:a:0", wav); err != nil {
		t.Fatal(err)
	}
	return loudness(t, wav)
}

func near(a, b float64) bool { return math.Abs(a-b) <= 0.3 }

func TestSetGainChangesOnlyTheVolume(t *testing.T) {
	path := tone(t, "a.opus", "libopus")
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	loud := loudness(t, path)
	if !near(heard(t, path), loud) {
		t.Fatalf("measured %.1f, heard %.1f", loud, heard(t, path))
	}
	if err := tools.SetGain(path, -7.5); err != nil {
		t.Fatal(err)
	}
	if got := heard(t, path); !near(got, loud-7.5) {
		t.Errorf("heard %.1f, want %.1f", got, loud-7.5)
	}
	if got := loudness(t, path); !near(got, loud) {
		t.Errorf("measured %.1f with a gain, want %.1f as without", got, loud)
	}
	if tags, err := tools.ReadTags(path); err != nil || tags.Gain != -7.5 {
		t.Errorf("gain = %v, %v", tags.Gain, err)
	}
	if err := tools.SetGain(path, 0); err != nil {
		t.Fatal(err)
	}
	if after, err := os.ReadFile(path); err != nil || string(after) != string(before) {
		t.Errorf("the file is not as it was: %v", err)
	}
}

func TestSetGainRefusesOtherFiles(t *testing.T) {
	for name, body := range map[string]string{"empty": "", "text": "this is not a song at all, only a few words", "cut": "OggS\x00\x02"} {
		path := filepath.Join(t.TempDir(), "a.opus")
		if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := tools.SetGain(path, -3); err == nil {
			t.Errorf("%s: no error", name)
		}
		if after, err := os.ReadFile(path); err != nil || string(after) != body {
			t.Errorf("%s: the file changed: %v", name, err)
		}
	}
}

func TestConvertAppliesTheGainOnce(t *testing.T) {
	for _, tc := range []struct{ in, codec, out string }{
		{"in.opus", "libopus", "mp3"}, {"in.opus", "libopus", "opus"}, {"in.m4a", "aac", "mp3"}, {"in.m4a", "aac", "opus"},
	} {
		in := tone(t, tc.in, tc.codec)
		cover := generate(t, "cover.jpg", "-f", "lavfi", "-i", "color=red:s=72x72", "-frames:v", "1")
		image, err := os.ReadFile(cover)
		if err != nil {
			t.Fatal(err)
		}
		if err := tools.WriteTags(in, Tags{Title: "x", Gain: -6}, image); err != nil {
			t.Fatal(err)
		}
		out := filepath.Join(t.TempDir(), "out"+Extension(tc.out))
		if err := tools.Convert(t.Context(), in, out, tc.out, "192k"); err != nil {
			t.Fatal(err)
		}
		tags, err := tools.ReadTags(out)
		if err != nil {
			t.Fatal(err)
		}
		total := heard(t, out)
		if tc.out != "opus" { // a player adds the gain of the tag
			total += tags.Gain
		}
		if want := loudness(t, in) - 6; !near(total, want) {
			t.Errorf("%s to %s: %.1f with a gain of %.1f in the tags, want %.1f", tc.in, tc.out, total, tags.Gain, want)
		}
	}
}

func TestLoudnessOfSilence(t *testing.T) {
	path := generate(t, "a.opus", "-f", "lavfi", "-i", "anullsrc=d=2", "-c:a", "libopus")
	loud, peak, err := tools.Loudness(t.Context(), path)
	if err != nil || math.IsInf(peak, 0) {
		t.Fatalf("loudness %v, peak %v, %v", loud, peak, err)
	}
	if got := Gain(loud, peak, -14); got != 0 {
		t.Errorf("gain of silence = %v", got)
	}
}

func TestGain(t *testing.T) {
	for _, tc := range []struct {
		name                 string
		loudness, peak, want float64
	}{
		{"a loud song gets quieter", -6.5, 1.2, -7.5},
		{"a quiet song gets louder", -20, -12, 6},
		{"but never distorts", -20, -4, 3},
		{"and keeps its volume without room", -16, 0.3, 0},
		{"it is right already", -14, -1, 0},
	} {
		if got := Gain(tc.loudness, tc.peak, -14); got != tc.want {
			t.Errorf("%s: %v, want %v", tc.name, got, tc.want)
		}
	}
}
