// internal/cli/sweep.go

package cli

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/smegg99/s99term"
	"github.com/spf13/cobra"

	"github.com/smegg99/m3owsic/internal/app"
	"github.com/smegg99/m3owsic/internal/ask"
	"github.com/smegg99/m3owsic/internal/genre"
	"github.com/smegg99/m3owsic/internal/library"
	"github.com/smegg99/m3owsic/internal/messages"
	"github.com/smegg99/m3owsic/internal/store"
)

type genreJSON struct {
	Name   string   `json:"name"`
	Family string   `json:"family"`
	Songs  int      `json:"songs"` // with this genre as the main or another one
	Styles []string `json:"styles"`
}

type sweepJSON struct {
	Accepted bool           `json:"accepted"`
	Genres   []genreJSON    `json:"genres"`
	Unsorted []songJSON     `json:"unsorted"`
	Review   []songJSON     `json:"review"`
	Broken   []genre.Broken `json:"broken"`
}

func newSweepCmd(s *session) *cobra.Command {
	var o genre.GroupOptions
	var redescribe, yes bool
	cmd := &cobra.Command{
		Use:   "sweep",
		Short: messages.CliSweepShort(s.words),
		Long:  messages.CliSweepLong(s.words),
		Args:  cobra.NoArgs,
	}
	flags := cmd.Flags()
	flags.IntVar(&o.Count, "genres", 0, messages.CliSweepGenresFlag(s.words))
	flags.StringVar(&o.Detail, "detail", "", messages.CliSweepDetailFlag(s.words))
	flags.IntVar(&o.Levels, "levels", 0, messages.CliSweepLevelsFlag(s.words))
	flags.BoolVar(&redescribe, "redescribe", false, messages.CliSweepRedescribeFlag(s.words))
	flags.BoolVar(&yes, "yes", false, messages.CliSweepYesFlag(s.words))
	cmd.RunE = s.withApp(reads, func(cmd *cobra.Command, a *app.App, _ []string) error {
		if err := s.sweepOptions(cmd, a, &o); err != nil {
			return err
		}
		return s.sweep(cmd.Context(), a, o, redescribe, yes)
	})
	return cmd
}

func (s *session) sweep(ctx context.Context, a *app.App, o genre.GroupOptions, redescribe, accept bool) error {
	steps := s.steps("")
	sweeper := a.Sweeper(steps.described, steps)
	if err := s.showPrice(ctx, a, sweeper, o, redescribe); err != nil {
		return err
	}
	p, err := sweeper.Propose(ctx, o, redescribe)
	steps.end(err)
	if err != nil {
		return err
	}
	if accept {
		// Others can use the library until here, because Claude can take minutes.
		release, err := lock(ctx, a)
		if err != nil {
			return err
		}
		defer release()
		steps.begin(messages.CliSweepWriting(s.words))
		err = sweeper.Accept(ctx, p)
		steps.end(err)
		if err != nil {
			return err
		}
	}
	answer, err := s.sweepAnswer(ctx, a, p)
	if err != nil {
		return err
	}
	answer.Accepted = accept
	return s.result(answer, func() {
		s.showProposal(answer)
		if !accept {
			s.console.Print(messages.CliSweepNext(s.words) + "\n")
			return
		}
		s.ok(messages.CliSweepAccepted(s.words))
		if len(p.Review) > 0 {
			s.console.Line(s99term.StatusNone, messages.CliSweepNeedsReview(s.words, messages.CliSweepNeedsReviewParams{Count: strconv.Itoa(len(p.Review))}))
		}
	})
}

// showPrice says what the questions of a sweep cost, before they are asked.
func (s *session) showPrice(ctx context.Context, a *app.App, sweeper *genre.Sweeper, o genre.GroupOptions, redescribe bool) error {
	cost, err := sweeper.Cost(ctx, o, redescribe)
	model := a.Config.Claude.Model
	price, known := ask.SweepPrice(model, cost.Songs, cost.All)
	if err != nil || s.json || cost.All == 0 || !cost.List || !known {
		return err
	}
	dollars := fmt.Sprintf("%.2f", max(price, 0.01))
	line := messages.CliSweepListPrice(s.words, messages.CliSweepListPriceParams{Model: model, Price: dollars})
	if cost.Songs > 0 {
		line = messages.CliSweepPrice(s.words, messages.CliSweepPriceParams{Count: strconv.Itoa(cost.Songs), Model: model, Price: dollars})
	}
	s.console.Line(s99term.StatusNone, line)
	return nil
}

// sweepOptions fills what the flags leave open from the config.
func (s *session) sweepOptions(cmd *cobra.Command, a *app.App, o *genre.GroupOptions) error {
	changed := cmd.Flags().Changed
	if changed("genres") && (o.Count < 2 || o.Count > 60) {
		return s.badValue("--genres", "2-60")
	}
	if changed("detail") && !slices.Contains([]string{"broad", "balanced", "specific"}, o.Detail) {
		return s.badValue("--detail", "broad, balanced, specific")
	}
	if changed("levels") && o.Levels != 1 && o.Levels != 2 {
		return s.badValue("--levels", "1, 2")
	}
	set := a.Config.Genres
	o.Count, o.Detail, o.Levels = cmp.Or(o.Count, set.Count), cmp.Or(o.Detail, set.Detail), cmp.Or(o.Levels, set.Levels)
	return nil
}

func (s *session) sweepAnswer(ctx context.Context, a *app.App, p genre.Proposal) (sweepJSON, error) {
	songs := map[library.TrackID]songJSON{}
	err := a.Store.InTx(ctx, func(tx *store.Tx) error {
		tracks, err := tx.Tracks(library.Active)
		for _, t := range tracks {
			songs[t.ID] = toSong(t)
		}
		return err
	})
	if err != nil {
		return sweepJSON{}, err
	}
	pick := func(ids []library.TrackID) []songJSON {
		out := make([]songJSON, 0, len(ids))
		for _, id := range ids {
			song := songs[id]
			song.Genres = append([]string{}, p.Songs[id]...) // as proposed, not as they are now
			out = append(out, song)
		}
		return out
	}
	counts := map[string]int{}
	for _, genres := range p.Songs {
		for _, name := range genres {
			counts[name]++
		}
	}
	answer := sweepJSON{
		Genres: []genreJSON{}, Unsorted: pick(p.Unsorted), Review: pick(p.Review), Broken: append([]genre.Broken{}, p.Broken...),
	}
	for _, g := range p.Genres {
		answer.Genres = append(answer.Genres, genreJSON{g.Name, g.Family, counts[g.Name], append([]string{}, g.Styles...)})
	}
	return answer, nil
}

func (s *session) showProposal(answer sweepJSON) {
	var rows [][]string
	for _, g := range answer.Genres {
		name := g.Name
		if g.Family != "" {
			name = g.Family + " > " + name
		}
		styles := g.Styles[:min(len(g.Styles), 4)]
		rows = append(rows, []string{name, strconv.Itoa(g.Songs), strings.Join(styles, ", ")})
	}
	s.table(messages.CliSweepGenres(s.words), rows)
	s.songTable(messages.CliSweepUnsorted(s.words), answer.Unsorted)
	for _, b := range answer.Broken {
		text := messages.CliSweepBreaksMix(s.words, messages.CliSweepBreaksMixParams{Name: b.Name, Genre: b.Genre})
		if b.Kind == "export" {
			text = messages.CliSweepBreaksExport(s.words, messages.CliSweepBreaksExportParams{Name: b.Name, Genre: b.Genre})
		}
		s.console.Line(s99term.StatusWarning, text)
	}
}

type reviewJSON struct {
	songJSON
	Closest []string `json:"closest"` // accepted genres that are near, the nearest first
}

func newReviewCmd(s *session) *cobra.Command {
	return &cobra.Command{
		Use:   "review",
		Short: messages.CliSweepReviewShort(s.words),
		Long:  messages.CliSweepReviewLong(s.words),
		Args:  cobra.NoArgs,
		RunE: s.withApp(reads, func(cmd *cobra.Command, a *app.App, _ []string) error {
			waiting := []reviewJSON{}
			err := a.Store.InTx(cmd.Context(), func(tx *store.Tx) error {
				tracks, errA := tx.Tracks(library.Active)
				genres, errB := tx.Genres()
				descriptions, errC := tx.Descriptions()
				for _, t := range library.NeedReview(tracks) {
					waiting = append(waiting, reviewJSON{toSong(t), append([]string{}, genre.Closest(descriptions[t.ID].Styles, genres)...)})
				}
				return errors.Join(errA, errB, errC)
			})
			if err != nil {
				return err
			}
			return s.result(waiting, func() {
				if len(waiting) == 0 {
					s.ok(messages.CliSweepNothingToReview(s.words))
					return
				}
				var rows [][]string
				for _, song := range waiting {
					closest := song.Closest[:min(len(song.Closest), 3)]
					rows = append(rows, []string{song.ID.String(), song.Artist + " - " + song.Title, strings.Join(closest, ", ")})
				}
				s.table(messages.CliSweepReviewTitle(s.words), rows)
				s.console.Print(messages.CliSweepReviewNext(s.words) + "\n")
			})
		}),
	}
}
