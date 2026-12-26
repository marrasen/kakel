package netmember

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/marrasen/kakel/network"
	"github.com/marrasen/kakel/relay"
)

// Tests of those who follow the recovery sheet, not of the one who signs: one
// that is behind, and one on another side with a higher number.

// An admin key that belongs to no computer is refused. Once a later version is
// signed with the recovery code, a kakel that is behind passes over it, and the
// key never counted for it.
func TestOneBehindPassesALooseKeyTheSheetSettled(t *testing.T) {
	h := newHubHome(t)
	server := join(t, h.laptop, h.admin, network.RoleServer, "server")
	syncOK(t, server)
	pub, _, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	cur := roster(t, server)
	loose := h.byThief(cur, func(r *network.Roster) { r.Admins = append(r.Admins, pub) })
	fresh, err := network.NewRecoveryCode()
	if err != nil {
		t.Fatal(err)
	}
	good := signedBy(t, opened(t, loose), h.code.AdminKey(), func(r *network.Roster) {
		r.Admins = cur.Admins
		r.RecoveryKey = fresh.AdminKey().Public().(ed25519.PublicKey)
		r.RecoveryBoxKey = fresh.BoxKey().PublicKey().Bytes()
	})

	pull := func(rs ...network.SignedRoster) error {
		_, _, err := server.keepPulled(relay.RosterPull{Rosters: rs}, cur.Relays[0].Pin)
		return err
	}
	if err := pull(loose); err == nil {
		t.Error("a loose admin key is taken without a word")
	}
	if r := roster(t, server); r.Version != cur.Version || r.IsAdminKey(pub) {
		t.Fatalf("it acts on version %d, which it refused", r.Version)
	}
	if err := pull(loose, good); err != nil {
		t.Fatalf("stuck behind the refused version: %v", err)
	}
	if r := roster(t, server); !bytes.Equal(r.Hash(), opened(t, good).Hash()) || r.IsAdminKey(pub) {
		t.Fatalf("it holds version %d, not the one the code signed", r.Version)
	}
}

// A kakel that holds another side, with the number of the hub's newest version
// or a higher one, finds it out at its ordinary sync and follows the side the
// sheet was used on.
func TestAnotherSideFollowsTheSheetWhateverItsNumber(t *testing.T) {
	for _, n := range []int{1, 3} {
		t.Run(fmt.Sprint(n), func(t *testing.T) {
			h := newHubHome(t)
			server := join(t, h.laptop, h.admin, network.RoleServer, "server")
			h.syncAll()
			syncOK(t, server)
			// Versions of the thief's that no hub holds.
			for range n {
				if err := server.Store.PutRoster(h.byThief(roster(t, server), func(r *network.Roster) { r.PhoneNames = !r.PhoneNames })); err != nil {
					t.Fatal(err)
				}
			}
			if _, err := h.laptop.Remove(ctxOf(t), RemoveRequest{Device: h.desktop.Info.Device, Code: &h.code, Look: shownTo(t, h.laptop)}); err != nil {
				t.Fatal(err)
			}
			if was, now := roster(t, server).Version, roster(t, h.laptop).Version; now > was {
				t.Fatalf("the server holds version %d, lower than the sheet's %d", was, now)
			}
			_ = server.SyncAll(ctxOf(t))
			if r := roster(t, server); !bytes.Equal(r.Hash(), roster(t, h.laptop).Hash()) {
				t.Fatalf("the server stays at version %d of the other side", r.Version)
			}
			if _, in := roster(t, server).Device(h.desktop.Info.Device); in {
				t.Error("the server still lets the removed one in")
			}
			if sp, parted := server.Split(); parted {
				t.Errorf("settled, it still says %+v", sp)
			}
		})
	}
}

// Something wrote to the network's folder while this kakel left. What is left
// of it is no network, and doesn't bar the way back in.
func TestAFolderLeftBehindDoesntBarJoiningAgain(t *testing.T) {
	tr := startRelay(t)
	laptop, _, admin := create(t, tr)
	root := t.TempDir()
	in := func() *Member {
		t.Helper()
		inv, err := laptop.Invite(ctxOf(t), network.RoleServer, time.Now())
		if err != nil {
			t.Fatal(err)
		}
		m, err := Join(ctxOf(t), root, JoinRequest{Link: inv.Link, DeviceName: "server"}, time.Now())
		if err != nil {
			t.Fatalf("it can't join: %v", err)
		}
		e, ok, err := laptop.Enrolment(ctxOf(t), inv.Invite.ID(), time.Now())
		if err != nil || !ok {
			t.Fatal(ok, err)
		}
		if err := laptop.Approve(ctxOf(t), e, admin); err != nil {
			t.Fatal(err)
		}
		if ok, err := m.Approved(ctxOf(t)); !ok || err != nil {
			t.Fatal(ok, err)
		}
		return m
	}
	m := in()
	if err := m.Leave(); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(m.Dir, storeDir, "records"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(m.Dir, storeDir, "records", "late"), []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	again := in()
	if found, err := Find(root); err != nil || found == nil || !bytes.Equal(found.Keys.Device, again.Keys.Device) {
		t.Errorf("after joining again it is in %+v, %v", found, err)
	}
	if _, err := os.Stat(filepath.Join(again.Dir, storeDir, "records", "late")); err == nil {
		t.Error("the old folder's files are in the new one")
	}
}

// With two hubs, a thief takes a server off at one of them, and that hub tells
// the server, which drops its keys. At the other hub the server is in still,
// and so it is in the list. The sheet leaves no line of it that is nobody's,
// whether the list was shown before that or after.
func TestOneToldOnAnotherSideIsNotKept(t *testing.T) {
	for _, before := range []bool{true, false} {
		t.Run(fmt.Sprint("told before the list ", before), func(t *testing.T) {
			h := newHubHome(t)
			second := twoHubs(t, h)
			server := join(t, h.laptop, h.admin, network.RoleServer, "server")
			h.syncAll()
			r := roster(t, h.laptop)
			for i, at := range [][]string{h.old.at, second.at} {
				for _, m := range []*Member{h.laptop, h.desktop, server} {
					m.SetHubAt(r.Relays[i].Address, at)
				}
			}
			push := func(rl network.Relay, sr network.SignedRoster) {
				t.Helper()
				c := h.desktop.ClientOf(h.desktop.Current(rl))
				defer c.Close()
				if _, err := c.PushRosters(ctxOf(t), relay.RosterPush{Base: r.Version, Rosters: []network.SignedRoster{sr}}); err != nil {
					t.Fatal(err)
				}
			}
			id := server.Info.Device
			parts := func() {
				push(r.Relays[0], h.byThief(r, func(r *network.Roster) { r.PhoneNames = true }))
				_ = byHub(t, h.laptop, r.Relays[0])
				push(r.Relays[1], h.byThief(r, func(r *network.Roster) { r.Drop(id) }))
				c := server.ClientOf(server.Current(r.Relays[1]))
				defer c.Close()
				if proof, err := c.Removal(ctxOf(t)); err != nil || len(proof) == 0 {
					t.Fatalf("the server isn't told: %d versions, %v", len(proof), err)
				}
			}
			var look *SheetLook
			if before {
				parts()
				look = shownTo(t, h.laptop)
				if w := look.Row(id); w == nil || !w.In || w.Keep || !w.Invite || !w.Off.Through(h.desktop.Info.Device) {
					t.Errorf("the list says %+v of it", w)
				}
			} else {
				look = shownTo(t, h.laptop)
				parts()
			}
			out, err := h.laptop.Remove(ctxOf(t), RemoveRequest{Device: h.desktop.Info.Device, Code: &h.code, Look: look})
			if err != nil {
				t.Fatal(err)
			}
			now := roster(t, h.laptop)
			if _, in := now.Device(id); in {
				t.Error("the server that dropped its keys is in the network")
			}
			if _, in := now.Device(h.desktop.Info.Device); in {
				t.Error("the thief is in the network")
			}
			if said := slices.Contains(out.Lost.Left, id); said == before {
				t.Errorf("said after that it has to be invited again: %v", said)
			}
		})
	}
}

// The app reads Info while a step beside it writes its fields. Only -race sees
// it when one of them forgets the lock.
func TestInfoIsReadWhileItChanges(t *testing.T) {
	laptop, _, _ := create(t, startRelay(t))
	done := make(chan struct{})
	go func() {
		defer close(done)
		for i := range 5 {
			if err := laptop.SetLAN(ctxOf(t), []string{fmt.Sprint("10.98.99.2:", 4000+i)}); err != nil {
				t.Error(err)
			}
			if err := laptop.SetServed(ctxOf(t), nil, fmt.Sprint("code ", i)); err != nil {
				t.Error(err)
			}
		}
	}()
	for {
		select {
		case <-done:
			if in := laptop.Told(); len(in.LAN) != 1 || in.CodeHash == "" {
				t.Errorf("it says %+v", in)
			}
			return
		default:
			_ = laptop.Told()
		}
	}
}
