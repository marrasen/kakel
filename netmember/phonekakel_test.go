package netmember

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"net/netip"
	"slices"
	"testing"

	"github.com/marrasen/kakel/network"
)

func newBrowserKey(t *testing.T) ed25519.PublicKey {
	t.Helper()
	pub, _, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	return pub
}

// newsKinds are the kinds of what was told from was on, by m, and whether
// each only goes with another.
func newsKinds(m *Member, was *network.Roster) map[NewsKind]bool {
	out := map[NewsKind]bool{}
	for _, n := range m.News(was, nil) {
		out[n.Kind] = n.Follows
	}
	return out
}

// A laptop sets what a phone may use, ticks a hub, pairs a browser and sets a
// PIN, each told on the others; a server changes none of it. A computer that
// leaves goes off the phone's list.
func TestKakelOnThePhone(t *testing.T) {
	tr := startRelay(t)
	laptop, _, admin := create(t, tr)
	desktop, deskAdmin := joinAdmin(t, laptop, admin, "desktop")
	server := join(t, laptop, admin, network.RoleServer, "nas")
	ctx := ctxOf(t)
	homeWG(t, laptop, admin)
	p, err := laptop.AddPhone(ctx, admin, network.NewID(), "pixel", wgPub(t))
	if err != nil {
		t.Fatal(err)
	}
	home := rosterOf(t, laptop).Relays[0].Address

	// The hub's address stays its own.
	at, err := laptop.TickKakelHub(ctx, admin, home, true)
	if err != nil || at != netip.MustParseAddr("10.98.100.1") {
		t.Fatalf("ticked at %v: %v", at, err)
	}
	if at, err := laptop.TickKakelHub(ctx, admin, home, false); err != nil || at != netip.MustParseAddr("10.98.100.1") {
		t.Fatalf("unticked at %v: %v", at, err)
	}
	if len(laptop.KakelHubs()) != 0 {
		t.Fatal("an unticked hub shows kakel")
	}
	if at, err := laptop.TickKakelHub(ctx, admin, home, true); err != nil || at != netip.MustParseAddr("10.98.100.1") {
		t.Fatalf("ticked again at %v: %v", at, err)
	}
	if _, err := laptop.TickKakelHub(ctx, admin, "nowhere.example:7443", true); err == nil {
		t.Fatal("a hub the roster doesn't list was ticked")
	}

	syncOK(t, desktop)
	before := rosterOf(t, laptop)
	if err := desktop.SetPhoneUse(ctx, deskAdmin, p.ID, false, []string{laptop.Info.Device, server.Info.Device, laptop.Info.Device}); err != nil {
		t.Fatal(err)
	}
	if err := desktop.SetPhoneUse(ctx, deskAdmin, p.ID, false, []string{network.NewID()}); err == nil {
		t.Fatal("a computer not in the network was taken")
	}
	syncOK(t, laptop)
	if kinds := newsKinds(laptop, before); len(kinds) != 1 || kinds[NewsPhoneUse] {
		t.Fatalf("told on the laptop: %v", kinds)
	}
	k, ok := laptop.PhoneKakel(p.ID)
	if !ok || !slices.Equal(k.Devices, []string{laptop.Info.Device, server.Info.Device}) || k.All || k.NoPIN || k.PIN != nil {
		t.Fatalf("pixel may use %+v", k)
	}

	// A browser, for the ticked hub only.
	key := newBrowserKey(t)
	b := network.PhoneBrowser{Hub: at, Key: key, Browser: "Firefox on Android", At: 1}
	if err := laptop.AddPhoneBrowser(ctx, admin, p.ID, b); err != nil {
		t.Fatal(err)
	}
	if err := laptop.AddPhoneBrowser(ctx, admin, p.ID, b); err != nil {
		t.Fatalf("the same browser again: %v", err)
	}
	other := b
	other.Key, other.Hub = newBrowserKey(t), netip.MustParseAddr("10.98.100.9")
	if err := laptop.AddPhoneBrowser(ctx, admin, p.ID, other); err == nil {
		t.Fatal("a browser for a hub that shows no kakel")
	}
	bad := b
	bad.Browser = ""
	if err := laptop.AddPhoneBrowser(ctx, admin, p.ID, bad); err == nil {
		t.Fatal("a browser with no name")
	}
	if k, _ := laptop.PhoneKakel(p.ID); len(k.KeysFor(at)) != 1 {
		t.Fatalf("keys %+v", k.Keys)
	}

	// The PIN.
	if err := laptop.SetPhonePIN(ctx, admin, p.ID, "12345"); err == nil {
		t.Fatal("five digits were taken")
	}
	if err := laptop.SetPhonePIN(ctx, admin, p.ID, "123456"); err != nil {
		t.Fatal(err)
	}
	if k, _ := laptop.PhoneKakel(p.ID); k.PIN == nil || !k.PIN.Matches(p.ID, "123456") {
		t.Fatalf("the PIN is %+v", k.PIN)
	}

	// A server changes none of it.
	syncOK(t, server)
	for name, err := range map[string]error{
		"use":     server.SetPhoneUse(ctx, admin, p.ID, true, nil),
		"browser": server.AddPhoneBrowser(ctx, admin, p.ID, b),
		"PIN":     server.SetPhonePIN(ctx, admin, p.ID, "654321"),
		"tick":    func() error { _, err := server.TickKakelHub(ctx, admin, home, false); return err }(),
		"unlock":  server.UnlockPhone(p.ID),
	} {
		if err != errPhonesAdmin {
			t.Errorf("a server's %s: %v", name, err)
		}
	}

	// The server locks the phone, every computer reads it, and the laptop
	// unlocks it.
	if err := server.LockPhone(p.ID); err != nil {
		t.Fatal(err)
	}
	syncOK(t, server)
	syncOK(t, laptop)
	if !phoneLocked(t, laptop, p.ID) || !phoneLocked(t, server, p.ID) {
		t.Fatal("the lock isn't read")
	}
	if err := laptop.UnlockPhone(p.ID); err != nil {
		t.Fatal(err)
	}
	syncOK(t, laptop)
	syncOK(t, server)
	if phoneLocked(t, laptop, p.ID) || phoneLocked(t, server, p.ID) {
		t.Fatal("unlocked, and still locked")
	}
	// A lock after it holds; a new PIN ends it.
	if err := server.LockPhone(p.ID); err != nil {
		t.Fatal(err)
	}
	syncOK(t, server)
	syncOK(t, laptop)
	if !phoneLocked(t, laptop, p.ID) {
		t.Fatal("a second lock was cleared by the unlock before it")
	}
	if err := laptop.SetPhonePIN(ctx, admin, p.ID, "123456"); err != nil {
		t.Fatal(err)
	}
	if phoneLocked(t, laptop, p.ID) {
		t.Fatal("a new PIN left the lock")
	}

	// No PIN asked for.
	if err := laptop.AskPhonePIN(ctx, admin, p.ID, false); err != nil {
		t.Fatal(err)
	}
	if k, _ := laptop.PhoneKakel(p.ID); !k.NoPIN || k.PIN != nil {
		t.Fatalf("no PIN: %+v", k)
	}
	syncOK(t, server)
	if err := server.LockPhone(p.ID); err == nil {
		t.Fatal("a phone with no PIN was locked")
	}

	// The server leaves, and the phone's list with it, which is told with it.
	before = rosterOf(t, laptop)
	if _, err := laptop.Remove(ctx, RemoveRequest{Device: server.Info.Device, Admin: admin}); err != nil {
		t.Fatal(err)
	}
	if k, _ := laptop.PhoneKakel(p.ID); !slices.Equal(k.Devices, []string{laptop.Info.Device}) {
		t.Fatalf("after the server left: %v", k.Devices)
	}
	if p, _ := rosterOf(t, laptop).Phone(p.ID); !slices.Equal(p.Kakel.Devices, []string{laptop.Info.Device}) {
		t.Fatalf("the roster keeps %v", p.Kakel.Devices)
	}
	if follows, told := newsKinds(laptop, before)[NewsPhoneUse]; !told || !follows {
		t.Fatalf("the list's change is told on its own: %v", newsKinds(laptop, before))
	}

	// The browser removed; kakel off.
	if err := laptop.RemovePhoneBrowser(ctx, admin, p.ID, key); err != nil {
		t.Fatal(err)
	}
	if k, _ := laptop.PhoneKakel(p.ID); len(k.Keys) != 0 {
		t.Fatalf("keys %+v", k.Keys)
	}
	if err := laptop.StopPhoneKakel(ctx, admin, p.ID); err != nil {
		t.Fatal(err)
	}
	if _, ok := laptop.PhoneKakel(p.ID); ok {
		t.Fatal("pixel still opens kakel")
	}
	if err := laptop.SetPhonePIN(ctx, admin, p.ID, "123456"); err == nil {
		t.Fatal("a PIN for a phone that opens no kakel")
	}
	if got, _ := rosterOf(t, laptop).Phone(p.ID); got.Kakel != nil || !bytes.Equal(got.WireGuard, p.WireGuard) {
		t.Fatalf("the phone is %+v", got)
	}
}

// phoneLocked is m.PhoneLocked(id), which must read what it needs.
func phoneLocked(t *testing.T, m *Member, id string) bool {
	t.Helper()
	locked, err := m.PhoneLocked(id)
	if err != nil {
		t.Fatal(err)
	}
	return locked
}
