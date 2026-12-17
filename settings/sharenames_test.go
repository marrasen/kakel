package settings

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"slices"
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
// share there typed as the old one's made-up name, with settings other
// than the old one's, is not taken as made up: the table's line was for
// the share removed. One with the same settings is, as the file cannot
// tell the two apart (see sharenames.go). A share beta.28 left alone
// keeps its made-up name, and so does one this build changed.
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

// fieldPaths are the fields of t and of the types inside it, by path,
// with their JSON tags: ID id, Where.OnPort onPort,omitempty and on.
func fieldPaths(t reflect.Type, at string, out *[]string) {
	for t.Kind() == reflect.Pointer || t.Kind() == reflect.Slice {
		t = t.Elem()
	}
	if t.Kind() != reflect.Struct {
		return
	}
	for i := range t.NumField() {
		f := t.Field(i)
		path := at + f.Name
		*out = append(*out, path+" "+f.Tag.Get("json"))
		fieldPaths(f.Type, path+".", out)
	}
}

// The stamp is made of a fixed list of fields, so a field added to a
// share later does not quietly turn every made-up name typed. A field
// added to Share is left out of the stamp: say so below. One added
// inside a type the stamp is made of changes every stamp unless it is
// omitempty and empty for every share in the files already written;
// check that before saying so below, or add a migration.
func TestTheStampIsMadeOfFixedFields(t *testing.T) {
	var got []string
	fieldPaths(reflect.TypeFor[Share](), "", &got)
	want := []string{
		"ID id",
		"Name name",
		"Where where",
		"Where.OnPort onPort,omitempty",
		"Where.Port port,omitempty",
		"Where.Reach reach,omitempty",
		"Where.OnRelay onRelay,omitempty",
		"Where.Relay relay,omitempty",
		"Where.RelayVia relayVia,omitempty",
		"Where.Here here,omitempty",
		"Who who",
		"Who.AllPeople allPeople,omitempty",
		"Who.People people,omitempty",
		"Who.Links links,omitempty",
		"Who.Code code,omitempty",
		"Who.Ask ask,omitempty",
		"Who.Lasting -",
		"What what",
		"What.Everything everything,omitempty",
		"What.Items items,omitempty",
		"What.Items.Kind kind",
		"What.Items.ID id,omitempty",
		"What.Items.Machine machine,omitempty",
		"What.Items.Path path,omitempty",
		"What.Items.Grows grows,omitempty",
		"What.Items.May may,omitempty",
		"What.Items.May.Type type,omitempty",
		"What.Items.May.Files files,omitempty",
		"What.Items.May.Shells shells,omitempty",
		"What.Items.May.Tunnels tunnels,omitempty",
		"What.Items.Agent agent,omitempty",
		"What.Items.Agent.Restart restart,omitempty",
		"What.Items.Agent.OpenMore openMore,omitempty",
		"What.Items.Agent.ReadOnly readOnly,omitempty",
		"What.Items.Agent.ReadBack readBack,omitempty",
		"What.Items.Layout -",
		"What.Items.Slot -",
		"What.Items.Title -",
		"What.Items.Gone -",
		"May may",
		"May.Type type,omitempty",
		"May.Files files,omitempty",
		"May.Shells shells,omitempty",
		"May.Tunnels tunnels,omitempty",
		"SizeBy sizeBy,omitempty",
		"AwayMinutes awayMinutes,omitempty",
		"Agent agent,omitempty",
		"Agent.Host host,omitempty",
		"On on,omitempty",
		"PicksLost picksLost,omitempty",
		"ForWindow -",
		"Kakels -",
		"KakelsFor -",
	}
	if !slices.Equal(got, want) {
		t.Errorf("Share's fields changed: check shareStamp (see stamped), then list them here.\ngot  %q\nwant %q", got, want)
	}
	var in []string
	fieldPaths(reflect.TypeFor[stamped](), "", &in)
	for _, f := range in {
		if !slices.Contains(got, f) {
			t.Errorf("stamped has %s, which Share has not", f)
		}
	}

	// The stamp of a share as it is now, so a change to how it is made
	// shows here before it turns every name in every file typed.
	port := 2222
	sh := Share{
		ID: "s2", Name: "Share 2", On: true, PicksLost: true,
		Where: ShareWhere{OnPort: true, Port: &port, Reach: ReachAnywhere},
		Who:   ShareWho{Links: true, Ask: true},
		What:  ShareWhat{Items: []ShareItem{{Kind: ItemWindow, ID: "3"}}},
		May:   ShareMay{Type: true, Files: FilesLook},
	}
	if got, want := shareStamp(sh), "5552232424f5"; got != want {
		t.Errorf("the stamp is %q, want %q", got, want)
	}
	plain := sh
	plain.Name, plain.On, plain.PicksLost = "", false, false
	if shareStamp(plain) != shareStamp(sh) {
		t.Error("the name, on or picks lost changed the stamp")
	}
}

// A made-up name on a share whose picks last stays made up across a
// write and a read: the stamp is taken without the mark the file puts on
// lasting picks, as the write stamps before marking and the read takes
// the mark off before checking.
func TestAMadeNameOnASharePickThatLastsStaysMade(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.json")
	s, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	sh, err := s.AddShare("", "")
	if err != nil {
		t.Fatal(err)
	}
	if err := s.EditShare(sh.ID, func(sh *Share) {
		sh.What.Items = []ShareItem{{Kind: ItemPane, ID: "p3", Layout: "layout-1", Slot: "slot-a", Title: "make test"}}
	}); err != nil {
		t.Fatal(err)
	}
	if err := s.PutMadeShareNames(map[string]string{sh.ID: `"make test"`}); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(raw, []byte(namedMark)) {
		t.Fatalf("the pick is not marked as lasting in the file:\n%s", raw)
	}
	again, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if made, _ := again.ShareNameMade(sh.ID); !made {
		t.Error("read back, the made-up name is taken as typed")
	}
	if got, _ := again.Share(sh.ID); got.Name != `"make test"` || got.What.Items[0].Slot != "slot-a" {
		t.Errorf("read back as %q with %+v", got.Name, got.What.Items)
	}
}
