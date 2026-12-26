package view

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/marrasen/gunim/geom"
	"github.com/marrasen/gunim/gunimtest"

	"github.com/marrasen/kakel/app"
	"github.com/marrasen/kakel/machines"
	"github.com/marrasen/kakel/remote"
	"github.com/marrasen/kakel/settings"
)

// TestShotsNetworkShare writes what #360 adds, with frames of each
// moving: a saved kakel in a folder, the question to move it, its card
// taking its place in the folder as the saved card leaves, and the
// Sharing pane's Relays page as the network's relays grow in under
// Your network, and a share's page that says a hub makes no links. Run with KAKEL_SHOTS and DISPLAY set, as TestShots is.
func TestShotsNetworkShare(t *testing.T) {
	dir := os.Getenv("KAKEL_SHOTS")
	if dir == "" {
		t.Skip("KAKEL_SHOTS names no folder to write the screenshots to")
	}
	shot := func(name string) {
		gunimtest.WritePNG(t, filepath.Join(dir, "network-share-"+name+".png"), gunimtest.Pixels(t, lastWindow))
	}
	moving := func(name string) {
		for i := 1; i <= movingFrames; i += 3 {
			frames(3)
			shot(name + "-" + frameName(i))
		}
		settle()
		shot(name)
	}
	now := time.Now()
	win, _, publish := windowStageOf(t, geom.Sz(1100, 700))
	_ = win
	st := kakelsState(now)
	// attic, saved before the network by its relay code, in Home lab;
	// it joined as the server d3, which calls itself nas.
	st.Saved = append(slices.Clone(st.Saved), remote.Host{ID: "k1", Name: "attic", Window: true,
		Address: "https://relay.example.com/k/secret", Code: "ABCD-EFGH"})
	st.Machines = append(slices.Clone(st.Machines), machines.Info{ID: "k1", Name: "attic"})
	st.MachineFolders = settings.MachineFolders{Folders: []settings.MachineFolder{{ID: "f1", Name: "Home lab"}},
		In: map[string]string{"k1": "f1"}}
	publish(st)
	settle()
	shot("before")
	st.Asks = []app.Ask{{ID: 1, Title: "Move these kakels into your network?",
		Text: "These kakels you saved have joined Home. Each one ticked moves to its card under Your computers, " +
			"keeping its name, its folder and its kept tunnels, and is reached through the network from then on: no code, no fingerprint. " +
			"A kakel connected now is connected again through the network.",
		Ticks: []string{"Move attic to its card (it calls itself nas)"}, Ticked: []bool{true},
		Yes: "Move Ticked", No: "Not Now", Icon: "arrow-right-left"}}
	publish(st)
	moving("ask")
	st.Asks = nil
	// Moved: the saved card leaves, and the kakel's card, named attic,
	// takes its place in Home lab.
	st.Saved = slices.DeleteFunc(slices.Clone(st.Saved), func(h remote.Host) bool { return h.ID == "k1" })
	st.Machines = slices.DeleteFunc(slices.Clone(st.Machines), func(m machines.Info) bool { return m.ID == "k1" })
	st.MachineFolders.In = map[string]string{string(machines.NetID("d3")): "f1"}
	st.Network.Devices = slices.Clone(st.Network.Devices)
	st.Network.Devices[2].Name = "attic"
	publish(st)
	moving("moved")

	// The Sharing pane's Relays page: the network's two relays grow in
	// under Your network, named for your kakels only.
	sp := sharingShotState(app.Serving{})
	sp.Panes = []app.Pane{{ID: "sp", Kind: app.KindSharing, Title: "Sharing", Row: app.SharingRowRelays, RowAt: 1}}
	sp.Layout, sp.Focus = boxLayout(&app.Box{Pane: "sp"}), "sp"
	sw, _, publishSp := windowStageOf(t, geom.Sz(1100, 800))
	publishSp(sp)
	settle()
	if sw.sharePane == nil {
		t.Fatal("no Sharing pane")
	}
	sw.sharePane.pick(app.SharingRowRelays, lastUI)
	settle()
	shot("relays-before")
	sp.Network = app.NetworkState{In: true, ID: "n1", Name: "Home", Role: "admin", Relay: "home.example.net:7443",
		Relays: []app.NetRelay{{Address: "home.example.net:7443"}, {Address: "picard.example.net:7443"}}, Reached: true}
	publishSp(sp)
	moving("relays")

	// A share through a relay, with no relay on the list, in a network:
	// the line under A relay says the hub makes no links (#469).
	sp.Panes = []app.Pane{{ID: "sp", Kind: app.KindSharing, Title: "Sharing", Row: app.SharingRowShare + "s1", RowAt: 1}}
	publishSp(sp)
	sw.sharePane.pick(app.SharingRowShare+"s1", lastUI)
	settle()
	shot("no-relay")
}
