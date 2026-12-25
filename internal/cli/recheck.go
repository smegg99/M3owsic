// internal/cli/recheck.go

package cli

import (
	"context"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/spf13/cobra"

	"github.com/smegg99/m3owsic/internal/app"
	"github.com/smegg99/m3owsic/internal/ask"
	"github.com/smegg99/m3owsic/internal/genre"
	"github.com/smegg99/m3owsic/internal/library"
	"github.com/smegg99/m3owsic/internal/messages"
	"github.com/smegg99/m3owsic/internal/store"
)

type recheckJSON struct {
	Model     string `json:"model"`
	Checked   int    `json:"checked"`
	Asked     int    `json:"asked"` // songs that Claude was paid for
	Moved     int    `json:"moved"` // songs with another main genre
	Uncertain int    `json:"uncertain"`
}

func newRecheckCmd(s *session) *cobra.Command {
	var model string
	var all, yes bool
	cmd := &cobra.Command{
		Use:     "recheck",
		Short:   messages.CliSweepRecheckShort(s.words),
		Long:    messages.CliSweepRecheckLong(s.words),
		Example: "  m3owsic recheck --model claude-fable-5-2",
		Args:    cobra.NoArgs,
	}
	flags := cmd.Flags()
	flags.StringVar(&model, "model", "", messages.CliSweepModelFlag(s.words))
	flags.BoolVar(&all, "all", false, messages.CliSweepAllFlag(s.words))
	flags.BoolVar(&yes, "yes", false, messages.CliSweepRecheckYesFlag(s.words))
	cmd.RunE = s.withApp(reads, func(cmd *cobra.Command, a *app.App, _ []string) error {
		if model != "" {
			var known []string
			for _, m := range ask.Models {
				known = append(known, m.ID)
			}
			if !slices.Contains(known, model) {
				return s.badValue("--model", strings.Join(known, ", "))
			}
			a = a.WithModel(model)
		}
		return s.recheck(cmd.Context(), a, all, yes)
	})
	return cmd
}

func (s *session) recheck(ctx context.Context, a *app.App, all, yes bool) error {
	songs, err := recheckable(ctx, a, all)
	if err != nil {
		return err
	}
	steps := s.steps("")
	sweeper := a.Sweeper(steps.described, steps)
	weak, err := sweeper.Weak(ctx, songs)
	if err != nil {
		return err
	}
	if len(weak) > 0 {
		price, _ := ask.Price(a.Config.Claude.Model, len(weak))
		start, err := s.decide(ctx, yes, false, []string{"--yes"}, messages.CliSweepAskRecheck(s.words, messages.CliSweepAskRecheckParams{
			Model: a.Config.Claude.Model, Count: strconv.Itoa(len(weak)), Price: fmt.Sprintf("%.2f", max(price, 0.01)),
		}))
		if err != nil || !start {
			return err
		}
	}
	moved, err := recheckSongs(ctx, a, sweeper, songs)
	steps.end(err)
	if err != nil {
		return err
	}
	left, err := recheckable(ctx, a, false)
	if err != nil {
		return err
	}
	answer := recheckJSON{a.Config.Claude.Model, len(songs), len(weak), moved, len(left)}
	return s.result(answer, func() {
		s.ok(messages.CliSweepRechecked(s.words, messages.CliSweepRecheckedParams{
			Count: strconv.Itoa(answer.Checked), Moved: strconv.Itoa(answer.Moved), Left: strconv.Itoa(answer.Uncertain),
		}))
	})
}

// recheckable returns the uncertain songs, or all whose genre no person chose.
func recheckable(ctx context.Context, a *app.App, all bool) (ids []library.TrackID, err error) {
	err = a.Store.InTx(ctx, func(tx *store.Tx) error {
		tracks, err := tx.Tracks(library.Active)
		for _, t := range tracks {
			if t.GenreState == library.GenreReview || all && t.GenreState != library.GenreByPerson {
				ids = append(ids, t.ID)
			}
		}
		return err
	})
	return ids, err
}

// recheckSongs holds the lock only for the change, because Claude can take minutes.
func recheckSongs(ctx context.Context, a *app.App, sweeper *genre.Sweeper, songs []library.TrackID) (moved int, err error) {
	if err := sweeper.Recheck(ctx, songs); err != nil {
		return 0, err
	}
	release, err := lock(ctx, a)
	if err != nil {
		return 0, err
	}
	defer release()
	return sweeper.Resort(ctx, songs)
}
