// internal/syncer/duplicates.go

package syncer

import (
	"context"
	"errors"
	"path/filepath"
	"slices"

	"github.com/smegg99/m3owsic/internal/audio"
	"github.com/smegg99/m3owsic/internal/library"
	"github.com/smegg99/m3owsic/internal/store"
	"github.com/smegg99/m3owsic/internal/youtube"
)

// match compares a new song with every known recording. It returns the closest
// track with the same recording, or the pairs that a person has to decide.
func (s *Syncer) match(ctx context.Context, d download) (same *library.Track, alike []library.Pair, err error) {
	var known catalog
	var different map[library.TrackID]bool
	err = s.Store.InTx(ctx, func(tx *store.Tx) (err error) {
		if known, err = readCatalog(tx); err != nil {
			return err
		}
		different, err = declaredDifferent(tx, known, d.source.VideoID)
		return err
	})
	if err != nil {
		return nil, nil, err
	}
	best := 0.0
	for video, source := range known.sources {
		other := known.tracks[source.Track]
		// Unwanted songs count too, or another upload would bring back a song the user deleted.
		if other.State == library.Duplicate || different[other.ID] {
			continue
		}
		verdict, score := s.judge(d.track, other)
		switch verdict {
		case library.PairSame:
			if score > best || (score == best && other.ID < same.ID) {
				best, same = score, &other
			}
		case library.PairUncertain:
			if other.State == library.Active {
				alike = append(alike, library.Pair{A: video, B: d.source.VideoID, Score: score, Verdict: library.PairUncertain})
			}
		case library.PairDifferent:
		}
	}
	return same, alike, nil
}

// declaredDifferent returns the songs that the user told apart from this video.
func declaredDifferent(tx *store.Tx, known catalog, video string) (map[library.TrackID]bool, error) {
	pairs, err := tx.Pairs()
	different := map[library.TrackID]bool{}
	for _, p := range pairs {
		if p.Verdict != library.PairDifferent || (p.A != video && p.B != video) {
			continue
		}
		for _, side := range []string{p.A, p.B} {
			if song, ok := known.song(side); ok {
				different[song.ID] = true
			}
		}
	}
	return different, err
}

func (s *Syncer) judge(a, b library.Track) (library.Verdict, float64) {
	score, limits := audio.Compare(a.Fingerprint, b.Fingerprint), s.Config.Duplicates
	return audio.Judge(score, a.Duration, b.Duration, limits.Match, limits.Uncertain), score
}

// better reports whether copy a of a recording should replace copy b. Premium quality
// matters most, then an official release.
func better(a library.Track, from library.Source, b library.Track, other library.Source) bool {
	premium := a.Bitrate >= youtube.PremiumBitrate
	if premium != (b.Bitrate >= youtube.PremiumBitrate) {
		return premium
	}
	return from.Album && !other.Album
}

// addDuplicate links a second upload to the song that is already there. A better copy
// takes over the file.
func (s *Syncer) addDuplicate(ctx context.Context, d download, song library.Track, r *Result) error {
	if song.State == library.Trashed && !s.Files.InTrash(song) {
		// Someone emptied the trash by hand, so there is nothing to bring back.
		err := s.Store.InTx(ctx, func(tx *store.Tx) error { return s.forget(tx, song) })
		if err != nil {
			return err
		}
		return s.keep(ctx, d, r)
	}
	if song.State == library.Active {
		// The user can change files while a long sync runs.
		if err := s.refresh(ctx, &song, r); err != nil {
			return err
		}
	}
	old, err := s.sourceOf(ctx, song.ID)
	if err != nil {
		return err
	}
	if song.State == library.Active && better(d.track, d.source, song, old) {
		return s.takeOver(ctx, d, song, old, r)
	}

	extra := d.track
	if err := s.Audio.WriteTags(d.file, tagsOf(extra, d.source.VideoID), d.cover); err != nil {
		return err
	}
	err = s.Store.InTx(ctx, func(tx *store.Tx) error {
		if err := s.saveDuplicate(ctx, tx, &extra, d.source, d.file, song.ID); err != nil {
			return err
		}
		if err := tx.SavePair(library.Pair{A: old.VideoID, B: d.source.VideoID, Verdict: library.PairSame}); err != nil {
			return err
		}
		if song.State == library.Trashed {
			// The song left every playlist, and this upload brings it back.
			return s.revive(tx, &song)
		}
		return nil
	})
	if err != nil {
		return err
	}
	r.Duplicates = append(r.Duplicates, extra)
	return s.settle(ctx)
}

// saveDuplicate records extra as a duplicate of a song and keeps its file in the trash.
func (s *Syncer) saveDuplicate(ctx context.Context, tx *store.Tx, extra *library.Track, source library.Source, file string, of library.TrackID) error {
	extra.State, extra.StateAt, extra.DuplicateOf = library.Duplicate, s.Now(), of
	// The path names no file. It is unique and gives the trashed file its extension.
	extra.Path = "Duplicates/" + source.VideoID + audio.Extension(extra.Codec)
	if err := tx.SaveTrack(extra); err != nil {
		return err
	}
	source.Track = extra.ID
	return errors.Join(tx.SaveSource(source), s.Files.CopyToTrash(ctx, file, *extra))
}

// takeOver gives a song the audio of a better copy. The old file becomes the duplicate.
func (s *Syncer) takeOver(ctx context.Context, d download, song library.Track, old library.Source, r *Result) error {
	extra := song
	extra.ID = 0
	kept := filepath.Join(d.dir, "old"+audio.Extension(song.Codec))
	if err := s.Files.CopyOut(ctx, song.Path, kept); err != nil {
		return err
	}
	if d.source.Album {
		song.Album, song.Released = d.track.Album, d.track.Released
		if song.Names != library.NameByPerson {
			song.Artist, song.Title, song.Names = d.track.Artist, d.track.Title, d.track.Names
		}
	}
	err := s.replaceAudio(ctx, d, song, func(tx *store.Tx) error {
		return errors.Join(
			s.saveDuplicate(ctx, tx, &extra, old, kept, song.ID),
			tx.SavePair(library.Pair{A: old.VideoID, B: d.source.VideoID, Verdict: library.PairSame}),
		)
	})
	if err == nil {
		r.Duplicates = append(r.Duplicates, extra)
	}
	return err
}

// replaceAudio puts a download behind an existing track, which becomes active and keeps
// everything else. extra runs in the transaction that saves the track.
func (s *Syncer) replaceAudio(ctx context.Context, d download, song library.Track, extra func(*store.Tx) error) error {
	song.Duration, song.Codec, song.Bitrate, song.Fingerprint = d.track.Duration, d.track.Codec, d.track.Bitrate, d.track.Fingerprint
	song.Loudness, song.Peak, song.Gain = d.track.Loudness, d.track.Peak, d.track.Gain
	var before library.Track
	err := s.Store.InTx(ctx, func(tx *store.Tx) (err error) {
		if before, err = tx.Track(song.ID); err != nil {
			return err
		}
		if before.State != library.Active || before.Codec != song.Codec ||
			before.Artist != song.Artist || before.Title != song.Title {
			song.Path, err = s.freePath(tx, song)
		}
		return err
	})
	if err != nil {
		return err
	}
	if err := s.Audio.WriteTags(d.file, tagsOf(song, d.source.VideoID), d.cover); err != nil {
		return err
	}
	if before.State != library.Active {
		song.State, song.StateAt, song.DuplicateOf = library.Active, s.Now(), 0
	}
	return s.put(ctx, d.file, &song, before, func(tx *store.Tx) error {
		// extra first: it can move the old video to another track.
		if err := extra(tx); err != nil {
			return err
		}
		d.source.Track = song.ID
		return tx.SaveSource(d.source)
	})
}

// ErrNoPair means these two tracks are not waiting for a verdict and are not duplicates.
var ErrNoPair = errors.New("these songs are not listed as duplicates")

// Resolve records what the user decided about two tracks that sound alike.
func (s *Syncer) Resolve(ctx context.Context, a, b library.TrackID, same bool) error {
	if err := s.Prepare(ctx); err != nil {
		return err
	}
	pair, first, second, err := s.findPair(ctx, min(a, b), max(a, b))
	if err != nil {
		return err
	}
	if same {
		err = s.merge(ctx, pair, first, second)
	} else {
		err = s.split(ctx, pair, first, second)
	}
	if err != nil {
		return err
	}
	return errors.Join(s.settle(ctx), s.Rebuild(ctx))
}

func (s *Syncer) findPair(ctx context.Context, a, b library.TrackID) (pair library.Pair, first, second library.Track, err error) {
	err = s.Store.InTx(ctx, func(tx *store.Tx) error {
		known, err := readCatalog(tx)
		if err != nil {
			return err
		}
		pairs, err := tx.Pairs()
		if err != nil {
			return err
		}
		first, second = known.tracks[a], known.tracks[b]
		i := slices.IndexFunc(pairs, func(p library.Pair) bool {
			x, y := known.sources[p.A].Track, known.sources[p.B].Track
			return min(x, y) == a && max(x, y) == b
		})
		if i < 0 {
			return ErrNoPair
		}
		pair = pairs[i]
		return nil
	})
	return pair, first, second, err
}

func (s *Syncer) split(ctx context.Context, pair library.Pair, first, second library.Track) error {
	var extra library.Track
	switch {
	case first.State == library.Duplicate && first.DuplicateOf == second.ID:
		extra = first
	case second.State == library.Duplicate && second.DuplicateOf == first.ID:
		extra = second
	case pair.Verdict != library.PairUncertain:
		return ErrNoPair
	}
	if extra.ID != 0 && !s.Files.InTrash(extra) {
		if err := s.downloadAgain(ctx, extra); err != nil {
			return err
		}
		extra = library.Track{}
	}
	pair.Verdict = library.PairDifferent
	return s.Store.InTx(ctx, func(tx *store.Tx) error {
		if extra.ID != 0 {
			if err := s.revive(tx, &extra); err != nil {
				return err
			}
		}
		return tx.SavePair(pair)
	})
}

// merge keeps the better copy, or else the older track. The kept track takes over
// what the user decided about the other one.
func (s *Syncer) merge(ctx context.Context, pair library.Pair, winner, loser library.Track) error {
	if winner.State != library.Active || loser.State != library.Active {
		return ErrNoPair
	}
	first, errA := s.sourceOf(ctx, winner.ID)
	second, errB := s.sourceOf(ctx, loser.ID)
	if err := errors.Join(errA, errB); err != nil {
		return err
	}
	if better(loser, second, winner, first) {
		winner, loser, first = loser, winner, second
	}
	if _, err := s.change(ctx, winner.ID, func(t *library.Track) { inherit(t, loser) }); err != nil {
		return err
	}
	pair.Verdict = library.PairSame
	return s.Store.InTx(ctx, func(tx *store.Tx) error {
		if err := adoptDuplicates(tx, loser.ID, winner.ID, first.VideoID); err != nil {
			return err
		}
		loser.State, loser.StateAt, loser.DuplicateOf = library.Duplicate, s.Now(), winner.ID
		return errors.Join(tx.SaveTrack(&loser), tx.SavePair(pair))
	})
}

// inherit gives a song what the user or a sweep decided about its other copy.
func inherit(t *library.Track, other library.Track) {
	if other.Names == library.NameByPerson && t.Names != library.NameByPerson {
		t.Artist, t.Title, t.Names = other.Artist, other.Title, other.Names
	}
	if t.GenreState != library.GenreByPerson && (other.GenreState == library.GenreByPerson || len(t.Genres) == 0) {
		t.Genres, t.GenreState, t.Confidence = other.Genres, other.GenreState, other.Confidence
		t.Mood, t.Energy, t.Vocals, t.GoodFor = other.Mood, other.Energy, other.Vocals, other.GoodFor
	}
	if other.AddedAt.Before(t.AddedAt) {
		t.AddedAt = other.AddedAt
	}
}

// adoptDuplicates moves the duplicates of one song to another, whose video is given.
func adoptDuplicates(tx *store.Tx, from, to library.TrackID, video string) error {
	duplicates, err := tx.Tracks(library.Duplicate)
	if err != nil {
		return err
	}
	for _, d := range duplicates {
		if d.DuplicateOf != from {
			continue
		}
		source, err := tx.SourceOf(d.ID)
		if err != nil {
			return err
		}
		d.DuplicateOf = to
		// Without a pair of its own, a wrong match could no longer be split.
		link := library.Pair{A: video, B: source.VideoID, Verdict: library.PairSame}
		if err := errors.Join(tx.SaveTrack(&d), tx.SavePair(link)); err != nil {
			return err
		}
	}
	return nil
}
