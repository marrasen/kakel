package serve

import (
	"encoding/json"
	"testing"
)

// A phone's page that goes out of sight says it shows no pane, and stays connected: the terminal it set the size of
// gets the served window's size back at once, not once the connection times out. Back in sight, it takes it again.
func TestAPageOutOfSightGivesTheSizeBackAtOnce(t *testing.T) {
	v := serveViewed(t, 1, nil, nil)
	w := v.wins[0]
	sess := attached(t, w, "p1", 40, 60)
	v.sizes.waitSized(t, "p1 40x60")
	if err := w.Shown(nil); err != nil {
		t.Fatal(err)
	}
	v.sizes.waitSized(t, "p1 0x0")
	if _, err := sess.Write([]byte("x")); err != nil {
		t.Fatalf("out of sight, the terminal can't be written to: %v", err)
	}
	if err := w.Shown([]string{"p1"}); err != nil {
		t.Fatal(err)
	}
	v.sizes.waitSized(t, "p1 40x60")
}

// Whose phone's window a pane stands in is said to a client that reaches the whole window, and to none held to some
// of its panes. A client of an older build reads the list as it did.
func TestOnlyAWholeClientHearsWhosePhonesWindowAPaneIsIn(t *testing.T) {
	snap := Snapshot{Run: "r1", Open: []Open{
		{ID: "p1", Host: "Local", Kind: "terminal", Label: "one", Shell: true, Phone: "phone-1"},
		{ID: "p2", Host: "Local", Kind: "terminal", Label: "two", Shell: true},
	}}
	if got := (&Scope{Panes: []string{"p1"}}).filtered(snap); len(got.Open) != 1 || got.Open[0].Phone != "" {
		t.Fatalf("a scoped client is told %+v", got.Open)
	}
	raw, err := json.Marshal(snap)
	if err != nil {
		t.Fatal(err)
	}
	var back Snapshot
	if err := json.Unmarshal(raw, &back); err != nil || back.Open[0].Phone != "phone-1" || back.Open[1].Phone != "" {
		t.Fatalf("read back, the list is %+v: %v", back.Open, err)
	}
	// An older build's Open has no Phone, and reads the rest.
	var older struct {
		Open []struct {
			ID    string `json:"id"`
			Label string `json:"label"`
		} `json:"open"`
	}
	if err := json.Unmarshal(raw, &older); err != nil || len(older.Open) != 2 || older.Open[0].Label != "one" {
		t.Fatalf("an older build reads %+v: %v", older, err)
	}
}
