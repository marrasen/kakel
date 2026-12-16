package app

import (
	"bufio"
	"errors"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/marrasen/kakel/netmember"
	"github.com/marrasen/kakel/network"
	"github.com/marrasen/kakel/remote"
)

// t3Port is the port these tests offer.
var t3Port = netmember.Port{Name: "T3 Code", Addr: "127.0.0.1:3773"}

// addrTest is a phoneTest with Settings open, offering T3 Code.
func addrTest(t *testing.T) phoneTest {
	t.Helper()
	p := startPhoneTest(t, false)
	p.offers(t)
	waitFor(t, p.a, "Home to say it runs WireGuard", func() bool { return p.a.st.Network.Relays[0].WireGuard == NetWGWaits })
	return p
}

// offers opens Settings › Network and offers T3 Code.
func (p phoneTest) offers(t *testing.T) {
	t.Helper()
	p.a.handle(ShowSettings{Tab: SettingsTabNetwork})
	p.a.handle(NetworkOffer{Ports: []netmember.Port{t3Port, {Name: "LAN", SOCKS: true}}})
	waitFor(t, p.a, "the port and the relay", func() bool {
		m := p.a.st.Network.PhoneMap
		return len(m.Kakels) == 1 && p.a.net.relays[p.addr].reached
	})
}

// add adds T3 Code of this kakel at at, carried by via.
func (p phoneTest) add(at string, via ...string) {
	p.a.handle(NetworkAddrAdd{Kakel: p.a.net.info.Device, Port: t3Port.Name, Addr: at, Via: via})
}

// settled waits until no change is on its way.
func (p phoneTest) settled(t *testing.T) {
	t.Helper()
	waitFor(t, p.a, "the change to be made", func() bool { return p.a.st.Network.PhoneMap.Wait == "" })
}

// added adds T3 Code at at, and waits for its row.
func (p phoneTest) added(t *testing.T, at string, via ...string) {
	t.Helper()
	n := len(p.a.st.Network.PhoneMap.Rows)
	p.add(at, via...)
	p.settled(t)
	if m := p.a.st.Network; len(m.PhoneMap.Rows) != n+1 {
		t.Fatalf("%s wasn't added: %s: %s", at, m.Form, m.Problem)
	}
}

// refused checks that form says want, and that the Window Log has it.
func (p phoneTest) refused(t *testing.T, form, want string) {
	t.Helper()
	if n := p.a.st.Network; n.Form != form || !strings.Contains(n.Problem, want) {
		t.Fatalf("%q on %q, want %q on %q", n.Problem, n.Form, want, form)
	}
	if !p.said.has(want) {
		t.Fatalf("the Window Log doesn't say %q", want)
	}
}

// An address through a relay that runs WireGuard and isn't in the network
// with it: its key goes in first, in a version of its own, and then the
// address. The relays of new addresses are written down, and stay Home
// when picard comes first.
func TestAddAPhoneAddress(t *testing.T) {
	p := addrTest(t)
	a := p.a
	s, picard, _ := p.secondRelay(t)
	m := a.st.Network.PhoneMap
	if k := m.Kakels[0]; len(k.Ports) != 1 || k.Ports[0].Name != t3Port.Name || k.Ports[0].Addr != "10.98.99.2:3773" || k.Ports[0].DNS != "" {
		t.Fatalf("the ports offered for an address are %+v", m.Kakels)
	}
	if m.None != "" || !m.Carriers[0].On || m.Carriers[0].Warn == "" || m.Carriers[1].On || m.Carriers[1].Warn == "" {
		t.Fatalf("new addresses: %q, %+v", m.None, m.Carriers)
	}
	before := a.st.Network.Roster
	p.added(t, "10.98.99.2:3773", p.addr)
	if v := a.st.Network.Roster; v != before+2 {
		t.Fatalf("the address is in version %d, after %d", v, before)
	}
	row := a.st.Network.PhoneMap.Rows[0]
	if row.Gone || !row.Relays[0].On || row.Relays[1].On || !strings.Contains(row.Says, "Everything is off on this kakel") {
		t.Fatalf("the row is %+v", row)
	}
	if via, ok := a.net.m.PhoneSettings(); !ok || len(via.Via) != 1 {
		t.Fatalf("the relays of new addresses were not written down: %+v", via)
	}

	p.add("10.98.99.2:3773", p.addr)
	p.refused(t, NetFormAddrAdd, "10.98.99.2:3773 is taken")
	p.add("10.98.99.2", p.addr)
	p.refused(t, NetFormAddrAdd, "as 10.98.99.2:3773")
	p.add("10.98.99.2:443", p.addr)
	p.refused(t, NetFormAddrAdd, "kept for HTTPS")
	p.add("10.98.99.2:80")
	p.refused(t, NetFormAddrAdd, "Tick a relay to carry T3 Code")
	if v := a.st.Network.Roster; v != before+2 {
		t.Fatal("a refused address made a version")
	}

	// The last relay carrying it can't be unticked, and picard, with no
	// WireGuard, can't be ticked.
	a.handle(NetworkAddrVia{Key: row.Key, Relay: p.addr})
	p.refused(t, row.Form(), "the one relay that carries T3 Code")
	// It is asked whether it does only after it is reached and synced.
	waitFor(t, a, "picard to say it doesn't run WireGuard", func() bool { return a.net.relays[picard].noWireGuard })
	a.handle(NetworkAddrVia{Key: row.Key, Relay: picard, On: true})
	p.refused(t, row.Form(), "doesn't run WireGuard yet")
	if _, err := s.StartWireGuard("127.0.0.1:0"); err != nil {
		t.Fatal(err)
	}
	// Asked again as its control socket opens again.
	a.net.stays[picard].cancel()
	delete(a.net.stays, picard)
	a.netStays(a.net.m)
	waitFor(t, a, "picard to say it runs WireGuard", func() bool { return a.st.Network.Relays[1].WireGuard == NetWGWaits })
	a.handle(NetworkAddrVia{Key: row.Key, Relay: picard, On: true})
	if r := a.st.Network.PhoneMap.Rows[0]; !r.Relays[1].On || a.st.Network.PhoneMap.Wait == "" {
		t.Fatal("picard doesn't show ticked while it is on its way")
	}
	// A second click while it is on its way does nothing.
	a.handle(NetworkAddrVia{Key: row.Key, Relay: picard})
	p.settled(t)
	if r := a.st.Network.PhoneMap.Rows[0]; !r.Relays[0].On || !r.Relays[1].On || r.Key != row.Key {
		t.Fatalf("after picard is ticked: %+v", r)
	}

	// Home off the roster takes its ticks along. Back on, after picard, it
	// carries nothing until it is ticked: its key isn't in the network.
	home := a.net.roster.Relays[0]
	home.WireGuard = nil
	if err := p.m.RemoveRelay(t.Context(), p.addr, p.admin); err != nil {
		t.Fatal(err)
	}
	if err := p.m.AddRelay(t.Context(), home, "", p.admin); err != nil {
		t.Fatal(err)
	}
	waitFor(t, a, "picard first", func() bool {
		rs := a.st.Network.Relays
		return len(rs) == 2 && rs[0].Address == picard && rs[1].WireGuard == NetWGWaits
	})
	m = a.st.Network.PhoneMap
	if m.Carriers[0].On || m.Carriers[1].On || !strings.Contains(m.Default, "No relay carries new addresses now") {
		t.Fatalf("with home back, new addresses: %q %+v", m.Default, m.Carriers)
	}
	if r := m.Rows[0]; !r.Relays[0].On || r.Relays[1].On || len(a.net.roster.PhoneAddrs[0].Via) != 1 {
		t.Fatalf("with home back, unticked: %+v", r)
	}
	a.handle(NetworkAddrVia{Key: row.Key, Relay: p.addr, On: true})
	p.settled(t)
	if r := a.st.Network.PhoneMap.Rows[0]; !r.Relays[1].On || !a.net.roster.Relays[1].WireGuard.LiveWG() || len(a.net.roster.PhoneAddrs[0].Via) != 2 {
		t.Fatalf("home ticked again: %+v, %s", r, a.st.Network.Problem)
	}
	a.handle(NetworkAddrDefault{Relay: picard, On: true})
	p.settled(t)
	if m = a.st.Network.PhoneMap; m.Default != "New addresses are carried by "+m.Carriers[0].Name+"." {
		t.Fatalf("picard picked for new addresses: %q", m.Default)
	}

	a.handle(NetworkAddrDelete{Key: row.Key})
	p.settled(t)
	if rows := a.st.Network.PhoneMap.Rows; len(rows) != 0 {
		t.Fatalf("deleted, the rows are %+v", rows)
	}
}

// With Home's relay started without -wireguard-listen no address can be
// added, and it says what to do; with the relay away it says that instead.
func TestAnAddressNeedsARelayWithWireGuard(t *testing.T) {
	said := &syncLog{}
	l := startNetLaptop(t)
	a := netApp(t)
	l.joined(t, a, network.RoleAdmin)
	p := phoneTest{netLaptop: l, a: a, said: said}
	p.offers(t)
	waitFor(t, a, "Home to say it runs none", func() bool { return a.net.relays[l.addr].noWireGuard })
	a.showNetwork()
	if none := a.st.Network.PhoneMap.None; !strings.Contains(none, "doesn't run WireGuard yet, so no phone could reach the address. Start") {
		t.Fatalf("with no WireGuard: %q", none)
	}
	a.handle(NetworkAddrNone{})
	if n := a.st.Network; n.Form != NetFormAddrs || !strings.Contains(n.Problem, "with -wireguard-listen") {
		t.Fatalf("Add an address… says %q on %q", n.Problem, n.Form)
	}
	p.add("10.98.99.2:3773", l.addr)
	if n := a.st.Network; n.Form != NetFormAddrAdd || !strings.Contains(n.Problem, "doesn't run WireGuard yet, so no phone could reach T3 Code") {
		t.Fatalf("adding says %q on %q", n.Problem, n.Form)
	}
	_ = l.srv.Close()
	waitFor(t, a, "the relay to be gone", func() bool { return !a.net.relays[l.addr].reached })
	a.net.relays[l.addr].noWireGuard = false
	a.showNetwork()
	if none := a.st.Network.PhoneMap.None; !strings.Contains(none, "can't be reached now") || strings.Contains(none, "-wireguard-listen") {
		t.Fatalf("with the relay away: %q", none)
	}
}

// Another kakel changed the addresses as this one did: nothing is saved
// over it, the page says so, and shows the other's.
func TestAPhoneAddressChangedOnTwoKakels(t *testing.T) {
	p := addrTest(t)
	a := p.a
	p.added(t, "10.98.99.2:3773", p.addr)
	if _, _, err := p.m.Sync(t.Context(), p.m.ClientOf(a.net.roster.Relays[0]), 0); err != nil {
		t.Fatal(err)
	}
	r, err := p.m.Roster()
	if err != nil {
		t.Fatal(err)
	}
	other := r.PhoneAddrs[0]
	other.Addr = addrPort("10.98.99.3:80")
	if err := p.m.SetPhoneAddrs(t.Context(), p.admin, r.PhoneAddrs, append(slices.Clone(r.PhoneAddrs), other)); err != nil {
		t.Fatal(err)
	}
	// No event taken since: this kakel still shows the one address.
	row := a.st.Network.PhoneMap.Rows[0]
	a.handle(NetworkAddrDelete{Key: row.Key})
	p.settled(t)
	p.refused(t, row.Form(), "nother kakel changed the phone addresses meanwhile")
	if rows := a.st.Network.PhoneMap.Rows; len(rows) != 2 {
		t.Fatalf("the rows are %+v", rows)
	}
}

// No to unlocking the secrets puts a switch back, and what goes wrong
// once Settings is closed is a toast.
func TestAPhoneAddressChangeGivenUp(t *testing.T) {
	p := addrTest(t)
	a := p.a
	p.added(t, "10.98.99.2:3773", p.addr)
	if err := a.secrets.AddPassphrase("open sesame"); err != nil {
		t.Fatal(err)
	}
	a.secrets.Lock()
	keys, err := filepath.Glob(filepath.Join(p.home, ".ssh", "id_ed25519*"))
	if err != nil || len(keys) == 0 {
		t.Fatalf("no key: %v", err)
	}
	for _, k := range keys {
		if err := os.Remove(k); err != nil {
			t.Fatal(err)
		}
	}
	a.ring = remote.NewRing()
	a.handle(NetworkAddrNames{On: true})
	if m := a.st.Network.PhoneMap; !m.Names || m.Wait == "" {
		t.Fatalf("while it asks, names are %v, waiting %q", m.Names, m.Wait)
	}
	answer(t, a, "Unlock your secrets", false)
	p.settled(t)
	if a.st.Network.PhoneMap.Names || a.net.roster.PhoneNames {
		t.Fatal("names stayed on")
	}
	a.handle(NetworkAddrNames{On: true})
	answer(t, a, "Unlock your secrets", true, "open sesame")
	p.settled(t)
	if m := a.st.Network.PhoneMap; !m.Names || m.Rows[0].Name == "" {
		t.Fatalf("names on: %+v", m)
	}

	key := a.st.Network.PhoneMap.Rows[0].Key
	i := slices.IndexFunc(a.st.Panes, func(q Pane) bool { return q.Kind == KindSettings })
	a.remove(a.st.Panes[i].ID)
	a.handle(NetworkAddrVia{Key: key, Relay: p.addr})
	if n := a.st.Network; n.Problem != "" {
		t.Fatalf("with Settings closed, the problem waits there: %q", n.Problem)
	}
	if !slices.ContainsFunc(a.st.Notices, func(n Notice) bool { return strings.Contains(n.Body, "the one relay that carries") }) {
		t.Fatalf("no toast says it: %+v", a.st.Notices)
	}
}

// Name… asks again with what is wrong until the name is good.
func TestNameAPhoneAddress(t *testing.T) {
	p := addrTest(t)
	a := p.a
	p.added(t, "10.98.99.2:3773", p.addr)
	p.added(t, "10.98.99.2:80", p.addr)
	rows := a.st.Network.PhoneMap.Rows
	ask := func(key string) Ask {
		a.handle(NetworkAddrName{Key: key})
		waitFor(t, a, "the question", func() bool { return len(a.st.Asks) == 1 })
		return a.st.Asks[0]
	}
	q := ask(rows[0].Key)
	answer(t, a, q.Title, true, "T3.house.kakel ")
	waitFor(t, a, "the name", func() bool { return a.st.Network.PhoneMap.Rows[0].Name == "t3.house.kakel" })
	p.settled(t)
	q = ask(rows[1].Key)
	for _, bad := range []string{"t3.house.kakel", "start.kakel", "t3.house.com"} {
		answer(t, a, q.Title, true, bad)
		waitFor(t, a, "the question again", func() bool { return len(a.st.Asks) == 1 && a.st.Asks[0].Problem != "" && a.st.Asks[0].Values[0] == bad })
	}
	answer(t, a, q.Title, true, "web.house.kakel")
	waitFor(t, a, "the second name", func() bool { return a.st.Network.PhoneMap.Rows[1].Name == "web.house.kakel" })
	p.settled(t)

	// The link copied is the address, which works without names.
	a.handle(NetworkAddrCopy{Key: rows[0].Key})
	a.handle(NetworkAddrCopy{Key: rows[1].Key})
	var copied []string
	for _, n := range a.st.Notices {
		if n.Clipboard != "" {
			copied = append(copied, n.Clipboard)
		}
	}
	if !slices.Equal(copied, []string{"http://10.98.99.2:3773", "http://10.98.99.2"}) {
		t.Fatalf("copied %q", copied)
	}
}

// addrPort reads an address and port.
func addrPort(s string) netip.AddrPort { return netip.MustParseAddrPort(s) }

// A port gets its own port on the address its kakel has already, when that
// is free there, and else on one nobody has.
func TestTheNextFreePhoneAddress(t *testing.T) {
	at := func(s, device string) network.PhoneAddr {
		return network.PhoneAddr{Addr: addrPort(s), Device: device, Port: "x"}
	}
	addrs := []network.PhoneAddr{at("10.98.99.2:3773", "desk"), at("10.98.99.3:3773", "nas"), at("10.98.99.5:80", "nas")}
	for _, c := range []struct{ device, addr, want string }{
		{"laptop", "127.0.0.1:22", "10.98.99.4:22"},
		{"nas", "127.0.0.1:22", "10.98.99.3:22"},
		{"nas", "127.0.0.1:3773", "10.98.99.5:3773"},
		{"desk", "127.0.0.1:3773", "10.98.99.4:3773"},
		{"desk", "192.168.1.5:443", "10.98.99.2:8443"},
		{"desk", "127.0.0.1:53", "10.98.99.2:5353"},
	} {
		got, note := phoneAddrFree(addrs, c.device, netmember.Port{Name: "x", Addr: c.addr})
		if got != c.want {
			t.Errorf("%s of %s is at %s, want %s", c.addr, c.device, got, c.want)
		}
		if own := strings.HasSuffix(got, c.addr[strings.LastIndex(c.addr, ":"):]); own != (note == "") {
			t.Errorf("%s at %s says %q", c.addr, got, note)
		}
	}
}

// Offer this computer's SSH offers it once it answers as SSH, one time for
// two clicks, and says how to turn it on when nothing does.
func TestOfferThisComputersSSH(t *testing.T) {
	wasAt, wasOS, wasWithin := sshHere, sshHereOS, sshHereWithin
	t.Cleanup(func() { sshHere, sshHereOS, sshHereWithin = wasAt, wasOS, wasWithin })
	p := addrTest(t)
	a := p.a
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	sshHere, sshHereOS, sshHereWithin = ln.Addr().String(), "windows", time.Second
	_ = ln.Close()
	a.handle(NetworkOfferSSH{})
	if !a.st.Network.OfferSSH.Trying {
		t.Fatal("it doesn't say it looks")
	}
	waitFor(t, a, "the refusal", func() bool { return !a.st.Network.OfferSSH.Trying })
	p.refused(t, NetFormOfferSSH, "If OpenSSH Server is installed, start it")

	says := make(chan string, 4)
	if ln, err = net.Listen("tcp", "127.0.0.1:0"); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			w := bufio.NewWriter(c)
			_, _ = w.WriteString(<-says)
			_ = w.Flush()
			_ = c.Close()
		}
	}()
	sshHere = ln.Addr().String()
	says <- "HTTP/1.1 400 Bad Request\r\n\r\n"
	a.handle(NetworkOfferSSH{})
	waitFor(t, a, "the refusal", func() bool { return !a.st.Network.OfferSSH.Trying })
	p.refused(t, NetFormOfferSSH, "it isn't an SSH server")

	says <- "Welcome\r\nSSH-2.0-OpenSSH_9.6\r\n"
	a.handle(NetworkOfferSSH{})
	a.handle(NetworkOfferSSH{})
	waitFor(t, a, "SSH offered", func() bool { s := a.st.Network.OfferSSH; return s.Done && !s.Trying })
	if got := a.st.Network.Offers; len(got) != 3 || got[2] != (netmember.Port{Name: "SSH", Addr: sshHere}) {
		t.Fatalf("offered %+v", got)
	}
	for system, wants := range map[string][]string{"windows": {"If OpenSSH Server is installed, start it", "on Windows 11 in Settings › System", "on Windows 10 in Settings › Apps"},
		"darwin": {"Remote Login"}, "linux": {"If one is installed, start it", "openssh-server"}} {
		s := sshTurnOn("127.0.0.1:22", system)
		for _, want := range append(wants, "nothing answers at 127.0.0.1:22") {
			if !strings.Contains(s, want) {
				t.Errorf("on %s: %q lacks %q", system, s, want)
			}
		}
		if strings.Contains(s, "runs no SSH") {
			t.Errorf("on %s: %q", system, s)
		}
	}
}

// Offer this computer's SSH goes only once this computer's SSH is offered:
// not for another computer's, whatever it is called.
func TestSSHOfferedIsThisComputers(t *testing.T) {
	a := netApp(t)
	for _, c := range []struct {
		ports []netmember.Port
		done  bool
		name  string
	}{
		{nil, false, "SSH"},
		{[]netmember.Port{{Name: "ssh", Addr: "192.168.1.5:22"}}, false, "SSH 2"},
		{[]netmember.Port{{Name: "Shell", Addr: "127.0.0.1:22"}}, true, "SSH"},
		{[]netmember.Port{{Name: "SSH", Addr: "localhost:22"}}, true, "SSH 2"},
		{[]netmember.Port{{Name: "SSH", Addr: "127.0.0.1:2222"}}, false, "SSH 2"},
	} {
		a.net.ports.own.Store(&c.ports)
		if got := a.offerSSHState().Done; got != c.done {
			t.Errorf("%+v: offered %v", c.ports, got)
		}
		if got := sshNameFree(c.ports); got != c.name {
			t.Errorf("%+v: the next is called %q, want %q", c.ports, got, c.name)
		}
	}
}

// Only a port that answers at 22 is called SSH, with the words that a
// relay can't read it, whatever its name or its port in the tunnel; and
// one that answers at 443 is opened by https.
func TestWhatAnAddressIsToldToBe(t *testing.T) {
	p := addrTest(t)
	a := p.a
	ports := []netmember.Port{{Name: "Web SSH console", Addr: "127.0.0.1:8080"}, {Name: "Shell", Addr: "192.168.1.5:22"},
		{Name: "Router", Addr: "192.168.1.1:443"}, t3Port}
	a.handle(NetworkOffer{Ports: ports})
	waitFor(t, a, "the ports", func() bool { m := a.st.Network.PhoneMap; return len(m.Kakels) == 1 && len(m.Kakels[0].Ports) == 4 })
	for i, want := range []bool{false, true, false, false} {
		if q := a.st.Network.PhoneMap.Kakels[0].Ports[i]; q.SSH != want {
			t.Errorf("the form takes %s for SSH: %v", q.Name, q.SSH)
		}
	}
	add := func(port, at string) {
		t.Helper()
		a.handle(NetworkAddrAdd{Kakel: a.net.info.Device, Port: port, Addr: at, Via: []string{p.addr}})
		p.settled(t)
	}
	add("Web SSH console", "10.98.99.2:22")
	add("Shell", "10.98.99.2:2222")
	add("Router", "10.98.99.2:8443")
	add("T3 Code", "10.98.99.2:80")
	rows := a.st.Network.PhoneMap.Rows
	if len(rows) != 4 {
		t.Fatalf("%d rows: %s", len(rows), a.st.Network.Problem)
	}
	for i, want := range []struct {
		ssh    bool
		copied string
	}{{false, "http://10.98.99.2:22"}, {true, "ssh user@10.98.99.2 -p 2222"}, {false, "https://10.98.99.2:8443"}, {false, "http://10.98.99.2"}} {
		row := rows[i]
		if row.SSH != want.ssh || strings.Contains(row.Relays[0].Warn, "can't read this") != want.ssh {
			t.Errorf("%s: SSH %v, warning %q", row.Port, row.SSH, row.Relays[0].Warn)
		}
		a.st.Notices = nil
		a.handle(NetworkAddrCopy{Key: row.Key})
		if n := a.st.Notices; len(n) != 1 || n[0].Clipboard != want.copied {
			t.Errorf("%s: copied %+v, want %q", row.Port, n, want.copied)
		}
	}
	// Nobody knows any more what it was: no word that it can't be read.
	a.handle(NetworkOffer{Ports: ports[2:]})
	waitFor(t, a, "the SSH to go", func() bool { return len(*a.net.ports.own.Load()) == 2 })
	a.showNetwork()
	if row := a.st.Network.PhoneMap.Rows[1]; row.SSH {
		t.Error("a port no longer offered is called SSH")
	}
}

// The warning holds whoever owns the relay: it says what a rented one
// means, and takes none for the user's own.
func TestPhoneCarrierWarnWords(t *testing.T) {
	for _, c := range []struct {
		names []string
		port  string
		ssh   bool
		want  string
	}{
		{[]string{"picard"}, "T3 Code", false, "Picard can read this, and whoever controls picard can open it as your phone. If picard is a server you rent, think twice for T3 Code."},
		{[]string{"home", "picard"}, "T3 Code", false, "Home and picard can read this, and whoever controls either of them can open it as your phone. If one of them is a server you rent, think twice for T3 Code."},
		{[]string{"picard"}, "SSH", true, "Picard can't read this: SSH is encrypted all the way to the kakel. Whoever controls picard can reach its sign-in as your phone, but not past it. That is fine on a server you rent too."},
	} {
		if got := PhoneCarrierWarn(c.names, c.port, c.ssh); got != c.want {
			t.Errorf("%q", got)
		}
	}
}

// A port withdrawn as its form was open is refused, not added.
func TestAPortNoLongerOfferedGetsNoAddress(t *testing.T) {
	p := addrTest(t)
	p.a.handle(NetworkOffer{Ports: []netmember.Port{{Name: "Other", Addr: "127.0.0.1:1"}}})
	waitFor(t, p.a, "T3 Code to go", func() bool { return (*p.a.net.ports.own.Load())[0].Name == "Other" })
	p.add("10.98.99.2:3773", p.addr)
	p.refused(t, NetFormAddrAdd, "no longer offers T3 Code: pick another port")
}

// Names off, the relays are told none: the roster holds no name, the page
// still shows them, one typed meanwhile is kept here, and they are back as
// names are on again. The note about the codes goes by how each phone got
// its own.
func TestNamesLeaveTheRoster(t *testing.T) {
	p := addrTest(t)
	a := p.a
	p.added(t, "10.98.99.2:3773", p.addr)
	priv, err := netmember.NewWireGuardKey()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.m.AddPhone(t.Context(), p.admin, network.NewID(), "pixel", priv.PublicKey().Bytes()); err != nil {
		t.Fatal(err)
	}
	// Its record, with whether names were on, goes to the relay.
	push := func() {
		t.Helper()
		if _, _, err := p.m.Sync(t.Context(), p.m.ClientOf(a.net.roster.Relays[0]), 0); err != nil {
			t.Fatal(err)
		}
	}
	push()
	note := func() string { return a.st.Network.PhoneMap.NamesNote }
	waitFor(t, a, "pixel", func() bool { ps := a.st.Network.Phones; return len(ps) == 1 && ps[0].Known })
	if note() != "" {
		t.Fatalf("with names off, as pixel was added: %q", note())
	}
	turn := func(on bool) {
		t.Helper()
		a.handle(NetworkAddrNames{On: on})
		p.settled(t)
		if a.net.roster.PhoneNames != on {
			t.Fatalf("names are %v: %s", !on, a.st.Network.Problem)
		}
	}
	turn(true)
	row := a.st.Network.PhoneMap.Rows[0]
	if row.Name == "" || !strings.Contains(note(), "Pixel got its codes while names were off") || !strings.Contains(note(), "Show the codes again…") {
		t.Fatalf("names on: %q, note %q", row.Name, note())
	}
	turn(false)
	if n := a.net.roster.PhoneAddrs[0].Name; n != "" {
		t.Fatalf("names off, and every relay reads %q", n)
	}
	if got := a.st.Network.PhoneMap.Rows[0]; got.Name != row.Name || got.Key != row.Key || note() != "" {
		t.Fatalf("names off: %q, note %q", got.Name, note())
	}
	v := a.st.Network.Roster
	a.handle(NetworkAddrName{Key: row.Key})
	waitFor(t, a, "the question", func() bool { return len(a.st.Asks) == 1 })
	answer(t, a, a.st.Asks[0].Title, true, "code.house.kakel")
	waitFor(t, a, "the name", func() bool { return a.st.Network.PhoneMap.Rows[0].Name == "code.house.kakel" })
	p.settled(t)
	if a.st.Network.Roster != v {
		t.Fatal("a name typed while names are off made a version")
	}
	turn(true)
	if n := a.net.roster.PhoneAddrs[0].Name; n != "code.house.kakel" {
		t.Fatalf("names on again: %q", n)
	}
	// Every phone added with names on: nothing to say.
	if err := p.m.NewPhoneKey(t.Context(), p.admin, a.net.roster.Phones[0].ID, randBytes(32)); err != nil {
		t.Fatal(err)
	}
	push()
	waitFor(t, a, "pixel's new codes", func() bool { return note() == "" })
}

// A sync that fails while the relay's control socket is open, as when the
// relay refuses a kakel that asks too much at once, is tried again after a
// while, though nothing changes.
func TestAFailedSyncIsTriedAgain(t *testing.T) {
	was := netSyncWaits
	netSyncWaits = []time.Duration{50 * time.Millisecond}
	t.Cleanup(func() { netSyncWaits = was })
	p := addrTest(t)
	a := p.a
	// Once no sync of the setup is left, only a try again brings one.
	last := time.Now()
	old := a.net.relays[p.addr]
	waitFor(t, a, "the syncs of the setup to end", func() bool {
		if !old.synced || len(a.events) > 0 {
			last = time.Now()
		}
		return time.Since(last) > time.Second
	})
	a.netSynced(p.addr, netmember.SyncReport{}, errors.New("too much asked of the relay at once"))
	rh := a.net.relays[p.addr]
	if rh.synced || rh.problem == "" || !rh.reached {
		t.Fatalf("after a sync that failed: %+v", rh)
	}
	waitFor(t, a, "the sync to be tried again", func() bool { return rh.synced && rh.problem == "" && rh.failed == 0 && !rh.again })
}

// A row says what keeps phones from opening it, the truest reason first,
// and an address whose kakel left the network is grey.
func TestAPhoneAddressSaysWhyItDoesntAnswer(t *testing.T) {
	p := addrTest(t)
	a := p.a
	if _, err := p.m.OfferPorts([]netmember.Port{t3Port}, true); err != nil {
		t.Fatal(err)
	}
	relay := a.net.roster.Relays[0]
	sync := func() {
		t.Helper()
		if _, _, err := p.m.Sync(t.Context(), p.m.ClientOf(relay), 0); err != nil {
			t.Fatal(err)
		}
	}
	sync()
	other := p.m.Info.Device
	waitFor(t, a, "the laptop's port", func() bool { return len(a.net.ports.offered[other]) == 1 })
	a.handle(NetworkAddrAdd{Kakel: other, Port: t3Port.Name, Addr: "10.98.99.2:3773", Via: []string{p.addr}})
	p.settled(t)
	says := func() string {
		a.showNetwork()
		return a.st.Network.PhoneMap.Rows[0].Says
	}
	if s := says(); !strings.Contains(s, "Laptop is offline now") {
		t.Fatalf("the laptop is away: %q", s)
	}
	a.net.online[other] = true
	if s := says(); !strings.Contains(s, "Everything is off on laptop") {
		t.Fatalf("Everything is off: %q", s)
	}
	a.net.ports.away = nil
	if s := says(); s != "" {
		t.Fatalf("with nothing wrong: %q", s)
	}
	a.net.ports.offered = map[string][]netmember.Port{other: {{Name: "Other", Addr: "127.0.0.1:1"}}}
	if s := says(); !strings.Contains(s, "no longer offers T3 Code") {
		t.Fatalf("no longer offered: %q", s)
	}
	a.net.reached = false
	if s := says(); s != "" {
		t.Fatalf("with no relay reached, nothing is known: %q", s)
	}
	r := *a.net.roster
	r.Devices = slices.DeleteFunc(slices.Clone(r.Devices), func(d network.Device) bool { return d.ID == other })
	a.net.roster = &r
	a.showNetwork()
	if row := a.st.Network.PhoneMap.Rows[0]; !row.Gone || len(row.Relays) != 0 || !strings.Contains(row.Says, "no longer in your network") {
		t.Fatalf("its kakel gone: %+v", row)
	}
}
