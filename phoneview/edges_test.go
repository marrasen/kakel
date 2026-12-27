package phoneview

import (
	"fmt"
	"testing"
	"time"

	"github.com/marrasen/gunim/geom"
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
		cols, rows := desk.prog("p1").Size()

		p.win.Offscreen().SetKeyboardCover(160)
		p.moving("keyboard", 12)
		p.settle()
		p.shot("keyboard")
		if c, r := desk.prog("p1").Size(); c != cols || r >= rows {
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
