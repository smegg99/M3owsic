// internal/audio/ffmpeg.go

// Package audio converts, tags and compares audio files.
package audio

import (
	"bytes"
	"context"
	"fmt"
	"os/exec"
	"strings"

	"go.senan.xyz/taglib"
)

// Tools are the programs this package runs.
type Tools struct{ FFmpeg, FPCalc string }

// format is how one export format is encoded and named.
type format struct{ encoder, extension string }

var formats = map[string]format{
	"opus": {"libopus", ".opus"},
	"aac":  {"aac", ".m4a"},
	"mp3":  {"libmp3lame", ".mp3"},
}

// Extension returns the file extension of a format or codec, with its dot.
func Extension(name string) string { return formats[name].extension }

// Remux copies the audio of in to out without converting it.
func (t Tools) Remux(ctx context.Context, in, out string) error {
	return t.ffmpeg(ctx, "-i", in, "-map", "0:a:0", "-map_metadata", "-1", "-c:a", "copy", out)
}

// Convert encodes in as opus, aac or mp3 and keeps its tags and cover. Quality is a
// bitrate such as 320k.
func (t Tools) Convert(ctx context.Context, in, out, name, quality string) error {
	f, ok := formats[name]
	if !ok {
		return fmt.Errorf("unknown audio format %q", name)
	}
	err := t.ffmpeg(ctx, "-i", in, "-map", "0:a:0", "-map_metadata", "-1", "-c:a", f.encoder, "-b:a", quality, out)
	if err != nil {
		return err
	}
	tags, err := t.ReadTags(in)
	if err != nil {
		return err
	}
	if isOpus(in) {
		tags.Gain = 0 // ffmpeg applied it to the audio
	}
	cover, err := taglib.ReadImage(in)
	if err != nil {
		return fmt.Errorf("read cover of %s: %w", in, err)
	}
	return t.WriteTags(out, tags, cover)
}

// SquareCover cuts the centered square out of an image and saves it as JPEG.
func (t Tools) SquareCover(ctx context.Context, in, out string) error {
	return t.ffmpeg(ctx, "-i", in, "-vf", "crop='min(iw,ih)':'min(iw,ih)'", "-frames:v", "1", "-q:v", "2", out)
}

func (t Tools) ffmpeg(ctx context.Context, args ...string) error {
	_, err := run(ctx, t.FFmpeg, append([]string{"-nostdin", "-v", "error", "-y"}, args...)...)
	return err
}

// run returns standard output, or an error with the last line the program printed.
func run(ctx context.Context, program string, args ...string) ([]byte, error) {
	out, _, err := output(ctx, program, args...)
	return out, err
}

// output is run for programs that also report on standard error.
func output(ctx context.Context, program string, args ...string) (out, report []byte, err error) {
	var stdout, stderr bytes.Buffer
	cmd := exec.CommandContext(ctx, program, args...)
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		if ctx.Err() != nil {
			return nil, nil, ctx.Err()
		}
		lines := strings.Split(strings.TrimSpace(stderr.String()), "\n")
		return nil, nil, fmt.Errorf("%s: %w: %s", program, err, lines[len(lines)-1])
	}
	return stdout.Bytes(), stderr.Bytes(), nil
}
