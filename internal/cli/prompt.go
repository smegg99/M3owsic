// internal/cli/prompt.go

package cli

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/nicksnyder/go-i18n/v2/i18n"

	"github.com/smegg99/m3owsic/internal/messages"
)

// prompter asks a person one short question at a time.
type prompter interface {
	Confirm(ctx context.Context, question string) (bool, error)
	Text(ctx context.Context, question, initial string) (string, error)
}

// needsFlag is the error for a question that nobody can answer.
func (s *session) needsFlag(flags ...string) error {
	return usageError{errors.New(messages.CliCommandNeedsFlag(s.words, messages.CliCommandNeedsFlagParams{
		Flags: strings.Join(flags, ", "),
	}))}
}

// badValue is the error for a flag whose value is not allowed.
func (s *session) badValue(flag, allowed string) error {
	return usageError{errors.New(messages.CliCommandBadValue(s.words, messages.CliCommandBadValueParams{Flag: flag, Allowed: allowed}))}
}

// decide settles a choice between two flags, or asks when neither is set.
func (s *session) decide(ctx context.Context, yes, no bool, flags []string, question string) (bool, error) {
	switch {
	case yes && no:
		return false, usageError{errors.New(messages.CliCommandOneFlag(s.words, messages.CliCommandOneFlagParams{
			Flags: strings.Join(flags, ", "),
		}))}
	case yes || no:
		return yes, nil
	case s.ask == nil:
		return false, s.needsFlag(flags...)
	default:
		return s.ask.Confirm(ctx, question)
	}
}

// terminal is the prompter for a real terminal.
type terminal struct {
	in    io.Reader
	out   io.Writer
	words *i18n.Localizer
	lines *bufio.Reader
}

func (t *terminal) Confirm(ctx context.Context, question string) (bool, error) {
	answer, err := t.read(ctx, question+" "+messages.CliCommandYesNo(t.words)+" ")
	return strings.HasPrefix(strings.ToLower(answer), messages.CliCommandYesLetter(t.words)), err
}

func (t *terminal) Text(ctx context.Context, question, initial string) (string, error) {
	if initial != "" {
		question += " [" + initial + "]"
	}
	answer, err := t.read(ctx, question+": ")
	if answer == "" {
		answer = initial
	}
	return answer, err
}

// read waits for one line, and stops waiting on Ctrl-C.
func (t *terminal) read(ctx context.Context, question string) (string, error) {
	if t.lines == nil {
		t.lines = bufio.NewReader(t.in)
	}
	if _, err := fmt.Fprint(t.out, question); err != nil {
		return "", err
	}
	type result struct {
		line string
		err  error
	}
	done := make(chan result, 1)
	go func() {
		line, err := t.lines.ReadString('\n')
		done <- result{line, err}
	}()
	select {
	case <-ctx.Done():
		return "", ctx.Err()
	case r := <-done:
		if r.err != nil {
			// The input ended without an answer, as with Ctrl-D.
			return "", context.Canceled
		}
		return strings.TrimSpace(r.line), nil
	}
}
