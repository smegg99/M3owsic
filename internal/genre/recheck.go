// internal/genre/recheck.go

package genre

import (
	"context"
	"errors"
	"slices"

	"github.com/smegg99/m3owsic/internal/ask"
	"github.com/smegg99/m3owsic/internal/library"
	"github.com/smegg99/m3owsic/internal/store"
)

// ErrNoGenres means that no list of genres was accepted yet.
var ErrNoGenres = errors.New("there are no genres yet")

// Weak returns those of the songs that only a weaker model has described, or none.
func (s *Sweeper) Weak(ctx context.Context, ids []library.TrackID) ([]library.TrackID, error) {
	k, err := s.load(ctx)
	if err == nil && len(k.genres) == 0 {
		err = ErrNoGenres
	}
	var weak []library.TrackID
	for _, t := range k.open(ids) {
		if s.knowsMore(k, t) {
			weak = append(weak, t.ID)
		}
	}
	return weak, err
}

// Recheck asks Claude about the weak ones of the songs. It changes no song, so the
// library can change meanwhile. Resort does the rest.
func (s *Sweeper) Recheck(ctx context.Context, ids []library.TrackID) error {
	k, err := s.load(ctx)
	if err != nil {
		return err
	}
	if len(k.genres) == 0 {
		return ErrNoGenres
	}
	songs := k.open(ids)
	weak := slices.DeleteFunc(slices.Clone(songs), func(t library.Track) bool { return !s.knowsMore(k, t) })
	if err := s.describe(ctx, k, weak); err != nil {
		return err
	}
	return s.learn(ctx, &k, songs)
}

// Resort sorts songs into the accepted genres again, by what Claude said last. It
// returns how many got another main genre.
func (s *Sweeper) Resort(ctx context.Context, ids []library.TrackID) (moved int, err error) {
	if err := s.Library.Prepare(ctx); err != nil {
		return 0, err
	}
	k, err := s.load(ctx)
	if err != nil {
		return 0, err
	}
	narrow := k.narrow(k.genres, s.Config.Genres.ReviewBelow)
	var described []library.TrackID
	for _, t := range k.open(ids) {
		d, ok := k.descriptions[t.ID]
		if !ok {
			continue
		}
		described = append(described, t.ID)
		before := t.Genres
		apply(&t, d, k.genres, s.Config.Genres, narrow)
		if !slices.Equal(before[:min(1, len(before))], t.Genres[:min(1, len(t.Genres))]) {
			moved++
		}
	}
	return moved, s.Library.ChangeAll(ctx, described, func(t *library.Track) {
		apply(t, k.descriptions[t.ID], k.genres, s.Config.Genres, narrow)
	})
}

// open returns those of the songs whose genre no person chose.
func (k known) open(ids []library.TrackID) (songs []library.Track) {
	for _, t := range k.tracks {
		if t.GenreState != library.GenreByPerson && slices.Contains(ids, t.ID) {
			songs = append(songs, t)
		}
	}
	return songs
}

// knowsMore reports whether asking about a song can give a better answer than before.
func (s Source) knowsMore(k known, t library.Track) bool {
	d, ok := k.descriptions[t.ID]
	return !ok || ask.Better(s.Model, d.Model)
}

// learn puts styles that no genre covers yet into the closest genre and remembers that.
func (s Source) learn(ctx context.Context, k *known, tracks []library.Track) error {
	var unknown []string
	for _, t := range tracks {
		for _, style := range k.descriptions[t.ID].Styles {
			if genreOf(style, k.genres) < 0 {
				unknown = append(unknown, style)
			}
		}
	}
	if unknown = unique(unknown); len(unknown) == 0 {
		return nil
	}
	matched, err := MatchStyles(ctx, s.Claude, unknown, k.genres)
	if unanswerable(err) || err == nil && len(matched) == 0 {
		return nil // the songs stay without these styles
	}
	if err != nil {
		return err
	}
	return s.Store.InTx(ctx, func(tx *store.Tx) error {
		// The user can have changed the genres while Claude was asked.
		if k.genres, err = tx.Genres(); err != nil {
			return err
		}
		for _, style := range unknown {
			if i := find(k.genres, matched[style]); i >= 0 {
				k.genres[i].Styles = append(k.genres[i].Styles, style)
			}
		}
		return tx.ReplaceGenres(k.genres)
	})
}
