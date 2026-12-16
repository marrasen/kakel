//go:build !js

package relay

import (
	"context"
	"fmt"
	"net"
	"net/netip"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/marrasen/kakel/e2e/wgphone"
	"github.com/marrasen/kakel/network"
)

// phones adds count phones beside pixel to the roster, at 10.98.98.10 and
// up, and turns their tunnels on.
func (n *carryNet) phones(count int) []*wgphone.Phone {
	n.t.Helper()
	var all []testPhone
	for i := range count {
		all = append(all, newTestPhone(n.t, fmt.Sprintf("10.98.98.%d", 10+i)))
	}
	n.push(func(r *network.Roster) {
		for _, p := range all {
			r.Phones = append(r.Phones, p.entry())
		}
	})
	var out []*wgphone.Phone
	for _, p := range all {
		out = append(out, n.handshaken(p))
	}
	return out
}

// handshaken turns p's tunnel on, and waits for its handshake.
func (n *carryNet) handshaken(p testPhone) *wgphone.Phone {
	n.t.Helper()
	ph := n.up(p)
	if err := ph.AwaitHandshake(5 * time.Second); err != nil {
		n.t.Fatal(err)
	}
	return ph
}

// fill opens count connections to SSH through ph, within the phone's
// rate, and is those that came through.
func fill(t *testing.T, ph *wgphone.Phone, count int) []net.Conn {
	t.Helper()
	var out []net.Conn
	for i := range count {
		if i > 0 && i%(WGPhoneBurst/2) == 0 {
			time.Sleep(time.Second)
		}
		c, err := ph.Dial("tcp", sshAt, 10*time.Second)
		if err != nil {
			t.Logf("connection %d: %v", i+1, err)
			continue
		}
		t.Cleanup(func() { _ = c.Close() })
		out = append(out, c)
	}
	return out
}

// A phone with as many connections open as it may have doesn't keep the
// kakel they go to from anything of its own at the relay: its control
// socket, the roster, the records, the keys, its events, another kakel's
// stream, and above all the roster without that phone, which ends them
// all within five seconds (S1 of review/phones-review.md).
func TestWGFullPhoneCantKeepItsKakelOut(t *testing.T) {
	n := newCarryNet(t)
	n.kakel(n.desktop, true, "")
	conns := fill(t, n.handshaken(n.pixel), WGPhoneConns)
	if len(conns) != WGPhoneConns {
		t.Errorf("the phone has %d connections open, not %d", len(conns), WGPhoneConns)
	}
	desk := n.client(n.desktop.key)
	if _, err := desk.Rosters(ctx(t), 0); err != nil {
		t.Errorf("the kakel reads the roster: %v", err)
	}
	if _, err := desk.Records(ctx(t), 0); err != nil {
		t.Errorf("the kakel reads the records: %v", err)
	}
	if _, err := desk.Keys(ctx(t)); err != nil {
		t.Errorf("the kakel reads the keys: %v", err)
	}
	// Its control socket opens again, and the relay's events come down it.
	ctl, err := desk.Control(ctx(t))
	if err != nil {
		t.Errorf("the kakel's control socket: %v", err)
	} else {
		if _, err := ctl.Next(ctx(t)); err != nil {
			t.Errorf("its first event: %v", err)
		}
		_ = ctl.Close()
	}
	v, r := n.next(n.cur, n.admin, func(r *network.Roster) { r.Phones = nil })
	if _, err := desk.PushRosters(ctx(t), RosterPush{Base: n.cur.Version, Rosters: []network.SignedRoster{v}}); err != nil {
		t.Fatalf("the kakel removes the phone: %v", err)
	}
	n.cur = r
	by := time.Now().Add(5 * time.Second)
	for i, c := range conns {
		_ = c.SetReadDeadline(by)
		if _, err := c.Read(make([]byte, 1)); err == nil || timedOut(err) {
			t.Fatalf("connection %d is open five seconds after its phone was removed (%v)", i+1, err)
		}
	}
	s, _ := n.running()
	waitFor(t, func() bool {
		s.mu.Lock()
		defer s.mu.Unlock()
		return !slices.ContainsFunc(keysOf(s.live), func(lc *liveConn) bool { return lc.key.Equal(n.desktop.dev.DeviceKey) && !lc.control })
	})
}

func keysOf[K comparable, V any](m map[K]V) []K {
	var out []K
	for k := range m {
		out = append(out, k)
	}
	return out
}

// Phones whose connections a kakel refuses, as fast as they may open
// them, don't use up what that kakel may ask of the relay: each refusal
// is a request of the kakel's, made because of a phone.
func TestWGRefusedPhonesLeaveTheKakelsPace(t *testing.T) {
	n := newCarryNet(t)
	desk := n.kakel(n.desktop, true, "")
	desk.answer = func(c *NetworkClient, ticket, phone, addr string) {
		_ = c.Refuse(context.Background(), ticket, RefuseNotOffered)
	}
	phones := n.phones(4)
	stop := make(chan struct{})
	var wg sync.WaitGroup
	for _, ph := range phones {
		for range 12 {
			wg.Go(func() {
				for {
					select {
					case <-stop:
						return
					case <-time.After(100 * time.Millisecond):
					}
					if c, err := ph.Dial("tcp", sshAt, 5*time.Second); err == nil {
						_ = c.Close()
					}
				}
			})
		}
	}
	defer wg.Wait()
	defer close(stop)
	own := n.client(n.desktop.key)
	for until := time.Now().Add(6 * time.Second); time.Now().Before(until); time.Sleep(200 * time.Millisecond) {
		if _, err := own.Rosters(ctx(t), n.cur.Version); err != nil {
			t.Fatalf("the kakel reads the roster while it refuses phones: %v", err)
		}
	}
	if k := len(desk.phoneKnocks()); k < 200 {
		t.Fatalf("the kakel was knocked %d times only: too few to show anything", k)
	}
}

// One phone with every knock it may have waiting on a kakel leaves room
// for another's browser, which opens twelve at once, and for a kakel
// joining it (N4).
func TestWGOnePhoneLeavesTheOthersRoom(t *testing.T) {
	n := newCarryNet(t)
	tablet := newTestPhone(t, "10.98.98.3")
	n.push(func(r *network.Roster) { r.Phones = append(r.Phones, tablet.entry()) })
	desk := n.kakel(n.desktop, true, "")
	desk.answer = func(c *NetworkClient, ticket, phone, addr string) {
		if phone == n.pixel.id {
			// A port that hangs.
			time.Sleep(6 * time.Second)
			_ = c.Refuse(context.Background(), ticket, RefuseNotOffered)
			return
		}
		n.bring(context.Background(), c, ticket, addr)
	}
	bad, good := n.handshaken(n.pixel), n.handshaken(tablet)
	var wg sync.WaitGroup
	defer wg.Wait()
	for range 60 {
		wg.Go(func() {
			if c, err := bad.Dial("tcp", sshAt, 8*time.Second); err == nil {
				_ = c.Close()
			}
		})
		// Within its burst and rate.
		time.Sleep(15 * time.Millisecond)
	}
	waitFor(t, func() bool { return len(desk.phoneKnocks()) >= 32 })
	time.Sleep(200 * time.Millisecond)
	const many = 12
	errs := make(chan error, many)
	var theirs sync.WaitGroup
	for range many {
		theirs.Go(func() {
			c, err := good.Dial("tcp", sshAt, 5*time.Second)
			if err == nil {
				_ = c.Close()
			}
			errs <- err
		})
	}
	theirs.Wait()
	for range many {
		if err := <-errs; err != nil {
			t.Errorf("the other phone: %v", err)
		}
	}
}

// A phone that changes its address each second makes a line a minute in
// the relay's log, and the last line has the address it settled on (N5).
func TestWGMovingPhoneLogs(t *testing.T) {
	at := func(i int) string { return fmt.Sprintf("192.0.2.%d:4000", i%250+1) }
	m, pixel := phoneMoves{}, newTestPhone(t, "10.98.98.2")
	p := wgPeer{id: pixel.id, addr: pixel.addr}
	now := time.Now()
	var lines []string
	tick := func(endpoint string) {
		now = now.Add(time.Second)
		if l := m.saw(pixel.pub, p, endpoint, now); l != "" {
			lines = append(lines, l)
		}
	}
	tick(at(0))
	if len(lines) != 0 {
		t.Fatalf("where it came in from is said elsewhere: %q", lines)
	}
	for i := range 600 {
		tick(at(i + 1))
	}
	if len(lines) < 9 || len(lines) > 11 {
		t.Errorf("600 moves in ten minutes made %d lines", len(lines))
	}
	for range 61 {
		tick(at(600))
	}
	if last := lines[len(lines)-1]; !strings.Contains(last, at(600)) {
		t.Errorf("the last line, %q, doesn't say where the phone is: %s", last, at(600))
	}
	was := len(lines)
	for range 120 {
		tick(at(600))
	}
	if len(lines) != was {
		t.Errorf("a phone that stays makes lines: %q", lines[was:])
	}
}

// A phone that tries every port makes no line for each: the relay's log
// has a few lines about one phone a minute, and says that it leaves more
// out. Another phone's lines still come.
func TestWGLogsOfOnePhoneAreBounded(t *testing.T) {
	n := newCarryNet(t)
	s, _ := n.running()
	w := s.wireGuard()
	was := strings.Count(n.logs.String(), "\n")
	for port := range 5000 {
		w.logOnce(n.pixel.addr, netip.AddrPortFrom(netip.MustParseAddr("10.98.99.2"), uint16(port+1)), wgNotMapped, "reset pixel at port %d", port)
	}
	if got := strings.Count(n.logs.String(), "\n") - was; got > 40 {
		t.Errorf("5000 ports tried made %d lines", got)
	}
	if !strings.Contains(n.logs.String(), "more lines about the phone at "+n.pixel.addr.String()+" are left out") {
		t.Error("the log doesn't say that lines are left out")
	}
	w.logOnce(netip.MustParseAddr("10.98.98.3"), netip.MustParseAddrPort(sshAt), "opened", "the tablet opened SSH")
	n.logs.await(t, time.Second, "the tablet opened SSH")
}

// Each phone gets a share of a kakel's places for knocks: one alone half,
// the next half of what is left, and a sixth still one, however many the
// others ask for. As places come free, the next go to who has fewest.
func TestPhonesShareAKakelsPlaces(t *testing.T) {
	h := newHost("desk", "desk", "", mostWaiting, WGKnocksPerKakel)
	take := func(phone string) bool {
		if !h.phoneMayKnockLocked(phone) {
			return false
		}
		h.phoneBy[phone]++
		h.phoneWaiting++
		return true
	}
	got := []int{}
	for i := range 6 {
		n := 0
		for take(fmt.Sprint("phone ", i)) {
			n++
		}
		got = append(got, n)
	}
	if want := []int{32, 16, 8, 4, 2, 1}; !slices.Equal(got, want) {
		t.Errorf("phones that take all they may get %v, not %v", got, want)
	}
	h.phoneBy["phone 0"] -= 8
	h.phoneWaiting -= 8
	if take("phone 0") {
		t.Error("the phone with the most got the first place free")
	}
	if !take("phone 5") {
		t.Error("the phone with the fewest got none")
	}
}

// The phones' connections to one kakel stop at WGKakelConns, and all of
// them at WGMaxConns; one that ends makes room (S1).
func TestWGCarriesAreBounded(t *testing.T) {
	w := &relayWG{}
	var held []*wgCarry
	keep := func(device string) bool {
		c := &wgCarry{device: device}
		ok := w.keepCarry(c)
		if ok {
			held = append(held, c)
		}
		return ok
	}
	for i := range WGKakelConns {
		if !keep("desk") {
			t.Fatalf("connection %d to one kakel was refused", i+1)
		}
	}
	if keep("desk") {
		t.Fatalf("connection %d to one kakel was kept", WGKakelConns+1)
	}
	for i := range WGMaxConns - WGKakelConns {
		if !keep(fmt.Sprint("kakel ", i%3)) {
			t.Fatalf("connection %d was refused", WGKakelConns+i+1)
		}
	}
	if keep("another") {
		t.Fatalf("connection %d was kept", WGMaxConns+1)
	}
	w.dropCarry(held[0])
	w.dropCarry(held[0])
	if !keep("another") || keep("desk") && len(w.carries) > WGMaxConns {
		t.Fatal("one that ended made room for other than one")
	}
	for _, c := range held {
		w.dropCarry(c)
	}
	if len(w.carries) != 0 || len(w.carriesTo) != 0 {
		t.Fatalf("with all ended: %d kept, %v", len(w.carries), w.carriesTo)
	}
}

// One phone's connections take WGPhoneBigConns of the big buffers, and the
// next phone's still get some (N4).
func TestWGOnePhoneLeavesBigBuffers(t *testing.T) {
	st, err := NewWGStack(WGStackConfig{Self: wgSelf, Range: wgRange, PhoneBigConns: WGPhoneBigConns})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	bigs := func(from string) int {
		n := 0
		for range WGPhoneConns {
			c := &wgConn{s: st, from: netip.MustParseAddr(from)}
			buf, err := st.admit(c, &WGRequest{})
			if err != nil {
				t.Fatal(err)
			}
			// No TCP is behind these, so Close mustn't see them.
			t.Cleanup(c.release)
			if buf == WGConnBuffer {
				n++
			}
		}
		return n
	}
	for _, from := range []string{"10.98.98.2", "10.98.98.3", "10.98.98.4"} {
		if n := bigs(from); n != WGPhoneBigConns {
			t.Errorf("%s got %d big buffers, not %d", from, n, WGPhoneBigConns)
		}
	}
}
