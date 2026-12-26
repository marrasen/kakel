package netmember

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/marrasen/kakel/network"
	"github.com/marrasen/kakel/relay"
)

// A thief fills the roster with fields that no kakel knows, until hardly
// anybody can join. The list names them, the sheet leaves them all out, and
// the network grows again.
func TestTheSheetLeavesOutWhatNobodyKnows(t *testing.T) {
	h := newHubHome(t)
	own := h.old.joinOwn(t, t.TempDir())
	h.syncAll()
	hub := roster(t, h.laptop).Relays[0]
	c := h.desktop.ClientOf(h.desktop.Current(hub))
	defer c.Close()
	cur := roster(t, h.desktop)
	k, err := NewKeys()
	if err != nil {
		t.Fatal(err)
	}
	sr := signedBy(t, cur, h.admin2, func(r *network.Roster) {
		r.Unknown = []byte(fmt.Sprintf(`{"filler":%q}`, strings.Repeat("x", 320<<10)))
		d := k.Line(network.RoleServer)
		d.Unknown = []byte(`{"guest":true}`)
		r.Devices = append(slices.Clone(r.Devices), d)
	})
	if _, err := c.PushRosters(ctxOf(t), relay.RosterPush{Base: cur.Version, Rosters: []network.SignedRoster{sr}}); err != nil {
		t.Fatal(err)
	}
	h.syncAll()
	// An ordinary change keeps them: a newer kakel may have written them.
	if err := h.laptop.changeRelays(ctxOf(t), h.admin, nil, func(r *network.Roster) bool { r.PhoneNames = !r.PhoneNames; return true }); err != nil {
		t.Fatal(err)
	}
	want := []string{"filler", "guest"}
	if _, got := roster(t, h.laptop).WithoutUnknown(); !slices.Equal(got, want) {
		t.Errorf("after an ordinary change the roster holds %q", got)
	}
	look, err := h.laptop.Look(t.Context(), "")
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(look.Unknown, want) {
		t.Errorf("the list says that it leaves out %q", look.Unknown)
	}
	look.Drop(h.desktop.Info.Device)
	out, err := h.laptop.Remove(t.Context(), RemoveRequest{Device: h.desktop.Info.Device, Code: &h.code, Look: &look})
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(out.Lost.Unknown, want) {
		t.Errorf("after it, the laptop says that it left out %q", out.Lost.Unknown)
	}
	before := roster(t, own)
	outOf(t, h.old, h.desktop, h.laptop, own)
	if now, left := roster(t, own).WithoutUnknown(); len(left) > 0 || len(now.Devices) != 3 {
		t.Errorf("the sheet signed %q too, with %d computers", left, len(now.Devices))
	}
	// Who hears of it later is told in one line.
	news := own.News(before, roster(t, own))
	if n := slices.IndexFunc(news, func(n News) bool { return n.Kind == NewsOther && n.ByCode }); n < 0 {
		t.Errorf("another computer hears nothing of it: %+v", news)
	}
	inv, err := h.laptop.Invite(ctxOf(t), network.RoleServer, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Join(ctxOf(t), t.TempDir(), JoinRequest{Link: inv.Link, DeviceName: "new"}, time.Now()); err != nil {
		t.Fatal(err)
	}
}
