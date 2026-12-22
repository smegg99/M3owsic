// internal/store/tracks.go

package store

import (
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/smegg99/m3owsic/internal/library"
)

const trackColumns = `id, artist, title, album, released, duration_ms, path, codec, bitrate, fingerprint,
	size, mod_time, state, state_at, duplicate_of, added_at, names, genres, mood, energy,
	vocals, good_for, confidence, genre_state, tempo, kind, loudness, peak, gain`

func scanTrack(scan func(...any) error) (library.Track, error) {
	var (
		t                                     library.Track
		durationMS, modTime, stateAt, addedAt int64
		print                                 []byte
		genres, goodFor                       string
	)
	err := scan(&t.ID, &t.Artist, &t.Title, &t.Album, &t.Released, &durationMS, &t.Path, &t.Codec, &t.Bitrate, &print,
		&t.Size, &modTime, &t.State, &stateAt, &t.DuplicateOf, &addedAt, &t.Names, &genres, &t.Mood, &t.Energy,
		&t.Vocals, &goodFor, &t.Confidence, &t.GenreState, &t.Tempo, &t.Kind, &t.Loudness, &t.Peak, &t.Gain)
	if err != nil {
		return t, err
	}
	t.Duration = time.Duration(durationMS) * time.Millisecond
	t.ModTime, t.StateAt, t.AddedAt = fromMilli(modTime), fromMilli(stateAt), fromMilli(addedAt)
	t.Fingerprint = make([]uint32, len(print)/4)
	for i := range t.Fingerprint {
		t.Fingerprint[i] = binary.LittleEndian.Uint32(print[4*i:])
	}
	var errs [2]error
	t.Genres, errs[0] = decodeList(genres)
	t.GoodFor, errs[1] = decodeList(goodFor)
	return t, errors.Join(errs[:]...)
}

func fromMilli(ms int64) time.Time { return time.UnixMilli(ms).UTC() }

// Track returns one track, or ErrNotFound.
func (t *Tx) Track(id library.TrackID) (library.Track, error) {
	return single(t, scanTrack, `SELECT `+trackColumns+` FROM tracks WHERE id = ?`, id)
}

// Tracks returns the tracks in any of the given states, or all of them, oldest first.
func (t *Tx) Tracks(states ...library.State) ([]library.Track, error) {
	query, args := `SELECT `+trackColumns+` FROM tracks`, make([]any, 0, len(states))
	for _, state := range states {
		args = append(args, state)
	}
	if len(states) > 0 {
		query += ` WHERE state IN (?` + strings.Repeat(", ?", len(states)-1) + `)`
	}
	return collect(t, scanTrack, query+` ORDER BY id`, args...)
}

// SaveTrack inserts a track without an ID and sets it, or updates an existing one.
func (t *Tx) SaveTrack(track *library.Track) error {
	print := make([]byte, 0, 4*len(track.Fingerprint))
	for _, item := range track.Fingerprint {
		print = binary.LittleEndian.AppendUint32(print, item)
	}
	genres, errA := encodeList(track.Genres)
	goodFor, errB := encodeList(track.GoodFor)
	if err := errors.Join(errA, errB); err != nil {
		return err
	}
	var id any // NULL lets SQLite choose
	if track.ID != 0 {
		id = track.ID
	}
	row := t.tx.QueryRowContext(t.ctx, `INSERT INTO tracks (`+trackColumns+`)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT (id) DO UPDATE SET artist = excluded.artist, title = excluded.title, album = excluded.album,
			released = excluded.released, duration_ms = excluded.duration_ms, path = excluded.path,
			codec = excluded.codec, bitrate = excluded.bitrate, fingerprint = excluded.fingerprint,
			size = excluded.size, mod_time = excluded.mod_time, state = excluded.state,
			state_at = excluded.state_at, duplicate_of = excluded.duplicate_of, added_at = excluded.added_at, names = excluded.names,
			genres = excluded.genres, mood = excluded.mood, energy = excluded.energy,
			vocals = excluded.vocals, good_for = excluded.good_for, tempo = excluded.tempo, kind = excluded.kind,
			loudness = excluded.loudness, peak = excluded.peak, gain = excluded.gain,
			confidence = excluded.confidence, genre_state = excluded.genre_state
		RETURNING id`,
		id, track.Artist, track.Title, track.Album, track.Released, track.Duration.Milliseconds(), track.Path,
		track.Codec, track.Bitrate, print, track.Size, track.ModTime.UnixMilli(), track.State,
		track.StateAt.UnixMilli(), track.DuplicateOf, track.AddedAt.UnixMilli(), track.Names, genres, track.Mood, track.Energy,
		track.Vocals, goodFor, track.Confidence, track.GenreState, track.Tempo, track.Kind,
		track.Loudness, track.Peak, track.Gain)
	if err := row.Scan(&track.ID); err != nil {
		return fmt.Errorf("save track %s - %s: %w", track.Artist, track.Title, err)
	}
	return nil
}

func encodeList(list []string) (string, error) {
	if list == nil {
		list = []string{}
	}
	out, err := json.Marshal(list)
	return string(out), err
}

// decodeList returns nil for an empty list, like the zero value.
func decodeList(body string) (list []string, err error) {
	err = json.Unmarshal([]byte(body), &list)
	if len(list) == 0 {
		list = nil
	}
	return list, err
}

// DeleteTrack removes a track, its source and its places in mixes.
func (t *Tx) DeleteTrack(id library.TrackID) error {
	return t.exec(`DELETE FROM tracks WHERE id = ?`, id)
}

const sourceColumns = `video_id, track_id, album, gone, title, channel, tags`

func scanSource(scan func(...any) error) (s library.Source, err error) {
	var tags string
	if err := scan(&s.VideoID, &s.Track, &s.Album, &s.Gone, &s.Title, &s.Channel, &tags); err != nil {
		return s, err
	}
	s.Tags, err = decodeList(tags)
	return s, err
}

// Source returns the known video with this ID, or ErrNotFound.
func (t *Tx) Source(videoID string) (library.Source, error) {
	return single(t, scanSource, `SELECT `+sourceColumns+` FROM sources WHERE video_id = ?`, videoID)
}

// Sources returns every known video.
func (t *Tx) Sources() ([]library.Source, error) {
	return collect(t, scanSource, `SELECT `+sourceColumns+` FROM sources ORDER BY video_id`)
}

// SourceOf returns the video a track was downloaded from.
func (t *Tx) SourceOf(id library.TrackID) (library.Source, error) {
	return single(t, scanSource, `SELECT `+sourceColumns+` FROM sources WHERE track_id = ?`, id)
}

// SaveSource adds a video or changes what is known about it.
func (t *Tx) SaveSource(s library.Source) error {
	tags, err := encodeList(s.Tags)
	if err != nil {
		return err
	}
	return t.exec(`INSERT INTO sources (`+sourceColumns+`) VALUES (?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT (video_id) DO UPDATE SET track_id = excluded.track_id, album = excluded.album,
			gone = excluded.gone, title = excluded.title, channel = excluded.channel, tags = excluded.tags`,
		s.VideoID, s.Track, s.Album, s.Gone, s.Title, s.Channel, tags)
}

func scanPair(scan func(...any) error) (p library.Pair, err error) {
	err = scan(&p.A, &p.B, &p.Score, &p.Verdict)
	return p, err
}

// Pairs returns every pair of videos that sound alike, closest first.
func (t *Tx) Pairs() ([]library.Pair, error) {
	return collect(t, scanPair, `SELECT a, b, score, verdict FROM pairs ORDER BY score DESC, a, b`)
}

// SavePair records a verdict. The order of A and B does not matter.
func (t *Tx) SavePair(p library.Pair) error {
	return t.exec(`INSERT INTO pairs (a, b, score, verdict) VALUES (?, ?, ?, ?)
		ON CONFLICT (a, b) DO UPDATE SET score = excluded.score, verdict = excluded.verdict`,
		min(p.A, p.B), max(p.A, p.B), p.Score, p.Verdict)
}

// Leftover is a file in the library that must go unless a track owns its path.
type Leftover struct {
	Path string
	Size int64 // a file of another size is not ours
	// Track is what a file that replaces another one belongs to, or nil.
	Track *library.Track
}

// Leftovers returns what the last run did not clean up.
func (t *Tx) Leftovers() ([]Leftover, error) {
	return collect(t, func(scan func(...any) error) (l Leftover, err error) {
		var track string
		if err := scan(&l.Path, &l.Size, &track); err != nil {
			return l, err
		}
		return l, json.Unmarshal([]byte(track), &l.Track)
	}, `SELECT path, size, track FROM leftovers ORDER BY path`)
}

// SaveLeftover notes a path before its file is written or deleted.
func (t *Tx) SaveLeftover(l Leftover) error {
	track, err := json.Marshal(l.Track)
	if err != nil {
		return err
	}
	return t.exec(`INSERT INTO leftovers (path, size, track) VALUES (?, ?, ?)
		ON CONFLICT (path) DO UPDATE SET size = excluded.size, track = excluded.track`, l.Path, l.Size, string(track))
}

// DeleteLeftover forgets a path that is clean or owned by a track.
func (t *Tx) DeleteLeftover(path string) error {
	return t.exec(`DELETE FROM leftovers WHERE path = ?`, path)
}

// Attempt is how often a video could not be downloaded.
type Attempt struct {
	VideoID, Title string
	Times          int
	Last           time.Time
}

// Attempts returns the videos that failed, longest ago first.
func (t *Tx) Attempts() ([]Attempt, error) {
	return collect(t, func(scan func(...any) error) (a Attempt, err error) {
		var last int64
		err = scan(&a.VideoID, &a.Title, &a.Times, &last)
		a.Last = fromMilli(last)
		return a, err
	}, `SELECT video_id, title, times, last FROM attempts ORDER BY last, video_id`)
}

// AddAttempt counts one more failed download. An empty title keeps the known one.
func (t *Tx) AddAttempt(videoID, title string, at time.Time) error {
	return t.exec(`INSERT INTO attempts (video_id, title, times, last) VALUES (?, ?, 1, ?)
		ON CONFLICT (video_id) DO UPDATE SET times = times + 1, last = excluded.last,
			title = CASE excluded.title WHEN '' THEN title ELSE excluded.title END`, videoID, title, at.UnixMilli())
}

// DeleteAttempts forgets the failures of a video.
func (t *Tx) DeleteAttempts(videoID string) error {
	return t.exec(`DELETE FROM attempts WHERE video_id = ?`, videoID)
}
