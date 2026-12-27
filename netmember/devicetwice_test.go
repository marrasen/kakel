package netmember

import (
	"bytes"
	"encoding/json"
	"errors"
	"maps"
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

	// The laptop's write is the later one and goes out once.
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

// otherOnFolder opens the network of h's laptop a second time, as kakel -serve
// does beside the desktop's.
func otherOnFolder(t *testing.T, h *hubHome) *Member {
	t.Helper()
	other, err := Find(filepath.Dir(filepath.Dir(h.laptop.Dir)))
	if err != nil || other == nil {
		t.Fatalf("the second kakel on the folder: %v %v", other, err)
	}
	return other
}

// A kakel on the folder that owes its device record and knows no record ID, as
// it opened before the first was written, takes over the record the other
// wrote: written anew, the network would hold two, and the others would keep
// whichever they read last, maybe the one with no addresses.
func TestAnOwedKakelWithNoRecordIDTakesOverTheRecordOnTheFolder(t *testing.T) {
	h := newHubHome(t)
	other := otherOnFolder(t, h)
	lan := []string{"127.0.0.10:4712"}
	other.Change(func(i *Info) { i.DeviceRecord, i.DeviceRev, i.DeviceOwed, i.LAN = "", 0, true, lan })
	syncOK(t, other)
	h.syncAll()
	if n := ownDeviceRecords(t, h.desktop, h.laptop.Info.Device); n != 1 {
		t.Errorf("the desktop holds %d device records of the laptop", n)
	}
	if got := h.desktop.LANs()[h.laptop.Info.Device]; !slices.Equal(got, lan) {
		t.Errorf("the desktop knows the laptop's addresses as %v, not %v", got, lan)
	}
	if got, want := other.Told().DeviceRecord, h.laptop.Told().DeviceRecord; got != want {
		t.Errorf("the other took %q as its device record, not %q", got, want)
	}
}

// Two device records of one kakel, as a kakel before this fix could write, are
// settled to one on the next sync: the later write is kept, the other deleted.
func TestTwoDeviceRecordsOfOneKakelAreSettledToOne(t *testing.T) {
	h := newHubHome(t)
	first := h.laptop.Told().DeviceRecord
	body, err := json.Marshal(DeviceBody{Name: "laptop", LAN: []string{"127.0.0.10:4712"}, Network: "Home", Page: PageKakel})
	if err != nil {
		t.Fatal(err)
	}
	second := network.NewOwnID(h.laptop.Info.Device)
	if _, err := h.laptop.Write(second, network.KindDevice, h.laptop.Info.Device, body, false); err != nil {
		t.Fatal(err)
	}
	h.syncAll()
	h.syncAll()
	for _, m := range []*Member{h.laptop, h.desktop} {
		if n := ownDeviceRecords(t, m, h.laptop.Info.Device); n != 1 {
			t.Errorf("%s holds %d device records of the laptop", m.Info.DeviceName, n)
		}
	}
	if got := h.laptop.Told().DeviceRecord; got != second {
		t.Errorf("the laptop kept %q as its device record, not the later %q (the first was %q)", got, second, first)
	}
	if got := h.desktop.LANs()[h.laptop.Info.Device]; !slices.Equal(got, []string{"127.0.0.10:4712"}) {
		t.Errorf("the desktop knows the laptop's addresses as %v", got)
	}
}

// askOn has m ask to be let in to the synced secrets, as AskSecrets does, with
// a question that only has to be told apart.
func askOn(t *testing.T, m *Member) *VaultAsk {
	t.Helper()
	a := &VaultAsk{Nonce: []byte("one question here"), At: 1700000000}
	if err := m.sayAsk(a); err != nil {
		t.Fatal(err)
	}
	return a
}

// stillAsked fails t unless the laptop's question is in member.json, as
// another kakel on the folder reads it, and in the record the desktop holds.
func stillAsked(t *testing.T, h *hubHome, a *VaultAsk) {
	t.Helper()
	again := otherOnFolder(t, h)
	if got := again.Told().SecretsAsk; got == nil || !bytes.Equal(got.Nonce, a.Nonce) {
		t.Errorf("member.json holds the question as %+v", got)
	}
	if got := h.desktop.devices()[h.laptop.Info.Device].SecretsAsk; got == nil || !bytes.Equal(got.Nonce, a.Nonce) {
		t.Errorf("the desktop sees the laptop's question as %+v", got)
	}
}

// A device record the other kakel on the folder owed, and wrote on a sync, keeps
// the question this one asked meanwhile: the asker would wait for a yes to a
// question nobody sees.
func TestAnOwedCatchUpKeepsTheQuestionTheOtherKakelAsked(t *testing.T) {
	h := newHubHome(t)
	other := otherOnFolder(t, h)
	a := askOn(t, h.laptop)
	syncOK(t, h.laptop)
	lan := []string{"127.0.0.10:4712"}
	other.Change(func(i *Info) { i.DeviceOwed, i.LAN = true, lan })
	syncOK(t, other)
	h.syncAll()
	stillAsked(t, h, a)
	if got := h.desktop.LANs()[h.laptop.Info.Device]; !slices.Equal(got, lan) {
		t.Errorf("the desktop knows the laptop's addresses as %v, not %v", got, lan)
	}
}

// New addresses said by the other kakel on the folder keep the question this
// one asked.
func TestNewAddressesOnTheOtherKakelKeepTheQuestion(t *testing.T) {
	h := newHubHome(t)
	other := otherOnFolder(t, h)
	a := askOn(t, h.laptop)
	syncOK(t, h.laptop)
	lan := []string{"127.0.0.10:4712"}
	if err := other.SetLAN(ctxOf(t), lan); err != nil {
		t.Fatal(err)
	}
	h.syncAll()
	stillAsked(t, h, a)
	if got := h.desktop.LANs()[h.laptop.Info.Device]; !slices.Equal(got, lan) {
		t.Errorf("the desktop knows the laptop's addresses as %v, not %v", got, lan)
	}
	// Taken back on the laptop, it stays taken back when the other writes.
	if err := h.laptop.sayAsk(nil); err != nil {
		t.Fatal(err)
	}
	if err := other.SetLAN(ctxOf(t), []string{"127.0.0.11:4713"}); err != nil {
		t.Fatal(err)
	}
	h.syncAll()
	if got := h.desktop.devices()[h.laptop.Info.Device].SecretsAsk; got != nil {
		t.Errorf("the question taken back came back as %+v", got)
	}
}

// Two kakels on the folder pointing at different records of this device end on
// one, and stop writing: the one left on the deleted record moves to the live
// one instead of writing the deleted one again, or the two would take turns
// deleting each other's record for good, each sync a write against the hub.
func TestTwoKakelsOnTwoRecordsSettleOnOneAndStop(t *testing.T) {
	h := newHubHome(t)
	other := otherOnFolder(t, h)
	body, err := json.Marshal(DeviceBody{Name: "laptop", LAN: []string{"127.0.0.10:4712"}, Network: "Home", Page: PageKakel})
	if err != nil {
		t.Fatal(err)
	}
	second := network.NewOwnID(h.laptop.Info.Device)
	rev, err := h.laptop.Write(second, network.KindDevice, h.laptop.Info.Device, body, false)
	if err != nil {
		t.Fatal(err)
	}
	h.laptop.Change(func(i *Info) { i.DeviceRecord, i.DeviceRev = second, rev.Revision })
	revs := func() map[string]uint64 {
		recs, err := h.laptop.Store.RecordsOf(network.KindDevice)
		if err != nil {
			t.Fatal(err)
		}
		got := map[string]uint64{}
		for _, sl := range recs {
			got[sl.ID] = sl.Revision
		}
		return got
	}
	round := func() {
		syncOK(t, h.laptop)
		syncOK(t, h.laptop)
		syncOK(t, other)
		syncOK(t, other)
	}
	round()
	round()
	before := revs()
	round()
	if after := revs(); !maps.Equal(before, after) {
		t.Errorf("the two kakels still write device records: %v, then %v", before, after)
	}
	if a, b := h.laptop.Told().DeviceRecord, other.Told().DeviceRecord; a != b {
		t.Errorf("the two kakels on the folder point at %q and %q", a, b)
	}
	if n := ownDeviceRecords(t, h.laptop, h.laptop.Info.Device); n != 1 {
		t.Errorf("the folder holds %d live device records of the laptop", n)
	}
}
