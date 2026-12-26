package network

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json/jsontext"
	json "encoding/json/v2"
	"errors"
	"net/netip"
	"slices"
	"strings"
	"testing"
)

func browserKey(t testing.TB) ed25519.PublicKey {
	t.Helper()
	pub, _, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	return pub
}

func kakelAddr(s string) netip.Addr { return netip.MustParseAddr(s) }

// kakelTestNet is phoneNet with two phones, and home ticked to show kakel at
// 10.98.100.1.
func kakelTestNet(t testing.TB) (n *nw, r *Roster, pixel, fold string) {
	t.Helper()
	n, _, _, r2 := phoneNet(t)
	pixel, fold = NewID(), NewID()
	_, r = next(t, r2, n.adminA, func(r *Roster) {
		r.Phones = []Phone{
			{ID: pixel, WireGuard: wgKey(t), Addr: kakelAddr("10.98.98.2")},
			{ID: fold, WireGuard: wgKey(t), Addr: kakelAddr("10.98.98.3")},
		}
		r.KakelHubs = []KakelHub{{Hub: r.Relays[0].Address, Addr: kakelAddr("10.98.100.1")}}
	})
	return n, r, pixel, fold
}

// raw is v read as an entry this kakel can't read, as one of a newer
// kakel's, or a damaged one.
func raw[T any](t testing.TB, v string) T {
	t.Helper()
	var x T
	if err := json.Unmarshal([]byte(v), &x); err != nil {
		t.Fatal(err)
	}
	return x
}

// A reader takes from a phone's entry only what is whole: computers in the
// network, keys for a ticked hub, and a PIN it can check.
func TestPhoneKakelOfTakesWhatIsWhole(t *testing.T) {
	n, r, pixel, _ := kakelTestNet(t)
	good, twice := browserKey(t), browserKey(t)
	pin := HashPIN(pixel, "123456")
	_, r = next(t, r, n.adminA, func(r *Roster) {
		r.Phones[0].Kakel = &PhoneKakel{Devices: []string{n.desktop.dev.ID, NewID(), n.desktop.dev.ID},
			Keys: []PhoneBrowser{
				{Hub: kakelAddr("10.98.100.1"), Key: good, Browser: "Firefox", At: 1},
				{Hub: kakelAddr("10.98.100.2"), Key: browserKey(t), Browser: "Firefox", At: 1},
				{Hub: kakelAddr("10.98.100.1"), Key: browserKey(t), Browser: "bad\nname", At: 1},
				{Hub: kakelAddr("10.98.100.1"), Key: browserKey(t)[:31], Browser: "Firefox", At: 1},
				{Hub: kakelAddr("10.98.100.1"), Key: twice, Browser: "Firefox", At: 1},
				{Hub: kakelAddr("10.98.100.1"), Key: twice, Browser: "Chrome", At: 2},
				raw[PhoneBrowser](t, `{"hub":5}`),
			},
			PIN: &pin}
	})
	k, ok := r.PhoneKakelOf(pixel)
	if !ok {
		t.Fatal("pixel's entry wasn't read")
	}
	if !slices.Equal(k.Devices, []string{n.desktop.dev.ID}) || !k.Uses(n.desktop.dev.ID) || k.Uses(n.laptop.dev.ID) {
		t.Errorf("devices %v", k.Devices)
	}
	if len(k.Keys) != 1 || !bytes.Equal(k.Keys[0].Key, good) || len(k.KeysFor(kakelAddr("10.98.100.1"))) != 1 {
		t.Errorf("keys %+v", k.Keys)
	}
	if k.PIN == nil || !k.PIN.Matches(pixel, "123456") {
		t.Errorf("the PIN isn't read: %+v", k.PIN)
	}
	if _, ok := r.PhoneKakelOf(NewID()); ok {
		t.Error("a phone that isn't there has an entry")
	}

	// A PIN that can't be checked, or one beside no PIN, is a PIN asked for
	// and not chosen: nobody is let in.
	for name, edit := range map[string]func(k *PhoneKakel){
		"a short hash":     func(k *PhoneKakel) { k.PIN.Hash = k.PIN.Hash[:31] },
		"a costly hash":    func(k *PhoneKakel) { k.PIN.Memory = 1 << 30 },
		"many passes":      func(k *PhoneKakel) { k.PIN.Time = 100 },
		"no PIN beside it": func(k *PhoneKakel) { k.NoPIN = true },
	} {
		_, r := next(t, r, n.adminA, func(r *Roster) { edit(r.Phones[0].Kakel) })
		k, ok := r.PhoneKakelOf(pixel)
		if !ok || k.PIN != nil || k.NoPIN {
			t.Errorf("%s: PIN %+v, no PIN %v", name, k.PIN, k.NoPIN)
		}
	}
	_, r = next(t, r, n.adminA, func(r *Roster) { r.Phones[0].Kakel.PIN, r.Phones[0].Kakel.NoPIN = nil, true })
	if k, _ := r.PhoneKakelOf(pixel); !k.NoPIN {
		t.Error("no PIN isn't read")
	}
}

// An entry a reader can't read, of any shape, is skipped alone: the roster
// is taken, the other phones and hubs are read, and the entry is signed on
// as it came.
func TestAnEntryOfAnotherShapeIsSkippedAlone(t *testing.T) {
	n, r, pixel, fold := kakelTestNet(t)
	later := raw[PhoneKakel](t, `"a later kakel's"`)
	sr, r := next(t, r, n.adminA, func(r *Roster) {
		r.Phones[0].Kakel = &later
		r.Phones[1].Kakel = &PhoneKakel{All: true, NoPIN: true}
		r.KakelHubs = append(r.KakelHubs, raw[KakelHub](t, `{"hub":7}`), raw[KakelHub](t, `[1,2]`))
	})
	back, err := sr.Open()
	if err != nil {
		t.Fatalf("the roster is refused: %v", err)
	}
	if _, ok := back.PhoneKakelOf(pixel); ok {
		t.Error("an entry of another shape was read")
	}
	if k, ok := back.PhoneKakelOf(fold); !ok || !k.All {
		t.Errorf("the other phone's entry: %+v %v", k, ok)
	}
	if hubs := back.LiveKakelHubs(); len(hubs) != 1 || hubs[0].Addr != kakelAddr("10.98.100.1") {
		t.Errorf("hubs %+v", hubs)
	}
	// Signed on by a kakel that changes something else.
	sr2, _ := next(t, r, n.adminA, func(r *Roster) { r.PhoneNames = true })
	for _, want := range []string{`"kakel":"a later kakel's"`, `{"hub":7}`, `[1,2]`} {
		if !bytes.Contains(sr2.Data, []byte(want)) {
			t.Errorf("%s isn't signed on: %s", want, sr2.Data)
		}
	}
}

// Two entries at one address, or for one hub, are both skipped, and so is one
// unticked, for a relay not in the roster, or outside the range.
func TestLiveKakelHubs(t *testing.T) {
	n, r, _, _ := kakelTestNet(t)
	home, picard := r.Relays[0].Address, r.Relays[1].Address
	for name, c := range map[string]struct {
		hubs []KakelHub
		want []string
	}{
		"one":          {[]KakelHub{{Hub: home, Addr: kakelAddr("10.98.100.1")}}, []string{home}},
		"two":          {[]KakelHub{{Hub: home, Addr: kakelAddr("10.98.100.1")}, {Hub: picard, Addr: kakelAddr("10.98.100.2")}}, []string{home, picard}},
		"one address":  {[]KakelHub{{Hub: home, Addr: kakelAddr("10.98.100.1")}, {Hub: picard, Addr: kakelAddr("10.98.100.1")}}, nil},
		"one hub":      {[]KakelHub{{Hub: home, Addr: kakelAddr("10.98.100.1")}, {Hub: home, Addr: kakelAddr("10.98.100.2"), Off: true}}, nil},
		"unticked":     {[]KakelHub{{Hub: home, Addr: kakelAddr("10.98.100.1"), Off: true}}, nil},
		"no such hub":  {[]KakelHub{{Hub: "gone.example:7443", Addr: kakelAddr("10.98.100.1")}}, nil},
		"outside":      {[]KakelHub{{Hub: home, Addr: kakelAddr("10.98.99.1")}}, nil},
		"the network":  {[]KakelHub{{Hub: home, Addr: kakelAddr("10.98.100.0")}}, nil},
		"mapped IPv6":  {[]KakelHub{{Hub: home, Addr: kakelAddr("::ffff:10.98.100.1")}}, nil},
		"a later form": {[]KakelHub{raw[KakelHub](t, `"x"`), {Hub: home, Addr: kakelAddr("10.98.100.1")}}, []string{home}},
	} {
		_, r := next(t, r, n.adminA, func(r *Roster) { r.KakelHubs = c.hubs })
		var got []string
		for _, h := range r.LiveKakelHubs() {
			got = append(got, h.Hub)
		}
		if !slices.Equal(got, c.want) {
			t.Errorf("%s: %v, not %v", name, got, c.want)
		}
	}
}

// The range is one of its own: no phone's address, and none the phones open.
func TestKakelRangeIsItsOwn(t *testing.T) {
	k := netipPrefix(KakelRange)
	for _, other := range []string{PhonesRange, ServicesRange} {
		if o := netipPrefix(other); o.Overlaps(k) {
			t.Errorf("%s overlaps %s", KakelRange, other)
		}
	}
	for i := 1; i < 255; i++ {
		a := netip.AddrFrom4([4]byte{10, 98, 100, byte(i)})
		if !KakelAddrOK(a) || PhoneAddrOK(a) || ServiceAddrOK(netip.AddrPortFrom(a, 80)) {
			t.Fatalf("%s is taken wrongly", a)
		}
	}
}

func netipPrefix(s string) netip.Prefix { return netip.MustParsePrefix(s) }

// An address is never given twice: not after its hub is unticked, nor after
// it is removed. Signing takes a removed computer off the phones' lists, and
// a removed hub's keys with it; its entry stays, unticked.
func TestSigningTidiesAndKeepsAddresses(t *testing.T) {
	n, r, pixel, _ := kakelTestNet(t)
	picard := r.Relays[1].Address
	if a, ok := r.NextKakelAddr(); !ok || a != kakelAddr("10.98.100.2") {
		t.Fatalf("next address %v", a)
	}
	onHome, onPicard := browserKey(t), browserKey(t)
	_, r = next(t, r, n.adminA, func(r *Roster) {
		r.KakelHubs = append(r.KakelHubs, KakelHub{Hub: picard, Addr: kakelAddr("10.98.100.2")})
		r.Phones[0].Kakel = &PhoneKakel{Devices: []string{n.server.dev.ID, n.desktop.dev.ID}, NoPIN: true,
			Keys: []PhoneBrowser{
				{Hub: kakelAddr("10.98.100.1"), Key: onHome, Browser: "Firefox", At: 1},
				{Hub: kakelAddr("10.98.100.2"), Key: onPicard, Browser: "Firefox", At: 1},
				raw[PhoneBrowser](t, `{"hub":"later"}`),
			}}
	})
	_, r = next(t, r, n.adminA, func(r *Roster) {
		r.Drop(n.server.dev.ID)
		r.Relays = slices.DeleteFunc(r.Relays, func(rl Relay) bool { return rl.Address == picard })
	})
	p, _ := r.Phone(pixel)
	if !slices.Equal(p.Kakel.Devices, []string{n.desktop.dev.ID}) {
		t.Errorf("devices after the server left: %v", p.Kakel.Devices)
	}
	if len(p.Kakel.Keys) != 2 || !bytes.Equal(p.Kakel.Keys[0].Key, onHome) || p.Kakel.Keys[1].Read() {
		t.Errorf("keys after picard left: %+v", p.Kakel.Keys)
	}
	if h, ok := r.KakelHubEntry(picard); !ok || !h.Off || h.Addr != kakelAddr("10.98.100.2") {
		t.Errorf("picard's entry: %+v %v", h, ok)
	}
	if a, ok := r.NextKakelAddr(); !ok || a != kakelAddr("10.98.100.3") {
		t.Errorf("next address after picard left: %v", a)
	}
	// Back with the same address, picard isn't ticked by it.
	_, r = next(t, r, n.adminA, func(r *Roster) {
		pin := r.Relays[0].Pin
		r.Relays = append(r.Relays, Relay{Address: picard, Pin: append([]byte{1}, pin[1:]...)})
	})
	if _, ok := r.KakelHubOf(picard); ok {
		t.Error("picard shows kakel again as it comes back")
	}
	if _, ok := r.KakelHubOf(r.Relays[0].Address); !ok {
		t.Error("home stopped showing kakel")
	}
}

// Ticking a hub changes no entry of a hub: an older kakel, which takes any
// change of one for another hub, has nothing to ask about, and its hub keeps
// the version. A field on the hub's own entry would be such a change.
func TestTickingAHubIsNoChangeOfAHub(t *testing.T) {
	n, _, _, r2 := phoneNet(t)
	_, r3 := next(t, r2, n.adminA, func(r *Roster) {
		r.KakelHubs = []KakelHub{{Hub: r.Relays[0].Address, Addr: kakelAddr("10.98.100.1")}}
	})
	a, _ := json.Marshal(r2.Relays)
	b, _ := json.Marshal(r3.Relays)
	if !bytes.Equal(a, b) || len(HubEdits(r2, r3)) != 0 {
		t.Errorf("the hubs changed: %s\n%s", a, b)
	}
	hub := Relay{Address: "hub-1.invalid:1", Pin: r2.Relays[0].Pin, Hub: &Hub{Port: 1}}
	marked := hub
	marked.Unknown = jsontext.Value(`{"phoneKakel":{"addr":"10.98.100.1"}}`)
	if RelayChange(hub, marked) != HubReplaced {
		t.Error("an unknown field on a hub's entry is no longer a change of the hub: the kakel hubs could move there")
	}
}

// preKakelPhone and preKakelRoster are a phone and a roster as a kakel from
// before kakel on the phone reads them: what it doesn't know goes in Unknown.
type preKakelPhone struct {
	ID        string         `json:"id"`
	WireGuard []byte         `json:"wireguard"`
	Addr      netip.Addr     `json:"addr"`
	Unknown   jsontext.Value `json:",embed"`
}

type preKakelRoster struct {
	Version uint64          `json:"version"`
	Prev    []byte          `json:"prev,omitempty"`
	Phones  []preKakelPhone `json:"phones,omitempty"`
	Unknown jsontext.Value  `json:",embed"`
}

// An older kakel carries the new fields unread, signs them on, and the
// version it signs has them as they were.
func TestAnOlderKakelCarriesKakelUnread(t *testing.T) {
	n, r, pixel, _ := kakelTestNet(t)
	pin := HashPIN(pixel, "123456")
	sr, r := next(t, r, n.adminA, func(r *Roster) {
		r.Phones[0].Kakel = &PhoneKakel{Devices: []string{n.desktop.dev.ID}, PIN: &pin,
			Keys: []PhoneBrowser{{Hub: kakelAddr("10.98.100.1"), Key: browserKey(t), Browser: "Firefox", At: 5}}}
	})
	var old preKakelRoster
	if err := decodeStrict(sr.Data, &old); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(old.Phones[0].Unknown), `"kakel"`) || !strings.Contains(string(old.Unknown), `"kakelHubs"`) {
		t.Fatalf("the older kakel didn't keep them: %s / %s", old.Phones[0].Unknown, old.Unknown)
	}
	old.Version++
	old.Prev = r.Hash()
	data, err := json.Marshal(old)
	if err != nil {
		t.Fatal(err)
	}
	sig, _ := sign(n.adminB, domainRoster, "", data)
	back, err := Verify(r, SignedRoster{Data: data, Signer: pubOf(n.adminB), Sig: sig})
	if err != nil {
		t.Fatal(err)
	}
	was, now := r.clone(), back.clone()
	was.Version, was.Prev, was.hash, now.hash = now.Version, now.Prev, nil, nil
	want, _ := json.Marshal(was)
	got, _ := json.Marshal(now)
	if !bytes.Equal(got, want) {
		t.Errorf("given back as\n%s\nnot\n%s", got, want)
	}
	if k, ok := back.PhoneKakelOf(pixel); !ok || !k.PIN.Matches(pixel, "123456") || len(k.Keys) != 1 {
		t.Errorf("read back as %+v", k)
	}
}

// A PIN's hash matches its PIN, for its phone, and nothing else.
func TestPINHash(t *testing.T) {
	a, b := HashPIN("phone-a", "123456"), HashPIN("phone-a", "123456")
	if bytes.Equal(a.Salt, b.Salt) || bytes.Equal(a.Hash, b.Hash) {
		t.Error("two hashes of one PIN are alike")
	}
	if !a.Matches("phone-a", "123456") || a.Matches("phone-a", "123457") || a.Matches("phone-b", "123456") {
		t.Error("the hash matches wrongly")
	}
	if a.Time != pinTime || a.Memory != pinMemory || !a.pinOK() {
		t.Errorf("cost %d, %d KiB", a.Time, a.Memory)
	}
	var none *PhonePIN
	if none.Matches("phone-a", "") {
		t.Error("no hash matches")
	}
}

// A lock holds for the PIN it was made for, until a laptop or desktop clears
// it.
func TestALockHolds(t *testing.T) {
	pin := HashPIN("phone-a", "123456")
	k := PhoneKakel{PIN: &pin}
	l := PhoneLockBody{Phone: "phone-a", Lock: NewLockID(), Salt: pin.Salt, At: 1}
	if !l.Locks(k, nil) || l.Locks(k, []string{l.Lock}) {
		t.Error("cleared or not")
	}
	other := HashPIN("phone-a", "123456")
	if l.Locks(PhoneKakel{PIN: &other}, nil) || l.Locks(PhoneKakel{NoPIN: true}, nil) {
		t.Error("a lock holds past a new PIN")
	}
	if id := PhoneLockID("0123456789abcdef0123456789abcdef", "phone-a"); !ValidID(id) || !strings.HasPrefix(id, "0123456789abcdef") {
		t.Errorf("lock ID %s", id)
	}
}

// A lock is a computer's own record: a server writes its own, and nobody
// another's. Clearing locks is shared, so only a laptop or desktop does.
func TestWhoWritesALock(t *testing.T) {
	n := newNet(t)
	key, keys := epochKeys(t, 1)
	open := func(s Sealed) error {
		_, err := OpenRecord(n.r1, keys, nil, s)
		return err
	}
	phone := NewID()
	lock := func(owner string) Record {
		return Record{ID: PhoneLockID(owner, phone), Kind: KindPhoneLock, Revision: 1, Owner: owner, Body: jsontext.Value(`{}`)}
	}
	if err := open(write(t, n, n.server, lock(n.server.dev.ID), 1, key)); err != nil {
		t.Errorf("a server's own lock: %v", err)
	}
	if err := open(write(t, n, n.server, lock(n.laptop.dev.ID), 1, key)); !errors.Is(err, ErrNotAllowed) {
		t.Errorf("a server writing the laptop's lock: %v", err)
	}
	unlock := Record{ID: PhoneUnlockID(n.r1.Network, phone), Kind: KindPhoneUnlock, Revision: 1, Body: jsontext.Value(`{}`)}
	if err := open(write(t, n, n.server, unlock, 1, key)); !errors.Is(err, ErrNotAllowed) {
		t.Errorf("a server clearing locks: %v", err)
	}
	if err := open(write(t, n, n.desktop, unlock, 1, key)); err != nil {
		t.Errorf("a desktop clearing locks: %v", err)
	}
}

// A hub put in its own place with a new certificate keeps its tick and its
// address, and its phones' keys keep working through it.
func TestAHubKeepsItsKakelAddressAcrossANewEntry(t *testing.T) {
	n, r, pixel, _ := kakelTestNet(t)
	home := r.Relays[0].Address
	key := browserKey(t)
	_, r = next(t, r, n.adminA, func(r *Roster) {
		r.Phones[0].Kakel = &PhoneKakel{All: true, NoPIN: true,
			Keys: []PhoneBrowser{{Hub: kakelAddr("10.98.100.1"), Key: key, Browser: "Firefox", At: 1}}}
	})
	const moved = "hub-0a0b0c0d.kakel.invalid:1"
	_, r = next(t, r, n.adminA, func(r *Roster) {
		r.Relays[0].Address = moved
		if !r.CarryKakelHub(home, moved) {
			t.Error("the entry wasn't carried")
		}
		if r.CarryKakelHub(home, moved) {
			t.Error("carried twice")
		}
	})
	if a, ok := r.KakelHubOf(moved); !ok || a != kakelAddr("10.98.100.1") {
		t.Errorf("the hub in its new entry: %v %v", a, ok)
	}
	if _, ok := r.KakelHubEntry(home); ok {
		t.Error("the old address still has an entry")
	}
	if k, _ := r.PhoneKakelOf(pixel); len(k.KeysFor(kakelAddr("10.98.100.1"))) != 1 {
		t.Errorf("the browser's key after the move: %+v", k.Keys)
	}
	// One that has its own entry keeps it.
	r2 := r.Next()
	r2.KakelHubs = append(r2.KakelHubs, KakelHub{Hub: "other:1", Addr: kakelAddr("10.98.100.2")})
	if r2.CarryKakelHub(moved, "other:1") {
		t.Error("an entry was carried onto a hub that has one")
	}
}
