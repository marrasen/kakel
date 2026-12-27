package phoneview

import (
	"fmt"
	"testing"
	"time"

	"github.com/marrasen/gunim/geom"

	"github.com/marrasen/kakel/screen"
)

// landSize is the small phone lying down.
var landSize = geom.Sz(740, 360)

// longName and longTitle are longer than a phone's row.
const (
	longName  = "robins-workstation-under-the-stairs-in-the-old-house"
	longTitle = "~/src/kakel/phoneview/a-folder-with-a-long-name-indeed (vim edges_test.go)"
)

// Many computers, a long name and long titles fit the list, which
// scrolls, and the largest text still fits a row.
func TestALongList(t *testing.T) {
	for _, scale := range []float32{1, 2} {
		t.Run(fmt.Sprintf("x%g", scale), func(t *testing.T) {
			eachTheme(t, func(t *testing.T, dark bool) {
				h := newHub()
				h.scale = scale
				p := h.open(t, browserKey(t), dark, "", phoneSize)
				long := h.newComputer(t, "long", longName, longTitle, "htop")
				p.name += fmt.Sprintf("-x%g", scale)
				p.allow("", long)
				p.conns.Retry("long")
				for i := range 11 {
					id := fmt.Sprintf("c%02d", i)
					c := h.newComputer(t, id, fmt.Sprintf("computer %d", i+1), "~")
					p.allow("", c)
					p.conns.Retry(id)
				}
				p.await("all twelve open", func(st State) bool {
					open := 0
					for _, c := range st.Cards {
						if c.Open {
							open++
						}
					}
					return open == 12
				})
				p.settle()
				p.shot("twelve")
				p.tap(longTitle)
				p.await("the terminal", func(st State) bool { return st.Term != nil && st.Term.Working })
				p.settle()
				p.shot("long-title")
			})
		})
	}
}

// Lying down, the PIN's screen and a terminal fit the phone, and with the
// phone's keyboard up the terminal's keys stay above it.
func TestLyingDownAndTheKeyboard(t *testing.T) {
	eachTheme(t, func(t *testing.T, dark bool) {
		h := newHub()
		desk := h.newComputer(t, "desk", "desk", "~/src/kakel")
		p := h.open(t, browserKey(t), dark, "", landSize)
		p.allow("135790", desk)
		p.conns.Retry("desk")
		// The only computer asking, the page goes to the PIN by itself.
		p.await("the PIN's screen", func(st State) bool { return st.Screen == ScreenPIN })
		p.settle()
		p.shot("pin")
		p.typePIN("135790")
		// The list comes as soon as Checking the PIN… has been seen.
		typed := time.Now()
		p.await("the list", func(st State) bool {
			d, _ := cardOf(st, "desk")
			return d.Open && len(d.Terms) == 1 && st.Screen == ScreenList
		})
		if took := time.Since(typed); took > 900*time.Millisecond {
			t.Errorf("the list came %v after the right PIN", took)
		}
		p.settle()
		p.shot("list")
		p.tap("~/src/kakel")
		p.await("the terminal", func(st State) bool { return st.Term != nil && st.Term.Working })
		p.settle()
		p.shot("terminal")
		cols, rows := p.given(desk.prog("p1"))

		p.win.Offscreen().SetKeyboardCover(160)
		p.moving("keyboard", 12)
		p.settle()
		p.shot("keyboard")
		if c, r := p.given(desk.prog("p1")); c != cols || r >= rows {
			t.Errorf("with the keyboard up the terminal went from %dx%d to %dx%d", cols, rows, c, r)
		}
		keys, ok := p.find("Esc")
		if !ok {
			t.Fatalf("no Esc key:\n%s", p.dump())
		}
		if keys.Bounds.Max.Y > landSize.H-160 {
			t.Errorf("the keys end at %g, under the keyboard at %g", keys.Bounds.Max.Y, landSize.H-160)
		}
	})
}

// A terminal taken over on a page with room for the size its screen starts
// at still has the computer told that size, though the screen never
// changes size here.
func TestATerminalTakenOverIsGivenThePagesSize(t *testing.T) {
	h := newHub()
	desk := h.newComputer(t, "desk", "desk", "~/src/kakel")
	p := h.open(t, browserKey(t), false, "", geom.Sz(700, 700))
	p.allow("", desk)
	p.conns.Retry("desk")
	p.await("the list", func(st State) bool {
		d, _ := cardOf(st, "desk")
		return d.Open && len(d.Terms) == 1
	})
	p.settle()
	p.tap("~/src/kakel")
	p.await("the terminal", func(st State) bool { return st.Term != nil && st.Term.Working })
	// The window is made the size whose room fits the screen as it
	// starts: a cell's size is seen from two windows, and the window
	// sized from there, a cell at a time.
	at := func(size geom.Size) (cols, rows int) {
		p.win.Offscreen().Resize(size)
		p.settle()
		return p.given(desk.prog("p1"))
	}
	c0, r0 := at(geom.Sz(700, 700))
	c1, r1 := at(geom.Sz(900, 900))
	if c1 <= c0 || r1 <= r0 {
		t.Fatalf("a larger window has %dx%d, the smaller %dx%d", c1, r1, c0, r0)
	}
	cell := geom.Sz(200/float32(c1-c0), 200/float32(r1-r0))
	size := geom.Sz(900+(float32(screen.Cols-c1)+0.5)*cell.W, 900+(float32(screen.Rows-r1)+0.5)*cell.H)
	cols, rows := at(size)
	for range 10 {
		if cols == screen.Cols && rows == screen.Rows {
			break
		}
		size.W += float32(screen.Cols-cols) * cell.W / 2
		size.H += float32(screen.Rows-rows) * cell.H / 2
		cols, rows = at(size)
	}
	if cols != screen.Cols || rows != screen.Rows {
		t.Fatalf("no window found whose terminal is %dx%d: the last, %v, has %dx%d", screen.Cols, screen.Rows, size, cols, rows)
	}
	p.tap("Back")
	p.await("the list", func(st State) bool { return st.Term == nil && st.Screen == ScreenList })
	p.settle()
	p.tap("~/src/kakel")
	p.await("the terminal again", func(st State) bool { return st.Term != nil && st.Term.Working })
	p.settle()
	if c, r := p.given(desk.prog("p1")); c != screen.Cols || r != screen.Rows {
		t.Errorf("the terminal taken over again is %dx%d", c, r)
	}
}
