// internal/cli/dupes.go

package cli

import (
	"errors"
	"fmt"
	"strconv"

	"github.com/spf13/cobra"

	"github.com/smegg99/m3owsic/internal/app"
	"github.com/smegg99/m3owsic/internal/library"
	"github.com/smegg99/m3owsic/internal/messages"
	"github.com/smegg99/m3owsic/internal/store"
	"github.com/smegg99/m3owsic/internal/syncer"
)

type pairJSON struct {
	A     songJSON `json:"a"`
	B     songJSON `json:"b"`
	Score float64  `json:"score"`
}

type dupesJSON struct {
	Uncertain []pairJSON `json:"uncertain"`
	Skipped   []pairJSON `json:"skipped"`
}

func newDupesCmd(s *session) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "dupes",
		Short: messages.CliDupesShort(s.words),
		Args:  cobra.NoArgs,
		RunE: s.withApp(reads, func(cmd *cobra.Command, a *app.App, _ []string) error {
			var found dupesJSON
			err := a.Store.InTx(cmd.Context(), func(tx *store.Tx) (err error) {
				if found.Uncertain, err = pairsWith(tx, library.PairUncertain); err != nil {
					return err
				}
				found.Skipped, err = pairsWith(tx, library.PairSame)
				return err
			})
			if err != nil {
				return err
			}
			return s.result(found, func() {
				s.pairTable(messages.CliDupesUncertain(s.words), found.Uncertain)
				s.pairTable(messages.CliDupesSkipped(s.words), found.Skipped)
				if len(found.Uncertain)+len(found.Skipped) == 0 {
					s.ok(messages.CliDupesNone(s.words))
				}
			})
		}),
	}
	cmd.AddCommand(newResolveCmd(s))
	return cmd
}

// pairsWith returns the pairs a decision still applies to: two songs in the library
// that sound alike, or a song and its duplicate.
func pairsWith(tx *store.Tx, verdict library.Verdict) ([]pairJSON, error) {
	pairs, err := tx.Pairs()
	if err != nil {
		return nil, err
	}
	tracks, err := tx.Tracks()
	if err != nil {
		return nil, err
	}
	sources, err := tx.Sources()
	if err != nil {
		return nil, err
	}
	byID, byVideo := map[library.TrackID]library.Track{}, map[string]library.Track{}
	for _, t := range tracks {
		byID[t.ID] = t
	}
	for _, source := range sources {
		byVideo[source.VideoID] = byID[source.Track]
	}
	found := []pairJSON{}
	for _, p := range pairs {
		a, b := byVideo[p.A], byVideo[p.B]
		if a.ID > b.ID {
			a, b = b, a
		}
		open := a.State == library.Active && b.State == library.Active
		if verdict == library.PairSame {
			open = a.ID != 0 && (a.DuplicateOf == b.ID || b.DuplicateOf == a.ID)
		}
		if p.Verdict == verdict && open {
			found = append(found, pairJSON{toSong(a), toSong(b), p.Score})
		}
	}
	return found, nil
}

func (s *session) pairTable(title string, pairs []pairJSON) {
	var rows [][]string
	for _, p := range pairs {
		row := []string{p.A.ID.String(), p.A.Artist + " - " + p.A.Title, p.B.ID.String(), p.B.Artist + " - " + p.B.Title}
		if p.Score > 0 {
			row = append(row, fmt.Sprintf("%.0f%%", 100*p.Score))
		}
		rows = append(rows, row)
	}
	s.table(title, rows)
}

func newResolveCmd(s *session) *cobra.Command {
	var same, different bool
	cmd := &cobra.Command{
		Use:   "resolve <number> <number>",
		Short: messages.CliDupesResolveShort(s.words),
		Long:  messages.CliDupesResolveLong(s.words),
		Args:  s.args("<number>", "<number>"),
	}
	cmd.Flags().BoolVar(&same, "same", false, messages.CliDupesSameFlag(s.words))
	cmd.Flags().BoolVar(&different, "different", false, messages.CliDupesDifferentFlag(s.words))
	cmd.RunE = s.withApp(writes, func(cmd *cobra.Command, a *app.App, args []string) error {
		var songs [2]library.Track
		for i, arg := range args {
			id, err := strconv.ParseInt(arg, 10, 64)
			if err != nil {
				return usageError{err}
			}
			err = a.Store.InTx(cmd.Context(), func(tx *store.Tx) (err error) {
				songs[i], err = tx.Track(library.TrackID(id))
				return err
			})
			if errors.Is(err, store.ErrNotFound) {
				return syncer.ErrNoPair
			}
			if err != nil {
				return err
			}
		}
		merge, err := s.decide(cmd.Context(), same, different, []string{"--same", "--different"},
			messages.CliDupesAskSame(s.words, messages.CliDupesAskSameParams{A: songName(songs[0]), B: songName(songs[1])}))
		if err != nil {
			return err
		}
		if err := a.Syncer(nil).Resolve(cmd.Context(), songs[0].ID, songs[1].ID, merge); err != nil {
			return err
		}
		return s.result(map[string]bool{"same": merge}, func() {
			if merge {
				s.ok(messages.CliDupesMerged(s.words))
			} else {
				s.ok(messages.CliDupesSeparated(s.words))
			}
		})
	})
	return cmd
}
