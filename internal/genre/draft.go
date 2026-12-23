// internal/genre/draft.go

package genre

import (
	"context"
	"maps"
	"slices"

	"github.com/smegg99/m3owsic/internal/library"
	"github.com/smegg99/m3owsic/internal/store"
)

// Draft is a list of genres that a person changes before it is saved. Every change
// returns a new draft.
type Draft struct {
	Genres []library.Genre
	// Renamed leads from an old name to the new one, or to "" for a removed genre. Songs
	// whose genres a person chose follow it.
	Renamed map[string]string
}

// Rename gives a genre another name. The name of another genre merges the two.
func (d Draft) Rename(i int, name string) Draft {
	name = library.Printable(name)
	if name == "" || name == d.Genres[i].Name {
		return d
	}
	if other := find(d.Genres, name); other >= 0 && other != i {
		return d.Merge(i, other)
	}
	old := d.Genres[i].Name
	d.Genres = slices.Clone(d.Genres)
	// The old name stays as a style, so songs described with it keep their genre.
	d.Genres[i].Styles = unique(slices.Concat(d.Genres[i].Styles, []string{old}))
	d.Genres[i].Name = name
	return d.moved(old, name)
}

// Merge moves all styles of one genre into another and removes the first.
func (d Draft) Merge(from, into int) Draft {
	if from == into {
		return d
	}
	old, name := d.Genres[from], d.Genres[into].Name
	d.Genres = slices.Clone(d.Genres)
	d.Genres[into].Styles = unique(slices.Concat(d.Genres[into].Styles, old.Styles, []string{old.Name}))
	d.Genres = slices.Delete(d.Genres, from, from+1)
	return d.moved(old.Name, name)
}

// Remove takes a genre from the list. Its songs keep their other genres.
func (d Draft) Remove(i int) Draft {
	old := d.Genres[i].Name
	d.Genres = slices.Delete(slices.Clone(d.Genres), i, i+1)
	return d.moved(old, "")
}

// Add puts a new genre at the end of the list.
func (d Draft) Add(name string) Draft {
	if name = library.Printable(name); name != "" && !isUnsorted(name) && find(d.Genres, name) < 0 {
		d.Genres = append(slices.Clone(d.Genres), library.Genre{Name: name})
	}
	return d
}

func (d Draft) moved(old, name string) Draft {
	renamed := maps.Clone(d.Renamed)
	if renamed == nil {
		renamed = map[string]string{}
	}
	for from, to := range renamed {
		if to == old {
			renamed[from] = name
		}
	}
	renamed[old] = name
	delete(renamed, name) // a name that is used again
	d.Renamed = renamed
	return d
}

// follow returns the genres of a song under their new names.
func (d Draft) follow(genres []string) []string {
	var now []string
	for _, name := range genres {
		if to, ok := d.Renamed[name]; ok {
			name = to
		}
		if name != "" {
			now = append(now, name)
		}
	}
	return unique(now)
}

// Add saves a new genre at the end of the accepted ones. Before the first sweep it saves
// nothing, because one genre alone would take every new song.
func Add(ctx context.Context, db *store.Store, name string) error {
	return db.InTx(ctx, func(tx *store.Tx) error {
		genres, err := tx.Genres()
		if err != nil || len(genres) == 0 {
			return err
		}
		return tx.ReplaceGenres(Draft{Genres: genres}.Add(name).Genres)
	})
}
