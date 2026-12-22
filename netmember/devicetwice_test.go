package netmember

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/marrasen/kakel/network"
)

// Two kakels on one folder, as kakel -serve runs beside the desktop's: each
// holds member.json as it read it, so they disagree on what the device record
// should say. Neither writes the record again on a sync with nothing changed,
// however many rounds go by: before, each found the other's record behind its
// own member.json and wrote it back, two revisions a round, and the others saw
// the addresses flip.
func TestTwoKakelsOnOneFolderDontRewriteEachOthersDeviceRecord(t *testing.T) {
	h := newHubHome(t)
	other, err := Find(filepath.Dir(filepath.Dir(h.laptop.Dir)))
	if err != nil || other == nil {
		t.Fatalf("the second kakel on the folder: %v %v", other, err)
	}
	lan := []string{"127.0.0.9:4711"}
	if err := h.laptop.SetLAN(ctxOf(t), lan); err != nil {
		t.Fatal(err)
	}
	syncOK(t, h.laptop)
	rev := func() uint64 {
		t.Helper()
		sl, ok, err := h.laptop.Store.Record(h.laptop.Told().DeviceRecord)
		if err != nil || !ok {
			t.Fatalf("the laptop's device record: %v %v", ok, err)
		}
		return sl.Revision
	}
	rounds := func(what string, wantLAN []string) {
		t.Helper()
		r0 := rev()
		for range 5 {
			syncOK(t, other)
			syncOK(t, h.desktop)
			if got := h.desktop.LANs()[h.laptop.Info.Device]; !slices.Equal(got, wantLAN) {
				t.Fatalf("%s: the desktop knows the laptop's addresses as %v, not %v", what, got, wantLAN)
			}
			syncOK(t, h.laptop)
			syncOK(t, h.desktop)
			if got := h.desktop.LANs()[h.laptop.Info.Device]; !slices.Equal(got, wantLAN) {
				t.Fatalf("%s: the desktop knows the laptop's addresses as %v, not %v", what, got, wantLAN)
			}
		}
		if r := rev(); r != r0 {
			t.Errorf("%s: the device record went from revision %d to %d with nothing changed", what, r0, r)
		}
	}
	rounds("the other with older addresses", lan)

	// The other says its own addresses, as -serve does: that change goes out
	// once, and the two don't take turns after.
	served := []string{"127.0.0.10:4712"}
	if err := other.SetLAN(ctxOf(t), served); err != nil {
		t.Fatal(err)
	}
	rounds("the other with addresses of its own", served)

	// One that started before the first record was written knows no record
	// ID: it takes the one in the copy instead of writing a second.
	other.Change(func(i *Info) { i.DeviceRecord, i.DeviceRev = "", 0 })
	rounds("the other with no record ID", served)
	if got, want := other.Told().DeviceRecord, h.laptop.Told().DeviceRecord; got != want {
		t.Errorf("the other took %q as its device record, not %q", got, want)
	}
	if n := ownDeviceRecords(t, h.desktop, h.laptop.Info.Device); n != 1 {
		t.Errorf("the desktop holds %d device records of the laptop", n)
	}
}

// A change that couldn't go out for want of the data key, while the other
// kakel on the folder wrote the record meanwhile, goes out once the key is
// back, and then neither writes it again.
func TestAChangeOwedOnOneFolderGoesOnceBesideAnother(t *testing.T) {
	h := newHubHome(t)
	other, err := Find(filepath.Dir(filepath.Dir(h.laptop.Dir)))
	if err != nil || other == nil {
		t.Fatalf("the second kakel on the folder: %v %v", other, err)
	}
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	// The laptop's own run can't read the keys for a while; the other can,
	// having read them before.
	keys, aside := filepath.Join(h.laptop.Dir, storeDir, "keys"), filepath.Join(t.TempDir(), "keys")
	must(os.Rename(keys, aside))
	must(os.Mkdir(keys, 0o700))
	lan := []string{"127.0.0.9:4711"}
	if err := h.laptop.SetLAN(ctxOf(t), lan); !errors.Is(err, network.ErrNoKey) {
		t.Fatalf("set the LAN without the data key: %v", err)
	}
	must(os.Remove(keys))
	must(os.Rename(aside, keys))
	must(other.SetLAN(ctxOf(t), []string{"127.0.0.10:4712"}))
	syncOK(t, other)

	// The laptop's change is the later one and goes out once.
	h.syncAll()
	if got := h.desktop.LANs()[h.laptop.Info.Device]; !slices.Equal(got, lan) {
		t.Errorf("the desktop knows the laptop's addresses as %v", got)
	}
	if h.laptop.Told().DeviceOwed {
		t.Error("the laptop still owes its device record after it went out")
	}
	rev := h.laptop.Told().DeviceRev
	for range 5 {
		syncOK(t, other)
		h.syncAll()
	}
	sl, ok, err := h.laptop.Store.Record(h.laptop.Told().DeviceRecord)
	if err != nil || !ok {
		t.Fatalf("the laptop's device record: %v %v", ok, err)
	}
	if sl.Revision != rev {
		t.Errorf("the device record went from revision %d to %d with nothing changed", rev, sl.Revision)
	}
}

// ownDeviceRecords counts the device records of device in m's copy.
func ownDeviceRecords(t *testing.T, m *Member, device string) int {
	t.Helper()
	r, err := m.Roster()
	if err != nil {
		t.Fatal(err)
	}
	ring, err := m.Store.Keyring(m.Keys.Box)
	if err != nil {
		t.Fatal(err)
	}
	recs, err := m.Store.RecordsOf(network.KindDevice)
	if err != nil {
		t.Fatal(err)
	}
	n := 0
	for _, sl := range recs {
		if _, rec, err := network.Unseal(r.Network, sl, ring); err == nil && !rec.Deleted && rec.Owner == device {
			n++
		}
	}
	return n
}
