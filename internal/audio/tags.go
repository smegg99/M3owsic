// internal/audio/tags.go

package audio

import (
	"bytes"
	"fmt"
	"image"
	_ "image/jpeg" // the format of our covers
	_ "image/png"  // covers that another program added
	"strconv"
	"strings"

	"go.senan.xyz/taglib"
)

// energyTag is not a standard tag, but players show it as an extra field.
const energyTag = "ENERGY"

// gainTag is read by players that know ReplayGain. Opus has a place in its header instead.
const (
	gainTag  = "REPLAYGAIN_TRACK_GAIN"
	gainUnit = " dB"
)

// Tags is everything M3owsic writes into a file.
type Tags struct {
	Artist, Title, Album, Released, URL, Mood string
	Genres                                    []string // primary first, because some players show only one
	Energy, Tempo                             int      // 0 when unknown
	Gain                                      float64  // dB, how much a player changes the volume
}

// WriteTags replaces all tags. A nil cover keeps the current one.
func (Tools) WriteTags(path string, t Tags, cover []byte) error {
	tags := map[string][]string{}
	for key, value := range map[string]string{
		taglib.Artist: t.Artist, taglib.Title: t.Title, taglib.Album: t.Album,
		taglib.Date: t.Released, taglib.Comment: t.URL, taglib.Mood: t.Mood,
	} {
		if value != "" {
			tags[key] = []string{value}
		}
	}
	if len(t.Genres) > 0 {
		tags[taglib.Genre] = t.Genres
	}
	if t.Energy > 0 {
		tags[energyTag] = []string{strconv.Itoa(t.Energy)}
	}
	if t.Tempo > 0 {
		tags[taglib.BPM] = []string{strconv.Itoa(t.Tempo)}
	}
	if t.Gain != 0 && !isOpus(path) {
		tags[gainTag] = []string{strconv.FormatFloat(t.Gain, 'f', 2, 64) + gainUnit}
	}
	if err := taglib.WriteTags(path, tags, taglib.Clear); err != nil {
		return fmt.Errorf("write tags of %s: %w", path, err)
	}
	if isOpus(path) {
		if err := writeGain(path, t.Gain); err != nil {
			return err
		}
	}
	if cover == nil {
		return nil
	}
	if err := taglib.WriteImage(path, cover); err != nil {
		return fmt.Errorf("write cover of %s: %w", path, err)
	}
	return nil
}

// ReadCover returns the picture inside a song.
func (Tools) ReadCover(path string) (image.Image, error) {
	body, err := taglib.ReadImage(path)
	if err != nil {
		return nil, fmt.Errorf("read cover of %s: %w", path, err)
	}
	cover, _, err := image.Decode(bytes.NewReader(body))
	if err != nil {
		return nil, fmt.Errorf("read cover of %s: %w", path, err)
	}
	return cover, nil
}

// ReadTags reads what WriteTags wrote, or what another program changed.
func (Tools) ReadTags(path string) (Tags, error) {
	tags, err := taglib.ReadTags(path)
	if err != nil {
		return Tags{}, fmt.Errorf("read tags of %s: %w", path, err)
	}
	first := func(key string) string {
		if values := tags[key]; len(values) > 0 {
			return values[0]
		}
		return ""
	}
	// A missing or foreign value means that the number is unknown.
	energy, _ := strconv.Atoi(first(energyTag))
	tempo, _ := strconv.Atoi(first(taglib.BPM))
	gain, _ := strconv.ParseFloat(strings.TrimSuffix(first(gainTag), gainUnit), 64)
	if isOpus(path) {
		if gain, err = readGain(path); err != nil {
			return Tags{}, err
		}
	}
	return Tags{
		Artist: first(taglib.Artist), Title: first(taglib.Title), Album: first(taglib.Album),
		Released: first(taglib.Date), URL: first(taglib.Comment), Mood: first(taglib.Mood),
		Genres: tags[taglib.Genre], Energy: energy, Tempo: tempo, Gain: gain,
	}, nil
}
