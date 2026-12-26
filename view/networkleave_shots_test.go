package view

import (
	"os"
	"path/filepath"
	"slices"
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
			Sync: "The hub refuses this kakel: leave the network, and join with a new invite", SyncTone: "problem",
			Devices: []app.NetDevice{{ID: "d1", Name: "laptop", Role: "admin", Fingerprint: "SHA256:Lp7xQ2…", This: true}}}
		publish(st)
		settle()
		lastUI.Reveal(win.settings.network.leave)
		settle()
		shot("button")
		leave := app.Ask{ID: 1, Title: "Leave Home?", Yes: "Leave", No: "Cancel", Danger: true, Wide: true, Stays: true,
			Text: "Removes this kakel's copy of Home and its keys from this computer. Windows open on your other computers are closed. To come back, join with a new invite.\n\n" +
				"2 changes made here were never sent, and are lost.\n\nYour other computers still list this one: remove it there too."}
		st.Asks = []app.Ask{leave}
		publish(st)
		moving("question")
		for _, q := range []struct{ name, text string }{
			{"ends", "Home ends: this is its last computer and its only hub. Its copy, its keys and its hub are removed from this computer. " +
				"Your recovery sheet can't bring it back, and your phones can't connect any more."},
			{"only-hub", "Removes this kakel's copy of Home and its keys from this computer. Windows open on your other computers are closed. To come back, join with a new invite.\n\n" +
				"This computer is the only hub of Home, and the hub is removed too. Click Move the hub here… on another laptop or desktop first. " +
				"Without that, one of them has to become the hub with your recovery sheet, and your phones need new codes.\n\n" +
				"Your other computers still list this one: remove it there too.\n\nYour secrets are locked: unlock them first, or the keys of Home stay in them."},
		} {
			leave.ID++
			leave.Text = q.text
			st.Asks = []app.Ask{leave}
			publish(st)
			settle()
			shot("question-" + q.name)
		}
		st.Asks, st.Network = nil, app.NetworkState{Busy: "Leaving the network…"}
		publish(st)
		moving("leaving")
		st.Network = app.NetworkState{}
		st.Notices = []app.Notice{{ID: 1, Kind: app.NoticeFailed, Title: "Left Home, but not all of it is removed",
			Body: "The folder of its hub, with the hub's keys, is still there. Delete it yourself: /home/robin/.config/kakel/hub-left-3fa29c01\n\n" +
				"The keys of Home are still in your secrets. Unlock those, and remove the network admin key and the phone keys there."}}
		publish(st)
		moving("left")
		st.Notices = nil
		st.Asks = []app.Ask{{ID: 2, Title: "Remove old-laptop from Home?", Yes: "Remove", No: "Cancel", Danger: true, Wide: true, Stays: true,
			Later: app.AskPart{Open: true, Prompt: "Recovery sheet", Text: "After this, your network is exactly this list. Ticked stays, and the rest is removed: untick what isn't yours. Home holds settings this version of kakel doesn't know. They are left out: \"strange\".", Rows: []app.AskRow{
				{ID: "old", Label: "old-laptop, laptop or desktop", Fixed: true},
				{ID: "a1", Label: "T3 Code of old-laptop at 10.98.99.2:3773", Detail: "For phones. Changed by old-laptop at 14:05.", Ticked: true, With: "old"},
				{ID: "d1", Label: "robin-desktop (this computer)", Ticked: true, Fixed: true, Head: "In the network", Note: "It may not open your synced passwords, notes and SSH keys."},
				{ID: "srv", Label: "robin-nas, server", Ticked: true},
				{ID: "a2", Label: "Notes of robin-nas at 10.98.99.3:8080", Detail: "For phones, by the name notes.", Ticked: true, With: "srv"},
				{ID: "names", Label: "Names for the phones' addresses", Ticked: true},
				{ID: "a1 was", Label: "T3 Code of robin-nas at 10.98.99.2:3773", Detail: "For phones. It was so until old-laptop changed it at 14:05. Tick to put it back as it was.", Head: "Not in the network now"},
				{ID: "hub", Label: "The hub at nas.example.net, UDP port 24000", Fixed: true, Detail: "Removed by old-laptop at 14:06. Add it again in Settings › Network to use it."},
				{ID: "nas", Label: "robin-server, server", Fixed: true, Detail: "Removed by old-laptop at 14:06. It needs a new invite to come back."},
			}}}}
		publish(st)
		moving("list")
		// The last one that may open them was unticked.
		st.Asks = slices.Clone(st.Asks)
		st.Asks[0].Later.Rows = slices.Clone(st.Asks[0].Later.Rows)
		st.Asks[0].Later.Rows[2].Note = "Your recovery sheet lets it open your synced passwords, notes and SSH keys, as no other computer that stays may open them."
		publish(st)
		moving("letin")
		// A server asks this over it, when the network has synced secrets.
		st.Asks = append([]app.Ask{}, st.Asks...)
		st.Asks[0].Busy = "Waiting for your answer…"
		st.Asks = append(st.Asks, app.Ask{ID: 3, Title: "Turn off syncing for passwords, notes and SSH keys?", Yes: "Turn Off", No: "Cancel", Danger: true, Wide: true,
			Text: "A server can't keep it on when it uses the recovery sheet. Syncing ends in the whole network, and each laptop and desktop keeps the copies it has. " +
				"What only a removed computer has is lost.",
			Facts: []app.AskFact{{Label: "Synced by", Name: "robin-desktop and old-laptop"}}})
		publish(st)
		moving("syncing")
	}
}
