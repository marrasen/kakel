package vt

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/marrasen/kakel/grid"
)

// liveRows are the rows t shows, each with its trailing blanks cut.
func liveRows(t *Terminal, cols, rows int) []string {
	g := grid.New(cols, rows, t.scr.palette.FG, t.scr.palette.BG)
	t.RenderLive(g)
	var out []string
	for y := range rows {
		out = append(out, strings.TrimRight(strings.ReplaceAll(rowText(g, y), "\x00", " "), " "))
	}
	return out
}

// A screen whose cursor stands below the last row that shows something,
// as after a command printed its lines and has not printed its prompt yet,
// sent to a far end with fewer rows: the rows under the last one shown are
// no longer written (#577), so the far end scrolls only up to that row,
// and the cursor, put back at its row, which is past the far end's last,
// lands on that row instead of under it. What the program writes next
// writes over its own last line there.
func TestTheCursorBelowTheLastRowStaysBelowIt(t *testing.T) {
	a := New(80, 24, DefaultPalette(), 50, Callbacks{})
	for i := range 15 {
		_, _ = fmt.Fprintf(a, "line %d\r\n", i)
	}
	seq, _ := a.Replay()
	b := New(80, 10, DefaultPalette(), 50, Callbacks{})
	_, _ = b.Write([]byte(seq))
	_, _ = b.Write([]byte("next"))
	screen := liveRows(b, 80, 10)
	if !slices.Contains(screen, "line 14") {
		t.Fatalf("the far end's last line was written over; it shows\n%s", strings.Join(screen, "\n"))
	}
}

// A coloured row with nothing on it, under the prompt, as a program that
// paints its background leaves, still arrives: it shows something.
func TestAColouredEmptyRowUnderThePromptArrives(t *testing.T) {
	a := New(20, 5, DefaultPalette(), 50, Callbacks{})
	_, _ = a.Write([]byte("$ \r\n\r\n\x1b[44m\x1b[K\x1b[0m\x1b[1;3H"))
	seq, _ := a.Replay()
	b := New(20, 5, DefaultPalette(), 50, Callbacks{})
	_, _ = b.Write([]byte(seq))
	ga := grid.New(20, 5, a.scr.palette.FG, a.scr.palette.BG)
	a.RenderLive(ga)
	gb := grid.New(20, 5, b.scr.palette.FG, b.scr.palette.BG)
	b.RenderLive(gb)
	if ga.At(5, 2).BG != gb.At(5, 2).BG {
		t.Fatalf("the coloured row reads %v at the far end, %v here", gb.At(5, 2).BG, ga.At(5, 2).BG)
	}
	if c := gb.Cursor(); c.X != 2 || c.Y != 0 {
		t.Fatalf("the far end's cursor is at %d,%d", c.X, c.Y)
	}
}
