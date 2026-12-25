// internal/cli/examples.go

package cli

import (
	"strings"

	"github.com/nicksnyder/go-i18n/v2/i18n"
	"github.com/spf13/cobra"

	"github.com/smegg99/m3owsic/internal/messages"
)

// addExamples fills in the examples of every command, because people read them first.
func addExamples(root *cobra.Command, words *i18n.Localizer) {
	examples := map[string]string{
		"init":    messages.CliExampleInit(words),
		"login":   messages.CliExampleLogin(words),
		"add":     messages.CliExampleAdd(words),
		"rename":  messages.CliExampleRename(words),
		"remove":  messages.CliExampleRemove(words),
		"sync":    messages.CliExampleSync(words),
		"status":  messages.CliExampleStatus(words),
		"dupes":   messages.CliExampleDupes(words),
		"edit":    messages.CliExampleEdit(words),
		"restore": messages.CliExampleRestore(words),
		"upgrade": messages.CliExampleUpgrade(words),
		"volume":  messages.CliExampleVolume(words),
		"sweep":   messages.CliExampleSweep(words),
		"review":  messages.CliExampleReview(words),
		"play":    messages.CliExamplePlay(words),
		"mix":     messages.CliExampleMix(words),
		"export":  messages.CliExampleExport(words),
		"service": messages.CliExampleService(words),
		"doctor":  messages.CliExampleDoctor(words),
		"resolve": messages.CliExampleDupesResolve(words),
	}
	var visit func(*cobra.Command)
	visit = func(cmd *cobra.Command) {
		if text := examples[cmd.Name()]; text != "" {
			cmd.Example = "  " + strings.ReplaceAll(text, "\n", "\n  ")
		}
		for _, child := range cmd.Commands() {
			visit(child)
		}
	}
	visit(root)
}
