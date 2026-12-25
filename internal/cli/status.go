// internal/cli/status.go

package cli

import (
	"slices"
	"strconv"
	"time"

	"github.com/spf13/cobra"

	"github.com/smegg99/m3owsic/internal/app"
	"github.com/smegg99/m3owsic/internal/library"
	"github.com/smegg99/m3owsic/internal/messages"
	"github.com/smegg99/m3owsic/internal/store"
	"github.com/smegg99/m3owsic/internal/syncer"
)

type statusJSON struct {
	Playlists []playlistJSON `json:"playlists"`
	Genres    []playlistJSON `json:"genres"`
	Mixes     []playlistJSON `json:"mixes"`
	Songs     int            `json:"songs"`
	Unsorted  int            `json:"unsorted"`
	Uncertain int            `json:"uncertain"`
	Trashed   []songJSON     `json:"trashed"`
	Unwanted  []songJSON     `json:"unwanted"`
	Missing   []missingJSON  `json:"missing"`
	LastSync  *time.Time     `json:"last_sync"`
	Problems  []problemJSON  `json:"problems"`
}

// missingJSON is a song of a playlist that could not be downloaded.
type missingJSON struct {
	VideoID string `json:"video_id"`
	Title   string `json:"title"`
}

func newStatusCmd(s *session) *cobra.Command {
	var missing bool
	cmd := &cobra.Command{
		Use:   "status",
		Short: messages.CliStatusShort(s.words),
		Args:  cobra.NoArgs,
		RunE: s.withApp(reads, func(cmd *cobra.Command, a *app.App, _ []string) error {
			status := statusJSON{Playlists: []playlistJSON{}, Genres: []playlistJSON{}, Mixes: []playlistJSON{}}
			lists, err := a.Syncer(nil).Collect(cmd.Context())
			if err != nil {
				return err
			}
			songs := map[string]int{}
			for _, list := range lists {
				switch list.Kind {
				case library.Playlists:
					songs[list.Name] = len(list.Tracks)
				case library.Genres:
					status.Genres = append(status.Genres, playlistJSON{list.Name, len(list.Tracks)})
				case library.Mixes:
					status.Mixes = append(status.Mixes, playlistJSON{list.Name, len(list.Tracks)})
				}
			}
			for _, p := range a.Config.Playlists {
				status.Playlists = append(status.Playlists, playlistJSON{p.Name, songs[p.Name]})
			}
			var problems []store.Problem
			err = a.Store.InTx(cmd.Context(), func(tx *store.Tx) (err error) {
				problems, err = readStatus(tx, &status)
				return err
			})
			if err != nil {
				return err
			}
			status.Problems = s.problems(problems)
			return s.result(status, func() {
				if missing {
					s.showMissing(status.Missing)
				} else {
					s.showStatus(status, problems)
				}
			})
		}),
	}
	cmd.Flags().BoolVar(&missing, "missing", false, messages.CliStatusMissingFlag(s.words))
	return cmd
}

func readStatus(tx *store.Tx, status *statusJSON) ([]store.Problem, error) {
	tracks, err := tx.Tracks()
	if err != nil {
		return nil, err
	}
	var active, trashed, unwanted []library.Track
	for _, t := range tracks {
		switch t.State {
		case library.Active:
			status.Songs++
			active = append(active, t)
			if len(t.Genres) == 0 {
				status.Unsorted++
			}
		case library.Trashed:
			trashed = append(trashed, t)
		case library.Unwanted:
			unwanted = append(unwanted, t)
		case library.Duplicate:
		}
	}
	status.Trashed, status.Unwanted = toSongs(trashed), toSongs(unwanted)
	uncertain, err := pairsWith(tx, library.PairUncertain)
	if err != nil {
		return nil, err
	}
	status.Uncertain = len(uncertain)
	if status.Missing, err = readMissing(tx); err != nil {
		return nil, err
	}
	last, err := tx.LastSync()
	if err != nil {
		return nil, err
	}
	if !last.IsZero() {
		status.LastSync = &last
	}
	problems, err := tx.Problems()
	// Songs may have been reviewed since the last sync.
	problems = slices.DeleteFunc(problems, func(p store.Problem) bool { return p.Kind == syncer.ProblemReview })
	if waiting := library.NeedReview(active); len(waiting) > 0 {
		problems = append(problems, store.Problem{Kind: syncer.ProblemReview, Detail: strconv.Itoa(len(waiting))})
	}
	return problems, err
}

func readMissing(tx *store.Tx) ([]missingJSON, error) {
	failed, err := tx.Attempts()
	if err != nil {
		return nil, err
	}
	playlists, err := tx.Playlists()
	if err != nil {
		return nil, err
	}
	listed := map[string]bool{}
	for _, p := range playlists {
		entries, err := tx.Entries(p.ID)
		if err != nil {
			return nil, err
		}
		for _, e := range entries {
			listed[e.VideoID] = true
		}
	}
	missing := []missingJSON{}
	for _, f := range failed {
		if listed[f.VideoID] {
			missing = append(missing, missingJSON{f.VideoID, f.Title})
		}
	}
	return missing, nil
}

func (s *session) showMissing(missing []missingJSON) {
	var rows [][]string
	for _, m := range missing {
		rows = append(rows, []string{m.VideoID, m.Title})
	}
	s.table(messages.CliStatusMissingTitle(s.words), rows)
}

func (s *session) showStatus(status statusJSON, problems []store.Problem) {
	var rows [][]string
	for _, table := range []struct {
		title string
		lists []playlistJSON
	}{
		{messages.CliStatusPlaylists(s.words), status.Playlists},
		{messages.CliStatusGenres(s.words), status.Genres},
		{messages.CliStatusMixes(s.words), status.Mixes},
	} {
		rows = nil
		for _, list := range table.lists {
			rows = append(rows, []string{list.Name, strconv.Itoa(list.Songs)})
		}
		s.table(table.title, rows)
	}

	last := messages.CliStatusNever(s.words)
	if status.LastSync != nil {
		last = status.LastSync.Local().Format("2006-01-02 15:04")
	}
	rows = [][]string{{messages.CliStatusSongs(s.words), strconv.Itoa(status.Songs)}}
	for _, row := range []struct {
		name  string
		count int
	}{
		{messages.CliStatusUnsorted(s.words), status.Unsorted},
		{messages.CliStatusUncertain(s.words), status.Uncertain},
		{messages.CliStatusMissing(s.words), len(status.Missing)},
		{messages.CliStatusTrashed(s.words), len(status.Trashed)},
		{messages.CliStatusUnwanted(s.words), len(status.Unwanted)},
	} {
		if row.count > 0 {
			rows = append(rows, []string{row.name, strconv.Itoa(row.count)})
		}
	}
	s.table(messages.CliStatusLibrary(s.words), append(rows, []string{messages.CliStatusLastSync(s.words), last}))
	s.songTable(messages.CliStatusUnwanted(s.words), status.Unwanted)
	s.warnProblems(problems)
}

func (s *session) songTable(title string, songs []songJSON) {
	var rows [][]string
	for _, song := range songs {
		rows = append(rows, []string{song.ID.String(), song.Artist, song.Title})
	}
	s.table(title, rows)
}
