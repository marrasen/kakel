//go:build !js

package relay

import (
	"bufio"
	"crypto/ed25519"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/marrasen/kakel/e2e/wgphone"
	"github.com/marrasen/kakel/internal/testport"
	"github.com/marrasen/kakel/network"
)

// wgNet is a test network whose relay runs WireGuard, with the roster
// versions pushed so far.
type wgNet struct {
	*testNet
	logs *wgLog
	// bound is where its WireGuard listens; key is its public key.
	bound netip.AddrPort
	key   [32]byte
	cur   *network.Roster
	// door, when not nil, has it run QUIC too (hub_test.go).
	door []byte
	// requests counts the phones' TCP connections the relay was asked
	// about; open holds the relay's side of each one accepted.
	requests atomic.Int32
	mu       sync.Mutex
	open     []net.Conn
}

// wgLog keeps what the relay logged.
type wgLog struct {
	mu    sync.Mutex
	lines []string
}

func (l *wgLog) logf(format string, args ...any) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.lines = append(l.lines, fmt.Sprintf(format, args...))
}

func (l *wgLog) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return strings.Join(l.lines, "\n")
}

// await waits up to within for a line holding all of words.
func (l *wgLog) await(t *testing.T, within time.Duration, words ...string) {
	t.Helper()
	for end := time.Now().Add(within); ; time.Sleep(20 * time.Millisecond) {
		for _, line := range strings.Split(l.String(), "\n") {
			ok := true
			for _, w := range words {
				ok = ok && strings.Contains(line, w)
			}
			if ok {
				return
			}
		}
		if time.Now().After(end) {
			t.Fatalf("no log line with %q in:\n%s", words, l.String())
		}
	}
}

// newWGNet starts a test network whose relay runs WireGuard on
// 127.0.0.1, with roster version 1 pushed. The relay answers every TCP
// connection a phone makes into the range with an echo.
func newWGNet(t *testing.T) *wgNet {
	t.Helper()
	if os.Geteuid() == 0 {
		t.Skip("the hub's WireGuard must run as a normal user: run the tests as one")
	}
	n := &wgNet{testNet: newTestNet(t), logs: &wgLog{}}
	n.withWireGuard(0)
	n.pushed()
	n.cur = n.r1
	return n
}

// withWireGuard starts WireGuard on the running relay, on port, or with 0
// on one the system hands out to nobody by itself: tests stop the relay and
// start it again on the port it had.
func (n *wgNet) withWireGuard(port int) {
	n.t.Helper()
	if port == 0 {
		port = testport.UDP(n.t)
	}
	s, _ := n.running()
	s.Log = n.logs.logf
	s.wgServe = n.echo
	start := s.StartWireGuard
	if n.door != nil {
		start = func(listen string) (netip.AddrPort, error) { return s.StartHub(listen, n.door) }
	}
	bound, err := start(fmt.Sprintf("127.0.0.1:%d", port))
	if err != nil {
		n.t.Fatal(err)
	}
	if bound.Addr() != netip.MustParseAddr("127.0.0.1") || bound.Port() == 0 {
		n.t.Fatalf("WireGuard bound %s", bound)
	}
	n.bound = bound
	n.key, _ = s.WireGuardKey()
}

// echo accepts a phone's connection and echoes what it sends.
func (n *wgNet) echo(req *WGRequest) {
	n.requests.Add(1)
	c, err := req.Accept()
	if err != nil {
		return
	}
	n.mu.Lock()
	n.open = append(n.open, c)
	n.mu.Unlock()
	go func() {
		defer func() { _ = c.Close() }()
		_, _ = io.Copy(c, c)
	}()
}

// push signs the version after the last pushed, edited by edit, and
// pushes it.
func (n *wgNet) push(edit func(*network.Roster)) { n.t.Helper(); n.pushBy(n.admin, edit) }

// pushBy is push signed with key: the recovery code's, for what an admin
// key alone can't change, as a relay's address.
func (n *wgNet) pushBy(key ed25519.PrivateKey, edit func(*network.Roster)) {
	n.t.Helper()
	v, r := n.next(n.cur, key, edit)
	if _, err := n.client(n.laptop.key).PushRosters(ctx(n.t), RosterPush{Base: n.cur.Version, Rosters: []network.SignedRoster{v}}); err != nil {
		n.t.Fatal(err)
	}
	n.cur = r
}

// ownWG gives the relay's roster entry the WireGuard key key.
func (n *wgNet) ownWG(key []byte) func(*network.Roster) {
	return func(r *network.Roster) {
		r.Relays[0].WireGuard = &network.RelayWG{Key: key, Port: int(n.bound.Port())}
	}
}

// testPhone is a phone of the test: its keys and address.
type testPhone struct {
	id         string
	priv, pub  [32]byte
	addr       netip.Addr
	configAddr netip.Addr
	// also is more for its code's AllowedIPs, as ", 10.98.100.1/32".
	also string
}

func newTestPhone(t *testing.T, addr string) testPhone {
	priv, pub := wgKey(t)
	a := netip.MustParseAddr(addr)
	return testPhone{id: network.NewID(), priv: priv, pub: pub, addr: a, configAddr: a}
}

func (p testPhone) entry() network.Phone {
	return network.Phone{ID: p.id, WireGuard: p.pub[:], Addr: p.addr}
}

// config is the phone's code for the relay, as the QR holds it.
func (n *wgNet) config(p testPhone) string {
	return fmt.Sprintf(`[Interface]
PrivateKey = %s
Address = %s/32
MTU = 1280

[Peer]
PublicKey = %s
Endpoint = %s
AllowedIPs = %s
PersistentKeepalive = 25
`, base64.StdEncoding.EncodeToString(p.priv[:]), p.configAddr, base64.StdEncoding.EncodeToString(n.key[:]), n.bound, network.ServicesRange+p.also)
}

// up turns the phone's tunnel on.
func (n *wgNet) up(p testPhone) *wgphone.Phone {
	n.t.Helper()
	ph, err := wgphone.Up(n.config(p))
	if err != nil {
		n.t.Fatal(err)
	}
	n.t.Cleanup(ph.Close)
	return ph
}

// handshakeRetried is long enough for a phone's second try at a
// handshake. WireGuard tries again 5 s after a first try that got no
// answer (REKEY_TIMEOUT), and up to a third of a second later than that.
const handshakeRetried = 10 * time.Second

// echoes dials 10.98.99.2:3773 through ph and checks the relay echoes.
func echoes(t *testing.T, ph *wgphone.Phone) net.Conn {
	t.Helper()
	c, err := ph.Dial("tcp", "10.98.99.2:3773", 5*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = c.Close() })
	stillEchoes(t, c)
	return c
}

// stillEchoes checks c's echo answers.
func stillEchoes(t *testing.T, c net.Conn) {
	t.Helper()
	_ = c.SetDeadline(time.Now().Add(5 * time.Second))
	if _, err := io.WriteString(c, "ping\n"); err != nil {
		t.Fatal(err)
	}
	line, err := bufio.NewReader(c).ReadString('\n')
	if err != nil || line != "ping\n" {
		t.Fatalf("echo: %q, %v", line, err)
	}
}

// The relay takes a phone's handshake only once the roster holds it, and
// within a second of the version that adds it.
func TestWGHandshakeFollowsTheRoster(t *testing.T) {
	n := newWGNet(t)
	n.logs.await(t, time.Second, "WireGuard serves no phones from its stored roster", "no roster")
	n.push(n.ownWG(n.key[:]))
	pixel := newTestPhone(t, "10.98.98.2")
	before := n.up(pixel)
	if err := before.AwaitHandshake(2 * time.Second); err == nil {
		t.Fatal("a phone not in the roster got a handshake")
	}
	before.Close()

	n.push(func(r *network.Roster) { r.Phones = []network.Phone{pixel.entry()} })
	start := time.Now()
	ph := n.up(pixel)
	if err := ph.AwaitHandshake(time.Second); err != nil {
		t.Fatalf("after the roster took the phone: %v", err)
	}
	t.Logf("handshake %v after the version", time.Since(start).Round(time.Millisecond))
	echoes(t, ph)
	n.logs.await(t, time.Second, "phone "+network.IDPrefix(pixel.id), "is a peer")
	n.logs.await(t, time.Second, "WireGuard serves 1 phone")
}

// A key the roster doesn't hold gets no answer at all: not to its
// handshake, not to anything else.
func TestWGStrangerGetsNoAnswer(t *testing.T) {
	n := newWGNet(t)
	pixel := newTestPhone(t, "10.98.98.2")
	n.push(func(r *network.Roster) {
		n.ownWG(n.key[:])(r)
		r.Phones = []network.Phone{pixel.entry()}
	})
	stranger := newTestPhone(t, "10.98.98.3")
	if err := n.up(stranger).AwaitHandshake(2 * time.Second); err == nil {
		t.Fatal("a key not in the roster got a handshake")
	}
	// Nor does a packet that isn't WireGuard's, or a handshake made up.
	c, err := net.DialUDP("udp", nil, net.UDPAddrFromAddrPort(n.bound))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = c.Close() }()
	for _, p := range [][]byte{[]byte("hello"), append([]byte{1, 0, 0, 0}, make([]byte, 144)...)} {
		if _, err := c.Write(p); err != nil {
			t.Fatal(err)
		}
	}
	_ = c.SetReadDeadline(time.Now().Add(time.Second))
	if k, err := c.Read(make([]byte, 2048)); err == nil {
		t.Fatalf("the hub answered a stranger %d bytes", k)
	}
	if n.requests.Load() != 0 {
		t.Fatal("a stranger's connection reached the hub")
	}
}

// A phone that sends from an address not its own in the roster gets
// nothing through: WireGuard drops the packet.
func TestWGWrongSourceDropped(t *testing.T) {
	n := newWGNet(t)
	pixel := newTestPhone(t, "10.98.98.2")
	n.push(func(r *network.Roster) {
		n.ownWG(n.key[:])(r)
		r.Phones = []network.Phone{pixel.entry()}
	})
	liar := pixel
	liar.configAddr = netip.MustParseAddr("10.98.98.9")
	ph := n.up(liar)
	if err := ph.AwaitHandshake(2 * time.Second); err != nil {
		t.Fatal(err)
	}
	if c, err := ph.Dial("tcp", "10.98.99.2:3773", 2*time.Second); err == nil {
		_ = c.Close()
		t.Fatal("a connection from the wrong address went through")
	}
	if n.requests.Load() != 0 {
		t.Fatal("a packet from the wrong address reached the stack")
	}
}

// A roster version without the phone closes its open connections within
// a second, and its handshakes are refused after.
func TestWGRemovedPhoneIsCut(t *testing.T) {
	n := newWGNet(t)
	pixel := newTestPhone(t, "10.98.98.2")
	n.push(func(r *network.Roster) {
		n.ownWG(n.key[:])(r)
		r.Phones = []network.Phone{pixel.entry()}
	})
	ph := n.up(pixel)
	if err := ph.AwaitHandshake(2 * time.Second); err != nil {
		t.Fatal(err)
	}
	echoes(t, ph)
	s, _ := n.running()
	if s.wg.stack.Live() != 1 {
		t.Fatalf("%d connections open, not 1", s.wg.stack.Live())
	}
	start := time.Now()
	n.push(func(r *network.Roster) { r.Phones = nil })
	n.mu.Lock()
	relaySide := n.open[0]
	n.mu.Unlock()
	_ = relaySide.SetReadDeadline(time.Now().Add(time.Second))
	if _, err := relaySide.Read(make([]byte, 1)); err == nil {
		t.Fatal("the hub's side of the connection still reads")
	}
	for s.wg.stack.Live() != 0 {
		if time.Since(start) > time.Second {
			t.Fatalf("%d connections still open a second after the version", s.wg.stack.Live())
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Logf("cut %v after the version", time.Since(start).Round(time.Millisecond))
	n.logs.await(t, time.Second, "phone "+network.IDPrefix(pixel.id), "a peer no more")
	again := n.up(pixel)
	ph.Close()
	if err := again.AwaitHandshake(2 * time.Second); err == nil {
		t.Fatal("a phone taken off the roster got a handshake")
	}
}

// timedOut reports whether err is a deadline's. The phone's own network
// stack has an error for it that is not os.ErrDeadlineExceeded.
func timedOut(err error) bool {
	var ne net.Error
	return errors.As(err, &ne) && ne.Timeout()
}

// A phone taken off the roster learns at once that its open connection
// ended: the reset gets out before its peer goes, though WireGuard is slow
// to take it. A peer that goes drops what is still queued for it, and the
// phone then waits on a connection that is gone.
func TestWGRemovedPhoneIsTold(t *testing.T) {
	n := newWGNet(t)
	pixel := newTestPhone(t, "10.98.98.2")
	n.push(func(r *network.Roster) {
		n.ownWG(n.key[:])(r)
		r.Phones = []network.Phone{pixel.entry()}
	})
	ph := n.up(pixel)
	if err := ph.AwaitHandshake(2 * time.Second); err != nil {
		t.Fatal(err)
	}
	c := echoes(t, ph)
	s, _ := n.running()
	slow := func() { time.Sleep(20 * time.Millisecond) }
	s.wg.stack.beforeRead.Store(&slow)
	n.push(func(r *network.Roster) { r.Phones = nil })
	_ = c.SetReadDeadline(time.Now().Add(3 * time.Second))
	if _, err := c.Read(make([]byte, 1)); err == nil || timedOut(err) {
		t.Fatalf("the phone's connection was still open 3 s after it was taken off: %v", err)
	}
}

// A roster version that adds another phone leaves the first phone's
// session and open connection up.
func TestWGOtherPhonesUntouched(t *testing.T) {
	n := newWGNet(t)
	pixel := newTestPhone(t, "10.98.98.2")
	n.push(func(r *network.Roster) {
		n.ownWG(n.key[:])(r)
		r.Phones = []network.Phone{pixel.entry()}
	})
	ph := n.up(pixel)
	if err := ph.AwaitHandshake(2 * time.Second); err != nil {
		t.Fatal(err)
	}
	c := echoes(t, ph)
	hs, _ := ph.Handshake()
	tablet := newTestPhone(t, "10.98.98.3")
	n.push(func(r *network.Roster) { r.Phones = append(r.Phones, tablet.entry()) })
	if err := n.up(tablet).AwaitHandshake(2 * time.Second); err != nil {
		t.Fatalf("the second phone: %v", err)
	}
	// And a change that isn't about phones at all.
	n.push(func(r *network.Roster) {
		r.PhoneAddrs = []network.PhoneAddr{{Addr: netip.MustParseAddrPort("10.98.99.2:3773"), Device: n.desktop.dev.ID,
			Port: "T3 Code", Via: [][]byte{n.key[:]}}}
	})
	stillEchoes(t, c)
	if again, _ := ph.Handshake(); !again.Equal(hs) {
		t.Errorf("the first phone's session was made again: %v, then %v", hs, again)
	}
	if s, _ := n.running(); s.wg.stack.Live() != 1 {
		t.Errorf("%d connections open, not 1", s.wg.stack.Live())
	}
}

// A relay whose own roster entry has no WireGuard key, or another key,
// serves no phones and says why. One it served drops them all.
func TestWGNotThisRelaysKey(t *testing.T) {
	n := newWGNet(t)
	pixel := newTestPhone(t, "10.98.98.2")
	n.push(func(r *network.Roster) { r.Phones = []network.Phone{pixel.entry()} })
	n.logs.await(t, time.Second, "WireGuard serves no phones", "no WireGuard key yet", "Add to the network")
	if err := n.up(pixel).AwaitHandshake(2 * time.Second); err == nil {
		t.Fatal("a hub without its key in the roster took a phone")
	}

	n.push(n.ownWG(n.key[:]))
	ph := n.up(pixel)
	if err := ph.AwaitHandshake(2 * time.Second); err != nil {
		t.Fatal(err)
	}
	echoes(t, ph)

	_, other := wgKey(t)
	n.push(n.ownWG(other[:]))
	n.logs.await(t, time.Second, "WireGuard serves no phones", base64.StdEncoding.EncodeToString(other[:]),
		"This hub's WireGuard key changed")
	if s, _ := n.running(); s.wg.stack.Live() != 0 {
		t.Fatal("the phone's connection outlived the hub's key in the roster")
	}
	ph.Close()
	if err := n.up(pixel).AwaitHandshake(2 * time.Second); err == nil {
		t.Fatal("a hub whose roster entry names another key took a phone")
	}
}

// Started again on the same -dir, the relay keeps its key, takes its
// phones from the roster it stored and says so, and the same config
// handshakes. Its log holds no payload and no DNS name.
func TestWGRestartKeepsPhones(t *testing.T) {
	n := newWGNet(t)
	pixel := newTestPhone(t, "10.98.98.2")
	const name = "t3.desktop.kakel"
	n.push(func(r *network.Roster) {
		n.ownWG(n.key[:])(r)
		r.Phones = []network.Phone{pixel.entry()}
		r.PhoneNames = true
		r.PhoneAddrs = []network.PhoneAddr{{Addr: netip.MustParseAddrPort("10.98.99.2:3773"), Device: n.desktop.dev.ID,
			Port: "T3 Code", Name: name, Via: [][]byte{n.key[:]}}}
	})
	key, port := n.key, int(n.bound.Port())
	ph := n.up(pixel)
	if err := ph.AwaitHandshake(2 * time.Second); err != nil {
		t.Fatal(err)
	}
	const payload = "payload-3f9c7a"
	c := echoes(t, ph)
	_, _ = io.WriteString(c, payload+"\n")
	ph.Close()

	n.restart()
	n.withWireGuard(port)
	n.logs.await(t, time.Second, "WireGuard serves 1 phone from its stored roster")
	if n.key != key {
		t.Fatal("the hub's WireGuard key changed when it started again")
	}
	again := n.up(pixel)
	if err := again.AwaitHandshake(2 * time.Second); err != nil {
		t.Fatalf("the same config after a restart: %v", err)
	}
	echoes(t, again)

	b, err := os.ReadFile(filepath.Join(n.dir, WireGuardKeyFile))
	if err != nil {
		t.Fatal(err)
	}
	// Windows keeps no mode bits: the file's ACL is the folder's.
	if fi, _ := os.Stat(filepath.Join(n.dir, WireGuardKeyFile)); runtime.GOOS != "windows" && fi.Mode().Perm() != 0o600 {
		t.Errorf("%s is %v, not 0600", WireGuardKeyFile, fi.Mode().Perm())
	}
	logged := n.logs.String()
	for _, secret := range []string{payload, "ping", name, strings.TrimSpace(string(b))} {
		if strings.Contains(logged, secret) {
			t.Errorf("the log holds %q:\n%s", secret, logged)
		}
	}
	t.Logf("the hub logged:\n%s", logged)
}

// The wireguard door answers the key and port to admin kakels only.
func TestWGDoor(t *testing.T) {
	n := newWGNet(t)
	info, err := n.client(n.laptop.key).WireGuard(ctx(t))
	if err != nil {
		t.Fatal(err)
	}
	if string(info.Key) != string(n.key[:]) || info.Port != int(n.bound.Port()) {
		t.Fatalf("the door said %x:%d, not %x:%d", info.Key, info.Port, n.key, n.bound.Port())
	}
	if _, err := n.client(n.server.key).WireGuard(ctx(t)); err == nil {
		t.Error("a server kakel got the WireGuard key")
	}

	plain := newTestNet(t)
	plain.pushed()
	if _, err := plain.client(plain.laptop.key).WireGuard(ctx(t)); err == nil || !strings.Contains(err.Error(), "-wireguard-listen") {
		t.Errorf("a hub without WireGuard: %v", err)
	}
}

// A key file that holds no key is not written over: the phones' codes
// name the key it held.
func TestWGKeyFileKept(t *testing.T) {
	path := filepath.Join(t.TempDir(), WireGuardKeyFile)
	if err := os.WriteFile(path, []byte("not a key\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, _, err := wireGuardKey(path, t.Logf); err == nil {
		t.Fatal("a garbled key file was taken")
	}
	if b, _ := os.ReadFile(path); string(b) != "not a key\n" {
		t.Fatal("a garbled key file was written over")
	}
}

// An existing key file others may read is logged; one kept 0600 is not.
func TestWGKeyFileMode(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows keeps no mode bits")
	}
	path := filepath.Join(t.TempDir(), WireGuardKeyFile)
	if _, _, err := wireGuardKey(path, t.Logf); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		mode os.FileMode
		warn bool
	}{{0o600, false}, {0o644, true}, {0o640, true}} {
		if err := os.Chmod(path, c.mode); err != nil {
			t.Fatal(err)
		}
		logs := &wgLog{}
		if _, _, err := wireGuardKey(path, logs.logf); err != nil {
			t.Fatal(err)
		}
		if got := strings.Contains(logs.String(), "may be read by others"); got != c.warn {
			t.Errorf("mode %04o: warned %v, want %v: %q", c.mode, got, c.warn, logs.String())
		}
	}
}

// wireguard-go's errors are logged once a minute per kind.
func TestWGErrorsRateLimited(t *testing.T) {
	logs := &wgLog{}
	l := &wgErrLog{logf: logs.logf, last: map[string]time.Time{}}
	for i := range 100 {
		l.errorf("%v - Failed to send data packets: %v", "peer(abc)", i)
		l.errorf("Failed to read packet from TUN device: %v", i)
	}
	if n := strings.Count(logs.String(), "\n") + 1; n != 2 {
		t.Fatalf("%d lines, want 2:\n%s", n, logs.String())
	}
	l.mu.Lock()
	for f := range l.last {
		l.last[f] = time.Now().Add(-wgErrEvery)
	}
	l.mu.Unlock()
	l.errorf("%v - Failed to send data packets: %v", "peer(abc)", 100)
	if n := strings.Count(logs.String(), "\n") + 1; n != 3 {
		t.Fatalf("a minute on, %d lines, want 3:\n%s", n, logs.String())
	}
}

// One named address listens there only: the same port stays free on
// IPv6.
func TestWGListenNamedAddressOnly(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("the hub's WireGuard must run as a normal user: run the tests as one")
	}
	if c, err := net.ListenUDP("udp6", &net.UDPAddr{IP: net.IPv6unspecified}); err != nil {
		t.Skipf("no IPv6 here: %v", err)
	} else {
		_ = c.Close()
	}
	n := newTestNet(t)
	s, _ := n.running()
	s.Log = t.Logf
	bound, err := s.StartWireGuard("127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	if bound.Addr() != netip.MustParseAddr("127.0.0.1") {
		t.Fatalf("bound %s", bound)
	}
	c, err := net.ListenUDP("udp6", &net.UDPAddr{IP: net.IPv6unspecified, Port: int(bound.Port())})
	if err != nil {
		t.Fatalf("127.0.0.1 took [::]:%d too: %v", bound.Port(), err)
	}
	_ = c.Close()
}

// What the relay says while it opens, before a log is attached, reaches
// the log SetLog attaches.
func TestSetLogTellsWhatCameBefore(t *testing.T) {
	s := &NetworkServer{early: []string{"moved to the pinned certificate"}}
	var got []string
	s.SetLog(func(format string, args ...any) { got = append(got, fmt.Sprintf(format, args...)) })
	if len(got) != 1 || got[0] != "moved to the pinned certificate" || s.early != nil {
		t.Fatalf("told %q, kept %q", got, s.early)
	}
}

// After a failed IpcSet the next roster sets every peer again: a phone
// whose new address failed to take gets it then.
func TestWGFailedSetRetries(t *testing.T) {
	n := newWGNet(t)
	pixel := newTestPhone(t, "10.98.98.2")
	n.push(func(r *network.Roster) {
		n.ownWG(n.key[:])(r)
		r.Phones = []network.Phone{pixel.entry()}
	})
	s, _ := n.running()
	setIpc := func(f func(string) error) {
		s.wg.mu.Lock()
		s.wg.ipcSet = f
		s.wg.mu.Unlock()
	}
	works := s.wg.dev.IpcSet
	setIpc(func(string) error { return errors.New("broken on purpose") })
	moved := pixel
	moved.addr = netip.MustParseAddr("10.98.98.3")
	moved.configAddr = moved.addr
	n.push(func(r *network.Roster) { r.Phones = []network.Phone{moved.entry()} })
	n.logs.await(t, time.Second, "set the phones' peers", "broken on purpose")
	setIpc(works)
	n.push(func(*network.Roster) {})
	ph := n.up(moved)
	if err := ph.AwaitHandshake(2 * time.Second); err != nil {
		t.Fatal(err)
	}
	echoes(t, ph)
}

// A relay that says more LAN addresses or names than an invite takes, as
// one of the first days of hubs did on a computer with Docker's bridges,
// is not taken as garbled: the first ones are kept.
func TestWireGuardInfoKeepsTheFirst(t *testing.T) {
	var info WireGuardInfo
	for i := range 12 {
		info.LAN = append(info.LAN, "172."+strconv.Itoa(16+i)+".0.1:51820")
		info.Hosts = append(info.Hosts, "h"+strconv.Itoa(i)+".example.net")
	}
	got := info.cut()
	if len(got.LAN) != network.MostInviteLAN || got.LAN[0] != info.LAN[0] ||
		len(got.Hosts) != network.MostHubHosts || got.Hosts[0] != info.Hosts[0] {
		t.Errorf("kept LAN %v, hosts %v", got.LAN, got.Hosts)
	}
}
