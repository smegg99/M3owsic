// internal/cli/init.go

package cli

import (
	"cmp"
	"context"
	"errors"
	"os"

	"github.com/spf13/cobra"

	"github.com/smegg99/m3owsic/internal/config"
	"github.com/smegg99/m3owsic/internal/messages"
)

const defaultLibrary = "~/Music/M3owsic"

func newInitCmd(s *session) *cobra.Command {
	var library string
	var login config.Premium
	var yes bool
	cmd := &cobra.Command{
		Use:   "init",
		Short: messages.CliInitShort(s.words),
		Args:  cobra.NoArgs,
	}
	cmd.Flags().StringVar(&library, "library", "", messages.CliInitLibraryFlag(s.words)+" ("+defaultLibrary+")")
	cmd.Flags().StringVar(&login.Browser, "browser", "", messages.CliInitBrowserFlag(s.words))
	cmd.Flags().StringVar(&login.Cookies, "cookies", "", messages.CliInitCookiesFlag(s.words))
	cmd.Flags().BoolVar(&yes, "yes", false, messages.CliInitYesFlag(s.words))
	cmd.RunE = work(func(cmd *cobra.Command, _ []string) error {
		path, err := s.config()
		if err != nil {
			return err
		}
		if err := s.writeConfig(cmd.Context(), path, library, login, yes); err != nil {
			return err
		}
		return s.result(map[string]string{"config": path}, func() {
			s.ok(messages.CliInitDone(s.words, messages.CliInitDoneParams{Path: path}))
			s.console.Print(messages.CliInitNext(s.words) + "\n")
		})
	})
	return cmd
}

// writeConfig creates the config, and asks what the flags leave open.
func (s *session) writeConfig(ctx context.Context, path, library string, login config.Premium, yes bool) (err error) {
	if _, err := os.Lstat(path); err == nil {
		return errors.New(messages.CliInitExists(s.words, messages.CliInitExistsParams{Path: path}))
	}
	if !yes && library == "" {
		if library, login, err = s.askInit(ctx, login); err != nil {
			return err
		}
	}
	if err := config.WriteNew(path, cmp.Or(library, defaultLibrary), login); err != nil {
		return err
	}
	if _, err := config.Load(path); err != nil {
		// The answers do not work, so the next attempt must start without a file.
		return errors.Join(err, os.Remove(path))
	}
	return nil
}

func (s *session) askInit(ctx context.Context, login config.Premium) (library string, chosen config.Premium, err error) {
	if s.ask == nil {
		return "", login, s.needsFlag("--library", "--yes")
	}
	library, err = s.ask.Text(ctx, messages.CliInitAskLibrary(s.words), defaultLibrary)
	found := browsers()
	if err != nil || login.SignedIn() || len(found) == 0 {
		return library, login, err
	}
	premium, err := s.ask.Confirm(ctx, messages.CliInitAskPremium(s.words))
	if err != nil || !premium {
		return library, login, err
	}
	browser, err := s.chooseBrowser(ctx, found, nil)
	return library, config.Premium{Browser: browser.Source}, err
}
