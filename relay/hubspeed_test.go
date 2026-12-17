//go:build !js

package relay

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/binary"
	"fmt"
	"io"
	"net"
	"net/netip"
	"os"
	"slices"
	"testing"
	"time"

	"golang.zx2c4.com/wireguard/conn"
)

// How fast kakels reach each other through a hub, with every layer there
// is: QUIC, the TLS inside and the WebSocket, up to the hub and down to the
// other kakel. They only measure, and say nothing about right or wrong, so
// they run when asked:
//
//	KAKEL_HUB_SPEED=1 go test ./relay -count=1 -v -run TestHubSpeed$
//
// TCP and QUIC over the same bad line, which the kernel makes, so both have
// it: 10 ms each way and 1 % of the packets lost between one kakel and the
// hub. Packets have to be single ones of 1500 bytes: the kernel hands TCP's
// on in lumps of many, and a lump would be lost or not as one.
//
//	go test -c -o /tmp/relay.test ./relay
//	unshare -Urn sh -c 'ip link set lo mtu 1500 gso_max_segs 1 up && ethtool -K lo tso off gso off gro off &&
//	  tc qdisc add dev lo root handle 1: prio bands 4 priomap 1 2 2 2 1 2 0 0 1 1 1 1 1 1 1 1 &&
//	  tc qdisc add dev lo parent 1:4 netem delay 10ms loss 1% limit 100000 &&
//	  tc filter add dev lo parent 1: protocol ip u32 match ip dst 127.0.0.9 flowid 1:4 &&
//	  tc filter add dev lo parent 1: protocol ip u32 match ip src 127.0.0.9 flowid 1:4 &&
//	  KAKEL_HUB_SPEED_OVER=127.0.0.9 /tmp/relay.test -test.v -test.run TestHubSpeedOver$'
//
// Between two computers, as through a router, the hub and one kakel run on
// one of them, and say what to run on the other:
//
//	KAKEL_HUB_SPEED_SERVE=:51999 go test ./relay -count=1 -v -timeout 0 -run TestHubSpeedServe

// What the kakel at the other end does with a stream: its first bytes say
// so, and how many bytes go over it.
const (
	speedEcho  = 'e'
	speedTake  = 't'
	speedGive  = 'g'
	speedStall = 's'
)

// speedFar is that kakel.
func speedFar(c net.Conn) {
	defer func() { _ = c.Close() }()
	var ask [9]byte
	if _, err := io.ReadFull(c, ask[:]); err != nil {
		return
	}
	n := int64(binary.BigEndian.Uint64(ask[1:]))
	switch ask[0] {
	case speedEcho:
		_, _ = io.Copy(c, c)
	case speedTake:
		if _, err := io.CopyN(io.Discard, c, n); err == nil {
			_, _ = c.Write([]byte{1})
			_, _ = io.Copy(io.Discard, c)
		}
	case speedGive:
		_, _ = io.CopyN(c, zeros{}, n)
		_, _ = io.Copy(io.Discard, c)
	case speedStall:
		time.Sleep(time.Minute)
	}
}

type zeros struct{}

func (zeros) Read(p []byte) (int, error) { return len(p), nil }

// speedNear measures from the other kakel, c, to device. size is how many
// bytes a copy has.
func speedNear(t *testing.T, what string, c *NetworkClient, device string, size int64) {
	t.Helper()
	in, cancel := context.WithTimeout(context.Background(), 4*time.Minute)
	defer cancel()
	ask := func(in context.Context, kind byte, n int64) net.Conn {
		t.Helper()
		s, err := c.Join(in, device)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := s.Write(binary.BigEndian.AppendUint64([]byte{kind}, uint64(n))); err != nil {
			t.Fatal(err)
		}
		return s
	}
	start := time.Now()
	if _, err := c.Rosters(in, 0); err != nil {
		t.Fatal(err)
	}
	t.Logf("%s: the first request took %v", what, time.Since(start).Round(100*time.Microsecond))

	// up and down copy n bytes, and say how long it took.
	up := func(n int64) time.Duration {
		s := ask(ForCopies(in), speedTake, n)
		defer func() { _ = s.Close() }()
		start := time.Now()
		if _, err := io.CopyN(s, zeros{}, n); err != nil {
			return 0
		}
		if _, err := io.ReadFull(s, make([]byte, 1)); err != nil {
			return 0
		}
		return time.Since(start)
	}
	down := func(n int64) time.Duration {
		s := ask(ForCopies(in), speedGive, n)
		defer func() { _ = s.Close() }()
		start := time.Now()
		if _, err := io.CopyN(io.Discard, s, n); err != nil {
			return 0
		}
		return time.Since(start)
	}
	speed := func(name string, f func(int64) time.Duration) {
		took := f(size)
		if took == 0 {
			t.Fatalf("%s: the copy %s failed", what, name)
		}
		t.Logf("%s: a copy of %d MiB %s: %.1f MB/s", what, size>>20, name, float64(size)/1e6/took.Seconds())
	}
	speed("to the other kakel", up)
	speed("from the other kakel", down)

	typed := ask(in, speedEcho, 0)
	defer func() { _ = typed.Close() }()
	typing := func(beside string) {
		t.Helper()
		var took []time.Duration
		key, back := bytes.Repeat([]byte("k"), 36), make([]byte, 36)
		for range 200 {
			start := time.Now()
			if _, err := typed.Write(key); err != nil {
				t.Fatal(err)
			}
			if _, err := io.ReadFull(typed, back); err != nil {
				t.Fatal(err)
			}
			took = append(took, time.Since(start))
			time.Sleep(10 * time.Millisecond)
		}
		slices.Sort(took)
		r := func(d time.Duration) time.Duration { return d.Round(10 * time.Microsecond) }
		t.Logf("%s: a key and its echo, %s: half within %v, 95%% within %v, the slowest %v", what, beside,
			r(took[len(took)/2]), r(took[len(took)*95/100]), r(took[len(took)-1]))
	}
	typing("with nothing else going on")
	s := ask(ForCopies(in), speedStall, 0)
	stall(t, s)
	typing("beside a copy that stands still")
	// Its Write ends with the connection, after the test is done with it.
	for name, f := range map[string]func(int64) time.Duration{"to": up, "from": down} {
		stop, over := make(chan struct{}), make(chan struct{})
		go func() {
			defer close(over)
			for {
				select {
				case <-stop:
					return
				default:
					f(size / 4)
				}
			}
		}()
		time.Sleep(300 * time.Millisecond)
		typing("beside a busy copy " + name + " the other kakel")
		close(stop)
		<-over
	}
	_ = s.Close()
}

func TestHubSpeed(t *testing.T) {
	if os.Getenv("KAKEL_HUB_SPEED") == "" {
		t.Skip("it only measures: set KAKEL_HUB_SPEED=1")
	}
	n := newOpenHubNet(t, ":0")
	farTCP := &NetworkClient{Addr: n.addr, Pin: n.relay.Pin(), Key: n.server.key}
	t.Cleanup(farTCP.Close)
	far(t, farTCP, speedFar)
	far(t, n.quic(n.desktop.key), speedFar)
	t.Run("TCP", func(t *testing.T) {
		speedNear(t, "TCP, on this computer", n.client(n.laptop.key), n.server.dev.ID, 512<<20)
	})
	t.Run("QUIC", func(t *testing.T) {
		speedNear(t, "QUIC, on this computer", n.quic(n.laptop.key), n.desktop.dev.ID, 512<<20)
	})
	// The same over wireguard-go's own bind, which takes datagrams in
	// batches (registered I/O on Windows), but answers from any address.
	t.Run("QUIC over wireguard-go's bind", func(t *testing.T) {
		wrapBind = func(conn.Bind) conn.Bind { return conn.NewDefaultBind() }
		n := newOpenHubNet(t, ":0")
		wrapBind = nil
		far(t, n.quic(n.desktop.key), speedFar)
		speedNear(t, "QUIC over wireguard-go's bind, on this computer", n.quic(n.laptop.key), n.desktop.dev.ID, 256<<20)
	})
	for _, c := range []struct {
		name string
		size int64
		set  func(*udpWay)
	}{
		{"QUIC, 10 ms each way", 64 << 20, func(w *udpWay) { w.delay = 10 * time.Millisecond }},
		{"QUIC, 10 ms each way and 1 % lost", 16 << 20, func(w *udpWay) { w.delay, w.loss = 10*time.Millisecond, 0.01 }},
		{"QUIC, 10 ms each way on a line of 100 Mbit/s", 32 << 20, func(w *udpWay) {
			w.delay, w.rate, w.queue = 10*time.Millisecond, 100e6/8, 50*time.Millisecond
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			way := newUDPWay(t, n.bound)
			way.set(func() { c.set(way) })
			speedNear(t, c.name, n.over(way.name, n.laptop.key, nil), n.desktop.dev.ID, c.size)
		})
	}
	t.Logf("the hub dropped %d datagrams", n.hub().bind.dropped.Load())
}

// TestHubSpeedOver measures copies to the hub at one address of this
// computer, whose line the kernel makes bad, over TCP and over QUIC.
func TestHubSpeedOver(t *testing.T) {
	at := os.Getenv("KAKEL_HUB_SPEED_OVER")
	if at == "" {
		t.Skip("it only measures: set KAKEL_HUB_SPEED_OVER=<address>")
	}
	n := newOpenHubNet(t, ":0")
	s, _ := n.running()
	ln, err := net.Listen("tcp", net.JoinHostPort(at, "0"))
	if err != nil {
		t.Fatal(err)
	}
	go func() { _ = s.Serve(ln) }()
	far(t, n.client(n.desktop.key), speedFar)
	tcp := &NetworkClient{Addr: ln.Addr().String(), Pin: s.Pin(), Key: n.laptop.key}
	t.Cleanup(tcp.Close)
	udp := n.over(netip.AddrPortFrom(netip.MustParseAddr(at), n.bound.Port()).String(), n.laptop.key, nil)
	const size = 16 << 20
	for round := range 3 {
		for _, c := range []struct {
			what string
			c    *NetworkClient
		}{{"TCP", tcp}, {"QUIC", udp}} {
			for _, kind := range []byte{speedTake, speedGive} {
				in, cancel := context.WithTimeout(context.Background(), 4*time.Minute)
				st, err := c.c.Join(ForCopies(in), n.desktop.dev.ID)
				if err != nil {
					t.Fatal(err)
				}
				start := time.Now()
				_, err = st.Write(binary.BigEndian.AppendUint64([]byte{kind}, size))
				name, done := "to the other kakel", 1
				if kind == speedGive {
					name, done = "from the other kakel", size
				} else if err == nil {
					_, err = io.CopyN(st, zeros{}, size)
				}
				if err == nil {
					_, err = io.CopyN(io.Discard, st, int64(done))
				}
				if err != nil {
					t.Fatalf("%s %s: %v", c.what, name, err)
				}
				t.Logf("round %d, %s: a copy of %d MiB %s: %.2f MB/s", round+1, c.what, size>>20, name, float64(size)/1e6/time.Since(start).Seconds())
				_ = st.Close()
				cancel()
			}
		}
	}
}

// TestHubSpeedServe is the hub and the other kakel of a measurement
// between two computers. Its network is made for it and gone with it.
func TestHubSpeedServe(t *testing.T) {
	listen := os.Getenv("KAKEL_HUB_SPEED_SERVE")
	if listen == "" {
		t.Skip("it serves a measurement: set KAKEL_HUB_SPEED_SERVE=:<port>")
	}
	n := newOpenHubNet(t, listen)
	s, _ := n.running()
	far(t, n.quic(n.desktop.key), speedFar)
	token := base64.RawURLEncoding.EncodeToString(slices.Concat(n.door, s.Pin(), n.laptop.key.Seed(), []byte(n.desktop.dev.ID)))
	fmt.Printf("\nOn the other computer, with this one's address or the router's:\n\n"+
		"  KAKEL_HUB_SPEED_AT=<address>:%d KAKEL_HUB_SPEED_TOKEN=%s <the same program> -test.v -test.count=1 -test.run TestHubSpeedFrom\n\n"+
		"Ctrl+C ends it.\n", n.bound.Port(), token)
	select {}
}

// TestHubSpeedFrom measures to TestHubSpeedServe on another computer.
func TestHubSpeedFrom(t *testing.T) {
	at := os.Getenv("KAKEL_HUB_SPEED_AT")
	if at == "" {
		t.Skip("it measures to another computer: TestHubSpeedServe there says how")
	}
	b, err := base64.RawURLEncoding.DecodeString(os.Getenv("KAKEL_HUB_SPEED_TOKEN"))
	if err != nil || len(b) <= 96 {
		t.Fatal("KAKEL_HUB_SPEED_TOKEN is not what the other computer printed")
	}
	pool := &HubPool{}
	defer pool.Close()
	c := &NetworkClient{Addr: "relay.invalid:1", Pin: b[32:64], Key: ed25519.NewKeyFromSeed(b[64:96]), Hub: &HubWay{Addr: at, Door: b[:32], Pool: pool}}
	defer c.Close()
	speedNear(t, "QUIC to "+at, c, string(b[96:]), 64<<20)
}
