//go:build !js

package relay

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"encoding/base64"
	"errors"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/marrasen/kakel/network"
)

// The tests of the way to a hub (issue 3 of
// review/network-from-nothing-plan.md): ways tried beside each other, the
// search on the LAN, moving, the door key the roster names and the claim
// line.

// both is a client of the hub n over UDP at udp, and over TCP at its TCP
// address, with won told which way won.
func (n *wgNet) both(udp []string, key ed25519.PrivateKey, pool *HubPool, won func(string)) *NetworkClient {
	if pool == nil {
		pool = &HubPool{}
	}
	s, addr := n.running()
	way := &HubWay{Door: n.door, Pool: pool, TCP: true, Won: won}
	if len(udp) > 0 {
		way.Addr, way.Addrs = udp[0], udp[1:]
	}
	c := &NetworkClient{Addr: addr, Pin: s.Pin(), Key: key, Hub: way}
	n.t.Cleanup(func() {
		c.Close()
		pool.Close()
	})
	return c
}

// wins keeps which ways won.
type wins struct {
	mu  sync.Mutex
	got []string
}

func (w *wins) won(way string) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.got = append(w.got, way)
}

func (w *wins) last() string {
	w.mu.Lock()
	defer w.mu.Unlock()
	if len(w.got) == 0 {
		return ""
	}
	return w.got[len(w.got)-1]
}

// deadUDP is a UDP address nothing answers on.
func deadUDP(t *testing.T) string {
	t.Helper()
	c, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = c.Close() })
	return c.LocalAddr().String()
}

// UDP goes first and wins; TCP goes TCPAfter later, and wins when UDP
// says nothing; what won last goes first.
func TestHubWaysUDPThenTCP(t *testing.T) {
	n := newHubNet(t)
	var w wins
	c := n.both([]string{n.bound.String()}, n.laptop.key, nil, w.won)
	if _, err := c.Rosters(ctx(t), 0); err != nil {
		t.Fatal(err)
	}
	if w.last() != "udp" {
		t.Errorf("won by %q, not UDP", w.last())
	}

	// UDP blocked: TCP, soon after.
	var w2 wins
	blocked := n.both([]string{deadUDP(t)}, n.laptop.key, nil, w2.won)
	start := time.Now()
	if _, err := blocked.Rosters(ctx(t), 0); err != nil {
		t.Fatal(err)
	}
	if took := time.Since(start); w2.last() != "tcp" || took > 3*time.Second {
		t.Errorf("won by %q after %v", w2.last(), took)
	}
	if took := time.Since(start); took < TCPAfter {
		t.Errorf("TCP went before UDP had its %v: %v", TCPAfter, took)
	}

	// TCP first, as it won last: it wins at once.
	var w3 wins
	first := n.both([]string{n.bound.String()}, n.laptop.key, nil, w3.won)
	first.Hub.TCPFirst = true
	if _, err := first.Rosters(ctx(t), 0); err != nil {
		t.Fatal(err)
	}
	if w3.last() != "tcp" {
		t.Errorf("won by %q with TCP first", w3.last())
	}
}

// A hub whose TCP the roster turned off keeps TCP as a last try: UDP
// wins when it answers, and TCP is never dialled; when UDP says nothing,
// TCP wins TCPLastAfter later, so a kakel away learns the newer roster.
func TestHubTCPLastTry(t *testing.T) {
	was := TCPLastAfter
	TCPLastAfter = 2 * time.Second
	t.Cleanup(func() { TCPLastAfter = was })
	n := newHubNet(t)
	var w wins
	c := n.both([]string{n.bound.String()}, n.laptop.key, nil, w.won)
	c.Hub.TCP, c.Hub.TCPLast, c.Hub.TCPFirst = false, true, true
	if _, err := c.Rosters(ctx(t), 0); err != nil || w.last() != "udp" {
		t.Fatalf("UDP answering: %v, won by %q", err, w.last())
	}
	var w2 wins
	blocked := n.both([]string{deadUDP(t)}, n.laptop.key, nil, w2.won)
	blocked.Hub.TCP, blocked.Hub.TCPLast = false, true
	start := time.Now()
	if _, err := blocked.Rosters(ctx(t), 0); err != nil || w2.last() != "tcp" {
		t.Fatalf("UDP silent: %v, won by %q", err, w2.last())
	}
	if took := time.Since(start); took < TCPLastAfter {
		t.Errorf("the last try went %v after UDP, not %v", took, TCPLastAfter)
	}
}

// Each way failing in turn: the client goes on over the one left, and with
// none left says why each failed, in words.
func TestHubEachWayFailingInTurn(t *testing.T) {
	n := newHubNet(t)
	s, addr := n.running()
	pool := &HubPool{}
	var w wins
	c := n.both([]string{n.bound.String()}, n.laptop.key, pool, w.won)
	if _, err := c.Rosters(ctx(t), 0); err != nil || w.last() != "udp" {
		t.Fatalf("over UDP: %v, %q", err, w.last())
	}
	// TCP gone: UDP still.
	tcpGone := &NetworkClient{Addr: "127.0.0.1:1", Pin: s.Pin(), Key: n.laptop.key,
		Hub: &HubWay{Addr: n.bound.String(), Door: n.door, Pool: pool, TCP: true, Won: w.won}}
	defer tcpGone.Close()
	if _, err := tcpGone.Rosters(ctx(t), 0); err != nil || w.last() != "udp" {
		t.Fatalf("with TCP gone: %v, %q", err, w.last())
	}
	// UDP gone: TCP still.
	udpGone := n.both([]string{deadUDP(t)}, n.laptop.key, nil, w.won)
	if _, err := udpGone.Rosters(ctx(t), 0); err != nil || w.last() != "tcp" {
		t.Fatalf("with UDP gone: %v, %q", err, w.last())
	}
	// Both gone: why each failed.
	both := &NetworkClient{Addr: "127.0.0.1:1", Pin: s.Pin(), Key: n.laptop.key,
		Hub: &HubWay{Addr: deadUDP(t), Door: n.door, Pool: &HubPool{}, TCP: true}}
	defer both.Close()
	in, cancel := context.WithTimeout(ctx(t), 20*time.Second)
	defer cancel()
	_, err := both.Rosters(in, 0)
	if err == nil || !strings.Contains(err.Error(), "over UDP") || !strings.Contains(err.Error(), "over TCP") {
		t.Errorf("both gone: %v", err)
	}
	if !errors.Is(err, ErrHubSilent) {
		t.Errorf("UDP's silence isn't said in words: %v", err)
	}
	_ = addr
}

// A computer at the same private address that is another hub of the
// network, with another certificate, never wins: the right hub at another
// address does, and alone it is refused for its certificate.
func TestHubWrongHubAtTheSameAddress(t *testing.T) {
	right := newHubNet(t)
	wrong := newHubNet(t)
	// The same door key: a hub of the same network.
	wrong.door = right.door
	ws, _ := wrong.running()
	b := ws.wireGuard().hub.bind
	d, err := newHubDoor(right.door)
	if err != nil {
		t.Fatal(err)
	}
	b.door.Store(d)

	c := right.over(wrong.bound.String(), right.laptop.key, nil)
	c.Hub.Addrs = []string{right.bound.String()}
	if _, err := c.Rosters(ctx(t), 0); err != nil {
		t.Fatalf("with the right hub beside the wrong one: %v", err)
	}
	alone := right.over(wrong.bound.String(), right.laptop.key, nil)
	in, cancel := context.WithTimeout(ctx(t), 15*time.Second)
	defer cancel()
	start := time.Now()
	_, err = alone.Rosters(in, 0)
	if err == nil {
		t.Fatal("the wrong hub was taken")
	}
	if took := time.Since(start); took > 5*time.Second || errors.Is(err, ErrHubSilent) {
		t.Errorf("after %v: %v", took, err)
	}

	// A stranger at that address, who has another door key, says nothing.
	stranger := newHubNet(t)
	s := right.over(stranger.bound.String(), right.laptop.key, nil)
	s.Hub.Addrs = []string{right.bound.String()}
	if _, err := s.Rosters(ctx(t), 0); err != nil {
		t.Fatalf("with a stranger beside the right hub: %v", err)
	}
}

// onLoopback has the LAN search ask the hubs at ports on this computer.
func onLoopback(t *testing.T, ports ...uint16) {
	t.Helper()
	was := searchTargets
	searchTargets = func(uint16) []netip.AddrPort {
		var out []netip.AddrPort
		for _, p := range ports {
			out = append(out, netip.AddrPortFrom(netip.MustParseAddr("127.0.0.1"), p))
		}
		return out
	}
	t.Cleanup(func() { searchTargets = was })
}

// The search on the LAN: only the hub with the certificate asked for
// answers, with less than it was asked, once; strangers and other hubs say
// nothing.
func TestHubFoundOnTheLAN(t *testing.T) {
	n := newHubNet(t)
	other := newHubNet(t)
	s, _ := n.running()
	onLoopback(t, n.bound.Port(), other.bound.Port())
	got, err := SearchHub(ctx(t), int(n.bound.Port()), n.door, s.Pin())
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0] != n.bound {
		t.Fatalf("found %v, not %v", got, n.bound)
	}
	// Another certificate of the network: nobody.
	if _, err := SearchHub(ctx(t), int(n.bound.Port()), n.door, bytes.Repeat([]byte{7}, 32)); !errors.Is(err, ErrNoHubOnLAN) {
		t.Errorf("for another certificate: %v", err)
	}
	// Another door key: nobody.
	if _, err := SearchHub(ctx(t), int(n.bound.Port()), NewDoorKey(), s.Pin()); !errors.Is(err, ErrNoHubOnLAN) {
		t.Errorf("with another door key: %v", err)
	}

	// Asked by hand: one answer, shorter than the question, and none to
	// the same question again.
	d, _ := newHubDoor(n.door)
	var q [searchLen]byte
	copy(q[:4], searchMark[:])
	copy(q[20:], s.Pin())
	var buf [mostDatagram]byte
	ask := d.to.seal(buf[:], q[:])
	c, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = c.Close() }()
	answers := func() (n, longest int) {
		in := make([]byte, 2048)
		_ = c.SetReadDeadline(time.Now().Add(500 * time.Millisecond))
		for {
			k, _, err := c.ReadFromUDPAddrPort(in)
			if err != nil {
				return n, longest
			}
			n++
			longest = max(longest, k)
		}
	}
	if _, err := c.WriteToUDPAddrPort(ask, n.bound); err != nil {
		t.Fatal(err)
	}
	if got, longest := answers(); got != 1 || longest >= len(ask) {
		t.Errorf("%d answers, the longest %d bytes to a question of %d", got, longest, len(ask))
	}
	if _, err := c.WriteToUDPAddrPort(ask, n.bound); err != nil {
		t.Fatal(err)
	}
	if got, _ := answers(); got != 0 {
		t.Errorf("the same question again got %d answers", got)
	}
}

// A hub whose address changed at home is found on the LAN, and reached
// there: the address the kakel knew answers no more.
func TestHubWhoseAddressChangedIsFoundOnTheLAN(t *testing.T) {
	n := newHubNet(t)
	s, _ := n.running()
	old := deadUDP(t)
	c := n.over(old, n.laptop.key, nil)
	in, cancel := context.WithTimeout(ctx(t), 2*time.Second)
	_, err := c.Rosters(in, 0)
	cancel()
	if err == nil {
		t.Fatal("reached at the old address")
	}
	onLoopback(t, n.bound.Port())
	got, err := SearchHub(ctx(t), int(n.bound.Port()), n.door, s.Pin())
	if err != nil || len(got) == 0 {
		t.Fatalf("searched: %v %v", got, err)
	}
	found := n.over(old, n.laptop.key, nil)
	found.Hub.Addrs = []string{got[0].String()}
	if _, err := found.Rosters(ctx(t), 0); err != nil {
		t.Errorf("at the address found: %v", err)
	}
}

// UDP blocked after it had worked: once the computer says it moved, the
// next request goes over TCP within about a second, not after a long
// wait.
func TestHubUDPBlockedAfterItWorked(t *testing.T) {
	n := newHubNet(t)
	way := newUDPWay(t, n.bound)
	pool := &HubPool{}
	var w wins
	c := n.both([]string{way.name}, n.laptop.key, pool, w.won)
	if _, err := c.Rosters(ctx(t), 0); err != nil || w.last() != "udp" {
		t.Fatalf("over UDP: %v, %q", err, w.last())
	}
	c.Close()
	way.quiet(true)
	pool.Moved()
	time.Sleep(hubMovedWait + 100*time.Millisecond)
	start := time.Now()
	if _, err := c.Rosters(ctx(t), 0); err != nil {
		t.Fatal(err)
	}
	if took := time.Since(start); took > 2*time.Second || w.last() != "tcp" {
		t.Errorf("won by %q after %v", w.last(), took)
	}
}

// After the computer moved, a connection the hub answers on still goes on.
func TestHubMovedKeepsAConnectionThatAnswers(t *testing.T) {
	n := newHubNet(t)
	pool := &HubPool{}
	c := n.over(n.bound.String(), n.laptop.key, pool)
	if _, err := c.Rosters(ctx(t), 0); err != nil {
		t.Fatal(err)
	}
	l := link(t, pool, laneTyping)
	pool.Moved()
	time.Sleep(hubMovedWait + 200*time.Millisecond)
	if _, err := c.Rosters(ctx(t), 0); err != nil {
		t.Fatal(err)
	}
	if link(t, pool, laneTyping) != l {
		t.Error("a connection the hub answered on was made anew")
	}
}

// A laptop carried from home calls the hub at its public name: what it had
// open at the hub's address at home, its control socket, is lost at once and
// not after hubIdle, so it registers again where it is now.
func TestHubMovedGivesUpTheAddressAtHome(t *testing.T) {
	n := newHubNet(t)
	home, name := newUDPWay(t, n.bound), newUDPWay(t, n.bound)
	name.quiet(true)
	pool := &HubPool{}
	laptop := n.over(home.name, n.laptop.key, pool)
	laptop.Hub.Addrs = []string{name.name}
	ctl, err := laptop.Control(ctx(t))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = ctl.Close() }()
	lost := make(chan error, 1)
	go func() {
		for {
			if _, err := ctl.Next(context.Background()); err != nil {
				lost <- err
				return
			}
		}
	}()
	l := link(t, pool, laneTyping)

	// On its way it reaches nothing, and nothing is given up.
	home.quiet(true)
	pool.Moved()
	select {
	case err := <-lost:
		t.Fatalf("given up with no other way to the hub: %v", err)
	case <-time.After(3 * hubMovedWait):
	}
	name.quiet(false)
	select {
	case err := <-lost:
		if !errors.Is(err, ErrHubLost) {
			t.Errorf("lost with %v", err)
		}
	case <-time.After(hubDialWithin + 3*hubMovedWait):
		t.Fatal("the control socket still waits at the address at home")
	}
	select {
	case <-l.c.Context().Done():
	case <-time.After(time.Second):
		t.Error("the connection to the address at home goes on")
	}
	far(t, laptop, echoHub)
	stillEchoes(t, joinHub(t, ctx(t), n.quic(n.desktop.key), n.laptop.dev.ID))
}

// A kakel asked for while it comes back is asked where it is now.
func TestJoinFollowsAKakelThatCameBack(t *testing.T) {
	n := newHubNet(t)
	// Its first control socket never answers a knock.
	old, err := n.quic(n.laptop.key).Control(ctx(t))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = old.Close() }()
	knocked := make(chan struct{})
	go func() {
		for {
			e, err := old.Next(context.Background())
			if err != nil {
				return
			}
			if e.Knock != "" {
				close(knocked)
				return
			}
		}
	}()
	go func() {
		<-knocked
		far(t, n.quic(n.laptop.key), echoHub)
	}()
	stillEchoes(t, joinHub(t, ctx(t), n.quic(n.desktop.key), n.laptop.dev.ID))
}

// A hub with a door key of its own takes the network's once the roster
// names it, keeps it for its next start, and kakels knock with it.
func TestHubTakesTheNetworksDoorKey(t *testing.T) {
	n := newHubNet(t)
	s, _ := n.running()
	theirs := NewDoorKey()
	n.push(func(r *network.Roster) {
		r.DoorKey = theirs
		r.Relays[0].Hub = &network.Hub{Port: int(n.bound.Port()), Hosts: []string{"127.0.0.1"}}
	})
	if !bytes.Equal(s.DoorKey(), theirs) {
		t.Fatal("the hub kept its own door key")
	}
	kept, err := keptDoorKey(n.dir)
	if err != nil || !bytes.Equal(kept, theirs) {
		t.Errorf("kept %v: %v", kept, err)
	}
	n.door = theirs
	if _, err := n.quic(n.laptop.key).Rosters(ctx(t), 0); err != nil {
		t.Errorf("with the network's door key: %v", err)
	}
}

// Having taken the network's door key, the hub lets in its own for a
// while, for the answer to the claim, and then no more.
func TestHubLetsTheOldDoorKeyInForAWhile(t *testing.T) {
	n := newHubNet(t)
	s, _ := n.running()
	b := n.hub().bind
	if b.grace != doorGrace {
		t.Fatalf("the old door key is let in for %v", b.grace)
	}
	b.grace = time.Hour
	theirs := NewDoorKey()
	n.push(func(r *network.Roster) {
		r.DoorKey = theirs
		r.Relays[0].Hub = &network.Hub{Port: int(n.bound.Port()), Hosts: []string{"127.0.0.1"}}
	})
	if !bytes.Equal(s.DoorKey(), theirs) {
		t.Fatal("the hub kept its own door key")
	}
	if _, err := n.quic(n.laptop.key).Rosters(ctx(t), 0); err != nil {
		t.Fatalf("just after, the old door key is let in no more: %v", err)
	}
	// Its time is over.
	b.wasUntil.Store(time.Now().Add(-time.Millisecond).UnixNano())
	within, cancel := context.WithTimeout(ctx(t), 2*time.Second)
	defer cancel()
	if _, err := n.quic(n.laptop.key).Rosters(within, 0); err == nil {
		t.Error("the old door key is still let in after its time")
	}
	n.door = theirs
	if _, err := n.quic(n.laptop.key).Rosters(ctx(t), 0); err != nil {
		t.Errorf("with the network's door key: %v", err)
	}
	// The time it gives is grace.
	b.grace = -time.Millisecond
	d, err := newHubDoor(NewDoorKey())
	if err != nil {
		t.Fatal(err)
	}
	b.change(d)
	if b.wasDoor() != nil {
		t.Error("the old door key is let in past grace")
	}
}

// The claim line holds all a kakel needs, and is read back whole, also
// with the relay's words around it.
func TestClaimLine(t *testing.T) {
	pin := bytes.Repeat([]byte{3}, 32)
	door := NewDoorKey()
	l := ClaimLine{UDP: []string{"192.168.1.5:51820"}, TCP: []string{"192.168.1.5:7443"}, Hosts: []string{"home.example.net"},
		Port: 51820, Pin: pin, Door: door, Token: "abcd-efgh"}
	said := "kakel network relay: or paste this one line into kakel:\n\n    " + l.String() + "\n\n"
	if !IsClaimLine(l.String()) {
		t.Error("not taken for a claim line")
	}
	got, err := ParseClaimLine(said)
	if err != nil {
		t.Fatal(err)
	}
	if got.String() != l.String() {
		t.Errorf("read back as\n%s\nnot\n%s", got, l)
	}
	for _, bad := range []string{"kakel-claim udp=1.2.3.4:5", strings.Replace(l.String(), "door=", "door=x", 1), "kakel-claim udp=nope " +
		"fingerprint=" + Fingerprint(pin) + " door=" + base64.StdEncoding.EncodeToString(door) + " token=x"} {
		if _, err := ParseClaimLine(bad); err == nil {
			t.Errorf("%q was read", bad)
		}
	}
}

// kakel -relay -network-claim, given the flags the relay runs with,
// prints the whole claim line, with a new token that fits, the relay's
// fingerprint and its door key: not the token alone.
func TestNetworkClaimPrintsTheLine(t *testing.T) {
	dir := t.TempDir()
	var out lockedBuf
	if err := Main(context.Background(), []string{"-relay", "-network-claim", "-network-listen", "127.0.0.1:7443",
		"-wireguard-listen", "127.0.0.1:51820", "-network-host", "home.example.net", "-dir", dir}, dir, &out); err != nil {
		t.Fatal(err)
	}
	l, err := ParseClaimLine(out.String())
	if err != nil {
		t.Fatalf("no claim line: %v\n%s", err, out.String())
	}
	_, pin, err := networkCert(networkKeyPath(dir))
	if err != nil {
		t.Fatal(err)
	}
	door, err := keptDoorKey(dir)
	if err != nil {
		t.Fatal(err)
	}
	if !claimFits(dir, l.Token) || !bytes.Equal(l.Pin, pin) || !bytes.Equal(l.Door, door) || l.Port != 51820 ||
		!slices.Equal(l.Hosts, []string{"home.example.net"}) {
		t.Errorf("the line says %s", l)
	}
}

// A claim line with more LAN addresses than an invite takes, as a relay
// on a computer with Docker's bridges once wrote, is read: the first
// ones are kept.
func TestClaimLineKeepsTheFirstAddresses(t *testing.T) {
	var udp []string
	for i := range 12 {
		udp = append(udp, "172."+strconv.Itoa(16+i)+".0.1:51820")
	}
	line := "kakel-claim udp=" + strings.Join(udp, ",") + " port=51820 fingerprint=" + Fingerprint(make([]byte, 32)) +
		" door=" + base64.StdEncoding.EncodeToString(NewDoorKey()) + " token=x"
	l, err := ParseClaimLine(line)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(l.UDP, udp[:network.MostInviteLAN]) {
		t.Errorf("kept %v", l.UDP)
	}
}

// kakel -relay with -wireguard-listen runs QUIC without -network-quic,
// prints its claim line, and a kakel claims it over UDP with that line
// alone; -network-quic=false turns QUIC off.
func TestRelayClaimedWithItsLine(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("the relay's WireGuard must run as a normal user: run the tests as one")
	}
	dir := t.TempDir()
	run, stop := context.WithCancel(t.Context())
	defer stop()
	out := &wgLog{}
	done := make(chan error, 1)
	go func() {
		done <- Main(run, []string{"-relay", "-network-listen", "127.0.0.1:0", "-wireguard-listen", "127.0.0.1:0",
			"-network-host", "home.example.net", "-dir", dir}, dir, writerFunc(func(b []byte) { out.logf("%s", b) }))
	}()
	lineAt := regexp.MustCompile(`kakel-claim [^\n]+`)
	awaitHub(t, 10*time.Second, "its claim line", func() bool { return lineAt.MatchString(out.String()) })
	l, err := ParseClaimLine(lineAt.FindString(out.String()))
	if err != nil {
		t.Fatal(err)
	}
	if len(l.Hosts) != 1 || l.Hosts[0] != "home.example.net" || l.Port == 0 {
		t.Errorf("the line says %s", l)
	}
	// Bound to loopback, the relay has no LAN address: the kakel goes to
	// its port on this computer, as one at home goes to its LAN address.
	at := net.JoinHostPort("127.0.0.1", strconv.Itoa(l.Port))
	m := newNetMember(t, network.RoleAdmin)
	roster, err := probeRoster(m.key)
	if err != nil {
		t.Fatal(err)
	}
	c := &NetworkClient{Addr: network.HubAddress(), Pin: l.Pin, Key: m.key, Hub: &HubWay{Addr: at, Door: l.Door}}
	defer c.Close()
	if _, err := c.PushRosters(ctx(t), RosterPush{Rosters: []network.SignedRoster{roster}, Claim: l.Token}); err != nil {
		t.Errorf("claiming it over UDP at %s: %v", at, err)
	}
	stop()
	if err := <-done; err != nil {
		t.Error(err)
	}

	off := t.TempDir()
	out2 := &wgLog{}
	run2, stop2 := context.WithCancel(t.Context())
	defer stop2()
	go func() {
		done <- Main(run2, []string{"-relay", "-network-listen", "127.0.0.1:0", "-wireguard-listen", "127.0.0.1:0",
			"-network-quic=false", "-dir", off}, off, writerFunc(func(b []byte) { out2.logf("%s", b) }))
	}()
	awaitHub(t, 10*time.Second, "its claim token", func() bool { return strings.Contains(out2.String(), "claim token") })
	if strings.Contains(out2.String(), "QUIC") || strings.Contains(out2.String(), "kakel-claim") {
		t.Errorf("with -network-quic=false:\n%s", out2)
	}
	if _, err := os.Stat(filepath.Join(off, DoorKeyFile)); err == nil {
		t.Error("a door key was made with QUIC off")
	}
	stop2()
	<-done
}

// A claim line that doesn't read names the field by its place and name,
// never its value: that may be a piece of the claim token or the door
// key, and the error goes to the Window Log.
func TestABadClaimLineKeepsItsSecretsOutOfTheError(t *testing.T) {
	door := base64.StdEncoding.EncodeToString(NewDoorKey())
	line := "kakel-claim udp=192.168.1.5:51820 port=51820 fingerprint=" + Fingerprint(bytes.Repeat([]byte{3}, 32)) + " door=" + door + " token=abcd-efgh"
	for _, c := range []struct{ bad, secret, says string }{
		{strings.Replace(line, "token=abcd-efgh", "token=abcd efgh", 1), "efgh", "field 7 of the claim line is not name=value"},
		{strings.Replace(line, "door="+door, "door="+door[:10]+"!", 1), door[:10], "field 5 of the claim line, door=, is not a door key"},
		{strings.Replace(line, "port=51820", "port=s3cr3t", 1), "s3cr3t", "field 3 of the claim line, port=, is no port"},
	} {
		_, err := ParseClaimLine(c.bad)
		if err == nil {
			t.Errorf("%q was read", c.bad)
			continue
		}
		if strings.Contains(err.Error(), c.secret) || !strings.Contains(err.Error(), c.says) {
			t.Errorf("it says: %v", err)
		}
	}
}

// The laptop is carried from home, and Robin clicks Open Window on the
// desktop at once, before or just after kakel notices the move: the stream
// is asked for on the connection to the hub's address at home, which the
// move then gives up for one at its public name. It is asked for again
// over that one, so the first Open Window after a move opens the window,
// and doesn't say it couldn't connect (#509, item 6).
func TestAJoinAsTheLaptopMovesGoesOnOverTheNewWay(t *testing.T) {
	for _, noticed := range []bool{true, false} {
		n := newHubNet(t)
		far(t, n.quic(n.desktop.key), echoHub)
		home, name := newUDPWay(t, n.bound), newUDPWay(t, n.bound)
		name.quiet(true)
		pool := &HubPool{}
		laptop := n.over(home.name, n.laptop.key, pool)
		laptop.Hub.Addrs = []string{name.name}
		far(t, laptop, echoHub)
		link(t, pool, laneTyping)

		// Carried to the office, where only the public name answers.
		home.quiet(true)
		name.quiet(false)
		if noticed {
			pool.Moved()
		} else {
			time.AfterFunc(300*time.Millisecond, pool.Moved)
		}
		in, cancel := context.WithTimeout(ctx(t), 15*time.Second)
		began := time.Now()
		s, err := laptop.Join(in, n.desktop.dev.ID)
		cancel()
		if err != nil {
			t.Fatalf("the move noticed %v: the first stream to the desktop after it failed after %v: %v", noticed, time.Since(began).Round(time.Millisecond), err)
		}
		t.Cleanup(func() { _ = s.Close() })
		stillEchoes(t, s)
	}
}
