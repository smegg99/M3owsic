// internal/config/config_test.go

package config

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func write(t *testing.T, body string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "config.yaml")
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func read(t *testing.T, path string) string {
	t.Helper()
	body, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(body)
}

func TestLoadAppliesDefaults(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	cfg, err := Load(write(t, "playlists: []\n"))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Genres.Count != 0 || cfg.TrashDays != 30 || cfg.Duplicates.Match != 0.95 {
		t.Errorf("defaults = %d genres, %d trash days, %v match", cfg.Genres.Count, cfg.TrashDays, cfg.Duplicates.Match)
	}
	if cfg.Claude.Model != "claude-sonnet-5-5" {
		t.Errorf("model = %q", cfg.Claude.Model)
	}
	if want := filepath.Join(home, "Music/M3owsic"); cfg.Library != want {
		t.Errorf("library = %q, want %q", cfg.Library, want)
	}
}

func TestLoadAcceptsAnEmptyFile(t *testing.T) {
	cfg, err := Load(write(t, "# nothing yet\n"))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.SyncEvery != "30m" {
		t.Errorf("sync_every = %q", cfg.SyncEvery)
	}
}

func TestLoadRejectsBadValues(t *testing.T) {
	for name, tc := range map[string]struct{ body, want string }{
		"unknown key":      {"libary: x\n", "libary"},
		"pause order":      {"download: {pause_min: 9, pause_max: 3}\n", "pause_max"},
		"uncertain above":  {"duplicates: {match: 0.8, uncertain: 0.9}\n", "uncertain"},
		"mix mood":         {"mixes: {A: {moods: [darkk]}}\n", "moods"},
		"mix energy range": {"mixes: {A: {energy: 4-2}}\n", "energy"},
		"mix energy":       {"mixes: {A: {energy: 9}}\n", "energy"},
		"relative path":    {"library: music\n", "library"},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := Load(write(t, tc.body))
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("error = %v, want it to name %q", err, tc.want)
			}
		})
	}
}

func TestLoadWithoutAFile(t *testing.T) {
	if _, err := Load(filepath.Join(t.TempDir(), "none.yaml")); !errors.Is(err, ErrNoConfig) {
		t.Errorf("error = %v, want ErrNoConfig", err)
	}
}

const commented = `# my music
library: /tmp/music # big disk

playlists:
  # the good one
  - name: Weeb
    url: https://music.youtube.com/playlist?list=PLaaa

# leave this
trash_days: 7
`

func TestAddPlaylistKeepsComments(t *testing.T) {
	path := write(t, commented)
	if err := AddPlaylist(path, "Bass: heavy", "https://www.youtube.com/playlist?list=PLbbb"); err != nil {
		t.Fatal(err)
	}
	cfg, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(cfg.Playlists) != 2 || cfg.Playlists[1].Name != "Bass: heavy" {
		t.Fatalf("playlists = %+v", cfg.Playlists)
	}
	if err := RemovePlaylist(path, "PLbbb"); err != nil {
		t.Fatal(err)
	}
	if got := read(t, path); got != commented {
		t.Errorf("after add and remove:\n%s\nwant:\n%s", got, commented)
	}
}

func TestAddPlaylistCreatesTheList(t *testing.T) {
	for name, body := range map[string]string{
		"missing key": "trash_days: 7\n",
		"empty list":  "playlists: []\ntrash_days: 7\n",
		"empty file":  "",
		"null list":   "playlists:\ntrash_days: 7\n",
	} {
		t.Run(name, func(t *testing.T) {
			path := write(t, body)
			if err := AddPlaylist(path, "A", "https://music.youtube.com/playlist?list=PLaaa"); err != nil {
				t.Fatal(err)
			}
			cfg, err := Load(path)
			if err != nil {
				t.Fatal(err)
			}
			if len(cfg.Playlists) != 1 || cfg.Playlists[0].Name != "A" {
				t.Errorf("playlists = %+v", cfg.Playlists)
			}
		})
	}
}

func TestAddPlaylistRejectsRepeats(t *testing.T) {
	path := write(t, commented)
	if err := AddPlaylist(path, "Again", "https://www.youtube.com/playlist?list=PLaaa&si=x"); !errors.Is(err, ErrPlaylistExists) {
		t.Errorf("same ID: error = %v, want ErrPlaylistExists", err)
	}
	if err := AddPlaylist(path, "weeb", "https://www.youtube.com/playlist?list=PLccc"); !errors.Is(err, ErrPlaylistExists) {
		t.Errorf("same name: error = %v, want ErrPlaylistExists", err)
	}
	if err := RemovePlaylist(path, "nope"); !errors.Is(err, ErrNoPlaylist) {
		t.Errorf("unknown name: error = %v, want ErrNoPlaylist", err)
	}
	if got := read(t, path); got != commented {
		t.Error("a refused edit changed the file")
	}
}

func TestPlaylistID(t *testing.T) {
	for url, want := range map[string]string{
		"https://music.youtube.com/playlist?list=PLaaa&si=abc":   "PLaaa",
		"https://www.youtube.com/watch?v=jHaK0qbCFA8&list=PLaaa": "PLaaa",
		"https://youtube.com/playlist?list=OLAK5uy_x":            "OLAK5uy_x",
		"https://example.com/playlist?list=PLaaa":                "",
		"https://music.youtube.com/watch?v=jHaK0qbCFA8":          "",
		"https://music.youtube.com/playlist?list=../x":           "",
		"--exec=x": "",
	} {
		got, err := PlaylistID(url)
		if got != want || (err == nil) != (want != "") {
			t.Errorf("PlaylistID(%q) = %q, %v, want %q", url, got, err, want)
		}
	}
}

func TestWriteNewRefusesToOverwrite(t *testing.T) {
	path := filepath.Join(t.TempDir(), "sub", "config.yaml")
	if err := WriteNew(path, "/tmp/music", Premium{}); err != nil {
		t.Fatal(err)
	}
	cfg, err := Load(path)
	if err != nil || cfg.Library != "/tmp/music" {
		t.Errorf("library = %q, %v", cfg.Library, err)
	}
	if err := WriteNew(path, "/tmp/other", Premium{}); !errors.Is(err, os.ErrExist) {
		t.Errorf("second write: error = %v, want os.ErrExist", err)
	}
}

func TestAddPlaylistToAOneLineList(t *testing.T) {
	path := write(t, "playlists: [{name: A, url: 'https://youtube.com/playlist?list=PLaaa'}]\n")
	if err := AddPlaylist(path, "B", "https://youtube.com/playlist?list=PLbbb"); err != nil {
		t.Fatal(err)
	}
	if err := RemovePlaylist(path, "PLaaa"); err != nil {
		t.Fatal(err)
	}
	cfg, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(cfg.Playlists) != 1 || cfg.Playlists[0].Name != "B" {
		t.Errorf("playlists = %+v", cfg.Playlists)
	}
}

func TestAddPlaylistNeverBreaksTheFile(t *testing.T) {
	for name, body := range map[string]string{
		"space in the list": "library: ~/m\nplaylists: [ ]\n",
		"tab":               "library: ~/m\nplaylists:\t[]\n",
		"list on two lines": "library: ~/m\nplaylists: [\n]\n",
		"folded link":       "library: ~/m\nplaylists:\n  - name: A\n    url: >-\n      https://www.youtube.com/playlist?list=PLa\n",
	} {
		path := filepath.Join(t.TempDir(), "config.yaml")
		if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		added := AddPlaylist(path, "B", "https://www.youtube.com/playlist?list=PLb")
		cfg, err := Load(path)
		if err != nil {
			t.Errorf("%s: the config no longer loads after AddPlaylist (%v): %v", name, added, err)
			continue
		}
		if last := len(cfg.Playlists) - 1; added == nil && (last < 0 || cfg.Playlists[last].Name != "B") {
			t.Errorf("%s: playlists = %+v", name, cfg.Playlists)
		}
	}
}

func TestErrorsHideKeys(t *testing.T) {
	_, err := Load(write(t, "claude: sk-ant-api03-SECRET_x-1\n"))
	if err == nil || strings.Contains(err.Error(), "SECRET") {
		t.Errorf("error = %v", err)
	}
	if _, err := Load(write(t, "sync_every: 0m\n")); err == nil {
		t.Error("a sync without a pause was accepted")
	}
}

func TestCookiesFileMode(t *testing.T) {
	cookies := filepath.Join(t.TempDir(), "cookies.txt")
	if err := os.WriteFile(cookies, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	path := write(t, "premium: {cookies: "+cookies+"}\n")
	if _, err := Load(path); !errors.Is(err, ErrCookiesReadable) {
		t.Errorf("mode 0644: error = %v, want ErrCookiesReadable", err)
	}
	if err := os.Chmod(cookies, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(path); err != nil {
		t.Errorf("mode 0600: %v", err)
	}
}

func TestSetLogin(t *testing.T) {
	brave := Premium{Browser: "brave:/home/me/.config/BraveSoftware/Brave-Origin/Profile 1"}
	const written = "premium:\n  browser: brave:/home/me/.config/BraveSoftware/Brave-Origin/Profile 1\n"
	for name, tc := range map[string]struct{ before, after string }{
		"nothing yet": {"library: /m\n", "library: /m\n\n" + written},
		"another way": {"# mine\npremium:\n  cookies: /c.txt\n\n# more\nlibrary: /m\n", "# mine\n" + written + "\n# more\nlibrary: /m\n"},
		"one line":    {"premium: {cookies: /c.txt}\nlibrary: /m\n", written + "library: /m\n"},
		"no value":    {"premium:\nlibrary: /m\n", written + "library: /m\n"},
	} {
		path := write(t, tc.before)
		if err := SetLogin(path, brave); err != nil {
			t.Errorf("%s: %v", name, err)
		}
		if body, err := os.ReadFile(path); err != nil || string(body) != tc.after {
			t.Errorf("%s: %v\n%s", name, err, body)
		}
		if cfg, err := Load(path); err != nil || cfg.Premium != brave {
			t.Errorf("%s: loaded %+v, %v", name, cfg.Premium, err)
		}
	}
	odd := write(t, "{library: /m}\n")
	if err := SetLogin(odd, brave); !errors.Is(err, ErrLayout) {
		t.Errorf("a layout that cannot be edited: %v", err)
	}
	if _, err := Load(write(t, "premium: {browser: netscape}\n")); err == nil {
		t.Error("an unknown browser was accepted")
	}
	if _, err := Load(write(t, "premium: {browser: firefox, cookies: /c.txt}\n")); err == nil {
		t.Error("two logins were accepted")
	}
}

func TestRename(t *testing.T) {
	const link = "https://music.youtube.com/playlist?list=PLaaa"
	for name, tc := range map[string]struct{ before, to, after string }{
		"a comment stays": {commented, "Bass: heavy", strings.Replace(commented, "name: Weeb", "name: 'Bass: heavy'", 1)},
		"quotes": {
			"playlists:\n  - {url: \"" + link + "\", name: \"We\\\"eb\"} # one\n", "Bass, heavy",
			"playlists:\n  - {url: \"" + link + "\", name: \"Bass, heavy\"} # one\n",
		},
		"single quotes": {"playlists:\n  - name: 'Karol''s'  # mine\n    url: " + link + "\n", "Żółć", "playlists:\n  - name: Żółć  # mine\n    url: " + link + "\n"},
		"in an export": {
			"playlists:\n  - name: Weeb\n    url: " + link + "\nexport:\n  car:\n    path: /usb\n    include: [weeb, House, playlist:Weeb, mix:Weeb]\n", "New",
			"playlists:\n  - name: New\n    url: " + link + "\nexport:\n  car:\n    path: /usb\n    include: [New, House, playlist:New, mix:Weeb]\n",
		},
	} {
		path := write(t, tc.before)
		if err := RenamePlaylist(path, "PLaaa", tc.to); err != nil {
			t.Errorf("%s: %v", name, err)
		}
		if got := read(t, path); got != tc.after {
			t.Errorf("%s:\n%s\nwant:\n%s", name, got, tc.after)
		}
	}

	path := write(t, commented)
	if err := AddPlaylist(path, "Other", "https://www.youtube.com/playlist?list=PLbbb"); err != nil {
		t.Fatal(err)
	}
	before := read(t, path)
	if err := RenamePlaylist(path, "PLaaa", "other"); !errors.Is(err, ErrPlaylistExists) {
		t.Errorf("a taken name: %v", err)
	}
	if err := RenamePlaylist(path, "PLnope", "X"); !errors.Is(err, ErrNoPlaylist) {
		t.Errorf("an unknown playlist: %v", err)
	}
	if read(t, path) != before {
		t.Error("a refused edit changed the file")
	}
	if err := RenamePlaylist(path, "PLaaa", "WEEB"); err != nil {
		t.Errorf("other capital letters: %v", err)
	}
}

func TestSetVolume(t *testing.T) {
	for name, tc := range map[string]struct{ before, after string }{
		"nothing yet":   {"library: /m\n", "library: /m\n\nvolume:\n  level: loud\n"},
		"another level": {"volume:\n  loud: -9 # mine\n  level: \"off\" # for now\nlibrary: /m\n", "volume:\n  loud: -9 # mine\n  level: loud # for now\nlibrary: /m\n"},
		"only numbers":  {"volume:\n    loud: -9\nlibrary: /m\n", "volume:\n    level: loud\n    loud: -9\nlibrary: /m\n"},
		"one line":      {"volume: {loud: -9, level: quiet}\n", "volume: {loud: -9, level: loud}\n"},
		"no value":      {"volume:\nlibrary: /m\n", "volume:\n  level: loud\nlibrary: /m\n"},
	} {
		path := write(t, tc.before)
		if err := SetVolume(path, "loud"); err != nil {
			t.Errorf("%s: %v", name, err)
		}
		if got := read(t, path); got != tc.after {
			t.Errorf("%s:\n%s\nwant:\n%s", name, got, tc.after)
		}
		if err := SetVolume(path, "off"); err != nil {
			t.Errorf("%s: off: %v", name, err)
		}
		if cfg, err := Load(path); err != nil || cfg.Volume.Level != "off" {
			t.Errorf("%s: loaded %+v, %v", name, cfg.Volume, err)
		}
	}
	for _, body := range []string{"{library: /m}\n", "volume: {loud: -9}\n"} {
		path := write(t, body)
		if err := SetVolume(path, "loud"); !errors.Is(err, ErrLayout) {
			t.Errorf("a layout that cannot be edited: %v", err)
		}
		if got := read(t, path); got != body {
			t.Errorf("a refused edit changed the file: %s", got)
		}
	}
}

func TestVolumeTarget(t *testing.T) {
	for body, want := range map[string]float64{
		"": 0, "volume: {level: off}\n": 0, "volume: {level: loud}\n": -11, "volume: {level: balanced}\n": -14,
		"volume: {level: quiet, quiet: -20.5}\n": -20.5,
	} {
		cfg, err := Load(write(t, body))
		if got, on := cfg.Volume.Target(); err != nil || got != want || on != (want != 0) {
			t.Errorf("%q: %v, %v, %v", body, got, on, err)
		}
	}
	if _, err := Load(write(t, "volume: {loud: 3}\n")); err == nil {
		t.Error("a level above full scale was accepted")
	}
}
