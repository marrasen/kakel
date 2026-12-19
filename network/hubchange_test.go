package network

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"encoding/json/jsontext"
	"errors"
	"math/big"
	"reflect"
	"slices"
	"strings"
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
		"another host":      {func(r *Roster) { r.Relays[0].Hub.Hosts = []string{"thief.example"} }, HubReplaced},
		"another port":      {func(r *Roster) { r.Relays[0].Hub.Port++ }, HubReplaced},
		"TCP":               {func(r *Roster) { r.Relays[0].Hub.TCP = true }, HubReplaced},
		"another kakel's":   {func(r *Roster) { r.Relays[0].Hub.Device = r.Devices[0].ID }, HubReplaced},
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

// entryChange is one field of a hub's entry, and an edit that changes it.
type entryChange struct {
	field string
	edit  func(*Relay)
}

// entryChanges are edits of every field of a relay's entry, its hub's and
// its WireGuard's, found by reflection: one added later is in here too.
func entryChanges(t *testing.T) []entryChange {
	t.Helper()
	var out []entryChange
	walk := func(in string, typ reflect.Type, at func(*Relay) reflect.Value) {
		for i := range typ.NumField() {
			f := typ.Field(i)
			if f.Type == reflect.TypeFor[*Hub]() || f.Type == reflect.TypeFor[*RelayWG]() {
				// Walked on its own, and here taken away.
				out = append(out, entryChange{in + f.Name, func(rl *Relay) { at(rl).Field(i).SetZero() }})
				continue
			}
			out = append(out, entryChange{in + f.Name, func(rl *Relay) {
				v := at(rl).Field(i)
				switch x := v.Interface().(type) {
				case string:
					v.SetString(x + "x")
				case int:
					v.SetInt(int64(x) + 1)
				case bool:
					v.SetBool(!x)
				case []string:
					v.Set(reflect.ValueOf([]string{"thief.example"}))
				case jsontext.Value:
					v.Set(reflect.ValueOf(jsontext.Value(`{"later":1}`)))
				case []byte:
					b := bytes.Clone(x)
					b[0] ^= 1
					v.SetBytes(b)
				default:
					t.Fatalf("the test can't change %s%s, a %s: teach it, and say in RelayChange what a change of it is", in, f.Name, f.Type)
				}
			}})
		}
	}
	walk("", reflect.TypeFor[Relay](), func(rl *Relay) reflect.Value { return reflect.ValueOf(rl).Elem() })
	walk("Hub.", reflect.TypeFor[Hub](), func(rl *Relay) reflect.Value { return reflect.ValueOf(rl.Hub).Elem() })
	walk("WireGuard.", reflect.TypeFor[RelayWG](), func(rl *Relay) reflect.Value { return reflect.ValueOf(rl.WireGuard).Elem() })
	return out
}

// smallChanges are the only fields of a plain relay's entry a change of
// which is small: its WireGuard, and what this kakel doesn't know. Of a hub's
// none is.
var smallChanges = map[string]bool{"WireGuard": true, "WireGuard.Key": true, "WireGuard.Port": true, "WireGuard.Host": true,
	"WireGuard.Unknown": true, "Unknown": true}

// changedHub is hubbed with WireGuard, for a test that changes each field.
func changedHub(t *testing.T) *Roster {
	t.Helper()
	_, cur, _, _ := hubbed(t)
	cur.Relays[0].WireGuard = &RelayWG{Key: bytes.Repeat([]byte{3}, 32), Port: 24000}
	return cur
}

// Every field of a hub's entry is classed, also one added later: a change of
// any is big, as each hub speaks for itself. And none goes unsaid.
func TestEveryFieldOfAHubIsClassed(t *testing.T) {
	cur := changedHub(t)
	fields := entryChanges(t)
	if len(fields) < 14 {
		t.Fatalf("only %d fields found", len(fields))
	}
	for _, c := range fields {
		n := cur.Next()
		c.edit(&n.Relays[0])
		es := HubEdits(cur, &n)
		if len(es) != 1 || !es[0].Hub() || es[0].Change != HubReplaced {
			t.Errorf("a change of %s gives the edits %+v", c.field, es)
		}
		if gone := DroppedHubs(cur, &n); len(gone) != 1 {
			t.Errorf("a change of %s is to have %d yeses", c.field, len(gone))
		}
	}
}

// A plain relay's fields are classed too. Where it is, and that it is some
// kakel's hub, are big: the first would cut off who uses it, and the second
// would keep that kakel in the network.
func TestEveryFieldOfAPlainRelayIsClassed(t *testing.T) {
	cur := changedHub(t)
	cur.Relays[0].Hub = nil
	for _, c := range entryChanges(t) {
		if strings.HasPrefix(c.field, "Hub") || c.field == "Pin" {
			continue
		}
		n := cur.Next()
		c.edit(&n.Relays[0])
		want := HubReplaced
		if smallChanges[c.field] {
			want = HubWidened
		}
		if got := HubChangeOf(cur, &n); got != want {
			t.Errorf("a change of %s is classed %v, want %v", c.field, got, want)
		}
	}
	for dev, want := range map[string]HubChange{"": HubWidened, cur.Devices[0].ID: HubReplaced} {
		n := cur.Next()
		n.Relays[0].Hub = &Hub{Device: dev, Port: 24000, TCP: true}
		if got := HubChangeOf(cur, &n); got != want {
			t.Errorf("a plain relay that becomes the hub of %q is classed %v, want %v", dev, got, want)
		}
	}
}

// What a hub or relay keeps from an admin key alone: no change of a hub, the
// key's own or another's, but for a laptop's or desktop's hub that goes with
// it.
func TestWhatAHubKeeps(t *testing.T) {
	n, one, cert, key := hubbed(t)
	_, cur := next(t, one, n.adminA, func(r *Roster) { r.Relays = append(r.Relays, other(t)) })
	run := cur.Relays[0].Hub.Device
	for what, c := range map[string]struct {
		edit func(*Roster)
		want error
	}{
		"one more":                    {func(r *Roster) { r.Relays = append(r.Relays, other(t)) }, nil},
		"another port":                {func(r *Roster) { r.Relays[0].Hub.Port++ }, ErrHubUnasked},
		"one off":                     {func(r *Roster) { r.Relays = r.Relays[1:] }, ErrHubUnasked},
		"one off with its kakel":      {func(r *Roster) { r.Relays = r.Relays[1:]; r.Drop(run) }, nil},
		"its kakel off, and it stays": {func(r *Roster) { r.Drop(run) }, ErrHubUnasked},
		"both off with one's kakel":   {func(r *Roster) { r.Relays = nil; r.Drop(run) }, ErrHubUnasked},
	} {
		sr, r := next(t, cur, n.adminA, c.edit)
		if err := Keeps(cur, r, sr); !errors.Is(err, c.want) {
			t.Errorf("%s: %v, want %v", what, err, c.want)
		}
		sr, r = next(t, cur, n.code.AdminKey(), c.edit)
		if err := Keeps(cur, r, sr); err != nil {
			t.Errorf("%s, with the recovery code: %v", what, err)
		}
	}
	sr, r := next(t, cur, n.adminA, func(r *Roster) { r.Relays[0].Hub.Port++ })
	yes, err := SayYes(cur, r, cert, key)
	if err != nil {
		t.Fatal(err)
	}
	if sr.Yes = yes; Keeps(cur, r, sr) != nil {
		t.Error("the hub's own yes doesn't count")
	}
}

// What an admin key alone can't do to another kakel: say anything else of
// it, take its admin key away, use up the data keys, or list two relays at
// one address.
func TestAnAdminKeySpeaksForItsOwnKakel(t *testing.T) {
	n, cur, _, _ := hubbed(t)
	i := slices.IndexFunc(cur.Devices, func(d Device) bool {
		return d.Role == RoleAdmin && !bytes.Equal(d.Admin, n.adminA.Public().(ed25519.PublicKey))
	})
	if i < 0 {
		t.Fatal("no other laptop")
	}
	_, free, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	pub := free.Public().(ed25519.PublicKey)
	for what, c := range map[string]struct {
		edit func(*Roster)
		want error
	}{
		"it removed":       {func(r *Roster) { r.Drop(r.Devices[i].ID) }, nil},
		"another host key": {func(r *Roster) { r.Devices[i].HostKey[0] ^= 1 }, ErrNotItsOwn},
		"another admin key": {func(r *Roster) {
			was := r.Devices[i].Admin
			r.Admins = append(slices.DeleteFunc(r.Admins, func(a ed25519.PublicKey) bool { return bytes.Equal(a, was) }), pub)
			r.Devices[i].Admin = pub
		}, ErrNotItsOwn},
		"the next data key":    {func(r *Roster) { _, _ = NewEpoch(r) }, nil},
		"the last data key":    {func(r *Roster) { r.Epoch, r.KeyCheck = MaxRevision, bytes.Repeat([]byte{1}, keyCheckSize) }, ErrEpochJump},
		"a second relay there": {func(r *Roster) { x := other(t); x.Address = r.Relays[0].Address; r.Relays = append(r.Relays, x) }, ErrSameRelay},
	} {
		sr, r := next(t, cur, n.adminA, c.edit)
		if err := CheckOwn(cur, r, sr); !errors.Is(err, c.want) {
			t.Errorf("%s: %v, want %v", what, err, c.want)
		}
		sr, r = next(t, cur, n.code.AdminKey(), c.edit)
		if err := CheckOwn(cur, r, sr); err != nil {
			t.Errorf("%s, with the recovery code: %v", what, err)
		}
	}
	// A key tied to no kakel stays until its own signs it away, and is tied
	// by it alone.
	_, loose := next(t, cur, n.adminA, func(r *Roster) { r.Admins = append(r.Admins, pub) })
	off := func(r *Roster) {
		r.Admins = slices.DeleteFunc(r.Admins, func(a ed25519.PublicKey) bool { return bytes.Equal(a, pub) })
	}
	sr, r := next(t, loose, n.adminA, off)
	if err := CheckOwn(loose, r, sr); !errors.Is(err, ErrNotItsOwn) {
		t.Errorf("another's untied key taken off: %v", err)
	}
	sr, r = next(t, loose, free, off)
	if err := CheckOwn(loose, r, sr); err != nil {
		t.Errorf("its own untied key taken off: %v", err)
	}
}

// A change spread on two versions is no smaller than the same in one: some
// step of it is as big, and each step of it is an edit.
func TestAChangeInTwoStepsIsNoSmaller(t *testing.T) {
	cur := changedHub(t)
	fields := entryChanges(t)
	for _, a := range fields {
		for _, b := range fields {
			if a.field == b.field || strings.HasPrefix(b.field, a.field+".") || strings.HasPrefix(a.field, b.field+".") {
				continue
			}
			one := cur.Next()
			a.edit(&one.Relays[0])
			two := one.Next()
			b.edit(&two.Relays[0])
			steps := max(HubChangeOf(cur, &one), HubChangeOf(&one, &two))
			if at := HubChangeOf(cur, &two); steps < at {
				t.Errorf("%s and then %s: the steps are classed %v, and both at once %v", a.field, b.field, steps, at)
			}
			if len(HubEdits(cur, &one)) == 0 || len(HubEdits(&one, &two)) == 0 {
				t.Errorf("%s and then %s: a step has no edit", a.field, b.field)
			}
		}
	}
}

// What comes, goes and turns into another kind, in one version or in steps.
func TestHubEdits(t *testing.T) {
	_, cur, _, _ := hubbed(t)
	a := other(t)
	plain := a
	plain.Address, plain.Hub = "x.example:1", nil
	own := a
	own.Hub = &Hub{Device: cur.Relays[0].Hub.Device, Port: 24000}
	type edit struct {
		kind   HubEditKind
		change HubChange
	}
	for name, c := range map[string]struct {
		steps []func(*Roster)
		want  [][]edit
	}{
		"a plain relay, and then a hub of it": {
			[]func(*Roster){func(r *Roster) { r.Relays = append(r.Relays, plain) }, func(r *Roster) { r.Relays[1].Hub = a.Hub }},
			[][]edit{{}, {{HubAdded, HubWidened}}}},
		"a hub made a plain relay, and taken off": {
			[]func(*Roster){func(r *Roster) { r.Relays[0].Hub = nil }, func(r *Roster) { r.Relays = nil }},
			[][]edit{{{HubDropped, HubReplaced}}, {}}},
		"another in its place":     {[]func(*Roster){func(r *Roster) { r.Relays = []Relay{a} }}, [][]edit{{{HubTaken, HubReplaced}}}},
		"a new certificate":        {[]func(*Roster){func(r *Roster) { r.Relays = []Relay{own} }}, [][]edit{{{HubCert, HubReplaced}}}},
		"another kakel's":          {[]func(*Roster){func(r *Roster) { r.Relays[0].Hub.Device = r.Devices[0].ID }}, [][]edit{{{HubTaken, HubReplaced}}}},
		"its kakel removed":        {[]func(*Roster){func(r *Roster) { r.Drop(r.Relays[0].Hub.Device) }}, [][]edit{{{HubTaken, HubReplaced}}}},
		"another port":             {[]func(*Roster){func(r *Roster) { r.Relays[0].Hub.Port++ }}, [][]edit{{{HubElsewhere, HubReplaced}}}},
		"one added, the other off": {[]func(*Roster){func(r *Roster) { r.Relays = append(r.Relays, a) }, func(r *Roster) { r.Relays = r.Relays[1:] }}, [][]edit{{{HubAdded, HubWidened}}, {{HubDropped, HubReplaced}}}},
		"its certificate twice, and another kakel's": {
			[]func(*Roster){func(r *Roster) {
				x := r.Relays[0]
				x.Hub = &Hub{Device: r.Devices[0].ID, Port: 1}
				r.Relays = append(r.Relays, x)
			}, func(r *Roster) { r.Relays = r.Relays[1:] }},
			[][]edit{{{HubTaken, HubReplaced}}, {{HubTaken, HubReplaced}, {HubDropped, HubReplaced}}}},
	} {
		at := cur
		for i, step := range c.steps {
			n := at.Next()
			step(&n)
			got := []edit{}
			for _, e := range HubEdits(at, &n) {
				if e.Hub() {
					got = append(got, edit{e.Kind, e.Change})
				}
			}
			if !slices.Equal(got, c.want[i]) {
				t.Errorf("%s, step %d: %v, want %v", name, i+1, got, c.want[i])
			}
			at = &n
		}
	}
}
