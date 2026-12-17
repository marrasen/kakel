package app

import (
	"bytes"
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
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
	"github.com/marrasen/kakel/internal/longtest"
	"github.com/marrasen/kakel/internal/stallproxy"
	"github.com/marrasen/kakel/internal/testhome"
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
	return startOfferingTestBehind(t, func(addr string) string { return addr })
}

// startOfferingTestBehind is startOfferingTest, with picard's address as
// behind gives it.
func startOfferingTestBehind(t *testing.T, behind func(addr string) string) offeringTest {
	t.Helper()
	l := offeringTest{listTest: startListTestBehind(t, behind)}
	a := l.a
	dir := testhome.Dir(t)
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

// handled is a knock's behind with nothing to wait for.
func handled() <-chan struct{} {
	ch := make(chan struct{})
	close(ch)
	return ch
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
		a.phoneKnocked(ctx, a.net.m, bad, fmt.Sprint("ticket", i), l.id, limitsAt, handled())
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
	longtest.Only(t, "a timing, to read by eye")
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

// stallableTest is an offeringTest that reaches picard through a proxy that
// can stall it. home and picard are clients of the relays as the laptop that
// made the network, past the proxy.
type stallableTest struct {
	offeringTest
	proxy        *stallproxy.Proxy
	home, picard *relay.NetworkClient
}

func startStallableTest(t *testing.T) stallableTest {
	t.Helper()
	var l stallableTest
	var real string
	l.offeringTest = startOfferingTestBehind(t, func(addr string) string {
		real = addr
		var err error
		if l.proxy, err = stallproxy.New(addr); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(l.proxy.Close)
		return l.proxy.Addr()
	})
	rls := l.a.net.roster.Relays
	past := rls[1]
	past.Address = real
	l.home, l.picard = l.m.ClientOf(rls[0]), l.m.ClientOf(past)
	t.Cleanup(l.home.Close)
	t.Cleanup(l.picard.Close)
	// The laptop has what the last steps signed.
	if _, _, err := l.m.Sync(t.Context(), l.home, 0); err != nil {
		t.Fatal(err)
	}
	return l
}

// after signs the version after r, changed by edit.
func (l stallableTest) after(t *testing.T, r *network.Roster, edit func(*network.Roster)) (network.SignedRoster, *network.Roster) {
	t.Helper()
	next := r.Next()
	edit(&next)
	s, back, err := network.Sign(next, l.admin)
	if err != nil {
		t.Fatal(err)
	}
	return s, back
}

func push(t *testing.T, c *relay.NetworkClient, base *network.Roster, v network.SignedRoster) {
	t.Helper()
	if _, err := c.PushRosters(t.Context(), relay.RosterPush{Base: base.Version, Rosters: []network.SignedRoster{v}}); err != nil {
		t.Fatal(err)
	}
}

// opensWhile is opens, while the program runs, and how long it took.
func (l offeringTest) opensWhile(t *testing.T, ph *wgphone.Phone) (net.Conn, time.Duration, error) {
	t.Helper()
	type answer struct {
		c    net.Conn
		took time.Duration
		err  error
	}
	out := make(chan answer, 1)
	go func() {
		began := time.Now()
		c, err := l.opens(ph)
		out <- answer{c, time.Since(began), err}
	}()
	var got answer
	waitFor(t, l.a, "T3 Code through the relay", func() bool {
		select {
		case got = <-out:
			return true
		default:
			return false
		}
	})
	if got.c != nil {
		t.Cleanup(func() { _ = got.c.Close() })
	}
	return got.c, got.took, got.err
}

// ended waits for c to end.
func ended(t *testing.T, a *app, c net.Conn, within time.Duration) {
	t.Helper()
	out := make(chan error, 1)
	go func() {
		_ = c.SetReadDeadline(time.Now().Add(within))
		_, err := c.Read(make([]byte, 1))
		out <- err
	}()
	var err error
	waitFor(t, a, "the stream's end", func() bool {
		select {
		case err = <-out:
			return true
		default:
			return false
		}
	})
	var ne net.Error
	if err == nil || errors.As(err, &ne) && ne.Timeout() {
		t.Errorf("the removed phone's stream is open after %v: %v", within, err)
	}
}

// picard says the roster changed and never answers the sync, stalled before
// its TLS handshake or after it, and then Home says so too. The phone goes on
// through Home, and removing it there takes seconds. Before, each took until
// picard was given up on, a minute on.
func TestAStalledRelayLeavesTheOtherItsPhones(t *testing.T) {
	for _, c := range []struct {
		name string
		how  stallproxy.How
	}{{"before TLS", stallproxy.BeforeTLS}, {"after TLS", stallproxy.AfterTLS}} {
		t.Run(c.name, func(t *testing.T) {
			l := startStallableTest(t)
			a := l.a
			r, err := l.m.Roster()
			if err != nil {
				t.Fatal(err)
			}
			v, _ := l.after(t, r, func(r *network.Roster) { r.PhoneNames = !r.PhoneNames })
			l.proxy.Stall(c.how)
			push(t, l.picard, r, v)
			waitFor(t, a, "the sync with picard to stall", func() bool { return l.proxy.Stalled() > 0 })
			push(t, l.home, r, v)

			var conns []net.Conn
			for i := range 3 {
				conn, took, err := l.opensWhile(t, l.phones[0])
				t.Logf("through Home, %d: %v after %v", i+1, err, took)
				if err != nil {
					t.Errorf("through Home while picard stalls: %v", err)
					continue
				}
				conns = append(conns, conn)
			}
			began := time.Now()
			a.handle(NetworkPhoneRemove{ID: l.id})
			answerAll(t, "Remove pixel from Home?", a)
			yes := time.Now()
			homeDropped := func() bool {
				p, err := l.home.Rosters(t.Context(), 0)
				if err != nil || len(p.Rosters) == 0 {
					return false
				}
				var last struct {
					Phones []jsontext.Value `json:"phones"`
				}
				err = json.Unmarshal(p.Rosters[len(p.Rosters)-1].Data, &last)
				return err == nil && len(last.Phones) == 0
			}
			waitFor(t, a, "Home to drop the phone", homeDropped)
			t.Logf("Home dropped the phone %v after Yes, %v after it was asked", time.Since(yes), time.Since(began))
			for _, conn := range conns {
				// Before, a minute.
				ended(t, a, conn, 18*time.Second)
			}
			waitAll(t, "the word that picard still has it", func() bool {
				return l.said.has("pixel's key still works on a relay")
			}, a)
		})
	}
}

// A knock passes a sync that stalls: it is let in by the roster held here,
// and its stream ends once the sync brings one without the phone. One a
// roster held here forbids is never let in.
func TestAKnockPastAStalledSync(t *testing.T) {
	l := startStallableTest(t)
	a := l.a
	r, err := l.m.Roster()
	if err != nil {
		t.Fatal(err)
	}
	v, next := l.after(t, r, func(r *network.Roster) { r.PhoneNames = !r.PhoneNames })
	w, _ := l.after(t, next, func(r *network.Roster) { r.Phones, r.PhoneAddrs = nil, nil })
	a.net.mu.Lock()
	held := true
	defer func() {
		if held {
			a.net.mu.Unlock()
		}
	}()
	push(t, l.home, r, v)
	push(t, l.picard, r, v)
	push(t, l.picard, next, w)
	conn, took, err := l.opensWhile(t, l.phones[0])
	if err != nil {
		t.Fatalf("a knock behind a stalled sync: %v after %v", err, took)
	}
	held = false
	a.net.mu.Unlock()
	ended(t, a, conn, 15*time.Second)
	now, err := a.net.m.Roster()
	if err != nil || len(now.Phones) != 0 {
		t.Fatalf("the kakel holds %d phones, %v", len(now.Phones), err)
	}
	// A sync the relay told of may bring the phone back: until then it
	// stays out.
	stalled := make(chan struct{})
	rl := now.Relays[0]
	c := a.net.m.ClientOf(rl)
	defer c.Close()
	if ps := a.phoneKnock(t.Context(), a.net.m, c, "ticket", l.id, limitsAt, stalled); ps != nil {
		t.Error("a phone the roster held forbids was let in past a stalled sync")
	}
}

// A port that hangs, and then a relay that stalls the refusal, hold a knock
// no longer than its relay waits for it.
func TestAHangingPortAndAStalledRelayFitOneKnock(t *testing.T) {
	l := startOfferingTest(t)
	a := l.a
	bad := stuckRelay(t, a.net.m, a.net.roster.Relays[1])
	hung := make(chan struct{}, 1)
	a.net.ports.dial = func(ctx context.Context, _, _ string) (net.Conn, error) {
		hung <- struct{}{}
		<-ctx.Done()
		return nil, ctx.Err()
	}
	began := time.Now()
	if ps := a.phoneKnock(t.Context(), a.net.m, bad, "ticket", l.id, limitsAt, handled()); ps != nil {
		t.Fatal("a port that hangs got a stream")
	}
	took := time.Since(began)
	if len(hung) != 1 {
		t.Fatal("the port was never dialled")
	}
	// Were the refusal given a time of its own, it would take 12 s or more.
	if took > phoneAnswerWithin+3500*time.Millisecond {
		t.Errorf("the knock took %v, not %v", took, phoneAnswerWithin)
	}
}

// A phone's stream ends as soon as a roster without the phone is kept here,
// though the sync that brought it goes on, as one whose relay then stalls
// does for up to a minute.
func TestAStreamEndsAsTheRosterIsKept(t *testing.T) {
	l := startStallableTest(t)
	a := l.a
	conn, _, err := l.opensWhile(t, l.phones[0])
	if err != nil {
		t.Fatal(err)
	}
	r, err := a.net.m.Roster()
	if err != nil {
		t.Fatal(err)
	}
	v, _ := l.after(t, r, func(r *network.Roster) { r.Phones, r.PhoneAddrs = nil, nil })
	// The sync has the turn from here to the end, and no relay was told. The
	// program doesn't run either: it would look again at the streams.
	a.net.mu.Lock()
	defer a.net.mu.Unlock()
	if err := a.net.m.Store.PutRoster(v); err != nil {
		t.Fatal(err)
	}
	_ = conn.SetReadDeadline(time.Now().Add(15 * time.Second))
	_, err = conn.Read(make([]byte, 1))
	var ne net.Error
	if err == nil || errors.As(err, &ne) && ne.Timeout() {
		t.Errorf("the stream is open: %v", err)
	}
}

// A relay a step was cut off with and gave up on is synced in full a little
// later, though it says nothing of its own accord and nothing else changes.
func TestARelayLeftBehindIsSynced(t *testing.T) {
	l := startStallableTest(t)
	a := l.a
	addr := l.proxy.Addr()
	synced := func() bool { rh := a.net.relays[addr]; return rh != nil && rh.synced }
	waitFor(t, a, "picard to be synced", synced)
	// Past the sync the last change asked for.
	quiet := time.Now().Add(3 * time.Second)
	waitFor(t, a, "a quiet moment", func() bool { return time.Now().After(quiet) })
	// picard lacks a version the kakel and Home hold, and nothing tells it.
	r, err := a.net.m.Roster()
	if err != nil {
		t.Fatal(err)
	}
	v, next := l.after(t, r, func(r *network.Roster) { r.PhoneNames = !r.PhoneNames })
	a.net.mu.Lock()
	err = a.net.m.Store.PutRoster(v)
	a.net.mu.Unlock()
	if err != nil {
		t.Fatal(err)
	}
	stuck := stuckRelay(t, a.net.m, a.net.roster.Relays[1])
	go func() {
		_ = a.net.mu.Do(t.Context(), func(ctx context.Context) error {
			return netmember.Part(ctx, 5*time.Second, addr, func(ctx context.Context) error {
				go func() { a.net.mu.Lock(); a.net.mu.Unlock() }() //nolint:staticcheck // Waiting for it is what cuts the part off.
				_, err := stuck.Rosters(ctx, 0)
				return err
			})
		})
	}()
	waitFor(t, a, "picard to be given the version", func() bool {
		p, err := l.picard.Rosters(t.Context(), next.Version-1)
		return err == nil && len(p.Rosters) > 0
	})
}
