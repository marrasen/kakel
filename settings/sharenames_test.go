package settings

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/marrasen/kakel/internal/jsoncheck"
)

// beta28Stored is as much of the file as v0.12.2-beta.28 reads that
// made-up names touch: its shares, whose Share is this build's, as no
// field of it changed since. Anything else at the top is kept aside.
type beta28Stored struct {
	Version int     `json:"version"`
	Shares  []Share `json:"shares,omitempty"`
}

// beta28Read reads raw as beta.28 does: what it does not know at the
// top kept aside, and anything unknown inside a share an error.
func beta28Read(t *testing.T, raw []byte) beta28Stored {
	t.Helper()
	var file beta28Stored
	known, _, err := jsoncheck.SplitUnknown(raw, &file)
	if err != nil {
		t.Fatal(err)
	}
	dec := json.NewDecoder(bytes.NewReader(known))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&file); err != nil {
		t.Fatalf("beta.28 cannot read the file: %v", err)
	}
	return file
}

// A share made with no name is saved as Share 1, which beta.28 reads
// and shows as it is, with which names were made up in a table of
// their own at the top.
func TestBeta28ReadsAMadeUpName(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.json")
	s, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	sh, err := s.AddShare("", "")
	if err != nil {
		t.Fatal(err)
	}
	if err := s.FreezeShareName(sh.ID); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	old := beta28Read(t, raw)
	i := shareAt(old.Shares, sh.ID)
	if i < 0 || old.Shares[i].Name != "Share 1" {
		t.Fatalf("beta.28 reads the shares %+v", old.Shares)
	}
	if !strings.Contains(string(raw), `"shareNames"`) {
		t.Errorf("no table of made-up names in\n%s", raw)
	}
	if made, frozen := s.ShareNameMade(sh.ID); !made || !frozen {
		t.Errorf("the name is made %v, frozen %v", made, frozen)
	}
}

// A share renamed by beta.28 has a typed name: this build reads it as
// typed, and never makes up another.
func TestANameAnOlderKakelGaveIsTyped(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.json")
	s, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	sh, err := s.AddShare("", "")
	if err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	// What beta.28 writes back: the share renamed, the table kept.
	raw = bytes.Replace(raw, []byte(`"name": "Share 1"`), []byte(`"name": "Pairing"`), 1)
	if err := os.WriteFile(path, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	again, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if made, _ := again.ShareNameMade(sh.ID); made {
		t.Error("the name beta.28 gave is taken as made up")
	}
	if err := again.PutMadeShareNames(map[string]string{sh.ID: "Everything"}); err != nil {
		t.Fatal(err)
	}
	if got, _ := again.Share(sh.ID); got.Name != "Pairing" {
		t.Errorf("the typed name became %q", got.Name)
	}
}

// An older kakel's agent shares, Share with Agent and a number, have
// made-up names; one the user renamed keeps its name.
func TestOldAgentShareNamesAreMadeUp(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.json")
	raw := `{
  "version": 1,
  "shares": [
    {"id": "agent", "name": "Share with Agent", "where": {"here": true}, "who": {}, "what": {}, "may": {}},
    {"id": "s1", "name": "Share with Agent 2", "where": {"here": true}, "who": {}, "what": {}, "may": {}},
    {"id": "s2", "name": "Share with Agent for builds", "where": {"here": true}, "who": {}, "what": {}, "may": {}},
    {"id": "s3", "name": "Share with Agent 3", "where": {}, "who": {}, "what": {}, "may": {}}
  ]
}
`
	if err := os.WriteFile(path, []byte(raw), 0o600); err != nil {
		t.Fatal(err)
	}
	s, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	for id, want := range map[string]bool{"agent": true, "s1": true, "s2": false, "s3": false} {
		if made, _ := s.ShareNameMade(id); made != want {
			t.Errorf("share %s made up: %v, want %v", id, made, want)
		}
	}
	if err := s.PutMadeShareNames(map[string]string{"agent": "Agent", "s1": "Agent 2", "s2": "Agent 3"}); err != nil {
		t.Fatal(err)
	}
	for id, want := range map[string]string{"agent": "Agent", "s1": "Agent 2", "s2": "Share with Agent for builds"} {
		if sh, _ := s.Share(id); sh.Name != want {
			t.Errorf("share %s is %q, want %q", id, sh.Name, want)
		}
	}
}

// A share removed takes its line in the table with it, so a share given
// its id after is named afresh.
func TestARemovedSharesMadeNameGoes(t *testing.T) {
	s, err := Load(filepath.Join(t.TempDir(), "settings.json"))
	if err != nil {
		t.Fatal(err)
	}
	sh, err := s.AddShare("", "")
	if err != nil {
		t.Fatal(err)
	}
	if err := s.FreezeShareName(sh.ID); err != nil {
		t.Fatal(err)
	}
	if err := s.RemoveShare(sh.ID); err != nil {
		t.Fatal(err)
	}
	again, err := s.AddShare("", "")
	if err != nil {
		t.Fatal(err)
	}
	if again.ID != sh.ID {
		t.Skipf("the id was not given again: %s, then %s", sh.ID, again.ID)
	}
	if made, frozen := s.ShareNameMade(again.ID); !made || frozen {
		t.Errorf("the new share's name is made %v, frozen %v", made, frozen)
	}
}

// beta.28 gives a removed share's id to the next share it makes. A new
// share there typed as the old one's made-up name is not taken as made
// up: the table's line was for the share removed. A share beta.28 left
// alone keeps its made-up name, and so does one this build changed.
func TestATableLineIsForItsOwnShare(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.json")
	s, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	one, err := s.AddShare("", "")
	if err != nil {
		t.Fatal(err)
	}
	two, err := s.AddShare("", "")
	if err != nil {
		t.Fatal(err)
	}
	if err := s.EditShare(two.ID, func(sh *Share) { sh.What = ShareWhat{Everything: true} }); err != nil {
		t.Fatal(err)
	}
	if again, err := Load(path); err != nil {
		t.Fatal(err)
	} else if made, _ := again.ShareNameMade(two.ID); !made {
		t.Fatal("a share this build changed lost its made-up name on reading")
	}

	// beta.28: the second share removed, and a new one made with its
	// id, the name typed as the old one's.
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var file beta28Stored
	known, rest, err := jsoncheck.SplitUnknown(raw, &file)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(known, &file); err != nil {
		t.Fatal(err)
	}
	i := shareAt(file.Shares, two.ID)
	file.Shares[i] = Share{ID: two.ID, Name: "Share 2", Who: ShareWho{Links: true, Ask: true}}
	out, err := json.MarshalIndent(file, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	if out, err = jsoncheck.AppendUnknown(out, rest); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, out, 0o600); err != nil {
		t.Fatal(err)
	}

	again, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if made, _ := again.ShareNameMade(two.ID); made {
		t.Error("a new share on a reused id is taken as made up")
	}
	if made, _ := again.ShareNameMade(one.ID); !made {
		t.Error("the share beta.28 left alone lost its made-up name")
	}
}
