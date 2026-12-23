// internal/youtube/live_test.go

package youtube

import (
	"os"
	"testing"
)

// TestLive talks to YouTube: M3OWSIC_LIVE=<playlist ID> go test -run Live -v ./internal/youtube
func TestLive(t *testing.T) {
	id := os.Getenv("M3OWSIC_LIVE")
	if id == "" {
		t.Skip("M3OWSIC_LIVE names no playlist")
	}
	c := New("yt-dlp", Login{})
	list, err := c.List(t.Context(), id)
	if err != nil || len(list.Items) == 0 {
		t.Fatalf("listing = %+v, %v", list, err)
	}
	t.Logf("%s: %d entries, partial %v", list.Title, len(list.Items), list.Partial)
	video, err := c.Video(t.Context(), list.Items[0].VideoID)
	if err != nil {
		t.Fatal(err)
	}
	format, ok := Pick(video.Formats)
	if !ok {
		t.Fatalf("no format in %+v", video)
	}
	audio, thumb, err := c.Download(t.Context(), video, format, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("%s - %s, %+v, %s, %s", video.Channel, video.Title, format, audio, thumb)
	if got := c.Probe(t.Context(), "aaaaaaaaaaa"); got != Gone {
		t.Errorf("a video that does not exist: %v, want Gone", got)
	}
}
