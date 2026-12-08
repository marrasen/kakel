package app

import (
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
