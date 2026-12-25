// internal/tui/work.go

package tui

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"strconv"
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/smegg99/m3owsic/internal/genre"
	"github.com/smegg99/m3owsic/internal/library"
	"github.com/smegg99/m3owsic/internal/messages"
)

// task is long work that runs while the interface stays usable.
type task struct {
	label, step string // step is the part that runs now, if it has a name
	done, total int
	steps       chan progressMsg
	stop        context.CancelFunc

	saves  *genre.Proposal   // the genres it writes
	checks []library.TrackID // songs that Claude is asked about again
}

type workFunc func(ctx context.Context, p Progress) (then func() tea.Cmd, err error)

// begin starts a task beside all others, unless one with the same label runs already.
// about can be nil, and says more about the task.
func (m *Model) begin(label string, about func(t *task), work workFunc) tea.Cmd {
	for _, t := range m.tasks {
		if t.label == label {
			m.busy(t)
			return nil
		}
	}
	t, cmd := m.start(label, work)
	if about != nil {
		about(t)
	}
	m.tasks = append(m.tasks, t)
	m.layout()
	return cmd
}

func (m *Model) busy(t *task) {
	m.note, m.noteBad = messages.TuiNoteBusy(m.words, messages.TuiNoteBusyParams{Task: t.label}), true
}

func (m *Model) start(label string, work workFunc) (*task, tea.Cmd) {
	ctx, stop := context.WithCancel(m.ctx)
	t := &task{label: label, steps: make(chan progressMsg, 1), stop: stop}
	m.note, m.earlier = "", ""
	run := func() tea.Msg {
		then, err := work(ctx, func(step string, done, total int) {
			// Only the newest number counts, so an old one that nobody read is replaced.
			select {
			case <-t.steps:
			default:
			}
			t.steps <- progressMsg{t, step, done, total}
		})
		close(t.steps)
		return doneMsg{t, then, err}
	}
	return t, tea.Batch(run, m.follow(t))
}

func (m *Model) progressed(msg progressMsg) tea.Cmd {
	msg.of.step, msg.of.done, msg.of.total = msg.step, msg.done, msg.total
	if msg.of != m.syncing || m.saving > 0 || m.now().Sub(m.asOf) < loadEvery {
		return m.follow(msg.of)
	}
	m.asOf = m.now()
	return tea.Batch(m.follow(msg.of), m.load)
}

func (*Model) follow(t *task) tea.Cmd {
	return func() tea.Msg {
		if step, ok := <-t.steps; ok {
			return step
		}
		return nil
	}
}

func (m *Model) finished(msg doneMsg) tea.Cmd {
	msg.of.stop()
	if msg.of == m.syncing {
		m.syncing = nil
	} else {
		m.tasks = slices.DeleteFunc(m.tasks, func(t *task) bool { return t == msg.of })
	}
	m.layout()
	if m.quitting {
		return m.leave()
	}
	// Several results can come before the person reads the first one.
	if m.note != "" {
		style := m.styles.Good
		if m.noteBad {
			style = m.styles.Bad
		}
		m.earlier, m.note = "   "+style.Render(m.note)+m.earlier, ""
	}
	if msg.err != nil {
		m.fail(msg.err)
		return m.load
	}
	return msg.then()
}

func (m *Model) sync() tea.Cmd {
	if m.syncing != nil {
		m.busy(m.syncing)
		return nil
	}
	t, cmd := m.start(messages.TuiNoteSyncing(m.words), func(ctx context.Context, p Progress) (func() tea.Cmd, error) {
		changes, err := m.src.Sync(ctx, p)
		return func() tea.Cmd {
			if len(changes) == 0 {
				changes = []string{messages.TuiNoteSyncDone(m.words)}
			}
			m.say(strings.Join(changes, ", "))
			return m.load
		}, err
	})
	m.syncing = t
	m.layout()
	return cmd
}

// showResult opens a finished mix or suggestion as soon as nothing else has the keyboard.
func (m *Model) showResult() {
	if len(m.results) > 0 && m.dialog == nil && !m.panes[m.tab].search.Focused() {
		m.dialog, m.results = m.results[0], m.results[1:]
	}
}

// running returns the work that would be lost.
func (m *Model) running() []*task {
	if m.syncing == nil {
		return m.tasks
	}
	return append([]*task{m.syncing}, m.tasks...)
}

// quit asks before anything is lost. A second time it does not wait for anything.
func (m *Model) quit() tea.Cmd {
	if m.quitting {
		return tea.Quit
	}
	if m.unsaved() {
		m.askUnsaved(messages.TuiAskSaveAndQuit(m.words), messages.TuiAskQuitUnsaved(m.words), m.quit)
		return nil
	}
	if slices.ContainsFunc(m.running(), stoppable) {
		text := ""
		if m.syncing != nil {
			text = messages.TuiAskQuitSync(m.words)
		}
		m.dialog = &choiceDialog{
			title: messages.TuiAskQuit(m.words), text: text, options: []string{messages.TuiAskStay(m.words), messages.TuiAskStop(m.words)},
			done: func(i int) tea.Cmd {
				if i == 0 {
					return nil
				}
				for _, t := range m.running() {
					if stoppable(t) {
						t.stop()
					}
				}
				return m.leave()
			},
		}
		return nil
	}
	return m.leave()
}

// stoppable is false for the genres, because saving them takes only a moment.
func stoppable(t *task) bool { return t.saves == nil }

// leave quits as soon as nothing is written anymore.
func (m *Model) leave() tea.Cmd {
	m.quitting = true
	if m.saving > 0 || len(m.running()) > 0 {
		return nil
	}
	return tea.Quit
}

// work is everything that the screen shows as running.
func (m *Model) work() []*task {
	if m.adding > 0 {
		return append(m.running(), &task{label: messages.TuiNoteAdding(m.words)})
	}
	return m.running()
}

// only shows a single task in the header, as much of it as fits.
func (m *Model) only(t *task, width int) string {
	name, bar, count := m.styles.Ink.Render(cmp.Or(t.step, t.label)), m.barOf(t), m.countOf(t)
	for _, text := range []string{name + bar + count, name + count, name} {
		if text = m.spin.View() + " " + text; lipgloss.Width(text) <= width {
			return text
		}
	}
	return m.spin.View()
}

func (m *Model) barOf(t *task) string {
	if t.total == 0 {
		return ""
	}
	return " " + m.bar.ViewAs(float64(t.done)/float64(t.total))
}

func (m *Model) countOf(t *task) string {
	if t.total == 0 {
		return ""
	}
	return m.styles.Muted.Render(fmt.Sprintf(" %d/%d", t.done, t.total))
}

// workHeight is the number of lines that workLines needs. The header has room for one
// task, so a single one needs no lines.
func (m *Model) workHeight() int {
	n := len(m.work())
	if n < 2 {
		return 0
	}
	return min(n, max(3, m.height/5))
}

// workLines shows several tasks below the lists, each one on a line that ends with a break.
func (m *Model) workLines() string {
	work, height := m.work(), m.workHeight()
	if height == 0 {
		return ""
	}
	more := ""
	if len(work) > height {
		more = "   " + m.styles.Muted.Render("+ "+strconv.Itoa(len(work)-height+1)) + "\n"
		work = work[:height-1]
	}
	names, longest := make([]string, len(work)), 0
	for i, t := range work {
		names[i] = ansi.Truncate(cmp.Or(t.step, t.label), max(10, m.width-3-32), "...") // 32 hold a bar and its numbers
		longest = max(longest, lipgloss.Width(names[i]))
	}
	var lines strings.Builder
	for i, t := range work {
		lines.WriteString(" " + m.spin.View() + " " + m.styles.Ink.Width(longest+1).Render(names[i]) + m.barOf(t) + m.countOf(t) + "\n")
	}
	return lines.String() + more
}
