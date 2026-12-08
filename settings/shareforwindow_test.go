package settings

import (
	"encoding/json"
	"os"
	"strings"
	"testing"
)

// A share Share This Window… made is marked apart from the share, at the
// top level, so a file with the mark still loads in v0.12.2-beta.28. This
// build reads the mark back; a share an older kakel changed, or removed
// and made anew on the same ID, comes back unmarked.
func TestTheWindowShareMarkIsKeptApart(t *testing.T) {
	path := at(t)
	s, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	marked, err := s.AddShare("", "")
	if err != nil {
		t.Fatal(err)
	}
	other, err := s.AddShare("Pairing", "")
	if err != nil {
		t.Fatal(err)
	}
	window := func(sh *Share) {
		sh.Who = ShareWho{Links: true, Ask: true}
		sh.What.Items = []ShareItem{{Kind: ItemWindow, ID: "3", Grows: true}}
	}
	if err := s.EditShare(marked.ID, func(sh *Share) { window(sh); sh.ForWindow = true }); err != nil {
		t.Fatal(err)
	}
	if err := s.EditShare(other.ID, window); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), `"shareForWindow"`) {
		t.Fatalf("the mark is not kept apart:\n%s", raw)
	}
	beta28Shares(t, raw)
	if _, err := olderRead(raw); err != nil {
		t.Fatalf("an older build cannot read the file: %v", err)
	}

	again, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if sh, _ := again.Share(marked.ID); !sh.ForWindow {
		t.Fatal("read back, the window share lost its mark")
	}
	if sh, _ := again.Share(other.ID); sh.ForWindow {
		t.Fatal("read back, the share set up by hand is marked")
	}

	// As an older kakel would: the marked share changed in the file,
	// with the code on, and the mark kept as it was.
	var top map[string]json.RawMessage
	if err := json.Unmarshal(raw, &top); err != nil {
		t.Fatal(err)
	}
	var shares []map[string]any
	if err := json.Unmarshal(top["shares"], &shares); err != nil {
		t.Fatal(err)
	}
	for _, sh := range shares {
		if sh["id"] == marked.ID {
			sh["who"].(map[string]any)["code"] = true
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
	changed, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if sh, _ := changed.Share(marked.ID); sh.ForWindow || !sh.Who.Code {
		t.Fatalf("changed by an older kakel, the share is %+v", sh)
	}
}
