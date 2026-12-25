// internal/tui/styles.go

package tui

import (
	"image/color"

	"charm.land/bubbles/v2/help"
	"charm.land/bubbles/v2/textinput"
	"charm.land/lipgloss/v2"
	"github.com/smegg99/s99term"
)

// styles owns every color, border and pad of the interface.
type styles struct {
	Brand, Tab, TabOn, TabCount lipgloss.Style
	Ink, Bold, Muted, Accent    lipgloss.Style
	Good, Bad, Warn             lipgloss.Style
	Row, RowOn                  lipgloss.Style // one line of a list
	Panel, Dialog               lipgloss.Style
	Chip, ChipMain              lipgloss.Style // genres
	Label                       lipgloss.Style
	Backdrop                    lipgloss.Style // the screen behind a dialog
	help                        help.Styles
	input                       textinput.Styles
	barFrom, barTo, barEmpty    color.Color
	tags                        []color.Color // for genres, playlists and moods
	rest                        color.Color   // for what has no genre
}

// tagColors go around the color wheel. Each one can be read on its background.
var tagColors = []struct{ onLight, onDark string }{
	red: {"#b91c1c", "#f87171"}, orange: {"#c2410c", "#fb923c"}, amber: {"#a16207", "#fbbf24"}, yellow: {"#7a6a00", "#fde047"},
	lime: {"#4d7c0f", "#a3e635"}, green: {"#15803d", "#4ade80"}, teal: {"#0f766e", "#2dd4bf"}, cyan: {"#0e7490", "#67e8f9"},
	sky: {"#0369a1", "#38bdf8"}, blue: {"#1d4ed8", "#6ea8fe"}, indigo: {"#4338ca", "#8f94fb"}, violet: {"#7e22ce", "#c4a5fd"},
	fuchsia: {"#a21caf", "#e879f9"}, pink: {"#be185d", "#f9a8d4"}, brown: {"#78350f", "#d6a77a"},
}

const (
	red = iota
	orange
	amber
	yellow
	lime
	green
	teal
	cyan
	sky
	blue
	indigo
	violet
	fuchsia
	pink
	brown
)

// mood returns the color of a mood of the library.
func (s *styles) mood(name string) color.Color {
	at, ok := map[string]int{
		"calm": teal, "dreamy": violet, "happy": yellow, "energetic": orange, "dark": indigo, "aggressive": red, "sad": blue, "epic": fuchsia,
	}[name]
	if !ok {
		return s.rest
	}
	return s.tags[at]
}

// energy returns the color of one step from 1 to 5, from cold to hot.
func (s *styles) energy(step int) color.Color {
	return s.tags[[]int{sky, teal, lime, amber, red}[step-1]]
}

// newStyles takes the accent and the status colors from S99Term, so commands and the
// interface look alike. The rest follows the background of the terminal.
func newStyles(p s99term.Palette, dark bool) styles {
	pick := lipgloss.LightDark(dark)
	ink := pick(lipgloss.Color("#1c1c1c"), lipgloss.Color("#e6e6e6"))
	muted := pick(lipgloss.Color("#6b6b6b"), lipgloss.Color("#8f8f8f"))
	line := pick(lipgloss.Color("#d8d8d8"), lipgloss.Color("#3f3f3f"))
	glow := pick(lipgloss.Darken(p.Accent, 0.1), lipgloss.Lighten(p.Accent, 0.2))
	tint := pick(lipgloss.Color("#f6dfe9"), lipgloss.Color("#3b2230"))
	chip := pick(lipgloss.Color("#e9e9e9"), lipgloss.Color("#303030"))
	onTag := pick(lipgloss.Color("#ffffff"), lipgloss.Color("#16161c"))
	white := lipgloss.Color("#ffffff")

	base := lipgloss.NewStyle()
	s := styles{
		Brand:    base.Background(p.Accent).Foreground(white).Bold(true).Padding(0, 1),
		Tab:      base.Foreground(muted).Padding(0, 1),
		TabOn:    base.Foreground(glow).Bold(true).Underline(true),
		TabCount: base.Foreground(muted),
		Ink:      base.Foreground(ink),
		Bold:     base.Foreground(ink).Bold(true),
		Muted:    base.Foreground(muted),
		Accent:   base.Foreground(glow).Bold(true),
		Good:     base.Foreground(p.Good),
		Bad:      base.Foreground(p.Bad).Bold(true),
		Warn:     base.Foreground(p.Warn),
		Row:      base,
		RowOn:    base.Background(tint),
		Panel:    base.Border(lipgloss.RoundedBorder()).BorderForeground(line).Padding(0, 1),
		Dialog:   base.Border(lipgloss.RoundedBorder()).BorderForeground(p.Accent).Padding(1, 2),
		Chip:     base.Background(chip).Foreground(ink).Padding(0, 1),
		ChipMain: base.Foreground(onTag).Bold(true).Padding(0, 1), // the background is the color of the genre
		Label:    base.Foreground(muted).PaddingRight(2),
		Backdrop: base.Foreground(line),
		barFrom:  p.Accent, barTo: lipgloss.Lighten(p.Accent, 0.35), barEmpty: line, rest: muted,
	}
	for _, tag := range tagColors {
		s.tags = append(s.tags, pick(lipgloss.Color(tag.onLight), lipgloss.Color(tag.onDark)))
	}
	s.help = help.Styles{
		ShortKey: s.Accent, ShortDesc: s.Muted, ShortSeparator: base.Foreground(line), Ellipsis: s.Muted,
		FullKey: s.Accent, FullDesc: s.Ink, FullSeparator: base.Foreground(line),
	}
	state := textinput.StyleState{Text: s.Ink, Placeholder: s.Muted, Suggestion: s.Muted, Prompt: s.Accent}
	s.input = textinput.DefaultStyles(dark)
	s.input.Focused, s.input.Blurred = state, state
	s.input.Blurred.Prompt = s.Muted
	s.input.Cursor.Color = p.Accent
	return s
}
