// internal/library/files.go

package library

import (
	"context"
	"errors"
	"fmt"
	"hash/fnv"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"syscall"
)

// Files moves songs in and out of the library folder.
type Files struct {
	Root  string
	Trash string // outside Root, so that a phone sync does not copy it
}

// Abs returns the full path of a library path.
func (f Files) Abs(rel string) string { return filepath.Join(f.Root, filepath.FromSlash(rel)) }

func (f Files) trashed(t Track) string {
	return filepath.Join(f.Trash, t.ID.String()+filepath.Ext(t.Path))
}

// partOf names the unfinished copy of a file. Each file has its own, because songs of
// one artist are written at the same time.
func partOf(path string) string {
	name := fnv.New64a()
	_, _ = name.Write([]byte(filepath.Base(path)))
	return filepath.Join(filepath.Dir(path), fmt.Sprintf(".m3owsic-%x.part", name.Sum64()))
}

// Missing reports whether an error of a file operation means that no such file exists.
func Missing(err error) bool {
	// ENOTDIR means that a file stands where a folder of the path should be.
	return errors.Is(err, fs.ErrNotExist) || errors.Is(err, syscall.ENOTDIR)
}

// Place copies src to a new library path and never overwrites a file.
func (f Files) Place(ctx context.Context, src, rel string) error {
	if err := absent(f.Abs(rel)); err != nil {
		return err
	}
	return copyFile(ctx, src, f.Abs(rel), true)
}

// Replace copies src over a file that M3owsic owns.
func (f Files) Replace(ctx context.Context, src, rel string) error {
	return copyFile(ctx, src, f.Abs(rel), true)
}

// CopyOut copies a library file to a path outside the library. The copy is temporary, so
// it does not have to survive a power loss.
func (f Files) CopyOut(ctx context.Context, rel, dst string) error {
	return copyFile(ctx, f.Abs(rel), dst, false)
}

func absent(path string) error {
	if _, err := os.Lstat(path); err == nil {
		return fmt.Errorf("%s: %w", path, fs.ErrExist)
	} else if !Missing(err) {
		return err
	}
	return nil
}

// copyFile makes dst appear at once and complete, through a temporary file beside it. A
// durable copy is on the disk when copyFile returns, which is slow.
func copyFile(ctx context.Context, src, dst string, durable bool) (err error) {
	part := partOf(dst)
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return fmt.Errorf("create folder: %w", err)
	}
	in, err := os.Open(src)
	if err != nil {
		return fmt.Errorf("copy: %w", err)
	}
	defer func() { _ = in.Close() }()
	out, err := os.OpenFile(part, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o644)
	if err != nil {
		return fmt.Errorf("copy: %w", err)
	}
	defer func() {
		if err != nil {
			_ = os.Remove(part)
		}
	}()
	_, err = io.Copy(out, reader{ctx, in})
	if err == nil && durable {
		err = out.Sync()
	}
	if err = errors.Join(err, out.Close()); err != nil {
		return fmt.Errorf("copy %s: %w", src, err)
	}
	if err = os.Rename(part, dst); err != nil {
		return fmt.Errorf("copy %s: %w", src, err)
	}
	if !durable {
		return nil
	}
	// Without this, a power loss could forget the new name after the database kept it.
	folder, err := os.Open(filepath.Dir(dst))
	if err != nil {
		return fmt.Errorf("copy %s: %w", src, err)
	}
	return errors.Join(folder.Sync(), folder.Close())
}

// reader stops a long copy when its context ends.
type reader struct {
	ctx context.Context
	r   io.Reader
}

func (r reader) Read(p []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.r.Read(p)
}

// ToTrash moves the file of a track out of the library.
func (f Files) ToTrash(ctx context.Context, t Track) error {
	if err := f.CopyToTrash(ctx, f.Abs(t.Path), t); err != nil {
		return err
	}
	return f.Remove(t.Path)
}

// CopyToTrash stores any file as the trashed file of a track. It replaces a file
// that an interrupted run left there.
func (f Files) CopyToTrash(ctx context.Context, src string, t Track) error {
	return copyFile(ctx, src, f.trashed(t), true)
}

// InTrash reports whether the trashed file of a track still exists.
func (f Files) InTrash(t Track) bool { return absent(f.trashed(t)) != nil }

// FromTrash moves the file of a track back to its path.
func (f Files) FromTrash(ctx context.Context, t Track) error {
	if err := f.Place(ctx, f.trashed(t), t.Path); err != nil {
		return err
	}
	return f.EmptyTrash(t)
}

// EmptyTrash deletes the trashed file of a track.
func (f Files) EmptyTrash(t Track) error { return f.remove(f.trashed(t)) }

// Remove deletes a library file. A missing file is not an error.
func (f Files) Remove(rel string) error { return f.remove(f.Abs(rel)) }

// Discard deletes what an interrupted copy to this path left behind. A file of another
// size is not that copy, so it stays.
func (f Files) Discard(rel string, size int64) error {
	path := f.Abs(rel)
	if err := f.remove(partOf(path)); err != nil {
		return err
	}
	info, err := os.Lstat(path)
	if Missing(err) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("check file: %w", err)
	}
	if info.Size() != size {
		return nil
	}
	return f.remove(path)
}

func (f Files) remove(path string) error {
	if err := os.Remove(path); err != nil && !Missing(err) {
		return fmt.Errorf("remove file: %w", err)
	}
	f.removeEmpty(filepath.Dir(path))
	return nil
}

// removeEmpty deletes an artist folder that lost its last song.
func (f Files) removeEmpty(dir string) {
	if filepath.Dir(dir) == filepath.Join(f.Root, "Library") {
		// Rmdir fails on a file and on a folder that still holds something, which is intended.
		_ = syscall.Rmdir(dir)
	}
}
