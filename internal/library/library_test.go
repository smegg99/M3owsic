// internal/library/library_test.go

package library

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"unicode/utf8"
)

func newFiles(t *testing.T) Files {
	t.Helper()
	dir := t.TempDir()
	return Files{Root: filepath.Join(dir, "music"), Trash: filepath.Join(dir, "trash")}
}

func source(t *testing.T, body string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "in.opus")
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func content(t *testing.T, path string) string {
	t.Helper()
	body, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(body)
}

func names(t *testing.T, dir string) []string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	var out []string
	for _, e := range entries {
		out = append(out, e.Name())
	}
	return out
}

func TestSafeName(t *testing.T) {
	for in, want := range map[string]string{
		"AC/DC":         "AC_DC",
		"..":            "Unknown",
		".hidden":       "hidden",
		`a:b?"<>|*\`:    "a_b_______",
		"CON":           "CON_",
		"nul.txt":       "nul.txt_",
		"dots... ":      "dots",
		"":              "Unknown",
		"a\nb\x00c":     "a_b_c",
		"Mizu!":         "Mizu!",
		"水":             "水",
		"bad \xff byte": "bad _ byte",
	} {
		if got := SafeName(in); got != want {
			t.Errorf("SafeName(%q) = %q, want %q", in, got, want)
		}
	}
	long := SafeName(strings.Repeat("水", 100))
	if len(long) > 120 || len(long) < 115 || !utf8.ValidString(long) {
		t.Errorf("long name has %d bytes, valid %v", len(long), utf8.ValidString(long))
	}
}

func TestTrackPath(t *testing.T) {
	taken := map[string]bool{"library/kanro/flowers.opus": true, "library/kanro/flowers (2).opus": true}
	free := func(path string) bool { return taken[strings.ToLower(path)] }
	if got := TrackPath("Kanro", "FLOWERS", ".opus", free); got != "Library/Kanro/FLOWERS (3).opus" {
		t.Errorf("path = %q", got)
	}
	if got := TrackPath("../x", "/etc/passwd", ".m4a", free); got != "Library/_x/_etc_passwd.m4a" {
		t.Errorf("path = %q", got)
	}
}

func TestPlaceNeverOverwrites(t *testing.T) {
	f := newFiles(t)
	track := Track{ID: 7, Path: "Library/A/T.opus"}
	if err := f.Place(t.Context(), source(t, "one"), track.Path); err != nil {
		t.Fatal(err)
	}
	if err := f.Place(t.Context(), source(t, "two"), track.Path); err == nil {
		t.Error("a second Place replaced the file")
	}
	if got := content(t, filepath.Join(f.Root, track.Path)); got != "one" {
		t.Errorf("content = %q, want the first file", got)
	}
	if got := names(t, filepath.Join(f.Root, "Library/A")); len(got) != 1 {
		t.Errorf("folder holds %v, want only the song", got)
	}
}

func TestReplace(t *testing.T) {
	f := newFiles(t)
	old := Track{ID: 7, Path: "Library/A/T.m4a"}
	if err := f.Place(t.Context(), source(t, "one"), old.Path); err != nil {
		t.Fatal(err)
	}
	if err := f.Replace(t.Context(), source(t, "two"), old.Path); err != nil {
		t.Fatal(err)
	}
	if got := content(t, filepath.Join(f.Root, old.Path)); got != "two" {
		t.Errorf("content = %q, want the new file", got)
	}
}

func TestRemoveCleansEmptyFolders(t *testing.T) {
	f := newFiles(t)
	track := Track{ID: 7, Path: "Library/A/T.opus"}
	if err := f.Place(t.Context(), source(t, "one"), track.Path); err != nil {
		t.Fatal(err)
	}
	if err := f.Place(t.Context(), source(t, "two"), "Library/B/T.opus"); err != nil {
		t.Fatal(err)
	}
	if err := f.Remove(track.Path); err != nil {
		t.Fatal(err)
	}
	if got := names(t, filepath.Join(f.Root, "Library")); len(got) != 1 || got[0] != "B" {
		t.Errorf("folders = %v, want only B", got)
	}
	if err := f.Remove("Library/B/T.opus"); err != nil {
		t.Fatal(err)
	}
	if err := f.Remove("Library/B/T.opus"); err != nil {
		t.Errorf("removing a missing file: %v", err)
	}
	if got := names(t, f.Root); len(got) != 1 {
		t.Errorf("root holds %v, want the Library folder to stay", got)
	}
}

func TestTrash(t *testing.T) {
	f := newFiles(t)
	track := Track{ID: 7, Path: "Library/A/T.opus"}
	if err := f.Place(t.Context(), source(t, "one"), track.Path); err != nil {
		t.Fatal(err)
	}
	if err := f.ToTrash(t.Context(), track); err != nil {
		t.Fatal(err)
	}
	if got := names(t, f.Trash); len(got) != 1 || got[0] != "7.opus" {
		t.Errorf("trash = %v", got)
	}
	if err := f.FromTrash(t.Context(), track); err != nil {
		t.Fatal(err)
	}
	if got := content(t, filepath.Join(f.Root, track.Path)); got != "one" {
		t.Errorf("content = %q", got)
	}
}

func TestDiscardKeepsOtherFiles(t *testing.T) {
	f := newFiles(t)
	rel := "Library/A/T.opus"
	if err := f.Place(t.Context(), source(t, "one"), rel); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(f.Root, "Library/A/.m3owsic-815304f910949a9c.part"), []byte("ha"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := f.Discard(rel, 99); err != nil {
		t.Fatal(err)
	}
	if got := names(t, filepath.Join(f.Root, "Library/A")); len(got) != 1 || got[0] != "T.opus" {
		t.Errorf("folder holds %v, want only the other file", got)
	}
	if err := f.Discard(rel, 3); err != nil {
		t.Fatal(err)
	}
	if got := names(t, filepath.Join(f.Root, "Library")); len(got) != 0 {
		t.Errorf("left %v", got)
	}
}

func song(id TrackID, artist, title string) Track {
	return Track{ID: id, Artist: artist, Title: title, Duration: 219 * time.Second, Path: "Library/" + artist + "/" + title + ".opus"}
}

func TestPlaylistFile(t *testing.T) {
	f := newFiles(t)
	files := []PlaylistFile{{Kind: Playlists, Name: "Weeb", Tracks: []Track{song(1, "Alohaii", "Mizu!"), song(2, "A", "B\nC"), song(1, "Alohaii", "Mizu!")}}}
	if changed, err := f.WritePlaylists(files); err != nil || changed != 1 {
		t.Fatalf("changed = %d, %v", changed, err)
	}
	want := "#EXTM3U\n#M3OWSIC\n#PLAYLIST:Weeb\n" +
		"#EXTINF:219,Alohaii - Mizu!\n../Library/Alohaii/Mizu!.opus\n" +
		"#EXTINF:219,A - B C\n../Library/A/B\nC.opus\n" +
		"#EXTINF:219,Alohaii - Mizu!\n../Library/Alohaii/Mizu!.opus\n"
	if got := content(t, filepath.Join(f.Root, "Playlists/Weeb.m3u8")); got != want {
		t.Errorf("file:\n%s\nwant:\n%s", got, want)
	}

	before, err := os.Stat(filepath.Join(f.Root, "Playlists/Weeb.m3u8"))
	if err != nil {
		t.Fatal(err)
	}
	if changed, err := f.WritePlaylists(files); err != nil || changed != 0 {
		t.Errorf("second write changed %d files, %v", changed, err)
	}
	after, err := os.Stat(filepath.Join(f.Root, "Playlists/Weeb.m3u8"))
	if err != nil || !after.ModTime().Equal(before.ModTime()) {
		t.Error("an unchanged playlist file was written again")
	}
}

func TestPlaylistNamesThatCollide(t *testing.T) {
	f := newFiles(t)
	tracks := []Track{song(1, "A", "B")}
	var files []PlaylistFile
	for _, name := range []string{"Chill", "chill", "Chill?", "Chill*"} {
		files = append(files, PlaylistFile{Kind: Genres, Name: name, Tracks: tracks})
	}
	if _, err := f.WritePlaylists(files); err != nil {
		t.Fatal(err)
	}
	first := strings.Join(names(t, filepath.Join(f.Root, Genres)), "|")
	if first != "Chill.m3u8|Chill_ (2).m3u8|Chill_.m3u8|chill (2).m3u8" {
		t.Errorf("files = %s", first)
	}
	if changed, err := f.WritePlaylists(files); err != nil || changed != 0 {
		t.Errorf("second write changed %d, %v", changed, err)
	}
}

func TestPlaylistFilesOfTheUserStay(t *testing.T) {
	f := newFiles(t)
	dir := filepath.Join(f.Root, Mixes)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"mine.m3u8", "Night.m3u8"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("#EXTM3U\nmy.mp3\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	night := []PlaylistFile{{Kind: Mixes, Name: "Night", Tracks: []Track{song(1, "A", "B")}}}
	for range 2 {
		if _, err := f.WritePlaylists(night); err != nil {
			t.Fatal(err)
		}
	}
	if got := strings.Join(names(t, dir), "|"); got != "Night (2).m3u8|Night.m3u8|mine.m3u8" {
		t.Errorf("files = %s", got)
	}
	if got := content(t, filepath.Join(dir, "Night.m3u8")); got != "#EXTM3U\nmy.mp3\n" {
		t.Errorf("the user's file became %q", got)
	}
	// A mix that no longer exists loses its file, and only its file.
	if changed, err := f.WritePlaylists(nil); err != nil || changed != 1 {
		t.Errorf("changed = %d, %v", changed, err)
	}
	if got := strings.Join(names(t, dir), "|"); got != "Night.m3u8|mine.m3u8" {
		t.Errorf("files = %s", got)
	}
}
