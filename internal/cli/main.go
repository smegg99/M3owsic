// internal/cli/main.go

// Package cli is the m3owsic command tree and the only package that talks to a person.
package cli

import (
	"context"
	"errors"
	"io"
	"os"
	"strings"

	"github.com/charmbracelet/colorprofile"
	"github.com/charmbracelet/x/term"
	"github.com/nicksnyder/go-i18n/v2/i18n"
	"github.com/smegg99/s99term"
	"github.com/spf13/pflag"

	"github.com/smegg99/m3owsic/internal/messages"
)

// Main runs one command and returns the process exit code.
func Main(ctx context.Context, in io.Reader, out, errOut io.Writer, args []string) int {
	s := &session{in: in, out: out, errOut: errOut, lang: messages.LanguageFromEnv(), color: "auto"}
	if err := s.readEarlyFlags(args); err != nil {
		return s.usage(newRootCmd(s), err)
	}
	defer s.console.Close()

	if file, ok := in.(*os.File); ok && term.IsTerminal(file.Fd()) {
		s.ask = &terminal{in: in, out: errOut, words: s.words}
		screen, isFile := out.(*os.File)
		s.fullScreen = isFile && term.IsTerminal(screen.Fd())
	}
	root := newRootCmd(s)
	root.SetArgs(args)
	return s.execute(ctx, root)
}

// session is what every command shares: the streams, the language and the shared flags.
type session struct {
	in          io.Reader
	out, errOut io.Writer
	words       *i18n.Localizer
	console     *s99term.Console
	lang, color string
	configPath  string
	json        bool
	ask         prompter // nil without a terminal
	fullScreen  bool     // output is a terminal too
}

// readEarlyFlags settles language and color first, because Cobra prints help
// and usage errors without running any hook.
func (s *session) readEarlyFlags(args []string) error {
	early := pflag.NewFlagSet("m3owsic", pflag.ContinueOnError)
	early.ParseErrorsAllowlist.UnknownFlags = true
	early.SetOutput(io.Discard)
	lang := early.String("lang", s.lang, "")
	color := early.String("color", s.color, "")
	early.BoolP("help", "h", false, "")
	// The full tree parses the same arguments again and reports what is wrong with them.
	_ = early.Parse(args)

	s.words = messages.Localizer(s.lang)
	if !messages.Has(*lang) {
		return errors.New(messages.CliCommandInvalidLanguage(s.words, messages.CliCommandInvalidLanguageParams{
			Value: *lang, Supported: strings.Join(messages.Locales, ", "),
		}))
	}
	s.lang, s.words = *lang, messages.Localizer(*lang)

	profile, ok := map[string]colorprofile.Profile{
		"auto": colorprofile.Unknown, "always": colorprofile.TrueColor, "never": colorprofile.NoTTY,
	}[*color]
	if !ok {
		return errors.New(messages.CliCommandInvalidColor(s.words, messages.CliCommandInvalidColorParams{Value: *color}))
	}
	s.color = *color
	s.console = s99term.New(s99term.Options{
		Out: s.errOut, Env: os.Environ(), Profile: profile, Words: messages.StatusWords(s.words),
	})
	return nil
}
