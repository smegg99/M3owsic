// internal/syncer/volume.go

package syncer

import (
	"context"
	"errors"
	"os"
	"slices"

	"github.com/smegg99/m3owsic/internal/audio"
	"github.com/smegg99/m3owsic/internal/library"
	"github.com/smegg99/m3owsic/internal/store"
)

// Level gives every song the volume that the config wants, and returns how many changed.
func (s *Syncer) Level(ctx context.Context) (changed int, failed []Failure, err error) {
	if err := s.Prepare(ctx); err != nil {
		return 0, nil, err
	}
	return s.level(ctx)
}

func (s *Syncer) level(ctx context.Context) (changed int, failed []Failure, err error) {
	if _, on := s.Config.Volume.Target(); on {
		if failed, err = s.listen(ctx); err != nil {
			return 0, failed, err
		}
	}
	active, err := s.tracks(ctx, library.Active)
	if err != nil {
		return 0, failed, err
	}
	songs := slices.DeleteFunc(active, func(t library.Track) bool { return s.gain(t) == t.Gain })
	s.together(ctx, Leveling, len(songs), func(i int) func() {
		done, err := s.setGain(ctx, songs[i])
		return func() {
			if err != nil && ctx.Err() == nil {
				failed = append(failed, Failure{Title: songs[i].Artist + " - " + songs[i].Title, Err: err})
			}
			if done {
				changed++
			}
		}
	})
	return changed, failed, ctx.Err()
}

// gain is what the file of a song should have. A song that was not measured keeps its own.
func (s *Syncer) gain(t library.Track) float64 {
	target, on := s.Config.Volume.Target()
	switch {
	case !on:
		return 0
	case t.Loudness == 0:
		return t.Gain
	default:
		return audio.Gain(t.Loudness, t.Peak, target)
	}
}

// listen measures every song once. That takes long and changes no file, so others can
// change the library meanwhile. Each answer is saved at once.
func (s *Syncer) listen(ctx context.Context) (failed []Failure, err error) {
	active, err := s.tracks(ctx, library.Active)
	if err != nil {
		return nil, err
	}
	songs := slices.DeleteFunc(active, func(t library.Track) bool { return t.Loudness != 0 })
	if len(songs) == 0 {
		return nil, nil
	}
	err = s.idle(ctx, func() {
		s.together(ctx, Listening, len(songs), func(i int) func() {
			err := s.measureLoudness(ctx, songs[i])
			return func() {
				if err != nil && ctx.Err() == nil {
					failed = append(failed, Failure{Title: songs[i].Artist + " - " + songs[i].Title, Err: err})
				}
			}
		})
	})
	return failed, errors.Join(err, ctx.Err())
}

func (s *Syncer) measureLoudness(ctx context.Context, song library.Track) error {
	loudness, peak, err := s.Audio.Loudness(ctx, s.Files.Abs(song.Path))
	if err != nil {
		if _, gone := os.Stat(s.Files.Abs(song.Path)); library.Missing(gone) {
			return nil // removed or renamed in the meantime
		}
		return err
	}
	return s.Store.InTx(ctx, func(tx *store.Tx) error {
		t, err := tx.Track(song.ID)
		if errors.Is(err, store.ErrNotFound) || err == nil && !slices.Equal(t.Fingerprint, song.Fingerprint) {
			return nil // removed, or replaced by a better copy
		}
		if err != nil {
			return err
		}
		t.Loudness, t.Peak = loudness, peak
		return tx.SaveTrack(&t)
	})
}

// setGain changes a few bytes of an Opus file. Other formats keep the gain in their tags,
// so their files are written again.
func (s *Syncer) setGain(ctx context.Context, song library.Track) (done bool, err error) {
	if audio.Extension(song.Codec) != audio.Extension("opus") {
		_, err := s.change(ctx, song.ID, func(t *library.Track) { t.Gain = s.gain(*t) })
		return err == nil, err
	}
	path := s.Files.Abs(song.Path)
	info, err := os.Stat(path)
	if err != nil || !unchanged(song, info) {
		return false, nil //nolint:nilerr // the user changed it just now, and the next sync looks at that first
	}
	song.Gain = s.gain(song)
	if err := s.Audio.SetGain(path, song.Gain); err != nil {
		return false, err
	}
	if err := s.stat(&song); err != nil {
		return false, err
	}
	return true, s.Store.InTx(ctx, func(tx *store.Tx) error { return tx.SaveTrack(&song) })
}
