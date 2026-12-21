//go:build !js

package relay

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net"
	"net/netip"
	"os"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"golang.org/x/crypto/curve25519"
	"golang.org/x/net/dns/dnsmessage"
	"golang.zx2c4.com/wireguard/conn"
	"golang.zx2c4.com/wireguard/device"
	"gvisor.dev/gvisor/pkg/tcpip"
	"gvisor.dev/gvisor/pkg/tcpip/header"

	"github.com/marrasen/kakel/e2e/wgphone"
)

var (
	wgSelf  = netip.MustParseAddr("10.98.99.1")
	wgRange = netip.MustParsePrefix("10.98.99.0/24")
	wgPhone = netip.MustParseAddr("10.98.99.200")
)

// wgKey makes a WireGuard key pair.
func wgKey(t testing.TB) (priv, pub [32]byte) {
	t.Helper()
	if _, err := rand.Read(priv[:]); err != nil {
		t.Fatal(err)
	}
	priv[0] &= 248
	priv[31] = (priv[31] & 127) | 64
	p, err := curve25519.X25519(priv[:], curve25519.Basepoint)
	if err != nil {
		t.Fatal(err)
	}
	copy(pub[:], p)
	return priv, pub
}

// wgPair brings up a relay side, a wireguard-go device on a WGStack made
// from cfg, and a phone side, wgphone at the given MTU, on loopback.
func wgPair(t testing.TB, cfg WGStackConfig, phoneMTU int) (*WGStack, *wgphone.Phone) {
	t.Helper()
	return wgPairAt(t, cfg, phoneMTU, wgPhone)
}

// wgPairAt is wgPair with the phone at the address at.
func wgPairAt(t testing.TB, cfg WGStackConfig, phoneMTU int, at netip.Addr) (*WGStack, *wgphone.Phone) {
	t.Helper()
	cfg.Self, cfg.Range = wgSelf, wgRange
	if cfg.Logf == nil {
		cfg.Logf = t.Logf
	}
	st, err := NewWGStack(cfg)
	if err != nil {
		t.Fatal(err)
	}
	relayPriv, relayPub := wgKey(t)
	phonePriv, phonePub := wgKey(t)
	dev := device.NewDevice(st, conn.NewStdNetBind(), device.NewLogger(device.LogLevelError, "relay wg: "))
	t.Cleanup(dev.Close)
	if err := dev.IpcSet(fmt.Sprintf("private_key=%s\nlisten_port=0\npublic_key=%s\nallowed_ip=%s/32\n",
		hex.EncodeToString(relayPriv[:]), hex.EncodeToString(phonePub[:]), at)); err != nil {
		t.Fatal(err)
	}
	if err := dev.Up(); err != nil {
		t.Fatal(err)
	}
	got, err := dev.IpcGet()
	if err != nil {
		t.Fatal(err)
	}
	var port string
	for line := range strings.SplitSeq(got, "\n") {
		if v, ok := strings.CutPrefix(line, "listen_port="); ok {
			port = v
		}
	}
	if port == "" || port == "0" {
		t.Fatalf("relay device has no port: %q", got)
	}
	text := fmt.Sprintf(`[Interface]
PrivateKey = %s
Address = %s/32
DNS = %s
MTU = %d

[Peer]
PublicKey = %s
Endpoint = 127.0.0.1:%s
AllowedIPs = %s
`, base64.StdEncoding.EncodeToString(phonePriv[:]), at, wgSelf, phoneMTU,
		base64.StdEncoding.EncodeToString(relayPub[:]), port, wgRange)
	phone, err := wgphone.Up(text)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(phone.Close)
	if err := phone.AwaitHandshake(10 * time.Second); err != nil {
		t.Fatal(err)
	}
	return st, phone
}

// serveOn returns a TCP callback that accepts connections to the given
// addresses and ports, each handled by its function, and resets the rest.
func serveOn(t testing.TB, routes map[netip.AddrPort]func(net.Conn)) func(*WGRequest) {
	return func(req *WGRequest) {
		h, ok := routes[req.To]
		if !ok {
			req.Reset()
			return
		}
		c, err := req.Accept()
		if err != nil {
			t.Logf("accept %s: %v", req.To, err)
			return
		}
		go func() {
			defer c.Close()
			h(c)
		}()
	}
}

func banner(s string) func(net.Conn) {
	return func(c net.Conn) { _, _ = io.WriteString(c, s) }
}

func echo(c net.Conn) { _, _ = io.Copy(c, c) }

// TestWGStackRoutes: one address carries several ports, each answered by
// its own service, and the stack's own address carries more; any other
// address or port is reset at once.
func TestWGStackRoutes(t *testing.T) {
	t3 := netip.MustParseAddrPort("10.98.99.2:3773")
	ssh := netip.MustParseAddrPort("10.98.99.2:22")
	web := netip.MustParseAddrPort("10.98.99.2:8080")
	start := netip.MustParseAddrPort("10.98.99.1:80")
	other := netip.MustParseAddrPort("10.98.99.3:3773")
	_, phone := wgPair(t, WGStackConfig{TCP: serveOn(t, map[netip.AddrPort]func(net.Conn){
		t3:    banner("t3"),
		ssh:   banner("ssh"),
		web:   banner("web"),
		start: banner("start"),
		other: banner("other"),
	})}, 1280)

	read := func(to netip.AddrPort) string {
		t.Helper()
		c, err := phone.Dial("tcp", to.String(), 5*time.Second)
		if err != nil {
			t.Fatalf("dial %s: %v", to, err)
		}
		defer c.Close()
		_ = c.SetDeadline(time.Now().Add(5 * time.Second))
		b, err := io.ReadAll(c)
		if err != nil {
			t.Fatalf("read %s: %v", to, err)
		}
		return string(b)
	}
	// Twice each, and the ports of one address in turn, so a second
	// service on an address never collides with the first.
	for range 2 {
		for to, want := range map[netip.AddrPort]string{t3: "t3", ssh: "ssh", web: "web", start: "start", other: "other"} {
			if got := read(to); got != want {
				t.Fatalf("%s answered %q, want %q", to, got, want)
			}
		}
	}

	for _, to := range []string{"10.98.99.2:80", "10.98.99.2:443", "10.98.99.4:3773", "10.98.99.1:22"} {
		t0 := time.Now()
		c, err := phone.Dial("tcp", to, 5*time.Second)
		if err == nil {
			_ = c.Close()
			t.Fatalf("%s was answered, want a reset", to)
		}
		if d := time.Since(t0); d > time.Second {
			t.Fatalf("%s: reset took %v: %v", to, d, err)
		}
		// A reset that comes before the dial is done reads "reset by peer".
		if !strings.Contains(err.Error(), "refused") && !strings.Contains(err.Error(), "reset by peer") {
			t.Fatalf("%s: %v, want connection refused", to, err)
		}
	}
}

// TestWGStackPortUsedAgain: the stack remembers a connection it closed
// first, and takes no new one from the phone's same port meanwhile. That
// is short (#432): of many connections one after another, some from a
// port used before, each is answered.
func TestWGStackPortUsedAgain(t *testing.T) {
	to := netip.MustParseAddrPort("10.98.99.2:3773")
	_, phone := wgPair(t, WGStackConfig{TCP: serveOn(t, map[netip.AddrPort]func(net.Conn){to: banner("t3")})}, 1280)
	ports, again := map[string]bool{}, 0
	for i := range 1000 {
		c, err := phone.Dial("tcp", to.String(), 5*time.Second)
		if err != nil {
			t.Fatalf("connection %d, %d of them from a port used before: %v", i+1, again, err)
		}
		if from := c.LocalAddr().String(); ports[from] {
			again++
		} else {
			ports[from] = true
		}
		_ = c.SetDeadline(time.Now().Add(5 * time.Second))
		// To the end, so the stack's side closes first.
		if b, err := io.ReadAll(c); err != nil || string(b) != "t3" {
			t.Fatalf("connection %d: %q, %v", i+1, b, err)
		}
		_ = c.Close()
	}
	t.Logf("%d connections came from a port used before", again)
}

// TestWGStackHolds: the callback can keep the phone's connection waiting
// while it decides, longer than the phone's first SYN, and then take it.
func TestWGStackHolds(t *testing.T) {
	to := netip.MustParseAddrPort("10.98.99.5:3773")
	asked := make(chan netip.AddrPort, 4)
	release := make(chan struct{})
	_, phone := wgPair(t, WGStackConfig{TCP: func(req *WGRequest) {
		asked <- req.From
		<-release
		if req.To != to {
			req.Reset()
			return
		}
		c, err := req.Accept()
		if err != nil {
			t.Error(err)
			return
		}
		defer c.Close()
		_, _ = io.WriteString(c, "decided")
	}}, 1280)

	type result struct {
		s   string
		err error
	}
	done := make(chan result, 1)
	go func() {
		c, err := phone.Dial("tcp", to.String(), 20*time.Second)
		if err != nil {
			done <- result{err: err}
			return
		}
		defer c.Close()
		b, err := io.ReadAll(c)
		done <- result{string(b), err}
	}()
	from := <-asked
	if from.Addr() != wgPhone {
		t.Fatalf("asked about a connection from %s, want %s", from, wgPhone)
	}
	select {
	case r := <-done:
		t.Fatalf("connection went through before the decision: %+v", r)
	case <-time.After(2500 * time.Millisecond):
	}
	if len(asked) != 0 {
		t.Fatalf("asked %d more times about one held connection", len(asked))
	}
	close(release)
	r := <-done
	if r.err != nil || r.s != "decided" {
		t.Fatalf("after the decision: %q, %v", r.s, r.err)
	}
}

// TestWGStackDNS: a query to the stack's own address on 53 reaches the
// hook, from the phone, and its answer reaches the phone.
func TestWGStackDNS(t *testing.T) {
	var mu sync.Mutex
	var froms []netip.AddrPort
	_, phone := wgPair(t, WGStackConfig{DNS: func(_ context.Context, from netip.AddrPort, q []byte) []byte {
		mu.Lock()
		froms = append(froms, from)
		mu.Unlock()
		var p dnsmessage.Parser
		h, err := p.Start(q)
		if err != nil {
			return nil
		}
		qu, err := p.Question()
		if err != nil {
			return nil
		}
		b := dnsmessage.NewBuilder(nil, dnsmessage.Header{ID: h.ID, Response: true, Authoritative: true})
		_ = b.StartQuestions()
		_ = b.Question(qu)
		_ = b.StartAnswers()
		if qu.Type == dnsmessage.TypeA && qu.Name.String() == "t3.desktop.kakel." {
			_ = b.AResource(dnsmessage.ResourceHeader{Name: qu.Name, Class: dnsmessage.ClassINET, TTL: 60},
				dnsmessage.AResource{A: [4]byte{10, 98, 99, 2}})
		}
		out, _ := b.Finish()
		return out
	}}, 1280)

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	ips, err := phone.LookupHost(ctx, "t3.desktop.kakel")
	if err != nil {
		t.Fatal(err)
	}
	if len(ips) != 1 || ips[0] != "10.98.99.2" {
		t.Fatalf("t3.desktop.kakel is %v, want 10.98.99.2", ips)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(froms) == 0 || froms[0].Addr() != wgPhone {
		t.Fatalf("hook saw queries from %v, want %s", froms, wgPhone)
	}
}

// TestWGStackFiveMB: a phone at MTU 1280 moves 5 MB whole, each way, to
// a relay at 1420.
func TestWGStackFiveMB(t *testing.T) {
	body := make([]byte, 5<<20)
	if _, err := rand.Read(body); err != nil {
		t.Fatal(err)
	}
	down := netip.MustParseAddrPort("10.98.99.2:3773")
	up := netip.MustParseAddrPort("10.98.99.2:22")
	_, phone := wgPair(t, WGStackConfig{TCP: serveOn(t, map[netip.AddrPort]func(net.Conn){
		down: func(c net.Conn) { _, _ = c.Write(body) },
		up: func(c net.Conn) {
			h := sha256.New()
			_, _ = io.CopyN(h, c, int64(len(body)))
			_, _ = c.Write(h.Sum(nil))
		},
	})}, 1280)
	if mtu := phone.Config.MTU; mtu != 1280 {
		t.Fatalf("phone MTU %d", mtu)
	}

	c, err := phone.Dial("tcp", down.String(), 5*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	_ = c.SetDeadline(time.Now().Add(60 * time.Second))
	got, err := io.ReadAll(c)
	_ = c.Close()
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, body) {
		t.Fatalf("got %d bytes down, want the %d sent", len(got), len(body))
	}

	c, err = phone.Dial("tcp", up.String(), 5*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	_ = c.SetDeadline(time.Now().Add(60 * time.Second))
	if _, err := c.Write(body); err != nil {
		t.Fatal(err)
	}
	sum := make([]byte, sha256.Size)
	if _, err := io.ReadFull(c, sum); err != nil {
		t.Fatal(err)
	}
	if want := sha256.Sum256(body); !bytes.Equal(sum, want[:]) {
		t.Fatal("the 5 MB sent up arrived changed")
	}
}

// TestWGStackConnLimit: with room for two connections, a third is reset
// and logged, a fourth is reset without another log line, the two keep
// going, and one closed makes room again.
func TestWGStackConnLimit(t *testing.T) {
	to := netip.MustParseAddrPort("10.98.99.2:3773")
	var mu sync.Mutex
	var logs []string
	st, phone := wgPair(t, WGStackConfig{
		MaxConns: 2,
		TCP:      serveOn(t, map[netip.AddrPort]func(net.Conn){to: echo}),
		Logf: func(f string, a ...any) {
			mu.Lock()
			logs = append(logs, fmt.Sprintf(f, a...))
			mu.Unlock()
		},
	}, 1280)

	dial := func() (net.Conn, error) { return phone.Dial("tcp", to.String(), 5*time.Second) }
	a, err := dial()
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	b, err := dial()
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	roundTrip(t, a, "a")
	roundTrip(t, b, "b")

	for range 2 {
		refused(t, dial)
	}
	mu.Lock()
	if len(logs) != 1 || !strings.Contains(logs[0], "at their limit") {
		t.Errorf("log %q, want one line about the limit", logs)
	}
	mu.Unlock()

	// The two keep going, with more than a buffer's worth each.
	big := strings.Repeat("x", 3*WGConnBuffer)
	roundTrip(t, a, big)
	roundTrip(t, b, big)

	_ = a.Close()
	waitFor(t, func() bool { return st.Live() == 1 })
	c, err := dial()
	if err != nil {
		t.Fatalf("after one closed: %v", err)
	}
	defer c.Close()
	roundTrip(t, c, "c")
}

// roundTrip sends s on an echoing connection and wants it back.
func roundTrip(t *testing.T, c net.Conn, s string) {
	t.Helper()
	_ = c.SetDeadline(time.Now().Add(5 * time.Second))
	if _, err := io.WriteString(c, s); err != nil {
		t.Fatal(err)
	}
	b := make([]byte, len(s))
	if _, err := io.ReadFull(c, b); err != nil || string(b) != s {
		t.Fatalf("echo %d bytes: got %d, %v", len(s), len(b), err)
	}
}

// refused wants a connection reset: refused at the dial, or reset right
// after the handshake.
func refused(t *testing.T, dial func() (net.Conn, error)) {
	t.Helper()
	c, err := dial()
	if err != nil {
		// A reset that comes before the dial is done reads "reset by peer".
		if !strings.Contains(err.Error(), "refused") && !strings.Contains(err.Error(), "reset by peer") {
			t.Fatalf("dial: %v, want a reset", err)
		}
		return
	}
	defer c.Close()
	_ = c.SetDeadline(time.Now().Add(5 * time.Second))
	_, _ = c.Write([]byte("x"))
	_, err = c.Read(make([]byte, 1))
	var ne net.Error
	if err == nil || errors.As(err, &ne) && ne.Timeout() {
		t.Fatalf("a connection over the limit was kept: %v", err)
	}
}

// TestWGStackTiers: at the defaults, 1024 connections fit and the 1025th
// is refused; the first ones get the big buffers, the later ones the
// small; all of them together stay within the shared cap.
func TestWGStackTiers(t *testing.T) {
	st, err := NewWGStack(WGStackConfig{Self: wgSelf, Range: wgRange})
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	var conns []*wgConn
	defer func() {
		// These have no TCP behind them, so Close mustn't see them.
		for _, c := range conns {
			c.release()
		}
	}()
	bigs := 0
	for i := range WGMaxConns {
		c := &wgConn{s: st}
		buf, err := st.admit(c, &WGRequest{})
		if err != nil {
			t.Fatalf("connection %d: %v", i+1, err)
		}
		switch {
		case buf == WGConnBuffer && bigs == i:
			bigs++
		case buf == WGSmallConnBuffer && bigs > 0:
		default:
			t.Fatalf("connection %d got %d bytes each way after %d big ones", i+1, buf, bigs)
		}
		conns = append(conns, c)
	}
	if _, err := st.admit(&wgConn{s: st}, &WGRequest{}); !errors.Is(err, ErrWGOverCap) {
		t.Fatalf("connection %d: %v, want ErrWGOverCap", WGMaxConns+1, err)
	}
	if st.reserved > WGSharedBuffer {
		t.Fatalf("%d connections hold %d bytes, over the %d cap", WGMaxConns, st.reserved, WGSharedBuffer)
	}
	t.Logf("%d of %d connections got %d KiB each way; %d KiB held of %d", bigs, WGMaxConns, WGConnBuffer>>10, st.reserved>>10, WGSharedBuffer>>10)
	if bigs < 32 {
		t.Fatalf("only %d connections got the big buffers", bigs)
	}
	// One closed makes room for one more.
	conns[0].release()
	c := &wgConn{s: st}
	conns = append(conns, c)
	if _, err := st.admit(c, &WGRequest{}); err != nil {
		t.Fatalf("after one closed: %v", err)
	}
}

// TestWGStackKeepalive: an accepted connection has keepalive on and its
// tier's buffers.
func TestWGStackKeepalive(t *testing.T) {
	to := netip.MustParseAddrPort("10.98.99.2:3773")
	accepted := make(chan net.Conn, 1)
	_, phone := wgPair(t, WGStackConfig{TCP: func(req *WGRequest) {
		if c, err := req.Accept(); err == nil {
			accepted <- c
		}
	}}, 1280)
	pc, err := phone.Dial("tcp", to.String(), 5*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer pc.Close()
	c := (<-accepted).(*wgConn)
	defer c.Close()
	so := c.ep.SocketOptions()
	if !so.GetKeepAlive() {
		t.Error("keepalive is off")
	}
	var idle tcpip.KeepaliveIdleOption
	var every tcpip.KeepaliveIntervalOption
	var user tcpip.TCPUserTimeoutOption
	_ = c.ep.GetSockOpt(&idle)
	_ = c.ep.GetSockOpt(&every)
	_ = c.ep.GetSockOpt(&user)
	count, _ := c.ep.GetSockOptInt(tcpip.KeepaliveCountOption)
	if time.Duration(idle) != wgKeepIdle || time.Duration(every) != wgKeepInterval || count != wgKeepCount || time.Duration(user) != wgUserTimeout {
		t.Errorf("keepalive idle %v, every %v, count %d, user timeout %v", time.Duration(idle), time.Duration(every), count, time.Duration(user))
	}
	if got := so.GetSendBufferSize(); got != WGConnBuffer {
		t.Errorf("send buffer %d, want %d", got, WGConnBuffer)
	}
}

// TestWGStackHalfOpen: SYNs never followed by an ACK hold none of the
// limits, so a real phone's connection still goes through.
func TestWGStackHalfOpen(t *testing.T) {
	to := netip.MustParseAddrPort("10.98.99.2:3773")
	var asked atomic.Int32
	st, phone := wgPair(t, WGStackConfig{MaxConns: 2, TCP: func(req *WGRequest) {
		asked.Add(1)
		c, err := req.Accept()
		if err != nil {
			return
		}
		go func() {
			defer c.Close()
			echo(c)
		}()
	}}, 1280)
	// Raw SYNs from an address no peer has: the SYN-ACKs go nowhere.
	src := netip.MustParseAddr("10.98.99.201")
	for i := range 4 {
		if _, err := st.Write([][]byte{rawSYN(src, uint16(40000+i), to)}, 0); err != nil {
			t.Fatal(err)
		}
	}
	waitFor(t, func() bool { return asked.Load() == 4 })
	for range 2 {
		c, err := phone.Dial("tcp", to.String(), 5*time.Second)
		if err != nil {
			t.Fatalf("with 4 SYNs waiting: %v", err)
		}
		defer c.Close()
		roundTrip(t, c, "through")
	}
}

// rawSYN is an IPv4 TCP SYN from src:port to to.
func rawSYN(src netip.Addr, port uint16, to netip.AddrPort) []byte {
	const tcpLen = header.TCPMinimumSize
	b := make([]byte, header.IPv4MinimumSize+tcpLen)
	ip := header.IPv4(b)
	s, d := tcpip.AddrFrom4(src.As4()), tcpip.AddrFrom4(to.Addr().As4())
	ip.Encode(&header.IPv4Fields{
		TotalLength: uint16(len(b)),
		TTL:         64,
		Protocol:    uint8(header.TCPProtocolNumber),
		SrcAddr:     s,
		DstAddr:     d,
	})
	ip.SetChecksum(^ip.CalculateChecksum())
	tc := header.TCP(b[header.IPv4MinimumSize:])
	tc.Encode(&header.TCPFields{
		SrcPort:    port,
		DstPort:    to.Port(),
		SeqNum:     1,
		DataOffset: tcpLen,
		Flags:      header.TCPFlagSyn,
		WindowSize: 65535,
	})
	sum := header.PseudoHeaderChecksum(header.TCPProtocolNumber, s, d, tcpLen)
	tc.SetChecksum(^tc.CalculateChecksum(sum))
	return b
}

// TestWGStackHoldLimit: a callback that never decides has its
// connection reset at the hold limit, and its context ends.
func TestWGStackHoldLimit(t *testing.T) {
	to := netip.MustParseAddrPort("10.98.99.2:3773")
	returned := make(chan error, 1)
	_, phone := wgPair(t, WGStackConfig{HoldLimit: 300 * time.Millisecond, TCP: func(req *WGRequest) {
		<-req.Context().Done()
		returned <- req.Context().Err()
	}}, 1280)
	t0 := time.Now()
	_, err := phone.Dial("tcp", to.String(), 5*time.Second)
	if err == nil || !strings.Contains(err.Error(), "refused") {
		t.Fatalf("held past the limit: %v, want a reset", err)
	}
	if d := time.Since(t0); d > 3*time.Second {
		t.Fatalf("reset after %v", d)
	}
	if err := <-returned; !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("context ended with %v", err)
	}
}

// TestWGStackCloseHeld: closing the stack ends a held decision's
// context, the stack's goroutines return, and an Accept after Close says
// net.ErrClosed and logs nothing.
func TestWGStackCloseHeld(t *testing.T) {
	to := netip.MustParseAddrPort("10.98.99.2:3773")
	asked := make(chan *WGRequest, 2)
	returned := make(chan struct{}, 2)
	var logs atomic.Int32
	st, phone := wgPair(t, WGStackConfig{
		TCP: func(req *WGRequest) {
			asked <- req
			<-req.Context().Done()
			returned <- struct{}{}
		},
		DNS: func(ctx context.Context, _ netip.AddrPort, _ []byte) []byte {
			<-ctx.Done()
			return nil
		},
		Logf: func(string, ...any) { logs.Add(1) },
	}, 1280)
	go func() {
		if c, err := phone.Dial("tcp", to.String(), 5*time.Second); err == nil {
			_ = c.Close()
		}
	}()
	req := <-asked
	if err := st.Close(); err != nil {
		t.Fatal(err)
	}
	select {
	case <-returned:
	case <-time.After(2 * time.Second):
		t.Fatal("a held callback didn't return after Close")
	}
	waitFor(t, func() bool { return st.busy.Load() == 0 })
	if _, err := req.Accept(); !errors.Is(err, net.ErrClosed) {
		t.Fatalf("Accept after Close: %v, want net.ErrClosed", err)
	}
	if n := logs.Load(); n != 0 {
		t.Fatalf("%d log lines on a closed stack", n)
	}
}

// TestWGStackDNSNotForTests: a wgtest peer's queries never reach the
// hook, though its connections reach the stack.
func TestWGStackDNSNotForTests(t *testing.T) {
	var asked atomic.Int32
	from := make(chan netip.AddrPort, 1)
	_, peer := wgPairAt(t, WGStackConfig{
		DNS: func(context.Context, netip.AddrPort, []byte) []byte {
			asked.Add(1)
			return []byte("answer")
		},
		TCP: func(req *WGRequest) {
			select {
			case from <- req.From:
			default:
			}
			req.Reset()
		},
	}, 1280, netip.MustParseAddr("10.98.97.2"))
	// The stack takes the peer's packets: its connection is asked about.
	_, _ = peer.Dial("tcp", wgSelf.String()+":80", 5*time.Second)
	select {
	case f := <-from:
		if f.Addr() != netip.MustParseAddr("10.98.97.2") {
			t.Fatalf("a connection from %s", f)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the test peer's connection never reached the stack")
	}
	c, err := peer.Dial("udp", wgSelf.String()+":53", 5*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	for range 3 {
		if _, err := c.Write([]byte("query")); err != nil {
			t.Fatal(err)
		}
	}
	_ = c.SetReadDeadline(time.Now().Add(time.Second))
	if n, err := c.Read(make([]byte, 64)); err == nil {
		t.Fatalf("a test peer got a DNS answer of %d bytes", n)
	}
	if n := asked.Load(); n != 0 {
		t.Fatalf("a test peer's queries reached the hook %d times", n)
	}
}

// TestWGStackDNSLimits: a query or an answer over 1232 bytes is dropped,
// and hooks that block free their slots at the timeout.
func TestWGStackDNSLimits(t *testing.T) {
	var calls atomic.Int32
	stop := make(chan struct{})
	t.Cleanup(func() { close(stop) })
	_, phone := wgPair(t, WGStackConfig{DNS: func(ctx context.Context, _ netip.AddrPort, q []byte) []byte {
		calls.Add(1)
		switch q[0] {
		case 'b': // big
			return make([]byte, wgDNSMax+1)
		case 'w': // wait
			<-stop // ignores ctx: the stack must not wait on it
		}
		return []byte("ok")
	}}, 1280)
	c, err := phone.Dial("udp", wgSelf.String()+":53", 5*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	ask := func(q []byte) string {
		t.Helper()
		if _, err := c.Write(q); err != nil {
			t.Fatal(err)
		}
		_ = c.SetReadDeadline(time.Now().Add(time.Second))
		b := make([]byte, 2048)
		n, err := c.Read(b)
		if err != nil {
			return ""
		}
		return string(b[:n])
	}
	if got := ask([]byte("small")); got != "ok" {
		t.Fatalf("a small query: %q", got)
	}
	n := calls.Load()
	if got := ask(append([]byte("s"), make([]byte, wgDNSMax)...)); got != "" || calls.Load() != n {
		t.Fatalf("a query over %d bytes reached the hook: %q", wgDNSMax, got)
	}
	if got := ask([]byte("big")); got != "" {
		t.Fatalf("an answer over %d bytes was sent: %d bytes", wgDNSMax, len(got))
	}
	for range wgDNSAtOnce + 4 {
		if _, err := c.Write([]byte("wait")); err != nil {
			t.Fatal(err)
		}
	}
	time.Sleep(wgDNSTimeout)
	// The waiting queries may reach the stack late on a busy machine, so
	// their slots free late too.
	waitFor(t, func() bool { return ask([]byte("after")) == "ok" })
}

// waitFor waits up to 5 s for ok.
func waitFor(t *testing.T, ok func() bool) {
	t.Helper()
	for end := time.Now().Add(5 * time.Second); !ok(); time.Sleep(10 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatal("timed out")
		}
	}
}

// TestWGStackThroughput measures one connection on loopback, both ends
// wireguard-go, the phone at MTU 1280. It logs Mbit/s each way; with
// KAKEL_WG_THROUGHPUT set, it also fails under that many.
func TestWGStackThroughput(t *testing.T) {
	if testing.Short() {
		t.Skip("throughput")
	}
	const size = 64 << 20
	down := netip.MustParseAddrPort("10.98.99.2:3773")
	up := netip.MustParseAddrPort("10.98.99.2:22")
	chunk := make([]byte, 64<<10)
	_, phone := wgPair(t, WGStackConfig{TCP: serveOn(t, map[netip.AddrPort]func(net.Conn){
		down: func(c net.Conn) {
			for sent := 0; sent < size; sent += len(chunk) {
				if _, err := c.Write(chunk); err != nil {
					return
				}
			}
		},
		up: func(c net.Conn) {
			_, _ = io.CopyN(io.Discard, c, size)
			_, _ = c.Write([]byte{1})
		},
	})}, 1280)

	measure := func(to netip.AddrPort, run func(net.Conn) error) float64 {
		t.Helper()
		c, err := phone.Dial("tcp", to.String(), 5*time.Second)
		if err != nil {
			t.Fatal(err)
		}
		defer c.Close()
		_ = c.SetDeadline(time.Now().Add(2 * time.Minute))
		t0 := time.Now()
		if err := run(c); err != nil {
			t.Fatal(err)
		}
		return float64(size) * 8 / time.Since(t0).Seconds() / 1e6
	}
	dn := measure(down, func(c net.Conn) error {
		n, err := io.Copy(io.Discard, c)
		if err == nil && n != size {
			err = fmt.Errorf("got %d bytes", n)
		}
		return err
	})
	upm := measure(up, func(c net.Conn) error {
		for sent := 0; sent < size; sent += len(chunk) {
			if _, err := c.Write(chunk); err != nil {
				return err
			}
		}
		_, err := io.ReadFull(c, make([]byte, 1))
		return err
	})
	t.Logf("loopback throughput: %.0f Mbit/s down to the phone, %.0f Mbit/s up from it", dn, upm)
	if s := os.Getenv("KAKEL_WG_THROUGHPUT"); s != "" {
		min, err := strconv.ParseFloat(s, 64)
		if err != nil {
			t.Fatal(err)
		}
		if dn < min || upm < min {
			t.Fatalf("under %v Mbit/s", min)
		}
	}
}

// TestWGStackClose: closing the stack closes its connections, and a
// config outside the range is refused.
func TestWGStackClose(t *testing.T) {
	if _, err := NewWGStack(WGStackConfig{Self: netip.MustParseAddr("10.98.100.1"), Range: wgRange}); err == nil {
		t.Fatal("a Self outside Range was taken")
	}
	to := netip.MustParseAddrPort("10.98.99.2:3773")
	accepted := make(chan net.Conn, 1)
	st, phone := wgPair(t, WGStackConfig{TCP: func(req *WGRequest) {
		c, err := req.Accept()
		if err != nil {
			t.Error(err)
			return
		}
		accepted <- c
	}}, 1280)
	pc, err := phone.Dial("tcp", to.String(), 5*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer pc.Close()
	c := <-accepted
	if err := st.Close(); err != nil {
		t.Fatal(err)
	}
	if st.Live() != 0 {
		t.Fatalf("%d connections live after Close", st.Live())
	}
	_ = c.SetReadDeadline(time.Now().Add(5 * time.Second))
	var ne net.Error
	if _, err := c.Read(make([]byte, 1)); err == nil || errors.As(err, &ne) && ne.Timeout() {
		t.Fatalf("read on a closed stack: %v", err)
	}
}

// TestWGStackCloseFromMidAccept: a CloseFrom that lands while Accept is
// between the handshake and taking the connection into its limits still
// cuts it: Accept fails, and the connection holds none of the limits.
func TestWGStackCloseFromMidAccept(t *testing.T) {
	to := netip.MustParseAddrPort("10.98.99.2:3773")
	accepted := make(chan error, 1)
	st, phone := wgPair(t, WGStackConfig{
		TCP: func(req *WGRequest) {
			c, err := req.Accept()
			if err == nil {
				_ = c.Close()
			}
			accepted <- err
		},
	}, 1280)
	st.beforeAdmit = func() { st.CloseFrom(wgPhone) }
	go func() {
		if c, err := phone.Dial("tcp", to.String(), 5*time.Second); err == nil {
			_ = c.Close()
		}
	}()
	select {
	case err := <-accepted:
		if !errors.Is(err, errWGCut) {
			t.Fatalf("Accept after a CloseFrom mid-accept: %v, want errWGCut", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("no connection reached the stack")
	}
	st.mu.Lock()
	live, reserved := len(st.conns), st.reserved
	st.mu.Unlock()
	if live != 0 || reserved != 0 {
		t.Fatalf("after the cut: %d connections, %d bytes reserved; want none", live, reserved)
	}
}

// The stack asks nobody to bring the device up: who makes the device does,
// once. Twice at the same moment, a hub whose port is taken could run on
// another port, and say it was the one asked for.
func TestTheStackDoesNotBringTheDeviceUp(t *testing.T) {
	st, err := NewWGStack(WGStackConfig{Self: wgSelf, Range: wgRange, Logf: t.Logf})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st.Close() }()
	select {
	case e := <-st.Events():
		t.Fatalf("it sent the event %v", e)
	default:
	}
}
