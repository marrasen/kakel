package view

import (
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"github.com/marrasen/gunim/geom"
	"github.com/marrasen/gunim/gunimtest"
	"github.com/marrasen/gunim/theme"

	"github.com/marrasen/kakel/app"
	"github.com/marrasen/kakel/look"
	"github.com/marrasen/kakel/netmember"
	"github.com/marrasen/kakel/themes"
)

// stepsOf is Settings › Network on a kakel in no network, with Create a network
// open at the step at.
func stepsOf(at string) app.State {
	st := phonesState()
	st.Network = app.NetworkState{Steps: &app.NetSteps{Seq: 1, At: at, Port: 24873, HubPort: 24873, To: "10.0.0.20", ToThis: true,
		Router: "10.0.0.1", Here: "10.0.0.20", Installed: true,
		Draft:    app.NetDraft{Name: "Home", Hub: app.HubThis, SignIn: true, Awake: true, Use: true},
		Machines: []app.NetStepMachine{{ID: "m1", Name: "web", Target: "robin@web.example.com"}, {ID: "m2", Name: "media-server", Target: "robin@10.0.0.30"}}}}
	stepsAt(st.Network.Steps, at, app.StepName, app.StepHub, app.StepRouter, app.StepAddress, app.StepPassphrase, app.StepShare, app.StepRecovery)
	return st
}

// stepsAt puts s at the step at of the steps ids.
func stepsAt(s *app.NetSteps, at string, ids ...string) {
	s.At, s.Steps = at, nil
	done := true
	for _, id := range ids {
		if id == at {
			done = false
		}
		label := string(id[0]-'a'+'A') + id[1:]
		s.Steps = append(s.Steps, app.NetStep{ID: id, Label: label, Done: done})
	}
}

// textShots makes the text as large as KAKEL_SHOTS_TEXT says, 1.5 for half as
// large again.
func textShots(t *testing.T, win *Window) {
	t.Helper()
	by, err := strconv.ParseFloat(os.Getenv("KAKEL_SHOTS_TEXT"), 32)
	if err != nil {
		return
	}
	made, err := look.Of(themes.Built()[0])
	if err != nil {
		t.Fatal(err)
	}
	made.Theme = theme.ScaleText(made.Theme, float32(by))
	lastWindow.RegisterTheme(made.Theme)
	if err := lastWindow.Client().SetTheme(made.Name); err != nil {
		t.Fatal(err)
	}
	win.onStage.Use(made.Content)
}

// TestShotsNetworkSteps writes Create a network, each step and what may be said
// there, with frames of every change: a step sliding in as the one before slides
// out, and what a choice brings folding in. Then the Network page, by how its hub
// stands. Run with KAKEL_SHOTS and DISPLAY set, as TestShots is.
// KAKEL_SHOTS_LIGHT writes them in the light look, KAKEL_SHOTS_WIDE gives the
// window's width, and KAKEL_SHOTS_TEXT makes the text larger.
func TestShotsNetworkSteps(t *testing.T) {
	dir := os.Getenv("KAKEL_SHOTS")
	if dir == "" {
		t.Skip("KAKEL_SHOTS names no folder to write the screenshots to")
	}
	wide := float32(1000)
	if w, err := strconv.Atoi(os.Getenv("KAKEL_SHOTS_WIDE")); err == nil {
		wide = float32(w)
	}
	win, _, publish := windowStageOf(t, geom.Sz(wide, 1080))
	lightShots(t, win)
	textShots(t, win)
	shot := func(name string) {
		gunimtest.WritePNG(t, filepath.Join(dir, "steps-"+name+".png"), gunimtest.Pixels(t, lastWindow))
	}
	moving := func(name string) {
		for i := 1; i <= movingFrames; i += 3 {
			frames(3)
			shot(name + "-" + frameName(i))
		}
		settle()
		settle()
		shot(name)
	}
	st := stepsOf(app.StepName)
	s := st.Network.Steps
	ids := []string{app.StepName, app.StepHub, app.StepRouter, app.StepAddress, app.StepPassphrase, app.StepShare, app.StepRecovery}
	again := func() {
		n := *s
		st.Network.Steps, s = &n, &n
		publish(st)
	}
	// anew shows the steps with the draft as it is now.
	anew := func(at string) {
		s.Seq++
		stepsAt(s, at, ids...)
		again()
	}
	out := st
	out.Network = app.NetworkState{StepsWait: "Home"}
	publish(out)
	settle()
	shot("01-first-page")
	tab := win.settings.network
	publish(st)
	moving("02-name")
	stepsAt(s, app.StepHub, ids...)
	again()
	moving("03-hub")
	s.Draft.Hub = app.HubElse
	s.Draft.ElseHost, s.NameOf, s.Name = "home.example.com", "home.example.com", app.NetPhoneLine{Text: "home.example.com leads to 192.0.2.44.", Tone: "good"}
	pickHub(tab, app.HubElse)
	moving("04-hub-elsewhere")
	s.Draft.ElseHost, s.NameOf, s.Name = "", "", app.NetPhoneLine{}
	anew(app.StepHub)
	settle()
	shot("04b-hub-no-name")
	typeStep(tab, "Name, as home.example.com", "home.example.com")
	moving("04c-hub-name-typed")
	s.ToThis, s.HubHost, s.NameOf, s.NameAt, s.Draft.ElseHost = false, "home.example.com", "home.example.com", "8.8.4.4", "home.example.com"
	s.Name = app.NetPhoneLine{Text: "home.example.com leads to 8.8.4.4.", Tone: "good"}
	anew(app.StepRouter)
	moving("04d-router-hub-elsewhere")
	typeStep(tab, "Address, as 192.0.2.44", "8.8.4.4")
	moving("04e-router-same")
	s.ToThis, s.HubHost, s.NameAt, s.Draft.ElseHost = true, "", "", ""
	s.Draft.Hub, s.Laptop, s.Installed, s.Windows = app.HubThis, true, false, true
	anew(app.StepHub)
	moving("05-hub-laptop")
	s.Laptop, s.Installed = false, true

	stepsAt(s, app.StepRouter, ids...)
	again()
	moving("06-router")
	for i, w := range []struct{ name, wan string }{{"public", "192.0.2.44"}, {"private", "10.20.0.7"}, {"shared", "100.72.14.9"},
		{"ipv6", "2001:db8::44"}, {"none", "0.0.0.0"}, {"home", "10.0.0.1"}, {"wrong", "192.0.2"}} {
		typeStep(tab, "Address, as 192.0.2.44", w.wan)
		name := "07-router-" + strconv.Itoa(i) + "-" + w.name
		if w.name == "shared" {
			moving(name)
			continue
		}
		settle()
		shot(name)
	}

	s.Draft.WAN = "192.0.2.44"
	s.Draft.Host, s.NameOf, s.Name = "home.example.com", "home.example.com",
		app.NetPhoneLine{Text: "home.example.com leads to 192.0.2.44, the address your router shows.", Tone: "good"}
	anew(app.StepAddress)
	moving("08-address")
	s.Name = app.NetPhoneLine{Text: "home.example.com has no address. Check the spelling, and that the name is turned on in your router.", Tone: "bad"}
	again()
	moving("09-address-not-found")
	typeStep(tab, "Name, as home.example.com", "192.168.1.5")
	s.Draft.Host, s.NameOf = "192.168.1.5", "192.168.1.5"
	s.Name = app.NetPhoneLine{Text: "This is not an address on the internet, so nobody can come in from outside by it. You can go on, and use the network at home only.", Tone: "bad"}
	again()
	moving("09-address-private")
	s.Draft.Host, s.NameOf, s.Draft.NoName = "home.example.com", "home.example.com", true
	anew(app.StepAddress)
	settle()
	shot("10-address-no-name")
	s.Draft.NoName = false

	anew(app.StepPassphrase)
	settle()
	shot("11-passphrase")
	typeStep(tab, "Passphrase", "four small boats")
	typeStep(tab, "Passphrase again", "four small boots")
	moving("12-passphrase-wrong")
	stepsAt(s, app.StepShare, ids...)
	again()
	moving("13-share")
	s.Everything = true
	again()
	moving("13-share-everything-on")
	s.Everything = false
	again()
	moving("13-share-everything-off")
	s.PortTaken = true
	st.Network.Problem, st.Network.Form, st.Network.Problems = "Another program uses UDP port 24873 now. Close that program and choose Create again, or use another port: then change the port forward in your router too.", "create", 1
	again()
	moving("14-share-port-taken")
	s.PortTaken = false
	st.Network.Problem, st.Network.Busy = "", "Creating the network Home…"
	again()
	moving("15-share-creating")

	home := app.NetRelay{Address: "hub-3fa29c01.invalid:1", Where: "home.example.com, UDP port 24873",
		Fingerprint: "SHA256:mSpdUgWJFCZfN7RyHDwUnfZY1Sv2zgT3YPtyhmjZgjk", Reached: true, Sync: "Synced", SyncTone: "synced", Hub: app.NetHubIn, HubUDP: 24873}
	hub := &app.NetHubHere{Runs: true, Port: 24873, At: "10.0.0.20", Awake: true, Held: true, Named: true}
	in := app.NetworkState{In: true, ID: "n1", Name: "Home", Role: "admin", Admin: true, Fingerprint: "SHA256:Lp7…", KeysKept: "in the system keyring",
		Relay: home.Where, Reached: true, Relays: []app.NetRelay{home}, Hub: hub,
		// The sheet just put on paper.
		SheetAge: app.NetSheetAge{Right: true, Backup: "This computer has saved no backup file yet.", BackupOld: true},
		Devices:  []app.NetDevice{{ID: "d1", Name: "robin-desktop", Role: "admin", Fingerprint: "SHA256:8dKq1m…", This: true, Online: true}}}
	in.Sheet = &app.NetSheet{Lines: paperOf(testCode).Lines(), Text: paperOf(testCode).Text(), First: true}
	in.Steps = s
	st.Network = in
	stepsAt(s, app.StepRecovery, ids...)
	again()
	moving("16-recovery")

	st.Network.Sheet = nil
	stepsAt(s, app.StepReady, ids...)
	again()
	moving("17-ready")
	st.Network.ShareWaits = []app.NetStepMachine{{ID: "m1", Name: "web"}}
	again()
	moving("17b-ready-shared-later")
	st.Network.ShareWaits = nil
	again()
	settle()
	was := *hub
	stand := func(change func(h *app.NetHubHere)) {
		h := was
		change(&h)
		st.Network.Hub = &h
	}
	stand(func(h *app.NetHubHere) { h.Named = false })
	again()
	moving("18-ready-home-only")
	blocked := func(h *app.NetHubHere) {
		h.Blocked = true
		h.Firewall = []string{"Windows Firewall keeps kakel out. Let kakel through: Windows settings › Firewall & network protection › Allow an app through firewall."}
	}
	stand(blocked)
	again()
	moving("19-ready-blocked")

	st.Network.Steps = nil
	publish(st)
	moving("20-network-blocked")
	stand(func(h *app.NetHubHere) { h.Named = false })
	publish(st)
	moving("21-network-home-only")
	stand(func(h *app.NetHubHere) {
		h.Doubt = app.NetPhoneLine{Text: "home.example.com leads to 192.0.2.9, but your router showed 192.0.2.44. If your router shows the name's address now, the name is right.", Tone: "unsure"}
	})
	publish(st)
	moving("22-network-nobody")
	openSection(t, tab, "It didn't work")
	moving("23-network-what-to-check")
	stand(func(h *app.NetHubHere) {
		h.Away6, h.AwayBy, h.AwayAt = true, "robin-laptop", time.Now().Add(-time.Minute)
	})
	publish(st)
	moving("24-network-reached-ipv6")
	stand(func(h *app.NetHubHere) {
		h.Away, h.AwayBy, h.AwayAt = true, "robin-laptop", time.Now().Add(-time.Minute)
	})
	publish(st)
	moving("24-network-reached")
	stand(func(h *app.NetHubHere) {
		h.Away, h.AwayBy, h.AwayAt = true, "robin-laptop", time.Now().Add(-25*time.Hour)
		h.Doubt = app.NetPhoneLine{Text: "home.example.com leads to 192.0.2.9, but your computers last came in at 192.0.2.44. If your router shows the name's address now, the name is right.", Tone: "unsure"}
	})
	publish(st)
	moving("24-network-reached-doubt")

	away := *s
	away.Seq, away.Away = away.Seq+1, true
	stepsAt(&away, app.StepRouter, app.StepRouter, app.StepAddress)
	st.Network.Steps = &away
	publish(st)
	moving("25-away")

	// A network that can't be read, and then read again.
	before := st.Network
	st.Network = app.NetworkState{Unread: "The system keyring is locked.", UnreadKeyring: true}
	publish(st)
	moving("26-cant-be-read")
	st.Network.UnreadKeyring, st.Network.Form, st.Network.Problems = false, "open", 1
	st.Network.Unread, st.Network.Problem = "member.json is damaged.", "Member.json is damaged."
	publish(st)
	moving("26-cant-be-read-still")
	st.Network.Busy = "Waiting for your answer…"
	q := app.AsideQuestion(netmember.AsideLook{Dir: "x"}, "x", "/home/robin/.local/share/kakel/network-aside-20260102-030405", true)
	q.ID = 91
	st.Asks = []app.Ask{q}
	publish(st)
	moving("28-set-aside")
	st.Asks, st.Network = nil, app.NetworkState{}
	publish(st)
	moving("29-set-aside-done")
	st.Network = app.NetworkState{Kept: "The system keyring is locked.", KeptKeyring: true}
	publish(st)
	moving("30-recovery-waits")
	st.Network = app.NetworkState{}
	publish(st)
	moving("31-recovery-over")
	st.Network = app.NetworkState{Unread: "The system keyring is locked.", UnreadKeyring: true}
	publish(st)
	settle()
	before.Steps = nil
	st.Network = before
	publish(st)
	moving("27-read-again")
}
