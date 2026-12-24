package vt

import (
	"fmt"
	"strings"

	"github.com/marrasen/kakel/grid"
)

// ReplayAll is Replay with the scrollback in front of it, for an emulator of this size that is new: the lines are
// written so that they scroll up into its scrollback, and the screen is drawn over them.
func (t *Terminal) ReplayAll() (seq string, whole bool) {
	seq, whole = t.Replay()
	s := t.scr
	lines := s.pri.scrollback
	if len(lines) == 0 {
		return seq, whole
	}
	g := grid.New(s.cols, len(lines), s.palette.FG, s.palette.BG)
	for y, l := range lines {
		for x := range min(len(l), s.cols) {
			g.Set(x, y, l[x])
		}
	}
	var b strings.Builder
	writeRows(&b, g, &rest{url: t.LinkURL}, true, 0)
	// The rows still showing go up into the scrollback as well
	fmt.Fprintf(&b, "\x1b[%d;1H%s", s.rows, strings.Repeat("\n", min(len(lines), s.rows)))
	return b.String() + seq, whole
}
