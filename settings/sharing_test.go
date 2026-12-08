package settings

import (
	"os"
	"reflect"
	"testing"
)

// loadBody writes body as the settings file and loads it.
func loadBody(t *testing.T, body string) (*Settings, string) {
	t.Helper()
	path := at(t)
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	s, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	return s, path
}

// An empty file, and no file, have no relays and the Everything share
// as a new kakel has it.
func TestNoOldSettingsMoveToNothing(t *testing.T) {
	none, err := Load(at(t))
	if err != nil {
		t.Fatal(err)
	}
	empty, _ := loadBody(t, `{"version": 1}`)
	for name, s := range map[string]*Settings{"no file": none, "an empty file": empty} {
		if got := s.Relays(); len(got) != 0 {
			t.Errorf("%s has relays %+v", name, got)
		}
		if got, want := s.Everything(), everythingShare(); !reflect.DeepEqual(got, want) {
			t.Errorf("%s has Everything as %+v, not %+v", name, got, want)
		}
		if _, ok := s.ServePort(); ok {
			t.Errorf("%s has a port", name)
		}
		if s.ServeOn() {
			t.Errorf("%s was on", name)
		}
		if _, ok := s.ConnectRelay(); ok {
			t.Errorf("%s connected through a relay", name)
		}
	}
}

// Remote access as an older kakel kept it becomes the Everything share,
// its relay the first on the list and the default.
func TestRemoteAccessMovesToEverything(t *testing.T) {
	s, _ := loadBody(t, `{"version": 1, "servePort": 2300, "serveReach": "anywhere", "serveOn": true,
		"relay": {"url": "relay.example.com/k/abc/", "on": true, "noPort": true, "via": "s1"}}`)
	relays := s.Relays()
	want := []SavedRelay{{ID: "r1", URL: "https://relay.example.com/k/abc", Via: "s1", Default: true}}
	if !reflect.DeepEqual(relays, want) {
		t.Fatalf("the relays are %+v", relays)
	}
	e := s.Everything()
	if e.Where.Port == nil || *e.Where.Port != 2300 || e.Where.Reach != ReachAnywhere || e.Where.OnPort ||
		!e.Where.OnRelay || e.Where.Relay != "r1" || e.Where.RelayVia != "s1" || !e.On {
		t.Errorf("Everything is %+v", e.Where)
	}
	if !e.What.Everything || !e.Who.AllPeople || !e.Who.Code || e.Name != EverythingName {
		t.Errorf("Everything gives %+v to %+v", e.What, e.Who)
	}
	if port, ok := s.ServePort(); !ok || port != 2300 {
		t.Errorf("the port is %d (%v)", port, ok)
	}
	if reach, ok := s.ServeReach(); !ok || reach != ReachAnywhere {
		t.Errorf("the reach is %q (%v)", reach, ok)
	}
	if !s.ServeOn() {
		t.Error("remote access was not on")
	}
	if got := s.ShareLink(); got.RelayID != "" {
		t.Errorf("links go through %q", got.RelayID)
	}
}

// Three different relays, one in each old field, are three on the list,
// each where it was used.
func TestThreeDifferentRelaysMoveToThree(t *testing.T) {
	s, _ := loadBody(t, `{"version": 1,
		"relay": {"url": "https://a.example.com/k/1", "on": true, "via": "s1"},
		"shareLink": {"name": "Anna", "watch": true, "relay": "https://b.example.com/k/2", "via": "s2"},
		"relayLast": "https://c.example.com/k/3"}`)
	want := []SavedRelay{
		{ID: "r1", URL: "https://a.example.com/k/1", Via: "s1", Default: true},
		{ID: "r2", URL: "https://b.example.com/k/2", Via: "s2"},
		{ID: "r3", URL: "https://c.example.com/k/3"},
	}
	if got := s.Relays(); !reflect.DeepEqual(got, want) {
		t.Fatalf("the relays are %+v", got)
	}
	if e := s.Everything(); e.Where.Relay != "r1" || !e.Where.OnRelay || !e.Where.OnPort {
		t.Errorf("Everything is %+v", e.Where)
	}
	if l := s.ShareLink(); l.RelayID != "r2" || l.RelayVia != "s2" || l.Name != "Anna" || !l.Watch {
		t.Errorf("links are %+v", l)
	}
	if r, ok := s.ConnectRelay(); !ok || r.ID != "r3" || s.ConnectVia() != "" {
		t.Errorf("connecting goes through %+v via %q", r, s.ConnectVia())
	}
	if r, ok := s.DefaultRelay(); !ok || r.ID != "r1" {
		t.Errorf("the default is %+v", r)
	}
}

// The same relay in all three, written three ways, is one on the list.
func TestThreeIdenticalRelaysMoveToOne(t *testing.T) {
	s, _ := loadBody(t, `{"version": 1,
		"relay": {"url": "https://relay.example.com/k/abc", "on": true},
		"shareLink": {"relay": "relay.example.com/k/abc"},
		"relayLast": " HTTPS://Relay.Example.com/k/abc/ "}`)
	want := []SavedRelay{{ID: "r1", URL: "https://relay.example.com/k/abc", Default: true}}
	if got := s.Relays(); !reflect.DeepEqual(got, want) {
		t.Fatalf("the relays are %+v", got)
	}
	if s.Everything().Where.Relay != "r1" || s.ShareLink().RelayID != "r1" {
		t.Errorf("not all go through r1: %+v, %+v", s.Everything().Where, s.ShareLink())
	}
	if r, _ := s.ConnectRelay(); r.ID != "r1" {
		t.Errorf("connecting goes through %q", r.ID)
	}
}

// One relay reached two ways is one on the list, and neither Through
// is lost: each use keeps its own. Connecting kept no Through, so it
// gets the relay's, the first one met.
func TestOneRelayReachedTwoWaysIsOneWithBoth(t *testing.T) {
	s, _ := loadBody(t, `{"version": 1,
		"relay": {"url": "https://relay.example.com/k/abc", "via": "s1"},
		"shareLink": {"relay": "https://relay.example.com/k/abc"},
		"relayLast": "https://relay.example.com/k/abc"}`)
	want := []SavedRelay{{ID: "r1", URL: "https://relay.example.com/k/abc", Via: "s1", Default: true}}
	if got := s.Relays(); !reflect.DeepEqual(got, want) {
		t.Fatalf("the relays are %+v", got)
	}
	if w := s.Everything().Where; w.Relay != "r1" || w.RelayVia != "s1" {
		t.Errorf("remote access goes through %q via %q", w.Relay, w.RelayVia)
	}
	if l := s.ShareLink(); l.RelayID != "r1" || l.RelayVia != "" {
		t.Errorf("links go through %q via %q", l.RelayID, l.RelayVia)
	}
	if r, _ := s.ConnectRelay(); r.ID != "r1" || s.ConnectVia() != "s1" {
		t.Errorf("connecting goes through %q via %q", r.ID, s.ConnectVia())
	}
}

// A relay that cannot be read is kept as it was, so it is not lost,
// but is not the default. One of spaces alone names nothing and goes.
func TestAMalformedRelayIsKeptAsItWas(t *testing.T) {
	s, _ := loadBody(t, `{"version": 1,
		"relay": {"url": " not a relay ", "on": true},
		"shareLink": {"relay": "   "},
		"relayLast": "https://relay.example.com/k/abc"}`)
	want := []SavedRelay{
		{ID: "r1", URL: "not a relay"},
		{ID: "r2", URL: "https://relay.example.com/k/abc", Default: true},
	}
	if got := s.Relays(); !reflect.DeepEqual(got, want) {
		t.Fatalf("the relays are %+v", got)
	}
	if s.ShareLink().RelayID != "" {
		t.Errorf("links go through %q", s.ShareLink().RelayID)
	}
	if e := s.Everything(); e.Where.Relay != "r1" || !e.Where.OnRelay {
		t.Errorf("Everything is %+v", e.Where)
	}
	if h := want[0].Host(); h != "" {
		t.Errorf("a malformed relay is on %q", h)
	}
}

// Old values that were wrong before are still turned away, now that
// they move: the file is somebody's, and the user is told.
func TestMalformedOldServeValuesAreTurnedAway(t *testing.T) {
	for _, body := range []string{
		`{"version": 1, "servePort": 70000}`,
		`{"version": 1, "serveReach": "everywhere"}`,
	} {
		path := at(t)
		if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := Load(path); err == nil {
			t.Errorf("%s loaded", body)
		}
	}
}

// Once saved, the new fields read back the same, ids and all, and the
// old fields are written as a copy of them, for an older kakel. Read
// twice before a save, the ids agree, so a window holding one finds it
// after another window saves.
func TestTheMoveIsSavedAndStable(t *testing.T) {
	s, path := loadBody(t, `{"version": 1, "servePort": 2300,
		"relay": {"url": "https://a.example.com/k/1", "on": true},
		"shareLink": {"relay": "https://b.example.com/k/2"},
		"relayLast": "https://c.example.com/k/3"}`)
	other, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(s.Relays(), other.Relays()) || !reflect.DeepEqual(s.Shares(), other.Shares()) {
		t.Fatal("two reads of one file disagree")
	}
	before, shares := s.Relays(), s.Shares()
	if err := s.PutServeOn(true); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	older, err := olderRead(raw)
	if err != nil {
		t.Fatal(err)
	}
	if older.ServePort == nil || *older.ServePort != 2300 || older.ServeOn == nil || !*older.ServeOn ||
		older.Relay == nil || older.Relay.URL != "https://a.example.com/k/1" || !older.Relay.On ||
		older.ShareLink == nil || older.ShareLink.Relay != "https://b.example.com/k/2" ||
		older.RelayLast != "https://c.example.com/k/3" {
		t.Errorf("the copy for an older kakel is wrong:\n%s", raw)
	}
	again, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if got := again.Relays(); !reflect.DeepEqual(got, before) {
		t.Errorf("read back, the relays are %+v, not %+v", got, before)
	}
	shares[0].On = true
	if got := again.Shares(); !reflect.DeepEqual(got, shares) {
		t.Errorf("read back, the shares are %+v, not %+v", got, shares)
	}
	if port, ok := again.ServePort(); !ok || port != 2300 || !again.ServeOn() {
		t.Errorf("read back, the port is %d (%v), on %v", port, ok, again.ServeOn())
	}
	if again.ShareLink().RelayID != "r2" {
		t.Errorf("read back, links go through %q", again.ShareLink().RelayID)
	}
}

// An older kakel sharing the file that writes an old field again, after
// the move, is heard: its relay joins the list and its port is kept.
func TestAnOlderKakelWritingAgainIsMoved(t *testing.T) {
	s, path := loadBody(t, `{"version": 1, "relay": {"url": "https://a.example.com/k/1", "on": true}}`)
	if err := s.PutServeOn(true); err != nil {
		t.Fatal(err)
	}
	olderEdit(t, path, func(f *olderStored) {
		port := 9000
		f.ServePort = &port
		f.RelayLast = "https://a.example.com/k/1"
		f.Relay = &olderRelay{URL: "https://b.example.com/k/2", NoPort: true, On: true}
	})
	again, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	want := []SavedRelay{
		{ID: "r1", URL: "https://a.example.com/k/1", Default: true},
		{ID: "r2", URL: "https://b.example.com/k/2"},
	}
	if got := again.Relays(); !reflect.DeepEqual(got, want) {
		t.Fatalf("the relays are %+v", got)
	}
	e := again.Everything()
	if e.Where.Relay != "r2" || e.Where.OnPort || *e.Where.Port != 9000 || !e.On {
		t.Errorf("Everything is %+v, on %v", e.Where, e.On)
	}
	if r, _ := again.ConnectRelay(); r.ID != "r1" {
		t.Errorf("connecting goes through %q", r.ID)
	}
}

// olderEdit changes the file at path as an older kakel does: read with
// its types, changed, and written back with what it did not know.
func olderEdit(t *testing.T, path string, edit func(*olderStored)) {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	f, err := olderRead(raw)
	if err != nil {
		t.Fatal(err)
	}
	edit(&f)
	if raw, err = olderWrite(f); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, raw, 0o600); err != nil {
		t.Fatal(err)
	}
}

// A relay kept is one on the list, found again by its URL however it
// is written, and its Through left as first kept. The first is the
// default.
func TestARelayIsKeptOnce(t *testing.T) {
	path := at(t)
	s, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.KeepRelay("nonsense", ""); err == nil {
		t.Error("a relay that is none was kept")
	}
	one, err := s.KeepRelay("relay.example.com/k/abc", "s1")
	if err != nil {
		t.Fatal(err)
	}
	two, err := s.KeepRelay("https://other.example.com/k/def", "s1")
	if err != nil {
		t.Fatal(err)
	}
	again, err := s.KeepRelay("https://relay.example.com/k/abc/", "")
	if err != nil {
		t.Fatal(err)
	}
	if one.ID != "r1" || two.ID != "r2" || again.ID != "r1" || again.Via != "s1" {
		t.Errorf("kept %+v, %+v, %+v", one, two, again)
	}
	back, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	want := []SavedRelay{
		{ID: "r1", URL: "https://relay.example.com/k/abc", Via: "s1", Default: true},
		{ID: "r2", URL: "https://other.example.com/k/def", Via: "s1"},
	}
	if got := back.Relays(); !reflect.DeepEqual(got, want) {
		t.Errorf("read back %+v", got)
	}
	if err := back.PutConnectRelay("r2", "s3"); err != nil {
		t.Fatal(err)
	}
	if r, ok := back.ConnectRelay(); !ok || r.Host() != "other.example.com" || back.ConnectVia() != "s3" {
		t.Errorf("connecting goes through %+v via %q", r, back.ConnectVia())
	}
}

// Only a share there is can be edited, Everything always.
func TestOnlyASharekeptIsEdited(t *testing.T) {
	s, err := Load(at(t))
	if err != nil {
		t.Fatal(err)
	}
	if err := s.EditShare("nobody", func(*Share) {}); err == nil {
		t.Error("a share that is not there was edited")
	}
	if err := s.EditShare(EverythingID, func(sh *Share) { sh.SizeBy = SizeByMe; sh.ID = "other" }); err != nil {
		t.Fatal(err)
	}
	if got := s.Everything(); got.SizeBy != SizeByMe || got.ID != EverythingID {
		t.Errorf("Everything is %+v", got)
	}
	if len(s.Shares()) != 1 {
		t.Errorf("there are %d shares", len(s.Shares()))
	}
}

// Relays and shares that could not be told apart turn the file away.
func TestBrokenRelaysAndSharesAreTurnedAway(t *testing.T) {
	for _, body := range []string{
		`{"version": 1, "relays": [{"id": "r1", "url": "https://a.example.com/k/1"}, {"id": "r1", "url": "https://b.example.com/k/2"}]}`,
		`{"version": 1, "relays": [{"id": "", "url": "https://a.example.com/k/1"}]}`,
		`{"version": 1, "relays": [{"id": "r1", "url": ""}]}`,
		`{"version": 1, "relays": [{"id": "r1", "url": "https://a.example.com/k/1", "default": true}, {"id": "r2", "url": "https://b.example.com/k/2", "default": true}]}`,
		`{"version": 1, "shares": [{"id": "a", "name": "A", "where": {}, "who": {}, "what": {}, "may": {}}, {"id": "a", "name": "B", "where": {}, "who": {}, "what": {}, "may": {}}]}`,
		`{"version": 1, "shares": [{"id": "a", "name": "A", "where": {"port": 70000}, "who": {}, "what": {}, "may": {}}]}`,
	} {
		path := at(t)
		if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := Load(path); err == nil {
			t.Errorf("%s loaded", body)
		}
	}
}

// A share is added with the next id and what a new share starts with,
// and taken away again; Everything is never taken away.
func TestAddAndRemoveShares(t *testing.T) {
	s, path := loadBody(t, `{"version": 1}`)
	r, err := s.KeepRelay("https://relay.example.com/k/abcdefghijklmnopqrstuv", "")
	if err != nil {
		t.Fatal(err)
	}
	a, err := s.AddShare("Pairing", r.ID)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := s.AddShare("Demo", "")
	if a.ID != "s1" || b.ID != "s2" {
		t.Errorf("ids %q and %q, not s1 and s2", a.ID, b.ID)
	}
	if !a.Where.OnRelay || a.Where.Relay != r.ID || !a.Who.Links || !a.Who.Ask || a.What.Everything || a.May.Type {
		t.Errorf("a new share starts as %+v", a)
	}
	if b.Where.OnRelay {
		t.Errorf("a share with no relay goes through one: %+v", b.Where)
	}
	if err := s.RemoveShare("s1"); err != nil {
		t.Fatal(err)
	}
	if err := s.RemoveShare(EverythingID); err == nil {
		t.Error("Everything was taken away")
	}
	again, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	var ids []string
	for _, sh := range again.Shares() {
		ids = append(ids, sh.ID)
	}
	if !reflect.DeepEqual(ids, []string{EverythingID, "s2"}) {
		t.Errorf("shares after are %v", ids)
	}
	c, _ := again.AddShare("Again", "")
	if c.ID != "s3" {
		t.Errorf("the next share is %q, not s3", c.ID)
	}
}

// As kakel starts, windows and panes picked are marked Gone, each
// keeping the layout and slot it is found again by. No share is turned
// off, and folders are left as they were. A second start changes
// nothing more.
func TestStartSharesMarksPicksGone(t *testing.T) {
	s, _ := loadBody(t, `{"version": 1}`)
	on := func(name string, items []ShareItem, everything bool) string {
		sh, _ := s.AddShare(name, "")
		if err := s.EditShare(sh.ID, func(sh *Share) {
			sh.On, sh.What.Items, sh.What.Everything = true, items, everything
		}); err != nil {
			t.Fatal(err)
		}
		return sh.ID
	}
	picked := on("Pairing", []ShareItem{
		{Kind: ItemWindow, ID: "1", Layout: "l1"},
		{Kind: ItemPane, ID: "p3", Layout: "l1", Slot: "s2"},
		{Kind: ItemPane, ID: "p4"},
		{Kind: ItemFolder, Path: "/src"}}, false)
	folders := on("Folders", []ShareItem{{Kind: ItemFolder, Path: "/src"}}, false)
	if err := s.EditShare(picked, func(sh *Share) { sh.PicksLost = true }); err != nil {
		t.Fatal(err)
	}
	if err := s.StartShares(); err != nil {
		t.Fatal(err)
	}
	got, _ := s.Share(picked)
	if !got.On || got.PicksLost || len(got.What.Items) != 4 {
		t.Fatalf("after start the share is %+v", got)
	}
	for _, it := range got.What.Items {
		if it.Gone != it.Picked() || it.Live() {
			t.Errorf("after start %+v is gone %v", it, it.Gone)
		}
	}
	if it := got.What.Items[1]; it.Layout != "l1" || it.Slot != "s2" || !it.Lasts() {
		t.Errorf("the pane lost its slot: %+v", it)
	}
	if it := got.What.Items[2]; it.Lasts() {
		t.Errorf("a pane from no layout lasts: %+v", it)
	}
	if got, _ := s.Share(folders); !got.On || got.What.Items[0].Gone {
		t.Errorf("a share of folders only is %+v", got)
	}
	before := s.Shares()
	if err := s.StartShares(); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(before, s.Shares()) {
		t.Errorf("a second start changed the shares: %+v", s.Shares())
	}
}

// A relay is taken off the list unless a share goes through it, the
// next becoming the default; the default and a Through are set.
func TestRelayListEdits(t *testing.T) {
	s, _ := loadBody(t, `{"version": 1}`)
	a, _ := s.KeepRelay("https://a.example.com/k/abcdefghijklmnopqrstuv", "")
	b, _ := s.KeepRelay("https://b.example.com/k/abcdefghijklmnopqrstuv", "")
	if err := s.SetDefaultRelay(b.ID); err != nil {
		t.Fatal(err)
	}
	if r, _ := s.DefaultRelay(); r.ID != b.ID {
		t.Errorf("the default is %q", r.ID)
	}
	if err := s.SetRelayVia(a.ID, "srv1"); err != nil {
		t.Fatal(err)
	}
	if r, _ := s.RelayByID(a.ID); r.Via != "srv1" {
		t.Errorf("Through is %q", r.Via)
	}
	sh, _ := s.AddShare("Pairing", a.ID)
	if err := s.RemoveRelay(a.ID); err == nil {
		t.Error("a relay a share goes through was taken away")
	}
	_ = s.EditShare(sh.ID, func(sh *Share) { sh.Where.OnRelay = false })
	if err := s.RemoveRelay(b.ID); err != nil {
		t.Fatal(err)
	}
	if r, ok := s.DefaultRelay(); !ok || r.ID != a.ID {
		t.Errorf("after the default went, the default is %+v", r)
	}
}
