package netmember

import (
	"crypto/ed25519"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/marrasen/kakel/network"
)

// brokenNet puts a network whose member.json is damaged under a new root, with its
// recovery sheet not on paper yet, and the folder of a hub beside it.
func brokenNet(t *testing.T) (root, dir, hub string) {
	t.Helper()
	root = t.TempDir()
	dir, hub = filepath.Join(Base(root), network.NewID()), filepath.Join(root, "hub")
	for at, text := range map[string]string{
		filepath.Join(dir, memberFile):     "{",
		filepath.Join(dir, codeFile):       "code",
		filepath.Join(dir, "store", "one"): "record",
		filepath.Join(hub, "hub.json"):     "{}",
	} {
		writesAt(t, at, text)
	}
	return root, dir, hub
}

func writesAt(t *testing.T, at, text string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(at), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(at, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
}

// filesUnder are the files under root, by their names there, with what is in them.
func filesUnder(t *testing.T, root string) map[string]string {
	t.Helper()
	out := map[string]string{}
	if err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		name, _ := filepath.Rel(root, p)
		b, err := os.ReadFile(p)
		out[filepath.ToSlash(name)] = string(b)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	return out
}

func sameFiles(t *testing.T, what string, got, want map[string]string) {
	t.Helper()
	for n, text := range want {
		if got[n] != text {
			t.Errorf("%s: %s is %q, not %q", what, n, got[n], text)
		}
	}
	for n := range got {
		if _, ok := want[n]; !ok {
			t.Errorf("%s: there is %s too", what, n)
		}
	}
}

// moves has each move of a folder go through does until the test ends.
func moves(t *testing.T, does func(from, to string) error) {
	t.Helper()
	was := moveFolder
	t.Cleanup(func() { moveFolder = was })
	moveFolder = does
}

// asideFiles are files as they are once their network and hub are set aside in to.
func asideFiles(root, to string, files map[string]string) map[string]string {
	name, _ := filepath.Rel(root, to)
	out := map[string]string{}
	for n, text := range files {
		out[name+"/"+n] = text
	}
	return out
}

// A network that can't be read is moved with its hub's folder, every file of both,
// and then there is no network here. Moved back, it is there again.
func TestSetAsideMovesTheNetworkAndItsHub(t *testing.T) {
	root, _, hub := brokenNet(t)
	was := filesUnder(t, root)
	if m, err := Find(root); err == nil {
		t.Fatalf("a damaged network opens: %v", m)
	}
	if l := LookAside(root); l.Dir == "" || l.Rescue || !l.Sheet {
		t.Errorf("there is %+v to set aside", l)
	}
	to := AsideTo(root, time.Now())
	if err := SetAside(root, to, hub); err != nil {
		t.Fatal(err)
	}
	sameFiles(t, "set aside", filesUnder(t, root), asideFiles(root, to, was))
	if m, err := Find(root); m != nil || err != nil {
		t.Errorf("there is a network still: %v, %v", m, err)
	}
	for _, n := range []string{"network", "hub"} {
		_ = os.Remove(filepath.Join(root, n))
		if err := os.Rename(filepath.Join(to, n), filepath.Join(root, n)); err != nil {
			t.Fatal(err)
		}
	}
	sameFiles(t, "put back", filesUnder(t, root), was)
}

// Two set aside in the same second have a folder each.
func TestEachSetAsideHasAFolderOfItsOwn(t *testing.T) {
	root, now := t.TempDir(), time.Now()
	seen := map[string]bool{}
	for range 3 {
		to := AsideTo(root, now)
		if seen[to] {
			t.Fatalf("%s is given twice", to)
		}
		seen[to] = true
		writesAt(t, filepath.Join(to, "x"), "")
	}
}

// The hub's folder can't be moved, as when a program has a file in it open: the
// network's goes back, and the error says why.
func TestSetAsideIsAllOrNothing(t *testing.T) {
	root, _, hub := brokenNet(t)
	was := filesUnder(t, root)
	open := errors.New("a program has a file in it open")
	moves(t, func(from, to string) error {
		if from == hub {
			return open
		}
		return os.Rename(from, to)
	})
	to := AsideTo(root, time.Now())
	if err := SetAside(root, to, hub); !errors.Is(err, open) || !strings.Contains(err.Error(), hub) {
		t.Errorf("it says %v", err)
	}
	sameFiles(t, "not moved", filesUnder(t, root), was)
	if there(to) {
		t.Error("an empty folder is left")
	}
	if to, err := MendAside(root); to != "" || err != nil {
		t.Errorf("there is something to finish: %q, %v", to, err)
	}
}

// Neither the hub's folder can be moved nor the network's put back: it is noted,
// and once both can be moved, the next look finishes what was begun.
func TestASetAsideThatCantBePutBackIsFinishedLater(t *testing.T) {
	root, dir, hub := brokenNet(t)
	was := filesUnder(t, root)
	moved := false
	moves(t, func(from, to string) error {
		if from == dir && !moved {
			moved = true
			return os.Rename(from, to)
		}
		return errors.New("a program has a file in it open")
	})
	to := AsideTo(root, time.Now())
	if err := SetAside(root, to, hub); err == nil || !strings.Contains(err.Error(), "put back") {
		t.Errorf("it says %v", err)
	}
	if _, err := MendAside(root); err == nil {
		t.Error("it is said to be finished")
	}
	moveFolder = os.Rename
	if got, err := MendAside(root); got != to || err != nil {
		t.Errorf("finished: %q, %v", got, err)
	}
	sameFiles(t, "finished", filesUnder(t, root), asideFiles(root, to, was))
}

// kakel stops after the network's folder is moved and before the hub's is: the
// next start finishes it. Stopped before the first move, nothing is changed.
func TestASetAsideStoppedInTheMiddleIsFinished(t *testing.T) {
	for _, done := range []int{0, 1} {
		root, _, hub := brokenNet(t)
		was := filesUnder(t, root)
		to := AsideTo(root, time.Now())
		func() {
			n := 0
			moves(t, func(from, to string) error {
				if n == done {
					panic("kakel stops")
				}
				n++
				return os.Rename(from, to)
			})
			defer func() { _ = recover() }()
			_ = SetAside(root, to, hub)
		}()
		moveFolder = os.Rename
		if !there(filepath.Join(root, asideFile)) {
			t.Fatal("nothing notes what was begun")
		}
		got, err := MendAside(root)
		if err != nil {
			t.Fatal(err)
		}
		if done == 0 {
			if got != "" {
				t.Errorf("it is said to be in %s", got)
			}
			sameFiles(t, "stopped before", filesUnder(t, root), was)
			continue
		}
		if got != to {
			t.Errorf("it is said to be in %q, not %q", got, to)
		}
		sameFiles(t, "stopped between", filesUnder(t, root), asideFiles(root, to, was))
	}
}

// signedNet is a new computer with a recovery signed, that a hub wasn't asked
// about yet.
func signedNet(t *testing.T) (h *lostHome, root string) {
	t.Helper()
	h = newLostHome(t)
	r := rescue(t, h.sheet.Code)
	if found, err := r.TakeHub(ctxOf(t), h.sheet.SheetFacts); !found {
		t.Fatal(err)
	}
	look, err := r.Look(ctxOf(t), "")
	if err != nil {
		t.Fatal(err)
	}
	signedOnly(t, r, look, h.code)
	r.Stop()
	if s := HowRescue(r.root); s != RescueSigned {
		t.Fatalf("it is %v", s)
	}
	return h, r.root
}

// No network is made or joined over a recovery that was signed: it may stand, and
// its new sheet is only here.
func TestNoNetworkIsMadeOverASignedRecovery(t *testing.T) {
	_, root := signedNet(t)
	was := filesUnder(t, root)
	if _, err := start(root, Info{Network: network.NewID()}, Keys{}); !errors.Is(err, ErrRescueKept) {
		t.Errorf("it says %v", err)
	}
	sameFiles(t, "left alone", filesUnder(t, root), was)
}

// A signed recovery set aside takes its new sheet with it. Put back as USAGE.md
// says, kakel goes on with it.
func TestASignedRecoverySetAsideCanBePutBack(t *testing.T) {
	_, root := signedNet(t)
	was := filesUnder(t, root)
	if l := LookAside(root); !l.Rescue {
		t.Fatalf("there is %+v to set aside", l)
	}
	to := AsideTo(root, time.Now())
	if err := SetAside(root, to, ""); err != nil {
		t.Fatal(err)
	}
	sameFiles(t, "set aside", filesUnder(t, root), asideFiles(root, to, was))
	if HowRescue(root) != RescueNone {
		t.Error("it waits still")
	}
	if err := os.Remove(Base(root)); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(filepath.Join(to, "network"), Base(root)); err != nil {
		t.Fatal(err)
	}
	if HowRescue(root) != RescueSigned {
		t.Error("put back, kakel doesn't know it")
	}
	if _, _, err := ResumeRescue(ctxOf(t), root); errors.Is(err, ErrSignedUnread) || errors.Is(err, fs.ErrNotExist) {
		t.Errorf("put back, it can't be read: %v", err)
	}
}

// Where a network can't be read and a signed recovery waits too, the network is
// what is set aside, and the recovery stays.
func TestSetAsideLeavesASignedRecoveryAlone(t *testing.T) {
	_, root := signedNet(t)
	was := filesUnder(t, root)
	writesAt(t, filepath.Join(Base(root), network.NewID(), memberFile), "{")
	to := AsideTo(root, time.Now())
	if err := SetAside(root, to, ""); err != nil {
		t.Fatal(err)
	}
	got := filesUnder(t, root)
	for n := range got {
		if strings.HasPrefix(n, filepath.Base(to)+"/") {
			delete(got, n)
		}
	}
	sameFiles(t, "the recovery", got, was)
	if HowRescue(root) != RescueSigned {
		t.Error("the recovery is gone")
	}
}

// A computer that may open the synced secrets has its network set aside, and put
// back. Which vault key is its own, and which secrets key its user agreed to, go
// along. So it opens them as before, and the key made meanwhile too, as another
// computer was removed.
func TestTheSecretsGoAlongWithANetworkSetAside(t *testing.T) {
	h := newSecretsHome(t)
	h.on(h.desktop)
	h.must(h.desktop.SetVaultItem("vault-item"))
	first, was, u := h.seals(h.desktop), h.desktop.Told(), h.u(h.desktop)
	yes, err := h.desktop.secretsYeses()
	h.must(err)
	if len(yes) == 0 {
		t.Fatal("the desktop's user agreed to no key")
	}
	root := filepath.Dir(filepath.Dir(h.desktop.Dir))
	to := AsideTo(root, time.Now())
	h.must(SetAside(root, to, ""))
	if m, err := Find(root); m != nil || err != nil {
		t.Fatalf("there is a network still: %v, %v", m, err)
	}

	h.thiefPush(h.laptop, func(r *network.Roster) ed25519.PrivateKey {
		r.Drop(h.third.Info.Device)
		_, err := network.NewSecrets(r, r.SecretsReaders(), network.SecretsRing{first}, 0)
		h.must(err)
		return h.admin
	})

	_ = os.Remove(Base(root))
	h.must(os.Rename(filepath.Join(to, "network"), Base(root)))
	m, err := Find(root)
	if err != nil || m == nil {
		t.Fatalf("put back, it isn't there: %v", err)
	}
	yesNow, err := m.secretsYeses()
	h.must(err)
	if now := m.Told(); now.VaultItem != was.VaultItem || !reflect.DeepEqual(yesNow, yes) {
		t.Errorf("put back, its vault key is %q, and it agreed to %v", now.VaultItem, yesNow)
	}
	if ring, err := m.SecretsKeys(u); err != nil || ring[0] != first {
		t.Errorf("put back, it opens %d keys: %v", len(ring), err)
	}
	syncOK(t, m)
	if ring, err := m.SecretsKeys(u); err != nil || ring[0].Epoch != first.Epoch+1 || !slices.Contains(ring, first) {
		t.Errorf("after a sync it opens %d keys: %v", len(ring), err)
	}
}
