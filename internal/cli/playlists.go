// internal/cli/playlists.go

package cli

import (
	"cmp"
	"context"
	"errors"
	"slices"
	"strconv"
	"strings"

	"github.com/spf13/cobra"

	"github.com/smegg99/m3owsic/internal/app"
	"github.com/smegg99/m3owsic/internal/config"
	"github.com/smegg99/m3owsic/internal/library"
	"github.com/smegg99/m3owsic/internal/messages"
	"github.com/smegg99/m3owsic/internal/store"
	"github.com/smegg99/m3owsic/internal/syncer"
)

type playlistJSON struct {
	Name  string `json:"name"`
	Songs int    `json:"songs"`
}

func newAddCmd(s *session) *cobra.Command {
	var name string
	cmd := &cobra.Command{
		Use:   "add <link>",
		Short: messages.CliPlaylistAddShort(s.words),
		Args:  s.args("<link>"),
	}
	cmd.Flags().StringVar(&name, "name", "", messages.CliPlaylistNameFlag(s.words))
	cmd.RunE = s.withApp(reads, func(cmd *cobra.Command, a *app.App, args []string) error {
		added, err := s.addPlaylist(cmd.Context(), a, args[0], name)
		if err != nil {
			return err
		}
		return s.result(added, func() {
			s.ok(messages.CliPlaylistAdded(s.words, messages.CliPlaylistAddedParams{Name: added.Name, Songs: strconv.Itoa(added.Songs)}))
			s.console.Print(messages.CliPlaylistAddNext(s.words) + "\n")
		})
	})
	return cmd
}

// addPlaylist reads a playlist and writes it into the config. Without a name it gets its title.
func (s *session) addPlaylist(ctx context.Context, a *app.App, link, name string) (playlistJSON, error) {
	id, err := config.PlaylistID(link)
	if err != nil {
		return playlistJSON{}, err
	}
	list, err := a.YouTube.List(ctx, id)
	if err != nil {
		return playlistJSON{}, err
	}
	path, err := s.config()
	if err != nil {
		return playlistJSON{}, err
	}
	name = cmp.Or(name, list.Title)
	if err := config.AddPlaylist(path, name, link); err != nil {
		return playlistJSON{}, err
	}
	return playlistJSON{name, len(list.Items)}, a.Syncer(nil).Track(ctx, name, list)
}

func newRemoveCmd(s *session) *cobra.Command {
	var songs songFlags
	cmd := &cobra.Command{
		Use:   "remove <name>",
		Short: messages.CliPlaylistRemoveShort(s.words),
		Args:  s.args("<name>"),
	}
	cmd.Flags().BoolVar(&songs.keep, "keep-songs", false, messages.CliPlaylistKeepFlag(s.words))
	cmd.Flags().BoolVar(&songs.trash, "trash-songs", false, messages.CliPlaylistTrashFlag(s.words))
	cmd.Flags().BoolVar(&songs.remove, "delete-songs", false, messages.CliPlaylistDeleteFlag(s.words))
	cmd.RunE = s.withApp(writes, func(cmd *cobra.Command, a *app.App, args []string) error {
		p, err := s.playlist(cmd.Context(), a, args[0])
		if err == nil {
			return s.removePlaylist(cmd.Context(), a, p, songs)
		}
		saved, mixErr := a.Syncer(nil).SavedMix(cmd.Context(), args[0])
		if errors.Is(mixErr, syncer.ErrNoMix) {
			return err
		}
		if mixErr != nil {
			return mixErr
		}
		fate, err := s.decideSongs(cmd.Context(), saved.Name, songs)
		if err != nil {
			return err
		}
		done, err := a.Syncer(nil).RemoveMix(cmd.Context(), saved, fate)
		if err != nil {
			return err
		}
		return s.showRemoved(saved.Name, done)
	})
	return cmd
}

func newRenameCmd(s *session) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "rename <name> <new name>",
		Short: messages.CliPlaylistRenameShort(s.words),
		Long:  messages.CliPlaylistRenameLong(s.words),
		Args:  s.args("<name>", "<new name>"),
	}
	cmd.RunE = s.withApp(writes, func(cmd *cobra.Command, a *app.App, args []string) error {
		name := strings.TrimSpace(args[1])
		if name == "" {
			return s.badValue("<new name>", "-")
		}
		p, err := s.playlist(cmd.Context(), a, args[0])
		old := p.Name
		if err == nil {
			err = s.renamePlaylist(cmd.Context(), a, p, name)
		} else if saved, mixErr := a.Syncer(nil).SavedMix(cmd.Context(), args[0]); mixErr == nil {
			old, err = saved.Name, s.renameMix(cmd.Context(), a, saved, name)
		} else if !errors.Is(mixErr, syncer.ErrNoMix) {
			err = mixErr
		}
		if err != nil {
			return err
		}
		return s.result(map[string]string{"old": old, "name": name}, func() {
			s.ok(messages.CliPlaylistRenamed(s.words, messages.CliPlaylistRenamedParams{Old: old, Name: name}))
		})
	})
	return cmd
}

func (s *session) renamePlaylist(ctx context.Context, a *app.App, p library.Playlist, name string) error {
	path, err := s.config()
	if err != nil {
		return err
	}
	if err := config.RenamePlaylist(path, p.ID, name); err != nil {
		return err
	}
	return a.Syncer(nil).RenamePlaylist(ctx, p.ID, name)
}

func (s *session) renameMix(ctx context.Context, a *app.App, saved store.Mix, name string) error {
	path, err := s.config()
	if err != nil {
		return err
	}
	if err := a.Syncer(nil).RenameMix(ctx, saved, name); err != nil {
		return err
	}
	return config.RenameMix(path, saved.Name, name)
}

func (s *session) removePlaylist(ctx context.Context, a *app.App, p library.Playlist, songs songFlags) error {
	fate, err := s.decideSongs(ctx, p.Name, songs)
	if err != nil {
		return err
	}
	done, err := s.dropPlaylist(ctx, a, p, fate)
	if err != nil {
		return err
	}
	return s.showRemoved(p.Name, done)
}

func (s *session) dropPlaylist(ctx context.Context, a *app.App, p library.Playlist, songs library.Fate) (syncer.Result, error) {
	path, err := s.config()
	if err != nil {
		return syncer.Result{}, err
	}
	// A playlist deleted from the config by hand still waits for this decision.
	if err := config.RemovePlaylist(path, p.ID); err != nil && !errors.Is(err, config.ErrNoPlaylist) {
		return syncer.Result{}, err
	}
	return a.Syncer(nil).Untrack(ctx, p.ID, songs)
}

// songFlags are the answers about the songs of a list that is removed.
type songFlags struct{ keep, trash, remove bool }

// decideSongs asks what happens to the songs that are only in this list.
func (s *session) decideSongs(ctx context.Context, name string, f songFlags) (library.Fate, error) {
	flags := []string{"--keep-songs", "--trash-songs", "--delete-songs"}
	trash, err := s.decide(ctx, f.trash || f.remove, f.keep || f.trash && f.remove, flags,
		messages.CliPlaylistAskTrash(s.words, messages.CliPlaylistAskTrashParams{Name: name}))
	switch {
	case err != nil || !trash:
		return library.KeepSongs, err
	case f.remove:
		return library.DeleteSongs, nil
	default:
		return library.TrashSongs, nil
	}
}

func (s *session) showRemoved(name string, done syncer.Result) error {
	return s.result(map[string]any{"name": name, "trashed": toSongs(done.Trashed), "deleted": toSongs(done.Deleted)}, func() {
		if n := len(done.Deleted); n > 0 {
			s.ok(messages.CliPlaylistDeleted(s.words, messages.CliPlaylistDeletedParams{Name: name, Songs: strconv.Itoa(n)}))
			return
		}
		s.ok(messages.CliPlaylistRemoved(s.words, messages.CliPlaylistRemovedParams{Name: name, Songs: strconv.Itoa(len(done.Trashed))}))
	})
}

// playlist finds a playlist by name or ID in the config, or among those deleted from it by hand.
func (s *session) playlist(ctx context.Context, a *app.App, name string) (library.Playlist, error) {
	var all []library.Playlist
	for _, p := range a.Config.Playlists {
		id, err := config.PlaylistID(p.URL)
		if err != nil {
			return library.Playlist{}, err
		}
		all = append(all, library.Playlist{ID: id, Name: p.Name})
	}
	err := a.Store.InTx(ctx, func(tx *store.Tx) error {
		stored, err := tx.Playlists()
		for _, p := range stored {
			known := slices.ContainsFunc(all, func(have library.Playlist) bool { return have.ID == p.ID })
			if p.State != library.PlaylistKept && !known {
				all = append(all, p)
			}
		}
		return err
	})
	if err != nil {
		return library.Playlist{}, err
	}
	return s.pickPlaylist(all, name)
}

// pickPlaylist prefers an ID, then the exact name, then a name with other capital letters.
func (s *session) pickPlaylist(all []library.Playlist, name string) (library.Playlist, error) {
	var known []string
	var exact, similar []library.Playlist
	for _, p := range all {
		known = append(known, p.Name)
		switch {
		case p.ID == name:
			return p, nil
		case p.Name == name:
			exact = append(exact, p)
		case strings.EqualFold(p.Name, name):
			similar = append(similar, p)
		}
	}
	found := exact
	if len(found) == 0 {
		found = similar
	}
	switch len(found) {
	case 0:
		return library.Playlist{}, errors.New(messages.CliPlaylistUnknown(s.words, messages.CliPlaylistUnknownParams{
			Name: name, Known: strings.Join(known, ", "),
		}))
	case 1:
		return found[0], nil
	}
	text := messages.CliPlaylistSeveral(s.words, messages.CliPlaylistSeveralParams{Name: name})
	for _, p := range found {
		text += "\n  " + p.ID + "  " + p.Name
	}
	return library.Playlist{}, errors.New(text)
}
