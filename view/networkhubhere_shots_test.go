package view

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/marrasen/gunim/geom"
	"github.com/marrasen/gunim/gunimtest"

	"github.com/marrasen/kakel/app"
)

// TestShotsHubHere writes the hub in this kakel as Settings › Network
// shows it, with frames of each change: the Create form with This
// computer picked, its fields folding away for a relay elsewhere and
// back; then the member page's Hub section growing in as the hub runs,
// the firewall's line growing in under it, the port in use, the hub off,
// and the fold with Also listen on TCP. Run with KAKEL_SHOTS and DISPLAY
// set, as TestShots is.
func TestShotsHubHere(t *testing.T) {
	dir := os.Getenv("KAKEL_SHOTS")
	if dir == "" {
		t.Skip("KAKEL_SHOTS names no folder to write the screenshots to")
	}
	shot := func(name string) {
		gunimtest.WritePNG(t, filepath.Join(dir, "hubhere-"+name+".png"), gunimtest.Pixels(t, lastWindow))
	}
	moving := func(name string) {
		for i := 1; i <= movingFrames; i += 3 {
			frames(3)
			shot(name + "-" + frameName(i))
		}
		settle()
		shot(name)
	}
	win, _, publish := windowStageOf(t, geom.Sz(1000, 900))
	lightShots(t, win)
	st := app.State{Panes: []app.Pane{{ID: "p1", Kind: app.KindSettings, Title: "Settings"}}, Layout: boxLayout(&app.Box{Pane: "p1"}),
		Focus: "p1", SettingsTab: app.SettingsTabNetwork, SettingsAsked: 1}
	st.Network.HubPlan = &app.NetHubPlan{Port: 24873, At: "192.168.1.20"}
	publish(st)
	settle()
	tab := win.settings.network
	tab.pick(ntCreate, lastUI)
	moving("create")
	pickElsewhere(tab)
	moving("create-elsewhere")
	tab.createWhere.SetSelected(createHere, lastUI)
	tab.createPicked(createHere, lastUI)
	moving("create-here")

	// Made: the member page, the hub running here.
	hub := &app.NetHubHere{Runs: true, Port: 24873, At: "192.168.1.20", Awake: true, Held: true, Named: true}
	home := app.NetRelay{Address: "hub-3fa29c01.invalid:1", Where: "home.example.net, UDP port 24873",
		Fingerprint: "SHA256:mSpdUgWJFCZfN7RyHDwUnfZY1Sv2zgT3YPtyhmjZgjk", Reached: true, Sync: "Synced", SyncTone: "synced",
		Hub: app.NetHubIn, HubUDP: 24873}
	st.Network = app.NetworkState{In: true, ID: "n1", Name: "Home", Role: "admin", Admin: true, Fingerprint: "SHA256:Lp7…",
		KeysKept: "in the system keyring", Relay: home.Where, Reached: true, Relays: []app.NetRelay{home}, Sync: "Synced", SyncTone: "synced",
		Devices: []app.NetDevice{{ID: "d1", Name: "robin-desktop", Role: "admin", Fingerprint: "SHA256:Lp7xQ2…", This: true, Online: true}}}
	publish(st)
	settle()
	st.Network.Hub = hub
	publish(st)
	moving("member-grows")
	lastUI.Reveal(tab.node)
	settle()
	shot("member")

	// A kakel came in from out on the internet: the router forwards.
	hub.Away = true
	publish(st)
	moving("away")

	// The tray is off: closing the last window asks.
	hub.TrayOff = true
	publish(st)
	moving("tray-off")
	hub.TrayOff = false

	// The firewall's answer, looked at after the start.
	hub.Firewall = []string{"The firewall ufw is on. If it keeps your other computers out, let them in with: sudo ufw allow 24873/udp"}
	publish(st)
	moving("firewall")

	// On the battery: the computer may sleep.
	hub.Held, hub.Battery = false, true
	publish(st)
	moving("battery")

	// Off, then its port in use.
	hub.Runs, hub.Firewall, hub.Battery = false, nil, false
	publish(st)
	moving("off")
	hub.Problem = "UDP port 24873 is in use by another program, or by kakel of another user on this computer. Close it, and turn the hub on again."
	publish(st)
	moving("in-use")
}
