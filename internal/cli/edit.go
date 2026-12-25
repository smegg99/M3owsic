// internal/cli/edit.go

package cli

import (
	"cmp"
	"context"
	"errors"
	"slices"
	"strings"

	"github.com/smegg99/s99term"
	"github.com/spf13/cobra"

	"github.com/smegg99/m3owsic/internal/app"
	"github.com/smegg99/m3owsic/internal/genre"
	"github.com/smegg99/m3owsic/internal/library"
	"github.com/smegg99/m3owsic/internal/messages"
	"github.com/smegg99/m3owsic/internal/store"
)

// songEdit is what a user wants to change. nil leaves a value as it is.
type songEdit struct {
	artist, title, genre *string
	secondary            *[]string
	kind                 *string
}

func newEditCmd(s *session) *cobra.Command {
	var artist, title, main, kind string
	var secondary []string
	var create bool
	cmd := &cobra.Command{
		Use:   "edit <song>",
		Short: messages.CliSongEditShort(s.words),
		Long:  messages.CliSongEditLong(s.words),
		Args:  s.args("<song>"),
	}
	flags := cmd.Flags()
	flags.StringVar(&artist, "artist", "", messages.CliSongArtistFlag(s.words))
	flags.StringVar(&title, "title", "", messages.CliSongTitleFlag(s.words))
	flags.StringVar(&main, "genre", "", messages.CliSongGenreFlag(s.words))
	flags.StringSliceVar(&secondary, "secondary", nil, messages.CliSongSecondaryFlag(s.words))
	flags.StringVar(&kind, "kind", "", messages.CliSongKindFlag(s.words))
	flags.BoolVar(&create, "new-genre", false, messages.CliSongNewGenreFlag(s.words))
	cmd.RunE = s.withApp(writes, func(cmd *cobra.Command, a *app.App, args []string) error {
		song, err := s.oneSong(cmd, a, args[0], library.Active)
		if err != nil {
			return err
		}
		var edit songEdit
		for name, set := range map[string]func(){
			"artist": func() { edit.artist = &artist }, "title": func() { edit.title = &title },
			"genre": func() { edit.genre = &main }, "secondary": func() { edit.secondary = &secondary },
			"kind": func() { edit.kind = &kind },
		} {
			if flags.Changed(name) {
				set()
			}
		}
		if edit == (songEdit{}) {
			return s.needsFlag("--artist", "--title", "--genre", "--secondary", "--kind")
		}
		if edit.kind != nil && !slices.Contains(library.Kinds, library.Kind(kind)) {
			return s.badValue("--kind", "song, mix, album, sound, talk")
		}
		if err := s.settleGenres(cmd.Context(), a, &edit, create); err != nil {
			return err
		}
		song, err = a.Syncer(nil).Change(cmd.Context(), song.ID, edit.apply)
		if err != nil {
			return err
		}
		return s.result(toSong(song), func() {
			s.ok(messages.CliSongSaved(s.words, messages.CliSongSavedParams{Song: songName(song)}))
		})
	})
	return cmd
}

// settleGenres replaces what a person typed by the genre they meant. A genre that is not
// in the list needs their consent, because a typing error would otherwise become a genre.
func (s *session) settleGenres(ctx context.Context, a *app.App, edit *songEdit, create bool) error {
	var known []string
	err := a.Store.InTx(ctx, func(tx *store.Tx) error {
		tracks, errA := tx.Tracks(library.Active)
		genres, errB := tx.Genres()
		known = genre.Choices(genres, tracks)
		return errors.Join(errA, errB)
	})
	if err != nil {
		return err
	}
	settle := func(typed *string) error {
		*typed = strings.TrimSpace(*typed)
		if *typed == "" || slices.Contains(known, *typed) {
			return nil
		}
		if name, ok := genre.Match(*typed, known); ok {
			if !s.json {
				s.console.Line(s99term.StatusNone, messages.CliSongGenreMeant(s.words, messages.CliSongGenreMeantParams{Typed: *typed, Genre: name}))
			}
			*typed = name
			return nil
		}
		if create || len(known) == 0 {
			return genre.Add(ctx, a.Store, *typed)
		}
		near := genre.Search(*typed, known)
		if len(near) == 0 {
			near = known
		}
		return usageError{errors.New(messages.CliSongUnknownGenre(s.words, messages.CliSongUnknownGenreParams{
			Typed: *typed, Genres: strings.Join(near[:min(len(near), 8)], ", "),
		}))}
	}
	if edit.genre != nil {
		err = settle(edit.genre)
	}
	if edit.secondary != nil {
		for i := range *edit.secondary {
			err = errors.Join(err, settle(&(*edit.secondary)[i]))
		}
	}
	return err
}

// apply changes a song. Only values that really changed are locked.
func (e songEdit) apply(t *library.Track) {
	before := *t
	if e.kind != nil {
		t.Kind = library.Kind(*e.kind)
	}
	if e.artist != nil {
		t.Artist = cmp.Or(strings.TrimSpace(*e.artist), t.Artist)
	}
	if e.title != nil {
		t.Title = cmp.Or(strings.TrimSpace(*e.title), t.Title)
	}
	if t.Artist != before.Artist || t.Title != before.Title {
		t.Names = library.NameByPerson
	}
	if e.genre == nil && e.secondary == nil {
		return
	}

	var wanted []string
	if e.genre != nil {
		wanted = append(wanted, *e.genre)
	} else if len(t.Genres) > 0 {
		wanted = append(wanted, t.Genres[0])
	}
	if e.secondary != nil {
		wanted = append(wanted, *e.secondary...)
	} else if len(t.Genres) > 1 {
		wanted = append(wanted, t.Genres[1:]...)
	}
	var genres []string
	for _, genre := range wanted {
		if genre = strings.TrimSpace(genre); genre != "" && !slices.Contains(genres, genre) {
			genres = append(genres, genre)
		}
	}
	// A song in the review list gets the genres that the user confirms, also none at all.
	if !slices.Equal(genres, before.Genres) || len(library.NeedReview([]library.Track{before})) > 0 {
		t.Genres, t.GenreState = genres, library.GenreByPerson
	}
}

func newRestoreCmd(s *session) *cobra.Command {
	return &cobra.Command{
		Use:   "restore <song>",
		Short: messages.CliSongRestoreShort(s.words),
		Args:  s.args("<song>"),
		RunE: s.withApp(writes, func(cmd *cobra.Command, a *app.App, args []string) error {
			song, err := s.oneSong(cmd, a, args[0], library.Trashed, library.Unwanted)
			if err != nil {
				return err
			}
			if err := a.Syncer(nil).Restore(cmd.Context(), song.ID); err != nil {
				return err
			}
			return s.result(toSong(song), func() {
				s.ok(messages.CliSongRestored(s.words, messages.CliSongRestoredParams{Song: songName(song)}))
			})
		}),
	}
}
