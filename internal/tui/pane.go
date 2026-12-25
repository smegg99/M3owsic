// internal/tui/pane.go

package tui

import (
	"image/color"
	"io"
	"slices"
	"strings"

	"charm.land/bubbles/v2/list"
	"charm.land/bubbles/v2/textinput"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
)

// row is one line of a list.
type row struct {
	key              string // stays the same when the library is read again
	main, sub, note  string
	marked, noteGood bool
	tag, noteColor   color.Color // of the name and of the note, or nil
	bar              []part      // drawn after the note when there is room
	heading          bool        // names the rows below and cannot be selected
	value            any
}

// FilterValue is not used, because a pane filters its rows itself.
func (row) FilterValue() string { return "" }

// drawer draws the rows of a list.
type drawer struct{ s *styles }

func (drawer) Height() int                         { return 1 }
func (drawer) Spacing() int                        { return 0 }
func (drawer) Update(tea.Msg, *list.Model) tea.Cmd { return nil }

const noteWidth, numberWidth, barWidth, widthForBar = 20, 11, 16, 50

func (d drawer) Render(w io.Writer, m list.Model, index int, item list.Item) {
	r, ok := item.(row)
	if !ok {
		return
	}
	if r.heading {
		line := ""
		if r.main != "" {
			line = d.s.Accent.Render(r.main) + " "
			line += d.s.Backdrop.Render(strings.Repeat("\u2500", max(0, m.Width()-1-lipgloss.Width(line))))
		}
		_, _ = io.WriteString(w, line)
		return
	}
	on := index == m.Index()
	line, pointer, main := d.s.Row, "  ", d.s.Ink
	if on {
		line, pointer, main = d.s.RowOn, "> ", d.s.Bold
	}
	mark := "  "
	if r.marked {
		mark = "* "
	}
	note := d.s.Muted
	if r.noteGood {
		note = d.s.Ink
	}
	if r.noteColor != nil {
		note = d.s.Row.Foreground(r.noteColor)
	}
	width, barW := m.Width(), 0
	noteW := min(noteWidth, width/3)
	if len(r.bar) > 0 {
		noteW = numberWidth
		if width >= widthForBar {
			barW = barWidth
		}
	}
	tag := ""
	if r.tag != nil {
		tag = line.Foreground(r.tag).Render(tagMark + " ")
		main = main.Foreground(r.tag)
	}
	left := width - 4 - noteW - barW - lipgloss.Width(tag)
	subW := left * 2 / 5
	if r.sub == "" {
		subW = 0
	}
	cell := func(style lipgloss.Style, text string, width int) string {
		if width <= 0 {
			return ""
		}
		return style.Inherit(line).Width(width).Render(ansi.Truncate(text, width-1, "..."))
	}
	bar := ""
	if barW > 0 {
		bar = drawBar(r.bar, barW-1, thinBar, line) + line.Render(" ")
	}
	_, _ = io.WriteString(w, lipgloss.JoinHorizontal(lipgloss.Top,
		d.s.Accent.Inherit(line).Render(pointer+mark), tag,
		cell(main, r.main, left-subW), cell(d.s.Muted, r.sub, subW), cell(note, r.note, noteW), bar))
}

// pane is a searchable list.
type pane struct {
	list   list.Model
	search textinput.Model
}

func newPane(s *styles, placeholder string) pane {
	p := pane{list: list.New(nil, drawer{s}, 0, 0), search: textinput.New()}
	p.list.SetShowTitle(false)
	p.list.SetShowFilter(false)
	p.list.SetShowHelp(false)
	p.list.SetShowStatusBar(false)
	p.list.SetShowPagination(false)
	p.list.SetFilteringEnabled(false)
	p.list.DisableQuitKeybindings()
	// Left and right switch tabs, and h, l, g, d and others have a meaning of their own.
	p.list.KeyMap.NextPage.SetKeys("pgdown", "ctrl+d")
	p.list.KeyMap.PrevPage.SetKeys("pgup", "ctrl+u")
	p.list.KeyMap.GoToStart.SetKeys("home")
	p.list.KeyMap.GoToEnd.SetKeys("end")
	p.search.Prompt = "/ "
	p.search.Placeholder = placeholder
	return p
}

func (p *pane) resize(width, height int) {
	p.list.SetSize(width, max(1, height-3)) // the search line, a gap and the position
	p.search.SetWidth(max(1, width-4))
}

// show replaces the rows and stays at the same one. When it is gone, the next one moves up.
func (p *pane) show(rows []row) {
	at, before := p.list.Index(), ""
	if r, ok := p.selected(); ok {
		before = r.key
	}
	items := make([]list.Item, len(rows))
	for i, r := range rows {
		items[i] = r
	}
	p.list.SetItems(items)
	if i := slices.IndexFunc(rows, func(r row) bool { return r.key == before }); i >= 0 {
		at = i
	}
	p.list.Select(max(0, min(at, len(rows)-1)))
	p.skip(true)
}

// first selects the first row.
func (p *pane) first() {
	p.list.Select(0)
	p.skip(true)
}

// move lets change select another row and passes over headings in the same direction.
func (p *pane) move(change func()) {
	before := p.list.Index()
	change()
	p.skip(p.list.Index() >= before)
}

// skip leaves a heading. At the end of the list it turns around.
func (p *pane) skip(down bool) {
	rows := p.list.Items()
	for _, step := range []int{1, -1} {
		if !down {
			step = -step
		}
		for i := p.list.Index(); i >= 0 && i < len(rows); i += step {
			if r, ok := rows[i].(row); ok && !r.heading {
				p.list.Select(i)
				return
			}
		}
	}
}

// place returns the number of the selected row and of all rows, without headings.
func (p *pane) place() (at, total int) {
	for i, item := range p.list.Items() {
		if r, ok := item.(row); ok && !r.heading {
			total++
			if i <= p.list.Index() {
				at++
			}
		}
	}
	return at, total
}

func (p *pane) selected() (row, bool) {
	r, ok := p.list.SelectedItem().(row)
	return r, ok
}

// matches reports whether a text holds every word of the search.
func (p *pane) matches(text string) bool {
	text = strings.ToLower(text)
	for _, word := range strings.Fields(strings.ToLower(p.search.Value())) {
		if !strings.Contains(text, word) {
			return false
		}
	}
	return true
}
