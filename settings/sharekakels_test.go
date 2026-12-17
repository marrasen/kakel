package settings

import (
	"encoding/json"
	"os"
	"slices"
	"testing"
)

// The kakels an agent share is ticked for are kept apart from the share,
// so an older kakel reads the file, and go when the share is not the one
// they were ticked for any more.
func TestTheKakelsOfAnAgentShareAreKeptApart(t *testing.T) {
	path := at(t)
	s, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	sh, err := s.AddAgentShare()
	if err != nil {
		t.Fatal(err)
	}
	if err := s.EditShare(sh.ID, func(sh *Share) { sh.Kakels, sh.KakelsFor = []string{"nas", "mini"}, "c1" }); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := olderRead(raw); err != nil {
		t.Fatalf("an older build cannot read the file: %v", err)
	}
	beta28Shares(t, raw)
	again, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	got, _ := again.Share(sh.ID)
	if !slices.Equal(got.Kakels, []string{"nas", "mini"}) || got.KakelsFor != "c1" {
		t.Fatalf("read back, it is ticked for %v", got.Kakels)
	}
	// A copy handed out is the caller's.
	got.Kakels[0] = "other"
	if got, _ := again.Share(sh.ID); got.Kakels[0] != "nas" {
		t.Error("a copy of the share changed the share")
	}
	// Renamed and turned on, it is the same share.
	if err := again.EditShare(sh.ID, func(sh *Share) { sh.On = true }); err != nil {
		t.Fatal(err)
	}
	if _, err := again.RenameShare(sh.ID, "Builds", ""); err != nil {
		t.Fatal(err)
	}
	if again, err = Load(path); err != nil {
		t.Fatal(err)
	}
	if got, _ := again.Share(sh.ID); len(got.Kakels) != 2 {
		t.Errorf("renamed and on, it is ticked for %v", got.Kakels)
	}

	// As an older kakel would, the share changed and the table kept.
	if raw, err = os.ReadFile(path); err != nil {
		t.Fatal(err)
	}
	var top map[string]json.RawMessage
	if err := json.Unmarshal(raw, &top); err != nil {
		t.Fatal(err)
	}
	var shares []map[string]any
	if err := json.Unmarshal(top["shares"], &shares); err != nil {
		t.Fatal(err)
	}
	for _, x := range shares {
		if x["id"] == sh.ID {
			x["may"] = map[string]any{"type": true}
		}
	}
	if top["shares"], err = json.Marshal(shares); err != nil {
		t.Fatal(err)
	}
	if raw, err = json.Marshal(top); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	if again, err = Load(path); err != nil {
		t.Fatal(err)
	}
	if got, _ := again.Share(sh.ID); len(got.Kakels) != 0 {
		t.Errorf("changed by an older kakel, it is still ticked for %v", got.Kakels)
	}
}
