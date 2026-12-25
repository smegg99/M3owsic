// internal/cli/exit.go

package cli

import (
	"context"
	"errors"
	"fmt"

	"github.com/nicksnyder/go-i18n/v2/i18n"
	"github.com/spf13/cobra"

	"github.com/smegg99/m3owsic/internal/app"
	"github.com/smegg99/m3owsic/internal/ask"
	"github.com/smegg99/m3owsic/internal/config"
	"github.com/smegg99/m3owsic/internal/genre"
	"github.com/smegg99/m3owsic/internal/messages"
	"github.com/smegg99/m3owsic/internal/mix"
	"github.com/smegg99/m3owsic/internal/service"
	"github.com/smegg99/m3owsic/internal/syncer"
	"github.com/smegg99/m3owsic/internal/youtube"
)

const (
	exitOK    = 0
	exitError = 1
	exitUsage = 2
)

// workError marks a failure of the work itself. Any other error is a usage error.
type workError struct{ error }

func (e workError) Unwrap() error { return e.error }

// work wraps a RunE body so that its failures exit with 1.
func work(fn func(*cobra.Command, []string) error) func(*cobra.Command, []string) error {
	return func(cmd *cobra.Command, args []string) error {
		err := fn(cmd, args)
		var usage usageError
		if err == nil || errors.As(err, &usage) {
			return err
		}
		return workError{err}
	}
}

// usageError is a wrong request that only the command body could notice. Its message
// says what to do, so the usage text is left out.
type usageError struct{ error }

func (e usageError) Unwrap() error { return e.error }

// execute runs root and turns its error into a process exit code.
func (s *session) execute(ctx context.Context, root *cobra.Command) int {
	cmd, err := root.ExecuteContextC(ctx)
	if err == nil {
		return exitOK
	}
	var failed workError
	var wrong usageError
	switch {
	case errors.As(err, &wrong):
		s.report(err, "")
		return exitUsage
	case errors.As(err, &failed):
		s.report(s.explain(err), "")
		return exitError
	default:
		return s.usage(cmd, err)
	}
}

// explain translates the failures a person can act on.
func (s *session) explain(err error) error {
	for _, known := range []struct {
		err  error
		text func(*i18n.Localizer) string
	}{
		{context.Canceled, messages.CliCommandInterrupted},
		{config.ErrNoConfig, messages.CliCommandNoConfig},
		{config.ErrCookiesReadable, messages.CliCommandCookiesReadable},
		{config.ErrPlaylistURL, messages.CliPlaylistBadLink},
		{config.ErrPlaylistExists, messages.CliPlaylistExists},
		{service.ErrTemporary, messages.CliServiceTemporary},
		{app.ErrBusy, messages.CliSyncBusy},
		{syncer.ErrNoPair, messages.CliDupesNoPair},
		{syncer.ErrNotRestorable, messages.CliSongNotRestorable},
		{syncer.ErrNoFile, messages.CliSongNoFile},
		{syncer.ErrLibraryMissing, messages.CliSyncLibraryMissing},
		{config.ErrLayout, messages.CliPlaylistLayout},
		{youtube.ErrNoPremium, messages.CliLoginNoPremium},
		{ask.ErrNoAccess, messages.CliSweepNoAccess},
		{syncer.ErrMixExists, messages.CliPlayMixExists},
		{mix.ErrNoSongs, messages.CliPlayNoSongs},
		{mix.ErrNothingFits, messages.CliPlayNothingFits},
		{genre.ErrNoSongs, messages.CliSweepNoSongs},
		{genre.ErrNoGenres, messages.CliSweepNoGenres},
	} {
		if errors.Is(err, known.err) {
			return errors.New(known.text(s.words))
		}
	}
	return s.exportError(err)
}

// usage reports a wrong request, followed by how the command is used.
func (s *session) usage(cmd *cobra.Command, err error) int {
	s.report(err, cmd.UsageString())
	return exitUsage
}

func (s *session) report(err error, more string) {
	// Nothing can be done when standard error itself cannot be written.
	_, _ = fmt.Fprintf(s.errOut, "m3owsic: %v\n%s", err, more)
}
