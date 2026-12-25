// internal/tui/source.go

// Package tui is the full-screen interface of m3owsic.
package tui

import (
	"context"
	"image"
	"time"

	"github.com/smegg99/m3owsic/internal/genre"
	"github.com/smegg99/m3owsic/internal/library"
	"github.com/smegg99/m3owsic/internal/youtube"
)

// Library is everything the screens show.
type Library struct {
	Songs    []library.Track
	Styles   map[library.TrackID][]string // what Claude said about each song
	Lists    []List
	Genres   []library.Genre
	Pairs    []Pair
	Missing  []string // titles that YouTube no longer has
	Problems []Problem
	LastSync time.Time
	Targets  []string                   // names of the export targets
	Models   map[library.TrackID]string // which one described each song
	Model    string                     // from the config
	Suggest  genre.GroupOptions
	ShowLong bool   // treat mixes and albums like songs
	Volume   string // how loud songs are, one of config.VolumeLevels
	Config   string // path of the config file
}

// List is a playlist, a genre, a mix or the trash.
type List struct {
	Kind    string
	Name    string
	Fixed   bool // comes from the config or from the songs, so it cannot be removed here
	Songs   []library.Track
	Waiting int // songs that are not downloaded yet
}

// Problem is something the last sync could not do. Login means that signing in helps.
type Problem struct {
	Text  string
	Login bool
}

// Pair is two songs that may be the same recording.
type Pair struct{ A, B library.Track }

// Trash is the kind of the list that holds deleted songs.
const Trash = "trash"

// Progress hears how far long work is. step names the current part of it, or is empty. A
// total of 0 means that nobody knows.
type Progress func(step string, done, total int)

// Source is everything the interface reads or does. Every call can take long, so none
// runs while a frame is drawn.
type Source interface {
	Load(ctx context.Context) (Library, error)
	Cover(ctx context.Context, t library.Track) (image.Image, error)
	// ListCover returns the cover of a playlist. Other lists have none.
	ListCover(ctx context.Context, l List) (image.Image, error)

	SetGenres(ctx context.Context, songs []library.TrackID, genres []string) error
	SetNames(ctx context.Context, song library.TrackID, artist, title string) error
	SetKind(ctx context.Context, songs []library.TrackID, kind library.Kind) error
	// Discard removes songs that no sync may download again.
	Discard(ctx context.Context, songs []library.TrackID, fate library.Fate) error
	Restore(ctx context.Context, song library.TrackID) error
	Resolve(ctx context.Context, p Pair, same bool) error

	Play(ctx context.Context, songs []library.Track) error
	Mix(ctx context.Context, description string) ([]library.Track, error)
	SaveMix(ctx context.Context, name string, songs []library.Track) error

	// AddPlaylist works beside everything else. A running sync loads the new songs too.
	AddPlaylist(ctx context.Context, link string) (name string, songs int, err error)
	// RemoveList returns how many songs left the library with the list.
	// RenameList changes the name on this computer. YouTube keeps its own.
	RenameList(ctx context.Context, l List, name string) error
	RemoveList(ctx context.Context, l List, songs library.Fate) (gone int, err error)
	Export(ctx context.Context, target string, p Progress) (copied, leftOut int, err error)
	// Sync returns one line for everything that changed.
	Sync(ctx context.Context, p Progress) (changes []string, err error)

	// Browsers are those that can be signed in to YouTube. SignIn uses one from now on, or
	// fails without a change when it has no Premium.
	Browsers() []youtube.Browser
	SignIn(ctx context.Context, b youtube.Browser) error

	// SetVolume saves a level from now on and returns how many songs changed.
	SetVolume(ctx context.Context, level string, p Progress) (songs int, err error)

	Suggest(ctx context.Context, model string, o genre.GroupOptions, p Progress) (genre.Proposal, error)
	// Recheck asks a better model about songs. moved got another main genre.
	Recheck(ctx context.Context, model string, songs []library.TrackID, p Progress) (moved int, err error)
	Arrange(ctx context.Context, d genre.Draft) (genre.Proposal, error)
	AcceptGenres(ctx context.Context, proposal genre.Proposal, p Progress) error

	// Explain turns an error into words for a person.
	Explain(err error) string
}
