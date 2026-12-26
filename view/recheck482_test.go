package view

import (
	"slices"
	"strings"
	"testing"

	"github.com/marrasen/kakel/app"
	"github.com/marrasen/kakel/settings"

	"github.com/marrasen/gunim/widget"
)

// All Commands keeps its list while it is open, and runs a saved command by its place in the list as it is now. One
// saved or gone meanwhile has it run another line than the one it shows.
func TestRecheckTheOpenPaletteRunsTheSavedCommandItShows(t *testing.T) {
	win, _, publish := windowStage(t)
	st := twoPanes("p1", nil)
	st.SavedCommands = []settings.SavedCommand{{Line: "uptime"}, {Line: "make clean"}}
	publish(st)
	win.run("palette.open", lastUI)
	settle()
	at := slices.IndexFunc(win.palette.Items, func(it widget.PaletteItem) bool { return strings.HasPrefix(it.Title, "Run uptime") })
	if at < 0 {
		t.Fatal("the palette has no line for it")
	}
	// Another was saved meanwhile: the newest is first
	st.SavedCommands = slices.Insert(slices.Clone(st.SavedCommands), 0, settings.SavedCommand{Line: "sudo reboot"})
	publish(st)
	for len(lastWindow.Client().Intents()) > 0 {
		<-lastWindow.Client().Intents()
	}
	shows := win.palette.Items[at].Title
	win.palette.OnPick(at, lastUI)
	settle()
	for len(lastWindow.Client().Intents()) > 0 {
		if in, ok := (<-lastWindow.Client().Intents()).Intent.(app.RunSavedCommand); ok && in.Saved.Line != "uptime" {
			t.Errorf("the palette shows %q, and ran %q", shows, in.Saved.Line)
		}
	}
}
