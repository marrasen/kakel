package phoneview

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/marrasen/gunim"
	"github.com/marrasen/gunim/gunimtest"
	gi "github.com/marrasen/gunim/input"

	"github.com/marrasen/kakel/guestview"
	"github.com/marrasen/kakel/screen"
)

// viewStage is the page's view alone, in a window the size of a phone,
// shown the states a test gives it.
type viewStage struct {
	t    *testing.T
	win  *gunim.Window
	view *pageView
	st   State
	name string
}

func newViewStage(t *testing.T, dark bool, st State) *viewStage {
	t.Helper()
	th := themeOf(t, dark)
	s := &viewStage{t: t, st: st, name: shotName(t, dark)}
	s.win = gunimtest.NewWith(t, gunim.WindowOptions{Size: phoneSize, Theme: guestview.Own(th.Theme, true)})
	s.win.PaintWhenLooked(false)
	cfg := Config{Theme: th, Touch: true}
	gunim.RegisterView(s.win, topic, func(st State) *pageView {
		s.view = newPageView(screen.NewShells(), cfg, st)
		return s.view
	}, (*pageView).update)
	if err := s.win.Client().Mount(gunim.Root, topic, topic, s.st, topic); err != nil {
		t.Fatal(err)
	}
	s.frames(3)
	return s
}

func (s *viewStage) show(do func(st *State)) {
	s.t.Helper()
	do(&s.st)
	if err := s.win.Client().Publish(topic, s.st); err != nil {
		s.t.Fatal(err)
	}
	s.frames(1)
}

func (s *viewStage) frames(n int) {
	for range n {
		s.win.Frame(time.Second / 60)
	}
}

func (s *viewStage) shot(name string) {
	s.t.Helper()
	if dir := os.Getenv("KAKEL_SHOTS"); dir != "" {
		gunimtest.WritePNG(s.t, filepath.Join(dir, s.name+"-"+name+".png"), gunimtest.Pixels(s.t, s.win))
	}
}

// listed is the list with two computers.
func listed() State {
	return State{Screen: ScreenList, Cards: []Card{
		{ID: "desk", Name: "desk", Dot: DotOn, Open: true, Terms: []Row{{ID: "p1", Title: "~/src/kakel"}}},
		{ID: "nas", Name: "nas", Dot: DotOff, Says: "Not reached since 18:40. Is it on, with kakel running?"},
	}}
}

// The list comes back after another screen, also when it comes back fast,
// and is drawn whole.
func TestTheListComesBack(t *testing.T) {
	for _, wait := range []int{0, 1, 5, 60} {
		s := newViewStage(t, false, listed())
		s.show(func(st *State) { st.Screen, st.Unpaired, st.UnpairedSays = ScreenUnpaired, unpairedTitle, "x" })
		s.frames(wait)
		s.show(func(st *State) { *st = listed() })
		s.frames(90)
		if _, ok := findIn(s.win, "~/src/kakel"); !ok {
			s.shot("comes-back")
			t.Log(dumpOf(s.win))
			t.Errorf("after %d frames on another screen, the list isn't drawn", wait)
		}
	}
}

// tap taps what is called name, as a finger does.
func (s *viewStage) tap(name string) {
	s.t.Helper()
	n, ok := findIn(s.win, name)
	if !ok {
		s.t.Fatalf("nothing named %q on the page:\n%s", name, dumpOf(s.win))
	}
	at := n.Bounds.Center()
	s.win.Input(gi.PointerDown{Pos: at, Button: gi.ButtonPrimary, Clicks: 1, Touch: true, Time: time.Now()})
	s.frames(2)
	s.win.Input(gi.PointerUp{Pos: at, Button: gi.ButtonPrimary, Touch: true, Time: time.Now()})
	s.frames(2)
}

// A digit typed as soon as a PIN is handed over, before the page asks for
// it again, is kept: the pad cleared itself, and isn't cleared again. A
// new mode that comes of something else clears it.
func TestAQuickFingerKeepsItsDigit(t *testing.T) {
	s := newViewStage(t, false, listed())
	s.show(func(st *State) { st.Screen, st.PIN.Mode, st.PIN.Title = ScreenPIN, PINChoose, chooseTitle })
	s.frames(90)
	for _, d := range "1357902" {
		s.tap(string(d))
	}
	if n := s.view.pin.pad.Len(); n != 1 {
		t.Fatalf("after a PIN and one digit more, the pad holds %d", n)
	}
	s.show(func(st *State) { st.PIN.Mode, st.PIN.Title, st.PIN.Taken = PINAgain, againTitle, 1 })
	s.frames(10)
	if n := s.view.pin.pad.Len(); n != 1 {
		t.Errorf("asked for the PIN again, the pad holds %d digits, not the 1 typed", n)
	}
	s.show(func(st *State) { st.PIN.Mode, st.PIN.Title = PINEnter, pinTitle("") })
	s.frames(10)
	if n := s.view.pin.pad.Len(); n != 0 {
		t.Errorf("asked for another PIN, the pad holds %d digits", n)
	}
}
