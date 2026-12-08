package view

import (
	"time"

	"github.com/marrasen/gunim"
	"github.com/marrasen/gunim/input"
)

// heldFor is how long keys typed while nothing has the keyboard wait for
// a terminal to take it.
const heldFor = 3 * time.Second

// heldKeys are keys typed while nothing in the window had the keyboard,
// with when the first of them came. They come as a pane comes to the
// front, before the window has given it the keyboard: a tab picked,
// whose pane the program has yet to say is in front, or the first shell
// as kakel starts. They go to the terminal that gets the keyboard next,
// as typed, so nothing typed is lost.
type heldKeys struct {
	keys []input.Event
	at   time.Time
}

// hold keeps e, a key nothing took, for the terminal that gets the
// keyboard next, and reports whether it did. It keeps what types: text,
// Enter and Backspace. Any other key, as Tab, F10 or Alt, is left to
// what else hears it.
func (h *heldKeys) hold(e input.Event, now time.Time) bool {
	switch e := e.(type) {
	case input.TextInput:
	case input.KeyPress:
		if !e.Typed && e.Key != input.KeyEnter && e.Key != input.KeyBackspace && e.Key != input.KeyKPEnter {
			return false
		}
	default:
		return false
	}
	if len(h.keys) > 0 && now.Sub(h.at) > heldFor {
		h.keys = nil
	}
	if len(h.keys) == 0 {
		h.at = now
	}
	h.keys = append(h.keys, e)
	return true
}

// handTo types the keys held into n, which has just been given the
// keyboard, where it is a terminal and they are not too old; others
// they are dropped for.
func (h *heldKeys) handTo(n gunim.Node, u *gunim.UI, now time.Time) {
	keys := h.keys
	h.keys = nil
	if len(keys) == 0 || now.Sub(h.at) > heldFor {
		return
	}
	if _, ok := n.(*term); !ok || u.Focused() != n {
		return
	}
	for _, e := range keys {
		u.Type(e)
	}
}

// drop forgets the keys held: something else took the keyboard.
func (h *heldKeys) drop() { h.keys = nil }
