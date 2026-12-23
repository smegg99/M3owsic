// internal/genre/recheck_test.go

package genre

import (
	"context"
	"errors"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/smegg99/m3owsic/internal/ask"
	"github.com/smegg99/m3owsic/internal/config"
	"github.com/smegg99/m3owsic/internal/library"
	"github.com/smegg99/m3owsic/internal/store"
)

func TestRecheckAsksABetterModel(t *testing.T) {
	s := newShelf(t, "Riddim", "Faint", "House", "Mine")
	sw := s.sweeper(config.Config{Genres: config.Genres{ReviewBelow: 0.5, MaxSecondary: 2}})
	ids := func(titles ...string) (all []library.TrackID) {
		for _, title := range titles {
			all = append(all, s.track(title).ID)
		}
		return all
	}
	all := ids("Riddim", "Faint", "House", "Mine")
	if err := sw.Recheck(t.Context(), all); !errors.Is(err, ErrNoGenres) {
		t.Errorf("without genres: %v", err)
	}
	sw.Model = ask.Models[0].ID
	s.accept(sw, s.propose(sw, 5))
	mine := s.track("Mine")
	mine.GenreState, mine.Genres = library.GenreByPerson, []string{"House"}
	s.tx(func(tx *store.Tx) error { return tx.SaveTrack(&mine) })
	if got := s.track("Faint"); got.GenreState != library.GenreReview {
		t.Fatalf("Faint is %s", got.GenreState)
	}

	// The better model is sure, and knows Faint by a style that no genre has yet.
	weak := s.claude.reply
	s.claude.reply = func(r ask.Request) (any, error) {
		r.Prompt = strings.ReplaceAll(r.Prompt, `"title":"Faint"`, `"title":"Tearout"`)
		return weak(r)
	}
	asked := s.asked(describeSystem)
	sw.Model = ask.Models[2].ID
	songs := ids("Faint", "House", "Mine")
	if err := sw.Recheck(t.Context(), songs); err != nil {
		t.Fatal(err)
	}
	moved, err := sw.Resort(t.Context(), songs)
	if err != nil || moved != 1 {
		t.Errorf("moved %d, %v", moved, err)
	}
	if got := s.track("Faint"); got.GenreState != library.GenreAuto || !slices.Equal(got.Genres, []string{"Riddim"}) {
		t.Errorf("Faint has %v, %s", got.Genres, got.GenreState)
	}
	if got := s.track("Mine"); got.GenreState != library.GenreByPerson || !slices.Equal(got.Genres, []string{"House"}) {
		t.Errorf("the choice of the person became %v, %s", got.Genres, got.GenreState)
	}
	s.tx(func(tx *store.Tx) error {
		descriptions, err := tx.Descriptions()
		for title, want := range map[string]string{"Riddim": ask.Models[0].ID, "Mine": ask.Models[0].ID, "Faint": sw.Model, "House": sw.Model} {
			if got := descriptions[s.trackIn(tx, title)].Model; got != want {
				t.Errorf("%s was described by %s, want %s", title, got, want)
			}
		}
		return err
	})

	// Nobody pays twice for the same answer.
	if err := sw.Recheck(t.Context(), songs); err != nil || s.asked(describeSystem) != asked+1 {
		t.Errorf("asked %d times, %v", s.asked(describeSystem)-asked, err)
	}
}

func (s *shelf) trackIn(tx *store.Tx, title string) library.TrackID {
	s.t.Helper()
	tracks, err := tx.Tracks()
	i := slices.IndexFunc(tracks, func(t library.Track) bool { return t.Title == title })
	if err != nil || i < 0 {
		s.t.Fatalf("no song %s, %v", title, err)
	}
	return tracks[i].ID
}

// A person can save another list of genres while Claude is asked about a new style.
func TestNewStylesDoNotUndoAnotherList(t *testing.T) {
	s := newShelf(t, "Riddim", "House")
	sw := s.sweeper(config.Config{})
	s.accept(sw, s.propose(sw, 5))
	s.add("Tearout")
	first := s.claude.reply
	s.claude.reply = func(r ask.Request) (any, error) {
		if r.System == matchSystem {
			s.tx(func(tx *store.Tx) error {
				genres, err := tx.Genres()
				return errors.Join(err, tx.ReplaceGenres(append(genres, library.Genre{Name: "Added"})))
			})
		}
		return first(r)
	}
	c := &Classifier{Source: sw.Source}
	if _, err := c.Genres(t.Context(), []library.Track{s.track("Tearout")}, nil); err != nil {
		t.Fatal(err)
	}
	s.tx(func(tx *store.Tx) error {
		genres, err := tx.Genres()
		if find(genres, "Added") < 0 || genreOf("Tearout", genres) < 0 {
			t.Errorf("genres = %+v", genres)
		}
		return err
	})
}

// slowAsker lets something else happen before every answer.
type slowAsker struct {
	ask.Asker
	meanwhile func()
}

func (a slowAsker) Ask(ctx context.Context, r ask.Request, out any) error {
	a.meanwhile()
	return a.Asker.Ask(ctx, r, out)
}

// A suggestion and a check by a better model can run at the same time.
func TestAWeakerModelDoesNotUndoABetterOne(t *testing.T) {
	s := newShelf(t, "Riddim")
	weak, better := s.sweeper(config.Config{}), s.sweeper(config.Config{})
	weak.Model, better.Model = ask.Models[0].ID, ask.Models[2].ID
	// The better model answers while the weaker one still thinks.
	weak.Claude = slowAsker{weak.Claude, sync.OnceFunc(func() { s.propose(better, 5) })}
	s.propose(weak, 5)
	s.tx(func(tx *store.Tx) error {
		descriptions, err := tx.Descriptions()
		if got := descriptions[s.trackIn(tx, "Riddim")].Model; got != better.Model {
			t.Errorf("the description is from %s", got)
		}
		return err
	})
}
