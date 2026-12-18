package network

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"errors"
	"math/big"
	"testing"
)

// hubCert is a hub's certificate, its key and its pin.
func hubCert(t *testing.T) ([]byte, ed25519.PrivateKey, []byte) {
	t.Helper()
	_, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{SerialNumber: big.NewInt(1)}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, key.Public(), key)
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(der)
	return der, key, sum[:]
}

// hubbed is a network whose only relay is a hub with the certificate of
// key.
func hubbed(t *testing.T) (n *nw, cur *Roster, cert []byte, key ed25519.PrivateKey) {
	t.Helper()
	n = newNet(t)
	cert, key, pin := hubCert(t)
	_, cur = next(t, n.r1, n.adminA, func(r *Roster) {
		r.DoorKey = make([]byte, DoorKeySize)
		r.Relays = []Relay{{Address: HubAddress(), Pin: pin, Hub: &Hub{Device: n.desktop.dev.ID, Port: 24000, Hosts: []string{"home.example"}}}}
	})
	return n, cur, cert, key
}

// other is another hub, as a thief's or the new one.
func other(t *testing.T) Relay {
	_, _, pin := hubCert(t)
	return Relay{Address: HubAddress(), Pin: pin, Hub: &Hub{Port: 24001}}
}

// What a version does to the hubs, by what it changes.
func TestHubChangeOf(t *testing.T) {
	_, cur, _, _ := hubbed(t)
	for name, c := range map[string]struct {
		edit func(*Roster)
		want HubChange
	}{
		"nothing":           {func(*Roster) {}, HubSame},
		"a device goes":     {func(r *Roster) { r.Drop(r.Devices[2].ID) }, HubSame},
		"another in place":  {func(r *Roster) { r.Relays = []Relay{other(t)} }, HubReplaced},
		"the pin alone":     {func(r *Roster) { r.Relays[0].Pin = other(t).Pin }, HubReplaced},
		"no hub left":       {func(r *Roster) { r.Relays = nil }, HubReplaced},
		"a plain relay now": {func(r *Roster) { r.Relays = []Relay{{Address: "x.example:1", Pin: other(t).Pin}} }, HubReplaced},
		"one more":          {func(r *Roster) { r.Relays = append(r.Relays, other(t)) }, HubWidened},
		"another host":      {func(r *Roster) { r.Relays[0].Hub.Hosts = []string{"thief.example"} }, HubWidened},
		"another port":      {func(r *Roster) { r.Relays[0].Hub.Port++ }, HubWidened},
		"TCP":               {func(r *Roster) { r.Relays[0].Hub.TCP = true }, HubWidened},
		"another kakel's":   {func(r *Roster) { r.Relays[0].Hub.Device = r.Devices[0].ID }, HubWidened},
		"a hub no more":     {func(r *Roster) { r.Relays[0].Hub = nil }, HubReplaced},
	} {
		n := cur.Next()
		c.edit(&n)
		if got := HubChangeOf(cur, &n); got != c.want {
			t.Errorf("%s: %v, want %v", name, got, c.want)
		}
	}
}

// With two relays, taking a hub off needs its yes though another stays,
// and a plain relay goes as before.
func TestDroppingAHubNeedsItsYes(t *testing.T) {
	_, cur, _, _ := hubbed(t)
	cur.Relays = append(cur.Relays, other(t), Relay{Address: "x.example:1", Pin: other(t).Pin})
	for name, c := range map[string]struct {
		edit func(*Roster)
		want HubChange
	}{
		"a hub goes":                           {func(r *Roster) { r.Relays = r.Relays[1:] }, HubReplaced},
		"a plain relay goes":                   {func(r *Roster) { r.Relays = r.Relays[:2] }, HubWidened},
		"a hub made a plain relay, to go next": {func(r *Roster) { r.Relays[0].Hub = nil }, HubReplaced},
	} {
		n := cur.Next()
		c.edit(&n)
		if got := HubChangeOf(cur, &n); got != c.want {
			t.Errorf("%s: %v, want %v", name, got, c.want)
		}
	}
}

// Only the hub taken off, or the recovery code, settles another hub in its
// place, whoever the version comes from. One more hub is settled when a hub
// the roster names brought it.
func TestWhoMayNameAHub(t *testing.T) {
	n, cur, cert, key := hubbed(t)
	pin := cur.Relays[0].Pin
	a := other(t)
	replace := func(r *Roster) { r.Relays = []Relay{a} }
	widen := func(r *Roster) { r.Relays = append(r.Relays, other(t)) }

	taken, tr := next(t, cur, n.adminA, replace)
	if SettledHubs(cur, tr, taken, pin) {
		t.Error("an admin key alone put another hub in the place of the old one")
	}
	if sr, r := next(t, cur, n.code.AdminKey(), replace); !SettledHubs(cur, r, sr, nil) {
		t.Error("the recovery code can't name a new hub")
	}
	wide, wr := next(t, cur, n.adminA, widen)
	if SettledHubs(cur, wr, wide, nil) || SettledHubs(cur, wr, wide, other(t).Pin) {
		t.Error("a second hub was taken from a stranger")
	}
	if !SettledHubs(cur, wr, wide, pin) {
		t.Error("a second hub wasn't taken from the hub known")
	}

	// The old hub's yes, over the whole version.
	yes, err := SayYes(cur, tr, cert, key)
	if err != nil {
		t.Fatal(err)
	}
	with := func(sr SignedRoster, y *HubYes) SignedRoster { sr.Yes = y; return sr }
	if !SettledHubs(cur, tr, with(taken, yes), nil) {
		t.Error("the old hub's yes doesn't count")
	}
	for what, edit := range map[string]func(*Roster){
		"another hub":           func(r *Roster) { r.Relays = []Relay{other(t)} },
		"another device's":      func(r *Roster) { replace(r); r.Relays[0].Hub = &Hub{Device: r.Devices[0].ID, Port: 24001} },
		"another address":       func(r *Roster) { replace(r); r.Relays[0].Hub = &Hub{Port: 24001, Hosts: []string{"thief.example"}} },
		"another WireGuard key": func(r *Roster) { replace(r); r.Relays[0].WireGuard = &RelayWG{Key: make([]byte, 32), Port: 24001} },
	} {
		sr, r := next(t, cur, n.adminA, edit)
		if SettledHubs(cur, r, with(sr, yes), nil) {
			t.Errorf("the old hub's yes to one version counted for one with %s", what)
		}
	}
	// A yes by a stranger's certificate, and by the right one signed with
	// another key.
	sc, strange, _ := hubCert(t)
	if _, err := SayYes(cur, tr, sc, strange); !errors.Is(err, ErrNoYes) {
		t.Errorf("a stranger's hub said yes: %v", err)
	}
	sig, err := sign(strange, domainHubConsent, cur.Network, tr.hash)
	if err != nil {
		t.Fatal(err)
	}
	for what, c := range map[string][]byte{"a stranger's hub": sc, "another key": cert} {
		if SettledHubs(cur, tr, with(taken, &HubYes{Cert: c, Sig: sig}), nil) {
			t.Errorf("a yes by %s counted", what)
		}
	}
	// A version that leaves the hub gets none.
	if _, err := SayYes(cur, wr, cert, key); !errors.Is(err, ErrNoYes) {
		t.Errorf("yes to a version that leaves the hub: %v", err)
	}
}

// Another hub of the network can't say yes for the one that goes.
func TestAnotherHubSaysNoYes(t *testing.T) {
	n, cur, _, _ := hubbed(t)
	cert2, key2, pin2 := hubCert(t)
	_, two := next(t, cur, n.adminA, func(r *Roster) {
		r.Relays = append(r.Relays, Relay{Address: HubAddress(), Pin: pin2, Hub: &Hub{Port: 24002}})
	})
	stay := two.Relays[1]
	for what, edit := range map[string]func(*Roster){
		"put another in its place": func(r *Roster) { r.Relays = []Relay{other(t), stay} },
		"took it off":              func(r *Roster) { r.Relays = []Relay{stay} },
	} {
		sr, r := next(t, two, n.adminA, edit)
		if _, err := SayYes(two, r, cert2, key2); !errors.Is(err, ErrNoYes) {
			t.Errorf("the hub that stays said yes to one that %s: %v", what, err)
		}
		sig, err := sign(key2, domainHubConsent, two.Network, r.hash)
		if err != nil {
			t.Fatal(err)
		}
		sr.Yes = &HubYes{Cert: cert2, Sig: sig}
		if SettledHubs(two, r, sr, pin2) {
			t.Errorf("the yes of the hub that stays counted for a version that %s", what)
		}
	}
}

// A store keeps the old hub's yes beside its version, takes one it lacked,
// and keeps none that is no yes.
func TestTheStoreKeepsTheYes(t *testing.T) {
	n, cur, cert, key := hubbed(t)
	s, err := OpenStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := s.StartRoster(n.v1, n.r1); err != nil {
		t.Fatal(err)
	}
	v2, _, err := Sign(func() Roster { x := *cur; return x }(), n.adminA)
	if err != nil {
		t.Fatal(err)
	}
	a := other(t)
	v3, r3 := next(t, cur, n.adminA, func(r *Roster) { r.Relays = []Relay{a} })
	yes, err := SayYes(cur, r3, cert, key)
	if err != nil {
		t.Fatal(err)
	}
	bad := v3
	bad.Yes = &HubYes{Cert: yes.Cert, Sig: make([]byte, 64)}
	kept := func() *HubYes {
		rs, err := s.Rosters(2)
		if err != nil || len(rs) != 1 {
			t.Fatalf("%d versions: %v", len(rs), err)
		}
		return rs[0].Yes
	}
	if err := errors.Join(s.PutRoster(v2), s.PutRoster(bad)); err != nil {
		t.Fatal(err)
	}
	if kept() != nil {
		t.Error("a yes that is none was kept, and would be handed on")
	}
	good := v3
	good.Yes = yes
	if err := s.PutRoster(good); err != nil {
		t.Fatal(err)
	}
	if y := kept(); y == nil || !Consented(cur, r3, y) {
		t.Error("the old hub's yes to a version held wasn't kept")
	}
	if err := s.PutRoster(v3); err != nil || kept() == nil {
		t.Errorf("the same version without it took the yes away: %v", err)
	}
}

// The gate is asked about a version on top, and a no leaves the chain.
func TestPutRosterIf(t *testing.T) {
	n, cur, _, _ := hubbed(t)
	s, err := OpenStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := s.StartRoster(n.v1, n.r1); err != nil {
		t.Fatal(err)
	}
	sr, _, err := Sign(func() Roster { x := *cur; return x }(), n.adminA)
	if err != nil {
		t.Fatal(err)
	}
	no := errors.New("no")
	if err := s.PutRosterIf(sr, func(c, nx *Roster, _ SignedRoster) error {
		if c.Version != 1 || nx.Version != 2 {
			t.Errorf("asked about %d after %d", nx.Version, c.Version)
		}
		return no
	}); !errors.Is(err, no) {
		t.Fatalf("got %v", err)
	}
	if r, _, _ := s.Roster(); r.Version != 1 {
		t.Errorf("the version turned down was kept: %d", r.Version)
	}
}

// The recovery code is found in the whole sheet, its lines kept or lost.
func TestFindRecoveryCode(t *testing.T) {
	c, err := NewRecoveryCode()
	if err != nil {
		t.Fatal(err)
	}
	for _, text := range []string{
		c.String(), "Recovery sheet for Home\nYour home: home.example.net\nCode: " + c.String() + "\nKeep it on paper.\n",
		"Recovery sheet for Home Your home: home.example.net Code: " + c.String() + " Keep it on paper.",
	} {
		if got, err := FindRecoveryCode(text); err != nil || got != c {
			t.Errorf("%q: %v", text, err)
		}
	}
	if _, err := FindRecoveryCode("Recovery sheet for Home"); !errors.Is(err, ErrBadCode) {
		t.Errorf("a sheet with no code: %v", err)
	}
}
