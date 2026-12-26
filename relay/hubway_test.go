//go:build !js

package relay

import (
	"bytes"
	"math/rand/v2"
	"net"
	"net/netip"
	"slices"
	"sync"
	"testing"
	"time"
)

// udpWay is a network between kakels and a hub, in this process: a router
// each kakel goes out through on a port of its own. It can be slow, lose
// datagrams, have a slow line, go quiet, and give out other ports.
type udpWay struct {
	t    *testing.T
	in   *net.UDPConn
	to   netip.AddrPort
	name string

	mu sync.Mutex
	// outs are the router's sockets to the hub, by kakel.
	outs map[netip.AddrPort]*net.UDPConn
	all  []*net.UDPConn
	// Each way: how long it takes, which share is lost, and how many bytes
	// go through in a second with at most queue waiting. 0 is no limit.
	delay time.Duration
	loss  float64
	rate  int
	queue time.Duration
	free  [2]time.Time
	// toHub and fromHub see each datagram, and drop those they say no to.
	toHub, fromHub func([]byte) bool
	longest        int
	count          int
	// marks are the marks of drained that came.
	marks int
}

// wayMark is a datagram that the router keeps for itself (drained).
const wayMark = "the router's own mark"

// drained waits until the router read all that the hub sent before: what is on
// this computer comes in the order it was sent.
func (w *udpWay) drained() {
	w.t.Helper()
	w.mu.Lock()
	outs, want := slices.Clone(w.all), w.marks+len(w.all)
	w.mu.Unlock()
	for _, c := range outs {
		if _, err := w.in.WriteToUDPAddrPort([]byte(wayMark), c.LocalAddr().(*net.UDPAddr).AddrPort()); err != nil {
			w.t.Fatal(err)
		}
	}
	for start := time.Now(); ; time.Sleep(time.Millisecond) {
		w.mu.Lock()
		came := w.marks
		w.mu.Unlock()
		if came >= want {
			return
		}
		if time.Since(start) > 10*time.Second {
			w.t.Fatalf("the router read %d marks of %d", came, want)
		}
	}
}

func newUDPWay(t *testing.T, to netip.AddrPort) *udpWay {
	t.Helper()
	in, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	_ = in.SetReadBuffer(hubBuffer)
	_ = in.SetWriteBuffer(hubBuffer)
	w := &udpWay{t: t, in: in, to: to, name: in.LocalAddr().String(), outs: map[netip.AddrPort]*net.UDPConn{}}
	t.Cleanup(func() {
		_ = in.Close()
		w.mu.Lock()
		defer w.mu.Unlock()
		for _, c := range w.all {
			_ = c.Close()
		}
	})
	go func() {
		send := newLate(func(d []byte, from netip.AddrPort) {
			if c := w.out(from); c != nil {
				_, _ = c.WriteToUDPAddrPort(d, w.to)
			}
		})
		defer send.close()
		buf := make([]byte, 4096)
		for {
			n, from, err := in.ReadFromUDPAddrPort(buf)
			if err != nil {
				return
			}
			if at, ok := w.pass(0, buf[:n]); ok {
				send.add(at, buf[:n], from)
			}
		}
	}()
	return w
}

// out is the router's socket for the kakel at from.
func (w *udpWay) out(from netip.AddrPort) *net.UDPConn {
	w.mu.Lock()
	defer w.mu.Unlock()
	if c := w.outs[from]; c != nil {
		return c
	}
	c, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		return nil
	}
	_ = c.SetReadBuffer(hubBuffer)
	w.outs[from] = c
	w.all = append(w.all, c)
	go func() {
		send := newLate(func(d []byte, to netip.AddrPort) { _, _ = w.in.WriteToUDPAddrPort(d, to) })
		defer send.close()
		buf := make([]byte, 4096)
		for {
			n, _, err := c.ReadFromUDPAddrPort(buf)
			if err != nil {
				return
			}
			if at, ok := w.pass(1, buf[:n]); ok {
				send.add(at, buf[:n], from)
			}
		}
	}()
	return c
}

// pass says when d arrives, going way (0 to the hub, 1 from it), or that
// it is lost.
func (w *udpWay) pass(way int, d []byte) (time.Time, bool) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if string(d) == wayMark {
		w.marks++
		return time.Time{}, false
	}
	w.longest = max(w.longest, len(d))
	w.count++
	see := w.toHub
	if way == 1 {
		see = w.fromHub
	}
	if see != nil && !see(bytes.Clone(d)) {
		return time.Time{}, false
	}
	if w.loss > 0 && rand.Float64() < w.loss {
		return time.Time{}, false
	}
	at := time.Now()
	if w.rate > 0 {
		if w.free[way].Before(at) {
			w.free[way] = at
		}
		if w.free[way].Sub(at) > w.queue {
			return time.Time{}, false
		}
		w.free[way] = w.free[way].Add(time.Duration(len(d)+28) * time.Second / time.Duration(w.rate))
		at = w.free[way]
	}
	return at.Add(w.delay), true
}

// set changes the way under its lock.
func (w *udpWay) set(f func()) {
	w.mu.Lock()
	defer w.mu.Unlock()
	f()
}

// quiet has the way lose everything, or nothing again.
func (w *udpWay) quiet(on bool) {
	w.set(func() {
		w.toHub, w.fromHub = nil, nil
		if on {
			w.toHub = func([]byte) bool { return false }
			w.fromHub = w.toHub
		}
	})
}

// newPorts has the router forget its ports and take others.
func (w *udpWay) newPorts() {
	w.set(func() {
		for _, c := range w.outs {
			_ = c.Close()
		}
		w.outs = map[netip.AddrPort]*net.UDPConn{}
	})
}

// late sends datagrams on in order, each at its time.
type late struct {
	in chan lateOne
}

type lateOne struct {
	at time.Time
	d  []byte
	to netip.AddrPort
}

func newLate(send func([]byte, netip.AddrPort)) *late {
	l := &late{in: make(chan lateOne, 1<<16)}
	go func() {
		for o := range l.in {
			time.Sleep(time.Until(o.at))
			send(o.d, o.to)
		}
	}()
	return l
}

func (l *late) add(at time.Time, d []byte, to netip.AddrPort) {
	select {
	case l.in <- lateOne{at, bytes.Clone(d), to}:
	default:
	}
}

func (l *late) close() { close(l.in) }
