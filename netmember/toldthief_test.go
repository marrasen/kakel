package netmember

import (
	"testing"

	"github.com/marrasen/kakel/network"
	"github.com/marrasen/kakel/relay"
)

// A stolen laptop has a hub of its own in the network. While the sheet's list
// is read, it takes a good computer off there, and that hub says it told it so,
// as one does that dropped its keys. The sheet takes the thief's computers and
// hub off, and the good one stays.
func TestAHubThatGoesIsNotBelievedThatItToldAnybody(t *testing.T) {
	h := newHubHome(t)
	good, _ := joinAdmin(t, h.laptop, h.admin, "office")
	h.syncAll()
	thiefs := startServerHub(t)
	if err := h.desktop.AddHub(ctxOf(t), thiefs.line, h.admin2); err != nil {
		t.Fatal(err)
	}
	thiefs.joinOwn(t, t.TempDir())
	for _, m := range []*Member{h.laptop, h.desktop, good} {
		syncOK(t, m)
		m.SetHubAt(roster(t, m).RelayByPin(thiefs.line.Pin).Address, thiefs.at)
	}
	h.syncAll()
	syncOK(t, good)
	look, err := h.laptop.Look(t.Context(), "")
	if err != nil {
		t.Fatal(err)
	}
	look.Drop(h.desktop.Info.Device, thiefs.line.Kakel().ID)
	if w := look.Row(good.Info.Device); w == nil || !w.Keep {
		t.Fatalf("its row is %+v", w)
	}
	cur := roster(t, h.desktop)
	rl := *cur.RelayByPin(thiefs.line.Pin)
	c := h.desktop.ClientOf(h.desktop.Current(rl))
	defer c.Close()
	sr := signedBy(t, cur, h.admin2, func(r *network.Roster) { r.Drop(good.Info.Device) })
	if _, err := c.PushRosters(ctxOf(t), relay.RosterPush{Base: cur.Version, Rosters: []network.SignedRoster{sr}}); err != nil {
		t.Fatal(err)
	}
	// Its hub can write down what it likes. Here the good one's key asks.
	gc := good.clientAs(rl, good.Keys.Device)
	defer gc.Close()
	if _, err := gc.Removal(ctxOf(t)); err != nil {
		t.Fatal(err)
	}
	if _, err := h.laptop.Remove(t.Context(), RemoveRequest{Device: h.desktop.Info.Device, Code: &h.code, Look: &look}); err != nil {
		t.Fatal(err)
	}
	now := roster(t, h.laptop)
	if _, in := now.Device(good.Info.Device); !in {
		t.Error("a hub of the thief's had the sheet drop a good computer")
	}
	if now.RelayByPin(thiefs.line.Pin) != nil {
		t.Error("the thief's hub is in the network still")
	}
}
