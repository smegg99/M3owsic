// internal/syncer/mixes.go

package syncer

import (
	"context"
	"errors"
	"maps"
	"slices"
	"strings"

	"github.com/smegg99/m3owsic/internal/library"
	"github.com/smegg99/m3owsic/internal/store"
)

var (
	// ErrMixExists means that a mix of the config or a saved mix has this name.
	ErrMixExists = errors.New("a mix with this name exists")
	// ErrNoMix means that no saved mix has this name.
	ErrNoMix = errors.New("no saved mix has this name")
)

// FreeMixName returns ErrMixExists when a name is taken.
func (s *Syncer) FreeMixName(ctx context.Context, name string) error {
	taken := slices.Collect(maps.Keys(s.Config.Mixes))
	err := s.Store.InTx(ctx, func(tx *store.Tx) error {
		saved, err := tx.Mixes()
		for _, m := range saved {
			taken = append(taken, m.Name)
		}
		return err
	})
	if err == nil && slices.ContainsFunc(taken, func(have string) bool { return strings.EqualFold(have, name) }) {
		return ErrMixExists
	}
	return err
}

// SaveMix keeps a list of songs under a new name.
func (s *Syncer) SaveMix(ctx context.Context, name string, tracks []library.Track) error {
	if err := s.FreeMixName(ctx, name); err != nil {
		return err
	}
	ids := make([]library.TrackID, len(tracks))
	for i, t := range tracks {
		ids[i] = t.ID
	}
	if err := s.Store.InTx(ctx, func(tx *store.Tx) error { return tx.SaveMix(name, ids) }); err != nil {
		return err
	}
	return s.Rebuild(ctx)
}

// SavedMix finds a saved mix, or returns ErrNoMix.
func (s *Syncer) SavedMix(ctx context.Context, name string) (mix store.Mix, err error) {
	err = s.Store.InTx(ctx, func(tx *store.Tx) error {
		saved, err := tx.Mixes()
		if err != nil {
			return err
		}
		i := slices.IndexFunc(saved, func(m store.Mix) bool { return strings.EqualFold(m.Name, name) })
		if i < 0 {
			return ErrNoMix
		}
		mix = saved[i]
		return nil
	})
	return mix, err
}

// RemoveMix deletes a saved mix. Only songs that no other list holds can leave.
func (s *Syncer) RemoveMix(ctx context.Context, mix store.Mix, songs library.Fate) (Result, error) {
	var r Result
	if err := s.Prepare(ctx); err != nil {
		return r, err
	}
	err := s.Store.InTx(ctx, func(tx *store.Tx) error {
		if err := tx.DeleteMix(mix.Name); err != nil || songs == library.KeepSongs {
			return err
		}
		var videos []string
		for _, id := range mix.Tracks {
			source, err := tx.SourceOf(id)
			if err != nil {
				return err
			}
			videos = append(videos, source.VideoID)
		}
		return s.trashUnused(tx, videos, &r)
	})
	if err != nil {
		return r, err
	}
	return r, s.finishRemoval(ctx, songs, &r)
}

// RenameMix gives a saved mix another name, or returns ErrMixExists.
func (s *Syncer) RenameMix(ctx context.Context, mix store.Mix, name string) error {
	if !strings.EqualFold(mix.Name, name) {
		if err := s.FreeMixName(ctx, name); err != nil {
			return err
		}
	}
	if err := s.Store.InTx(ctx, func(tx *store.Tx) error { return tx.RenameMix(mix.Name, name) }); err != nil {
		return err
	}
	return s.Rebuild(ctx)
}
