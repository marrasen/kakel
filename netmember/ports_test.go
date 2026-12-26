package netmember

import (
	"encoding/json"
	"errors"
	"slices"
	"testing"

	"github.com/marrasen/kakel/network"
)

func TestParseOffer(t *testing.T) {
	for in, want := range map[string]Port{
		"T3 Code=127.0.0.1:3773": {Name: "T3 Code", Addr: "127.0.0.1:3773"},
		" LAN = socks ":          {Name: "LAN", SOCKS: true},
		"db=nas.lan:5432":        {Name: "db", Addr: "nas.lan:5432"},
	} {
		got, err := ParseOffer(in)
		if err != nil || got != want {
			t.Errorf("ParseOffer(%q) = %+v, %v; want %+v", in, got, err, want)
		}
	}
	for _, in := range []string{"", "T3 Code", "=127.0.0.1:3773", "x=127.0.0.1", "x=:3773", "x=127.0.0.1:0", "x=127.0.0.1:70000", "a\tb=127.0.0.1:1"} {
		if p, err := ParseOffer(in); err == nil {
			t.Errorf("ParseOffer(%q) = %+v, want an error", in, p)
		}
	}
}

func TestPortLocal(t *testing.T) {
	if got := (Port{Name: "T3 Code", Addr: "10.0.0.5:3773"}).Local(); got != "127.0.0.1:3773" {
		t.Errorf("local %q", got)
	}
	if got := (Port{Name: "LAN", SOCKS: true}).Local(); got != "127.0.0.1:1080" {
		t.Errorf("SOCKS local %q", got)
	}
}

func TestCheckPortsRefusesTwoOfOneName(t *testing.T) {
	err := CheckPorts([]Port{{Name: "T3 Code", Addr: "127.0.0.1:3773"}, {Name: "t3 code", Addr: "127.0.0.1:3774"}})
	if err == nil {
		t.Fatal("two ports of one name were taken")
	}
}

// The server offers T3 Code; after a sync the desktop sees it, under
// the server's device ID, and nothing of its own. Offering none deletes
// the record, and the desktop sees none.
func TestOfferedPortsReachTheOtherKakels(t *testing.T) {
	tr := startRelay(t)
	laptop, _, admin := create(t, tr)
	desktop, _ := joinAdmin(t, laptop, admin, "desktop")
	server := join(t, laptop, admin, network.RoleServer, "server")
	t3 := Port{Name: "T3 Code", Addr: "127.0.0.1:3773"}
	wrote, err := server.OfferPorts([]Port{t3}, false)
	if err != nil || !wrote {
		t.Fatalf("offer: %v, %v", wrote, err)
	}
	// The same again writes nothing.
	if wrote, err := server.OfferPorts([]Port{t3}, false); err != nil || wrote {
		t.Fatalf("offer again: %v, %v", wrote, err)
	}
	syncOK(t, server)
	syncOK(t, desktop)
	got := desktop.Offered()
	if !slices.Equal(got[server.Info.Device], []Port{t3}) || len(got) != 1 {
		t.Fatalf("the desktop sees %+v", got)
	}
	if own, err := server.OwnPorts(); err != nil || !slices.Equal(own, []Port{t3}) {
		t.Fatalf("the server's own: %+v, %v", own, err)
	}
	if len(server.Offered()) != 0 {
		t.Fatalf("the server sees its own ports as another's: %+v", server.Offered())
	}

	// Everything off on the server: the desktop hears it, and the ports
	// stay offered.
	if wrote, err := server.OfferPorts([]Port{t3}, true); err != nil || !wrote {
		t.Fatalf("say Everything is off: wrote %v, %v", wrote, err)
	}
	syncOK(t, server)
	syncOK(t, desktop)
	if got, shut := desktop.OfferedNow(); len(got[server.Info.Device]) != 1 || !shut[server.Info.Device] {
		t.Fatalf("the desktop has %+v, shut %v", got, shut)
	}
	if wrote, err := server.OfferPorts(nil, false); err != nil || !wrote {
		t.Fatalf("offer none: %v, %v", wrote, err)
	}
	syncOK(t, server)
	syncOK(t, desktop)
	if got := desktop.Offered(); len(got) != 0 {
		t.Fatalf("after none, the desktop sees %+v", got)
	}
	// And offered again, the same record comes back to life.
	if _, err := server.OfferPorts([]Port{t3}, false); err != nil {
		t.Fatal(err)
	}
	syncOK(t, server)
	syncOK(t, desktop)
	if got := desktop.Offered(); len(got[server.Info.Device]) != 1 {
		t.Fatalf("offered again, the desktop sees %+v", got)
	}
}

// Only the kakel itself writes its ports record: the desktop can't offer
// a port in the server's name, nor write over the server's record.
func TestOnlyTheKakelItselfOffersItsPorts(t *testing.T) {
	tr := startRelay(t)
	laptop, _, admin := create(t, tr)
	desktop, _ := joinAdmin(t, laptop, admin, "desktop")
	server := join(t, laptop, admin, network.RoleServer, "server")
	if _, err := server.OfferPorts([]Port{{Name: "T3 Code", Addr: "127.0.0.1:3773"}}, false); err != nil {
		t.Fatal(err)
	}
	syncOK(t, server)
	syncOK(t, desktop)
	id, _, err := server.ownPortsRecord()
	if err != nil || id == "" {
		t.Fatalf("no record: %q, %v", id, err)
	}
	body, _ := json.Marshal(PortsBody{Ports: []Port{{Name: "Everything", SOCKS: true}}})
	if _, err := desktop.Write(id, network.KindPort, server.Info.Device, body, false); !errors.Is(err, network.ErrNotAllowed) {
		t.Fatalf("the desktop wrote the server's ports record: %v", err)
	}
	if _, err := desktop.Write(network.NewOwnID(server.Info.Device), network.KindPort, server.Info.Device, body, false); !errors.Is(err, network.ErrNotAllowed) {
		t.Fatalf("the desktop wrote a ports record in the server's name: %v", err)
	}
}

func TestPortChoicesAreKeptPerKakel(t *testing.T) {
	tr := startRelay(t)
	laptop, _, _ := create(t, tr)
	if got := laptop.PortChoices(); len(got) != 0 {
		t.Fatalf("at first %+v", got)
	}
	a := PortChoice{Kakel: "dev1", Name: "T3 Code", AtStart: true}
	b := PortChoice{Kakel: "dev2", Name: "T3 Code", AtStart: true}
	for _, c := range []PortChoice{a, b} {
		if err := laptop.SetPortChoice(c); err != nil {
			t.Fatal(err)
		}
	}
	if got := laptop.PortChoices(); !slices.Equal(got, []PortChoice{a, b}) {
		t.Fatalf("kept %+v", got)
	}
	// Not at start: forgotten.
	if err := laptop.SetPortChoice(PortChoice{Kakel: "dev2", Name: "T3 Code"}); err != nil {
		t.Fatal(err)
	}
	if got := laptop.PortChoices(); !slices.Equal(got, []PortChoice{a}) {
		t.Fatalf("after off %+v", got)
	}
}
