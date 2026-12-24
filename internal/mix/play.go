// internal/mix/play.go

package mix

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/smegg99/m3owsic/internal/library"
)

// ErrNoSongs means there is nothing to play.
var ErrNoSongs = errors.New("there are no songs to play")

// Player starts a music player. Without a command it is the default app for playlists.
type Player struct {
	Command    []string // {playlist} stands for the playlist file
	RuntimeDir string   // holds the playlist file
	In         io.Reader
	Out        io.Writer
}

// Play opens the songs in the given order and waits for the command to end. Most
// graphical players hand over to a running window and return at once.
func (p Player) Play(ctx context.Context, tracks []library.Track, root string) error {
	var list strings.Builder
	list.WriteString("#EXTM3U\n")
	songs := 0
	for _, t := range tracks {
		path := filepath.Join(root, filepath.FromSlash(t.Path))
		if _, err := os.Stat(path); err != nil {
			continue // many players stop at a file that is missing
		}
		songs++
		fmt.Fprintf(&list, "#EXTINF:%d,%s - %s\n%s\n", int(t.Duration.Seconds()), oneLine(t.Artist), oneLine(t.Title), path)
	}
	if songs == 0 {
		return ErrNoSongs
	}
	if err := os.MkdirAll(p.RuntimeDir, 0o700); err != nil {
		return fmt.Errorf("create playlist: %w", err)
	}
	file := filepath.Join(p.RuntimeDir, "play.m3u8")
	if err := os.WriteFile(file, []byte(list.String()), 0o600); err != nil {
		return fmt.Errorf("create playlist: %w", err)
	}
	command := p.Command
	if len(command) == 0 {
		command = []string{"xdg-open", "{playlist}"}
	}
	args := make([]string, len(command))
	for i, arg := range command {
		args[i] = strings.ReplaceAll(arg, "{playlist}", file)
	}
	player := exec.CommandContext(ctx, args[0], args[1:]...)
	player.Stdin, player.Stdout, player.Stderr = p.In, p.Out, p.Out
	if err := player.Run(); err != nil {
		return fmt.Errorf("start %s: %w", args[0], err)
	}
	return nil
}

func oneLine(text string) string { return strings.Join(strings.Fields(text), " ") }
