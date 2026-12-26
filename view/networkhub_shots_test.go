package view

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/marrasen/gunim/geom"
	"github.com/marrasen/gunim/gunimtest"

	"github.com/marrasen/kakel/app"
)

// TestShotsNetworkHub writes a relay's row in Settings › Network as it
// becomes a hub, with frames of each change: Let kakels in over UDP
// growing in, the line under it fading to what the roster says, Stop
// using TCP folding out as Use TCP again folds in, the hub's new address
// field growing in when it can't be reached, and the Create form folding
// its fingerprint and token away for a pasted claim line, and the public
// name in only for a line that lacks one; then the Recover page. Run with
// KAKEL_SHOTS and DISPLAY set, as TestShots is; KAKEL_SHOTS_LIGHT writes
// them in the light look.
func TestShotsNetworkHub(t *testing.T) {
	dir := os.Getenv("KAKEL_SHOTS")
	if dir == "" {
		t.Skip("KAKEL_SHOTS names no folder to write the screenshots to")
	}
	shot := func(name string) {
		gunimtest.WritePNG(t, filepath.Join(dir, "hub-"+name+".png"), gunimtest.Pixels(t, lastWindow))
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
	home := app.NetRelay{Address: "home.example.net:7443", Where: "home.example.net:7443",
		Fingerprint: "SHA256:mSpdUgWJFCZfN7RyHDwUnfZY1Sv2zgT3YPtyhmjZgjk",
		Reached:     true, Sync: "Synced", SyncTone: "synced", WireGuard: app.NetWGIn, UDP: 51820}
	st := app.State{Panes: []app.Pane{{ID: "p1", Kind: app.KindSettings, Title: "Settings"}}, Layout: boxLayout(&app.Box{Pane: "p1"}),
		Focus: "p1", SettingsTab: app.SettingsTabNetwork, SettingsAsked: 1}
	st.Network = app.NetworkState{In: true, ID: "n1", Name: "Home", Role: "admin", Admin: true, Fingerprint: "SHA256:Lp7…",
		KeysKept: "in the system keyring", Relay: home.Address, Reached: true,
		Relays: []app.NetRelay{home}, Sync: "Synced", SyncTone: "synced",
		Devices: []app.NetDevice{{ID: "d1", Name: "laptop", Role: "admin", Fingerprint: "SHA256:Lp7xQ2…", This: true, Online: true}}}
	publish(st)
	settle()
	tab := win.settings.network
	lastUI.Reveal(tab.relays.node)
	settle()
	shot("before")

	// The relay was updated: it runs a hub the roster doesn't name yet.
	home.Hub, home.HubUDP = app.NetHubWaits, 51820
	st.Network.Relays = []app.NetRelay{home}
	publish(st)
	moving("waits")

	// Let kakels in over UDP: the roster names it, with TCP beside it.
	home.Hub, home.HubTCP = app.NetHubIn, true
	st.Network.Relays = []app.NetRelay{home}
	publish(st)
	moving("in")

	// Stop using TCP.
	home.HubTCP = false
	st.Network.Relays = []app.NetRelay{home}
	publish(st)
	moving("udp-alone")

	// The hub can't be reached: why, and a field for its new address.
	home.Reached, home.Sync, home.SyncTone = false, "The hub can't be reached", "waiting"
	home.Lost = "No answer over UDP: the hub is off, its port is not forwarded to it, or this network blocks UDP. kakel can't tell which from here."
	st.Network.Relays = []app.NetRelay{home}
	publish(st)
	moving("lost")
	lastUI.Reveal(tab.relays.node)
	settle()
	shot("lost-shown")

	// Found again.
	home.Reached, home.Sync, home.SyncTone, home.Lost, home.At = true, "Synced", "synced", "", "203.0.113.7:51820"
	st.Network.Relays = []app.NetRelay{home}
	publish(st)
	moving("found")

	// Out of a network.
	st.Network = app.NetworkState{}
	publish(st)
	settle()
	tab = win.settings.network

	// The Recover page, with its door key field.
	tab.pick(ntRecover, lastUI)
	moving("recover")
}

// TestShotsHubFingerprint writes the hub rows in Settings › Network, one
// with a fingerprint and one without, whose head is one line with its
// icon and dot on its name; then frames of the second's fingerprint
// becoming known, the line opening under its name, and going again
// (#535). Run with KAKEL_SHOTS and DISPLAY set, as TestShots is.
func TestShotsHubFingerprint(t *testing.T) {
	dir := os.Getenv("KAKEL_SHOTS")
	if dir == "" {
		t.Skip("KAKEL_SHOTS names no folder to write the screenshots to")
	}
	shot := func(name string) {
		gunimtest.WritePNG(t, filepath.Join(dir, "hubprint-"+name+".png"), gunimtest.Pixels(t, lastWindow))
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
	print := "SHA256:mSpdUgWJFCZfN7RyHDwUnfZY1Sv2zgT3YPtyhmjZgjk"
	st := app.State{Panes: []app.Pane{{ID: "p1", Kind: app.KindSettings, Title: "Settings"}}, Layout: boxLayout(&app.Box{Pane: "p1"}),
		Focus: "p1", SettingsTab: app.SettingsTabNetwork, SettingsAsked: 1}
	st.Network = app.NetworkState{In: true, ID: "n1", Name: "Home", Role: "admin", Admin: true,
		Relays: []app.NetRelay{{Address: "home.example.net:7443", Fingerprint: print, Reached: true},
			{Address: "picard.example.net:7443", Reached: true}}}
	publish(st)
	settle()
	lastUI.Reveal(win.settings.network.relays.node)
	settle()
	shot("none")
	st.Network.Relays[1].Fingerprint = "SHA256:cW+WhP8D9Jeb5mxnguxKUplx6qjS+L3l7dRf/xE1RWc"
	publish(st)
	moving("known")
	st.Network.Relays[1].Fingerprint = ""
	publish(st)
	moving("gone")
}
