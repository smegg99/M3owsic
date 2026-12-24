// internal/app/app.go

// Package app builds everything a command needs from the config file.
package app

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/smegg99/m3owsic/internal/ask"
	"github.com/smegg99/m3owsic/internal/audio"
	"github.com/smegg99/m3owsic/internal/config"
	"github.com/smegg99/m3owsic/internal/genre"
	"github.com/smegg99/m3owsic/internal/lastfm"
	"github.com/smegg99/m3owsic/internal/library"
	"github.com/smegg99/m3owsic/internal/store"
	"github.com/smegg99/m3owsic/internal/syncer"
	"github.com/smegg99/m3owsic/internal/youtube"
)

// ErrBusy means another m3owsic is changing the library.
var ErrBusy = errors.New("another m3owsic is working on the library")

// App is one opened library with its config.
type App struct {
	Config  config.Config
	Store   *store.Store
	YouTube *youtube.Client
	Audio   audio.Tools
	Files   library.Files
	path    string // of the config
	data    string
}

// ConfigPath returns the default place of the config file.
func ConfigPath() (string, error) {
	dir, err := os.UserConfigDir()
	if err != nil {
		return "", fmt.Errorf("find config folder: %w", err)
	}
	return filepath.Join(dir, "m3owsic", "config.yaml"), nil
}

func dataDir() (string, error) {
	if dir := os.Getenv("XDG_DATA_HOME"); filepath.IsAbs(dir) {
		return filepath.Join(dir, "m3owsic"), nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("find data folder: %w", err)
	}
	return filepath.Join(home, ".local", "share", "m3owsic"), nil
}

// Open loads the config and the database. It takes no lock and uses no network.
func Open(ctx context.Context, configPath string) (*App, error) {
	cfg, err := config.Load(configPath)
	if err != nil {
		return nil, err
	}
	data, err := dataDir()
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(data, 0o700); err != nil {
		return nil, fmt.Errorf("create data folder: %w", err)
	}
	db, err := store.Open(ctx, filepath.Join(data, "m3owsic.db"))
	if err != nil {
		return nil, err
	}
	return &App{
		Config: cfg, Store: db, YouTube: newYouTube(cfg),
		Audio: audio.Tools{FFmpeg: "ffmpeg", FPCalc: "fpcalc"},
		Files: library.Files{Root: cfg.Library, Trash: filepath.Join(data, "trash")},
		path:  configPath, data: data,
	}, nil
}

func newYouTube(cfg config.Config) *youtube.Client {
	return youtube.New("yt-dlp", youtube.Login{Browser: cfg.Premium.Browser, Cookies: cfg.Premium.Cookies})
}

// WithConfig returns the same library with a config that was read again.
func (a *App) WithConfig(cfg config.Config) *App {
	other := *a
	other.Config, other.YouTube = cfg, newYouTube(cfg)
	return &other
}

// ToPlay leaves out mixes and albums, unless there is nothing else or the user wants them.
func (a *App) ToPlay(tracks []library.Track) []library.Track {
	songs := library.OnlySongs(tracks)
	if len(songs) == 0 || a.Config.LongRecordings == "show" {
		return tracks
	}
	return songs
}

// WorkDir returns the folder for unfinished files.
func (a *App) WorkDir() string { return filepath.Join(a.data, "work") }

// RuntimeDir returns the folder for files that only matter while something plays.
func (a *App) RuntimeDir() string {
	if dir := os.Getenv("XDG_RUNTIME_DIR"); filepath.IsAbs(dir) {
		return filepath.Join(dir, "m3owsic")
	}
	return filepath.Join(a.data, "run")
}

// Close closes the database.
func (a *App) Close() error { return a.Store.Close() }

// Lock keeps every other m3owsic from changing the library. The kernel drops the lock
// when the process ends, also after a crash.
func (a *App) Lock() (release func(), err error) { return a.lock("lock") }

// lockPause is the time between two attempts to get the lock.
const lockPause = 50 * time.Millisecond

// LockWait is Lock that waits for whoever holds it.
func (a *App) LockWait(ctx context.Context) (release func(), err error) {
	for {
		release, err = a.Lock()
		if !errors.Is(err, ErrBusy) {
			return release, err
		}
		if err := sleep(ctx, lockPause); err != nil {
			return nil, err
		}
	}
}

// Long runs a sync or an upgrade, which can take an hour. Only one runs at a time, but
// others can change the library while it waits for YouTube.
func (a *App) Long(ctx context.Context, progress syncer.Progress, run func(*syncer.Syncer) error) error {
	end, err := a.lock("sync.lock")
	if err != nil {
		return err
	}
	defer end()
	release, err := a.Lock()
	if err != nil {
		return err
	}
	defer func() { release() }()
	s := a.Syncer(progress)
	s.Idle = func(ctx context.Context, wait func()) error {
		release()
		release = func() {}
		wait()
		again, err := a.LockWait(ctx)
		if err == nil {
			release = again
		}
		return err
	}
	return run(s)
}

func (a *App) lock(name string) (release func(), err error) {
	file, err := os.OpenFile(filepath.Join(a.data, name), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, fmt.Errorf("open lock: %w", err)
	}
	if err := syscall.Flock(int(file.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		_ = file.Close()
		if errors.Is(err, syscall.EWOULDBLOCK) {
			return nil, ErrBusy
		}
		return nil, fmt.Errorf("lock library: %w", err)
	}
	return func() { _ = file.Close() }, nil
}

// Claude returns the client for the configured model.
func (a *App) Claude() *ask.Client {
	return ask.New(reveal(a.Config.Claude.APIKey), a.Config.Claude.Model)
}

func reveal(secret config.Secret) string {
	if secret == nil {
		return ""
	}
	return secret.Reveal()
}

func (a *App) genres(described func(done, total int)) genre.Source {
	source := genre.Source{Store: a.Store, Claude: a.Claude(), Model: a.Config.Claude.Model, Described: described}
	if key := reveal(a.Config.LastFM.APIKey); key != "" {
		source.Tagger = lastfm.New(key)
	}
	return source
}

// Sweeper finds genres for this library. described hears about the questions and saving
// about the songs that Accept writes. Both can be nil.
func (a *App) Sweeper(described func(done, total int), saving syncer.Progress) *genre.Sweeper {
	return &genre.Sweeper{Source: a.genres(described), Config: a.Config, Library: a.Syncer(saving)}
}

// WithModel returns the same library with another Claude model.
func (a *App) WithModel(model string) *App {
	other := *a
	other.Config.Claude.Model = model
	return &other
}

// Syncer returns a syncer for this library. progress can be nil.
func (a *App) Syncer(progress syncer.Progress) *syncer.Syncer {
	return syncer.New(syncer.Deps{
		Classifier: &genre.Classifier{Source: a.genres(nil), Config: a.Config.Genres},
		Store:      a.Store, Files: a.Files, YouTube: a.YouTube, Audio: a.Audio, Progress: progress,
		Config: a.Config, Work: a.WorkDir(), Covers: filepath.Join(a.data, "covers"), Now: time.Now, Sleep: sleep, Free: Free,
		Playlists: func() ([]config.Playlist, error) {
			now, err := config.Load(a.path)
			return now.Playlists, err
		},
	})
}

func sleep(ctx context.Context, d time.Duration) error {
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(d):
		return nil
	}
}

// Free returns the free space of the drive that holds path.
func Free(path string) (uint64, error) {
	var stat syscall.Statfs_t
	if err := syscall.Statfs(path, &stat); err != nil {
		return 0, err
	}
	return stat.Bavail * uint64(stat.Bsize), nil
}

// FindTrack returns the track with this ID, or every track in these states whose
// artist and title contain all words of the query.
func (a *App) FindTrack(ctx context.Context, query string, states ...library.State) ([]library.Track, error) {
	var tracks []library.Track
	err := a.Store.InTx(ctx, func(tx *store.Tx) (err error) {
		tracks, err = tx.Tracks(states...)
		return err
	})
	if err != nil {
		return nil, err
	}
	id, notNumber := strconv.ParseInt(query, 10, 64)
	words := strings.Fields(strings.ToLower(query))
	var found []library.Track
	for _, t := range tracks {
		if notNumber == nil && t.ID == library.TrackID(id) {
			return []library.Track{t}, nil
		}
		if containsAll(strings.ToLower(t.Artist+" - "+t.Title), words) {
			found = append(found, t)
		}
	}
	return found, nil
}

func containsAll(text string, words []string) bool {
	for _, word := range words {
		if !strings.Contains(text, word) {
			return false
		}
	}
	return len(words) > 0
}
