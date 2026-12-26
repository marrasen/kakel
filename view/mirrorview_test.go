package view

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/marrasen/gunim/geom"
	"github.com/marrasen/gunim/gunimtest"

	"github.com/marrasen/kakel/app"
	"github.com/marrasen/kakel/internal/sessiontest"
	"github.com/marrasen/kakel/screen"
	"github.com/marrasen/kakel/vt"
)

// mirrorStage is a window of one pane, with publish to give it a state, as a window showing the kakel there would be.
func mirrorStage(t *testing.T, size geom.Size) (*Window, func(mirrorOf string)) {
	t.Helper()
	win, sh, publish := windowStageOf(t, size)
	quiet := screen.Hooks{Output: func() {}, Title: func(string) {}, Exit: func() {}, Clipboard: func(string) {}}
	s := screen.Open(sessiontest.NewPrinted([]byte("\x1b[1;32mme@buildbox\x1b[0m:\x1b[1;34m~\x1b[0m$ ")), vt.DefaultPalette(), quiet)
	t.Cleanup(func() { _ = s.T.Close() })
	sh.Set("p1", s)
	return win, func(of string) {
		publish(app.State{Panes: []app.Pane{{ID: "p1", Title: "bash"}}, Layout: boxLayout(&app.Box{Pane: "p1"}), Focus: "p1", MirrorOf: of})
	}
}

// A window showing a window of the kakel there says so in its title, and its edge fades in, and out again.
func TestAMirroredWindowIsNamedAndEdged(t *testing.T) {
	win, show := mirrorStage(t, geom.Sz(600, 300))
	show("buildbox")
	if got := lastWindow.Offscreen().Title(); !strings.HasPrefix(got, "buildbox — ") {
		t.Fatalf("the window is called %q", got)
	}
	if got := win.ownTitle(); got != "buildbox" {
		t.Fatalf("the title bar is to say %q", got)
	}
	frames(2)
	if v := win.mirrorLit.Value(); v <= 0 || v >= 0.99 {
		t.Fatalf("two frames in, the edge is %v of the way in", v)
	}
	settle()
	if v := win.mirrorLit.Value(); v < 0.99 {
		t.Fatalf("settled, the edge is %v of the way in", v)
	}
	if win.mirrorHue != hueOf("buildbox") {
		t.Fatalf("the edge is %v, not the card's colour", win.mirrorHue)
	}
	show("")
	if got := lastWindow.Offscreen().Title(); got != "kakel — bash" {
		t.Fatalf("no longer shown, the window is called %q", got)
	}
	frames(2)
	if v := win.mirrorLit.Value(); v <= 0.01 || v >= 1 {
		t.Fatalf("two frames out, the edge is %v of the way in", v)
	}
	settle()
	if v := win.mirrorLit.Value(); v > 0.01 {
		t.Fatalf("settled, the edge is %v of the way in", v)
	}
}

// TestShotsMirror writes frames of a window's edge fading in as it starts to show a window of another kakel.
func TestShotsMirror(t *testing.T) {
	dir := os.Getenv("KAKEL_SHOTS")
	if dir == "" {
		t.Skip("KAKEL_SHOTS names no folder to write the screenshots to")
	}
	shot := func(name string) {
		gunimtest.WritePNG(t, filepath.Join(dir, "mirror-"+name+".png"), gunimtest.Pixels(t, lastWindow))
	}
	_, show := mirrorStage(t, geom.Sz(800, 300))
	show("")
	settle()
	shot("before")
	show("buildbox")
	for i := range movingFrames / 2 {
		frames(1)
		shot("in-" + frameName(i))
	}
	settle()
	shot("shown")
	show("")
	for i := 1; i <= 3; i++ {
		frames(3)
		shot("out-" + strconv.Itoa(i))
	}
	settle()
	shot("gone")
}

// TestShotsMirrorTabClosed writes frames of a tab of a window showing the kakel there closing there.
func TestShotsMirrorTabClosed(t *testing.T) {
	dir := os.Getenv("KAKEL_SHOTS")
	if dir == "" {
		t.Skip("KAKEL_SHOTS names no folder to write the screenshots to")
	}
	shot := func(name string) {
		gunimtest.WritePNG(t, filepath.Join(dir, "close-"+name+".png"), gunimtest.Pixels(t, lastWindow))
	}
	_, sh, publish := windowStageOf(t, geom.Sz(800, 300))
	quiet := screen.Hooks{Output: func() {}, Title: func(string) {}, Exit: func() {}, Clipboard: func(string) {}}
	for _, id := range []string{"p1", "p2"} {
		s := screen.Open(sessiontest.NewPrinted([]byte("\x1b[1;32mme@buildbox\x1b[0m:\x1b[1;34m~\x1b[0m$ "+id)), vt.DefaultPalette(), quiet)
		t.Cleanup(func() { _ = s.T.Close() })
		sh.Set(id, s)
	}
	publish(app.State{Panes: []app.Pane{{ID: "p1", Title: "bash"}, {ID: "p2", Title: "top"}}, Layout: tabsLayout("p2", "p1", "p2"), Focus: "p2", MirrorOf: "buildbox"})
	settle()
	shot("before")
	publish(app.State{Panes: []app.Pane{{ID: "p1", Title: "bash"}}, Layout: tabsLayout("p1", "p1"), Focus: "p1", MirrorOf: "buildbox"})
	for i := range movingFrames / 2 {
		frames(1)
		shot("out-" + frameName(i))
	}
	settle()
	shot("after")
}
