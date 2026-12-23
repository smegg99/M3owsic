// internal/youtube/formats.go

package youtube

import (
	"cmp"
	"slices"
	"strings"
)

// PremiumBitrate is where the formats for Premium accounts begin, in kbps.
const PremiumBitrate = 200

// Format is one audio stream that YouTube offers.
type Format struct {
	ID, Codec string // Codec is "opus" or "aac"
	Bitrate   int    // kbps
}

// Pick returns the best format. Premium streams win, then Opus, then the bitrate,
// because standard Opus at 128 kbps sounds better than standard AAC at 130.
func Pick(formats []Format) (Format, bool) {
	if len(formats) == 0 {
		return Format{}, false
	}
	return slices.MaxFunc(formats, func(a, b Format) int {
		return cmp.Or(
			// "drc" means YouTube made quiet and loud parts more alike.
			compareBool(!strings.HasSuffix(a.ID, "-drc"), !strings.HasSuffix(b.ID, "-drc")),
			compareBool(a.Bitrate >= PremiumBitrate, b.Bitrate >= PremiumBitrate),
			compareBool(a.Codec == "opus", b.Codec == "opus"),
			cmp.Compare(a.Bitrate, b.Bitrate),
		)
	}), true
}

func compareBool(a, b bool) int {
	switch {
	case a == b:
		return 0
	case a:
		return 1
	default:
		return -1
	}
}

// codecName returns "opus", "aac", or nothing for a codec M3owsic does not store.
func codecName(name string) string {
	switch {
	case name == "opus":
		return "opus"
	case strings.HasPrefix(name, "mp4a."):
		return "aac"
	default:
		return ""
	}
}
