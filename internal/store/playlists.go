// internal/store/playlists.go

package store

import (
	"errors"
	"time"

	"github.com/smegg99/m3owsic/internal/library"
)

// Playlists returns every known playlist by name.
func (t *Tx) Playlists() ([]library.Playlist, error) {
	return collect(t, func(scan func(...any) error) (p library.Playlist, err error) {
		err = scan(&p.ID, &p.Name, &p.State)
		return p, err
	}, `SELECT id, name, state FROM playlists ORDER BY name, id`)
}

// SavePlaylist adds a playlist or changes its name and state.
func (t *Tx) SavePlaylist(p library.Playlist) error {
	return t.exec(`INSERT INTO playlists (id, name, state) VALUES (?, ?, ?)
		ON CONFLICT (id) DO UPDATE SET name = excluded.name, state = excluded.state`, p.ID, p.Name, p.State)
}

// DeletePlaylist forgets a playlist and its entries, but no track.
func (t *Tx) DeletePlaylist(id string) error {
	return t.exec(`DELETE FROM playlists WHERE id = ?`, id)
}

// Entries returns a playlist in order. A video can be in it more than once.
func (t *Tx) Entries(playlistID string) ([]library.Entry, error) {
	return collect(t, func(scan func(...any) error) (e library.Entry, err error) {
		err = scan(&e.PlaylistID, &e.VideoID, &e.Position)
		return e, err
	}, `SELECT playlist_id, video_id, position FROM entries WHERE playlist_id = ? ORDER BY position`, playlistID)
}

// ReplaceEntries sets the whole order of a playlist.
func (t *Tx) ReplaceEntries(playlistID string, videoIDs []string) error {
	if err := t.exec(`DELETE FROM entries WHERE playlist_id = ?`, playlistID); err != nil {
		return err
	}
	for i, id := range videoIDs {
		if err := t.exec(`INSERT INTO entries (playlist_id, position, video_id) VALUES (?, ?, ?)`, playlistID, i, id); err != nil {
			return err
		}
	}
	return nil
}

// Problem is something that needs the user. Notified is set once they were told.
type Problem struct {
	Kind, Detail string
	Notified     bool
}

// Problems returns what is wrong since the last sync.
func (t *Tx) Problems() ([]Problem, error) {
	return collect(t, func(scan func(...any) error) (p Problem, err error) {
		err = scan(&p.Kind, &p.Detail, &p.Notified)
		return p, err
	}, `SELECT kind, detail, notified FROM problems ORDER BY kind`)
}

// ReplaceProblems sets the current problems and keeps the mark of those that remain.
func (t *Tx) ReplaceProblems(now []Problem) error {
	before, err := t.Problems()
	if err != nil {
		return err
	}
	if err := t.exec(`DELETE FROM problems`); err != nil {
		return err
	}
	told := map[string]bool{}
	for _, p := range before {
		told[p.Kind] = p.Notified
	}
	for _, p := range now {
		if err := t.exec(`INSERT INTO problems (kind, detail, notified) VALUES (?, ?, ?)
			ON CONFLICT (kind) DO UPDATE SET detail = excluded.detail`, p.Kind, p.Detail, told[p.Kind]); err != nil {
			return err
		}
	}
	return nil
}

// MarkNotified records that the user was told about a problem.
func (t *Tx) MarkNotified(kind string) error {
	return t.exec(`UPDATE problems SET notified = 1 WHERE kind = ?`, kind)
}

// LastSync returns when the last sync ended, or the zero time.
func (t *Tx) LastSync() (time.Time, error) {
	ms, err := single(t, func(scan func(...any) error) (ms int64, err error) {
		err = scan(&ms)
		return ms, err
	},
		`SELECT value FROM facts WHERE name = 'last_sync'`)
	if errors.Is(err, ErrNotFound) {
		return time.Time{}, nil
	}
	if err != nil {
		return time.Time{}, err
	}
	return fromMilli(ms), nil
}

// SetLastSync records when a sync ended.
func (t *Tx) SetLastSync(at time.Time) error {
	return t.exec(`INSERT INTO facts (name, value) VALUES ('last_sync', ?)
		ON CONFLICT (name) DO UPDATE SET value = excluded.value`, at.UnixMilli())
}
