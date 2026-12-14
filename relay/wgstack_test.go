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
	"testing"
	"time"

	"golang.org/x/crypto/curve25519"
	"golang.org/x/net/dns/dnsmessage"
	"golang.zx2c4.com/wireguard/conn"
	"golang.zx2c4.com/wireguard/device"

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
	dev := device.NewDevice(st, conn.NewDefaultBind(), device.NewLogger(device.LogLevelError, "relay wg: "))
	t.Cleanup(dev.Close)
	if err := dev.IpcSet(fmt.Sprintf("private_key=%s\nlisten_port=0\npublic_key=%s\nallowed_ip=%s/32\n",
		hex.EncodeToString(relayPriv[:]), hex.EncodeToString(phonePub[:]), wgPhone)); err != nil {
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
`, base64.StdEncoding.EncodeToString(phonePriv[:]), wgPhone, wgSelf, phoneMTU,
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
		if !strings.Contains(err.Error(), "refused") {
			t.Fatalf("%s: %v, want connection refused", to, err)
		}
	}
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
	_, phone := wgPair(t, WGStackConfig{DNS: func(from netip.AddrPort, q []byte) []byte {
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

// TestWGStackSharedCap: with room for two connections, a third is reset
// and logged, the two keep going, and one closed makes room again.
func TestWGStackSharedCap(t *testing.T) {
	const buf = 64 << 10
	to := netip.MustParseAddrPort("10.98.99.2:3773")
	var mu sync.Mutex
	var logs []string
	st, phone := wgPair(t, WGStackConfig{
		ConnBuffer:   buf,
		SharedBuffer: 2 * 2 * buf,
		TCP:          serveOn(t, map[netip.AddrPort]func(net.Conn){to: echo}),
		Logf: func(f string, a ...any) {
			mu.Lock()
			logs = append(logs, fmt.Sprintf(f, a...))
			mu.Unlock()
		},
	}, 1280)

	dial := func() (net.Conn, error) { return phone.Dial("tcp", to.String(), 5*time.Second) }
	roundTrip := func(c net.Conn, s string) {
		t.Helper()
		_ = c.SetDeadline(time.Now().Add(5 * time.Second))
		if _, err := io.WriteString(c, s); err != nil {
			t.Fatal(err)
		}
		b := make([]byte, len(s))
		if _, err := io.ReadFull(c, b); err != nil || string(b) != s {
			t.Fatalf("echo %q: %q, %v", s, b, err)
		}
	}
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
	roundTrip(a, "a")
	roundTrip(b, "b")

	if c, err := dial(); err == nil {
		_ = c.Close()
		t.Fatal("a third connection was taken over the cap")
	} else if !strings.Contains(err.Error(), "refused") {
		t.Fatalf("third connection: %v, want a reset", err)
	}
	mu.Lock()
	if len(logs) != 1 || !strings.Contains(logs[0], "over their") {
		t.Errorf("log %q, want one line about the cap", logs)
	}
	mu.Unlock()

	// The two keep going, with more than a buffer's worth each.
	big := strings.Repeat("x", 3*buf)
	roundTrip(a, big)
	roundTrip(b, big)

	_ = a.Close()
	waitFor(t, func() bool { return st.Live() == 1 })
	c, err := dial()
	if err != nil {
		t.Fatalf("after one closed: %v", err)
	}
	defer c.Close()
	roundTrip(c, "c")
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
	if _, err := c.Read(make([]byte, 1)); err == nil || errors.Is(err, io.ErrNoProgress) {
		t.Fatalf("read on a closed stack: %v", err)
	}
}
