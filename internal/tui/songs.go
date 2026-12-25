// internal/tui/songs.go

package tui

import (
	"cmp"
	"context"
	"fmt"
	"math/rand/v2"
	"slices"
	"strconv"
	"strings"
	"time"

	"charm.land/bubbles/v2/key"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/nicksnyder/go-i18n/v2/i18n"

	"github.com/smegg99/m3owsic/internal/genre"
	"github.com/smegg99/m3owsic/internal/library"
	"github.com/smegg99/m3owsic/internal/messages"
	"github.com/smegg99/m3owsic/internal/youtube"
)

func songName(t library.Track) string { return t.Artist + " - " + t.Title }

func (m *Model) songRow(t library.Track) row {
	r := row{key: t.ID.String(), main: t.Title, sub: t.Artist, note: "-", value: t}
	if len(t.Genres) > 0 {
		r.note, r.noteColor = t.Genres[0], m.songColor(t)
	}
	return r
}

func (m *Model) songRows() (rows []row) {
	songs := m.visible(m.lib.Songs)
	if m.scope != nil {
		if songs = m.scope.Songs; m.scope.Kind != Trash {
			songs = m.visible(songs)
		}
	}
	for _, t := range songs {
		if m.panes[tabSongs].matches(songName(t) + " " + t.Album + " " + strings.Join(t.Genres, " ")) {
			r := m.songRow(t)
			r.marked = m.marked[t.ID]
			rows = append(rows, r)
		}
	}
	return rows
}

func (m *Model) songKeys() []key.Binding {
	k := m.keys
	if m.scope != nil && m.scope.Kind == Trash {
		return []key.Binding{k.Restore, k.Back}
	}
	keys := []key.Binding{k.Play, k.Shuffle, k.Genre, k.Names, k.Mark, k.View}
	if m.scope != nil || len(m.marked) > 0 {
		keys = append(keys, k.Back)
	}
	return append(keys, k.Drop, k.Kind, k.All)
}

func (m *Model) songKey(press tea.KeyPressMsg) (tea.Cmd, bool) {
	if key.Matches(press, m.keys.Back) {
		m.backToAll()
		return nil, true
	}
	if key.Matches(press, m.keys.View) && (m.scope == nil || m.scope.Kind != Trash) {
		m.nextView()
		return nil, true
	}
	r, ok := m.panes[tabSongs].selected()
	if !ok {
		return nil, false
	}
	t := r.value.(library.Track)
	if m.scope != nil && m.scope.Kind == Trash {
		if key.Matches(press, m.keys.Restore) {
			note := messages.TuiNoteRestored(m.words, messages.TuiNoteRestoredParams{Song: songName(t)})
			return m.save(note, func() error { return m.src.Restore(m.ctx, t.ID) }), true
		}
		return nil, false
	}
	switch {
	case key.Matches(press, m.keys.Play):
		shown := m.shownSongs()
		at := slices.IndexFunc(shown, func(s library.Track) bool { return s.ID == t.ID })
		if at < 0 { // others are selected
			shown, at = append([]library.Track{t}, shown...), 0
		}
		return m.play(songName(t), slices.Concat(shown[at:], shown[:at])), true
	case key.Matches(press, m.keys.Shuffle):
		return m.shuffle(messages.TuiTabSongs(m.words), m.shownSongs()), true
	case key.Matches(press, m.keys.Mark):
		if m.marked[t.ID] {
			delete(m.marked, t.ID)
		} else {
			m.marked[t.ID] = true
		}
		m.refresh()
		m.panes[tabSongs].list.CursorDown()
	case key.Matches(press, m.keys.Genre):
		return m.pickGenre(m.chosenSongs(t), false), true
	case key.Matches(press, m.keys.Names):
		return m.editNames(t), true
	case key.Matches(press, m.keys.All):
		m.markAll()
	case key.Matches(press, m.keys.Kind):
		m.askKind(m.chosenSongs(t))
	case key.Matches(press, m.keys.Drop):
		m.askDiscard(m.chosenSongs(t))
	default:
		return nil, false
	}
	return nil, true
}

// backToAll leaves one step after another: the search, the selection, the list.
func (m *Model) backToAll() {
	p := &m.panes[tabSongs]
	switch {
	case p.search.Value() != "":
		p.search.Reset()
	case len(m.marked) > 0:
		clear(m.marked)
	default:
		m.scope = nil
	}
	m.refresh()
}

// chosenSongs returns the selected songs, or the one under the pointer.
func (m *Model) chosenSongs(at library.Track) []library.Track {
	if len(m.marked) == 0 {
		return []library.Track{at}
	}
	return slices.DeleteFunc(slices.Clone(m.lib.Songs), func(t library.Track) bool { return !m.marked[t.ID] })
}

// shownSongs returns the selected songs, or everything that the list shows.
func (m *Model) shownSongs() (songs []library.Track) {
	for _, r := range m.songRows() {
		if len(m.marked) == 0 || r.marked {
			songs = append(songs, r.value.(library.Track))
		}
	}
	return songs
}

// play opens a player. Some players keep running, so the note does not wait for the end.
func (m *Model) play(name string, songs []library.Track) tea.Cmd {
	m.say(messages.TuiNotePlaying(m.words, messages.TuiNotePlayingParams{Name: name, Count: strconv.Itoa(len(songs))}))
	return func() tea.Msg { return playedMsg{m.src.Play(m.ctx, songs)} }
}

func (m *Model) shuffle(name string, songs []library.Track) tea.Cmd {
	songs = slices.Clone(songs)
	rand.Shuffle(len(songs), func(i, j int) { songs[i], songs[j] = songs[j], songs[i] })
	return m.play(name, songs)
}

func (m *Model) editNames(t library.Track) tea.Cmd {
	return m.ask(messages.TuiAskNames(m.words), []field{
		{label: messages.TuiAskArtist(m.words), value: t.Artist}, {label: messages.TuiAskTitle(m.words), value: t.Title},
	}, func(answers []string) tea.Cmd {
		artist, title := answers[0], answers[1]
		m.change([]library.TrackID{t.ID}, func(s *library.Track) { s.Artist, s.Title = artist, title })
		note := messages.TuiNoteNamesSaved(m.words, messages.TuiNoteNamesSavedParams{Song: artist + " - " + title})
		return m.save(note, func() error { return m.src.SetNames(m.ctx, t.ID, artist, title) })
	})
}

// change shows a change at once, before it is on the disk.
func (m *Model) change(ids []library.TrackID, edit func(*library.Track)) {
	songs := slices.Clone(m.lib.Songs)
	for i := range songs {
		if slices.Contains(ids, songs[i].ID) {
			edit(&songs[i])
		}
	}
	m.lib.Songs = songs
	if m.scope != nil {
		scope := *m.scope
		scope.Songs = slices.Clone(scope.Songs)
		for i := range scope.Songs {
			if slices.Contains(ids, scope.Songs[i].ID) {
				edit(&scope.Songs[i])
			}
		}
		m.scope = &scope
	}
}

// pickGenre opens the genre dialog. With next, the following song that needs a genre
// opens after this one.
func (m *Model) pickGenre(songs []library.Track, next bool) tea.Cmd {
	title := messages.TuiAskGenreForMany(m.words, messages.TuiAskGenreForManyParams{Count: strconv.Itoa(len(songs))})
	var now, closest []string
	if len(songs) == 1 {
		title = messages.TuiAskGenreFor(m.words, messages.TuiAskGenreForParams{Song: songName(songs[0])})
		now, closest = songs[0].Genres, genre.Closest(m.lib.Styles[songs[0].ID], m.lib.Genres)
	}
	left := ""
	if waiting := len(library.NeedReview(m.lib.Songs)); next && waiting > 1 {
		left = messages.TuiAskLeft(m.words, messages.TuiAskLeftParams{Count: strconv.Itoa(waiting)})
	}
	d := newPicker(m, title, genre.Choices(m.lib.Genres, m.lib.Songs), now, closest, true)
	d.left = left
	d.done = func(genres []string) tea.Cmd {
		cmd := m.setGenres(songs, genres)
		if waiting := library.NeedReview(m.lib.Songs); next && len(waiting) > 0 {
			return tea.Batch(cmd, m.pickGenre(waiting[:1], true))
		}
		return cmd
	}
	m.dialog = d
	return d.search.Focus()
}

func (m *Model) setGenres(songs []library.Track, genres []string) tea.Cmd {
	chosen := ids(songs)
	m.change(chosen, func(t *library.Track) { t.Genres, t.GenreState = genres, library.GenreByPerson })
	clear(m.marked)
	text := strings.Join(genres, ", ")
	if text == "" {
		text = messages.TuiAskNoGenre(m.words)
	}
	note := messages.TuiNoteGenresSaved(m.words, messages.TuiNoteGenresSavedParams{Count: strconv.Itoa(len(chosen)), Genres: text})
	if len(songs) == 1 {
		note = messages.TuiNoteGenreSaved(m.words, messages.TuiNoteGenreSavedParams{Song: songName(songs[0]), Genres: text})
	}
	return m.save(note, func() error { return m.src.SetGenres(m.ctx, chosen, genres) })
}

// focused is the song whose details are shown.
func (m *Model) focused() (library.Track, bool) {
	r, ok := m.panes[m.tab].selected()
	if !ok {
		return library.Track{}, false
	}
	switch value := r.value.(type) {
	case library.Track:
		return value, true
	case job:
		return value.song, value.kind == jobGenre
	default:
		return library.Track{}, false
	}
}

// detail describes the selected row for the panel on the right.
func (m *Model) detail(width int) (string, cover) {
	r, ok := m.panes[m.tab].selected()
	none := cover{known: true}
	if !ok {
		return "", none
	}
	switch value := r.value.(type) {
	case library.Track:
		return m.songDetail(value, width), m.covers[coverKey{song: value.ID}]
	case List:
		if value.Kind == library.Playlists {
			return m.listDetail(value, width), m.covers[coverKey{playlist: value.Name}]
		}
		return m.listDetail(value, width), none
	case library.Genre:
		return m.genreDetail(value, width), none
	case job:
		if value.kind == jobGenre {
			return m.jobDetail(value, width), m.covers[coverKey{song: value.song.ID}]
		}
		return m.jobDetail(value, width), none
	default:
		return "", none
	}
}

func (m *Model) songDetail(t library.Track, width int) string {
	var facts [][2]string
	add := func(label, value string) {
		if value != "" {
			facts = append(facts, [2]string{label, value})
		}
	}
	if !t.IsSong() {
		add(messages.TuiSongKind(m.words), m.styles.Bold.Render(m.kindName(cmp.Or(t.Kind, library.Set))))
	}
	add(messages.TuiSongGenre(m.words), m.chips(t, width))
	if t.Mood != "" {
		add(messages.TuiSongMood(m.words), tagged(m.styles.mood(t.Mood), m.mood(t.Mood)))
	}
	if t.Energy > 0 {
		add(messages.TuiSongEnergy(m.words), m.energy(t.Energy))
	}
	add(messages.TuiSongTempo(m.words), m.tempo(t.Tempo))
	add(messages.TuiSongVocals(m.words), m.vocals(t.Vocals))
	add(messages.TuiSongGoodFor(m.words), m.goodFor(t.GoodFor))
	if t.Duration > 0 {
		add(messages.TuiListLength(m.words), length(t.Duration))
	}
	sound := messages.TuiSongQuality(m.words, messages.TuiSongQualityParams{Codec: t.Codec, Bitrate: strconv.Itoa(t.Bitrate)})
	if t.Bitrate >= youtube.PremiumBitrate {
		sound += "  " + m.styles.Good.Render(messages.TuiSongPremium(m.words))
	}
	add(messages.TuiSongSound(m.words), sound)
	add(messages.TuiSongAlbum(m.words), t.Album)
	add(messages.TuiSongLists(m.words), strings.Join(m.listsOf(t.ID, width-15), "\n"))
	add(messages.TuiSongStyles(m.words), strings.Join(m.lib.Styles[t.ID], ", "))
	if t.Gain != 0 {
		add(messages.TuiSongVolume(m.words), messages.TuiSongGain(m.words, messages.TuiSongGainParams{Gain: strconv.FormatFloat(t.Gain, 'f', 1, 64)}))
	}
	return lipgloss.JoinVertical(lipgloss.Left,
		m.styles.Bold.Width(width).Render(t.Title), m.styles.Muted.Width(width).Render(t.Artist), "", m.facts(facts, width))
}

// length is minutes and seconds, with hours when there are some.
func length(d time.Duration) string {
	s := int(d.Seconds())
	if s < 3600 {
		return fmt.Sprintf("%d:%02d", s/60, s%60)
	}
	return fmt.Sprintf("%d:%02d:%02d", s/3600, s/60%60, s%60)
}

// facts renders labels and values in two columns.
func (m *Model) facts(facts [][2]string, width int) string {
	labels := 0
	for _, f := range facts {
		labels = max(labels, lipgloss.Width(f[0])+2)
	}
	lines := make([]string, len(facts))
	for i, f := range facts {
		lines[i] = lipgloss.JoinHorizontal(lipgloss.Top, m.styles.Label.Width(labels).Render(f[0]), m.styles.Ink.Width(max(1, width-labels)).Render(f[1]))
	}
	return lipgloss.JoinVertical(lipgloss.Left, lines...)
}

func (m *Model) chips(t library.Track, width int) string {
	if t.GenreState == library.GenreReview {
		return m.styles.Warn.Render(messages.TuiSongUnsure(m.words))
	}
	if len(t.Genres) == 0 {
		return m.styles.Muted.Render(messages.TuiSongNoGenre(m.words))
	}
	line, lines := "", []string(nil)
	for i, name := range t.Genres {
		chip := m.chip(name, i == 0)
		if line != "" && lipgloss.Width(line)+1+lipgloss.Width(chip) > width-12 {
			lines, line = append(lines, line), ""
		}
		if line != "" {
			line += " "
		}
		line += chip
	}
	return strings.Join(append(lines, line), "\n")
}

// chip shows a genre in its color. The main one is filled.
func (m *Model) chip(name string, filled bool) string {
	if filled {
		return m.styles.ChipMain.Background(m.genreColor(name)).Render(name)
	}
	return m.styles.Chip.Foreground(m.genreColor(name)).Render(name)
}

// energy draws five steps, and says the number for a terminal without colors.
func (m *Model) energy(steps int) string {
	bar := ""
	for step := 1; step <= 5; step++ {
		if step <= steps {
			bar += lipgloss.NewStyle().Foreground(m.styles.energy(step)).Render("\u2501\u2501")
		} else {
			bar += m.styles.Backdrop.Render("\u2500\u2500")
		}
	}
	return bar + m.styles.Muted.Render(" "+strconv.Itoa(steps)+"/5")
}

func (m *Model) tempo(bpm int) string {
	switch bpm {
	case 0:
		return ""
	case library.NoBeat:
		return messages.TuiSongNoBeat(m.words)
	default:
		return messages.TuiSongBpm(m.words, messages.TuiSongBpmParams{Tempo: strconv.Itoa(bpm)})
	}
}

func (m *Model) vocals(kind string) string {
	switch kind {
	case "none":
		return messages.TuiSongVocalsNone(m.words)
	case "samples":
		return messages.TuiSongVocalsSamples(m.words)
	case "sung":
		return messages.TuiSongVocalsSung(m.words)
	default:
		return ""
	}
}

func (m *Model) goodFor(situations []string) string {
	words := map[string]func(*i18n.Localizer) string{
		"focus": messages.TuiSongFocus, "relax": messages.TuiSongRelax, "sleep": messages.TuiSongSleep, "party": messages.TuiSongParty,
		"workout": messages.TuiSongWorkout, "gaming": messages.TuiSongGaming, "driving": messages.TuiSongDriving,
	}
	var names []string
	for _, situation := range situations {
		if word, ok := words[situation]; ok {
			names = append(names, word(m.words))
		}
	}
	return strings.Join(names, ", ")
}

func (m *Model) mood(name string) string {
	switch name {
	case "calm":
		return messages.TuiSongCalm(m.words)
	case "dreamy":
		return messages.TuiSongDreamy(m.words)
	case "happy":
		return messages.TuiSongHappy(m.words)
	case "energetic":
		return messages.TuiSongEnergetic(m.words)
	case "dark":
		return messages.TuiSongDark(m.words)
	case "aggressive":
		return messages.TuiSongAggressive(m.words)
	case "sad":
		return messages.TuiSongSad(m.words)
	case "epic":
		return messages.TuiSongEpic(m.words)
	default:
		return name
	}
}

// listsOf names the playlists and mixes of a song, each one on a line of its own.
func (m *Model) listsOf(id library.TrackID, width int) (names []string) {
	for _, l := range m.lib.Lists {
		if l.Kind != library.Genres && slices.ContainsFunc(l.Songs, func(t library.Track) bool { return t.ID == id }) {
			names = append(names, tagged(m.listColor(l), ansi.Truncate(m.listName(l), width, "...")))
		}
	}
	return names
}

// mixTask lets Claude pick songs and shows them before anything plays.
func (m *Model) mixTask(description string) tea.Cmd {
	return m.begin(messages.TuiNoteMixing(m.words, messages.TuiNoteMixingParams{Description: description}), nil, func(ctx context.Context, _ Progress) (func() tea.Cmd, error) {
		songs, err := m.src.Mix(ctx, description)
		return func() tea.Cmd {
			m.results = append(m.results, &mixDialog{name: description, songs: songs})
			return nil
		}, err
	})
}
