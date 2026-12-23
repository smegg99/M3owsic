// internal/names/names.go

// Package names finds the real artist and title behind an upload.
package names

import (
	"regexp"
	"slices"
	"strings"

	"github.com/smegg99/m3owsic/internal/youtube"
)

// Names is what a song is called.
type Names struct{ Artist, Title string }

// noise is a bracketed note about the video, not about the song.
var noise = regexp.MustCompile(`(?i)\s*[(\[](?:(?:official )?(?:music )?(?:video|audio)|lyrics?(?: video)?|visuali[sz]er|mv|hd|hq|4k)[)\]]`)

// Clean returns the names, and false when a rule cannot be sure of them.
func Clean(v youtube.Video) (n Names, clear bool) {
	channel := strings.TrimSuffix(v.Channel, " - Topic")
	if v.IsRelease() {
		artist := strings.Join(distinct(v.Artists), ", ")
		if artist == "" {
			artist = channel
		}
		return Names{artist, v.Track}, artist != ""
	}

	title := strings.TrimSpace(noise.ReplaceAllString(v.Title, ""))
	if title == "" {
		return Names{channel, strings.TrimSpace(v.Title)}, false
	}
	artist, song, split := strings.Cut(title, " - ")
	artist, song = strings.TrimSpace(artist), strings.TrimSpace(song)
	if !split || artist == "" || song == "" {
		return Names{channel, title}, channel != "" && !strings.HasPrefix(title, "-")
	}
	// An artist uploading their own song is clear. A promotion channel is not:
	// it can write "Artist - Title" or "Title - Artist".
	own := channel != "" && strings.Contains(strings.ToLower(artist), strings.ToLower(channel))
	return Names{artist, song}, own && !strings.Contains(song, " - ")
}

// distinct drops repeated artists, because YouTube names one for each role in a song.
func distinct(artists []string) (kept []string) {
	for _, artist := range artists {
		if artist != "" && !slices.ContainsFunc(kept, func(k string) bool { return strings.EqualFold(k, artist) }) {
			kept = append(kept, artist)
		}
	}
	return kept
}
