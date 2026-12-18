package netmember

import (
	"bytes"
	"net/netip"
	"os"
	"slices"
	"testing"
	"time"

	"github.com/marrasen/kakel/internal/keyseal"
	"github.com/marrasen/kakel/network"
	"github.com/marrasen/kakel/relay"
)

// serverHub is a hub as kakel -serve -hub runs one, in no network yet:
// its folder, the hub, the line it printed, and where its own kakel
// reaches it.
type serverHub struct {
	dir  string
	srv  *relay.NetworkServer
	line relay.HubLine
	at   []string
}

func startServerHub(t *testing.T) *serverHub {
	t.Helper()
	if os.Geteuid() == 0 {
		t.Skip("the relay's WireGuard must run as a normal user")
	}
	was := keyseal.Off
	keyseal.Off = true
	t.Cleanup(func() { keyseal.Off = was })
	dir := t.TempDir()
	c, err := relay.KeptHubClaim(dir)
	if err != nil {
		t.Fatal(err)
	}
	keys, err := HubKeys(dir)
	if err != nil {
		t.Fatal(err)
	}
	s, err := relay.NewNetworkServer(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	bound, err := s.StartHub("127.0.0.1:0", c.Door)
	if err != nil {
		t.Fatal(err)
	}
	at := netip.AddrPortFrom(netip.MustParseAddr("127.0.0.1"), bound.Port()).String()
	dev := keys.Line(network.RoleServer)
	l := relay.HubLine{Port: int(bound.Port()), LAN: []string{at}, Pin: c.Pin, Door: c.Door, WireGuard: c.WireGuard[:],
		Token: c.Token, Device: dev.DeviceKey, Host: dev.HostKey, Box: dev.BoxKey}
	if !bytes.Equal(s.Pin(), c.Pin) {
		t.Fatal("the hub's pin isn't the one its claim names")
	}
	return &serverHub{dir: dir, srv: s, line: l, at: []string{at}}
}

// own is how the hub's own kakel reaches it, now.
func (h *serverHub) own() OwnHub {
	return OwnHub{Dir: h.dir, Pin: h.srv.Pin(), Door: h.srv.DoorKey(), At: h.at, Genesis: h.srv.Genesis(), DeviceName: "nas"}
}

// joinOwn makes the hub's kakel a member, once its hub was claimed, and
// waits for its key.
func (h *serverHub) joinOwn(t *testing.T, root string) *Member {
	t.Helper()
	if !h.srv.Owned() {
		t.Fatal("the hub wasn't claimed")
	}
	m, err := JoinOwnHub(ctxOf(t), root, h.own())
	if err != nil && m == nil {
		t.Fatal(err)
	}
	for end := time.Now().Add(10 * time.Second); !m.Joined(); {
		if time.Now().After(end) {
			t.Fatal("the hub's kakel never got its key")
		}
		if _, err := m.Approved(ctxOf(t)); err != nil {
			t.Fatal(err)
		}
		time.Sleep(50 * time.Millisecond)
	}
	return m
}

// A laptop makes the network with a server's hub line: the roster names
// the hub under a made-up address, with the server's kakel as a server
// and as the hub's, and the hub's WireGuard. The server's kakel then
// reads the roster from its own hub, trusting it from the version its
// claim let in, and is a member with the data key. The keys kept for the
// line go, and a second JoinOwnHub finds it in the network already.
func TestAServerHubClaimedMakesItsKakelOneOfYours(t *testing.T) {
	h := startServerHub(t)
	if _, err := JoinOwnHub(ctxOf(t), t.TempDir(), h.own()); err == nil {
		t.Fatal("a hub no network claimed made its kakel a member")
	}
	kakel := h.line.Kakel()
	rl := network.Relay{Address: network.HubAddress(), Pin: h.line.Pin,
		Hub:       &network.Hub{Device: kakel.ID, Port: h.line.Port},
		WireGuard: &network.RelayWG{Key: h.line.WireGuard, Port: h.line.Port}}
	admin := adminKey(t)
	laptop, _, err := Create(ctxOf(t), t.TempDir(), CreateRequest{Name: "Home", DeviceName: "laptop", Relay: rl,
		Claim: h.line.Token, Door: h.line.Door, LAN: h.line.LAN, HubKakel: &kakel, Admin: admin})
	if err != nil {
		t.Fatal(err)
	}
	r, err := laptop.Roster()
	if err != nil {
		t.Fatal(err)
	}
	if d, in := r.Device(kakel.ID); !in || d.Role != network.RoleServer {
		t.Fatalf("the roster doesn't list the hub's kakel as a server: %+v", r.Devices)
	}
	if got := r.Relays[0].Hub; got == nil || got.Device != kakel.ID {
		t.Fatalf("the roster doesn't name the server's kakel the hub's: %+v", got)
	}
	if _, err := os.Stat(h.dir + "/" + relay.NetworkClaimTokenFile); err == nil {
		t.Error("the claim token is kept after it was used")
	}
	root := t.TempDir()
	m := h.joinOwn(t, root)
	if m.Info.Role != network.RoleServer || m.Info.Device != kakel.ID || m.Info.Network != r.Network {
		t.Fatalf("the hub's kakel is %+v", m.Info)
	}
	if _, err := m.Store.Keyring(m.Keys.Box); err != nil {
		t.Fatalf("the hub's kakel has no data key: %v", err)
	}
	if _, err := os.Stat(h.dir + "/" + hubKeysFile); err == nil {
		t.Error("the keys the line named are still kept beside the hub")
	}
	if _, err := JoinOwnHub(ctxOf(t), root, h.own()); err == nil {
		t.Error("a second JoinOwnHub made another member")
	}
	// It reaches its own hub on loopback, as the others do.
	syncOK(t, m)
}

// A network with a hub adds a second one, on another server, from its
// line: one version names it and its kakel; the hub takes the network
// with its claim token, and then the network's door key in place of its
// own, answering the claim with its own still; its kakel is a member,
// and the laptop reaches both.
func TestASecondHubIsAddedFromItsLine(t *testing.T) {
	first := startServerHub(t)
	kakel := first.line.Kakel()
	rl := network.Relay{Address: network.HubAddress(), Pin: first.line.Pin, Hub: &network.Hub{Device: kakel.ID, Port: first.line.Port}}
	admin := adminKey(t)
	laptop, _, err := Create(ctxOf(t), t.TempDir(), CreateRequest{Name: "Home", DeviceName: "laptop", Relay: rl,
		Claim: first.line.Token, Door: first.line.Door, LAN: first.line.LAN, HubKakel: &kakel, Admin: admin})
	if err != nil {
		t.Fatal(err)
	}
	second := startServerHub(t)
	if bytes.Equal(second.line.Door, first.line.Door) {
		t.Fatal("two hubs made the same door key")
	}
	began := time.Now()
	if err := laptop.AddHub(ctxOf(t), second.line, admin); err != nil {
		t.Fatal(err)
	}
	// The hub takes the network's door key as it takes the claim, and
	// still answers the claim with its own: no answer is lost.
	if took := time.Since(began); took > 10*time.Second {
		t.Errorf("adding the hub took %v: the answer to its claim was lost", took)
	}
	r, err := laptop.Roster()
	if err != nil {
		t.Fatal(err)
	}
	if len(r.Relays) != 2 || !bytes.Equal(r.Relays[1].Pin, second.line.Pin) || r.Relays[1].Hub == nil ||
		r.Relays[1].Hub.Device != second.line.Kakel().ID || !network.MadeUp(r.Relays[1].Address) {
		t.Fatalf("relays %+v", r.Relays)
	}
	if !bytes.Equal(second.srv.DoorKey(), r.DoorKey) {
		t.Error("the second hub knocks with its own door key, not the network's")
	}
	m := second.joinOwn(t, t.TempDir())
	if m.Info.Network != r.Network {
		t.Fatalf("the second hub's kakel joined %s", m.Info.Network)
	}
	if err := laptop.AddHub(ctxOf(t), second.line, admin); err == nil {
		t.Error("the same hub was added twice")
	}
	syncOK(t, laptop)
	if !slices.ContainsFunc(r.Devices, func(d network.Device) bool { return d.ID == second.line.Kakel().ID }) {
		t.Error("the second hub's kakel isn't in the roster")
	}
}
