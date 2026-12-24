// internal/syncer/edit.go

package syncer

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"sync"
	"sync/atomic"

	"github.com/smegg99/m3owsic/internal/library"
	"github.com/smegg99/m3owsic/internal/store"
)

// ErrNoFile means the song has no file in the library, for example because the user deleted it.
var ErrNoFile = errors.New("this song has no file in the library")

// Change edits an active song. What a file can hold goes into the tags and
// the database, and the file is renamed to match.
func (s *Syncer) Change(ctx context.Context, id library.TrackID, edit func(*library.Track)) (library.Track, error) {
	if err := s.Prepare(ctx); err != nil {
		return library.Track{}, err
	}
	t, err := s.change(ctx, id, edit)
	if err != nil {
		return t, err
	}
	return t, s.Rebuild(ctx)
}

// ChangeAll edits many songs, several at once. One that cannot be changed does not stop
// the others. edit must not change names, because two songs could choose the same path.
func (s *Syncer) ChangeAll(ctx context.Context, ids []library.TrackID, edit func(*library.Track)) error {
	if err := s.Prepare(ctx); err != nil {
		return err
	}
	var failed []error
	s.together(ctx, Saving, len(ids), func(i int) func() {
		t, err := s.change(ctx, ids[i], edit)
		return func() {
			// The user can delete a song while a sweep runs.
			if err != nil && !errors.Is(err, ErrNoFile) {
				failed = append(failed, fmt.Errorf("%s - %s: %w", t.Artist, t.Title, err))
			}
		}
	})
	if ctx.Err() != nil {
		return ctx.Err()
	}
	return errors.Join(append(failed, s.Rebuild(ctx))...)
}

// lanes is how many songs are worked on at once. More only wait for the disk.
const lanes = 8

// together runs work for 0 to total-1, several at once, and shows the progress. The
// functions that work returns run one after another. It stops early when ctx ends.
func (s *Syncer) together(ctx context.Context, kind Work, total int, work func(i int) func()) {
	if total == 0 {
		return
	}
	progress := s.progress()
	progress.Start(kind, total)
	defer progress.Done()

	finished := make(chan func())
	go func() {
		inParallel(lanes, total, func(i int) (more bool) {
			if ctx.Err() == nil {
				finished <- work(i)
			}
			return ctx.Err() == nil
		})
		close(finished)
	}()
	for done := range finished {
		done()
		progress.Advance()
	}
}

// inParallel runs work for 0 to total-1 on several goroutines, in order, until one says
// that there is no more to do.
func inParallel(lanes, total int, work func(i int) (more bool)) {
	var next atomic.Int64
	var stop atomic.Bool
	var group sync.WaitGroup
	for range min(lanes, total) {
		group.Go(func() {
			for i := int(next.Add(1)) - 1; i < total && !stop.Load(); i = int(next.Add(1)) - 1 {
				if !work(i) {
					stop.Store(true)
				}
			}
		})
	}
	group.Wait()
}

func (s *Syncer) change(ctx context.Context, id library.TrackID, edit func(*library.Track)) (library.Track, error) {
	var t, before library.Track
	var source library.Source
	err := s.Store.InTx(ctx, func(tx *store.Tx) (err error) {
		if before, err = tx.Track(id); err != nil {
			return err
		}
		if before.State != library.Active {
			return ErrNoFile
		}
		t = before
		edit(&t)
		if t.Artist != before.Artist || t.Title != before.Title {
			if t.Path, err = s.freePath(tx, t); err != nil {
				return err
			}
		}
		source, err = tx.SourceOf(id)
		return err
	})
	if err != nil {
		return t, err
	}
	tags := tagsOf(t, source.VideoID)
	if reflect.DeepEqual(tags, tagsOf(before, source.VideoID)) && t.Path == before.Path {
		// Writing the same tags would make sync tools copy the file again.
		return t, s.Store.InTx(ctx, func(tx *store.Tx) error { return tx.SaveTrack(&t) })
	}
	// Tags are written into a copy, so the song is complete at every moment.
	if err := os.MkdirAll(s.Work, 0o700); err != nil {
		return t, fmt.Errorf("change song: %w", err)
	}
	dir, err := os.MkdirTemp(s.Work, "edit-")
	if err != nil {
		return t, fmt.Errorf("change song: %w", err)
	}
	defer func() { _ = os.RemoveAll(dir) }()
	file := filepath.Join(dir, "song"+filepath.Ext(before.Path))
	if err := s.Files.CopyOut(ctx, before.Path, file); err != nil {
		return t, err
	}
	if err := s.Audio.WriteTags(file, tags, nil); err != nil {
		return t, err
	}
	return t, s.put(ctx, file, &t, before, noExtra)
}
