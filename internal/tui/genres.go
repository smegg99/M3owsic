// internal/tui/genres.go

package tui

import (
	"context"
	"slices"
	"strconv"
	"strings"

	"charm.land/bubbles/v2/key"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"github.com/smegg99/m3owsic/internal/genre"
	"github.com/smegg99/m3owsic/internal/library"
	"github.com/smegg99/m3owsic/internal/messages"
)

// genres returns the list on the screen: the changed one, or the accepted one.
func (m *Model) genres() []library.Genre {
	if m.draft != nil {
		return m.draft.Genres
	}
	return m.lib.Genres
}

// unsaved reports whether the list on the screen still needs a decision.
func (m *Model) unsaved() bool {
	return m.draft != nil && !slices.ContainsFunc(m.tasks, func(t *task) bool { return t.saves == m.draft })
}

// genreSongs returns the songs that have a genre, as the screen shows it.
func (m *Model) genreSongs(name string) (songs []library.Track) {
	for _, t := range m.toHear(m.lib.Songs) {
		if slices.Contains(m.genresOf(t), name) {
			songs = append(songs, t)
		}
	}
	return songs
}

func (m *Model) genreRows() (rows []row) {
	most := 1
	for _, g := range m.genres() {
		most = max(most, len(m.genreSongs(g.Name)))
	}
	for _, g := range m.genres() {
		if !m.panes[tabGenres].matches(g.Name + " " + g.Family + " " + strings.Join(g.Styles, " ")) {
			continue
		}
		songs := len(m.genreSongs(g.Name))
		rows = append(rows, row{
			key: g.Name, main: g.Name, sub: strings.Join(otherStyles(g), ", "), note: strconv.Itoa(songs), noteGood: true,
			tag: m.genreColor(g.Name), bar: []part{{float64(songs) / float64(most), m.genreColor(g.Name)}}, value: g,
		})
	}
	unsorted := List{Kind: library.Genres, Name: library.Unsorted, Songs: m.unsorted()}
	if name := m.listName(unsorted); len(rows) > 0 && len(unsorted.Songs) > 0 && m.panes[tabGenres].matches(name) {
		rows = append(rows, row{
			key: "/", main: name, note: strconv.Itoa(len(unsorted.Songs)), value: unsorted,
			tag: m.styles.rest, bar: []part{{float64(len(unsorted.Songs)) / float64(max(most, len(unsorted.Songs))), m.styles.rest}},
		})
	}
	return rows
}

// genresOf returns the genres of a song, as the screen shows them.
func (m *Model) genresOf(t library.Track) []string {
	if m.draft != nil {
		if proposed, ok := m.draft.Songs[t.ID]; ok {
			return proposed
		}
	}
	return t.Genres
}

func (m *Model) unsorted() (songs []library.Track) {
	for _, t := range m.toHear(m.lib.Songs) {
		if len(m.genresOf(t)) == 0 {
			songs = append(songs, t)
		}
	}
	return songs
}

// otherStyles returns what a genre covers besides itself.
func otherStyles(g library.Genre) []string {
	return slices.DeleteFunc(slices.Clone(g.Styles), func(style string) bool { return strings.EqualFold(style, g.Name) })
}

func (m *Model) genreKeys() []key.Binding {
	k := m.keys
	if len(m.genres()) == 0 {
		return []key.Binding{k.Suggest}
	}
	if m.unsaved() {
		return []key.Binding{k.Save, k.Discard, k.Rename, k.Merge, k.Add, k.Remove}
	}
	return []key.Binding{k.Open, k.Shuffle, k.Suggest, k.Recheck, k.Rename, k.Merge, k.Add, k.Remove}
}

func (m *Model) genreKey(press tea.KeyPressMsg) (tea.Cmd, bool) {
	switch {
	case key.Matches(press, m.keys.Suggest):
		m.dialog = newSuggest(m)
		return nil, true
	case key.Matches(press, m.keys.Save) && m.unsaved():
		return m.acceptGenres(), true
	case key.Matches(press, m.keys.Discard):
		if m.unsaved() {
			m.askUnsaved(messages.TuiAskSaveGenres(m.words), messages.TuiAskDropGenres(m.words), nil)
			return nil, true
		}
		m.panes[tabGenres].search.Reset()
		m.refresh()
		return nil, true
	case len(m.genres()) == 0:
		return nil, false
	case key.Matches(press, m.keys.Add):
		return m.ask(messages.TuiAskAddGenre(m.words), []field{{}}, func(answers []string) tea.Cmd {
			return m.arrange(m.current().Add(answers[0]))
		}), true
	}
	r, ok := m.panes[tabGenres].selected()
	if !ok {
		return nil, false
	}
	l, ok := r.value.(List)
	if !ok {
		g := r.value.(library.Genre)
		l = List{Kind: library.Genres, Name: g.Name, Songs: m.genreSongs(g.Name)}
	}
	switch {
	case key.Matches(press, m.keys.Open):
		m.open(l)
		return nil, true
	case key.Matches(press, m.keys.Shuffle):
		return m.shuffleList(l), true
	case ok: // the songs without a genre are not a genre that can change
		return nil, false
	}
	return m.changeGenre(press, r.value.(library.Genre))
}

// edit changes one genre. It can be gone when the list was read again in the meantime.
func (m *Model) edit(name string, change func(d genre.Draft, i int) genre.Draft) tea.Cmd {
	i := m.genreAt(name)
	if i < 0 {
		return nil
	}
	return m.arrange(change(m.current(), i))
}

func (m *Model) genreAt(name string) int {
	return slices.IndexFunc(m.genres(), func(g library.Genre) bool { return g.Name == name })
}

func (m *Model) changeGenre(press tea.KeyPressMsg, g library.Genre) (tea.Cmd, bool) {
	name := g.Name
	switch {
	case key.Matches(press, m.keys.Rename):
		return m.ask(messages.TuiAskRename(m.words, messages.TuiAskRenameParams{Name: name}), []field{{value: name}}, func(answers []string) tea.Cmd {
			return m.edit(name, func(d genre.Draft, i int) genre.Draft { return d.Rename(i, answers[0]) })
		}), true
	case key.Matches(press, m.keys.Merge) && len(m.genres()) > 1:
		return m.mergeGenre(g), true
	case key.Matches(press, m.keys.Remove):
		return m.edit(name, genre.Draft.Remove), true
	}
	return nil, false
}

func (m *Model) mergeGenre(from library.Genre) tea.Cmd {
	others := slices.DeleteFunc(slices.Clone(m.genres()), func(g library.Genre) bool { return g.Name == from.Name })
	closest := genre.Closest(append([]string{from.Name}, from.Styles...), others)
	title := messages.TuiAskMerge(m.words, messages.TuiAskMergeParams{Genre: from.Name})
	d := newPicker(m, title, genre.Choices(others, nil), nil, closest, false)
	d.done = func(chosen []string) tea.Cmd {
		return m.edit(from.Name, func(d genre.Draft, i int) genre.Draft {
			if into := m.genreAt(chosen[0]); into >= 0 {
				return d.Merge(i, into)
			}
			return d
		})
	}
	m.dialog = d
	return d.search.Focus()
}

func (m *Model) current() genre.Draft {
	if m.draft != nil {
		return m.draft.Draft
	}
	return genre.Draft{Genres: m.lib.Genres}
}

type arrangedMsg struct {
	draft    *genre.Proposal // what the answer belongs to
	proposal genre.Proposal
	err      error
}

// arrange shows a changed list at once and finds out which songs belong where.
func (m *Model) arrange(d genre.Draft) tea.Cmd {
	if slices.EqualFunc(d.Genres, m.genres(), func(a, b library.Genre) bool { return a.Name == b.Name }) {
		return nil
	}
	shown := &genre.Proposal{Draft: d}
	if m.draft != nil {
		shown.Songs = m.draft.Songs
	}
	m.draft = shown
	m.refresh()
	return func() tea.Msg {
		p, err := m.src.Arrange(m.ctx, d)
		return arrangedMsg{shown, p, err}
	}
}

func (m *Model) arranged(msg arrangedMsg) {
	if msg.err != nil {
		m.fail(msg.err)
		return
	}
	if m.draft == msg.draft { // otherwise a newer change waits for its own answer

		m.draft = &msg.proposal
		m.refresh()
	}
}

func (m *Model) suggestTask(model string, o genre.GroupOptions) tea.Cmd {
	return m.begin(messages.TuiNoteSuggesting(m.words), nil, func(ctx context.Context, p Progress) (func() tea.Cmd, error) {
		proposal, err := m.src.Suggest(ctx, model, o, p)
		return func() tea.Cmd {
			m.draft = &proposal
			m.refresh()
			m.results = append(m.results, m.suggested(m.draft))
			return m.load // the new descriptions
		}, err
	})
}

// suggested asks what happens with genres that Claude was paid for. Nobody has to know
// that they are not saved yet.
func (m *Model) suggested(draft *genre.Proposal) dialog {
	w, names := m.words, make([]string, len(draft.Genres))
	for i, g := range draft.Genres {
		names[i] = g.Name
	}
	options := []string{messages.TuiAskSaveGenres(w), messages.TuiAskSeeGenres(w)}
	if len(m.lib.Genres) > 0 {
		options = append(options, messages.TuiAskOldGenres(w))
	}
	return &choiceDialog{
		title: messages.TuiAskSuggested(w, messages.TuiAskSuggestedParams{Count: strconv.Itoa(len(names))}),
		text:  strings.Join(names, ", "), options: options,
		done: func(i int) tea.Cmd {
			switch i {
			case 0:
				return m.acceptGenres()
			case 1:
				m.show(tabGenres)
			default:
				m.dropGenres()
			}
			return nil
		},
	}
}

// askUnsaved asks before changed genres are lost. then can be nil and runs after both answers.
func (m *Model) askUnsaved(save, drop string, then func() tea.Cmd) {
	m.dialog = &choiceDialog{
		title: messages.TuiAskUnsaved(m.words), text: messages.TuiAskUnsavedText(m.words), options: []string{save, drop},
		done: func(i int) (cmd tea.Cmd) {
			if i == 0 {
				cmd = m.acceptGenres()
			} else {
				m.dropGenres()
			}
			if then != nil {
				cmd = tea.Batch(cmd, then())
			}
			return cmd
		},
	}
}

func (m *Model) dropGenres() {
	m.draft = nil
	m.refresh()
}

func (m *Model) acceptGenres() tea.Cmd {
	draft := m.draft
	return m.begin(messages.TuiNoteAccepting(m.words), func(t *task) { t.saves = draft }, func(ctx context.Context, p Progress) (func() tea.Cmd, error) {
		err := m.src.AcceptGenres(ctx, *draft, p)
		return func() tea.Cmd {
			if m.draft == draft { // changes made since then are still a draft
				m.draft, m.lib.Genres = nil, draft.Genres
			}
			m.refresh()
			m.say(messages.TuiNoteListSaved(m.words))
			return m.load
		}, err
	})
}

func (m *Model) genreDetail(g library.Genre, width int) string {
	songs := m.genreSongs(g.Name)
	facts := m.listFacts(songs)
	if styles := otherStyles(g); len(styles) > 0 {
		facts = append(facts, [2]string{messages.TuiListCovers(m.words), strings.Join(styles, ", ")})
	}
	title := m.chip(g.Name, true)
	if g.Family != "" {
		title += m.styles.Muted.Render("  " + g.Family)
	}
	text := m.facts(facts, width)
	moods := m.spread(messages.TuiSongMood(m.words), m.moodsOf(songs), max(1, len(songs)), width, m.mood)
	parts := append([]string{title, "", text, ""}, moods...)
	return lipgloss.JoinVertical(lipgloss.Left, append(parts, m.sample(songs, width, lipgloss.Height(text)+3+len(moods)))...)
}
