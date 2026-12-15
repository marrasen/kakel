package netmember

import (
	"bytes"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/marrasen/kakel/network"
)

// wgPub is a fresh phone or relay WireGuard public key.
func wgPub(t *testing.T) []byte {
	t.Helper()
	k, err := NewWireGuardKey()
	if err != nil {
		t.Fatal(err)
	}
	return k.PublicKey().Bytes()
}

// rosterOf is k's roster, or the test stops.
func rosterOf(t *testing.T, k *Member) *network.Roster {
	t.Helper()
	r, err := k.Roster()
	if err != nil {
		t.Fatal(err)
	}
	return r
}

// homeWG gives the network's first relay a WireGuard key in the roster,
// and returns it.
func homeWG(t *testing.T, laptop *Member, admin ed25519.PrivateKey) []byte {
	t.Helper()
	key := wgPub(t)
	addr := rosterOf(t, laptop).Relays[0].Address
	if err := laptop.SetRelayWireGuard(ctxOf(t), admin, addr, network.RelayWG{Key: key, Port: 51820}); err != nil {
		t.Fatal(err)
	}
	return key
}

func entry(at, device, port string, via ...[]byte) network.PhoneAddr {
	return network.PhoneAddr{Addr: netip.MustParseAddrPort(at), Device: device, Port: port, Via: via}
}

// A phone goes in and out of the roster, each in a version of its own,
// with its name in a record, and the data key's epoch stays.
func TestAPhoneInTheRoster(t *testing.T) {
	tr := startRelay(t)
	laptop, _, admin := create(t, tr)
	desktop, _ := joinAdmin(t, laptop, admin, "desktop")
	ctx := ctxOf(t)
	home := homeWG(t, laptop, admin)
	r := rosterOf(t, laptop)
	if wg := r.WireGuardRelays(); len(wg) != 1 || !bytes.Equal(wg[0].WireGuard.Key, home) || len(r.Phones) != 0 {
		t.Fatalf("the relay's WireGuard isn't in a version of its own: %+v, %d phones", wg, len(r.Phones))
	}
	epoch := r.Epoch
	key := wgPub(t)
	p, err := laptop.AddPhone(ctx, admin, network.NewID(), "pixel", key)
	if err != nil {
		t.Fatal(err)
	}
	if p.Addr != netip.MustParseAddr("10.98.98.2") || !bytes.Equal(p.WireGuard, key) {
		t.Fatalf("the phone is %+v", p)
	}
	if b := laptop.Phones()[p.ID]; b.Name != "pixel" || b.KeptBy != laptop.Info.Device {
		t.Fatalf("the phone's record is %+v", b)
	}
	second, err := laptop.AddPhone(ctx, admin, network.NewID(), "tablet", wgPub(t))
	if err != nil {
		t.Fatal(err)
	}
	if second.Addr != netip.MustParseAddr("10.98.98.3") {
		t.Fatalf("the second phone is at %s", second.Addr)
	}
	if _, err := laptop.AddPhone(ctx, admin, network.NewID(), "Pixel", wgPub(t)); err == nil {
		t.Fatal("a second phone called pixel")
	}
	// Several ports at one address.
	if err := laptop.SetPhoneAddrs(ctx, admin, rosterOf(t, laptop).PhoneAddrs, []network.PhoneAddr{
		entry("10.98.99.2:3773", desktop.Info.Device, "T3 Code", home),
		entry("10.98.99.2:22", desktop.Info.Device, "SSH", home),
	}); err != nil {
		t.Fatal(err)
	}
	if err := laptop.SetPhoneNames(ctx, admin, true); err != nil {
		t.Fatal(err)
	}
	syncOK(t, laptop)
	syncOK(t, desktop)
	dr := rosterOf(t, desktop)
	if len(dr.LivePhones()) != 2 || len(dr.LivePhoneAddrs()) != 2 || !dr.PhoneNames {
		t.Fatalf("the desktop sees %+v, %+v", dr.LivePhones(), dr.LivePhoneAddrs())
	}
	if desktop.Phones()[p.ID].Name != "pixel" {
		t.Fatalf("the desktop doesn't know pixel's name: %+v", desktop.Phones())
	}
	if err := laptop.RemovePhone(ctx, admin, p.ID); err != nil {
		t.Fatal(err)
	}
	r = rosterOf(t, laptop)
	if _, ok := r.Phone(p.ID); ok || r.Epoch != epoch || len(r.Phones) != 1 {
		t.Fatalf("after removing pixel: %d phones, epoch %d (was %d)", len(r.Phones), r.Epoch, epoch)
	}
	if _, ok := laptop.Phones()[p.ID]; ok {
		t.Fatal("pixel's record stays")
	}
	if got := len(r.PhoneAddrs); got != 2 {
		t.Fatalf("removing a phone took addresses off: %d left", got)
	}
}

// Each call refuses what readers would skip, with a sentence, and signs
// nothing; dangling kakels and relay keys are taken.
func TestPhoneCallsRefuseWithASentence(t *testing.T) {
	tr := startRelay(t)
	laptop, _, admin := create(t, tr)
	ctx := ctxOf(t)
	dev := laptop.Info.Device
	refused := func(what string, err error, says string) {
		t.Helper()
		if err == nil {
			t.Fatalf("%s: taken", what)
		}
		if !strings.Contains(err.Error(), says) {
			t.Fatalf("%s: %q doesn't say %q", what, err, says)
		}
	}
	addrs := func(a ...network.PhoneAddr) error {
		return laptop.SetPhoneAddrs(ctx, admin, rosterOf(t, laptop).PhoneAddrs, a)
	}

	// No relay runs WireGuard yet.
	refused("no relay with WireGuard", addrs(entry("10.98.99.2:3773", dev, "T3 Code", wgPub(t))),
		"127.0.0.1 doesn't run WireGuard yet, so no phone could reach T3 Code. Start 127.0.0.1's relay with -wireguard-listen")
	home := homeWG(t, laptop, admin)
	v := rosterOf(t, laptop).Version

	for _, c := range []struct {
		what string
		a    []network.PhoneAddr
		says string
	}{
		{"at 10.98.99.1", []network.PhoneAddr{entry("10.98.99.1:80", dev, "T3 Code", home)}, "outside 10.98.99.2 to 10.98.99.254"},
		{"at 10.98.97.5", []network.PhoneAddr{entry("10.98.97.5:80", dev, "T3 Code", home)}, "outside 10.98.99.2 to 10.98.99.254"},
		{"at ::ffff:10.98.99.5", []network.PhoneAddr{entry("[::ffff:10.98.99.5]:80", dev, "T3 Code", home)}, "outside"},
		{"on port 443", []network.PhoneAddr{entry("10.98.99.2:443", dev, "T3 Code", home)}, "port 443 is kept for HTTPS"},
		{"on port 53", []network.PhoneAddr{entry("10.98.99.2:53", dev, "T3 Code", home)}, "port 53 is the tunnel's name server"},
		{"on port 0", []network.PhoneAddr{entry("10.98.99.2:0", dev, "T3 Code", home)}, "a port"},
		{"no port name", []network.PhoneAddr{entry("10.98.99.2:80", dev, "", home)}, "name the port"},
		{"a bad name", []network.PhoneAddr{{Addr: netip.MustParseAddrPort("10.98.99.2:80"), Device: dev, Port: "T3 Code",
			Name: "T3.kakel", Via: [][]byte{home}}}, "isn't a name phones can look up"},
		{"one name twice", []network.PhoneAddr{
			{Addr: netip.MustParseAddrPort("10.98.99.2:80"), Device: dev, Port: "a", Name: "t3.kakel", Via: [][]byte{home}},
			{Addr: netip.MustParseAddrPort("10.98.99.3:80"), Device: dev, Port: "b", Name: "t3.kakel", Via: [][]byte{home}}},
			"two addresses are called t3.kakel"},
		{"one address and port twice", []network.PhoneAddr{entry("10.98.99.2:80", dev, "a", home),
			entry("[::ffff:10.98.99.2]:80", dev, "b", home)}, "two services are at 10.98.99.2:80"},
		{"carried by no relay", []network.PhoneAddr{entry("10.98.99.2:80", dev, "T3 Code")}, "tick a relay"},
		{"carried by an unknown relay", []network.PhoneAddr{entry("10.98.99.2:80", dev, "T3 Code", wgPub(t))}, "tick 127.0.0.1"},
	} {
		refused(c.what, addrs(c.a...), c.says)
	}
	var many []network.PhoneAddr
	for i := range network.MostPhoneAddrs + 1 {
		many = append(many, entry(fmt.Sprintf("10.98.99.2:%d", 1000+i), dev, "p", home))
	}
	refused("no address", addrs(network.PhoneAddr{Device: dev, Port: "T3 Code", Via: [][]byte{home}}), "give T3 Code an address and port")
	refused("129 addresses", addrs(many...), "128 addresses at most")

	refused("a phone without a name", errOf(laptop.AddPhone(ctx, admin, network.NewID(), " ", wgPub(t))), "give the phone a name")
	refused("a phone with a long name", errOf(laptop.AddPhone(ctx, admin, network.NewID(), strings.Repeat("x", 65), wgPub(t))), "64 bytes at most")
	refused("a phone with a control character", errOf(laptop.AddPhone(ctx, admin, network.NewID(), "pi\nxel", wgPub(t))), "control characters")
	refused("a phone without a WireGuard key", errOf(laptop.AddPhone(ctx, admin, network.NewID(), "pixel", nil)), "a WireGuard key is 32 bytes")
	refused("a phone with the relay's key", errOf(laptop.AddPhone(ctx, admin, network.NewID(), "pixel", home)), "that WireGuard key is the relay at")

	addr := rosterOf(t, laptop).Relays[0].Address
	refused("a relay on port 0", laptop.SetRelayWireGuard(ctx, admin, addr, network.RelayWG{Key: home, Port: 0}), "no UDP port")
	refused("a relay host with a port", laptop.SetRelayWireGuard(ctx, admin, addr, network.RelayWG{Key: home, Port: 51820, Host: "home:51820"}),
		"without a port")
	refused("a relay not in the roster", laptop.SetRelayWireGuard(ctx, admin, "nowhere:7443", network.RelayWG{Key: wgPub(t), Port: 51820}),
		"lists no relay at nowhere:7443")
	refused("a relay's key changed by Set", laptop.SetRelayWireGuard(ctx, admin, addr, network.RelayWG{Key: wgPub(t), Port: 51820}),
		"say its key changed")
	if got := rosterOf(t, laptop).Version; got != v {
		t.Fatalf("a refused call signed version %d", got)
	}

	// A kakel not in the network, and a key no relay has beside Home's,
	// are taken: the entry is dead, the key ignored.
	if err := addrs(entry("10.98.99.2:80", network.NewID(), "T3 Code", home),
		entry("10.98.99.3:80", dev, "T3 Code", wgPub(t), home)); err != nil {
		t.Fatal(err)
	}
	if live := rosterOf(t, laptop).LivePhoneAddrs(); len(live) != 1 || len(live[0].Via) != 1 || !bytes.Equal(live[0].Via[0], home) {
		t.Fatalf("live: %+v", live)
	}

	// The 65th phone: 64 put in by hand, in one version.
	if _, err := laptop.changeRoster(ctx, admin, nil, func(next *network.Roster) (bool, error) {
		for i := range network.MostPhones {
			next.Phones = append(next.Phones, network.Phone{ID: network.NewID(), WireGuard: wgPub(t),
				Addr: netip.AddrFrom4([4]byte{10, 98, 98, byte(2 + i)})})
		}
		// And an entry readers skip, kept as it is below.
		next.PhoneAddrs = append(next.PhoneAddrs, entry("10.98.99.1:80", dev, "old", home))
		return true, nil
	}); err != nil {
		t.Fatal(err)
	}
	refused("the 65th phone", errOf(laptop.AddPhone(ctx, admin, network.NewID(), "pixel", wgPub(t))), "64 phones, the most it takes")
	// An entry the roster has already is kept as it is, even one
	// readers skip: a new entry beside it is taken.
	kept := rosterOf(t, laptop).PhoneAddrs
	if err := addrs(append(slices.Clone(kept), entry("10.98.99.4:80", dev, "new", home))...); err != nil {
		t.Fatal(err)
	}
	if got := rosterOf(t, laptop).PhoneAddrs; len(got) != len(kept)+1 {
		t.Fatalf("%d entries", len(got))
	}
}

func errOf(_ network.Phone, err error) error { return err }

// Only an admin kakel changes phones.
func TestAServerChangesNoPhones(t *testing.T) {
	tr := startRelay(t)
	laptop, _, admin := create(t, tr)
	server := join(t, laptop, admin, network.RoleServer, "nas")
	if _, err := server.AddPhone(ctxOf(t), admin, network.NewID(), "pixel", wgPub(t)); err != errPhonesAdmin {
		t.Fatalf("a server added a phone: %v", err)
	}
}

// Another admin gives a phone a new key: the roster has it, and the
// phone's record says that admin keeps it.
func TestNewPhoneKeyMovesKeptBy(t *testing.T) {
	tr := startRelay(t)
	laptop, _, admin := create(t, tr)
	desktop, deskAdmin := joinAdmin(t, laptop, admin, "desktop")
	ctx := ctxOf(t)
	homeWG(t, laptop, admin)
	p, err := laptop.AddPhone(ctx, admin, network.NewID(), "pixel", wgPub(t))
	if err != nil {
		t.Fatal(err)
	}
	syncOK(t, laptop)
	syncOK(t, desktop)
	key := wgPub(t)
	if err := desktop.NewPhoneKey(ctx, deskAdmin, p.ID, key); err != nil {
		t.Fatal(err)
	}
	if got, _ := rosterOf(t, desktop).Phone(p.ID); !bytes.Equal(got.WireGuard, key) || got.Addr != p.Addr {
		t.Fatalf("the phone is %+v", got)
	}
	if b := desktop.Phones()[p.ID]; b.KeptBy != desktop.Info.Device || b.Name != "pixel" {
		t.Fatalf("the record is %+v", b)
	}
	syncOK(t, desktop)
	syncOK(t, laptop)
	if got := laptop.PhonesKeptBy(desktop.Info.Device); !slices.Equal(got, []string{p.ID}) {
		t.Fatalf("the laptop says the desktop keeps %v", got)
	}
}

// Removing the kakel that kept a phone's key gives the phone a new key
// in the same version, kept by the kakel that removed it.
func TestRemoveGivesKeptPhonesNewKeys(t *testing.T) {
	tr := startRelay(t)
	laptop, _, admin := create(t, tr)
	desktop, deskAdmin := joinAdmin(t, laptop, admin, "desktop")
	ctx := ctxOf(t)
	homeWG(t, laptop, admin)
	syncOK(t, desktop)
	p, err := desktop.AddPhone(ctx, deskAdmin, network.NewID(), "pixel", wgPub(t))
	if err != nil {
		t.Fatal(err)
	}
	syncOK(t, desktop)
	syncOK(t, laptop)
	kept := laptop.PhonesKeptBy(desktop.Info.Device)
	if !slices.Equal(kept, []string{p.ID}) {
		t.Fatalf("kept by the desktop: %v", kept)
	}
	before := rosterOf(t, laptop)
	key := wgPub(t)
	out, err := laptop.Remove(ctx, RemoveRequest{Device: desktop.Info.Device, Admin: admin, PhoneKeys: map[string][]byte{p.ID: key}})
	if err != nil {
		t.Fatal(err)
	}
	if len(out.Problems) != 0 {
		t.Fatalf("problems: %v", out.Problems)
	}
	after := rosterOf(t, laptop)
	if after.Version != before.Version+1 {
		t.Fatalf("the removal and the new key took versions %d to %d", before.Version, after.Version)
	}
	if got, _ := after.Phone(p.ID); !bytes.Equal(got.WireGuard, key) {
		t.Fatal("the phone kept its old key")
	}
	if _, in := after.Device(desktop.Info.Device); in {
		t.Fatal("the desktop stays")
	}
	if b := laptop.Phones()[p.ID]; b.KeptBy != laptop.Info.Device || b.Name != "pixel" {
		t.Fatalf("the record is %+v", b)
	}
}

// Replacing a relay's certificate keeps its WireGuard; a relay's new
// WireGuard key replaces the old in every address, each address's other
// relays kept.
func TestRelayWireGuardSurvivesAndChanges(t *testing.T) {
	home, picard := startDirRelay(t), startDirRelay(t)
	laptop, _, admin := create(t, home.testRelay)
	ctx := ctxOf(t)
	if err := laptop.AddRelay(ctx, picard.rl, picard.claim, admin); err != nil {
		t.Fatal(err)
	}
	hk, pk := wgPub(t), wgPub(t)
	if err := laptop.SetRelayWireGuard(ctx, admin, home.rl.Address, network.RelayWG{Key: hk, Port: 51820}); err != nil {
		t.Fatal(err)
	}
	if err := laptop.SetRelayWireGuard(ctx, admin, picard.rl.Address, network.RelayWG{Key: pk, Port: 51820, Host: "picard.example.net"}); err != nil {
		t.Fatal(err)
	}
	// The relays read the roster, and the network's name is sealed from
	// them: the version that says a relay's WireGuard doesn't hold it.
	if b, err := json.Marshal(rosterOf(t, laptop)); err != nil || laptop.Info.Name == "" || bytes.Contains(b, []byte(`"`+laptop.Info.Name+`"`)) {
		t.Errorf("the roster holds the network's name %q (%v):\n%s", laptop.Info.Name, err, b)
	}
	dev := laptop.Info.Device
	if err := laptop.SetPhoneAddrs(ctx, admin, rosterOf(t, laptop).PhoneAddrs, []network.PhoneAddr{
		entry("10.98.99.2:3773", dev, "a", hk, pk),
		entry("10.98.99.3:3773", dev, "b", hk),
		entry("10.98.99.4:3773", dev, "c", pk),
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := laptop.ReplaceRelayCert(ctx, picard.rl.Address, admin); err != nil {
		t.Fatal(err)
	}
	r := rosterOf(t, laptop)
	if wg := r.Relays[1].WireGuard; wg == nil || !bytes.Equal(wg.Key, pk) || wg.Host != "picard.example.net" {
		t.Fatalf("picard's WireGuard after a new certificate: %+v", wg)
	}
	if err := laptop.SetPhoneSettings(PhoneSettingsBody{Via: [][]byte{hk, pk}}); err != nil {
		t.Fatal(err)
	}
	nk := wgPub(t)
	if err := laptop.ChangeRelayWireGuard(ctx, admin, home.rl.Address, nk, 0); err != nil {
		t.Fatal(err)
	}
	if set, ok := laptop.PhoneSettings(); !ok || !slices.EqualFunc(set.Via, [][]byte{nk, pk}, bytes.Equal) {
		t.Fatalf("new addresses start carried by %x, want Home's new key and picard's", set.Via)
	}
	r = rosterOf(t, laptop)
	if !bytes.Equal(r.Relays[0].WireGuard.Key, nk) || r.Relays[0].WireGuard.Port != 51820 {
		t.Fatalf("home's WireGuard is %+v", r.Relays[0].WireGuard)
	}
	want := [][][]byte{{nk, pk}, {nk}, {pk}}
	for i, a := range r.PhoneAddrs {
		if !slices.EqualFunc(a.Via, want[i], bytes.Equal) {
			t.Fatalf("entry %d carried by %x, want %x", i, a.Via, want[i])
		}
	}
}

// A device of a role this kakel doesn't know (a phone, one day) gets no
// wrapped data key: not when approved, and not when keys are mended.
func TestAPhoneDeviceGetsNoDataKey(t *testing.T) {
	tr := startRelay(t)
	laptop, _, admin := create(t, tr)
	ctx := ctxOf(t)
	keys, err := NewKeys()
	if err != nil {
		t.Fatal(err)
	}
	dev := keys.Line("phone")
	r := rosterOf(t, laptop)
	if err := laptop.Approve(ctx, network.Enrolment{Network: r.Network, Invite: network.NewID(), Name: "pixel", Device: dev}, admin); err != nil {
		t.Fatal(err)
	}
	if _, in := rosterOf(t, laptop).Device(dev.ID); !in {
		t.Fatal("the phone device isn't in the roster")
	}
	held := func() map[string][]byte {
		c := laptop.ClientOf(tr.rl)
		defer c.Close()
		kp, err := c.Keys(ctx)
		if err != nil {
			t.Fatal(err)
		}
		return kp.Keys[len(kp.Keys)-1].Devices
	}
	if _, ok := held()[dev.ID]; ok {
		t.Fatal("Approve wrapped the data key for a phone")
	}
	if _, err := laptop.MendKeys(ctx); err != nil {
		t.Fatal(err)
	}
	got := held()
	if _, ok := got[dev.ID]; ok {
		t.Fatal("MendKeys wrapped the data key for a phone")
	}
	if len(got[laptop.Info.Device]) == 0 {
		t.Fatal("the laptop lost its key")
	}
}

// An admin who saves a map read before another admin changed it is told
// so, and the other admin's entry stays.
func TestPhoneAddrsChangedMeanwhile(t *testing.T) {
	tr := startRelay(t)
	laptop, _, admin := create(t, tr)
	ctx := ctxOf(t)
	home := homeWG(t, laptop, admin)
	dev := laptop.Info.Device
	read := rosterOf(t, laptop).PhoneAddrs
	other := entry("10.98.99.3:22", dev, "SSH", home)
	if err := laptop.SetPhoneAddrs(ctx, admin, read, []network.PhoneAddr{other}); err != nil {
		t.Fatal(err)
	}
	err := laptop.SetPhoneAddrs(ctx, admin, read, []network.PhoneAddr{entry("10.98.99.2:3773", dev, "T3 Code", home)})
	if err == nil || !strings.Contains(err.Error(), "changed the phone addresses meanwhile") {
		t.Fatalf("saving over another admin's change: %v", err)
	}
	if got := rosterOf(t, laptop).PhoneAddrs; len(got) != 1 || !samePhoneAddr(got[0], other) {
		t.Fatalf("the map is %+v", got)
	}
}

// Before a phone's code shows, every relay holds the version with it: one
// that is away is named, and back it is given the version.
func TestEveryRelayHoldsTheNewestRoster(t *testing.T) {
	home, picard := startDirRelay(t), startDirRelay(t)
	laptop, _, admin := create(t, home.testRelay)
	ctx := ctxOf(t)
	if err := laptop.AddRelay(ctx, picard.rl, picard.claim, admin); err != nil {
		t.Fatal(err)
	}
	if err := laptop.EveryRelayHolds(ctx); err != nil {
		t.Fatal(err)
	}
	picard.stop()
	if _, err := laptop.AddPhone(ctx, admin, network.NewID(), "pixel", wgPub(t)); err != nil {
		t.Fatal(err)
	}
	if err := laptop.EveryRelayHolds(ctx); err == nil || !strings.Contains(err.Error(), picard.rl.Address) || strings.Contains(err.Error(), home.rl.Address) {
		t.Fatalf("with picard away: %v", err)
	}
	picard.start(t, picard.rl.Address)
	if err := laptop.EveryRelayHolds(ctx); err != nil {
		t.Fatal(err)
	}
	c := laptop.ClientOf(picard.rl)
	defer c.Close()
	if p, err := c.Rosters(ctx, 0); err != nil || !holdsVersion(p, rosterOf(t, laptop)) {
		t.Fatalf("picard doesn't hold the version with the phone: %v", err)
	}
}

// PhoneOff says a phone is nowhere only once every relay has answered
// and none has it, and takes it off first when asked to. The note that a
// phone is being added stays on disk until it is settled.
func TestPhoneOffNeedsEveryRelay(t *testing.T) {
	home, picard := startRelay(t), startRelay(t)
	laptop, _, admin := create(t, home)
	ctx := ctxOf(t)
	if err := laptop.AddRelay(ctx, picard.rl, picard.claim, admin); err != nil {
		t.Fatal(err)
	}
	id := network.NewID()
	pub := wgPub(t)
	note := AddingPhone{ID: id, Name: "pixel", Key: base64.StdEncoding.EncodeToString(pub)}
	if err := laptop.PhoneStarted(note); err != nil {
		t.Fatal(err)
	}
	if _, err := laptop.AddPhone(ctx, admin, id, "pixel", pub); err != nil {
		t.Fatal(err)
	}
	again := &Member{Dir: laptop.Dir}
	if got, err := again.PhonesAdding(); err != nil || !slices.Equal(got, []AddingPhone{note}) {
		t.Fatalf("read again, the phones being added are %+v, %v", got, err)
	}
	if err := laptop.PhoneOff(ctx, admin, note, false); !errors.Is(err, ErrPhoneKnown) {
		t.Fatalf("a phone in the network is %v", err)
	}
	if err := laptop.PhoneOff(ctx, admin, AddingPhone{ID: network.NewID()}, false); err != nil {
		t.Fatalf("a phone nobody has: %v", err)
	}
	// Given a new key since, it is in use, and stays.
	old := note
	pub = wgPub(t)
	if err := laptop.NewPhoneKey(ctx, admin, id, pub); err != nil {
		t.Fatal(err)
	}
	if err := laptop.PhoneOff(ctx, admin, old, true); !errors.Is(err, ErrPhoneTaken) {
		t.Fatalf("a phone with a new key: %v", err)
	}
	if err := laptop.removePhone(ctx, admin, id, old.is); !errors.Is(err, ErrPhoneTaken) {
		t.Fatalf("a phone given a new key meanwhile: %v", err)
	}
	if _, in := rosterOf(t, laptop).Phone(id); !in || len(laptop.Phones()) != 1 {
		t.Fatal("the phone in use is off the network")
	}
	note.Key = base64.StdEncoding.EncodeToString(pub)
	if err := laptop.PhoneOff(ctx, admin, note, true); err != nil {
		t.Fatal(err)
	}
	if _, in := rosterOf(t, laptop).Phone(id); in || len(laptop.Phones()) != 0 {
		t.Fatal("the phone is still there")
	}
	picard.stop()
	if err := laptop.PhoneOff(ctx, admin, note, true); err == nil || !strings.Contains(err.Error(), picard.rl.Address) {
		t.Fatalf("with picard away: %v", err)
	}
	if err := laptop.PhoneSettled(id); err != nil {
		t.Fatal(err)
	}
	if err := laptop.PhoneSettled(id); err != nil {
		t.Fatalf("settled twice: %v", err)
	}
	if got, err := again.PhonesAdding(); err != nil || len(got) != 0 {
		t.Fatalf("settled, the phones being added are %+v, %v", got, err)
	}
}

// A damaged list of the phones being added is put aside, and phones can
// be added all the same.
func TestADamagedListOfPhonesBeingAdded(t *testing.T) {
	m := &Member{Dir: t.TempDir()}
	path := filepath.Join(m.Dir, phonesAddingFile)
	if err := os.WriteFile(path, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	p := AddingPhone{ID: network.NewID(), Name: "pixel", Key: "x"}
	if err := m.PhoneStarted(p); err != nil {
		t.Fatal(err)
	}
	if got, err := m.PhonesAdding(); err != nil || !slices.Equal(got, []AddingPhone{p}) {
		t.Fatalf("the phones being added are %+v, %v", got, err)
	}
	if _, err := os.Stat(path + ".damaged"); err != nil {
		t.Fatalf("the damaged list is not kept: %v", err)
	}
}

// Turned on, names are given to the addresses that have none, in the same
// version; one that has a name keeps it. Turned off, they leave the
// roster, which the relays read, and come back with the next on, with the
// ones typed meanwhile.
func TestPhoneNamesFillIn(t *testing.T) {
	tr := startRelay(t)
	laptop, _, admin := create(t, tr)
	ctx := ctxOf(t)
	home := homeWG(t, laptop, admin)
	dev := laptop.Info.Device
	named := entry("10.98.99.2:80", dev, "Notes", home)
	named.Name = "t3.laptop.kakel"
	if err := laptop.SetPhoneAddrs(ctx, admin, nil, []network.PhoneAddr{named,
		entry("10.98.99.2:3773", dev, "T3 Code", home), entry("10.98.99.2:22", network.NewID(), "SSH", home)}); err != nil {
		t.Fatal(err)
	}
	before := rosterOf(t, laptop).Version
	if err := laptop.SetPhoneNames(ctx, admin, true); err != nil {
		t.Fatal(err)
	}
	r := rosterOf(t, laptop)
	if !r.PhoneNames || r.Version != before+1 {
		t.Fatalf("names %v, in version %d after %d", r.PhoneNames, r.Version, before)
	}
	want := []string{"t3.laptop.kakel", "t3-2.laptop.kakel", ""}
	for i, pa := range r.PhoneAddrs {
		if pa.Name != want[i] {
			t.Errorf("%s is called %q, want %q", pa.Addr, pa.Name, want[i])
		}
	}
	if err := laptop.SetPhoneNames(ctx, admin, false); err != nil {
		t.Fatal(err)
	}
	r = rosterOf(t, laptop)
	for _, pa := range r.PhoneAddrs {
		if pa.Name != "" {
			t.Errorf("with names off the relays still read %q for %s", pa.Name, pa.Addr)
		}
	}
	set, _ := laptop.PhoneSettings()
	if set.NameOf(r.PhoneAddrs[1]) != want[1] || set.Via != nil {
		t.Fatalf("kept: %+v", set)
	}
	if err := laptop.KeepPhoneName(r.PhoneAddrs[1], "code.laptop.kakel"); err != nil {
		t.Fatal(err)
	}
	if rosterOf(t, laptop).Version != r.Version {
		t.Fatal("a name typed while names are off is in the roster")
	}
	if err := laptop.SetPhoneNames(ctx, admin, true); err != nil {
		t.Fatal(err)
	}
	want[1] = "code.laptop.kakel"
	for i, pa := range rosterOf(t, laptop).PhoneAddrs {
		if pa.Name != want[i] {
			t.Errorf("back on, %s is called %q, want %q", pa.Addr, pa.Name, want[i])
		}
	}
	// A phone's record says whether its codes know the names.
	id := network.NewID()
	if _, err := laptop.AddPhone(ctx, admin, id, "pixel", wgPub(t)); err != nil {
		t.Fatal(err)
	}
	if !laptop.Phones()[id].Names {
		t.Error("pixel, added with names on, is kept as added with them off")
	}
	if err := laptop.SetPhoneNames(ctx, admin, false); err != nil {
		t.Fatal(err)
	}
	if err := laptop.NewPhoneKey(ctx, admin, id, wgPub(t)); err != nil {
		t.Fatal(err)
	}
	if laptop.Phones()[id].Names {
		t.Error("pixel, with codes made while names were off, is kept as if they were on")
	}
}

// A relay removed takes its ticks along, in the version that removes it:
// added back, it carries nothing, and no new address, until it is ticked
// again.
func TestARemovedRelayCarriesNothingOnceBack(t *testing.T) {
	home, picard := startDirRelay(t), startDirRelay(t)
	laptop, _, admin := create(t, home.testRelay)
	ctx := ctxOf(t)
	hk, pk := homeWG(t, laptop, admin), wgPub(t)
	dev := laptop.Info.Device
	putBack := func() {
		t.Helper()
		if err := laptop.AddRelay(ctx, picard.rl, picard.claim, admin); err != nil {
			t.Fatal(err)
		}
		if err := laptop.SetRelayWireGuard(ctx, admin, picard.rl.Address, network.RelayWG{Key: pk, Port: 51820}); err != nil {
			t.Fatal(err)
		}
	}
	tick := func() {
		t.Helper()
		if err := laptop.SetPhoneAddrs(ctx, admin, rosterOf(t, laptop).PhoneAddrs, []network.PhoneAddr{
			entry("10.98.99.2:3773", dev, "a", hk, pk), entry("10.98.99.3:3773", dev, "b", pk)}); err != nil {
			t.Fatal(err)
		}
		if err := laptop.SetPhoneSettings(PhoneSettingsBody{Via: [][]byte{hk, pk}}); err != nil {
			t.Fatal(err)
		}
	}
	clean := func(when string) {
		t.Helper()
		for i, a := range rosterOf(t, laptop).PhoneAddrs {
			if slices.ContainsFunc(a.Via, func(k []byte) bool { return bytes.Equal(k, pk) }) {
				t.Errorf("%s: address %d still names picard's key", when, i)
			}
			if i == 0 && !a.Carries(hk) {
				t.Errorf("%s: home no longer carries address 0", when)
			}
		}
		if set, ok := laptop.PhoneSettings(); !ok || !slices.EqualFunc(set.Via, [][]byte{hk}, bytes.Equal) {
			t.Errorf("%s: new addresses are carried by %x, want home alone", when, set.Via)
		}
	}
	putBack()
	tick()
	before := rosterOf(t, laptop).Version
	if err := laptop.RemoveRelay(ctx, picard.rl.Address, admin); err != nil {
		t.Fatal(err)
	}
	if v := rosterOf(t, laptop).Version; v != before+1 {
		t.Errorf("removing picard took the versions %d to %d, not one", before, v)
	}
	clean("removed")
	putBack()
	clean("added back")

	// An older kakel removes the relay and leaves its ticks: the version
	// that puts its key back drops them.
	tick()
	if err := laptop.changeRelays(ctx, admin, nil, func(next *network.Roster) bool {
		next.Relays = next.Relays[:1]
		return true
	}); err != nil {
		t.Fatal(err)
	}
	if err := laptop.AddRelay(ctx, picard.rl, picard.claim, admin); err != nil {
		t.Fatal(err)
	}
	before = rosterOf(t, laptop).Version
	if err := laptop.SetRelayWireGuard(ctx, admin, picard.rl.Address, network.RelayWG{Key: pk, Port: 51820}); err != nil {
		t.Fatal(err)
	}
	if v := rosterOf(t, laptop).Version; v != before+1 {
		t.Errorf("picard's key came back in the versions %d to %d, not one", before, v)
	}
	clean("its key put back after an older kakel removed it")

	// Its port changed is no key put back: what it carries stays.
	tick()
	if err := laptop.SetRelayWireGuard(ctx, admin, picard.rl.Address, network.RelayWG{Key: pk, Port: 51821}); err != nil {
		t.Fatal(err)
	}
	if !rosterOf(t, laptop).PhoneAddrs[1].Carries(pk) {
		t.Error("a new port took picard's ticks")
	}
}

// A relay chosen for new addresses before it had a key goes by its key as
// that comes, and is chosen no more once it is removed.
func TestARelayChosenBeforeItsKey(t *testing.T) {
	home, picard := startDirRelay(t), startDirRelay(t)
	laptop, _, admin := create(t, home.testRelay)
	ctx := ctxOf(t)
	if err := laptop.AddRelay(ctx, picard.rl, picard.claim, admin); err != nil {
		t.Fatal(err)
	}
	if err := laptop.SetPhoneSettings(PhoneSettingsBody{Via: [][]byte{}, Relays: []string{home.rl.Address, picard.rl.Address}}); err != nil {
		t.Fatal(err)
	}
	hk := homeWG(t, laptop, admin)
	set, _ := laptop.PhoneSettings()
	if !slices.EqualFunc(set.Via, [][]byte{hk}, bytes.Equal) || !slices.Equal(set.Relays, []string{picard.rl.Address}) {
		t.Fatalf("with home's key in: %+v", set)
	}
	if err := laptop.RemoveRelay(ctx, picard.rl.Address, admin); err != nil {
		t.Fatal(err)
	}
	if set, _ = laptop.PhoneSettings(); len(set.Via) != 1 || len(set.Relays) != 0 {
		t.Fatalf("with picard removed: %+v", set)
	}
}

// The name suggested is made of what a DNS name takes.
func TestPhoneNameFor(t *testing.T) {
	for _, c := range []struct{ port, kakel, want string }{
		{"T3 Code", "desktop", "t3.desktop.kakel"},
		{"SSH", "Anna's PC (portable)", "ssh.anna-s-pc-portable.kakel"},
		{"Överblick", "köket", "verblick.k-ket.kakel"},
		{"日本", "日本", "port.kakel.kakel"},
		{strings.Repeat("a", 64), strings.Repeat("b", 80), strings.Repeat("a", 50) + "." + strings.Repeat("b", 50) + ".kakel"},
	} {
		got := PhoneNameFor(c.port, c.kakel, nil)
		if got != c.want || !network.PhoneNameOK(got) {
			t.Errorf("%q on %q is %q, want %q", c.port, c.kakel, got, c.want)
		}
	}
}

// A map another kakel left odd, two entries of one name, can be made
// smaller; but nothing new takes a name in use, or the start page's.
func TestAnOddPhoneMapCanShrink(t *testing.T) {
	tr := startRelay(t)
	laptop, _, admin := create(t, tr)
	ctx := ctxOf(t)
	home := homeWG(t, laptop, admin)
	dev := laptop.Info.Device
	var odd []network.PhoneAddr
	for i, at := range []string{"10.98.99.2:80", "10.98.99.3:80", "10.98.99.4:80"} {
		e := entry(at, dev, fmt.Sprintf("Port %d", i), home)
		e.Name = "same.laptop.kakel"
		odd = append(odd, e)
	}
	if _, err := laptop.changeRoster(ctx, admin, nil, func(next *network.Roster) (bool, error) {
		next.PhoneAddrs = odd
		return true, nil
	}); err != nil {
		t.Fatal(err)
	}
	if err := laptop.SetPhoneAddrs(ctx, admin, odd, odd[1:]); err != nil {
		t.Fatalf("one of three alike can't be deleted: %v", err)
	}
	for _, name := range []string{"same.laptop.kakel", "start.kakel"} {
		e := entry("10.98.99.5:80", dev, "New", home)
		e.Name = name
		if err := laptop.SetPhoneAddrs(ctx, admin, odd[1:], append(slices.Clone(odd[1:]), e)); err == nil {
			t.Errorf("a new address took the name %s", name)
		}
	}
}
