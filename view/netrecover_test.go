package view

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/marrasen/gunim"
	"github.com/marrasen/gunim/geom"
	"github.com/marrasen/gunim/gunimtest"
	"github.com/marrasen/gunim/widget"

	"github.com/marrasen/kakel/app"
	"github.com/marrasen/kakel/network"
)

// testCode is a recovery code of no network.
const testCode = "VRKH-RY7D-4GKO-SS5C-BU3C-6NOP-4DC7-Z2GE"

// paperOf is a recovery sheet with code.
func paperOf(code string) network.Sheet {
	c, err := network.ParseRecoveryCode(code)
	if err != nil {
		panic(err)
	}
	return network.Sheet{Code: c, SheetFacts: network.SheetFacts{Name: "Home", Hosts: []string{"home.example.net"}, Port: 24873,
		Door: []byte("\x2a\x91\x07\x5c\xe3\x1f\x88\x40\xb6\xd2")}}
}

// networkStage shows Settings › Network in a window of size.
func networkStage(t *testing.T, size geom.Size) (*Window, app.State, func(app.State)) {
	t.Helper()
	win, _, publish := windowStageOf(t, size)
	st := app.State{Panes: []app.Pane{{ID: "p1", Kind: app.KindSettings, Title: "Settings"}}, Layout: boxLayout(&app.Box{Pane: "p1"}),
		Focus: "p1", SettingsTab: app.SettingsTabNetwork, SettingsAsked: 1}
	publish(st)
	settle()
	return win, st, publish
}

// textsIn are the words of the labels under n.
func textsIn(n gunim.Node) string {
	var b strings.Builder
	walkNodes(n, func(n gunim.Node) {
		if l, ok := n.(*widget.Label); ok {
			b.WriteString(l.Text + "\n")
		}
	})
	return b.String()
}

// The sheet shows all its lines, and nobody goes on before they say that it is
// on paper.
func TestTheSheetNeedsItsTick(t *testing.T) {
	win, st, publish := networkStage(t, geom.Sz(1000, 900))
	s := paperOf(testCode)
	st.Network = app.NetworkState{In: true, Name: "Home", Role: "admin", Admin: true, Code: testCode,
		Sheet: &app.NetSheet{Lines: s.Lines(), Text: s.Text(), Opens: s.Opens(), First: true}}
	publish(st)
	settle()
	tab := win.settings.network
	said := textsIn(tab.pages)
	for _, l := range s.Lines() {
		if !strings.Contains(said, l.Text) {
			t.Errorf("the sheet lacks %s: %s", l.Label, l.Text)
		}
	}
	next, tick := findButton(t, tab.pages, "Next"), findCheckbox(t, tab.pages)
	if !next.Disabled || next.Why == "" {
		t.Error("one goes on without the sheet on paper")
	}
	tick.OnChange(true, lastUI)
	if next.Disabled {
		t.Error("with the tick, one can't go on")
	}
	tick.OnChange(false, lastUI)
	if !next.Disabled {
		t.Error("the tick taken back counts still")
	}
	if _, ok := next.OnClick(lastUI).(app.NetworkCodeSaved); !ok {
		t.Error("Next doesn't say that the sheet is on paper")
	}
}

// The form asks for what the sheet typed lacks, and no more.
func TestRecoverAsksForWhatTheSheetLacks(t *testing.T) {
	win, _, _ := networkStage(t, geom.Sz(1000, 900))
	tab := win.settings.network
	tab.pick(ntRecover, lastUI)
	settle()
	var sheet *widget.TextArea
	var host gunim.Node
	walkNodes(tab.pages, func(n gunim.Node) {
		if a, ok := n.(*widget.TextArea); ok && sheet == nil {
			sheet = a
		}
		if f, ok := n.(*widget.TextField); ok && strings.HasPrefix(f.Placeholder, "Hub address") {
			host = f
		}
	})
	if sheet == nil || host == nil {
		t.Fatal("the form lacks its fields")
	}
	high := func() float64 {
		settle()
		b, _ := lastUI.Bounds(host)
		return float64(b.Size().H)
	}
	typed := func(s string) { sheet.SetText(s, lastUI); sheet.OnChange(s, lastUI) }
	if !findButton(t, tab.pages, "Next").Disabled {
		t.Error("one goes on with no sheet")
	}
	typed(testCode)
	if h := high(); h < 10 {
		t.Errorf("with the code alone, the hub's address isn't asked for: %v high", h)
	}
	if findButton(t, tab.pages, "Next").Disabled {
		t.Error("the code alone isn't enough to go on")
	}
	typed(paperOf(testCode).Text())
	if !strings.Contains(textsIn(tab.pages), "The sheet of Home.") {
		t.Error("the form doesn't say whose sheet it is")
	}
}

// A door key has no letters that check it, so one typed wrong starts a hub that
// nobody knows. While nobody comes the page shows what was typed, to check it
// against the paper, before it says that the network can't be recovered.
func TestNobodyComesSaysToCheckTheSheet(t *testing.T) {
	win, st, publish := networkStage(t, geom.Sz(1000, 900))
	seen := func() string {
		var b strings.Builder
		walkNodes(win.settings.network.pages, func(n gunim.Node) {
			l, ok := n.(*widget.Label)
			if !ok {
				return
			}
			if r, on := lastUI.Bounds(l); on && r.Size().H > 4 {
				b.WriteString(l.Text + "\n")
			}
		})
		return b.String()
	}
	st.Network.Recover = app.NetRecover{On: true, Name: "Home", Port: 24873, Door: "FKIQ-OXHD-D6EE-BNWS"}
	publish(st)
	settle()
	said := seen()
	check, none := strings.Index(said, "Check these against your sheet first"), strings.Index(said, "nobody can recover the network")
	if check < 0 || none < check || !strings.Contains(said, "24873\n") || !strings.Contains(said, "FKIQ-OXHD-D6EE-BNWS") {
		t.Errorf("while nobody comes the page says: %s", said)
	}
	st.Network.Recover.Kakels, st.Network.Recover.Ready = 1, true
	st.Network.Recover.From = []app.NetRecoverFrom{{ID: "d3", Says: "robin-cabin handed over its copy.", Done: true}}
	publish(st)
	settle()
	if h := foldOver(win.settings.network.pages, "Check these against your sheet first"); h {
		t.Error("once one came, the page says to check the sheet still")
	}
}

// foldOver reports whether the fold with the words in it is open.
func foldOver(n gunim.Node, words string) (open bool) {
	walkNodes(n, func(n gunim.Node) {
		if f, ok := n.(*widget.Fold); ok && f.Open() && strings.Contains(textsIn(f), words) {
			open = true
		}
	})
	return open
}

// What was typed before Cancel is in the form again, with the fields folded out
// that it was typed in.
func TestTheFormIsFilledAfterCancel(t *testing.T) {
	win, st, publish := networkStage(t, geom.Sz(1000, 900))
	in := app.NetworkRecover{Code: testCode, Host: "home.example.net", Port: "24873", Door: "FKIQ-OXHD-D6EE-BNWS"}
	tab := win.settings.network
	tab.pick(ntRecover, lastUI)
	settle()
	st.Network.Recover = app.NetRecover{On: true, Port: 24873}
	publish(st)
	settle()
	st.Network.Recover = app.NetRecover{Fill: in, Fills: 1}
	publish(st)
	settle()
	if tab.shown != ntRecover {
		t.Fatalf("after Cancel the page is %q", tab.shown)
	}
	have := map[string]bool{}
	walkNodes(tab.pages, func(n gunim.Node) {
		switch n := n.(type) {
		case *widget.TextArea:
			have[n.Text()] = true
		case *widget.TextField:
			have[n.Text()] = true
		}
	})
	for _, want := range []string{in.Code, in.Host, in.Port, in.Door} {
		if !have[want] {
			t.Errorf("the form lacks %q", want)
		}
	}
}

// While kakel looks for the network, or for who is in it, Cancel is there and
// works, and all else waits.
func TestCancelWorksWhileItLooks(t *testing.T) {
	win, st, publish := networkStage(t, geom.Sz(1000, 900))
	tab := win.settings.network
	tab.pick(ntRecover, lastUI)
	settle()
	high := func(b *widget.Button) float64 {
		r, _ := lastUI.Bounds(b)
		return float64(r.Size().H)
	}
	stop := findButton(t, tab.pages, "Cancel")
	if h := high(stop); h > 1 || !stop.Disabled {
		t.Errorf("with nothing to cancel, Cancel is %v high", h)
	}
	st.Network.Busy, st.Network.Recover.Stops = "Looking for your network…", true
	publish(st)
	frames(3)
	if h := high(stop); h < 1 {
		t.Error("Cancel isn't on its way in")
	}
	settle()
	if h := high(stop); h < 20 || stop.Disabled || !findButton(t, tab.pages, "Back").Disabled || !findButton(t, tab.pages, "Next").Disabled {
		t.Errorf("while it looks, Cancel is %v high", h)
	}
	if _, ok := stop.OnClick(lastUI).(app.NetworkRecoverStop); !ok {
		t.Error("Cancel doesn't stop it")
	}
	st.Network.Busy, st.Network.Recover = "", app.NetRecover{On: true, Ready: true, Name: "Home"}
	publish(st)
	settle()
	st.Network.Busy, st.Network.Recover.Stops = "Reading who is in the network…", true
	publish(st)
	settle()
	if findButton(t, tab.pages, "Cancel").Disabled || !findButton(t, tab.pages, "Next").Disabled {
		t.Error("while it reads who is in the network, Cancel doesn't work")
	}
	st.Network.Busy, st.Network.Recover.Stops = "Recovering the network…", false
	publish(st)
	settle()
	if !findButton(t, tab.pages, "Cancel").Disabled {
		t.Error("while it signs, Cancel can be clicked")
	}
}

// What has to be looked at in a row stands under its detail, in the colour of a
// warning, and not faint as that.
func TestARowsWarningIsSeen(t *testing.T) {
	p := newAskPart(1, app.AskPart{Open: true, Rows: []app.AskRow{{ID: "a", Label: "This computer", Detail: "It becomes the hub.", Warn: "Check the address."}, {ID: "b", Label: "box"}}})
	w, ok := p.rows[0].box.Below.(*widget.Label)
	if !ok || w.Text != "Check the address." || w.Color.Key() != widget.ToastWarningInk.Key() {
		t.Errorf("the warning is %+v", p.rows[0].box.Below)
	}
	if p.rows[1].box.Below != nil {
		t.Error("a row with no warning has room for one")
	}
}

// The page says that the sheet is right only when kakel knows that.
func TestTheSheetIsRightOnlyWhenKnown(t *testing.T) {
	win, st, publish := networkStage(t, geom.Sz(1000, 900))
	st.Network = app.NetworkState{In: true, ID: "n1", Name: "Home", Role: "admin", Admin: true}
	const right, unknown = "What your recovery sheet says is as your network is now.", "kakel doesn't know yet whether your recovery sheet is right."
	for _, known := range []bool{false, true, false} {
		st.Network.SheetAge.Right = known
		publish(st)
		settle()
		if said := textsIn(win.settings.network.pages); strings.Contains(said, right) != known || strings.Contains(said, unknown) == known {
			t.Errorf("known %v: the page says %s", known, said)
		}
	}
}

// TestShotsRecover writes the recovery sheet and Recover a network, as
// Settings › Network shows them, with frames of each change. Run with
// KAKEL_SHOTS and DISPLAY set, as TestShots is.
func TestShotsRecover(t *testing.T) {
	dir := os.Getenv("KAKEL_SHOTS")
	if dir == "" {
		t.Skip("KAKEL_SHOTS names no folder to write the screenshots to")
	}
	shot := func(name string) {
		gunimtest.WritePNG(t, filepath.Join(dir, "recover-"+name+".png"), gunimtest.Pixels(t, lastWindow))
	}
	moving := func(name string) {
		for i := 1; i <= movingFrames; i += 3 {
			frames(3)
			shot(name + "-" + frameName(i))
		}
		settle()
		shot(name)
	}
	win, st, publish := networkStage(t, geom.Sz(1000, 900))
	tab := win.settings.network
	tab.pick(ntRecover, lastUI)
	moving("form")
	st.Network.Recover = app.NetRecover{Fill: app.NetworkRecover{Code: testCode}, Fills: 1}
	publish(st)
	moving("form-code")
	st.Network.Recover = app.NetRecover{Fill: app.NetworkRecover{Code: paperOf(testCode).Text()}, Fills: 2}
	publish(st)
	moving("form-sheet")
	st.Network.Recover.File, st.Network.Recover.NoDialog = "kakel backup Home 2026-12-01.kakelbackup", true
	publish(st)
	moving("form-file")
	st.Network.Form, st.Network.Problem, st.Network.Problems = ntRecover, "There is no recovery code in that: check it for typing mistakes, or copy the whole sheet.", 1
	publish(st)
	moving("form-problem")
	st.Network.Form, st.Network.Problem = "", ""
	st.Network.Busy, st.Network.Recover.Stops = "Looking for your network…", true
	publish(st)
	moving("form-looks")
	st.Network.Busy, st.Network.Recover.Stops = "Stopping…", false
	publish(st)
	moving("form-stops")
	st.Network.Busy = ""
	publish(st)
	moving("form-stopped")

	r := app.NetRecover{On: true, Name: "Home", Port: 24873, Door: "FKIQ-OXHD-D6EE-BNWS", At: "192.168.1.30"}
	st.Network.Recover = r
	publish(st)
	moving("waits")
	r.Firewall = []string{"This computer's firewall doesn't let UDP port 24873 in: open it in its settings."}
	st.Network.Recover = r
	publish(st)
	moving("firewall")
	r.Firewall = nil
	r.From = []app.NetRecoverFrom{{ID: "d3", Says: "robin-cabin has come, and hands over its copy: 12 parts so far"}}
	st.Network.Recover = r
	publish(st)
	moving("comes")
	r.From[0] = app.NetRecoverFrom{ID: "d3", Says: "robin-cabin has handed over its copy", Done: true}
	r.Kakels, r.Ready = 1, true
	st.Network.Recover = r
	publish(st)
	moving("came")
	r.From = append(r.From[:1:1], app.NetRecoverFrom{ID: "file", Says: "The backup file of 1 December 18:00", Done: true})
	r.Warn = "This recovery sheet was replaced by a newer one, as a computer that called proved. Use the newest sheet."
	st.Network.Recover = r
	publish(st)
	moving("warn")
	st.Network.Form, st.Network.Problem, st.Network.Problems = ntRecover, "That backup file opens with another recovery code.", 2
	publish(st)
	moving("problem")

	st.Network.Form, st.Network.Problem = "", ""
	r.Warn, r.Through, r.Kakels = "", "the hub at home.example.net", 0
	r.From = []app.NetRecoverFrom{{ID: "at home", Says: "What runs at home.example.net gave what it has.", Done: true}}
	st.Network.Recover = r
	publish(st)
	moving("through")
	r.Through, r.Alone = "", true
	r.From = []app.NetRecoverFrom{{ID: "file", Says: "The backup file, saved on 1 December 18:00, 19 days ago. What came later isn't in it.", Done: true}}
	st.Network.Recover = r
	publish(st)
	moving("alone")
	st.Network.Recover = app.NetRecover{Fill: app.NetworkRecover{Code: testCode, Host: "home.example.net", Port: "24873", Door: "FKIQ-OXHD-D6EE-BNWS"}, Fills: 3}
	publish(st)
	moving("cancelled")
	st.Asks = []app.Ask{{ID: 9, Title: "Who stays in Home?", Yes: "Recover the network", Icon: "network", Wide: true, Stays: true, Later: app.AskPart{Open: true,
		Text: "Your recovery sheet signs this list. Ticked stays in the network, and the rest is removed. Untick each computer that is lost: whoever has it can't get in then. Untick too what a lost computer let in or added, if you don't know it.",
		Rows: []app.AskRow{
			{ID: "hub here", Head: "New in the network", Label: "This computer, as the hub", Ticked: true, Fixed: true,
				Detail: "It takes the place of the hub on robin-laptop, at home.example.net, UDP port 24873.",
				Warn:   "The network says thief.example, which isn't what your sheet says, so it isn't used. Did you move the hub there? Then Cancel, and change the address in the sheet that you typed."},
			{ID: "d1", Head: "In the network", Label: "robin-laptop, laptop or desktop", Detail: "In the network since it was made.", Ticked: true},
			{ID: "d3", Label: "robin-cabin, server", Detail: "Let in by robin-laptop on 2 December 18:00.", Ticked: true},
			{ID: "d4", Label: "a kakel with no name (QX7K2M)", Detail: "Let in by robin-laptop on 19 December 23:12.", Ticked: true}}}}}
	publish(st)
	moving("list")
	st.Asks = nil
	publish(st)
	settle()
	st.Asks = []app.Ask{{ID: 10, Title: "Your hub doesn't answer", Icon: "network", Choose: []string{"Try again", "It is gone for good"}, FirstIsSafe: true, No: "Cancel",
		Text: "The hub at home.example.net doesn't answer now. The network was read there before. Nothing has changed.\n\nOff, or cut off from the network? Turn it on, and try again.\n\n" +
			"Lost or broken, so that it won't run again? Then this computer becomes the hub, and you see who is in the network before anything is signed."}}
	publish(st)
	moving("silent")
	st.Asks = nil
	publish(st)
	settle()
	st.Asks = []app.Ask{{ID: 11, Title: "Who stays in Home?", Yes: "Recover the network", Icon: "network", Wide: true, Stays: true, Later: app.AskPart{Open: true,
		Text: "Your recovery sheet signs this list. Ticked stays in the network, and the rest is removed.\n\nHome went two ways, and this list is for both sides. One of them may be the work of a computer that was removed or stolen, so look at who removed whom.",
		Rows: []app.AskRow{
			{ID: "d1", Head: "Look at these first", Label: "robin-laptop, laptop or desktop", Detail: "In the network since it was made.", Warn: "On the other side of the network it was removed by robin-desktop on 2 December 18:00. So it isn't ticked: tick it only if you still have it."},
			{ID: "d3", Head: "Also in the network", Label: "robin-cabin, server", Detail: "Let in by robin-desktop on 2 December 18:00.", Ticked: true},
			{ID: "h1", Label: "The hub on robin-cabin", Detail: "It still runs, and stays. It has to stay ticked now: it didn't hand over the names and all else it keeps. An older kakel does that only once this computer is in the network. You can move the hub to this computer afterwards, in Settings › Network.", Ticked: true}}}}}
	publish(st)
	moving("two-ways")
	st.Asks = nil
	publish(st)
	settle()

	// Recovered: the new sheet, and then the page of the network.
	s := paperOf(testCode)
	st.Network = app.NetworkState{In: true, ID: "n1", Name: "Home", Role: "admin", Admin: true, Fingerprint: "SHA256:Lp7…",
		KeysKept: "in the system keyring", Code: testCode, Sheet: &app.NetSheet{Lines: s.Lines(), Text: s.Text(), Opens: s.Opens()},
		Devices: []app.NetDevice{{ID: "d1", Name: "robin-laptop", Role: "admin", Fingerprint: "SHA256:Lp7xQ2…", This: true, Online: true},
			{ID: "d3", Name: "robin-cabin", Role: "server", Fingerprint: "SHA256:8dKq1m…", Online: true}}}
	publish(st)
	moving("new-sheet")
	tick := findCheckbox(t, tab.pages)
	tick.SetChecked(true, lastUI)
	tick.OnChange(true, lastUI)
	moving("on-paper")
	st.Network.Code, st.Network.Sheet = "", nil
	st.Network.SheetAge = app.NetSheetAge{Backup: "This computer has saved no backup file yet.", BackupOld: true}
	publish(st)
	moving("member")
	st.Network.SheetAge.Right = true
	publish(st)
	moving("member-right")
	st.Network.SheetAge = app.NetSheetAge{Old: "Your recovery sheet is old: the hub's address has changed.",
		Backup: "The last backup file was saved today at 15:00. What came later isn't in it."}
	publish(st)
	moving("old-sheet")
	again := findButton(t, tab.pages, "Make a new sheet…")
	again.OnClick(lastUI)
	moving("again")
	st.Network.Form, st.Network.Problem, st.Network.Problems = "sheet", "That sheet was replaced: use the newest one. Its code is another than the network's now.", 3
	publish(st)
	moving("again-refused")
	st.Network.Form, st.Network.Problem = "", ""
	st.Network.Code, st.Network.Sheet = testCode, &app.NetSheet{Lines: s.Lines(), Text: s.Text(), Opens: s.Opens(), Again: true}
	publish(st)
	moving("again-sheet")
}
