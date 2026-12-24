// internal/mix/find.go

package mix

import (
	"errors"
	"strings"

	"github.com/smegg99/m3owsic/internal/library"
)

// ErrUnknown means that no playlist, genre or mix has this name.
var ErrUnknown = errors.New("no playlist, genre or mix has this name")

// AmbiguousError lists the full names that one short name can mean.
type AmbiguousError struct{ Names []string }

func (e AmbiguousError) Error() string { return "the name can mean " + strings.Join(e.Names, ", ") }

var prefixes = map[string]string{library.Playlists: "playlist:", library.Genres: "genre:", library.Mixes: "mix:"}

// Find returns the playlist, genre or mix with this name. A prefix such as "genre:"
// chooses between equal names, and an exact name wins over one with other capital letters.
func Find(name string, all []library.PlaylistFile) (library.PlaylistFile, error) {
	found := named(name, "", all)
	for kind, prefix := range prefixes {
		if rest, ok := strings.CutPrefix(name, prefix); ok && len(found) == 0 {
			found = named(strings.TrimSpace(rest), kind, all)
		}
	}
	switch len(found) {
	case 0:
		return library.PlaylistFile{}, ErrUnknown
	case 1:
		return found[0], nil
	}
	var names []string
	for _, file := range found {
		names = append(names, prefixes[file.Kind]+file.Name)
	}
	return library.PlaylistFile{}, AmbiguousError{names}
}

// named returns the lists with exactly this name, or else those that differ in case.
// An empty kind means all kinds.
func named(name, kind string, all []library.PlaylistFile) (found []library.PlaylistFile) {
	for _, same := range []func(a, b string) bool{func(a, b string) bool { return a == b }, strings.EqualFold} {
		for _, file := range all {
			if (kind == "" || file.Kind == kind) && same(file.Name, name) {
				found = append(found, file)
			}
		}
		if len(found) > 0 {
			break
		}
	}
	return found
}
