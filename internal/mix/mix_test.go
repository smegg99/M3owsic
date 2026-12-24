// internal/mix/mix_test.go

package mix

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/smegg99/m3owsic/internal/ask"
	"github.com/smegg99/m3owsic/internal/config"
	"github.com/smegg99/m3owsic/internal/library"
)

var now = time.Date(2026, 12, 24, 0, 0, 0, 0, time.UTC)

func song(id int, mood string, energy, daysAgo int, genres ...string) library.Track {
	return library.Track{
		ID: library.TrackID(id), Artist: "A", Title: string(rune('a' + id)), Path: "Library/A/" + string(rune('a'+id)) + ".opus",
		Mood: mood, Energy: energy, AddedAt: now.AddDate(0, 0, -daysAgo), Genres: genres, State: library.Active,
	}
}

func suits(t library.Track, vocals string, tempo int, situations ...string) library.Track {
	t.Vocals, t.Tempo, t.GoodFor = vocals, tempo, situations
	return t
}

var songs = []library.Track{
	suits(song(1, "dark", 5, 100, "Riddim"), "sung", 150, "party", "workout"),
	suits(song(2, "dreamy", 2, 10, "Color Bass", "House"), "none", library.NoBeat, "focus"),
	song(3, "calm", 4, 20, "House"),
	song(4, "", 0, 1),
}

func ids(tracks []library.Track) (all []int) {
	for _, t := range tracks {
		all = append(all, int(t.ID))
	}
	return all
}

func TestSelect(t *testing.T) {
	families := map[string]string{"Riddim": "Dubstep", "Color Bass": "Dubstep"}
	for name, c := range map[string]struct {
		mix  config.Mix
		want []int
	}{
		"everything, newest first": {config.Mix{}, []int{4, 2, 3, 1}},
		"primary or secondary":     {config.Mix{Genres: []string{"house"}}, []int{2, 3}},
		"family":                   {config.Mix{Genres: []string{"Dubstep"}}, []int{2, 1}},
		"exclude wins":             {config.Mix{Genres: []string{"Dubstep"}, Exclude: []string{"House"}}, []int{1}},
		"exclude a family":         {config.Mix{Exclude: []string{"Dubstep"}}, []int{4, 3}},
		"unsorted":                 {config.Mix{Genres: []string{"Unsorted"}}, []int{4}},
		"moods":                    {config.Mix{Moods: []string{"dark", "calm"}}, []int{3, 1}},
		"energy range":             {config.Mix{Energy: "2-4"}, []int{2, 3}},
		"one energy":               {config.Mix{Energy: "5"}, []int{1}},
		"vocals":                   {config.Mix{Vocals: []string{"none", "samples"}}, []int{2}},
		"good for":                 {config.Mix{GoodFor: []string{"party", "focus"}}, []int{2, 1}},
		"added within":             {config.Mix{AddedWithin: "15d"}, []int{4, 2}},
	} {
		if got := ids(Select(c.mix, songs, families, now)); !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s: %v, want %v", name, got, c.want)
		}
	}
}

type claude struct {
	prompt string
	reply  []int
	err    error
}

func (c *claude) Ask(_ context.Context, r ask.Request, out any) error {
	c.prompt = r.Prompt
	if c.err != nil {
		return c.err
	}
	body, err := json.Marshal(map[string]any{"songs": c.reply})
	return errors.Join(err, json.Unmarshal(body, out))
}

func TestBuild(t *testing.T) {
	c := &claude{reply: []int{3, 9, 1, 3, 0, 2}}
	got, err := Build(t.Context(), c, "calm evening", songs, 2)
	if err != nil || !reflect.DeepEqual(ids(got), []int{3, 1}) {
		t.Errorf("got %v, %v", ids(got), err)
	}
	for _, line := range []string{
		"Description: calm evening\n", `[1,"A","b","Riddim","dark",5,150,"sung","party, workout"]`,
		`[2,"A","c","Color Bass, House","dreamy",2,null,"none","focus"]`, `[4,"A","e","",null,null,null,null,""]`,
	} {
		if !strings.Contains(c.prompt, line) {
			t.Errorf("%s is missing in\n%s", line, c.prompt)
		}
	}
	c.reply = []int{77}
	if _, err := Build(t.Context(), c, "x", songs, 2); !errors.Is(err, ErrNothingFits) {
		t.Errorf("got %v", err)
	}
	if _, err := Build(t.Context(), c, "x", nil, 2); !errors.Is(err, ErrNothingFits) {
		t.Errorf("got %v", err)
	}
	c.err = ask.ErrNoAccess
	if _, err := Build(t.Context(), c, "x", songs, 2); !errors.Is(err, ask.ErrNoAccess) {
		t.Errorf("got %v", err)
	}
}

func TestFind(t *testing.T) {
	all := []library.PlaylistFile{
		{Kind: library.Playlists, Name: "Riddim"},
		{Kind: library.Genres, Name: "Riddim"},
		{Kind: library.Mixes, Name: "Night Drive"},
		{Kind: library.Playlists, Name: "genre: a history"},
	}
	for name, want := range map[string]int{
		"night drive": 2, "genre:riddim": 1, "playlist:Riddim": 0, "mix: Night Drive": 2, "genre: a history": 3,
	} {
		if got, err := Find(name, all); err != nil || !reflect.DeepEqual(got, all[want]) {
			t.Errorf("%s: %+v, %v", name, got, err)
		}
	}
	var several AmbiguousError
	if _, err := Find("Riddim", all); !errors.As(err, &several) || !reflect.DeepEqual(several.Names, []string{"playlist:Riddim", "genre:Riddim"}) {
		t.Errorf("got %v", err)
	}
	if _, err := Find("genre:Night Drive", all); !errors.Is(err, ErrUnknown) {
		t.Errorf("got %v", err)
	}
}

// player puts a program on PATH that writes its arguments to a file.
func player(t *testing.T, name string) (calls string) {
	t.Helper()
	dir := t.TempDir()
	calls = filepath.Join(dir, "calls")
	if err := os.WriteFile(filepath.Join(dir, name), []byte("#!/bin/sh\necho \"$@\" >> '"+calls+"'\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+":"+os.Getenv("PATH"))
	return calls
}

func read(t *testing.T, path string) string {
	t.Helper()
	body, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(body)
}

func TestPlay(t *testing.T) {
	root, run := t.TempDir(), filepath.Join(t.TempDir(), "m3owsic")
	if err := os.MkdirAll(filepath.Join(root, "Library/A"), 0o755); err != nil {
		t.Fatal(err)
	}
	for _, s := range songs[:2] {
		if err := os.WriteFile(filepath.Join(root, s.Path), nil, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	list := filepath.Join(run, "play.m3u8")

	calls := player(t, "xdg-open")
	if err := (Player{RuntimeDir: run}).Play(t.Context(), songs, root); err != nil {
		t.Fatal(err)
	}
	if got := read(t, calls); got != list+"\n" {
		t.Errorf("xdg-open got %q", got)
	}
	want := "#EXTM3U\n#EXTINF:0,A - b\n" + root + "/Library/A/b.opus\n#EXTINF:0,A - c\n" + root + "/Library/A/c.opus\n"
	if got := read(t, list); got != want {
		t.Errorf("list = %q, want only the songs that exist: %q", got, want)
	}

	calls = player(t, "tune")
	if err := (Player{Command: []string{"tune", "--quiet", "--list={playlist}"}, RuntimeDir: run}).Play(t.Context(), songs, root); err != nil {
		t.Fatal(err)
	}
	if got := read(t, calls); got != "--quiet --list="+list+"\n" {
		t.Errorf("tune got %q", got)
	}

	calls = player(t, "silent")
	silent := Player{Command: []string{"silent", "{playlist}"}, RuntimeDir: run}
	for _, none := range [][]library.Track{nil, songs[2:]} {
		if err := silent.Play(t.Context(), none, root); !errors.Is(err, ErrNoSongs) {
			t.Errorf("got %v", err)
		}
	}
	if _, err := os.Stat(calls); err == nil {
		t.Error("the player started without songs")
	}
	if err := (Player{Command: []string{"no-such-player"}, RuntimeDir: run}).Play(t.Context(), songs, root); err == nil {
		t.Error("a missing player is no error")
	}
}

func TestFindPrefersTheExactName(t *testing.T) {
	all := []library.PlaylistFile{{Kind: library.Playlists, Name: "Weeb"}, {Kind: library.Playlists, Name: "weeb"}}
	for _, name := range []string{"weeb", "playlist:weeb", "Weeb", "playlist:Weeb"} {
		if got, err := Find(name, all); err != nil || "playlist:"+got.Name != "playlist:"+strings.TrimPrefix(name, "playlist:") {
			t.Errorf("%s: %q, %v", name, got.Name, err)
		}
	}
	var several AmbiguousError
	if _, err := Find("WEEB", all); !errors.As(err, &several) || len(several.Names) != 2 {
		t.Errorf("WEEB: %v", err)
	}
	if _, err := Find("playlist:WEEB", all); !errors.As(err, &several) {
		t.Errorf("playlist:WEEB: %v", err)
	}
}
