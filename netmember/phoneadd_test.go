package netmember

import (
	"encoding/json"
	"net/netip"
	"slices"
	"testing"

	"github.com/marrasen/kakel/network"
)

// Ticking the first hub to show kakel is told as that alone: the hubs this
// kakel can't read were none before and none after (#610).
func TestTheFirstHubTickedIsToldAlone(t *testing.T) {
	tr := startRelay(t)
	laptop, _, admin := create(t, tr)
	ctx := ctxOf(t)
	before := rosterOf(t, laptop)
	if _, err := laptop.TickKakelHub(ctx, admin, before.Relays[0].Address, true); err != nil {
		t.Fatal(err)
	}
	if kinds := newsKinds(laptop, before); len(kinds) != 1 || !hasKind(kinds, NewsKakelHub) {
		t.Fatalf("told %v, want the hub alone", kinds)
	}
}

func hasKind(kinds map[NewsKind]bool, k NewsKind) bool {
	_, ok := kinds[k]
	return ok
}

// Add a phone puts the phone, what it may use, and the hub ticked for it in
// one version, and its record says which hubs' addresses its codes hold.
func TestAPhoneIsAddedWithKakelInOneVersion(t *testing.T) {
	tr := startRelay(t)
	laptop, _, admin := create(t, tr)
	ctx := ctxOf(t)
	homeWG(t, laptop, admin)
	home := rosterOf(t, laptop).Relays[0].Address
	was := rosterOf(t, laptop).Version
	with := PhoneWith{Kakel: &network.PhoneKakel{Devices: []string{laptop.Info.Device, laptop.Info.Device}}, Hubs: []string{home}}
	p, err := laptop.AddPhoneWith(ctx, admin, network.NewID(), "pixel", wgPub(t), with)
	if err != nil {
		t.Fatal(err)
	}
	r := rosterOf(t, laptop)
	if r.Version != was+1 {
		t.Fatalf("version %d after %d: more than one", r.Version, was)
	}
	k, ok := r.PhoneKakelOf(p.ID)
	if !ok || k.All || !slices.Equal(k.Devices, []string{laptop.Info.Device}) || k.NoPIN || k.PIN != nil {
		t.Fatalf("pixel's entry is %+v", k)
	}
	at, ok := r.KakelHubOf(home)
	if !ok || at != netip.MustParseAddr("10.98.100.1") {
		t.Fatalf("the hub shows kakel at %v, %v", at, ok)
	}
	if b := laptop.Phones()[p.ID]; !slices.Equal(b.Kakel, []netip.Addr{at}) {
		t.Fatalf("the record says the codes hold %v", b.Kakel)
	}
	if err := laptop.PhoneCodesMade(p.ID, false, nil); err != nil {
		t.Fatal(err)
	}
	if b := laptop.Phones()[p.ID]; len(b.Kakel) != 0 {
		t.Fatalf("the record still says %v", b.Kakel)
	}
	// A computer not in the network leaves nothing half made.
	bad := PhoneWith{Kakel: &network.PhoneKakel{Devices: []string{network.NewID()}}}
	if _, err := laptop.AddPhoneWith(ctx, admin, network.NewID(), "other", wgPub(t), bad); err == nil {
		t.Fatal("a phone was added to use a computer not in the network")
	}
	if len(rosterOf(t, laptop).Phones) != 1 {
		t.Fatal("the phone refused is in the roster")
	}
}

// A browser that pairs puts its key and the PIN's hash in the roster in one
// change; one that pairs after it, at the same step, the key alone. What it
// can use is saved in one change too.
func TestABrowserPairsWithItsPINInOneChange(t *testing.T) {
	tr := startRelay(t)
	laptop, _, admin := create(t, tr)
	ctx := ctxOf(t)
	homeWG(t, laptop, admin)
	home := rosterOf(t, laptop).Relays[0].Address
	p, err := laptop.AddPhoneWith(ctx, admin, network.NewID(), "pixel", wgPub(t), PhoneWith{Kakel: &network.PhoneKakel{All: true}, Hubs: []string{home}})
	if err != nil {
		t.Fatal(err)
	}
	at, _ := rosterOf(t, laptop).KakelHubOf(home)
	was := rosterOf(t, laptop).Version
	b := network.PhoneBrowser{Hub: at, Key: newBrowserKey(t), Browser: "Firefox on Android", At: 1}
	if err := laptop.PairPhoneBrowser(ctx, admin, p.ID, b, "12345"); err == nil {
		t.Fatal("five digits were taken")
	}
	if err := laptop.PairPhoneBrowser(ctx, admin, p.ID, b, "123456"); err != nil {
		t.Fatal(err)
	}
	r := rosterOf(t, laptop)
	k, _ := r.PhoneKakelOf(p.ID)
	if r.Version != was+1 || len(k.Keys) != 1 || k.PIN == nil || !k.PIN.Matches(p.ID, "123456") {
		t.Fatalf("version %d after %d, entry %+v", r.Version, was, k)
	}
	salt := k.PIN.Salt
	b2 := b
	b2.Key, b2.Browser = newBrowserKey(t), "Safari on iPhone"
	if err := laptop.PairPhoneBrowser(ctx, admin, p.ID, b2, ""); err != nil {
		t.Fatal(err)
	}
	if k, _ := laptop.PhoneKakel(p.ID); len(k.Keys) != 2 || !slices.Equal(k.PIN.Salt, salt) {
		t.Fatalf("the second browser changed the PIN: %+v", k)
	}

	// What it can use, with no PIN, in one version: the keys stay.
	was = rosterOf(t, laptop).Version
	if err := laptop.SetPhoneKakel(ctx, admin, p.ID, false, []string{laptop.Info.Device}, false, nil); err != nil {
		t.Fatal(err)
	}
	k, _ = laptop.PhoneKakel(p.ID)
	if v := rosterOf(t, laptop).Version; v != was+1 || k.All || !k.NoPIN || k.PIN != nil || len(k.Keys) != 2 {
		t.Fatalf("version %d after %d, entry %+v", v, was, k)
	}
	// None keeps the browsers, so ticking a computer again needs no pairing.
	if err := laptop.SetPhoneKakel(ctx, admin, p.ID, false, nil, true, nil); err != nil {
		t.Fatal(err)
	}
	if k, _ := laptop.PhoneKakel(p.ID); k.All || len(k.Devices) != 0 || len(k.Keys) != 2 || k.NoPIN {
		t.Fatalf("none: %+v", k)
	}
	// A phone that opens no kakel gets nothing from None.
	other, err := laptop.AddPhone(ctx, admin, network.NewID(), "old", wgPub(t))
	if err != nil {
		t.Fatal(err)
	}
	was = rosterOf(t, laptop).Version
	if err := laptop.SetPhoneKakel(ctx, admin, other.ID, false, nil, true, nil); err != nil {
		t.Fatal(err)
	}
	if v := rosterOf(t, laptop).Version; v != was {
		t.Fatalf("None signed version %d", v)
	}
}

// Each kakel says in its device record that its door takes kakel on the
// phone; one whose record is from before says nothing, and is taken for too
// old until it writes it again.
func TestAKakelSaysItTakesThePhonesPage(t *testing.T) {
	tr := startRelay(t)
	laptop, _, admin := create(t, tr)
	server := join(t, laptop, admin, network.RoleServer, "nas")
	syncOK(t, server)
	syncOK(t, laptop)
	if page := laptop.PageKakels(); !page[laptop.Info.Device] || !page[server.Info.Device] {
		t.Fatalf("PageKakels %v", page)
	}
	// The server's record as an older kakel wrote it.
	body, err := json.Marshal(DeviceBody{Name: "nas"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := server.Write(server.Told().DeviceRecord, network.KindDevice, server.Info.Device, body, false); err != nil {
		t.Fatal(err)
	}
	ring, err := server.Store.Keyring(server.keys().Box)
	if err != nil {
		t.Fatal(err)
	}
	if !server.deviceOwed(rosterOf(t, server), ring) {
		t.Fatal("a record without the page isn't owed")
	}
	syncOK(t, server)
	if server.deviceOwed(rosterOf(t, server), ring) {
		t.Fatal("written again, the record is still owed")
	}
	syncOK(t, laptop)
	if !laptop.PageKakels()[server.Info.Device] {
		t.Fatal("the server didn't say it again")
	}
}
