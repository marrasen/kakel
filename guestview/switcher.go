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
// as a second window comes, and away as it goes.
type switcher struct {
	w    *windowPage
	fold *widget.Fold
	// pages holds the switcher shown, seg. When the windows or their
	// names change, a new switcher fades in over the last as it fades
	// away, so no option or label jumps in one frame.
	//
	// TODO(gunim#594): once Segmented animates its options coming and
	// going itself, set seg.Items in place and drop pages.
	pages *widget.Pages
	seg   *widget.Segmented
	// names are the windows' names, as the switcher shows them.
	names []string
}

func newSwitcher(w *windowPage) *switcher {
	s := &switcher{w: w}
	s.seg = s.newSeg(nil)
	s.pages = widget.NewPages(s.seg)
	pad := widget.NewPad(s.pages)
	pad.Padding = switchRoom
	s.fold = widget.NewFold(pad, false)
	return s
}

// newSeg is a switcher of the windows named names.
func (s *switcher) newSeg(names []string) *widget.Segmented {
	seg := widget.NewSegmented(names...)
	// The keyboard stays in the terminal, and goes to the window picked.
	seg.Tooltip, seg.KeepFocus = "Windows", true
	seg.OnChange = func(i int, u *gunim.UI) gunim.Intent {
		s.w.toWindow(i, u)
		return nil
	}
	return seg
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
	names := make([]string, len(wins))
	for i := range wins {
		names[i] = windowName(wins, i)
	}
	if !slices.Equal(names, s.names) {
		if s.names == nil {
			// The first names: nothing is shown yet to fade from.
			s.seg.Items = names
		} else {
			seg := s.newSeg(names)
			seg.SetSelected(min(s.seg.Selected(), len(names)-1), nil)
			s.seg = seg
			s.pages.Show(seg, geom.Point{}, u)
		}
		s.names = names
		u.Invalidate()
	}
	if at >= 0 {
		s.seg.SetSelected(at, u)
	}
	s.fold.SetOpen(s.w.narrow && !s.w.full && len(wins) > 1, u)
}
