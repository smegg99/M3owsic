// internal/genre/closest.go

package genre

import (
	"cmp"
	"slices"
	"strings"
	"unicode"

	"github.com/smegg99/m3owsic/internal/library"
)

// Choices returns the genres a person can choose from: the accepted ones, then others that songs have.
func Choices(genres []library.Genre, tracks []library.Track) []string {
	all := names(genres)
	for _, t := range tracks {
		all = append(all, t.Genres...)
	}
	return unique(all)
}

// Closest returns the genres that are near the styles of a song, the nearest first. It
// needs no question to Claude.
func Closest(styles []string, genres []library.Genre) []string {
	scores := map[string]float64{}
	for i, style := range styles {
		covered := genreOf(style, genres)
		for j, g := range genres {
			near := 0.0
			for _, name := range append([]string{g.Name}, g.Styles...) {
				near = max(near, sharedWords(style, name)/2)
			}
			if j == covered {
				near = 1
			}
			// An earlier style describes the song better.
			scores[g.Name] = max(scores[g.Name], near/float64(i+1))
		}
	}
	close := slices.DeleteFunc(names(genres), func(name string) bool { return scores[name] == 0 })
	slices.SortStableFunc(close, func(a, b string) int { return cmp.Compare(scores[b], scores[a]) })
	return close
}

// sharedWords is the part of words that two names have in common, from 0 to 1.
func sharedWords(a, b string) float64 {
	left, right := strings.Fields(strings.ToLower(a)), strings.Fields(strings.ToLower(b))
	shared := 0
	for _, word := range left {
		if len(word) > 3 && slices.Contains(right, word) {
			shared++
		}
	}
	return float64(shared) / float64(max(len(left), len(right), 1))
}

const (
	// similar is how close a mistyped name must be to be shown, and sure to be taken.
	similar = 0.6
	sure    = 0.8
)

// Search returns the names that fit what a person typed, the best first. It forgives typing errors.
func Search(typed string, names []string) []string {
	typed = plain(typed)
	if typed == "" {
		return names
	}
	score := func(name string) float64 {
		name = plain(name)
		switch {
		case name == typed:
			return 4
		case strings.HasPrefix(name, typed):
			return 3
		case strings.Contains(name, typed):
			return 2
		}
		if near := similarity(typed, name); near >= similar {
			return 1 + near
		}
		if inOrder(typed, name) {
			return 1
		}
		return 0
	}
	found := slices.DeleteFunc(slices.Clone(names), func(name string) bool { return score(name) == 0 })
	slices.SortStableFunc(found, func(a, b string) int { return cmp.Compare(score(b), score(a)) })
	return found
}

// Match returns the one name that a person surely meant.
func Match(typed string, names []string) (string, bool) {
	typed = plain(typed)
	best, second, name := 0.0, 0.0, ""
	for _, n := range names {
		if near := similarity(typed, plain(n)); near > best {
			best, second, name = near, best, n
		} else {
			second = max(second, near)
		}
	}
	if typed == "" || best < sure || best == second {
		return "", false
	}
	return name, true
}

// plain leaves only letters and digits, so spaces, hyphens and case make no difference.
func plain(text string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			return unicode.ToLower(r)
		}
		return -1
	}, strings.ReplaceAll(text, "&", "and"))
}

// inOrder reports whether all typed letters are in the name in this order, as in "dnb".
func inOrder(typed, name string) bool {
	left := []rune(typed)
	for _, r := range name {
		if len(left) > 0 && left[0] == r {
			left = left[1:]
		}
	}
	return len(left) == 0
}

// similarity is 1 for equal texts and falls with every letter that has to change.
func similarity(a, b string) float64 {
	from, to := []rune(a), []rune(b)
	row := make([]int, len(to)+1)
	for j := range row {
		row[j] = j
	}
	for i, r := range from {
		before := row[0]
		row[0] = i + 1
		for j, q := range to {
			change := before
			if r != q {
				change++
			}
			before = row[j+1]
			row[j+1] = min(change, row[j]+1, row[j+1]+1)
		}
	}
	return 1 - float64(row[len(to)])/float64(max(len(from), len(to), 1))
}
