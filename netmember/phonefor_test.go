package netmember

import (
	"encoding/base64"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/marrasen/kakel/network"
)

// What was noted for a phone that isn't added goes only once every relay
// has answered and none has it, and stays where somebody uses or changed
// it since.
func TestPhoneForOff(t *testing.T) {
	home, picard := startRelay(t), startRelay(t)
	laptop, _, admin := create(t, home)
	ctx := ctxOf(t)
	if err := laptop.AddRelay(ctx, picard.rl, picard.claim, admin); err != nil {
		t.Fatal(err)
	}
	via, dev := homeWG(t, laptop, admin), laptop.Info.Device
	t3, web := entry("10.98.99.2:3773", dev, "T3 Code", via), entry("10.98.99.2:8080", dev, "Port 8080", via)
	set := func(addrs ...network.PhoneAddr) {
		t.Helper()
		if err := laptop.SetPhoneAddrs(ctx, admin, rosterOf(t, laptop).PhoneAddrs, addrs); err != nil {
			t.Fatal(err)
		}
	}
	has := func(want ...string) {
		t.Helper()
		var got []string
		for _, pa := range rosterOf(t, laptop).PhoneAddrs {
			got = append(got, pa.Port)
		}
		if !slices.Equal(got, want) {
			t.Fatalf("the network has %q, want %q", got, want)
		}
	}
	old := network.NewID()
	if _, err := laptop.AddPhone(ctx, admin, old, "old", wgPub(t)); err != nil {
		t.Fatal(err)
	}
	offer := Port{Name: "Port 8080", Addr: "127.0.0.1:8080"}
	note := PhoneForNote{Offer: &offer, Addrs: []network.PhoneAddr{t3, web}, Phones: []string{old}}
	if err := laptop.KeepPhoneFor(&note); err != nil {
		t.Fatal(err)
	}
	set(t3, web)

	// Read again, as after a restart, each address is whole.
	kept, err := (&Member{Dir: laptop.Dir}).PhoneFor()
	if err != nil || kept == nil || *kept.Offer != offer || !slices.Equal(kept.Phones, note.Phones) || !slices.EqualFunc(kept.Addrs, note.Addrs, samePhoneAddr) {
		t.Fatalf("read again, the note is %+v, %v", kept, err)
	}
	if f, err := laptop.PhoneForOff(ctx, nil, *kept); !errors.Is(err, ErrPhoneForLocked) || len(f.There) != 2 {
		t.Fatalf("with the secrets locked: %+v, %v", f, err)
	}

	// A phone whose adding was cut short here uses nothing yet.
	id, key := network.NewID(), wgPub(t)
	if err := laptop.PhoneStarted(AddingPhone{ID: id, Name: "pixel", Key: base64.StdEncoding.EncodeToString(key)}); err != nil {
		t.Fatal(err)
	}
	if _, err := laptop.AddPhone(ctx, admin, id, "pixel", key); err != nil {
		t.Fatal(err)
	}
	if f, err := laptop.PhoneForOff(ctx, admin, *kept); err != nil || f.InUse || f.KeepsPort(dev, offer.Name) {
		t.Fatalf("with the phone cut short: %+v, %v", f, err)
	}
	has()

	// Added after all, it uses them.
	set(t3, web)
	if err := laptop.PhoneSettled(id); err != nil {
		t.Fatal(err)
	}
	if f, err := laptop.PhoneForOff(ctx, admin, *kept); err != nil || !f.InUse || !f.KeepsPort(dev, offer.Name) {
		t.Fatalf("with another phone: %+v, %v", f, err)
	}
	has("T3 Code", "Port 8080")

	// Given a name since, 8080 is somebody's, and its port too.
	kept.Phones = append(kept.Phones, id)
	moved := web
	moved.Name = "web.mine.kakel"
	set(t3, moved)
	if f, err := laptop.PhoneForOff(ctx, admin, *kept); err != nil || len(f.Changed) != 1 || !f.KeepsPort(dev, offer.Name) || f.KeepsPort(dev, "T3 Code") {
		t.Fatalf("with an address changed: %+v, %v", f, err)
	}
	has("Port 8080")

	// A port is used only where an address leads to it, whoever gave it:
	// not for another phone alone, and also when the note has no address.
	bare := PhoneForNote{Offer: &offer}
	if f, err := laptop.PhoneForOff(ctx, admin, bare); err != nil || !f.InUse || !f.KeepsPort(dev, offer.Name) {
		t.Fatalf("with an address given since: %+v, %v", f, err)
	}
	set()
	if f, err := laptop.PhoneForOff(ctx, admin, bare); err != nil || !f.InUse || f.KeepsPort(dev, offer.Name) {
		t.Fatalf("with another phone and no address: %+v, %v", f, err)
	}

	// With a relay away nobody knows, even where none is seen.
	picard.stop()
	if _, err := laptop.PhoneForOff(ctx, admin, *kept); err == nil || !strings.Contains(err.Error(), picard.rl.Address) {
		t.Fatalf("with picard away: %v", err)
	}
	if err := laptop.KeepPhoneFor(nil); err != nil {
		t.Fatal(err)
	}
	if n, err := laptop.PhoneFor(); n != nil || err != nil {
		t.Fatalf("taken out, the note is %+v, %v", n, err)
	}
}

// A damaged note is set aside, and said once.
func TestADamagedPhoneForNote(t *testing.T) {
	m := &Member{Dir: t.TempDir()}
	path := filepath.Join(m.Dir, phoneForFile)
	if err := os.WriteFile(path, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := m.PhoneFor(); !errors.Is(err, ErrPhoneForDamaged) {
		t.Fatalf("a damaged note is %v", err)
	}
	if n, err := m.PhoneFor(); n != nil || err != nil {
		t.Fatalf("read again it is %+v, %v", n, err)
	}
	if _, err := os.Stat(path + ".damaged"); err != nil {
		t.Fatalf("the damaged note is not kept: %v", err)
	}
}
