// internal/cli/login.go

package cli

import (
	"context"
	"errors"
	"os"
	"slices"
	"strconv"
	"strings"

	"github.com/spf13/cobra"

	"github.com/smegg99/m3owsic/internal/app"
	"github.com/smegg99/m3owsic/internal/config"
	"github.com/smegg99/m3owsic/internal/library"
	"github.com/smegg99/m3owsic/internal/messages"
	"github.com/smegg99/m3owsic/internal/store"
	"github.com/smegg99/m3owsic/internal/youtube"
)

type browserJSON struct {
	Name    string `json:"name"`
	Browser string `json:"browser"`
}

func newLoginCmd(s *session) *cobra.Command {
	var list bool
	cmd := &cobra.Command{
		Use:   "login [browser]",
		Short: messages.CliLoginShort(s.words),
		Long:  messages.CliLoginLong(s.words),
		Args:  cobra.MaximumNArgs(1),
	}
	cmd.Flags().BoolVar(&list, "list", false, messages.CliLoginListFlag(s.words))
	cmd.RunE = s.withApp(reads, func(cmd *cobra.Command, a *app.App, args []string) error {
		found := browsers()
		if list {
			return s.listBrowsers(found)
		}
		browser, err := s.chooseBrowser(cmd.Context(), found, args)
		if err != nil {
			return err
		}
		path, err := s.config()
		if err != nil {
			return err
		}
		if err := s.signIn(cmd.Context(), a, path, browser.Source); err != nil {
			return err
		}
		return s.result(browserJSON{browser.Name, browser.Source}, func() {
			s.ok(messages.CliLoginDone(s.words, messages.CliLoginDoneParams{Browser: browser.Name}))
		})
	})
	return cmd
}

func browsers() []youtube.Browser {
	home, errA := os.UserHomeDir()
	dir, errB := os.UserConfigDir()
	if errA != nil || errB != nil {
		return nil // then there is nothing to look through
	}
	return youtube.Browsers(home, dir)
}

func (s *session) listBrowsers(found []youtube.Browser) error {
	answer, rows := make([]browserJSON, len(found)), make([][]string, len(found))
	for i, b := range found {
		answer[i], rows[i] = browserJSON{b.Name, b.Source}, []string{b.Name, b.Source}
	}
	return s.result(answer, func() { s.table(messages.CliLoginFound(s.words), rows) })
}

// chooseBrowser finds what a person typed, or asks. A name that was not found is passed on,
// because yt-dlp knows more places than M3owsic.
func (s *session) chooseBrowser(ctx context.Context, found []youtube.Browser, args []string) (youtube.Browser, error) {
	if len(args) == 1 {
		for _, b := range found {
			if strings.EqualFold(b.Name, args[0]) {
				return b, nil
			}
		}
		return youtube.Browser{Name: args[0], Source: args[0]}, nil
	}
	if s.ask == nil {
		return youtube.Browser{}, usageError{errors.New(messages.CliLoginNeedsBrowser(s.words))}
	}
	if len(found) == 0 {
		return youtube.Browser{}, errors.New(messages.CliLoginNoBrowser(s.words))
	}
	for i, b := range found {
		s.console.Print(strconv.Itoa(i+1) + "  " + b.Name + "\n")
	}
	answer, err := s.ask.Text(ctx, messages.CliLoginAsk(s.words), "1")
	if err != nil {
		return youtube.Browser{}, err
	}
	at, err := strconv.Atoi(answer)
	if err != nil || at < 1 || at > len(found) {
		return youtube.Browser{}, s.badValue("[browser]", "1-"+strconv.Itoa(len(found)))
	}
	return found[at-1], nil
}

// knownVideo is a video that has existed since 2009, for a library without songs.
const knownVideo = "dQw4w9WgXcQ"

// testVideo returns a video to ask YouTube about.
func testVideo(ctx context.Context, a *app.App) (id string, err error) {
	id = knownVideo
	err = a.Store.InTx(ctx, func(tx *store.Tx) error {
		sources, err := tx.Sources()
		if at := slices.IndexFunc(sources, func(source library.Source) bool { return !source.Gone }); at >= 0 {
			id = sources[at].VideoID
		}
		return err
	})
	return id, err
}

// signIn saves a browser in the config when its login has Premium.
func (s *session) signIn(ctx context.Context, a *app.App, path, browser string) error {
	id, err := testVideo(ctx, a)
	if err != nil {
		return err
	}
	cfg := a.Config
	cfg.Premium = config.Premium{Browser: browser}
	if _, err := a.WithConfig(cfg).YouTube.Video(ctx, id); err != nil {
		return err
	}
	return config.SetLogin(path, cfg.Premium)
}
