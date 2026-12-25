// internal/tui/app.go

package tui

import (
	"context"
	"errors"
	"image"
	"image/color"
	"maps"
	"strconv"
	"strings"
	"time"

	"charm.land/bubbles/v2/help"
	"charm.land/bubbles/v2/key"
	"charm.land/bubbles/v2/progress"
	"charm.land/bubbles/v2/spinner"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/nicksnyder/go-i18n/v2/i18n"
	"github.com/smegg99/s99term"

	"github.com/smegg99/m3owsic/internal/genre"
	"github.com/smegg99/m3owsic/internal/library"
	"github.com/smegg99/m3owsic/internal/messages"
)

const (
	tabSongs = iota
	tabLists
	tabGenres
	tabTodo
	tabCount
)

const (
	minWidth, minHeight = 60, 16
	wideEnough          = 92 // columns that leave room for the details
	coversKept          = 200
)

// Model is the whole interface.
type Model struct {
	ctx     context.Context //nolint:containedctx // Bubble Tea commands get no context of their own
	src     Source
	words   *i18n.Localizer
	palette s99term.Palette
	now     func() time.Time

	keys   keymap
	styles styles
	help   help.Model
	spin   spinner.Model
	bar    progress.Model

	width, height int
	tab           int
	panes         [tabCount]pane
	dialog        dialog

	cells       tea.ImageSupportMsg // the shape of a cell of this terminal
	genreColors map[string]color.Color
	listColors  map[string]color.Color

	lib    Library
	loaded bool
	scope  *List // the list whose songs are shown, or nil for all
	view   view
	marked map[library.TrackID]bool
	draft  *genre.Proposal // genres that are changed but not saved
	covers map[coverKey]cover
	asked  map[coverKey]bool // covers that were read or are being read
	broken string            // why the library could not be read
	asOf   time.Time         // when the library was read last

	tasks    []*task  // long work that a person started, the oldest first
	syncing  *task    // runs beside them
	results  []dialog // of finished work, that nobody has seen yet
	saving   int      // changes that are on their way to the disk
	adding   int      // playlists among them
	quitting bool
	note     string
	noteBad  bool
	earlier  string // results that came right before the note
}

// New returns the interface for a library.
func New(ctx context.Context, src Source, words *i18n.Localizer, palette s99term.Palette, now func() time.Time) *Model {
	m := &Model{
		ctx: ctx, src: src, words: words, palette: palette, now: now, keys: newKeymap(words), help: help.New(),
		cells: tea.ImageSupportMsg{CellWidth: 10, CellHeight: 20}, // until the terminal tells
		spin:  spinner.New(spinner.WithSpinner(spinner.MiniDot)), marked: map[library.TrackID]bool{}, covers: map[coverKey]cover{}, asked: map[coverKey]bool{},
	}
	for i := range m.panes {
		placeholder := messages.TuiViewSearch(words)
		if i == tabSongs {
			placeholder = messages.TuiViewSearchSongs(words)
		}
		m.panes[i] = newPane(&m.styles, placeholder)
	}
	m.paint(true)
	return m
}

func (m *Model) paint(dark bool) {
	m.styles = newStyles(m.palette, dark)
	m.help.Styles = m.styles.help
	m.spin.Style = m.styles.Accent
	m.bar = progress.New(progress.WithColors(m.styles.barFrom, m.styles.barTo), progress.WithoutPercentage(), progress.WithWidth(20))
	m.bar.EmptyColor = m.styles.barEmpty
	for i := range m.panes {
		m.panes[i].search.SetStyles(m.styles.input)
	}
}

type (
	loadedMsg struct {
		lib Library
		err error
	}
	// coverKey names a song or a playlist.
	coverKey struct {
		song     library.TrackID
		playlist string
	}
	// cover is known when it was read. Not everything has one.
	cover struct {
		image image.Image
		known bool
	}
	coverMsg struct {
		of    coverKey
		image image.Image
	}
	// savedMsg ends a change that a person made. note is shown when it worked, and then
	// runs in any case.
	savedMsg struct {
		note string
		err  error
		then func(err error) tea.Cmd
	}
	// doneMsg ends a task. then runs with the lock of the interface when it worked.
	doneMsg struct {
		of   *task
		then func() tea.Cmd
		err  error
	}
	// playedMsg says that a player ended or did not start.
	playedMsg   struct{ err error }
	progressMsg struct {
		of          *task
		step        string
		done, total int
	}
)

// Init asks for the background color and the shape of a cell, and reads the library.
func (m *Model) Init() tea.Cmd {
	return tea.Batch(tea.RequestBackgroundColor, tea.RequestImageSupport, m.load, m.spin.Tick)
}

// loadEvery is the time between two looks at the library while a sync fills it.
const loadEvery = 3 * time.Second

func (m *Model) load() tea.Msg {
	lib, err := m.src.Load(m.ctx)
	return loadedMsg{lib, err}
}

// Update handles one message.
func (m *Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	var cmd tea.Cmd
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width, m.height = msg.Width, msg.Height
		m.layout()
	case tea.BackgroundColorMsg:
		m.paint(msg.IsDark())
		m.refresh()
	case tea.ImageSupportMsg:
		m.cells = msg
		m.layout()
	case tea.FocusMsg:
		// The background sync can have changed the library in the meantime.
		if m.saving == 0 {
			cmd = m.load
		}
	case loadedMsg:
		m.apply(msg)
	case coverMsg:
		if len(m.covers) >= coversKept {
			clear(m.covers)
			clear(m.asked)
		}
		m.covers[msg.of] = cover{msg.image, true}
	case savedMsg:
		cmd = m.saved(msg)
	case playedMsg:
		if msg.err != nil {
			m.fail(msg.err)
		}
	case arrangedMsg:
		m.arranged(msg)
	case progressMsg:
		cmd = m.progressed(msg)
	case doneMsg:
		cmd = m.finished(msg)
	case spinner.TickMsg:
		m.spin, cmd = m.spin.Update(msg)
	case tea.MouseWheelMsg:
		m.wheel(msg)
	case tea.MouseClickMsg:
		cmd = m.click(msg)
	case tea.KeyPressMsg, tea.PasteMsg:
		cmd = m.input(msg)
	default:
		if m.dialog != nil {
			cmd = m.dialog.update(m, msg) // the cursor of a text field
		}
	}
	m.showResult()
	return m, tea.Batch(cmd, m.wantCover())
}

// input sends keys to the dialog, then to the search field, then to the screen.
func (m *Model) input(msg tea.Msg) tea.Cmd {
	if m.dialog != nil {
		return m.dialog.update(m, msg)
	}
	p := &m.panes[m.tab]
	press, isKey := msg.(tea.KeyPressMsg)
	if p.search.Focused() {
		return m.typeSearch(p, msg, press)
	}
	if !isKey {
		return nil
	}
	m.note, m.earlier = "", ""
	switch {
	case key.Matches(press, m.keys.Quit):
		return m.quit()
	case key.Matches(press, m.keys.Help):
		m.dialog = &helpDialog{}
	case key.Matches(press, m.keys.Tabs):
		m.show(int(press.Code - '1'))
	case key.Matches(press, m.keys.NextTab):
		m.show((m.tab + 1) % tabCount)
	case key.Matches(press, m.keys.PrevTab):
		m.show((m.tab + tabCount - 1) % tabCount)
	case key.Matches(press, m.keys.Search):
		return p.search.Focus()
	case key.Matches(press, m.keys.Sync):
		return m.sync()
	case !m.loaded:
	case key.Matches(press, m.keys.Recheck):
		m.askRecheck()
	case key.Matches(press, m.keys.Volume):
		m.askVolume()
	default:
		if cmd, used := m.act(press); used {
			return cmd
		}
		var cmd tea.Cmd
		p.move(func() { p.list, cmd = p.list.Update(press) })
		return cmd
	}
	return nil
}

// typeSearch filters while a person types. Enter and the arrows go back to the list.
func (m *Model) typeSearch(p *pane, msg tea.Msg, press tea.KeyPressMsg) tea.Cmd {
	switch press.String() {
	case "ctrl+c":
		return m.quit()
	case "esc":
		p.search.Reset()
		p.search.Blur()
	case "enter", "down", "tab":
		p.search.Blur()
	default:
		var cmd tea.Cmd
		p.search, cmd = p.search.Update(msg)
		m.refresh()
		p.first()
		return cmd
	}
	m.refresh()
	return nil
}

// act runs a key that means something on this tab only.
func (m *Model) act(press tea.KeyPressMsg) (cmd tea.Cmd, used bool) {
	switch m.tab {
	case tabSongs:
		return m.songKey(press)
	case tabLists:
		return m.listKey(press)
	case tabGenres:
		return m.genreKey(press)
	default:
		return m.todoKey(press)
	}
}

func (m *Model) show(tab int) {
	m.tab = tab
	m.refresh()
}

func (m *Model) apply(msg loadedMsg) {
	if msg.err != nil {
		m.fail(msg.err)
		m.broken = m.note
		return
	}
	// A change that is still being written would look undone.
	if m.saving > 0 && m.loaded {
		return
	}
	if !m.loaded && msg.lib.ShowLong {
		m.view = viewAll
	}
	m.lib, m.loaded, m.asOf = msg.lib, true, m.now()
	// A sync can bring new playlist covers. The old ones stay visible until then.
	maps.DeleteFunc(m.asked, func(of coverKey, _ bool) bool { return of.playlist != "" })
	if m.scope != nil {
		scope := *m.scope
		m.scope = nil
		for _, l := range m.lib.Lists {
			if l.Kind == scope.Kind && l.Name == scope.Name {
				m.scope = &l
			}
		}
	}
	m.refresh()
}

// refresh builds the rows of every tab again.
func (m *Model) refresh() {
	m.recolor()
	m.panes[tabSongs].show(m.songRows())
	m.panes[tabLists].show(m.listRows())
	m.panes[tabGenres].show(m.genreRows())
	m.panes[tabTodo].show(m.todoRows())
}

func (m *Model) say(text string) { m.note, m.noteBad = text, false }
func (m *Model) fail(err error) {
	if errors.Is(err, context.Canceled) {
		m.say(messages.TuiNoteStopped(m.words))
		return
	}
	m.note, m.noteBad = m.src.Explain(err), true
}

// save writes a change in the background. The screen already shows it.
func (m *Model) save(note string, change func() error) tea.Cmd {
	return m.write(func() (string, error) { return note, change() }, nil)
}

// write is save for a change that knows only afterwards what to say. then can be nil.
func (m *Model) write(change func() (note string, err error), then func(err error) tea.Cmd) tea.Cmd {
	m.saving++
	m.refresh()
	return func() tea.Msg {
		note, err := change()
		return savedMsg{note, err, then}
	}
}

func (m *Model) saved(msg savedMsg) tea.Cmd {
	m.saving--
	var next tea.Cmd
	if msg.then != nil {
		next = msg.then(msg.err)
	}
	if msg.err != nil {
		m.fail(msg.err)
	} else if msg.note != "" {
		m.say(msg.note)
	}
	if m.quitting {
		return m.leave()
	}
	if m.saving > 0 {
		return next
	}
	return tea.Batch(next, m.load)
}

// wantCover loads the cover of the song or playlist whose details are visible.
func (m *Model) wantCover() tea.Cmd {
	of, read := m.pictured()
	if read == nil || !m.wide() || m.asked[of] {
		return nil
	}
	m.asked[of] = true
	return func() tea.Msg {
		// Without a readable cover the details are shown without one.
		picture, _ := read()
		return coverMsg{of, picture}
	}
}

// pictured returns what the selected row has a cover of, and how to read it.
func (m *Model) pictured() (of coverKey, read func() (image.Image, error)) {
	if t, ok := m.focused(); ok {
		return coverKey{song: t.ID}, func() (image.Image, error) { return m.src.Cover(m.ctx, t) }
	}
	if r, ok := m.panes[m.tab].selected(); ok {
		if l, ok := r.value.(List); ok && l.Kind == library.Playlists {
			return coverKey{playlist: l.Name}, func() (image.Image, error) { return m.src.ListCover(m.ctx, l) }
		}
	}
	return of, nil
}

func (m *Model) wide() bool { return m.width >= wideEnough }

// sizes of the parts between the header and the note.
func (m *Model) bodyHeight() int { return m.height - 4 - m.workHeight() }

func (m *Model) detailWidth() int {
	if !m.wide() {
		return 0
	}
	return m.insideWidth() + 4
}

func (m *Model) layout() {
	for i := range m.panes {
		m.panes[i].resize(m.width-m.detailWidth()-2, m.bodyHeight())
	}
}

// View draws the screen.
func (m *Model) View() tea.View {
	content, images := m.render()
	v := tea.NewView(content)
	v.AltScreen, v.ReportFocus, v.MouseMode = true, true, tea.MouseModeCellMotion
	v.WindowTitle, v.Images = "M3owsic", images
	return v
}

func (m *Model) render() (string, []tea.Image) {
	if m.width == 0 {
		return "", nil
	}
	if m.width < minWidth || m.height < minHeight {
		text := messages.TuiViewTooSmall(m.words, messages.TuiViewTooSmallParams{Width: strconv.Itoa(minWidth), Height: strconv.Itoa(minHeight)})
		return m.center(m.styles.Ink.Width(max(1, m.width-2)).Align(lipgloss.Center).Render(text), m.width, m.height), nil
	}
	body, images := m.body()
	screen := lipgloss.NewStyle().Width(m.width).Height(m.height).MaxHeight(m.height).Render(lipgloss.JoinVertical(lipgloss.Left,
		m.header(), "", lipgloss.NewStyle().Height(m.bodyHeight()).MaxHeight(m.bodyHeight()).Render(body), m.workLines()+m.noteLine(), m.footer()))
	if m.dialog == nil {
		return screen, images
	}
	return m.over(screen, m.dialog.view(m)), nil
}

func (*Model) center(text string, width, height int) string {
	return lipgloss.Place(width, height, lipgloss.Center, lipgloss.Center, text)
}

func (m *Model) body() (string, []tea.Image) {
	if !m.loaded && m.broken != "" {
		return m.center(m.styles.Bad.Width(m.width-8).Align(lipgloss.Center).Render(m.broken), m.width, m.bodyHeight()), nil
	}
	if !m.loaded {
		return m.center(m.spin.View()+" "+m.styles.Muted.Render(messages.TuiViewLoading(m.words)), m.width, m.bodyHeight()), nil
	}
	p := &m.panes[m.tab]
	list, left, position := p.list.View(), m.width-m.detailWidth(), m.position(p)
	if len(p.list.Items()) == 0 {
		text := m.empty()
		if p.search.Value() != "" {
			text = messages.TuiViewNoMatch(m.words)
		}
		left = m.width // there are no details to show
		list = m.center(m.styles.Muted.Width(min(56, left-6)).Align(lipgloss.Center).Render(text), left-2, m.bodyHeight()-3)
	}
	pane := lipgloss.NewStyle().Width(left).Padding(0, 1).Render(lipgloss.JoinVertical(lipgloss.Left, m.topLine(p, left-2), "", list, position))
	if left == m.width {
		return pane, nil
	}
	inside := m.insideWidth()
	text, picture := m.detail(inside)
	frame := m.styles.Panel.Width(m.detailWidth()).Height(m.bodyHeight())
	if tone := m.tone(); tone != nil {
		frame = frame.BorderForeground(tone)
	}
	panel := func(text string) string {
		inside := lipgloss.NewStyle().MaxHeight(m.bodyHeight() - 2).Render(text) // the border must stay whole
		return frame.Render(inside)
	}
	if picture.known && picture.image == nil {
		return lipgloss.JoinHorizontal(lipgloss.Top, pane, panel(text)), nil
	}
	columns, rows := m.coverSize()
	// The place stays empty until the cover is read, so the text below does not jump.
	body := lipgloss.JoinHorizontal(lipgloss.Top, pane, panel(strings.Repeat("\n", rows+1)+text))
	if picture.image == nil {
		return body, nil
	}
	return body, []tea.Image{{
		Image: picture.image, X: left + 2 + (inside-columns)/2, Y: 3, Width: columns, Height: rows,
		Fit: tea.FitCover, // a cover is up to half a cell away from its box
	}}
}

// The text beside a cover needs some room, and a cover is not useful when it is huge.
const minInside, maxInside = 30, 44

// insideWidth is the room in the panel. The panel is as wide as the largest cover that
// leaves half of the height to the text.
func (m *Model) insideWidth() int {
	return max(minInside, min(m.width*2/5-4, maxInside, m.columnsFor(m.bodyHeight()/2)))
}

// coverSize returns the cells of a square cover. It fills the panel unless the terminal is low.
func (m *Model) coverSize() (columns, rows int) {
	columns = min(m.insideWidth(), m.columnsFor(m.bodyHeight()/2))
	return columns, max(1, (columns*m.cells.CellWidth+m.cells.CellHeight/2)/m.cells.CellHeight)
}

// columnsFor is how many columns are as wide as some rows are high.
func (m *Model) columnsFor(rows int) int { return rows * m.cells.CellHeight / m.cells.CellWidth }

func (m *Model) header() string {
	var tabs []string
	for i, name := range m.tabNames() {
		style := m.styles.Tab
		if i == m.tab {
			style = m.styles.TabOn
			name = m.styles.Tab.UnsetForeground().Render(style.Render(name))
		} else {
			name = style.Render(name)
		}
		if n := m.tabNumber(i); n > 0 && m.width >= 80 {
			name += m.styles.TabCount.Render(strconv.Itoa(n)) + " "
		}
		tabs = append(tabs, name)
	}
	left := " " + m.styles.Brand.Render("m3owsic") + "  " + strings.Join(tabs, "")
	right := m.state(m.width-lipgloss.Width(left)-2) + " "
	gap := m.width - lipgloss.Width(left) - lipgloss.Width(right)
	if gap < 1 {
		return left
	}
	return left + strings.Repeat(" ", gap) + right
}

func (m *Model) tabNames() []string {
	return []string{messages.TuiTabSongs(m.words), messages.TuiTabLists(m.words), messages.TuiTabGenres(m.words), messages.TuiTabTodo(m.words)}
}

func (m *Model) tabNumber(tab int) int {
	switch tab {
	case tabSongs:
		return len(m.visible(m.lib.Songs))
	case tabLists:
		lists := 0
		for _, l := range m.lib.Lists {
			if l.Kind != library.Genres {
				lists++
			}
		}
		return lists
	case tabGenres:
		return len(m.genres())
	default:
		return m.waiting()
	}
}

// state says what runs now, or when the last sync was.
func (m *Model) state(width int) string {
	switch work := m.work(); {
	case len(work) > 1:
		return m.spin.View() + " " + m.styles.Ink.Render(messages.TuiViewRunning(m.words, messages.TuiViewRunningParams{Count: strconv.Itoa(len(work))}))
	case len(work) == 1:
		return m.only(work[0], width)
	case m.saving > 0:
		return m.only(&task{label: messages.TuiViewSaving(m.words)}, width)
	}
	if !m.loaded {
		return ""
	}
	if m.lib.LastSync.IsZero() {
		return m.styles.Muted.Render(messages.TuiViewNeverSynced(m.words))
	}
	at, layout := m.lib.LastSync.Local(), "15:04"
	if now := m.now().Local(); at.YearDay() != now.YearDay() || at.Year() != now.Year() {
		layout = "2.01 15:04"
	}
	return m.styles.Muted.Render(messages.TuiViewSynced(m.words, messages.TuiViewSyncedParams{Time: at.Format(layout)}))
}

// topLine is the search field, with the list or the selection it works on.
func (m *Model) topLine(p *pane, width int) string {
	note := ""
	switch {
	case m.tab == tabSongs && len(m.marked) > 0:
		note = messages.TuiViewMarked(m.words, messages.TuiViewMarkedParams{Count: strconv.Itoa(len(m.marked))})
	case m.tab == tabSongs && m.scope != nil:
		note = messages.TuiViewInside(m.words, messages.TuiViewInsideParams{Name: m.listName(*m.scope)})
	case m.tab == tabGenres && m.unsaved():
		note = messages.TuiViewUnsaved(m.words)
	}
	if note == "" {
		return p.search.View()
	}
	chip := m.styles.Accent.MaxWidth(width * 2 / 3).Render(note)
	field := p.search
	field.SetWidth(max(1, width-lipgloss.Width(chip)-5))
	return lipgloss.NewStyle().Width(width-lipgloss.Width(chip)).MaxWidth(width-lipgloss.Width(chip)).MaxHeight(1).Render(field.View()) + chip
}

func (m *Model) position(p *pane) string {
	at, total := p.place()
	text := ""
	if total > 0 {
		text = "  " + messages.TuiViewPosition(m.words, messages.TuiViewPositionParams{At: strconv.Itoa(at), Total: strconv.Itoa(total)})
	}
	if m.tab == tabSongs {
		if note := m.viewNote(); note != "" {
			text += "  " + note
		}
	}
	return m.styles.Muted.MaxWidth(m.width - m.detailWidth() - 2).Render(text)
}

func (m *Model) noteLine() string {
	text, style := m.note, m.styles.Good
	if m.noteBad {
		style = m.styles.Bad
	}
	switch {
	case m.quitting:
		text, style = messages.TuiViewQuitting(m.words), m.styles.Muted
	case text == "" && m.saving > 0 && len(m.running()) > 0:
		text, style = messages.TuiViewWaiting(m.words), m.styles.Muted
	}
	text = style.Render(strings.Join(strings.Fields(text), " ")) + m.earlier
	return lipgloss.NewStyle().Padding(0, 1).MaxWidth(m.width).MaxHeight(1).Render(text)
}

func (m *Model) footer() string {
	right := m.help.ShortHelpView([]key.Binding{m.keys.Help, m.keys.Quit})
	rest := m.width - lipgloss.Width(right) - 4
	keys := append(m.tabKeys(), m.keys.Search, m.keys.Sync)
	for len(keys) > 1 && lipgloss.Width(m.help.ShortHelpView(keys)) > rest {
		keys = keys[:len(keys)-1] // the full list is behind the help key
	}
	left := m.help.ShortHelpView(keys)
	return " " + left + strings.Repeat(" ", max(1, m.width-2-lipgloss.Width(left)-lipgloss.Width(right))) + right
}

func (m *Model) tabKeys() []key.Binding {
	switch m.tab {
	case tabSongs:
		return m.songKeys()
	case tabLists:
		return m.listKeys()
	case tabGenres:
		return m.genreKeys()
	default:
		return []key.Binding{m.keys.Decide, m.keys.Recheck, m.keys.Login}
	}
}

func (m *Model) empty() string {
	switch m.tab {
	case tabSongs:
		if len(m.lib.Songs) > 0 {
			return messages.TuiViewNothingHere(m.words)
		}
		return messages.TuiViewNoSongs(m.words)
	case tabLists:
		return messages.TuiViewNoLists(m.words)
	case tabGenres:
		return messages.TuiViewNoGenres(m.words)
	default:
		return messages.TuiViewAllDone(m.words)
	}
}

func (m *Model) wheel(msg tea.MouseWheelMsg) {
	if m.dialog != nil {
		return
	}
	switch p := &m.panes[m.tab]; msg.Button {
	case tea.MouseWheelUp:
		p.move(p.list.CursorUp)
	case tea.MouseWheelDown:
		p.move(p.list.CursorDown)
	}
}

// click selects a tab or a row.
func (m *Model) click(msg tea.MouseClickMsg) tea.Cmd {
	if m.dialog != nil || msg.Button != tea.MouseLeft {
		return nil
	}
	const firstRow = 4 // header, gap, search field, gap
	p := &m.panes[m.tab]
	switch {
	case msg.Y == 0:
		if tab := m.tabAt(msg.X); tab >= 0 {
			m.show(tab)
		}
	case msg.Y == 2:
		return p.search.Focus()
	case msg.Y >= firstRow && msg.X < m.width-m.detailWidth():
		row := p.list.Paginator.Page*p.list.Paginator.PerPage + msg.Y - firstRow
		if msg.Y-firstRow < p.list.Paginator.PerPage && row < len(p.list.Items()) {
			p.search.Blur()
			p.move(func() { p.list.Select(row) })
		}
	}
	return nil
}

func (m *Model) tabAt(x int) int {
	at := 1 + lipgloss.Width(m.styles.Brand.Render("m3owsic")) + 2
	for i, name := range m.tabNames() {
		at += lipgloss.Width(name) + 2
		if n := m.tabNumber(i); n > 0 && m.width >= 80 {
			at += len(strconv.Itoa(n)) + 1
		}
		if x < at {
			return i
		}
	}
	return -1
}
