// internal/export/manifest.go

package export

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"regexp"

	"golang.org/x/sys/unix"
)

const (
	manifestName = ".m3owsic.json"
	partName     = ".m3owsic.part"
)

var (
	// ErrNoDrive means the target folder does not exist, so the drive is probably not connected.
	ErrNoDrive = errors.New("the export folder does not exist")
	// ErrManifest means the list of written files names something M3owsic never wrote.
	ErrManifest = errors.New("the list of exported files is damaged")
	// ErrForeign means a file of the user is where a song should go.
	ErrForeign = errors.New("a file that M3owsic did not write is in the way")
)

// Entry is one file that M3owsic wrote.
type Entry struct {
	Song string `json:"song"`
	Size int64  `json:"size"`
}

// Manifest lists the files that M3owsic wrote to a drive. Only these may be changed.
type Manifest struct {
	Files map[string]Entry `json:"files"`
}

// owned is what every path in a manifest looks like. The drive can come from anywhere,
// so a manifest must not be able to name other files.
var owned = regexp.MustCompile(`^[^/]+/(?:[0-9]{3,} - [^/]+|\.m3owsic-[0-9]+)\.(?:opus|m4a|mp3)$`)

// ReadManifest returns the files of earlier exports that are still on the drive.
func ReadManifest(target string) (Manifest, error) {
	m := Manifest{Files: map[string]Entry{}}
	root, err := openDrive(target)
	if err != nil {
		return m, err
	}
	defer func() { _ = root.Close() }()
	body, err := root.ReadFile(manifestName)
	if errors.Is(err, fs.ErrNotExist) {
		return m, nil
	}
	if err != nil {
		return m, fmt.Errorf("read export list: %w", err)
	}
	if err := json.Unmarshal(body, &m); err != nil {
		return m, fmt.Errorf("%w: %w", ErrManifest, err)
	}
	present := map[string]Entry{}
	for name, entry := range m.Files {
		if !fs.ValidPath(name) || !owned.MatchString(name) {
			return m, fmt.Errorf("%w: %q", ErrManifest, name)
		}
		info, err := plain(root, name)
		if err != nil {
			return m, fmt.Errorf("%w: %w", ErrManifest, err)
		}
		if info != nil && info.Size() == entry.Size {
			present[name] = entry
		}
	}
	m.Files = present
	return m, nil
}

func openDrive(target string) (*os.Root, error) {
	root, err := os.OpenRoot(target)
	if err != nil {
		return nil, fmt.Errorf("%w: %s", ErrNoDrive, target)
	}
	return root, nil
}

// plain returns the file at name, or nil without one. A link or another special file
// in the way is an error, because it can lead to files of the user.
func plain(root *os.Root, name string) (fs.FileInfo, error) {
	folder, err := root.Lstat(path.Dir(name))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil //nolint:nilnil // no file is an answer here
	}
	if err != nil {
		return nil, err
	}
	if !folder.IsDir() {
		return nil, fmt.Errorf("%s is not a folder", path.Dir(name))
	}
	info, err := root.Lstat(name)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil //nolint:nilnil // see above
	}
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("%s is not a file", name)
	}
	return info, nil
}

func (m Manifest) save(target string) error {
	root, err := openDrive(target)
	if err != nil {
		return err
	}
	defer func() { _ = root.Close() }()
	return m.saveIn(root)
}

func (m Manifest) saveIn(root *os.Root) error {
	body, err := json.Marshal(m)
	if err != nil {
		return err
	}
	// Removed first, because writing through a link would change a file of the user.
	next := manifestName + ".new"
	if err := root.Remove(next); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("write export list: %w", err)
	}
	file, err := root.OpenFile(next, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if err != nil {
		return fmt.Errorf("write export list: %w", err)
	}
	_, err = file.Write(body)
	if err = errors.Join(err, file.Sync(), file.Close()); err == nil {
		err = errors.Join(root.Rename(next, manifestName), syncFolder(root))
	}
	if err != nil {
		return fmt.Errorf("write export list: %w", err)
	}
	return nil
}

// syncFolder makes sure that new names in the top folder reached the drive.
func syncFolder(root *os.Root) error {
	folder, err := root.Open(".")
	if err != nil {
		return err
	}
	return errors.Join(folder.Sync(), folder.Close())
}

// flush writes everything that is still in memory to the drive.
func flush(root *os.Root) error {
	folder, err := root.Open(".")
	if err != nil {
		return err
	}
	if err := errors.Join(unix.Syncfs(int(folder.Fd())), folder.Close()); err != nil {
		return fmt.Errorf("finish writing to the drive: %w", err)
	}
	return nil
}
