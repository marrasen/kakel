package app

import (
	"strings"
	"testing"
	"time"

	"github.com/marrasen/gunim/geom"
	"github.com/marrasen/gunim/gunimtest"
	"github.com/marrasen/gunim/install"
)

// What the second look at a window opened from afar found (#577).

// A notice with buttons, as "kakel 1.2 is ready" with Restart Now, or the
// recovery sheet's, posted while kakel is in the tray waits for the next
// window shown (ownwindows.go addWindowHow). With a hidden window open it
// doesn't: postIn counts the hidden window as a window open
// (len(a.liveWins()) == 0 is false), so the notice is posted into the
// window in front, which is the one closed into the tray, and the window
// the user opens later never shows it. updated likewise leaves out the
// tray's own word that an update is ready, for the same count.
func TestANoticeThatAsksWaitsBesideAHiddenWindow(t *testing.T) {
	a, n, _, _ := trayOnly(t)
	openedFromAfar(a, "far")
	waitFor(t, a, "the hidden window", func() bool { a.settle(); return len(a.hiddenWins()) == 1 })
	a.lastToast = time.Time{}
	n.said = nil
	a.staged = install.Release{Version: "9.9.9"}
	a.updateWins = &fakeUpdateWindows{}
	exe := executable
	executable = func() (string, error) { return "/nonexistent/kakel", nil }
	t.Cleanup(func() { executable = exe })
	a.updated(a.staged)
	told := false
	for _, s := range n.said {
		told = told || strings.HasPrefix(s, "kakel 9.9.9 is ready")
	}
	if !told {
		t.Errorf("the tray didn't say the update is ready, with no window shown: it said %q", n.said)
	}
	a.toTray(func() {})
	waitFor(t, a, "a window shown", func() bool { return len(a.shownWins()) == 1 })
	shown := a.shownWins()[0]
	for _, no := range a.st.Notices {
		if no.Key == "update" && no.win == shown.id {
			return
		}
	}
	t.Errorf("the window opened from the tray never shows the update's notice with Restart Now")
}

// The windows shown here say nothing of what is in a hidden window
// (farwindows.go): All Panes and Machines say only "Hidden pane". The list
// of windows to pick from in Share, and the agent's page, still show its
// panes by their titles, which a program sets from what it does there.
func TestShareAndTheAgentsPageNameNothingInAHiddenWindow(t *testing.T) {
	a, one, _ := twoWindowApp(t)
	a.front(one)
	a.settings = mustSettings(t)
	a.addPane(Pane{ID: "t9", Title: "vim payroll.txt", Kind: KindTerminal}, nil, Placement{})
	hideIn(t, a, "t9")
	a.showSharing()
	for _, w := range a.st.Sharing.Windows {
		if strings.Contains(w.Title, "payroll") {
			t.Errorf("Share calls a window %q", w.Title)
		}
		for _, p := range w.Panes {
			if strings.Contains(p.Title, "payroll") {
				t.Errorf("Share lists a pane %q", p.Title)
			}
		}
	}
	for _, w := range a.agentOffer() {
		if strings.Contains(w.Title, "payroll") {
			t.Errorf("the agent's page calls a window %q", w.Title)
		}
		for _, p := range w.Panes {
			if strings.Contains(p.Title, "payroll") {
				t.Errorf("the agent's page lists a pane %q", p.Title)
			}
		}
	}
}

// An agent asking for a password on a pane in a hidden window could be
// answered before by the user at the kakel that opened it: what they type
// there comes on a lane, and a return after it answers the ask
// (ui/term laneSecret), as it does for a pane in a window shown. Now the
// ask is refused, and the agent is told to "ask them in your own words":
// for a password, that is to ask for it in the conversation, which
// ask_for_secret is there to keep it out of.
func TestTheFarUserAnswersAnAgentsAskInAHiddenPane(t *testing.T) {
	a, code := agentApp(t)
	c, sh := dial(t, a, code)
	pane := a.st.Panes[0].ID
	other := a.addWindow(gunimtest.New(t, geom.Sz(400, 300), nil).Client(), nil)
	a.front(other)
	hideIn(t, a, pane)
	term := a.terminal(pane)
	lane := term.Lane()
	t.Cleanup(lane.Close)
	go func() {
		for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
			if term.AskedForASecret() {
				lane.Type([]byte("hunter2\r"))
				return
			}
		}
	}()
	var typed bool
	var err error
	asAgent(t, a, func() { typed, err = c.Secret(sh.Panes[0].ID, "the sudo password", 10*time.Second) })
	if err != nil {
		if strings.Contains(err.Error(), "own words") {
			t.Fatalf("the agent is told to ask for a password in its own words: %v", err)
		}
		t.Fatalf("refused where the user at the far kakel answered before: %v", err)
	}
	if !typed {
		t.Fatal("typed at the far kakel, the ask isn't answered")
	}
}

// The Window Log, which a window shown here opens, is to say only which
// kakel opened a window here (USAGE.md). A pane of the hidden window that
// closes is logged by the title its program gave it there.
func TestTheWindowLogNamesNothingInAHiddenWindow(t *testing.T) {
	said := logged(t)
	a, one, _ := twoWindowApp(t)
	a.front(one)
	a.addPane(Pane{ID: "t9", Title: "sh", Kind: KindTerminal}, nil, Placement{})
	hideIn(t, a, "t9")
	a.setPane("t9", func(p *Pane) { p.Title = "vim payroll.txt" })
	a.remove("t9")
	if strings.Contains(said.String(), "payroll") {
		t.Fatalf("the Window Log says:\n%s", said.String())
	}
}
