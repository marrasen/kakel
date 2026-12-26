package view

import (
	"os"
	"path/filepath"
	"strconv"
	"testing"

	"github.com/marrasen/gunim/geom"
	"github.com/marrasen/gunim/gunimtest"

	"github.com/marrasen/kakel/app"
)

// TestShotsNetworkRelays writes Settings › Network with its relays, and
// frames of the Add a hub… form unfolding, its fingerprint and token
// folding away for a hub's line pasted, of a problem growing in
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
	st.Network.Relays[0].Sync, st.Network.Relays[0].SyncTone = "The hub didn't take 2 changes: see the Window Log", "problem"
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
	// A hub's line pasted: the fingerprint and the claim token fold away,
	// and come back as it is taken out.
	tab.relays.addr.SetText(hubLineForShots, lastUI)
	tab.relays.addr.OnChange(hubLineForShots, lastUI)
	moving("hub-line")
	// Add asks whether it is the user's hub, with the device key its
	// server printed.
	st.Network.Busy = "Waiting for your answer about the hub…"
	st.Asks = []app.Ask{{ID: 7, Title: "Add this hub?", Icon: "key-round",
		Text: "The kakel that runs this hub becomes one of yours, as a server. Check that the device key is the one the server printed " +
			"with the line.",
		Facts: []app.AskFact{{Label: "Hub", Name: "home.example.net, UDP port 24873"},
			{Label: "Device key", Name: home.Fingerprint, Note: "kakel -hub-claim on the server prints it again, with the line."}},
		Yes: "Add"}}
	publish(st)
	moving("hub-ask")
	st.Network.Busy, st.Asks = "", nil
	publish(st)
	moving("hub-asked")
	tab.relays.addr.SetText("", lastUI)
	tab.relays.addr.OnChange("", lastUI)
	moving("hub-line-gone")
	st.Network.Busy = "Adding the hub at picard.example.net:7443…"
	publish(st)
	moving("busy")
	st.Network.Busy, st.Network.Problem, st.Network.Form, st.Network.Problems = "",
		"The roster lists the hub at picard.example.net:7443 now, but it didn't take the network. Check the claim token it printed, and add it again.", "relay", 1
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
	away.Reached, away.Sync, away.SyncTone, away.Waiting = false, "1 change waiting: the hub can't be reached", "waiting", 1
	st.Network.Relays = []app.NetRelay{away, picard}
	publish(st)
	moving("home-away")
	st.Network.Relays = []app.NetRelay{home}
	publish(st)
	moving("removed")
	// Several hubs, one with a long name: each row keeps its dot beside
	// its words and its buttons in it, and the name is cut at its end
	// (#529). The last two grow in, and shrink out again.
	long := app.NetRelay{Address: "a-hub-with-a-very-long-name.somewhere.far.away.example.net:7443",
		Fingerprint: "SHA256:Q1w2E3r4T5y6U7i8O9p0AaSsDdFfGgHhJjKkLlZzXxC", Sync: "1 change waiting: the hub can't be reached",
		SyncTone: "waiting", Waiting: 1}
	third := app.NetRelay{Address: "203.0.113.7:7443", Fingerprint: "SHA256:zZ9yY8xX7wW6vV5uU4tT3sS2rR1qQ0pPoOnNmMlLkKj",
		Reached: true, Sync: "Synced", SyncTone: "synced", Hub: app.NetHubIn, HubUDP: 24873, HubTCP: true}
	st.Network.Relays = []app.NetRelay{home, picard, long, third}
	publish(st)
	moving("several")
	lastUI.Reveal(tab.relays.node)
	settle()
	shot("several-shown")
	st.Network.Relays = []app.NetRelay{home, picard}
	publish(st)
	moving("several-gone")
	for _, width := range []float32{1400, 560} {
		win, _, publish := windowStageOf(t, geom.Sz(width, 900))
		st.Network.Relays = []app.NetRelay{home, picard, long, third}
		publish(st)
		settle()
		lastUI.Reveal(win.settings.network.relays.node)
		settle()
		shot("several-" + strconv.Itoa(int(width)))
	}
}

// hubLineForShots looks like a hub's line, and claims nothing.
const hubLineForShots = "kakelhub1.eyJwb3J0IjoyNDg3MywiaG9zdHMiOlsiaG9tZS5leGFtcGxlLm5ldCJdfQ"
