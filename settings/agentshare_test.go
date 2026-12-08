package settings

import (
	"encoding/json"
	"os"
	"slices"
	"testing"
)

// A kakel that never shared with an agent has the agent share all the
// same, on this computer, giving nothing, with no agent picked.
func TestTheAgentShareIsThereBeforeItIsSaved(t *testing.T) {
	s, err := Load(at(t))
	if err != nil {
		t.Fatal(err)
	}
	got := s.AgentShare()
	if got.ID != AgentID || got.Name != AgentName || !got.Where.Here || got.Where.OnPort || got.Where.OnRelay {
		t.Fatalf("the agent share is %+v", got)
	}
	if len(got.What.Items) != 0 || got.On {
		t.Fatalf("a new agent share gives %+v, on %v", got.What.Items, got.On)
	}
	if _, ok := s.AgentHost(); ok {
		t.Fatal("a new kakel has an agent picked")
	}
}

// The agent an older kakel picked becomes the agent share's, and an
// older kakel reading the file after still finds it where it kept it.
// Its remembered tick boxes are left in the file for it, and no pane
// starts with them.
func TestTheAgentPickedMovesIntoTheAgentShare(t *testing.T) {
	s, path := loadBody(t, `{"version": 1, "agentHost": "Codex", "agentMay": {"restart": true, "openMore": true}}`)
	if got := s.AgentShare(); got.Agent == nil || got.Agent.Host != "Codex" {
		t.Fatalf("the agent share's agent is %+v", got.Agent)
	}
	if name, ok := s.AgentHost(); !ok || name != "Codex" {
		t.Fatalf("the agent picked is %q (%v)", name, ok)
	}
	if err := s.PutAgentHost(AgentID, "Cursor"); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var older struct {
		AgentHost *string         `json:"agentHost"`
		AgentMay  json.RawMessage `json:"agentMay"`
	}
	if err := json.Unmarshal(raw, &older); err != nil {
		t.Fatal(err)
	}
	if older.AgentHost == nil || *older.AgentHost != "Cursor" {
		t.Errorf("an older kakel reads the agent as %v:\n%s", older.AgentHost, raw)
	}
	if len(older.AgentMay) == 0 {
		t.Errorf("the older kakel's tick boxes were lost:\n%s", raw)
	}
	again, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if got := again.AgentShare(); got.Agent == nil || got.Agent.Host != "Cursor" {
		t.Fatalf("read back, the agent share's agent is %+v", got.Agent)
	}
}

// An older kakel that picks another agent after the move is heard: the
// newer choice wins, as with remote access's fields.
func TestAnOlderKakelPickingAnotherAgentIsHeard(t *testing.T) {
	s, path := loadBody(t, `{"version": 1, "agentHost": "Codex"}`)
	if err := s.PutAgentHost(AgentID, "Codex"); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var file map[string]any
	if err := json.Unmarshal(raw, &file); err != nil {
		t.Fatal(err)
	}
	file["agentHost"] = "Cursor"
	raw, _ = json.Marshal(file)
	if err := os.WriteFile(path, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	again, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if name, _ := again.AgentHost(); name != "Cursor" {
		t.Fatalf("after an older kakel picked Cursor, the agent is %q", name)
	}
}

// The agent share is edited as any share, and Remove Share takes it
// away for good: an edit after does not make it again.
func TestTheAgentShareIsEditedAndRemoved(t *testing.T) {
	s, _ := loadBody(t, `{"version": 1}`)
	if _, err := s.AddAgentShare(); err != nil {
		t.Fatal(err)
	}
	may := AgentMay{OpenMore: true}
	if err := s.EditShare(AgentID, func(sh *Share) {
		sh.What.Items = append(sh.What.Items, ShareItem{Kind: ItemPane, ID: "p3", Agent: &may})
	}); err != nil {
		t.Fatal(err)
	}
	got := s.AgentShare()
	if len(got.What.Items) != 1 || got.What.Items[0].Agent == nil || *got.What.Items[0].Agent != may {
		t.Fatalf("the agent share gives %+v", got.What.Items)
	}
	// What is handed out is a copy.
	got.What.Items[0].Agent.Restart = true
	if again := s.AgentShare(); again.What.Items[0].Agent.Restart {
		t.Fatal("changing a copy changed the share kept")
	}
	if !slices.ContainsFunc(s.Shares(), func(sh Share) bool { return sh.ID == AgentID }) {
		t.Fatal("the agent share is not among the shares once saved")
	}
	if err := s.RemoveShare(AgentID); err != nil {
		t.Fatal(err)
	}
	if err := s.EditShare(AgentID, func(sh *Share) { sh.Name = "back" }); err == nil {
		t.Fatal("an edit made the removed agent share again")
	}
	if len(s.AgentShares()) != 0 {
		t.Fatalf("after removing it, the agent shares are %+v", s.AgentShares())
	}
}

// Share with Agent makes a new agent share each time: the first is the
// id an older kakel knows, the next have ids and made-up names of their
// own, each for the agent picked.
func TestEachAgentShareIsNew(t *testing.T) {
	s, _ := loadBody(t, `{"version": 1, "agentHost": "Codex"}`)
	// The older kakel's agent made the first agent share already.
	if all := s.AgentShares(); len(all) != 1 || all[0].ID != AgentID {
		t.Fatalf("the agent shares are %+v", all)
	}
	second, err := s.AddAgentShare()
	if err != nil {
		t.Fatal(err)
	}
	third, err := s.AddAgentShare()
	if err != nil {
		t.Fatal(err)
	}
	if second.ID == AgentID || second.ID == third.ID || !second.Where.Here || !third.ForAgent() {
		t.Fatalf("the new agent shares are %+v and %+v", second, third)
	}
	// Names made up, each its own: the first, the older kakel's, is
	// made up too, and kakel's app names them all after their panes.
	if second.Name != AgentShareName || third.Name != AgentShareName+" 2" {
		t.Fatalf("the new agent shares are called %q and %q", second.Name, third.Name)
	}
	for _, id := range []string{AgentID, second.ID, third.ID} {
		if made, frozen := s.ShareNameMade(id); !made || frozen {
			t.Fatalf("agent share %s's name is made %v, frozen %v", id, made, frozen)
		}
	}
	if second.Agent == nil || second.Agent.Host != "Codex" {
		t.Fatalf("a new agent share is for %+v", second.Agent)
	}
	if all := s.AgentShares(); len(all) != 3 || all[0].ID != AgentID {
		t.Fatalf("the agent shares are %+v", all)
	}
	// Each keeps its own agent.
	if err := s.PutAgentHost(second.ID, "Cursor"); err != nil {
		t.Fatal(err)
	}
	if name, _ := s.AgentHostOf(second.ID); name != "Cursor" {
		t.Fatalf("the second share is for %q", name)
	}
	if name, _ := s.AgentHostOf(AgentID); name != "Codex" {
		t.Fatalf("the first share is for %q", name)
	}
	// With the first removed, the next new one takes its id again.
	if err := s.RemoveShare(AgentID); err != nil {
		t.Fatal(err)
	}
	again, err := s.AddAgentShare()
	if err != nil {
		t.Fatal(err)
	}
	if again.ID != AgentID || again.Name != AgentShareName+" 3" {
		t.Fatalf("made after the first was removed: %+v", again)
	}
}

// An agent share saved by an older kakel, under the one id it knew, is
// the first agent share, with the panes and boxes it kept.
func TestAnOlderAgentShareIsTheFirst(t *testing.T) {
	s, _ := loadBody(t, `{"version": 1, "shares": [{"id": "agent", "name": "Share with Agent", "where": {"here": true}, "who": {}, "what": {"items": [{"kind": "pane", "id": "p2", "agent": {"openMore": true}}]}, "may": {}}]}`)
	all := s.AgentShares()
	if len(all) != 1 || all[0].ID != AgentID || len(all[0].What.Items) != 1 || !all[0].What.Items[0].Agent.OpenMore {
		t.Fatalf("the agent shares read are %+v", all)
	}
}

// As kakel starts, the panes each agent share was given are kept,
// marked Gone as any share's, each with what it allows, to be found
// again. Nothing is said, every agent share keeps its On, and a share an
// older build marked as having lost picks is marked so no more.
func TestStartSharesKeepsTheAgentsPanes(t *testing.T) {
	s, _ := loadBody(t, `{"version": 1}`)
	first, err := s.AddAgentShare()
	if err != nil {
		t.Fatal(err)
	}
	second, err := s.AddAgentShare()
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{first.ID, second.ID} {
		if err := s.EditShare(id, func(sh *Share) {
			sh.What.Items = []ShareItem{{Kind: ItemPane, ID: "p1", Layout: "l1", Slot: "slot-" + id, Agent: &AgentMay{OpenMore: id == first.ID}}}
			sh.On = id == first.ID
		}); err != nil {
			t.Fatal(err)
		}
	}
	third, err := s.AddAgentShare()
	if err != nil {
		t.Fatal(err)
	}
	if err := s.EditShare(third.ID, func(sh *Share) { sh.PicksLost = true }); err != nil {
		t.Fatal(err)
	}
	if err := s.StartShares(); err != nil {
		t.Fatal(err)
	}
	for _, got := range s.AgentShares() {
		if got.PicksLost || got.On != (got.ID == first.ID) {
			t.Fatalf("after starting %s has picks lost %v, on %v", got.ID, got.PicksLost, got.On)
		}
		if got.ID == third.ID {
			if len(got.What.Items) != 0 {
				t.Fatalf("after starting %s gives %+v", got.ID, got.What.Items)
			}
			continue
		}
		items := got.What.Items
		if len(items) != 1 || !items[0].Gone || items[0].Slot != "slot-"+got.ID || items[0].Agent == nil || items[0].Agent.OpenMore != (got.ID == first.ID) {
			t.Fatalf("after starting %s gives %+v", got.ID, items)
		}
	}
}
