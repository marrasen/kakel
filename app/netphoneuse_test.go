package app

import (
	"net/netip"
	"testing"

	"github.com/marrasen/kakel/network"
)

// phoneRow is the phone id's row in Settings › Network.
func phoneRow(a *app, id string) (NetPhone, bool) {
	for _, p := range a.st.Network.Phones {
		if p.ID == id {
			return p, true
		}
	}
	return NetPhone{}, false
}

// What it can use… changes the computers and the PIN in one version and
// keeps the browsers paired: the row says what it may use. Asking for a PIN
// again, with none chosen since, shows the codes again to pair with one.
func TestWhatItCanUseChangesItInOneVersion(t *testing.T) {
	pt := startPairTest(t)
	a := pt.a
	phone := a.net.adding.phone.ID
	if _, err := pt.dial(t, newBrowser(t), pairing(pt.secret(), "123456", "Firefox")); err != nil {
		t.Fatal(err)
	}
	a.handle(NetworkPhoneDone{})
	a.handle(ShowSettings{Tab: SettingsTabNetwork})
	waitFor(t, a, "the row", func() bool { p, ok := phoneRow(a, phone); return ok && p.Uses == "all your computers" && !p.Unpaired })

	edit := func(use string, only []string, pin bool) {
		t.Helper()
		a.handle(NetworkPhoneUse{ID: phone})
		waitFor(t, a, "What it can use…", func() bool { add := a.st.Network.PhoneAdd; return add != nil && add.Edit && add.Use != nil })
		if add := a.st.Network.PhoneAdd; add.Title != "What pixel can use" || add.Steps != nil {
			t.Fatalf("the page is %q with steps %v", add.Title, add.Steps)
		}
		was, _ := a.net.m.Roster()
		a.handle(NetworkPhoneFor{Use: use, Only: only, PIN: pin})
		waitFor(t, a, "saved", func() bool {
			now, _ := a.net.m.Roster()
			add := a.st.Network.PhoneAdd
			return now.Version == was.Version+1 && a.net.busy == "" && (add == nil || !add.Edit)
		})
	}
	me := a.net.info.Device
	edit(NetUseOnly, []string{me}, false)
	k, _ := a.net.m.PhoneKakel(phone)
	if k.All || len(k.Devices) != 1 || k.Devices[0] != me || !k.NoPIN || k.PIN != nil || len(k.Keys) != 1 {
		t.Fatalf("Only this computer without a PIN: %+v", k)
	}
	d, _ := a.net.roster.Device(me)
	waitFor(t, a, "the row", func() bool { p, _ := phoneRow(a, phone); return p.Uses == a.netKakelName(d) })
	if a.st.Network.PhoneAdd != nil {
		t.Fatal("the codes show again for a phone that needs none")
	}

	edit(NetUseNone, nil, false)
	if k, _ := a.net.m.PhoneKakel(phone); k.All || len(k.Devices) != 0 || len(k.Keys) != 1 {
		t.Fatalf("None: %+v", k)
	}
	waitFor(t, a, "the row", func() bool { p, _ := phoneRow(a, phone); return p.Uses == "programs only" && !p.Kakel })

	// The PIN asked for again: none is chosen, so the codes show, to pair.
	edit(NetUseAll, nil, true)
	waitFor(t, a, "the codes again", func() bool { add := a.st.Network.PhoneAdd; return add != nil && add.Show && !add.Edit })
	if p, _ := phoneRow(a, phone); !p.Unpaired || p.Uses != "all your computers" {
		t.Fatalf("the row says %+v", p)
	}
	if !pt.said.has("pixel may use all your computers now") {
		t.Fatalf("not in the Window Log:\n%s", pt.said)
	}
}

// A phone locked after too many wrong PINs says so on its row, and has
// Unlock: after it, the row says nothing of it, and the Window Log says it.
func TestUnlockAPhone(t *testing.T) {
	pt := startPairTest(t)
	a := pt.a
	phone := a.net.adding.phone.ID
	if _, err := pt.dial(t, newBrowser(t), pairing(pt.secret(), "123456", "Firefox")); err != nil {
		t.Fatal(err)
	}
	a.handle(NetworkPhoneDone{})
	if err := a.net.m.LockPhone(phone); err != nil {
		t.Fatal(err)
	}
	a.handle(ShowSettings{Tab: SettingsTabNetwork})
	waitFor(t, a, "the row locked", func() bool { p, _ := phoneRow(a, phone); return p.Locked })
	a.handle(NetworkPhoneUnlock{ID: phone})
	waitFor(t, a, "the row unlocked", func() bool { p, _ := phoneRow(a, phone); return !p.Locked && a.net.busy == "" })
	if locked, err := a.net.m.PhoneLocked(phone); err != nil || locked {
		t.Fatalf("locked %v: %v", locked, err)
	}
	if !pt.said.has("unlocked pixel") {
		t.Fatalf("not in the Window Log:\n%s", pt.said)
	}
}

// A hub is the user's own, and ticked as the first phone with kakel is
// added, when it runs on one of their laptops or desktops, or on a server of
// theirs that answers at home on a network this computer is on. A relay on
// its own, or a hub ticked or unticked before, is left as it is.
func TestOwnHubsAreTickedForTheFirstPhone(t *testing.T) {
	was := hubAtHomeHere
	home := false
	hubAtHomeHere = func([]string) bool { return home }
	t.Cleanup(func() { hubAtHomeHere = was })
	wg := &network.RelayWG{Key: make([]byte, 32), Port: 51820}
	r := &network.Roster{
		Devices: []network.Device{{ID: "lap", Role: network.RoleAdmin}, {ID: "nas", Role: network.RoleServer}},
		Relays: []network.Relay{
			{Address: "lap-hub", WireGuard: wg, Hub: &network.Hub{Device: "lap"}},
			{Address: "nas-hub", WireGuard: wg, Hub: &network.Hub{Device: "nas"}},
			{Address: "rented", WireGuard: wg, Hub: &network.Hub{}},
			{Address: "old-relay", WireGuard: wg},
		},
	}
	pt := phoneTestOn(t, false, func() netLaptop { return startHubLaptop(t) })
	a := pt.a
	// The events of the app run on this goroutine: the roster stands in
	// until the test ends, and is then the app's again.
	held := a.net.roster
	a.net.roster = r
	defer func() { a.net.roster = held }()
	add := &phoneAdding{use: phoneUseNew()}
	if got := a.phoneWith(add).Hubs; len(got) != 1 || got[0] != "lap-hub" {
		t.Fatalf("away from home, ticked %v", got)
	}
	home = true
	if got := a.phoneWith(add).Hubs; len(got) != 2 || got[1] != "nas-hub" {
		t.Fatalf("at home, ticked %v", got)
	}
	// Programs only: nothing is ticked.
	if got := a.phoneWith(&phoneAdding{use: phoneUse{kind: NetUseNone}}); got.Kakel != nil || got.Hubs != nil {
		t.Fatalf("a phone without kakel: %+v", got)
	}
	// Unticked before: left as it is.
	r.KakelHubs = []network.KakelHub{{Hub: "lap-hub", Addr: netip.MustParseAddr("10.98.100.1"), Off: true}}
	if got := a.phoneWith(add).Hubs; len(got) != 1 || got[0] != "nas-hub" {
		t.Fatalf("with one unticked before, ticked %v", got)
	}
}
