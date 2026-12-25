// cmd/m3owsic/main.go

// m3owsic keeps YouTube Music playlists as local files.
package main

import (
	"context"
	"os"
	"os/signal"
	"syscall"

	"github.com/smegg99/m3owsic/internal/cli"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM, syscall.SIGHUP)
	defer stop()
	os.Exit(cli.Main(ctx, os.Stdin, os.Stdout, os.Stderr, os.Args[1:]))
}
