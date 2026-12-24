// internal/mix/rules.go

// Package mix picks songs for listening and hands them to a player.
package mix

import (
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/smegg99/m3owsic/internal/config"
	"github.com/smegg99/m3owsic/internal/library"
)

// Select returns the songs that match a mix from the config, newest first. families
// maps a genre to its family. A part of the rule that is empty matches every song.
func Select(m config.Mix, tracks []library.Track, families map[string]string, now time.Time) []library.Track {
	low, high := energyRange(m.Energy)
	var since time.Time
	if days, err := strconv.Atoi(strings.TrimSuffix(m.AddedWithin, "d")); err == nil {
		since = now.AddDate(0, 0, -days)
	}
	var picked []library.Track
	for _, t := range tracks {
		names := []string{library.Unsorted}
		if len(t.Genres) > 0 {
			names = nil
		}
		for _, genre := range t.Genres {
			names = append(names, genre, families[genre])
		}
		if (len(m.Genres) == 0 || overlap(m.Genres, names)) && !overlap(m.Exclude, names) &&
			(len(m.Moods) == 0 || slices.Contains(m.Moods, t.Mood)) &&
			(len(m.Vocals) == 0 || slices.Contains(m.Vocals, t.Vocals)) &&
			(len(m.GoodFor) == 0 || overlap(m.GoodFor, t.GoodFor)) &&
			t.Energy >= low && t.Energy <= high && !t.AddedAt.Before(since) {
			picked = append(picked, t)
		}
	}
	slices.SortStableFunc(picked, func(a, b library.Track) int { return b.AddedAt.Compare(a.AddedAt) })
	return picked
}

// energyRange reads "3" or "2-4", which the config schema already checked.
func energyRange(text string) (low, high int) {
	if text == "" {
		return 0, 5 // 0 means unknown
	}
	first, last, ranged := strings.Cut(text, "-")
	if !ranged {
		last = first
	}
	low, _ = strconv.Atoi(first)
	high, _ = strconv.Atoi(last)
	return low, high
}

func overlap(wanted, names []string) bool {
	return slices.ContainsFunc(wanted, func(w string) bool {
		return slices.ContainsFunc(names, func(name string) bool { return strings.EqualFold(w, name) })
	})
}
