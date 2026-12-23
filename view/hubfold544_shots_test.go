package view

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/marrasen/gunim/geom"
	"github.com/marrasen/gunim/gunimtest"
	gi "github.com/marrasen/gunim/input"

	"github.com/marrasen/kakel/app"
)

// TestShotsHubRowFolds writes two hub rows in Settings › Network on each
// of the first frames of a fold opening and shutting in the first: the
// lost hub's field and Connect growing in, and shrinking out, with the
// second row right under it on every frame (#544). Run with KAKEL_SHOTS
// and DISPLAY set, as TestShots is.
func TestShotsHubRowFolds(t *testing.T) {
	dir := os.Getenv("KAKEL_SHOTS")
	if dir == "" {
		t.Skip("KAKEL_SHOTS names no folder to write the screenshots to")
	}
	show, rows, _, page := hubFoldStage(t, geom.Sz(1000, 900))
	// The rows near the page's top, with room under them to grow into.
	for range 200 {
		at, _ := lastUI.Bounds(rows()[0])
		if at.Min.Y <= page.Min.Y+120 {
			break
		}
		lastWindow.Input(gi.Scroll{Pos: page.Center(), Delta: geom.Pt(0, -10), Time: time.Now()})
		frames(4)
	}
	settle()
	shot := func(name string) {
		gunimtest.WritePNG(t, filepath.Join(dir, "hubfold-"+name+".png"), gunimtest.Pixels(t, lastWindow))
	}
	a, b := hubA(), hubB()
	for _, step := range []string{"grows", "shrinks"} {
		if step == "grows" {
			a.Hub, a.HubUDP, a.Reached = app.NetHubIn, 51820, false
			a.Lost = "No answer over UDP: the hub is off, or this network blocks UDP."
		} else {
			a.Hub, a.Lost, a.Reached = "", "", true
		}
		show(a, b)
		for i := range 16 {
			frames(1)
			shot(fmt.Sprintf("%s-%02d", step, i))
		}
		settle()
		shot(step)
		first, _ := lastUI.Bounds(rows()[0])
		second, _ := lastUI.Bounds(rows()[1])
		t.Logf("%s: the rows stand at %v and %v", step, first, second)
	}
}
