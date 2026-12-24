// internal/service/service_test.go

package service

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

type systemctl struct {
	calls []string
	fails string
}

func (s *systemctl) run(_ context.Context, args ...string) error {
	call := strings.Join(args, " ")
	s.calls = append(s.calls, call)
	if call == s.fails {
		return errors.New("refused")
	}
	return nil
}

func newService(t *testing.T) (Service, *systemctl) {
	ctl := &systemctl{}
	return Service{
		Dir:         filepath.Join(t.TempDir(), "systemd", "user"),
		Command:     []string{"/usr/bin/env", "--config", `/home/me/50% "off"/$x/config.yaml`, "sync"},
		Environment: []string{"PATH=/home/me/my bin:/usr/bin"},
		Every:       "30m", Systemctl: ctl.run,
	}, ctl
}

func TestInstall(t *testing.T) {
	s, ctl := newService(t)
	if err := s.Install(t.Context()); err != nil {
		t.Fatal(err)
	}
	if want := []string{"daemon-reload", "enable m3owsic.timer", "restart m3owsic.timer"}; !reflect.DeepEqual(ctl.calls, want) {
		t.Errorf("systemctl calls = %q, want %q", ctl.calls, want)
	}
	for name, lines := range map[string][]string{
		"m3owsic.timer": {"OnStartupSec=2min", "OnUnitInactiveSec=30m", "WantedBy=timers.target"},
		"m3owsic.service": {
			`ExecStart="/usr/bin/env" "--config" "/home/me/50%% \"off\"/$$x/config.yaml" "sync" `,
			`Environment="PATH=/home/me/my bin:/usr/bin"`, "Type=oneshot",
		},
	} {
		body, err := os.ReadFile(filepath.Join(s.Dir, name))
		if err != nil {
			t.Fatal(err)
		}
		for _, line := range lines {
			if !strings.Contains(string(body), line+"\n") {
				t.Errorf("%s has no line %s:\n%s", name, line, body)
			}
		}
	}
	if program, err := exec.LookPath("systemd-analyze"); err == nil {
		out, err := exec.CommandContext(t.Context(), program, "verify", "--user", "--man=no",
			filepath.Join(s.Dir, "m3owsic.service"), filepath.Join(s.Dir, "m3owsic.timer")).CombinedOutput()
		if err != nil || strings.Contains(string(out), "m3owsic") {
			t.Errorf("systemd-analyze: %v\n%s", err, out)
		}
	}
}

func TestInstallRefusesATemporaryProgram(t *testing.T) {
	s, ctl := newService(t)
	s.Command[0] = filepath.Join(os.TempDir(), "go-build1", "m3owsic")
	if err := s.Install(t.Context()); !errors.Is(err, ErrTemporary) {
		t.Errorf("got %v", err)
	}
	if _, err := os.Stat(s.Dir); err == nil || ctl.calls != nil {
		t.Errorf("something was installed: %q", ctl.calls)
	}
}

func TestState(t *testing.T) {
	s, ctl := newService(t)
	expect := func(when string, want State) {
		t.Helper()
		if got, err := s.State(t.Context()); err != nil || got != want {
			t.Errorf("%s: state = %v, %v, want %v", when, got, err, want)
		}
	}
	if err := s.Install(t.Context()); err != nil {
		t.Fatal(err)
	}
	expect("installed", On)
	s.Every = "2h"
	expect("other interval", Outdated)
	ctl.fails = "is-active m3owsic.timer"
	expect("stopped", Off)
}

func TestUninstallRemovesOnlyItsUnits(t *testing.T) {
	s, ctl := newService(t)
	if err := s.Install(t.Context()); err != nil {
		t.Fatal(err)
	}
	other := filepath.Join(s.Dir, "other.timer")
	if err := os.WriteFile(other, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	ctl.calls = nil
	for range 2 {
		if err := s.Uninstall(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
	if want := []string{"disable --now m3owsic.timer", "daemon-reload"}; !reflect.DeepEqual(ctl.calls, want) {
		t.Errorf("systemctl calls = %q, want %q", ctl.calls, want)
	}
	left, err := filepath.Glob(filepath.Join(s.Dir, "*"))
	if err != nil || !reflect.DeepEqual(left, []string{other}) {
		t.Errorf("left %q, %v", left, err)
	}
}

func TestStateNoticesAnotherProgram(t *testing.T) {
	s, _ := newService(t)
	if err := s.Install(t.Context()); err != nil {
		t.Fatal(err)
	}
	s.Environment = []string{"PATH=/other"}
	if got, err := s.State(t.Context()); err != nil || got != On {
		t.Errorf("another PATH: %v, %v", got, err)
	}
	s.Command[0] = "/usr/local/bin/m3$ow"
	if got, err := s.State(t.Context()); err != nil || got != Outdated {
		t.Errorf("another program: %v, %v", got, err)
	}
	if files, err := s.files(); err != nil || !strings.Contains(string(files[unitName]), `ExecStart="/usr/local/bin/m3$ow" `) {
		t.Errorf("unit, %v:\n%s", err, files[unitName])
	}
}
