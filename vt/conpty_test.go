package vt

import "testing"

// shrunkAndGrown is a pane made shorter, a listing run that scrolls part
// of itself off the top, and the pane made taller again: what a phone's
// keyboard opening and closing does to a shared window.
func shrunkAndGrown(h *harness) {
	h.write("$ ")
	h.term.Resize(20, 3)
	h.write("dir\r\none\r\ntwo\r\nthree\r\nfour\r\n$ ")
	h.term.Resize(20, 6)
}

// Over a ConPTY, a pane made taller takes nothing back from history and
// the cursor stays on its row, as ConPTY's own does. A prompt the shell
// then puts on that row by number lands on the prompt's line.
func TestATallerConPTYPaneKeepsTheCursorOnItsRow(t *testing.T) {
	h := newHarness(t, 20, 6)
	h.write("\x1b[?9001h")
	shrunkAndGrown(h)

	h.wantLines("three", "four", "$", "", "", "")
	h.wantCursor(2, 2)

	// cmd redrawing its line on Up: ConPTY puts the cursor on row 3.
	h.write("\x1b[3;1H\x1b[K$ dir")
	h.wantLines("three", "four", "$ dir", "", "", "")
}

// Any other pane made taller shows again what scrolled off, and the
// cursor moves down with its line.
func TestATallerPaneTakesLinesBackFromHistory(t *testing.T) {
	h := newHarness(t, 20, 6)
	shrunkAndGrown(h)

	h.wantLines("$ dir", "one", "two", "three", "four", "$")
	h.wantCursor(2, 5)
}

// Over a ConPTY, a shorter pane keeps the text below the cursor, as
// ConPTY keeps its last line of text, and gives up rows at the top.
func TestAShorterConPTYPaneKeepsTheTextBelowTheCursor(t *testing.T) {
	h := newHarness(t, 20, 4)
	h.write("\x1b[?9001ha\r\nb\r\n$ \r\nlist\x1b[3;3H")

	h.term.Resize(20, 3)

	h.wantLines("b", "$", "list")
	h.wantCursor(2, 1)
}

// Any other shorter pane gives up the rows below the cursor first.
func TestAShorterPaneGivesUpTheRowsBelowTheCursor(t *testing.T) {
	h := newHarness(t, 20, 4)
	h.write("a\r\nb\r\n$ \r\nlist\x1b[3;3H")

	h.term.Resize(20, 3)

	h.wantLines("a", "b", "$")
	h.wantCursor(2, 2)
}

// Over a ConPTY, a wider pane takes nothing back from history either:
// the rows a line no longer needs leave blank rows below.
func TestAWiderConPTYPaneTakesNothingBackFromHistory(t *testing.T) {
	h := newHarness(t, 10, 3)
	h.write("\x1b[?9001hone\r\ntwo\r\nthree\r\n0123456789abcde\r\n$ ")

	h.term.Resize(20, 3)

	h.wantLines("0123456789abcde", "$", "")
	h.wantCursor(2, 1)
}

// Any other wider pane fills the rows a line no longer needs from
// history.
func TestAWiderPaneTakesLinesBackFromHistory(t *testing.T) {
	h := newHarness(t, 10, 3)
	h.write("one\r\ntwo\r\nthree\r\n0123456789abcde\r\n$ ")

	h.term.Resize(20, 3)

	h.wantLines("three", "0123456789abcde", "$")
	h.wantCursor(2, 2)
}

// Over a ConPTY, a line that ran on from history onto the screen's top
// row is re-wrapped from that row, as ConPTY holds the screen alone.
func TestAConPTYPaneRewrapsTheScreenApartFromHistory(t *testing.T) {
	for _, c := range []struct {
		conpty bool
		top    string
	}{{true, "xy"}, {false, "IJxy"}} {
		h := newHarness(t, 10, 2)
		h.term.SetConPTYGrowth(c.conpty)
		h.write("0123456789ABCDEFGHIJxy\r\n$ ")

		h.term.Resize(6, 2)

		h.wantLines(c.top, "$")
		h.wantCursor(2, 1)
	}
}

// ConPTY asks for win32-input-mode as it starts, and that is how a pane
// knows its program runs in one, wherever it runs: on this machine, on
// another kakel, or behind ssh. It asks again after a reset, and turns
// it off as it ends.
func TestWin32InputModeSaysTheProgramRunsInAConPTY(t *testing.T) {
	h := newHarness(t, 20, 4)
	if h.term.ConPTYGrowth() {
		t.Fatal("a new terminal grows as ConPTY does")
	}
	// What OpenConsole writes as it starts.
	h.write("\x1b[c\x1b[?1004h\x1b[?9001h")
	if !h.term.ConPTYGrowth() {
		t.Fatal("?9001h did not turn on ConPTY growth")
	}

	// Another emulator brought to where this one stands grows the same.
	seq, _ := h.term.Replay()
	other := newHarness(t, 20, 4)
	other.write(seq)
	if !other.term.ConPTYGrowth() {
		t.Error("a replay left ConPTY growth behind")
	}

	h.write("\x1bc")
	if h.term.ConPTYGrowth() {
		t.Error("a reset kept ConPTY growth")
	}
	h.write("\x1b[?1004h\x1b[?9001h\x1b[?9001l")
	if h.term.ConPTYGrowth() {
		t.Error("?9001l did not turn off ConPTY growth")
	}
	if len(h.replies) != 1 {
		t.Errorf("win32-input-mode was answered: %q", h.replies)
	}
}

// A cursor saved on the ordinary screen moves with that screen's text
// when the pane is resized from the full screen, not with the full
// screen's.
func TestASavedCursorMovesWithItsOwnScreen(t *testing.T) {
	h := newHarness(t, 20, 4)
	h.write("\x1b[?9001ha\r\nb\r\n$ \r\nlist\x1b[3;3H\x1b7\x1b[?47h")

	h.term.Resize(20, 3)
	h.write("\x1b[?47l\x1b8x")

	h.wantLines("b", "$ x", "list")
}

// KeptRow names the row Resize keeps as it makes a screen shorter: after
// the resize it is the last row, on the ordinary screen and the
// alternate, over a ConPTY and not.
func TestKeptRowIsTheRowAShorterScreenKeeps(t *testing.T) {
	for name, out := range map[string]string{
		"plain":                      "a\r\nb\r\nc\r\n$ \r\nlist\x1b[4;3H",
		"conpty, text below":         "\x1b[?9001ha\r\nb\r\nc\r\n$ \r\nlist\x1b[4;3H",
		"conpty, cursor last":        "\x1b[?9001ha\r\nb\r\nc\r\nd\r\n$ ",
		"alternate, text below":      "\x1b[?1049ha\r\nb\r\nc\r\n$ \r\nlist\x1b[4;3H",
		"conpty alternate, below":    "\x1b[?9001h\x1b[?1049ha\r\nb\r\nc\r\n$ \r\nlist\x1b[4;3H",
		"cursor above the last rows": "a\x1b[1;2H",
	} {
		t.Run(name, func(t *testing.T) {
			h := newHarness(t, 20, 5)
			h.write(out)
			kept := h.term.Screen().KeptRow()
			line := h.line(kept)
			if kept < 2 {
				// Nothing need go: the screen keeps its top rows.
				h.term.Resize(20, 3)
				if got := h.line(kept); got != line {
					t.Fatalf("row %d was %q and is %q", kept, line, got)
				}
				return
			}
			h.term.Resize(20, 3)
			if got := h.line(2); got != line {
				t.Fatalf("kept row %d was %q, and the last row after is %q", kept, line, got)
			}
		})
	}
}
