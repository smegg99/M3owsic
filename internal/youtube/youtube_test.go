// internal/youtube/youtube_test.go

package youtube

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

// fake installs a yt-dlp that records its arguments and runs body.
func fake(t *testing.T, body string) (c *Client, args func() string) {
	t.Helper()
	dir := t.TempDir()
	program, record := filepath.Join(dir, "yt-dlp"), filepath.Join(dir, "args")
	testdata, err := filepath.Abs("testdata")
	if err != nil {
		t.Fatal(err)
	}
	script := "#!/bin/sh\nprintf '%s\\n' \"$@\" >'" + record + "'\ncd '" + testdata + "'\n" + body + "\n"
	if err := os.WriteFile(program, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	return New(program, Login{}), func() string {
		out, err := os.ReadFile(record)
		if err != nil {
			t.Fatal(err)
		}
		return string(out)
	}
}

func TestPick(t *testing.T) {
	opus128, opus140, opus256 := Format{"251", "opus", 128}, Format{"251", "opus", 140}, Format{"774", "opus", 256}
	aac130, aac256 := Format{"140", "aac", 130}, Format{"141", "aac", 256}
	for name, tc := range map[string]struct {
		formats []Format
		want    Format
	}{
		"standard opus sounds better": {[]Format{aac130, opus128}, opus128},
		"premium aac beats opus":      {[]Format{opus140, aac256}, aac256},
		"premium opus beats aac":      {[]Format{aac256, opus256}, opus256},
		"original loudness":           {[]Format{{"251-drc", "opus", 140}, opus128}, opus128},
		"higher bitrate, same codec":  {[]Format{opus128, opus140}, opus140},
	} {
		if got, ok := Pick(tc.formats); !ok || got != tc.want {
			t.Errorf("%s: picked %+v, %v", name, got, ok)
		}
	}
	if _, ok := Pick(nil); ok {
		t.Error("picked a format from an empty list")
	}
}

func TestList(t *testing.T) {
	c, args := fake(t, "cat list.json")
	got, err := c.List(t.Context(), "PLaaa")
	if err != nil {
		t.Fatal(err)
	}
	song := Item{VideoID: "jHaK0qbCFA8", Title: "Mizu!", Channel: "Alohaii", Duration: 219 * time.Second}
	last := song
	last.Duration = 219400 * time.Millisecond
	want := Listing{ID: "PLaaa", Title: "Weeb", Cover: "https://i.ytimg.com/big.jpg", Items: []Item{
		song,
		{VideoID: "aaaaaaaaaaa", Title: "[Deleted video]", Gone: true},
		{VideoID: "bbbbbbbbbbb", Title: "[Private video]", Gone: true},
		last,
	}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("listing = %+v\nwant      %+v", got, want)
	}
	for _, need := range []string{"--ignore-config\n", "--flat-playlist\n", "\n--\nhttps://www.youtube.com/playlist?list=PLaaa\n"} {
		if !strings.Contains(args(), need) {
			t.Errorf("arguments lack %q:\n%s", need, args())
		}
	}
}

func TestCover(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/cover.jpg" {
			w.WriteHeader(http.StatusNotFound)
		}
		_, _ = w.Write([]byte("image"))
	}))
	defer server.Close()
	c := New("yt-dlp", Login{})
	if got, err := c.Cover(t.Context(), server.URL+"/cover.jpg"); err != nil || string(got) != "image" {
		t.Errorf("cover = %q, %v", got, err)
	}
	if got, err := c.Cover(t.Context(), server.URL+"/gone.jpg"); err == nil {
		t.Errorf("a missing cover gave %q", got)
	}
}

func TestListThatIsNotWhole(t *testing.T) {
	c, _ := fake(t, `sed 's/"playlist_count": 4/"playlist_count": 9/' list.json`)
	if got, err := c.List(t.Context(), "PLaaa"); err != nil || !got.Partial {
		t.Errorf("missing entries: partial = %v, %v", got.Partial, err)
	}
	c, _ = fake(t, "cat list.json; echo 'ERROR: something broke' >&2; exit 1")
	if _, err := c.List(t.Context(), "PLaaa"); err == nil || !strings.Contains(err.Error(), "something broke") {
		t.Errorf("failed listing with output: error = %v", err)
	}
	for name, change := range map[string]string{
		"no count":         `s/"playlist_count": 4, //`,
		"an entry is null": `s/"entries": \[/"entries": [null,/; s/"playlist_count": 4/"playlist_count": 5/`,
	} {
		c, _ = fake(t, "sed '"+change+"' list.json")
		if got, err := c.List(t.Context(), "PLaaa"); err != nil || !got.Partial || len(got.Items) != 4 {
			t.Errorf("%s: partial = %v, %d items, %v", name, got.Partial, len(got.Items), err)
		}
	}
	c, _ = fake(t, "cat list.json")
	if _, err := c.List(t.Context(), "PLother"); err == nil {
		t.Error("the listing of another playlist was accepted")
	}
	c, _ = fake(t, "echo null")
	if _, err := c.List(t.Context(), "PLaaa"); err == nil {
		t.Error("an empty answer was read as an empty playlist")
	}
}

func TestVideo(t *testing.T) {
	c, _ := fake(t, "cat video.json")
	got, err := c.Video(t.Context(), "jHaK0qbCFA8")
	if err != nil {
		t.Fatal(err)
	}
	if got.Released != "2020-07-15" || !got.IsRelease() || got.Live || got.Duration != 219*time.Second {
		t.Errorf("video = %+v", got)
	}
	if want := []Format{{"140", "aac", 130}, {"251", "opus", 140}}; !reflect.DeepEqual(got.Formats, want) {
		t.Errorf("formats = %+v, want %+v", got.Formats, want)
	}

	c, _ = fake(t, `sed 's/not_live/is_live/' video.json`)
	if got, err := c.Video(t.Context(), "jHaK0qbCFA8"); err != nil || !got.Live {
		t.Errorf("live video: live = %v, %v", got.Live, err)
	}
	if _, err := c.Video(t.Context(), "../../etc"); !errors.Is(err, ErrVideo) {
		t.Errorf("bad ID: error = %v, want ErrVideo", err)
	}
}

func TestErrors(t *testing.T) {
	for message, tc := range map[string]struct {
		want  error
		probe Availability
	}{
		"This video is unavailable":                                                                            {ErrVideo, Gone},
		"Private video. Sign in if you've been granted":                                                        {ErrVideo, Gone},
		"This video has been removed by the uploader":                                                          {ErrVideo, Gone},
		"The uploader has not made this video available in your country":                                       {ErrVideo, Gone},
		"Sign in to confirm your age. This video may be":                                                       {ErrVideo, Available},
		"Sign in to confirm you\u2019re not a bot":                                                             {ErrRefused, Unknown},
		"Unable to download: HTTP Error 429: Too Many":                                                         {ErrRefused, Unknown},
		"Video unavailable. This content is not available, try again later. The session has been rate-limited": {ErrRefused, Unknown},
		"Join this channel to get access to members-only content":                                              {ErrVideo, Gone},
		"This video is not available":                                                                          {ErrVideo, Gone},
		"Premieres in 5 hours":                                                                                 {ErrVideo, Available},
		"Unable to download: Temporary failure in name re":                                                     {nil, Unknown},
	} {
		c, _ := fake(t, `echo "ERROR: [youtube] jHaK0qbCFA8: `+message+`" >&2; exit 1`)
		_, err := c.Video(t.Context(), "jHaK0qbCFA8")
		if err == nil || (tc.want != nil && !errors.Is(err, tc.want)) {
			t.Errorf("%q: error = %v, want %v", message, err, tc.want)
		}
		if tc.want == nil && (errors.Is(err, ErrVideo) || errors.Is(err, ErrRefused)) {
			t.Errorf("%q was blamed on the video or on a refusal: %v", message, err)
		}
		if got := c.Probe(t.Context(), "jHaK0qbCFA8"); got != tc.probe {
			t.Errorf("%q: probe = %v, want %v", message, got, tc.probe)
		}
	}
	c, _ := fake(t, `echo "ERROR: [youtube] jHaK0qbCFA8: Private video. Use --cookies-from-browser or --cookies for the authentication. See https://x" >&2; exit 1`)
	if _, err := c.Video(t.Context(), "jHaK0qbCFA8"); err == nil || err.Error() != "read video jHaK0qbCFA8: Private video." {
		t.Errorf("error text = %v", err)
	}
	c, _ = fake(t, "cat video.json")
	if got := c.Probe(t.Context(), "jHaK0qbCFA8"); got != Available {
		t.Errorf("working video: probe = %v, want Available", got)
	}
}

func TestDownload(t *testing.T) {
	c, _ := fake(t, "cat video.json")
	video, err := c.Video(t.Context(), "jHaK0qbCFA8")
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	d, args := fake(t, "touch '"+dir+"/jHaK0qbCFA8.webm' '"+dir+"/jHaK0qbCFA8.webp'")
	audio, thumb, err := d.Download(t.Context(), video, Format{"251", "opus", 140}, dir)
	if err != nil {
		t.Fatal(err)
	}
	if audio != filepath.Join(dir, "jHaK0qbCFA8.webm") || thumb != filepath.Join(dir, "jHaK0qbCFA8.webp") {
		t.Errorf("files = %q, %q", audio, thumb)
	}
	if !strings.Contains(args(), "-f\n251\n") {
		t.Errorf("arguments:\n%s", args())
	}

	empty, _ := fake(t, "true")
	if _, _, err := empty.Download(t.Context(), video, Format{"251", "opus", 140}, t.TempDir()); err == nil {
		t.Error("a download without a file succeeded")
	}
}

func TestPremium(t *testing.T) {
	cookies := filepath.Join(t.TempDir(), "cookies.txt")
	if err := os.WriteFile(cookies, []byte("secret"), 0o600); err != nil {
		t.Fatal(err)
	}
	const signal = "echo '[debug] [youtube] Detected YouTube Premium subscription' >&2; "
	const better = `sed 's/"abr": 140[.0-9]*/"abr": 256/' video.json`
	for name, tc := range map[string]struct {
		body string
		want error
	}{
		"Premium":                        {signal + better, nil},
		"a video without a better audio": {signal + "cat video.json", nil},
		"another signal":                 {better, nil},
		"no Premium":                     {"cat video.json", ErrNoPremium},
		"a video that is gone":           {"echo 'ERROR: Private video' >&2; exit 1", ErrVideo},
	} {
		// yt-dlp writes into its cookies file.
		c, args := fake(t, `while [ "$1" != --cookies ]; do shift; done; echo changed > "$2"; `+tc.body)
		c.login.Cookies = cookies
		if _, err := c.Video(t.Context(), "jHaK0qbCFA8"); !errors.Is(err, tc.want) {
			t.Errorf("%s: error = %v, want %v", name, err, tc.want)
		}
		_, rest, _ := strings.Cut(args(), "--cookies\n")
		used, _, _ := strings.Cut(rest, "\n")
		if _, err := os.Stat(used); used == cookies || !errors.Is(err, os.ErrNotExist) {
			t.Errorf("%s: yt-dlp used %q, %v", name, used, err)
		}
	}
	if body, err := os.ReadFile(cookies); err != nil || string(body) != "secret" {
		t.Errorf("the cookies file holds %q, %v", body, err)
	}
}

// The quick question goes to one client of YouTube. Some songs only open with the others.
func TestQuickLookup(t *testing.T) {
	const signal = "echo '[debug] [youtube] Detected YouTube Premium subscription' >&2; "
	const quick = `case "$*" in *player_client*) `
	for name, tc := range map[string]struct {
		script string
		calls  int
		want   error
	}{
		"enough":              {"cat video.json", 1, nil},
		"only the full works": {quick + "echo 'ERROR: [youtube] x: Video unavailable' >&2; exit 1;; esac; cat video.json", 2, nil},
		"no formats":          {quick + `echo '{"id": "jHaK0qbCFA8"}'; exit;; esac; cat video.json`, 2, nil},
		"gone":                {"echo 'ERROR: [youtube] x: Video unavailable' >&2; exit 1", 2, ErrVideo},
		"blocked":             {"echo 'ERROR: [youtube] x: Sign in to confirm you are not a bot' >&2; exit 1", 1, ErrRefused},
	} {
		t.Run(name, func(t *testing.T) {
			calls := filepath.Join(t.TempDir(), "calls")
			c, _ := fake(t, "echo x >>'"+calls+"'; "+signal+tc.script)
			c.login.Cookies = filepath.Join(t.TempDir(), "cookies.txt")
			if err := os.WriteFile(c.login.Cookies, nil, 0o600); err != nil {
				t.Fatal(err)
			}
			v, err := c.Video(t.Context(), "jHaK0qbCFA8")
			if !errors.Is(err, tc.want) || err == nil && len(v.Formats) == 0 {
				t.Errorf("%d formats, error %v, want %v", len(v.Formats), err, tc.want)
			}
			if got, _ := os.ReadFile(calls); len(got) != 2*tc.calls {
				t.Errorf("asked %d times, want %d", len(got)/2, tc.calls)
			}
		})
	}

	// Without an account only the full question works.
	c, args := fake(t, "cat video.json")
	if _, err := c.Video(t.Context(), "jHaK0qbCFA8"); err != nil || strings.Contains(args(), "player_client") {
		t.Errorf("asked with %s, %v", args(), err)
	}
}
