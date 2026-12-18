package view

import (
	"strings"
	"testing"

	"github.com/marrasen/gunim/geom"

	"github.com/marrasen/kakel/app"
)

// pickElsewhere picks a relay or hub elsewhere on the Create form, as a
// click there does.
func pickElsewhere(tab *networkTab) {
	tab.createWhere.SetSelected(createElsewhere, lastUI)
	tab.createPicked(createElsewhere, lastUI)
}

// createSent is what Create sends from the Create form now.
func createSent(t *testing.T, tab *networkTab) app.NetworkCreate {
	t.Helper()
	drain()
	tab.createGo.OnClick(lastUI)
	settle()
	for len(lastWindow.Client().Intents()) > 0 {
		if in, ok := (<-lastWindow.Client().Intents()).Intent.(app.NetworkCreate); ok {
			return in
		}
	}
	t.Fatal("Create sent nothing")
	return app.NetworkCreate{}
}

// A public name typed beside a claim line that lacks one is sent; once a
// line that names its own folds the field away, it isn't. While the
// field is empty the form says kakels and phones away from home can't
// reach the hub.
func TestCreateSendsThePublicNameOnlyWhileItShows(t *testing.T) {
	win, _, publish := windowStageOf(t, geom.Sz(1000, 900))
	publish(app.State{Panes: []app.Pane{{ID: "p1", Kind: app.KindSettings, Title: "Settings"}}, Layout: boxLayout(&app.Box{Pane: "p1"}),
		Focus: "p1", SettingsTab: app.SettingsTabNetwork, SettingsAsked: 1})
	settle()
	tab := win.settings.network
	tab.pick(ntCreate, lastUI)
	pickElsewhere(tab)
	settle()
	paste := func(line string) {
		tab.createAddr.SetText(line, lastUI)
		tab.createAddr.OnChange(line, lastUI)
		settle()
	}
	line := "kakel-claim udp=192.168.1.20:51820 port=51820 fingerprint=SHA256:mSpdUgWJFCZfN7RyHDwUnfZY1Sv2zgT3YPtyhmjZgjk " +
		"door=AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA= token=abcd-efgh"
	paste(line)
	if !tab.createNoName.Open() {
		t.Error("with no public name the form doesn't say kakels away can't reach the hub")
	}
	tab.createHost.SetText("home.example.net", lastUI)
	tab.createHost.OnChange("home.example.net", lastUI)
	settle()
	if tab.createNoName.Open() {
		t.Error("a public name typed, the form still says the hub can't be reached from away")
	}
	if in := createSent(t, tab); in.Host != "home.example.net" {
		t.Errorf("beside a line with no host, Create sent the name %q", in.Host)
	}
	paste(strings.Replace(line, " port=", " host=other.example.net port=", 1))
	if in := createSent(t, tab); in.Host != "" {
		t.Errorf("beside a line with its own host, Create sent the folded name %q", in.Host)
	}
	paste("home.example.net:7443")
	if in := createSent(t, tab); in.Host != "" {
		t.Errorf("with no claim line, Create sent the folded name %q", in.Host)
	}
}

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
