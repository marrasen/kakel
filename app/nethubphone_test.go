package app

import (
	"fmt"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/marrasen/gunim/widget"

	"github.com/marrasen/kakel/e2e/wgphone"
	"github.com/marrasen/kakel/internal/keyseal"
	"github.com/marrasen/kakel/internal/testhome"
	"github.com/marrasen/kakel/netmember"
	"github.com/marrasen/kakel/network"
	"github.com/marrasen/kakel/relay"
)

// startHubLaptop is startNetLaptop with the relay a hub, as a claim line
// makes it: it goes by a made-up name in the roster, and is reached over
// its one UDP port at 127.0.0.1 alone. Nothing listens over TCP.
func startHubLaptop(t *testing.T) netLaptop {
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
	// As a real hub's: a port the system gives nobody by itself. One of those
	// may be another program's once this hub is stopped, as a test does.
	port, err := pickHubPort()
	if err != nil {
		t.Fatal(err)
	}
	bound, err := s.StartHub("127.0.0.1:"+strconv.Itoa(port), door)
	if err != nil {
		t.Fatal(err)
	}
	admin, err := netmember.NewAdminKey()
	if err != nil {
		t.Fatal(err)
	}
	rl := network.Relay{Address: network.HubAddress(), Pin: s.Pin(),
		Hub: &network.Hub{Port: int(bound.Port()), Hosts: []string{"127.0.0.1"}}}
	m, code, err := netmember.Create(t.Context(), netTemp(t), netmember.CreateRequest{Name: "Home", DeviceName: "laptop",
		Relay: rl, Claim: claim, Door: door, Admin: admin})
	if err != nil {
		t.Fatal(err)
	}
	return netLaptop{m: m, admin: admin, code: code, dir: dir, srv: s, addr: rl.Address}
}

// Add a phone through a hub that goes by a made-up name: the code has
// the phone's config and its QR, the hub is called by its public name,
// the phone's first handshake ticks the step and the page goes on, and
// the made-up name is shown nowhere.
func TestAddAPhoneThroughAHub(t *testing.T) {
	p := phoneTestOn(t, false, func() netLaptop { return startHubLaptop(t) })
	a := p.a
	a.handle(NetworkPhoneAdd{})
	p.tried(t)
	a.handle(NetworkPhoneNext{Step: 0, Name: "pixel"})
	waitFor(t, a, "the first code", func() bool { add := a.st.Network.PhoneAdd; return add != nil && add.Step == 1 })
	add := a.st.Network.PhoneAdd
	code := add.Code
	text := code.Text.Text()
	if text == "" || !strings.Contains(text, "Endpoint = 127.0.0.1:") {
		t.Fatalf("the code through the hub has no config: %q", text)
	}
	if qr := widget.NewQRCode(text); qr.Err() != nil {
		t.Fatalf("the code through the hub makes no QR: %v", qr.Err())
	}
	if code.Relay != "127.0.0.1" {
		t.Fatalf("the code is for %q", code.Relay)
	}
	for _, s := range add.Steps {
		if strings.Contains(s.Label, ".invalid") || strings.Contains(s.Label, "UDP port") {
			t.Fatalf("a step is called %q", s.Label)
		}
	}
	ph, err := wgphone.Up(text)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(ph.Close)
	if err := ph.AwaitHandshake(10 * time.Second); err != nil {
		t.Fatal(err)
	}
	waitFor(t, a, "the tick", func() bool { c := a.st.Network.PhoneAdd; return c.Step == 1 && c.Code.Reached })
	waitFor(t, a, "the page to go on by itself", func() bool { return a.st.Network.PhoneAdd.Step == 2 })
	if strings.Contains(p.said.String(), ".invalid") {
		t.Fatalf("the Window Log says the made-up name:\n%s", p.said)
	}
	if n := a.st.Network; strings.Contains(n.Problem+fmt.Sprintf("%+v %+v", a.st.Notices, n.PhoneAdd.Steps), ".invalid") {
		t.Fatal("what is shown says the made-up name")
	}
}
