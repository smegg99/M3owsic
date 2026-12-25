// internal/cli/volume.go

package cli

import (
	"context"
	"errors"
	"slices"
	"strconv"
	"strings"

	"github.com/spf13/cobra"

	"github.com/smegg99/m3owsic/internal/app"
	"github.com/smegg99/m3owsic/internal/config"
	"github.com/smegg99/m3owsic/internal/messages"
	"github.com/smegg99/m3owsic/internal/syncer"
)

type volumeJSON struct {
	Level   string        `json:"level"`
	Changed int           `json:"changed"`
	Later   bool          `json:"later"` // the next sync changes the songs, because one is running
	Failed  []failureJSON `json:"failed"`
}

func newVolumeCmd(s *session) *cobra.Command {
	cmd := &cobra.Command{
		Use:       "volume [" + strings.Join(config.VolumeLevels, "|") + "]",
		Short:     messages.CliVolumeShort(s.words),
		Long:      messages.CliVolumeLong(s.words),
		Args:      cobra.MaximumNArgs(1),
		ValidArgs: config.VolumeLevels,
	}
	cmd.RunE = s.withApp(reads, func(cmd *cobra.Command, a *app.App, args []string) error {
		if len(args) == 0 {
			level := a.Config.Volume.Level
			return s.result(volumeJSON{Level: level, Failed: []failureJSON{}}, func() {
				s.console.Print(messages.CliVolumeNow(s.words, messages.CliVolumeNowParams{Level: level}) + "\n")
			})
		}
		if !slices.Contains(config.VolumeLevels, args[0]) {
			return s.badValue("[level]", strings.Join(config.VolumeLevels, ", "))
		}
		return s.setVolume(cmd.Context(), a, args[0])
	})
	return cmd
}

func (s *session) setVolume(ctx context.Context, a *app.App, level string) error {
	path, err := s.config()
	if err != nil {
		return err
	}
	if err := config.SetVolume(path, level); err != nil {
		return err
	}
	cfg := a.Config
	cfg.Volume.Level = level
	steps := s.steps("")
	answer := volumeJSON{Level: level, Failed: []failureJSON{}}
	var failed []syncer.Failure
	err = a.WithConfig(cfg).Long(ctx, steps, func(l *syncer.Syncer) (err error) {
		answer.Changed, failed, err = l.Level(ctx)
		return err
	})
	answer.Later = errors.Is(err, app.ErrBusy)
	if answer.Later {
		err = nil
	}
	steps.end(err)
	if err != nil {
		return err
	}
	for _, f := range failed {
		answer.Failed = append(answer.Failed, failureJSON{f.VideoID, f.Title, f.Err.Error()})
	}
	err = s.result(answer, func() {
		if answer.Later {
			s.ok(messages.CliVolumeLater(s.words, messages.CliVolumeLaterParams{Level: level}))
			return
		}
		s.ok(messages.CliVolumeDone(s.words, messages.CliVolumeDoneParams{Level: level, Count: strconv.Itoa(answer.Changed)}))
	})
	if err == nil && len(failed) > 0 {
		err = s.notLeveled(failed)
	}
	return err
}

func (s *session) notLeveled(failed []syncer.Failure) error {
	return errors.New(messages.CliVolumeFailed(s.words, messages.CliVolumeFailedParams{Count: strconv.Itoa(len(failed)), Song: failed[0].Title}))
}
