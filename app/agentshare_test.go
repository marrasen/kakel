package app

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/marrasen/gunim"
	"github.com/marrasen/gunim/driver"
	"github.com/marrasen/gunim/geom"
	"github.com/marrasen/gunim/gunimtest"

	"github.com/marrasen/kakel/settings"
)

// agentShareApp is agentApp with settings of its own, kept in a file
// that says what an older kakel last ticked for an agent: everything.
func agentShareApp(t *testing.T) (*app, string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "settings.json")
	old := `{"version": 1, "agentHost": "Codex", "agentMay": {"restart": true, "openMore": true, "readOnly": true, "readBack": true}}`
	if err := os.WriteFile(path, []byte(old), 0o600); err != nil {
		t.Fatal(err)
	}
	s, err := settings.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	a, _ := agentApp(t)
	// agentApp shared its pane before the settings were there: start
	// again with them.
	if err := a.stopSharing(); err != nil {
		t.Fatal(err)
	}
	a.settings = s
	a.showShare()
	return a, a.st.Panes[0].ID
}

// A pane ticked for the agent starts Read only, with every other box
// off, whatever was ticked for another pane or an older share.
func TestATickedPaneStartsReadOnly(t *testing.T) {
	a, pane := agentShareApp(t)
	start := settings.AgentMay{ReadOnly: true}
	a.handle(SharePane{Pane: pane})
	if len(a.st.Share.Panes) != 1 || a.st.Share.Panes[0].May != start {
		t.Fatalf("ticked, the pane allows %+v", a.st.Share.Panes)
	}
	if got := a.settings.AgentShare().What.Items; len(got) != 1 || *got[0].Agent != start {
		t.Fatalf("ticked, the pane is saved as %+v", got)
	}
	a.handle(SetAgentMay{Pane: pane, May: settings.AgentMay{OpenMore: true}})
	a.handle(UnsharePane{Pane: pane})
	a.handle(SharePane{Pane: pane})
	if a.st.Share.Panes[0].May != start {
		t.Fatalf("ticked again, the pane allows %+v", a.st.Share.Panes[0].May)
	}
}

// Only the switch turns the share off: with its last pane unticked, or
// closed, it stays on and its code still works.
func TestOnlyTheSwitchTurnsTheAgentShareOff(t *testing.T) {
	a, pane := agentShareApp(t)
	a.handle(SharePane{Pane: pane})
	code := a.st.Share.Code
	a.handle(UnsharePane{Pane: pane})
	if a.st.Share.Code != code || a.agents.server == nil {
		t.Fatalf("with its last pane unticked, the share is %+v", a.st.Share)
	}
	_, sh := dial(t, a, code)
	if len(sh.Panes) != 0 {
		t.Fatalf("the code reaches %+v", sh.Panes)
	}
	a.handle(SharePane{Pane: pane})
	a.remove(pane)
	if a.st.Share.Code != code || a.agents.server == nil {
		t.Fatalf("with its last pane closed, the share is %+v", a.st.Share)
	}
	if got := a.whatIsOpen(); !slices.Contains(got, settings.AgentName) {
		t.Fatalf("on with no pane, closing kakel asks about %v", got)
	}
}

// The agent share is saved as the panes are ticked, each with what it
// allows, and the agent picked before is its agent.
func TestTheAgentShareIsSavedAsPanesAreTicked(t *testing.T) {
	a, pane := agentShareApp(t)
	if a.st.Share.Host != "Codex" {
		t.Fatalf("the agent picked before is %q", a.st.Share.Host)
	}
	a.handle(SharePane{Pane: pane})
	may := settings.AgentMay{ReadBack: true}
	a.handle(SetAgentMay{Pane: pane, May: may})
	sh := a.settings.AgentShare()
	if !sh.Where.Here || len(sh.What.Items) != 1 {
		t.Fatalf("the agent share saved is %+v", sh)
	}
	if it := sh.What.Items[0]; it.Kind != settings.ItemPane || it.ID != pane || it.Agent == nil || *it.Agent != may {
		t.Fatalf("the pane saved is %+v", it)
	}
	a.handle(UnsharePane{Pane: pane})
	if got := a.settings.AgentShare().What.Items; len(got) != 0 {
		t.Fatalf("taken out, the share still gives %+v", got)
	}
}

// The agent share's switch makes a code with no pane ticked yet, and
// turning it off takes every pane back.
func TestTheAgentShareTurnsOnAndOff(t *testing.T) {
	a, pane := agentShareApp(t)
	a.handle(TurnShare{ID: settings.AgentID, On: true})
	if a.st.Share.Code == "" || len(a.st.Share.Panes) != 0 {
		t.Fatalf("turned on, the share is %+v", a.st.Share)
	}
	code := a.st.Share.Code
	a.handle(SharePane{Pane: pane})
	if a.st.Share.Code != code {
		t.Fatal("ticking a pane made a new code")
	}
	a.handle(TurnShare{ID: settings.AgentID, On: false})
	if a.st.Share.Code != "" || len(a.st.Share.Panes) != 0 || a.agents.server != nil {
		t.Fatalf("turned off, the share is %+v", a.st.Share)
	}
	if got := a.settings.AgentShare().What.Items; len(got) != 0 {
		t.Fatalf("turned off, the share still gives %+v", got)
	}
}

// The agent's page is offered the terminals of every window, grouped by
// the window they are in.
func TestTheAgentIsOfferedEveryWindowsTerminals(t *testing.T) {
	a, pane := agentShareApp(t)
	if err := a.open("", Placement{}); err != nil {
		t.Fatal(err)
	}
	other := a.st.Panes[len(a.st.Panes)-1].ID
	a.openWindow = func(_ *gunim.Window, _ geom.Point, s geom.Size, _ *driver.Placement) (gunim.Client, *gunim.Window, error) {
		return gunimtest.New(t, s, nil).Client(), nil, nil
	}
	wins := len(a.liveWins())
	a.handle(PaneToNewWindow{Pane: other})
	waitFor(t, a, "the pane's window", func() bool { return len(a.liveWins()) == wins+1 })
	offer := a.agentOffer()
	if len(offer) != 2 {
		t.Fatalf("the agent is offered %d windows: %+v", len(offer), offer)
	}
	for i, want := range []string{pane, other} {
		if !slices.ContainsFunc(offer[i].Panes, func(p AgentOffer) bool { return p.ID == want && p.Cannot == "" }) {
			t.Fatalf("window %d offers %+v, want %s", i, offer[i].Panes, want)
		}
		if offer[i].Title == "" {
			t.Fatalf("window %d has no title", i)
		}
	}
}

// A pane through another kakel may be ticked while that kakel lets this
// one type there, and not while it lets it only watch.
func TestAPaneYouMayOnlyWatchCannotBeTicked(t *testing.T) {
	if why := cannotTick(KindTerminal, false); why != "" {
		t.Fatalf("a pane you may type in cannot be ticked: %q", why)
	}
	if why := cannotTick(KindTerminal, true); why == "" {
		t.Fatal("a pane you may only watch can be ticked")
	}
	if why := cannotTick(KindFileManager, false); why == "" {
		t.Fatal("a file manager can be ticked")
	}
}
