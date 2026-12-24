// internal/syncer/queue.go

package syncer

import (
	"cmp"
	"context"
	"fmt"
	"os"
	"slices"
	"time"

	"github.com/smegg99/m3owsic/internal/library"
	"github.com/smegg99/m3owsic/internal/store"
)

// backlog is what a run still has to load.
type backlog struct {
	lists []share
	retry []string // failed before, so they never keep a new song from being tried
}

// share is the new videos of one playlist.
type share struct {
	playlist string
	videos   []string
}

func (b backlog) count() int {
	n := len(b.retry)
	for _, l := range b.lists {
		n += len(l.videos)
	}
	return n
}

// readBacklog finds each video of the tracked playlists that is not known yet.
func readBacklog(tx *store.Tx, now time.Time) (b backlog, err error) {
	sources, err := tx.Sources()
	if err != nil {
		return b, err
	}
	seen := map[string]bool{}
	for _, source := range sources {
		seen[source.VideoID] = true
	}
	failed, err := tx.Attempts()
	if err != nil {
		return b, err
	}
	order := map[string]int{}
	for i, f := range failed {
		order[f.VideoID] = i + 1
		if waits(f, now) {
			seen[f.VideoID] = true
		}
	}
	err = eachTracked(tx, func(p library.Playlist, entries []library.Entry) {
		own := share{playlist: p.ID}
		for _, e := range entries {
			switch {
			case seen[e.VideoID]:
			case order[e.VideoID] > 0:
				b.retry = append(b.retry, e.VideoID)
			default:
				own.videos = append(own.videos, e.VideoID)
			}
			seen[e.VideoID] = true
		}
		b.lists = append(b.lists, own)
	})
	slices.SortStableFunc(b.retry, func(a, b string) int { return cmp.Compare(order[a], order[b]) })
	return b, err
}

func eachTracked(tx *store.Tx, do func(p library.Playlist, entries []library.Entry)) error {
	playlists, err := tx.Playlists()
	if err != nil {
		return err
	}
	for _, p := range playlists {
		if p.State != library.PlaylistTracked {
			continue
		}
		entries, err := tx.Entries(p.ID)
		if err != nil {
			return err
		}
		do(p, entries)
	}
	return nil
}

// Waiting returns how many songs of each playlist were never tried, by its name.
func (s *Syncer) Waiting(ctx context.Context) (map[string]int, error) {
	waiting := map[string]int{}
	err := s.Store.InTx(ctx, func(tx *store.Tx) error {
		b, err := readBacklog(tx, s.Now())
		if err != nil {
			return err
		}
		fresh := map[string]bool{}
		for _, l := range b.lists {
			for _, video := range l.videos {
				fresh[video] = true
			}
		}
		return eachTracked(tx, func(p library.Playlist, entries []library.Entry) {
			counted := map[string]bool{}
			for _, e := range entries {
				// A video can be in several playlists, and twice in one.
				if fresh[e.VideoID] && !counted[e.VideoID] {
					counted[e.VideoID] = true
					waiting[p.Name]++
				}
			}
		})
	})
	return waiting, err
}

// picker hands out videos, one playlist after the other. It asks for the backlog each
// time, so a playlist that somebody adds or removes during a run counts at once.
type picker struct {
	ask   func(context.Context) (backlog, error)
	taken map[string]bool
	last  string // the playlist of the last video
	total int    // videos taken and left
	err   error
}

// next returns nothing when no video is left.
func (p *picker) next(ctx context.Context) (video string) {
	b, err := p.ask(ctx)
	if err != nil {
		p.err = err
		return ""
	}
	taken := func(video string) bool { return p.taken[video] }
	b.retry = slices.DeleteFunc(b.retry, taken)
	for i := range b.lists {
		b.lists[i].videos = slices.DeleteFunc(b.lists[i].videos, taken)
	}
	p.total = len(p.taken) + b.count()
	at := slices.IndexFunc(b.lists, func(l share) bool { return l.playlist == p.last })
	for i := range b.lists {
		if l := b.lists[(at+1+i)%len(b.lists)]; len(l.videos) > 0 {
			video, p.last = l.videos[0], l.playlist
			break
		}
	}
	if video == "" && len(b.retry) > 0 {
		video = b.retry[0]
	}
	if video != "" {
		p.taken[video] = true
	}
	return video
}

// slot is one video that is loading. total is how many the run has by now.
type slot struct {
	total int
	done  chan loaded
}

// atOnce is how many requests run side by side. YouTube blocks guests much sooner, so
// they get one at a time.
func (s *Syncer) atOnce() int {
	if !s.Config.Premium.SignedIn() {
		return 1
	}
	return max(1, s.Config.Download.Parallel)
}

// loadAhead loads several videos at once with Premium, and one after another with pauses
// without it. Every slot must be received.
func (s *Syncer) loadAhead(ctx context.Context, p *picker, load func(context.Context, string) loaded) <-chan slot {
	guest := !s.Config.Premium.SignedIn()
	// The queue holds the videos after the one that each waits for.
	queue := make(chan slot, s.atOnce()-1)
	go func() {
		defer close(queue)
		for video := p.next(ctx); video != ""; video = p.next(ctx) {
			next := slot{p.total, make(chan loaded, 1)}
			select {
			case queue <- next:
			case <-ctx.Done():
				return
			}
			if guest && len(p.taken) > 1 {
				if err := s.Sleep(ctx, s.pause()); err != nil {
					next.done <- loaded{id: video, err: err}
					return
				}
			}
			go func() { next.done <- load(ctx, video) }()
		}
	}()
	return queue
}

// loader is one run of downloads.
type loader struct {
	*Syncer
	r        *Result
	load     func(context.Context, string) loaded
	save     func(loaded) error
	picker   picker
	progress Progress
	total    int // as the progress shows it
	failures int // in a row
}

// each loads the videos of a backlog and gives them to save one by one, in their order.
func (s *Syncer) each(ctx context.Context, r *Result, ask func(context.Context) (backlog, error), load func(context.Context, string) loaded, save func(loaded) error) error {
	first, err := ask(ctx)
	if err != nil || first.count() == 0 {
		return err
	}
	if err := os.MkdirAll(s.Files.Root, 0o755); err != nil {
		return fmt.Errorf("create library: %w", err)
	}
	if enough, err := s.enoughSpace(r); err != nil || !enough {
		return err
	}
	l := &loader{
		Syncer: s, r: r, load: load, save: save, picker: picker{ask: ask, taken: map[string]bool{}},
		progress: s.progress(), total: first.count(),
	}
	l.progress.Start(Downloading, l.total)
	defer l.progress.Done()
	// A playlist can come while the last videos of a round are on their way.
	for before := -1; before < len(l.picker.taken); {
		before = len(l.picker.taken)
		if stop, err := l.round(ctx); stop || err != nil {
			return err
		}
	}
	return nil
}

func (l *loader) round(ctx context.Context) (stop bool, err error) {
	loading, cancel := context.WithCancel(ctx)
	queue := l.loadAhead(loading, &l.picker, l.load)
	defer func() {
		cancel()
		for next := range queue {
			_ = os.RemoveAll((<-next.done).song.dir)
		}
	}()
	for {
		var next slot
		var more bool
		var got loaded
		err := l.idle(ctx, func() {
			if next, more = <-queue; more {
				got = <-next.done
			}
		})
		if err == nil && !more {
			return false, cmp.Or(ctx.Err(), l.picker.err)
		}
		if err == nil {
			stop, err = l.finish(ctx, got, next.total)
		}
		if got.song.dir != "" {
			_ = os.RemoveAll(got.song.dir) // the next run empties the work folder
		}
		if stop || err != nil {
			return stop, err
		}
	}
}

// finish saves one video. It says stop when more downloads are pointless.
func (l *loader) finish(ctx context.Context, got loaded, total int) (stop bool, err error) {
	err = l.save(got)
	if ctx.Err() != nil {
		return true, ctx.Err()
	}
	if total != l.total {
		l.total = total
		l.progress.Resize(total)
	}
	l.progress.Advance()
	switch {
	case err == nil:
		l.failures = 0
	case !isVideo(err):
		l.failures++
	}
	if l.r.failed(got, err, l.failures) {
		return true, nil
	}
	enough, err := l.enoughSpace(l.r)
	return !enough, err
}

// idle waits for something outside the library, and lets others change it meanwhile.
func (s *Syncer) idle(ctx context.Context, wait func()) error {
	if s.Idle == nil {
		wait()
		return nil
	}
	return s.Idle(ctx, wait)
}
