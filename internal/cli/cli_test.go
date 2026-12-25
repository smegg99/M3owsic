// internal/cli/cli_test.go

package cli

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/spf13/cobra"

	"github.com/smegg99/m3owsic"
	"github.com/smegg99/m3owsic/internal/messages"
)

// invoke runs m3owsic with empty config and data folders and English text.
func invoke(t *testing.T, args ...string) (code int, out, errOut string) {
	t.Helper()
	var stdout, stderr bytes.Buffer
	code = Main(context.Background(), strings.NewReader(""), &stdout, &stderr, args)
	return code, stdout.String(), stderr.String()
}

// isolate points every folder m3owsic may use at a new temporary home.
func isolate(t *testing.T) string {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	for _, name := range []string{"XDG_CONFIG_HOME", "XDG_DATA_HOME", "XDG_STATE_HOME", "XDG_RUNTIME_DIR"} {
		t.Setenv(name, filepath.Join(home, name))
	}
	t.Setenv("M3OWSIC_LANG", "en")
	// No test may reach the real Claude API, even when the developer is signed in.
	t.Setenv("ANTHROPIC_BASE_URL", "http://127.0.0.1:1")
	for _, name := range []string{"ANTHROPIC_API_KEY", "ANTHROPIC_AUTH_TOKEN", "ANTHROPIC_PROFILE", "ANTHROPIC_CONFIG_DIR"} {
		t.Setenv(name, "")
	}
	// No test may reach the systemd or the desktop of the developer.
	fakeProgram(t, "systemctl", "exit 1")
	fakeProgram(t, "notify-send", "exit 1")
	return home
}

// fakeProgram puts a shell script on PATH.
func fakeProgram(t *testing.T, name, script string) {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, name), []byte("#!/bin/sh\n"+script+"\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+":"+os.Getenv("PATH"))
}

func TestHelpAndUsageErrorsCreateNothing(t *testing.T) {
	for name, tc := range map[string]struct {
		args []string
		code int
		want string
	}{
		"bare":            {nil, 0, "Usage:"},
		"help":            {[]string{"--help"}, 0, "Commands:"},
		"version":         {[]string{"--version"}, 0, "m3owsic " + m3owsic.Declared()},
		"polish":          {[]string{"--lang", "pl", "--help"}, 0, "Polecenia:"},
		"unknown lang":    {[]string{"--lang", "xx"}, 2, `unknown language "xx"`},
		"unknown color":   {[]string{"--color=pink"}, 2, `unknown color mode "pink"`},
		"unknown command": {[]string{"dance"}, 2, "dance"},
	} {
		t.Run(name, func(t *testing.T) {
			home := isolate(t)
			code, out, errOut := invoke(t, tc.args...)
			if code != tc.code || !strings.Contains(out+errOut, tc.want) {
				t.Errorf("exit %d, output:\n%s%s\nwant exit %d and %q", code, out, errOut, tc.code, tc.want)
			}
			if tc.code != 0 && out != "" {
				t.Errorf("a usage error wrote to stdout: %q", out)
			}
			if left, _ := os.ReadDir(home); len(left) != 0 {
				t.Errorf("created %v in the home folder", left)
			}
		})
	}
}

func TestExitCodes(t *testing.T) {
	broken := errors.New("disk full")
	for name, tc := range map[string]struct {
		err       error
		code      int
		withUsage bool
	}{
		"success":       {nil, 0, false},
		"failed work":   {broken, 1, false},
		"wrong flag":    {broken, 2, true},
		"wrong request": {usageError{broken}, 2, false},
		"interrupted":   {fmt.Errorf("list: %w", context.Canceled), 1, false},
	} {
		t.Run(name, func(t *testing.T) {
			var errOut bytes.Buffer
			s := &session{out: &bytes.Buffer{}, errOut: &errOut, words: messages.Localizer("en")}
			root := newRootCmd(s)
			root.RunE = func(*cobra.Command, []string) error { return tc.err }
			if name != "wrong flag" {
				root.RunE = work(root.RunE)
			}
			root.SetArgs(nil)
			if code := s.execute(context.Background(), root); code != tc.code {
				t.Errorf("exit %d, want %d", code, tc.code)
			}
			if got := strings.Contains(errOut.String(), "Usage:"); got != tc.withUsage {
				t.Errorf("usage shown = %v, want %v:\n%s", got, tc.withUsage, errOut.String())
			}
			if name == "interrupted" && errOut.String() != "m3owsic: stopped\n" {
				t.Errorf("interrupted output = %q", errOut.String())
			}
		})
	}
}

// Every example in the help must be a command that m3owsic accepts.
func TestExamplesAreValid(t *testing.T) {
	for _, lang := range []string{"en", "pl"} {
		s := &session{words: messages.Localizer(lang), lang: lang, color: "auto"}
		for _, cmd := range newRootCmd(s).Commands() {
			if cmd.Name() == "help" || cmd.Name() == "completion" {
				continue
			}
			if !strings.Contains(cmd.Example, "m3owsic "+cmd.Name()) {
				t.Errorf("%s: %s has no example", lang, cmd.Name())
			}
			for line := range strings.Lines(cmd.Example) {
				if line, isCommand := strings.CutPrefix(strings.TrimSpace(line), "m3owsic "); isCommand {
					// A new tree, because flags keep the values of an earlier example.
					checkExample(t, newRootCmd(s), line)
				}
			}
		}
	}
	isolate(t)
	if _, out, _ := invoke(t, "mix", "--help", "--lang", "pl"); !strings.Contains(out, "\nPrzykłady:\n  # Nastrój\n  m3owsic mix ") {
		t.Errorf("Polish help of mix:\n%s", out)
	}
}

var word = regexp.MustCompile(`"[^"]*"|\S+`)

func checkExample(t *testing.T, root *cobra.Command, line string) {
	t.Helper()
	var args []string
	for _, part := range word.FindAllString(line, -1) {
		args = append(args, strings.Trim(part, `"`))
	}
	cmd, rest, err := root.Find(args)
	if err == nil {
		err = cmd.ParseFlags(rest)
	}
	if err == nil {
		err = cmd.ValidateArgs(cmd.Flags().Args())
	}
	if err != nil {
		t.Errorf("%s: %v", line, err)
	}
}
