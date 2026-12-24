// internal/syncer/removals.go

package syncer

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
	"slices"
	"strings"

	"github.com/smegg99/m3owsic/internal/library"
	"github.com/smegg99/m3owsic/internal/store"
	"github.com/smegg99/m3owsic/internal/youtube"
)

// change is what a listing means for one playlist.
type change struct {
	playlist library.Playlist
	order    []string        // the new entries
	gone     map[string]bool // availability of downloaded videos, where it changed
	left     []string        // videos the user removed
}

// readPlaylists compares every playlist with YouTube and applies all differences at
// once, so a song that moved to another playlist never looks removed.
func (s *Syncer) readPlaylists(ctx context.Context, o Options, r *Result) error {
	asked, err := s.tracked()
	if err != nil {
		return err
	}
	var lists map[string]youtube.Listing
	if err := s.idle(ctx, func() { lists = s.list(ctx, asked, r) }); err != nil {
		return err
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	playlists, dropped, err := s.playlistsNow(ctx)
	if err != nil {
		return err
	}
	var changes []change
	for _, p := range playlists {
		list, ok := lists[p.ID]
		if !ok {
			continue
		}
		c, err := s.compare(ctx, p, list, o, r)
		if err != nil {
			return err
		}
		changes = append(changes, c)
	}
	return s.Store.InTx(ctx, func(tx *store.Tx) error {
		for _, p := range dropped {
			r.problem(ProblemDropped, p.Name)
			p.State = library.PlaylistDropped
			if err := tx.SavePlaylist(p); err != nil {
				return err
			}
		}
		var left []string
		for _, c := range changes {
			if err := saveChange(tx, c); err != nil {
				return err
			}
			left = append(left, c.left...)
		}
		return errors.Join(s.trashUnused(tx, left, r), s.reviveListed(tx, r))
	})
}

// playlistsNow returns the playlists of the config, and those that the user deleted from
// it by hand. They can come and go while YouTube answers.
func (s *Syncer) playlistsNow(ctx context.Context) (tracked, dropped []library.Playlist, err error) {
	// A new one is in the config before it is in the database, so reading in the other
	// order finds no strangers.
	if err := s.Store.InTx(ctx, func(tx *store.Tx) (err error) {
		dropped, err = tx.Playlists()
		return err
	}); err != nil {
		return nil, nil, err
	}
	if tracked, err = s.tracked(); err != nil {
		return nil, nil, err
	}
	return tracked, slices.DeleteFunc(dropped, func(p library.Playlist) bool {
		return p.State == library.PlaylistKept || slices.ContainsFunc(tracked, func(t library.Playlist) bool { return t.ID == p.ID })
	}), nil
}

// compare decides about each downloaded video that is no longer in the playlist.
func (s *Syncer) compare(ctx context.Context, p library.Playlist, list youtube.Listing, o Options, r *Result) (change, error) {
	c := change{playlist: p, gone: map[string]bool{}}
	var before []library.Entry
	var known catalog
	err := s.Store.InTx(ctx, func(tx *store.Tx) (err error) {
		if before, err = tx.Entries(p.ID); err != nil {
			return err
		}
		known, err = readCatalog(tx)
		return err
	})
	if err != nil {
		return c, err
	}

	listed := map[string]bool{}
	for _, item := range list.Items {
		source, downloaded := known.sources[item.VideoID]
		if item.Gone && !downloaded {
			continue
		}
		if downloaded && source.Gone != item.Gone {
			c.gone[item.VideoID] = item.Gone
		}
		listed[item.VideoID] = true
		s.titles[item.VideoID] = strings.TrimSuffix(item.Channel, " - Topic") + " - " + item.Title
		c.order = append(c.order, item.VideoID)
	}

	keep, missing, downloaded := leftListing(before, known, listed)
	switch {
	case list.Partial:
		r.problem(ProblemPartial, p.Name)
	case 2*len(missing) > downloaded && !o.AcceptRemovals:
		r.problem(ProblemRemovals, p.Name)
	default:
		if err := s.probe(ctx, missing, &c, keep); err != nil {
			return c, err
		}
	}
	c.order = insertKept(before, c.order, keep)
	return c, nil
}

// leftListing finds the downloaded videos that a listing no longer has. missing are
// those not yet known to be gone from YouTube.
func leftListing(before []library.Entry, known catalog, listed map[string]bool) (keep map[string]bool, missing []string, downloaded int) {
	keep = map[string]bool{}
	seen := map[string]bool{}
	for _, e := range before {
		source, ok := known.sources[e.VideoID]
		if !ok || seen[e.VideoID] {
			continue
		}
		seen[e.VideoID] = true
		if listed[e.VideoID] {
			continue
		}
		keep[e.VideoID] = true
		if !source.Gone {
			missing = append(missing, e.VideoID)
		}
	}
	return keep, missing, len(seen)
}

// probe removes videos from keep that still exist, because then the user removed them.
func (s *Syncer) probe(ctx context.Context, missing []string, c *change, keep map[string]bool) error {
	for i, id := range missing {
		if i > 0 {
			if err := s.Sleep(ctx, s.pause()); err != nil {
				return err
			}
		}
		switch s.YouTube.Probe(ctx, id) {
		case youtube.Available:
			delete(keep, id)
			c.left = append(c.left, id)
		case youtube.Gone:
			c.gone[id] = true
		case youtube.Unknown:
			return ctx.Err() // more questions would fail too, and the rest stays
		}
	}
	return ctx.Err()
}

// insertKept adds videos that left the listing after their old neighbor.
func insertKept(before []library.Entry, order []string, keep map[string]bool) []string {
	at := 0
	for _, e := range before {
		if keep[e.VideoID] {
			order = slices.Insert(order, at, e.VideoID)
			at++
		} else if i := slices.Index(order[at:], e.VideoID); i >= 0 {
			at += i + 1
		}
	}
	return order
}

func saveChange(tx *store.Tx, c change) error {
	if err := errors.Join(tx.SavePlaylist(c.playlist), tx.ReplaceEntries(c.playlist.ID, c.order)); err != nil {
		return err
	}
	for id, gone := range c.gone {
		source, err := tx.Source(id)
		if err != nil {
			return err
		}
		source.Gone = gone
		if err := tx.SaveSource(source); err != nil {
			return err
		}
	}
	return nil
}

// trashUnused trashes the songs of these videos that no playlist and no saved mix holds.
func (s *Syncer) trashUnused(tx *store.Tx, videos []string, r *Result) error {
	known, err := readCatalog(tx)
	if err != nil {
		return err
	}
	entries, err := entriesOf(tx, library.PlaylistTracked, library.PlaylistDropped, library.PlaylistKept)
	if err != nil {
		return err
	}
	mixes, err := tx.Mixes()
	if err != nil {
		return err
	}
	used := map[library.TrackID]bool{}
	for _, e := range entries {
		if t, ok := known.song(e.VideoID); ok {
			used[t.ID] = true
		}
	}
	for _, mix := range mixes {
		for _, id := range mix.Tracks {
			used[known.original(id).ID] = true
		}
	}
	for _, video := range videos {
		t, ok := known.song(video)
		if !ok || used[t.ID] || t.State != library.Active {
			continue
		}
		used[t.ID] = true // two of its videos can leave at once
		t.State, t.StateAt = library.Trashed, s.Now()
		if err := tx.SaveTrack(&t); err != nil {
			return err
		}
		r.Trashed = append(r.Trashed, t)
	}
	return nil
}

// reviveListed brings back trashed songs that are in a tracked playlist again.
func (s *Syncer) reviveListed(tx *store.Tx, r *Result) error {
	known, err := readCatalog(tx)
	if err != nil {
		return err
	}
	entries, err := entriesOf(tx, library.PlaylistTracked)
	if err != nil {
		return err
	}
	done := map[library.TrackID]bool{}
	for _, e := range entries {
		t, ok := known.song(e.VideoID)
		if !ok || t.State != library.Trashed || done[t.ID] {
			continue
		}
		done[t.ID] = true
		if !s.Files.InTrash(t) {
			// Someone emptied the trash by hand, so the song is new again.
			if err := s.forget(tx, t); err != nil {
				return err
			}
			continue
		}
		if err := s.revive(tx, &t); err != nil {
			return err
		}
		r.Restored = append(r.Restored, t)
	}
	return nil
}

// revive makes a track active under a free path. settle then moves its file.
func (s *Syncer) revive(tx *store.Tx, t *library.Track) error {
	path, err := s.freePath(tx, *t)
	if err != nil {
		return err
	}
	t.Path, t.State, t.StateAt, t.DuplicateOf = path, library.Active, s.Now(), 0
	return tx.SaveTrack(t)
}

// forget deletes a track, its duplicates and their trashed files. The files go first,
// because the database can give the same ID to another track.
func (s *Syncer) forget(tx *store.Tx, t library.Track) error {
	duplicates, err := tx.Tracks(library.Duplicate)
	if err != nil {
		return err
	}
	for _, d := range append(duplicates, t) {
		if d.ID != t.ID && d.DuplicateOf != t.ID {
			continue
		}
		if err := errors.Join(s.Files.EmptyTrash(d), tx.DeleteTrack(d.ID)); err != nil {
			return err
		}
	}
	return nil
}

// expireTrash deletes files that waited long enough. A duplicate and an
// unwanted song stay known without their file.
func (s *Syncer) expireTrash(ctx context.Context) error {
	limit := s.Now().AddDate(0, 0, -s.Config.TrashDays)
	return s.Store.InTx(ctx, func(tx *store.Tx) error {
		tracks, err := tx.Tracks(library.Trashed, library.Duplicate, library.Unwanted)
		if err != nil {
			return err
		}
		for _, t := range tracks {
			if t.StateAt.After(limit) {
				continue
			}
			if t.State == library.Trashed {
				err = s.forget(tx, t)
			} else {
				err = s.Files.EmptyTrash(t)
			}
			if err != nil {
				return err
			}
		}
		return nil
	})
}

// ErrNotRestorable means the song is not in the trash and was not deleted.
var ErrNotRestorable = errors.New("this song is neither trashed nor unwanted")

// Restore brings back a trashed or unwanted song.
func (s *Syncer) Restore(ctx context.Context, id library.TrackID) error {
	var r Result
	if err := s.prepare(ctx, &r); err != nil {
		return err
	}
	if slices.ContainsFunc(r.Restored, func(t library.Track) bool { return t.ID == id }) {
		return s.Rebuild(ctx) // its file was already back
	}
	var t library.Track
	err := s.Store.InTx(ctx, func(tx *store.Tx) (err error) {
		if t, err = tx.Track(id); err != nil {
			return err
		}
		switch {
		case t.State != library.Trashed && t.State != library.Unwanted:
			return ErrNotRestorable
		case s.Files.InTrash(t):
			return s.revive(tx, &t)
		default:
			return nil
		}
	})
	if err != nil {
		return err
	}
	if t.State != library.Active {
		if err := s.downloadAgain(ctx, t); err != nil {
			return err
		}
	}
	return errors.Join(s.settle(ctx), s.Rebuild(ctx))
}

// downloadAgain fetches the file of a known track that no longer has one.
func (s *Syncer) downloadAgain(ctx context.Context, t library.Track) error {
	source, err := s.sourceOf(ctx, t.ID)
	if err != nil {
		return err
	}
	video, format, err := s.look(ctx, source.VideoID)
	if err != nil {
		return err
	}
	d, err := s.fetch(ctx, video, format)
	if err != nil {
		return err
	}
	return errors.Join(s.replaceAudio(ctx, d, t, noExtra), os.RemoveAll(d.dir))
}

func (s *Syncer) sourceOf(ctx context.Context, id library.TrackID) (source library.Source, err error) {
	err = s.Store.InTx(ctx, func(tx *store.Tx) (err error) {
		source, err = tx.SourceOf(id)
		return err
	})
	return source, err
}

// Discard removes songs that the user does not want, although a playlist has them. They
// are not downloaded again.
func (s *Syncer) Discard(ctx context.Context, ids []library.TrackID, fate library.Fate) error {
	if err := s.Prepare(ctx); err != nil {
		return err
	}
	for _, id := range ids {
		var t library.Track
		err := s.Store.InTx(ctx, func(tx *store.Tx) (err error) {
			t, err = tx.Track(id)
			return err
		})
		switch {
		case errors.Is(err, store.ErrNotFound) || err == nil && t.State != library.Active:
			continue
		case err != nil:
			return err
		}
		// The file goes first. After a crash here, the next run brings it back from the trash.
		if err := s.Files.ToTrash(ctx, t); err != nil {
			return err
		}
		t.State, t.StateAt = library.Unwanted, s.Now()
		if err := s.Store.InTx(ctx, func(tx *store.Tx) error { return tx.SaveTrack(&t) }); err != nil {
			return err
		}
		if fate == library.DeleteSongs {
			if err := s.Files.EmptyTrash(t); err != nil {
				return err
			}
		}
	}
	return s.Rebuild(ctx)
}

// Untrack stops a playlist. Only songs that no other list holds can leave.
func (s *Syncer) Untrack(ctx context.Context, playlistID string, songs library.Fate) (Result, error) {
	var r Result
	if err := s.Prepare(ctx); err != nil {
		return r, err
	}
	err := s.Store.InTx(ctx, func(tx *store.Tx) error {
		playlists, err := tx.Playlists()
		if err != nil {
			return err
		}
		i := slices.IndexFunc(playlists, func(p library.Playlist) bool { return p.ID == playlistID })
		if i < 0 {
			return nil // it was added and never synced
		}
		p := playlists[i]
		if err := clearDropped(tx, playlists, p); err != nil {
			return err
		}
		if songs == library.KeepSongs {
			p.State = library.PlaylistKept
			return tx.SavePlaylist(p)
		}
		entries, err := tx.Entries(p.ID)
		if err != nil {
			return err
		}
		var videos []string
		for _, e := range entries {
			videos = append(videos, e.VideoID)
		}
		return errors.Join(tx.DeletePlaylist(p.ID), s.trashUnused(tx, videos, &r))
	})
	if err != nil {
		return r, err
	}
	return r, errors.Join(s.dropCover(playlistID), s.finishRemoval(ctx, songs, &r))
}

// finishRemoval moves the files of trashed songs, or deletes them for good.
func (s *Syncer) finishRemoval(ctx context.Context, songs library.Fate, r *Result) error {
	if err := s.settle(ctx); err != nil {
		return err
	}
	if songs == library.DeleteSongs {
		r.Deleted, r.Trashed = r.Trashed, nil
		err := s.Store.InTx(ctx, func(tx *store.Tx) error {
			for _, t := range r.Deleted {
				if err := s.forget(tx, t); err != nil {
					return err
				}
			}
			return nil
		})
		if err != nil {
			return err
		}
	}
	return s.Rebuild(ctx)
}

// clearDropped updates the problem that asked the user about this playlist.
func clearDropped(tx *store.Tx, playlists []library.Playlist, decided library.Playlist) error {
	problems, err := tx.Problems()
	if err != nil {
		return err
	}
	r := Result{Problems: slices.DeleteFunc(problems, func(p store.Problem) bool { return p.Kind == ProblemDropped })}
	for _, p := range playlists {
		if p.State == library.PlaylistDropped && p.ID != decided.ID {
			r.problem(ProblemDropped, p.Name)
		}
	}
	return tx.ReplaceProblems(r.Problems)
}

var errOtherRecording = fmt.Errorf("%w: the better version is a different recording", youtube.ErrVideo)

// Upgrade replaces songs of standard quality that now have a Premium version.
func (s *Syncer) Upgrade(ctx context.Context) (Result, error) {
	var r Result
	if err := s.prepare(ctx, &r); err != nil {
		return r, err
	}
	var songs map[string]library.Track
	err := s.Store.InTx(ctx, func(tx *store.Tx) (err error) {
		songs, err = standardSongs(tx)
		return err
	})
	if err != nil {
		return r, err
	}
	ask := func(context.Context) (backlog, error) {
		return backlog{retry: slices.Sorted(maps.Keys(songs))}, nil
	}
	err = s.each(ctx, &r, ask, s.loadBetter, func(l loaded) error {
		if l.err != nil || l.song.dir == "" {
			return l.err
		}
		return s.upgrade(ctx, l.song, songs[l.id].ID, &r)
	})
	return r, errors.Join(err, s.Rebuild(ctx))
}

// loadBetter downloads nothing when there is no Premium version.
func (s *Syncer) loadBetter(ctx context.Context, id string) loaded {
	video, format, err := s.look(ctx, id)
	l := loaded{id: id, title: video.Title, err: err}
	if err == nil && format.Bitrate >= youtube.PremiumBitrate {
		l.song, l.err = s.fetch(ctx, video, format)
	}
	return l
}

func (s *Syncer) upgrade(ctx context.Context, d download, id library.TrackID, r *Result) error {
	// The user can change or remove the song while its better version loads.
	var song library.Track
	err := s.Store.InTx(ctx, func(tx *store.Tx) (err error) {
		song, err = tx.Track(id)
		return err
	})
	if errors.Is(err, store.ErrNotFound) || err == nil && song.State != library.Active {
		return nil
	}
	if err != nil {
		return err
	}
	if verdict, _ := s.judge(d.track, song); verdict != library.PairSame {
		return errOtherRecording
	}
	if err := s.refresh(ctx, &song, r); err != nil || song.State != library.Active {
		return err
	}
	if err := s.replaceAudio(ctx, d, song, noExtra); err != nil {
		return err
	}
	song.Bitrate = d.track.Bitrate
	r.Upgraded = append(r.Upgraded, song)
	return nil
}

// standardSongs returns the songs below Premium quality by their video.
func standardSongs(tx *store.Tx) (map[string]library.Track, error) {
	active, err := tx.Tracks(library.Active)
	if err != nil {
		return nil, err
	}
	songs := map[string]library.Track{}
	for _, t := range active {
		source, err := tx.SourceOf(t.ID)
		if err != nil {
			return nil, err
		}
		if t.Bitrate < youtube.PremiumBitrate && !source.Gone {
			songs[source.VideoID] = t
		}
	}
	return songs, nil
}

func noExtra(*store.Tx) error { return nil }
