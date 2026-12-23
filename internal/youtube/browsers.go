// internal/youtube/browsers.go

package youtube

import (
	"os"
	"path/filepath"
	"slices"
	"time"
)

// Browser is one profile whose login yt-dlp can use.
type Browser struct {
	Name   string // for a person
	Source string // for the config and yt-dlp, such as brave:/home/me/.config/BraveSoftware/Brave-Browser/Default
}

// Browsers finds the profiles below a home folder and its config folder, the one that was
// used last first. It only looks for the files and does not open them.
func Browsers(home, configDir string) []Browser {
	type found struct {
		Browser
		used time.Time
	}
	var all []found
	for _, known := range []struct{ name, engine, dir string }{
		{"Brave", "brave", "BraveSoftware/Brave-Browser"},
		{"Brave Origin", "brave", "BraveSoftware/Brave-Origin"},
		{"Chrome", "chrome", "google-chrome"},
		{"Chromium", "chromium", "chromium"},
		{"Edge", "edge", "microsoft-edge"},
		{"Opera", "opera", "opera"},
		{"Vivaldi", "vivaldi", "vivaldi"},
		{"Firefox", "firefox", "mozilla/firefox"},
		{"Firefox", "firefox", filepath.Join(home, ".mozilla/firefox")},
	} {
		dir := known.dir
		if !filepath.IsAbs(dir) {
			dir = filepath.Join(configDir, dir)
		}
		used := map[string]time.Time{}
		for _, place := range []string{"Cookies", "Network/Cookies", "cookies.sqlite"} {
			// The pattern is always valid.
			files, _ := filepath.Glob(filepath.Join(dir, "*", place))
			for _, file := range files {
				if info, err := os.Stat(file); err == nil {
					used[file[:len(file)-len(place)-1]] = info.ModTime()
				}
			}
		}
		for profile, at := range used {
			name := known.name
			if len(used) > 1 {
				name += " (" + filepath.Base(profile) + ")"
			}
			all = append(all, found{Browser{name, known.engine + ":" + profile}, at})
		}
	}
	slices.SortFunc(all, func(a, b found) int { return b.used.Compare(a.used) })
	browsers := make([]Browser, len(all))
	for i, f := range all {
		browsers[i] = f.Browser
	}
	return browsers
}
