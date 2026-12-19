package view

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/marrasen/gunim/geom"
	"github.com/marrasen/gunim/gunimtest"

	"github.com/marrasen/kakel/app"
)

// TestShotsNetworkLeave writes the Leave… button of Settings › Network, the
// question it asks as it comes in, and the page it leaves behind, and the list
// the recovery sheet signs with the phones' addresses in it. Run with
// KAKEL_SHOTS and DISPLAY set, as TestShots is.
func TestShotsNetworkLeave(t *testing.T) {
	dir := os.Getenv("KAKEL_SHOTS")
	if dir == "" {
		t.Skip("KAKEL_SHOTS names no folder to write the screenshots to")
	}
	for _, size := range []struct {
		name string
		w, h float32
	}{{"", 1280, 800}, {"small-", 1000, 640}} {
		shot := func(name string) {
			gunimtest.WritePNG(t, filepath.Join(dir, "leave-"+size.name+name+".png"), gunimtest.Pixels(t, lastWindow))
		}
		moving := func(name string) {
			for i := 1; i <= movingFrames; i += 3 {
				frames(3)
				shot(name + "-" + frameName(i))
			}
			settle()
			shot(name)
		}
		win, _, publish := windowStageOf(t, geom.Sz(size.w, size.h))
		st := app.State{Panes: []app.Pane{{ID: "p1", Kind: app.KindSettings, Title: "Settings"}}, Layout: boxLayout(&app.Box{Pane: "p1"}),
			Focus: "p1", SettingsTab: app.SettingsTabNetwork, SettingsAsked: 1}
		st.Network = app.NetworkState{Joining: true, Name: "Home", Role: "server", Fingerprint: "SHA256:+RtslJ1/QDKa7W648MCaX/ebMkBI8mQtc8PPkx4sWbE"}
		publish(st)
		settle()
		shot("waiting")
		st.Network.Listed = true
		publish(st)
		moving("approved")
		st.Network = app.NetworkState{In: true, ID: "n1", Name: "Home", Role: "admin", Admin: true, Fingerprint: "SHA256:Lp7…",
			KeysKept: "in the system keyring", Relay: "home.example.net:7443",
			Sync: "The relay refuses this kakel: leave the network, and join with a new invite", SyncTone: "problem",
			Devices: []app.NetDevice{{ID: "d1", Name: "laptop", Role: "admin", Fingerprint: "SHA256:Lp7xQ2…", This: true}}}
		publish(st)
		settle()
		lastUI.Reveal(win.settings.network.leave)
		settle()
		shot("button")
		leave := app.Ask{ID: 1, Title: "Leave Home?", Yes: "Leave", No: "Cancel", Danger: true, Wide: true, Stays: true,
			Text: "Removes this kakel's copy of Home and its keys from this computer. Windows open on your other kakels are closed. To come back, join with a new invite.\n\n" +
				"2 changes made here were never sent, and are lost.\n\nYour other kakels still list this one: remove it there too."}
		st.Asks = []app.Ask{leave}
		publish(st)
		moving("question")
		st.Asks, st.Network = nil, app.NetworkState{}
		publish(st)
		moving("left")
		st.Asks = []app.Ask{{ID: 2, Title: "Remove old-laptop from Home?", Yes: "Remove", No: "Cancel", Danger: true, Wide: true, Stays: true,
			Later: app.AskPart{Open: true, Prompt: "Recovery sheet", Text: "After this, your network is exactly this list. Ticked stays, and the rest is removed: untick what isn't yours.", Rows: []app.AskRow{
				{ID: "old", Label: "old-laptop, laptop or desktop", Fixed: true},
				{ID: "a1", Label: "T3 Code of old-laptop at 10.98.99.2:3773", Detail: "For phones. Changed by old-laptop at 14:05.", Ticked: true, With: "old"},
				{ID: "d1", Label: "robin-desktop (this computer)", Ticked: true, Fixed: true, Head: "In the network"},
				{ID: "srv", Label: "robin-nas, server", Ticked: true},
				{ID: "a2", Label: "Notes of robin-nas at 10.98.99.3:8080", Detail: "For phones, by the name notes.", Ticked: true, With: "srv"},
				{ID: "names", Label: "Names for the phones' addresses", Ticked: true},
				{ID: "a1 was", Label: "T3 Code of robin-nas at 10.98.99.2:3773", Detail: "For phones. It was so until old-laptop changed it at 14:05. Tick to put it back as it was.", Head: "Not in the network now"},
				{ID: "hub", Label: "The hub at nas.example.net, UDP port 24000", Fixed: true, Detail: "Removed by old-laptop at 14:06. Add it again in Settings › Network to use it."},
				{ID: "nas", Label: "robin-server, server", Fixed: true, Detail: "Removed by old-laptop at 14:06. It needs a new invite to come back."},
			}}}}
		publish(st)
		moving("list")
	}
}
