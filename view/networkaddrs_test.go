package view

import (
	"slices"
	"strings"
	"testing"

	"github.com/marrasen/gunim"
	"github.com/marrasen/gunim/geom"
	"github.com/marrasen/gunim/icon"
	"github.com/marrasen/gunim/widget"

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

// A relay is ticked only after its warning is allowed: the click opens it,
// growing in over several frames, and Cancel ticks nothing. Unticking one
// asks nothing.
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

// openForm opens Add an address with the port of T3 Code on desktop
// picked, and picard ticked and allowed beside home.
func openForm(t *testing.T, p *phoneAddrs) *addrForm {
	t.Helper()
	f := p.form
	p.add.OnClick(lastUI)
	f.kakel.OnChange(1, lastUI)
	f.picks.each[picardAt].b.OnClick(lastUI)
	f.picks.allow.OnClick(lastUI)
	settle()
	if f.of != "T3 Code" || !f.picks.each[picardAt].b.Active {
		t.Fatalf("%q is picked, with picard %v", f.of, f.picks.each[picardAt].b.Active)
	}
	return f
}

const (
	homeAt   = "home.example.net:7443"
	picardAt = "picard.example.net:7443"
)

// sends is what Add sends now.
func sends(t *testing.T, f *addrForm) app.NetworkAddrAdd {
	t.Helper()
	in, ok := f.commit.OnClick(lastUI).(app.NetworkAddrAdd)
	if !ok {
		t.Fatal("Add sent no address")
	}
	return in
}

// What was allowed for one port is not allowed for another: with another
// kakel or port picked the ticks are those of new addresses again, and a
// warning open is shut.
func TestAnotherPortStartsTheTicksAgain(t *testing.T) {
	for what, change := range map[string]func(f *addrForm){
		"another port":  func(f *addrForm) { f.port.OnChange(1, lastUI) },
		"another kakel": func(f *addrForm) { f.kakel.OnChange(2, lastUI) },
	} {
		win, _, publish := windowStageOf(t, geom.Sz(1000, 900))
		st := addrsState()
		publish(st)
		settle()
		f := openForm(t, win.settings.network.addrs)
		change(f)
		settle()
		if f.picks.each[picardAt].b.Active || !slices.Equal(sends(t, f).Via, []string{homeAt}) {
			t.Errorf("%s: picard stayed ticked", what)
		}

		f.pick("d2", "T3 Code", lastUI)
		f.picks.each[picardAt].b.OnClick(lastUI)
		settle()
		change(f)
		settle()
		if f.picks.warn.Open() {
			t.Errorf("%s: the warning about T3 Code stayed", what)
		}
		if in := f.picks.allow.OnClick(lastUI); in != nil || slices.Contains(sends(t, f).Via, picardAt) {
			t.Errorf("%s: Allow, clicked late, ticked picard", what)
		}
	}
}

// A port picked and no longer offered stays picked, saying so, and nothing
// can be added until another is picked, or it is back: then with the ticks
// started again.
func TestAPortPickedIsWithdrawn(t *testing.T) {
	win, _, publish := windowStageOf(t, geom.Sz(1000, 900))
	st := addrsState()
	publish(st)
	settle()
	f := openForm(t, win.settings.network.addrs)
	all := st.Network.PhoneMap.Kakels
	with := func(desktop ...app.NetPhonePort) {
		ks := slices.Clone(all)
		ks[1].Ports = desktop
		if len(desktop) == 0 {
			ks = slices.Delete(ks, 1, 2)
		}
		st.Network.PhoneMap.Kakels = ks
		publish(st)
		settle()
	}
	for what, ports := range map[string][]app.NetPhonePort{"the port": all[1].Ports[1:], "every port of the kakel": nil} {
		with(ports...)
		const want = "Desktop no longer shares T3 Code."
		if f.on != "d2" || f.of != "T3 Code" || !f.stopsIn.Open() || !strings.Contains(f.stops.Text, want) {
			t.Fatalf("%s gone: %q on %q, saying %q", what, f.of, f.on, f.stops.Text)
		}
		if !f.commit.Disabled || !strings.Contains(f.commit.Why, want) || !f.picks.each[picardAt].b.Disabled {
			t.Fatalf("%s gone, and it can be added", what)
		}
		if got := f.port.Items()[f.port.Selected()].Label; !strings.HasPrefix(got, "T3 Code") || f.kakel.Items()[f.kakel.Selected()].Label != "desktop" {
			t.Fatalf("%s gone: the menus say %q", what, got)
		}
		with(all[1].Ports...)
		if f.commit.Disabled || f.stopsIn.Open() || f.picks.each[picardAt].b.Active {
			t.Fatalf("%s back: Add is off %v, and picard is ticked %v", what, f.commit.Disabled, f.picks.each[picardAt].b.Active)
		}
	}
	// Another picked.
	with(all[1].Ports[1:]...)
	f.port.OnChange(0, lastUI)
	settle()
	if f.of != "Home page" || f.commit.Disabled || f.stopsIn.Open() {
		t.Fatalf("picked %q: Add is off %v", f.of, f.commit.Disabled)
	}
}

// A port of the same name at another address may be another service: the
// ticks start again.
func TestAPortPickedMoves(t *testing.T) {
	win, _, publish := windowStageOf(t, geom.Sz(1000, 900))
	st := addrsState()
	publish(st)
	settle()
	f := openForm(t, win.settings.network.addrs)
	ks := slices.Clone(st.Network.PhoneMap.Kakels)
	ks[1].Ports = slices.Clone(ks[1].Ports)
	ks[1].Ports[0].Where = "127.0.0.1:9000"
	st.Network.PhoneMap.Kakels = ks
	publish(st)
	settle()
	if f.picks.each[picardAt].b.Active {
		t.Fatal("picard stayed ticked")
	}
}

// While its address is on its way Cancel, which would stop nothing, can't
// be clicked. Once added, the form closes, and takes the keyboard along
// only when that is in it.
func TestAnAddDoneLeavesTheKeyboard(t *testing.T) {
	for _, elsewhere := range []bool{false, true} {
		win, _, publish := windowStageOf(t, geom.Sz(1000, 900))
		st := addrsState()
		publish(st)
		settle()
		p := win.settings.network.addrs
		p.add.OnClick(lastUI)
		settle()
		f := p.form
		lastUI.Focus(f.commit)
		m := &st.Network.PhoneMap
		m.Wait, m.Busy, m.BusyForm = "Adding Notes on laptop…", "Adding Notes on laptop…", app.NetFormAddrAdd
		publish(st)
		settle()
		if !f.cancel.Disabled {
			t.Fatal("Cancel can be clicked while the address is being added")
		}
		want := gunim.Node(p.add)
		if elsewhere {
			lastUI.Focus(p.change)
			want = p.change
		}
		m.Wait, m.Busy, m.BusyForm, m.Added = "", "", "", 1
		m.Rows = []app.NetPhoneAddr{testAddr("10.98.99.2:8080", "Notes", "laptop", "127.0.0.1:8080", false)}
		publish(st)
		settle()
		if f.fold.Open() || f.cancel.Disabled || lastUI.Focused() != want {
			t.Fatalf("elsewhere %v: the form is open %v, the keyboard at %T", elsewhere, f.fold.Open(), lastUI.Focused())
		}

		// Closed, another add done moves nothing.
		lastUI.Focus(p.change)
		m.Added = 2
		publish(st)
		settle()
		if lastUI.Focused() != gunim.Node(p.change) {
			t.Fatalf("with the form closed the keyboard went to %T", lastUI.Focused())
		}
	}
}

// With the relay away for a moment the open form stays, with what was
// picked and typed, and says why it can't add now.
func TestTheFormStaysWhileARelayIsAway(t *testing.T) {
	win, _, publish := windowStageOf(t, geom.Sz(1000, 900))
	st := addrsState()
	publish(st)
	settle()
	f := openForm(t, win.settings.network.addrs)
	f.addr.SetText("10.98.99.9:80", lastUI)
	m := &st.Network.PhoneMap
	back := m.Carriers
	const why = "Home can't be reached now, so kakel can't ask whether it runs WireGuard."
	m.None, m.Carriers = why, slices.Clone(back)
	for i := range m.Carriers {
		m.Carriers[i].Why = why
	}
	publish(st)
	settle()
	if !f.fold.Open() || !f.commit.Disabled || f.commit.Why != why || !f.stopsIn.Open() || f.stops.Text != why {
		t.Fatalf("open %v, Add off %v (%q), saying %q", f.fold.Open(), f.commit.Disabled, f.commit.Why, f.stops.Text)
	}
	m.None, m.Carriers = "", back
	publish(st)
	settle()
	if in := sends(t, f); f.commit.Disabled || f.stopsIn.Open() || in.Addr != "10.98.99.9:80" || !slices.Equal(in.Via, []string{homeAt, picardAt}) {
		t.Fatalf("with the relay back, Add is off %v and sends %+v", f.commit.Disabled, in)
	}
}

// After an address is deleted the keyboard goes to the next one's menu, or
// the Add button after the last. Deleted on another kakel, with the
// keyboard elsewhere, it stays.
func TestTheKeyboardAfterDelete(t *testing.T) {
	win, _, publish := windowStageOf(t, geom.Sz(1000, 900))
	st := addrsState()
	a, b, c := testAddr("10.98.99.2:3773", "T3 Code", "desktop", "", false), testAddr("10.98.99.2:22", "SSH", "nas", "", false), testAddr("10.98.99.3:80", "Web", "nas", "", false)
	rows := func(rs ...app.NetPhoneAddr) {
		st.Network.PhoneMap.Rows = rs
		publish(st)
		settle()
	}
	rows(a, b, c)
	p := win.settings.network.addrs
	lastUI.Focus(rowAt(t, p, a.Addr).more)
	// Its menu's items are off while the change is on its way.
	m := &st.Network.PhoneMap
	m.Wait, m.Busy, m.BusyForm = "Deleting…", "Deleting…", a.Form()
	publish(st)
	settle()
	m.Wait, m.Busy, m.BusyForm = "", "", ""
	rows(b, c)
	if lastUI.Focused() != gunim.Node(rowAt(t, p, b.Addr).more) {
		t.Fatalf("the first deleted, the keyboard is at %T", lastUI.Focused())
	}
	lastUI.Focus(p.names)
	rows(b)
	if lastUI.Focused() != gunim.Node(p.names) {
		t.Fatalf("one deleted elsewhere took the keyboard to %T", lastUI.Focused())
	}
	lastUI.Focus(rowAt(t, p, b.Addr).more)
	rows()
	if lastUI.Focused() != gunim.Node(p.add) {
		t.Fatalf("the last deleted, the keyboard is at %T", lastUI.Focused())
	}
}

// What a relay ticked can do is said beside the ticks, for every relay,
// in words true whoever owns it; for SSH, that it can't be read.
func TestTheFormSaysWhatARelayCanDo(t *testing.T) {
	win, _, publish := windowStageOf(t, geom.Sz(1000, 900))
	publish(addrsState())
	settle()
	p := win.settings.network.addrs
	p.add.OnClick(lastUI)
	settle()
	f := p.form
	if !f.riskIn.Open() || !strings.Contains(f.risk.Text, "If home is a server you rent, think twice for Notes") || f.picks.warn.Open() {
		t.Fatalf("with home ticked it says %q", f.risk.Text)
	}
	f.kakel.OnChange(2, lastUI)
	settle()
	if !strings.Contains(f.risk.Text, "Home can't read this: SSH is encrypted") {
		t.Fatalf("for SSH it says %q", f.risk.Text)
	}
}

// What went wrong the last time the form was open is gone as it opens
// again, and what goes wrong now shows.
func TestTheFormForgetsWhatWentWrong(t *testing.T) {
	win, _, publish := windowStageOf(t, geom.Sz(1000, 900))
	st := addrsState()
	publish(st)
	settle()
	p := win.settings.network.addrs
	f := p.form
	p.add.OnClick(lastUI)
	taken := func(n uint64) {
		st.Network.Form, st.Network.Problem, st.Network.Problems = app.NetFormAddrAdd, "10.98.99.2:3773 is taken.", n
		publish(st)
		settle()
		if !f.note.fold.Open() {
			t.Fatal("it doesn't say what went wrong")
		}
	}
	taken(1)
	f.cancel.OnClick(lastUI)
	settle()
	p.add.OnClick(lastUI)
	settle()
	publish(st)
	settle()
	if f.note.fold.Open() {
		t.Fatal("opened again, it says what went wrong before")
	}
	taken(2)
}

// What is on its way is said once, on the form it was asked on.
func TestBusyIsSaidOnce(t *testing.T) {
	win, _, publish := windowStageOf(t, geom.Sz(1000, 900))
	st := addrsState()
	st.Network.PhoneMap.Rows = []app.NetPhoneAddr{testAddr("10.98.99.2:3773", "T3 Code", "desktop", "", false)}
	publish(st)
	settle()
	const busy = "Picard starts carrying T3 Code…"
	m := &st.Network.PhoneMap
	m.Wait, m.Busy, m.BusyForm, st.Network.Busy = busy, busy, m.Rows[0].Form(), busy
	publish(st)
	settle()
	n := 0
	var walk func(c gunim.Node)
	walk = func(c gunim.Node) {
		if f, ok := c.(*widget.Fold); ok && !f.Open() {
			return
		}
		if l, ok := c.(*widget.Label); ok && l.Text == busy {
			n++
		}
		if c, ok := c.(gunim.Composite); ok {
			for _, k := range c.Children() {
				walk(k)
			}
		}
	}
	walk(win.settings.network.node)
	if n != 1 {
		t.Fatalf("it is said %d times", n)
	}
}

// What an address leads to may be heard after it: its icon turns from a
// page's to SSH's then.
func TestAnAddressTurnsOutToBeSSH(t *testing.T) {
	a := app.NetPhoneAddr{Key: "10.98.99.2:2222", Addr: "10.98.99.2:2222", Port: "Shell", KakelName: "nas"}
	r := newAddrRow(a)
	if r.icon.Icon != icon.Globe {
		t.Fatal("a page has another icon than the globe")
	}
	a.SSH = true
	r.show(a, app.NetworkState{Admin: true}, nil)
	if r.icon.Icon != icon.SquareTerminal {
		t.Fatal("the icon still shows a page")
	}
}
