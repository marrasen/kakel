package netmember

import (
	"encoding/json"
	"errors"
	"testing"

	"github.com/marrasen/kakel/network"
)

// showOn writes a machine k shows to the other kakels: a device-machine
// record of its own.
func showOn(t *testing.T, k *Member, name string) string {
	t.Helper()
	id := network.NewOwnID(k.Info.Device)
	body, _ := json.Marshal(map[string]string{"machine": "nas-id", "name": name, "address": name + ".lan"})
	if _, err := k.Write(id, network.KindDeviceMachine, k.Info.Device, body, false); err != nil {
		t.Fatal(err)
	}
	return id
}

// orphansOf are the machines k lists as left by removed kakels.
func orphansOf(t *testing.T, k *Member) []Orphan {
	t.Helper()
	out, _, err := k.Orphans(network.KindMachine, network.KindDeviceMachine)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// A server's machine, shown to the others, stays after the laptop
// removes the server: taken over, still owned by the server, listed as
// left by it on every kakel, with the server's name. Deleting it takes
// it off every list.
func TestAMachineARemovedKakelShowedIsLeft(t *testing.T) {
	laptop, desktop, server, admin := threeKakels(t)
	nas := showOn(t, server, "nas")
	syncOK(t, server)
	syncOK(t, laptop)
	syncOK(t, desktop)
	if got := orphansOf(t, desktop); len(got) != 0 {
		t.Fatalf("left before any removal: %+v", got)
	}

	removeOK(t, laptop, server, admin)
	syncOK(t, desktop)
	for _, k := range []*Member{laptop, desktop} {
		got, names, err := k.Orphans(network.KindMachine, network.KindDeviceMachine)
		if err != nil {
			t.Fatal(err)
		}
		if len(got) != 1 || got[0].Record.ID != nas || got[0].From != server.Info.Device || !got[0].Taken {
			t.Fatalf("%s: left %+v", k.Info.DeviceName, got)
		}
		if names[server.Info.Device] != "server" {
			t.Fatalf("%s: the removed kakel is called %q", k.Info.DeviceName, names[server.Info.Device])
		}
	}

	// Deleted by the desktop, an admin: its marker keeps the server as
	// the owner, and the machine leaves both lists.
	if _, err := desktop.Write(nas, network.KindDeviceMachine, server.Info.Device, nil, true); err != nil {
		t.Fatalf("the desktop deleting the server's machine: %v", err)
	}
	syncOK(t, desktop)
	syncOK(t, laptop)
	for _, k := range []*Member{laptop, desktop} {
		if got := orphansOf(t, k); len(got) != 0 {
			t.Fatalf("%s: still left after the delete: %+v", k.Info.DeviceName, got)
		}
	}
}

// A server that removes the desktop with the recovery code can't take
// over what the desktop wrote: its shared machine stays signed by the
// desktop. The laptop, an admin, lists it as left, not taken, and takes
// it over later; then it is a shared machine of the laptop's on every
// kakel. A laptop that was off the relay when the desktop shared it, but
// heard the desktop's head as they met, gets its copy at the next sync,
// though the relay's roster no longer lists the desktop.
func TestTakeOverClosesTheGapARemovalWithTheCodeLeaves(t *testing.T) {
	tr := startRelay(t)
	laptop, code, admin := create(t, tr)
	desktop, _ := joinAdmin(t, laptop, admin, "desktop")
	server := join(t, laptop, admin, network.RoleServer, "server")
	for _, k := range []*Member{laptop, desktop, server} {
		syncOK(t, k)
	}
	alpha := network.NewID()
	share(t, desktop, alpha, "alpha")
	syncOK(t, desktop)
	syncOK(t, server)
	handHead(t, desktop, laptop)

	out, err := server.Remove(ctxOf(t), RemoveRequest{Device: desktop.Info.Device, Code: &code})
	if err != nil {
		t.Fatal(err)
	}
	if out.Code == (network.RecoveryCode{}) {
		t.Fatal("no new recovery code")
	}
	if err := server.TakeOverRecord(alpha); err == nil {
		t.Fatal("the server took a record over")
	}

	// The laptop was off: alpha comes with this sync, kept as left.
	syncOK(t, laptop)
	got := orphansOf(t, laptop)
	if len(got) != 1 || got[0].Record.ID != alpha || got[0].Taken || got[0].From != desktop.Info.Device {
		t.Fatalf("the laptop's left: %+v", got)
	}
	if recs, _, _ := laptop.Opened(network.KindMachine); len(recs) != 0 {
		t.Fatalf("the desktop's machine opens as a shared one before any take-over: %+v", recs)
	}

	if err := laptop.TakeOverRecord(alpha); err != nil {
		t.Fatalf("the laptop taking alpha over: %v", err)
	}
	if err := laptop.TakeOverRecord(alpha); !errors.Is(err, ErrNotLeft) {
		t.Fatalf("taking alpha over twice: %v", err)
	}
	syncOK(t, laptop)
	syncOK(t, server)
	for _, k := range []*Member{laptop, server} {
		if got := orphansOf(t, k); len(got) != 0 {
			t.Fatalf("%s: still left after the take-over: %+v", k.Info.DeviceName, got)
		}
		recs, _, err := k.Opened(network.KindMachine)
		if err != nil {
			t.Fatal(err)
		}
		if len(recs) != 1 || recs[0].ID != alpha || recs[0].Writer != laptop.Info.Device {
			t.Fatalf("%s: shared machines after the take-over: %+v", k.Info.DeviceName, recs)
		}
	}
}

// handHead hands to from's newest head, as when they meet.
func handHead(t *testing.T, from, to *Member) {
	t.Helper()
	heads, err := from.Store.Heads()
	if err != nil {
		t.Fatal(err)
	}
	r, err := to.Roster()
	if err != nil {
		t.Fatal(err)
	}
	for _, sh := range heads {
		h, err := network.OpenHead(r, sh)
		if err != nil || h.Writer != from.Info.Device {
			continue
		}
		if err := to.Store.PutHead(sh); err != nil && !errors.Is(err, network.ErrHeadOld) {
			t.Fatal(err)
		}
		return
	}
	t.Fatalf("%s holds no head of its own", from.Info.DeviceName)
}

// A removed kakel's key, stolen, still signs. A record it seals after
// the removal, offered by a relay the thief runs, is refused: the last
// head the laptop holds of it, from before the removal, doesn't name it.
// One it wrote before, which that head names, is kept.
func TestARecordARemovedKakelSealsAfterIsRefused(t *testing.T) {
	tr := startRelay(t)
	laptop, code, admin := create(t, tr)
	desktop, _ := joinAdmin(t, laptop, admin, "desktop")
	server := join(t, laptop, admin, network.RoleServer, "server")
	for _, k := range []*Member{laptop, desktop, server} {
		syncOK(t, k)
	}
	before := network.NewID()
	share(t, desktop, before, "before")
	syncOK(t, desktop)
	syncOK(t, server)
	handHead(t, desktop, laptop)
	beforeSl, ok, err := desktop.Store.Record(before)
	if err != nil || !ok {
		t.Fatalf("the desktop's own copy: %v %v", ok, err)
	}

	if _, err := server.Remove(ctxOf(t), RemoveRequest{Device: desktop.Info.Device, Code: &code}); err != nil {
		t.Fatal(err)
	}
	// The desktop doesn't know it was removed: it seals a new machine
	// with its old key.
	after := network.NewID()
	afterSl := share(t, desktop, after, "planted")
	syncOK(t, laptop)

	s := &syncer{m: laptop, rep: &SyncReport{}}
	if err := s.load(); err != nil {
		t.Fatal(err)
	}
	s.takeLeft(afterSl)
	if _, held, _ := laptop.Store.Record(after); held {
		t.Fatal("the laptop kept a record the removed desktop sealed after its removal")
	}
	if _, held, _ := laptop.Store.Record(before); !held {
		// Offered again, as a thief's relay would, it is kept.
		s.takeLeft(beforeSl)
	}
	if _, held, _ := laptop.Store.Record(before); !held {
		t.Fatal("the laptop didn't keep the record the desktop wrote before its removal")
	}
	got := orphansOf(t, laptop)
	if len(got) != 1 || got[0].Record.ID != before {
		t.Fatalf("the laptop's left: %+v", got)
	}
}
