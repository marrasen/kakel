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
	} {
		n := cur.Next()
		c.edit(&n)
		if got := HubChangeOf(cur, &n); got != c.want {
			t.Errorf("%s: %v, want %v", name, got, c.want)
		}
	}
}

// Only the old hub or the recovery code settles another hub in its place,
// whoever the version comes from. One more hub is settled when a hub the
// roster names brought it.
func TestWhoMayNameAHub(t *testing.T) {
	n, cur, cert, key := hubbed(t)
	pin := cur.Relays[0].Pin
	replace := func(r *Roster) { r.Relays = []Relay{other(t)} }
	widen := func(r *Roster) { r.Relays = append(r.Relays, other(t)) }
	admin, code := pubOf(n.adminA), pubOf(n.code.AdminKey())

	_, taken := next(t, cur, n.adminA, replace)
	if SettledHubs(cur, taken, admin, pin) {
		t.Error("an admin key alone put another hub in the place of the old one")
	}
	if !SettledHubs(cur, taken, code, nil) {
		t.Error("the recovery code can't name a new hub")
	}
	_, wide := next(t, cur, n.adminA, widen)
	if SettledHubs(cur, wide, admin, nil) || SettledHubs(cur, wide, admin, other(t).Pin) {
		t.Error("a second hub was taken from a stranger")
	}
	if !SettledHubs(cur, wide, admin, pin) {
		t.Error("a second hub wasn't taken from the hub known")
	}

	// The old hub's yes.
	yes := func(prev *Roster, cert []byte, key ed25519.PrivateKey, signed, named Relay) *Roster {
		_, r := next(t, cur, n.adminA, func(r *Roster) {
			c, err := ConsentTo(prev, cert, key, [][]byte{signed.Pin})
			if err != nil {
				t.Fatal(err)
			}
			r.Relays, r.HubConsent = []Relay{named}, c
		})
		return r
	}
	a, b := other(t), other(t)
	if !SettledHubs(cur, yes(cur, cert, key, a, a), admin, nil) {
		t.Error("the old hub's yes doesn't count")
	}
	if SettledHubs(cur, yes(cur, cert, key, a, b), admin, nil) {
		t.Error("the old hub's yes to one hub counted for another")
	}
	_, strange, _ := hubCert(t)
	if SettledHubs(cur, yes(cur, cert, strange, a, a), admin, nil) {
		t.Error("a yes signed by another key counted")
	}
	// A yes to the version after an older one.
	_, later := next(t, cur, n.adminA, nil)
	_, reused := next(t, later, n.adminA, func(r *Roster) {
		r.Relays = []Relay{a}
		r.HubConsent = yes(cur, cert, key, a, a).HubConsent
	})
	if SettledHubs(later, reused, admin, nil) {
		t.Error("a yes given before was used again")
	}
	// A yes signed, and well, by a hub the roster doesn't name.
	wc, wk, _ := hubCert(t)
	_, forged := next(t, cur, n.adminA, func(r *Roster) {
		sig, err := sign(wk, domainHubConsent, cur.Network, consentOver(cur.Hash(), [][]byte{a.Pin}))
		if err != nil {
			t.Fatal(err)
		}
		r.Relays, r.HubConsent = []Relay{a}, &HubConsent{Cert: wc, Sig: sig}
	})
	if SettledHubs(cur, forged, admin, nil) {
		t.Error("a stranger's hub said yes, and it counted")
	}
	// A certificate the roster doesn't pin gives none.
	oc, ok, _ := hubCert(t)
	if _, err := ConsentTo(cur, oc, ok, nil); !errors.Is(err, ErrConsent) {
		t.Errorf("a stranger's hub said yes: %v", err)
	}
}

// The yes is for one version: the next leaves it out. The copy a store
// hands out keeps it.
func TestConsentIsForOneVersion(t *testing.T) {
	n, cur, cert, key := hubbed(t)
	a := other(t)
	sr, r := next(t, cur, n.adminA, func(r *Roster) {
		r.HubConsent, _ = ConsentTo(cur, cert, key, [][]byte{a.Pin})
		r.Relays = []Relay{a}
	})
	if nx := r.Next(); nx.HubConsent != nil {
		t.Error("the next version carries the old hub's yes")
	}
	if c := r.clone(); c.HubConsent == nil || !Consented(cur, c) {
		t.Error("a copy lost the old hub's yes")
	}
	back, err := Verify(cur, sr)
	if err != nil || !Consented(cur, back) {
		t.Fatalf("read back, the old hub's yes is gone: %v", err)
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
	if err := s.PutRosterIf(sr, func(c, nx *Roster, _ ed25519.PublicKey) error {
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
