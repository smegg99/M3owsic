// internal/store/genres.go

package store

import (
	"encoding/json"
	"errors"

	"github.com/smegg99/m3owsic/internal/library"
)

// Genres returns the accepted genres in their order.
func (t *Tx) Genres() ([]library.Genre, error) {
	return collect(t, func(scan func(...any) error) (g library.Genre, err error) {
		var styles string
		if err := scan(&g.Name, &g.Family, &styles); err != nil {
			return g, err
		}
		g.Styles, err = decodeList(styles)
		return g, err
	}, `SELECT name, family, styles FROM genres ORDER BY position`)
}

// ReplaceGenres sets the accepted genres.
func (t *Tx) ReplaceGenres(genres []library.Genre) error {
	if err := t.exec(`DELETE FROM genres`); err != nil {
		return err
	}
	for i, g := range genres {
		styles, err := encodeList(g.Styles)
		if err != nil {
			return err
		}
		if err := t.exec(`INSERT INTO genres (position, name, family, styles) VALUES (?, ?, ?, ?)`,
			i, g.Name, g.Family, styles); err != nil {
			return err
		}
	}
	return nil
}

// Descriptions returns what is known about every described track.
func (t *Tx) Descriptions() (map[library.TrackID]library.Description, error) {
	rows, err := collect(t, func(scan func(...any) error) (d library.Description, err error) {
		var styles, goodFor string
		if err := scan(&d.Track, &styles, &d.Mood, &d.Energy, &d.Vocals, &goodFor, &d.Confidence, &d.Model); err != nil {
			return d, err
		}
		var errs [2]error
		d.Styles, errs[0] = decodeList(styles)
		d.GoodFor, errs[1] = decodeList(goodFor)
		return d, errors.Join(errs[:]...)
	}, `SELECT track_id, styles, mood, energy, vocals, good_for, confidence, model FROM descriptions`)
	if err != nil {
		return nil, err
	}
	all := make(map[library.TrackID]library.Description, len(rows))
	for _, d := range rows {
		all[d.Track] = d
	}
	return all, nil
}

// SaveDescription replaces the description of one track.
func (t *Tx) SaveDescription(d library.Description) error {
	styles, errA := encodeList(d.Styles)
	goodFor, errB := encodeList(d.GoodFor)
	if err := errors.Join(errA, errB); err != nil {
		return err
	}
	return t.exec(`INSERT OR REPLACE INTO descriptions (track_id, styles, mood, energy, vocals, good_for, confidence, model)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?)`, d.Track, styles, d.Mood, d.Energy, d.Vocals, goodFor, d.Confidence, d.Model)
}

// Proposal returns the genres that were proposed for this question, or ErrNotFound.
func (t *Tx) Proposal(question string) ([]library.Genre, error) {
	return single(t, func(scan func(...any) error) (genres []library.Genre, err error) {
		var body string
		if err := scan(&body); err != nil {
			return nil, err
		}
		return genres, json.Unmarshal([]byte(body), &genres)
	}, `SELECT genres FROM proposal WHERE question = ?`, question)
}

// SaveProposal remembers the proposed genres in place of earlier ones.
func (t *Tx) SaveProposal(question string, genres []library.Genre) error {
	body, err := json.Marshal(genres)
	if err != nil {
		return err
	}
	return t.exec(`INSERT OR REPLACE INTO proposal (only, question, genres) VALUES (1, ?, ?)`, question, string(body))
}

// DeleteProposal forgets the proposed genres.
func (t *Tx) DeleteProposal() error { return t.exec(`DELETE FROM proposal`) }

// Mix is a saved AI mix.
type Mix struct {
	Name   string
	Tracks []library.TrackID
}

// Mixes returns the saved AI mixes by name.
func (t *Tx) Mixes() ([]Mix, error) {
	type row struct {
		name  string
		track library.TrackID
	}
	rows, err := collect(t, func(scan func(...any) error) (r row, err error) {
		err = scan(&r.name, &r.track)
		return r, err
	}, `SELECT name, track_id FROM mixes ORDER BY name, position`)
	if err != nil {
		return nil, err
	}
	var all []Mix
	for _, r := range rows {
		if len(all) == 0 || all[len(all)-1].Name != r.name {
			all = append(all, Mix{Name: r.name})
		}
		last := &all[len(all)-1]
		last.Tracks = append(last.Tracks, r.track)
	}
	return all, nil
}

// SaveMix stores an AI mix under a new name.
func (t *Tx) SaveMix(name string, tracks []library.TrackID) error {
	for i, id := range tracks {
		if err := t.exec(`INSERT INTO mixes (name, position, track_id) VALUES (?, ?, ?)`, name, i, id); err != nil {
			return err
		}
	}
	return nil
}

// RenameMix gives a saved AI mix another name.
func (t *Tx) RenameMix(old, name string) error {
	return t.exec(`UPDATE mixes SET name = ? WHERE name = ?`, name, old)
}

// DeleteMix removes a saved AI mix.
func (t *Tx) DeleteMix(name string) error {
	return t.exec(`DELETE FROM mixes WHERE name = ?`, name)
}
