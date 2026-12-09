package view

import (
	"github.com/marrasen/gunim/input"
	"github.com/marrasen/gunim/widget"
)

// anyMods leaves a key pressed with any modifier to others.
const anyMods = ^input.Mods(0)

// actKey follows e on k for a control of kakel's own, by the rule gunim's
// controls keep: Enter acts as it goes down, Space as it comes back up,
// and a key held down acts once. A key pressed with a modifier in leave
// is left to others, as the window's own shortcuts. actKey reports
// whether the control acts now, and whether e was such a key, which the
// control takes.
func actKey(k *widget.ActKey, e input.Event, leave input.Mods) (act, took bool) {
	if p, ok := e.(input.KeyPress); ok && p.Mods&leave != 0 {
		return false, false
	}
	return k.Follow(e, true)
}
