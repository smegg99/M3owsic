// internal/audio/audio_test.go

package audio

import (
	"math/rand/v2"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/smegg99/m3owsic/internal/library"
)

var tools = Tools{FFmpeg: "ffmpeg", FPCalc: "fpcalc"}

func need(t *testing.T, programs ...string) {
	t.Helper()
	for _, program := range programs {
		if _, err := exec.LookPath(program); err != nil {
			t.Skipf("%s is not installed", program)
		}
	}
}

// generate writes a short file made by ffmpeg from the given arguments.
func generate(t *testing.T, name string, args ...string) string {
	t.Helper()
	need(t, "ffmpeg", "ffprobe")
	path := filepath.Join(t.TempDir(), name)
	out, err := exec.CommandContext(t.Context(), "ffmpeg", append(append([]string{"-v", "error"}, args...), path)...).CombinedOutput()
	if err != nil {
		t.Fatalf("ffmpeg: %v\n%s", err, out)
	}
	return path
}

func probe(t *testing.T, path, entries string) string {
	t.Helper()
	out, err := exec.CommandContext(t.Context(), "ffprobe", "-v", "error", "-show_entries", entries, "-of", "csv=p=0", path).Output()
	if err != nil {
		t.Fatalf("ffprobe %s: %v", path, err)
	}
	return strings.TrimSpace(string(out))
}

func TestTagsRoundTrip(t *testing.T) {
	cover := generate(t, "cover.jpg", "-f", "lavfi", "-i", "color=red:s=720x720", "-frames:v", "1")
	image, err := os.ReadFile(cover)
	if err != nil {
		t.Fatal(err)
	}
	want := Tags{
		Artist: "Żółw", Title: "Mizu!", Album: "水", Released: "2020-07-15", URL: "https://www.youtube.com/watch?v=x",
		Mood: "dark", Genres: []string{"Riddim", "Dubstep"}, Energy: 3, Tempo: 128, Gain: -7.5,
	}
	for name, codec := range map[string]string{"a.opus": "libopus", "a.m4a": "aac", "a.mp3": "libmp3lame"} {
		t.Run(name, func(t *testing.T) {
			path := generate(t, name, "-f", "lavfi", "-i", "sine=d=1", "-metadata", "comment=junk", "-c:a", codec)
			if err := tools.WriteTags(path, want, image); err != nil {
				t.Fatal(err)
			}
			// A second write without a cover must keep the first one.
			if err := tools.WriteTags(path, want, nil); err != nil {
				t.Fatal(err)
			}
			got, err := tools.ReadTags(path)
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(got, want) {
				t.Errorf("tags = %+v\nwant   %+v", got, want)
			}
			if size := probe(t, path, "stream=width,height"); !strings.Contains(size, "720,720") {
				t.Errorf("cover size = %q, want 720,720", size)
			}
		})
	}
}

func TestRemuxCopiesOnlyTheAudio(t *testing.T) {
	in := generate(t, "in.webm", "-f", "lavfi", "-i", "sine=d=1", "-f", "lavfi", "-i", "color=red:s=64x64:d=1", "-c:a", "libopus", "-c:v", "libvpx")
	out := filepath.Join(t.TempDir(), "out.opus")
	if err := tools.Remux(t.Context(), in, out); err != nil {
		t.Fatal(err)
	}
	if got := probe(t, out, "stream=codec_name"); got != "opus" {
		t.Errorf("streams = %q, want only opus", got)
	}
}

func TestConvert(t *testing.T) {
	in := generate(t, "in.opus", "-f", "lavfi", "-i", "sine=d=1", "-c:a", "libopus")
	for format, codec := range map[string]string{"mp3": "mp3", "aac": "aac", "opus": "opus"} {
		out := filepath.Join(t.TempDir(), "out"+Extension(format))
		if err := tools.Convert(t.Context(), in, out, format, "192k"); err != nil {
			t.Fatal(err)
		}
		if got := probe(t, out, "stream=codec_name"); got != codec {
			t.Errorf("%s: codec = %q, want %q", format, got, codec)
		}
	}
	if err := tools.Convert(t.Context(), in, "x.wma", "wma", "192k"); err == nil {
		t.Error("an unknown format was accepted")
	}
}

func TestConvertKeepsTagsAndCover(t *testing.T) {
	in := generate(t, "in.opus", "-f", "lavfi", "-i", "sine=d=1", "-c:a", "libopus")
	cover := generate(t, "cover.jpg", "-f", "lavfi", "-i", "color=red:s=720x720", "-frames:v", "1")
	image, err := os.ReadFile(cover)
	if err != nil {
		t.Fatal(err)
	}
	want := Tags{Artist: "Kotori", Title: "Mintflake", Genres: []string{"Riddim", "Dubstep"}, Mood: "dark", Energy: 4, URL: "https://x"}
	if err := tools.WriteTags(in, want, image); err != nil {
		t.Fatal(err)
	}
	for _, format := range []string{"mp3", "aac"} {
		out := filepath.Join(t.TempDir(), "out"+Extension(format))
		if err := tools.Convert(t.Context(), in, out, format, "192k"); err != nil {
			t.Fatal(err)
		}
		if got, err := tools.ReadTags(out); err != nil || !reflect.DeepEqual(got, want) {
			t.Errorf("%s: tags = %+v, %v, want %+v", format, got, err, want)
		}
		if got := probe(t, out, "stream=width"); !strings.Contains(got, "720") {
			t.Errorf("%s: no cover, streams = %q", format, got)
		}
	}
}

func TestSquareCover(t *testing.T) {
	in := generate(t, "in.webp", "-f", "lavfi", "-i", "color=red:s=1280x720", "-frames:v", "1")
	out := filepath.Join(t.TempDir(), "cover.jpg")
	if err := tools.SquareCover(t.Context(), in, out); err != nil {
		t.Fatal(err)
	}
	if got := probe(t, out, "stream=codec_name,width,height"); got != "mjpeg,720,720" {
		t.Errorf("cover = %q, want mjpeg,720,720", got)
	}
}

func TestFailuresNameTheReason(t *testing.T) {
	need(t, "ffmpeg", "fpcalc")
	missing := filepath.Join(t.TempDir(), "none.webm")
	if err := tools.Remux(t.Context(), missing, "out.opus"); err == nil || !strings.Contains(err.Error(), "No such file") {
		t.Errorf("remux error = %v, want the message of ffmpeg", err)
	}
	if _, err := tools.Fingerprint(t.Context(), missing); err == nil {
		t.Error("a missing file has a fingerprint")
	}
}

func TestFingerprintSurvivesAnotherCodec(t *testing.T) {
	need(t, "fpcalc")
	// Two sweeping tones give fpcalc something that changes over time.
	const song = "aevalsrc=0.3*sin(2*PI*t*(200+20*t))+0.3*sin(2*PI*t*(900-9*t))+0.2*sin(2*PI*330*t)*gt(sin(3*t)\\,0):d=40"
	const other = "aevalsrc=0.3*sin(2*PI*t*(700-5*t))+0.3*sin(2*PI*t*(150+31*t))+0.2*sin(2*PI*520*t)*gt(sin(5*t)\\,0):d=40"
	var prints [][]uint32
	for _, path := range []string{
		generate(t, "a.opus", "-f", "lavfi", "-i", song, "-c:a", "libopus"),
		generate(t, "a.mp3", "-f", "lavfi", "-i", song, "-c:a", "libmp3lame"),
		generate(t, "b.opus", "-f", "lavfi", "-i", other, "-c:a", "libopus"),
	} {
		print, err := tools.Fingerprint(t.Context(), path)
		if err != nil {
			t.Fatal(err)
		}
		prints = append(prints, print)
	}
	if got := Compare(prints[0], prints[1]); got < 0.9 {
		t.Errorf("same sound in another codec = %.3f, want at least 0.9", got)
	}
	if got := Compare(prints[0], prints[2]); got > 0.8 {
		t.Errorf("another sound = %.3f, want at most 0.8", got)
	}
}

func TestCompare(t *testing.T) {
	random := rand.New(rand.NewPCG(1, 2))
	noise := func(n int) []uint32 {
		out := make([]uint32, n)
		for i := range out {
			out[i] = random.Uint32()
		}
		return out
	}
	a := noise(900)
	for name, tc := range map[string]struct {
		b        []uint32
		min, max float64
	}{
		"itself":       {a, 1, 1},
		"longer intro": {append(noise(100), a...), 0.99, 1},
		"cut start":    {a[100:], 0.99, 1},
		"random":       {noise(900), 0.4, 0.65},
		"empty":        {nil, 0, 0},
		"too short":    {a[:20], 0, 0},
	} {
		got, back := Compare(a, tc.b), Compare(tc.b, a)
		if got < tc.min || got > tc.max || got != back {
			t.Errorf("%s: score %.3f, reversed %.3f, want %.2f to %.2f", name, got, back, tc.min, tc.max)
		}
	}
}

func TestJudge(t *testing.T) {
	for _, tc := range []struct {
		score float64
		a, b  time.Duration
		want  library.Verdict
	}{
		{0.96, 200 * time.Second, 205 * time.Second, library.PairSame},
		{0.96, 200 * time.Second, 240 * time.Second, library.PairUncertain}, // an extended version can start the same
		{0.85, 200 * time.Second, 200 * time.Second, library.PairUncertain},
		{0.60, 200 * time.Second, 200 * time.Second, library.PairDifferent},
	} {
		if got := Judge(tc.score, tc.a, tc.b, 0.95, 0.80); got != tc.want {
			t.Errorf("Judge(%v, %v, %v) = %v, want %v", tc.score, tc.a, tc.b, got, tc.want)
		}
	}
}
