// internal/ask/models.go

package ask

import "slices"

// Model is a Claude model that people can choose for genres.
type Model struct {
	ID string
	// SongPrice is about what one song costs in a sweep, in US dollars.
	SongPrice float64
}

// Models are the models from the cheapest to the best. The prices were measured in
// December 2026 for Haiku and Sonnet. Opus and Fable are estimates.
var Models = []Model{
	{"claude-haiku-5-5", 0.0001},
	{"claude-sonnet-5-5", 0.0009},
	{"claude-opus-5-5", 0.0019},
	{"claude-fable-5-2", 0.0038},
}

// Better reports whether a model knows more than another one. A model that is not in the
// list is only better than nothing.
func Better(model, than string) bool {
	place := func(id string) int {
		return slices.IndexFunc(Models, func(m Model) bool { return m.ID == id })
	}
	return than == "" || place(model) > place(than) && place(than) >= 0
}

// Price is about what questions about songs cost in US dollars. It is unknown for a model that is not in the list.
func Price(model string, songs int) (dollars float64, known bool) {
	for _, m := range Models {
		if m.ID == model {
			return m.SongPrice * float64(songs), true
		}
	}
	return 0, false
}

const (
	// listSongs is how many songs cost as much as one list of genres, at most.
	listSongs = 60
	// fullList is how many songs a library needs for the longest list.
	fullList = 1000
)

// SweepPrice is about what questions about songs and a new list of genres for all of them cost.
func SweepPrice(model string, songs, all int) (dollars float64, known bool) {
	dollars, known = Price(model, songs)
	list, _ := Price(model, listSongs)
	return dollars + list*float64(min(all, fullList))/fullList, known
}
