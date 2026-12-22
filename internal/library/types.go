// internal/library/types.go

// Package library defines what M3owsic keeps and how it is laid out on disk.
package library

import (
	"slices"
	"strconv"
	"time"
)

// TrackID identifies one recording.
type TrackID int64

func (id TrackID) String() string { return strconv.FormatInt(int64(id), 10) }

// State says where the file of a track is.
type State string

const (
	Active  State = "active"
	Trashed State = "trashed"
	// Unwanted means the user deleted the file, so it is not downloaded again.
	Unwanted State = "unwanted"
	// Duplicate means another track holds the same recording. The file waits in the trash.
	Duplicate State = "duplicate"
)

// NameState says who decided artist and title.
type NameState string

const (
	NameByRule   NameState = "rule"
	NameFinal    NameState = "final"
	NameByPerson NameState = "locked"
)

// Kind says what a recording is. It is empty until somebody looked at a long one.
type Kind string

const (
	Song  Kind = "song"
	Set   Kind = "mix" // several songs in a row
	Album Kind = "album"
	Sound Kind = "sound" // noise, rain or ambience
	Talk  Kind = "talk"
)

// Kinds are all kinds of recordings.
var Kinds = []Kind{Song, Set, Album, Sound, Talk}

const (
	// LongFrom is where a recording can be something else than one song.
	LongFrom = 6 * time.Minute
	// longSong is where it is taken as something else as long as nobody looked at it.
	longSong = 12 * time.Minute
)

// IsSong reports whether this is one song of a normal length, and not a mix or an album.
func (t Track) IsSong() bool {
	if t.Kind == "" {
		return t.Duration < longSong
	}
	return t.Kind == Song
}

// OnlySongs leaves out mixes, albums and other long recordings.
func OnlySongs(tracks []Track) []Track {
	return slices.DeleteFunc(slices.Clone(tracks), func(t Track) bool { return !t.IsSong() })
}

// NeedReview returns the songs whose genre a person has to decide. A mix or an album
// has many genres, so nobody is asked.
func NeedReview(tracks []Track) (waiting []Track) {
	for _, t := range tracks {
		if t.IsSong() && (t.GenreState == GenreReview || t.GenreState == GenreAuto && len(t.Genres) == 0) {
			waiting = append(waiting, t)
		}
	}
	return waiting
}

// GenreState says who decided the genres.
type GenreState string

const (
	GenreNone     GenreState = "none"
	GenreAuto     GenreState = "auto"
	GenreReview   GenreState = "review"
	GenreByPerson GenreState = "locked"
)

// Track is one recording and its file.
type Track struct {
	ID                             TrackID
	Artist, Title, Album, Released string
	Duration                       time.Duration
	Kind                           Kind

	// Path is relative to the library root and uses slashes.
	Path    string
	Codec   string
	Bitrate int // kbps

	Fingerprint []uint32
	Size        int64
	ModTime     time.Time

	State            State
	DuplicateOf      TrackID // set only in state Duplicate
	StateAt, AddedAt time.Time

	Names      NameState
	Genres     []string // primary first
	Mood       string
	Energy     int
	Vocals     string
	GoodFor    []string
	Confidence float64
	GenreState GenreState

	Tempo int // beats per minute, 0 before it was measured, or NoBeat

	Loudness float64 // LUFS without Gain, 0 before it was measured
	Peak     float64 // dB without Gain
	Gain     float64 // dB, how much the file tells players to change the volume
}

// NoBeat is the tempo of a song without a steady beat.
const NoBeat = -1

// Source is the YouTube video a track was downloaded from.
type Source struct {
	VideoID string
	Track   TrackID
	Album   bool // an official release, not an ordinary upload
	Gone    bool // no longer available on YouTube

	// What YouTube says about the video.
	Title, Channel string
	Tags           []string
}

// Description is what Claude thinks about a song. It changes nothing until the user
// accepts genres.
type Description struct {
	Track      TrackID
	Styles     []string // detailed genre names, best match first
	Mood       string
	Energy     int      // 1 to 5, or 0 when unknown
	Vocals     string   // none, samples or sung, or empty when unknown
	GoodFor    []string // situations that the song suits
	Confidence float64  // 0 to 1
	Model      string   // the Claude model that said this
}

// PlaylistState says whether a playlist is still synced.
type PlaylistState string

const (
	PlaylistTracked PlaylistState = "tracked"
	// PlaylistDropped means it left the config by hand, so its songs wait for a decision.
	PlaylistDropped PlaylistState = "dropped"
	// PlaylistKept means the user stopped it and wants to keep its songs.
	PlaylistKept PlaylistState = "kept"
)

// Fate is what happens to the songs of a list that is removed.
type Fate int

const (
	KeepSongs   Fate = iota
	TrashSongs       // they can be restored for a while
	DeleteSongs      // for good
)

// Playlist is a YouTube playlist.
type Playlist struct {
	ID, Name string
	State    PlaylistState
}

// Entry is one position of a playlist.
type Entry struct {
	PlaylistID, VideoID string
	Position            int
}

// Verdict is what is known about two tracks that sound alike.
type Verdict string

const (
	PairUncertain Verdict = "uncertain"
	PairSame      Verdict = "same"
	PairDifferent Verdict = "different"
)

// Pair is two videos whose recordings are close. Videos stay the same when a track
// is forgotten and downloaded again, so a verdict is never lost.
type Pair struct {
	A, B    string
	Score   float64
	Verdict Verdict
}

// Genre is one accepted genre and the detailed styles it covers.
type Genre struct {
	Name, Family string
	Styles       []string
}
