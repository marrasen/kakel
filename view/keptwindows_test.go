package view

import (
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"testing"
	"time"

	"github.com/marrasen/gunim"
	"github.com/marrasen/gunim/geom"
	"github.com/marrasen/gunim/gunimtest"
	"github.com/marrasen/gunim/icon"
	gi "github.com/marrasen/gunim/input"

	"github.com/marrasen/kakel/app"
)

// goneState is a window waiting for one of the user's other kakels', which has gone there, with names offered.
func goneState(names ...string) app.State {
	st := waitingState(app.Waiting{Failed: "build is gone", Why: "nine has no window called that any more. Open another of its windows:", Offers: names})
	return st
}

// A window that has gone offers the others as buttons that grow in with Retry and Close, a frame at a time, and one
// pressed asks for it. Said again the same, nothing moves.
func TestAWaitingPaneOffersOtherWindows(t *testing.T) {
	win, _, publish := windowStageOf(t, geom.Sz(1000, 600))
	publish(waitingState(app.Waiting{Doing: "Opening build…"}))
	settle()
	publish(goneState("logs", "ops"))
	v := win.waitViews["p1"]
	var last float32
	for i := range 40 {
		frames(1)
		r, _ := lastUI.Bounds(v.buttons)
		h := r.Size().H
		if i == 0 && h > 30 || h-last > 40 {
			t.Fatalf("frame %d, the buttons went from %v tall to %v", i, last, h)
		}
		last = h
	}
	settle()
	page := v.pages.Page()
	publish(goneState("logs", "ops"))
	if v.pages.Page() != page {
		t.Fatal("told the same again, the page changed")
	}
	if lastUI.Focused() != gunim.Node(v.retry) {
		t.Fatalf("the keyboard is on %T", lastUI.Focused())
	}
	// The one before Retry
	drain()
	lastWindow.Input(gi.KeyPress{Key: gi.KeyTab, Mods: gi.ModShift, Time: time.Now()})
	frames(2)
	lastWindow.Input(gi.KeyPress{Key: gi.KeyEnter, Time: time.Now()})
	frames(2)
	if in := nextIntentOr(); in != (app.TakeOffered{Pane: "p1", Name: "ops"}) {
		t.Fatalf("the last window offered sent %#v", in)
	}
}

// The palette has the windows of the user's other kakels, connected or not, and opens them. A change of them builds it
// again.
func TestThePaletteOpensAWindowOfAnotherKakel(t *testing.T) {
	win, _, publish := windowStageOf(t, geom.Sz(1000, 600))
	st := liveState()
	st.Panes = st.Panes[:1]
	st.Layout, st.Focus = boxLayout(&app.Box{Pane: "f1"}), "f1"
	publish(st)
	k := app.KeptWindow{Machine: "n1", On: "nine", Name: "build"}
	at := func() int {
		return slices.IndexFunc(win.paletteIDs, func(id string) bool { return id == keptOpenPrefix+k.Key() })
	}
	if at() >= 0 {
		t.Fatal("there before it was told")
	}
	st.KeptWindows = []app.KeptWindow{k}
	publish(st)
	i := at()
	if i < 0 || win.palette.Items[i].Title != "build" || win.palette.Items[i].Detail != "nine · not connected" || win.palette.Items[i].Icon == nil {
		t.Fatalf("the palette has it at %d of %v", i, win.paletteIDs)
	}
	drain()
	if !win.runItem(win.paletteIDs[i], lastUI) {
		t.Fatal("the palette's line does nothing")
	}
	frames(1)
	if in := nextIntentOr(); in != (app.OpenKeptWindow{Machine: "n1", Name: "build"}) {
		t.Fatalf("it sent %#v", in)
	}
	st.KeptWindows = nil
	publish(st)
	if at() >= 0 {
		t.Fatal("gone, it is there still")
	}
}

// The menu of a kakel not connected has its windows under a heading, and no other kakel's.
func TestTheMenuOfAKakelAwayHasItsWindows(t *testing.T) {
	win, _, publish := windowStageOf(t, geom.Sz(1000, 600))
	st := liveState()
	st.KeptWindows = []app.KeptWindow{{Machine: "n1", On: "nine", Name: "build"}, {Machine: "n2", On: "ten", Name: "ops"}, {Machine: "n1", On: "nine", Name: "logs"}}
	publish(st)
	var titles []string
	var acts []func(*gunim.UI)
	win.addKeptWindows("n1", func(_ *icon.Icon, title string, act func(*gunim.UI)) {
		titles, acts = append(titles, title), append(acts, act)
	})
	if !slices.Equal(titles, []string{"Open Window", "build", "logs"}) {
		t.Fatalf("the menu has %q", titles)
	}
	drain()
	acts[2](lastUI)
	frames(1)
	if in := nextIntentOr(); in != (app.OpenKeptWindow{Machine: "n1", Name: "logs"}) {
		t.Fatalf("it sent %#v", in)
	}
}

// TestShotsKeptWindows writes a window that has gone offering others, as its buttons grow in, for looking at.
func TestShotsKeptWindows(t *testing.T) {
	dir := os.Getenv("KAKEL_SHOTS")
	if dir == "" {
		t.Skip("KAKEL_SHOTS names no folder to write the screenshots to")
	}
	shot := func(name string) {
		gunimtest.WritePNG(t, filepath.Join(dir, "kept-"+name+".png"), gunimtest.Pixels(t, lastWindow))
	}
	_, _, publish := windowStageOf(t, geom.Sz(1000, 600))
	publish(waitingState(app.Waiting{Doing: "Opening build…"}))
	settle()
	names := []string{"logs", "ops", "A window with a long name that somebody typed in a hurry, yes", "Window 4", "mail", "music", "kakel", "gunim", "nine", "ten"}
	publish(goneState(names...))
	for i := 1; i <= 4; i++ {
		frames(3)
		shot("gone-" + strconv.Itoa(i))
	}
	settle()
	shot("gone-5")
}
