// internal/cli/export.go

package cli

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
	"slices"
	"strconv"
	"strings"

	"github.com/smegg99/s99term"
	"github.com/spf13/cobra"

	"github.com/smegg99/m3owsic/internal/app"
	"github.com/smegg99/m3owsic/internal/config"
	"github.com/smegg99/m3owsic/internal/export"
	"github.com/smegg99/m3owsic/internal/library"
	"github.com/smegg99/m3owsic/internal/messages"
	"github.com/smegg99/m3owsic/internal/mix"
)

type exportJSON struct {
	Target  string     `json:"target"`
	Path    string     `json:"path"`
	Done    bool       `json:"done"` // false for --dry-run
	Copied  []string   `json:"copied"`
	Renamed []string   `json:"renamed"`
	Removed []string   `json:"removed"`
	Kept    int        `json:"kept"`
	LeftOut []songJSON `json:"left_out"`
	Bytes   int64      `json:"bytes"`
}

func newExportCmd(s *session) *cobra.Command {
	var dry bool
	cmd := &cobra.Command{
		Use:   "export <target>",
		Short: messages.CliExportShort(s.words),
		Long:  messages.CliExportLong(s.words),
		Args:  s.args("<target>"),
	}
	cmd.Flags().BoolVar(&dry, "dry-run", false, messages.CliExportDryRunFlag(s.words))
	// The lock keeps a background sync from moving songs during a long copy.
	cmd.RunE = s.withApp(writes, func(cmd *cobra.Command, a *app.App, args []string) error {
		target, err := s.exportTarget(a, args[0])
		if err != nil {
			return err
		}
		plan, err := s.planExport(cmd.Context(), a, target)
		if err != nil {
			return err
		}
		if !dry {
			steps := s.steps("")
			steps.count(messages.CliExportCopying(s.words), len(plan.Copy))
			err := exporter(a, steps.Advance).Apply(cmd.Context(), target, plan)
			steps.end(err)
			if err != nil {
				return err
			}
		}
		return s.showExport(args[0], target, plan, !dry)
	})
	return cmd
}

func exporter(a *app.App, copied func()) export.Exporter {
	return export.Exporter{Root: a.Files.Root, Work: a.WorkDir(), Converter: a.Audio, Copied: copied}
}

func (s *session) exportTarget(a *app.App, name string) (config.Export, error) {
	if target, ok := a.Config.Export[name]; ok {
		return target, nil
	}
	known := slices.Sorted(maps.Keys(a.Config.Export))
	if len(known) == 0 {
		return config.Export{}, errors.New(messages.CliExportNoTargets(s.words))
	}
	return config.Export{}, errors.New(messages.CliExportUnknown(s.words, messages.CliExportUnknownParams{
		Name: name, Known: strings.Join(known, ", "),
	}))
}

func (s *session) planExport(ctx context.Context, a *app.App, target config.Export) (export.Plan, error) {
	drive, err := export.ReadManifest(target.Path)
	if err != nil {
		return export.Plan{}, err
	}
	files, err := s.exported(ctx, a, target.Include)
	if err != nil {
		return export.Plan{}, err
	}
	songs := 0
	selection := make([]export.Selection, 0, len(files))
	for _, file := range files {
		// A song that the user deleted since the last sync has no file to copy.
		tracks := slices.DeleteFunc(file.Tracks, func(t library.Track) bool {
			_, err := os.Stat(a.Files.Abs(t.Path))
			return err != nil
		})
		songs += len(tracks)
		selection = append(selection, export.Selection{Name: file.Name, Tracks: tracks})
	}
	if songs == 0 {
		// An empty selection would delete everything from the drive.
		return export.Plan{}, mix.ErrNoSongs
	}
	free, err := app.Free(target.Path)
	if err != nil {
		return export.Plan{}, err
	}
	return export.MakePlan(target, selection, drive, int64(min(free, 1<<60)))
}

// exported returns what a target includes, or every playlist when it names nothing.
func (s *session) exported(ctx context.Context, a *app.App, include []string) (files []library.PlaylistFile, err error) {
	if len(include) == 0 {
		all, err := a.Syncer(nil).Collect(ctx)
		return slices.DeleteFunc(all, func(f library.PlaylistFile) bool { return f.Kind != library.Playlists }), err
	}
	for _, name := range include {
		file, err := s.playlistFile(ctx, a, name)
		if err != nil {
			return nil, err
		}
		files = append(files, file)
	}
	return files, nil
}

func (s *session) showExport(name string, target config.Export, p export.Plan, done bool) error {
	answer := exportJSON{
		Target: name, Path: target.Path, Done: done, Copied: []string{}, Renamed: []string{},
		Removed: append([]string{}, p.Remove...), Kept: len(p.Keep), LeftOut: toSongs(p.LeftOut), Bytes: p.Bytes,
	}
	for _, job := range p.Copy {
		answer.Copied = append(answer.Copied, job.Out)
	}
	for _, move := range p.Move {
		answer.Renamed = append(answer.Renamed, move.Out)
	}
	return s.result(answer, func() {
		var rows [][]string
		for _, row := range []struct {
			name  string
			count int
		}{
			{messages.CliExportCopied(s.words), len(p.Copy)},
			{messages.CliExportRenamed(s.words), len(p.Move)},
			{messages.CliExportRemoved(s.words), len(p.Remove)},
			{messages.CliExportKept(s.words), len(p.Keep)},
			{messages.CliExportLeftOut(s.words), len(p.LeftOut)},
		} {
			if row.count > 0 {
				rows = append(rows, []string{row.name, strconv.Itoa(row.count)})
			}
		}
		rows = append(rows, []string{messages.CliExportSize(s.words), fmt.Sprintf("%.1f GB", float64(p.Bytes)/1e9)})
		s.table(name, rows)
		s.songTable(messages.CliExportLeftOut(s.words), answer.LeftOut)
		if done {
			s.ok(messages.CliExportDone(s.words, messages.CliExportDoneParams{Path: target.Path}))
		} else {
			s.console.Line(s99term.StatusNone, messages.CliExportDryRun(s.words))
		}
	})
}

// exportError adds the path to errors that a person can act on.
func (s *session) exportError(err error) error {
	_, detail, _ := strings.Cut(err.Error(), ": ")
	detail = cmp.Or(detail, err.Error())
	switch {
	case errors.Is(err, export.ErrNoDrive):
		return errors.New(messages.CliExportNoDrive(s.words, messages.CliExportNoDriveParams{Path: detail}))
	case errors.Is(err, export.ErrForeign):
		return errors.New(messages.CliExportForeign(s.words, messages.CliExportForeignParams{Path: detail}))
	case errors.Is(err, export.ErrManifest):
		return errors.New(messages.CliExportManifest(s.words, messages.CliExportManifestParams{Detail: detail}))
	}
	return err
}
