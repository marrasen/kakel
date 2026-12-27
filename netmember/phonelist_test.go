package netmember

import (
	"errors"
	"strings"
	"testing"

	"github.com/marrasen/kakel/network"
)

// A new name goes in the phone's record alone: no version is signed, and
// the kakel that keeps its key is the one it was.
func TestRenamePhone(t *testing.T) {
	tr := startRelay(t)
	laptop, _, admin := create(t, tr)
	desktop, _ := joinAdmin(t, laptop, admin, "desktop")
	ctx := ctxOf(t)
	homeWG(t, laptop, admin)
	p, err := laptop.AddPhone(ctx, admin, network.NewID(), "pixel", wgPub(t))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := laptop.AddPhone(ctx, admin, network.NewID(), "tablet", wgPub(t)); err != nil {
		t.Fatal(err)
	}
	syncOK(t, laptop)
	syncOK(t, desktop)
	before := rosterOf(t, desktop).Version
	for _, bad := range []string{"", "Tablet"} {
		if desktop.RenamePhone(p.ID, bad) == nil {
			t.Errorf("pixel may be called %q", bad)
		}
	}
	if err := desktop.RenamePhone(p.ID, "Pixel"); err != nil {
		t.Fatalf("its own name, with a capital: %v", err)
	}
	if err := desktop.PhoneCodesMade(p.ID, true, nil); err != nil {
		t.Fatal(err)
	}
	if b := desktop.Phones()[p.ID]; b.Name != "Pixel" || b.KeptBy != laptop.Info.Device || !b.Names {
		t.Fatalf("the record is %+v", b)
	}
	if v := rosterOf(t, desktop).Version; v != before {
		t.Fatalf("version %d, from %d", v, before)
	}
	if err := desktop.RenamePhone(network.NewID(), "other"); err == nil || !strings.Contains(err.Error(), "not in the network") {
		t.Fatalf("a phone that isn't there: %v", err)
	}
}

// A kakel given new keys of its own has a new device ID, and still keeps
// its phones' keys, as their records then say.
func TestReplacedKeysStillKeepPhones(t *testing.T) {
	tr := startRelay(t)
	laptop, _, admin := create(t, tr)
	ctx := ctxOf(t)
	homeWG(t, laptop, admin)
	p, err := laptop.AddPhone(ctx, admin, network.NewID(), "pixel", wgPub(t))
	if err != nil {
		t.Fatal(err)
	}
	was := laptop.Info.Device
	if took, err := laptop.ReplaceKeys(ctx, admin, adminKey(t), ""); !took || err != nil {
		t.Fatal(took, err)
	}
	if b := laptop.Phones()[p.ID]; laptop.Info.Device == was || b.KeptBy != laptop.Info.Device || b.Name != "pixel" {
		t.Fatalf("the record is %+v, this kakel %s", b, laptop.Info.Device)
	}
}

// A key is unused only once no phone has it and every relay says so.
func TestPhoneKeyUnused(t *testing.T) {
	tr := startRelay(t)
	laptop, _, admin := create(t, tr)
	ctx := ctxOf(t)
	homeWG(t, laptop, admin)
	old := wgPub(t)
	p, err := laptop.AddPhone(ctx, admin, network.NewID(), "pixel", old)
	if err != nil {
		t.Fatal(err)
	}
	if err := laptop.PhoneKeyUnused(ctx, old); !errors.Is(err, ErrPhoneKnown) {
		t.Fatalf("a key in use: %v", err)
	}
	if err := laptop.NewPhoneKey(ctx, admin, p.ID, wgPub(t)); err != nil {
		t.Fatal(err)
	}
	if err := laptop.PhoneKeyUnused(ctx, old); err != nil {
		t.Fatalf("a key no phone has: %v", err)
	}
}

// Keys replaced, the relay's answer lost: as the kakel moves to its new
// keys later, it still keeps its phones' keys, reads what it wrote, and
// has its name.
func TestKeysReplacedLaterStillKeepPhones(t *testing.T) {
	for _, quit := range []bool{false, true} {
		tr := startRelay(t)
		laptop, _, admin := create(t, tr)
		ctx := ctxOf(t)
		homeWG(t, laptop, admin)
		p, err := laptop.AddPhone(ctx, admin, network.NewID(), "pixel", wgPub(t))
		if err != nil {
			t.Fatal(err)
		}
		alpha := network.NewID()
		share(t, laptop, alpha, "alpha")
		syncOK(t, laptop)
		was, name := laptop.Info.Device, laptop.Names()[laptop.Info.Device]
		restore := loseReplies(t)
		if took, err := laptop.ReplaceKeys(ctx, admin, adminKey(t), "new item"); took || !errors.Is(err, ErrUnsure) {
			t.Fatalf("the replacement with its answer lost: %v, %v", took, err)
		}
		restore()
		if quit {
			if laptop, err = Open(laptop.Dir); err != nil {
				t.Fatal(err)
			}
		}
		laptop.FinishKeys(ctx)
		syncOK(t, laptop)
		if laptop.Info.Device == was {
			t.Fatal("not moved to the new keys")
		}
		if b := laptop.Phones()[p.ID]; b.KeptBy != laptop.Info.Device || b.Name != "pixel" {
			t.Fatalf("the record is %+v, this kakel %s", b, laptop.Info.Device)
		}
		if recs, _, err := laptop.Opened(network.KindMachine); err != nil || len(recs) != 1 || recs[0].ID != alpha {
			t.Fatalf("what it wrote with the old keys: %+v, %v", recs, err)
		}
		if got := laptop.Names()[laptop.Info.Device]; got != name || name == "" {
			t.Fatalf("it is called %q, not %q", got, name)
		}
	}
}

// A kakel says it keeps a phone's key only while that is the phone's key,
// and takes it from no kakel still in the network unless it made the key.
func TestKeepPhone(t *testing.T) {
	tr := startRelay(t)
	laptop, _, admin := create(t, tr)
	desktop, deskAdmin := joinAdmin(t, laptop, admin, "desktop")
	ctx := ctxOf(t)
	homeWG(t, laptop, admin)
	old, fresh := wgPub(t), wgPub(t)
	p, err := laptop.AddPhone(ctx, admin, network.NewID(), "pixel", old)
	if err != nil {
		t.Fatal(err)
	}
	syncOK(t, laptop)
	syncOK(t, desktop)
	if _, err := desktop.KeepPhone(p.ID, old, "pixel", false); err != nil {
		t.Fatal(err)
	}
	if b := desktop.Phones()[p.ID]; b.KeptBy != laptop.Info.Device {
		t.Fatal("taken from the laptop, which is still here")
	}
	if err := desktop.NewPhoneKey(ctx, deskAdmin, p.ID, fresh); err != nil {
		t.Fatal(err)
	}
	syncOK(t, desktop)
	syncOK(t, laptop)
	if _, err := laptop.KeepPhone(p.ID, old, "pixel", true); err == nil || laptop.Phones()[p.ID].KeptBy != desktop.Info.Device {
		t.Fatalf("the laptop took back a phone that has another key: %+v", laptop.Phones()[p.ID])
	}
	// With a copy of the key the laptop may believe it made it. The record
	// is about that very key, so the desktop stays.
	if wrote, err := laptop.KeepPhone(p.ID, fresh, "pixel", true); err != nil || wrote {
		t.Fatal(err)
	}
	if b := laptop.Phones()[p.ID]; b.KeptBy != desktop.Info.Device || !b.KeyIs(fresh) {
		t.Fatalf("taken from the desktop, which keeps that key: %+v", b)
	}
	// Nothing to say is nothing to send: a sync for it would ask again.
	if wrote, err := desktop.KeepPhone(p.ID, fresh, "pixel", true); err != nil || wrote {
		t.Fatalf("said again that the desktop keeps it: %v, %v", wrote, err)
	}
}
