// internal/cli/login_test.go

package cli

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/smegg99/m3owsic/internal/config"
)

// signedIn makes yt-dlp see Premium only with the cookies of one browser.
func signedIn(t *testing.T, browser string) {
	t.Helper()
	dir, _, _ := strings.Cut(os.Getenv("PATH"), ":")
	path := filepath.Join(dir, "yt-dlp")
	program, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	check := "#!/bin/sh\ncase \"$*\" in *'--cookies-from-browser " + browser + " '*) echo '[debug] [youtube] Detected YouTube Premium subscription' >&2 ;; esac\n"
	if err := os.WriteFile(path, append([]byte(check), program...), 0o700); err != nil {
		t.Fatal(err)
	}
}

func TestLogin(t *testing.T) {
	home := synced(t)
	profile := filepath.Join(home, ".mozilla/firefox/ab12.default")
	if err := errors.Join(os.MkdirAll(profile, 0o700), os.WriteFile(filepath.Join(profile, "cookies.sqlite"), nil, 0o600)); err != nil {
		t.Fatal(err)
	}
	var found []browserJSON
	out, _ := must(t, "login", "--list", "--json")
	if err := json.Unmarshal([]byte(out), &found); err != nil || len(found) != 1 || found[0].Name != "Firefox" {
		t.Fatalf("found %v, %v", found, err)
	}
	refused(t, 2, "--list", "login")

	login := func() string {
		cfg, err := config.Load(configOf(home))
		if err != nil {
			t.Fatal(err)
		}
		return cfg.Premium.Browser
	}
	refused(t, 1, "sign in", "login", "firefox")
	if login() != "" {
		t.Error("a browser without Premium was saved")
	}
	signedIn(t, "firefox:"+profile)
	must(t, "login", "firefox")
	if got := login(); got != "firefox:"+profile {
		t.Errorf("saved %q", got)
	}
	if code, got := doctor(t); got["premium"] != checkOK {
		t.Errorf("doctor: exit %d, %v", code, got)
	}
}

func TestVolume(t *testing.T) {
	home := synced(t)
	level := func(args ...string) (answer volumeJSON) {
		t.Helper()
		out, _ := must(t, append([]string{"volume", "--json"}, args...)...)
		if err := json.Unmarshal([]byte(out), &answer); err != nil {
			t.Fatal(err)
		}
		return answer
	}
	if got := level(); got.Level != "off" || got.Changed != 0 {
		t.Errorf("at first: %+v", got)
	}
	refused(t, 2, "balanced", "volume", "deafening")
	if got := level("quiet"); got.Level != "quiet" || got.Changed == 0 || len(got.Failed) > 0 {
		t.Errorf("quiet: %+v", got)
	}
	if cfg, err := config.Load(configOf(home)); err != nil || cfg.Volume.Level != "quiet" {
		t.Errorf("saved %+v, %v", cfg.Volume, err)
	}
	if got := level("off"); got.Level != "off" || got.Changed == 0 {
		t.Errorf("off: %+v", got)
	}
}
