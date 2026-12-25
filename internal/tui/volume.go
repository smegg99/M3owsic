// internal/tui/volume.go

package tui

import (
	"context"
	"slices"
	"strconv"

	tea "charm.land/bubbletea/v2"

	"github.com/smegg99/m3owsic/internal/config"
	"github.com/smegg99/m3owsic/internal/messages"
)

// askVolume lets a person choose how loud songs are, and changes them at once.
func (m *Model) askVolume() {
	names := map[string]string{
		"off": messages.TuiAskVolumeOff(m.words), "loud": messages.TuiAskVolumeLoud(m.words),
		"balanced": messages.TuiAskVolumeBalanced(m.words), "quiet": messages.TuiAskVolumeQuiet(m.words),
	}
	options := make([]string, len(config.VolumeLevels))
	for i, level := range config.VolumeLevels {
		options[i] = names[level]
	}
	m.dialog = &choiceDialog{
		title: messages.TuiAskVolume(m.words), text: messages.TuiAskVolumeText(m.words), options: options,
		at: max(0, slices.Index(config.VolumeLevels, m.lib.Volume)),
		done: func(i int) tea.Cmd {
			return m.begin(messages.TuiNoteSettingVolume(m.words), nil, func(ctx context.Context, p Progress) (func() tea.Cmd, error) {
				songs, err := m.src.SetVolume(ctx, config.VolumeLevels[i], p)
				return func() tea.Cmd {
					m.say(messages.TuiNoteVolumeSet(m.words, messages.TuiNoteVolumeSetParams{Count: strconv.Itoa(songs)}))
					return m.load
				}, err
			})
		},
	}
}
