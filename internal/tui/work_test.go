// internal/tui/work_test.go

package tui

import (
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/smegg99/m3owsic/internal/library"
)

func TestPlaylistsAreAddedDuringASync(t *testing.T) {
	inTime(t, func(t *testing.T) {
		src := newFake()
		s := opened(t, src)
		running := s.m.sync()
		s.press("2", "a", "https://x", "enter")
		s.shows("New added", "Syncing")
		s.press("a", "https://y", "enter")
		if !slices.Contains(src.calls, "add https://x") || !slices.Contains(src.calls, "add https://y") || slices.Contains(src.calls, "sync") {
			t.Errorf("calls = %v", src.calls)
		}
		s.run(running)
		if s.m.syncing != nil {
			t.Error("the sync did not end")
		}

		s.press("a", "https://z", "enter")
		if got := src.calls[len(src.calls)-1]; !slices.Contains(src.calls[slices.Index(src.calls, "add https://z"):], "sync") {
			t.Errorf("no sync loads the new playlist, last call %q", got)
		}
	})
}

func TestLinkSurvivesAnError(t *testing.T) {
	inTime(t, func(t *testing.T) {
		src := newFake()
		s := opened(t, src)
		src.broken = errors.New("no network")
		s.press("2", "a", "https://x", "enter")
		s.shows("https://x", "explained: no network")
	})
}

func TestOtherWorkGoesOnDuringASync(t *testing.T) {
	inTime(t, func(t *testing.T) {
		src := newFake()
		s := opened(t, src)
		running := s.m.sync()
		s.press("s")
		s.shows("still running")
		s.press("2", "x", "enter")
		s.shows("car is ready", "Syncing")
		s.press("1", "g", "enter")
		if !slices.Contains(src.calls, "genres") || !slices.Contains(src.calls, "export car") {
			t.Errorf("calls = %v", src.calls)
		}

		s.press("q")
		s.shows("Everything that is downloaded stays")
		s.press("esc")
		s.run(running)
	})
}

// Every start command is kept back, so the work is still running until the test runs it.
func TestManyActionsAtOnce(t *testing.T) {
	inTime(t, func(t *testing.T) {
		src := newFake()
		s := opened(t, src)
		sync, suggest := s.m.sync(), s.m.suggestTask("m", src.lib.Suggest)
		recheck := s.m.recheckTask("m", "Dubstep", src.lib.Songs[1:2])
		sneaky, calm := s.m.mixTask("sneaky"), s.m.mixTask("calm")
		s.shows("5 running", "Syncing", "Claude reads your titles", "Checking genres: Dubstep", "Claude picks songs: sneaky", "Claude picks songs: calm")

		if s.m.mixTask("calm") != nil || s.m.suggestTask("m", src.lib.Suggest) != nil {
			t.Error("the same work runs twice")
		}
		s.shows("still running")
		for _, g := range s.m.groups() {
			if slices.ContainsFunc(g.songs, func(t library.Track) bool { return t.ID == 2 }) {
				t.Errorf("%s offers a song that is being checked", g.name)
			}
		}

		s.press("q", "down", "enter")
		for _, work := range []tea.Cmd{sync, suggest, recheck, sneaky} {
			s.run(work)
			if s.quit {
				t.Fatal("quit before the work ended")
			}
		}
		s.run(calm)
		if !s.quit {
			t.Error("the interface is still open")
		}
	})
}

func TestResultsWaitForThePerson(t *testing.T) {
	inTime(t, func(t *testing.T) {
		src := newFake()
		s := opened(t, src)
		suggest, sneaky, calm := s.m.suggestTask("m", src.lib.Suggest), s.m.mixTask("sneaky"), s.m.mixTask("calm")
		recheck, sync := s.m.recheckTask("m", "Dubstep", src.lib.Songs[1:2]), s.m.sync()

		// A finished mix does not take the place of what the person does now.
		s.press("?")
		s.run(sneaky)
		s.run(calm)
		if _, ok := s.m.dialog.(*helpDialog); !ok {
			t.Fatalf("dialog = %T", s.m.dialog)
		}
		s.press("esc")
		s.shows("sneaky")
		s.press("esc")
		s.shows("calm")
		s.press("esc")

		s.press("/", "x")
		s.run(suggest)
		if s.m.dialog != nil {
			t.Errorf("dialog = %T while the person types", s.m.dialog)
		}
		s.run(recheck)
		s.run(sync)
		s.shows("Checked songs: 1", "2 new songs")
		s.press("esc")
		s.shows("Claude suggests 3 genres")
	})
}

func TestOtherWorkKeepsTheGenresSaved(t *testing.T) {
	inTime(t, func(t *testing.T) {
		src := newFake()
		s := opened(t, src)
		s.run(s.m.suggestTask("m", src.lib.Suggest))
		s.press("down", "enter")
		mix, save := s.m.mixTask("calm"), s.m.acceptGenres()
		s.run(mix)
		if s.m.unsaved() {
			t.Error("the end of a mix makes the genres unsaved")
		}
		src.broken = errors.New("disk full")
		s.run(save)
		if !s.m.unsaved() {
			t.Error("genres that were not saved look saved")
		}
	})
}

// A suggestion costs money, so no single key can lose it.
func TestSuggestedGenresAreNotLost(t *testing.T) {
	inTime(t, func(t *testing.T) {
		start := func() (*fake, *screen) {
			src := newFake()
			s := opened(t, src)
			s.press("3", "n", "enter")
			s.shows("Claude suggests 3 genres", "> Save them", "Look at them first", "Keep my old genres")
			return src, s
		}
		src, s := start()
		s.press("down", "enter")
		s.shows("Not saved yet")
		s.press("esc")
		s.shows("Your new genres are not saved")
		s.press("esc")
		s.shows("Not saved yet")
		s.press("esc", "down", "enter")
		if s.m.draft != nil || slices.Contains(src.calls, "accept") {
			t.Error("the genres are still there")
		}

		src, s = start()
		s.press("down", "down", "enter")
		if s.m.draft != nil || slices.Contains(src.calls, "accept") {
			t.Error("the old genres did not stay")
		}

		src, s = start()
		s.press("esc", "1", "q")
		s.shows("Your new genres are not saved", "> Save them")
		s.press("enter")
		if !s.quit || !slices.Contains(src.calls, "accept") {
			t.Errorf("quit = %v, calls = %v", s.quit, src.calls)
		}

		src, s = start()
		s.press("esc", "q", "down", "enter")
		if !s.quit || slices.Contains(src.calls, "accept") {
			t.Errorf("quit = %v, calls = %v", s.quit, src.calls)
		}
	})
}

func TestQuittingWaitsForTheGenres(t *testing.T) {
	inTime(t, func(t *testing.T) {
		src := newFake()
		s := opened(t, src)
		s.press("3", "r", " X", "enter")
		save, sync := s.m.acceptGenres(), s.m.sync()
		s.press("q")
		s.shows("still running")
		s.press("down", "enter")
		s.run(sync)
		s.shows("Quits when everything is saved")
		if s.quit {
			t.Fatal("quit while the genres were being saved")
		}
		s.run(save)
		if !s.quit {
			t.Error("the interface is still open")
		}
	})
}

func TestRunningWorkFitsASmallTerminal(t *testing.T) {
	inTime(t, func(t *testing.T) {
		s := open(t, newFake(), "pl", minWidth, minHeight)
		s.run(s.m.load)
		for _, name := range []string{"a", "b", "c", "d", "e", strings.Repeat("long ", 30)} {
			_ = s.m.mixTask(name)
		}
		lines := strings.Split(s.text(), "\n")
		if len(lines) != minHeight {
			t.Errorf("%d lines", len(lines))
		}
		for _, line := range lines {
			if ansi.StringWidth(line) > minWidth {
				t.Errorf("too wide: %q", line)
			}
		}
		s.shows("+ 4", "Dakku")
	})
}

// The songs of a sync appear while it runs.
func TestListsGrowDuringASync(t *testing.T) {
	inTime(t, func(t *testing.T) {
		src := newFake()
		src.lib.Lists[0].Waiting = 7
		s := opened(t, src)
		s.press("2")
		s.shows("3/10", "Waiting")

		s.m.syncing = &task{steps: make(chan progressMsg)}
		close(s.m.syncing.steps)
		s.m.asOf = s.m.now().Add(-loadEvery)
		src.lib.Lists = slices.Clone(src.lib.Lists)
		src.lib.Lists[0].Waiting = 5
		s.send(progressMsg{of: s.m.syncing, done: 1, total: 2})
		s.shows("3/8")
	})
}

func TestRemovingSaysWhatItDeletes(t *testing.T) {
	inTime(t, func(t *testing.T) {
		src := newFake()
		for i := range src.lib.Songs {
			src.lib.Songs[i].Size = 5_000_000
		}
		s := opened(t, src)
		s.press("2", "d")
		s.shows("in no other list: 1 (5 MB)") // the mix has the other two
		s.press("down", "down", "enter")
		s.shows("Weeb removed, together with 4 songs")
	})
}

func TestTheLibraryDecidesTheNumberOfGenres(t *testing.T) {
	inTime(t, func(t *testing.T) {
		src := newFake()
		s := opened(t, src)
		s.press("3", "n")
		s.shows("Genres at most", "automatic")
		s.press("down", "right", "enter")
		if src.asked.Count != 6 {
			t.Errorf("asked for %d genres", src.asked.Count)
		}
		s = opened(t, src)
		s.press("3", "n", "enter")
		if src.asked.Count != 0 {
			t.Errorf("asked for %d genres, want the library to decide", src.asked.Count)
		}
	})
}

func TestANewListShowsItsPrice(t *testing.T) {
	inTime(t, func(t *testing.T) {
		src := newFake()
		for i := range 997 {
			src.lib.Songs = append(src.lib.Songs, library.Track{ID: library.TrackID(10 + i), Artist: "A", Title: "T", State: library.Active, GenreState: library.GenreAuto})
			src.lib.Models[library.TrackID(10+i)] = "claude-fable-5-2"
		}
		for i := range 3 {
			src.lib.Models[library.TrackID(1+i)] = "claude-fable-5-2"
		}
		s := opened(t, src)
		s.press("3", "n", "right", "right")
		s.shows("Fable", "At most 0.23 USD", "already knows")
	})
}

func TestAnUnsureSongSaysSo(t *testing.T) {
	inTime(t, func(t *testing.T) {
		s := opened(t, newFake())
		s.press("4")
		s.shows("not sure", "Melodic Dubstep")
	})
}

func TestRecheckShowsItsPrice(t *testing.T) {
	inTime(t, func(t *testing.T) {
		src := newFake()
		s := opened(t, src)
		s.press("4")
		s.shows("c better model")
		s.press("c")
		s.shows("Uncertain songs: 2", "Opus", "2 songs")
		s.press("down", "left")
		s.shows("Sonnet", "already checked")
		s.press("right", "enter")
		s.shows("Checked songs: 2, another genre: 1")

		// What a person chose never changes, so nobody pays for it.
		s = opened(t, src)
		for i := range src.lib.Songs {
			src.lib.Songs[i].GenreState = library.GenreByPerson
		}
		s.run(s.m.load)
		s.press("c")
		if s.m.dialog != nil || !strings.Contains(s.text(), "You chose the genres of these songs") {
			t.Errorf("dialog = %T\n%s", s.m.dialog, s.text())
		}
	})
}

func TestSignInWithABrowser(t *testing.T) {
	inTime(t, func(t *testing.T) {
		src := newFake()
		src.lib.Problems = []Problem{{Text: "disk"}, {Login: true}}
		s := opened(t, src)
		s.press("4", "down")
		s.shows("needs your login", "sign in", "choose the browser")
		s.press("enter")
		s.shows("Brave", "Firefox")
		s.press("down", "enter")
		if got := src.calls; !slices.Contains(got, "sign in firefox:/f") || got[len(got)-1] != "sync" {
			t.Errorf("calls = %v", got)
		}

		// Without a problem the key works too, and a browser without Premium starts no sync.
		src = newFake()
		s = opened(t, src)
		s.press("4", "b")
		src.broken = errors.New("no Premium")
		s.press("enter")
		s.shows("explained: no Premium")
		if slices.Contains(src.calls, "sync") {
			t.Errorf("calls = %v", src.calls)
		}
	})
}

// withLong adds a mix that has a genre to the library.
func withLong() *fake {
	src := newFake()
	long := library.Track{ID: 4, Artist: "Skeler", Title: "NightDrive", Duration: 54 * time.Minute, Size: 80_000_000, State: library.Active, Genres: []string{"Future Bass"}, GenreState: library.GenreReview}
	src.lib.Songs = append(src.lib.Songs, long)
	src.lib.Lists[0].Songs = src.lib.Songs
	return src
}

func TestLongRecordingsAreApart(t *testing.T) {
	inTime(t, func(t *testing.T) {
		src := withLong()
		s := opened(t, src)
		s.shows("Songs 3", "1 of 3", "long recordings hidden: 1")
		if strings.Contains(s.text(), "NightDrive") {
			t.Error("a mix is between the songs")
		}
		s.press("p")
		if len(src.played) != 3 {
			t.Errorf("%d songs play", len(src.played))
		}
		s.press("v")
		s.shows("NightDrive", "1 of 1", "mix", "54:00")
		s.press("v")
		s.shows("NightDrive", "1 of 4", "Dakku")
		s.press("v")

		// A playlist shows them as a number and leaves them out of a shuffle.
		s.press("2")
		s.shows("Long ones")
		s.press("p")
		if len(src.played) != 3 {
			t.Errorf("%d songs of the playlist play", len(src.played))
		}
		// Nobody is asked for the one genre of a mix, and a genre does not count it.
		if waiting := s.m.waiting(); waiting != 3 {
			t.Errorf("%d things to do", waiting)
		}
		if songs := s.m.genreSongs("Future Bass"); len(songs) != 1 {
			t.Errorf("the genre has %d songs", len(songs))
		}

		src.lib.ShowLong = true
		s = opened(t, src)
		s.shows("Songs 4")
	})
}

func TestRemoveAllLongRecordings(t *testing.T) {
	inTime(t, func(t *testing.T) {
		src := withLong()
		s := opened(t, src)
		s.press("v", "a")
		s.shows("1 selected")
		s.press("d")
		s.shows("Remove Skeler - NightDrive?", "frees 80 MB")
		s.press("enter")
		if len(src.calls) != 0 && slices.ContainsFunc(src.calls, func(c string) bool { return strings.HasPrefix(c, "discard") }) {
			t.Error("the first option removes")
		}
		s.press("d", "down", "enter")
		if !slices.Contains(src.calls, "discard [4] false") {
			t.Errorf("calls = %v", src.calls)
		}
		s.press("d", "down", "down", "enter")
		if !slices.Contains(src.calls, "discard [4] true") {
			t.Errorf("calls = %v", src.calls)
		}
	})
}

func TestCorrectAType(t *testing.T) {
	inTime(t, func(t *testing.T) {
		src := withLong()
		s := opened(t, src)
		s.press("v", "t", "enter")
		if !slices.Contains(src.calls, "kind song[4]") {
			t.Errorf("calls = %v", src.calls)
		}
	})
}

func TestRenameAPlaylist(t *testing.T) {
	inTime(t, func(t *testing.T) {
		src := newFake()
		s := opened(t, src)
		old := src.lib.Lists[0].Name
		s.press("2", "r")
		s.shows("New name for " + old)
		s.press("enter")
		if slices.ContainsFunc(src.calls, func(c string) bool { return strings.HasPrefix(c, "rename") }) {
			t.Error("the same name was saved")
		}
		s.press("r", "!", "enter")
		if !slices.Contains(src.calls, "rename "+old+" to "+old+"!") {
			t.Errorf("calls = %v", src.calls)
		}
	})
}

func TestTheRunningStepHasAName(t *testing.T) {
	inTime(t, func(t *testing.T) {
		s := opened(t, newFake())
		s.m.syncing = &task{label: "Syncing", steps: make(chan progressMsg)}
		s.shows("Syncing")
		s.m.Update(progressMsg{of: s.m.syncing, step: "Asking Claude", done: 3, total: 10})
		s.shows("Asking Claude", "3/10")
	})
}

func TestVolume(t *testing.T) {
	inTime(t, func(t *testing.T) {
		src := newFake()
		src.lib.Volume = "loud"
		src.lib.Songs[0].Gain = -7.5
		s := opened(t, src)
		s.shows("-7.5 dB")
		s.press("o")
		s.shows("How loud should songs be?", "> Loud")
		s.press("down", "enter")
		s.shows("Volume changed for 7 songs")
		if !slices.Contains(src.calls, "volume balanced") {
			t.Errorf("calls = %v", src.calls)
		}
	})
}

func TestAMixQuestionStartsWork(t *testing.T) {
	inTime(t, func(t *testing.T) {
		s := opened(t, newFake())
		s.press("2", "m")
		s.shows("What do you want to hear?", "enter start")
	})
}
