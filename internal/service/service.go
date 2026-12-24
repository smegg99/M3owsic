// internal/service/service.go

// Package service runs the sync in the background with a systemd user timer.
package service

import (
	"bytes"
	"context"
	_ "embed"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"text/template"
)

const (
	unitName  = "m3owsic.service"
	timerName = "m3owsic.timer"
)

var (
	//go:embed m3owsic.service.tmpl
	unitText string
	//go:embed m3owsic.timer.tmpl
	timerText string

	units = template.Must(template.New(unitName).Parse(unitText))
	timer = template.Must(template.New(timerName).Parse(timerText))
)

// ErrTemporary means the program is in a folder that is emptied sooner or later.
var ErrTemporary = errors.New("m3owsic is in a temporary folder")

// State says what the timer does now.
type State int

// The states of the timer.
const (
	Off      State = iota // not installed or stopped
	Outdated              // running with other settings than the config has now
	On
)

// Service is the background sync of one user.
type Service struct {
	Dir         string   // the folder of the systemd user units
	Command     []string // the program with its arguments
	Environment []string // NAME=value
	Every       string   // such as 30m
	Systemctl   func(ctx context.Context, args ...string) error
}

// Install writes the units and starts the timer. It also applies changed settings.
func (s Service) Install(ctx context.Context) error {
	for _, folder := range []string{os.TempDir(), "/tmp", "/var/tmp"} {
		if strings.HasPrefix(s.Command[0], filepath.Clean(folder)+"/") {
			return fmt.Errorf("%w: %s", ErrTemporary, s.Command[0])
		}
	}
	files, err := s.files()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(s.Dir, 0o755); err != nil {
		return fmt.Errorf("create unit folder: %w", err)
	}
	for name, body := range files {
		if err := os.WriteFile(filepath.Join(s.Dir, name), body, 0o644); err != nil {
			return fmt.Errorf("write unit: %w", err)
		}
	}
	for _, args := range [][]string{{"daemon-reload"}, {"enable", timerName}, {"restart", timerName}} {
		if err := s.Systemctl(ctx, args...); err != nil {
			return err
		}
	}
	return nil
}

// Uninstall stops the timer and removes the units. A sync that runs now can finish.
func (s Service) Uninstall(ctx context.Context) error {
	if _, err := os.Stat(filepath.Join(s.Dir, timerName)); err == nil {
		if err := s.Systemctl(ctx, "disable", "--now", timerName); err != nil {
			return err
		}
	}
	removed := false
	for _, name := range []string{timerName, unitName} {
		err := os.Remove(filepath.Join(s.Dir, name))
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			return fmt.Errorf("remove unit: %w", err)
		}
		removed = removed || err == nil
	}
	if !removed {
		return nil
	}
	return s.Systemctl(ctx, "daemon-reload")
}

// State compares the timer with what Install would set up now.
func (s Service) State(ctx context.Context) (State, error) {
	if s.Systemctl(ctx, "is-active", timerName) != nil {
		return Off, nil
	}
	files, err := s.files()
	if err != nil {
		return Off, err
	}
	now, errA := os.ReadFile(filepath.Join(s.Dir, timerName))
	unit, errB := os.ReadFile(filepath.Join(s.Dir, unitName))
	if errors.Join(errA, errB) != nil || !bytes.Equal(now, files[timerName]) || command(unit) != command(files[unitName]) {
		return Outdated, nil // Install repairs a file that cannot be read
	}
	return On, nil
}

// command returns what a unit runs. PATH can differ between two shells, so the rest of
// the unit is not compared.
func command(unit []byte) string {
	_, rest, _ := strings.Cut(string(unit), "ExecStart=")
	line, _, _ := strings.Cut(rest, "\n")
	return line
}

func (s Service) files() (map[string][]byte, error) {
	quoted := Service{Every: s.Every}
	for i, word := range s.Command {
		if i > 0 { // systemd replaces variables only in the arguments
			word = strings.ReplaceAll(word, "$", "$$")
		}
		quoted.Command = append(quoted.Command, quote(word))
	}
	for _, assignment := range s.Environment {
		quoted.Environment = append(quoted.Environment, quote(assignment))
	}
	var unit, clock bytes.Buffer
	if err := errors.Join(units.Execute(&unit, quoted), timer.Execute(&clock, quoted)); err != nil {
		return nil, fmt.Errorf("render units: %w", err)
	}
	return map[string][]byte{unitName: unit.Bytes(), timerName: clock.Bytes()}, nil
}

// quote writes one word in the syntax of unit files, where % starts a specifier.
func quote(word string) string {
	return `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`, `%`, `%%`, "\n", `\n`).Replace(word) + `"`
}
