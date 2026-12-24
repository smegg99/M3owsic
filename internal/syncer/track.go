// internal/syncer/track.go

package syncer

import (
	"context"
	"errors"
	"slices"

	"github.com/smegg99/m3owsic/internal/config"
	"github.com/smegg99/m3owsic/internal/library"
	"github.com/smegg99/m3owsic/internal/store"
	"github.com/smegg99/m3owsic/internal/youtube"
)

// Track makes a playlist known that was just added to the config. It needs no lock, and
// a sync that is running loads its songs too.
func (s *Syncer) Track(ctx context.Context, name string, list youtube.Listing) error {
	err := s.Store.InTx(ctx, func(tx *store.Tx) error {
		// It can have been here before. Only a sync decides about songs that left it.
		entries, err := tx.Entries(list.ID)
		if err != nil {
			return err
		}
		var order []string
		for _, e := range entries {
			order = append(order, e.VideoID)
		}
		for _, item := range list.Items {
			if !item.Gone && !slices.Contains(order, item.VideoID) {
				order = append(order, item.VideoID)
			}
		}
		return errors.Join(
			tx.SavePlaylist(library.Playlist{ID: list.ID, Name: name, State: library.PlaylistTracked}),
			tx.ReplaceEntries(list.ID, order))
	})
	if err != nil {
		return err
	}
	_ = s.SaveCover(ctx, list) // a playlist works without its cover, and a sync tries again
	return nil
}

// RenamePlaylist follows a new name in the config.
func (s *Syncer) RenamePlaylist(ctx context.Context, id, name string) error {
	err := s.Store.InTx(ctx, func(tx *store.Tx) error {
		all, err := tx.Playlists()
		at := slices.IndexFunc(all, func(p library.Playlist) bool { return p.ID == id })
		if err != nil || at < 0 { // the first sync has not seen it yet
			return err
		}
		all[at].Name = name
		return tx.SavePlaylist(all[at])
	})
	if err != nil {
		return err
	}
	return s.Rebuild(ctx)
}

// tracked returns the playlists of the config as it is now.
func (s *Syncer) tracked() ([]library.Playlist, error) {
	configured, err := s.Playlists()
	if err != nil {
		return nil, err
	}
	playlists := make([]library.Playlist, len(configured))
	for i, p := range configured {
		id, err := config.PlaylistID(p.URL)
		if err != nil {
			return nil, err
		}
		playlists[i] = library.Playlist{ID: id, Name: p.Name, State: library.PlaylistTracked}
	}
	return playlists, nil
}

// list reads playlists from YouTube. One that cannot be read is missing in the answer.
func (s *Syncer) list(ctx context.Context, playlists []library.Playlist, r *Result) map[string]youtube.Listing {
	type answer struct {
		list youtube.Listing
		err  error
	}
	answers := make([]answer, len(playlists))
	inParallel(s.atOnce(), len(playlists), func(i int) (more bool) {
		a := &answers[i]
		if a.list, a.err = s.YouTube.List(ctx, playlists[i].ID); a.err == nil {
			_ = s.SaveCover(ctx, a.list)
		}
		return ctx.Err() == nil && !errors.Is(a.err, youtube.ErrRefused)
	})
	lists := map[string]youtube.Listing{}
	for i, a := range answers {
		switch {
		case errors.Is(a.err, youtube.ErrRefused):
			if !r.has(ProblemRefused) {
				r.problem(ProblemRefused, a.err.Error())
			}
		case a.err != nil:
			r.Failed = append(r.Failed, Failure{Title: playlists[i].Name, Playlist: true, Err: a.err})
		case a.list.ID != "": // otherwise it was not asked for after a refusal
			lists[a.list.ID] = a.list
		}
	}
	return lists
}
