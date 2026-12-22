// internal/library/playlists.go

package library

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// The folders that hold playlist files.
const (
	Playlists = "Playlists"
	Genres    = "Genres"
	Mixes     = "Mixes"
)

// Unsorted is the genre list of songs that fit no accepted genre.
const Unsorted = "Unsorted"

// marker is the second line of every file M3owsic may change or delete.
const marker = "#EXTM3U\n#M3OWSIC\n"

// PlaylistFile is one playlist, genre or mix.
type PlaylistFile struct {
	Kind, Name string
	Tracks     []Track
}

// WritePlaylists makes the playlist folders match files and returns how many files changed.
// Playlists without songs get no file.
func (f Files) WritePlaylists(files []PlaylistFile) (changed int, err error) {
	want := f.name(files)
	changed, err = f.removeOld(want)
	if err != nil {
		return changed, err
	}
	for name, body := range want {
		if old, err := os.ReadFile(f.Abs(name)); err == nil && bytes.Equal(old, body) {
			continue
		}
		if err := writeWhole(f.Abs(name), body); err != nil {
			return changed, err
		}
		changed++
	}
	return changed, nil
}

// name gives every playlist its own file, away from names the user took.
func (f Files) name(files []PlaylistFile) map[string][]byte {
	want, used := map[string][]byte{}, map[string]bool{}
	for _, file := range files {
		if len(file.Tracks) == 0 {
			continue
		}
		name := freeName(file.Kind+"/"+SafeName(file.Name), ".m3u8", func(name string) bool {
			return used[strings.ToLower(name)] || f.takenByUser(file.Kind, name)
		})
		used[strings.ToLower(name)] = true
		want[name] = render(file)
	}
	return want
}

// takenByUser reports whether the user has a file with this name, in any case.
func (f Files) takenByUser(kind, wanted string) bool {
	entries, err := os.ReadDir(f.Abs(kind))
	if err != nil {
		return false // the folder does not exist yet
	}
	for _, entry := range entries {
		name := kind + "/" + entry.Name()
		if strings.EqualFold(name, wanted) && f.foreign(name) {
			return true
		}
	}
	return false
}

func (f Files) removeOld(want map[string][]byte) (removed int, err error) {
	for _, kind := range []string{Playlists, Genres, Mixes} {
		entries, err := os.ReadDir(f.Abs(kind))
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			return removed, fmt.Errorf("read playlist folder: %w", err)
		}
		for _, entry := range entries {
			name := kind + "/" + entry.Name()
			if want[name] != nil || filepath.Ext(name) != ".m3u8" || f.foreign(name) {
				continue
			}
			if err := os.Remove(f.Abs(name)); err != nil {
				return removed, fmt.Errorf("remove playlist file: %w", err)
			}
			removed++
		}
	}
	return removed, nil
}

// foreign reports whether M3owsic did not write this existing file.
func (f Files) foreign(name string) bool {
	body, err := os.ReadFile(f.Abs(name))
	return err != nil || !bytes.HasPrefix(body, []byte(marker))
}

func render(file PlaylistFile) []byte {
	line := strings.NewReplacer("\r", " ", "\n", " ")
	var out bytes.Buffer
	out.WriteString(marker)
	fmt.Fprintf(&out, "#PLAYLIST:%s\n", line.Replace(file.Name))
	for _, t := range file.Tracks {
		fmt.Fprintf(&out, "#EXTINF:%d,%s\n../%s\n", int(t.Duration.Seconds()), line.Replace(t.Artist+" - "+t.Title), t.Path)
	}
	return out.Bytes()
}

func writeWhole(path string, body []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return fmt.Errorf("create playlist folder: %w", err)
	}
	next := filepath.Join(filepath.Dir(path), ".m3owsic-playlist.part")
	if err := os.WriteFile(next, body, 0o644); err != nil {
		return fmt.Errorf("write playlist file: %w", err)
	}
	if err := os.Rename(next, path); err != nil {
		return errors.Join(fmt.Errorf("write playlist file: %w", err), os.Remove(next))
	}
	return nil
}
