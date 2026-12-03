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
	if err := s.PutAgentHost("Cursor"); err != nil {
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
	if err := s.PutAgentHost("Codex"); err != nil {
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

// The agent share is edited as any share, saved on its first edit, and
// stays: it is turned off, never removed.
func TestTheAgentShareIsEditedAndStays(t *testing.T) {
	s, _ := loadBody(t, `{"version": 1}`)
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
	if err := s.RemoveShare(AgentID); err == nil {
		t.Fatal("the agent share was removed")
	}
}

// As kakel starts, the panes the agent was given go, as their ids name
// others in a new run, and so does its code. Nothing is said: the agent
// share never starts on.
func TestStartSharesTakesTheAgentsPanesQuietly(t *testing.T) {
	s, _ := loadBody(t, `{"version": 1}`)
	if err := s.EditShare(AgentID, func(sh *Share) {
		sh.What.Items = []ShareItem{{Kind: ItemPane, ID: "p1", Agent: &AgentMay{}}}
	}); err != nil {
		t.Fatal(err)
	}
	off, err := s.StartShares()
	if err != nil {
		t.Fatal(err)
	}
	if len(off) != 0 {
		t.Fatalf("starting turned off %v", off)
	}
	got := s.AgentShare()
	if len(got.What.Items) != 0 || got.PicksLost {
		t.Fatalf("after starting the agent share gives %+v, picks lost %v", got.What.Items, got.PicksLost)
	}
}
