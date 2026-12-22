// internal/library/paths.go

package library

import (
	"fmt"
	"path"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"
)

// maxName leaves room for a suffix and an extension below the usual 255 bytes.
const maxName = 120

// reserved are names that Windows and some USB devices cannot store.
var reserved = regexp.MustCompile(`(?i)^(con|prn|aux|nul|com[0-9]|lpt[0-9])(\..*)?$`)

// Printable makes text from outside safe to show in a terminal. Control characters
// could move the cursor or change the title of the window.
func Printable(s string) string {
	return strings.Join(strings.FieldsFunc(s, func(r rune) bool { return unicode.IsControl(r) || unicode.IsSpace(r) }), " ")
}

// SafeName turns any text into one path element that FAT and Android accept.
func SafeName(s string) string {
	s = strings.Map(func(r rune) rune {
		if r == utf8.RuneError || unicode.IsControl(r) || strings.ContainsRune(`<>:"/\|?*`, r) {
			return '_'
		}
		return r
	}, s)
	if len(s) > maxName {
		end := maxName
		for !utf8.RuneStart(s[end]) {
			end--
		}
		s = s[:end]
	}
	s = strings.Trim(s, " .")
	if s == "" {
		return "Unknown"
	}
	if reserved.MatchString(s) {
		s += "_"
	}
	return s
}

// TrackPath returns a free path for a song, relative to the library root.
// taken must ignore case, because FAT does.
func TrackPath(artist, title, ext string, taken func(path string) bool) string {
	return freeName(path.Join("Library", SafeName(artist), SafeName(title)), ext, taken)
}

func freeName(base, ext string, taken func(name string) bool) string {
	name := base + ext
	for n := 2; taken(name); n++ {
		name = fmt.Sprintf("%s (%d)%s", base, n, ext)
	}
	return name
}
