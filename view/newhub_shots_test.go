package view

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/marrasen/gunim/geom"
	"github.com/marrasen/gunim/gunimtest"

	"github.com/marrasen/kakel/app"
)

// TestShotsNewHub writes a new hub as Settings › Network shows it, with
// frames of each change: the Hub section of a hub elsewhere, which goes
// out of reach; the page that makes this computer the hub, as a kakel is
// heard from, as the old hub won't give its place up and as a sheet is
// refused; the new recovery sheet; and the
// question on another computer, its No, and Yes. Run with KAKEL_SHOTS and
// DISPLAY set, as TestShots is.
func TestShotsNewHub(t *testing.T) {
	dir := os.Getenv("KAKEL_SHOTS")
	if dir == "" {
		t.Skip("KAKEL_SHOTS names no folder to write the screenshots to")
	}
	shot := func(name string) {
		gunimtest.WritePNG(t, filepath.Join(dir, "newhub-"+name+".png"), gunimtest.Pixels(t, lastWindow))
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
	lightShots(t, win)
	st := app.State{Panes: []app.Pane{{ID: "p1", Kind: app.KindSettings, Title: "Settings"}}, Layout: boxLayout(&app.Box{Pane: "p1"}),
		Focus: "p1", SettingsTab: app.SettingsTabNetwork, SettingsAsked: 1}
	home := app.NetRelay{Address: "hub-3fa29c01.invalid:1", Where: "home.example.net, UDP port 24873",
		Fingerprint: "SHA256:mSpdUgWJFCZfN7RyHDwUnfZY1Sv2zgT3YPtyhmjZgjk", Reached: true, Sync: "Synced", SyncTone: "synced",
		Hub: app.NetHubIn, HubUDP: 24873}
	st.Network = app.NetworkState{In: true, ID: "n1", Name: "Home", Role: "admin", Admin: true, Fingerprint: "SHA256:Lp7…",
		KeysKept: "in the system keyring", Relay: home.Where, Reached: true, Relays: []app.NetRelay{home}, Sync: "Synced", SyncTone: "synced",
		HubElse: &app.NetHubElse{Name: "robin-desktop", Reached: true},
		Devices: []app.NetDevice{{ID: "d1", Name: "robin-laptop", Role: "admin", Fingerprint: "SHA256:Lp7xQ2…", This: true, Online: true},
			{ID: "d2", Name: "robin-desktop", Role: "admin", Fingerprint: "SHA256:8dKq1m…", Online: true}}}
	publish(st)
	settle()
	shot("elsewhere")

	// The desktop dies.
	home.Reached = false
	st.Network.Relays, st.Network.Reached = []app.NetRelay{home}, false
	st.Network.HubElse = &app.NetHubElse{Name: "robin-desktop"}
	publish(st)
	moving("lost")

	st.Network.NewHub = &app.NetNewHub{Old: "robin-desktop", Port: 24873, At: "192.168.1.30", Missing: []string{"robin-cabin", "robin-office"},
		Since: "18:40", Phones: true}
	publish(st)
	moving("page")
	st.Network.NewHub = &app.NetNewHub{Old: "robin-desktop", Port: 24873, At: "192.168.1.30", Heard: []string{"robin-cabin"},
		Missing: []string{"robin-office"}, Since: "18:40", Phones: true}
	publish(st)
	moving("heard")
	// The old hub answers but won't give its place up: the sheet takes it.
	st.Network.NewHub.Anyway = true
	publish(st)
	moving("anyway")
	st.Network.NewHub.Anyway = false
	publish(st)
	settle()
	// The old hub's name leads elsewhere: the page asks for this place's
	// address, and then says so.
	st.Network.NewHub.Home, st.Network.NewHub.AskWAN = "home.example.net", true
	publish(st)
	moving("ask-wan")
	st.Network.NewHub.WAN, st.Network.NewHub.AskWAN = "198.51.100.20", false
	st.Network.NewHub.WANSays = app.NetPhoneLine{Text: "The router here is at 198.51.100.20.", Tone: "good"}
	st.Network.NewHub.Elsewhere = "home.example.net leads to 203.0.113.10, and the router here has 198.51.100.20: this computer is in another place than the old hub. Your computers look for the hub at home.example.net: give them the new name, as Settings › Network says once this one is the hub."
	publish(st)
	moving("elsewhere-says")
	st.Network.NewHub.Home, st.Network.NewHub.Elsewhere, st.Network.NewHub.WAN, st.Network.NewHub.WANSays = "", "", "", app.NetPhoneLine{}
	publish(st)
	moving("elsewhere-gone")
	st.Network.Form, st.Network.Problem, st.Network.Problems = "newhub", "There is no recovery code in that: copy the whole sheet, or type its code.", 1
	publish(st)
	moving("refused")
	st.Network.Busy, st.Network.Problem, st.Network.Form = "Making this computer the hub…", "", ""
	publish(st)
	moving("busy")

	code := testCode
	st.Network.Busy, st.Network.NewHub, st.Network.HubElse = "", nil, nil
	st.Network.Code = code
	st.Network.Hub = &app.NetHubHere{Runs: true, Port: 24873, At: "192.168.1.30", Awake: true, Held: true, Named: true}
	st.Network.Sheet = &app.NetSheet{Lines: paperOf(code).Lines(), Text: paperOf(code).Text(),
		Old: "robin-desktop", OldDevice: "d2", Phones: "pixel (codes on this kakel)",
		Elsewhere: "This computer is in another place than robin-desktop was: give your other computers the hub's new name."}
	publish(st)
	moving("sheet")
	st.Network.Sheet.OldDevice = ""
	publish(st)
	moving("sheet-removed")
	st.Network.Code, st.Network.Sheet = "", nil
	publish(st)
	moving("is-hub")
	st.Network.Hub.Moved = &app.NetHubMoved{Name: "office.example.net", Old: "home.example.net",
		Laptops: []string{"robin-cabin"}, Servers: []string{"media-server"}}
	publish(st)
	moving("moved")
	st.Network.Hub.Moved = nil
	publish(st)
	moving("moved-gone")

	// On the other laptop, without the sheet.
	st.Network.Hub, st.Network.HubElse = nil, &app.NetHubElse{Name: "robin-desktop"}
	publish(st)
	settle()
	q := &app.NetHubAsk{Question: "robin-laptop says it is Home's new hub. Did you do this?", Hash: "aa"}
	st.Network.HubAsk = q
	publish(st)
	moving("asks")
	st.Network.HubAsk, st.Network.HubNo = nil, q
	publish(st)
	moving("no")
	st.Network.HubNo, st.Network.HubElse = nil, &app.NetHubElse{Name: "robin-laptop", Reached: true}
	publish(st)
	moving("yes")

	// The network went two ways: the sheet settles it, a wrong one is
	// refused, and then it is one again. Used once, the sheet can't.
	st.Network.Split = &app.NetSplit{Heals: true,
		Says: "This computer and robin-desktop each changed the network without knowing of the other, so your computers are on two sides now. Neither side sees what the other changes. The other side removed robin-cabin.",
		Does: "Your recovery sheet settles it: use it on a computer of the side to keep. What the other side changed is undone."}
	publish(st)
	moving("split")
	st.Network.Form, st.Network.Problem, st.Network.Problems = "split", "There is no recovery code in that: copy the whole sheet, or type its code.", 2
	publish(st)
	moving("split-refused")
	st.Network.Form, st.Network.Problem = "", ""
	st.Network.Split = &app.NetSplit{Says: st.Network.Split.Says,
		Does: "The recovery sheet can't settle it, as it was used on one side since. Pick the side to keep. Have each computer of the other side leave the network, and join again with a new invite."}
	publish(st)
	moving("split-no-sheet")
	st.Network.Split = nil
	publish(st)
	moving("split-over")

	// The question about a hub's key for phones, and Remove on a hub that
	// doesn't answer, which asks for the code.
	ask := func(name string, a app.Ask) {
		a.ID, a.Icon, a.Wide = uint64(len(name)), "network", true
		st.Asks = []app.Ask{a}
		publish(st)
		moving(name)
		st.Asks = nil
		publish(st)
		moving(name + "-gone")
	}
	ask("stays", app.Ask{Title: "A hub of Home changed", Yes: "Yes, I did", No: "No", Careful: true,
		Text: "Something else is to be said of robin-desktop as a hub of Home, as its key for phones. Did you do this?\n\n" +
			"If you didn't, say No: somebody may have one of your computers, and wants to cut the others off. This computer then keeps to the old hub.",
		Facts: []app.AskFact{{Label: "Hub", Name: home.Where}, {Label: "Signed by", Name: "robin-laptop"}}})
	ask("take-off", app.Ask{Title: "Take robin-desktop off as a hub?", Yes: "Remove", No: "Keep it",
		Text: "Your computers reach each other through the other hubs then. It doesn't answer, so it can't say yes to this itself. " +
			"Only the code on your recovery sheet takes it off then, so that nobody does it with a computer of yours they took. Nobody is asked anything, and you get a new sheet.",
		Stays: true, Later: app.AskPart{Open: true, Text: "A new sheet replaces it, shown once.", Prompt: "Recovery sheet"}})
	// The old hub answers, and turns the move down (#577, 18).
	ask("anyway-ask", app.Ask{Title: "Take over from robin-desktop anyway?", Yes: "Take over anyway", Careful: true,
		Text: "robin-desktop answers, but turned the move down: the hub at home said no.\n\n" +
			"If it was stolen or broken into, your recovery sheet can take its place all the same. " +
			"kakel also takes it off the network, unless you tick it again in the list that follows.\n\n" +
			"If it is healthy after all, your network may go two ways for a while. Computers that haven't heard of the new hub keep to the old one. " +
			"At home, they find the new hub within 10 minutes. " +
			"Away, they find it once the hub's name leads here, or once you type this computer's address on them, with The hub's new address… in Settings › Network. " +
			"Your phones need new codes."})
}
