// internal/genre/specific_test.go

package genre

import (
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/smegg99/m3owsic/internal/ask"
	"github.com/smegg99/m3owsic/internal/config"
	"github.com/smegg99/m3owsic/internal/library"
	"github.com/smegg99/m3owsic/internal/store"
)

func grouping(answer object) *fakeClaude {
	return &fakeClaude{reply: func(ask.Request) (any, error) { return answer, nil }}
}

func genreNames(genres []library.Genre) (all []string) {
	for _, g := range genres {
		all = append(all, g.Name)
	}
	return all
}

// Claude put 108 songs of Memphis Rap into Hip Hop, and left Color Bass out.
func TestCommonStylesAreGenres(t *testing.T) {
	styles := []StyleCount{{"Phonk", 200}, {"Memphis Rap", 108}, {"Color Bass", 77}, {"Drum and Bass", 60}, {"Remix", 40}, {"Hip Hop", 1}, {"Polka", 1}}
	claude := grouping(object{"no_genre": []int{5}, "genres": []object{
		{"name": "Phonk", "styles": []int{1}},
		{"name": "Hip Hop", "styles": []int{6, 2}},
		{"name": "Drum & Bass", "styles": []int{4}},
		{"name": "Folk", "styles": []int{7}},
	}})
	got, err := Group(t.Context(), claude, styles, GroupOptions{Count: 8, Detail: "balanced", Levels: 1})
	want := []library.Genre{
		{Name: "Phonk", Styles: []string{"Phonk"}},
		{Name: "Hip Hop", Styles: []string{"Hip Hop"}},
		{Name: "Drum & Bass", Styles: []string{"Drum and Bass"}},
		{Name: "Folk", Styles: []string{"Polka"}},
		{Name: "Memphis Rap", Styles: []string{"Memphis Rap"}},
		{Name: "Color Bass", Styles: []string{"Color Bass"}},
	}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("got %+v, %v", got, err)
	}
	if !strings.Contains(claude.prompts[0], "styles 1 to 5 ") {
		t.Errorf("prompt = %s", claude.prompts[0])
	}

	// The smallest ones make room, but never a common style or a name in use.
	got, err = Group(t.Context(), claude, styles, GroupOptions{Count: 6, Detail: "balanced", Levels: 1, Keep: []string{"Folk"}})
	if names := genreNames(got); err != nil || len(names) != 6 || !slices.Contains(names, "Folk") || !slices.Contains(names, "Color Bass") {
		t.Errorf("at most 6: %v, %v", names, err)
	}
	got, err = Group(t.Context(), claude, styles, GroupOptions{Count: 5, Detail: "balanced", Levels: 1, Keep: []string{"Folk"}})
	if names := genreNames(got); err != nil || slices.Contains(names, "Hip Hop") || !slices.Contains(names, "Folk") {
		t.Errorf("at most 5: %v, %v", names, err)
	}

	got, err = Group(t.Context(), claude, styles, GroupOptions{Count: 8, Detail: "broad", Levels: 1})
	if err != nil || len(got) != 4 {
		t.Errorf("broad genres stay as Claude made them: %+v, %v", got, err)
	}
}

func TestTheLibraryDecidesHowManyGenres(t *testing.T) {
	var many []StyleCount
	for i := range 30 {
		many = append(many, StyleCount{fmt.Sprintf("Style %d", i), 50})
	}
	for _, c := range []struct {
		styles []StyleCount
		detail string
		want   int
	}{{many, "balanced", 38}, {many, "broad", 12}, {counted[2:], "balanced", 8}} {
		claude := grouping(object{"genres": groups("House")})
		if _, err := Group(t.Context(), claude, c.styles, GroupOptions{Detail: c.detail, Levels: 1}); err != nil {
			t.Fatal(err)
		}
		if want := fmt.Sprintf("at most %d genres", c.want); !strings.Contains(claude.prompts[0], want) {
			t.Errorf("%d styles, %s: want %q in %s", len(c.styles), c.detail, want, claude.prompts[0])
		}
	}
}

// describeAs saves what Claude said about n new songs.
func (s *shelf) describeAs(n int, confidence float64, styles ...string) (ids []library.TrackID) {
	s.t.Helper()
	for i := range n {
		title := fmt.Sprintf("%v %v %d", styles, confidence, i)
		s.add(title)
		ids = append(ids, s.track(title).ID)
		s.tx(func(tx *store.Tx) error {
			return tx.SaveDescription(library.Description{Track: ids[i], Styles: styles, Mood: "dark", Confidence: confidence, Model: "m"})
		})
	}
	return ids
}

func specificShelf(t *testing.T) (s *shelf, memphis, trap library.TrackID) {
	s = newShelf(t)
	s.describeAs(10, 0.9, "Phonk")
	memphis = s.describeAs(8, 0.9, "Phonk", "Trap", "Memphis Rap")[0]
	s.describeAs(20, 0.9, "Trap")
	trap = s.describeAs(5, 0.9, "Phonk", "Trap")[0]
	return s, memphis, trap
}

// Claude names the broad style first. A style that nearly always comes with a broader one
// says more about the song.
func TestTheNarrowGenreIsTheMainOne(t *testing.T) {
	s, memphis, trap := specificShelf(t)
	sw := s.sweeper(config.Config{})
	p := s.propose(sw, 5)
	if got := p.Songs[memphis]; !reflect.DeepEqual(got, []string{"Memphis Rap", "Phonk", "Trap"}) {
		t.Errorf("Memphis Rap = %v", got)
	}
	if got := p.Songs[trap]; !reflect.DeepEqual(got, []string{"Phonk", "Trap"}) {
		t.Errorf("Trap is no kind of Phonk: %v", got)
	}
	sw.Config.Genres.MaxSecondary = 0
	if got := s.propose(sw, 5).Songs[memphis]; !reflect.DeepEqual(got, []string{"Memphis Rap"}) {
		t.Errorf("only the main genre = %v", got)
	}

	s.accept(sw, p)
	s.describeAs(1, 0.9, "Phonk", "Memphis Rap")
	for _, song := range s.classify() {
		if song.Genres[0] != "Memphis Rap" {
			t.Errorf("a new song = %v", song.Genres)
		}
	}
}

// Claude does not know every artist, and a guess is mostly the genre of the other songs.
func TestAGuessIsNoGenre(t *testing.T) {
	s := newShelf(t)
	s.describeAs(3, 0.9, "House")
	guess := s.describeAs(40, 0.3, "Dubstep")[0]
	sw := s.sweeper(config.Config{})
	p := s.propose(sw, 5)
	// The guessed style still gets a place, so it can be suggested to a person.
	if question := s.claude.prompts[0]; !strings.Contains(question, "1. House (3)\n2. Dubstep (0)") {
		t.Errorf("guesses count as songs: %s", question)
	}
	if p.Songs[guess] != nil || len(p.Review) != 40 {
		t.Errorf("a guess = %v, %d to review", p.Songs[guess], len(p.Review))
	}

	only := newShelf(t)
	only.describeAs(3, 0.3, "Dubstep")
	if p := only.propose(only.sweeper(config.Config{}), 5); len(p.Genres) != 1 {
		t.Errorf("genres = %+v, a library of guesses still gets a list", p.Genres)
	}
}
