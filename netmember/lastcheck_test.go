package netmember

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"math/rand/v2"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/marrasen/kakel/network"
	"github.com/marrasen/kakel/relay"
)

type killArgs struct {
	Root, Sheet string
	Fill        bool
}

// TestZKillChild is the other process.
func TestZKillChild(t *testing.T) {
	in := os.Getenv("KAKEL_LASTCHECK")
	if in == "" {
		t.Skip("only as a child")
	}
	b, _ := base64.StdEncoding.DecodeString(in)
	var k killArgs
	if err := json.Unmarshal(b, &k); err != nil {
		t.Fatal(err)
	}
	sheet, _, err := network.ReadSheet(k.Sheet)
	if err != nil {
		t.Fatal(err)
	}
	r, err := NewRescue(k.Root, "fresh", sheet.Code, nil)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if found, err := r.TakeHub(ctx, sheet.SheetFacts); !found {
		t.Fatal(err)
	}
	look, err := r.Look(ctx, "")
	if err != nil {
		t.Fatal(err)
	}
	for _, w := range look.Rows {
		if w.Kind == SheetKakel && w.Device.Role == network.RoleAdmin {
			look.Drop(w.ID)
		}
	}
	fmt.Println("SIGNING")
	_, _, err = r.Sign(ctx, RescueSign{Look: look, Admin: adminKey(t)})
	fmt.Println("SIGNED", err)
	time.Sleep(time.Second)
}

// Killed at any moment of the signing, through a hub that lives: either nothing
// was signed on the hub and the sheet works still, or the network is this
// computer's, with the new code to show, and what the lost laptop shared.
func TestLastCheckKilledAnywhere(t *testing.T) {
	stands, none := 0, 0
	for i := range 60 {
		h := newLostHome(t)
		root := t.TempDir()
		b, _ := json.Marshal(killArgs{Root: root, Sheet: h.sheet.Text()})
		cmd := exec.Command(os.Args[0], "-test.run=^TestZKillChild$", "-test.v")
		cmd.Env = append(os.Environ(), "KAKEL_LASTCHECK="+base64.StdEncoding.EncodeToString(b))
		out, _ := cmd.StdoutPipe()
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		buf, seen := make([]byte, 4096), ""
		for !strings.Contains(seen, "SIGNING") {
			n, err := out.Read(buf)
			seen += string(buf[:n])
			if err != nil {
				t.Fatalf("child: %v: %s", err, seen)
			}
		}
		wait := time.Duration(rand.IntN(20000)) * time.Microsecond
		time.Sleep(wait)
		_ = cmd.Process.Signal(syscall.SIGKILL)
		_ = cmd.Wait()
		how := HowRescue(root)
		m, _, err := (*Member)(nil), "", error(nil)
		if found, ferr := Find(root); ferr == nil && found != nil {
			m = found
		} else {
			m, _, err = ResumeRescue(ctxOf(t), root)
		}
		if err != nil {
			t.Errorf("%d, killed after %v (%v): %v", i, wait, how, err)
			continue
		}
		if m != nil {
			stands++
			if _, err := Find(root); err != nil {
				t.Error(err)
			}
			place, rotates := filepath.Base(m.Dir), exists(filepath.Join(m.Dir, rotationFile))
			for range 3 {
				syncOK(t, m)
			}
			code, ok := m.NewCode()
			if !ok || !roster(t, m).IsRecoveryKey(code.AdminKey().Public().(pubKey)) {
				t.Errorf("%d, killed after %v (%v): no new code", i, wait, how)
			}
			if err := opens(m, h.shared); err != nil {
				t.Errorf("%d, killed after %v (%v, %s, a rotation left %v): the shared machine is lost: %v", i, wait, how, place, rotates, err)
			}
			syncOK(t, h.box)
			continue
		}
		none++
		r := rescue(t, h.sheet.Code)
		if found, err := r.TakeHub(ctxOf(t), h.sheet.SheetFacts); !found {
			t.Errorf("%d, killed after %v (%v): nothing is said to have changed, and the sheet is dead: %v, %+v", i, wait, how, err, r.State())
		}
	}
	t.Logf("%d stand, %d nothing", stands, none)
}

// The disk gets full at any byte of the signing, with this computer as the hub
// and through one that lives, and gets room later. KAKEL_TMPFS names a small disk:
//
//	bwrap --dev-bind / / --size 8388608 --tmpfs /mnt env KAKEL_TMPFS=/mnt go test ./netmember -run TestLastCheckFullDisk
func TestLastCheckFullDisk(t *testing.T) {
	at := os.Getenv("KAKEL_TMPFS")
	if at == "" {
		t.Skip("needs a small disk")
	}
	kept, changed, fine := 0, 0, 0
	for i := range 60 {
		through := i%2 == 0
		h := newLostHome(t)
		root := filepath.Join(at, fmt.Sprint("r", i))
		_ = os.MkdirAll(root, 0o700)
		r, err := NewRescue(root, "fresh", h.sheet.Code, nil)
		if err != nil {
			t.Fatal(err)
		}
		var o *ownHub
		old := ""
		if through {
			if found, err := r.TakeHub(ctxOf(t), h.sheet.SheetFacts); !found {
				t.Fatal(err)
			}
		} else {
			o = h.rescueHub(r)
			asksNew(t, h.box)
			rl, _ := r.Old(h.sheet.SheetFacts)
			old = rl.Address
		}
		look, err := r.Look(ctxOf(t), old)
		if err != nil {
			t.Fatal(err)
		}
		look.Drop(h.laptop.Info.Device, h.desktop.Info.Device)
		var fs syscall.Statfs_t
		_ = syscall.Statfs(at, &fs)
		leave := rand.Int64N(40) // pages
		ballast := filepath.Join(at, "ballast")
		fill := int64(fs.Bfree) - leave
		if err := os.WriteFile(ballast, bytes.Repeat([]byte{1}, int(fill*fs.Bsize)), 0o600); err != nil {
			t.Fatal(err)
		}
		if through {
			_, _, err = r.Sign(ctxOf(t), RescueSign{Look: look, Admin: adminKey(t)})
		} else {
			_, err = h.signLook(r, o, look, old)
		}
		what := fmt.Sprintf("%d, through %v, %d pages left, %v", i, through, leave, err)
		how := HowRescue(root)
		stopped := false
		if err != nil && i%4 < 2 {
			stopped = true
			r.Stop()
		}
		_ = os.Remove(ballast)
		var m *Member
		switch {
		case err == nil:
			fine++
			m = r.m
		case errors.Is(err, ErrNotKept) || errors.Is(err, ErrUnsure) || errors.Is(err, ErrRescueWaits):
			kept++
			if how < RescueSigned {
				t.Errorf("%s: kept, and it is %v", what, how)
			}
			if stopped {
				m, _, err = ResumeRescue(ctxOf(t), root)
			} else {
				m, _, err = r.Sign(ctxOf(t), RescueSign{Admin: adminKey(t)})
			}
			if err != nil || m == nil {
				t.Errorf("%s: with room again, stopped %v: %v %v", what, stopped, m != nil, err)
				continue
			}
		default:
			changed++
			if how > RescueUnsigned {
				t.Errorf("%s: says nothing changed, and it is %v", what, how)
			}
			if through {
				x := rescue(t, h.sheet.Code)
				if found, err := x.TakeHub(ctxOf(t), h.sheet.SheetFacts); !found {
					t.Errorf("%s: says nothing changed, and the sheet is dead: %v", what, err)
				}
			}
			r.Stop()
			_ = os.RemoveAll(root)
			continue
		}
		if !through {
			o.m = m
			o.found(h.old.at[0])
		}
		rep := m.SyncAll(ctxOf(t))
		code, ok := m.NewCode()
		if !ok || !roster(t, m).IsRecoveryKey(code.AdminKey().Public().(pubKey)) {
			t.Errorf("%s (%v): no new code to show, sync %v", what, how, rep)
		}
		if err := opens(m, h.shared); err != nil {
			t.Errorf("%s (%v): the shared machine is lost: %v", what, how, err)
		}
		_ = os.RemoveAll(root)
	}
	t.Logf("%d fine, %d kept, %d nothing changed", fine, kept, changed)
}

// A thief with an admin key adds a relay that refuses the sheet. The user types
// the address of the real one, as for a sheet with only a relay on it.
func TestLastCheckAThiefsRelayRefuses(t *testing.T) {
	home := startDirRelay(t)
	laptop, code, admin := create(t, home.testRelay)
	thief := startDirRelay(t)
	// Another network's relay: it knows nobody of this one.
	create(t, thief.testRelay)
	next := roster(t, laptop).Next()
	next.Relays = append(next.Relays, thief.rl)
	sr, _, err := network.Sign(next, admin)
	if err != nil {
		t.Fatal(err)
	}
	c := laptop.ClientOf(home.rl)
	defer c.Close()
	if _, err := c.PushRosters(ctxOf(t), relay.RosterPush{Base: next.Version - 1, Rosters: []network.SignedRoster{sr}}); err != nil {
		t.Fatal(err)
	}
	if err := rescue(t, code).TakeRelay(ctxOf(t), home.rl, nil); err != nil {
		t.Errorf("the real relay lives and is typed, and the sheet can't be used: %v", err)
	}
}

func exists(path string) bool { _, err := os.Stat(path); return err == nil }

// opens reports why the record id of m's copy doesn't open.
func opens(m *Member, id string) error {
	sl, ok, err := m.Store.Record(id)
	if err != nil || !ok {
		return fmt.Errorf("not held: %v", err)
	}
	r, err := m.Roster()
	if err != nil {
		return err
	}
	ring, err := m.Store.Keyring(m.Keys.Box)
	if err != nil {
		return err
	}
	_, err = network.OpenRecord(r, ring, nil, sl)
	return err
}
