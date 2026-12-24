// internal/export/plan.go

// Package export copies playlists as plain folders to a USB drive or another device.
package export

import (
	"errors"
	"fmt"
	"maps"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/smegg99/m3owsic/internal/audio"
	"github.com/smegg99/m3owsic/internal/config"
	"github.com/smegg99/m3owsic/internal/library"
)

const (
	original = "original"
	// coverBytes and slack make the estimate of a file a little too large on purpose.
	coverBytes = 150_000
	slack      = 64_000
)

// Selection is one folder on the drive with its songs in playing order.
type Selection struct {
	Name   string
	Tracks []library.Track
}

// Job is one song file on the drive.
type Job struct {
	Track library.Track
	Out   string // such as "Night Drive/001 - Kotori - Mintflake.mp3"
	Bytes int64  // an estimate until the file exists
	song  string // changes when the file has to be made again
}

// Move renames a file that is already on the drive.
type Move struct {
	Job
	From string
}

// Plan is everything an export would do.
type Plan struct {
	Copy, Keep []Job
	Move       []Move
	Remove     []string
	LeftOut    []library.Track
	Bytes      int64 // size of all songs on the drive after the export
}

// MakePlan compares the wanted folders with the drive. It fills the space in the order
// of sel. free is the free space of the drive in bytes.
func MakePlan(target config.Export, sel []Selection, m Manifest, free int64) (Plan, error) {
	limit := free
	for _, entry := range m.Files {
		limit += entry.Size // an earlier export can be replaced
	}
	if target.MaxSize != "" {
		size, err := bytes(target.MaxSize)
		if err != nil {
			return Plan{}, err
		}
		limit = min(limit, size)
	}

	var p Plan
	var jobs []Job
	full := false
	used := map[string]bool{}
	for _, folder := range sel {
		name := freeFolder(library.SafeName(folder.Name), used)
		for i, t := range folder.Tracks {
			job := newJob(target, name, i+1, t)
			if entry, ok := m.Files[job.Out]; ok && entry.Song == job.song {
				job.Bytes = entry.Size
			}
			if full = full || p.Bytes+job.Bytes > limit; full {
				p.LeftOut = append(p.LeftOut, t)
				continue
			}
			p.Bytes += job.Bytes
			jobs = append(jobs, job)
		}
	}
	p.compare(jobs, m)
	return p, nil
}

// compare sorts the jobs by what the drive already holds.
func (p *Plan) compare(jobs []Job, m Manifest) {
	left := maps.Clone(m.Files)
	var changed []Job
	for _, job := range jobs {
		if left[job.Out].Song == job.song {
			delete(left, job.Out)
			p.Keep = append(p.Keep, job)
		} else {
			changed = append(changed, job)
		}
	}
	bySong := map[string][]string{}
	for _, path := range slices.Sorted(maps.Keys(left)) {
		bySong[left[path].Song] = append(bySong[left[path].Song], path)
	}
	for _, job := range changed {
		from := bySong[job.song]
		if len(from) == 0 {
			p.Copy = append(p.Copy, job)
			continue
		}
		bySong[job.song] = from[1:]
		job.Bytes = left[from[0]].Size
		delete(left, from[0])
		p.Move = append(p.Move, Move{job, from[0]})
	}
	p.Remove = slices.Sorted(maps.Keys(left))
}

func newJob(target config.Export, folder string, number int, t library.Track) Job {
	format, how, size := t.Codec, "copy", t.Size
	if converts(target, t) {
		format, how = target.Format, target.Format+" "+target.Quality
		kbps, _ := strconv.ParseInt(strings.TrimSuffix(target.Quality, "k"), 10, 64)
		size = int64(t.Duration.Seconds())*kbps*125 + coverBytes
	}
	return Job{
		Track: t, Bytes: size + slack,
		Out:  fmt.Sprintf("%s/%03d - %s%s", folder, number, library.SafeName(t.Artist+" - "+t.Title), audio.Extension(format)),
		song: fmt.Sprintf("%d %d %d %s", t.ID, t.Size, t.ModTime.UnixMilli(), how),
	}
}

func converts(target config.Export, t library.Track) bool {
	return target.Format != original && target.Format != t.Codec
}

// freeFolder numbers a name that is taken. FAT ignores case, so this does too.
func freeFolder(name string, used map[string]bool) string {
	free := name
	for n := 2; used[strings.ToLower(free)]; n++ {
		free = fmt.Sprintf("%s (%d)", name, n)
	}
	used[strings.ToLower(free)] = true
	return free
}

// bytes reads a size such as 8GB.
func bytes(text string) (int64, error) {
	for unit, factor := range map[string]int64{"MB": 1e6, "GB": 1e9} {
		if number, ok := strings.CutSuffix(text, unit); ok {
			n, err := strconv.ParseInt(number, 10, 64)
			if err != nil || n > 1e9 {
				return 0, errors.New("invalid max_size " + text)
			}
			return n * factor, nil
		}
	}
	return 0, errors.New("invalid max_size " + text)
}

// source is the library file of a job.
func (j Job) source(root string) string { return filepath.Join(root, filepath.FromSlash(j.Track.Path)) }
