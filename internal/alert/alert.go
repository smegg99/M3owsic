// internal/alert/alert.go

// Package alert tells the user on the desktop about new songs and problems.
package alert

import (
	"context"
	"fmt"
	"html"
	"strings"

	"github.com/smegg99/m3owsic/internal/config"
	"github.com/smegg99/m3owsic/internal/library"
	"github.com/smegg99/m3owsic/internal/store"
)

// titles is how many new songs are named.
const titles = 3

// Words are the texts in the language of the user.
type Words interface {
	Problem(p store.Problem) string
	NewSongs(count int) string
	More(count int) string
}

// Alerter shows notifications.
type Alerter struct {
	Config config.Alerts
	Store  *store.Store
	Words  Words
	Send   func(ctx context.Context, title, body string) error
}

// Report tells about the songs a sync added, and about each problem once until it is solved.
func (a *Alerter) Report(ctx context.Context, added []library.Track) error {
	if a.Config.NewSongs && len(added) > 0 {
		if err := a.songs(ctx, added); err != nil {
			return err
		}
	}
	if a.Config.ActionNeeded {
		return a.problems(ctx)
	}
	return nil
}

func (a *Alerter) songs(ctx context.Context, added []library.Track) error {
	var lines []string
	for _, t := range added[:min(titles, len(added))] {
		lines = append(lines, t.Artist+" - "+t.Title)
	}
	if more := len(added) - titles; more > 0 {
		lines = append(lines, a.Words.More(more))
	}
	return a.send(ctx, a.Words.NewSongs(len(added)), lines)
}

func (a *Alerter) problems(ctx context.Context) error {
	var fresh []store.Problem
	err := a.Store.InTx(ctx, func(tx *store.Tx) error {
		all, err := tx.Problems()
		for _, p := range all {
			if !p.Notified {
				fresh = append(fresh, p)
			}
		}
		return err
	})
	if err != nil || len(fresh) == 0 {
		return err
	}
	lines := make([]string, len(fresh))
	for i, p := range fresh {
		lines[i] = a.Words.Problem(p)
	}
	if err := a.send(ctx, "M3owsic", lines); err != nil {
		return err
	}
	return a.Store.InTx(ctx, func(tx *store.Tx) error {
		for _, p := range fresh {
			if err := tx.MarkNotified(p.Kind); err != nil {
				return err
			}
		}
		return nil
	})
}

func (a *Alerter) send(ctx context.Context, title string, lines []string) error {
	// The body of a notification may hold markup, and a song title must not become any.
	// notify-send also decodes backslashes.
	body := strings.ReplaceAll(html.EscapeString(strings.Join(lines, "\n")), `\`, `\\`)
	if err := a.Send(ctx, title, body); err != nil {
		return fmt.Errorf("show notification: %w", err)
	}
	return nil
}
