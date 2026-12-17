package view

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/marrasen/gunim/geom"
	"github.com/marrasen/gunim/gunimtest"

	"github.com/marrasen/kakel/app"
)

// TestShotsNetworkRelays writes Settings › Network with its relays, and
// frames of the Add a relay… form unfolding, of a problem growing in
// under it, of picard growing into the list, of the home relay's dot
// fading as it goes away, and of picard shrinking out as it is
// removed: run with KAKEL_SHOTS and DISPLAY set, as TestShots is.
func TestShotsNetworkRelays(t *testing.T) {
	dir := os.Getenv("KAKEL_SHOTS")
	if dir == "" {
		t.Skip("KAKEL_SHOTS names no folder to write the screenshots to")
	}
	shot := func(name string) {
		gunimtest.WritePNG(t, filepath.Join(dir, "relays-"+name+".png"), gunimtest.Pixels(t, lastWindow))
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
	home := app.NetRelay{Address: "home.example.net:7443", Fingerprint: "SHA256:mSpdUgWJFCZfN7RyHDwUnfZY1Sv2zgT3YPtyhmjZgjk",
		Reached: true, Sync: "Synced", SyncTone: "synced"}
	picard := app.NetRelay{Address: "picard.example.net:7443", Fingerprint: "SHA256:cW+WhP8D9Jeb5mxnguxKUplx6qjS+L3l7dRf/xE1RWc",
		Reached: true, Sync: "Synced", SyncTone: "synced"}
	st := app.State{Panes: []app.Pane{{ID: "p1", Kind: app.KindSettings, Title: "Settings"}}, Layout: boxLayout(&app.Box{Pane: "p1"}),
		Focus: "p1", SettingsTab: app.SettingsTabNetwork, SettingsAsked: 1}
	st.Network = app.NetworkState{In: true, ID: "n1", Name: "Home", Role: "admin", Admin: true, Fingerprint: "SHA256:Lp7…",
		KeysKept: "in the system keyring", Relay: home.Address, Reached: true,
		Relays: []app.NetRelay{home}, Sync: "Synced", SyncTone: "synced",
		Devices: []app.NetDevice{{ID: "d1", Name: "laptop", Role: "admin", Fingerprint: "SHA256:Lp7xQ2…", This: true, Online: true},
			{ID: "d2", Name: "nyli", Role: "server", Fingerprint: "SHA256:+Rts…", Online: true}}}
	publish(st)
	settle()
	tab := win.settings.network
	// The relays stand below the kakels, ports and keys: scrolled to.
	lastUI.Reveal(tab.relays.node)
	settle()
	shot("one")
	// The relay won't take two changes: its words, and the foot of
	// Machines, fade to say so.
	st.Network.Relays[0].Sync, st.Network.Relays[0].SyncTone = "The relay didn't take 2 changes: see the Window Log", "problem"
	st.Network.Sync, st.Network.SyncTone = st.Network.Relays[0].Sync, st.Network.Relays[0].SyncTone
	publish(st)
	moving("aside")
	st.Network.Relays = []app.NetRelay{home}
	st.Network.Sync, st.Network.SyncTone = "Synced", "synced"
	publish(st)
	settle()
	tab.relays.form.SetOpen(true, lastUI)
	moving("form")
	lastUI.Reveal(tab.relays.form)
	settle()
	st.Network.Busy = "Adding the relay at picard.example.net:7443…"
	publish(st)
	moving("busy")
	st.Network.Busy, st.Network.Problem, st.Network.Form, st.Network.Problems = "",
		"The roster lists the relay at picard.example.net:7443 now, but it didn't take the network. Check the claim token it printed, and add it again.", "relay", 1
	publish(st)
	moving("problem")
	// The same problem again: the line flashes.
	st.Network.Problems++
	publish(st)
	moving("problem-again")
	st.Network.Problem, st.Network.Form = "", ""
	st.Network.RelaysAdded++
	st.Network.Relays = []app.NetRelay{home, picard}
	publish(st)
	moving("two")
	away := home
	away.Reached, away.Sync, away.SyncTone, away.Waiting = false, "1 change waiting: the relay can't be reached", "waiting", 1
	st.Network.Relays = []app.NetRelay{away, picard}
	publish(st)
	moving("home-away")
	st.Network.Relays = []app.NetRelay{home}
	publish(st)
	moving("removed")
}
