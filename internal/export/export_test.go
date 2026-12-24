// internal/export/export_test.go

package export

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/smegg99/m3owsic/internal/config"
	"github.com/smegg99/m3owsic/internal/library"
)

const roomy = 1 << 40

// stick is a library and a drive.
type stick struct {
	t            *testing.T
	root, target string
	converted    []string
	convertFails error
}

func newStick(t *testing.T) *stick {
	t.Helper()
	return &stick{t: t, root: t.TempDir(), target: t.TempDir()}
}

func (s *stick) song(name string) library.Track {
	s.t.Helper()
	path := "Library/A/" + name + ".opus"
	body := []byte("opus " + name + strings.Repeat("x", int(name[0])))
	if err := errors.Join(os.MkdirAll(filepath.Join(s.root, "Library/A"), 0o755), os.WriteFile(filepath.Join(s.root, path), body, 0o644)); err != nil {
		s.t.Fatal(err)
	}
	return library.Track{
		ID: library.TrackID(name[0]), Artist: "A", Title: name, Path: path, Codec: "opus", Bitrate: 128,
		Duration: time.Minute, Size: int64(len(body)), ModTime: time.UnixMilli(1000), State: library.Active,
	}
}

func (s *stick) Convert(_ context.Context, in, out, format, quality string) error {
	if s.convertFails != nil {
		return s.convertFails
	}
	s.converted = append(s.converted, filepath.Base(in)+" "+format+" "+quality)
	body, err := os.ReadFile(in)
	return errors.Join(err, os.WriteFile(out, append([]byte(format+" of "), body...), 0o644))
}

func (s *stick) write(path, body string) {
	s.t.Helper()
	path = filepath.Join(s.target, path)
	if err := errors.Join(os.MkdirAll(filepath.Dir(path), 0o755), os.WriteFile(path, []byte(body), 0o644)); err != nil {
		s.t.Fatal(err)
	}
}

// files lists the drive without the manifest.
func (s *stick) files() (all []string) {
	s.t.Helper()
	err := filepath.WalkDir(s.target, func(path string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() && d.Name() != manifestName {
			rel, _ := filepath.Rel(s.target, path)
			all = append(all, rel)
		}
		return err
	})
	if err != nil {
		s.t.Fatal(err)
	}
	return all
}

func (s *stick) config(format, size string) config.Export {
	return config.Export{Path: s.target, Format: format, Quality: "320k", MaxSize: size}
}

func (s *stick) plan(target config.Export, sel ...Selection) Plan {
	s.t.Helper()
	m, err := ReadManifest(target.Path)
	if err != nil {
		s.t.Fatal(err)
	}
	p, err := MakePlan(target, sel, m, roomy)
	if err != nil {
		s.t.Fatal(err)
	}
	return p
}

func (s *stick) export(target config.Export, sel ...Selection) (Plan, error) {
	s.t.Helper()
	p := s.plan(target, sel...)
	job := Exporter{Root: s.root, Work: s.t.TempDir(), Converter: s}
	return p, job.Apply(s.t.Context(), target, p)
}

func (s *stick) must(target config.Export, sel ...Selection) Plan {
	s.t.Helper()
	p, err := s.export(target, sel...)
	if err != nil {
		s.t.Fatal(err)
	}
	return p
}

func (s *stick) expect(want ...string) {
	s.t.Helper()
	slices.Sort(want)
	if got := s.files(); !reflect.DeepEqual(got, want) {
		s.t.Errorf("the drive holds %q, want %q", got, want)
	}
}

func TestExportCopiesOnlyWhatChanged(t *testing.T) {
	s := newStick(t)
	s.write("Photos/me.jpg", "photo")
	a, b, c := s.song("a"), s.song("b"), s.song("c")
	target := s.config("original", "")
	s.must(target, Selection{"Night Drive", []library.Track{a, b}}, Selection{"night drive", []library.Track{c}})
	s.expect("Photos/me.jpg", "Night Drive/001 - A - a.opus", "Night Drive/002 - A - b.opus", "night drive (2)/001 - A - c.opus")

	p := s.must(target, Selection{"Night Drive", []library.Track{a, b}}, Selection{"night drive", []library.Track{c}})
	if len(p.Copy)+len(p.Move)+len(p.Remove) != 0 || len(p.Keep) != 3 {
		t.Errorf("second plan = %+v", p)
	}

	// A new first song renumbers the others, which needs no copy.
	p = s.must(target, Selection{"Night Drive", []library.Track{c, a, b}})
	if len(p.Copy) != 0 || len(p.Move) != 3 || len(p.Remove) != 0 {
		t.Errorf("renumbering = %+v", p)
	}
	s.expect("Photos/me.jpg", "Night Drive/001 - A - c.opus", "Night Drive/002 - A - a.opus", "Night Drive/003 - A - b.opus")
	if body, err := os.ReadFile(filepath.Join(s.target, "Night Drive/002 - A - a.opus")); err != nil || !strings.HasPrefix(string(body), "opus a") {
		t.Errorf("song a holds %q, %v", body, err)
	}

	// New tags change the size and time of a song.
	a.Size++
	if p = s.must(target, Selection{"Night Drive", []library.Track{a}}); len(p.Copy) != 1 || len(p.Remove) != 3 {
		t.Errorf("changed song = %+v", p)
	}
	s.expect("Photos/me.jpg", "Night Drive/001 - A - a.opus")
	if s.converted != nil {
		t.Errorf("converted %v without need", s.converted)
	}
}

func TestExportConverts(t *testing.T) {
	s := newStick(t)
	a := s.song("a")
	s.must(s.config("mp3", ""), Selection{"X", []library.Track{a}})
	s.expect("X/001 - A - a.mp3")
	if want := []string{"a.opus mp3 320k"}; !reflect.DeepEqual(s.converted, want) {
		t.Errorf("converted %v, want %v", s.converted, want)
	}
	s.must(s.config("mp3", ""), Selection{"X", []library.Track{a}})
	if len(s.converted) != 1 {
		t.Error("the same song was converted again")
	}
	s.must(s.config("opus", ""), Selection{"X", []library.Track{a}})
	s.expect("X/001 - A - a.opus")
	if len(s.converted) != 1 {
		t.Error("an Opus song was converted to Opus")
	}
}

func TestExportStopsAtTheSizeLimit(t *testing.T) {
	s := newStick(t)
	var songs []library.Track
	for _, name := range []string{"a", "b", "c"} {
		track := s.song(name)
		track.Size = 400 << 20
		songs = append(songs, track)
	}
	sel := []Selection{{"First", songs[2:]}, {"Second", songs[:2]}}
	p := s.plan(s.config("original", "1GB"), sel...)
	if len(p.Copy) != 2 || p.Copy[0].Track.Title != "c" || p.Copy[1].Track.Title != "a" || len(p.LeftOut) != 1 || p.LeftOut[0].Title != "b" {
		t.Errorf("plan = %+v", p)
	}
	m, err := ReadManifest(s.target)
	if err != nil {
		t.Fatal(err)
	}
	p, err = MakePlan(s.config("original", "1GB"), sel, m, 500<<20)
	if err != nil || len(p.Copy) != 1 || len(p.LeftOut) != 2 {
		t.Errorf("little free space: %+v, %v", p, err)
	}
}

func TestExportKeepsForeignFiles(t *testing.T) {
	s := newStick(t)
	s.write("X/001 - A - a.opus", "mine")
	if _, err := s.export(s.config("original", ""), Selection{"X", []library.Track{s.song("a"), s.song("b")}}); !errors.Is(err, ErrForeign) {
		t.Errorf("got %v", err)
	}
	s.expect("X/001 - A - a.opus")
}

func TestExportRejectsAHostileManifest(t *testing.T) {
	for _, path := range []string{
		"../../x", "/etc/x", "../001 - A - a.mp3", "link/001 - A - a.mp3", "Photos/me.jpg", "001 - A - a.mp3", "X/../Y/001 - A - a.mp3",
	} {
		s := newStick(t)
		s.write("Photos/me.jpg", "photo")
		outside := t.TempDir()
		if err := os.WriteFile(filepath.Join(outside, "001 - A - a.mp3"), []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(outside, filepath.Join(s.target, "link")); err != nil {
			t.Fatal(err)
		}
		s.write(manifestName, `{"files": {"`+path+`": {"song": "x", "size": 1}}}`)
		if _, err := ReadManifest(s.target); !errors.Is(err, ErrManifest) {
			t.Errorf("%s: got %v", path, err)
		}
	}
}

func TestExportNeedsTheDrive(t *testing.T) {
	s := newStick(t)
	missing := filepath.Join(s.target, "CAR")
	if _, err := ReadManifest(missing); !errors.Is(err, ErrNoDrive) {
		t.Errorf("got %v", err)
	}
	if _, err := os.Stat(missing); err == nil {
		t.Error("the folder of the drive was created")
	}
}

func TestExportContinuesAfterAStop(t *testing.T) {
	s := newStick(t)
	songs := []library.Track{s.song("a"), s.song("b"), s.song("c")}
	target := s.config("mp3", "")
	s.must(target, Selection{"X", songs[:1]})
	s.convertFails = errors.New("stopped")
	if _, err := s.export(target, Selection{"X", []library.Track{songs[1], songs[0], songs[2]}}); err == nil {
		t.Fatal("no error")
	}
	s.expect("X/002 - A - a.mp3")
	s.convertFails = nil
	p := s.must(target, Selection{"X", []library.Track{songs[1], songs[0], songs[2]}})
	if len(p.Copy) != 2 || len(p.Keep) != 1 {
		t.Errorf("plan after a stop = %+v", p)
	}
	s.expect("X/001 - A - b.mp3", "X/002 - A - a.mp3", "X/003 - A - c.mp3")
}

func TestExportCleansUpAfterAKill(t *testing.T) {
	s := newStick(t)
	a, b := s.song("a"), s.song("b")
	target := s.config("original", "")
	s.must(target, Selection{"X", []library.Track{a, b}})
	// The process died between the two halves of a rename, and while it copied.
	m, err := ReadManifest(s.target)
	if err != nil {
		t.Fatal(err)
	}
	entry := m.Files["X/002 - A - b.opus"]
	m.Files["X/.m3owsic-1.opus"] = entry
	if err := errors.Join(m.save(s.target), os.Rename(filepath.Join(s.target, "X/002 - A - b.opus"), filepath.Join(s.target, "X/.m3owsic-1.opus"))); err != nil {
		t.Fatal(err)
	}
	s.write(partName, "half")
	p := s.must(target, Selection{"X", []library.Track{a, b}})
	if len(p.Copy) != 0 || len(p.Move) != 1 {
		t.Errorf("plan = %+v", p)
	}
	s.expect("X/001 - A - a.opus", "X/002 - A - b.opus")
}

func TestExportRemovesEmptyFolders(t *testing.T) {
	s := newStick(t)
	a := s.song("a")
	target := s.config("original", "")
	s.must(target, Selection{"X", []library.Track{a}}, Selection{"Y", []library.Track{a}})
	s.must(target, Selection{"X", []library.Track{a}})
	if _, err := os.Stat(filepath.Join(s.target, "Y")); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("the folder is still there: %v", err)
	}
}

func TestExportNeverWritesThroughALink(t *testing.T) {
	s := newStick(t)
	s.write("Photos/diploma.pdf", "the only copy")
	for _, name := range []string{manifestName + ".new", partName} {
		if err := os.Symlink("Photos/diploma.pdf", filepath.Join(s.target, name)); err != nil {
			t.Fatal(err)
		}
	}
	s.must(s.config("original", ""), Selection{"X", []library.Track{s.song("a")}})
	if body, err := os.ReadFile(filepath.Join(s.target, "Photos/diploma.pdf")); err != nil || string(body) != "the only copy" {
		t.Errorf("the file of the user holds %q, %v", body, err)
	}
}

func TestExportSkipsASongItCannotRead(t *testing.T) {
	s := newStick(t)
	a, b, c := s.song("a"), s.song("b"), s.song("c")
	if err := os.Remove(filepath.Join(s.root, b.Path)); err != nil {
		t.Fatal(err)
	}
	if _, err := s.export(s.config("original", ""), Selection{"X", []library.Track{a, b, c}}); err == nil || !strings.Contains(err.Error(), "b.opus") {
		t.Errorf("error = %v", err)
	}
	s.expect("X/001 - A - a.opus", "X/003 - A - c.opus")
}
