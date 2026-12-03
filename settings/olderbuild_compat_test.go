package settings

import (
	"os"
	"reflect"
	"testing"
)

// A file this build wrote, with every sharing setting set, loads in the
// older build.
func TestAnOlderBuildReadsThisBuildsFile(t *testing.T) {
	path := at(t)
	s, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	r, err := s.KeepRelay("https://relay.example.com/k/abc", "s1")
	if err != nil {
		t.Fatal(err)
	}
	for _, err := range []error{
		s.PutServe(2300, ReachAnywhere),
		s.PutServeOn(true),
		s.EditShare(EverythingID, func(sh *Share) { sh.Where.OnRelay, sh.Where.Relay = true, r.ID }),
		s.PutShareLink(ShareLink{Name: "Anna", Watch: true, RelayID: r.ID}),
		s.PutConnectRelay(r.ID),
	} {
		if err != nil {
			t.Fatal(err)
		}
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := olderRead(raw); err != nil {
		t.Fatalf("%v:\n%s", err, raw)
	}
}

// sharingFile is a file this build wrote with remote access through a
// relay reached through s1, links through a second relay, and
// connecting through the first.
func sharingFile(t *testing.T) (*Settings, string) {
	t.Helper()
	path := at(t)
	s, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	a, err := s.KeepRelay("https://a.example.com/k/1", "s1")
	if err != nil {
		t.Fatal(err)
	}
	b, err := s.KeepRelay("https://b.example.com/k/2", "")
	if err != nil {
		t.Fatal(err)
	}
	for _, err := range []error{
		s.PutServe(2300, ReachAnywhere),
		s.PutServeOn(true),
		s.EditShare(EverythingID, func(sh *Share) { sh.Where.OnRelay, sh.Where.Relay = true, a.ID }),
		s.PutShareLink(ShareLink{Name: "Anna", RelayID: b.ID}),
		s.PutConnectRelay(a.ID),
	} {
		if err != nil {
			t.Fatal(err)
		}
	}
	return s, path
}

// An older kakel that reads the file and writes it back unchanged
// changes nothing: this build's copy of the old fields is not taken for
// a change, and no relay is put on the list twice.
func TestAnOlderBuildSavingChangesNothing(t *testing.T) {
	s, path := sharingFile(t)
	relays, shares, link := s.Relays(), s.Shares(), s.ShareLink()
	for range 3 {
		olderEdit(t, path, func(f *olderStored) { f.TrayHinted = true })
		again, err := Load(path)
		if err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(again.Relays(), relays) || !reflect.DeepEqual(again.Shares(), shares) ||
			again.ShareLink() != link {
			t.Fatalf("read back %+v, %+v, %+v", again.Relays(), again.Shares(), again.ShareLink())
		}
		if err := again.PutServeOn(true); err != nil {
			t.Fatal(err)
		}
	}
}

// What an older kakel sees is remote access as this build set it.
func TestAnOlderBuildSeesRemoteAccess(t *testing.T) {
	_, path := sharingFile(t)
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	f, err := olderRead(raw)
	if err != nil {
		t.Fatal(err)
	}
	if f.ServePort == nil || *f.ServePort != 2300 || f.ServeReach == nil || *f.ServeReach != ReachAnywhere ||
		f.ServeOn == nil || !*f.ServeOn {
		t.Errorf("remote access is %v %v %v", f.ServePort, f.ServeReach, f.ServeOn)
	}
	if f.Relay == nil || *f.Relay != (olderRelay{URL: "https://a.example.com/k/1", Via: "s1", On: true}) {
		t.Errorf("its relay is %+v", f.Relay)
	}
	if f.RelayLast != "https://a.example.com/k/1" {
		t.Errorf("connecting goes through %q", f.RelayLast)
	}
	if f.ShareLink == nil || f.ShareLink.Name != "Anna" || f.ShareLink.Relay != "https://b.example.com/k/2" || f.ShareLink.Via != "" {
		t.Errorf("links are %+v", f.ShareLink)
	}
}

// What an older kakel changes wins, as the newer choice: each change
// lands on the share or relay it was copied from, and no relay is put
// on the list twice. What it left alone stays as this build set it.
func TestAnOlderBuildsChangesWin(t *testing.T) {
	_, path := sharingFile(t)
	olderEdit(t, path, func(f *olderStored) {
		port, off := 2400, false
		f.ServePort, f.ServeOn = &port, &off
		f.Relay.Via, f.Relay.NoPort = "s3", true
		f.ShareLink.Via = "s4"
	})
	s, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	want := []SavedRelay{
		{ID: "r1", URL: "https://a.example.com/k/1", Via: "s3", Default: true},
		{ID: "r2", URL: "https://b.example.com/k/2", Via: "s4"},
	}
	if got := s.Relays(); !reflect.DeepEqual(got, want) {
		t.Errorf("the relays are %+v", got)
	}
	e := s.Everything()
	if *e.Where.Port != 2400 || e.On || e.Where.OnPort || !e.Where.OnRelay || e.Where.Relay != "r1" || e.Where.Reach != ReachAnywhere {
		t.Errorf("Everything is %+v, on %v", e.Where, e.On)
	}
	if l := s.ShareLink(); l.RelayID != "r2" || l.Name != "Anna" {
		t.Errorf("links are %+v", l)
	}

	// This build changing it back wins in turn, and the older kakel's
	// fields, now a copy again, do not undo it.
	if err := s.PutServe(2500, ReachHere); err != nil {
		t.Fatal(err)
	}
	again, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if port, _ := again.ServePort(); port != 2500 {
		t.Errorf("the port is %d", port)
	}
	if reach, _ := again.ServeReach(); reach != ReachHere {
		t.Errorf("the reach is %q", reach)
	}
	if got := again.Relays(); !reflect.DeepEqual(got, want) {
		t.Errorf("the relays are %+v", got)
	}

	// Another relay picked there joins the list.
	olderEdit(t, path, func(f *olderStored) { f.Relay.URL, f.Relay.Via = "https://c.example.com/k/3", "" })
	last, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if r, ok := last.RelayByID(last.Everything().Where.Relay); !ok || r.ID != "r3" || r.Host() != "c.example.com" || len(last.Relays()) != 3 {
		t.Errorf("remote access goes through %+v of %+v", r, last.Relays())
	}
}
