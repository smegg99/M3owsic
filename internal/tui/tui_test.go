// internal/tui/tui_test.go

package tui

import (
	"context"
	"errors"
	"fmt"
	"image"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/smegg99/s99term"

	"github.com/smegg99/m3owsic/internal/genre"
	"github.com/smegg99/m3owsic/internal/library"
	"github.com/smegg99/m3owsic/internal/messages"
	"github.com/smegg99/m3owsic/internal/youtube"
)

// fake is a library in memory. Fields that a test does not set stay empty.
type fake struct {
	asked  genre.GroupOptions
	lib    Library
	broken error // returned by every change
	calls  []string
	played []library.Track
	genres map[library.TrackID][]string
	bare   bool // playlists have no covers
}

func (f *fake) did(call string) error { f.calls = append(f.calls, call); return f.broken }

func (f *fake) Load(context.Context) (Library, error) { return f.lib, f.broken }

func (*fake) Cover(context.Context, library.Track) (image.Image, error) {
	return image.NewRGBA(image.Rect(0, 0, 4, 4)), nil
}

func (f *fake) ListCover(_ context.Context, l List) (image.Image, error) {
	if f.bare {
		return nil, errors.New("no cover")
	}
	return image.NewRGBA(image.Rect(0, 0, len(l.Songs), 5)), f.did("cover of " + l.Name)
}

func (f *fake) SetGenres(_ context.Context, songs []library.TrackID, genres []string) error {
	f.lib.Songs = slices.Clone(f.lib.Songs)
	for _, id := range songs {
		f.genres[id] = genres
		f.lib.Songs[id-1].Genres, f.lib.Songs[id-1].GenreState = genres, library.GenreByPerson
	}
	return f.did("genres")
}

func (f *fake) SetNames(_ context.Context, _ library.TrackID, artist, title string) error {
	return f.did("names " + artist + "/" + title)
}

func (f *fake) SetKind(_ context.Context, songs []library.TrackID, kind library.Kind) error {
	return f.did(fmt.Sprint("kind ", kind, songs))
}

func (f *fake) Discard(_ context.Context, songs []library.TrackID, fate library.Fate) error {
	return f.did(fmt.Sprint("discard ", songs, fate == library.DeleteSongs))
}
func (f *fake) Restore(context.Context, library.TrackID) error { return f.did("restore") }
func (f *fake) Resolve(_ context.Context, _ Pair, same bool) error {
	if same {
		return f.did("same")
	}
	return f.did("different")
}

func (f *fake) Play(_ context.Context, songs []library.Track) error {
	f.played = songs
	return f.did("play")
}

func (f *fake) Mix(context.Context, string) ([]library.Track, error) {
	return f.lib.Songs[:2], f.did("mix")
}

func (f *fake) SaveMix(_ context.Context, name string, _ []library.Track) error {
	return f.did("save mix " + name)
}

func (f *fake) AddPlaylist(_ context.Context, link string) (string, int, error) {
	return "New", 3, f.did("add " + link)
}

func (f *fake) RenameList(_ context.Context, l List, name string) error {
	return f.did("rename " + l.Name + " to " + name)
}

func (f *fake) RemoveList(_ context.Context, l List, songs library.Fate) (int, error) {
	call := map[library.Fate]string{library.KeepSongs: "remove ", library.TrashSongs: "trash ", library.DeleteSongs: "delete "}[songs]
	return 2 * int(songs), f.did(call + l.Name)
}

func (f *fake) Export(_ context.Context, target string, p Progress) (copied, leftOut int, err error) {
	p("Asking Claude", 1, 2)
	return 2, 0, f.did("export " + target)
}

func (f *fake) Sync(_ context.Context, p Progress) ([]string, error) {
	p("Asking Claude", 1, 2)
	return []string{"2 new songs"}, f.did("sync")
}

func (*fake) Browsers() []youtube.Browser {
	return []youtube.Browser{{Name: "Brave", Source: "brave:/b"}, {Name: "Firefox", Source: "firefox:/f"}}
}

func (f *fake) SignIn(_ context.Context, b youtube.Browser) error {
	return f.did("sign in " + b.Source)
}

func (f *fake) SetVolume(_ context.Context, level string, p Progress) (int, error) {
	p("Listening", 1, 2)
	return 7, f.did("volume " + level)
}

func (f *fake) Suggest(_ context.Context, model string, o genre.GroupOptions, _ Progress) (genre.Proposal, error) {
	f.asked = o
	return genre.Proposal{Draft: genre.Draft{Genres: someGenres()}}, f.did("suggest " + model)
}

func (f *fake) Recheck(_ context.Context, model string, songs []library.TrackID, _ Progress) (int, error) {
	return 1, f.did(fmt.Sprint("recheck ", model, songs))
}

func (*fake) Arrange(_ context.Context, d genre.Draft) (genre.Proposal, error) {
	return genre.Proposal{Draft: d}, nil
}

func (f *fake) AcceptGenres(_ context.Context, proposal genre.Proposal, p Progress) error {
	p("Asking Claude", 1, 2)
	f.lib.Genres = proposal.Genres
	return f.did("accept")
}

func (*fake) Explain(err error) string { return "explained: " + err.Error() }

func someGenres() []library.Genre {
	return []library.Genre{
		{Name: "Future Bass", Styles: []string{"Future Bass", "Kawaii Future Bass"}},
		{Name: "Dubstep", Styles: []string{"Melodic Dubstep"}},
		{Name: "Hyperpop"},
	}
}

func someSongs() []library.Track {
	return []library.Track{
		{
			ID: 1, Artist: "Dakku", Title: "Fragments", Album: "Fragments", Codec: "opus", Bitrate: 261, Genres: []string{"Future Bass", "Dubstep"}, State: library.Active, GenreState: library.GenreAuto, Mood: "dreamy", Energy: 3,
			Vocals: "sung", GoodFor: []string{"focus", "driving"}, Tempo: 128, Duration: 65 * time.Minute, Kind: library.Song,
		},
		{ID: 2, Artist: "Kanro", Title: "Harder", Codec: "opus", Bitrate: 130, State: library.Active, GenreState: library.GenreReview},
		{ID: 3, Artist: "Zażółć x 矛盾 and many other artists with long names", Title: "A very long title that does not fit into one line of the list at all", State: library.Active, GenreState: library.GenreReview},
	}
}

func newFake() *fake {
	songs := someSongs()
	return &fake{genres: map[library.TrackID][]string{}, lib: Library{
		Songs: songs, Genres: someGenres(), Model: "claude-sonnet-5-5",
		Styles: map[library.TrackID][]string{2: {"Melodic Dubstep"}},
		Lists: []List{
			{Kind: library.Playlists, Name: "Weeb", Songs: songs},
			{Kind: library.Genres, Name: "Future Bass", Fixed: true, Songs: songs[:1]},
			{Kind: library.Mixes, Name: "Evening", Songs: songs[1:]},
			{Kind: Trash, Fixed: true, Songs: songs[:1]},
		},
		Pairs: []Pair{{songs[0], songs[1]}}, Missing: []string{"Gone"},
		Targets: []string{"car"}, Models: map[library.TrackID]string{1: "claude-sonnet-5-5", 2: "claude-sonnet-5-5", 3: "claude-sonnet-5-5"},
		Suggest: genre.GroupOptions{Detail: "balanced"},
	}}
}

// screen drives the model like Bubble Tea does, one command after another.
type screen struct {
	t    *testing.T
	m    *Model
	quit bool
}

func open(t *testing.T, src Source, lang string, width, height int) *screen {
	t.Helper()
	palette := s99term.Palette{
		Accent: lipgloss.Color("#c73378"), Muted: lipgloss.Color("8"), Line: lipgloss.Color("8"),
		Good: lipgloss.Color("2"), Bad: lipgloss.Color("1"), Warn: lipgloss.Color("3"),
	}
	now := func() time.Time { return time.Date(2026, 12, 24, 12, 0, 0, 0, time.UTC) }
	s := &screen{t: t, m: New(t.Context(), src, messages.Localizer(lang), palette, now)}
	s.send(tea.WindowSizeMsg{Width: width, Height: height})
	return s
}

func opened(t *testing.T, src Source) *screen {
	t.Helper()
	s := open(t, src, "en", 120, 40)
	s.run(s.m.load)
	return s
}

func (s *screen) send(msg tea.Msg) {
	_, cmd := s.m.Update(msg)
	s.m.View() // Bubble Tea draws before the command has finished
	s.run(cmd)
}

// run feeds the results of a command back. Animations are left out, because they never end.
func (s *screen) run(cmd tea.Cmd) {
	if cmd == nil {
		return
	}
	switch msg := cmd().(type) {
	case tea.BatchMsg:
		for _, c := range msg {
			s.run(c)
		}
	case tea.QuitMsg:
		s.quit = true
	case loadedMsg, coverMsg, savedMsg, doneMsg, progressMsg, playedMsg, arrangedMsg:
		s.send(msg)
	}
}

func (s *screen) press(keys ...string) {
	special := map[string]rune{
		"enter": tea.KeyEnter, "esc": tea.KeyEscape, "tab": tea.KeyTab, "up": tea.KeyUp, "down": tea.KeyDown,
		"left": tea.KeyLeft, "right": tea.KeyRight, "space": tea.KeySpace,
	}
	for _, k := range keys {
		if code, ok := special[k]; ok {
			s.send(tea.KeyPressMsg{Code: code})
			continue
		}
		for _, r := range k {
			s.send(tea.KeyPressMsg{Code: r, Text: string(r)})
		}
	}
}

func (s *screen) text() string {
	content, _ := s.m.render()
	return ansi.Strip(content)
}

func (s *screen) shows(parts ...string) {
	s.t.Helper()
	for _, part := range parts {
		if !strings.Contains(s.text(), part) {
			s.t.Errorf("%q is not on the screen:\n%s", part, s.text())
		}
	}
}

// inTime runs a test with a clock that does not wait for blinking cursors.
func inTime(t *testing.T, test func(t *testing.T)) { t.Helper(); synctest.Test(t, test) }

func TestEveryFrameFitsTheTerminal(t *testing.T) {
	inTime(t, func(t *testing.T) {
		states := map[string][]string{
			"songs": {}, "search": {"/", "zzz"}, "selected": {"space", "space"}, "genre": {"g"}, "names": {"e"}, "help": {"?"}, "long": {"v"}, "type": {"t"}, "remove songs": {"a", "d"}, "browser": {"4", "b"}, "volume": {"o"},
			"lists": {"2"}, "inside a list": {"2", "enter"}, "mix": {"2", "m", "calm", "enter"}, "remove": {"2", "d"},
			"genres": {"3"}, "suggest": {"3", "n"}, "recheck": {"4", "c"}, "draft": {"3", "d"}, "merge": {"3", "m"}, "to do": {"4"}, "decide": {"4", "enter"},
		}
		for _, lang := range []string{"en", "pl"} {
			for _, size := range [][2]int{{40, 10}, {60, 16}, {80, 24}, {120, 40}, {220, 60}} {
				for name, keys := range states {
					s := open(t, newFake(), lang, size[0], size[1])
					s.run(s.m.load)
					s.press(keys...)
					s.fits(lang + " " + name)
				}
			}
		}
	})
}

func (s *screen) fits(name string) {
	s.t.Helper()
	lines := strings.Split(s.text(), "\n")
	if len(lines) != s.m.height {
		s.t.Errorf("%s at %dx%d: %d lines", name, s.m.width, s.m.height, len(lines))
	}
	for i, line := range lines {
		if w := ansi.StringWidth(line); w != s.m.width {
			s.t.Errorf("%s at %dx%d: line %d is %d wide: %q", name, s.m.width, s.m.height, i, w, line)
			return
		}
	}
}

func TestStatesWithoutSongs(t *testing.T) {
	inTime(t, func(t *testing.T) {
		s := open(t, newFake(), "en", 100, 30)
		s.shows("Reading")

		s = opened(t, &fake{})
		for _, tab := range []string{"1", "2", "3", "4"} {
			s.press(tab, "enter", "esc", "g", "e", "d", "r", "p", "x", "space")
			s.press("esc")
		}

		s = opened(t, &fake{broken: errors.New("disk is gone")})
		s.shows("explained: disk is gone")
		s.press("2")
		s.shows("explained: disk is gone")
		if strings.Contains(s.text(), "Reading") {
			t.Error("a failed start still looks like loading")
		}
	})
}

func TestFirstGenresAreSaved(t *testing.T) {
	inTime(t, func(t *testing.T) {
		src := newFake()
		src.lib.Genres, src.lib.Models = nil, nil
		s := opened(t, src)
		s.press("4", "enter")
		s.shows("0.01 USD", "3 songs")
		s.press("enter")
		s.shows("Claude suggests 3 genres", "Future Bass", "> Save them")
		s.press("enter")
		if !slices.Contains(src.calls, "suggest claude-sonnet-5-5") || !slices.Contains(src.calls, "accept") {
			t.Errorf("calls = %v", src.calls)
		}
		if s.m.draft != nil || len(s.m.genres()) != 3 {
			t.Errorf("draft = %v, genres = %v", s.m.draft, s.m.genres())
		}
	})
}

func TestPickerSavesWhatItMarks(t *testing.T) {
	for _, tc := range []struct {
		name         string
		song         library.TrackID
		keys         []string
		marked, want []string
	}{
		{"nothing changed", 1, nil, []string{"Future Bass", "Dubstep"}, []string{"Future Bass", "Dubstep"}},
		{"another one replaces", 1, []string{"down", "down"}, []string{"Hyperpop"}, []string{"Hyperpop"}},
		{"tab adds", 1, []string{"down", "down", "tab"}, []string{"Future Bass", "Dubstep", "Hyperpop"}, []string{"Future Bass", "Dubstep", "Hyperpop"}},
		{"tab removes", 1, []string{"tab"}, []string{"Dubstep"}, []string{"Dubstep"}},
		{"typing finds", 1, []string{"hyper"}, []string{"Hyperpop"}, []string{"Hyperpop"}},
		{"new genre", 1, []string{"Polka"}, []string{"+ New genre: Polka"}, []string{"Polka"}},
		{"closest first", 2, nil, []string{"Dubstep"}, []string{"Dubstep"}},
		{"no genre", 1, []string{"down", "down", "down"}, []string{"No genre"}, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			inTime(t, func(t *testing.T) {
				src := newFake()
				s := opened(t, src)
				if tc.song == 2 {
					s.press("down")
				}
				s.press("g")
				s.press(tc.keys...)
				marked := s.marked()
				s.press("enter")
				got, saved := src.genres[tc.song]
				if !saved || !slices.Equal(got, tc.want) {
					t.Errorf("saved %v, want %v", got, tc.want)
				}
				if !slices.Equal(marked, tc.marked) {
					t.Errorf("marked %v, want %v", marked, tc.marked)
				}
			})
		})
	}
}

// marked returns the rows of the genre dialog that have a mark, from top to bottom.
func (s *screen) marked() (names []string) {
	for line := range strings.Lines(s.text()) {
		if _, name, ok := strings.Cut(line, "[x] "); ok {
			name, _, _ = strings.Cut(name, "  ")
			names = append(names, name)
		}
	}
	return names
}

func TestDecidingGoesToTheNextSong(t *testing.T) {
	inTime(t, func(t *testing.T) {
		src := newFake()
		s := opened(t, src)
		s.press("4")
		s.shows("Kanro - Harder")
		s.press("enter", "enter")
		if s.m.dialog == nil {
			t.Fatal("the next song did not open")
		}
		s.press("enter")
		if s.m.dialog != nil || len(src.genres) != 2 {
			t.Errorf("dialog = %v, saved = %v", s.m.dialog, src.genres)
		}
	})
}

func TestSeveralSongsGetOneGenre(t *testing.T) {
	inTime(t, func(t *testing.T) {
		src := newFake()
		s := opened(t, src)
		s.press("space", "space", "g", "hyper", "enter")
		if len(src.genres) != 2 || len(s.m.marked) != 0 {
			t.Errorf("saved %v, still selected %v", src.genres, s.m.marked)
		}
	})
}

func TestPlayStartsAtTheSong(t *testing.T) {
	inTime(t, func(t *testing.T) {
		src := newFake()
		s := opened(t, src)
		s.press("down", "enter")
		if len(src.played) != 3 || src.played[0].ID != 2 || src.played[2].ID != 1 {
			t.Errorf("played %v", src.played)
		}
		s.press("space", "enter") // the pointer went on to a song that is not selected
		if len(src.played) != 2 || src.played[0].ID != 3 || src.played[1].ID != 2 {
			t.Errorf("played %v", src.played)
		}
		s.press("esc", "p")
		if len(src.played) != 3 {
			t.Errorf("shuffled %d songs", len(src.played))
		}
	})
}

func TestListActions(t *testing.T) {
	for _, tc := range []struct {
		keys []string
		want string
	}{
		{[]string{"2", "d", "enter"}, "remove Weeb"},
		{[]string{"2", "d", "down", "enter"}, "trash Weeb"},
		{[]string{"2", "d", "down", "down", "enter"}, "delete Weeb"},
		{[]string{"2", "a", "https://x", "enter"}, "add https://x"},
		{[]string{"4", "c", "enter"}, "recheck claude-opus-5-5[2 3]"},
		{[]string{"3", "c", "down", "right", "enter"}, "recheck claude-fable-5-2[1]"},
		{[]string{"down", "space", "c", "enter"}, "recheck claude-opus-5-5[2]"},
		{[]string{"c", "right", "enter"}, "recheck claude-opus-5-5[1 2 3]"},
		{[]string{"2", "x", "enter"}, "export car"},
		{[]string{"2", "m", "calm", "enter", "s", "enter"}, "save mix calm"},
		{[]string{"2", "down", "down", "enter", "enter"}, "restore"},
		{[]string{"2", "down", "d", "enter"}, "remove Evening"},
		{[]string{"3", "p"}, "play"},
		{[]string{"s"}, "sync"},
		{[]string{"e", "X", "enter"}, "names DakkuX/Fragments"},
		{[]string{"4", "down", "down", "enter", "enter"}, "same"},
		{[]string{"4", "down", "down", "enter", "down", "enter"}, "different"},
	} {
		t.Run(tc.want, func(t *testing.T) {
			inTime(t, func(t *testing.T) {
				src := newFake()
				s := opened(t, src)
				s.press(tc.keys...)
				if !slices.Contains(src.calls, tc.want) {
					t.Errorf("calls = %v\n%s", src.calls, s.text())
				}
				if len(s.m.tasks) != 0 || s.m.syncing != nil || s.m.saving != 0 {
					t.Error("work is left over")
				}
			})
		})
	}
}

func TestFailedChangeIsShown(t *testing.T) {
	inTime(t, func(t *testing.T) {
		src := newFake()
		s := opened(t, src)
		src.broken = errors.New("read-only disk")
		s.press("g", "enter")
		s.shows("explained: read-only disk")
	})
}

func TestCancelInsideAMixGoesBackToIt(t *testing.T) {
	inTime(t, func(t *testing.T) {
		s := opened(t, newFake())
		s.press("2", "m", "calm", "enter", "s", "esc")
		if _, ok := s.m.dialog.(*mixDialog); !ok {
			t.Errorf("dialog = %T, the paid mix is gone", s.m.dialog)
		}
	})
}

func TestOnlyTheNewestDraftCounts(t *testing.T) {
	inTime(t, func(t *testing.T) {
		s := opened(t, newFake())
		s.m.show(tabGenres)
		slow := s.m.arrange(s.m.current().Rename(2, "Pop"))
		s.run(s.m.arrange(s.m.current().Rename(2, "Loud Pop")))
		s.run(slow)
		if got := s.m.genres()[2].Name; got != "Loud Pop" {
			t.Errorf("genre = %q, an old answer replaced the newer change", got)
		}
	})
}

func TestQuitWaitsForWork(t *testing.T) {
	inTime(t, func(t *testing.T) {
		s := opened(t, newFake())
		s.press("q")
		if !s.quit {
			t.Error("q does not quit")
		}

		s = opened(t, newFake())
		sync := s.m.sync()
		s.press("q", "down", "enter")
		if s.quit {
			t.Error("quit before the task stopped")
		}
		s.run(sync)
		if !s.quit {
			t.Error("did not quit after the task stopped")
		}

		// The task ends while the question is open.
		s = opened(t, newFake())
		sync = s.m.sync()
		s.press("q")
		s.run(sync)
		s.press("down", "enter")
		if !s.quit {
			t.Error("did not quit")
		}
	})
}

func TestMouse(t *testing.T) {
	inTime(t, func(t *testing.T) {
		s := opened(t, newFake())
		s.send(tea.MouseClickMsg{X: 10, Y: 5, Button: tea.MouseLeft})
		if r, _ := s.m.panes[tabSongs].selected(); r.main != "Harder" {
			t.Errorf("selected %q", r.main)
		}
		at := strings.Index(strings.Split(s.text(), "\n")[0], "Genres")
		s.send(tea.MouseClickMsg{X: at, Y: 0, Button: tea.MouseLeft})
		if s.m.tab != tabGenres {
			t.Errorf("tab = %d", s.m.tab)
		}
	})
}

func TestPlaylistsAreApartFromGenres(t *testing.T) {
	inTime(t, func(t *testing.T) {
		s := opened(t, newFake())
		s.press("2")
		s.shows("Your playlists", "Weeb", "Mixes", "Evening", "Other", "Trash", "1 of 3", "1 h 5 min")
		rows, _, _ := strings.Cut(s.text(), "1 of 3")
		for line := range strings.Lines(rows) {
			if left, _, _ := strings.Cut(line, "\u2502"); strings.Contains(left, "Future Bass") {
				t.Errorf("a genre is among the playlists: %q", line)
			}
		}
		for _, step := range []struct{ key, want string }{
			{"up", "Weeb"}, {"down", "Evening"}, {"down", ""}, {"down", ""}, {"up", "Evening"}, {"up", "Weeb"},
		} {
			s.press(step.key)
			r, ok := s.m.panes[tabLists].selected()
			if l, isList := r.value.(List); !ok || !isList || l.Name != step.want {
				t.Errorf("after %s: %+v, want %q", step.key, r.value, step.want)
			}
		}
		s.press("/", "even")
		s.shows("Evening", "1 of 1", "Playlists 3")

		s.press("esc", "3")
		s.shows("Without a genre")
		s.press("down", "down", "down", "enter")
		if s.m.tab != tabSongs || len(s.m.panes[tabSongs].list.Items()) != 2 {
			t.Errorf("the list without a genre did not open:\n%s", s.text())
		}
	})
}

func TestSongShowsItsProperties(t *testing.T) {
	inTime(t, func(t *testing.T) {
		s := opened(t, newFake())
		s.shows("128 BPM", "sung", "focus, driving")
	})
}

func TestGenresLookSavedWhileTheyAreWritten(t *testing.T) {
	inTime(t, func(t *testing.T) {
		s := opened(t, newFake())
		s.press("3", "r", " X", "enter")
		s.shows("Not saved yet", "Future Bass X")
		save := s.m.acceptGenres()
		s.press("esc")
		s.shows("Future Bass X", "Saving genres")
		if strings.Contains(s.text(), "Not saved yet") {
			t.Errorf("the list looks unsaved:\n%s", s.text())
		}
		s.run(save)
		s.shows("Future Bass X", "Genres saved")
	})
}

func TestPlaylistsShowTheirCover(t *testing.T) {
	inTime(t, func(t *testing.T) {
		src := newFake()
		src.bare = true
		s := opened(t, src)
		s.press("2")
		if _, images := s.m.render(); len(images) > 0 {
			t.Error("there is a cover that nobody has")
		}
		withoutCover := s.text()

		// A sync or a new playlist brings covers, and every change loads the library again.
		src.bare = false
		s.run(s.m.load)
		_, images := s.m.render()
		if len(images) != 1 || images[0].Image.Bounds().Dx() != 3 {
			t.Fatalf("images = %+v", images)
		}
		if s.text() == withoutCover {
			t.Error("the details have no room for the cover")
		}
		s.shows("Weeb", "Songs", "Length")

		s.press("down") // a mix
		if _, images := s.m.render(); len(images) > 0 {
			t.Error("a mix has the cover of a playlist")
		}
		if asked := slices.Index(src.calls, "cover of Evening"); asked >= 0 {
			t.Error("asked for the cover of a mix")
		}
	})
}
