// internal/names/names_test.go

package names

import (
	"testing"

	"github.com/smegg99/m3owsic/internal/youtube"
)

func TestClean(t *testing.T) {
	for _, tc := range []struct {
		channel, title string
		want           Names
		clear          bool
	}{
		{"Kanro", "Kanro - Insomnia", Names{"Kanro", "Insomnia"}, true},
		{"DubstepGutter", "Kotori - Mintflake", Names{"Kotori", "Mintflake"}, false},
		{"BadAsBAD", "Geoxor  - Galaxy (Scrapped Full Version)", Names{"Geoxor", "Galaxy (Scrapped Full Version)"}, false},
		{"Xplosn", "Jubyphonic - Shinitai Chan [Xplosn Remix]", Names{"Jubyphonic", "Shinitai Chan [Xplosn Remix]"}, false},
		{"Avilon", "Avilon & Holo Bass - Ground Pound", Names{"Avilon & Holo Bass", "Ground Pound"}, true},
		{"Avilon", "EDM", Names{"Avilon", "EDM"}, true},
		{"X", "A - B - C", Names{"A", "B - C"}, false},
		{"X", "X - Song (Official Video) [4K]", Names{"X", "Song"}, true},
		{"X", "X - Song (official music video)", Names{"X", "Song"}, true},
		{"X", "X - Song (Music Video)", Names{"X", "Song"}, true},
		{"X", "-", Names{"X", "-"}, false},
		{"X", " - Song", Names{"X", "- Song"}, false},
		{"X", "(Official Video)", Names{"X", "(Official Video)"}, false},
		{"Alohaii - Topic", "Mizu!", Names{"Alohaii", "Mizu!"}, true},
		{"", "Song", Names{"", "Song"}, false},
	} {
		got, clear := Clean(youtube.Video{Channel: tc.channel, Title: tc.title})
		if got != tc.want || clear != tc.clear {
			t.Errorf("Clean(%q, %q) = %+v, %v, want %+v, %v", tc.channel, tc.title, got, clear, tc.want, tc.clear)
		}
	}
}

func TestCleanKeepsReleaseFields(t *testing.T) {
	got, clear := Clean(youtube.Video{
		Channel: "Kanro - Topic", Title: "Kanro - Flowers", Album: "Flowers", Track: "Flowers - Edit", Artists: []string{"Kanro", "neko boku"},
	})
	if want := (Names{"Kanro, neko boku", "Flowers - Edit"}); got != want || !clear {
		t.Errorf("release = %+v, %v, want %+v", got, clear, want)
	}
}

func TestCleanNamesEveryArtistOnce(t *testing.T) {
	got, _ := Clean(youtube.Video{Channel: "DraGonis", Album: "Glass Heart", Track: "Glass Heart", Artists: []string{"DraGonis", "Ghost Voices", "dragonis", ""}})
	if want := (Names{"DraGonis, Ghost Voices", "Glass Heart"}); got != want {
		t.Errorf("got %+v, want %+v", got, want)
	}
}
