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
	"github.com/marrasen/kakel/netmember"
)

// TestShotsNetwork writes Settings › Network on each of its pages, and
// frames of them fading from one to the next, of a problem growing in
// under a form, and of a kakel growing into the list as it joins, and of a waiting
// recovery's notice growing in and out: run
// with KAKEL_SHOTS and DISPLAY set, as TestShots is.
func TestShotsNetwork(t *testing.T) {
	dir := os.Getenv("KAKEL_SHOTS")
	if dir == "" {
		t.Skip("KAKEL_SHOTS names no folder to write the screenshots to")
	}
	shot := func(name string) {
		gunimtest.WritePNG(t, filepath.Join(dir, "network-"+name+".png"), gunimtest.Pixels(t, lastWindow))
	}
	moving := func(name string) {
		for i := 1; i <= movingFrames; i += 3 {
			frames(3)
			shot(name + "-" + frameName(i))
		}
		settle()
		shot(name)
	}
	win, _, publish := windowStageOf(t, geom.Sz(1000, 720))
	st := app.State{Panes: []app.Pane{{ID: "p1", Kind: app.KindSettings, Title: "Settings"}}, Layout: boxLayout(&app.Box{Pane: "p1"}),
		Focus: "p1", SettingsTab: app.SettingsTabNetwork, SettingsAsked: 1}
	publish(st)
	settle()
	shot("outside")
	tab := win.settings.network
	tab.pick(ntCreate, lastUI)
	moving("create")
	st.Network.Busy = "Creating the network Home…"
	publish(st)
	moving("busy")
	st.Network.Busy, st.Network.Problem, st.Network.Form, st.Network.Problems = "", "The relay's fingerprint is not the one typed. Check it again.", "create", 1
	publish(st)
	moving("problem")
	st.Network.Problem, st.Network.Form = "", ""
	st.Network.Code = "ABCD-EFGH-JKLM-NPQR-STUV-WXYZ-2345-6789"
	publish(st)
	moving("code")
	now := time.Date(2026, 12, 12, 14, 5, 0, 0, time.Local)
	st.Network = app.NetworkState{In: true, ID: "n1", Name: "Home", Role: "admin", Admin: true, Fingerprint: "SHA256:Lp7…",
		KeysKept: "in the system keyring", Relay: "home.example.net:7443", RelayPin: "SHA256:mSpdUgWJFCZfN7RyHDwUnfZY1Sv2zgT3YPtyhmjZgjk",
		Reached: true, Roster: 1, Devices: []app.NetDevice{{ID: "d1", Name: "laptop", Role: "admin", Fingerprint: "SHA256:Lp7xQ2…", This: true, Online: true}}}
	publish(st)
	moving("member")
	st.Network.Invite = app.NetInvite{Link: "kakel://network?v=1&invite=kakelnet1.AAAA…&name=Home", Role: "admin", Made: now, Expires: now.Add(15 * time.Minute)}
	publish(st)
	moving("invite")
	st.Network.Invite = app.NetInvite{}
	st.Network.Roster = 2
	st.Network.Devices = append(slices.Clone(st.Network.Devices), app.NetDevice{ID: "d2", Name: "picard", Role: "server", Fingerprint: "SHA256:+Rts…", Online: true})
	publish(st)
	moving("joined")
	// The network it is on: not home, then marked home, listening.
	st.Network.LAN = app.NetLAN{Private: true}
	publish(st)
	moving("lan-not-home")
	st.Network.LAN = app.NetLAN{Private: true, Home: true, Why: "you", Serving: true, Listening: []string{"192.168.1.20:41234"}}
	publish(st)
	moving("lan-home")
	// A recovery waited an hour on a relay that can't be read: the
	// notice grows in, and shrinks out once taken.
	st.Network.ForkWait, st.Network.ForkSince = []string{"picard.example.net:7443"}, now.Add(-61*time.Minute)
	publish(st)
	moving("fork")
	st.Network.ForkWait = nil
	publish(st)
	moving("fork-taken")
	st2 := st
	st2.Network = app.NetworkState{Joining: true, Name: "Home", Role: "server", Fingerprint: "SHA256:+RtslJ1/QDKa7W648MCaX/ebMkBI8mQtc8PPkx4sWbE"}
	publish(st2)
	moving("waiting")
	// A kakel://network link fills the Join form; the question asks.
	st2.Network = app.NetworkState{JoinInvite: "kakel://network?v=1&invite=kakelnet1.AAAA…&name=Home", JoinFills: 1}
	publish(st2)
	moving("link")
}

// TestShotsNetworkPorts writes the Ports sections of Settings › Network,
// and frames of them moving: a port another kakel offers growing in, its
// switch turning on with its tick growing in under it, a port in use
// said under it, and a port this kakel offers growing into its list and
// shrinking out. Run with KAKEL_SHOTS and DISPLAY set, as TestShots is.
func TestShotsNetworkPorts(t *testing.T) {
	dir := os.Getenv("KAKEL_SHOTS")
	if dir == "" {
		t.Skip("KAKEL_SHOTS names no folder to write the screenshots to")
	}
	shot := func(name string) {
		gunimtest.WritePNG(t, filepath.Join(dir, "ports-"+name+".png"), gunimtest.Pixels(t, lastWindow))
	}
	moving := func(name string) {
		for i := 1; i <= movingFrames; i += 3 {
			frames(3)
			shot(name + "-" + frameName(i))
		}
		settle()
		shot(name)
	}
	_, _, publish := windowStageOf(t, geom.Sz(1000, 1040))
	st := app.State{Panes: []app.Pane{{ID: "p1", Kind: app.KindSettings, Title: "Settings"}}, Layout: boxLayout(&app.Box{Pane: "p1"}),
		Focus: "p1", SettingsTab: app.SettingsTabNetwork, SettingsAsked: 1}
	st.Network = app.NetworkState{In: true, ID: "n1", Name: "Home", Role: "admin", Admin: true, Fingerprint: "SHA256:Lp7…",
		KeysKept: "in the system keyring", Relay: "home.example.net:7443", RelayPin: "SHA256:mSpdUgWJFCZfN7RyHDwUnfZY1Sv2zgT3YPtyhmjZgjk",
		Reached: true, Roster: 2, Devices: []app.NetDevice{
			{ID: "d1", Name: "desktop", Role: "admin", Fingerprint: "SHA256:Lp7xQ2…", This: true, Online: true},
			{ID: "d2", Name: "picard", Role: "server", Fingerprint: "SHA256:+Rts…", Online: true}}}
	publish(st)
	settle()
	shot("none")
	t3 := app.NetPort{Kakel: "d2", KakelName: "picard", Name: "T3 Code", Where: "127.0.0.1:3773", Local: "127.0.0.1:3773"}
	st.Network.Ports = []app.NetPort{t3}
	publish(st)
	moving("offered")
	t3.On, t3.AtStart = true, true
	st.Network.Ports = []app.NetPort{t3}
	publish(st)
	moving("on")
	lan := app.NetPort{Kakel: "d2", KakelName: "picard", Name: "LAN", Where: "SOCKS proxy", SOCKS: true, Local: "127.0.0.1:1080",
		Problem: "127.0.0.1:1080 is in use on this computer: something else listens there. Stop it, then turn LAN on again."}
	st.Network.Ports = []app.NetPort{lan, t3}
	publish(st)
	moving("in-use")
	st.Network.Offers = []netmember.Port{{Name: "Grafana", Addr: "127.0.0.1:3000"}}
	st.Network.Serving = true
	publish(st)
	moving("mine")
	// Everything off: the note that nobody reaches the port grows in.
	st.Network.Serving = false
	publish(st)
	moving("everything-off")
	// A connection through T3 Code fails, and is said beside it.
	t3.Stream = "A connection failed: serve: reach picard: the kakel isn't connected to the relay"
	st.Network.Ports = []app.NetPort{lan, t3}
	publish(st)
	moving("stream")
	t3.Stream = ""
	st.Network.Ports = []app.NetPort{lan, t3}
	publish(st)
	moving("stream-gone")
	st.Network.Offers = nil
	publish(st)
	moving("mine-gone")
}

// TestShotsNetworkKeys writes the key sections of Settings › Network
// (#356), and frames of them moving: a key growing into the list, the
// shared machines saying how their keys stand as that fades from
// writing to written or failed, a server kakel's tick growing in, and
// the Forward agent tick in a kakel's menu. Run with KAKEL_SHOTS and
// DISPLAY set, as TestShots is.
func TestShotsNetworkKeys(t *testing.T) {
	dir := os.Getenv("KAKEL_SHOTS")
	if dir == "" {
		t.Skip("KAKEL_SHOTS names no folder to write the screenshots to")
	}
	shot := func(name string) {
		gunimtest.WritePNG(t, filepath.Join(dir, "keys-"+name+".png"), gunimtest.Pixels(t, lastWindow))
	}
	moving := func(name string) {
		for i := 1; i <= movingFrames; i += 3 {
			frames(3)
			shot(name + "-" + frameName(i))
		}
		settle()
		shot(name)
	}
	// Tall, so the key sections at the foot of the page show.
	_, _, publish := windowStageOf(t, geom.Sz(1000, 1900))
	st := app.State{Panes: []app.Pane{{ID: "p1", Kind: app.KindSettings, Title: "Settings"}}, Layout: boxLayout(&app.Box{Pane: "p1"}),
		Focus: "p1", SettingsTab: app.SettingsTabNetwork, SettingsAsked: 1}
	st.Network = app.NetworkState{In: true, ID: "n1", Name: "Home", Role: "admin", Admin: true, Fingerprint: "SHA256:Lp7…",
		KeysKept: "in the system keyring", Relay: "home.example.net:7443", RelayPin: "SHA256:mSpdUgWJFCZfN7RyHDwUnfZY1Sv2zgT3YPtyhmjZgjk",
		Reached: true, Roster: 2, Devices: []app.NetDevice{
			{ID: "d1", Name: "desktop", Role: "admin", Fingerprint: "SHA256:Lp7xQ2…", This: true, Online: true}},
		Relays: []app.NetRelay{{Address: "home.example.net:7443", Fingerprint: "SHA256:mSpdUgWJFCZfN7RyHDwUnfZY1Sv2zgT3YPtyhmjZgjk",
			Reached: true, Sync: "Synced", SyncTone: "synced"}}}
	picard := app.NetKeysMachine{ID: "net-m1", Name: "picard", State: "writing", Says: "Writing your keys…"}
	st.Network.Keys = app.NetKeys{Machines: []app.NetKeysMachine{picard}}
	publish(st)
	settle()
	shot("writing")
	picard.State, picard.Says, picard.When = "written", "Your keys are on it", time.Now()
	st.Network.Keys.Machines = []app.NetKeysMachine{picard}
	publish(st)
	moving("written")
	st.Network.Keys.Listed = []app.NetListedKey{{Line: "ssh-ed25519 AAAA marcus@phone", Fingerprint: "SHA256:q1Xb9…", Comment: "marcus@phone", Type: "ssh-ed25519"}}
	publish(st)
	moving("listed")
	// A server kakel joins: its tick grows in under each machine.
	st.Network.Devices = append(st.Network.Devices, app.NetDevice{ID: "d2", Name: "nas", Role: "server", Online: true})
	st.Network.Keys.Servers = []app.NetDevice{{ID: "d2", Name: "nas", Role: "server"}}
	publish(st)
	moving("server")
	picard.Servers = []string{"d2"}
	nyli := app.NetKeysMachine{ID: "net-m2", Name: "nyli", State: "failed", When: time.Now(),
		Says: "Couldn't write: it can't be reached without asking: dial tcp: lookup nyli: no such host"}
	st.Network.Keys.Machines = []app.NetKeysMachine{nyli, picard}
	publish(st)
	moving("failed")
}
