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

	"github.com/marrasen/kakel/agent"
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
	a.dropAgents()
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
	if len(a.firstAgent().Panes) != 1 || a.firstAgent().Panes[0].May != start {
		t.Fatalf("ticked, the pane allows %+v", a.firstAgent().Panes)
	}
	if got := a.settings.AgentShare().What.Items; len(got) != 1 || *got[0].Agent != start {
		t.Fatalf("ticked, the pane is saved as %+v", got)
	}
	a.handle(SetAgentMay{Pane: pane, May: settings.AgentMay{OpenMore: true}})
	a.handle(UnsharePane{Pane: pane})
	a.handle(SharePane{Pane: pane})
	if a.firstAgent().Panes[0].May != start {
		t.Fatalf("ticked again, the pane allows %+v", a.firstAgent().Panes[0].May)
	}
}

// Only the switch turns the share off: with its last pane unticked, or
// closed, it stays on and its code still works.
func TestOnlyTheSwitchTurnsTheAgentShareOff(t *testing.T) {
	a, pane := agentShareApp(t)
	a.handle(SharePane{Pane: pane})
	code := a.firstAgent().Code
	a.handle(UnsharePane{Pane: pane})
	if a.firstAgent().Code != code || a.agents.server == nil {
		t.Fatalf("with its last pane unticked, the share is %+v", a.firstAgent())
	}
	_, sh := dial(t, a, code)
	if len(sh.Panes) != 0 {
		t.Fatalf("the code reaches %+v", sh.Panes)
	}
	a.handle(SharePane{Pane: pane})
	a.remove(pane)
	if a.firstAgent().Code != code || a.agents.server == nil {
		t.Fatalf("with its last pane closed, the share is %+v", a.firstAgent())
	}
	if got := a.whatIsOpen(); !slices.Contains(got, settings.AgentName) {
		t.Fatalf("on with no pane, closing kakel asks about %v", got)
	}
}

// The agent share is saved as the panes are ticked, each with what it
// allows, and the agent picked before is its agent.
func TestTheAgentShareIsSavedAsPanesAreTicked(t *testing.T) {
	a, pane := agentShareApp(t)
	if a.firstAgent().Host != "Codex" {
		t.Fatalf("the agent picked before is %q", a.firstAgent().Host)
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

// The agent share's switch makes a code with no pane ticked yet. Off
// is a pause: the agent in it is put out and its code lets nobody in,
// and on again the same code reaches the same panes, each allowing what
// it did. Nothing ticked is lost, here or in the settings.
func TestOffIsAPauseForTheAgentShare(t *testing.T) {
	a, pane := agentShareApp(t)
	a.handle(TurnShare{ID: settings.AgentID, On: true})
	if got := a.firstAgent(); got.Code == "" || !got.On || len(got.Panes) != 0 {
		t.Fatalf("turned on, the share is %+v", got)
	}
	code := a.firstAgent().Code
	a.handle(SharePane{Pane: pane})
	if a.firstAgent().Code != code {
		t.Fatal("ticking a pane made a new code")
	}
	may := settings.AgentMay{OpenMore: true, ReadBack: true}
	a.handle(SetAgentMay{Pane: pane, May: may})
	c, sh := dial(t, a, code)
	waitFor(t, a, "the agent at work", func() bool { return a.firstAgent().Working == 1 })

	a.handle(TurnShare{ID: settings.AgentID, On: false})
	got := a.firstAgent()
	if got.On || got.Code != code || len(got.Panes) != 1 || got.Panes[0].Pane != pane || got.Panes[0].May != may {
		t.Fatalf("turned off, the share is %+v", got)
	}
	if items := a.settings.AgentShare().What.Items; len(items) != 1 || items[0].ID != pane || *items[0].Agent != may {
		t.Fatalf("turned off, the share saved gives %+v", items)
	}
	// The agent in it is put out, and its code lets nobody new in.
	var err error
	asAgent(t, a, func() { _, err = c.Read(sh.Panes[0].ID, 0) })
	if err == nil {
		t.Fatal("the agent read a pane of a share turned off")
	}
	asAgent(t, a, func() {
		var again *agent.Client
		if again, err = agent.Dial(code); err == nil {
			_, err = again.Use(code)
			_ = again.Close()
		}
	})
	if err == nil {
		t.Fatal("the code of a share turned off let an agent in")
	}
	if got := a.whatIsOpen(); slices.Contains(got, settings.AgentName) {
		t.Fatalf("with the share off, closing kakel asks about %v", got)
	}

	a.handle(TurnShare{ID: settings.AgentID, On: true})
	got = a.firstAgent()
	if !got.On || got.Code != code || len(got.Panes) != 1 || got.Panes[0].May != may {
		t.Fatalf("on again, the share is %+v", got)
	}
	c2, back := dial(t, a, code)
	if len(back.Panes) != 1 || !back.Panes[0].May.OpenMore || !back.Panes[0].May.ReadBack || back.Panes[0].May.ReadOnly {
		t.Fatalf("on again, the code reaches %+v", back.Panes)
	}
	asAgent(t, a, func() { _, err = c2.Read(back.Panes[0].ID, 0) })
	if err != nil {
		t.Fatalf("on again, the agent could not read its pane: %v", err)
	}
}

// Only New Code changes an agent share's code: the old one lets nobody
// in after, the agent it let in is put out, and the panes stay.
func TestOnlyNewCodeChangesTheAgentCode(t *testing.T) {
	a, pane := agentShareApp(t)
	a.handle(SharePane{Pane: pane})
	old := a.firstAgent().Code
	c, sh := dial(t, a, old)
	a.handle(UnsharePane{Pane: pane})
	a.handle(SharePane{Pane: pane})
	if a.firstAgent().Code != old {
		t.Fatal("ticking a pane again changed the code")
	}
	a.handle(NewShareCode{ID: settings.AgentID})
	now := a.firstAgent()
	if now.Code == "" || now.Code == old || !now.On || len(now.Panes) != 1 {
		t.Fatalf("after New Code, the share is %+v", now)
	}
	var err error
	asAgent(t, a, func() { _, err = c.Read(sh.Panes[0].ID, 0) })
	if err == nil {
		t.Fatal("the agent let in by the old code still reads")
	}
	asAgent(t, a, func() {
		var again *agent.Client
		if again, err = agent.Dial(old); err == nil {
			_, err = again.Use(old)
			_ = again.Close()
		}
	})
	if err == nil {
		t.Fatal("the old code still lets an agent in")
	}
	if _, back := dial(t, a, now.Code); len(back.Panes) != 1 {
		t.Fatalf("the new code reaches %+v", back.Panes)
	}
}

// Share with Agent makes a new agent share each time, each with its own
// panes, options and code. One share's code reaches only its own
// panes, and turning one off leaves the other on.
func TestEachAgentShareHasItsOwnPanesAndCode(t *testing.T) {
	a, first := agentShareApp(t)
	if err := a.open("", Placement{}); err != nil {
		t.Fatal(err)
	}
	second := a.st.Panes[1].ID
	// The older kakel's agent made the first agent share as the settings
	// were read; it is off.
	a.handle(NewAgentShare{Pane: first})
	a.handle(NewAgentShare{Pane: second})
	if len(a.st.Agents) != 3 || a.st.Agents[0].ID != settings.AgentID || a.st.Agents[0].On {
		t.Fatalf("two presses made %+v", a.st.Agents)
	}
	one, two := a.st.Agents[1], a.st.Agents[2]
	if one.ID == two.ID || one.Code == "" || two.Code == "" || one.Code == two.Code || !one.On || !two.On {
		t.Fatalf("the two agent shares are %+v and %+v", one, two)
	}
	if len(one.Panes) != 1 || one.Panes[0].Pane != first || len(two.Panes) != 1 || two.Panes[0].Pane != second {
		t.Fatalf("the shares hold %+v and %+v", one.Panes, two.Panes)
	}
	// Options are each share's own, the same pane in both too.
	a.handle(SharePane{Share: two.ID, Pane: first})
	a.handle(SetAgentMay{Share: two.ID, Pane: first, May: settings.AgentMay{OpenMore: true}})
	one, _ = a.st.AgentShare(one.ID)
	if one.Panes[0].May != startMay {
		t.Fatalf("an option set in the second share changed the first: %+v", one.Panes)
	}
	for _, sh := range a.settings.AgentShares() {
		want := 1
		switch sh.ID {
		case two.ID:
			want = 2
		case settings.AgentID:
			want = 0
		}
		if len(sh.What.Items) != want {
			t.Fatalf("share %s is saved with %+v", sh.ID, sh.What.Items)
		}
	}
	c1, sh1 := dial(t, a, one.Code)
	_, sh2 := dial(t, a, two.Code)
	if len(sh1.Panes) != 1 || len(sh2.Panes) != 2 || sh1.ID == sh2.ID {
		t.Fatalf("the first code reaches %+v, the second %+v", sh1, sh2)
	}
	// The first code's agent cannot reach a pane of the second share.
	var err error
	asAgent(t, a, func() { _, err = c1.Read(sh2.Panes[0].ID, 0) })
	if err == nil {
		t.Fatal("the first share's agent read a pane of the second")
	}
	// Off, the first lets nobody in; the second is still on.
	a.handle(TurnShare{ID: one.ID, On: false})
	if _, back := dial(t, a, two.Code); len(back.Panes) != 2 {
		t.Fatalf("with the first off, the second reaches %+v", back.Panes)
	}
	if !a.st.AgentOn(first) || !a.st.AgentOn(second) {
		t.Fatal("panes of a share still on show as not worked in")
	}
	// Both show as rows of the Sharing pane, the first off.
	a.showServing()
	var rows []ShareState
	for _, sh := range a.st.Sharing.Shares {
		if sh.ForAgent() {
			rows = append(rows, sh)
		}
	}
	if len(rows) != 3 || rows[1].ID != one.ID || rows[1].Live || !rows[2].Live {
		t.Fatalf("the Sharing pane's agent rows are %+v", rows)
	}
}

// Remove Share throws an agent share away: its code stops working and
// it is gone from the settings and the pane.
func TestRemoveShareThrowsAnAgentShareAway(t *testing.T) {
	a, pane := agentShareApp(t)
	a.handle(NewAgentShare{Pane: pane})
	sh := a.st.Agents[len(a.st.Agents)-1]
	if sh.ID == settings.AgentID || !sh.On {
		t.Fatalf("the new agent share is %+v", sh)
	}
	a.handle(RemoveShare{ID: sh.ID})
	if _, ok := a.st.AgentShare(sh.ID); ok || len(a.settings.AgentShares()) != 1 {
		t.Fatalf("removed, the agent shares are %+v, saved %+v", a.st.Agents, a.settings.AgentShares())
	}
	if a.agents.server != nil {
		t.Fatal("with no agent share left, kakel still listens for agents")
	}
	if a.terminal(pane) == nil || a.st.AgentOn(pane) {
		t.Fatal("removing the share left its pane marked or closed it")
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
