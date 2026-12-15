package view

import (
	"slices"
	"strings"
	"testing"

	"github.com/marrasen/gunim"
	"github.com/marrasen/gunim/geom"

	"github.com/marrasen/kakel/app"
)

// rowAt is the row of the address addr in the section p.
func rowAt(t *testing.T, p *phoneAddrs, addr string) *addrRow {
	t.Helper()
	var row *addrRow
	walkNodes(p.list, func(n gunim.Node) {
		if r, ok := n.(*addrRow); ok && r.row.Addr == addr {
			row = r
		}
	})
	if row == nil {
		t.Fatalf("no row for %s", addr)
	}
	return row
}

// A relay that isn't the user's own is ticked only after its warning is
// allowed: the click opens it, growing in over several frames, Cancel
// ticks nothing, and the user's own relay asks nothing.
func TestARelayWarnsBeforeItCarries(t *testing.T) {
	win, _, publish := windowStageOf(t, geom.Sz(1000, 900))
	st := addrsState()
	st.Network.PhoneMap.Rows = []app.NetPhoneAddr{testAddr("10.98.99.2:3773", "T3 Code", "desktop", "127.0.0.1:3773", false)}
	publish(st)
	settle()
	const home, picard = "home.example.net:7443", "picard.example.net:7443"
	p := rowAt(t, win.settings.network.addrs, "10.98.99.2:3773").picks
	if in := p.each[picard].b.OnClick(lastUI); in != nil || !p.warn.Open() {
		t.Fatalf("picard was ticked with no warning: %+v", in)
	}
	frames(2)
	if s := p.warn.Shown(); s <= 0 || s >= 1 {
		t.Fatalf("after two frames the warning shows %v of itself", s)
	}
	settle()
	if !strings.Contains(p.says.Text, "think twice for T3 Code") || lastUI.Focused() != gunim.Node(p.allow) {
		t.Fatalf("the warning says %q, with the keyboard at %T", p.says.Text, lastUI.Focused())
	}
	if in := p.cancel.OnClick(lastUI); in != nil || p.warn.Open() {
		t.Fatalf("Cancel did %+v", in)
	}
	p.each[picard].b.OnClick(lastUI)
	key := win.settings.network.st.PhoneMap.Rows[0].Key
	if in := p.allow.OnClick(lastUI); in != (app.NetworkAddrVia{Key: key, Relay: picard, On: true}) {
		t.Fatalf("Allow sent %+v", in)
	}
	if in := p.allow.OnClick(lastUI); in != nil {
		t.Fatalf("a second Allow sent %+v", in)
	}
	if in := p.each[home].b.OnClick(lastUI); in != (app.NetworkAddrVia{Key: key, Relay: home}) {
		t.Fatalf("home sent %+v", in)
	}
	// Ticked on another kakel meanwhile, the warning goes.
	p.each[picard].b.OnClick(lastUI)
	st.Network.PhoneMap.Rows = slices.Clone(st.Network.PhoneMap.Rows)
	st.Network.PhoneMap.Rows[0].Relays = testCarriers("T3 Code", false, true, true)
	publish(st)
	settle()
	if p.warn.Open() || !p.each[picard].b.Active {
		t.Fatal("picard carries it, and still asks")
	}
}

// The form fills in the address of the port picked, leaves one the user
// typed, and folds away once the address is added. With no relay to carry
// one, it doesn't open.
func TestAddAnAddressForm(t *testing.T) {
	win, _, publish := windowStageOf(t, geom.Sz(1000, 900))
	st := addrsState()
	st.Network.PhoneMap.None = "Home doesn't run WireGuard yet."
	publish(st)
	settle()
	p := win.settings.network.addrs
	if in := p.add.OnClick(lastUI); in != (app.NetworkAddrNone{}) || p.form.fold.Open() {
		t.Fatalf("with no relay it sent %+v", in)
	}
	st.Network.PhoneMap.None = ""
	publish(st)
	settle()
	if in := p.add.OnClick(lastUI); in != nil || !p.form.fold.Open() {
		t.Fatalf("it sent %+v", in)
	}
	f := p.form
	if f.addr.Text() != "10.98.99.2:8080" || f.nameIn.Open() {
		t.Fatalf("the address is %q", f.addr.Text())
	}
	f.kakel.OnChange(1, lastUI)
	if f.addr.Text() != "10.98.99.2:3773" || f.of != "T3 Code" {
		t.Fatalf("for T3 Code on desktop: %q, %q", f.of, f.addr.Text())
	}
	f.port.OnChange(1, lastUI)
	if f.addr.Text() != "10.98.99.2:8443" || !f.whyIn.Open() {
		t.Fatalf("for the home page: %q, why %v", f.addr.Text(), f.whyIn.Open())
	}
	f.addr.SetText("10.98.99.9:80", lastUI)
	f.port.OnChange(0, lastUI)
	if f.addr.Text() != "10.98.99.9:80" {
		t.Fatalf("what was typed is now %q", f.addr.Text())
	}
	in, ok := f.commit.OnClick(lastUI).(app.NetworkAddrAdd)
	if !ok || in.Kakel != "d2" || in.Port != "T3 Code" || in.Addr != "10.98.99.9:80" || !slices.Equal(in.Via, []string{"home.example.net:7443"}) {
		t.Fatalf("Add sent %+v", in)
	}
	st.Network.PhoneMap.Added++
	st.Network.PhoneMap.Rows = []app.NetPhoneAddr{testAddr("10.98.99.9:80", "T3 Code", "desktop", "127.0.0.1:3773", false)}
	publish(st)
	settle()
	if f.fold.Open() || p.none.Open() || lastUI.Focused() != gunim.Node(p.add) {
		t.Fatalf("after it is added the form is open: %v, the keyboard at %T", f.fold.Open(), lastUI.Focused())
	}
	p.add.OnClick(lastUI)
	if f.addr.Text() != "10.98.99.2:8080" {
		t.Fatalf("opened again it says %q", f.addr.Text())
	}
}

// What a server kakel shows can't be changed, and nothing stands out of a
// narrow pane.
func TestPhoneAddressesNarrowAndOnAServer(t *testing.T) {
	win, _, publish := windowStageOf(t, geom.Sz(380, 1200))
	st := addrsState()
	st.Network.Admin, st.Network.Role = false, "server"
	a := testAddr("10.98.99.14:49152", "Grafana for the whole house and the garden shed", "the-old-server-in-the-basement-at-home", "grafana.internal.example.net:49152", true)
	a.Name = "grafana.the-old-server-in-the-basement-at-home.kakel"
	gone := testAddr("10.98.99.3:22", "SSH", "nas", "", false)
	gone.Gone, gone.Relays, gone.Says = true, nil, "The kakel this led to is no longer in your network, so phones can't open it."
	st.Network.PhoneMap.Rows = []app.NetPhoneAddr{a, gone}
	publish(st)
	settle()
	p := win.settings.network.addrs
	lastUI.Reveal(p.node)
	settle()
	if p.adds.Open() || p.changes.Open() || !p.names.Disabled {
		t.Fatal("a server is offered a change")
	}
	r := rowAt(t, p, a.Addr)
	if n := len(r.more.Items()); n != 1 || !r.picks.each["home.example.net:7443"].b.Disabled {
		t.Fatalf("%d things to do with an address on a server", n)
	}
	if !rowAt(t, p, gone.Addr).more.Disabled {
		t.Fatal("a server can delete an address")
	}
	for _, n := range []gunim.Node{r.more, r.goes, r.named, p.names, r.picks.node} {
		if b, ok := lastUI.Bounds(n); !ok || b.Max.X > 380 || b.Min.X < 0 {
			t.Errorf("%T is at %v", n, b)
		}
	}
	st.Network.Admin, st.Network.Role = true, "admin"
	publish(st)
	settle()
	if items := rowAt(t, p, gone.Addr).more.Items(); len(items) != 1 || items[0].Label != "Delete" {
		t.Fatalf("a grey address offers %+v", items)
	}
}
