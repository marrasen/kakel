package netmember

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/marrasen/kakel/internal/newfile"
	"github.com/marrasen/kakel/network"
)

// diskInfo is member.json as it is on the disk in dir.
func diskInfo(t *testing.T, dir string) Info {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(dir, memberFile))
	if err != nil {
		t.Fatal(err)
	}
	var i Info
	if err := json.Unmarshal(b, &i); err != nil {
		t.Fatal(err)
	}
	return i
}

// The other kakel on the folder writes member.json after this one replaced its
// keys: it doesn't take this kakel back to its old device ID, which the keys
// file no longer holds, nor drop what the replacement left in member.json. It
// reads the new keys and member.json instead, and writes on with those.
func TestTheOtherKakelOnTheFolderKeepsAKeyReplacement(t *testing.T) {
	h := newHubHome(t)
	h.laptop.Change(func(i *Info) { i.AdminItem = "old item" })
	if err := h.laptop.Save(); err != nil {
		t.Fatal(err)
	}
	other := otherOnFolder(t, h)
	if took, err := h.laptop.ReplaceKeys(ctxOf(t), h.admin, adminKey(t), "new item"); !took || err != nil {
		t.Fatalf("the replacement: %v %v", took, err)
	}
	newID := h.laptop.Told().Device
	_ = other.SetLAN(ctxOf(t), []string{"127.0.0.10:4712"})
	if got := diskInfo(t, h.laptop.Dir); got.Device != newID || got.AdminItem != "new item" || !slices.Contains(got.DropAdminItems, "old item") {
		t.Fatalf("after the other wrote, member.json names %s (the new ID is %s), admin item %q, to drop %v",
			got.Device, newID, got.AdminItem, got.DropAdminItems)
	}
	if got := other.Told().Device; got != newID {
		t.Errorf("the other kakel goes on as %s, not as the new %s", got, newID)
	}
	if got := other.KeysNow().Line(network.RoleAdmin).ID; got != newID {
		t.Errorf("the other kakel goes on with the keys of %s, not the new %s", got, newID)
	}
	again, err := Open(h.laptop.Dir)
	if err != nil {
		t.Fatal(err)
	}
	if got, keys := again.Info.Device, again.Keys.Line(network.RoleAdmin).ID; got != newID || keys != newID {
		t.Fatalf("opened again, member.json names %s and the keys are %s's, not the new %s's", got, keys, newID)
	}
	// Having read the new ones, the other writes again as ever.
	if err := other.SetLAN(ctxOf(t), []string{"127.0.0.11:4713"}); err != nil {
		t.Fatal(err)
	}
	if got := diskInfo(t, h.laptop.Dir); got.Device != newID || !slices.Equal(got.LAN, []string{"127.0.0.11:4713"}) {
		t.Fatalf("the other's next write: %s %v", got.Device, got.LAN)
	}
}

// A key replacement stopped at any write, with the other kakel on the folder
// writing member.json before each of them and after: opened again, the
// computer has the device ID of the keys in its keys file, and a sync puts it
// where the roster has it. Never the old ID with the new keys.
func TestAKeyReplacementStoppedAnywhereIsNotUndoneByTheOtherKakel(t *testing.T) {
	for n := 0; ; n++ {
		var done bool
		t.Run(fmt.Sprint("stopped at write ", n), func(t *testing.T) {
			done = replaceKeysStopped(t, n)
		})
		if done || t.Failed() {
			return
		}
	}
}

// replaceKeysStopped plays TestAKeyReplacementStoppedAnywhereIsNotUndoneByTheOtherKakel
// with the stop at write n, and reports whether the replacement ended before it.
func replaceKeysStopped(t *testing.T, n int) bool {
	h := newHubHome(t)
	other := otherOnFolder(t, h)
	dir := h.laptop.Dir
	lan := 0
	otherWrites := func() {
		lan++
		other.Change(func(i *Info) { i.LAN = []string{fmt.Sprintf("127.0.0.10:%d", 5000+lan)} })
		_ = other.Save()
	}
	// The laptop's writes are made one at a time, and the other's between two of
	// them: inOther tells its writes apart.
	var mu sync.Mutex
	var inOther atomic.Bool
	dead, left := false, n
	was := newfile.Step
	newfile.Step = func(path string) error {
		if inOther.Load() || !strings.HasPrefix(path, dir) {
			return was(path)
		}
		mu.Lock()
		if dead || left == 0 {
			dead = true
			mu.Unlock()
			return errStopped
		}
		left--
		mu.Unlock()
		// The other waits for member.json while this one writes it, as the folder
		// is locked: it writes before the next write instead.
		if filepath.Base(path) != memberFile {
			inOther.Store(true)
			otherWrites()
			inOther.Store(false)
		}
		return was(path)
	}
	_, _ = h.laptop.ReplaceKeys(ctxOf(t), h.admin, adminKey(t), "new item")
	newfile.Step = was
	stopped := dead

	check := func(when string) *Member {
		t.Helper()
		otherWrites()
		m, err := Open(dir)
		if err != nil {
			t.Fatalf("%s, opened again: %v", when, err)
		}
		if got, keys := m.Info.Device, m.Keys.Line(network.RoleAdmin).ID; got != keys {
			t.Fatalf("%s, member.json names %s while the keys file holds %s's keys", when, got, keys)
		}
		return m
	}
	m := check("stopped")
	m.FinishKeys(ctxOf(t))
	syncOK(t, m)
	check("started again")
	if _, in := roster(t, m).Device(m.Told().Device); !in {
		t.Fatalf("started again, the roster doesn't name %s", m.Told().Device)
	}
	return !stopped
}

// What the other kakel on the folder changed and this one didn't is kept as this
// one writes member.json: what a key replacement leaves for later, a vault key
// each let in, a question each refused.
func TestBothKakelsOnTheFolderKeepWhatTheOtherChanged(t *testing.T) {
	h := newHubHome(t)
	other := otherOnFolder(t, h)
	h.laptop.Change(func(i *Info) {
		i.NextAdminItem, i.NextVaultItem = "next admin", "next vault"
		i.DropAdminItems = []string{"gone admin"}
		i.OldKeysFor = []string{"hub-a"}
		i.VaultKeys = map[string][]byte{"robin-laptop": []byte("one")}
		i.SecretsNo = []string{"no to one"}
	})
	if err := h.laptop.Save(); err != nil {
		t.Fatal(err)
	}
	other.Change(func(i *Info) {
		i.LAN = []string{"127.0.0.10:4712"}
		i.VaultKeys = map[string][]byte{"robin-desktop": []byte("two")}
		i.SecretsNo = []string{"no to two"}
		i.DropAdminItems = []string{"other gone"}
	})
	if err := other.Save(); err != nil {
		t.Fatal(err)
	}
	got := diskInfo(t, h.laptop.Dir)
	if got.NextAdminItem != "next admin" || got.NextVaultItem != "next vault" || !slices.Equal(got.OldKeysFor, []string{"hub-a"}) {
		t.Errorf("the other's write lost what a key replacement left: %q %q %v", got.NextAdminItem, got.NextVaultItem, got.OldKeysFor)
	}
	if len(got.VaultKeys) != 2 {
		t.Errorf("the vault keys both let in at once: %v", got.VaultKeys)
	}
	slices.Sort(got.SecretsNo)
	if !slices.Equal(got.SecretsNo, []string{"no to one", "no to two"}) {
		t.Errorf("the questions both refused: %v", got.SecretsNo)
	}
	slices.Sort(got.DropAdminItems)
	if !slices.Equal(got.DropAdminItems, []string{"gone admin", "other gone"}) {
		t.Errorf("the vault items both left to drop: %v", got.DropAdminItems)
	}

	// One taken away by one kakel is gone after the other writes too.
	h.laptop.readOthers()
	h.laptop.Change(func(i *Info) { i.DropAdminItems = nil; delete(i.VaultKeys, "robin-desktop") })
	if err := h.laptop.Save(); err != nil {
		t.Fatal(err)
	}
	other.Change(func(i *Info) { i.LAN = []string{"127.0.0.10:4713"} })
	if err := other.Save(); err != nil {
		t.Fatal(err)
	}
	got = diskInfo(t, h.laptop.Dir)
	if len(got.DropAdminItems) != 0 || len(got.VaultKeys) != 1 {
		t.Errorf("taken away by the laptop, then the other wrote: to drop %v, vault keys %v", got.DropAdminItems, got.VaultKeys)
	}
}

// A kakel whose folder holds another membership of the network now, with a mark of
// its own, writes nothing over it.
func TestAKakelWritesNothingOverAnotherFolder(t *testing.T) {
	h := newHubHome(t)
	other := otherOnFolder(t, h)
	next := diskInfo(t, h.laptop.Dir)
	next.Folder = network.NewID()
	b, err := json.Marshal(next)
	if err != nil {
		t.Fatal(err)
	}
	if err := writeWhole(filepath.Join(h.laptop.Dir, memberFile), b); err != nil {
		t.Fatal(err)
	}
	other.Change(func(i *Info) { i.LAN = []string{"127.0.0.10:4712"} })
	if err := other.Save(); !errors.Is(err, ErrNotOurs) {
		t.Errorf("writing over another folder: %v", err)
	}
	if got := diskInfo(t, h.laptop.Dir); got.Folder != next.Folder || len(got.LAN) != 0 {
		t.Errorf("member.json of the other folder became %s %v", got.Folder, got.LAN)
	}
}

// A device record of this kakel's sealed with a key the sync's keyring lacks, as
// the other kakel on the folder took a new one into the copy meanwhile, is still
// settled on: the keys are read again from the copy. Where they don't open it
// either, nothing is deleted, as it may be the latest.
func TestADeviceRecordSealedWithANewerKeyIsSettledToo(t *testing.T) {
	h := newHubHome(t)
	body, err := json.Marshal(DeviceBody{Name: "laptop", Network: "Home", Page: PageKakel})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := h.laptop.Write(network.NewOwnID(h.laptop.Info.Device), network.KindDevice, h.laptop.Info.Device, body, false); err != nil {
		t.Fatal(err)
	}
	if n := ownDeviceRecords(t, h.laptop, h.laptop.Info.Device); n != 2 {
		t.Fatalf("%d records to start with", n)
	}
	r := roster(t, h.laptop)
	// A keyring that lacks every key the copy holds, and a box key that opens none.
	stranger, err := NewKeys()
	if err != nil {
		t.Fatal(err)
	}
	lacking := network.Keyring{}
	keys := h.laptop.Keys
	h.laptop.Keys = stranger
	h.laptop.settleDeviceRecords(r, lacking)
	h.laptop.Keys = keys
	if n := ownDeviceRecords(t, h.laptop, h.laptop.Info.Device); n != 2 {
		t.Fatalf("with no key to open them, %d records are left", n)
	}
	h.laptop.settleDeviceRecords(r, lacking)
	if n := ownDeviceRecords(t, h.laptop, h.laptop.Info.Device); n != 1 {
		t.Errorf("with the keys in the copy, %d records are left", n)
	}
}
