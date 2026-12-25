// internal/cli/play.go

package cli

import (
	"context"
	"errors"
	"math/rand/v2"
	"strconv"
	"strings"

	"github.com/spf13/cobra"

	"github.com/smegg99/m3owsic/internal/app"
	"github.com/smegg99/m3owsic/internal/library"
	"github.com/smegg99/m3owsic/internal/messages"
	"github.com/smegg99/m3owsic/internal/mix"
	"github.com/smegg99/m3owsic/internal/store"
)

type playJSON struct {
	Name  string     `json:"name"`
	Songs []songJSON `json:"songs"`
}

func newPlayCmd(s *session) *cobra.Command {
	var ordered bool
	cmd := &cobra.Command{
		Use:   "play <name>",
		Short: messages.CliPlayShort(s.words),
		Long:  messages.CliPlayLong(s.words),
		Args:  s.args("<name>"),
	}
	cmd.Flags().BoolVar(&ordered, "ordered", false, messages.CliPlayOrderedFlag(s.words))
	cmd.RunE = s.withApp(reads, func(cmd *cobra.Command, a *app.App, args []string) error {
		file, err := s.playlistFile(cmd.Context(), a, args[0])
		if err != nil {
			return err
		}
		if !ordered {
			file.Tracks = a.ToPlay(file.Tracks)
			rand.Shuffle(len(file.Tracks), func(i, j int) { file.Tracks[i], file.Tracks[j] = file.Tracks[j], file.Tracks[i] })
		}
		if s.json {
			return s.result(playJSON{file.Name, toSongs(file.Tracks)}, nil)
		}
		return s.play(cmd.Context(), a, file.Name, file.Tracks)
	})
	return cmd
}

// playlistFile finds a playlist, genre or mix, and names the choices when it cannot.
func (s *session) playlistFile(ctx context.Context, a *app.App, name string) (library.PlaylistFile, error) {
	all, err := a.Syncer(nil).Collect(ctx)
	if err != nil {
		return library.PlaylistFile{}, err
	}
	file, err := mix.Find(name, all)
	var several mix.AmbiguousError
	if errors.As(err, &several) {
		return file, usageError{errors.New(messages.CliPlaySeveral(s.words, messages.CliPlaySeveralParams{
			Name: name, Names: strings.Join(several.Names, ", "),
		}))}
	}
	if errors.Is(err, mix.ErrUnknown) {
		names := make([]string, 0, len(all))
		for _, file := range all {
			names = append(names, file.Name)
		}
		return file, errors.New(messages.CliPlayUnknown(s.words, messages.CliPlayUnknownParams{
			Name: name, Known: strings.Join(names, ", "),
		}))
	}
	return file, err
}

func (s *session) play(ctx context.Context, a *app.App, name string, tracks []library.Track) error {
	if len(tracks) == 0 {
		return mix.ErrNoSongs
	}
	s.ok(messages.CliPlayPlaying(s.words, messages.CliPlayPlayingParams{Name: name, Count: strconv.Itoa(len(tracks))}))
	player := mix.Player{Command: a.Config.Player.Command, RuntimeDir: a.RuntimeDir(), In: s.in, Out: s.errOut}
	return player.Play(ctx, tracks, a.Files.Root)
}

// defaultMixSize is about two hours of music.
const defaultMixSize = 30

type mixJSON struct {
	Saved string     `json:"saved"` // empty when the mix is not kept
	Songs []songJSON `json:"songs"`
}

func newMixCmd(s *session) *cobra.Command {
	var count int
	var save string
	var noPlay bool
	cmd := &cobra.Command{
		Use:   "mix <description>",
		Short: messages.CliPlayMixShort(s.words),
		Long:  messages.CliPlayMixLong(s.words),
		Args:  s.args("<description>"),
	}
	cmd.Flags().IntVar(&count, "count", defaultMixSize, messages.CliPlayCountFlag(s.words))
	cmd.Flags().StringVar(&save, "save", "", messages.CliPlaySaveFlag(s.words))
	cmd.Flags().BoolVar(&noPlay, "no-play", false, messages.CliPlayNoPlayFlag(s.words))
	cmd.RunE = s.withApp(reads, func(cmd *cobra.Command, a *app.App, args []string) error {
		if count < 1 || count > 500 {
			return s.badValue("--count", "1-500")
		}
		save = strings.TrimSpace(save)
		if cmd.Flags().Changed("save") && save == "" {
			return s.badValue("--save", "<name>")
		}
		return s.mix(cmd.Context(), a, args[0], count, save, !noPlay)
	})
	return cmd
}

// mix builds a mix, keeps it when save names it, and plays it.
func (s *session) mix(ctx context.Context, a *app.App, description string, count int, save string, play bool) error {
	name := description
	if save != "" {
		name = save
		// The name is checked before the paid question.
		if err := a.Syncer(nil).FreeMixName(ctx, save); err != nil {
			return err
		}
		// A mix that cannot be saved is not worth paying for.
		release, err := lock(ctx, a)
		if err != nil {
			return err
		}
		release()
	}
	tracks, err := s.buildMix(ctx, a, description, count)
	if err != nil {
		return err
	}
	if save != "" {
		if err := saveMix(ctx, a, save, tracks); err != nil {
			// The songs were paid for, so they are shown anyway.
			return errors.Join(err, s.result(mixJSON{"", toSongs(tracks)}, func() { s.songTable(name, toSongs(tracks)) }))
		}
	}
	if s.json {
		return s.result(mixJSON{save, toSongs(tracks)}, nil)
	}
	s.songTable(name, toSongs(tracks))
	if save != "" {
		s.ok(messages.CliPlaySaved(s.words, messages.CliPlaySavedParams{Name: save}))
	}
	if !play {
		return nil
	}
	return s.play(ctx, a, name, tracks)
}

func (s *session) buildMix(ctx context.Context, a *app.App, description string, count int) ([]library.Track, error) {
	var active []library.Track
	err := a.Store.InTx(ctx, func(tx *store.Tx) (err error) {
		active, err = tx.Tracks(library.Active)
		return err
	})
	if err != nil {
		return nil, err
	}
	steps := s.steps(messages.CliPlayPicking(s.words))
	tracks, err := mix.Build(ctx, a.Claude(), description, a.ToPlay(active), count)
	steps.end(err)
	return tracks, err
}

// saveMix holds the lock only for the change, because a player can run for hours.
func saveMix(ctx context.Context, a *app.App, name string, tracks []library.Track) error {
	release, err := lock(ctx, a)
	if err != nil {
		return err
	}
	defer release()
	return a.Syncer(nil).SaveMix(ctx, name, tracks)
}
