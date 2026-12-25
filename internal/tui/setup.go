// internal/tui/setup.go

package tui

import (
	"context"
	"fmt"
	"slices"
	"strconv"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/smegg99/m3owsic/internal/ask"
	"github.com/smegg99/m3owsic/internal/library"
	"github.com/smegg99/m3owsic/internal/messages"
)

// setting is one line of a setupDialog, with the value that is chosen now.
type setting struct {
	label  string
	values []string
	at     int
}

// setupDialog prepares paid questions to Claude and shows their price.
type setupDialog struct {
	title    string
	settings []setting
	at       int
	price    func(d *setupDialog) string
	start    func(d *setupDialog) tea.Cmd
}

var (
	genreCounts  = []int{0, 6, 8, 10, 12, 15, 20, 25, 30, 40, 60}
	genreDetails = []string{"broad", "balanced", "specific"}
)

// models is the setting for the Claude model.
func (m *Model) models(at int) setting {
	w := m.words
	return setting{
		messages.TuiAskModel(w),
		[]string{messages.TuiAskHaiku(w), messages.TuiAskSonnet(w), messages.TuiAskOpus(w), messages.TuiAskFable(w)},
		min(at, len(ask.Models)-1),
	}
}

// ownModel is the place of the model from the config, or of Sonnet.
func (m *Model) ownModel() int {
	if i := slices.IndexFunc(ask.Models, func(known ask.Model) bool { return known.ID == m.lib.Model }); i >= 0 {
		return i
	}
	return 1
}

// toAsk counts the songs that a model knows more about than the one before it.
func (m *Model) toAsk(model string, songs []library.Track) (n int) {
	for _, t := range songs {
		if ask.Better(model, m.lib.Models[t.ID]) {
			n++
		}
	}
	return n
}

func newSuggest(m *Model) *setupDialog {
	w := m.words
	count := setting{label: messages.TuiAskCount(w)}
	for i, n := range genreCounts {
		if n == 0 {
			count.values = append(count.values, messages.TuiAskAutomatic(w))
		} else {
			count.values = append(count.values, strconv.Itoa(n))
		}
		if n <= m.lib.Suggest.Count {
			count.at = i
		}
	}
	detail := setting{
		messages.TuiAskDetail(w),
		[]string{messages.TuiAskBroad(w), messages.TuiAskBalanced(w), messages.TuiAskSpecific(w)},
		max(0, slices.Index(genreDetails, m.lib.Suggest.Detail)),
	}
	return &setupDialog{
		title: messages.TuiAskSuggest(w), settings: []setting{m.models(m.ownModel()), count, detail},
		price: func(d *setupDialog) string {
			model := ask.Models[d.settings[0].at].ID
			songs := m.toAsk(model, m.lib.Songs)
			cost, _ := ask.SweepPrice(model, songs, len(m.lib.Songs))
			if songs == 0 {
				return messages.TuiAskPriceNone(w, messages.TuiAskPriceNoneParams{Price: dollars(cost)})
			}
			return messages.TuiAskPrice(w, messages.TuiAskPriceParams{Price: dollars(cost), Count: strconv.Itoa(songs)})
		},
		start: func(d *setupDialog) tea.Cmd {
			o := m.lib.Suggest
			o.Count, o.Detail = genreCounts[d.settings[1].at], genreDetails[d.settings[2].at]
			return m.suggestTask(ask.Models[d.settings[0].at].ID, o)
		},
	}
}

func dollars(price float64) string { return fmt.Sprintf("%.2f", max(price, 0.01)) }

// group is songs that can be checked together.
type group struct {
	name  string
	songs []library.Track
}

// groups returns what is selected now, the uncertain songs and all songs. A genre that a
// person chose never changes, so those songs are left out, and so are those that Claude
// is asked about right now, and empty groups.
func (m *Model) groups() (groups []group) {
	named := func(l List) group { return group{m.listName(l), l.Songs} }
	var here group
	switch {
	case m.tab == tabSongs && len(m.marked) > 0:
		here = group{messages.TuiAskSelected(m.words), slices.DeleteFunc(slices.Clone(m.lib.Songs), func(t library.Track) bool { return !m.marked[t.ID] })}
	case m.tab == tabSongs && m.scope != nil:
		here = named(*m.scope)
	case m.tab == tabLists || m.tab == tabGenres:
		r, _ := m.panes[m.tab].selected()
		switch v := r.value.(type) {
		case List:
			here = named(v)
		case library.Genre:
			here = group{v.Name, m.genreSongs(v.Name)}
		}
	}
	for _, g := range []group{here, {messages.TuiAskUncertain(m.words), library.NeedReview(m.lib.Songs)}, {messages.TuiAskAllSongs(m.words), m.lib.Songs}} {
		g.songs = slices.DeleteFunc(slices.Clone(g.songs), func(t library.Track) bool {
			return t.GenreState == library.GenreByPerson || t.State != library.Active || m.checked(t.ID)
		})
		if len(g.songs) > 0 {
			groups = append(groups, g)
		}
	}
	return groups
}

// checked reports whether Claude is asked about a song again right now.
func (m *Model) checked(song library.TrackID) bool {
	return slices.ContainsFunc(m.tasks, func(t *task) bool { return slices.Contains(t.checks, song) })
}

// askRecheck lets a better model look at songs again. The list of genres stays.
func (m *Model) askRecheck() {
	w, groups := m.words, m.groups()
	checking := slices.IndexFunc(m.tasks, func(t *task) bool { return t.checks != nil })
	switch {
	case len(m.lib.Genres) == 0:
		m.note, m.noteBad = messages.TuiNoteNoGenres(w), true
		return
	case len(groups) == 0 && checking >= 0:
		m.busy(m.tasks[checking])
		return
	case len(groups) == 0:
		m.note, m.noteBad = messages.TuiNoteAllChosen(w), true
		return
	}
	songs := setting{label: messages.TuiAskWhich(w)}
	for _, g := range groups {
		count := strconv.Itoa(len(g.songs))
		songs.values = append(songs.values, ansi.Truncate(g.name, max(8, m.inner()-labelWidth-8-len(count)), "...")+": "+count)
	}
	m.dialog = &setupDialog{
		title: messages.TuiAskRecheck(w), settings: []setting{songs, m.models(m.ownModel() + 1)},
		price: func(d *setupDialog) string {
			model := ask.Models[d.settings[1].at].ID
			n := m.toAsk(model, groups[d.settings[0].at].songs)
			if n == 0 {
				return messages.TuiAskRecheckNone(w)
			}
			cost, _ := ask.Price(model, n)
			return messages.TuiAskRecheckPrice(w, messages.TuiAskRecheckPriceParams{Price: dollars(cost), Count: strconv.Itoa(n)})
		},
		start: func(d *setupDialog) tea.Cmd {
			chosen := groups[d.settings[0].at]
			return m.recheckTask(ask.Models[d.settings[1].at].ID, chosen.name, chosen.songs)
		},
	}
}

func (m *Model) recheckTask(model, name string, songs []library.Track) tea.Cmd {
	label := messages.TuiNoteRechecking(m.words, messages.TuiNoteRecheckingParams{Name: name})
	return m.begin(label, func(t *task) { t.checks = ids(songs) }, func(ctx context.Context, p Progress) (func() tea.Cmd, error) {
		moved, err := m.src.Recheck(ctx, model, ids(songs), p)
		return func() tea.Cmd {
			m.say(messages.TuiNoteRechecked(m.words, messages.TuiNoteRecheckedParams{Count: strconv.Itoa(len(songs)), Moved: strconv.Itoa(moved)}))
			return m.load
		}, err
	})
}

func (d *setupDialog) update(m *Model, msg tea.Msg) tea.Cmd {
	press, ok := msg.(tea.KeyPressMsg)
	if !ok {
		return nil
	}
	turn := func(by int) {
		s := &d.settings[d.at]
		s.at = max(0, min(s.at+by, len(s.values)-1))
	}
	switch press.String() {
	case "esc", "ctrl+c":
		m.dialog = nil
	case "enter":
		m.dialog = nil
		return d.start(d)
	case "up", "k":
		d.at = max(0, d.at-1)
	case "down", "j", "tab":
		d.at = min(len(d.settings)-1, d.at+1)
	case "left", "h":
		turn(-1)
	case "right", "l", "space":
		turn(1)
	}
	return nil
}

const labelWidth = 18

func (d *setupDialog) view(m *Model) string {
	var lines []string
	for i, s := range d.settings {
		pointer, style := "  ", m.styles.Ink
		if i == d.at {
			pointer, style = "> ", m.styles.Bold.Inherit(m.styles.RowOn)
		}
		arrow := func(shown bool, text string) string {
			if !shown || i != d.at {
				return "  "
			}
			return m.styles.Accent.Render(text)
		}
		lines = append(lines, m.styles.Accent.Render(pointer)+m.styles.Label.Width(labelWidth).Render(s.label)+
			arrow(s.at > 0, "< ")+style.Render(s.values[s.at])+arrow(s.at < len(s.values)-1, " >"))
	}
	lines = append(lines, "", m.styles.Good.Width(m.inner()).Render(d.price(d)))
	return m.box(d.title, lipgloss.JoinVertical(lipgloss.Left, lines...), m.keys.Start, m.keys.Change, m.keys.Cancel)
}
