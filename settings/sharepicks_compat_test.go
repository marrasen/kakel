package settings

import (
	"bytes"
	"encoding/json"
	"os"
	"slices"
	"strings"
	"testing"
)

// The shares as kakel v0.12.2-beta.28 read them: the first build with
// shares, which reads them as strictly as the rest of the file, so a
// field it does not know inside a share turns the whole file away.

type beta28Share struct {
	ID          string       `json:"id"`
	Name        string       `json:"name"`
	Where       beta28Where  `json:"where"`
	Who         beta28Who    `json:"who"`
	What        beta28What   `json:"what"`
	May         beta28May    `json:"may"`
	SizeBy      string       `json:"sizeBy,omitempty"`
	AwayMinutes int          `json:"awayMinutes,omitempty"`
	Agent       *beta28Agent `json:"agent,omitempty"`
	On          bool         `json:"on,omitempty"`
	PicksLost   bool         `json:"picksLost,omitempty"`
}

type beta28Where struct {
	OnPort   bool   `json:"onPort,omitempty"`
	Port     *int   `json:"port,omitempty"`
	Reach    string `json:"reach,omitempty"`
	OnRelay  bool   `json:"onRelay,omitempty"`
	Relay    string `json:"relay,omitempty"`
	RelayVia string `json:"relayVia,omitempty"`
	Here     bool   `json:"here,omitempty"`
}

type beta28Who struct {
	AllPeople bool     `json:"allPeople,omitempty"`
	People    []string `json:"people,omitempty"`
	Links     bool     `json:"links,omitempty"`
	Code      bool     `json:"code,omitempty"`
	Ask       bool     `json:"ask,omitempty"`
}

type beta28What struct {
	Everything bool         `json:"everything,omitempty"`
	Items      []beta28Item `json:"items,omitempty"`
}

type beta28Item struct {
	Kind    string          `json:"kind"`
	ID      string          `json:"id,omitempty"`
	Machine string          `json:"machine,omitempty"`
	Path    string          `json:"path,omitempty"`
	Grows   bool            `json:"grows,omitempty"`
	May     *beta28May      `json:"may,omitempty"`
	Agent   *beta28AgentMay `json:"agent,omitempty"`
}

type beta28May struct {
	Type    bool   `json:"type,omitempty"`
	Files   string `json:"files,omitempty"`
	Shells  bool   `json:"shells,omitempty"`
	Tunnels bool   `json:"tunnels,omitempty"`
}

type beta28Agent struct {
	Host string `json:"host,omitempty"`
}

type beta28AgentMay struct {
	Restart  bool `json:"restart,omitempty"`
	OpenMore bool `json:"openMore,omitempty"`
	ReadOnly bool `json:"readOnly,omitempty"`
	ReadBack bool `json:"readBack,omitempty"`
}

// beta28Shares reads the shares in raw as v0.12.2-beta.28 did.
func beta28Shares(t *testing.T, raw []byte) []beta28Share {
	t.Helper()
	var top map[string]json.RawMessage
	if err := json.Unmarshal(raw, &top); err != nil {
		t.Fatal(err)
	}
	var out []beta28Share
	dec := json.NewDecoder(bytes.NewReader(top["shares"]))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&out); err != nil {
		t.Fatalf("v0.12.2-beta.28 cannot read the shares: %v\n%s", err, top["shares"])
	}
	return out
}

// pickedFile is a file with a share giving a pane from a layout, a pane
// not open now, and a folder.
func pickedFile(t *testing.T) (*Settings, string, string) {
	t.Helper()
	path := at(t)
	s, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	sh, err := s.AddShare("Pairing", "")
	if err != nil {
		t.Fatal(err)
	}
	if err := s.EditShare(sh.ID, func(sh *Share) {
		sh.What.Items = []ShareItem{
			{Kind: ItemPane, ID: "p3", Layout: "layout-1", Slot: "slot-a", Title: "make test"},
			{Kind: ItemPane, ID: "p9", Title: "htop", Gone: true},
			{Kind: ItemFolder, Path: "/srv"},
		}
	}); err != nil {
		t.Fatal(err)
	}
	return s, path, sh.ID
}

// A file this build writes with picks that last loads in
// v0.12.2-beta.28: their lasting names are kept at the top level, out
// of the items. This build reads them back on the items.
func TestBeta28ReadsAFileWithPicksThatLast(t *testing.T) {
	_, path, id := pickedFile(t)
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), `"sharePicks"`) {
		t.Fatalf("the lasting names are not kept apart:\n%s", raw)
	}
	for _, sh := range beta28Shares(t, raw) {
		if sh.ID == id && len(sh.What.Items) != 3 {
			t.Fatalf("v0.12.2-beta.28 reads the share's items as %+v", sh.What.Items)
		}
	}
	if _, err := olderRead(raw); err != nil {
		t.Fatalf("an older build cannot read the file: %v", err)
	}

	again, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	sh, _ := again.Share(id)
	want := []ShareItem{
		{Kind: ItemPane, ID: "p3", Layout: "layout-1", Slot: "slot-a", Title: "make test"},
		{Kind: ItemPane, ID: "p9", Title: "htop", Gone: true},
		{Kind: ItemFolder, Path: "/srv"},
	}
	if len(sh.What.Items) != len(want) {
		t.Fatalf("read back %+v", sh.What.Items)
	}
	for i := range want {
		if sh.What.Items[i] != want[i] {
			t.Fatalf("item %d reads back as %+v, want %+v", i, sh.What.Items[i], want[i])
		}
	}
}

// A share's items changed by an older kakel, which keeps sharePicks as
// it is, lose the lasting names that no longer fit them, rather than
// giving one item another's.
func TestLastingNamesThatNoLongerFitAreDropped(t *testing.T) {
	_, path, id := pickedFile(t)
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	// The older kakel takes the first pane out, and picks another as p3.
	var top map[string]json.RawMessage
	if err := json.Unmarshal(raw, &top); err != nil {
		t.Fatal(err)
	}
	var shares []map[string]any
	if err := json.Unmarshal(top["shares"], &shares); err != nil {
		t.Fatal(err)
	}
	for _, sh := range shares {
		if sh["id"] == id {
			sh["what"] = map[string]any{"items": []any{
				map[string]any{"kind": ItemPane, "id": "p9"},
				map[string]any{"kind": ItemPane, "id": "p3"},
			}}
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
	s, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	sh, _ := s.Share(id)
	for _, it := range sh.What.Items {
		if it.Layout != "" || it.Slot != "" || it.Gone {
			t.Fatalf("an item an older kakel changed has %+v", it)
		}
	}
}

// v0.12.2-beta.28 drops every window and pane as it starts, keeping
// sharePicks as it is. A pane then picked in it, from no layout, can be
// p3 again, at the same place in the list as a pane with a lasting name
// was. It is a new pick, and must not be given the old one's name.
func TestABeta28PickWithAnOldIDGetsNoOldName(t *testing.T) {
	_, path, id := pickedFile(t)
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var top map[string]json.RawMessage
	if err := json.Unmarshal(raw, &top); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(top["shares"]), namedMark) {
		t.Fatalf("the items with lasting names are not marked:\n%s", top["shares"])
	}
	// As beta.28 writes the share back, read and written by its own
	// types: the item it picked has only its kind and id.
	shares := beta28Shares(t, raw)
	for i := range shares {
		if shares[i].ID == id {
			shares[i].What.Items = []beta28Item{{Kind: ItemPane, ID: "p3"}, {Kind: ItemPane, ID: "p9"}}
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
	s, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	sh, _ := s.Share(id)
	want := []ShareItem{{Kind: ItemPane, ID: "p3"}, {Kind: ItemPane, ID: "p9"}}
	if !slices.Equal(sh.What.Items, want) {
		t.Fatalf("beta.28's new picks read back as %+v, want %+v", sh.What.Items, want)
	}
}
