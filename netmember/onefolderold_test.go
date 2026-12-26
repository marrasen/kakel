package netmember

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/marrasen/kakel/network"
)

// oldKakelWrites plays kakel v0.12.2-beta.32 as the other kakel on the folder: it
// writes the member.json it read when it started, whole, with no folder lock and no
// keepOthers, and without the fields it doesn't know (Folder).
func oldKakelWrites(t *testing.T, dir string, was Info, dropMark bool) {
	t.Helper()
	b, err := json.Marshal(was)
	if err != nil {
		t.Fatal(err)
	}
	var raw map[string]any
	if err := json.Unmarshal(b, &raw); err != nil {
		t.Fatal(err)
	}
	if dropMark {
		delete(raw, "folder")
	}
	if b, err = json.MarshalIndent(raw, "", "\t"); err != nil {
		t.Fatal(err)
	}
	if err := writeWhole(filepath.Join(dir, memberFile), b); err != nil {
		t.Fatal(err)
	}
}

// An older kakel beside it writes the old device ID back after this one replaced
// its keys, as it did before #540. No keys of that ID are here, so this kakel
// doesn't take it on: it goes on with its new keys, and writes its own ID over it.
func TestAnOlderKakelsWriteFromBeforeTheNewKeysIsWrittenOver(t *testing.T) {
	h := newHubHome(t)
	before := diskInfo(t, h.laptop.Dir)
	if took, err := h.laptop.ReplaceKeys(ctxOf(t), h.admin, adminKey(t), "new item"); !took || err != nil {
		t.Fatalf("the replacement: %v %v", took, err)
	}
	newID := h.laptop.Told().Device
	oldKakelWrites(t, h.laptop.Dir, before, false)

	h.laptop.Change(func(i *Info) { i.LAN = []string{"127.0.0.10:4712"} })
	err := h.laptop.Save()
	if got, keys := h.laptop.Told().Device, h.laptop.KeysNow().Line(network.RoleAdmin).ID; got != keys || got != newID {
		t.Errorf("after the old kakel wrote, this kakel goes on as %s with the keys of %s (new ID %s); Save: %v", got, keys, newID, err)
	}
	if got := diskInfo(t, h.laptop.Dir); got.Device != newID || got.AdminItem != "new item" {
		t.Errorf("member.json names %s with admin item %q, not the new %s with the new item", got.Device, got.AdminItem, newID)
	}
	if h.laptop.TakeLeftovers().KeysReplaced {
		t.Error("an older kakel's write is taken for new keys")
	}
}

// An older kakel knows no folder mark and writes member.json without it. That is
// this kakel's folder still: its writes go on, and put the mark back.
func TestAMemberJSONWithNoFolderMarkIsStillOurs(t *testing.T) {
	h := newHubHome(t)
	mark := h.laptop.Told().Folder
	if mark == "" {
		t.Fatal("no folder mark to lose")
	}
	oldKakelWrites(t, h.laptop.Dir, diskInfo(t, h.laptop.Dir), true)
	if !h.laptop.Here() {
		t.Error("after the old kakel wrote, the folder isn't taken for this kakel's")
	}
	h.laptop.Change(func(i *Info) { i.DeviceName = "renamed" })
	if err := h.laptop.Save(); err != nil {
		t.Fatalf("after the old kakel wrote once, Save: %v", err)
	}
	if got := diskInfo(t, h.laptop.Dir); got.DeviceName != "renamed" || got.Folder != mark {
		t.Errorf("after the old kakel wrote, member.json has the name %q and the mark %q", got.DeviceName, got.Folder)
	}
}

// The other kakel on the folder that takes the new keys another moved to is told,
// as one that finished a replacement itself is (TakeLeftovers.KeysReplaced), so
// that the program serves and reaches with them. What it changed itself and hadn't
// written yet is written on top.
func TestTheOtherKakelThatTakesNewKeysIsToldAndKeepsItsChange(t *testing.T) {
	h := newHubHome(t)
	other := otherOnFolder(t, h)
	_ = other.TakeLeftovers()
	other.Change(func(i *Info) { i.DeviceName = "renamed" })
	if took, err := h.laptop.ReplaceKeys(ctxOf(t), h.admin, adminKey(t), "new item"); !took || err != nil {
		t.Fatalf("the replacement: %v %v", took, err)
	}
	newID := h.laptop.Told().Device
	other.Change(func(i *Info) { i.LAN = []string{"127.0.0.10:4712"} })
	if err := other.Save(); err != nil {
		t.Fatalf("the other's write: %v", err)
	}
	if other.KeysNow().Line(network.RoleAdmin).ID != newID || other.Told().Device != newID {
		t.Fatal("the other didn't take the new keys")
	}
	got := diskInfo(t, h.laptop.Dir)
	if got.Device != newID || got.DeviceName != "renamed" || !slices.Equal(got.LAN, []string{"127.0.0.10:4712"}) || got.AdminItem != "new item" {
		t.Errorf("member.json after the other wrote: %s %q %v %q", got.Device, got.DeviceName, got.LAN, got.AdminItem)
	}
	if !other.TakeLeftovers().KeysReplaced {
		t.Error("the other kakel moved to new keys and its program isn't told: it serves on with the old device key")
	}
}

// One that reads member.json only, as the program does as it takes the leftovers,
// takes the new keys too.
func TestTheLeftoversTellOfNewKeysTheOtherKakelMovedTo(t *testing.T) {
	h := newHubHome(t)
	other := otherOnFolder(t, h)
	_ = other.TakeLeftovers()
	if took, err := h.laptop.ReplaceKeys(ctxOf(t), h.admin, adminKey(t), "new item"); !took || err != nil {
		t.Fatalf("the replacement: %v %v", took, err)
	}
	if !other.TakeLeftovers().KeysReplaced || other.Fingerprint() != h.laptop.Fingerprint() {
		t.Error("taking the leftovers, the other kakel isn't told of the new keys")
	}
}

// Each field of member.json is either one another kakel on the folder may change
// (sharedFields), this kakel's addresses (LAN), or one of the device ID's or the
// folder's (ownDevice): a kakel that takes new keys knows where each comes from.
func TestEveryFieldOfMemberJSONHasItsSide(t *testing.T) {
	var zero Info
	of := func(i Info) []string {
		var out []string
		v := reflect.ValueOf(i)
		for n := range v.NumField() {
			if !v.Field(n).IsZero() {
				out = append(out, v.Type().Field(n).Name)
			}
		}
		return out
	}
	full := zero
	v := reflect.ValueOf(&full).Elem()
	for n := range v.NumField() {
		f := v.Field(n)
		switch f.Kind() {
		case reflect.String:
			f.SetString("x")
		case reflect.Bool:
			f.SetBool(true)
		case reflect.Uint64:
			f.SetUint(1)
		case reflect.Slice:
			f.Set(reflect.MakeSlice(f.Type(), 1, 1))
		case reflect.Map:
			f.Set(reflect.MakeMap(f.Type()))
			f.SetMapIndex(reflect.ValueOf("x"), reflect.Zero(f.Type().Elem()))
		case reflect.Pointer:
			f.Set(reflect.New(f.Type().Elem()))
		default:
			t.Fatalf("Info.%s: a field of a kind this test can't fill", v.Type().Field(n).Name)
		}
	}
	got := zero
	for _, merge := range sharedFields {
		seen := zero
		merge(&got, &seen, &full)
	}
	got.LAN = full.LAN
	ownDevice(&got, &full)
	if !reflect.DeepEqual(got, full) {
		t.Errorf("fields of member.json on no side: had %v, of %v", of(got), of(full))
	}
}

// Leave on Windows: the folder can't be moved while its own lock file is open in
// it. It moves once that is closed, and goes, keys and all.
func TestLeaveWhereTheLockedFolderCantMove(t *testing.T) {
	h := newHubHome(t)
	dir := h.laptop.Dir
	tries := 0
	was := renameFolder
	renameFolder = func(from, to string) error {
		tries++
		if tries == 1 {
			return os.ErrPermission
		}
		return was(from, to)
	}
	t.Cleanup(func() { renameFolder = was })
	if err := h.laptop.Leave(); err != nil {
		t.Fatal(err)
	}
	if tries < 2 {
		t.Fatalf("the folder was moved %d times", tries)
	}
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Errorf("the folder is still there: %v", err)
	}
	if left, _ := filepath.Glob(filepath.Join(filepath.Dir(dir), "*"+goneSuffix)); len(left) > 0 {
		t.Errorf("left: %v", left)
	}
}

// And a newer join that takes the folder's place before it moves isn't removed:
// what moved out of the place turns out to be another's, and is put back.
func TestLeaveWhereTheLockedFolderCantMoveKeepsANewerJoin(t *testing.T) {
	h := newHubHome(t)
	dir := h.laptop.Dir
	next := diskInfo(t, dir)
	next.Folder = network.NewID()
	b, err := json.Marshal(next)
	if err != nil {
		t.Fatal(err)
	}
	tries := 0
	was := renameFolder
	renameFolder = func(from, to string) error {
		tries++
		switch tries {
		case 1:
			return os.ErrPermission
		case 2:
			// Taken away by another kakel, and a newer join settled in its place.
			if err := was(dir, filepath.Join(t.TempDir(), "taken")); err != nil {
				t.Fatal(err)
			}
			if err := os.Mkdir(dir, 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(dir, memberFile), b, 0o600); err != nil {
				t.Fatal(err)
			}
		}
		return was(from, to)
	}
	t.Cleanup(func() { renameFolder = was })
	_ = h.laptop.Leave()
	if got := diskInfo(t, dir); got.Folder != next.Folder {
		t.Errorf("the newer join's place holds %q", got.Folder)
	}
}

// A newer join moved aside to look at it, which kakel stopped before putting back,
// is put back at the next start, where nothing took its place. What went as kakel
// left, with its keys dropped, goes.
func TestANewerJoinLeftAsideIsPutBackAtStart(t *testing.T) {
	root := t.TempDir()
	base := Base(root)
	kept, dropped := network.NewID(), network.NewID()
	for id, keys := range map[string]bool{kept: true, dropped: false} {
		gone := filepath.Join(base, "."+id+"."+network.NewID()+goneSuffix)
		if err := os.MkdirAll(gone, 0o700); err != nil {
			t.Fatal(err)
		}
		b, err := json.Marshal(Info{Network: id, Folder: network.NewID()})
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(gone, memberFile), b, 0o600); err != nil {
			t.Fatal(err)
		}
		if keys {
			if err := os.WriteFile(filepath.Join(gone, keysFile), []byte("{}"), 0o600); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := DropHalfJoined(root, time.Now()); err != nil {
		t.Fatal(err)
	}
	if !there(filepath.Join(base, kept, memberFile)) {
		t.Error("the newer join left aside isn't back in its place")
	}
	if there(filepath.Join(base, dropped)) {
		t.Error("what went as kakel left came back")
	}
	if left, _ := filepath.Glob(filepath.Join(base, "*"+goneSuffix)); len(left) > 0 {
		t.Errorf("left: %v", left)
	}
}

// The hub tells the other kakel on the folder, still on the old keys, that those
// are out of the roster, with the versions that took them out. That kakel isn't
// removed: it takes the new keys on, and leaves nothing.
func TestTheOtherKakelIsNotRemovedByTheKeysItsTwinReplaced(t *testing.T) {
	h := newHubHome(t)
	other := otherOnFolder(t, h)
	if took, err := h.laptop.ReplaceKeys(ctxOf(t), h.admin, adminKey(t), "new item"); !took || err != nil {
		t.Fatalf("the replacement: %v %v", took, err)
	}
	proof, err := other.RemovalProof(ctxOf(t))
	if err != nil || len(proof) == 0 {
		t.Fatalf("the hub's word that the old keys are out: %d versions, %v", len(proof), err)
	}
	if removed, err := other.TakeRemoval(ctxOf(t), proof); removed {
		t.Errorf("the other kakel takes itself for removed by its twin's new keys: %v", err)
	}
	if other.Removed() {
		t.Error("the other kakel says it is removed")
	}
	if other.Told().Device != h.laptop.Told().Device {
		t.Error("the other kakel didn't take the new keys")
	}
}
