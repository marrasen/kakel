package netmember

import (
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"testing"

	"github.com/marrasen/kakel/network"
)

// The other kakel on the folder asks whether it is removed (Removed, as the program
// does after each sync and each hello) while its twin finishes a key replacement. It
// reads member.json just before the twin writes the new ID there, and looks for the
// next keys just after the twin dropped them, once the new keys took their place
// (swapKeys: Save, then dropNextKeys). Neither its old ID nor next keys are in the
// roster then: it takes itself for removed, and the program leaves, deleting the
// folder both use (Leave: member.json, with the same folder mark, is "ours").
//
// The stale read below is the read made just before the twin's Save: nothing holds
// the folder's lock across the two reads in Removed.
func TestTheTwinIsNotRemovedWhenItsReadsStraddleTheSwap(t *testing.T) {
	h := newHubHome(t)
	other := otherOnFolder(t, h)
	path := filepath.Join(h.laptop.Dir, memberFile)
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if took, err := h.laptop.ReplaceKeys(ctxOf(t), h.admin, adminKey(t), "new item"); !took || err != nil {
		t.Fatalf("the replacement: %v %v", took, err)
	}
	var mu sync.Mutex
	stale := true
	was := readFile
	readFile = func(p string) ([]byte, error) {
		mu.Lock()
		defer mu.Unlock()
		if stale && p == path {
			stale = false
			return before, nil
		}
		return was(p)
	}
	defer func() { readFile = was }()
	if other.Removed() {
		t.Error("the other kakel takes itself for removed while its twin's key replacement is written: the program leaves, and deletes the folder both use")
	}
}

// learnsRemoval has m ask the hub why it is refused and take its word, as the program
// does (app: netAskRemoval, netTakeRemoval), until it takes itself for removed or
// tries enough.
func learnsRemoval(t *testing.T, m *Member) bool {
	t.Helper()
	for range 4 {
		if m.Removed() {
			return true
		}
		m.FinishKeys(ctxOf(t))
		_ = m.TakeLeftovers()
		proof, _ := m.RemovalProof(ctxOf(t))
		if removed, _ := m.TakeRemoval(ctxOf(t), proof); removed {
			return true
		}
	}
	return false
}

// forgot checks that the folder of a kakel that left holds nothing, and no keys of
// it are left beside it.
func forgot(t *testing.T, dir string) {
	t.Helper()
	if there(filepath.Join(dir, memberFile)) {
		t.Errorf("member.json is still at %s", dir)
	}
	for _, f := range []string{keysFile, nextKeysFile, oldKeysFile} {
		if there(filepath.Join(dir, f)) {
			t.Errorf("%s is still at %s", f, dir)
		}
	}
	left, _ := filepath.Glob(filepath.Join(filepath.Dir(dir), "*"+goneSuffix))
	for _, g := range left {
		for _, f := range []string{keysFile, nextKeysFile, oldKeysFile} {
			if there(filepath.Join(g, f)) {
				t.Errorf("%s is left in %s", f, g)
			}
		}
	}
}

// The computer replaces its keys, and is then truly removed, by its new ID. The other
// kakel on its folder, still on the old keys, must take itself for removed, leave,
// and forget every key: a removed computer reads nothing after.
func TestATwinRemovedRightAfterTheKeyReplacementLeavesAndForgets(t *testing.T) {
	h := newHubHome(t)
	other := otherOnFolder(t, h)
	if took, err := h.laptop.ReplaceKeys(ctxOf(t), h.admin, adminKey(t), "new item"); !took || err != nil {
		t.Fatalf("the replacement: %v %v", took, err)
	}
	newID := h.laptop.Told().Device
	syncOK(t, h.desktop)
	if _, err := h.desktop.Remove(ctxOf(t), RemoveRequest{Device: newID, Admin: h.admin2}); err != nil {
		t.Fatal(err)
	}
	if !learnsRemoval(t, other) {
		t.Fatal("the other kakel of a removed computer never takes itself for removed")
	}
	if err := other.Leave(); err != nil {
		t.Fatal(err)
	}
	forgot(t, h.laptop.Dir)
	if h.laptop.Here() {
		t.Error("the twin of the computer that left still has its folder")
	}
}

// The keys are replaced twice in a row while the other kakel on the folder reads
// nothing. It must go on with the newest, be in, and be told.
func TestTheOtherKakelTakesKeysReplacedTwice(t *testing.T) {
	h := newHubHome(t)
	other := otherOnFolder(t, h)
	_ = other.TakeLeftovers()
	admin := h.admin
	for i := range 2 {
		next := adminKey(t)
		took, err := h.laptop.ReplaceKeys(ctxOf(t), admin, next, fmt.Sprint("item ", i))
		admin = next
		if !took || err != nil {
			t.Fatalf("replacement %d: %v %v", i, took, err)
		}
	}
	other.Change(func(i *Info) { i.LAN = []string{"127.0.0.10:4712"} })
	if err := other.Save(); err != nil {
		t.Fatalf("the other's write: %v", err)
	}
	if got, want := other.KeysNow().Line(network.RoleAdmin).ID, h.laptop.Told().Device; got != want || other.Told().Device != want {
		t.Fatalf("the other goes on as %s with keys of %s, not %s", other.Told().Device, got, want)
	}
	if other.Removed() {
		t.Error("the other takes itself for removed")
	}
	if !other.TakeLeftovers().KeysReplaced {
		t.Error("the program of the other isn't told of the new keys")
	}
	if got := diskInfo(t, h.laptop.Dir).Device; got != h.laptop.Told().Device {
		t.Errorf("member.json names %s", got)
	}
}
