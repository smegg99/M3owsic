// internal/genre/classifier.go

package genre

import (
	"context"
	"errors"
	"slices"
	"time"

	"github.com/smegg99/m3owsic/internal/ask"
	"github.com/smegg99/m3owsic/internal/config"
	"github.com/smegg99/m3owsic/internal/library"
)

// Classifier names and sorts the songs that a sync downloaded.
type Classifier struct {
	Source
	Config config.Genres
}

// Names fixes the songs whose names a rule could not be sure of, once for each song.
// Without access to Claude they keep the names of the rule.
func (c *Classifier) Names(ctx context.Context, tracks []library.Track, heard func(done, total int)) ([]library.Track, error) {
	unclear := slices.DeleteFunc(slices.Clone(tracks), func(t library.Track) bool { return t.Names != library.NameByRule })
	if len(unclear) == 0 {
		return nil, nil
	}
	k, err := c.load(ctx)
	if err != nil {
		return nil, err
	}
	songs := make([]Song, len(unclear))
	for i, t := range unclear {
		songs[i] = k.song(t)
	}
	fixed, err := FixNames(ctx, c.Claude, songs, heard)
	if errors.Is(err, ask.ErrNoAccess) {
		return nil, nil
	}
	var done []library.Track
	for _, t := range unclear {
		if names, ok := fixed[t.ID]; ok {
			t.Artist, t.Title, t.Names = names.Artist, names.Title, library.NameFinal
			done = append(done, t)
		}
	}
	return done, err
}

// Kinds says what the long recordings are that nobody looked at yet. Without access to
// Claude only their length counts.
func (c *Classifier) Kinds(ctx context.Context, tracks []library.Track, heard func(done, total int)) ([]library.Track, error) {
	long := slices.DeleteFunc(slices.Clone(tracks), func(t library.Track) bool { return t.Kind != "" || t.Duration < library.LongFrom })
	if len(long) == 0 {
		return nil, nil
	}
	k, err := c.load(ctx)
	if err != nil {
		return nil, err
	}
	songs := make([]Song, len(long))
	for i, t := range long {
		songs[i] = k.song(t)
		songs[i].Minutes = int(t.Duration.Round(time.Minute).Minutes())
	}
	kinds, err := FindKinds(ctx, c.Claude, songs, heard)
	if errors.Is(err, ask.ErrNoAccess) {
		return nil, nil
	}
	var done []library.Track
	for _, t := range long {
		if kind, ok := kinds[t.ID]; ok {
			t.Kind = kind
			done = append(done, t)
		}
	}
	return done, err
}

// Genres sorts new songs into the accepted genres. Before the first sweep it does nothing.
func (c *Classifier) Genres(ctx context.Context, tracks []library.Track, heard func(done, total int)) ([]library.Track, error) {
	fresh := slices.DeleteFunc(slices.Clone(tracks), func(t library.Track) bool { return t.GenreState != library.GenreNone })
	if len(fresh) == 0 {
		return nil, nil
	}
	k, err := c.load(ctx)
	if err != nil || len(k.genres) == 0 {
		return nil, err
	}
	var missing []library.Track
	for _, t := range fresh {
		if _, ok := k.descriptions[t.ID]; !ok {
			missing = append(missing, t)
		}
	}
	source := c.Source
	source.Described = heard
	if err := source.describe(ctx, k, missing); err != nil {
		return nil, err
	}
	if err := c.learn(ctx, &k, fresh); err != nil {
		return nil, err
	}
	narrow := k.narrow(k.genres, c.Config.ReviewBelow)
	for i := range fresh {
		apply(&fresh[i], k.descriptions[fresh[i].ID], k.genres, c.Config, narrow)
	}
	return fresh, nil
}
