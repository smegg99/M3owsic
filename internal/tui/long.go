// internal/tui/long.go

package tui

import (
	"slices"
	"strconv"

	tea "charm.land/bubbletea/v2"

	"github.com/smegg99/m3owsic/internal/library"
	"github.com/smegg99/m3owsic/internal/messages"
)

// view is which recordings the first tab shows.
type view int

const (
	viewSongs view = iota
	viewLong       // mixes, albums and everything else that is not one song
	viewAll
	viewCount
)

// visible returns what the current view shows of these recordings.
func (m *Model) visible(songs []library.Track) []library.Track {
	if m.view == viewAll {
		return songs
	}
	return slices.DeleteFunc(slices.Clone(songs), func(t library.Track) bool { return t.IsSong() != (m.view == viewSongs) })
}

// toHear returns what counts as songs outside the first tab.
func (m *Model) toHear(songs []library.Track) []library.Track {
	if m.lib.ShowLong {
		return songs
	}
	return library.OnlySongs(songs)
}

// shuffleList plays a list without its mixes and albums, unless it has nothing else.
func (m *Model) shuffleList(l List) tea.Cmd {
	songs := m.toHear(l.Songs)
	if len(songs) == 0 {
		songs = l.Songs
	}
	return m.shuffle(m.listName(l), songs)
}

func (m *Model) nextView() {
	m.view = (m.view + 1) % viewCount
	clear(m.marked)
	m.refresh()
	m.panes[tabSongs].first()
}

// viewNote says what the first tab leaves out.
func (m *Model) viewNote() string {
	songs := m.lib.Songs
	if m.scope != nil {
		songs = m.scope.Songs
	}
	long := strconv.Itoa(len(songs) - len(library.OnlySongs(songs)))
	switch {
	case m.scope != nil && m.scope.Kind == Trash || long == "0":
		return ""
	case m.view == viewSongs:
		return messages.TuiViewLongHidden(m.words, messages.TuiViewLongHiddenParams{Count: long})
	case m.view == viewLong:
		return messages.TuiViewLongOnly(m.words)
	default:
		return messages.TuiViewLongToo(m.words, messages.TuiViewLongTooParams{Count: long})
	}
}

// markAll selects everything that the list shows, or nothing when it already is.
func (m *Model) markAll() {
	shown := m.shownSongs()
	all := len(shown) == len(m.songRows()) && len(m.marked) > 0
	clear(m.marked)
	if !all {
		for _, t := range m.shownSongs() {
			m.marked[t.ID] = true
		}
	}
	m.refresh()
}

func (m *Model) kindName(k library.Kind) string {
	switch k {
	case library.Set:
		return messages.TuiSongKindMix(m.words)
	case library.Album:
		return messages.TuiSongKindAlbum(m.words)
	case library.Sound:
		return messages.TuiSongKindSound(m.words)
	case library.Talk:
		return messages.TuiSongKindTalk(m.words)
	default:
		return messages.TuiSongKindSong(m.words)
	}
}

func ids(songs []library.Track) []library.TrackID {
	list := make([]library.TrackID, len(songs))
	for i, t := range songs {
		list[i] = t.ID
	}
	return list
}

// nameOrCount names one song, or says how many there are.
func nameOrCount(songs []library.Track) string {
	if len(songs) == 1 {
		return songName(songs[0])
	}
	return strconv.Itoa(len(songs))
}

// askKind lets a person correct what a recording is.
func (m *Model) askKind(songs []library.Track) {
	names := make([]string, len(library.Kinds))
	for i, k := range library.Kinds {
		names[i] = m.kindName(k)
	}
	text := nameOrCount(songs)
	if len(songs) > 1 {
		text = messages.TuiViewMarked(m.words, messages.TuiViewMarkedParams{Count: text})
	}
	m.dialog = &choiceDialog{
		title: messages.TuiAskKind(m.words), text: text, options: names, at: max(0, slices.Index(library.Kinds, songs[0].Kind)),
		done: func(i int) tea.Cmd {
			kind := library.Kinds[i]
			m.change(ids(songs), func(t *library.Track) { t.Kind = kind })
			clear(m.marked)
			note := messages.TuiNoteKindSaved(m.words, messages.TuiNoteKindSavedParams{Song: nameOrCount(songs), Kind: names[i]})
			return m.save(note, func() error { return m.src.SetKind(m.ctx, ids(songs), kind) })
		},
	}
}

// askDiscard removes songs that stay in the playlist on YouTube.
func (m *Model) askDiscard(songs []library.Track) {
	size := int64(0)
	for _, t := range songs {
		size += t.Size
	}
	title := messages.TuiAskDiscard(m.words, messages.TuiAskDiscardParams{Song: nameOrCount(songs)})
	if len(songs) > 1 {
		title = messages.TuiAskDiscardMany(m.words, messages.TuiAskDiscardManyParams{Count: nameOrCount(songs)})
	}
	m.dialog = &choiceDialog{
		title: title,
		text:  messages.TuiAskDiscardText(m.words, messages.TuiAskDiscardTextParams{Size: strconv.FormatInt((size+500_000)/1_000_000, 10)}),
		options: []string{
			messages.TuiAskDiscardNo(m.words), messages.TuiAskDiscardTrash(m.words), messages.TuiAskDiscardDelete(m.words),
		},
		done: func(i int) tea.Cmd {
			if i == 0 {
				return nil
			}
			gone := ids(songs)
			clear(m.marked)
			note := messages.TuiNoteDiscarded(m.words, messages.TuiNoteDiscardedParams{Song: nameOrCount(songs)})
			return m.save(note, func() error {
				return m.src.Discard(m.ctx, gone, []library.Fate{library.TrashSongs, library.DeleteSongs}[i-1])
			})
		},
	}
}
