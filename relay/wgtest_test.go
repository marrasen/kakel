//go:build !js

package relay

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net"
	"net/netip"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/marrasen/kakel/e2e/wgphone"
	"github.com/marrasen/kakel/network"
)

// testConfig is the code of a test peer with the key priv at addr, for
// the relay of n.
func (n *wgNet) testConfig(priv [32]byte, addr netip.Addr) string {
	return fmt.Sprintf(`[Interface]
PrivateKey = %s
Address = %s/32
MTU = 1280

[Peer]
PublicKey = %s
Endpoint = %s
AllowedIPs = %s
`, base64.StdEncoding.EncodeToString(priv[:]), addr, base64.StdEncoding.EncodeToString(n.key[:]), n.bound, network.ServicesRange)
}

// testPage fetches the relay's test page through ph.
func testPage(ph *wgphone.Phone) error {
	resp, err := ph.HTTP(3 * time.Second).Get("http://10.98.99.1/")
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	b, _ := io.ReadAll(resp.Body)
	if string(b) != WGTestPage {
		return fmt.Errorf("the test page said %s %q", resp.Status, b)
	}
	return nil
}

// peerHeld reports whether the relay's WireGuard holds a peer with key.
func peerHeld(t *testing.T, s *NetworkServer, key [32]byte) bool {
	t.Helper()
	got, err := s.wireGuard().dev.IpcGet()
	if err != nil {
		t.Fatal(err)
	}
	return strings.Contains(got, "public_key="+hex.EncodeToString(key[:]))
}

// A wgtest peer reaches the relay's test page and nothing else, and
// roster versions while it lives, one after a failed set among them,
// leave it up.
func TestWGTestPeer(t *testing.T) {
	n := newWGNet(t)
	pixel := newTestPhone(t, "10.98.98.2")
	n.push(func(r *network.Roster) {
		n.ownWG(n.key[:])(r)
		r.Phones = []network.Phone{pixel.entry()}
	})
	priv, pub := wgKey(t)
	got, err := n.client(n.laptop.key).WGTest(ctx(t), pub[:])
	if err != nil {
		t.Fatal(err)
	}
	if !wgTestRange.Contains(got.Addr) {
		t.Fatalf("a test address %s", got.Addr)
	}
	if left := time.Until(time.Unix(got.Expires, 0)); left < 55*time.Second || left > 61*time.Second {
		t.Fatalf("the test peer lives %v", left)
	}
	n.logs.await(t, time.Second, "a test peer at "+got.Addr.String())
	ph, err := wgphone.Up(n.testConfig(priv, got.Addr))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(ph.Close)
	if err := testPage(ph); err != nil {
		t.Fatal(err)
	}

	// Not a mapped address, and not another port of the relay's own,
	// though the relay answers the phones' there.
	before := n.requests.Load()
	for _, to := range []string{"10.98.99.2:3773", "10.98.99.1:443", "10.98.99.1:53"} {
		refused(t, func() (net.Conn, error) { return ph.Dial("tcp", to, 5*time.Second) })
	}
	if n.requests.Load() != before {
		t.Fatal("a test peer's connection reached the phones' callback")
	}
	n.logs.await(t, time.Second, "a test peer reaches only 10.98.99.1:80")

	// A roster version that adds a phone leaves it up.
	other := newTestPhone(t, "10.98.98.3")
	n.push(func(r *network.Roster) { r.Phones = append(r.Phones, other.entry()) })
	if err := testPage(ph); err != nil {
		t.Fatalf("after a roster version: %v", err)
	}
	// So does one after a failed set, which sets every peer again.
	s, _ := n.running()
	setIpc := func(f func(string) error) {
		s.wg.mu.Lock()
		s.wg.ipcSet = f
		s.wg.mu.Unlock()
	}
	works := s.wg.dev.IpcSet
	setIpc(func(string) error { return errors.New("broken on purpose") })
	n.push(func(r *network.Roster) { r.Phones = r.Phones[:1] })
	setIpc(works)
	n.push(func(*network.Roster) {})
	if err := testPage(ph); err != nil {
		t.Fatalf("after every peer was set again: %v", err)
	}
	echoes(t, n.up(pixel))
	if !peerHeld(t, s, pub) || peerHeld(t, s, other.pub) {
		t.Fatal("after the set again, the test peer is gone or the removed phone is back")
	}
}

// wgtest is for admin kakels, with a key of the test's own.
func TestWGTestRefused(t *testing.T) {
	n := newWGNet(t)
	pixel := newTestPhone(t, "10.98.98.2")
	n.push(func(r *network.Roster) {
		n.ownWG(n.key[:])(r)
		r.Phones = []network.Phone{pixel.entry()}
	})
	_, pub := wgKey(t)
	if _, err := n.client(n.server.key).WGTest(ctx(t), pub[:]); err == nil {
		t.Error("a server kakel added a test peer")
	}
	laptop := n.client(n.laptop.key)
	for what, key := range map[string][]byte{"a phone's": pixel.pub[:], "the relay's own": n.key[:], "a short": pub[:8]} {
		if _, err := laptop.WGTest(ctx(t), key); err == nil {
			t.Errorf("%s key was taken", what)
		}
	}
	if _, err := laptop.WGTest(ctx(t), pub[:]); err != nil {
		t.Fatal(err)
	}
	if _, err := laptop.WGTest(ctx(t), pub[:]); err == nil {
		t.Error("one key was taken twice")
	}
	// One kakel holds wgTestsBy at once; another has its own.
	for range wgTestsBy - 1 {
		_, k := wgKey(t)
		if _, err := laptop.WGTest(ctx(t), k[:]); err != nil {
			t.Fatal(err)
		}
	}
	_, k := wgKey(t)
	if _, err := laptop.WGTest(ctx(t), k[:]); err == nil || !strings.Contains(err.Error(), "too many") {
		t.Errorf("test %d of one kakel: %v", wgTestsBy+1, err)
	}
	if _, err := n.client(n.desktop.key).WGTest(ctx(t), k[:]); err != nil {
		t.Errorf("another admin: %v", err)
	}
	// Every refusal is logged, with the kakel's ID prefix and its
	// reason, never the key.
	who := network.IDPrefix(n.laptop.dev.ID) + "…"
	for _, why := range []string{"not an admin kakel", "a phone's", "the relay's own WireGuard key", "a key of 8 bytes",
		"a test peer already", "too many"} {
		by := who
		if why == "not an admin kakel" {
			by = network.IDPrefix(n.server.dev.ID) + "…"
		}
		n.logs.await(t, time.Second, "refused "+by+"'s test", why)
	}
	log := n.logs.String()
	for _, key := range [][]byte{pixel.pub[:], n.key[:], pub[:], k[:]} {
		if strings.Contains(log, base64.StdEncoding.EncodeToString(key)) || strings.Contains(log, hex.EncodeToString(key)) {
			t.Errorf("the log names a key:\n%s", log)
		}
	}
}

// A failed add or remove of a test peer has every peer set again soon:
// a test peer the device took though the set failed, and one whose
// remove failed, are gone then, not at the next roster.
func TestWGTestFailedSetRetries(t *testing.T) {
	n := newWGNet(t)
	n.push(n.ownWG(n.key[:]))
	s, _ := n.running()
	works := s.wg.dev.IpcSet
	// fails is how many sets fail after the device took them, and
	// refuses how many fail before.
	var fails, refuses atomic.Int32
	s.wg.mu.Lock()
	s.wg.testLife = time.Second
	s.wg.retryAfter = 500 * time.Millisecond
	s.wg.ipcSet = func(set string) error {
		if refuses.Load() > 0 {
			refuses.Add(-1)
			return errors.New("broken on purpose")
		}
		err := works(set)
		if err == nil && fails.Load() > 0 {
			fails.Add(-1)
			return errors.New("broken on purpose")
		}
		return err
	}
	s.wg.mu.Unlock()
	laptop := n.client(n.laptop.key)

	// The add fails: the device holds the peer, the relay doesn't.
	fails.Store(1)
	_, added := wgKey(t)
	if _, err := laptop.WGTest(ctx(t), added[:]); err == nil {
		t.Fatal("a failed add was taken")
	}
	if !peerHeld(t, s, added) {
		t.Fatal("the device does not hold the peer whose add failed")
	}
	waitFor(t, func() bool { return !peerHeld(t, s, added) })
	n.logs.await(t, time.Second, "serves", "after a failed set")

	// The remove fails at the end of its life.
	_, ends := wgKey(t)
	if _, err := laptop.WGTest(ctx(t), ends[:]); err != nil {
		t.Fatal(err)
	}
	refuses.Store(1)
	n.logs.await(t, 3*time.Second, "remove the test peer", "broken on purpose")
	waitFor(t, func() bool { return !peerHeld(t, s, ends) })
	waitFor(t, func() bool {
		s.wg.mu.Lock()
		defer s.wg.mu.Unlock()
		return !s.wg.unsure && !s.wg.retrying
	})
}

// A test peer is gone when its time is up: its key gets no handshake,
// and the next one takes its address.
func TestWGTestPeerGoes(t *testing.T) {
	n := newWGNet(t)
	n.push(n.ownWG(n.key[:]))
	s, _ := n.running()
	s.wg.mu.Lock()
	s.wg.testLife = time.Second
	s.wg.mu.Unlock()
	priv, pub := wgKey(t)
	got, err := n.client(n.laptop.key).WGTest(ctx(t), pub[:])
	if err != nil {
		t.Fatal(err)
	}
	ph, err := wgphone.Up(n.testConfig(priv, got.Addr))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(ph.Close)
	if err := testPage(ph); err != nil {
		t.Fatal(err)
	}
	waitFor(t, func() bool { return !peerHeld(t, s, pub) })
	if err := testPage(ph); err == nil {
		t.Fatal("the test page answered after the peer went")
	}
	_, pub2 := wgKey(t)
	again, err := n.client(n.laptop.key).WGTest(ctx(t), pub2[:])
	if err != nil || again.Addr != got.Addr {
		t.Fatalf("the next test: %v at %s, want %s again", err, again.Addr, got.Addr)
	}
}

// probeNet is a prober relay and a target relay, each running WireGuard,
// the prober's roster listing the target's WireGuard.
type probeNet struct {
	prober, target *wgNet
	ep             string
}

func newProbeNet(t *testing.T) *probeNet {
	p := &probeNet{prober: newWGNet(t), target: newWGNet(t)}
	p.target.push(p.target.ownWG(p.target.key[:]))
	tr, _ := p.target.running()
	p.ep = p.target.bound.String()
	p.prober.push(func(r *network.Roster) {
		p.prober.ownWG(p.prober.key[:])(r)
		r.Relays = append(r.Relays, network.Relay{Address: p.target.addr, Pin: tr.Pin(),
			WireGuard: &network.RelayWG{Key: p.target.key[:], Port: int(p.target.bound.Port())}})
	})
	// The target is on loopback, which a probe never dials but here.
	pr, _ := p.prober.running()
	pr.probes.allow = p.target.bound
	return p
}

// ask makes a probe key, sets it up on the target, and returns what
// wgprobe takes for it.
func (p *probeNet) ask(t *testing.T) (WGProbeAsk, [32]byte) {
	t.Helper()
	priv, pub := wgKey(t)
	got, err := p.target.client(p.target.laptop.key).WGTest(ctx(t), pub[:])
	if err != nil {
		t.Fatal(err)
	}
	return WGProbeAsk{Endpoint: p.ep, Key: p.target.key[:], Private: priv[:], Addr: got.Addr}, pub
}

// otherRelay is a roster entry for a relay with a WireGuard of its own,
// named by host.
func otherRelay(t *testing.T, host string, port int) (network.Relay, []byte) {
	_, k := wgKey(t)
	pin := make([]byte, 32)
	_, _ = rand.Read(pin)
	return network.Relay{Address: fmt.Sprintf("relay-%x.example:7443", pin[:4]), Pin: pin,
		WireGuard: &network.RelayWG{Key: k[:], Port: port, Host: host}}, k[:]
}

// wgprobe from one relay reaches another's test page, and reports the
// time; it refuses an endpoint the roster doesn't hold, and one that
// resolves to an address that isn't public or is the prober's own; a
// seventh in a minute is refused.
func TestWGProbe(t *testing.T) {
	p := newProbeNet(t)
	laptop := p.prober.client(p.prober.laptop.key)
	ask, pub := p.ask(t)
	res, err := laptop.WGProbe(ctx(t), ask)
	if err != nil {
		t.Fatal(err)
	}
	if !res.OK || res.Error != "" || res.MS < 0 || res.MS > 5000 {
		t.Fatalf("the probe: %+v", res)
	}
	t.Logf("the probe answered in %d ms", res.MS)
	p.prober.logs.await(t, time.Second, "probe of relay", "answered in")
	// The probe's device is closed, so its key is thrown away; the
	// target still holds its test peer until its time is up.
	tr, _ := p.target.running()
	if !peerHeld(t, tr, pub) {
		t.Fatal("the target let the probe's test peer go early")
	}

	// Entries the prober's roster holds, but at addresses it must not
	// dial.
	private, privateKey := otherRelay(t, "192.168.1.10", 51820)
	named, namedKey := otherRelay(t, "home.example", 5432)
	rebound, reboundKey := otherRelay(t, "rebound.example", 5432)
	own, ownKey := otherRelay(t, "203.0.113.9", 51820)
	p.prober.push(func(r *network.Roster) { r.Relays = append(r.Relays, private, named, rebound, own) })
	old := network.LookupHost
	t.Cleanup(func() { network.LookupHost = old })
	network.LookupHost = func(_ context.Context, host string) ([]netip.Addr, error) {
		switch host {
		case "home.example":
			return []netip.Addr{netip.MustParseAddr("10.1.2.3")}, nil
		case "rebound.example":
			// One public address, one not: the probe would follow either.
			return []netip.Addr{netip.MustParseAddr("198.51.100.7"), netip.MustParseAddr("127.0.0.1")}, nil
		}
		return nil, errors.New("no such host")
	}
	pr, _ := p.prober.running()
	pr.probes.own = func() []netip.Addr { return []netip.Addr{netip.MustParseAddr("203.0.113.9")} }

	cases := []struct {
		what, ep string
		key      []byte
		want     string
	}{
		{"an endpoint no roster relay has", "127.0.0.1:1", p.target.key[:], "no relay in the roster"},
		{"a private address", "192.168.1.10:51820", privateKey, "not a public address"},
		{"a name resolving to a private address", "home.example:5432", namedKey, "10.1.2.3, which is not a public"},
		{"a name resolving to loopback among others", "rebound.example:5432", reboundKey, "127.0.0.1, which is not a public"},
	}
	for _, c := range cases {
		a := ask
		a.Endpoint, a.Key = c.ep, c.key
		if _, err := laptop.WGProbe(ctx(t), a); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: %v, want %q", c.what, err, c.want)
		}
	}
	// The sixth this minute: the prober's own address.
	a := ask
	a.Endpoint, a.Key = "203.0.113.9:51820", ownKey
	if _, err := laptop.WGProbe(ctx(t), a); err == nil || !strings.Contains(err.Error(), "this relay's own address") {
		t.Errorf("the prober's own address: %v", err)
	}
	if log := p.prober.logs.String(); strings.Contains(log, "home.example") || strings.Contains(log, "rebound.example") {
		t.Errorf("the log names a host:\n%s", log)
	}
	// The seventh in a minute.
	if _, err := laptop.WGProbe(ctx(t), ask); err == nil || !strings.Contains(err.Error(), "probes a minute") {
		t.Errorf("the seventh probe in a minute: %v", err)
	}
	p.prober.logs.await(t, time.Second, "refused "+network.IDPrefix(p.prober.laptop.dev.ID)+"…'s probe", "probes a minute")
	// Server kakels don't probe.
	if _, err := p.prober.client(p.prober.server.key).WGProbe(ctx(t), ask); err == nil {
		t.Error("a server kakel probed")
	}
}

// The relay's own roster entry names its public address, which a cloud
// host maps to it from outside and no interface holds: a probe there is
// refused as this relay's own. A request that isn't what wgprobe takes
// is refused and logged too.
func TestWGProbeOwnHosts(t *testing.T) {
	p := newProbeNet(t)
	mapped, mappedKey := otherRelay(t, "198.51.100.20", 51820)
	named, namedKey := otherRelay(t, "203.0.113.30", 51820)
	p.prober.pushBy(p.prober.code.AdminKey(), func(r *network.Roster) {
		r.Relays[0].Address = "relay.cloud.example:7443"
		r.Relays[0].WireGuard.Host = "198.51.100.20"
		r.Relays = append(r.Relays, mapped, named)
	})
	old := network.LookupHost
	t.Cleanup(func() { network.LookupHost = old })
	network.LookupHost = func(_ context.Context, host string) ([]netip.Addr, error) {
		if host == "relay.cloud.example" {
			return []netip.Addr{netip.MustParseAddr("203.0.113.30")}, nil
		}
		return nil, errors.New("no such host")
	}
	pr, _ := p.prober.running()
	pr.probes.own = func() []netip.Addr { return []netip.Addr{netip.MustParseAddr("192.0.2.1")} }
	laptop := p.prober.client(p.prober.laptop.key)
	ask, _ := p.ask(t)
	for what, c := range map[string]struct {
		ep  string
		key []byte
	}{
		"its WireGuard host": {"198.51.100.20:51820", mappedKey},
		"its Address's host": {"203.0.113.30:51820", namedKey},
	} {
		a := ask
		a.Endpoint, a.Key = c.ep, c.key
		if _, err := laptop.WGProbe(ctx(t), a); err == nil || !strings.Contains(err.Error(), "this relay's own address") {
			t.Errorf("%s: %v", what, err)
		}
	}
	bad := ask
	bad.Private = bad.Private[:8]
	if _, err := laptop.WGProbe(ctx(t), bad); err == nil {
		t.Error("a short private key was taken")
	}
	p.prober.logs.await(t, time.Second, "refused "+network.IDPrefix(p.prober.laptop.dev.ID)+"…'s probe", "a private key of 8 bytes")
	if log := p.prober.logs.String(); strings.Contains(log, base64.StdEncoding.EncodeToString(ask.Private)) ||
		strings.Contains(log, hex.EncodeToString(ask.Private)) || strings.Contains(log, hex.EncodeToString(bad.Private)) {
		t.Errorf("the log names the probe's key:\n%s", log)
	}
}

// A probe stops at 5 s, and a second one from the same kakel while it
// runs is refused; the prober's own loopback is refused.
func TestWGProbeStops(t *testing.T) {
	p := newProbeNet(t)
	// An endpoint that never answers: a UDP socket that reads nothing.
	quiet, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = quiet.Close() }()
	silent, silentKey := otherRelay(t, "127.0.0.1", quiet.LocalAddr().(*net.UDPAddr).Port)
	loop, loopKey := otherRelay(t, "127.0.0.1", 5432)
	cgnat, cgnatKey := otherRelay(t, "100.101.102.103", 51820)
	p.prober.push(func(r *network.Roster) { r.Relays = append(r.Relays, silent, loop, cgnat) })
	pr, _ := p.prober.running()
	pr.probes.allow = quiet.LocalAddr().(*net.UDPAddr).AddrPort()

	desktop := p.prober.client(p.prober.desktop.key)
	ask, _ := p.ask(t)
	ask.Endpoint, ask.Key = quiet.LocalAddr().String(), silentKey
	type result struct {
		res  WGProbeResult
		err  error
		took time.Duration
	}
	done := make(chan result, 1)
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		start := time.Now()
		res, err := desktop.WGProbe(context.Background(), ask)
		done <- result{res, err, time.Since(start)}
	}()
	waitFor(t, func() bool {
		pr.probes.mu.Lock()
		defer pr.probes.mu.Unlock()
		return pr.probes.running == 1
	})
	if _, err := desktop.WGProbe(ctx(t), ask); err == nil || !strings.Contains(err.Error(), "runs already") {
		t.Errorf("a second probe while one runs: %v", err)
	}
	p.prober.logs.await(t, time.Second, "refused "+network.IDPrefix(p.prober.desktop.dev.ID)+"…'s probe", "runs already")
	// Another kakel's probe isn't held up by it.
	a := ask
	a.Endpoint, a.Key = "127.0.0.1:5432", loopKey
	if _, err := p.prober.client(p.prober.laptop.key).WGProbe(ctx(t), a); err == nil || !strings.Contains(err.Error(), "not a public address") {
		t.Errorf("the prober's own loopback: %v", err)
	}
	a.Endpoint, a.Key = "100.101.102.103:51820", cgnatKey
	if _, err := p.prober.client(p.prober.laptop.key).WGProbe(ctx(t), a); err == nil || !strings.Contains(err.Error(), "not a public address") {
		t.Errorf("a Tailscale address: %v", err)
	}
	r := <-done
	wg.Wait()
	if r.err != nil || r.res.OK || r.res.Error == "" {
		t.Fatalf("a probe of a quiet endpoint: %+v, %v", r.res, r.err)
	}
	if r.took < wgProbeWithin-500*time.Millisecond || r.took > wgProbeWithin+2*time.Second {
		t.Fatalf("the probe stopped after %v, want %v", r.took, wgProbeWithin)
	}
	t.Logf("stopped after %v: %s", r.took.Round(time.Millisecond), r.res.Error)
}

// EventPhones reaches admin control sockets that said phones=1, and
// no others: at a phone's first handshake, with the phone's line.
func TestWGEventPhones(t *testing.T) {
	n := newWGNet(t)
	pixel := newTestPhone(t, "10.98.98.2")
	n.push(func(r *network.Roster) {
		n.ownWG(n.key[:])(r)
		r.Phones = []network.Phone{pixel.entry()}
	})
	open := func(m netMember, phones bool) *NetControl {
		c := n.client(m.key)
		c.Phones = phones
		ctl, err := c.Control(ctx(t))
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = ctl.Close() })
		return ctl
	}
	type got struct {
		phones [][]PhoneStatus
	}
	read := func(ctl *NetControl, out *got, mu *sync.Mutex) {
		for {
			e, err := ctl.Next(context.Background())
			if err != nil {
				return
			}
			if e.Event == EventPhones {
				mu.Lock()
				out.phones = append(out.phones, e.Phones)
				mu.Unlock()
			}
		}
	}
	var mu sync.Mutex
	var admin, plain, server got
	go read(open(n.laptop, true), &admin, &mu)
	go read(open(n.desktop, false), &plain, &mu)
	go read(open(n.server, true), &server, &mu)

	ph := n.up(pixel)
	if err := ph.AwaitHandshake(2 * time.Second); err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	var line PhoneStatus
	waitFor(t, func() bool {
		mu.Lock()
		defer mu.Unlock()
		for _, st := range admin.phones {
			for _, l := range st {
				if l.ID == pixel.id && l.Handshake > 0 {
					line = l
					return true
				}
			}
		}
		return false
	})
	t.Logf("EventPhones %v after the handshake: %+v", time.Since(start).Round(time.Millisecond), line)
	if line.Endpoint == "" || line.Rx == 0 || line.Tx == 0 {
		t.Errorf("pixel's line: %+v", line)
	}
	if h := time.Unix(line.Handshake, 0); time.Since(h) > 10*time.Second {
		t.Errorf("handshake at %v", h)
	}
	time.Sleep(wgWatchEvery + 500*time.Millisecond)
	mu.Lock()
	defer mu.Unlock()
	if len(plain.phones) != 0 || len(server.phones) != 0 {
		t.Errorf("EventPhones reached a socket without phones=1 (%d) or a server's (%d)", len(plain.phones), len(server.phones))
	}
}

// The relay's stack runs with the limits named in wgstack.go.
func TestWGRelayLimits(t *testing.T) {
	n := newWGNet(t)
	s, _ := n.running()
	cfg := s.wireGuard().stack.cfg
	if cfg.MaxConns != WGMaxConns || cfg.SharedBuffer != WGSharedBuffer || cfg.ConnBuffer != WGConnBuffer ||
		cfg.PhoneConns != WGPhoneConns || cfg.PhoneBigConns != WGPhoneBigConns || cfg.PhoneRate != WGPhoneRate || cfg.PhoneBurst != WGPhoneBurst || cfg.DNSRate != WGDNSRate {
		t.Fatalf("the relay's stack runs with %+v", cfg)
	}
}

// A phone holding 64 connections has its 65th reset, and the log says
// so once; opening faster than the rate is reset too.
func TestWGPhoneLimits(t *testing.T) {
	n := newWGNet(t)
	pixel := newTestPhone(t, "10.98.98.2")
	n.push(func(r *network.Roster) {
		n.ownWG(n.key[:])(r)
		r.Phones = []network.Phone{pixel.entry()}
	})
	ph := n.up(pixel)
	var conns []net.Conn
	defer func() {
		for _, c := range conns {
			_ = c.Close()
		}
	}()
	dial := func(to string) (net.Conn, error) { return ph.Dial("tcp", to, 5*time.Second) }
	for len(conns) < WGPhoneConns {
		// Within the rate: the burst, then a pause for the bucket.
		if len(conns) > 0 && len(conns)%(WGPhoneBurst/2) == 0 {
			time.Sleep(time.Second)
		}
		c, err := dial("10.98.99.2:3773")
		if err != nil {
			t.Fatalf("connection %d: %v", len(conns)+1, err)
		}
		conns = append(conns, c)
	}
	for _, c := range conns {
		stillEchoes(t, c)
	}
	time.Sleep(time.Second)
	refused(t, func() (net.Conn, error) { return dial("10.98.99.2:3773") })
	n.logs.await(t, time.Second, "holds 64 connections, its limit")
	for _, c := range conns {
		_ = c.Close()
	}
	conns = nil
	s, _ := n.running()
	waitFor(t, func() bool { return s.wireGuard().stack.Live() == 0 })

	// The rate: the bucket is full again after WGPhoneBurst/WGPhoneRate
	// seconds; then twice the burst at once overruns it.
	time.Sleep(time.Duration(WGPhoneBurst/WGPhoneRate+1) * time.Second)
	reset := 0
	for range 2 * WGPhoneBurst {
		c, err := dial("10.98.99.3:3773")
		if err != nil {
			reset++
			continue
		}
		_ = c.Close()
	}
	if reset == 0 {
		t.Fatalf("%d connections at once, none reset", 2*WGPhoneBurst)
	}
	n.logs.await(t, time.Second, "more than 20 connections a second")
}
