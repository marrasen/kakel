//go:build !js

package relay

import (
	"context"
	"fmt"
	"net"
	"net/netip"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// TestWGStackPhoneConnsCountHeld: a phone's limit counts the requests
// waiting for a decision with the connections open. With three held, a
// fourth is reset, and once they end the phone opens one again.
func TestWGStackPhoneConnsCountHeld(t *testing.T) {
	held := netip.MustParseAddrPort("10.98.99.2:1")
	open := netip.MustParseAddrPort("10.98.99.2:2")
	var asked atomic.Int32
	var mu sync.Mutex
	var logs []string
	st, phone := wgPair(t, WGStackConfig{
		PhoneConns: 3,
		// Not 1 s: the phone resends its SYN after 1 s, and a hold
		// limit at the same moment made the test flaky.
		HoldLimit: 2500 * time.Millisecond,
		TCP: func(req *WGRequest) {
			if req.To == held {
				asked.Add(1)
				<-req.Context().Done()
				return
			}
			serveOn(t, map[netip.AddrPort]func(net.Conn){open: echo})(req)
		},
		Logf: func(f string, a ...any) {
			mu.Lock()
			logs = append(logs, fmt.Sprintf(f, a...))
			mu.Unlock()
		},
	}, 1280)
	for range 3 {
		go func() {
			if c, err := phone.Dial("tcp", held.String(), 5*time.Second); err == nil {
				_ = c.Close()
			}
		}()
	}
	waitFor(t, func() bool { return asked.Load() == 3 })
	refused(t, func() (net.Conn, error) { return phone.Dial("tcp", open.String(), 5*time.Second) })
	mu.Lock()
	if len(logs) != 1 || !strings.Contains(logs[0], "holds 3 connections") {
		t.Errorf("log %q, want one line about the phone's limit", logs)
	}
	mu.Unlock()
	// The held ones end at the hold limit, and give their places back.
	waitFor(t, func() bool {
		st.mu.Lock()
		defer st.mu.Unlock()
		return st.perPhone[wgPhone] == 0
	})
	c, err := phone.Dial("tcp", open.String(), 5*time.Second)
	if err != nil {
		t.Fatalf("after the held ones ended: %v", err)
	}
	defer c.Close()
	roundTrip(t, c, "back")
	st.mu.Lock()
	if n := st.perPhone[wgPhone]; n != 1 {
		t.Errorf("one open connection counts %d", n)
	}
	st.mu.Unlock()
	_ = c.Close()
	waitFor(t, func() bool {
		st.mu.Lock()
		defer st.mu.Unlock()
		return len(st.perPhone) == 0
	})
}

// TestWGStackPhoneRate: past its burst a phone's new connections are
// reset, and the bucket fills again with time.
func TestWGStackPhoneRate(t *testing.T) {
	to := netip.MustParseAddrPort("10.98.99.2:3773")
	_, phone := wgPair(t, WGStackConfig{
		PhoneRate:  2,
		PhoneBurst: 3,
		TCP:        serveOn(t, map[netip.AddrPort]func(net.Conn){to: echo}),
	}, 1280)
	dial := func() (net.Conn, error) { return phone.Dial("tcp", to.String(), 5*time.Second) }
	for i := range 3 {
		c, err := dial()
		if err != nil {
			t.Fatalf("connection %d within the burst: %v", i+1, err)
		}
		_ = c.Close()
	}
	refused(t, dial)
	time.Sleep(time.Second)
	c, err := dial()
	if err != nil {
		t.Fatalf("a second on: %v", err)
	}
	_ = c.Close()
}

// TestWGStackDNSRate: past DNSRate a phone's queries are dropped.
func TestWGStackDNSRate(t *testing.T) {
	var calls atomic.Int32
	_, phone := wgPair(t, WGStackConfig{DNSRate: 5, DNS: func(context.Context, netip.AddrPort, []byte) []byte {
		calls.Add(1)
		return []byte("ok")
	}}, 1280)
	c, err := phone.Dial("udp", wgSelf.String()+":53", 5*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	for range 30 {
		if _, err := c.Write([]byte("q")); err != nil {
			t.Fatal(err)
		}
	}
	time.Sleep(500 * time.Millisecond)
	// Five in the burst, and maybe a few more as the bucket fills.
	if n := calls.Load(); n < 5 || n > 9 {
		t.Fatalf("%d of 30 queries reached the hook, want about 5", n)
	}
}
