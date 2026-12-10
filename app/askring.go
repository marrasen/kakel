package app

import (
	"slices"
	"time"

	uiterm "github.com/marrasen/kakel/ui/term"
)

// An agent asking for something typed into a pane rings the pane's
// window as a bell does. Until somebody looks at that window, it rings
// again every askRingEvery, askRingsMost times at most, so an ask made
// while the user is away from the screen is still heard when they come
// back. The window rings again only while it lacks the keyboard. It
// stops for good once the ask ends, however it ends, once the pane is
// gone, and once the user has seen it: its pane on stage in a window
// with the keyboard, which the window says with AsksSeen.

// askRingEvery is how long an ask nobody has looked at waits to ring
// again, and askRingsMost how many times it rings again at most.
const (
	askRingEvery = 30 * time.Second
	askRingsMost = 10
)

// AsksSeen says the agents' asks in Panes have been seen: each pane on
// stage in the window it came from, which has the keyboard. Those asks
// ring no more.
type AsksSeen struct{ Panes []string }

// askRing is an ask that may ring again: the pane it is in, and how many
// more times it may.
type askRing struct {
	pane string
	left int
}

// askRang tells the window pane id is in that an agent has started
// asking there, for it to ring and sound as for a bell: out of sight, in
// another tab or pane, or in the pane in front while another program has
// the keyboard, where the window also asks for attention in the
// taskbar. Then it rings again, as above. An agent calling again for the
// same ask rings nothing. On the app's goroutine.
func (a *app) askRang(id string, ask *uiterm.SecretAsk) {
	if w := a.askWindow(id); w != nil && a.focusIn(w) == id {
		a.pingsIn(w).FrontAsks++
	} else {
		a.pingsIn(w).Asks++
	}
	if a.askRings == nil {
		a.askRings = map[*uiterm.SecretAsk]*askRing{}
	}
	a.askRings[ask] = &askRing{pane: id, left: askRingsMost}
	a.ringAgainLater(ask)
}

// askWindow is the window pane id is in, or for a pane waiting for a
// window, the one in front.
func (a *app) askWindow(id string) *ownWin {
	w := a.ownerOf(id)
	if w == nil || w.gone {
		w = a.cur
	}
	return w
}

// ringAgainLater has ask ring again after askRingEvery.
func (a *app) ringAgainLater(ask *uiterm.SecretAsk) {
	time.AfterFunc(askRingEvery, func() {
		select {
		case a.events <- func() { a.ringAgain(ask) }:
		case <-a.ctx.Done():
		}
	})
}

// ringAgain rings ask's window again, unless the ask has stopped
// ringing, and has it ring once more later while it may.
func (a *app) ringAgain(ask *uiterm.SecretAsk) {
	r := a.askRings[ask]
	switch {
	case r == nil:
		return
	case r.left <= 0 || askEnded(ask) || !a.has(r.pane):
		delete(a.askRings, ask)
		return
	}
	r.left--
	a.pingsIn(a.askWindow(r.pane)).AskAgain++
	a.ringAgainLater(ask)
}

// asksSeen stops the asks in panes ring again.
func (a *app) asksSeen(panes []string) {
	for ask, r := range a.askRings {
		if slices.Contains(panes, r.pane) {
			delete(a.askRings, ask)
		}
	}
}
