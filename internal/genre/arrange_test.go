// internal/genre/arrange_test.go

package genre

import (
	"reflect"
	"testing"

	"github.com/smegg99/m3owsic/internal/library"
)

func TestRenameAndMerge(t *testing.T) {
	start := []library.Genre{{Name: "Dubstep", Styles: []string{"Riddim"}}, {Name: "Bass", Styles: []string{"Wonky"}}, {Name: "House"}}
	for name, c := range map[string]struct {
		got, want []library.Genre
	}{
		"rename":          {Draft{Genres: start}.Rename(1, " Weird Bass ").Genres, []library.Genre{start[0], {Name: "Weird Bass", Styles: []string{"Wonky", "Bass"}}, start[2]}},
		"rename to empty": {Draft{Genres: start}.Rename(1, " ").Genres, start},
		"rename to taken": {Draft{Genres: start}.Rename(1, "dubstep").Genres, []library.Genre{{Name: "Dubstep", Styles: []string{"Riddim", "Wonky", "Bass"}}, start[2]}},
		"merge":           {Draft{Genres: start}.Merge(0, 2).Genres, []library.Genre{start[1], {Name: "House", Styles: []string{"Riddim", "Dubstep"}}}},
		"merge with self": {Draft{Genres: start}.Merge(1, 1).Genres, start},
	} {
		if !reflect.DeepEqual(c.got, c.want) {
			t.Errorf("%s: %+v, want %+v", name, c.got, c.want)
		}
	}
	if start[0].Name != "Dubstep" || len(start[0].Styles) != 1 {
		t.Errorf("the proposal itself changed: %+v", start)
	}
}

func TestDraftRemembersNames(t *testing.T) {
	d := Draft{Genres: []library.Genre{{Name: "Dubstep"}, {Name: "Bass"}, {Name: "House"}, {Name: "Pop"}}}
	d = d.Rename(1, "Weird Bass").Merge(1, 0).Rename(0, "Dub").Remove(1).Add("Polka").Add("polka").Add("Unsorted")
	if got, want := names(d.Genres), []string{"Dub", "Pop", "Polka"}; !reflect.DeepEqual(got, want) {
		t.Errorf("genres %v, want %v", got, want)
	}
	if got, want := d.follow([]string{"Bass", "House", "Dubstep", "Pop"}), []string{"Dub", "Pop"}; !reflect.DeepEqual(got, want) {
		t.Errorf("a song has %v, want %v", got, want)
	}
	if d = d.Rename(0, "Dubstep"); !reflect.DeepEqual(d.follow([]string{"Dubstep"}), []string{"Dubstep"}) {
		t.Errorf("a name that came back leads away: %v", d.Renamed)
	}
}
