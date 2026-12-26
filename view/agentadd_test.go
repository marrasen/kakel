package view

import (
	"slices"
	"testing"
	"time"

	gi "github.com/marrasen/gunim/input"

	"github.com/marrasen/kakel/app"
	"github.com/marrasen/kakel/internal/sessiontest"
	"github.com/marrasen/kakel/screen"
	"github.com/marrasen/kakel/vt"
)

// The palette offers to put the terminal in front in each agent share
// it is not in yet, by the share's name, and picking one does.
func TestThePaletteAddsTheTerminalToAnAgentShare(t *testing.T) {
	win, sh, publish := windowStage(t)
	quiet := screen.Hooks{Output: func() {}, Title: func(string) {}, Exit: func() {}, Clipboard: func(string) {}}
	sh.Set("p1", screen.Open(sessiontest.New(), vt.DefaultPalette(), quiet))
	t.Cleanup(func() { _ = sh.Get("p1").T.Close() })
	publish(app.State{
		Panes:  []app.Pane{{ID: "p1", Title: "Terminal 1", Kind: app.KindTerminal}},
		Layout: boxLayout(&app.Box{Pane: "p1"}), Focus: "p1",
		Agents: []app.Share{
			{ID: "s1", Name: "Claude", On: true},
			{ID: "s3", Name: "Old", On: false},
			{ID: "s2", Name: "Codex", On: true, Panes: []app.SharedPane{{Pane: "p1"}}},
		},
	})
	lastWindow.Input(gi.KeyPress{Key: gi.KeyK, Mods: gi.ModControl | gi.ModShift, Time: time.Now()})
	for range 3 {
		lastWindow.Frame(time.Second / 60)
	}
	if !win.palette.IsOpen() {
		t.Fatal("the palette did not open")
	}
	if slices.Contains(win.paletteIDs, agentAddPrefix+"s2") {
		t.Fatal("the palette offers to add the terminal to a share it is in")
	}
	at := slices.Index(win.paletteIDs, agentAddPrefix+"s1")
	if at < 0 {
		t.Fatalf("no line to add the terminal to Claude in %v", win.paletteIDs)
	}
	if got := win.palette.Items[at].Title; got != "Add to Agent Share: Claude" {
		t.Fatalf("the line says %q", got)
	}
	if off := slices.Index(win.paletteIDs, agentAddPrefix+"s3"); off < 0 || win.palette.Items[off].Detail != "off" {
		t.Fatal("a share that is off is not said to be off")
	}
	for len(lastWindow.Client().Intents()) > 0 {
		<-lastWindow.Client().Intents()
	}
	// Another pane come to the front while the palette was open is not
	// the one the line was made for.
	win.focused = "p2"
	win.palette.OnPick(at, lastUI)
	if in, ok := nextIntent(t).(app.SharePane); !ok || in.Share != "s1" || in.Pane != "p1" {
		t.Fatalf("picking it sent %#v", in)
	}
}

// Opening the palette makes its list again, and keeps the ticks of the
// switches that are on.
func TestOpeningThePaletteKeepsItsTicks(t *testing.T) {
	win, _, publish := windowStage(t)
	publish(app.State{AllPanes: []app.Pane{{ID: "ps", Kind: app.KindServers}}})
	lastWindow.Input(gi.KeyPress{Key: gi.KeyK, Mods: gi.ModControl | gi.ModShift, Time: time.Now()})
	for range 3 {
		lastWindow.Frame(time.Second / 60)
	}
	at := slices.Index(win.paletteIDs, "sidebar.toggle")
	if at < 0 || !win.palette.Items[at].Checked {
		t.Fatal("opening the palette lost the tick on Machines")
	}
}
