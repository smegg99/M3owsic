// internal/tui/keys.go

package tui

import (
	"charm.land/bubbles/v2/key"
	"github.com/nicksnyder/go-i18n/v2/i18n"

	"github.com/smegg99/m3owsic/internal/messages"
)

// keymap holds every key once. The help at the bottom shows the same bindings.
type keymap struct {
	Tabs, NextTab, PrevTab, Move, Help, Quit, Sync, Volume, Search, Back key.Binding
	Play, Shuffle, Genre, Names, Mark, Restore                           key.Binding
	View, Kind, Drop, All                                                key.Binding
	Open, Mix, Add, Remove, Export                                       key.Binding
	Suggest, Recheck, Rename, Merge, Save, Discard                       key.Binding
	Decide, Login, Choose, Another, Change, Start, Next, Cancel          key.Binding
}

func newKeymap(w *i18n.Localizer) keymap {
	bind := func(shown, help string, keys ...string) key.Binding {
		return key.NewBinding(key.WithKeys(keys...), key.WithHelp(shown, help))
	}
	return keymap{
		Tabs:    bind("1-4", messages.TuiKeyTabs(w), "1", "2", "3", "4"),
		NextTab: bind("tab", messages.TuiKeyTabs(w), "tab", "right", "l"),
		PrevTab: bind("shift+tab", messages.TuiKeyTabs(w), "shift+tab", "left", "h"),
		Move:    bind("up/down", messages.TuiKeyMove(w), "up", "down", "j", "k", "pgup", "pgdown", "home", "end"),
		Help:    bind("?", messages.TuiKeyHelp(w), "?"),
		Quit:    bind("q", messages.TuiKeyQuit(w), "q", "ctrl+c"),
		Sync:    bind("s", messages.TuiKeySync(w), "s"),
		Volume:  bind("o", messages.TuiKeyVolume(w), "o"),
		Search:  bind("/", messages.TuiKeySearch(w), "/", "ctrl+f"),
		Back:    bind("esc", messages.TuiKeyBack(w), "esc"),

		Play:    bind("enter", messages.TuiKeyPlay(w), "enter"),
		Shuffle: bind("p", messages.TuiKeyShuffle(w), "p"),
		Genre:   bind("g", messages.TuiKeyGenre(w), "g"),
		Names:   bind("e", messages.TuiKeyNames(w), "e"),
		Mark:    bind("space", messages.TuiKeyMark(w), "space"),
		View:    bind("v", messages.TuiKeyView(w), "v"),
		Kind:    bind("t", messages.TuiKeyKind(w), "t"),
		Drop:    bind("d", messages.TuiKeyRemove(w), "d", "delete"),
		All:     bind("a", messages.TuiKeyAll(w), "a"),
		Restore: bind("enter", messages.TuiKeyRestore(w), "enter"),

		Open:   bind("enter", messages.TuiKeyOpen(w), "enter"),
		Mix:    bind("m", messages.TuiKeyMix(w), "m"),
		Add:    bind("a", messages.TuiKeyAdd(w), "a"),
		Remove: bind("d", messages.TuiKeyRemove(w), "d", "delete"),
		Export: bind("x", messages.TuiKeyExport(w), "x"),

		Suggest: bind("n", messages.TuiKeySuggest(w), "n"),
		Recheck: bind("c", messages.TuiKeyRecheck(w), "c"),
		Rename:  bind("r", messages.TuiKeyRename(w), "r"),
		Merge:   bind("m", messages.TuiKeyMerge(w), "m"),
		Save:    bind("enter", messages.TuiKeySave(w), "enter"),
		Discard: bind("esc", messages.TuiKeyDiscard(w), "esc"),

		Decide:  bind("enter", messages.TuiKeyDecide(w), "enter"),
		Login:   bind("b", messages.TuiKeyLogin(w), "b"),
		Choose:  bind("enter", messages.TuiKeyChoose(w), "enter"),
		Another: bind("tab", messages.TuiKeyAnother(w), "tab"),
		Change:  bind("left/right", messages.TuiKeyChange(w), "left", "right", "space"),
		Start:   bind("enter", messages.TuiKeyStart(w), "enter"),
		Next:    bind("tab", messages.TuiKeyNext(w), "tab", "shift+tab", "up", "down"),
		Cancel:  bind("esc", messages.TuiKeyCancel(w), "esc", "ctrl+c"),
	}
}
