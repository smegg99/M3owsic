// internal/tui/dialogs.go

package tui

import (
	"io"
	"slices"
	"strconv"
	"strings"

	"charm.land/bubbles/v2/key"
	"charm.land/bubbles/v2/list"
	"charm.land/bubbles/v2/textinput"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/smegg99/m3owsic/internal/genre"
	"github.com/smegg99/m3owsic/internal/library"
	"github.com/smegg99/m3owsic/internal/messages"
)

// dialog covers the screen until it sets m.dialog to nil.
type dialog interface {
	update(m *Model, msg tea.Msg) tea.Cmd
	view(m *Model) string
}

func (m *Model) dialogWidth() int { return min(64, m.width-4) }

// inner is the text width inside a dialog, without its border and padding.
func (m *Model) inner() int { return m.dialogWidth() - 6 }

func (m *Model) box(title, body string, keys ...key.Binding) string {
	parts := []string{m.styles.Bold.Width(m.inner()).Render(title), "", body}
	if len(keys) > 0 {
		parts = append(parts, "", lipgloss.NewStyle().Width(m.inner()).Render(m.help.ShortHelpView(keys)))
	}
	return m.styles.Dialog.Width(m.dialogWidth()).Render(lipgloss.JoinVertical(lipgloss.Left, parts...))
}

// over puts a dialog on a dimmed screen.
func (m *Model) over(screen, box string) string {
	box = lipgloss.NewStyle().MaxHeight(m.height).Render(box)
	x, y := (m.width-lipgloss.Width(box))/2, (m.height-lipgloss.Height(box))/2
	return lipgloss.NewCompositor(
		lipgloss.NewLayer(m.styles.Backdrop.Render(ansi.Strip(screen))), lipgloss.NewLayer(box).X(max(0, x)).Y(max(0, y)).Z(1),
	).Render()
}

// choiceDialog asks for one of a few options.
type choiceDialog struct {
	title, text string
	options     []string
	at          int
	done        func(i int) tea.Cmd
}

func (d *choiceDialog) update(m *Model, msg tea.Msg) tea.Cmd {
	press, ok := msg.(tea.KeyPressMsg)
	if !ok {
		return nil
	}
	switch {
	case key.Matches(press, m.keys.Cancel):
		m.dialog = nil
	case key.Matches(press, m.keys.Choose):
		m.dialog = nil
		return d.done(d.at)
	case press.String() == "up", press.String() == "k":
		d.at = max(0, d.at-1)
	case press.String() == "down", press.String() == "j":
		d.at = min(len(d.options)-1, d.at+1)
	}
	return nil
}

func (d *choiceDialog) view(m *Model) string {
	var lines []string
	if d.text != "" {
		lines = append(lines, m.styles.Ink.Width(m.inner()).Render(d.text), "")
	}
	for i, option := range d.options {
		pointer, style := "  ", m.styles.Ink
		if i == d.at {
			pointer, style = "> ", m.styles.Bold.Inherit(m.styles.RowOn)
		}
		lines = append(lines, lipgloss.JoinHorizontal(lipgloss.Top, m.styles.Accent.Render(pointer), style.Width(m.inner()-2).Render(option)))
	}
	return m.box(d.title, lipgloss.JoinVertical(lipgloss.Left, lines...), m.keys.Choose, m.keys.Move, m.keys.Cancel)
}

// field is one text field of a form.
type field struct {
	label, value, hint string
	starts             bool // Enter starts work and saves nothing
}

// formDialog asks for texts. Empty ones are not accepted.
type formDialog struct {
	title  string
	fields []field
	inputs []textinput.Model
	at     int
	back   dialog // opens again after esc
	done   func(answers []string) tea.Cmd
}

func (m *Model) ask(title string, fields []field, done func(answers []string) tea.Cmd) tea.Cmd {
	d := &formDialog{title: title, fields: fields, back: m.dialog, done: done}
	for _, f := range fields {
		in := textinput.New()
		in.Prompt, in.Placeholder = "> ", f.hint
		in.SetStyles(m.styles.input)
		in.SetWidth(m.inner() - 3)
		in.SetValue(f.value)
		d.inputs = append(d.inputs, in)
	}
	m.dialog = d
	return d.inputs[0].Focus()
}

func (d *formDialog) update(m *Model, msg tea.Msg) tea.Cmd {
	if press, ok := msg.(tea.KeyPressMsg); ok {
		switch {
		case key.Matches(press, m.keys.Cancel):
			m.dialog = d.back
			return nil
		case key.Matches(press, m.keys.Next):
			return d.move((d.at + 1) % len(d.inputs))
		case key.Matches(press, m.keys.Save):
			return d.enter(m)
		}
	}
	var cmd tea.Cmd
	d.inputs[d.at], cmd = d.inputs[d.at].Update(msg)
	return cmd
}

func (d *formDialog) move(to int) tea.Cmd {
	d.inputs[d.at].Blur()
	d.at = to
	return d.inputs[to].Focus()
}

// enter goes to the first empty field, or finishes.
func (d *formDialog) enter(m *Model) tea.Cmd {
	answers := make([]string, len(d.inputs))
	for i := range d.inputs {
		if answers[i] = strings.TrimSpace(d.inputs[i].Value()); answers[i] == "" {
			return d.move(i)
		}
	}
	m.dialog = nil
	return d.done(answers)
}

func (d *formDialog) view(m *Model) string {
	var lines []string
	for i, in := range d.inputs {
		if d.fields[i].label != "" {
			lines = append(lines, m.styles.Muted.Render(d.fields[i].label))
		}
		lines = append(lines, in.View())
	}
	keys := []key.Binding{m.keys.Save, m.keys.Cancel}
	if d.fields[0].starts {
		keys[0] = m.keys.Start
	}
	if len(d.inputs) > 1 {
		keys = append(keys, m.keys.Next)
	}
	return m.box(d.title, lipgloss.JoinVertical(lipgloss.Left, lines...), keys...)
}

// choice is one line of the genre dialog. An empty name means no genre.
type choice struct {
	name, text string
	isNew      bool
}

// FilterValue is not used, because the picker filters itself.
func (choice) FilterValue() string { return "" }

// choiceDrawer marks what Enter would save, so the marks and the result never differ.
type choiceDrawer struct {
	m *Model
	d *pickerDialog
}

func (choiceDrawer) Height() int                         { return 1 }
func (choiceDrawer) Spacing() int                        { return 0 }
func (choiceDrawer) Update(tea.Msg, *list.Model) tea.Cmd { return nil }

func (c choiceDrawer) Render(w io.Writer, l list.Model, index int, item list.Item) {
	it, ok := item.(choice)
	if !ok {
		return
	}
	s := c.m.styles
	line, pointer, text := s.Row, "  ", s.Ink
	if index == l.Index() {
		line, pointer, text = s.RowOn, "> ", s.Bold
	}
	mark := ""
	saves, _ := c.d.result()
	if c.d.many {
		mark = "[ ] "
		if slices.Contains(saves, it.name) || it.name == "" && len(saves) == 0 {
			mark = "[x] "
		}
	}
	if it.name != "" && !it.isNew {
		text = text.Foreground(c.m.genreColor(it.name))
	}
	left := s.Accent.Inherit(line).Render(pointer + mark)
	note := s.Muted.Inherit(line).Render(c.d.note(c.m, it.name, saves) + " ")
	width := l.Width() - lipgloss.Width(left) - lipgloss.Width(note)
	_, _ = io.WriteString(w, left+text.Inherit(line).Width(width).Render(ansi.Truncate(it.text, width-1, "..."))+note)
}

// pickerDialog chooses genres from the list of the user. The closest ones come first.
type pickerDialog struct {
	title, left    string
	names, closest []string
	chosen         []string // the main genre first
	touched        bool     // the person marked something
	many           bool     // several genres, a new one or none are possible
	search         textinput.Model
	list           list.Model
	done           func(genres []string) tea.Cmd
}

const pickerRows = 10

func newPicker(m *Model, title string, names, now, closest []string, many bool) *pickerDialog {
	d := &pickerDialog{title: title, closest: closest, chosen: slices.Clone(now), many: many, search: textinput.New()}
	for _, name := range slices.Concat(now, closest, names) {
		if !slices.Contains(d.names, name) {
			d.names = append(d.names, name)
		}
	}
	d.search.Prompt, d.search.Placeholder = "/ ", messages.TuiAskTypeGenre(m.words)
	d.search.SetStyles(m.styles.input)
	d.search.SetWidth(m.inner() - 3)
	d.list = newPane(&m.styles, "").list
	d.list.SetDelegate(choiceDrawer{m, d})
	d.list.SetSize(m.inner(), max(3, min(pickerRows, m.height-14)))
	d.filter(m)
	return d
}

// filter shows what fits the typed text, and offers to create what does not exist.
func (d *pickerDialog) filter(m *Model) {
	typed := strings.TrimSpace(d.search.Value())
	var items []list.Item
	for _, name := range genre.Search(typed, d.names) {
		items = append(items, choice{name: name, text: name})
	}
	exists := slices.ContainsFunc(d.names, func(name string) bool { return strings.EqualFold(name, typed) })
	switch {
	case d.many && typed == "":
		items = append(items, choice{text: messages.TuiAskNoGenre(m.words)})
	case d.many && !exists:
		items = append(items, choice{name: typed, text: messages.TuiAskNewGenre(m.words, messages.TuiAskNewGenreParams{Name: typed}), isNew: true})
	}
	at := d.list.Index()
	d.list.SetItems(items)
	d.list.Select(max(0, min(at, len(items)-1)))
}

func (d *pickerDialog) note(m *Model, name string, saves []string) string {
	switch {
	case d.many && len(saves) > 1 && saves[0] == name:
		return messages.TuiAskMain(m.words)
	case len(d.closest) > 0 && d.closest[0] == name:
		return messages.TuiAskClosest(m.words)
	case slices.Contains(d.closest, name):
		return messages.TuiAskNear(m.words)
	default:
		return ""
	}
}

// result is what Enter saves. As long as nothing was marked by hand, that is the genre
// under the pointer, or all current ones while the pointer is on one of them.
func (d *pickerDialog) result() ([]string, bool) {
	c, ok := d.list.SelectedItem().(choice)
	switch {
	case d.touched:
		return d.chosen, true
	case !ok:
		return nil, false
	case c.name == "":
		return nil, true
	case slices.Contains(d.chosen, c.name):
		return d.chosen, true
	default:
		return []string{c.name}, true
	}
}

func (d *pickerDialog) update(m *Model, msg tea.Msg) tea.Cmd {
	press, isKey := msg.(tea.KeyPressMsg)
	switch {
	case isKey && key.Matches(press, m.keys.Cancel):
		m.dialog = nil
	case isKey && key.Matches(press, m.keys.Save):
		genres, ok := d.result()
		if !ok {
			return nil
		}
		m.dialog = nil
		return d.done(genres)
	case isKey && d.many && key.Matches(press, m.keys.Another):
		d.toggle(m)
	case isKey && slices.Contains([]string{"up", "down", "pgup", "pgdown"}, press.String()):
		d.list, _ = d.list.Update(press)
	default:
		before := d.search.Value()
		var cmd tea.Cmd
		if d.search, cmd = d.search.Update(msg); d.search.Value() != before {
			d.list.Select(0)
			d.filter(m)
		}
		return cmd
	}
	return nil
}

// toggle marks or unmarks the genre under the pointer. A search ends, so the next one can be found.
func (d *pickerDialog) toggle(m *Model) {
	c, ok := d.list.SelectedItem().(choice)
	if !ok || c.name == "" {
		return
	}
	d.touched = true
	if i := slices.Index(d.chosen, c.name); i >= 0 {
		d.chosen = slices.Delete(slices.Clone(d.chosen), i, i+1)
	} else {
		d.chosen = append(d.chosen, c.name)
	}
	if c.isNew {
		d.names = append([]string{c.name}, d.names...)
	}
	d.search.Reset()
	d.filter(m)
}

func (d *pickerDialog) view(m *Model) string {
	title := d.title
	if d.left != "" {
		title += m.styles.Muted.Render("  " + d.left)
	}
	lines := []string{d.search.View(), "", d.list.View()}
	keys := []key.Binding{m.keys.Choose, m.keys.Cancel}
	if d.many {
		keys = []key.Binding{m.keys.Save, m.keys.Another, m.keys.Cancel}
		if genres, ok := d.result(); ok {
			text := strings.Join(genres, ", ")
			if text == "" {
				text = messages.TuiAskNoGenre(m.words)
			}
			lines = append(lines, "", m.styles.Good.Width(m.inner()).Render(messages.TuiAskWillSave(m.words, messages.TuiAskWillSaveParams{Genres: text})))
		}
	}
	return m.box(title, lipgloss.JoinVertical(lipgloss.Left, lines...), keys...)
}

// mixDialog shows what Claude picked.
type mixDialog struct {
	name  string
	songs []library.Track
}

func (d *mixDialog) update(m *Model, msg tea.Msg) tea.Cmd {
	press, ok := msg.(tea.KeyPressMsg)
	if !ok {
		return nil
	}
	switch press.String() {
	case "esc", "ctrl+c", "q":
		m.dialog = nil
	case "enter":
		return m.play(d.name, d.songs) // it stays open, so the mix can still be saved
	case "s":
		return m.ask(messages.TuiAskMixName(m.words), []field{{value: d.name}}, func(answers []string) tea.Cmd {
			name := answers[0]
			note := messages.TuiNoteMixSaved(m.words, messages.TuiNoteMixSavedParams{Name: name})
			return m.save(note, func() error { return m.src.SaveMix(m.ctx, name, d.songs) })
		})
	}
	return nil
}

func (d *mixDialog) view(m *Model) string {
	songs := d.songs[:min(len(d.songs), max(3, m.height-12))]
	lines := make([]string, 0, len(songs)+1)
	for _, t := range songs {
		lines = append(lines, ansi.Truncate(tagged(m.songColor(t), m.styles.Ink.Render(t.Title))+"  "+m.styles.Muted.Render(t.Artist), m.inner(), "..."))
	}
	if left := len(d.songs) - len(songs); left > 0 {
		lines = append(lines, m.styles.Muted.Render("+ "+strconv.Itoa(left)))
	}
	save := key.NewBinding(key.WithKeys("s"), key.WithHelp("s", m.keys.Save.Help().Desc))
	return m.box(d.name, lipgloss.JoinVertical(lipgloss.Left, lines...), m.keys.Play, save, m.keys.Cancel)
}

// helpDialog lists the keys of the current tab and those that work everywhere.
type helpDialog struct{}

func (*helpDialog) update(m *Model, msg tea.Msg) tea.Cmd {
	if _, ok := msg.(tea.KeyPressMsg); ok {
		m.dialog = nil
	}
	return nil
}

func (*helpDialog) view(m *Model) string {
	k := m.keys
	return m.box(messages.TuiViewHelpTitle(m.words), m.help.FullHelpView([][]key.Binding{
		m.tabKeys(), {k.Tabs, k.NextTab, k.Move, k.Search, k.Sync, k.Volume, k.Recheck, k.Back, k.Quit},
	}))
}
