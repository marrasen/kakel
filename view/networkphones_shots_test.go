package view

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"testing"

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
	add := app.NetPhoneAdd{Seq: 1, Steps: []app.NetPhoneStep{{Label: "Name"}, {Label: "home"}, {Label: "picard"}, {Label: "Start page"}}, Relays: relays(home, picard)}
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
	home.Here = app.NetPhoneLine{Text: "From this Wi-Fi, Home's tunnel can't be reached: the router doesn't send it back in. On this Wi-Fi the phone will need picard.", Tone: "bad"}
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
	add.Step, add.Name = 1, "pixel"
	add.Steps[0].Done = true
	st.Network.Phones = []app.NetPhone{{ID: "f1", Name: "pixel", Here: true, Known: true, KeptBy: "laptop"}}
	add.Code = app.NetPhoneCode{Text: testPhoneCode("home"), Relay: "home", Tunnel: "home", First: true, Others: []string{"picard"}, Carries: []string{"T3 Code on desktop"}}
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
	add.Step = 2
	add.Code = app.NetPhoneCode{Text: testPhoneCode("picard"), Relay: "picard", Tunnel: "picard", Others: []string{"picard"}, Carries: []string{"SSH on nas"}, SSH: true}
	show("9-code-picard")
	add.Code.Reached, add.Steps[2].Done = true, true
	show("a-tick-picard")
	add.Step, add.Code = 3, app.NetPhoneCode{Start: true, Text: app.HidePhoneText("http://10.98.99.1")}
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
	// A server kakel: the phones, and nothing to press.
	lastUI.Reveal(win.settings.network.phones.node)
	settle()
	st.Network.Role, st.Network.Admin = "server", false
	publish(st)
	moving("e-server")
}
