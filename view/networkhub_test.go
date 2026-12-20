package view

import (
	"testing"

	"github.com/marrasen/gunim/geom"

	"github.com/marrasen/kakel/app"
)

// Add a hub… takes a server's hub line whole: the fingerprint and the
// claim token fold away as it is pasted, and come back for a relay's
// address. Add sends the line.
func TestAddAHubTakesTheLineWhole(t *testing.T) {
	win, _, publish := windowStageOf(t, geom.Sz(1000, 900))
	st := app.State{Panes: []app.Pane{{ID: "p1", Kind: app.KindSettings, Title: "Settings"}}, Layout: boxLayout(&app.Box{Pane: "p1"}),
		Focus: "p1", SettingsTab: app.SettingsTabNetwork, SettingsAsked: 1}
	st.Network = app.NetworkState{In: true, ID: "n1", Name: "Home", Role: "admin", Admin: true,
		Relays: []app.NetRelay{{Address: "home.example.net:7443", Reached: true}}}
	publish(st)
	settle()
	l := win.settings.network.relays
	if l.add.Label != "Add a hub…" {
		t.Errorf("the button says %q", l.add.Label)
	}
	l.add.OnClick(lastUI)
	settle()
	paste := func(s string) {
		l.addr.SetText(s, lastUI)
		l.addr.OnChange(s, lastUI)
		settle()
	}
	paste(hubLineForShots)
	if l.apart.Open() {
		t.Error("with a hub's line pasted, the fingerprint and the token still show")
	}
	if in, ok := l.commit.OnClick(lastUI).(app.NetworkRelayAdd); !ok || in.Relay != hubLineForShots {
		t.Errorf("Add sends %+v", in)
	}
	paste("picard.example.net:7443")
	if !l.apart.Open() {
		t.Error("for a relay's address, the fingerprint and the token don't show")
	}
}
