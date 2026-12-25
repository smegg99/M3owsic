// internal/cli/doctor.go

package cli

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"time"

	"github.com/smegg99/s99term"
	"github.com/spf13/cobra"

	"github.com/smegg99/m3owsic/internal/app"
	"github.com/smegg99/m3owsic/internal/library"
	"github.com/smegg99/m3owsic/internal/messages"
	"github.com/smegg99/m3owsic/internal/service"
	"github.com/smegg99/m3owsic/internal/store"
	"github.com/smegg99/m3owsic/internal/youtube"
)

type checkJSON struct {
	Name   string `json:"name"`
	Status string `json:"status"` // ok, warning or failed
	Detail string `json:"detail"`
}

type doctorJSON struct {
	OK     bool        `json:"ok"`
	Checks []checkJSON `json:"checks"`
}

const (
	checkOK      = "ok"
	checkWarning = "warning" // something optional does not work
	checkFailed  = "failed"
)

func newDoctorCmd(s *session) *cobra.Command {
	return &cobra.Command{
		Use:   "doctor",
		Short: messages.CliDoctorShort(s.words),
		Long:  messages.CliDoctorLong(s.words),
		Args:  cobra.NoArgs,
		RunE: work(func(cmd *cobra.Command, _ []string) error {
			answer := doctorJSON{OK: true, Checks: s.checks(cmd.Context())}
			for _, c := range answer.Checks {
				answer.OK = answer.OK && c.Status != checkFailed
			}
			err := s.result(answer, func() {
				for _, c := range answer.Checks {
					status := map[string]s99term.Status{
						checkOK: s99term.StatusOK, checkWarning: s99term.StatusWarning, checkFailed: s99term.StatusFailed,
					}[c.Status]
					s.console.Line(status, c.Name+": "+c.Detail)
				}
			})
			if err == nil && !answer.OK {
				return errors.New(messages.CliDoctorFailed(s.words))
			}
			return err
		}),
	}
}

func (s *session) checks(ctx context.Context) []checkJSON {
	var all []checkJSON
	for _, tool := range [][]string{{"yt-dlp", "--version"}, {"ffmpeg", "-version"}, {"fpcalc", "-version"}} {
		all = append(all, checkTool(ctx, tool[0], tool[1], checkFailed))
	}
	// yt-dlp still works without it, but can miss formats.
	all = append(all, checkTool(ctx, "deno", "--version", checkWarning))
	path, err := s.config()
	var a *app.App
	if err == nil {
		a, err = app.Open(ctx, path)
	}
	if err != nil {
		return append(all, checkJSON{"config", checkFailed, s.explain(err).Error()})
	}
	defer func() { _ = a.Close() }()
	all = append(all, checkJSON{"config", checkOK, path}, s.checkLibrary(ctx, a), s.checkClaude(ctx, a), s.checkTimer(ctx, a))
	all = append(all, checkPlayer(a))
	if premium, known := s.checkPremium(ctx, a); known {
		all = append(all, premium)
	}
	if a.Config.Alerts.ActionNeeded || a.Config.Alerts.NewSongs {
		check := checkJSON{"notify-send", checkOK, ""}
		if check.Detail, err = exec.LookPath("notify-send"); err != nil {
			check.Status, check.Detail = checkWarning, messages.CliDoctorNoAlerts(s.words)
		}
		all = append(all, check)
	}
	return all
}

// checkPremium asks YouTube about one video. It knows nothing without a login.
func (s *session) checkPremium(ctx context.Context, a *app.App) (check checkJSON, known bool) {
	if !a.Config.Premium.SignedIn() {
		return check, false
	}
	id, err := testVideo(ctx, a)
	if err == nil {
		_, err = a.YouTube.Video(ctx, id)
	}
	switch {
	case errors.Is(err, youtube.ErrNoPremium):
		return checkJSON{"premium", checkFailed, messages.CliProblemPremium(s.words)}, true
	case err != nil:
		return checkJSON{"premium", checkWarning, err.Error()}, true
	}
	return checkJSON{"premium", checkOK, cmp.Or(a.Config.Premium.Browser, a.Config.Premium.Cookies)}, true
}

func checkPlayer(a *app.App) checkJSON {
	program := "xdg-open"
	if len(a.Config.Player.Command) > 0 {
		program = a.Config.Player.Command[0]
	}
	path, err := exec.LookPath(program)
	if err != nil {
		return checkJSON{"player", checkWarning, err.Error()}
	}
	return checkJSON{"player", checkOK, path}
}

// checkTool runs a program. missing is the status when that fails.
func checkTool(ctx context.Context, name, flag, missing string) checkJSON {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, name, flag).Output()
	if err != nil {
		return checkJSON{name, missing, err.Error()}
	}
	version, _, _ := strings.Cut(strings.TrimSpace(string(out)), "\n")
	return checkJSON{name, checkOK, version}
}

func (s *session) checkLibrary(ctx context.Context, a *app.App) checkJSON {
	root := a.Files.Root
	check := checkJSON{"library", checkOK, root}
	probe, err := os.CreateTemp(root, ".m3owsic-*")
	if err == nil {
		err = errors.Join(probe.Close(), os.Remove(probe.Name()))
	}
	if library.Missing(err) {
		songs := 0
		err = a.Store.InTx(ctx, func(tx *store.Tx) error {
			active, err := tx.Tracks(library.Active)
			songs = len(active)
			return err
		})
		if err == nil && songs == 0 {
			check.Detail = messages.CliDoctorNewLibrary(s.words, messages.CliDoctorNewLibraryParams{Path: root})
			return check
		}
		err = cmp.Or(err, errors.New(messages.CliSyncLibraryMissing(s.words)))
	}
	if err != nil {
		check.Status, check.Detail = checkFailed, err.Error()
	}
	return check
}

func (s *session) checkClaude(ctx context.Context, a *app.App) checkJSON {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	if err := a.Claude().Check(ctx); err != nil {
		return checkJSON{"claude", checkWarning, s.explain(err).Error()}
	}
	return checkJSON{"claude", checkOK, a.Config.Claude.Model}
}

func (s *session) checkTimer(ctx context.Context, a *app.App) checkJSON {
	timer, err := s.timer(a.Config.SyncEvery)
	if err != nil {
		return checkJSON{"timer", checkWarning, err.Error()}
	}
	state, err := timer.State(ctx)
	switch {
	case err != nil:
		return checkJSON{"timer", checkWarning, fmt.Sprint(err)}
	case state == service.Off:
		return checkJSON{"timer", checkWarning, messages.CliDoctorTimerOff(s.words)}
	case state == service.Outdated:
		return checkJSON{"timer", checkWarning, messages.CliDoctorTimerOutdated(s.words)}
	}
	return checkJSON{"timer", checkOK, timer.Every}
}
