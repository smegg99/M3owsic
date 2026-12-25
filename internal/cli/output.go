// internal/cli/output.go

package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/smegg99/s99term"
	"github.com/spf13/cobra"

	"github.com/smegg99/m3owsic/internal/app"
	"github.com/smegg99/m3owsic/internal/library"
	"github.com/smegg99/m3owsic/internal/messages"
	"github.com/smegg99/m3owsic/internal/store"
	"github.com/smegg99/m3owsic/internal/syncer"
)

// result prints a machine answer with --json, and otherwise what text prints.
func (s *session) result(answer any, text func()) error {
	if !s.json {
		text()
		return nil
	}
	enc := json.NewEncoder(s.out)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	return enc.Encode(answer)
}

func (s *session) ok(text string) { s.console.Line(s99term.StatusOK, text) }

// table prints rows under a heading. The first column holds names, the rest values.
func (s *session) table(title string, rows [][]string) {
	if len(rows) == 0 {
		return
	}
	s.console.Print(s.console.Renderer().Title(title) + "\n" + s.console.Styles().Table().Rows(rows...).Render() + "\n")
}

type songJSON struct {
	ID      library.TrackID `json:"id"`
	Artist  string          `json:"artist"`
	Title   string          `json:"title"`
	Album   string          `json:"album"`
	Genres  []string        `json:"genres"`
	Mood    string          `json:"mood"`
	Energy  int             `json:"energy"`
	Vocals  string          `json:"vocals"`
	GoodFor []string        `json:"good_for"`
	Tempo   int             `json:"tempo"` // 0 when unknown
	Kind    library.Kind    `json:"kind"`  // empty for a short song that nobody looked at
	Gain    float64         `json:"gain"`  // dB, how much players change the volume
	Codec   string          `json:"codec"`
	Bitrate int             `json:"bitrate"`
	State   library.State   `json:"state"`
	Path    string          `json:"path"`
}

func toSong(t library.Track) songJSON {
	return songJSON{
		ID: t.ID, Artist: t.Artist, Title: t.Title, Album: t.Album, Genres: append([]string{}, t.Genres...), Mood: t.Mood,
		Energy: t.Energy, Vocals: t.Vocals, GoodFor: append([]string{}, t.GoodFor...), Tempo: max(0, t.Tempo), Kind: t.Kind, Gain: t.Gain, Codec: t.Codec, Bitrate: t.Bitrate, State: t.State, Path: t.Path,
	}
}

func toSongs(tracks []library.Track) []songJSON {
	songs := make([]songJSON, 0, len(tracks))
	for _, t := range tracks {
		songs = append(songs, toSong(t))
	}
	return songs
}

func songName(t library.Track) string { return t.Artist + " - " + t.Title }

type problemJSON struct {
	Kind    string `json:"kind"`
	Detail  string `json:"detail"`
	Message string `json:"message"`
}

func (s *session) problems(list []store.Problem) []problemJSON {
	out := make([]problemJSON, 0, len(list))
	for _, p := range list {
		out = append(out, problemJSON{p.Kind, p.Detail, s.problemText(p)})
	}
	return out
}

func (s *session) problemText(p store.Problem) string {
	switch p.Kind {
	case syncer.ProblemRefused:
		return messages.CliProblemRefused(s.words)
	case syncer.ProblemPremium:
		return messages.CliProblemPremium(s.words)
	case syncer.ProblemDownloads:
		return messages.CliProblemDownloads(s.words, messages.CliProblemDownloadsParams{Detail: p.Detail})
	case syncer.ProblemDisk:
		return messages.CliProblemDisk(s.words, messages.CliProblemDiskParams{Detail: p.Detail})
	case syncer.ProblemClaude:
		return messages.CliProblemClaude(s.words, messages.CliProblemClaudeParams{Detail: p.Detail})
	case syncer.ProblemRemovals:
		return messages.CliProblemRemovals(s.words, messages.CliProblemRemovalsParams{Detail: p.Detail})
	case syncer.ProblemMissing:
		return messages.CliProblemMissing(s.words, messages.CliProblemMissingParams{Detail: p.Detail})
	case syncer.ProblemDropped:
		return messages.CliProblemDropped(s.words, messages.CliProblemDroppedParams{Detail: p.Detail})
	case syncer.ProblemPartial:
		return messages.CliProblemPartial(s.words, messages.CliProblemPartialParams{Detail: p.Detail})
	case syncer.ProblemReview:
		return messages.CliProblemReview(s.words, messages.CliProblemReviewParams{Count: p.Detail})
	default:
		return p.Kind + ": " + p.Detail
	}
}

func (s *session) warnProblems(list []store.Problem) {
	for _, p := range list {
		s.console.Line(s99term.StatusWarning, s.problemText(p))
	}
}

// access says whether a command changes the library.
type access int

const (
	reads access = iota
	writes
)

// patience is how long a command waits for another m3owsic. A sync lets go of the library
// between two songs.
const patience = 3 * time.Second

// lock takes the lock of the library, or returns app.ErrBusy after a while.
func lock(ctx context.Context, a *app.App) (release func(), err error) {
	short, stop := context.WithTimeout(ctx, patience)
	defer stop()
	release, err = a.LockWait(short)
	if err != nil && ctx.Err() == nil && short.Err() != nil {
		return nil, app.ErrBusy
	}
	return release, err
}

// withApp opens the library for a command body, and takes the lock when it writes.
func (s *session) withApp(a access, fn func(cmd *cobra.Command, a *app.App, args []string) error) func(*cobra.Command, []string) error {
	return work(func(cmd *cobra.Command, args []string) error {
		path, err := s.config()
		if err != nil {
			return err
		}
		opened, err := app.Open(cmd.Context(), path)
		if err != nil {
			return err
		}
		defer func() { _ = opened.Close() }()
		if a == writes {
			release, err := lock(cmd.Context(), opened)
			if err != nil {
				return err
			}
			defer release()
		}
		return fn(cmd, opened, args)
	})
}

func (s *session) config() (string, error) {
	if s.configPath != "" {
		return s.configPath, nil
	}
	return app.ConfigPath()
}

// args accepts exactly the arguments that usage names.
func (s *session) args(usage ...string) cobra.PositionalArgs {
	return func(_ *cobra.Command, args []string) error {
		if len(args) != len(usage) {
			return errors.New(messages.CliCommandNeedsArgs(s.words, messages.CliCommandNeedsArgsParams{Usage: strings.Join(usage, " ")}))
		}
		return nil
	}
}

// oneSong finds the single track a query means, and otherwise lists the candidates.
func (s *session) oneSong(cmd *cobra.Command, a *app.App, query string, states ...library.State) (library.Track, error) {
	found, err := a.FindTrack(cmd.Context(), query, states...)
	switch {
	case err != nil:
		return library.Track{}, err
	case len(found) == 1:
		return found[0], nil
	case len(found) == 0:
		return library.Track{}, errors.New(messages.CliSongNone(s.words, messages.CliSongNoneParams{Query: query}))
	}
	text := messages.CliSongSeveral(s.words, messages.CliSongSeveralParams{Query: query})
	for _, t := range found {
		text += fmt.Sprintf("\n  %d  %s", t.ID, songName(t))
	}
	return library.Track{}, usageError{errors.New(text)}
}
