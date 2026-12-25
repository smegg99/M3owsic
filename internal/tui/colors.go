// internal/tui/colors.go

package tui

import (
	"cmp"
	"hash/fnv"
	"image/color"
	"maps"
	"slices"
	"strconv"
	"strings"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/smegg99/m3owsic/internal/library"
)

// colorsOf gives every name a color of its own while there are enough. The color follows
// from the name, so most names keep theirs when the list changes.
func colorsOf(names []string, palette []color.Color) map[string]color.Color {
	colors, taken := make(map[string]color.Color, len(names)), map[int]bool{}
	for _, name := range names {
		at := slotOf(name, len(palette))
		if len(taken) < len(palette) {
			for taken[at] {
				at = (at + 4) % len(palette) // the next one in the palette looks similar
			}
		}
		taken[at], colors[name] = true, palette[at]
	}
	return colors
}

func slotOf(name string, slots int) int {
	h := fnv.New32a()
	_, _ = h.Write([]byte(name))
	return int(h.Sum32() % uint32(slots)) //nolint:gosec // both are small and not negative
}

// recolor follows the names of the genres and lists and the background of the terminal.
func (m *Model) recolor() {
	genres, lists := make([]string, 0, len(m.genres())), make([]string, 0, len(m.lib.Lists))
	for _, g := range m.genres() {
		genres = append(genres, g.Name)
	}
	for _, l := range m.lib.Lists {
		if l.Kind == library.Playlists || l.Kind == library.Mixes {
			lists = append(lists, l.Name)
		}
	}
	m.genreColors, m.listColors = colorsOf(genres, m.styles.tags), colorsOf(lists, m.styles.tags)
}

// genreColor also knows a genre that a song still has but the list no longer does.
func (m *Model) genreColor(name string) color.Color {
	if c, ok := m.genreColors[name]; ok {
		return c
	}
	return m.styles.tags[slotOf(name, len(m.styles.tags))]
}

// songColor is the color of the main genre, or nil without one.
func (m *Model) songColor(t library.Track) color.Color {
	if len(t.Genres) == 0 {
		return nil
	}
	return m.genreColor(t.Genres[0])
}

func (m *Model) listColor(l List) color.Color {
	if l.Kind == library.Genres && l.Name != library.Unsorted {
		return m.genreColor(l.Name)
	}
	return m.listColors[l.Name]
}

// tone is the color of what the panel on the right shows, or nil.
func (m *Model) tone() color.Color {
	r, _ := m.panes[m.tab].selected()
	switch value := r.value.(type) {
	case library.Track:
		return m.songColor(value)
	case List:
		return m.listColor(value)
	case library.Genre:
		return m.genreColor(value.Name)
	case job:
		return r.noteColor
	default:
		return nil
	}
}

// tagged puts a colored mark before a text.
func tagged(c color.Color, text string) string {
	if c == nil {
		return text
	}
	return lipgloss.NewStyle().Foreground(c).Render(tagMark) + " " + text
}

const tagMark = "\u258c"

// part is a colored share of a bar. All of them together are at most 1.
type part struct {
	share float64
	color color.Color
}

const thinBar, thickBar = "\u2501", "\u2584"

// drawBar draws the parts next to each other. Something is visible unless there is nothing.
func drawBar(parts []part, width int, shape string, line lipgloss.Style) string {
	bar, sum, drawn := "", 0.0, 0
	for i, p := range parts {
		sum += p.share
		end := min(int(sum*float64(width)+0.5), width)
		if i == 0 {
			end = max(1, end)
		}
		if end > drawn {
			bar += line.Foreground(p.color).Render(strings.Repeat(shape, end-drawn))
			drawn = end
		}
	}
	return bar + line.Render(strings.Repeat(" ", width-drawn))
}

// counted is how many songs have a value, the most common one first.
type counted struct {
	name  string
	songs int
	color color.Color
}

func (m *Model) mainGenres(songs []library.Track) []counted {
	return count(songs, func(t library.Track) string { return strings.Join(t.Genres[:min(1, len(t.Genres))], "") }, m.genreColor)
}

func (m *Model) moodsOf(songs []library.Track) []counted {
	return count(songs, func(t library.Track) string { return t.Mood }, m.styles.mood)
}

// count leaves out songs without a value.
func count(songs []library.Track, valueOf func(library.Track) string, colorOf func(string) color.Color) (values []counted) {
	counts := map[string]int{}
	for _, t := range songs {
		if value := valueOf(t); value != "" {
			counts[value]++
		}
	}
	for _, name := range slices.Sorted(maps.Keys(counts)) {
		values = append(values, counted{name, counts[name], colorOf(name)})
	}
	slices.SortStableFunc(values, func(a, b counted) int { return cmp.Compare(b.songs, a.songs) })
	return values
}

// shares ends with the songs that have no value.
func (m *Model) shares(values []counted, total int) []part {
	if len(values) == 0 {
		return nil
	}
	parts, left := make([]part, len(values), len(values)+1), total
	for i, v := range values {
		parts[i] = part{float64(v.songs) / float64(total), v.color}
		left -= v.songs
	}
	return append(parts, part{float64(left) / float64(total), m.styles.barEmpty})
}

const topValues = 6

// spread draws what a list is made of: one bar, and the most common values below it.
func (m *Model) spread(title string, values []counted, total, width int, nameOf func(string) string) []string {
	if len(values) == 0 {
		return nil
	}
	const numbers = 10
	lines := []string{m.styles.Muted.Render(title), drawBar(m.shares(values, total), width, thickBar, lipgloss.NewStyle())}
	for _, v := range values[:min(len(values), topValues)] {
		name := m.styles.Ink.Width(width - numbers).Render(tagged(v.color, ansi.Truncate(nameOf(v.name), width-numbers-3, "...")))
		number := m.styles.Ink.Width(numbers - 5).Align(lipgloss.Right).Render(strconv.Itoa(v.songs))
		percent := m.styles.Muted.Width(5).Align(lipgloss.Right).Render(strconv.Itoa((100*v.songs+total/2)/total) + "%")
		lines = append(lines, name+number+percent)
	}
	return append(lines, "")
}
