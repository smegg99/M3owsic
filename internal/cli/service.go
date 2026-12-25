// internal/cli/service.go

package cli

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/smegg99/m3owsic/internal/alert"
	"github.com/smegg99/m3owsic/internal/app"
	"github.com/smegg99/m3owsic/internal/messages"
	"github.com/smegg99/m3owsic/internal/service"
	"github.com/smegg99/m3owsic/internal/store"
)

func newServiceCmd(s *session) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "service",
		Short: messages.CliServiceShort(s.words),
		Long:  messages.CliServiceLong(s.words),
		Args:  cobra.NoArgs,
		RunE:  func(cmd *cobra.Command, _ []string) error { return cmd.Help() },
	}
	cmd.AddCommand(&cobra.Command{
		Use:   "install",
		Short: messages.CliServiceInstallShort(s.words),
		Args:  cobra.NoArgs,
		RunE: s.withApp(reads, func(cmd *cobra.Command, a *app.App, _ []string) error {
			timer, err := s.timer(a.Config.SyncEvery)
			if err != nil {
				return err
			}
			if err := timer.Install(cmd.Context()); err != nil {
				return err
			}
			return s.result(map[string]string{"every": timer.Every}, func() {
				s.ok(messages.CliServiceInstalled(s.words, messages.CliServiceInstalledParams{Every: timer.Every}))
			})
		}),
	}, &cobra.Command{
		Use:   "uninstall",
		Short: messages.CliServiceUninstallShort(s.words),
		Args:  cobra.NoArgs,
		RunE: work(func(cmd *cobra.Command, _ []string) error {
			timer, err := s.timer("")
			if err != nil {
				return err
			}
			if err := timer.Uninstall(cmd.Context()); err != nil {
				return err
			}
			return s.result(map[string]bool{"installed": false}, func() { s.ok(messages.CliServiceUninstalled(s.words)) })
		}),
	})
	return cmd
}

// timer describes the background sync for this program and config.
func (s *session) timer(every string) (service.Service, error) {
	program, err := os.Executable()
	if err != nil {
		return service.Service{}, fmt.Errorf("find this program: %w", err)
	}
	dir, err := os.UserConfigDir()
	if err != nil {
		return service.Service{}, fmt.Errorf("find config folder: %w", err)
	}
	path, err := s.config()
	if err != nil {
		return service.Service{}, err
	}
	if path, err = filepath.Abs(path); err != nil {
		return service.Service{}, err
	}
	timer := service.Service{
		Dir: filepath.Join(dir, "systemd", "user"), Every: every, Systemctl: systemctl,
		Command: []string{program, "--config", path, "sync", "--background"},
	}
	// systemd does not see what only the shell sets. Another data folder would mean
	// another database, and yt-dlp is often in a folder of the user.
	for _, name := range []string{"PATH", "XDG_DATA_HOME", "M3OWSIC_LANG"} {
		if value := os.Getenv(name); value != "" {
			timer.Environment = append(timer.Environment, name+"="+value)
		}
	}
	return timer, nil
}

func systemctl(ctx context.Context, args ...string) error {
	return runProgram(ctx, "systemctl", append([]string{"--user"}, args...)...)
}

// runProgram returns the last line a program printed when it fails.
func runProgram(ctx context.Context, name string, args ...string) error {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, name, args...).CombinedOutput()
	if err == nil {
		return nil
	}
	lines := strings.Split(strings.TrimSpace(string(out)), "\n")
	if last := lines[len(lines)-1]; last != "" {
		return errors.New(name + ": " + last)
	}
	return fmt.Errorf("%s: %w", name, err)
}

// alerts shows desktop notifications in the language of this session.
func (s *session) alerts(a *app.App) *alert.Alerter {
	return &alert.Alerter{
		Config: a.Config.Alerts, Store: a.Store, Words: alertWords{s},
		Send: func(ctx context.Context, title, body string) error {
			return runProgram(ctx, "notify-send", "--app-name=M3owsic", "--icon=audio-x-generic", "--", title, body)
		},
	}
}

type alertWords struct{ *session }

func (w alertWords) Problem(p store.Problem) string { return w.problemText(p) }

func (w alertWords) NewSongs(count int) string {
	return messages.CliServiceNewSongs(w.words, messages.CliServiceNewSongsParams{Count: strconv.Itoa(count)})
}

func (w alertWords) More(count int) string {
	return messages.CliServiceMoreSongs(w.words, messages.CliServiceMoreSongsParams{Count: strconv.Itoa(count)})
}
