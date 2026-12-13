package netmember

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/marrasen/kakel/network"
	"github.com/marrasen/kakel/relay"
)

// syncWith syncs k in full with the relay tr, and fails on an error.
func syncWith(t *testing.T, k *Member, tr *dirRelay) SyncReport {
	t.Helper()
	c := k.ClientOf(tr.rl)
	defer c.Close()
	_, rep, err := k.Sync(ctxOf(t), c, 0)
	if err != nil {
		t.Fatalf("%s: sync with %s: %v (%+v)", k.Info.DeviceName, tr.rl.Address, err, rep)
	}
	return rep
}

// holdsOn is the copy of each record the relay tr holds, as k reads it.
func holdsOn(t *testing.T, k *Member, tr *dirRelay) map[string]network.Sealed {
	t.Helper()
	c := k.ClientOf(tr.rl)
	defer c.Close()
	p, err := c.Records(ctxOf(t), 0)
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]network.Sealed{}
	for _, sl := range p.Records {
		out[sl.ID] = sl
	}
	return out
}

// The acceptance line, in netmember: a second relay, added with its
// claim token, holds the network; with the home relay stopped the edits
// go to picard, and the home relay is caught up when it is back; a wiped
// picard is filled again; and the relays come off the roster again, the
// last one never.
func TestASecondRelayCarriesTheNetwork(t *testing.T) {
	home, picard := startDirRelay(t), startDirRelay(t)
	laptop, _, admin := create(t, home.testRelay)
	desktop, _ := joinAdmin(t, laptop, admin, "desktop")
	ctx := ctxOf(t)

	// A claim token typed wrong: the roster lists the relay, which
	// holds nothing yet; typed again, it takes the network.
	err := laptop.AddRelay(ctx, picard.rl, "AAAA-BBBB", admin)
	if err == nil || !strings.Contains(err.Error(), "claim token") {
		t.Fatalf("a wrong claim token: %v", err)
	}
	if r, _ := laptop.Roster(); len(r.Relays) != 2 || r.Relays[0].Address != home.rl.Address || r.Relays[1].Address != picard.rl.Address {
		t.Fatalf("the roster lists %+v, want home then picard", r.Relays)
	}
	if err := laptop.AddRelay(ctx, picard.rl, picard.claim, admin); err != nil {
		t.Fatal(err)
	}
	// Picard holds the roster, and the desktop's key: the desktop gets
	// in, and opens the network's data there.
	syncWith(t, desktop, home)
	if r, _ := desktop.Roster(); len(r.Relays) != 2 {
		t.Fatalf("the desktop holds %d relays", len(r.Relays))
	}
	dc := desktop.ClientOf(picard.rl)
	kp, err := dc.Keys(ctx)
	dc.Close()
	if err != nil {
		t.Fatalf("the desktop on picard: %v", err)
	}
	if len(kp.Keys) == 0 || len(kp.Keys[len(kp.Keys)-1].Devices[desktop.Info.Device]) == 0 {
		t.Fatalf("picard holds no key for the desktop: %+v", kp.Keys)
	}
	// Adding it again changes nothing; another fingerprint is refused.
	if err := laptop.AddRelay(ctx, picard.rl, "", admin); err != nil {
		t.Fatal(err)
	}
	other := picard.rl
	other.Pin = home.rl.Pin
	if err := laptop.AddRelay(ctx, other, "", admin); err == nil {
		t.Fatal("the same address with another fingerprint was taken")
	}
	if r, _ := laptop.Roster(); len(r.Relays) != 2 {
		t.Fatalf("the roster lists %d relays", len(r.Relays))
	}

	// The home relay stops: the edit goes to picard, and waits for home.
	home.stop()
	id := network.NewID()
	share(t, laptop, id, "router")
	if err := laptop.SyncAll(ctx); err != nil {
		t.Fatalf("sync with home stopped: %v", err)
	}
	if w, p := laptop.WaitingFor(home.rl.Address), laptop.WaitingFor(picard.rl.Address); w != 1 || p != 0 {
		t.Fatalf("waiting for home %d, for picard %d: want 1 and 0", w, p)
	}
	syncWith(t, desktop, picard)
	if n, _ := nameOf(t, desktop, id); n != "router" {
		t.Fatalf("the desktop took %q through picard", n)
	}

	// Home back: it is caught up, and nothing waits any more.
	home.start(t, home.rl.Address)
	rep := syncWith(t, desktop, home)
	if len(rep.Stale) > 0 {
		t.Fatalf("the home relay, only away, was named as holding back: %q", rep.Stale)
	}
	syncWith(t, laptop, home)
	if n := laptop.Waiting(); n != 0 {
		t.Fatalf("%d edits still wait", n)
	}
	if got := holdsOn(t, laptop, home)[id]; got.Revision != 1 {
		t.Fatalf("home holds revision %d of the edit made while it was away", got.Revision)
	}

	// Picard wiped: its key stays (the roster pins it), and so does
	// whose it is. It takes the network back from whichever kakel
	// reaches it first.
	picard.wipe(t, relay.RosterFile, relay.RecordsFile, relay.KeysFile)
	if _, err := desktop.MendOn(ctx, desktop.ClientOf(picard.rl)); err != nil {
		t.Fatal(err)
	}
	rep = syncWith(t, desktop, picard)
	if rep.Refilled == 0 {
		t.Fatalf("picard wasn't filled again: %+v", rep)
	}
	if got := holdsOn(t, desktop, picard)[id]; got.Revision != 1 {
		t.Fatalf("picard holds revision %d after the refill", got.Revision)
	}

	// Off the roster again: home, then never the last one.
	if err := laptop.RemoveRelay(ctx, home.rl.Address, admin); err != nil {
		t.Fatal(err)
	}
	if r, _ := laptop.Roster(); len(r.Relays) != 1 || r.Relays[0].Address != picard.rl.Address {
		t.Fatalf("the roster lists %+v, want picard alone", r.Relays)
	}
	if err := laptop.RemoveRelay(ctx, picard.rl.Address, admin); err == nil || !strings.Contains(err.Error(), "only relay") {
		t.Fatalf("the last relay: %v", err)
	}
	// Picard carried the change to the desktop.
	syncWith(t, desktop, picard)
	if r, _ := desktop.Roster(); len(r.Relays) != 1 {
		t.Fatalf("the desktop holds %d relays", len(r.Relays))
	}
}

// A kakel joins through the relays in the invite's order: with the home
// relay stopped, it joins through picard, and is approved there.
func TestAJoinTriesTheRelaysInOrder(t *testing.T) {
	home, picard := startDirRelay(t), startDirRelay(t)
	laptop, _, admin := create(t, home.testRelay)
	ctx := ctxOf(t)
	if err := laptop.AddRelay(ctx, picard.rl, picard.claim, admin); err != nil {
		t.Fatal(err)
	}
	home.stop()
	inv, err := laptop.Invite(ctx, network.RoleServer, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if len(inv.Invite.Relays) != 2 {
		t.Fatalf("the invite names %d relays", len(inv.Invite.Relays))
	}
	server, _ := enrol(t, inv, "server")
	e, ok, err := laptop.Enrolment(ctx, inv.Invite.ID(), time.Now())
	if err != nil || !ok {
		t.Fatalf("no enrolment through picard: %v, %v", ok, err)
	}
	if err := laptop.Approve(ctx, e, admin); err != nil {
		t.Fatal(err)
	}
	if ok, err := server.Approved(ctx); !ok || err != nil {
		t.Fatalf("not approved through picard: %v, %v", ok, err)
	}
	// Home back: the server is in its roster too, from the laptop's sync.
	home.start(t, home.rl.Address)
	syncWith(t, laptop, home)
	if _, err := server.ClientOf(home.rl).Rosters(ctx, 0); err != nil {
		t.Fatalf("home doesn't let the server in: %v", err)
	}
}

// A relay's pin comes from the signed roster only: a relay that isn't
// the one the roster pins at an address is never talked to, and nothing
// a relay holds adds a relay.
func TestARelaysPinIsTheRosters(t *testing.T) {
	home, picard := startDirRelay(t), startDirRelay(t)
	laptop, _, admin := create(t, home.testRelay)
	ctx := ctxOf(t)
	// The fingerprint typed is home's, at picard's address: picard shows
	// another certificate, and nothing is signed.
	wrong := network.Relay{Address: picard.rl.Address, Pin: home.rl.Pin}
	if err := laptop.AddRelay(ctx, wrong, picard.claim, admin); err == nil {
		t.Fatal("a relay showing another certificate was added")
	}
	if r, _ := laptop.Roster(); len(r.Relays) != 1 || r.Version != 1 {
		t.Fatalf("the roster changed: version %d, %d relays", r.Version, len(r.Relays))
	}
	rls, err := laptop.Relays()
	if err != nil || len(rls) != 1 {
		t.Fatalf("relays %+v, %v", rls, err)
	}
}

// keysOn reports whether the relay tr holds the data key of epoch, as k
// reads it.
func keysOn(t *testing.T, k *Member, tr *dirRelay, epoch uint64) bool {
	t.Helper()
	c := k.ClientOf(tr.rl)
	defer c.Close()
	kp, err := c.Keys(ctxOf(t))
	if err != nil {
		t.Fatal(err)
	}
	return slices.ContainsFunc(kp.Keys, func(w relay.WrappedKeys) bool { return w.Epoch == epoch })
}

// The issue's acceptance line for removal: with the home relay stopped,
// the laptop removes the desktop through picard; picard refuses the
// desktop, which, reaching only picard, gets the proof there; the server
// follows into the new epoch through picard; and home, back, is given
// the roster and the new data key, and refuses the desktop too.
func TestRemovingAKakelGoesThroughPicard(t *testing.T) {
	home, picard := startDirRelay(t), startDirRelay(t)
	laptop, _, admin := create(t, home.testRelay)
	desktop, _ := joinAdmin(t, laptop, admin, "desktop")
	server := join(t, laptop, admin, network.RoleServer, "server")
	ctx := ctxOf(t)
	if err := laptop.AddRelay(ctx, picard.rl, picard.claim, admin); err != nil {
		t.Fatal(err)
	}
	for _, k := range []*Member{desktop, server} {
		syncWith(t, k, home)
	}

	home.stop()
	out := removeOK(t, laptop, desktop, admin)
	if out.Device.ID != desktop.Info.Device {
		t.Fatalf("removed %s", out.Device.ID)
	}
	after, _ := laptop.Roster()
	if _, in := after.Device(desktop.Info.Device); in {
		t.Fatal("the roster still lists the desktop")
	}
	dc := desktop.ClientOf(picard.rl)
	if _, err := dc.Rosters(ctx, 0); err == nil {
		t.Fatal("picard still lets the desktop in")
	}
	dc.Close()
	// The desktop reaches only picard: home is first, and away.
	proof, err := desktop.RemovalProof(ctx)
	if err != nil || len(proof) == 0 {
		t.Fatalf("no proof through picard: %d versions, %v", len(proof), err)
	}
	if removed, err := desktop.TakeRemoval(ctx, proof); !removed || err != nil {
		t.Fatalf("the desktop took the proof as %v, %v", removed, err)
	}
	if !keysOn(t, laptop, picard, after.Epoch) {
		t.Fatal("picard lacks the new data key")
	}
	// The server follows, and opens what the laptop writes after.
	id := network.NewID()
	share(t, laptop, id, "after")
	if err := laptop.SyncAll(ctx); err != nil {
		t.Fatal(err)
	}
	syncWith(t, server, picard)
	if n, _ := nameOf(t, server, id); n != "after" {
		t.Fatalf("the server read %q through picard", n)
	}

	// Home back: the laptop's next sync with it gives it the roster, and
	// MendKeysOn the new data key the rotation kept for it.
	home.start(t, home.rl.Address)
	syncWith(t, laptop, home)
	hc := laptop.ClientOf(home.rl)
	if _, err := laptop.MendKeysOn(ctx, hc); err != nil {
		t.Fatal(err)
	}
	hc.Close()
	if !keysOn(t, laptop, home, after.Epoch) {
		t.Fatal("home lacks the new data key")
	}
	if _, waits := laptop.readRotation(); waits {
		t.Fatal("the rotation still waits once both relays hold its key")
	}
	dc = desktop.ClientOf(home.rl)
	defer dc.Close()
	if _, err := dc.Rosters(ctx, 0); err == nil {
		t.Fatal("home still lets the desktop in")
	}
}

// Three edits on one relay lose to one later edit on the other: the
// laptop saves a shared record three times while home is away, so
// picard holds revision 4; the desktop saves it once after, while picard
// is away, so home holds its revision 2. The server, holding picard's
// copy, never writes it over home's; the desktop puts its edit on top
// of picard's; and every kakel and both relays end up with the
// desktop's edit, the laptop's said as lost.
func TestThreeEditsLoseToOneLaterEdit(t *testing.T) {
	home, picard := startDirRelay(t), startDirRelay(t)
	laptop, _, admin := create(t, home.testRelay)
	desktop, _ := joinAdmin(t, laptop, admin, "desktop")
	server := join(t, laptop, admin, network.RoleServer, "server")
	ctx := ctxOf(t)
	if err := laptop.AddRelay(ctx, picard.rl, picard.claim, admin); err != nil {
		t.Fatal(err)
	}
	id := network.NewID()
	share(t, laptop, id, "first")
	if err := laptop.SyncAll(ctx); err != nil {
		t.Fatal(err)
	}
	for _, k := range []*Member{desktop, server} {
		syncWith(t, k, home)
		syncWith(t, k, picard)
	}

	home.stop()
	for _, n := range []string{"laptop 1", "laptop 2", "laptop 3"} {
		share(t, laptop, id, n)
	}
	if err := laptop.SyncAll(ctx); err != nil {
		t.Fatal(err)
	}
	home.start(t, home.rl.Address)
	picard.stop()
	time.Sleep(5 * time.Millisecond)
	share(t, desktop, id, "desktop")
	if err := desktop.SyncAll(ctx); err != nil {
		t.Fatal(err)
	}
	picard.start(t, picard.rl.Address)
	if got := holdsOn(t, laptop, picard)[id].Revision; got != 4 {
		t.Fatalf("picard holds revision %d, want the laptop's 4", got)
	}
	homeHad := holdsOn(t, laptop, home)[id]
	if homeHad.Revision != 2 {
		t.Fatalf("home holds revision %d, want the desktop's 2", homeHad.Revision)
	}

	// The server takes picard's copy, then sees home's: it writes
	// nothing over home's later edit.
	syncWith(t, server, picard)
	syncWith(t, server, home)
	if got := holdsOn(t, laptop, home)[id]; !sameSealed(got, homeHad) {
		t.Fatalf("the server wrote revision %d over the desktop's later edit on home", got.Revision)
	}

	// The desktop puts its edit on top of picard's, and says the
	// laptop's lost.
	syncWith(t, desktop, home)
	rep := syncWith(t, desktop, picard)
	if len(rep.Lost) == 0 {
		t.Fatalf("the desktop said nothing lost: %+v", rep)
	}
	syncWith(t, desktop, home)
	if n, rev := nameOf(t, desktop, id); n != "desktop" || rev != 5 {
		t.Fatalf("the desktop holds %q at revision %d, want its own at 5", n, rev)
	}

	var lost []string
	for _, k := range []*Member{laptop, server} {
		for _, tr := range []*dirRelay{picard, home} {
			lost = append(lost, syncWith(t, k, tr).Lost...)
		}
	}
	if len(lost) == 0 {
		t.Fatal("the laptop said nothing of its edits lost")
	}
	for _, k := range []*Member{laptop, desktop, server} {
		if n, _ := nameOf(t, k, id); n != "desktop" {
			t.Fatalf("%s holds %q", k.Info.DeviceName, n)
		}
		if w := k.Waiting(); w != 0 {
			t.Fatalf("%s has %d edits waiting", k.Info.DeviceName, w)
		}
	}
	h, p := holdsOn(t, laptop, home)[id], holdsOn(t, laptop, picard)[id]
	if !sameSealed(h, p) || h.Revision != 5 {
		t.Fatalf("home holds revision %d, picard %d: want the same, 5", h.Revision, p.Revision)
	}
}

// An invite made while home was away is open only on picard. Home, back
// and first in the invite, doesn't know it: the join goes on to picard,
// and the server is approved.
func TestAnInviteOpenOnlyOnPicardJoins(t *testing.T) {
	home, picard := startDirRelay(t), startDirRelay(t)
	laptop, _, admin := create(t, home.testRelay)
	ctx := ctxOf(t)
	if err := laptop.AddRelay(ctx, picard.rl, picard.claim, admin); err != nil {
		t.Fatal(err)
	}
	home.stop()
	inv, err := laptop.Invite(ctx, network.RoleServer, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	home.start(t, home.rl.Address)
	server, _ := enrol(t, inv, "server")
	e, ok, err := laptop.Enrolment(ctx, inv.Invite.ID(), time.Now())
	if err != nil || !ok {
		t.Fatalf("no enrolment: %v, %v", ok, err)
	}
	if err := laptop.Approve(ctx, e, admin); err != nil {
		t.Fatal(err)
	}
	if ok, err := server.Approved(ctx); !ok || err != nil {
		t.Fatalf("not approved: %v, %v", ok, err)
	}
}
