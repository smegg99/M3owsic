// internal/genre/kinds.go

package genre

import (
	"context"
	"fmt"
	"slices"
	"time"

	"github.com/smegg99/m3owsic/internal/ask"
	"github.com/smegg99/m3owsic/internal/library"
)

var kindsSchema = ask.Object(map[string]any{"recordings": ask.List(ask.Object(map[string]any{
	"n":    ask.About("number of the recording", ask.Type("integer")),
	"kind": ask.About(kindsNote, map[string]any{"type": "string", "enum": library.Kinds}),
}))})

const kindsNote = "song: one piece of music, also a long, extended or slowed one. " +
	"mix: several songs in a row, such as a DJ set, a mixtape, a compilation or a playlist in one video, " +
	"or one song that repeats for a long time. " +
	"album: a whole album, EP or soundtrack. " +
	"sound: noise, rain, ambience or effects to leave on, with or without quiet music. " +
	"talk: mostly speech, such as a video, a podcast or a stream."

const kindsSystem = `The answers decide what plays when a person shuffles the songs of their music library: only a "song" does. ` + dataNote +
	`

The length in minutes is measured. Many genres have single songs of 7 to 15 minutes, and there "mix" in a title often means a ` +
	`version of one song. From 20 minutes on, a recording with a plain title is most likely an album or a mix.`

type sorted struct {
	Recordings []struct {
		N    int          `json:"n"`
		Kind library.Kind `json:"kind"`
	} `json:"recordings"`
}

// FindKinds asks what long recordings are. For one without a usable answer the length
// decides. After an error the result holds what was answered before. heard can be nil.
func FindKinds(ctx context.Context, a ask.Asker, songs []Song, heard func(done, total int)) (map[library.TrackID]library.Kind, error) {
	kinds := map[library.TrackID]library.Kind{}
	err := askAll(songs, heard, func(batch []Song) (answer sorted, err error) {
		prompt, err := list("What are these recordings?", batch)
		if err != nil {
			return answer, err
		}
		err = a.Ask(ctx, ask.Request{System: kindsSystem, Prompt: prompt, Schema: kindsSchema}, &answer)
		if err != nil && !unanswerable(err) {
			return answer, fmt.Errorf("find kinds: %w", err)
		}
		return answer, nil
	}, func(batch []Song, answer sorted) (map[int]bool, error) { return takeKinds(batch, answer, kinds), nil })
	return kinds, err
}

func takeKinds(songs []Song, answer sorted, kinds map[library.TrackID]library.Kind) map[int]bool {
	seen := map[int]bool{}
	for _, r := range answer.Recordings {
		if r.N >= 1 && r.N <= len(songs) && slices.Contains(library.Kinds, r.Kind) {
			seen[r.N-1], kinds[songs[r.N-1].ID] = true, r.Kind
		}
	}
	if one := songs[0]; len(songs) == 1 && !seen[0] {
		// Without a kind, every sync would ask and pay again.
		byLength := library.Track{Duration: time.Duration(one.Minutes) * time.Minute}
		kinds[one.ID] = library.Song
		if !byLength.IsSong() {
			kinds[one.ID] = library.Set
		}
	}
	return seen
}
