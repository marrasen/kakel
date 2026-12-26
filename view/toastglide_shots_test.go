package view

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/marrasen/gunim/geom"
	"github.com/marrasen/gunim/gunimtest"
	gi "github.com/marrasen/gunim/input"

	"github.com/marrasen/kakel/app"
)

// TestShotsToastGlide writes the notices in the window's corner as a
// newer comes and the older glides up under a still pointer, a click from
// that pointer, which leaves the older standing, and the newer going as
// the older glides back down (#509, item 7). Run with KAKEL_SHOTS and
// DISPLAY set, as TestShots is.
func TestShotsToastGlide(t *testing.T) {
	dir := os.Getenv("KAKEL_SHOTS")
	if dir == "" {
		t.Skip("KAKEL_SHOTS names no folder to write the screenshots to")
	}
	shot := func(name string) {
		gunimtest.WritePNG(t, filepath.Join(dir, "toast-"+name+".png"), gunimtest.Pixels(t, lastWindow))
	}
	moving := func(name string) {
		for i := 1; i <= movingFrames; i += 3 {
			frames(3)
			shot(name + "-" + frameName(i))
		}
		settle()
		shot(name)
	}
	win, _, publish := windowStageOf(t, geom.Sz(900, 600))
	lightShots(t, win)
	st := app.State{Panes: []app.Pane{{ID: "p1", Kind: app.KindSettings, Title: "Settings"}}, Layout: boxLayout(&app.Box{Pane: "p1"}),
		Focus: "p1", SettingsTab: app.SettingsTabNetwork, SettingsAsked: 1}
	older := app.Notice{ID: 1, Kind: app.NoticePlain, Title: "Robin's laptop can't be reached", Key: "older",
		Body: "No answer from robin-laptop: it is off, or asleep. kakel tries it again as it comes back."}
	st.Notices = []app.Notice{older}
	publish(st)
	settle()
	shot("one")
	// The pointer rests just over the notice, where it will glide up to.
	stack, _ := lastUI.Bounds(win.toasts)
	at := geom.Pt(stack.Center().X, stack.Min.Y-12)
	lastWindow.Input(gi.PointerMove{Pos: at, Time: time.Now()})
	frames(2)
	st.Notices = append(st.Notices, app.Notice{ID: 2, Kind: app.NoticeWorked, Title: "Saved the layout", Key: "newer", Buttons: []app.NoticeButton{{Label: "Fine"}}})
	publish(st)
	frames(12)
	// A click from the still pointer, as the older glides under it.
	lastWindow.Input(gi.PointerDown{Pos: at, Button: gi.ButtonPrimary, Clicks: 1, Time: time.Now()})
	lastWindow.Input(gi.PointerUp{Pos: at, Button: gi.ButtonPrimary, Time: time.Now()})
	moving("newer-comes")
	if win.toasts.Len() != 2 {
		t.Fatalf("after a click from a still pointer, %d notices show, want 2", win.toasts.Len())
	}
	st.Notices = append(st.Notices, app.Notice{ID: 3, Close: true, Key: "newer"})
	publish(st)
	moving("newer-goes")
}
