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
		Sheet: &app.NetSheet{Lines: s.Lines(), Text: s.Text(), First: true}}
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
	st.Network.Recover = app.NetRecover{Sheet: testCode, Fills: 1}
	publish(st)
	moving("form-code")
	st.Network.Recover = app.NetRecover{Sheet: paperOf(testCode).Text(), Fills: 2}
	publish(st)
	moving("form-sheet")
	st.Network.Recover.File, st.Network.Recover.NoDialog = "kakel backup Home 2026-12-01.kakelbackup", true
	publish(st)
	moving("form-file")
	st.Network.Form, st.Network.Problem, st.Network.Problems = ntRecover, "There is no recovery code in that: check it for typing mistakes, or copy the whole sheet.", 1
	publish(st)
	moving("form-problem")

	st.Network.Form, st.Network.Problem = "", ""
	r := app.NetRecover{On: true, Name: "Home", Port: 24873, At: "192.168.1.30"}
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
	r.Warn = "A computer that called says that this sheet was replaced by a newer one. Look for the newer sheet."
	st.Network.Recover = r
	publish(st)
	moving("warn")
	st.Network.Form, st.Network.Problem, st.Network.Problems = ntRecover, "That backup file opens with another recovery code.", 2
	publish(st)
	moving("problem")

	// Recovered: the new sheet, and then the page of the network.
	s := paperOf(testCode)
	st.Network = app.NetworkState{In: true, ID: "n1", Name: "Home", Role: "admin", Admin: true, Fingerprint: "SHA256:Lp7…",
		KeysKept: "in the system keyring", Code: testCode, Sheet: &app.NetSheet{Lines: s.Lines(), Text: s.Text()},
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
	st.Network.Code, st.Network.Sheet = testCode, &app.NetSheet{Lines: s.Lines(), Text: s.Text(), Again: true}
	publish(st)
	moving("again-sheet")
}
