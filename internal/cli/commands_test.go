// internal/cli/commands_test.go

package cli

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/smegg99/m3owsic/internal/app"
	"github.com/smegg99/m3owsic/internal/library"
	"github.com/smegg99/m3owsic/internal/messages"
	"github.com/smegg99/m3owsic/internal/store"
)

const testLink = "https://music.youtube.com/playlist?list=PLtest"

// fakeYouTube puts a yt-dlp on PATH that serves three videos. The last two are the same recording.
func fakeYouTube(t *testing.T) {
	t.Helper()
	for _, program := range []string{"ffmpeg", "fpcalc"} {
		if _, err := exec.LookPath(program); err != nil {
			t.Skip(program + " is not installed")
		}
	}
	dir := t.TempDir()
	for name, tones := range map[string]string{
		"aaaaaaaaaaa": "aevalsrc=0.3*sin(2*PI*t*(200+20*t))+0.3*sin(2*PI*t*(900-9*t)):d=30",
		"bbbbbbbbbbb": "aevalsrc=0.3*sin(2*PI*t*(700-5*t))+0.3*sin(2*PI*t*(150+31*t)):d=30",
	} {
		out, err := exec.Command("ffmpeg", "-v", "error", "-f", "lavfi", "-i", tones, "-c:a", "libopus", filepath.Join(dir, name+".webm")).CombinedOutput()
		if err != nil {
			t.Fatalf("%v: %s", err, out)
		}
	}
	files := map[string]string{
		"yt-dlp": `#!/bin/sh
cd '` + dir + `'
case "$*" in
*playlist?list=PLtest) cat list.json ;;
*watch?v=*)
	for last; do :; done
	cat "${last##*v=}.json" ;;
*--load-info-json*)
	while [ "$1" != -o ]; do shift; done
	id=$(sed 's/.*"id": "\([^"]*\)".*/\1/;q' "$(dirname "$2")/info.json")
	file=$id
	[ "$id" = ccccccccccc ] && file=bbbbbbbbbbb
	cp "$file.webm" "$(dirname "$2")/$id.webm" ;;
*) echo "ERROR: The playlist does not exist." >&2; exit 1 ;;
esac
`,
		"list.json": `{"id": "PLtest", "title": "Weeb", "playlist_count": 3, "entries": [
{"id": "aaaaaaaaaaa", "title": "A"}, {"id": "bbbbbbbbbbb", "title": "B"}, {"id": "ccccccccccc", "title": "C"}]}`,
	}
	for id, title := range map[string]string{"aaaaaaaaaaa": "Kanro - Insomnia", "bbbbbbbbbbb": "Kanro - Flowers", "ccccccccccc": "Kanro - Flowers again"} {
		files[id+".json"] = `{"id": "` + id + `", "title": "` + title + `", "channel": "Kanro", "duration": 30,
"formats": [{"format_id": "251", "acodec": "opus", "vcodec": "none", "abr": 128}]}`
	}
	for name, body := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", dir+":"+os.Getenv("PATH"))
}

// synced returns the home folder of a user with one synced playlist.
func synced(t *testing.T) string {
	t.Helper()
	home := isolate(t)
	fakeYouTube(t)
	syncTest(t, home)
	return home
}

// syncTest creates a config without pauses and syncs the test playlist.
func syncTest(t *testing.T, home string) (errOut string) {
	t.Helper()
	must(t, "init", "--library", "~/music", "--yes")
	path := configOf(home)
	body, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	body = append(body, "\ndownload:\n  pause_min: 0\n  pause_max: 0\n  min_free_gb: 0\n"...)
	if err := os.WriteFile(path, body, 0o600); err != nil {
		t.Fatal(err)
	}
	must(t, "add", testLink)
	_, errOut = must(t, "sync")
	return errOut
}

func must(t *testing.T, args ...string) (out, errOut string) {
	t.Helper()
	code, out, errOut := invoke(t, args...)
	if code != 0 {
		t.Fatalf("m3owsic %s: exit %d\n%s%s", strings.Join(args, " "), code, out, errOut)
	}
	return out, errOut
}

// answer runs a command with --json and decodes its answer.
func answer[T any](t *testing.T, args ...string) (out T) {
	t.Helper()
	body, errOut := must(t, append(args, "--json")...)
	if errOut != "" {
		t.Errorf("m3owsic %s --json wrote to stderr: %s", strings.Join(args, " "), errOut)
	}
	if err := json.Unmarshal([]byte(body), &out); err != nil {
		t.Fatalf("m3owsic %s: %v\n%s", strings.Join(args, " "), err, body)
	}
	return out
}

func refused(t *testing.T, code int, want string, args ...string) {
	t.Helper()
	got, out, errOut := invoke(t, args...)
	if got != code || !strings.Contains(errOut, want) || out != "" {
		t.Errorf("m3owsic %s: exit %d, stdout %q, stderr:\n%s\nwant exit %d and %q", strings.Join(args, " "), got, out, errOut, code, want)
	}
}

func exists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

func TestCommandsNeedAConfig(t *testing.T) {
	isolate(t)
	for _, args := range [][]string{
		{"add", testLink},
		{"remove", "x", "--keep-songs"},
		{"sync"},
		{"status"},
		{"dupes"},
		{"dupes", "resolve", "1", "2", "--same"},
		{"edit", "x"},
		{"restore", "x"},
		{"sweep", "--yes"},
		{"review"},
		{"play", "x"},
		{"mix", "x"},
		{"export", "x"},
		{"service", "install"},
	} {
		refused(t, 1, "m3owsic init", args...)
	}
}

func TestInit(t *testing.T) {
	home := isolate(t)
	refused(t, 2, "--library", "init")
	must(t, "init", "--yes")
	refused(t, 1, "already exists", "init", "--yes")
	if !exists(filepath.Join(home, "XDG_CONFIG_HOME", "m3owsic", "config.yaml")) {
		t.Error("no config file")
	}
}

func TestAddChecksTheLink(t *testing.T) {
	isolate(t)
	fakeYouTube(t)
	must(t, "init", "--yes")
	refused(t, 1, "not a YouTube playlist link", "add", "https://example.com")
	refused(t, 1, "does not exist", "add", "https://music.youtube.com/playlist?list=PLother")
	must(t, "add", testLink)
	refused(t, 1, "already tracked", "add", testLink, "--name", "Other")
	refused(t, 2, "<link>", "add")
}

func TestSyncAndStatus(t *testing.T) {
	home := synced(t)
	if !exists(filepath.Join(home, "music/Library/Kanro/Insomnia.opus")) || !exists(filepath.Join(home, "music/Playlists/Weeb.m3u8")) {
		t.Error("the song or its playlist file is missing")
	}
	status := answer[statusJSON](t, "status")
	if len(status.Playlists) != 1 || status.Playlists[0] != (playlistJSON{Name: "Weeb", Songs: 2}) || status.Songs != 2 || status.Unsorted != 2 || status.LastSync == nil {
		t.Errorf("status = %+v", status)
	}
	again := answer[resultJSON](t, "sync")
	if len(again.Added)+len(again.Duplicates)+len(again.Failed)+len(again.Problems) != 0 {
		t.Errorf("second sync = %+v", again)
	}
	if _, errOut := must(t, "status"); !strings.Contains(errOut, "Weeb") {
		t.Errorf("status output:\n%s", errOut)
	}
}

func TestSyncThatCannotReadPlaylistsFails(t *testing.T) {
	isolate(t)
	fakeYouTube(t)
	must(t, "init", "--yes", "--library", "~/music")
	must(t, "add", testLink)
	t.Setenv("PATH", t.TempDir())
	refused(t, 1, "did not finish", "sync")
}

func TestRemoveNeedsADecision(t *testing.T) {
	home := synced(t)
	refused(t, 2, "--keep-songs, --trash-songs", "remove", "Weeb")
	refused(t, 2, "only one of", "remove", "Weeb", "--keep-songs", "--trash-songs")
	refused(t, 1, "Known: Weeb", "remove", "Wob", "--keep-songs")
	if got := answer[statusJSON](t, "status"); len(got.Playlists) != 1 {
		t.Errorf("playlists = %+v, want no change", got.Playlists)
	}
	must(t, "remove", "weeb", "--trash-songs")
	if exists(filepath.Join(home, "music/Library/Kanro/Insomnia.opus")) {
		t.Error("the song is still in the library")
	}
	got := answer[statusJSON](t, "status")
	if len(got.Playlists) != 0 || len(got.Trashed) != 2 || got.Songs != 0 {
		t.Errorf("status = %+v", got)
	}
	must(t, "restore", "insomnia")
	if !exists(filepath.Join(home, "music/Library/Kanro/Insomnia.opus")) {
		t.Error("the song did not come back")
	}
}

func TestEdit(t *testing.T) {
	home := synced(t)
	code, _, errOut := invoke(t, "edit", "kanro", "--title", "X")
	if code != 2 || !strings.Contains(errOut, "1  Kanro - Insomnia") || !strings.Contains(errOut, "2  Kanro - Flowers") {
		t.Errorf("ambiguous song: exit %d\n%s", code, errOut)
	}
	refused(t, 1, "no song matches", "edit", "nothing like this", "--title", "X")
	refused(t, 2, "--title", "edit", "insomnia")

	song := answer[songJSON](t, "edit", "insomnia", "--artist", "Kanro & Friends", "--genre", "Riddim", "--secondary", "Brostep, Color Bass")
	if song.Artist != "Kanro & Friends" || strings.Join(song.Genres, "|") != "Riddim|Brostep|Color Bass" {
		t.Errorf("song = %+v", song)
	}
	if !exists(filepath.Join(home, "music/Library/Kanro & Friends/Insomnia.opus")) {
		t.Error("the file did not follow the new artist")
	}
	list, err := os.ReadFile(filepath.Join(home, "music/Playlists/Weeb.m3u8"))
	if err != nil || !strings.Contains(string(list), "../Library/Kanro & Friends/Insomnia.opus") {
		t.Errorf("playlist file, %v:\n%s", err, list)
	}
	song = answer[songJSON](t, "edit", "insomnia", "--genre", "color bass")
	if strings.Join(song.Genres, "|") != "Color Bass|Brostep" {
		t.Errorf("genres = %v", song.Genres)
	}
	refused(t, 2, "--kind", "edit", "insomnia", "--kind", "opera")
	if song = answer[songJSON](t, "edit", "insomnia", "--kind", "mix"); song.Kind != library.Set {
		t.Errorf("kind = %q", song.Kind)
	}
	if songs := answer[playJSON](t, "play", "Weeb").Songs; len(songs) != 1 {
		t.Errorf("a shuffle plays %d songs, a mix is one of them", len(songs))
	}
	if songs := answer[playJSON](t, "play", "Weeb", "--ordered").Songs; len(songs) != 2 {
		t.Errorf("the playlist in order has %d songs", len(songs))
	}
	if again := answer[resultJSON](t, "sync"); len(again.Added)+len(again.Unwanted) != 0 {
		t.Errorf("sync after edit = %+v", again)
	}
}

func TestDupes(t *testing.T) {
	synced(t)
	got := answer[dupesJSON](t, "dupes")
	if len(got.Skipped) != 1 || len(got.Uncertain) != 0 {
		t.Fatalf("dupes = %+v", got)
	}
	a, b := fmt.Sprint(got.Skipped[0].A.ID), fmt.Sprint(got.Skipped[0].B.ID)
	refused(t, 2, "--same, --different", "dupes", "resolve", a, b)
	refused(t, 1, "not listed", "dupes", "resolve", "1", "99", "--same")
	must(t, "dupes", "resolve", a, b, "--different")
	if status := answer[statusJSON](t, "status"); status.Songs != 3 {
		t.Errorf("songs = %d, want 3", status.Songs)
	}
	must(t, "sync")
	if got := answer[dupesJSON](t, "dupes"); len(got.Skipped)+len(got.Uncertain) != 0 {
		t.Errorf("dupes after the decision = %+v", got)
	}
}

func TestOnlyOneWriter(t *testing.T) {
	home := synced(t)
	a, err := app.Open(t.Context(), filepath.Join(home, "XDG_CONFIG_HOME", "m3owsic", "config.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = a.Close() }()
	release, err := a.Lock()
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	refused(t, 1, "another m3owsic", "sync")
	refused(t, 1, "another m3owsic", "edit", "insomnia", "--title", "X")
	must(t, "status")
}

func TestStatusListsProblems(t *testing.T) {
	home := synced(t)
	a, err := app.Open(t.Context(), filepath.Join(home, "XDG_CONFIG_HOME", "m3owsic", "config.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = a.Close() }()
	err = a.Store.InTx(t.Context(), func(tx *store.Tx) error {
		return errors.Join(tx.ReplaceProblems([]store.Problem{{Kind: "missing", Detail: "12/20"}}),
			tx.AddAttempt("aaaaaaaaaaa", "Kanro - Fantasy", time.UnixMilli(1)), tx.AddAttempt("not-in-list", "Other", time.UnixMilli(1)),
			tx.SavePair(library.Pair{A: "aaaaaaaaaaa", B: "bbbbbbbbbbb", Score: 0.9, Verdict: library.PairUncertain}))
	})
	if err != nil {
		t.Fatal(err)
	}
	got := answer[statusJSON](t, "status")
	if len(got.Problems) != 1 || got.Problems[0].Kind != "missing" || !strings.Contains(got.Problems[0].Message, "--accept-missing") || got.Uncertain != 1 {
		t.Errorf("status = %+v", got)
	}
	if len(got.Missing) != 1 || got.Missing[0].Title != "Kanro - Fantasy" {
		t.Errorf("missing = %+v", got.Missing)
	}
	if _, _, errOut := invoke(t, "status", "--missing"); !strings.Contains(errOut, "Kanro - Fantasy") || strings.Contains(errOut, "last sync") {
		t.Errorf("status --missing:\n%s", errOut)
	}
	if code, _, errOut := invoke(t, "status", "--lang", "pl"); code != 0 || !strings.Contains(errOut, "Brakujące pliki utworów: 12/20") {
		t.Errorf("Polish status, exit %d:\n%s", code, errOut)
	}
}

func TestPrompts(t *testing.T) {
	var out bytes.Buffer
	p := &terminal{in: strings.NewReader("\nnew\ny\nno\n"), out: &out, words: messages.Localizer("en")}
	kept, errA := p.Text(t.Context(), "Artist", "Kanro")
	changed, errB := p.Text(t.Context(), "Title", "Old")
	yes, errC := p.Confirm(t.Context(), "Sure?")
	no, errD := p.Confirm(t.Context(), "Sure?")
	if err := errors.Join(errA, errB, errC, errD); err != nil {
		t.Fatal(err)
	}
	if kept != "Kanro" || changed != "new" || !yes || no {
		t.Errorf("answers = %q, %q, %v, %v", kept, changed, yes, no)
	}
	if want := "Artist [Kanro]: Title [Old]: Sure? [y/N] Sure? [y/N] "; out.String() != want {
		t.Errorf("questions = %q, want %q", out.String(), want)
	}
	if _, err := p.Confirm(t.Context(), "Sure?"); err == nil {
		t.Error("the end of the input counted as an answer")
	}
}

func configOf(home string) string {
	return filepath.Join(home, "XDG_CONFIG_HOME", "m3owsic", "config.yaml")
}

func TestRemoveWithEqualNames(t *testing.T) {
	home := synced(t)
	body, err := os.ReadFile(configOf(home))
	if err != nil {
		t.Fatal(err)
	}
	dir, _, _ := strings.Cut(os.Getenv("PATH"), ":")
	program, err := os.ReadFile(filepath.Join(dir, "yt-dlp"))
	if err != nil {
		t.Fatal(err)
	}
	program = bytes.Replace(program, []byte("*playlist?list=PLtest)"), []byte("*playlist?list=PLnew) sed s/PLtest/PLnew/ list.json ;;\n*playlist?list=PLtest)"), 1)
	if err := os.WriteFile(filepath.Join(dir, "yt-dlp"), program, 0o700); err != nil {
		t.Fatal(err)
	}
	// The user replaced the playlist by hand and used its name again.
	if err := os.WriteFile(configOf(home), bytes.Replace(body, []byte("PLtest"), []byte("PLnew"), 1), 0o600); err != nil {
		t.Fatal(err)
	}
	must(t, "sync")
	refused(t, 1, "PLtest", "remove", "weeb", "--keep-songs")
	must(t, "remove", "PLtest", "--keep-songs")
	if body, err := os.ReadFile(configOf(home)); err != nil || !strings.Contains(string(body), "PLnew") {
		t.Errorf("the new playlist left the config, %v:\n%s", err, body)
	}
	must(t, "remove", "Weeb", "--keep-songs")
	if body, err := os.ReadFile(configOf(home)); err != nil || strings.Contains(string(body), "PLnew") {
		t.Errorf("the new playlist is still in the config, %v:\n%s", err, body)
	}
}

func TestTextFromYouTubeCannotControlTheTerminal(t *testing.T) {
	home := isolate(t)
	fakeYouTube(t)
	dir, _, _ := strings.Cut(os.Getenv("PATH"), ":")
	path := filepath.Join(dir, "aaaaaaaaaaa.json")
	body, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, bytes.Replace(body, []byte("Insomnia"), []byte(`Inso\u001b[2J\u0007mnia`), 1), 0o600); err != nil {
		t.Fatal(err)
	}
	errOut := syncTest(t, home)
	_, more := must(t, "dupes")
	if strings.ContainsAny(errOut+more, "\x1b\a") {
		t.Errorf("control characters: %q", errOut+more)
	}
	for _, song := range answer[playJSON](t, "play", "Weeb", "--ordered").Songs {
		if strings.ContainsAny(song.Title, "\x1b\a") {
			t.Errorf("title %q", song.Title)
		}
	}
}

func TestInitRefusesOpenCookiesFile(t *testing.T) {
	home := isolate(t)
	cookies := filepath.Join(home, "cookies.txt")
	if err := os.WriteFile(cookies, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	refused(t, 1, "chmod 600", "init", "--yes", "--cookies", cookies)
	if exists(filepath.Join(home, "XDG_CONFIG_HOME", "m3owsic", "config.yaml")) {
		t.Error("a config that cannot be loaded was left behind")
	}
}

func TestUpgradeNeedsLogin(t *testing.T) {
	synced(t)
	refused(t, 1, "m3owsic login", "upgrade", "--yes")
}

func TestRemoveDeletesSongsForGood(t *testing.T) {
	home := synced(t)
	refused(t, 2, "--delete-songs", "remove", "Weeb", "--keep-songs", "--delete-songs")
	done := answer[struct{ Deleted, Trashed []songJSON }](t, "remove", "Weeb", "--delete-songs")
	if len(done.Deleted) != 2 || len(done.Trashed) != 0 {
		t.Errorf("removed %+v", done)
	}
	left := 0
	_ = filepath.WalkDir(filepath.Join(home, "music"), func(path string, _ os.DirEntry, _ error) error {
		if strings.HasSuffix(path, ".opus") {
			left++
		}
		return nil
	})
	if left != 0 {
		t.Errorf("%d songs are still on the disk", left)
	}
}
