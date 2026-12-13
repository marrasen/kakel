package view

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/marrasen/gunim/geom"
	"github.com/marrasen/gunim/gunimtest"

	"github.com/marrasen/kakel/app"
)

// TestShotsNetworkLend writes the sections for keys while no laptop is
// open (#357), and frames of them moving: a key growing into Lend your
// keys, its pill gliding from Off to Ask each time, a kakel growing into
// Carry keys to your kakels, its tick fading grey while the key is
// carried and ticked once it is, and the kakel shrinking out as it is
// removed. Run with KAKEL_SHOTS and DISPLAY set, as TestShots is.
func TestShotsNetworkLend(t *testing.T) {
	dir := os.Getenv("KAKEL_SHOTS")
	if dir == "" {
		t.Skip("KAKEL_SHOTS names no folder to write the screenshots to")
	}
	shot := func(name string) {
		gunimtest.WritePNG(t, filepath.Join(dir, "lend-"+name+".png"), gunimtest.Pixels(t, lastWindow))
	}
	moving := func(name string) {
		for i := 1; i <= movingFrames; i += 3 {
			frames(3)
			shot(name + "-" + frameName(i))
		}
		settle()
		shot(name)
	}
	// Tall, so the sections at the foot of the page show.
	_, _, publish := windowStageOf(t, geom.Sz(1000, 2300))
	st := app.State{Panes: []app.Pane{{ID: "p1", Kind: app.KindSettings, Title: "Settings"}}, Layout: boxLayout(&app.Box{Pane: "p1"}),
		Focus: "p1", SettingsTab: app.SettingsTabNetwork, SettingsAsked: 1}
	st.Network = app.NetworkState{In: true, ID: "n1", Name: "Home", Role: "admin", Admin: true, Fingerprint: "SHA256:Lp7…",
		KeysKept: "in the system keyring", Relay: "home.example.net:7443", RelayPin: "SHA256:mSpdUgWJFCZfN7RyHDwUnfZY1Sv2zgT3YPtyhmjZgjk",
		Reached: true, Roster: 3, Devices: []app.NetDevice{
			{ID: "d1", Name: "laptop", Role: "admin", Fingerprint: "SHA256:Lp7xQ2…", This: true, Online: true},
			{ID: "d2", Name: "desktop", Role: "admin", Online: true}},
		Relays: []app.NetRelay{{Address: "home.example.net:7443", Fingerprint: "SHA256:mSpdUgWJFCZfN7RyHDwUnfZY1Sv2zgT3YPtyhmjZgjk",
			Reached: true, Sync: "Synced", SyncTone: "synced"}}}
	agentKey := app.NetLendKey{Line: "ssh-ed25519 AAAA1 marcus@laptop", Fingerprint: "SHA256:q1Xb9uQ0cR2v7Lk3mWnZ8pYt4sJ6hG5fD1aE0oI9uT8",
		Type: "ssh-ed25519", Comment: "marcus@laptop", Here: true}
	fileKey := app.NetLendKey{Line: "ssh-rsa AAAA2 github", Fingerprint: "SHA256:Zt3Kp8wQ1nR5vX7cB2mL9yH4jF6dS0aG1eU3oI8tY2q",
		Type: "ssh-rsa", Comment: "github", File: "~/.ssh/id_github", Here: true}
	desktop := app.NetCarryKakel{Device: "d2", Name: "desktop", Keys: []app.NetCarryKey{
		{Fingerprint: fileKey.Fingerprint, Type: fileKey.Type, Comment: fileKey.Comment, File: fileKey.File}}}
	st.Network.Keys = app.NetKeys{Lend: []app.NetLendKey{agentKey}, Carry: []app.NetCarryKakel{desktop}}
	publish(st)
	settle()
	shot("one-key")
	// A key file found: it grows into the list.
	st.Network.Keys.Lend = []app.NetLendKey{agentKey, fileKey}
	publish(st)
	moving("found")
	// Lent, asking each time: the pill glides.
	agentKey.Mode = "ask"
	st.Network.Keys.Lend = []app.NetLendKey{agentKey, fileKey}
	publish(st)
	moving("ask")
	// A server kakel joins: it grows into Carry keys to your kakels.
	nas := app.NetCarryKakel{Device: "d3", Name: "nas", Keys: []app.NetCarryKey{
		{Fingerprint: fileKey.Fingerprint, Type: fileKey.Type, Comment: fileKey.Comment, File: fileKey.File}}}
	st.Network.Devices = append(st.Network.Devices, app.NetDevice{ID: "d3", Name: "nas", Role: "server", Online: true})
	st.Network.Keys.Carry = []app.NetCarryKakel{desktop, nas}
	publish(st)
	moving("server")
	// Ticked: it fades grey while the key is carried, then shows ticked.
	nas.Keys = []app.NetCarryKey{{Fingerprint: fileKey.Fingerprint, Type: fileKey.Type, Comment: fileKey.Comment, File: fileKey.File, Busy: true, Want: true}}
	st.Network.Keys.Carry = []app.NetCarryKakel{desktop, nas}
	publish(st)
	moving("carrying")
	nas.Keys = []app.NetCarryKey{{Fingerprint: fileKey.Fingerprint, Type: fileKey.Type, Comment: fileKey.Comment, File: fileKey.File, Carried: true}}
	st.Network.Keys.Carry = []app.NetCarryKakel{desktop, nas}
	publish(st)
	moving("carried")
	// The server removed: it shrinks out.
	st.Network.Devices = st.Network.Devices[:2]
	st.Network.Keys.Carry = []app.NetCarryKakel{desktop}
	publish(st)
	moving("removed")
}
