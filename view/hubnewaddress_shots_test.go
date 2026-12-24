package view

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/marrasen/gunim/geom"
	"github.com/marrasen/gunim/gunimtest"
	"github.com/marrasen/gunim/widget"

	"github.com/marrasen/kakel/app"
)

// TestShotsHubNewAddress writes a hub's row as it answers, with the link The
// hub's new address…; the field it opens; the hub out of reach, why folding
// in above the field; and reached again. Run with KAKEL_SHOTS and DISPLAY set,
// as TestShots is.
func TestShotsHubNewAddress(t *testing.T) {
	dir := os.Getenv("KAKEL_SHOTS")
	if dir == "" {
		t.Skip("KAKEL_SHOTS names no folder to write the screenshots to")
	}
	shot := func(name string) {
		gunimtest.WritePNG(t, filepath.Join(dir, "hubaddress-"+name+".png"), gunimtest.Pixels(t, lastWindow))
	}
	moving := func(name string) {
		for i := 1; i <= movingFrames; i += 3 {
			frames(3)
			shot(name + "-" + frameName(i))
		}
		settle()
		shot(name)
	}
	win, _, publish := windowStageOf(t, geom.Sz(1000, 700))
	lightShots(t, win)
	hub := app.NetRelay{Address: "hub-3fa29c01.invalid:1", Where: "robin-home.example.net, UDP port 24873", Name: "robin-home.example.net",
		Fingerprint: "SHA256:mSpdUgWJFCZfN7RyHDwUnfZY1Sv2zgT3YPtyhmjZgjk", Reached: true, Sync: "Synced", SyncTone: "synced",
		Hub: app.NetHubIn, HubUDP: 24873}
	st := app.State{Panes: []app.Pane{{ID: "p1", Kind: app.KindSettings, Title: "Settings"}}, Layout: boxLayout(&app.Box{Pane: "p1"}),
		Focus: "p1", SettingsTab: app.SettingsTabNetwork, SettingsAsked: 1}
	st.Network = app.NetworkState{In: true, ID: "n1", Name: "Home", Role: "admin", Admin: true, Reached: true,
		Relays: []app.NetRelay{hub}, Sync: "Synced", SyncTone: "synced",
		Devices: []app.NetDevice{{ID: "d1", Name: "robin-laptop", Role: "admin", This: true, Online: true}}}
	publish(st)
	settle()
	l := win.settings.network.relays
	lastUI.Reveal(l.node)
	settle()
	shot("answers")
	r, ok := widget.RowOf[*relayRow](l.list, widget.Key(hub.Address))
	if !ok {
		t.Fatal("no row for the hub")
	}
	r.atLink.OnClick(lastUI)
	moving("typing")
	lost := hub
	lost.Reached, lost.Sync, lost.SyncTone = false, "The hub can't be reached", "waiting"
	lost.Lost = "No answer over UDP: the hub is off, its port is not forwarded to it, or this network blocks UDP. kakel can't tell which from here."
	st.Network.Relays = []app.NetRelay{lost}
	publish(st)
	moving("lost")
	st.Network.Relays = []app.NetRelay{hub}
	publish(st)
	moving("back")
}
