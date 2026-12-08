package guestview

import (
	"slices"
	"strconv"

	"github.com/marrasen/gunim"
	"github.com/marrasen/gunim/geom"
	"github.com/marrasen/gunim/theme"
	"github.com/marrasen/gunim/widget"
)

// switchRoom is the room round the window switcher.
var switchRoom = theme.Insets("kakel.page.switch.room", geom.Insets{Left: 8, Right: 8, Bottom: 6})

// switcher is a row under the bar of the host's windows, one of them
// chosen, where the panes stand one at a time and the share has more than
// one window: the guest moves between the windows with it. It folds open
// as a second window comes, and away as it goes. A window that comes
// grows in, one that goes shrinks away, and a renamed one fades to its
// new name: each option is keyed by its window's ID.
type switcher struct {
	w    *windowPage
	fold *widget.Fold
	seg  *widget.Segmented
	// items are the windows, as the switcher shows them.
	items []widget.SegmentedItem
}

func newSwitcher(w *windowPage) *switcher {
	s := &switcher{w: w}
	s.seg = widget.NewSegmented()
	// The keyboard stays in the terminal, and goes to the window picked.
	s.seg.Tooltip, s.seg.KeepFocus = "Windows", true
	s.seg.OnChange = func(i int, u *gunim.UI) gunim.Intent {
		s.w.toWindow(i, u)
		return nil
	}
	pad := widget.NewPad(s.seg)
	pad.Padding = switchRoom
	s.fold = widget.NewFold(pad, false)
	return s
}

// windowName is what the switcher calls window i of wins.
func windowName(wins []Window, i int) string {
	if t := wins[i].Title; t != "" {
		return t
	}
	return "Window " + strconv.Itoa(i+1)
}

// update shows the windows, with window at chosen, and opens where the
// panes stand one at a time among more than one window, outside full
// screen.
func (s *switcher) update(wins []Window, at int, u *gunim.UI) {
	items := make([]widget.SegmentedItem, len(wins))
	for i := range wins {
		items[i] = widget.SegmentedItem{Key: widget.Key(wins[i].ID), Label: windowName(wins, i)}
	}
	if !slices.Equal(items, s.items) {
		s.seg.SetItems(items, u)
		s.items = items
		u.Invalidate()
	}
	if at >= 0 {
		s.seg.SetSelected(at, u)
	}
	s.fold.SetOpen(s.w.narrow && !s.w.full && len(wins) > 1, u)
}
