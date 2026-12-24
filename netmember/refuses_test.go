package netmember

import (
	"context"
	"errors"
	"net"
	"testing"

	"github.com/marrasen/kakel/network"
	"github.com/marrasen/kakel/relay"
)

// refuseMove has the old hub turn every move down, as a hub whose program
// was changed does, while it answers all else.
func refuseMove(t *testing.T) {
	t.Helper()
	was := pushMove
	t.Cleanup(func() { pushMove = was })
	pushMove = func(*relay.NetworkClient, context.Context, relay.RosterPush) (*network.HubYes, error) {
		return nil, &relay.NetRefusedError{Status: 403, NetRefused: relay.NetRefused{Why: "no"}}
	}
}

// A stolen hub answers and won't give its place up (#577, 18). The move says
// that it was turned down, not that it is unsure. The recovery sheet takes its
// place all the same, while it still answers, and with its kakel unticked it
// is out of the network. The desktop, which the old hub never tells, takes the
// new hub where it finds it, and keeps to it after: the old one answers it
// still, and wins nothing back.
func TestTheSheetTakesTheHubFromOneThatRefuses(t *testing.T) {
	h := newHubHome(t)
	was := roster(t, h.laptop)
	old := was.Relays[0]
	refuseMove(t)
	o := hubOf(t, h.laptop)
	port := freeUDP(t)
	err := h.laptop.MoveHub(ctxOf(t), h.admin, old.Address, o.entry(port))
	var no *MoveRefusedError
	if !errors.As(err, &no) {
		t.Fatalf("a hub that said no to the move: %v", err)
	}
	if h.laptop.MovingHub() {
		t.Fatal("turned down, the move is kept as under way")
	}

	o.gather(port)
	look, err := h.laptop.Look(ctxOf(t), old.Address)
	if err != nil {
		t.Fatal(err)
	}
	thief := old.Hub.Device
	if row := look.Row(thief); row == nil {
		t.Fatal("the old hub's kakel isn't on the list")
	} else {
		row.Keep = false
	}
	if err := h.laptop.TakeOverHub(ctxOf(t), TakeOverHub{Old: old.Address, Hub: o.entry(port), Code: &h.code, Look: &look, Admin: h.admin}); err != nil {
		t.Fatal("the sheet, while the old hub answers:", err)
	}
	now := roster(t, h.laptop)
	if now.RelayByPin(old.Pin) != nil || now.RelayByPin(o.srv.Pin()) == nil {
		t.Fatalf("relays %+v", now.Relays)
	}
	if _, in := now.Device(thief); in {
		t.Fatal("unticked, the old hub's kakel is in the network still")
	}
	at := (&net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: port}).String()
	o.found(at)

	// The old hub answers the desktop as before, and tells it nothing new.
	syncOK(t, h.desktop)
	if roster(t, h.desktop).RelayByPin(old.Pin) == nil {
		t.Fatal("the test's old hub told the desktop")
	}
	// Where the hub's name leads to the new hub, or on its LAN, the desktop
	// finds it, although the old one answers too.
	h.desktop.SetHubAt(old.Address, append([]string{at}, h.old.at...))
	if !asksNew(t, h.desktop) {
		t.Fatal("the desktop didn't take the new hub")
	}
	if _, asks := h.desktop.HubAsks(); asks {
		t.Error("with the sheet's word, the desktop asks")
	}
	got := roster(t, h.desktop)
	if got.RelayByPin(old.Pin) != nil || got.Version != now.Version {
		t.Fatalf("the desktop holds version %d, relays %+v", got.Version, got.Relays)
	}
	// The old hub, asked again, gives nothing that takes it back.
	if asksNew(t, h.desktop) {
		t.Fatal("asked again, the desktop took another roster")
	}
	if got := roster(t, h.desktop); got.RelayByPin(old.Pin) != nil {
		t.Fatal("the old hub won its place back")
	}
}
