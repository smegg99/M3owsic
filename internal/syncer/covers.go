// internal/syncer/covers.go

package syncer

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/smegg99/m3owsic/internal/youtube"
)

// coverAge is how long a playlist cover is used before YouTube is asked for it again.
const coverAge = 24 * time.Hour

// CoverFile returns where the cover of a playlist is, if it has one.
func (s *Syncer) CoverFile(playlistID string) string {
	return filepath.Join(s.Covers, playlistID+".jpg")
}

// SaveCover downloads the cover of a playlist unless there is a recent one. The old one
// stays when that fails.
func (s *Syncer) SaveCover(ctx context.Context, list youtube.Listing) error {
	file := s.CoverFile(list.ID)
	if have, err := os.Stat(file); list.Cover == "" || err == nil && s.Now().Sub(have.ModTime()) < coverAge {
		return nil
	}
	picture, err := s.YouTube.Cover(ctx, list.Cover)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(s.Covers, 0o700); err != nil {
		return fmt.Errorf("create cover folder: %w", err)
	}
	dir, err := os.MkdirTemp(s.Covers, ".new-")
	if err != nil {
		return fmt.Errorf("create cover folder: %w", err)
	}
	defer func() { _ = os.RemoveAll(dir) }()
	raw, square := filepath.Join(dir, "raw"), filepath.Join(dir, "square.jpg")
	if err := os.WriteFile(raw, picture, 0o600); err != nil {
		return fmt.Errorf("save cover: %w", err)
	}
	if err := s.Audio.SquareCover(ctx, raw, square); err != nil {
		return err
	}
	now := s.Now()
	return errors.Join(os.Chtimes(square, now, now), os.Rename(square, file))
}

func (s *Syncer) dropCover(playlistID string) error {
	if err := os.Remove(s.CoverFile(playlistID)); err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("remove cover: %w", err)
	}
	return nil
}
