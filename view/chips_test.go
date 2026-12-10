package view

import (
	"testing"

	"github.com/marrasen/kakel/app"
	"github.com/marrasen/kakel/settings"

	"github.com/marrasen/gunim/geom"
)

// An agent share that is on has one chip, the agents', not a second as a saved share.
func TestAnAgentShareHasOneChip(t *testing.T) {
	win, _, publish := windowStageOf(t, geom.Sz(900, 400))
	st := splitTabs()
	st.Layout = tabsLayout("p1", "p1", "p2")
	publish(st)
	settle()
	name := `Agent: "marcusj@raspberrypi: ~" on RPi Labbet`
	st.Agents = []app.Share{{ID: "s3", Name: name, On: true, Code: "ABC", Panes: []app.SharedPane{{Pane: "p1"}}}}
	agent := app.ShareState{Share: settings.Share{ID: "s3", Name: name, Where: settings.ShareWhere{Here: true}}, Live: true}
	other := app.ShareState{Share: settings.Share{ID: "s4", Name: "Share 1"}, Live: true}
	st.Sharing.Shares = []app.ShareState{agent}
	win.showChips(st)
	if got := win.chips.shown(); len(got) != 1 || got[0].key != "agents" {
		t.Fatalf("an agent share on shows chips %+v, want the agents' one", got)
	}
	st.Sharing.Shares = []app.ShareState{agent, other}
	win.showChips(st)
	got := win.chips.shown()
	if len(got) != 2 || got[0].key != "agents" || got[1].key != "shares" || got[1].text != "Share 1" {
		t.Fatalf("an agent share and a saved share on show chips %+v, want the agents' and Share 1", got)
	}
}
