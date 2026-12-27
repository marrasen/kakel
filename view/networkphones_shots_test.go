package view

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/marrasen/gunim/geom"
	"github.com/marrasen/gunim/gunimtest"

	"github.com/marrasen/kakel/app"
	"github.com/marrasen/kakel/look"
	"github.com/marrasen/kakel/themes"
)

// testPhoneCode is a phone's config with keys of nothing but A's and
// B's: one no relay would take, so its picture may be shown.
func testPhoneCode(host string) app.NetPhoneText {
	return app.HidePhoneText("[Interface]\nPrivateKey = AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA=\nAddress = 10.98.98.2/32\nMTU = 1280\n\n" +
		"[Peer]\nPublicKey = BBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBA=\nEndpoint = " + host + ".example.net:51820\n" +
		"AllowedIPs = 10.98.99.0/24\nPersistentKeepalive = 25\n")
}

// phonesState is Settings › Network on a kakel with two relays, for the
// phones' tests.
func phonesState() app.State {
	return app.State{Panes: []app.Pane{{ID: "p1", Kind: app.KindSettings, Title: "Settings"}}, Layout: boxLayout(&app.Box{Pane: "p1"}),
		Focus: "p1", SettingsTab: app.SettingsTabNetwork, SettingsAsked: 1,
		Network: app.NetworkState{In: true, ID: "n1", Name: "Home", Role: "admin", Admin: true, Fingerprint: "SHA256:Lp7…", KeysKept: "in the system keyring",
			Reached: true, Devices: []app.NetDevice{{ID: "d1", Name: "laptop", Role: "admin", Fingerprint: "SHA256:Lp7xQ2…", This: true, Online: true}},
			Relays: []app.NetRelay{
				{Address: "home.example.net:7443", Name: "home", Fingerprint: "SHA256:aaaa…", Reached: true, Sync: "Synced", WireGuard: app.NetWGWaits, UDP: 51820},
				{Address: "picard.example.net:7443", Name: "picard", Fingerprint: "SHA256:bbbb…", Reached: true, Sync: "Synced", WireGuard: app.NetWGIn, UDP: 51820}}}}
}

// lightShots puts win in the light look when KAKEL_SHOTS_LIGHT asks for
// it.
func lightShots(t *testing.T, win *Window) {
	t.Helper()
	if os.Getenv("KAKEL_SHOTS_LIGHT") == "" {
		return
	}
	light, ok := themes.Named(themes.Built(), "Paper")
	if !ok {
		t.Fatal("there is no light theme")
	}
	made, err := look.Of(light)
	if err != nil {
		t.Fatal(err)
	}
	lastWindow.RegisterTheme(made.Theme)
	if err := lastWindow.Client().SetTheme(made.Name); err != nil {
		t.Fatal(err)
	}
	win.onStage.Use(made.Content)
}

// TestShotsNetworkPhones writes Add a phone in Settings › Network, each
// step and frames of every change: the page sliding in, the tests'
// lines fading to their answers, the public name asked for, each code,
// the tick, the slide to the next, and the phone's row growing in. Run
// with KAKEL_SHOTS and DISPLAY set, as TestShots is; KAKEL_SHOTS_LIGHT
// writes them in the light look.
func TestShotsNetworkPhones(t *testing.T) {
	dir := os.Getenv("KAKEL_SHOTS")
	if dir == "" {
		t.Skip("KAKEL_SHOTS names no folder to write the screenshots to")
	}
	shot := func(name string) {
		gunimtest.WritePNG(t, filepath.Join(dir, "phones-"+name+".png"), gunimtest.Pixels(t, lastWindow))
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
	st := phonesState()
	lightShots(t, win)
	publish(st)
	settle()
	shot("0-section")
	trying := app.NetPhoneRelay{Outside: app.NetPhoneLine{Text: "From outside: trying…"}, Here: app.NetPhoneLine{Text: "From this Wi-Fi: trying…"}}
	home, picard := trying, trying
	home.Address, home.Name, picard.Address, picard.Name = "home.example.net:7443", "home", "picard.example.net:7443", "picard"
	relays := func(rs ...app.NetPhoneRelay) []app.NetPhoneRelay { return rs }
	add := app.NetPhoneAdd{Seq: 1, Title: "Add a phone", Steps: []app.NetPhoneStep{{Label: "Name"}, {Label: "home", Code: true}, {Label: "picard", Code: true}, {Label: "Start page"}}, Relays: relays(home, picard)}
	show := func(name string) {
		a := add
		a.Relays, a.Steps = slices.Clone(add.Relays), slices.Clone(add.Steps)
		st.Network.PhoneAdd = &a
		publish(st)
		moving(name)
	}
	show("1-slides-in")
	home.Outside = app.NetPhoneLine{Text: "Home answers on UDP 51820 from outside (picard tried it).", Tone: "good"}
	add.Relays = relays(home, picard)
	show("2-outside-answers")
	home.Here = app.NetPhoneLine{Text: "From this Wi-Fi, home can't be reached by its public name, as with many routers. On this Wi-Fi the phone will need picard.", Tone: "bad"}
	picard.Outside = app.NetPhoneLine{Text: "Picard answers on UDP 51820 from outside (home tried it).", Tone: "good"}
	picard.Here = app.NetPhoneLine{Text: "Picard also answers from this Wi-Fi.", Tone: "good"}
	add.Relays, add.Again = relays(home, picard), true
	show("3-no-hairpin")
	was := add
	asks := home
	asks.Outside, asks.Here, asks.AskHost = app.NetPhoneLine{}, app.NetPhoneLine{}, true
	asks.Address = "192.168.1.10:7443"
	asks.Says = app.NetPhoneLine{Text: "Home's address, 192.168.1.10, is private: a phone on mobile data can't reach it. Give a public name or address that leads to it.", Tone: "unsure"}
	add.Relays, add.Why = relays(asks, picard), "Give home's public name or address first"
	show("4-public-name")
	asks.HostProblem, asks.HostProblems = "nas.lan is a private name or address too: a phone on mobile data can't reach it.", 1
	add.Relays = relays(asks, picard)
	show("5-public-name-wrong")
	// The name given, typed wrong: it stays there to be changed.
	asks.HostProblem, asks.Says, asks.Host = "", app.NetPhoneLine{}, "hoem.example.net"
	asks.HostSays = "Phones reach home at hoem.example.net. To change that, type another name or address."
	asks.Outside = app.NetPhoneLine{Text: "From outside, hoem.example.net has no address: check the name.", Tone: "bad"}
	asks.Here = app.NetPhoneLine{Text: "From this Wi-Fi, hoem.example.net has no address: check the name.", Tone: "bad"}
	add.Relays, add.Why = relays(asks, picard), ""
	show("5b-public-name-held")
	add = was
	show("6-back")
	add.Step, add.At, add.Name = 1, 1, "pixel"
	add.Steps[0].Done = true
	st.Network.Phones = []app.NetPhone{{ID: "f1", Name: "pixel", Here: true, Known: true, KeptBy: "laptop"}}
	add.Code = app.NetPhoneCode{Text: testPhoneCode("home"), Relay: "home", Tunnel: "home", Carries: []string{"T3 Code on desktop"}}
	show("7-code-home")
	// Narrower, the words go under the code, and beside it again.
	for _, w := range []float32{520, 380} {
		lastWindow.Offscreen().Resize(geom.Sz(w, 1000))
		moving(fmt.Sprintf("7-code-home-%.0f", w))
	}
	lastWindow.Offscreen().Resize(geom.Sz(1000, 900))
	moving("7-code-home-wide-again")
	add.Code.Reached, add.Steps[1].Done = true, true
	show("8-tick")
	add.Step, add.At = 2, 2
	add.Code = app.NetPhoneCode{Text: testPhoneCode("picard"), Relay: "picard", Tunnel: "picard", Carries: []string{"SSH on nas"}, SSH: true}
	show("9-code-picard")
	add.Code.Reached, add.Steps[2].Done = true, true
	show("a-tick-picard")
	add.Step, add.At, add.Code = 3, 3, app.NetPhoneCode{Start: true, Text: app.HidePhoneText("http://10.98.99.1")}
	show("b-start-page")
	lastWindow.Offscreen().Resize(geom.Sz(380, 1000))
	settle()
	shot("b-start-page-380")
	lastWindow.Offscreen().Resize(geom.Sz(1000, 900))
	settle()
	st.Network.PhoneAdd = nil
	publish(st)
	moving("c-done")
	done := st.Network.Phones
	st.Network.Phones = []app.NetPhone{done[0], {ID: "f2", Name: "tablet", CutShort: true, Known: true, Here: true}, {ID: "f3", Name: "Phone 3fa9"}}
	publish(st)
	moving("c-rows")
	// The states a row fades through.
	row := app.NetPhone{ID: "f1", Name: "pixel", Here: true, Known: true, KeptBy: "laptop", Status: true}
	far := app.NetPhone{ID: "f2", Name: "tablet", Known: true, KeptBy: "desktop", Status: true, Through: "picard", Handshake: time.Now().Add(-74 * time.Hour)}
	rows := func(name string) {
		st.Network.Phones = []app.NetPhone{row, far}
		publish(st)
		moving(name)
	}
	rows("r1-never")
	row.Through, row.Handshake, row.Endpoint = "Home", time.Now().Add(-12*time.Second), "203.0.113.9:4021"
	rows("r2-connected")
	row.Through = "picard"
	rows("r3-through-picard")
	row.Handshake = time.Now().Add(-4 * time.Hour)
	rows("r4-hours-ago")
	row.Here, row.Lost = false, true
	rows("r5-codes-lost")
	row.Lost, row.Here = false, true
	rows("r6-codes-back")
	// The codes again: the relays first, with one away.
	again := app.NetPhoneAdd{Seq: 2, Title: "pixel's codes", Show: true, Name: "pixel",
		Steps:  []app.NetPhoneStep{{Label: "Hubs"}, {Label: "home", Code: true}, {Label: "picard", Code: true}, {Label: "Start page"}},
		Relays: relays(app.NetPhoneRelay{Address: home.Address, Name: "home", Says: app.NetPhoneLine{Text: "Asking home whether it runs WireGuard…"}}, app.NetPhoneRelay{Address: picard.Address, Name: "picard", Says: app.NetPhoneLine{Text: "Asking picard whether it runs WireGuard…"}})}
	add = again
	show("s1-asking")
	add.Again = true
	add.Relays = relays(home, app.NetPhoneRelay{Address: picard.Address, Name: "picard", Says: app.NetPhoneLine{Text: "Picard can't be reached now: no answer. Its code works once it can.", Tone: "unsure"}})
	show("s2-picard-away")
	add.Step, add.At, add.Steps[0].Done = 1, 1, true
	add.Code = app.NetPhoneCode{Text: testPhoneCode("home"), Relay: "home", Tunnel: "home", Carries: []string{"T3 Code on desktop"}}
	show("s3-code")
	st.Network.PhoneAdd = nil
	publish(st)
	settle()
	st.Network.Phones = done
	publish(st)
	settle()
	st.Network.Relays = slices.Clone(st.Network.Relays)
	st.Network.Relays[0].WireGuard = app.NetWGIn
	lastUI.Reveal(win.settings.network.relays.node)
	settle()
	shot("d-relay")
	publish(st)
	moving("d-relay-added")
	st.Network.Relays = slices.Clone(st.Network.Relays)
	st.Network.Relays[1].WireGuard = app.NetWGChanged
	publish(st)
	moving("d-relay-key-changed")
	// A server kakel: the phones, and nothing to press.
	lastUI.Reveal(win.settings.network.phones.node)
	settle()
	st.Network.Role, st.Network.Admin = "server", false
	publish(st)
	moving("e-server")
}

// TestShotsPhoneAsks writes the questions about phones: the phone's
// removal, its new key, its name, a relay's new key, and the removal of a
// kakel that keeps phones' keys.
func TestShotsPhoneAsks(t *testing.T) {
	dir := os.Getenv("KAKEL_SHOTS")
	if dir == "" {
		t.Skip("KAKEL_SHOTS names no folder to write the screenshots to")
	}
	win, _, publish := windowStageOf(t, geom.Sz(1000, 900))
	st := phonesState()
	st.Network.Phones = []app.NetPhone{{ID: "f1", Name: "pixel", Here: true, Known: true, KeptBy: "laptop", Status: true, Through: "Home", Handshake: time.Now().Add(-12 * time.Second)}}
	lightShots(t, win)
	publish(st)
	settle()
	for i, a := range phoneAsks() {
		a.ID = uint64(i + 1)
		st.Asks = []app.Ask{a}
		publish(st)
		for j := 1; j <= movingFrames; j += 5 {
			frames(5)
			gunimtest.WritePNG(t, filepath.Join(dir, fmt.Sprintf("phones-q%d-%s.png", i+1, frameName(j))), gunimtest.Pixels(t, lastWindow))
		}
		settle()
		gunimtest.WritePNG(t, filepath.Join(dir, fmt.Sprintf("phones-q%d.png", i+1)), gunimtest.Pixels(t, lastWindow))
		st.Asks = nil
		publish(st)
		settle()
	}
}

// phoneAsks are the questions about phones, as kakel asks them for pixel
// in the network Home (app/netphonelist.go, app/netremove.go).
func phoneAsks() []app.Ask {
	return []app.Ask{
		{Title: "Remove pixel from Home?", Yes: "Remove", No: "Cancel", Danger: true,
			Text: "Its key stops working on both hubs at once, and its WireGuard tunnels go dead. Anything it already opened, it may have kept.\n\n" +
				"Its tunnels stay in the WireGuard app but reach nothing. Delete them there. To use the phone again, add it again: it gets a new key.",
			Facts: []app.AskFact{{Label: "Phone key", Name: "pixel · 8kVw3…Qe0="}}},
		{Title: "Give pixel a new key?", Yes: "Give it a new key", Icon: "key-round",
			Text: "Its old key stops working on both hubs at once, and its WireGuard tunnels go dead. kakel then shows its new codes, to scan with the phone. " +
				"It keeps its address, and reaches the same services.\n\nFrom then on this kakel keeps its key, and shows its codes."},
		{Title: "Rename pixel", Yes: "Rename", Icon: "smartphone", Prompts: []string{"Name, as pixel"}, Values: []string{"pixel"},
			Text: "The name is for your computers. The phone itself, and its tunnels, stay as they are."},
		{Title: "Use picard's new WireGuard key?", Yes: "Use the new key", Icon: "key-round",
			Text: "It runs WireGuard with another key than the network has for it, so no phone gets in by it. That is so after its folder was lost or replaced. " +
				"If you didn't change anything on it, find out why first: whoever holds the new key reads what phones send through it.\n\n" +
				"With the new key in the network, each phone needs its picard code again: pixel (codes on this kakel) and tablet (codes on desktop). Their other tunnels work on."},
		{Title: "Remove laptop from Home?", Yes: "Remove", No: "Cancel", Danger: true, Ticks: []string{"Give pixel and tablet new codes here"}, Ticked: []bool{true},
			Text: "Until now laptop could read your network's shared settings: the machines, their addresses, users, folders and host keys. It may have copied any of that.\n\n" +
				"Laptop keeps the keys of pixel and tablet, and whoever has laptop can use them. With new keys, the old ones stop working as laptop goes, and kakel shows the new codes after, to scan.",
			Facts: []app.AskFact{{Label: "Device key", Name: "SHA256:Lp7xQ2…", Note: "laptop, a laptop or desktop"}}},
	}
}

// TestShotsPhoneFirst writes the phone's first time: what it is for,
// sliding in, a port ticked, the name after it with Back, and a hub's
// second code, at home. Run as TestShotsNetworkPhones is.
func TestShotsPhoneFirst(t *testing.T) {
	dir := os.Getenv("KAKEL_SHOTS")
	if dir == "" {
		t.Skip("KAKEL_SHOTS names no folder to write the screenshots to")
	}
	shot := func(name string) {
		gunimtest.WritePNG(t, filepath.Join(dir, "phonefirst-"+name+".png"), gunimtest.Pixels(t, lastWindow))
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
	st := phonesState()
	lightShots(t, win)
	publish(st)
	settle()
	home := app.NetPhoneRelay{Address: "hub-3fa29c01.invalid:1", Name: "home",
		Outside: app.NetPhoneLine{Text: "kakel can't check from here whether the phone gets in over mobile data. Try that with its Wi-Fi off once you are done. The router must forward UDP port 24873.", Tone: "unsure"},
		Here:    app.NetPhoneLine{Text: "From this Wi-Fi, home can't be reached by its public name. The phone gets a second code, for use at home.", Tone: "unsure"}}
	// The app knows of the code at home once the phone is added: its step
	// comes with the first code.
	steps := []app.NetPhoneStep{{Label: "Computers"}, {Label: "Name"}, {Label: "Code"}, {Label: "Start page"}}
	add := app.NetPhoneAdd{Seq: 1, Title: "Add a phone", Steps: steps, Relays: []app.NetPhoneRelay{home},
		Use: &app.NetPhoneUse{Use: app.NetUseNone, PIN: true, Computers: []app.NetPhoneComputer{{ID: "d1", Name: "laptop", Here: true}}},
		For: &app.NetPhoneFor{Ports: []app.NetPhoneForPort{
			{Kakel: "d1", Port: "T3 Code", Label: "T3 Code on laptop", Where: "127.0.0.1:3773"},
			{Kakel: "d2", Port: "SSH", Label: "SSH on cabin", Where: "127.0.0.1:22", SSH: true}}}}
	show := func(name string) {
		a := add
		a.Steps = slices.Clone(add.Steps)
		st.Network.PhoneAdd = &a
		publish(st)
		moving(name)
	}
	show("1-for")
	add.For.Ports = append(add.For.Ports, app.NetPhoneForPort{Kakel: "d3", Port: "Grafana", Label: "Grafana on desktop", Where: "127.0.0.1:3000"})
	show("2-a-port-grows-in")
	add.Use, add.For, add.At, add.Steps[0].Done = nil, nil, 1, true
	show("3-name")
	add.Step, add.At, add.Name, add.Steps[1].Done = 1, 2, "pixel", true
	add.Steps = []app.NetPhoneStep{add.Steps[0], add.Steps[1], {Label: "Code", Code: true}, {Label: "At home", Code: true}, {Label: "Start page"}}
	add.Code = app.NetPhoneCode{Text: testPhoneCode("home"), Relay: "home", Tunnel: "home", Carries: []string{"T3 Code on laptop"}}
	show("4-code-and-at-home-arrives")
	add.Step, add.At = 2, 3
	add.Code = app.NetPhoneCode{Text: testPhoneCode("192.168.1.20"), Relay: "home", Tunnel: "home-at-home", Carries: []string{"T3 Code on laptop"},
		Home: "This second code is for when you are at home. Turn it on there, and home when you are out."}
	show("5-code-at-home")
	add.Code.Reached, add.Steps[3].Done = true, true
	show("6-tick-at-home")
}
