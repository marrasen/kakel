package app

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/netip"
	"path/filepath"
	"runtime"
	"sync"
	"testing"
	"time"

	"github.com/marrasen/kakel/e2e/wgphone"
	"github.com/marrasen/kakel/netmember"
	"github.com/marrasen/kakel/network"
	"github.com/marrasen/kakel/relay"
)

const limitsAt = "10.98.99.2:3773"

// offeringTest is a listTest whose admin kakel has Everything on, and
// offers T3 Code at limitsAt through both relays; phones are the phone's
// two tunnels, up, Home's first.
type offeringTest struct {
	listTest
	phones []*wgphone.Phone
}

func startOfferingTest(t *testing.T) offeringTest {
	t.Helper()
	l := offeringTest{listTest: startListTest(t)}
	a := l.a
	dir := t.TempDir()
	a.serving.hostKey, a.serving.allowed = filepath.Join(dir, "host_key"), filepath.Join(dir, "authorized_keys")
	a.out = &bytes.Buffer{}
	t.Cleanup(func() { _ = a.stopServing() })
	if err := a.serveNetworkOnly(); err != nil {
		t.Fatal(err)
	}
	a.handle(NetworkOffer{Ports: []netmember.Port{{Name: "T3 Code", Addr: lineAt(t, "t3 code here\n")}}})
	waitFor(t, a, "the port offered", func() bool { own := a.net.ports.own.Load(); return own != nil && len(*own) == 1 })
	var via [][]byte
	for _, rl := range a.net.roster.Relays {
		via = append(via, rl.WireGuard.Key)
	}
	// The laptop that made the network is behind: it takes what the
	// kakel signed as it writes.
	l.signs(t, func() error {
		return l.m.SetPhoneAddrs(t.Context(), l.admin, nil, []network.PhoneAddr{
			{Addr: netip.MustParseAddrPort(limitsAt), Device: a.net.info.Device, Port: "T3 Code", Via: via}})
	})
	a.handle(NetworkPhoneCodes{ID: l.id})
	confs := codes(t, a, "pixel's codes")
	a.handle(NetworkPhoneDone{})
	for _, conf := range confs {
		ph := works(t, conf)
		waitFor(t, a, "T3 Code through the relay", func() bool {
			c, err := l.opens(ph)
			if err != nil {
				return false
			}
			_ = c.Close()
			return true
		})
		l.phones = append(l.phones, ph)
	}
	return l
}

// signs makes a change from the laptop, and waits for the kakel to hold
// it.
func (l offeringTest) signs(t *testing.T, change func() error) {
	t.Helper()
	done := make(chan error, 1)
	go func() { done <- change() }()
	var err error
	waitFor(t, l.a, "the change to be signed", func() bool {
		select {
		case err = <-done:
			return true
		default:
			return false
		}
	})
	if err != nil {
		t.Fatal(err)
	}
	newest, err := l.m.Roster()
	if err != nil {
		t.Fatal(err)
	}
	waitFor(t, l.a, "the kakel to hold it", func() bool { return l.a.net.roster.Version >= newest.Version })
}

// opens opens T3 Code through ph, and waits for what it says.
func (l offeringTest) opens(ph *wgphone.Phone) (net.Conn, error) {
	c, err := ph.Dial("tcp", limitsAt, 10*time.Second)
	if err != nil {
		return nil, err
	}
	_ = c.SetDeadline(time.Now().Add(10 * time.Second))
	b := make([]byte, len("t3 code here\n"))
	if _, err := io.ReadFull(c, b); err != nil || string(b) != "t3 code here\n" {
		_ = c.Close()
		return nil, fmt.Errorf("T3 Code said %q, %v", b, err)
	}
	_ = c.SetDeadline(time.Time{})
	return c, nil
}

// A phone with as many connections open as it may have through every
// relay, all to the admin kakel, is still removed by that kakel, and
// every one of them ends within five seconds (S1 of
// review/phones-review.md).
func TestAFullPhoneIsStillRemoved(t *testing.T) {
	l := startOfferingTest(t)
	a := l.a
	var mu sync.Mutex
	var conns []net.Conn
	var filling sync.WaitGroup
	for _, ph := range l.phones {
		filling.Go(func() {
			for i := range relay.WGPhoneConns {
				if i%20 == 19 {
					// Within the phone's rate.
					time.Sleep(1200 * time.Millisecond)
				}
				c, err := l.opens(ph)
				if err != nil {
					t.Logf("connection %d through %v: %v", i+1, ph.Config.Endpoint, err)
					continue
				}
				t.Cleanup(func() { _ = c.Close() })
				mu.Lock()
				conns = append(conns, c)
				mu.Unlock()
			}
		})
	}
	filled := make(chan struct{})
	go func() { filling.Wait(); close(filled) }()
	waitAll(t, "the phone's connections", func() bool {
		select {
		case <-filled:
			return true
		default:
			return false
		}
	}, a)
	if want := 2 * relay.WGPhoneConns; len(conns) != want {
		t.Errorf("the phone has %d connections open, not %d", len(conns), want)
	}
	a.handle(NetworkPhoneRemove{ID: l.id})
	answerAll(t, "Remove pixel from Home?", a)
	by := time.Now().Add(5 * time.Second)
	waitFor(t, a, "pixel gone", func() bool { return len(a.st.Network.Phones) == 0 && a.net.busy == "" })
	open := 0
	for _, c := range conns {
		_ = c.SetReadDeadline(by)
		var ne net.Error
		if _, err := c.Read(make([]byte, 1)); err == nil || errors.As(err, &ne) && ne.Timeout() {
			open++
		}
	}
	if open > 0 {
		t.Errorf("%d of %d connections are open five seconds after the phone was removed", open, len(conns))
	}
}

// stuckRelay is a client of the relay rl, as m, whose connections are
// taken and never answered, as a bad relay could.
func stuckRelay(t *testing.T, m *netmember.Member, rl network.Relay) *relay.NetworkClient {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	var conns []net.Conn
	t.Cleanup(func() {
		_ = ln.Close()
		mu.Lock()
		defer mu.Unlock()
		for _, c := range conns {
			_ = c.Close()
		}
	})
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			mu.Lock()
			conns = append(conns, c)
			mu.Unlock()
		}
	}()
	c := m.ClientOf(rl)
	c.Dial = func(ctx context.Context, network, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, network, ln.Addr().String())
	}
	t.Cleanup(c.Close)
	return c
}

// A bad relay that sends knocks without end and finishes none keeps no
// phone out through the other, starts no goroutines without end, and has
// its places back once the time its relay would wait is over (S3).
func TestABadRelayLeavesTheOtherItsPhones(t *testing.T) {
	l := startOfferingTest(t)
	a := l.a
	bad := stuckRelay(t, a.net.m, a.net.roster.Relays[1])
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	before := runtime.NumGoroutine()
	began := time.Now()
	const knocks = 2000
	for i := range knocks {
		a.phoneKnocked(ctx, a.net.m, bad, fmt.Sprint("ticket", i), l.id, limitsAt)
	}
	took := time.Since(began)
	waitFor(t, a, "the knocks to be under way", func() bool { time.Sleep(500 * time.Millisecond); return true })
	// Each knock has the port's connection, the relay's, and what runs
	// them.
	if n := runtime.NumGoroutine() - before; n > 20*(phoneKnocksMost+phoneRefusalsMost) {
		t.Errorf("%d knocks made %d goroutines", knocks, n)
	}
	if took > 5*time.Second {
		t.Errorf("%d knocks held the control socket up for %v", knocks, took)
	}
	opened := make(chan error, 1)
	go func() {
		c, err := l.opens(l.phones[0])
		if err == nil {
			_ = c.Close()
		}
		opened <- err
	}()
	var err error
	waitFor(t, a, "T3 Code through Home", func() bool {
		select {
		case err = <-opened:
			return true
		default:
			return false
		}
	})
	if err != nil {
		t.Errorf("through Home while picard holds every place it has: %v", err)
	}
	if a.net.phones.takeKnock(bad.Addr) {
		t.Error("picard has a place free: it held none up")
		a.net.phones.giveKnock(bad.Addr, false)
	}
	waitFor(t, a, "picard's places back", func() bool {
		return time.Since(began) > phoneAnswerWithin+3*time.Second
	})
	if !a.net.phones.takeKnock(bad.Addr) {
		t.Errorf("%v after the knocks their places are still held", time.Since(began))
	} else {
		a.net.phones.giveKnock(bad.Addr, false)
	}
}

// TestAPhonesConnectionsTiming logs how long 24 connections opened at once
// take at 7 and at 100 roster versions (S4). Compare its numbers by eye: a
// busy machine would fail any limit on them. Right after the changes the
// kakel is still taking them in, so there a connection that fails is only
// logged; TestStayQueue in relay checks that they don't pile up.
func TestAPhonesConnectionsTiming(t *testing.T) {
	if testing.Short() {
		t.Skip("a timing")
	}
	l := startOfferingTest(t)
	a := l.a
	measure := func(quiet bool) {
		t.Helper()
		held := a.net.roster.Version
		type answer struct {
			took time.Duration
			err  error
		}
		out := make(chan answer, 24)
		began := time.Now()
		for range cap(out) {
			go func() {
				c, err := l.opens(l.phones[0])
				if err == nil {
					_ = c.Close()
				}
				out <- answer{time.Since(began), err}
			}()
		}
		waitFor(t, a, "24 connections", func() bool { return len(out) == cap(out) })
		var first, last time.Duration
		failed := 0
		for i := range cap(out) {
			r := <-out
			if r.err != nil {
				failed++
			}
			if i == 0 {
				first = r.took
			}
			last = max(last, r.took)
		}
		one := time.Now()
		for range 10 {
			_, _ = a.net.m.Roster()
		}
		t.Logf("%d versions: the first of 24 connections after %v, the last after %v, %d failed; one roster read %v",
			held, first.Round(time.Millisecond), last.Round(time.Millisecond), failed, (time.Since(one) / 10).Round(time.Microsecond))
		if failed > 0 && quiet {
			t.Errorf("%d of 24 connections failed at %d versions", failed, held)
		}
	}
	measure(true)
	for on := true; a.net.roster.Version < 100; on = !on {
		l.signs(t, func() error { return l.m.SetPhoneNames(t.Context(), l.admin, on) })
	}
	// The bucket of the phone's rate fills again meanwhile.
	measure(false)
	began := time.Now()
	waitFor(t, a, "the changes to be taken in", func() bool { return time.Since(began) > 10*time.Second })
	measure(true)
}
