package network

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/json/jsontext"
	json "encoding/json/v2"
	"errors"
	"fmt"
	"net/netip"
	"slices"
	"testing"
)

// wgKey is a fresh 32-byte WireGuard public key, as far as the roster
// can tell.
func wgKey(t testing.TB) []byte {
	t.Helper()
	k := make([]byte, 32)
	if _, err := rand.Read(k); err != nil {
		t.Fatal(err)
	}
	return k
}

// phoneNet is newNet with Home's relay running WireGuard, and a second
// relay, picard, running it too.
func phoneNet(t testing.TB) (n *nw, home, picard []byte, r2 *Roster) {
	t.Helper()
	n = newNet(t)
	home, picard = wgKey(t), wgKey(t)
	pin := sha256.Sum256([]byte("picard cert"))
	_, r2 = next(t, n.r1, n.adminA, func(r *Roster) {
		r.Relays[0].WireGuard = &RelayWG{Key: home, Port: 51820}
		r.Relays = append(r.Relays, Relay{Address: "picard.example:7443", Pin: pin[:],
			WireGuard: &RelayWG{Key: picard, Port: 51820}})
	})
	return n, home, picard, r2
}

func addrPort(s string) netip.AddrPort { return netip.MustParseAddrPort(s) }

// Each rule check() keeps for phones refuses a roster that breaks it.
func TestCheckRefusesWhatMustBeUnique(t *testing.T) {
	n, home, _, r2 := phoneNet(t)
	ph := func(addr string) Phone {
		return Phone{ID: NewID(), WireGuard: wgKey(t), Addr: netip.MustParseAddr(addr)}
	}
	entry := func(at string) PhoneAddr {
		return PhoneAddr{Addr: addrPort(at), Device: n.desktop.dev.ID, Port: "T3 Code", Via: [][]byte{home}}
	}
	for _, c := range []struct {
		name string
		edit func(r *Roster)
	}{
		{"two phones with one ID", func(r *Roster) {
			a, b := ph("10.98.98.2"), ph("10.98.98.3")
			b.ID = a.ID
			r.Phones = []Phone{a, b}
		}},
		{"a phone with a device's ID", func(r *Roster) {
			p := ph("10.98.98.2")
			p.ID = n.laptop.dev.ID
			r.Phones = []Phone{p}
		}},
		{"a phone with a device's ID prefix", func(r *Roster) {
			p := ph("10.98.98.2")
			p.ID = IDPrefix(n.server.dev.ID) + NewID()[:16]
			r.Phones = []Phone{p}
		}},
		{"one WireGuard key on two phones", func(r *Roster) {
			a, b := ph("10.98.98.2"), ph("10.98.98.3")
			b.WireGuard = slices.Clone(a.WireGuard)
			r.Phones = []Phone{a, b}
		}},
		{"a phone with a relay's WireGuard key", func(r *Roster) {
			p := ph("10.98.98.2")
			p.WireGuard = slices.Clone(home)
			r.Phones = []Phone{p}
		}},
		{"one WireGuard key on two relays", func(r *Roster) {
			r.Relays[1].WireGuard.Key = slices.Clone(home)
		}},
		{"two phones at one address", func(r *Roster) {
			r.Phones = []Phone{ph("10.98.98.2"), ph("10.98.98.2")}
		}},
		{"two phones at 10.98.98.2 and ::ffff:10.98.98.2", func(r *Roster) {
			r.Phones = []Phone{ph("10.98.98.2"), ph("::ffff:10.98.98.2")}
		}},
		{"two entries on the same address and port", func(r *Roster) {
			r.PhoneAddrs = []PhoneAddr{entry("10.98.99.2:3773"), entry("10.98.99.2:3773")}
		}},
		{"two entries at 10.98.99.2 and ::ffff:10.98.99.2", func(r *Roster) {
			r.PhoneAddrs = []PhoneAddr{entry("10.98.99.2:3773"), entry("[::ffff:10.98.99.2]:3773")}
		}},
		{"two entries at 10.98.99.2 and a zoned ::ffff:10.98.99.2", func(r *Roster) {
			r.PhoneAddrs = []PhoneAddr{entry("10.98.99.2:3773"), entry("[::ffff:10.98.99.2%eth0]:3773")}
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			r := r2.Next()
			c.edit(&r)
			if _, _, err := Sign(r, n.adminA); !errors.Is(err, ErrMalformed) {
				t.Fatalf("signed: %v", err)
			}
			// Nor does a version signed past Sign's check verify.
			data, err := json.Marshal(r)
			if err != nil {
				t.Fatal(err)
			}
			sig, _ := sign(n.adminA, domainRoster, "", data)
			if _, err := Verify(r2, SignedRoster{Data: data, Signer: pubOf(n.adminA), Sig: sig}); !errors.Is(err, ErrMalformed) {
				t.Fatalf("verified: %v", err)
			}
		})
	}
	// Several ports share one address: one entry per address and port.
	_, r3 := next(t, r2, n.adminA, func(r *Roster) {
		r.PhoneAddrs = []PhoneAddr{entry("10.98.99.2:3773"), entry("10.98.99.2:22")}
	})
	if len(r3.LivePhoneAddrs()) != 2 {
		t.Fatalf("live entries: %+v", r3.LivePhoneAddrs())
	}
}

// A roster with entries readers can't use still verifies, and the
// readers skip exactly those.
func TestOutOfRangeEntriesVerifyAndAreSkipped(t *testing.T) {
	n, home, picard, r2 := phoneNet(t)
	good := Phone{ID: NewID(), WireGuard: wgKey(t), Addr: netip.MustParseAddr("10.98.98.2")}
	phones := []Phone{
		good,
		{ID: NewID(), WireGuard: wgKey(t), Addr: netip.MustParseAddr("10.98.97.5")},
		{ID: NewID(), Addr: netip.MustParseAddr("10.98.98.3")},
		{ID: NewID(), WireGuard: wgKey(t), Addr: netip.MustParseAddr("::ffff:10.98.98.4")},
		{ID: NewID(), WireGuard: wgKey(t)},
	}
	entry := func(at, port string) PhoneAddr {
		return PhoneAddr{Addr: addrPort(at), Device: n.desktop.dev.ID, Port: port, Via: [][]byte{home}}
	}
	var addrs []PhoneAddr
	live := map[string]bool{}
	for i := range 200 {
		e := entry(fmt.Sprintf("10.98.99.%d:%d", 2+i%250, 1000+i), fmt.Sprintf("port %d", i))
		switch i {
		case 3:
			e.Addr = addrPort("10.98.99.1:80")
		case 4:
			e.Addr = addrPort("10.98.99.9:443")
		case 5:
			e.Addr = addrPort("[::ffff:10.98.99.5]:3773")
		case 6:
			e.Addr = addrPort("10.98.99.9:53")
		case 7:
			e.Port = ""
		case 8:
			e.Name = "T3.desktop.kakel"
		case 9:
			e.Via = [][]byte{wgKey(t), home} // one unknown key, and Home's
		default:
			if i < MostPhoneAddrs {
				live[e.Port] = true
			}
		}
		addrs = append(addrs, e)
	}
	live["port 9"] = true
	s3, r3 := next(t, r2, n.adminA, func(r *Roster) {
		r.Phones = phones
		r.PhoneAddrs = addrs
	})
	if _, err := Verify(r2, s3); err != nil {
		t.Fatal(err)
	}
	if got := r3.LivePhones(); len(got) != 1 || got[0].ID != good.ID {
		t.Fatalf("live phones: %+v", got)
	}
	got := r3.LivePhoneAddrs()
	if len(got) != len(live) {
		t.Fatalf("%d live entries, want %d", len(got), len(live))
	}
	for _, e := range got {
		if !live[e.Port] {
			t.Fatalf("%s at %s is live", e.Port, e.Addr)
		}
		if e.Port == "port 9" && (len(e.Via) != 1 || !bytes.Equal(e.Via[0], home) || !e.Carries(home) || e.Carries(picard)) {
			t.Fatalf("the entry with an unknown key is carried by %x", e.Via)
		}
	}
}

// Readers drop a name two entries share, not the entries; a relay's
// WireGuard on no port is skipped, and so is it in every Via.
func TestReadersSkipNamesAndRelays(t *testing.T) {
	n, home, picard, r2 := phoneNet(t)
	_, r3 := next(t, r2, n.adminA, func(r *Roster) {
		r.Relays[1].WireGuard.Port = 0
		r.PhoneAddrs = []PhoneAddr{
			{Addr: addrPort("10.98.99.2:3773"), Device: n.desktop.dev.ID, Port: "T3 Code", Name: "t3.kakel", Via: [][]byte{home, picard}},
			{Addr: addrPort("10.98.99.3:3773"), Device: n.server.dev.ID, Port: "T3 Code", Name: "t3.kakel", Via: [][]byte{picard}},
			{Addr: addrPort("10.98.99.4:22"), Device: n.server.dev.ID, Port: "SSH", Name: "ssh.nas.kakel", Via: [][]byte{home}},
		}
	})
	if wg := r3.WireGuardRelays(); len(wg) != 1 || !bytes.Equal(wg[0].WireGuard.Key, home) {
		t.Fatalf("relays running WireGuard: %+v", wg)
	}
	got := r3.LivePhoneAddrs()
	if len(got) != 3 || got[0].Name != "" || got[1].Name != "" || got[2].Name != "ssh.nas.kakel" {
		t.Fatalf("names: %+v", got)
	}
	if len(got[0].Via) != 1 || len(got[1].Via) != 0 {
		t.Fatalf("via: %x, %x", got[0].Via, got[1].Via)
	}
	// The copies are the reader's own.
	got[0].Via = append(got[0].Via, picard)
	got[2].Via[0][0] ^= 1
	if !bytes.Equal(r3.PhoneAddrs[2].Via[0], home) {
		t.Fatal("changing what the reader returned changed the roster")
	}
}

// An entry naming a kakel the roster doesn't list, or a relay key no
// relay has, is well formed: it verifies, and the entry is dead.
func TestDanglingEntriesVerify(t *testing.T) {
	n, home, _, r2 := phoneNet(t)
	s3, r3 := next(t, r2, n.adminA, func(r *Roster) {
		r.PhoneAddrs = []PhoneAddr{
			{Addr: addrPort("10.98.99.2:3773"), Device: NewID(), Port: "T3 Code", Via: [][]byte{home}},
			{Addr: addrPort("10.98.99.3:3773"), Device: n.desktop.dev.ID, Port: "T3 Code", Via: [][]byte{wgKey(t)}},
			{Addr: addrPort("10.98.99.4:3773"), Device: n.desktop.dev.ID, Port: "T3 Code", Via: [][]byte{{1, 2}}},
		}
	})
	if _, err := Verify(r2, s3); err != nil {
		t.Fatal(err)
	}
	got := r3.LivePhoneAddrs()
	if len(got) != 2 || len(got[0].Via) != 0 || len(got[1].Via) != 0 {
		t.Fatalf("live: %+v", got)
	}
}

// oldRelay and oldRoster are Relay and Roster as kakel had them before
// phones: a kakel of then reads a roster with phones into them.
type oldRelay struct {
	Address string         `json:"address"`
	Pin     []byte         `json:"pin"`
	Unknown jsontext.Value `json:",embed"`
}

type oldRoster struct {
	Format         int                 `json:"format"`
	Network        string              `json:"network"`
	Version        uint64              `json:"version"`
	Prev           []byte              `json:"prev,omitempty"`
	Devices        []Device            `json:"devices"`
	Admins         []ed25519.PublicKey `json:"admins"`
	RecoveryKey    ed25519.PublicKey   `json:"recoveryKey"`
	RecoveryBoxKey []byte              `json:"recoveryBoxKey"`
	Epoch          uint64              `json:"epoch"`
	KeyCheck       []byte              `json:"keyCheck"`
	Relays         []oldRelay          `json:"relays"`
	Unknown        jsontext.Value      `json:",embed"`
}

// A kakel of before phones keeps them in Unknown, signs them on, and the
// version it signs verifies here with every phone field as it was.
func TestAnOlderKakelSignsPhonesOn(t *testing.T) {
	n, home, _, r2 := phoneNet(t)
	s3, r3 := next(t, r2, n.adminA, func(r *Roster) {
		r.Phones = []Phone{{ID: NewID(), WireGuard: wgKey(t), Addr: netip.MustParseAddr("10.98.98.2")}}
		r.PhoneAddrs = []PhoneAddr{{Addr: addrPort("10.98.99.2:3773"), Device: n.desktop.dev.ID, Port: "T3 Code",
			Name: "t3.desktop.kakel", Via: [][]byte{home}}}
		r.PhoneNames = true
	})
	var old oldRoster
	if err := decodeStrict(s3.Data, &old); err != nil {
		t.Fatal(err)
	}
	if len(old.Unknown) == 0 || len(old.Relays[0].Unknown) == 0 {
		t.Fatal("the older kakel kept nothing of the phones")
	}
	old.Version++
	old.Prev = r3.Hash()
	data, err := json.Marshal(old)
	if err != nil {
		t.Fatal(err)
	}
	sig, _ := sign(n.adminB, domainRoster, "", data)
	r4, err := Verify(r3, SignedRoster{Data: data, Signer: pubOf(n.adminB), Sig: sig})
	if err != nil {
		t.Fatal(err)
	}
	if !slices.EqualFunc(r4.Phones, r3.Phones, func(a, b Phone) bool {
		return a.ID == b.ID && a.Addr == b.Addr && bytes.Equal(a.WireGuard, b.WireGuard)
	}) || len(r4.PhoneAddrs) != 1 || r4.PhoneAddrs[0].Name != "t3.desktop.kakel" || !r4.PhoneNames {
		t.Fatalf("phones after the older kakel: %+v, %+v", r4.Phones, r4.PhoneAddrs)
	}
	for i, rl := range r4.Relays {
		if !bytes.Equal(rl.WireGuard.Key, r3.Relays[i].WireGuard.Key) {
			t.Fatalf("relay %d's WireGuard is %+v", i, rl.WireGuard)
		}
	}
}

// A roster without phones encodes byte for byte as before them.
func TestNoPhonesEncodesAsBefore(t *testing.T) {
	n := newNet(t)
	r := n.r1.Next()
	now, err := json.Marshal(r)
	if err != nil {
		t.Fatal(err)
	}
	old := oldRoster{Format: r.Format, Network: r.Network, Version: r.Version, Prev: r.Prev, Devices: r.Devices,
		Admins: r.Admins, RecoveryKey: r.RecoveryKey, RecoveryBoxKey: r.RecoveryBoxKey, Epoch: r.Epoch, KeyCheck: r.KeyCheck}
	for _, rl := range r.Relays {
		old.Relays = append(old.Relays, oldRelay{Address: rl.Address, Pin: rl.Pin})
	}
	before, err := json.Marshal(old)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(now, before) {
		t.Fatalf("now:    %s\nbefore: %s", now, before)
	}
}

// Next copies every phone field: editing the copy leaves the version it
// came from as it was.
func TestNextCopiesPhones(t *testing.T) {
	n, home, _, r2 := phoneNet(t)
	_, r3 := next(t, r2, n.adminA, func(r *Roster) {
		r.Phones = []Phone{{ID: NewID(), WireGuard: wgKey(t), Addr: netip.MustParseAddr("10.98.98.2"), Unknown: jsontext.Value(`{"device":"x"}`)}}
		r.PhoneAddrs = []PhoneAddr{{Addr: addrPort("10.98.99.2:3773"), Device: n.desktop.dev.ID, Port: "T3 Code",
			Via: [][]byte{home}, Unknown: jsontext.Value(`{"later":1}`)}}
		r.Relays[0].WireGuard.Unknown = jsontext.Value(`{"later":2}`)
	})
	before, _ := json.Marshal(r3)
	c := r3.Next()
	c.Phones[0].WireGuard[0] ^= 1
	c.Phones[0].Unknown[2] = 'X'
	c.PhoneAddrs[0].Via[0][0] ^= 1
	c.PhoneAddrs[0].Unknown[2] = 'X'
	c.Relays[0].WireGuard.Key[0] ^= 1
	c.Relays[0].WireGuard.Port = 1
	c.Relays[0].WireGuard.Unknown[2] = 'X'
	if after, _ := json.Marshal(r3); !bytes.Equal(before, after) {
		t.Fatalf("editing Next's copy changed the roster:\n%s\n%s", before, after)
	}
}

// A device of a role this kakel doesn't know, as a phone one day, gets
// no wrapped data key.
func TestWrapForAllSkipsRolesItDoesntKnow(t *testing.T) {
	n := newNet(t)
	phone := newMember(t, "phone")
	_, r2 := next(t, n.r1, n.adminA, func(r *Roster) { r.Devices = append(r.Devices, phone.dev) })
	w, err := WrapForAll(r2, n.key)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := w.Devices[phone.dev.ID]; ok || len(w.Devices) != 3 || len(w.Recovery) == 0 {
		t.Fatalf("wrapped for %d devices, the phone too: %v", len(w.Devices), ok)
	}
	if ReadsData(phone.dev) || !ReadsData(n.laptop.dev) || !ReadsData(n.server.dev) {
		t.Fatal("ReadsData")
	}
}

func TestNotPublic(t *testing.T) {
	was := LookupHost
	t.Cleanup(func() { LookupHost = was })
	LookupHost = func(_ context.Context, host string) ([]netip.Addr, error) {
		switch host {
		case "inside.example.net":
			return []netip.Addr{netip.MustParseAddr("10.0.0.5")}, nil
		case "home.example.net":
			return []netip.Addr{netip.MustParseAddr("203.0.113.7")}, nil
		}
		return nil, errors.New("no such host")
	}
	for _, h := range []string{"192.168.1.5", "100.101.102.103", "169.254.1.1", "127.0.0.1", "nas", "nas.local",
		"box.home.arpa", "inside.example.net", "localhost", "router.lan", "db.internal", "fe80::1", "::1", "0.0.0.0",
		"192.168.1.5:7443", "[fd00::1]:7443", "::ffff:192.168.1.5",
		"64:ff9b::c0a8:105", "64:ff9b::808:808", "64:ff9b:1::1", "192.0.0.8", "198.18.0.1", "198.19.255.254",
		"240.0.0.1", "255.255.255.254", "255.255.255.255"} {
		if !NotPublic(h) {
			t.Errorf("%s is public", h)
		}
	}
	for _, h := range []string{"203.0.113.7", "home.example.net", "home.example.net:7443", "2001:db8::1", "8.8.8.8",
		"192.0.1.1", "198.17.255.255", "198.20.0.1", "2606:4700::1", "64:ff9c::1"} {
		if NotPublic(h) {
			t.Errorf("%s is not public", h)
		}
	}
}

// RelayName is the first label of the relay's host, or the whole
// address when that is an IP; TunnelName makes a WireGuard app's tunnel name
// of it.
func TestRelayAndTunnelNames(t *testing.T) {
	for _, c := range []struct {
		rl   Relay
		want string
	}{
		{Relay{Address: "picard.example.net:7443", WireGuard: &RelayWG{}}, "picard"},
		{Relay{Address: "picard.example.net:7443"}, "picard"},
		{Relay{Address: "192.168.1.10:7443"}, "192.168.1.10"},
		{Relay{Address: "[2001:db8::1]:7443"}, "2001:db8::1"},
	} {
		if got := RelayName(c.rl); got != c.want {
			t.Errorf("RelayName(%+v) = %q, not %q", c.rl, got, c.want)
		}
	}
	for in, want := range map[string]string{
		"Home": "home", "picard": "picard", "My home box": "my-home-box", "  Ålands nät!  ": "lands-n-t",
		"a very long relay name": "a-very-long-rel", "!!!": "kakel", "192.168.1.10": "192-168-1-10",
	} {
		if got := TunnelName(in); got != want {
			t.Errorf("TunnelName(%q) = %q, not %q", in, got, want)
		}
	}
}

// Two relays are never called the same, and neither are their tunnels:
// a name two share is made longer.
func TestRelayNamesAreTheirOwn(t *testing.T) {
	for _, c := range []struct{ addrs, names, tunnels []string }{
		{[]string{"home.example.net:7443", "picard.example.net:7443"}, []string{"home", "picard"}, []string{"home", "picard"}},
		{[]string{"kakel.a.net:7443", "kakel.b.net:7443", "picard.b.net:7443"}, []string{"kakel.a.net", "kakel.b.net", "picard"},
			[]string{"kakel-a-net", "kakel-b-net", "picard"}},
		{[]string{"localhost:4001", "localhost:4002"}, []string{"localhost:4001", "localhost:4002"}, []string{"localhost-4001", "localhost-4002"}},
		{[]string{"averylongrelayname1.net:1", "averylongrelayname2.net:1"}, []string{"averylongrelayname1", "averylongrelayname2"},
			[]string{"averylongrelayn", "averylongrela-2"}},
	} {
		r := &Roster{}
		for _, a := range c.addrs {
			r.Relays = append(r.Relays, Relay{Address: a})
		}
		if got := r.RelayNames(); !slices.Equal(got, c.names) {
			t.Errorf("%v are called %q, not %q", c.addrs, got, c.names)
		}
		if got := r.TunnelNames(); !slices.Equal(got, c.tunnels) {
			t.Errorf("%v have the tunnels %q, not %q", c.addrs, got, c.tunnels)
		}
	}
}
