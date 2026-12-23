// internal/genre/sweep_test.go

package genre

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/smegg99/m3owsic/internal/ask"
	"github.com/smegg99/m3owsic/internal/config"
	"github.com/smegg99/m3owsic/internal/library"
	"github.com/smegg99/m3owsic/internal/store"
)

// shelf is a library that exists only in the database.
type shelf struct {
	t       *testing.T
	db      *store.Store
	claude  *fakeClaude
	changed int
}

// newShelf holds one song for each style. The title of a song is its style.
func newShelf(t *testing.T, styles ...string) *shelf {
	t.Helper()
	db, err := store.Open(t.Context(), filepath.Join(t.TempDir(), "db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	s := &shelf{t: t, db: db}
	s.claude = &fakeClaude{reply: s.reply}
	for _, style := range styles {
		s.add(style)
	}
	return s
}

func (s *shelf) add(style string) {
	s.t.Helper()
	track := library.Track{
		Artist: "A", Title: style, Path: style, State: library.Active,
		Names: library.NameFinal, GenreState: library.GenreNone,
	}
	s.tx(func(tx *store.Tx) error {
		if err := tx.SaveTrack(&track); err != nil {
			return err
		}
		return tx.SaveSource(library.Source{VideoID: style, Track: track.ID})
	})
}

func (s *shelf) tx(fn func(*store.Tx) error) {
	s.t.Helper()
	if err := s.db.InTx(s.t.Context(), fn); err != nil {
		s.t.Fatal(err)
	}
}

func (s *shelf) Prepare(context.Context) error { return nil }

func (s *shelf) ChangeAll(ctx context.Context, ids []library.TrackID, edit func(*library.Track)) error {
	return s.db.InTx(ctx, func(tx *store.Tx) error {
		for _, id := range ids {
			t, err := tx.Track(id)
			if err != nil {
				return err
			}
			edit(&t)
			s.changed++
			if err := tx.SaveTrack(&t); err != nil {
				return err
			}
		}
		return nil
	})
}

func (s *shelf) track(title string) (found library.Track) {
	s.t.Helper()
	s.tx(func(tx *store.Tx) error {
		tracks, err := tx.Tracks()
		for _, t := range tracks {
			if t.Title == title {
				found = t
			}
		}
		return err
	})
	return found
}

// reply describes a song with its title as the style, puts every style into its own
// genre, and puts new styles into the first genre. "Faint" is an uncertain song.
func (s *shelf) reply(r ask.Request) (any, error) {
	lines := strings.Split(strings.TrimSpace(r.Prompt), "\n")
	switch r.System {
	case describeSystem:
		var all []object
		for i, part := range strings.Split(lines[1], `"title":"`)[1:] {
			style, _, _ := strings.Cut(part, `"`)
			confidence := 0.9
			if style == "Faint" {
				confidence = 0.2
			}
			all = append(all, object{"n": i + 1, "styles": []string{style}, "mood": "dark", "energy": 4, "confidence": confidence})
		}
		return object{"songs": all}, nil
	case groupSystem:
		var genres []object
		for _, line := range lines {
			number, rest, ok := strings.Cut(line, ". ")
			if name, _, counted := strings.Cut(rest, " ("); ok && counted && len(number) == 1 {
				genres = append(genres, object{"name": name, "family": "", "styles": []int{int(number[0] - '0')}})
			}
		}
		return object{"genres": genres}, nil
	case matchSystem:
		return object{"styles": []object{{"n": 1, "genre": 1}}}, nil
	default:
		return nil, errors.New("unexpected question")
	}
}

func (s *shelf) sweeper(cfg config.Config) *Sweeper {
	cfg.Genres.MaxSecondary, cfg.Genres.ReviewBelow = 2, 0.6
	return &Sweeper{Source{Store: s.db, Claude: s.claude, Model: "m"}, cfg, s}
}

func (s *shelf) asked(system string) (n int) {
	for _, r := range s.claude.requests {
		if r.System == system {
			n++
		}
	}
	return n
}

func (s *shelf) propose(sw *Sweeper, count int) Proposal {
	s.t.Helper()
	p, err := sw.Propose(s.t.Context(), GroupOptions{Count: count, Levels: 1}, false)
	if err != nil {
		s.t.Fatal(err)
	}
	return p
}

func (s *shelf) accept(sw *Sweeper, p Proposal) {
	s.t.Helper()
	if err := sw.Accept(s.t.Context(), p); err != nil {
		s.t.Fatal(err)
	}
}

func TestProposeWritesOnlyDescriptions(t *testing.T) {
	s := newShelf(t, "Riddim", "House", "Faint")
	before := s.track("Riddim")
	p := s.propose(s.sweeper(config.Config{}), 5)
	if s.changed != 0 || !reflect.DeepEqual(s.track("Riddim"), before) {
		t.Error("a proposal changed the library")
	}
	if len(p.Genres) != 3 || !reflect.DeepEqual(p.Songs[before.ID], []string{"Riddim"}) {
		t.Errorf("proposal = %+v", p)
	}
	if want := []library.TrackID{s.track("Faint").ID}; !reflect.DeepEqual(p.Review, want) {
		t.Errorf("review = %v, want %v", p.Review, want)
	}
}

func TestProposeAsksOnce(t *testing.T) {
	s := newShelf(t, "Riddim", "House")
	sw := s.sweeper(config.Config{})
	first := s.propose(sw, 5)
	if again := s.propose(sw, 5); !reflect.DeepEqual(again, first) || s.asked(groupSystem) != 1 {
		t.Errorf("the same question got another proposal after %d requests", s.asked(groupSystem))
	}
	s.propose(sw, 4)
	if s.asked(describeSystem) != 1 || s.asked(groupSystem) != 2 {
		t.Errorf("%d descriptions, %d groupings", s.asked(describeSystem), s.asked(groupSystem))
	}
	if err := sw.Forget(t.Context()); err != nil {
		t.Fatal(err)
	}
	s.propose(sw, 4)
	if s.asked(groupSystem) != 3 {
		t.Error("a cancelled proposal came back")
	}
}

func TestAccept(t *testing.T) {
	s := newShelf(t, "Riddim", "House", "Faint", "Mine")
	mine := s.track("Mine")
	mine.Genres, mine.GenreState = []string{"Wonky"}, library.GenreByPerson
	s.tx(func(tx *store.Tx) error { return tx.SaveTrack(&mine) })

	sw := s.sweeper(config.Config{})
	p := s.propose(sw, 5)
	if _, listed := p.Songs[mine.ID]; listed {
		t.Error("the proposal changes a locked song")
	}
	p.Genres = p.Genres[:1]
	s.accept(sw, p)

	riddim, house, faint := s.track("Riddim"), s.track("House"), s.track("Faint")
	if !reflect.DeepEqual(riddim.Genres, []string{"Riddim"}) || riddim.Mood != "dark" || riddim.Energy != 4 || riddim.GenreState != library.GenreAuto {
		t.Errorf("song = %+v", riddim)
	}
	if house.Genres != nil || house.GenreState != library.GenreAuto || faint.GenreState != library.GenreReview {
		t.Errorf("unsorted = %+v\nuncertain = %+v", house, faint)
	}
	if got := s.track("Mine"); !reflect.DeepEqual(got.Genres, []string{"Wonky"}) || got.GenreState != library.GenreByPerson || got.Mood != "dark" {
		t.Errorf("locked song = %+v", got)
	}
}

func TestProposalNamesWhatItBreaks(t *testing.T) {
	s := newShelf(t, "Riddim", "House")
	cfg := config.Config{
		Mixes:  map[string]config.Mix{"Night": {Genres: []string{"riddim"}, Exclude: []string{"House"}}},
		Export: map[string]config.Export{"car": {Include: []string{"Weeb", "House", "genre:Techno"}}},
	}
	sw := s.sweeper(cfg)
	p := s.propose(sw, 5)
	if prompt := s.claude.prompts[len(s.claude.prompts)-1]; !strings.Contains(prompt, `["riddim","House","Techno"]`) {
		t.Errorf("names to keep are missing:\n%s", prompt)
	}
	s.accept(sw, p)
	p, err := sw.Arrange(t.Context(), Draft{Genres: []library.Genre{{Name: "Riddim"}}})
	want := []Broken{{"mix", "Night", "House"}, {"export", "car", "House"}, {"export", "car", "Techno"}}
	if err != nil || !reflect.DeepEqual(p.Broken, want) {
		t.Errorf("broken = %+v, %v, want %+v", p.Broken, err, want)
	}
}

func TestProposeWithoutSongs(t *testing.T) {
	s := newShelf(t)
	if _, err := s.sweeper(config.Config{}).Propose(t.Context(), GroupOptions{Count: 5}, false); !errors.Is(err, ErrNoSongs) {
		t.Errorf("got %v", err)
	}
}

func (s *shelf) classifier() *Classifier {
	return &Classifier{Source{Store: s.db, Claude: s.claude}, config.Genres{MaxSecondary: 2, ReviewBelow: 0.6}}
}

func (s *shelf) active() (tracks []library.Track) {
	s.tx(func(tx *store.Tx) (err error) {
		tracks, err = tx.Tracks(library.Active)
		return err
	})
	return tracks
}

func (s *shelf) classify() []library.Track {
	s.t.Helper()
	changed, err := s.classifier().Genres(s.t.Context(), s.active(), nil)
	if err != nil {
		s.t.Fatal(err)
	}
	return changed
}

func TestClassifierSortsNewSongs(t *testing.T) {
	s := newShelf(t, "Riddim")
	if got := s.classify(); got != nil || len(s.claude.prompts) != 0 {
		t.Errorf("without accepted genres: %+v after %d requests", got, len(s.claude.prompts))
	}
	sw := s.sweeper(config.Config{})
	s.accept(sw, s.propose(sw, 5))

	s.add("Tearout")
	got := s.classify()
	if len(got) != 1 || !reflect.DeepEqual(got[0].Genres, []string{"Riddim"}) || s.asked(matchSystem) != 1 {
		t.Fatalf("got %+v after %d matches", got, s.asked(matchSystem))
	}
	s.classify()
	if s.asked(describeSystem) != 2 || s.asked(matchSystem) != 1 {
		t.Errorf("%d descriptions, %d matches: a known style was asked again", s.asked(describeSystem), s.asked(matchSystem))
	}
}

func TestClassifierNames(t *testing.T) {
	s := newShelf(t, "unclear", "unknown", "clear")
	s.claude.reply = func(r ask.Request) (any, error) {
		if !strings.Contains(r.Prompt, `"unclear"`) {
			return object{"songs": []object{}}, nil
		}
		return object{"songs": []object{{"n": 1, "artist": "Kotori", "title": "Mintflake"}}}, nil
	}
	tracks := s.active()
	tracks[0].Names, tracks[1].Names = library.NameByRule, library.NameByRule
	got, err := s.classifier().Names(t.Context(), tracks, nil)
	if err != nil || len(got) != 2 || got[0].Artist != "Kotori" || got[1].Title != "unknown" {
		t.Fatalf("got %+v, %v", got, err)
	}
	if got[0].Names != library.NameFinal || got[1].Names != library.NameFinal {
		t.Error("a song would be asked about again")
	}
	s.claude.reply = func(ask.Request) (any, error) { return nil, ask.ErrNoAccess }
	if got, err := s.classifier().Names(t.Context(), tracks, nil); got != nil || err != nil {
		t.Errorf("without access: %+v, %v", got, err)
	}
}

func TestConfigKnowsEveryValue(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.yaml")
	body := "mixes: {All: {moods: [" + strings.Join(Moods, ", ") + "], vocals: [" + strings.Join(Vocals, ", ") +
		"], good_for: [" + strings.Join(Situations, ", ") + "]}}\n"
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := config.Load(path); err != nil {
		t.Error(err)
	}
}

func TestRefusedNamesDoNotBlockOthers(t *testing.T) {
	s := newShelf(t)
	for i := range 45 {
		s.add(fmt.Sprintf("Song %d", i))
	}
	tracks := s.active()
	for i := range tracks {
		tracks[i].Names = library.NameByRule
	}
	s.claude.reply = func(r ask.Request) (any, error) {
		if strings.Contains(r.Prompt, `"Song 43"`) {
			return nil, ask.ErrRefused
		}
		return object{"songs": []object{{"n": 1, "artist": "Kotori", "title": "Mintflake"}}}, nil
	}
	got, err := s.classifier().Names(t.Context(), tracks, nil)
	if err != nil || len(got) != 45 || got[0].Title != "Mintflake" || got[43].Title != "Song 43" || got[43].Names != library.NameFinal {
		t.Errorf("%d songs, %v", len(got), err)
	}

	// What was paid for is kept when a later question fails.
	s.claude.reply = func(r ask.Request) (any, error) {
		if strings.Contains(r.Prompt, `"Song 43"`) {
			return nil, errors.New("offline")
		}
		return object{"songs": []object{}}, nil
	}
	if got, err := s.classifier().Names(t.Context(), tracks, nil); err == nil || len(got) != batchSize {
		t.Errorf("%d songs, %v", len(got), err)
	}
}

// tagger fails for one song, or for all.
type tagger struct {
	fails string
	asked int
}

func (g *tagger) Tags(_ context.Context, _, title string) ([]string, error) {
	g.asked++
	if g.fails == "" || title == g.fails {
		return nil, errors.New("rate limit")
	}
	return []string{"tag of " + title}, nil
}

func TestLastFMIsOptional(t *testing.T) {
	s := newShelf(t, "Riddim", "House", "Techno", "Trance", "Ambient")
	sweeper := s.sweeper(config.Config{})
	one := &tagger{fails: "House"}
	sweeper.Tagger = one
	s.propose(sweeper, 5)
	if one.asked != 5 || !strings.Contains(s.claude.prompts[0], "tag of Techno") {
		t.Errorf("asked %d times, first question %s", one.asked, s.claude.prompts[0])
	}
	down := &tagger{}
	sweeper.Tagger = down
	if _, err := sweeper.Propose(t.Context(), GroupOptions{Count: 5, Levels: 1}, true); err != nil || down.asked != 3 {
		t.Errorf("Last.fm was asked %d times while it did not work, %v", down.asked, err)
	}
}

func TestUnsortedIsNoGenre(t *testing.T) {
	s := newShelf(t, "Riddim", "House")
	sweeper := s.sweeper(config.Config{
		Mixes:  map[string]config.Mix{"Rest": {Exclude: []string{"Unsorted"}}},
		Export: map[string]config.Export{"car": {Include: []string{"genre:unsorted"}}},
	})
	p := s.propose(sweeper, 5)
	if len(p.Broken) != 0 || strings.Contains(strings.ToLower(s.claude.prompts[len(s.claude.prompts)-1]), "unsorted") {
		t.Errorf("broken = %+v", p.Broken)
	}
}

func TestABetterModelIsAskedAgain(t *testing.T) {
	s := newShelf(t, "Riddim", "Trance")
	sw := s.sweeper(config.Config{})
	for _, c := range []struct {
		model   string
		unknown int
	}{{ask.Models[1].ID, 2}, {ask.Models[0].ID, 0}, {ask.Models[2].ID, 2}, {ask.Models[2].ID, 0}} {
		sw.Model = c.model
		if cost, err := sw.Cost(t.Context(), GroupOptions{}, false); err != nil || cost.Songs != c.unknown {
			t.Errorf("%s would describe %d songs, %v, want %d", c.model, cost.Songs, err, c.unknown)
		}
		s.propose(sw, 5)
	}
	if n := s.asked(describeSystem); n != 2 {
		t.Errorf("Claude described the songs %d times", n)
	}
}

func TestLockedSongsFollowANewName(t *testing.T) {
	s := newShelf(t, "Riddim", "Trance")
	sw := s.sweeper(config.Config{})
	p := s.propose(sw, 5)
	s.accept(sw, p)
	mine := s.track("Riddim")
	mine.GenreState = library.GenreByPerson
	s.tx(func(tx *store.Tx) error { return tx.SaveTrack(&mine) })
	p, err := sw.Arrange(t.Context(), p.Rename(find(p.Genres, "Riddim"), "Heavy"))
	if err != nil {
		t.Fatal(err)
	}
	s.accept(sw, p)
	if got := s.track("Riddim"); !slices.Equal(got.Genres, []string{"Heavy"}) || got.GenreState != library.GenreByPerson {
		t.Errorf("the song has %v, %s", got.Genres, got.GenreState)
	}
}
