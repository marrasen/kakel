//go:build !js

package relay

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"errors"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/marrasen/kakel/network"
)

// netMember is a kakel in a test network, with its device key.
type netMember struct {
	dev network.Device
	key ed25519.PrivateKey
}

func newNetMember(t *testing.T, role network.Role) netMember {
	t.Helper()
	pub, key, _ := ed25519.GenerateKey(rand.Reader)
	host, _, _ := ed25519.GenerateKey(rand.Reader)
	box, err := network.NewBoxKey()
	if err != nil {
		t.Fatal(err)
	}
	return netMember{key: key, dev: network.Device{ID: network.DeviceID(pub), Role: role,
		DeviceKey: pub, HostKey: host, BoxKey: box.PublicKey().Bytes()}}
}

// testNet is a network of a laptop, a desktop (admins) and a server,
// with an admin key, a recovery code and roster version 1, and the
// network relay it runs on.
type testNet struct {
	t                       *testing.T
	laptop, desktop, server netMember
	admin                   ed25519.PrivateKey
	code                    network.RecoveryCode
	v1                      network.SignedRoster
	r1, r2                  *network.Roster
	key                     network.DataKey
	claim                   string
	dir                     string
	// mu guards relay and addr, which restart changes while a NetStay
	// may be reading them.
	mu    sync.Mutex
	relay *NetworkServer
	addr  string
}

// running is the relay as it runs now, and its address.
func (n *testNet) running() (*NetworkServer, string) {
	n.mu.Lock()
	defer n.mu.Unlock()
	return n.relay, n.addr
}

func newTestNet(t *testing.T) *testNet {
	t.Helper()
	n := &testNet{t: t, laptop: newNetMember(t, network.RoleAdmin), desktop: newNetMember(t, network.RoleAdmin),
		server: newNetMember(t, network.RoleServer), dir: t.TempDir()}
	_, n.admin, _ = ed25519.GenerateKey(rand.Reader)
	var err error
	if n.code, err = network.NewRecoveryCode(); err != nil {
		t.Fatal(err)
	}
	key, err := network.NewDataKey()
	if err != nil {
		t.Fatal(err)
	}
	n.key = key
	if n.claim, err = NewNetworkClaim(n.dir); err != nil {
		t.Fatal(err)
	}
	n.start()
	r := network.Roster{
		Network:        network.NewID(),
		Version:        1,
		Devices:        []network.Device{n.laptop.dev, n.desktop.dev, n.server.dev},
		Admins:         []ed25519.PublicKey{n.admin.Public().(ed25519.PublicKey)},
		RecoveryKey:    n.code.AdminKey().Public().(ed25519.PublicKey),
		RecoveryBoxKey: n.code.BoxKey().PublicKey().Bytes(),
		Epoch:          1,
		KeyCheck:       key.Check(),
		Relays:         []network.Relay{{Address: n.addr, Pin: n.relay.Pin()}},
	}
	if n.v1, n.r1, err = network.Sign(r, n.admin); err != nil {
		t.Fatal(err)
	}
	return n
}

// start starts the relay on dir, on a port of its own.
func (n *testNet) start() {
	n.t.Helper()
	s, err := NewNetworkServer(n.dir)
	if err != nil {
		n.t.Fatal(err)
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		n.t.Fatal(err)
	}
	go func() { _ = s.Serve(ln) }()
	n.t.Cleanup(func() { _ = s.Close() })
	n.mu.Lock()
	n.relay, n.addr = s, ln.Addr().String()
	n.mu.Unlock()
}

// restart stops the relay and starts it again on the same directory.
func (n *testNet) restart() {
	n.t.Helper()
	s, _ := n.running()
	_ = s.Close()
	n.start()
}

// client is a client of the relay with key.
func (n *testNet) client(key ed25519.PrivateKey) *NetworkClient {
	c := &NetworkClient{Addr: n.addr, Pin: n.relay.Pin(), Key: key}
	n.t.Cleanup(c.Close)
	return c
}

// pushed pushes the roster v1 to the empty relay, from the laptop.
func (n *testNet) pushed() {
	n.t.Helper()
	if _, err := n.client(n.laptop.key).PushRosters(ctx(n.t), RosterPush{Rosters: []network.SignedRoster{n.v1}, Claim: n.claim}); err != nil {
		n.t.Fatal(err)
	}
}

// seal signs r as by and seals it with the data key of epoch 1, by as
// the sealer.
func (n *testNet) seal(by netMember, r network.Record) network.Sealed {
	n.t.Helper()
	r.Writer = by.dev.ID
	sr, err := network.SignRecord(n.r1.Network, r, by.key)
	if err != nil {
		n.t.Fatal(err)
	}
	s, err := network.Seal(n.r1, sr, n.key, by.dev.ID, by.key)
	if err != nil {
		n.t.Fatal(err)
	}
	return s
}

// next signs the version after cur, edited by edit, with key.
func (n *testNet) next(cur *network.Roster, key ed25519.PrivateKey, edit func(*network.Roster)) (network.SignedRoster, *network.Roster) {
	n.t.Helper()
	r := cur.Next()
	if edit != nil {
		edit(&r)
	}
	s, back, err := network.Sign(r, key)
	if err != nil {
		n.t.Fatal(err)
	}
	return s, back
}

func ctx(t *testing.T) context.Context {
	c, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	t.Cleanup(cancel)
	return c
}

// longCtx is for a push or a pull of many megabytes: with the race detector on
// a busy computer it takes far longer than ctx gives.
func longCtx(t *testing.T) context.Context {
	c, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	t.Cleanup(cancel)
	return c
}

// silent dials the relay, sends what hello writes, and reports how many
// bytes came back before the relay closed the connection.
func silent(t *testing.T, addr string, hello func(net.Conn)) int {
	t.Helper()
	raw, err := net.Dial("tcp", addr)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = raw.Close() }()
	counted := &countingConn{Conn: raw}
	go hello(counted)
	_ = raw.SetReadDeadline(time.Now().Add(10 * time.Second))
	// Read straight off the socket too, in case hello never reads.
	buf := make([]byte, 512)
	n, err := raw.Read(buf)
	if ne, ok := err.(net.Error); ok && ne.Timeout() {
		t.Fatal("the relay held the connection open, saying nothing, rather than closing it")
	}
	return n + int(counted.read())
}

// countingConn counts the bytes read through it.
type countingConn struct {
	net.Conn
	mu sync.Mutex
	n  int
}

func (c *countingConn) Read(p []byte) (int, error) {
	n, err := c.Conn.Read(p)
	c.mu.Lock()
	c.n += n
	c.mu.Unlock()
	return n, err
}

func (c *countingConn) read() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.n
}

func TestAProbeWithoutTheRelaysNameGetsNoByte(t *testing.T) {
	n := newTestNet(t)
	n.pushed()
	tlsHello := func(name string) func(net.Conn) {
		return func(c net.Conn) {
			tc := tls.Client(c, &tls.Config{ServerName: name, InsecureSkipVerify: true}) //nolint:gosec // a probe
			_ = tc.Handshake()
		}
	}
	probes := map[string]func(net.Conn){
		// curl http://… at the TLS port
		"plain HTTP": func(c net.Conn) { _, _ = io.WriteString(c, "GET / HTTP/1.1\r\nHost: x\r\n\r\n") },
		// curl -k https://example.com/…, at its address
		"another name": tlsHello("example.com"),
		// curl -k https://127.0.0.1:…/ sends no name at all
		"no name": tlsHello(""),
		// a name that only looks like it
		"a near name": tlsHello(NetworkServerName(append([]byte{^n.relay.Pin()[0]}, n.relay.Pin()[1:]...))),
	}
	for what, hello := range probes {
		if got := silent(t, n.addr, hello); got != 0 {
			t.Errorf("%s: the relay answered %d bytes; it should close without one", what, got)
		}
	}
	// And the real tools, where this machine has them.
	host, port, _ := net.SplitHostPort(n.addr)
	if _, err := exec.LookPath("openssl"); err == nil {
		for _, args := range [][]string{
			{"s_client", "-connect", n.addr},
			{"s_client", "-connect", n.addr, "-servername", "relay.example.com"},
		} {
			cmd := exec.Command("openssl", args...)
			cmd.Stdin = strings.NewReader("")
			out, _ := cmd.CombinedOutput()
			if !strings.Contains(string(out), "read 0 bytes") {
				t.Errorf("openssl %s: the relay answered:\n%s", strings.Join(args, " "), out)
			}
		}
	}
	if _, err := exec.LookPath("curl"); err == nil {
		out, err := exec.Command("curl", "-k", "-sS", "--max-time", "10", "https://"+host+":"+port+"/roster").CombinedOutput()
		if err == nil {
			t.Errorf("curl -k reached the relay: %s", out)
		}
	}
}

func TestTheRightNameWithoutADeviceKeyFailsTheHandshake(t *testing.T) {
	n := newTestNet(t)
	n.pushed()
	get := func(cfg *tls.Config) error {
		tr := &http.Transport{TLSClientConfig: cfg}
		defer tr.CloseIdleConnections()
		resp, err := (&http.Client{Transport: tr, Timeout: 10 * time.Second}).Get("https://" + n.addr + "/roster")
		if err == nil {
			_ = resp.Body.Close()
		}
		return err
	}
	right := &tls.Config{ServerName: NetworkServerName(n.relay.Pin()), InsecureSkipVerify: true} //nolint:gosec // a probe
	if err := get(right); err == nil {
		t.Error("a caller with no client certificate got in")
	}
	_, stranger, _ := ed25519.GenerateKey(rand.Reader)
	cfg, err := clientTLS(n.relay.Pin(), stranger)
	if err != nil {
		t.Fatal(err)
	}
	if err := get(cfg); err == nil {
		t.Error("a key not in the roster got in")
	}
	// A client pinning another certificate does not talk to it.
	wrong := n.client(n.laptop.key)
	wrong.Pin = bytes.Repeat([]byte{1}, 32)
	var told atomic.Int32
	wrong.Verified = func(net.Addr, net.Addr) { told.Add(1) }
	if _, err := wrong.Rosters(ctx(t), 0); err == nil {
		t.Error("a client pinning another certificate talked to the relay")
	}
	if told.Load() != 0 {
		t.Error("a relay showing another certificate was told as verified")
	}
	// The right pin: its ends are told, the relay's address among them.
	pinned := n.client(n.laptop.key)
	var ends atomic.Pointer[[2]net.Addr]
	pinned.Verified = func(l, r net.Addr) { ends.Store(&[2]net.Addr{l, r}) }
	if _, err := pinned.Rosters(ctx(t), 0); err != nil {
		t.Fatal(err)
	}
	if e := ends.Load(); e == nil || e[1].String() != n.addr {
		t.Errorf("the relay at %s reached with the right pin: told %v", n.addr, e)
	}
}

func TestARosterKeyReachesControl(t *testing.T) {
	n := newTestNet(t)
	n.pushed()
	ctl, err := n.client(n.server.key).Control(ctx(t))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = ctl.Close() }()
	got := map[string]NetEvent{}
	for len(got) < 3 {
		e, err := ctl.Next(ctx(t))
		if err != nil {
			t.Fatal(err)
		}
		got[e.Event] = e
	}
	if got[EventRoster].Roster != 1 {
		t.Errorf("roster event %+v", got[EventRoster])
	}
	if on := got[EventPresence].Online; len(on) != 1 || on[0] != n.server.dev.ID {
		t.Errorf("online %v", on)
	}
	// The laptop coming online is told.
	lc, err := n.client(n.laptop.key).Control(ctx(t))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = lc.Close() }()
	waitEvent(t, ctl, func(e NetEvent) bool { return e.Event == EventPresence && len(e.Online) == 2 })
}

// waitEvent reads ctl until want takes an event.
func waitEvent(t *testing.T, ctl *NetControl, want func(NetEvent) bool) NetEvent {
	t.Helper()
	for {
		e, err := ctl.Next(ctx(t))
		if err != nil {
			t.Fatalf("waiting for an event: %v", err)
		}
		if want(e) {
			return e
		}
	}
}

func TestARemovedKeyIsRefusedAndItsSocketsDrop(t *testing.T) {
	n := newTestNet(t)
	n.pushed()
	desk := n.client(n.desktop.key)
	ctl, err := desk.Control(ctx(t))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = ctl.Close() }()
	waitEvent(t, ctl, func(e NetEvent) bool { return e.Event == EventPresence })
	// A stream the desktop holds to the laptop drops too.
	lc, err := n.client(n.laptop.key).Control(ctx(t))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = lc.Close() }()
	streamed := make(chan net.Conn, 1)
	go func() {
		e := waitEvent(t, lc, func(e NetEvent) bool { return e.Knock != "" })
		c, err := n.client(n.laptop.key).Accept(ctx(t), e.Knock, e.From)
		if err != nil {
			t.Error(err)
			return
		}
		streamed <- c
	}()
	toLaptop, err := desk.Join(ctx(t), n.laptop.dev.ID)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = toLaptop.Close() }()
	far := <-streamed
	defer func() { _ = far.Close() }()

	v2, _ := n.next(n.r1, n.admin, func(r *network.Roster) {
		r.Devices = r.Devices[:0:0]
		r.Devices = append(r.Devices, n.laptop.dev, n.server.dev)
	})
	if _, err := n.client(n.laptop.key).PushRosters(ctx(t), RosterPush{Base: 1, Rosters: []network.SignedRoster{v2}}); err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	for {
		if _, err := ctl.Next(ctx(t)); err != nil {
			break
		}
	}
	_ = far.SetReadDeadline(time.Now().Add(10 * time.Second))
	if _, err := far.Read(make([]byte, 1)); err == nil {
		t.Error("the stream from the removed desktop still carries bytes")
	}
	if d := time.Since(start); d > 5*time.Second {
		t.Errorf("the removed desktop's socket took %v to drop", d)
	}
	again := n.client(n.desktop.key)
	if _, err := again.Control(ctx(t)); err == nil {
		t.Error("the removed desktop reached control again")
	}
	if _, err := again.Rosters(ctx(t), 0); err == nil {
		t.Error("the removed desktop read the roster")
	}
}

func TestTheFirstRosterOnAnEmptyRelay(t *testing.T) {
	n := newTestNet(t)
	// Not from a kakel it lists.
	_, stranger, _ := ed25519.GenerateKey(rand.Reader)
	_, err := n.client(stranger).PushRosters(ctx(t), RosterPush{Rosters: []network.SignedRoster{n.v1}})
	var refused *NetRefusedError
	if !errors.As(err, &refused) || refused.Status != http.StatusForbidden {
		t.Fatalf("a stranger's first push: %v", err)
	}
	// Not a roster at all.
	bad := n.v1
	bad.Sig = bytes.Repeat([]byte{7}, 64)
	if _, err := n.client(n.server.key).PushRosters(ctx(t), RosterPush{Rosters: []network.SignedRoster{bad}}); err == nil {
		t.Fatal("a roster with a bad signature was taken")
	}
	// Not without the claim token the relay printed.
	v2, _ := n.next(n.r1, n.admin, nil)
	for _, claim := range []string{"", "aaaa-bbbb"} {
		_, err := n.client(n.server.key).PushRosters(ctx(t), RosterPush{Rosters: []network.SignedRoster{n.v1, v2}, Claim: claim})
		if !errors.As(err, &refused) || refused.Status != http.StatusForbidden {
			t.Fatalf("a first push with claim %q: %v", claim, err)
		}
	}
	// A chain of two versions, the token typed in capitals.
	if _, err := n.client(n.server.key).PushRosters(ctx(t), RosterPush{Rosters: []network.SignedRoster{n.v1, v2},
		Claim: strings.ToUpper(n.claim)}); err != nil {
		t.Fatal(err)
	}
	if _, err := n.client(stranger).Rosters(ctx(t), 0); err == nil {
		t.Error("a stranger still gets in once the relay holds a roster")
	}
	// Kept over a restart.
	n.restart()
	got, err := n.client(n.laptop.key).Rosters(ctx(t), 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Rosters) != 2 || !bytes.Equal(got.Rosters[1].Data, v2.Data) {
		t.Errorf("after a restart the relay serves %d versions", len(got.Rosters))
	}
	if got, err := n.client(n.laptop.key).Rosters(ctx(t), 1); err != nil || len(got.Rosters) != 1 {
		t.Errorf("after=1: %d versions, %v", len(got.Rosters), err)
	}
}

func TestRosterPushesCompareAndSwap(t *testing.T) {
	n := newTestNet(t)
	n.pushed()
	c := n.client(n.laptop.key)
	v2, r2 := n.next(n.r1, n.admin, nil)
	if _, err := c.PushRosters(ctx(t), RosterPush{Base: 1, Rosters: []network.SignedRoster{v2}}); err != nil {
		t.Fatal(err)
	}
	// Another admin's v2, made on v1 at the same time: the first stays.
	other, _ := n.next(n.r1, n.admin, func(r *network.Roster) { r.Devices = r.Devices[:2] })
	_, err := c.PushRosters(ctx(t), RosterPush{Base: 1, Rosters: []network.SignedRoster{other}})
	var refused *NetRefusedError
	if !errors.As(err, &refused) || !refused.Conflict() || refused.Newest != 2 {
		t.Fatalf("a second v2: %v", err)
	}
	// Pushing what it holds again is no change.
	if newest, err := c.PushRosters(ctx(t), RosterPush{Base: 1, Rosters: []network.SignedRoster{v2}}); err != nil || newest != 2 {
		t.Fatalf("v2 again: %d, %v", newest, err)
	}
	// A version not signed by an admin is refused.
	_, rogue, _ := ed25519.GenerateKey(rand.Reader)
	v3, _ := n.next(r2, rogue, nil)
	if _, err := c.PushRosters(ctx(t), RosterPush{Base: 2, Rosters: []network.SignedRoster{v3}}); err == nil {
		t.Fatal("a version a stranger signed was taken")
	}
	// The server, not an admin, may still carry an admin's version.
	v3, _ = n.next(r2, n.admin, nil)
	if _, err := n.client(n.server.key).PushRosters(ctx(t), RosterPush{Base: 2, Rosters: []network.SignedRoster{v3}}); err != nil {
		t.Fatal(err)
	}
}

func TestAForkTheRecoveryCodeSignedAndCheckDrop(t *testing.T) {
	n := newTestNet(t)
	n.pushed()
	c := n.client(n.laptop.key)
	rec := n.code.AdminKey()
	// v2 by an admin; the recovery code's own v2 beats it.
	v2, _ := n.next(n.r1, n.admin, nil)
	if _, err := c.PushRosters(ctx(t), RosterPush{Base: 1, Rosters: []network.SignedRoster{v2}}); err != nil {
		t.Fatal(err)
	}
	took, r2 := n.next(n.r1, rec, func(r *network.Roster) { r.Devices = r.Devices[:2] })
	if newest, err := c.PushRosters(ctx(t), RosterPush{Base: 1, Rosters: []network.SignedRoster{took}}); err != nil || newest != 2 {
		t.Fatalf("the recovery code's fork: %d, %v", newest, err)
	}
	got, err := c.Rosters(ctx(t), 1)
	if err != nil || len(got.Rosters) != 1 || !bytes.Equal(got.Rosters[0].Data, took.Data) {
		t.Fatalf("the relay serves not the recovery code's v2: %v", err)
	}
	// v3 by an admin, then v4 by the recovery code replacing itself.
	v3, r3 := n.next(r2, n.admin, nil)
	code2, _ := network.NewRecoveryCode()
	v4, _ := n.next(r3, rec, func(r *network.Roster) {
		r.RecoveryKey = code2.AdminKey().Public().(ed25519.PublicKey)
		r.RecoveryBoxKey = code2.BoxKey().PublicKey().Bytes()
	})
	if _, err := c.PushRosters(ctx(t), RosterPush{Base: 2, Rosters: []network.SignedRoster{v3, v4}}); err != nil {
		t.Fatal(err)
	}
	// The old code signs a v3 of its own on v2: taking it would drop v4,
	// which the old code signed, so CheckDrop refuses it.
	fork, _ := n.next(r2, rec, func(r *network.Roster) { r.Devices = r.Devices[:1] })
	_, err = c.PushRosters(ctx(t), RosterPush{Base: 2, Rosters: []network.SignedRoster{fork}})
	var refused *NetRefusedError
	if !errors.As(err, &refused) || !refused.Conflict() || !strings.Contains(refused.Why, network.ErrDropsCode.Error()) {
		t.Fatalf("a fork dropping a version the code signed: %v", err)
	}
	if got, _ := c.Rosters(ctx(t), 0); len(got.Rosters) != 4 || !bytes.Equal(got.Rosters[3].Data, v4.Data) {
		t.Error("the refused fork changed what the relay serves")
	}
}

func TestTheVouchKeepsEveryVersion(t *testing.T) {
	n := newTestNet(t)
	n.pushed()
	c := n.client(n.laptop.key)
	v2, r2 := n.next(n.r1, n.admin, nil)
	if _, err := c.PushRosters(ctx(t), RosterPush{Base: 1, Rosters: []network.SignedRoster{v2}}); err != nil {
		t.Fatal(err)
	}
	// A vouch that is not the code's is refused.
	if _, err := c.PushRosters(ctx(t), RosterPush{Base: 2, Vouch: &network.RecoveryVouch{Version: 2, Sig: bytes.Repeat([]byte{3}, 64)}}); err == nil {
		t.Fatal("a forged vouch was kept")
	}
	vouch, err := n.code.Vouch(r2)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.PushRosters(ctx(t), RosterPush{Base: 2, Vouch: &network.RecoveryVouch{Version: 2, Sig: vouch}}); err != nil {
		t.Fatal(err)
	}
	v3, _ := n.next(r2, n.admin, nil)
	if _, err := c.PushRosters(ctx(t), RosterPush{Base: 2, Rosters: []network.SignedRoster{v3}}); err != nil {
		t.Fatal(err)
	}
	n.restart()
	got, err := n.client(n.laptop.key).Rosters(ctx(t), 0)
	if err != nil {
		t.Fatal(err)
	}
	// Every version, and the vouch: a fresh kakel recovers from the
	// vouched version on, and a kakel still at version 1 is not cut off.
	if got.Vouch == nil || got.Vouch.Version != 2 || len(got.Rosters) != 3 {
		t.Fatalf("the relay serves %d versions and vouch %+v", len(got.Rosters), got.Vouch)
	}
	if r, err := network.Recover(got.Rosters[1:], got.Vouch.Sig, n.code); err != nil || r.Version != 3 {
		t.Fatalf("recovering from what the relay serves: %v", err)
	}
	if r, err := network.Advance(n.r1, got.Rosters[1:]); err != nil || r.Version != 3 {
		t.Fatalf("a kakel at version 1 following: %v", err)
	}
	// A vouch for an older version than the one kept is refused.
	if _, err := n.client(n.laptop.key).PushRosters(ctx(t), RosterPush{Base: 3, Vouch: &network.RecoveryVouch{Version: 1, Sig: vouch}}); err == nil {
		t.Error("a vouch for a version dropped was kept")
	}
}

func TestJoinAndAcceptSpliceTwoKakels(t *testing.T) {
	n := newTestNet(t)
	n.pushed()
	laptop := n.client(n.laptop.key)
	ctl, err := laptop.Control(ctx(t))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = ctl.Close() }()
	waitEvent(t, ctl, func(e NetEvent) bool { return e.Event == EventPresence })
	go func() {
		e, err := ctl.Next(ctx(t))
		for err == nil && e.Knock == "" {
			e, err = ctl.Next(ctx(t))
		}
		if err != nil {
			return
		}
		if e.From != n.desktop.dev.ID {
			t.Errorf("the knock came from %q", e.From)
		}
		c, err := laptop.Accept(ctx(t), e.Knock, e.From)
		if err != nil {
			t.Error(err)
			return
		}
		defer func() { _ = c.Close() }()
		_, _ = io.Copy(c, c)
	}()
	c, err := n.client(n.desktop.key).Join(ctx(t), n.laptop.dev.ID)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = c.Close() }()
	if _, err := io.WriteString(c, "hello laptop"); err != nil {
		t.Fatal(err)
	}
	buf := make([]byte, len("hello laptop"))
	_ = c.SetReadDeadline(time.Now().Add(10 * time.Second))
	if _, err := io.ReadFull(c, buf); err != nil || string(buf) != "hello laptop" {
		t.Fatalf("through the relay came %q, %v", buf, err)
	}
	// A kakel not online is not there to join.
	if _, err := n.client(n.desktop.key).Join(ctx(t), n.server.dev.ID); err == nil {
		t.Error("joined a kakel with no control socket")
	}
}

func TestRecordsPushOnTheirBaseAndPull(t *testing.T) {
	n := newTestNet(t)
	n.pushed()
	c := n.client(n.laptop.key)
	sealed := func(id string, rev uint64) network.Sealed {
		return n.seal(n.desktop, network.Record{ID: id, Kind: network.KindMachine, Revision: rev, Time: int64(rev)})
	}
	id := network.NewID()
	head, err := network.SignHead(n.r1.Network, network.Head{Writer: n.laptop.dev.ID, Seq: 1,
		Revisions: map[string]uint64{id: 1}}, n.laptop.key)
	if err != nil {
		t.Fatal(err)
	}
	ctl, err := c.Control(ctx(t))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = ctl.Close() }()
	if err := c.PushRecords(ctx(t), RecordPush{Records: []PushedRecord{{Sealed: sealed(id, 1)}},
		Heads: []network.SignedHead{head}}); err != nil {
		t.Fatal(err)
	}
	waitEvent(t, ctl, func(e NetEvent) bool { return e.Event == EventRecords && e.Records == 2 })
	// The desktop edits it on revision 1; the laptop, on the same
	// base, comes second and is handed the desktop's copy.
	if err := n.client(n.desktop.key).PushRecords(ctx(t), RecordPush{Records: []PushedRecord{{Base: 1, Sealed: sealed(id, 2)}}}); err != nil {
		t.Fatal(err)
	}
	err = c.PushRecords(ctx(t), RecordPush{Records: []PushedRecord{{Base: 1, Sealed: n.seal(n.laptop,
		network.Record{ID: id, Kind: network.KindMachine, Revision: 2, Time: 9})}}})
	var refused *NetRefusedError
	if !errors.As(err, &refused) || !refused.Conflict() || len(refused.Held) != 1 || refused.Held[0].Revision != 2 {
		t.Fatalf("a push on an old base: %v", err)
	}
	// Rubbish is refused: a head not its writer's, an epoch to come.
	forged := head
	forged.Sig = bytes.Repeat([]byte{2}, 64)
	if err := c.PushRecords(ctx(t), RecordPush{Heads: []network.SignedHead{forged}}); err == nil {
		t.Error("a forged head was taken")
	}
	ahead := sealed(network.NewID(), 1)
	ahead.Epoch = 2
	if err := c.PushRecords(ctx(t), RecordPush{Records: []PushedRecord{{Sealed: ahead}}}); err == nil {
		t.Error("a record sealed under an epoch to come was taken")
	}
	n.restart()
	c = n.client(n.laptop.key)
	all, err := c.Records(ctx(t), 0)
	if err != nil {
		t.Fatal(err)
	}
	if all.Revision != 3 || len(all.Records) != 1 || all.Records[0].Revision != 2 || len(all.Heads) != 1 {
		t.Fatalf("after a restart: %+v", all)
	}
	if since, err := c.Records(ctx(t), 2); err != nil || len(since.Records) != 1 || len(since.Heads) != 0 {
		t.Fatalf("since 2: %+v, %v", since, err)
	}
	// A relay that lost what it held hands everything to a kakel that
	// asks for more than it has.
	if since, err := c.Records(ctx(t), 99); err != nil || len(since.Records) != 1 {
		t.Fatalf("since 99: %+v, %v", since, err)
	}
	// Wiped, it starts again.
	_ = n.relay.Close()
	if err := os.Remove(filepath.Join(n.dir, RecordsFile)); err != nil {
		t.Fatal(err)
	}
	n.start()
	if all, err := n.client(n.laptop.key).Records(ctx(t), 0); err != nil || len(all.Records) != 0 {
		t.Fatalf("after a wipe: %+v, %v", all, err)
	}
}

func TestTheInviteMailbox(t *testing.T) {
	n := newTestNet(t)
	n.pushed()
	laptop := n.client(n.laptop.key)
	ctl, err := laptop.Control(ctx(t))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = ctl.Close() }()
	inv, err := network.NewInvite(n.r1, network.RoleServer, 15*time.Minute, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	enrolKey := inv.EnrolKey()
	joining := n.client(enrolKey)
	// Not let in before the invite is open.
	if _, err := joining.Rosters(ctx(t), 0); err == nil {
		t.Fatal("an invite's key got in before the invite was open")
	}
	// Only an admin opens one.
	pub := enrolKey.Public().(ed25519.PublicKey)
	if err := n.client(n.server.key).OpenInvite(ctx(t), pub, time.Now().Add(15*time.Minute)); err == nil {
		t.Fatal("a server kakel opened an invite")
	}
	if err := laptop.OpenInvite(ctx(t), pub, time.Now().Add(15*time.Minute)); err != nil {
		t.Fatal(err)
	}
	joining = n.client(enrolKey)
	got, err := joining.Rosters(ctx(t), 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := network.Trust(got.Rosters[0], inv.RosterHash); err != nil {
		t.Fatalf("the joining kakel cannot trust the roster it read: %v", err)
	}
	if _, err := joining.Records(ctx(t), 0); err == nil {
		t.Error("an invite's key read the records")
	}
	if _, err := joining.Control(ctx(t)); err == nil {
		t.Error("an invite's key opened a control socket")
	}
	joiner := newNetMember(t, network.RoleServer)
	sealed, err := inv.Enrol("nas", joiner.dev, joiner.key, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := joining.SendEnrolment(ctx(t), inv.ID(), sealed); err != nil {
		t.Fatal(err)
	}
	if err := joining.SendEnrolment(ctx(t), inv.ID(), sealed); err == nil {
		t.Error("an invite took a second enrolment")
	}
	waitEvent(t, ctl, func(e NetEvent) bool { return e.Event == EventEnrol && e.Invite == inv.ID() })
	back, err := laptop.Enrolment(ctx(t), inv.ID())
	if err != nil {
		t.Fatal(err)
	}
	e, err := inv.OpenEnrolment(back, time.Now())
	if err != nil || e.Name != "nas" || e.Device.ID != joiner.dev.ID {
		t.Fatalf("the enrolment read back: %+v, %v", e, err)
	}
	if err := laptop.CloseInvite(ctx(t), inv.ID()); err != nil {
		t.Fatal(err)
	}
	if _, err := n.client(enrolKey).Rosters(ctx(t), 0); err == nil {
		t.Error("an invite's key got in after the invite was closed")
	}
}

// The kakel that joins takes its enrolment back with the invite's key: the
// kakel that opened the invite is told so, and nobody else may use it.
func TestAJoinIsTakenBack(t *testing.T) {
	n := newTestNet(t)
	n.pushed()
	laptop := n.client(n.laptop.key)
	inv, err := network.NewInvite(n.r1, network.RoleServer, 15*time.Minute, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	key := inv.EnrolKey()
	if err := laptop.OpenInvite(ctx(t), key.Public().(ed25519.PublicKey), time.Now().Add(15*time.Minute)); err != nil {
		t.Fatal(err)
	}
	joining := n.client(key)
	joiner := newNetMember(t, network.RoleServer)
	sealed, err := inv.Enrol("nas", joiner.dev, joiner.key, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := joining.SendEnrolment(ctx(t), inv.ID(), sealed); err != nil {
		t.Fatal(err)
	}
	other, err := network.NewInvite(n.r1, network.RoleServer, 15*time.Minute, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if err := joining.CloseInvite(ctx(t), other.ID()); err == nil {
		t.Error("an invite's key closed another invite")
	}
	if err := joining.CloseInvite(ctx(t), inv.ID()); err != nil {
		t.Fatal(err)
	}
	gone := func(who string, err error) {
		t.Helper()
		var ref *NetRefusedError
		if !errors.As(err, &ref) || ref.Status != http.StatusGone || ref.Why != InviteWithdrawn {
			t.Errorf("%s is told %v, not that it was taken back", who, err)
		}
	}
	_, err = laptop.Enrolment(ctx(t), inv.ID())
	gone("the kakel that opened it", err)
	_, err = n.client(key).Rosters(ctx(t), 0)
	gone("the kakel that joined", err)
	if _, err := n.client(n.server.key).Enrolment(ctx(t), inv.ID()); err == nil || errors.Is(err, ErrNetRefused) {
		t.Errorf("a server is told of it: %v", err)
	}
}

func TestMainRunsANetworkRelayAlone(t *testing.T) {
	dir := t.TempDir()
	var out lockedBuf
	c, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- Main(c, []string{"-relay", "-network-listen", "127.0.0.1:0", "-dir", dir}, dir, &out) }()
	for end := time.Now().Add(10 * time.Second); !strings.Contains(out.String(), "SHA256:"); time.Sleep(20 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatalf("no fingerprint printed:\n%s", out.String())
		}
	}
	cancel()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	said := out.String()
	_, pin, err := networkCert(networkKeyPath(dir))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(said, Fingerprint(pin)) || !strings.Contains(said, "port ") {
		t.Errorf("it said:\n%s", said)
	}
	// The fingerprint is random base64, and now and then holds secretPath itself.
	if strings.Contains(strings.ReplaceAll(said, Fingerprint(pin), ""), secretPath) {
		t.Errorf("a network relay alone opened the public listener too:\n%s", said)
	}
	if !strings.Contains(said, "claim token") || !claimOpen(dir) {
		t.Errorf("a relay with no network printed no claim token:\n%s", said)
	}
	// -network-claim prints a new one and stops.
	var claim lockedBuf
	if err := Main(context.Background(), []string{"-relay", "-network-claim", "-dir", dir}, dir, &claim); err != nil {
		t.Fatal(err)
	}
	if lines := strings.Fields(claim.String()); !slices.ContainsFunc(lines, func(w string) bool { return claimFits(dir, w) }) {
		t.Errorf("-network-claim printed no token that fits:\n%s", claim.String())
	}
	if p, err := ParseFingerprint(Fingerprint(pin)); err != nil || !bytes.Equal(p, pin) {
		t.Errorf("the fingerprint does not read back: %v", err)
	}
	sum := sha256.Sum256(nil)
	if _, err := ParseFingerprint("SHA256:" + string(sum[:3])); err == nil {
		t.Error("rubbish read as a fingerprint")
	}
	// -help lists the option, as the goal test asks.
	var help lockedBuf
	_ = Main(context.Background(), []string{"-relay", "-help"}, dir, &help)
	if !strings.Contains(help.String(), "-network-listen") {
		t.Errorf("-help does not list -network-listen:\n%s", help.String())
	}
}

// lockedBuf is a buffer written from one goroutine and read from another.
type lockedBuf struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (l *lockedBuf) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Write(p)
}

func (l *lockedBuf) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.String()
}
