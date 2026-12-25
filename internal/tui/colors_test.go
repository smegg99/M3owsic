// internal/tui/colors_test.go

package tui

import (
	"fmt"
	"image/color"
	"slices"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
)

func TestCoverHasEqualMargins(t *testing.T) {
	inTime(t, func(t *testing.T) {
		for _, size := range [][2]int{{100, 24}, {120, 40}, {130, 38}, {160, 45}, {220, 60}} {
			for _, cell := range [][2]int{{10, 20}, {9, 20}, {8, 19}, {12, 22}} {
				coverMargins(t, size, cell)
			}
		}
	})
}

func coverMargins(t *testing.T, size, cell [2]int) {
	t.Helper()
	s := opened(t, newFake())
	s.send(tea.WindowSizeMsg{Width: size[0], Height: size[1]})
	s.send(tea.ImageSupportMsg{CellWidth: cell[0], CellHeight: cell[1]})
	s.fits(fmt.Sprint("cells ", cell))
	_, images := s.m.render()
	if len(images) != 1 {
		t.Fatalf("%v: %d images", size, len(images))
	}
	i := images[0]
	left, right := i.X-s.m.width+s.m.detailWidth(), s.m.width-i.X-i.Width
	if left < 2 || right-left < 0 || right-left > 1 {
		t.Errorf("%v with cells %v: margins %d and %d", size, cell, left, right)
	}
	if size[1] >= 38 && left != 2 {
		t.Errorf("%v with cells %v: the panel is wider than its cover, margin %d", size, cell, left)
	}
	if off := i.Width*cell[0] - i.Height*cell[1]; off > cell[1]/2 || off < -cell[1]/2 {
		t.Errorf("%v with cells %v: %dx%d cells are not square", size, cell, i.Width, i.Height)
	}
}

func TestEveryNameHasItsOwnColor(t *testing.T) {
	palette := newStyles(opened(t, newFake()).m.palette, true).tags
	names := make([]string, len(palette))
	for i := range names {
		names[i] = fmt.Sprint("Genre ", i)
	}
	colors := colorsOf(names, palette)
	used := map[color.Color]string{}
	for _, name := range names {
		if other, taken := used[colors[name]]; taken || colors[name] == nil {
			t.Errorf("%s and %s look the same", name, other)
		}
		used[colors[name]] = name
	}
	if more := colorsOf(append(names, "one more"), palette); more["one more"] == nil || more[names[0]] != colors[names[0]] {
		t.Error("a new genre has no color or changes the others")
	}
}

func TestGenresLookTheSameEverywhere(t *testing.T) {
	inTime(t, func(t *testing.T) {
		s := opened(t, newFake())
		song := s.m.panes[tabSongs].list.Items()[0].(row)
		genre := s.m.panes[tabGenres].list.Items()[0].(row)
		if song.note != genre.main || song.noteColor == nil || song.noteColor != genre.tag {
			t.Errorf("%s is %v in a song and %v in the list", genre.main, song.noteColor, genre.tag)
		}
		s.press("2")
		playlist, _ := s.m.panes[tabLists].selected()
		if playlist.tag == nil || len(playlist.bar) != 2 || playlist.bar[0].color != genre.tag {
			t.Errorf("the playlist shows %+v", playlist.bar)
		}
		s.shows("33%")

		// Another background needs other colors.
		s.send(tea.BackgroundColorMsg{Color: color.White})
		if light, _ := s.m.panes[tabLists].selected(); light.tag == playlist.tag {
			t.Error("the colors did not follow the background")
		}
	})
}

func TestBarFillsItsWidth(t *testing.T) {
	red, blue := lipgloss.Color("1"), lipgloss.Color("4")
	for name, tc := range map[string]struct {
		parts []part
		want  int
	}{
		"whole":     {[]part{{0.5, red}, {0.5, blue}}, 10},
		"thirds":    {[]part{{1.0 / 3, red}, {1.0 / 3, blue}, {1.0 / 3, red}}, 10},
		"a part":    {[]part{{0.4, red}}, 4},
		"very few":  {[]part{{0.001, red}}, 1},
		"tiny ones": {slices.Repeat([]part{{0.01, red}}, 100), 10},
		"nothing":   {nil, 0},
	} {
		got := ansi.Strip(drawBar(tc.parts, 10, thinBar, lipgloss.NewStyle()))
		if strings.Count(got, "\u2501") != tc.want || lipgloss.Width(got) != 10 {
			t.Errorf("%s: %q", name, got)
		}
	}
}
