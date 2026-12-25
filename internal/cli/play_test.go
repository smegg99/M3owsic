// internal/cli/play_test.go

package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/smegg99/m3owsic/internal/app"
)

func TestPlay(t *testing.T) {
	home := synced(t)
	calls := filepath.Join(t.TempDir(), "calls")
	fakeProgram(t, "xdg-open", `cat "$1" > '`+calls+"'")

	songs := answer[playJSON](t, "play", "weeb", "--ordered")
	if songs.Name != "Weeb" || len(songs.Songs) != 2 || songs.Songs[0].Title != "Insomnia" || exists(calls) {
		t.Errorf("play --json = %+v, player started = %v", songs, exists(calls))
	}
	must(t, "play", "weeb", "--ordered")
	body, err := os.ReadFile(calls)
	if err != nil || !strings.HasPrefix(string(body), "#EXTM3U\n#EXTINF:30,Kanro - Insomnia\n"+home+"/music/Library/Kanro/Insomnia.opus\n") {
		t.Errorf("the player got, %v:\n%s", err, body)
	}
	refused(t, 1, "Known: Weeb", "play", "wob")
}

func TestMix(t *testing.T) {
	home := synced(t)
	refused(t, 1, "ant auth login", "mix", "calm", "--no-play")
	requests := fakeAPI(t)
	refused(t, 2, "1-500", "mix", "calm", "--count", "0")
	refused(t, 2, "--save", "mix", "calm", "--save", " ")
	if *requests != 0 {
		t.Errorf("%d paid requests for wrong commands", *requests)
	}

	got := answer[mixJSON](t, "mix", "calm", "--save", "Night Drive")
	file := filepath.Join(home, "music/Mixes/Night Drive.m3u8")
	if len(got.Songs) != 2 || got.Songs[0].Title != "Flowers" || got.Saved != "Night Drive" || !exists(file) {
		t.Errorf("mix = %+v, file exists = %v", got, exists(file))
	}
	paid := *requests
	refused(t, 1, "already exists", "mix", "calm", "--save", "night drive")
	if *requests != paid {
		t.Error("a taken name was found only after a paid request")
	}
	if songs := answer[playJSON](t, "play", "mix:night drive", "--ordered"); len(songs.Songs) != 2 {
		t.Errorf("play = %+v", songs)
	}
	status := answer[statusJSON](t, "status")
	if len(status.Mixes) != 1 || status.Mixes[0] != (playlistJSON{"Night Drive", 2}) || len(status.Genres) != 0 {
		t.Errorf("status: mixes %+v, genres %+v", status.Mixes, status.Genres)
	}
	refused(t, 2, "--keep-songs", "remove", "night drive")
	must(t, "remove", "night drive", "--trash-songs")
	if exists(file) || answer[statusJSON](t, "status").Songs != 2 {
		t.Error("the mix is still there, or songs of a playlist left with it")
	}
}

func TestRemoveMixAsksAboutItsSongs(t *testing.T) {
	home := synced(t)
	fakeAPI(t)
	must(t, "mix", "calm", "--save", "Night", "--no-play")
	must(t, "remove", "Weeb", "--trash-songs")
	if songs := answer[statusJSON](t, "status").Songs; songs != 2 {
		t.Fatalf("the mix kept %d songs", songs)
	}

	library := filepath.Join(home, "music")
	if err := os.Rename(library, library+"-away"); err != nil {
		t.Fatal(err)
	}
	if code, out, errOut := invoke(t, "remove", "Night", "--keep-songs"); code != 1 || out != "" || strings.Contains(errOut, "Stopped") {
		t.Errorf("without the library: exit %d\n%s%s", code, out, errOut)
	}
	if err := os.Rename(library+"-away", library); err != nil {
		t.Fatal(err)
	}

	must(t, "remove", "Night", "--keep-songs")
	must(t, "sync")
	if status := answer[statusJSON](t, "status"); status.Songs != 2 || len(status.Mixes) != 0 {
		t.Errorf("status = %+v", status)
	}
}

func TestMixDuringASync(t *testing.T) {
	home := synced(t)
	requests := fakeAPI(t)
	a, err := app.Open(t.Context(), configOf(home))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = a.Close() }()
	release, err := a.Lock()
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	refused(t, 1, "", "mix", "calm", "--save", "Night", "--no-play")
	if *requests != 0 {
		t.Error("the mix was paid for before it was clear that it cannot be saved")
	}
}

func TestRename(t *testing.T) {
	home := synced(t)
	fakeAPI(t)
	must(t, "mix", "calm", "--save", "Night", "--no-play")
	body, err := os.ReadFile(configOf(home))
	if err != nil {
		t.Fatal(err)
	}
	export := "\nexport:\n  car:\n    path: " + home + "/usb\n    include: [Weeb, mix:Night]\n"
	if err := os.WriteFile(configOf(home), append(body, export...), 0o600); err != nil {
		t.Fatal(err)
	}

	must(t, "rename", "weeb", "Anime: best")
	must(t, "rename", "night", "Night Drive")
	must(t, "rename", "night drive", "Night drive")
	must(t, "rename", "Night drive", "Night Drive")
	refused(t, 1, "Known: Anime: best", "rename", "Weeb", "X")
	check := func() {
		t.Helper()
		status := answer[statusJSON](t, "status")
		if len(status.Playlists) != 1 || status.Playlists[0].Name != "Anime: best" || len(status.Mixes) != 1 || status.Mixes[0].Name != "Night Drive" {
			t.Errorf("playlists %+v, mixes %+v", status.Playlists, status.Mixes)
		}
		files, err := os.ReadDir(filepath.Join(home, "music/Playlists"))
		if err != nil || len(files) != 1 || !strings.HasPrefix(files[0].Name(), "Anime") {
			t.Errorf("playlist files: %v, %v", files, err)
		}
	}
	check()
	must(t, "sync") // the title on YouTube must not come back
	check()
	if body, err = os.ReadFile(configOf(home)); err != nil || !strings.Contains(string(body), "include: ['Anime: best', mix:Night Drive]") {
		t.Errorf("the export still has the old names, %v:\n%s", err, body)
	}
}
