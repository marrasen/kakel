package vt

import (
	"fmt"
	"testing"

	"github.com/marrasen/kakel/grid"
)

// ReplayAll brings a new emulator the scrollback as well as the screen, colours and wrapped lines alike.
func TestReplayAllCarriesTheScrollback(t *testing.T) {
	src := New(20, 5, DefaultPalette(), DefaultScrollback, Callbacks{})
	for i := range 30 {
		_, _ = fmt.Fprintf(src, "line %d\r\n", i)
	}
	_, _ = src.Write([]byte("\x1b[31mred\x1b[0m and a line long enough to wrap round\r\n$ "))
	seq, whole := src.ReplayAll()
	if !whole {
		t.Fatal("the replay is not whole")
	}
	dst := New(20, 5, DefaultPalette(), DefaultScrollback, Callbacks{})
	_, _ = dst.Write([]byte(seq))
	if got, want := dst.History(), src.History(); got != want {
		t.Fatalf("%d lines of scrollback, want %d", got, want)
	}
	for back := 0; back <= src.History(); back++ {
		a, b := grid.New(20, 5, src.scr.palette.FG, src.scr.palette.BG), grid.New(20, 5, src.scr.palette.FG, src.scr.palette.BG)
		src.RenderBack(a, back)
		dst.RenderBack(b, back)
		for y := range 5 {
			for x := range 20 {
				if ca, cb := a.At(x, y), b.At(x, y); ca.Rune != cb.Rune || ca.FG != cb.FG || ca.Wrapped != cb.Wrapped {
					t.Fatalf("%d back, the cell at %d,%d is %q %v, want %q %v", back, x, y, cb.Rune, cb.FG, ca.Rune, ca.FG)
				}
			}
		}
	}
	if sc, dc := src.scr.cursor, dst.scr.cursor; sc.X != dc.X || sc.Y != dc.Y {
		t.Errorf("the cursor is at %d,%d, want %d,%d", dc.X, dc.Y, sc.X, sc.Y)
	}
}

// With no scrollback, ReplayAll is Replay.
func TestReplayAllWithNoScrollbackIsReplay(t *testing.T) {
	src := New(20, 5, DefaultPalette(), DefaultScrollback, Callbacks{})
	_, _ = src.Write([]byte("one\r\ntwo"))
	all, _ := src.ReplayAll()
	if screen, _ := src.Replay(); all != screen {
		t.Errorf("ReplayAll is %q, want %q", all, screen)
	}
}
