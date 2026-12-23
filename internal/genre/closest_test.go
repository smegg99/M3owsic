// internal/genre/closest_test.go

package genre

import (
	"slices"
	"testing"

	"github.com/smegg99/m3owsic/internal/library"
)

var picks = []library.Genre{
	{Name: "Dubstep", Styles: []string{"Brostep", "Riddim"}},
	{Name: "Future Bass", Styles: []string{"Kawaii Future Bass"}},
	{Name: "Drum and Bass", Styles: []string{"Neurofunk"}},
	{Name: "Hardstyle"},
	{Name: "Bass House"},
}

func TestClosest(t *testing.T) {
	for _, c := range []struct {
		styles []string
		want   []string
	}{
		{[]string{"Neurofunk", "Riddim"}, []string{"Drum and Bass", "Dubstep"}},
		{[]string{"Melodic Dubstep"}, []string{"Dubstep"}},                  // no genre covers it, one shares a word
		{[]string{"Chiptune", "Euphoric Hardstyle"}, []string{"Hardstyle"}}, // the first style fits nothing
		{[]string{"Chiptune"}, nil},                                         //
		{nil, nil},                                                          //
		{[]string{"House"}, []string{"Bass House"}},                         //
	} {
		if got := Closest(c.styles, picks); !slices.Equal(got, c.want) {
			t.Errorf("Closest(%v) = %v, want %v", c.styles, got, c.want)
		}
	}
}

func TestSearch(t *testing.T) {
	names := []string{"Dubstep", "Future Bass", "Drum and Bass", "Bass House", "Synthwave"}
	for typed, want := range map[string]string{
		"dub": "Dubstep", "futur bas": "Future Bass", "DNB": "Drum and Bass", "drum & bass": "Drum and Bass",
		"bass": "Bass House", "house": "Bass House", "synth wave": "Synthwave", "dupstep": "Dubstep",
	} {
		if got := Search(typed, names); len(got) == 0 || got[0] != want {
			t.Errorf("Search(%q) = %v, want %s first", typed, got, want)
		}
	}
	if got := Search("polka", names); len(got) != 0 {
		t.Errorf("Search(polka) = %v", got)
	}
	if got := Search(" ", names); !slices.Equal(got, names) {
		t.Errorf("an empty search leaves out genres: %v", got)
	}
}

func TestMatch(t *testing.T) {
	names := []string{"Dubstep", "Future Bass", "Bass House", "House"}
	for typed, want := range map[string]string{
		"dubstep": "Dubstep", "futur bas": "Future Bass", "future-bass": "Future Bass", "dupstep": "Dubstep",
		"house": "House", "bass": "", "Hardstyle": "", "": "",
	} {
		if got, ok := Match(typed, names); got != want || ok != (want != "") {
			t.Errorf("Match(%q) = %q, %v", typed, got, ok)
		}
	}
}

func TestChoices(t *testing.T) {
	songs := []library.Track{{Genres: []string{"Riddim", "dubstep"}}, {Genres: []string{"Ambient"}}}
	if got := Choices(picks[:2], songs); !slices.Equal(got, []string{"Dubstep", "Future Bass", "Riddim", "Ambient"}) {
		t.Errorf("Choices = %v", got)
	}
}
