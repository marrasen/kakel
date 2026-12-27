package app

import (
	"fmt"
	"net"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/marrasen/kakel/e2e/wgphone"
	"github.com/marrasen/kakel/internal/keyseal"
	"github.com/marrasen/kakel/internal/testhome"
	"github.com/marrasen/kakel/netmember"
	"github.com/marrasen/kakel/network"
	"github.com/marrasen/kakel/relay"
)

// startHubLaptopAt is startHubLaptop with the hub's public names hosts,
// none for a hub with no public name.
func startHubLaptopAt(t *testing.T, hosts []string) netLaptop {
	t.Helper()
	was := keyseal.Off
	keyseal.Off = true
	t.Cleanup(func() { keyseal.Off = was })
	dir := testhome.Dir(t)
	claim, err := relay.NewNetworkClaim(dir)
	if err != nil {
		t.Fatal(err)
	}
	s, err := relay.NewNetworkServer(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	door := relay.NewDoorKey()
	bound, err := s.StartHub("127.0.0.1:0", door)
	if err != nil {
		t.Fatal(err)
	}
	admin, err := netmember.NewAdminKey()
	if err != nil {
		t.Fatal(err)
	}
	rl := network.Relay{Address: network.HubAddress(), Pin: s.Pin(), Hub: &network.Hub{Port: int(bound.Port()), Hosts: hosts}}
	// Kakels find a hub with no public name on the LAN: here, at
	// 127.0.0.1.
	at := []string{bound.String()}
	m, code, err := netmember.Create(t.Context(), netTemp(t), netmember.CreateRequest{Name: "Home", DeviceName: "laptop",
		Relay: rl, Claim: claim, Door: door, Admin: admin, At: at, LAN: at})
	if err != nil {
		t.Fatal(err)
	}
	return netLaptop{m: m, admin: admin, code: code, dir: dir, srv: s, addr: rl.Address}
}

// homeAt has phones find every hub at home at 127.0.0.1, on its port:
// the test's hubs are on loopback, which is no LAN.
func homeAt(t *testing.T) {
	t.Helper()
	was := phoneHomeOf
	phoneHomeOf = func(_ *netmember.Member, rl network.Relay) string {
		if rl.Hub == nil {
			return ""
		}
		return net.JoinHostPort("127.0.0.1", strconv.Itoa(rl.Hub.Port))
	}
	wasAt := phoneAtHome
	phoneAtHome = func(endpoint string) bool { return strings.HasPrefix(endpoint, "127.0.0.1:") || wasAt(endpoint) }
	t.Cleanup(func() { phoneHomeOf, phoneAtHome = was, wasAt })
}

// noInvalid fails where what p's kakel shows or logs names a hub by its
// made-up name.
func noInvalid(t *testing.T, p phoneTest) {
	t.Helper()
	if strings.Contains(p.said.String(), ".invalid") {
		t.Fatalf("the Window Log says the made-up name:\n%s", p.said)
	}
	n := p.a.st.Network
	shown := []string{n.Problem, fmt.Sprintf("%+v", p.a.st.Notices)}
	if add := n.PhoneAdd; add != nil {
		c := add.Code
		shown = append(shown, add.Why, c.Text.Text(), c.Relay, c.Tunnel, c.Home, strings.Join(c.Carries, " "))
		for _, s := range add.Steps {
			shown = append(shown, s.Label)
		}
		// A relay's Address is a key, never shown.
		for _, rl := range add.Relays {
			shown = append(shown, rl.Name, rl.Says.Text, rl.Outside.Text, rl.Here.Text, rl.Host, rl.HostSays, rl.HostWaits, rl.HostProblem)
		}
		if f := add.For; f != nil {
			for _, p := range f.Ports {
				shown = append(shown, p.Label, p.Where)
			}
		}
	}
	for _, s := range shown {
		if strings.Contains(s, ".invalid") {
			t.Fatalf("what is shown says the made-up name: %q", s)
		}
	}
}

// The first time, Add a phone asks what the phone is for: the ports the
// kakels offer, each a tick, and one more port of this computer. A port
// that is no number is refused, in words, and logged. Back keeps what
// was picked. Each port picked, and the one typed, offered here, gets an
// address carried by the hub as the phone is added, and the code says
// so. Once something is set up, the question is not asked again.
func TestAddAPhoneAsksWhatItIsFor(t *testing.T) {
	p := phoneTestOn(t, false, func() netLaptop { return startHubLaptopAt(t, []string{"127.0.0.1"}) })
	a := p.a
	a.handle(NetworkOffer{Ports: []netmember.Port{{Name: "T3 Code", Addr: "127.0.0.1:3773"}}})
	waitFor(t, a, "the port offered", func() bool { _, ok := a.phonePort(a.net.info.Device, "T3 Code"); return ok })
	a.handle(NetworkPhoneAdd{})
	waitFor(t, a, "what the phone is for", func() bool {
		add := a.st.Network.PhoneAdd
		return add != nil && add.For != nil && len(add.For.Ports) == 1
	})
	add := a.st.Network.PhoneAdd
	d, _ := a.net.roster.Device(a.net.info.Device)
	here := a.netKakelName(d)
	if got := add.For.Ports[0]; got.Label != "T3 Code on "+here || got.Where != "127.0.0.1:3773" || got.On {
		t.Fatalf("the port to pick is %+v", got)
	}
	if add.At != 0 || add.Steps[0].Label != "Computers" || add.Steps[1].Label != "Name" {
		t.Fatalf("the steps are %+v, at %d", add.Steps, add.At)
	}
	me := a.net.info.Device
	pick := []NetPhonePick{{Kakel: me, Port: "T3 Code"}}
	a.handle(NetworkPhoneFor{Picked: pick, Other: "eighty"})
	waitFor(t, a, "the port typed refused", func() bool {
		return strings.Contains(a.st.Network.Problem, `"eighty" is a name: this field takes a program's port number`)
	})
	if !p.said.has(`"eighty" is a name: this field takes a program's port number`) {
		t.Fatalf("the refusal is not in the Window Log:\n%s", p.said)
	}
	a.handle(NetworkPhoneFor{Picked: pick, Other: "8080"})
	waitFor(t, a, "the name's step", func() bool { add := a.st.Network.PhoneAdd; return add.For == nil && add.At == 1 })
	a.handle(NetworkPhoneForBack{})
	waitFor(t, a, "back at what it is for", func() bool {
		f := a.st.Network.PhoneAdd.For
		return f != nil && f.Other == "8080" && f.Ports[0].On
	})
	a.handle(NetworkPhoneFor{Picked: pick, Other: "8080"})
	p.tried(t)
	a.handle(NetworkPhoneNext{Step: 0, Name: "pixel"})
	waitFor(t, a, "the first code", func() bool { add := a.st.Network.PhoneAdd; return add != nil && add.Step == 1 })
	r := a.net.roster
	if len(r.PhoneAddrs) != 2 {
		t.Fatalf("the phone addresses are %+v", r.PhoneAddrs)
	}
	hub := r.Relays[0]
	for _, pa := range r.PhoneAddrs {
		if pa.Device != me || !pa.Carries(hub.WireGuard.Key) {
			t.Errorf("%s is %+v, not carried by the hub", pa.Port, pa)
		}
	}
	if !slices.ContainsFunc(r.PhoneAddrs, func(pa network.PhoneAddr) bool { return pa.Port == "T3 Code" && pa.Addr.Port() == 3773 }) ||
		!slices.ContainsFunc(r.PhoneAddrs, func(pa network.PhoneAddr) bool { return pa.Port == "Port 8080" && pa.Addr.Port() == 8080 }) {
		t.Fatalf("the phone addresses are %+v", r.PhoneAddrs)
	}
	if _, ok := a.phonePort(me, "Port 8080"); !ok {
		t.Fatal("port 8080 is not offered here")
	}
	c := a.st.Network.PhoneAdd.Code
	if !slices.Contains(c.Carries, "T3 Code on "+here) || !slices.Contains(c.Carries, "Port 8080 on "+here) {
		t.Fatalf("the code says the hub carries %q", c.Carries)
	}
	if a.st.Network.PhoneAdd.At != 2 {
		t.Fatalf("the first code is at %d of %+v", a.st.Network.PhoneAdd.At, a.st.Network.PhoneAdd.Steps)
	}
	a.handle(NetworkPhoneDone{})
	a.handle(NetworkPhoneAdd{})
	waitFor(t, a, "Add a phone again", func() bool { return a.st.Network.PhoneAdd != nil })
	if add := a.st.Network.PhoneAdd; add.For != nil || add.Use == nil || add.Steps[0].Label != "Computers" {
		t.Fatalf("with addresses set up it asks again: %+v", add.Steps)
	}
	noInvalid(t, p)
}

// A hub whose tunnel doesn't answer at the home's public name from here,
// as when the router doesn't send it back in, gives the phone a second
// code, at home, with the hub's address on the LAN. The first is still
// the one for the public name. The code at home has a tunnel name of its
// own, says what it is for, and ticks with the phone's handshake there.
func TestAPhoneGetsASecondCodeForHome(t *testing.T) {
	homeAt(t)
	// 192.0.2.1 answers nobody: the tunnel can't be reached by the home's
	// public name from here.
	p := phoneTestOn(t, false, func() netLaptop { return startHubLaptopAt(t, []string{"192.0.2.1"}) })
	a := p.a
	a.handle(NetworkPhoneAdd{})
	waitFor(t, a, "the tunnel tried from here", func() bool {
		add := a.st.Network.PhoneAdd
		return add != nil && add.Why == "" && len(add.Relays) == 1 && add.Relays[0].Here.Tone != ""
	})
	if l := a.st.Network.PhoneAdd.Relays[0].Here; !strings.Contains(l.Text, "The phone gets a second code, for use at home.") {
		t.Fatalf("the line from here says %+v", l)
	}
	a.handle(NetworkPhoneNext{Step: 0, Name: "pixel"})
	waitFor(t, a, "the first code", func() bool { add := a.st.Network.PhoneAdd; return add != nil && add.Step == 1 })
	add := a.st.Network.PhoneAdd
	var labels []string
	for _, s := range add.Steps {
		labels = append(labels, s.Label)
	}
	port := strconv.Itoa(a.net.roster.Relays[0].Hub.Port)
	if want := []string{"Computers", "Name", "Code", "At home", "Start page"}; !slices.Equal(labels, want) {
		t.Fatalf("the steps are %q, not %q", labels, want)
	}
	if text := add.Code.Text.Text(); !strings.Contains(text, "Endpoint = 192.0.2.1:"+port+"\n") || add.Code.Home != "" {
		t.Fatalf("the first code is %q, home %q", text, add.Code.Home)
	}
	public := add.Code.Tunnel
	a.handle(NetworkPhoneNext{Step: 1})
	waitFor(t, a, "the code at home", func() bool { return a.st.Network.PhoneAdd.Step == 2 })
	c := a.st.Network.PhoneAdd.Code
	text := c.Text.Text()
	if !strings.Contains(text, "Endpoint = 127.0.0.1:"+port+"\n") {
		t.Fatalf("the code at home is %q", text)
	}
	if c.Tunnel != phoneHomeTunnel(public, 1) || c.Tunnel == public || len(c.Tunnel) > 15 {
		t.Fatalf("the tunnel at home is called %q, the other %q", c.Tunnel, public)
	}
	if !strings.Contains(c.Home, "This second code is for when you are at home") || !strings.Contains(c.Home, public+" when you are out") {
		t.Fatalf("the code at home says %q", c.Home)
	}
	ph, err := wgphone.Up(text)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(ph.Close)
	if err := ph.AwaitHandshake(10 * time.Second); err != nil {
		t.Fatal(err)
	}
	waitFor(t, a, "the tick at home", func() bool { c := a.st.Network.PhoneAdd; return c.Step == 2 && c.Code.Reached })
	waitFor(t, a, "the page to go on by itself", func() bool { return a.st.Network.PhoneAdd.Code.Start })
	if s := a.st.Network.PhoneAdd.Steps; s[2].Done || !s[3].Done {
		t.Fatalf("the steps ticked are %+v", s)
	}
	noInvalid(t, p)
}

// A hub with no public name gives the phone its code at home alone, and
// is tried there, not from outside: no public name is asked for first.
func TestAHubWithNoPublicNameGivesACodeForHome(t *testing.T) {
	homeAt(t)
	p := phoneTestOn(t, true, func() netLaptop { return startHubLaptopAt(t, nil) })
	a := p.a
	a.handle(NetworkPhoneAdd{})
	waitFor(t, a, "the hub tried at home", func() bool {
		add := a.st.Network.PhoneAdd
		return add != nil && add.Why == "" && len(add.Relays) == 1 && add.Relays[0].Here.Tone != ""
	})
	rl := a.st.Network.PhoneAdd.Relays[0]
	if !strings.Contains(rl.Says.Text, "has no public name, so the phone gets a code for home alone") || rl.Outside.Text != "" {
		t.Fatalf("the hub's lines are %+v", rl)
	}
	if rl.Here.Tone != "good" || !strings.Contains(rl.Here.Text, "answers at 127.0.0.1 from this Wi-Fi") {
		t.Fatalf("from here it says %+v", rl.Here)
	}
	if !rl.AskHost {
		t.Fatal("a public name can't be given")
	}
	a.handle(NetworkPhoneNext{Step: 0, Name: "pixel"})
	waitFor(t, a, "the code", func() bool { add := a.st.Network.PhoneAdd; return add != nil && add.Step == 1 })
	add := a.st.Network.PhoneAdd
	if n := len(add.Steps); n != 4 || add.Steps[2].Label != "At home" {
		t.Fatalf("the steps are %+v", add.Steps)
	}
	port := strconv.Itoa(a.net.roster.Relays[0].Hub.Port)
	text := add.Code.Text.Text()
	if !strings.Contains(text, "Endpoint = 127.0.0.1:"+port+"\n") || !strings.Contains(add.Code.Home, "has no public name, so this code works on the Wi-Fi at home only") {
		t.Fatalf("the code is %q, and says %q", text, add.Code.Home)
	}
	ph, err := wgphone.Up(text)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(ph.Close)
	if err := ph.AwaitHandshake(10 * time.Second); err != nil {
		t.Fatal(err)
	}
	waitFor(t, a, "the page to go on by itself", func() bool { return a.st.Network.PhoneAdd.Code.Start })
	noInvalid(t, p)
}

// A hub's code at home is named after its other tunnel, stays within the
// WireGuard app's 15 characters, and no two tunnels are called the same.
func TestPhoneHomeTunnelNames(t *testing.T) {
	hubs := func(hosts ...string) *network.Roster {
		r := &network.Roster{}
		for i, h := range hosts {
			r.Relays = append(r.Relays, network.Relay{Address: fmt.Sprintf("hub-%d.invalid:1", i), Hub: &network.Hub{Port: 24873, Hosts: []string{h}}})
		}
		return r
	}
	for _, c := range []struct {
		hosts, want []string
	}{
		{[]string{"home.example.net"}, []string{"home-at-home"}},
		{[]string{"picard.example.net"}, []string{"picard-at-home"}},
		{[]string{"abcdef-gh.example.net"}, []string{"abcdef-at-home"}},
		{[]string{"my-long-hub-one.example.net", "my-long-hub-two.example.net", "my-long-hub-six.example.net"},
			[]string{"my-long-at-home", "my-lo-at-home-2", "my-lo-at-home-3"}},
		{[]string{"home.example.net", "home-at-home.example.net"}, []string{"home-at-home-2", "home-at-at-home"}},
	} {
		got := phoneHomeTunnels(hubs(c.hosts...))
		if !slices.Equal(got, c.want) {
			t.Errorf("%q: the tunnels at home are %q, want %q", c.hosts, got, c.want)
		}
		for _, n := range got {
			if len(n) > 15 {
				t.Errorf("%q is too long", n)
			}
		}
	}
	r := hubs("home.example.net")
	r.Relays[0].Hub = nil
	if got := phoneHomeTunnels(r); got[0] != "" {
		t.Errorf("a relay has a tunnel at home: %q", got)
	}
}
