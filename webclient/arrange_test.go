//go:build !js

package main_test

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/marrasen/kakel/guestconn"
	"github.com/marrasen/kakel/internal/filmtest"
	"github.com/marrasen/kakel/internal/webtest"
)

// groupsOf is the page's bars of tabs, each the names of its tabs.
func groupsOf(p *webtest.Page) ([][]string, error) {
	var g [][]string
	err := p.TryEval(`kakelGuest.groups()`, &g)
	return g, err
}

// awaitGroups waits until the page's bars of tabs are want, in any
// order.
func awaitGroups(t *testing.T, p *webtest.Page, what string, want ...[]string) {
	t.Helper()
	byFirst := func(a, b []string) int { return strings.Compare(strings.Join(a, " "), strings.Join(b, " ")) }
	want = slices.SortedFunc(slices.Values(want), byFirst)
	await(t, func() string {
		g, err := groupsOf(p)
		g = slices.SortedFunc(slices.Values(g), byFirst)
		if err != nil || !slices.EqualFunc(g, want, slices.Equal) {
			return fmt.Sprintf("%s: the tabs are %v (%v), want %v", what, g, err, want)
		}
		return ""
	})
}

// awaitCount waits until n parts of the page are called name.
func awaitCount(t *testing.T, p *webtest.Page, name string, n int) {
	t.Helper()
	await(t, func() string {
		var got int
		if err := p.TryEval(fmt.Sprintf(`kakelGuest.count(%q)`, name), &got); err != nil || got != n {
			return fmt.Sprintf("%d parts are called %q (%v), want %d", got, name, err, n)
		}
		return ""
	})
}

// tabOf is where the tab of a pane called name is, once it stays there.
func tabOf(t *testing.T, p *webtest.Page, name string) [2]float64 {
	t.Helper()
	var was, at []float64
	still := 0
	await(t, func() string {
		at = nil
		if err := p.TryEval(fmt.Sprintf(`kakelGuest.tabAt(%q)`, name), &at); err != nil || len(at) != 2 {
			still = 0
			return fmt.Sprintf("no tab is called %q (%v)", name, err)
		}
		if slices.Equal(at, was) {
			still++
		} else {
			was, still = at, 0
		}
		if still < 2 {
			return fmt.Sprintf("the tab %q is still moving", name)
		}
		return ""
	})
	if len(at) != 2 {
		return [2]float64{}
	}
	return [2]float64{at[0], at[1]}
}

// A guest on a desktop splits a pane, moves a tab and closes one, for
// itself alone, and has the host's arrangement back.
func TestAGuestArrangesOnADesktop(t *testing.T) {
	h := newHost(t, "p1", "p2", "p3")
	h.publishAs(split())
	p := h.open(1200, 800, 1)
	h.join(p, "Bo")
	shows(p, "p1", "~$")
	awaitGroups(t, p, "the host's", []string{"p1", "p2"}, []string{"p3"}, []string{"Files"})
	steady()

	// p2 to the right of p3: a split of its own.
	p3 := tabOf(t, p, "p3")
	p.Drag(tabOf(t, p, "p2"), [2]float64{1120, p3[1] + 120}, "left")
	awaitGroups(t, p, "split", []string{"p1"}, []string{"p3"}, []string{"p2"}, []string{"Files"})
	awaitCount(t, p, "Arrange like Anna", 1)
	steady()
	keep(t, p, "guest-arrange-split")

	// p1 into Files' group.
	files := tabOf(t, p, "Files")
	p.Drag(tabOf(t, p, "p1"), [2]float64{files[0] + 40, files[1]}, "left")
	steady()
	keep(t, p, "guest-arrange-moved")
	awaitGroups(t, p, "moved", []string{"p3"}, []string{"p2"}, []string{"Files", "p1"})
	steady()

	// p3 closed, for the guest alone.
	p3 = tabOf(t, p, "p3")
	p.Click(p3[0], p3[1], "middle", 1)
	awaitGroups(t, p, "closed", []string{"p2"}, []string{"Files", "p1"})
	steady()
	keep(t, p, "guest-arrange-closed")
	if st := h.status(); st.Phase != guestconn.PhaseIn || !st.Here {
		t.Errorf("closing a tab, the share is at %+v", st)
	}
	// The host's p3 goes on: what it prints is still shown once back.
	h.programs["p3"].Print("still here\r\n")

	press(t, p, "Arrange like Anna")
	awaitGroups(t, p, "like the host", []string{"p1", "p2"}, []string{"p3"}, []string{"Files"})
	shows(p, "p3", "still here")
	awaitCount(t, p, "Arrange like Anna", 0)
	h.sound(p, false)
}

// On a phone the panes stand one at a time, as ever: a tab dragged with a
// finger moves nowhere, and there is no way back to the host's
// arrangement, as there is none of the guest's own.
func TestAGuestOnAPhoneArrangesNothing(t *testing.T) {
	h := newHost(t, "p1", "p2", "p3")
	h.publishAs(split())
	p := h.open(390, 844, 2)
	p.Call("Emulation.setTouchEmulationEnabled", map[string]any{"enabled": true, "maxTouchPoints": 5}, nil)
	h.join(p, "Bo")
	shows(p, "p1", "~$")
	one := []string{"p1", "p2", "p3", "Files"}
	awaitGroups(t, p, "one at a time", one)
	steady()
	from, to := tabOf(t, p, "p2"), tabOf(t, p, "p1")
	swipe(p, from, [2]float64{to[0] + 40, to[1] + 300})
	steady()
	awaitGroups(t, p, "after a drag", one)
	awaitCount(t, p, "Arrange like Anna", 0)
	keep(t, p, "guest-arrange-phone")
	h.sound(p, false)
}

// swipe drags a finger from one place to another.
func swipe(p *webtest.Page, from, to [2]float64) {
	at := func(x [2]float64) []map[string]any { return []map[string]any{{"x": x[0], "y": x[1]}} }
	p.Call("Input.dispatchTouchEvent", map[string]any{"type": "touchStart", "touchPoints": at(from)}, nil)
	const steps = 12
	for i := 1; i <= steps; i++ {
		f := float64(i) / steps
		p.Call("Input.dispatchTouchEvent", map[string]any{"type": "touchMove", "touchPoints": at([2]float64{from[0] + (to[0]-from[0])*f, from[1] + (to[1]-from[1])*f})}, nil)
	}
	p.Call("Input.dispatchTouchEvent", map[string]any{"type": "touchEnd", "touchPoints": []map[string]any{}}, nil)
}

// TestFilmAGuestArranging films a guest splitting a pane, moving a tab
// and closing one, on a desktop and on a phone, and arranging them like
// the host again. It runs only with KAKEL_FILM naming a folder, for a
// person to look at.
func TestFilmAGuestArranging(t *testing.T) {
	dir := filmtest.Dir(t)
	for _, c := range []struct {
		name          string
		width, height int
		scale         float64
		phone         bool
	}{{"desktop", 1200, 800, 1, false}, {"phone", 390, 844, 2, true}} {
		t.Run(c.name, func(t *testing.T) {
			h := newHost(t, "p1", "p2", "p3")
			h.publishAs(split())
			p := h.open(c.width, c.height, c.scale)
			if c.phone {
				p.Call("Emulation.setTouchEmulationEnabled", map[string]any{"enabled": true, "maxTouchPoints": 5}, nil)
			}
			h.join(p, "Bo")
			shows(p, "p1", "~$")
			steady()
			f := filmtest.New(t, dir, "browser-guest-arrange-"+c.name)
			stop, done := filmPage(p, f)
			steady()
			if c.phone {
				// A finger drags a tab, which stays; picks another; and
				// the host's arrangement stands throughout.
				swipe(p, tabOf(t, p, "p2"), [2]float64{200, 500})
				steady()
				for _, id := range []string{"p3", "p1"} {
					at := tabOf(t, p, id)
					tap(p, at[0], at[1])
					steady()
				}
			} else {
				p3 := tabOf(t, p, "p3")
				p.Drag(tabOf(t, p, "p2"), [2]float64{float64(c.width) - 80, p3[1] + 120}, "left")
				steady()
				files := tabOf(t, p, "Files")
				p.Drag(tabOf(t, p, "p1"), [2]float64{files[0] + 40, files[1]}, "left")
				steady()
				p3 = tabOf(t, p, "p3")
				p.Click(p3[0], p3[1], "middle", 1)
				steady()
				press(t, p, "Arrange like Anna")
				steady()
			}
			close(stop)
			f.Done(<-done)
		})
	}
}
