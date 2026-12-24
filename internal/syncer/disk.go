// internal/syncer/disk.go

package syncer

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"slices"

	"github.com/smegg99/m3owsic/internal/library"
	"github.com/smegg99/m3owsic/internal/store"
)

// More missing files than both limits are more likely an unmounted drive than a decision.
const (
	manyMissing        = 10
	manyMissingPercent = 20
)

// ErrLibraryMissing means so many files are gone that nothing may be changed.
var ErrLibraryMissing = errors.New("the library folder or many of its files are missing")

// Prepare makes the database match the disk and finishes the work of an interrupted run.
func (s *Syncer) Prepare(ctx context.Context) error { return s.prepare(ctx, &Result{}) }

// prepare makes the database match the disk before a command changes anything.
func (s *Syncer) prepare(ctx context.Context, r *Result) error {
	present, err := s.checkDisk(ctx, Options{}, r)
	if err == nil && !present {
		return ErrLibraryMissing
	}
	return err
}

// checkDisk finds files that the user deleted, edited or put back. It returns false
// when so much is missing that a sync must not continue.
func (s *Syncer) checkDisk(ctx context.Context, o Options, r *Result) (present bool, err error) {
	active, err := s.tracks(ctx, library.Active)
	if err != nil {
		return false, err
	}
	_, err = os.Stat(s.Files.Abs("Library"))
	if len(active) > 0 && library.Missing(err) && !o.AcceptMissing {
		r.problem(ProblemMissing, fmt.Sprintf("%d/%d", len(active), len(active)))
		return false, nil
	}

	if err := s.settle(ctx); err != nil {
		return false, err
	}
	if err := s.adoptReturned(ctx, r); err != nil {
		return false, err
	}
	if active, err = s.tracks(ctx, library.Active); err != nil {
		return false, err
	}
	missing := 0
	for _, t := range active {
		if _, err := os.Stat(s.Files.Abs(t.Path)); library.Missing(err) {
			missing++
		}
	}
	many := missing > manyMissing && missing*100 > len(active)*manyMissingPercent
	if (many || missing > 1 && missing == len(active)) && !o.AcceptMissing {
		r.problem(ProblemMissing, fmt.Sprintf("%d/%d", missing, len(active)))
		return false, nil
	}
	for _, t := range active {
		if err := s.refresh(ctx, &t, r); err != nil {
			return false, err
		}
	}
	return true, nil
}

// adoptReturned makes a deleted song active again when its file came back.
func (s *Syncer) adoptReturned(ctx context.Context, r *Result) error {
	unwanted, err := s.tracks(ctx, library.Unwanted)
	if err != nil {
		return err
	}
	for _, t := range unwanted {
		if info, err := os.Stat(s.Files.Abs(t.Path)); err != nil || !unchanged(t, info) {
			continue
		}
		t.State, t.StateAt = library.Active, s.Now()
		if err := s.Store.InTx(ctx, func(tx *store.Tx) error { return tx.SaveTrack(&t) }); err != nil {
			return err
		}
		r.Restored = append(r.Restored, t)
	}
	return nil
}

// refresh reads what the user did to the file of an active track. Without a file the
// track becomes unwanted. Changed genres and names are kept and locked.
func (s *Syncer) refresh(ctx context.Context, t *library.Track, r *Result) error {
	info, err := os.Stat(s.Files.Abs(t.Path))
	switch {
	case library.Missing(err):
		t.State, t.StateAt = library.Unwanted, s.Now()
		r.Unwanted = append(r.Unwanted, *t)
	case err != nil:
		return fmt.Errorf("check library: %w", err)
	case unchanged(*t, info):
		return nil
	default:
		tags, err := s.Audio.ReadTags(s.Files.Abs(t.Path))
		if err != nil {
			r.Failed = append(r.Failed, Failure{Title: t.Artist + " - " + t.Title, Err: err})
			return nil
		}
		if !slices.Equal(tags.Genres, t.Genres) {
			t.Genres, t.GenreState = tags.Genres, library.GenreByPerson
		}
		tags.Artist, tags.Title = library.Printable(tags.Artist), library.Printable(tags.Title)
		if tags.Artist != "" && tags.Title != "" && (tags.Artist != t.Artist || tags.Title != t.Title) {
			t.Artist, t.Title, t.Names = tags.Artist, tags.Title, library.NameByPerson
		}
		t.Size, t.ModTime = info.Size(), info.ModTime()
	}
	return s.Store.InTx(ctx, func(tx *store.Tx) error { return tx.SaveTrack(t) })
}

func (s *Syncer) tracks(ctx context.Context, states ...library.State) (tracks []library.Track, err error) {
	err = s.Store.InTx(ctx, func(tx *store.Tx) (err error) {
		tracks, err = tx.Tracks(states...)
		return err
	})
	return tracks, err
}

// unchanged compares milliseconds, which is what the database keeps.
func unchanged(t library.Track, info fs.FileInfo) bool {
	return info.Size() == t.Size && info.ModTime().UnixMilli() == t.ModTime.UnixMilli()
}

// settle moves files to where the database says they are. The database always changes
// first, so this also finishes the work of an interrupted run.
func (s *Syncer) settle(ctx context.Context) error {
	if err := s.cleanUp(ctx, nil); err != nil {
		return err
	}
	tracks, err := s.tracks(ctx)
	if err != nil {
		return err
	}
	for _, t := range tracks {
		if err := s.settleTrack(ctx, t); err != nil {
			return err
		}
	}
	return nil
}

func (s *Syncer) settleTrack(ctx context.Context, t library.Track) error {
	info, err := os.Stat(s.Files.Abs(t.Path))
	if err != nil && !library.Missing(err) {
		return fmt.Errorf("check library: %w", err)
	}
	present := err == nil
	switch {
	case t.State == library.Active && !present && s.Files.InTrash(t):
		return s.takeBack(ctx, t)
	case (t.State == library.Trashed || t.State == library.Duplicate) && present && unchanged(t, info):
		// A changed file at the old path is a new file of the user.
		return s.Files.ToTrash(ctx, t)
	default:
		return nil
	}
}

func (s *Syncer) takeBack(ctx context.Context, t library.Track) error {
	if err := s.Files.FromTrash(ctx, t); err != nil {
		return err
	}
	if err := s.stat(&t); err != nil {
		return err
	}
	return s.Store.InTx(ctx, func(tx *store.Tx) error { return tx.SaveTrack(&t) })
}
