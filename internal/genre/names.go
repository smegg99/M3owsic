// internal/genre/names.go

package genre

import (
	"context"
	"fmt"

	"github.com/smegg99/m3owsic/internal/ask"
	"github.com/smegg99/m3owsic/internal/library"
)

// Names is what a song is really called.
type Names struct{ Artist, Title string }

var namesSchema = ask.Object(map[string]any{"songs": ask.List(ask.Object(map[string]any{
	"n":      ask.About("number of the song", ask.Type("integer")),
	"artist": ask.Type("string"),
	"title":  ask.Type("string"),
}))})

const namesSystem = `The answers become the file names and tags of one person's music library. ` + dataNote +
	`

The artist is who made the song, often not the channel that uploaded it. The title leaves out the artist and remarks ` +
	`about the video, such as "Official Video" or "Free Download". It keeps what tells versions of a song apart: remix, ` +
	`VIP, edit, live, cover, sped up and featured artists. Spelling and script stay as they are. When the texts do not ` +
	`settle a name, return the given one.`

type cleaned struct {
	Songs []struct {
		N      int    `json:"n"`
		Artist string `json:"artist"`
		Title  string `json:"title"`
	} `json:"songs"`
}

// FixNames asks for the real names. A song without a usable answer keeps its names.
// After an error the result holds the songs that were asked about before. heard can be nil.
func FixNames(ctx context.Context, a ask.Asker, songs []Song, heard func(done, total int)) (map[library.TrackID]Names, error) {
	fixed := map[library.TrackID]Names{}
	err := askAll(songs, heard, func(batch []Song) (answer cleaned, err error) {
		prompt, err := list("Clean up the names of these songs.", batch)
		if err != nil {
			return answer, err
		}
		err = a.Ask(ctx, ask.Request{System: namesSystem, Prompt: prompt, Schema: namesSchema}, &answer)
		if err != nil && !unanswerable(err) {
			return answer, fmt.Errorf("fix names: %w", err)
		}
		return answer, nil
	}, func(batch []Song, answer cleaned) (map[int]bool, error) { return takeNames(batch, answer, fixed), nil })
	return fixed, err
}

// takeNames returns the positions that got names. A single song without an answer keeps its names.
func takeNames(songs []Song, answer cleaned, fixed map[library.TrackID]Names) map[int]bool {
	if len(songs) == 1 {
		fixed[songs[0].ID] = Names{songs[0].Artist, songs[0].Title}
	}
	seen := map[int]bool{}
	for _, s := range answer.Songs {
		if s.N < 1 || s.N > len(songs) {
			continue
		}
		song := songs[s.N-1]
		names := Names{library.Printable(short(s.Artist)), library.Printable(short(s.Title))}
		if names.Artist == "" || names.Title == "" {
			names = Names{song.Artist, song.Title}
		}
		seen[s.N-1], fixed[song.ID] = true, names
	}
	return seen
}
