package view

import (
	"slices"
	"testing"

	"github.com/marrasen/kakel/app"

	"github.com/marrasen/kakel/remote"
)

// A split's chooser offers a saved server not connected to, which
// connects first, and a command in its place.
func TestAChooserOffersServersNotConnectedAndACommand(t *testing.T) {
	win, _, publish := windowStage(t)
	publish(app.State{Panes: []app.Pane{{ID: "p1", Title: "one", Kind: app.KindFileManager}, {ID: "c1", Title: "Split", Kind: app.KindChooser, SplitFrom: "p1"}},
		Layout: boxLayout(&app.Box{ID: "s1", A: &app.Box{Pane: "p1"}, B: &app.Box{Pane: "c1"}, Share: 0.5}), Focus: "c1",
		Saved: []remote.Host{{ID: "far", Name: "far", Address: "far.example"}}})
	var labels []string
	for _, b := range win.choosers["c1"].buttons {
		labels = append(labels, b.Label)
	}
	for _, want := range []string{"Terminal", "Terminal on far", "Command…"} {
		if !slices.Contains(labels, want) {
			t.Fatalf("the chooser offers %q, and not %q", labels, want)
		}
	}
}
