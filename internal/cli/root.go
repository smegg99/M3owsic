// internal/cli/root.go

package cli

import (
	"strings"

	"github.com/spf13/cobra"

	"github.com/smegg99/m3owsic"
	"github.com/smegg99/m3owsic/internal/messages"
)

func newRootCmd(s *session) *cobra.Command {
	root := &cobra.Command{
		Use:           "m3owsic",
		Short:         messages.CliCommandRootShort(s.words),
		Long:          messages.CliCommandRootLong(s.words),
		Version:       m3owsic.Version(),
		Args:          cobra.NoArgs,
		SilenceUsage:  true,
		SilenceErrors: true,
		RunE:          s.interact,
	}
	root.SetVersionTemplate("m3owsic {{.Version}}\n")
	root.SetIn(s.in)
	root.SetOut(s.out)
	root.SetErr(s.errOut)

	flags := root.PersistentFlags()
	flags.StringVar(&s.configPath, "config", "", messages.CliCommandConfigFlag(s.words))
	flags.StringVar(&s.lang, "lang", s.lang, messages.CliCommandLangFlag(s.words))
	flags.StringVar(&s.color, "color", s.color, messages.CliCommandColorFlag(s.words))
	flags.BoolVar(&s.json, "json", false, messages.CliCommandJsonFlag(s.words))

	root.AddCommand(newInitCmd(s), newLoginCmd(s), newAddCmd(s), newRenameCmd(s), newRemoveCmd(s), newSyncCmd(s), newStatusCmd(s),
		newDupesCmd(s), newEditCmd(s), newRestoreCmd(s), newUpgradeCmd(s), newVolumeCmd(s),
		newSweepCmd(s), newReviewCmd(s), newRecheckCmd(s), newPlayCmd(s), newMixCmd(s),
		newExportCmd(s), newServiceCmd(s), newDoctorCmd(s))
	addExamples(root, s.words)
	localizeBuiltins(root, s)
	return root
}

// localizeBuiltins translates the commands, flags and headings Cobra adds itself.
func localizeBuiltins(root *cobra.Command, s *session) {
	root.InitDefaultCompletionCmd()
	root.InitDefaultHelpCmd()
	root.SetUsageTemplate(strings.NewReplacer(
		"Usage:", messages.CliCommandUsage(s.words),
		"Examples:", messages.CliExampleHeading(s.words),
		"Available Commands:", messages.CliCommandCommands(s.words),
		"Global Flags:", messages.CliCommandGlobalFlags(s.words),
		"Flags:", messages.CliCommandFlags(s.words),
		`Use "{{.CommandPath}} [command] --help" for more information about a command.`,
		messages.CliCommandHelpHint(s.words, messages.CliCommandHelpHintParams{
			Command: "{{.CommandPath}} [command] --help",
		}),
	).Replace(root.UsageTemplate()))

	for _, cmd := range root.Commands() {
		switch cmd.Name() {
		case "help":
			cmd.Short = messages.CliCommandHelpShort(s.words)
			cmd.Long = cmd.Short
		case "completion":
			cmd.Short = messages.CliCommandCompletionShort(s.words)
			cmd.Long = cmd.Short
			for _, shell := range cmd.Commands() {
				shell.Short = messages.CliCommandShellShort(s.words, messages.CliCommandShellShortParams{Shell: shell.Name()})
				shell.Long = shell.Short
			}
		}
	}

	var visit func(*cobra.Command)
	visit = func(cmd *cobra.Command) {
		cmd.InitDefaultHelpFlag()
		cmd.Flags().Lookup("help").Usage = messages.CliCommandHelpFlag(s.words)
		cmd.InitDefaultVersionFlag()
		if version := cmd.Flags().Lookup("version"); version != nil {
			version.Usage = messages.CliCommandVersionFlag(s.words)
		}
		for _, child := range cmd.Commands() {
			visit(child)
		}
	}
	visit(root)
}
