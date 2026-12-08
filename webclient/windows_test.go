//go:build !js

package main_test

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/marrasen/gunim/widget/dock"

	"github.com/marrasen/kakel/guestconn"
	"github.com/marrasen/kakel/guestlook"
	"github.com/marrasen/kakel/internal/filmtest"
	"github.com/marrasen/kakel/internal/webtest"
)

// hostWin is one of the host's windows: what it is called and how its
// panes stand.
type hostWin struct {
	title string
	l     dock.Layout
}

// publishWindows says the share is of the host's windows, as a share of
// panes from several windows, or Everything, is.
func (h *host) publishWindows(wins ...hostWin) {
	h.t.Helper()
	h.mu.Lock()
	defer h.mu.Unlock()
	h.st.Panes, h.st.Windows = nil, nil
	for _, w := range wins {
		root := w.l.Windows[0].Root
		for _, id := range root.Items() {
			s := h.panes[id].Size()
			h.st.Panes = append(h.st.Panes, guestconn.Pane{ID: id, Title: id, Kind: guestconn.KindTerminal, Icon: "terminal", Cols: s.Cols, Rows: s.Rows})
		}
		raw, err := guestlook.Layout(root, func(string) bool { return true })
		if err != nil {
			h.t.Fatal(err)
		}
		h.st.Windows = append(h.st.Windows, guestconn.Window{Title: w.title, Layout: raw})
	}
	h.st.Layout = h.st.Windows[0].Layout
	if err := h.host.Publish(h.st); err != nil {
		h.t.Fatal(err)
	}
}

// moved reports whether the page's bars of tabs come to be want, in any
// order, within a while.
func moved(p *webtest.Page, want [][]string, within time.Duration) bool {
	key := func(g [][]string) []string {
		out := make([]string, len(g))
		for i, tabs := range g {
			out[i] = strings.Join(tabs, " ")
		}
		slices.Sort(out)
		return out
	}
	for end := time.Now().Add(within); time.Now().Before(end); time.Sleep(200 * time.Millisecond) {
		if g, err := groupsOf(p); err == nil && slices.Equal(key(g), key(want)) {
			return true
		}
	}
	return false
}

// twoHostWindows is p1 and p2 in the host's window "work", and p3 in one
// it gives no name.
func twoHostWindows() []hostWin {
	return []hostWin{{"work", dock.NewLayout(true, "p1", "p2")}, {"", dock.NewLayout(true, "p3")}}
}

// A share of two windows shows both on a desktop, side by side, and the
// guest arranges them as freely as one window's panes. A window the host
// opens comes as it opens.
func TestAGuestSeesEveryWindowOnADesktop(t *testing.T) {
	h := newHost(t, "p1", "p2", "p3", "p4")
	h.publishWindows(twoHostWindows()...)
	p := h.open(1200, 800, 1)
	h.join(p, "Bo")
	shows(p, "p1", "~$")
	shows(p, "p3", "~$")
	awaitGroups(t, p, "both windows", []string{"p1", "p2"}, []string{"p3"})
	awaitCount(t, p, "Windows", 0)
	steady()
	if a, b := tabOf(t, p, "p1"), tabOf(t, p, "p3"); b[0] < 600 || a[0] > 600 {
		t.Errorf("the windows do not stand side by side: p1's tab at %v, p3's at %v", a, b)
	}
	keep(t, p, "guest-windows-desktop")

	// A window the host opens comes, beside the others.
	h.publishWindows(append(twoHostWindows(), hostWin{"build", dock.NewLayout(true, "p4")})...)
	awaitGroups(t, p, "a new window", []string{"p1", "p2"}, []string{"p3"}, []string{"p4"})
	shows(p, "p4", "~$")
	steady()
	if a, b := tabOf(t, p, "p3"), tabOf(t, p, "p4"); b[0] <= a[0] {
		t.Errorf("the new window is not at the right: p3's tab at %v, p4's at %v", a, b)
	}
	keep(t, p, "guest-windows-new")

	// p4 into the first window's tabs: arranged freely.
	// A page that draws a frame in as long as a drag takes may miss one:
	// again, as a person would.
	// Each try starts from the arrangement the first did, so a drop in
	// the wrong place is not hidden by a later try that lands.
	want := [][]string{{"p1", "p2", "p4"}, {"p3"}}
	start, err := groupsOf(p)
	if err != nil {
		t.Fatal(err)
	}
	for try := 0; try < 3; try++ {
		if try > 0 {
			if now, err := groupsOf(p); err != nil || !slices.EqualFunc(now, start, slices.Equal) {
				t.Fatalf("try %d missed and left the tabs %v (%v), not %v as they began", try, now, err, start)
			}
		}
		p2 := tabOf(t, p, "p2")
		p.Drag(tabOf(t, p, "p4"), [2]float64{p2[0] + 40, p2[1]}, "left")
		if moved(p, want, 10*time.Second) {
			break
		}
	}
	awaitGroups(t, p, "p4 moved", want...)
	awaitCount(t, p, "Arrange like Anna", 1)
	steady()
	keep(t, p, "guest-windows-arranged")
	press(t, p, "Arrange like Anna")
	awaitGroups(t, p, "like the host", []string{"p1", "p2"}, []string{"p3"}, []string{"p4"})
	h.sound(p, false)
}

// On a phone one window's panes stand at a time, and a switcher under
// the bar moves between the windows, those the host opens too. That the
// next window slides in, a frame at a time, guestview's tests check, and
// TestFilmAGuestSwitchingWindows films.
func TestAGuestSwitchesWindowsOnAPhone(t *testing.T) {
	h := newHost(t, "p1", "p2", "p3", "p4")
	h.publishWindows(twoHostWindows()...)
	p := h.open(390, 844, 2)
	p.Call("Emulation.setTouchEmulationEnabled", map[string]any{"enabled": true, "maxTouchPoints": 5}, nil)
	h.join(p, "Bo")
	shows(p, "p1", "~$")
	awaitGroups(t, p, "the first window", []string{"p1", "p2"})
	awaitCount(t, p, "Windows", 1)
	steady()
	keep(t, p, "guest-windows-phone-1")

	// A finger, as on a phone: the switch by touch. The other switches
	// below click, which the page takes the other way.
	if at := placeOfPart(t, p, "Window 2"); len(at) == 2 {
		p.Tap(at[0], at[1], 80*time.Millisecond)
	}
	awaitGroups(t, p, "the second window", []string{"p3"})
	shows(p, "p3", "~$")
	steady()
	keep(t, p, "guest-windows-phone-2")

	// A third window comes, and the switcher has it.
	h.publishWindows(append(twoHostWindows(), hostWin{"build", dock.NewLayout(true, "p4")})...)
	press(t, p, "build")
	awaitGroups(t, p, "the new window", []string{"p4"})
	shows(p, "p4", "~$")

	press(t, p, "work")
	awaitGroups(t, p, "back to the first", []string{"p1", "p2"})
	h.sound(p, false)
}

// The switcher goes as the second window does.
func TestTheSwitcherGoesWithTheSecondWindow(t *testing.T) {
	h := newHost(t, "p1", "p2", "p3")
	h.publishWindows(twoHostWindows()...)
	p := h.open(390, 844, 2)
	p.Call("Emulation.setTouchEmulationEnabled", map[string]any{"enabled": true, "maxTouchPoints": 5}, nil)
	h.join(p, "Bo")
	awaitCount(t, p, "Windows", 1)
	h.publishWindows(hostWin{"work", dock.NewLayout(true, "p1", "p2")})
	awaitCount(t, p, "Windows", 0)
	awaitGroups(t, p, fmt.Sprintf("%s alone", "work"), []string{"p1", "p2"})
	h.sound(p, false)
}

// TestFilmAGuestSwitchingWindows films a guest on a phone moving between
// the host's windows, and one coming. It runs only with KAKEL_FILM naming
// a folder, for a person to look at.
func TestFilmAGuestSwitchingWindows(t *testing.T) {
	dir := filmtest.Dir(t)
	h := newHost(t, "p1", "p2", "p3", "p4")
	h.publishWindows(twoHostWindows()...)
	p := h.open(390, 844, 2)
	p.Call("Emulation.setTouchEmulationEnabled", map[string]any{"enabled": true, "maxTouchPoints": 5}, nil)
	h.join(p, "Bo")
	shows(p, "p1", "~$")
	steady()
	f := filmtest.New(t, dir, "browser-guest-windows-phone")
	stop, done := filmPage(p, f)
	steady()
	press(t, p, "Window 2")
	steady()
	h.publishWindows(append(twoHostWindows(), hostWin{"build", dock.NewLayout(true, "p4")})...)
	steady()
	press(t, p, "build")
	steady()
	press(t, p, "work")
	steady()
	close(stop)
	f.Done(<-done)
}
