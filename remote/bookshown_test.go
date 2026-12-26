package remote

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/marrasen/kakel/internal/sshtest"
)

// A machine another kakel shows is found by its ID and routes through
// its kakel, but is not listed with the rest, takes no part in the name
// checks, is never written to servers.json, and can't be the Via of a
// shared machine.
func TestShownMachinesAreFoundByIDOnly(t *testing.T) {
	path := filepath.Join(t.TempDir(), BookFile)
	b, err := LoadBook(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := b.Put(Host{Name: "nas", Address: "nas.home"}, ""); err != nil {
		t.Fatal(err)
	}
	shownID := KakelViaPrefix + "dev1\x00shown:rec1"
	b.SetShown([]Host{{ID: shownID, Name: "nas", Address: "nas.lan", Via: KakelViaPrefix + "dev1"}})
	if got := b.Names(); len(got) != 1 || len(b.Hosts()) != 1 {
		t.Fatalf("the shown machine is listed: %v", got)
	}
	if len(b.Shown()) != 1 {
		t.Fatalf("Shown = %+v", b.Shown())
	}
	if name, ok := b.NameOf(shownID); !ok || name != "nas" {
		t.Errorf("NameOf = %q, %v", name, ok)
	}
	if h, ok := b.Lookup("nas"); !ok || h.ID == shownID {
		t.Errorf("by name, nas is %+v: the one saved here should be found", h)
	}
	route, err := b.RouteID(shownID)
	if err != nil || len(route) != 2 || route[0].ID != KakelViaPrefix+"dev1" || !route[0].Window || route[1].Address != "nas.lan" {
		t.Fatalf("the route is %+v, %v", route, err)
	}
	if err := b.Put(Host{Name: "box", Address: "box.lan"}, ""); err != nil {
		t.Fatalf("a new name beside a shown one: %v", err)
	}
	if err := b.RemoveID(shownID); err == nil {
		t.Fatal("the book removed a machine another kakel shows")
	}
	if IsKakelVia(shownID) {
		t.Fatal("a shown machine's ID passes as a kakel's")
	}
	if err := CheckShared(Host{Name: "x", Address: "x", Via: shownID}, nil); err == nil {
		t.Fatal("a shared machine may be reached through a machine another kakel shows")
	}
	b.SetShown(nil)
	if _, ok := b.LookupID(shownID); ok {
		t.Fatal("still found once taken away")
	}
	again, err := LoadBook(path)
	if err != nil {
		t.Fatal(err)
	}
	for _, h := range again.Hosts() {
		if strings.Contains(h.ID, "shown") || h.Address == "nas.lan" {
			t.Fatalf("servers.json holds the shown machine: %+v", h)
		}
	}
}

// KnownKeys finds the keys known_hosts holds for a host and port.
func TestKnownKeys(t *testing.T) {
	s := sshtest.New(t)
	file := sshtest.WriteKnownHosts(t, s.KnownHostsLine())
	keys, err := KnownKeys([]string{file}, s.Addr())
	if err != nil || len(keys) != 1 || string(keys[0].Marshal()) != string(s.HostKey().Marshal()) {
		t.Fatalf("KnownKeys = %v, %v", keys, err)
	}
	if keys, err := KnownKeys([]string{file}, "elsewhere:22"); err != nil || len(keys) != 0 {
		t.Fatalf("another host: %v, %v", keys, err)
	}
}
