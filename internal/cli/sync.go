// internal/cli/sync.go

package cli

import (
	"errors"
	"strconv"

	"github.com/nicksnyder/go-i18n/v2/i18n"
	"github.com/smegg99/s99term"
	"github.com/spf13/cobra"

	"github.com/smegg99/m3owsic/internal/app"
	"github.com/smegg99/m3owsic/internal/library"
	"github.com/smegg99/m3owsic/internal/messages"
	"github.com/smegg99/m3owsic/internal/store"
	"github.com/smegg99/m3owsic/internal/syncer"
	"github.com/smegg99/m3owsic/internal/youtube"
)

func newSyncCmd(s *session) *cobra.Command {
	var options syncer.Options
	var background bool
	cmd := &cobra.Command{
		Use:   "sync",
		Short: messages.CliSyncShort(s.words),
		Long:  messages.CliSyncLong(s.words),
		Args:  cobra.NoArgs,
	}
	cmd.Flags().BoolVar(&options.AcceptRemovals, "accept-removals", false, messages.CliSyncAcceptRemovalsFlag(s.words))
	cmd.Flags().BoolVar(&options.AcceptMissing, "accept-missing", false, messages.CliSyncAcceptMissingFlag(s.words))
	cmd.Flags().BoolVar(&background, "background", false, messages.CliSyncBackgroundFlag(s.words))
	run := s.withApp(reads, func(cmd *cobra.Command, a *app.App, _ []string) error {
		steps := s.steps(messages.CliSyncReading(s.words))
		var done syncer.Result
		err := a.Long(cmd.Context(), steps, func(l *syncer.Syncer) (err error) {
			done, err = l.Sync(cmd.Context(), options)
			return err
		})
		steps.end(err)
		if err != nil {
			return err
		}
		if background {
			// The songs are there, so a missing notification is not a failed sync.
			if err := s.alerts(a).Report(cmd.Context(), done.Added); err != nil {
				s.console.Line(s99term.StatusWarning, err.Error())
			}
		}
		return s.showResult(done)
	})
	cmd.RunE = func(cmd *cobra.Command, args []string) error {
		err := run(cmd, args)
		if background && errors.Is(err, app.ErrBusy) {
			// The next run of the timer does the work.
			s.console.Line(s99term.StatusSkipped, messages.CliSyncBusy(s.words))
			return nil
		}
		return err
	}
	return cmd
}

// secondsPerSong is what YouTube and the conversion of one song take.
const secondsPerSong = 8

func newUpgradeCmd(s *session) *cobra.Command {
	var yes bool
	cmd := &cobra.Command{
		Use:   "upgrade",
		Short: messages.CliSongUpgradeShort(s.words),
		Args:  cobra.NoArgs,
	}
	cmd.Flags().BoolVar(&yes, "yes", false, messages.CliSongUpgradeYesFlag(s.words))
	cmd.RunE = s.withApp(reads, func(cmd *cobra.Command, a *app.App, _ []string) error {
		if !a.Config.Premium.SignedIn() {
			return errors.New(messages.CliSongUpgradeNeedsLogin(s.words))
		}
		songs := 0
		err := a.Store.InTx(cmd.Context(), func(tx *store.Tx) error {
			active, err := tx.Tracks(library.Active)
			for _, t := range active {
				if t.Bitrate < youtube.PremiumBitrate {
					songs++
				}
			}
			return err
		})
		if err != nil {
			return err
		}
		start, err := s.decide(cmd.Context(), yes, false, []string{"--yes"}, messages.CliSongAskUpgrade(s.words, messages.CliSongAskUpgradeParams{
			Count: strconv.Itoa(songs), Minutes: strconv.Itoa(songs*secondsPerSong/a.Config.Download.Parallel/60 + 1),
		}))
		if err != nil || !start {
			return err
		}
		steps := s.steps("")
		var done syncer.Result
		err = a.Long(cmd.Context(), steps, func(l *syncer.Syncer) (err error) {
			done, err = l.Upgrade(cmd.Context())
			return err
		})
		steps.end(err)
		if err != nil {
			return err
		}
		return s.showResult(done)
	})
	return cmd
}

// steps shows a sync as one step for reading and one counted step for downloads.
type steps struct {
	console *s99term.Console // nil with --json
	words   *i18n.Localizer
	now     *s99term.Step
	done    int
	kind    syncer.Work
}

func (s *session) steps(first string) *steps {
	p := &steps{words: s.words}
	if s.json {
		return p
	}
	p.console = s.console
	if first != "" {
		p.begin(first)
	}
	return p
}

func (p *steps) begin(text string) {
	if p.console != nil {
		p.now = p.console.Begin(text)
	}
}

// described follows the questions of a sweep, and shows the last one as its own step.
func (p *steps) described(done, total int) {
	if p.console == nil {
		return
	}
	if done == 0 {
		p.now = p.console.BeginCounted(messages.CliSweepDescribing(p.words), total)
	} else {
		p.now.Advance(done - p.done)
	}
	p.done = done
	if done == total {
		p.end(nil)
		p.begin(messages.CliSweepGrouping(p.words))
	}
}

func stepText(words *i18n.Localizer, kind syncer.Work) string {
	switch kind {
	case syncer.Saving:
		return messages.CliSyncSaving(words)
	case syncer.Measuring:
		return messages.CliSyncMeasuring(words)
	case syncer.Asking:
		return messages.CliSyncAsking(words)
	case syncer.Listening:
		return messages.CliVolumeListening(words)
	case syncer.Leveling:
		return messages.CliVolumeLeveling(words)
	default:
		return messages.CliSyncDownloading(words)
	}
}

func (p *steps) Start(kind syncer.Work, total int) {
	p.count(stepText(p.words, kind), total)
	p.kind, p.done = kind, 0
}

// Resize starts a new bar for what is left, because a bar cannot change its length.
func (p *steps) Resize(total int) { p.Start(p.kind, total-p.done) }

func (p *steps) count(text string, total int) {
	p.end(nil)
	if p.console != nil && total > 0 {
		p.now = p.console.BeginCounted(text, total)
	}
}

func (p *steps) Advance() {
	p.done++
	if p.now != nil {
		p.now.Advance(1)
	}
}

func (p *steps) Done() { p.end(nil) }

func (p *steps) end(err error) {
	if p.now == nil {
		return
	}
	status := s99term.StatusOK
	if err != nil {
		status = s99term.StatusFailed
	}
	p.now.End(status)
	p.now = nil
}

type failureJSON struct {
	VideoID string `json:"video_id"`
	Title   string `json:"title"`
	Error   string `json:"error"`
}

type resultJSON struct {
	Added      []songJSON    `json:"added"`
	Duplicates []songJSON    `json:"duplicates"`
	Trashed    []songJSON    `json:"trashed"`
	Restored   []songJSON    `json:"restored"`
	Unwanted   []songJSON    `json:"unwanted"`
	Upgraded   []songJSON    `json:"upgraded"`
	Failed     []failureJSON `json:"failed"`
	Problems   []problemJSON `json:"problems"`
}

// showResult prints what a sync did. It returns an error when the sync could not finish.
func (s *session) showResult(r syncer.Result) error {
	failed := make([]failureJSON, 0, len(r.Failed))
	for _, f := range r.Failed {
		failed = append(failed, failureJSON{f.VideoID, f.Title, f.Err.Error()})
	}
	answer := resultJSON{
		toSongs(r.Added), toSongs(r.Duplicates), toSongs(r.Trashed), toSongs(r.Restored),
		toSongs(r.Unwanted), toSongs(r.Upgraded), failed, s.problems(r.Problems),
	}
	if err := s.result(answer, func() { s.summary(r) }); err != nil {
		return err
	}
	if incomplete(r) {
		return errors.New(messages.CliSyncIncomplete(s.words))
	}
	return nil
}

// changes returns one line for each kind of change.
func (s *session) changes(r syncer.Result) (lines []string) {
	for _, line := range []struct {
		songs int
		text  func(string) string
	}{
		{len(r.Added), func(n string) string { return messages.CliSyncAdded(s.words, messages.CliSyncAddedParams{Count: n}) }},
		{len(r.Duplicates), func(n string) string {
			return messages.CliSyncDuplicates(s.words, messages.CliSyncDuplicatesParams{Count: n})
		}},
		{len(r.Trashed), func(n string) string {
			return messages.CliSyncTrashed(s.words, messages.CliSyncTrashedParams{Count: n})
		}},
		{len(r.Restored), func(n string) string {
			return messages.CliSyncRestored(s.words, messages.CliSyncRestoredParams{Count: n})
		}},
		{len(r.Unwanted), func(n string) string {
			return messages.CliSyncUnwanted(s.words, messages.CliSyncUnwantedParams{Count: n})
		}},
		{len(r.Upgraded), func(n string) string {
			return messages.CliSyncUpgraded(s.words, messages.CliSyncUpgradedParams{Count: n})
		}},
	} {
		if line.songs > 0 {
			lines = append(lines, line.text(strconv.Itoa(line.songs)))
		}
	}
	return lines
}

func (s *session) summary(r syncer.Result) {
	changes := s.changes(r)
	for _, line := range changes {
		s.ok(line)
	}
	for _, f := range r.Failed {
		text := f.Err.Error()
		if f.Title != "" {
			text = f.Title + ": " + text
		}
		s.console.Line(s99term.StatusFailed, text)
	}
	s.warnProblems(r.Problems)
	if len(changes) == 0 && len(r.Failed)+len(r.Problems) == 0 {
		s.ok(messages.CliSyncNothing(s.words))
	}
}

// incomplete reports whether playlists were not read or downloads stopped early.
func incomplete(r syncer.Result) bool {
	for _, f := range r.Failed {
		if f.Playlist {
			return true
		}
	}
	for _, p := range r.Problems {
		switch p.Kind {
		case syncer.ProblemRefused, syncer.ProblemPremium, syncer.ProblemDownloads, syncer.ProblemDisk, syncer.ProblemMissing:
			return true
		}
	}
	return false
}
