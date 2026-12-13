package netmember

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/marrasen/kakel/network"
	"github.com/marrasen/kakel/relay"
)

// #384: the laptop, the only kakel that reaches picard, replaces its
// keys twice while picard is down. Picard back, it turns the new keys
// away, so the laptop signs in with the oldest key picard still knows,
// gives it the versions it missed, in order, and gets in with its keys
// in use. Then the old keys go, and picard refuses them too.
func TestReplacingKeysWhileARelayIsAway(t *testing.T) {
	home, picard := startDirRelay(t), startDirRelay(t)
	laptop, _, admin := create(t, home.testRelay)
	ctx := ctxOf(t)
	if err := laptop.AddRelay(ctx, picard.rl, picard.claim, admin); err != nil {
		t.Fatal(err)
	}
	before := network.NewID()
	share(t, laptop, before, "before")
	if err := laptop.SyncAll(ctx); err != nil {
		t.Fatal(err)
	}
	if w := laptop.WaitingFor(picard.rl.Address); w != 0 {
		t.Fatalf("%d edits wait for picard before it stops", w)
	}
	r0, _ := laptop.Roster()
	firstKey := laptop.Keys.Device

	picard.stop()
	for range 2 {
		next := adminKey(t)
		if took, err := laptop.ReplaceKeys(ctx, admin, next, ""); !took || err != nil {
			t.Fatalf("replace with picard down: %v %v", took, err)
		}
		admin = next
	}
	if got := laptop.Info.OldKeysFor; len(got) != 1 || got[0] != picard.rl.Address {
		t.Fatalf("the old keys are kept for %q, want picard only", got)
	}
	if n := len(laptop.readOldKeys()); n != 2 {
		t.Fatalf("%d old keys kept, want 2", n)
	}
	during := network.NewID()
	share(t, laptop, during, "during")
	if err := laptop.SyncAll(ctx); err != nil {
		t.Fatal(err)
	}
	want, _ := laptop.Roster()
	if want.Version != r0.Version+2 {
		t.Fatalf("the roster is at version %d, want %d", want.Version, r0.Version+2)
	}

	// Picard back, still at the version before the replacements: the
	// keys in use get in, after the old one gave it what it missed.
	picard.start(t, picard.rl.Address)
	rep := syncWith(t, laptop, picard)
	if !anyHas(rep.Mended, "old keys") {
		t.Fatalf("the sync doesn't say the old keys gave picard the roster: %+v", rep)
	}
	if v, _ := newestOn(t, laptop, picard).Version(); v != want.Version {
		t.Fatalf("picard is at version %d, want %d", v, want.Version)
	}
	got := holdsOn(t, laptop, picard)
	for _, id := range []string{before, during} {
		held, ok, err := laptop.Store.Record(id)
		if err != nil || !ok || got[id].Revision != held.Revision {
			t.Fatalf("picard holds revision %d of %s, the laptop %d (%v %v)", got[id].Revision, id, held.Revision, ok, err)
		}
	}
	if n := laptop.WaitingFor(picard.rl.Address); n != 0 {
		t.Fatalf("%d edits still wait for picard", n)
	}
	// Nothing rolled back here either.
	if now, _ := laptop.Roster(); now.Version != want.Version {
		t.Fatalf("the laptop is at version %d, want %d", now.Version, want.Version)
	}

	// Every relay lets the keys in use in: the old ones go, and picard
	// refuses them now, as home does.
	if len(laptop.Info.OldKeysFor) != 0 {
		t.Fatalf("the old keys are still kept for %q", laptop.Info.OldKeysFor)
	}
	if _, err := os.Stat(filepath.Join(laptop.Dir, oldKeysFile)); !os.IsNotExist(err) {
		t.Fatalf("the old keys are still on disk: %v", err)
	}
	for _, tr := range []*dirRelay{home, picard} {
		oc := &relay.NetworkClient{Addr: tr.rl.Address, Pin: tr.rl.Pin, Key: firstKey}
		_, err := oc.Rosters(ctx, 0)
		oc.Close()
		if !relay.KeyRefused(err) {
			t.Fatalf("%s lets the first keys in: %v", tr.rl.Address, err)
		}
	}
	// Opened again, the laptop holds no old keys and syncs everywhere.
	again, err := Open(laptop.Dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(again.Info.OldKeysFor) != 0 || len(again.readOldKeys()) != 0 {
		t.Fatal("the old keys came back on open")
	}
	syncWith(t, again, picard)
	syncWith(t, again, home)
}

// The control socket refused on picard goes through MendOn (netMend in
// the app): it gives picard the versions it missed with the old key too.
func TestMendGivesARelayThatWasAwayTheNewKeys(t *testing.T) {
	home, picard := startDirRelay(t), startDirRelay(t)
	laptop, _, admin := create(t, home.testRelay)
	ctx := ctxOf(t)
	if err := laptop.AddRelay(ctx, picard.rl, picard.claim, admin); err != nil {
		t.Fatal(err)
	}
	picard.stop()
	if took, err := laptop.ReplaceKeys(ctx, admin, adminKey(t), ""); !took || err != nil {
		t.Fatalf("replace with picard down: %v %v", took, err)
	}
	picard.start(t, picard.rl.Address)
	c := laptop.ClientOf(picard.rl)
	defer c.Close()
	if _, err := c.Control(ctx); err == nil {
		t.Fatal("picard opened the control socket to keys it can't know yet")
	}
	if _, err := laptop.MendOn(ctx, c); err != nil {
		t.Fatal(err)
	}
	ctl, err := c.Control(ctx)
	if err != nil {
		t.Fatalf("picard still refuses the new keys after the mend: %v", err)
	}
	_ = ctl.Close()
}

// anyHas reports whether a line of lines says sub.
func anyHas(lines []string, sub string) bool {
	for _, l := range lines {
		if strings.Contains(l, sub) {
			return true
		}
	}
	return false
}
