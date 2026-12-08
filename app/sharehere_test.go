package app

import (
	"slices"
	"testing"

	"github.com/marrasen/kakel/settings"
)

// This computer makes a share one for an agent: off, reached here only,
// its terminal pane picked for the agent, read only, and its windows let
// go; leaving it makes it one for people again, on a port, its pane
// still picked and the agent's run gone.
func TestThisComputerMakesAShareAnAgentsAndBack(t *testing.T) {
	a, _ := shareApp(t)
	a.handle(AddShare{Name: "Pairing"})
	shares := a.settings.Shares()
	id := shares[len(shares)-1].ID
	pane := a.st.Panes[0].ID
	win, _ := a.paneWin(pane)
	port := 0
	a.handle(EditShare{ID: id, Edit: func(sh *settings.Share) {
		sh.Where = settings.ShareWhere{OnPort: true, Port: &port}
		sh.Who = settings.ShareWho{AllPeople: true}
		sh.What.Items = []settings.ShareItem{{Kind: settings.ItemWindow, ID: itoa(win)}, {Kind: settings.ItemPane, ID: pane}}
	}})
	a.handle(TurnShare{ID: id, On: true})
	if a.shares.runs[id] == nil {
		t.Fatalf("the share did not start: notices %+v", a.st.Notices)
	}

	a.handle(SetShareHere{ID: id, Here: true})
	sh, _ := a.settings.Share(id)
	if !sh.ForAgent() || sh.On || sh.Where.OnPort || sh.Where.OnRelay {
		t.Fatalf("after This computer the share is %+v", sh)
	}
	if a.shares.runs[id] != nil {
		t.Error("the share still serves people after This computer")
	}
	if len(sh.What.Items) != 1 || sh.What.Items[0].Kind != settings.ItemPane || sh.What.Items[0].ID != pane ||
		sh.What.Items[0].Agent == nil || !sh.What.Items[0].Agent.ReadOnly {
		t.Errorf("the agent share gives %+v, want the one pane, read only", sh.What.Items)
	}
	if _, ok := a.st.AgentShare(id); !ok {
		t.Error("the state has no agent share by the share's id")
	}
	a.handle(TurnShare{ID: id, On: true})
	if ag, _ := a.st.AgentShare(id); !ag.On || ag.Code == "" {
		t.Fatalf("the agent share did not come on with a code: %+v", ag)
	}

	a.handle(SetShareHere{ID: id, Port: true})
	sh, _ = a.settings.Share(id)
	if sh.ForAgent() || sh.On || !sh.Where.OnPort || sh.Agent != nil {
		t.Fatalf("after A port here the share is %+v", sh)
	}
	if len(sh.What.Items) != 1 || sh.What.Items[0].ID != pane || sh.What.Items[0].Agent != nil {
		t.Errorf("the share gives %+v, want the one pane, with no agent's options", sh.What.Items)
	}
	if sh.Who.Links {
		t.Errorf("who may come in is %+v, want no one-time links with no relay", sh.Who)
	}
	if a.agents.shares[id] != nil {
		t.Error("the agent's run of the share is still kept")
	}
	if _, ok := a.st.AgentShare(id); ok {
		t.Error("the state still has an agent share by the share's id")
	}
}

// The first agent share stays one, and remote access is never an
// agent's.
func TestThisComputerKeepsTheFirstAgentShareAndRemoteAccess(t *testing.T) {
	a, _ := shareApp(t)
	a.handle(NewAgentShare{})
	if _, ok := a.settings.Share(settings.AgentID); !ok {
		t.Fatal("no first agent share")
	}
	a.handle(SetShareHere{ID: settings.AgentID, Relay: true})
	if sh, _ := a.settings.Share(settings.AgentID); !sh.ForAgent() {
		t.Error("the first agent share left this computer")
	}
	a.handle(SetShareHere{ID: settings.EverythingID, Here: true})
	if sh, ok := a.settings.Share(settings.EverythingID); ok && sh.ForAgent() {
		t.Error("remote access became an agent's")
	}
}

// An off share of panes only becomes an agent's without losing a pick:
// its terminal pane goes to the agent, and its pick of a layout's pane
// not open since kakel restarted stays, Gone, for the agent, read only.
// A Files pane is what it lets go, and the page is told so before it
// asks. Made a share for people again, it still gives both panes.
func TestThisComputerKeepsPicksThatComeBack(t *testing.T) {
	a, _ := shareApp(t)
	a.handle(AddShare{Name: "Pairing"})
	shares := a.settings.Shares()
	id := shares[len(shares)-1].ID
	pane := a.st.Panes[0].ID
	lasting := settings.ShareItem{Kind: settings.ItemPane, ID: "p98", Layout: "L1", Slot: "s", Title: "make test", Gone: true}
	port := 0
	a.handle(EditShare{ID: id, Edit: func(sh *settings.Share) {
		sh.Where = settings.ShareWhere{OnPort: true, Port: &port}
		sh.Who = settings.ShareWho{AllPeople: true}
		sh.What.Items = []settings.ShareItem{{Kind: settings.ItemPane, ID: pane}, lasting}
	}})
	if loses := a.agentLoses(mustShare(t, a, id)); len(loses) != 0 {
		t.Fatalf("with a terminal and a lasting pick, it would let go of %q, want nothing", loses)
	}

	a.handle(SetShareHere{ID: id, Here: true})
	sh := mustShare(t, a, id)
	if !sh.ForAgent() {
		t.Fatalf("not an agent's: %+v", sh)
	}
	var live, gone *settings.ShareItem
	for i, it := range sh.What.Items {
		switch {
		case it.ID == pane && !it.Gone:
			live = &sh.What.Items[i]
		case it.Gone && it.Layout == "L1" && it.Slot == "s":
			gone = &sh.What.Items[i]
		}
	}
	if live == nil || gone == nil || len(sh.What.Items) != 2 {
		t.Fatalf("the agent share gives %+v, want the open pane and the lasting pick", sh.What.Items)
	}
	if gone.Agent == nil || *gone.Agent != startMay {
		t.Errorf("the lasting pick allows %+v, want read only", gone.Agent)
	}

	a.handle(SetShareHere{ID: id, Port: true})
	sh = mustShare(t, a, id)
	if sh.ForAgent() || len(sh.What.Items) != 2 {
		t.Fatalf("for people again the share gives %+v, want both panes", sh.What.Items)
	}
	for _, it := range sh.What.Items {
		if it.Agent != nil {
			t.Errorf("for people again, %+v keeps the agent's options", it)
		}
	}

	// A Files pane is let go, and named first.
	a.st.Panes = append(a.st.Panes, Pane{ID: "f1", Kind: KindFileManager, Title: "Downloads"})
	a.handle(EditShare{ID: id, Edit: func(sh *settings.Share) {
		sh.What.Items = append(sh.What.Items, settings.ShareItem{Kind: settings.ItemPane, ID: "f1"})
	}})
	loses := a.agentLoses(mustShare(t, a, id))
	if len(loses) != 1 || loses[0] != `the pane "Downloads", which is not a terminal` {
		t.Fatalf("with a Files pane it would let go of %q", loses)
	}
	i := slices.IndexFunc(a.st.Sharing.Shares, func(s ShareState) bool { return s.ID == id })
	if i < 0 || !slices.Equal(a.st.Sharing.Shares[i].AgentLoses, loses) {
		t.Fatalf("the state's share says it loses %+v, want %q", a.st.Sharing.Shares, loses)
	}
}

// mustShare is the saved share with id.
func mustShare(t *testing.T, a *app, id string) settings.Share {
	t.Helper()
	sh, ok := a.settings.Share(id)
	if !ok {
		t.Fatalf("no share %q", id)
	}
	return sh
}
