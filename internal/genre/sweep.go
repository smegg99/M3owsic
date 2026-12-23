// internal/genre/sweep.go

package genre

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"maps"
	"slices"
	"strings"

	"github.com/smegg99/m3owsic/internal/ask"
	"github.com/smegg99/m3owsic/internal/config"
	"github.com/smegg99/m3owsic/internal/library"
	"github.com/smegg99/m3owsic/internal/store"
)

// Tagger returns what listeners call a song.
type Tagger interface {
	Tags(ctx context.Context, artist, title string) ([]string, error)
}

// Editor changes songs in the library.
type Editor interface {
	// Prepare finishes interrupted work, or fails when the library is not there.
	Prepare(ctx context.Context) error
	ChangeAll(ctx context.Context, ids []library.TrackID, edit func(*library.Track)) error
}

// Source is where descriptions come from. Tagger and Described can be nil.
// Described is called before the first song and after every part.
type Source struct {
	Store     *store.Store
	Claude    ask.Asker
	Model     string // the model that Claude asks
	Tagger    Tagger
	Described func(done, total int)
}

// Sweeper finds genres for the whole library.
type Sweeper struct {
	Source
	Config  config.Config
	Library Editor
}

// Broken is a mix or export that uses a genre which would no longer exist.
type Broken struct {
	Kind  string `json:"kind"` // mix or export
	Name  string `json:"name"`
	Genre string `json:"genre"`
}

// Proposal is what a sweep would do.
type Proposal struct {
	Draft
	Songs map[library.TrackID][]string // without songs whose genre is locked
	// Review holds songs that Claude was not sure about.
	Review, Unsorted []library.TrackID
	Broken           []Broken
}

// tagFailures in a row mean that Last.fm does not work now.
const tagFailures = 3

// ErrNoSongs means there is nothing to sort yet.
var ErrNoSongs = errors.New("there are no songs in the library")

// known is everything a sweep reads from the database.
type known struct {
	tracks       []library.Track // active ones
	sources      map[library.TrackID]library.Source
	descriptions map[library.TrackID]library.Description
	genres       []library.Genre
}

func (s Source) load(ctx context.Context) (k known, err error) {
	err = s.Store.InTx(ctx, func(tx *store.Tx) error {
		var sources []library.Source
		var errs [4]error
		k.tracks, errs[0] = tx.Tracks(library.Active)
		sources, errs[1] = tx.Sources()
		k.descriptions, errs[2] = tx.Descriptions()
		k.genres, errs[3] = tx.Genres()
		k.sources = make(map[library.TrackID]library.Source, len(sources))
		for _, source := range sources {
			k.sources[source.Track] = source
		}
		return errors.Join(errs[:]...)
	})
	return k, err
}

func (k known) song(t library.Track) Song {
	source := k.sources[t.ID]
	return Song{ID: t.ID, Artist: t.Artist, Title: t.Title, Album: t.Album, Video: source.Title, Channel: source.Channel, Tags: source.Tags}
}

// songs collects what Claude is told. The tags of Last.fm only help, so a song without
// them is used anyway.
func (s Source) songs(ctx context.Context, k known, tracks []library.Track) ([]Song, error) {
	songs := make([]Song, len(tracks))
	failures := 0
	for i, t := range tracks {
		songs[i] = k.song(t)
		if s.Tagger == nil || failures == tagFailures {
			continue
		}
		tags, err := s.Tagger.Tags(ctx, t.Artist, t.Title)
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if err != nil {
			failures++
			continue
		}
		failures = 0
		songs[i].Tags = append(tags, songs[i].Tags...)
	}
	return songs, nil
}

// describe asks about these tracks and saves every part at once.
func (s Source) describe(ctx context.Context, k known, tracks []library.Track) error {
	songs, err := s.songs(ctx, k, tracks)
	if err != nil {
		return err
	}
	finished := 0
	if s.Described != nil && len(songs) > 0 {
		s.Described(0, len(songs))
	}
	return Describe(ctx, s.Claude, songs, func(all []library.Description) error {
		err := s.Store.InTx(ctx, func(tx *store.Tx) error {
			now, err := tx.Descriptions()
			if err != nil {
				return err
			}
			for _, d := range all {
				d.Model = s.Model
				// A better model can have answered in the meantime.
				if other := now[d.Track]; other.Model != k.descriptions[d.Track].Model && ask.Better(other.Model, s.Model) {
					k.descriptions[d.Track] = other
					continue
				}
				k.descriptions[d.Track] = d
				if err := tx.SaveDescription(d); err != nil {
					return err
				}
			}
			return nil
		})
		finished += len(all)
		if s.Described != nil {
			s.Described(finished, len(songs))
		}
		return err
	})
}

// Propose finds genres for the library and writes nothing but descriptions. The same
// question gets the same proposal until it is accepted or forgotten, so a user can look
// at it first and accept exactly that.
func (s *Sweeper) Propose(ctx context.Context, o GroupOptions, redescribe bool) (Proposal, error) {
	k, err := s.load(ctx)
	if err != nil {
		return Proposal{}, err
	}
	if len(k.tracks) == 0 {
		return Proposal{}, ErrNoSongs
	}
	ask := s.unknown(k)
	if redescribe {
		ask = k.tracks
	}
	if err := s.describe(ctx, k, ask); err != nil {
		return Proposal{}, err
	}

	styles, o, question, err := s.question(k, o)
	if err != nil {
		return Proposal{}, err
	}
	var genres []library.Genre
	err = s.Store.InTx(ctx, func(tx *store.Tx) (err error) {
		genres, err = tx.Proposal(question)
		return err
	})
	if errors.Is(err, store.ErrNotFound) {
		if genres, err = Group(ctx, s.Claude, styles, o); err != nil {
			return Proposal{}, err
		}
		err = s.Store.InTx(ctx, func(tx *store.Tx) error { return tx.SaveProposal(question, genres) })
	}
	if err != nil {
		return Proposal{}, err
	}
	return s.arrange(k, Draft{Genres: genres}), nil
}

// question returns what Claude is asked for a list of genres, and a name for it.
func (s *Sweeper) question(k known, o GroupOptions) ([]StyleCount, GroupOptions, string, error) {
	o.Keep = s.keep(k)
	styles := k.styles(s.Config.Genres.ReviewBelow)
	name, err := digest(styles, o)
	return styles, o, name, err
}

// Cost is what a sweep would ask Claude.
type Cost struct {
	Songs, All int
	List       bool // false when the list of genres is already there
}

// Cost asks nothing.
func (s *Sweeper) Cost(ctx context.Context, o GroupOptions, redescribe bool) (Cost, error) {
	k, err := s.load(ctx)
	if err != nil {
		return Cost{}, err
	}
	c := Cost{Songs: len(s.unknown(k)), All: len(k.tracks), List: true}
	if redescribe {
		c.Songs = c.All
	}
	if c.Songs > 0 || c.All == 0 {
		return c, nil
	}
	_, _, question, err := s.question(k, o)
	if err != nil {
		return c, err
	}
	err = s.Store.InTx(ctx, func(tx *store.Tx) error {
		_, err := tx.Proposal(question)
		return err
	})
	if c.List = errors.Is(err, store.ErrNotFound); c.List {
		err = nil
	}
	return c, err
}

// unknown returns the songs without a description, and those that a weaker model described.
func (s *Sweeper) unknown(k known) (songs []library.Track) {
	for _, t := range k.tracks {
		if s.knowsMore(k, t) {
			songs = append(songs, t)
		}
	}
	return songs
}

func digest(styles []StyleCount, o GroupOptions) (string, error) {
	body, err := json.Marshal([]any{styles, o})
	sum := sha256.Sum256(body)
	return hex.EncodeToString(sum[:]), err
}

// described returns what Claude said about the songs it was sure of, or about all songs
// when it was sure of none. For an artist it does not know, it guesses the genre that
// most of the other songs have, and such guesses would make that genre look bigger.
func (k known) described(sure float64) []library.Description {
	certain := slices.DeleteFunc(k.all(), func(d library.Description) bool { return d.Confidence < sure })
	if len(certain) == 0 {
		return k.all()
	}
	return certain
}

func (k known) all() (all []library.Description) {
	for _, t := range k.tracks {
		if d, ok := k.descriptions[t.ID]; ok {
			all = append(all, d)
		}
	}
	return all
}

// styles counts every style, most common first. A style that Claude only guessed has no songs.
func (k known) styles(sure float64) (counted []StyleCount) {
	index := map[string]int{}
	count := func(all []library.Description, songs int) {
		for _, d := range all {
			for _, style := range d.Styles {
				i, ok := index[strings.ToLower(style)]
				if !ok {
					i = len(counted)
					index[strings.ToLower(style)] = i
					counted = append(counted, StyleCount{Style: style})
				}
				counted[i].Songs += songs
			}
		}
	}
	count(k.described(sure), 1)
	count(k.all(), 0)
	slices.SortStableFunc(counted, func(a, b StyleCount) int { return cmp.Compare(b.Songs, a.Songs) })
	return counted
}

// keep returns the genre names that mixes, exports and locked songs use.
func (s *Sweeper) keep(k known) []string {
	var names []string
	for _, name := range slices.Sorted(maps.Keys(s.Config.Mixes)) {
		mix := s.Config.Mixes[name]
		names = append(append(names, mix.Genres...), mix.Exclude...)
	}
	for _, use := range s.exported(k) {
		names = append(names, use.Genre)
	}
	return slices.DeleteFunc(unique(append(names, k.locked()...)), isUnsorted)
}

// isUnsorted recognizes the list of songs without a genre, which mixes and exports can use.
func isUnsorted(name string) bool { return strings.EqualFold(name, library.Unsorted) }

func (k known) locked() (names []string) {
	for _, t := range k.tracks {
		if t.GenreState == library.GenreByPerson {
			names = append(names, t.Genres...)
		}
	}
	return names
}

// exported returns the genres that exports include today.
func (s *Sweeper) exported(k known) (uses []Broken) {
	today := append(names(k.genres), k.locked()...)
	for _, target := range slices.Sorted(maps.Keys(s.Config.Export)) {
		for _, include := range s.Config.Export[target].Include {
			name, explicit := strings.CutPrefix(include, "genre:")
			if explicit || has(today, name) {
				uses = append(uses, Broken{"export", target, name})
			}
		}
	}
	return uses
}

// names returns every name that selects one of these genres.
func names(genres []library.Genre) (all []string) {
	for _, g := range genres {
		all = append(all, g.Name)
		if g.Family != "" {
			all = append(all, g.Family)
		}
	}
	return all
}

func has(names []string, name string) bool {
	return slices.ContainsFunc(names, func(n string) bool { return strings.EqualFold(n, name) })
}

// Arrange returns the proposal for genres that the user changed. It does not ask Claude.
func (s *Sweeper) Arrange(ctx context.Context, d Draft) (Proposal, error) {
	k, err := s.load(ctx)
	if err != nil {
		return Proposal{}, err
	}
	return s.arrange(k, d), nil
}

func (s *Sweeper) arrange(k known, d Draft) Proposal {
	p := Proposal{Draft: d, Songs: map[library.TrackID][]string{}}
	narrow := k.narrow(d.Genres, s.Config.Genres.ReviewBelow)
	for _, t := range k.tracks {
		if t.GenreState == library.GenreByPerson {
			continue
		}
		apply(&t, k.descriptions[t.ID], d.Genres, s.Config.Genres, narrow)
		p.Songs[t.ID] = t.Genres
		if t.GenreState == library.GenreReview {
			p.Review = append(p.Review, t.ID)
		}
		if len(t.Genres) == 0 {
			p.Unsorted = append(p.Unsorted, t.ID)
		}
	}

	left := append(names(d.Genres), d.follow(k.locked())...)
	left = append(left, library.Unsorted)
	for _, name := range slices.Sorted(maps.Keys(s.Config.Mixes)) {
		mix := s.Config.Mixes[name]
		for _, genre := range slices.Concat(mix.Genres, mix.Exclude) {
			if !has(left, genre) {
				p.Broken = append(p.Broken, Broken{"mix", name, genre})
			}
		}
	}
	for _, use := range s.exported(k) {
		if !has(left, use.Genre) {
			p.Broken = append(p.Broken, use)
		}
	}
	return p
}

// apply gives a track what its description and the genres say. A locked genre stays. A song
// that Claude was not sure about waits for a person without a genre.
func apply(t *library.Track, d library.Description, genres []library.Genre, o config.Genres, n narrow) {
	t.Mood, t.Energy, t.Vocals, t.GoodFor = d.Mood, d.Energy, d.Vocals, d.GoodFor
	if t.GenreState == library.GenreByPerson {
		return
	}
	t.Confidence = d.Confidence
	if d.Confidence < o.ReviewBelow {
		t.Genres, t.GenreState = nil, library.GenreReview
		return
	}
	t.Genres, t.GenreState = Assign(d.Styles, genres, o.MaxSecondary, n), library.GenreAuto
}

// Accept saves the genres and writes them into every song and playlist file. Songs
// count as unsorted until then, so a sync finishes the work when this is interrupted.
func (s *Sweeper) Accept(ctx context.Context, p Proposal) error {
	// First, because finishing the work of an older sweep brings back its genres.
	if err := s.Library.Prepare(ctx); err != nil {
		return err
	}
	err := s.Store.InTx(ctx, func(tx *store.Tx) error {
		tracks, err := tx.Tracks(library.Active)
		if err != nil {
			return err
		}
		for _, t := range tracks {
			if t.GenreState == library.GenreByPerson {
				continue
			}
			t.GenreState = library.GenreNone
			if err := tx.SaveTrack(&t); err != nil {
				return err
			}
		}
		return errors.Join(tx.ReplaceGenres(p.Genres), tx.DeleteProposal())
	})
	if err != nil {
		return err
	}
	k, err := s.load(ctx)
	if err != nil {
		return err
	}
	ids := make([]library.TrackID, len(k.tracks))
	for i, t := range k.tracks {
		ids[i] = t.ID
	}
	narrow := k.narrow(p.Genres, s.Config.Genres.ReviewBelow)
	return s.Library.ChangeAll(ctx, ids, func(t *library.Track) {
		if t.GenreState == library.GenreByPerson {
			t.Genres = p.follow(t.Genres)
		}
		if d, ok := k.descriptions[t.ID]; ok {
			apply(t, d, p.Genres, s.Config.Genres, narrow)
		}
	})
}

// Forget drops the proposal, so the next sweep asks for a new one.
func (s *Sweeper) Forget(ctx context.Context) error {
	return s.Store.InTx(ctx, func(tx *store.Tx) error { return tx.DeleteProposal() })
}
