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
	gi "github.com/marrasen/gunim/input"

	"github.com/marrasen/kakel/app"
)

// TestShotsPhoneKakel writes Add a phone with kakel on it, each step and
// state, and frames of every change: the step Computers with each choice
// folding in what it asks next, the name, a code, the last step with no hub
// to show kakel, a hub ticked there, the code shown again, the pairing code
// with warnings, browsers growing in, the step full, a browser that couldn't
// be signed in; What it can use… of a phone whose code is from before; and
// the phones' rows and Phones reach kakel through. Wide and narrow. Run as
// TestShotsNetworkPhones is; KAKEL_SHOTS_LIGHT writes them in the light
// look.
func TestShotsPhoneKakel(t *testing.T) {
	dir := os.Getenv("KAKEL_SHOTS")
	if dir == "" {
		t.Skip("KAKEL_SHOTS names no folder to write the screenshots to")
	}
	width := ""
	shot := func(name string) {
		gunimtest.WritePNG(t, filepath.Join(dir, "phonekakel-"+name+width+".png"), gunimtest.Pixels(t, lastWindow))
	}
	moving := func(name string) {
		for i := 1; i <= movingFrames; i += 3 {
			frames(3)
			shot(name + "-" + frameName(i))
		}
		settle()
		shot(name)
	}
	for _, size := range []geom.Size{geom.Sz(1000, 1000), geom.Sz(420, 1000)} {
		if size.W < 1000 {
			width = fmt.Sprintf("-%.0f", size.W)
		}
		win, _, publish := windowStageOf(t, size)
		st := phonesState()
		lightShots(t, win)
		hubs := []app.NetKakelHub{{Address: "home.example.net:7443", Name: "home", Never: true}, {Address: "picard.example.net:7443", Name: "picard", Rented: true, Never: true}}
		st.Network.KakelHubs = hubs
		st.Network.Devices = append(st.Network.Devices,
			app.NetDevice{ID: "d2", Name: "nas", Role: "server", Online: true},
			app.NetDevice{ID: "d3", Name: "desktop", Role: "admin", Online: true})
		publish(st)
		settle()
		computers := []app.NetPhoneComputer{{ID: "d1", Name: "laptop", Here: true}, {ID: "d2", Name: "nas", Old: true}, {ID: "d3", Name: "desktop"}}
		steps := []app.NetPhoneStep{{Label: "Computers"}, {Label: "Name"}, {Label: "Code", Code: true}, {Label: "kakel on the phone"}}
		add := app.NetPhoneAdd{Seq: 1, Title: "Add a phone", Steps: steps, Kakel: true,
			Use: &app.NetPhoneUse{Use: app.NetUseAll, PIN: true, Computers: computers},
			For: &app.NetPhoneFor{Ports: []app.NetPhoneForPort{{Kakel: "d1", Port: "T3 Code", Label: "T3 Code on laptop", Where: "127.0.0.1:3773"}}}}
		show := func(name string) {
			a := add
			a.Steps = slices.Clone(add.Steps)
			st.Network.PhoneAdd = &a
			publish(st)
			moving(name)
		}
		show("1-computers-all")
		// Each choice folds in what it asks next, as the user picks it by
		// the keyboard: the keyboard starts at the choice.
		down := func() {
			lastWindow.Input(gi.KeyPress{Key: gi.KeyDown, Time: time.Now()})
			lastWindow.Input(gi.KeyRelease{Key: gi.KeyDown, Time: time.Now()})
		}
		down()
		moving("2-computers-only")
		down()
		moving("3-computers-none")
		add.Use, add.For, add.At = nil, nil, 1
		add.Steps[0].Done = true
		show("4-name")
		add.Step, add.At, add.Name, add.Steps[1].Done = 1, 2, "pixel", true
		add.Code = app.NetPhoneCode{Text: testPhoneCode("home"), Relay: "home", Tunnel: "home"}
		show("5-code")
		add.Code.Reached, add.Steps[2].Done = true, true
		show("6-code-ticked")
		// The last step, where no hub shows kakel: why, and the hubs to tick.
		add.Step, add.At = 2, 3
		add.Pair = &app.NetPhonePair{Why: "Your hub doesn't show kakel on your phones yet. Tick it below if it runs on a computer you own. Whoever runs it could use your computers through your phones.",
			Hubs: hubs, PIN: true, NewPIN: true}
		show("7-pair-no-hub")
		// Ticked there: the code scanned before is to be shown again.
		hubs = []app.NetKakelHub{{Address: "home.example.net:7443", Name: "home", On: true}, hubs[1]}
		st.Network.KakelHubs = hubs
		add.Pair = &app.NetPhonePair{Hub: "home", OldCode: true, PIN: true, NewPIN: true}
		show("8-pair-old-code")
		add.Pair = &app.NetPhonePair{Hub: "home", PIN: true, NewPIN: true, Text: app.HidePhoneText("http://10.98.100.1/#q2cLk8vYb3n1pR0sTzW4xA"),
			Warn: []string{"Home can't reach this computer now: the page opens on the phone once it can."}, Ticked: []string{"home"}}
		show("9-pair-code-warn")
		add.Pair.Warn = nil
		show("10-pair-code")
		// Codes for two hubs that show kakel: which one this code is for.
		add.Steps = []app.NetPhoneStep{add.Steps[0], add.Steps[1], {Label: "Code for home", Code: true, Done: true}, {Label: "Code for picard", Code: true, Done: true}, {Label: "kakel on the phone"}}
		add.At = 4
		add.Pair.Others = []string{"picard"}
		show("10b-pair-two-hubs")
		add.Steps = steps
		add.At = 3
		add.Pair.Others = nil
		at := time.Date(2026, 12, 27, 14, 5, 0, 0, time.Local)
		add.Pair.Browsers = []app.NetPhoneBrowser{{Name: "Chrome on Android", At: at}}
		add.Pair.NewPIN, add.Pair.Chosen = false, true
		show("11-pair-a-browser")
		add.Pair.Browsers = append(add.Pair.Browsers, app.NetPhoneBrowser{Name: "Home screen", At: at.Add(time.Minute)})
		add.Pair.Failed = "home didn't answer in time"
		show("12-pair-failed")
		add.Pair.Failed = ""
		add.Pair.Browsers = append(add.Pair.Browsers, app.NetPhoneBrowser{Name: "Firefox", At: at.Add(2 * time.Minute)}, app.NetPhoneBrowser{Name: "Safari", At: at.Add(3 * time.Minute)})
		add.Pair.Full = true
		show("13-pair-full")
		// The rows, and Phones reach kakel through.
		st.Network.PhoneAdd = nil
		now := time.Now()
		st.Network.Phones = []app.NetPhone{
			{ID: "f1", Name: "pixel", Here: true, Known: true, KeptBy: "laptop", Status: true, Through: "home", Handshake: now.Add(-2 * time.Minute), Uses: "all your computers", Kakel: true, Old: []string{"nas"}},
			{ID: "f2", Name: "tablet", Here: true, Known: true, KeptBy: "laptop", Status: true, Through: "home", Handshake: now.Add(-3 * time.Hour), Uses: "laptop and nas", Kakel: true, Locked: true},
			{ID: "f3", Name: "old phone", Here: true, Known: true, KeptBy: "laptop", Status: true, Through: "picard", Handshake: now.Add(-20 * time.Second), Uses: "programs only"},
			{ID: "f4", Name: "spare", Here: true, Known: true, KeptBy: "laptop", Status: true, Uses: "all your computers", Kakel: true, Unpaired: true, OldCode: []string{"home"}},
		}
		// Tall, so the rows and the hubs under them show at once.
		lastWindow.Offscreen().Resize(geom.Sz(size.W, 2600))
		publish(st)
		moving("14-rows")
		lastWindow.Offscreen().Resize(size)
		// What it can use… of the spare, its code from before home showed
		// kakel.
		add = app.NetPhoneAdd{Seq: 2, Title: "What spare can use", Name: "spare", Edit: true, Kakel: true,
			Use: &app.NetPhoneUse{Use: app.NetUseAll, PIN: true, Computers: computers, OldCode: []string{"home"}, Programs: []string{"T3 Code on laptop"}}}
		show("15-what-it-can-use")
		// A hub ticked from the section: home stops, picard starts.
		st.Network.PhoneAdd = nil
		st.Network.KakelHubs = []app.NetKakelHub{{Address: "home.example.net:7443", Name: "home"}, {Address: "picard.example.net:7443", Name: "picard", Rented: true, On: true}}
		lastWindow.Offscreen().Resize(geom.Sz(size.W, 2600))
		publish(st)
		moving("16-hubs-changed")
	}
}
