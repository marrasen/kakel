package network

import (
	"bytes"
	"crypto/ed25519"
	"encoding/json/jsontext"
	json "encoding/json/v2"
	"errors"
	"strings"
	"testing"
	"time"
)

// withHub signs the version after cur with the relay's hub and the door
// key.
func withHub(t *testing.T, n *nw, cur *Roster, tcp bool) (SignedRoster, *Roster) {
	t.Helper()
	return next(t, cur, n.adminA, func(r *Roster) {
		r.DoorKey = bytes.Repeat([]byte{9}, DoorKeySize)
		r.Relays[0].Hub = &Hub{Port: 51820, Hosts: []string{"home.example"}, TCP: tcp}
	})
}

// A roster's hub and door key are checked, kept by Next, and the door key
// never changes once set.
func TestRosterHub(t *testing.T) {
	n := newNet(t)
	v2, r2 := withHub(t, n, n.r1, true)
	if _, err := Verify(n.r1, v2); err != nil {
		t.Fatal(err)
	}
	if r2.Relays[0].Hub == nil || r2.Relays[0].Hub.Port != 51820 || len(r2.DoorKey) != DoorKeySize {
		t.Fatalf("read back as %+v", r2.Relays[0])
	}
	nx := r2.Next()
	if nx.Relays[0].Hub == r2.Relays[0].Hub || !bytes.Equal(nx.DoorKey, r2.DoorKey) {
		t.Error("Next shares the hub, or dropped the door key")
	}

	for name, edit := range map[string]func(*Roster){
		"no door key":       func(r *Roster) { r.DoorKey = nil },
		"a short door key":  func(r *Roster) { r.DoorKey = r.DoorKey[:8] },
		"no port":           func(r *Roster) { r.Relays[0].Hub.Port = 0 },
		"a port too high":   func(r *Roster) { r.Relays[0].Hub.Port = 70000 },
		"a host with ports": func(r *Roster) { r.Relays[0].Hub.Hosts = []string{"home.example:1"} },
		"a host twice":      func(r *Roster) { r.Relays[0].Hub.Hosts = []string{"a.example", "a.example"} },
		"a bad device":      func(r *Roster) { r.Relays[0].Hub.Device = "nope" },
		"too many hosts": func(r *Roster) {
			r.Relays[0].Hub.Hosts = strings.Split("a b c d e f g h i", " ")
		},
	} {
		r := r2.Next()
		r.Relays[0].Hub = r.Relays[0].Hub.clone()
		edit(&r)
		if _, _, err := Sign(r, n.adminA); !errors.Is(err, ErrMalformed) {
			t.Errorf("%s: %v", name, err)
		}
	}

	v3, _ := next(t, r2, n.adminA, func(r *Roster) { r.DoorKey = bytes.Repeat([]byte{8}, DoorKeySize) })
	if _, err := Verify(r2, v3); !errors.Is(err, ErrDoorChanged) {
		t.Errorf("a new door key: %v", err)
	}
}

// beta31Relay and beta31Roster are network.Relay and network.Roster as
// kakel v0.12.2-beta.31 has them, before hubs: what an older kakel reads
// a roster into, and signs on.
type beta31Relay struct {
	Address   string         `json:"address"`
	Pin       []byte         `json:"pin"`
	WireGuard *RelayWG       `json:"wireguard,omitzero"`
	Unknown   jsontext.Value `json:",embed"`
}

type beta31Roster struct {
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
	Relays         []beta31Relay       `json:"relays"`
	Phones         []Phone             `json:"phones,omitempty"`
	PhoneAddrs     []PhoneAddr         `json:"phoneAddrs,omitempty"`
	PhoneNames     bool                `json:"phoneNames,omitzero"`
	Unknown        jsontext.Value      `json:",embed"`
}

// An older kakel, which knows nothing of hubs, keeps a roster's hub and
// door key and signs them on into the version it makes, and this kakel
// reads them back whole.
func TestOlderKakelCarriesTheHub(t *testing.T) {
	n := newNet(t)
	v2, r2 := withHub(t, n, n.r1, false)
	var old beta31Roster
	if err := json.Unmarshal(v2.Data, &old); err != nil {
		t.Fatal(err)
	}
	// The older kakel adds a device, as an approve does, and signs.
	old.Version++
	old.Prev = r2.Hash()
	old.Devices = append(old.Devices, newMember(t, RoleServer).dev)
	data, err := json.Marshal(old, json.Deterministic(true))
	if err != nil {
		t.Fatal(err)
	}
	sig, _ := sign(n.adminB, domainRoster, "", data)
	v3 := SignedRoster{Data: data, Signer: pubOf(n.adminB), Sig: sig}
	r3, err := Verify(r2, v3)
	if err != nil {
		t.Fatalf("the older kakel's version: %v", err)
	}
	if h := r3.Relays[0].Hub; h == nil || h.Port != 51820 || len(h.Hosts) != 1 || h.TCP || !bytes.Equal(r3.DoorKey, r2.DoorKey) {
		t.Errorf("lost: %+v, door key %x", h, r3.DoorKey)
	}
	if len(r3.Devices) != len(r2.Devices)+1 {
		t.Error("the older kakel's own change is lost")
	}
}

// An invite carries the door key and where the hubs answer at home; one
// to a network an older kakel can't reach starts kakelnet2., which an
// older kakel says needs a newer one.
func TestInviteToAHub(t *testing.T) {
	n := newNet(t)
	_, withTCP := withHub(t, n, n.r1, true)
	inv, err := NewInvite(withTCP, RoleAdmin, time.Minute, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	inv.HubLAN = []HubLAN{{Relay: withTCP.Relays[0].Address, Addrs: []string{"192.168.1.5:51820"}}}
	s := inv.String()
	if !strings.HasPrefix(s, "kakelnet1.") {
		t.Errorf("a network with TCP left: %.12s", s)
	}
	back, err := ParseInvite(s)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(back.DoorKey, withTCP.DoorKey) || len(back.LANOf(withTCP.Relays[0].Address)) != 1 || back.Relays[0].Hub == nil {
		t.Errorf("read back as %+v", back)
	}

	_, udpOnly := withHub(t, n, n.r1, false)
	inv2, err := NewInvite(udpOnly, RoleServer, time.Minute, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	s2 := inv2.String()
	if !strings.HasPrefix(s2, "kakelnet2.") {
		t.Errorf("a network over UDP alone: %.12s", s2)
	}
	if _, err := ParseInvite(s2); err != nil {
		t.Errorf("this kakel reads it: %v", err)
	}
	// What an older kakel does with it: it knows kakelnet1. alone.
	if _, err := beta31ParseInvite(s2); !errors.Is(err, ErrNewerInvite) {
		t.Errorf("an older kakel: %v", err)
	}
}

// beta31ParseInvite is ParseInvite's start as v0.12.2-beta.31 has it.
func beta31ParseInvite(s string) (Invite, error) {
	s = strings.TrimSpace(s)
	if !strings.HasPrefix(s, "kakelnet1.") {
		if strings.HasPrefix(s, "kakelnet") {
			return Invite{}, ErrNewerInvite
		}
		return Invite{}, ErrNotInvite
	}
	return ParseInvite(s)
}

// A hub's made-up address is never dialled, and it is called by its
// public host.
func TestHubAddress(t *testing.T) {
	a := HubAddress()
	if !MadeUp(a) || a == HubAddress() || !strings.HasSuffix(a, ".invalid:1") {
		t.Errorf("%s", a)
	}
	rl := Relay{Address: a, Hub: &Hub{Port: 51820, Hosts: []string{"home.example.net"}}}
	if RelayName(rl) != "home" || rl.Where() != "home.example.net, UDP port 51820" || rl.HasTCP() {
		t.Errorf("%s, %s, %v", RelayName(rl), rl.Where(), rl.HasTCP())
	}
	if got := rl.HubAddrs(); len(got) != 1 || got[0] != "home.example.net:51820" {
		t.Errorf("%v", got)
	}
	old := Relay{Address: "home.example.net:7443", Hub: &Hub{Port: 51820, TCP: true}}
	if !old.HasTCP() || old.Where() != old.Address || !OlderReach([]Relay{old}) || OlderReach([]Relay{rl}) {
		t.Error("a relay that had TCP")
	}
	if w := (Relay{Address: a}).Where(); w != "the hub" {
		t.Errorf("a made-up name with no hub beside it is at %q", w)
	}
}

// Two hubs whose names alike are told apart by where they are, never by
// the made-up name, which means nothing to a person.
func TestRelayNamesNeverShowTheMadeUpName(t *testing.T) {
	r := &Roster{Relays: []Relay{
		{Address: HubAddress(), Hub: &Hub{Port: 51820, Hosts: []string{"home.example.net"}}},
		{Address: HubAddress(), Hub: &Hub{Port: 51821, Hosts: []string{"home.example.org"}}},
	}}
	names := r.RelayNames()
	for _, n := range names {
		if strings.Contains(n, ".invalid") {
			t.Errorf("a name shows the made-up address: %q", n)
		}
	}
	if names[0] == names[1] {
		t.Errorf("both are called %q", names[0])
	}
}
