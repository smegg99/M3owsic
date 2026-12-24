// internal/export/apply.go

package export

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"path"
	"path/filepath"
	"strings"
	"syscall"

	"github.com/smegg99/m3owsic/internal/config"
)

// Converter makes a song file in another format, with its tags and cover.
type Converter interface {
	Convert(ctx context.Context, in, out, format, quality string) error
}

// Exporter carries out plans. Copied can be nil and is called after every new song.
type Exporter struct {
	Root      string // the library
	Work      string // a local folder for converted songs
	Converter Converter
	Copied    func()
}

// run is one export. The manifest on the drive always names a file before the file
// gets its name, so an export that dies leaves nothing unknown behind.
type run struct {
	Exporter
	drive  *os.Root
	target config.Export
	files  Manifest
}

// Apply makes the drive match the plan.
func (e Exporter) Apply(ctx context.Context, target config.Export, p Plan) (err error) {
	before, err := ReadManifest(target.Path)
	if err != nil {
		return err
	}
	drive, err := openDrive(target.Path)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, drive.Close()) }()
	r := run{e, drive, target, before}
	if err := r.checkForeign(p); err != nil {
		return err
	}
	if err := r.remove(partName); err != nil {
		return err
	}
	// This also proves that the drive can be written before anything is deleted.
	err = r.files.saveIn(drive)
	if full := errors.Is(err, syscall.ENOSPC) && len(p.Remove) > 0; err != nil && !full {
		return err
	}
	for _, name := range p.Remove {
		if err := r.remove(name); err != nil {
			return err
		}
		delete(r.files.Files, name)
	}
	if err := r.move(p.Move); err != nil {
		return err
	}
	var unusable []error
	for _, job := range p.Copy {
		err := r.copy(ctx, job)
		if err != nil && (ctx.Err() != nil || !errors.As(err, new(songError))) {
			return err
		}
		if err != nil {
			unusable = append(unusable, err) // the other songs can still be copied
		}
		if e.Copied != nil {
			e.Copied()
		}
	}
	r.removeEmpty(before, p)
	return errors.Join(append(unusable, r.files.saveIn(drive), flush(drive))...)
}

// songError is a problem of one song in the library, not of the drive.
type songError struct{ error }

func (e songError) Unwrap() error { return e.error }

// checkForeign makes sure that no file of the user would be replaced.
func (r run) checkForeign(p Plan) error {
	ours := map[string]bool{}
	for name := range r.files.Files {
		ours[strings.ToLower(name)] = true // FAT ignores case
	}
	jobs := p.Copy
	for _, move := range p.Move {
		jobs = append(jobs[:len(jobs):len(jobs)], move.Job)
	}
	for _, job := range jobs {
		info, err := plain(r.drive, job.Out)
		if err != nil {
			return fmt.Errorf("%w: %w", ErrForeign, err)
		}
		if info != nil && !ours[strings.ToLower(job.Out)] {
			return fmt.Errorf("%w: %s", ErrForeign, filepath.Join(r.target.Path, job.Out))
		}
	}
	return nil
}

func (r run) remove(name string) error {
	if err := r.drive.Remove(name); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("remove from drive: %w", err)
	}
	return nil
}

// move renames in two steps, because the new name of one song can be the old name of another.
func (r run) move(moves []Move) error {
	if len(moves) == 0 {
		return nil
	}
	halfway := make([]string, len(moves))
	for i, m := range moves {
		entry := r.files.Files[m.From]
		halfway[i] = freeHalfway(r.files, path.Dir(m.From), path.Ext(m.From), i)
		r.files.Files[halfway[i]] = entry
	}
	if err := r.files.saveIn(r.drive); err != nil {
		return err
	}
	for i, m := range moves {
		if err := r.drive.Rename(m.From, halfway[i]); err != nil {
			return fmt.Errorf("rename on drive: %w", err)
		}
		delete(r.files.Files, m.From)
	}
	for i, m := range moves {
		if err := r.folder(m.Out); err != nil {
			return err
		}
		r.files.Files[m.Out] = r.files.Files[halfway[i]]
	}
	if err := r.files.saveIn(r.drive); err != nil {
		return err
	}
	for i, m := range moves {
		if err := r.drive.Rename(halfway[i], m.Out); err != nil {
			return fmt.Errorf("rename on drive: %w", err)
		}
		delete(r.files.Files, halfway[i])
	}
	return nil
}

func freeHalfway(m Manifest, folder, ext string, n int) string {
	for ; ; n++ {
		name := fmt.Sprintf("%s/.m3owsic-%d%s", folder, n, ext)
		if _, taken := m.Files[name]; !taken {
			return name
		}
	}
}

func (r run) folder(name string) error {
	if err := r.drive.Mkdir(path.Dir(name), 0o755); err != nil && !errors.Is(err, fs.ErrExist) {
		return fmt.Errorf("create folder on drive: %w", err)
	}
	return nil
}

func (r run) copy(ctx context.Context, job Job) (err error) {
	from := job.source(r.Root)
	if converts(r.target, job.Track) {
		if err := os.MkdirAll(r.Work, 0o700); err != nil {
			return fmt.Errorf("convert song: %w", err)
		}
		made := filepath.Join(r.Work, "export"+path.Ext(job.Out))
		defer func() { _ = os.Remove(made) }()
		if err := r.Converter.Convert(ctx, from, made, r.target.Format, r.target.Quality); err != nil {
			return songError{fmt.Errorf("convert %s: %w", job.Track.Path, err)}
		}
		from = made
	}
	size, err := r.write(ctx, from)
	if err != nil {
		return errors.Join(fmt.Errorf("copy %s: %w", job.Track.Path, err), r.remove(partName))
	}
	if err := r.folder(job.Out); err != nil {
		return err
	}
	r.files.Files[job.Out] = Entry{job.song, size}
	if err := r.files.saveIn(r.drive); err != nil {
		return err
	}
	if err := r.drive.Rename(partName, job.Out); err != nil {
		return fmt.Errorf("copy %s: %w", job.Track.Path, err)
	}
	return nil
}

// write copies a file to the drive under a temporary name.
func (r run) write(ctx context.Context, from string) (size int64, err error) {
	in, err := os.Open(from)
	if err != nil {
		return 0, songError{err}
	}
	defer func() { _ = in.Close() }()
	out, err := r.drive.Create(partName)
	if err != nil {
		return 0, err
	}
	defer func() { err = errors.Join(err, out.Close()) }()
	if size, err = io.Copy(out, reader{ctx, in}); err != nil {
		return 0, err
	}
	// People pull a drive out as soon as the program ends.
	return size, out.Sync()
}

// reader stops a long copy when ctx ends.
type reader struct {
	ctx context.Context
	io.Reader
}

func (r reader) Read(p []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	n, err := r.Reader.Read(p)
	if err != nil && !errors.Is(err, io.EOF) {
		err = songError{err}
	}
	return n, err
}

func (r run) removeEmpty(before Manifest, p Plan) {
	folders := map[string]bool{}
	for name := range before.Files {
		folders[path.Dir(name)] = true
	}
	for _, name := range p.Remove {
		folders[path.Dir(name)] = true
	}
	for _, move := range p.Move {
		folders[path.Dir(move.From)] = true
	}
	for folder := range maps.Keys(folders) {
		// This fails for a folder that still holds something, which is intended.
		_ = r.drive.Remove(folder)
	}
}
