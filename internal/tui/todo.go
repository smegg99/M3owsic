// internal/tui/todo.go

package tui

import (
	"context"
	"image/color"
	"slices"

	"charm.land/bubbles/v2/key"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"github.com/smegg99/m3owsic/internal/library"
	"github.com/smegg99/m3owsic/internal/messages"
)

type jobKind int

const (
	jobStart jobKind = iota
	jobProblem
	jobLogin // a problem that signing in solves
	jobGenre
	jobPair
	jobMissing
)

// job is one thing that waits for a person.
type job struct {
	kind jobKind
	song library.Track
	pair Pair
	text string
}

func (m *Model) jobs() (jobs []job) {
	if len(m.lib.Genres) == 0 && len(m.lib.Songs) > 0 && m.draft == nil {
		jobs = append(jobs, job{kind: jobStart, text: messages.TuiTodoStartTitle(m.words)})
	}
	for _, p := range m.lib.Problems {
		if p.Login {
			jobs = append(jobs, job{kind: jobLogin, text: messages.TuiTodoLoginTitle(m.words)})
		} else {
			jobs = append(jobs, job{kind: jobProblem, text: p.Text})
		}
	}
	for _, t := range library.NeedReview(m.lib.Songs) {
		jobs = append(jobs, job{kind: jobGenre, song: t, text: songName(t)})
	}
	for _, p := range m.lib.Pairs {
		jobs = append(jobs, job{kind: jobPair, pair: p, text: songName(p.A)})
	}
	for _, title := range m.lib.Missing {
		jobs = append(jobs, job{kind: jobMissing, text: title})
	}
	return jobs
}

// waiting counts what a person can do something about.
func (m *Model) waiting() (n int) {
	for _, j := range m.jobs() {
		if j.kind != jobMissing {
			n++
		}
	}
	return n
}

func (m *Model) todoRows() (rows []row) {
	notes := map[jobKind]string{
		jobStart: messages.TuiTodoStart(m.words), jobProblem: messages.TuiTodoProblem(m.words), jobLogin: messages.TuiTodoLogin(m.words),
		jobGenre: messages.TuiTodoGenre(m.words),
		jobPair:  messages.TuiTodoPair(m.words), jobMissing: messages.TuiTodoMissing(m.words),
	}
	colors := map[jobKind]color.Color{
		jobStart: m.styles.tags[pink], jobProblem: m.styles.tags[red], jobLogin: m.styles.tags[red],
		jobGenre: m.styles.tags[amber], jobPair: m.styles.tags[sky],
	}
	for _, j := range m.jobs() {
		if m.panes[tabTodo].matches(j.text + " " + notes[j.kind]) {
			rows = append(rows, row{
				key: notes[j.kind] + "/" + j.text + j.song.ID.String() + j.pair.B.ID.String(), main: j.text, note: notes[j.kind],
				noteColor: colors[j.kind], value: j,
			})
		}
	}
	return rows
}

func (m *Model) todoKey(press tea.KeyPressMsg) (tea.Cmd, bool) {
	if key.Matches(press, m.keys.Login) {
		m.askBrowser()
		return nil, true
	}
	r, ok := m.panes[tabTodo].selected()
	if !ok || !key.Matches(press, m.keys.Decide, m.keys.Genre) {
		return nil, false
	}
	switch j := r.value.(job); j.kind {
	case jobStart:
		m.show(tabGenres)
		m.dialog = newSuggest(m)
	case jobGenre:
		return m.pickGenre([]library.Track{j.song}, true), true
	case jobLogin:
		m.askBrowser()
	case jobPair:
		m.askPair(j.pair)
	case jobProblem, jobMissing:
		return nil, false
	}
	return nil, true
}

// askBrowser lets a person choose where they are signed in to YouTube, and syncs.
func (m *Model) askBrowser() {
	found := m.src.Browsers()
	if len(found) == 0 {
		m.note, m.noteBad = messages.TuiAskNoBrowser(m.words), true
		return
	}
	found = found[:min(len(found), max(1, m.height-14))] // the ones used last
	names := make([]string, len(found))
	for i, b := range found {
		names[i] = b.Name
	}
	m.dialog = &choiceDialog{
		title: messages.TuiAskBrowser(m.words), text: messages.TuiAskBrowserText(m.words), options: names,
		done: func(i int) tea.Cmd {
			return m.begin(messages.TuiNoteSigningIn(m.words), nil, func(ctx context.Context, _ Progress) (func() tea.Cmd, error) {
				err := m.src.SignIn(ctx, found[i])
				return func() tea.Cmd {
					m.lib.Problems = slices.DeleteFunc(slices.Clone(m.lib.Problems), func(p Problem) bool { return p.Login })
					m.refresh()
					if m.syncing != nil {
						return nil
					}
					cmd := m.sync()
					m.say(messages.TuiNoteSignedIn(m.words, messages.TuiNoteSignedInParams{Browser: found[i].Name}))
					return cmd
				}, err
			})
		},
	}
}

func (m *Model) askPair(p Pair) {
	m.dialog = &choiceDialog{
		title: messages.TuiAskPair(m.words), text: songName(p.A) + "\n" + songName(p.B),
		options: []string{messages.TuiAskSame(m.words), messages.TuiAskDifferent(m.words)},
		done: func(i int) tea.Cmd {
			m.lib.Pairs = without(m.lib.Pairs, p)
			return m.save("", func() error { return m.src.Resolve(m.ctx, p, i == 0) })
		},
	}
}

func without(pairs []Pair, gone Pair) (left []Pair) {
	for _, p := range pairs {
		if p.A.ID != gone.A.ID || p.B.ID != gone.B.ID {
			left = append(left, p)
		}
	}
	return left
}

func (m *Model) jobDetail(j job, width int) string {
	title := m.styles.Bold.Width(width).Render(j.text)
	hint := func(text string) string {
		return lipgloss.JoinVertical(lipgloss.Left, title, "", m.styles.Muted.Width(width).Render(text))
	}
	switch j.kind {
	case jobStart:
		return hint(messages.TuiTodoStartText(m.words))
	case jobGenre:
		return lipgloss.JoinVertical(lipgloss.Left, m.songDetail(j.song, width), "", m.styles.Muted.Width(width).Render(messages.TuiTodoGenreText(m.words)))
	case jobPair:
		return lipgloss.JoinVertical(lipgloss.Left, m.songDetail(j.pair.A, width), "", m.songDetail(j.pair.B, width), "",
			m.styles.Muted.Width(width).Render(messages.TuiTodoPairText(m.words)))
	case jobLogin:
		return hint(messages.TuiTodoLoginText(m.words))
	case jobMissing:
		return hint(messages.TuiTodoMissingText(m.words))
	default:
		return title
	}
}
