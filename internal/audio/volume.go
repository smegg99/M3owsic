// internal/audio/volume.go

package audio

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

const (
	silence  = -70 // LUFS, the lowest value a measurement gives
	headroom = -1  // dB, the highest peak of a song that was made louder

	// Places in the first page of an Opus file, from RFC 3533 and RFC 7845.
	pageHeader  = 27
	pageSum     = 22
	pageParts   = 26
	headGain    = 16
	gainPerStep = 1.0 / 256 // dB
)

var errNotOpus = errors.New("not an Opus file")

// Loudness returns how loud a song sounds (LUFS) and its highest peak (dB), both without
// the gain that is set for players.
func (t Tools) Loudness(ctx context.Context, path string) (loudness, peak float64, err error) {
	_, report, err := output(ctx, t.FFmpeg, "-nostdin", "-hide_banner", "-nostats", "-i", path,
		"-map", "0:a:0", "-af", "ebur128=peak=sample:framelog=quiet", "-f", "null", "-")
	if err != nil {
		return 0, 0, err
	}
	if loudness, err = reported(report, "I:"); err == nil {
		peak, err = reported(report, "Peak:")
	}
	if err != nil {
		return 0, 0, fmt.Errorf("measure loudness of %s: %w", path, err)
	}
	if isOpus(path) { // ffmpeg already applied it
		gain, err := readGain(path)
		if err != nil {
			return 0, 0, err
		}
		loudness, peak = loudness-gain, peak-gain
	}
	return max(silence, loudness), max(silence, peak), nil
}

// reported finds a value in the summary, which is the last thing ffmpeg prints.
func reported(report []byte, name string) (float64, error) {
	_, rest, _ := strings.Cut(string(report[max(0, bytes.LastIndex(report, []byte("Summary:"))):]), " "+name)
	words := strings.Fields(rest)
	if len(words) == 0 {
		return 0, fmt.Errorf("ffmpeg did not report %q", name)
	}
	return strconv.ParseFloat(words[0], 64)
}

// Gain returns the change in dB that brings a song to the target. A song only gets louder
// as far as it does not distort.
func Gain(loudness, peak, target float64) float64 {
	if loudness <= silence {
		return 0
	}
	gain := target - loudness
	if gain > 0 {
		gain = max(0, min(gain, headroom-peak))
	}
	return math.Round(gain*10) / 10
}

func isOpus(path string) bool { return filepath.Ext(path) == formats["opus"].extension }

// SetGain writes the gain into the header of an Opus file, which every player has to
// apply. The audio stays as it is, and a gain of 0 undoes it.
func (Tools) SetGain(path string, gain float64) error { return writeGain(path, gain) }

func writeGain(path string, gain float64) (err error) {
	file, err := os.OpenFile(path, os.O_RDWR, 0)
	if err != nil {
		return fmt.Errorf("set volume: %w", err)
	}
	defer func() { err = errors.Join(err, file.Close()) }()
	page, at, err := firstPage(file)
	if err != nil {
		return fmt.Errorf("set volume of %s: %w", path, err)
	}
	steps := uint16(int16(math.Round(gain / gainPerStep)))
	if binary.LittleEndian.Uint16(page[at:]) == steps {
		return nil
	}
	binary.LittleEndian.PutUint16(page[at:], steps)
	binary.LittleEndian.PutUint32(page[pageSum:], 0)
	binary.LittleEndian.PutUint32(page[pageSum:], checksum(page))
	// The page is far smaller than a disk block, so it is written completely or not at all.
	if _, err := file.WriteAt(page, 0); err != nil {
		return fmt.Errorf("set volume: %w", err)
	}
	return nil
}

func readGain(path string) (float64, error) {
	file, err := os.Open(path)
	if err != nil {
		return 0, fmt.Errorf("read volume: %w", err)
	}
	defer func() { _ = file.Close() }()
	page, at, err := firstPage(file)
	if err != nil {
		return 0, fmt.Errorf("read volume of %s: %w", path, err)
	}
	return float64(int16(binary.LittleEndian.Uint16(page[at:]))) * gainPerStep, nil
}

// firstPage returns the page that holds only the Opus header, and where its gain is.
func firstPage(file io.ReaderAt) (page []byte, gainAt int, err error) {
	start := make([]byte, pageHeader+1)
	if _, err := file.ReadAt(start, 0); err != nil {
		return nil, 0, errors.Join(errNotOpus, err)
	}
	if string(start[:4]) != "OggS" || start[pageParts] != 1 {
		return nil, 0, errNotOpus
	}
	body := pageHeader + 1
	page = make([]byte, body+int(start[pageHeader]))
	if _, err := file.ReadAt(page, 0); err != nil {
		return nil, 0, errors.Join(errNotOpus, err)
	}
	if !bytes.HasPrefix(page[body:], []byte("OpusHead")) || len(page) < body+headGain+2 {
		return nil, 0, errNotOpus
	}
	return page, body + headGain, nil
}

// checksum is the CRC of Ogg. Package hash/crc32 only has the kind with reversed bits.
func checksum(page []byte) (sum uint32) {
	for _, b := range page {
		sum ^= uint32(b) << 24
		for range 8 {
			top := sum >> 31
			sum = sum<<1 ^ top*0x04c11db7
		}
	}
	return sum
}
