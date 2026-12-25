// internal/tui/lists.go

package tui

import (
	"context"
	"fmt"
	"strconv"
	"time"

	"charm.land/bubbles/v2/key"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"github.com/smegg99/m3owsic/internal/library"
	"github.com/smegg99/m3owsic/internal/messages"
)

// listName translates the lists that M3owsic makes itself.
func (m *Model) listName(l List) string {
	switch {
	case l.Kind == Trash:
		return messages.TuiListTrash(m.words)
	case l.Kind == library.Genres && l.Name == library.Unsorted:
		return messages.TuiListUnsorted(m.words)
	default:
		return l.Name
	}
}

// listRows shows what the user made under headings. Genres have a tab of their own.
func (m *Model) listRows() (rows []row) {
	for _, group := range []struct{ kind, heading string }{
		{library.Playlists, messages.TuiListYourPlaylists(m.words)},
		{library.Mixes, messages.TuiListMixes(m.words)},
		{Trash, messages.TuiListOther(m.words)},
	} {
		var inside []row
		for _, l := range m.lib.Lists {
			if name := m.listName(l); l.Kind == group.kind && m.panes[tabLists].matches(name) {
				r := row{key: l.Kind + "/" + l.Name, main: name, note: progressOf(l), noteGood: l.Kind != Trash, value: l}
				if l.Kind != Trash {
					r.tag, r.bar = m.listColor(l), m.shares(m.mainGenres(l.Songs), max(1, len(l.Songs)))
				}
				inside = append(inside, r)
			}
		}
		if len(inside) == 0 {
			continue
		}
		if len(rows) > 0 {
			rows = append(rows, row{heading: true})
		}
		rows = append(append(rows, row{heading: true, main: group.heading}), inside...)
	}
	return rows
}

// progressOf is the number of songs, and of how many while some are not downloaded yet.
func progressOf(l List) string {
	if l.Waiting == 0 {
		return strconv.Itoa(len(l.Songs))
	}
	return fmt.Sprintf("%d/%d", len(l.Songs), len(l.Songs)+l.Waiting)
}

func (m *Model) listKeys() []key.Binding {
	k := m.keys
	return []key.Binding{k.Open, k.Shuffle, k.Mix, k.Add, k.Rename, k.Remove, k.Export}
}

func (m *Model) listKey(press tea.KeyPressMsg) (tea.Cmd, bool) {
	switch {
	case key.Matches(press, m.keys.Mix):
		return m.ask(messages.TuiAskMix(m.words), []field{{hint: messages.TuiAskMixHint(m.words), starts: true}},
			func(answers []string) tea.Cmd { return m.mixTask(answers[0]) }), true
	case key.Matches(press, m.keys.Add):
		return m.askPlaylist(""), true
	case key.Matches(press, m.keys.Export):
		m.export()
		return nil, true
	case key.Matches(press, m.keys.Back):
		m.panes[tabLists].search.Reset()
		m.refresh()
		return nil, true
	}
	r, ok := m.panes[tabLists].selected()
	if !ok {
		return nil, false
	}
	l := r.value.(List)
	switch {
	case key.Matches(press, m.keys.Open):
		m.open(l)
	case key.Matches(press, m.keys.Shuffle) && l.Kind != Trash:
		return m.shuffleList(l), true
	case key.Matches(press, m.keys.Rename) && !l.Fixed:
		return m.renameList(l), true
	case key.Matches(press, m.keys.Remove) && !l.Fixed:
		m.removeList(l)
	default:
		return nil, false
	}
	return nil, true
}

// open shows the songs of a list in the first tab.
func (m *Model) open(l List) {
	m.scope = &l
	clear(m.marked)
	m.panes[tabSongs].search.Reset()
	m.show(tabSongs)
	m.panes[tabSongs].first()
}

func (m *Model) addPlaylist(link string) tea.Cmd {
	m.adding++
	m.layout()
	return m.write(func() (string, error) {
		name, songs, err := m.src.AddPlaylist(m.ctx, link)
		return messages.TuiNoteAdded(m.words, messages.TuiNoteAddedParams{Name: name, Count: strconv.Itoa(songs)}), err
	}, func(err error) tea.Cmd {
		m.adding--
		m.layout()
		switch {
		case m.quitting:
			return nil
		case err != nil && m.dialog == nil:
			return m.askPlaylist(link)
		case err == nil && m.syncing == nil:
			return m.sync()
		default:
			return nil
		}
	})
}

// askPlaylist asks for a link. One that did not work is still there.
func (m *Model) askPlaylist(link string) tea.Cmd {
	return m.ask(messages.TuiAskAddPlaylist(m.words), []field{{value: link, hint: messages.TuiAskAddPlaylistHint(m.words)}},
		func(answers []string) tea.Cmd { return m.addPlaylist(answers[0]) })
}

func (m *Model) renameList(l List) tea.Cmd {
	title := messages.TuiAskRename(m.words, messages.TuiAskRenameParams{Name: l.Name})
	return m.ask(title, []field{{value: l.Name}}, func(answers []string) tea.Cmd {
		name := answers[0]
		if name == l.Name {
			return nil
		}
		note := messages.TuiNoteRenamed(m.words, messages.TuiNoteRenamedParams{Old: l.Name, Name: name})
		return m.write(func() (string, error) { return note, m.src.RenameList(m.ctx, l, name) }, nil)
	})
}

func (m *Model) removeList(l List) {
	songs, size := m.onlyIn(l)
	m.dialog = &choiceDialog{
		title: messages.TuiAskRemoveList(m.words, messages.TuiAskRemoveListParams{Name: l.Name}),
		text: messages.TuiAskRemoveListText(m.words, messages.TuiAskRemoveListTextParams{
			Count: strconv.Itoa(songs), Size: strconv.FormatInt((size+500_000)/1_000_000, 10),
		}),
		options: []string{messages.TuiAskKeepSongs(m.words), messages.TuiAskTrashSongs(m.words), messages.TuiAskDeleteSongs(m.words)},
		done: func(i int) tea.Cmd {
			return m.write(func() (string, error) {
				fate := []library.Fate{library.KeepSongs, library.TrashSongs, library.DeleteSongs}[i]
				gone, err := m.src.RemoveList(m.ctx, l, fate)
				if gone > 0 {
					return messages.TuiNoteRemovedSongs(m.words, messages.TuiNoteRemovedSongsParams{Name: l.Name, Count: strconv.Itoa(gone)}), err
				}
				return messages.TuiNoteRemoved(m.words, messages.TuiNoteRemovedParams{Name: l.Name}), err
			}, nil)
		},
	}
}

// onlyIn counts the songs that no other playlist or mix has, and their bytes.
func (m *Model) onlyIn(l List) (songs int, size int64) {
	used := map[library.TrackID]bool{}
	for _, other := range m.lib.Lists {
		if other.Kind != library.Playlists && other.Kind != library.Mixes || other.Kind == l.Kind && other.Name == l.Name {
			continue
		}
		for _, t := range other.Songs {
			used[t.ID] = true
		}
	}
	for _, t := range l.Songs {
		if !used[t.ID] {
			used[t.ID] = true
			songs++
			size += t.Size
		}
	}
	return songs, size
}

func (m *Model) export() {
	if len(m.lib.Targets) == 0 {
		m.note, m.noteBad = messages.TuiAskNoTargets(m.words, messages.TuiAskNoTargetsParams{Path: m.lib.Config}), true
		return
	}
	m.dialog = &choiceDialog{title: messages.TuiAskExport(m.words), options: m.lib.Targets, done: func(i int) tea.Cmd {
		target := m.lib.Targets[i]
		return m.begin(messages.TuiNoteExporting(m.words, messages.TuiNoteExportingParams{Name: target}), nil, func(ctx context.Context, p Progress) (func() tea.Cmd, error) {
			copied, left, err := m.src.Export(ctx, target, p)
			return func() tea.Cmd {
				m.say(messages.TuiNoteExported(m.words, messages.TuiNoteExportedParams{
					Name: target, Count: strconv.Itoa(copied), Left: strconv.Itoa(left),
				}))
				return nil
			}, err
		})
	}}
}

func (m *Model) listDetail(l List, width int) string {
	facts := m.listFacts(l.Songs)
	if l.Waiting > 0 {
		facts = append(facts, [2]string{messages.TuiListWaiting(m.words), strconv.Itoa(l.Waiting)})
	}
	title := m.styles.Bold
	if c := m.listColor(l); c != nil {
		title = title.Foreground(c)
	}
	parts := []string{title.Width(width).Render(m.listName(l)), "", m.facts(facts, width), ""}
	used := 3 + len(facts)
	if l.Kind != Trash {
		genres := m.spread(messages.TuiListGenres(m.words), m.mainGenres(l.Songs), len(l.Songs), width, func(name string) string { return name })
		parts = append(parts, genres...)
		used += len(genres)
	}
	return lipgloss.JoinVertical(lipgloss.Left, append(parts, m.sample(l.Songs, width, used))...)
}

func (m *Model) listFacts(songs []library.Track) [][2]string {
	var length time.Duration
	for _, t := range songs {
		length += t.Duration
	}
	minutes := int(length.Minutes())
	facts := [][2]string{
		{messages.TuiListSongs(m.words), strconv.Itoa(len(songs))},
		{messages.TuiListLength(m.words), messages.TuiListHours(m.words, messages.TuiListHoursParams{
			Hours: strconv.Itoa(minutes / 60), Minutes: strconv.Itoa(minutes % 60),
		})},
	}
	if long := len(songs) - len(library.OnlySongs(songs)); long > 0 {
		facts = append(facts, [2]string{messages.TuiListLong(m.words), strconv.Itoa(long)})
	}
	return facts
}

// sample shows as many songs as fit into the panel below the lines that are used.
func (m *Model) sample(songs []library.Track, width, used int) string {
	lines := make([]string, 0, len(songs))
	for _, t := range songs[:min(len(songs), max(1, m.bodyHeight()-2-used))] {
		lines = append(lines, m.styles.Ink.MaxWidth(width).Render(tagged(m.songColor(t), m.styles.Ink.Render(t.Title))+m.styles.Muted.Render("  "+t.Artist)))
	}
	return lipgloss.JoinVertical(lipgloss.Left, lines...)
}
