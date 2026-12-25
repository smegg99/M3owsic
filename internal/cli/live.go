// internal/cli/live.go

package cli

import (
	"context"
	"errors"
	"image"
	"image/jpeg"
	"io"
	"maps"
	"os"
	"slices"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/colorprofile"
	"github.com/nicksnyder/go-i18n/v2/i18n"
	"github.com/spf13/cobra"

	"github.com/smegg99/m3owsic/internal/app"
	"github.com/smegg99/m3owsic/internal/config"
	"github.com/smegg99/m3owsic/internal/genre"
	"github.com/smegg99/m3owsic/internal/library"
	"github.com/smegg99/m3owsic/internal/messages"
	"github.com/smegg99/m3owsic/internal/mix"
	"github.com/smegg99/m3owsic/internal/store"
	"github.com/smegg99/m3owsic/internal/syncer"
	"github.com/smegg99/m3owsic/internal/tui"
	"github.com/smegg99/m3owsic/internal/youtube"
)

// interact opens the full-screen interface. Scripts and agents without a terminal get the help.
func (s *session) interact(cmd *cobra.Command, args []string) error {
	if !s.fullScreen || s.json {
		return cmd.Help()
	}
	path, err := s.config()
	if err != nil {
		return workError{err}
	}
	if _, err := os.Lstat(path); errors.Is(err, os.ErrNotExist) {
		if err := s.writeConfig(cmd.Context(), path, "", config.Premium{}, false); err != nil {
			return workError{err}
		}
	}
	return s.withApp(reads, func(cmd *cobra.Command, a *app.App, _ []string) error {
		ctx, stop := context.WithCancel(cmd.Context())
		defer stop()
		source := newLive(s, a, path)
		options := []tea.ProgramOption{tea.WithContext(ctx), tea.WithInput(s.in), tea.WithOutput(s.out)}
		if s.color == "never" {
			options = append(options, tea.WithColorProfile(colorprofile.ASCII))
		}
		_, err := tea.NewProgram(tui.New(ctx, source, s.words, s.console.Styles().Palette, time.Now), options...).Run()
		return err
	})(cmd, args)
}

// live reads and changes the real library for the interface.
type live struct {
	s    *session
	open atomic.Pointer[app.App] // replaced when the config changes, while others read
	path string                  // of the config

	writing sync.Mutex // one change after another
	editing sync.Mutex // guards the config file
	playing sync.Mutex // guards stop
	stop    func()     // ends the player that was started last
}

func newLive(s *session, a *app.App, path string) *live {
	l := &live{s: s, path: path, stop: func() {}}
	l.open.Store(a)
	return l
}

func (l *live) app() *app.App { return l.open.Load() }

// change runs fn with the library lock, and waits for whoever holds it.
func (l *live) change(ctx context.Context, fn func() error) error {
	l.writing.Lock()
	defer l.writing.Unlock()
	release, err := l.app().LockWait(ctx)
	if err != nil {
		return err
	}
	defer release()
	return fn()
}

func (l *live) Explain(err error) string { return l.s.explain(err).Error() }

func (l *live) Load(ctx context.Context) (tui.Library, error) {
	lib := tui.Library{
		Styles: map[library.TrackID][]string{}, Models: map[library.TrackID]string{}, Config: l.path,
		Targets: slices.Sorted(maps.Keys(l.app().Config.Export)), Model: l.app().Config.Claude.Model,
		ShowLong: l.app().Config.LongRecordings == "show", Volume: l.app().Config.Volume.Level,
		Suggest: genre.GroupOptions{Count: l.app().Config.Genres.Count, Detail: l.app().Config.Genres.Detail, Levels: l.app().Config.Genres.Levels},
	}
	files, err := l.app().Syncer(nil).Collect(ctx)
	if err != nil {
		return lib, err
	}
	waiting, err := l.app().Syncer(nil).Waiting(ctx)
	if err != nil {
		return lib, err
	}
	var saved []store.Mix
	var trashed []library.Track
	err = l.app().Store.InTx(ctx, func(tx *store.Tx) (err error) {
		if saved, err = tx.Mixes(); err != nil {
			return err
		}
		if trashed, err = tx.Tracks(library.Trashed, library.Unwanted); err != nil {
			return err
		}
		return l.read(tx, &lib)
	})
	if err != nil {
		return lib, err
	}
	lib.Lists = l.lists(files, saved, waiting)
	if len(trashed) > 0 {
		lib.Lists = append(lib.Lists, tui.List{Kind: tui.Trash, Fixed: true, Songs: trashed})
	}
	return lib, nil
}

// lists sorts what the library has by kind. waiting counts the missing songs of a playlist.
func (l *live) lists(files []library.PlaylistFile, saved []store.Mix, waiting map[string]int) (lists []tui.List) {
	for _, kind := range []string{library.Playlists, library.Genres, library.Mixes} {
		for _, f := range files {
			if f.Kind == kind {
				fixed := kind == library.Genres || kind == library.Mixes && !slices.ContainsFunc(saved, func(m store.Mix) bool { return m.Name == f.Name })
				lists = append(lists, tui.List{Kind: kind, Name: f.Name, Fixed: fixed, Songs: f.Tracks})
			}
		}
		if kind == library.Playlists {
			lists = append(lists, l.emptyPlaylists(lists)...)
			for i := range lists {
				lists[i].Waiting = waiting[lists[i].Name]
			}
		}
	}
	return lists
}

// emptyPlaylists returns the playlists of the config that have no songs yet.
func (l *live) emptyPlaylists(have []tui.List) (lists []tui.List) {
	for _, p := range l.app().Config.Playlists {
		if !slices.ContainsFunc(have, func(list tui.List) bool { return list.Name == p.Name }) {
			lists = append(lists, tui.List{Kind: library.Playlists, Name: p.Name})
		}
	}
	return lists
}

func (l *live) read(tx *store.Tx, lib *tui.Library) (err error) {
	var status statusJSON
	problems, err := readStatus(tx, &status)
	if err != nil {
		return err
	}
	for _, p := range problems {
		if p.Kind != syncer.ProblemReview { // these songs have their own entries
			lib.Problems = append(lib.Problems, tui.Problem{Text: l.s.problemText(p), Login: p.Kind == syncer.ProblemPremium})
		}
	}
	for _, m := range status.Missing {
		title := m.Title
		if title == "" {
			title = m.VideoID
		}
		lib.Missing = append(lib.Missing, title)
	}
	if status.LastSync != nil {
		lib.LastSync = *status.LastSync
	}
	if lib.Songs, err = tx.Tracks(library.Active); err != nil {
		return err
	}
	if lib.Genres, err = tx.Genres(); err != nil {
		return err
	}
	descriptions, err := tx.Descriptions()
	if err != nil {
		return err
	}
	byID := map[library.TrackID]library.Track{}
	for _, t := range lib.Songs {
		byID[t.ID] = t
		lib.Styles[t.ID] = descriptions[t.ID].Styles
		lib.Models[t.ID] = descriptions[t.ID].Model
	}
	pairs, err := pairsWith(tx, library.PairUncertain)
	for _, p := range pairs {
		lib.Pairs = append(lib.Pairs, tui.Pair{A: byID[p.A.ID], B: byID[p.B.ID]})
	}
	return err
}

func (l *live) Cover(_ context.Context, t library.Track) (image.Image, error) {
	return l.app().Audio.ReadCover(l.app().Files.Abs(t.Path))
}

func (l *live) ListCover(ctx context.Context, list tui.List) (image.Image, error) {
	p, err := l.s.playlist(ctx, l.app(), list.Name)
	if err != nil {
		return nil, err
	}
	file, err := os.Open(l.app().Syncer(nil).CoverFile(p.ID))
	if err != nil {
		return nil, err
	}
	defer func() { _ = file.Close() }()
	return jpeg.Decode(file)
}

func (l *live) SetGenres(ctx context.Context, songs []library.TrackID, genres []string) error {
	return l.change(ctx, func() error {
		for _, name := range genres {
			if err := genre.Add(ctx, l.app().Store, name); err != nil {
				return err
			}
		}
		return l.app().Syncer(nil).ChangeAll(ctx, songs, func(t *library.Track) {
			t.Genres, t.GenreState = genres, library.GenreByPerson
		})
	})
}

func (l *live) SetNames(ctx context.Context, song library.TrackID, artist, title string) error {
	return l.change(ctx, func() error {
		_, err := l.app().Syncer(nil).Change(ctx, song, songEdit{artist: &artist, title: &title}.apply)
		return err
	})
}

func (l *live) SetKind(ctx context.Context, songs []library.TrackID, kind library.Kind) error {
	return l.change(ctx, func() error {
		return l.app().Syncer(nil).ChangeAll(ctx, songs, func(t *library.Track) { t.Kind = kind })
	})
}

func (l *live) Discard(ctx context.Context, songs []library.TrackID, fate library.Fate) error {
	return l.change(ctx, func() error { return l.app().Syncer(nil).Discard(ctx, songs, fate) })
}

func (l *live) Restore(ctx context.Context, song library.TrackID) error {
	return l.change(ctx, func() error { return l.app().Syncer(nil).Restore(ctx, song) })
}

func (l *live) Resolve(ctx context.Context, p tui.Pair, same bool) error {
	return l.change(ctx, func() error { return l.app().Syncer(nil).Resolve(ctx, p.A.ID, p.B.ID, same) })
}

// Play replaces what an earlier call started. The interface owns the terminal, so a
// player that needs one gets no keys and stays silent there.
func (l *live) Play(ctx context.Context, songs []library.Track) error {
	ctx, stop := context.WithCancel(ctx)
	l.playing.Lock()
	l.stop()
	l.stop = stop
	l.playing.Unlock()
	player := mix.Player{Command: l.app().Config.Player.Command, RuntimeDir: l.app().RuntimeDir(), Out: io.Discard}
	err := player.Play(ctx, songs, l.app().Files.Root)
	if ctx.Err() != nil {
		return nil // stopped on purpose
	}
	return err
}

func (l *live) Mix(ctx context.Context, description string) ([]library.Track, error) {
	var active []library.Track
	err := l.app().Store.InTx(ctx, func(tx *store.Tx) (err error) {
		active, err = tx.Tracks(library.Active)
		return err
	})
	if err != nil {
		return nil, err
	}
	return mix.Build(ctx, l.app().Claude(), description, l.app().ToPlay(active), defaultMixSize)
}

func (l *live) SaveMix(ctx context.Context, name string, songs []library.Track) error {
	return l.change(ctx, func() error { return l.app().Syncer(nil).SaveMix(ctx, name, songs) })
}

// AddPlaylist does not wait for the library, and a running sync takes the playlist along.
func (l *live) AddPlaylist(ctx context.Context, link string) (name string, songs int, err error) {
	l.editing.Lock()
	defer l.editing.Unlock()
	added, err := l.s.addPlaylist(ctx, l.app(), link, "")
	if err != nil {
		return "", 0, err
	}
	return added.Name, added.Songs, l.reload()
}

func (*live) Browsers() []youtube.Browser { return browsers() }

func (l *live) SignIn(ctx context.Context, b youtube.Browser) error {
	l.editing.Lock()
	defer l.editing.Unlock()
	if err := l.s.signIn(ctx, l.app(), l.path, b.Source); err != nil {
		return err
	}
	return l.reload()
}

func (l *live) SetVolume(ctx context.Context, level string, p tui.Progress) (songs int, err error) {
	l.editing.Lock()
	err = config.SetVolume(l.path, level)
	if err == nil {
		err = l.reload()
	}
	l.editing.Unlock()
	if err != nil {
		return 0, err
	}
	var failed []syncer.Failure
	err = l.long(ctx, p, func(s *syncer.Syncer) (err error) {
		songs, failed, err = s.Level(ctx)
		return err
	})
	if err == nil && len(failed) > 0 {
		err = l.s.notLeveled(failed)
	}
	return songs, err
}

// reload reads the config again after a change.
func (l *live) reload() error {
	cfg, err := config.Load(l.path)
	if err != nil {
		return err
	}
	l.open.Store(l.app().WithConfig(cfg))
	return nil
}

func (l *live) RenameList(ctx context.Context, list tui.List, name string) error {
	return l.change(ctx, func() error {
		l.editing.Lock()
		defer l.editing.Unlock()
		if list.Kind == library.Mixes {
			saved, err := l.app().Syncer(nil).SavedMix(ctx, list.Name)
			if err == nil {
				err = l.s.renameMix(ctx, l.app(), saved, name)
			}
			if err != nil {
				return err
			}
			return l.reload()
		}
		p, err := l.s.playlist(ctx, l.app(), list.Name)
		if err != nil {
			return err
		}
		if err := l.s.renamePlaylist(ctx, l.app(), p, name); err != nil {
			return err
		}
		return l.reload()
	})
}

func (l *live) RemoveList(ctx context.Context, list tui.List, songs library.Fate) (gone int, err error) {
	var done syncer.Result
	err = l.change(ctx, func() error {
		if list.Kind == library.Mixes {
			saved, err := l.app().Syncer(nil).SavedMix(ctx, list.Name)
			if err != nil {
				return err
			}
			done, err = l.app().Syncer(nil).RemoveMix(ctx, saved, songs)
			return err
		}
		l.editing.Lock()
		defer l.editing.Unlock()
		p, err := l.s.playlist(ctx, l.app(), list.Name)
		if err != nil {
			return err
		}
		if done, err = l.s.dropPlaylist(ctx, l.app(), p, songs); err != nil {
			return err
		}
		return l.reload()
	})
	return len(done.Trashed) + len(done.Deleted), err
}

func (l *live) Export(ctx context.Context, name string, p tui.Progress) (copied, leftOut int, err error) {
	err = l.change(ctx, func() error {
		target := l.app().Config.Export[name]
		plan, err := l.s.planExport(ctx, l.app(), target)
		if err != nil {
			return err
		}
		copied, leftOut = len(plan.Copy), len(plan.LeftOut)
		done := 0
		return exporter(l.app(), func() { done++; p("", done, copied) }).Apply(ctx, target, plan)
	})
	return copied, leftOut, err
}

// numbers is a progress without steps.
func numbers(p tui.Progress) func(done, total int) {
	return func(done, total int) { p("", done, total) }
}

// counter turns the steps of a sync into numbers.
type counter struct {
	show        tui.Progress
	words       *i18n.Localizer
	step        string
	done, total int
}

func (c *counter) Start(kind syncer.Work, total int) {
	c.step, c.done, c.total = stepText(c.words, kind), 0, total
	c.show(c.step, 0, total)
}
func (c *counter) Resize(total int) { c.total = total; c.show(c.step, c.done, total) }
func (c *counter) Advance()         { c.done++; c.show(c.step, c.done, c.total) }
func (c *counter) Done()            { c.show("", 0, 0) }

// syncPause is the time between two looks at a background sync that is running.
const syncPause = 500 * time.Millisecond

// long runs long work, and waits while a sync in the background does the same.
func (l *live) long(ctx context.Context, p tui.Progress, work func(*syncer.Syncer) error) error {
	for {
		err := l.app().Long(ctx, &counter{show: p, words: l.s.words}, work)
		if !errors.Is(err, app.ErrBusy) {
			return err
		}
		p(messages.TuiNoteOtherSync(l.s.words), 0, 0) // the interface looks at what the other one does
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(syncPause):
		}
	}
}

func (l *live) Sync(ctx context.Context, p tui.Progress) (changes []string, err error) {
	var done syncer.Result
	err = l.long(ctx, p, func(s *syncer.Syncer) (err error) {
		done, err = s.Sync(ctx, syncer.Options{})
		return err
	})
	if err != nil {
		return nil, err
	}
	changes = l.s.changes(done)
	if len(done.Failed) > 0 {
		changes = append(changes, messages.TuiNoteFailed(l.s.words, messages.TuiNoteFailedParams{Count: strconv.Itoa(len(done.Failed))}))
	}
	return changes, nil
}

// Suggest changes no song, so nothing has to wait for Claude.
func (l *live) Suggest(ctx context.Context, model string, o genre.GroupOptions, p tui.Progress) (genre.Proposal, error) {
	return l.app().WithModel(model).Sweeper(numbers(p), nil).Propose(ctx, o, false)
}

func (l *live) Recheck(ctx context.Context, model string, songs []library.TrackID, p tui.Progress) (moved int, err error) {
	sweeper := l.app().WithModel(model).Sweeper(numbers(p), &counter{show: p, words: l.s.words})
	if err := sweeper.Recheck(ctx, songs); err != nil {
		return 0, err
	}
	err = l.change(ctx, func() (err error) {
		moved, err = sweeper.Resort(ctx, songs)
		return err
	})
	return moved, err
}

func (l *live) Arrange(ctx context.Context, d genre.Draft) (genre.Proposal, error) {
	return l.app().Sweeper(nil, nil).Arrange(ctx, d)
}

func (l *live) AcceptGenres(ctx context.Context, proposal genre.Proposal, p tui.Progress) error {
	return l.change(ctx, func() error { return l.app().Sweeper(nil, &counter{show: p, words: l.s.words}).Accept(ctx, proposal) })
}
