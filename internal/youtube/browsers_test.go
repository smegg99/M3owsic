// internal/youtube/browsers_test.go

package youtube

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestBrowsers(t *testing.T) {
	home := t.TempDir()
	config := filepath.Join(home, ".config")
	for age, file := range []string{
		".config/BraveSoftware/Brave-Origin/Default/Cookies", ".mozilla/firefox/ab12.default/cookies.sqlite",
		".config/google-chrome/Default/Cookies", ".config/google-chrome/Profile 1/Network/Cookies",
	} {
		path := filepath.Join(home, file)
		at := time.Now().Add(-time.Duration(age) * time.Hour)
		if err := errors.Join(os.MkdirAll(filepath.Dir(path), 0o700), os.WriteFile(path, nil, 0o600), os.Chtimes(path, at, at)); err != nil {
			t.Fatal(err)
		}
	}
	want := []Browser{
		{"Brave Origin", "brave:" + config + "/BraveSoftware/Brave-Origin/Default"},
		{"Firefox", "firefox:" + home + "/.mozilla/firefox/ab12.default"},
		{"Chrome (Default)", "chrome:" + config + "/google-chrome/Default"},
		{"Chrome (Profile 1)", "chrome:" + config + "/google-chrome/Profile 1"},
	}
	if got := Browsers(home, config); !slices.Equal(got, want) {
		t.Errorf("found %v, want %v", got, want)
	}
}

func TestLoginFromABrowser(t *testing.T) {
	c, args := fake(t, "echo '[debug] [youtube] Detected YouTube Premium subscription' >&2; cat video.json")
	c.login = Login{Browser: "firefox:/home/me/profile"}
	if _, err := c.Video(t.Context(), "jHaK0qbCFA8"); err != nil {
		t.Error(err)
	}
	if got := args(); !strings.Contains(got, "--cookies-from-browser\nfirefox:/home/me/profile\n") || strings.Contains(got, "--cookies\n") {
		t.Errorf("arguments:\n%s", got)
	}
	// A browser that is signed out or gone must never lead to lower quality.
	for _, body := range []string{"cat video.json", "echo 'ERROR: could not find firefox cookies database in /home/me/profile' >&2; exit 1"} {
		c, _ := fake(t, body)
		c.login = Login{Browser: "firefox:/home/me/profile"}
		if _, err := c.Video(t.Context(), "jHaK0qbCFA8"); !errors.Is(err, ErrNoPremium) {
			t.Errorf("%s: error = %v", body, err)
		}
	}
}
