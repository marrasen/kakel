//go:build !js

package relay

import (
	"crypto/ed25519"
	"net"
	"net/netip"
	"strconv"
	"sync/atomic"
	"testing"
	"time"
)

// A kakel that the hub turns away, and that asks again and again at all of the hub's
// addresses, as one that waits to be let in does, leaves no unfinished handshakes
// there. The hub has few places for them, and would give it no answer at all.
func TestHubIsToldOfTheTriesThatLost(t *testing.T) {
	n := newOpenHubNet(t, "[::]:0")
	addrs := n.ownV4(t)
	if len(addrs) < 2 {
		t.Skip("this computer has one address")
	}
	_, unknown, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	pool := &HubPool{}
	asks := func(key ed25519.PrivateKey) error {
		c := n.over(addrs[0], key, pool)
		c.Hub.Addrs = addrs[1:]
		defer c.Close()
		_, err := c.Rosters(ctx(t), 0)
		return err
	}
	for i := range 60 {
		if err := asks(unknown); !KeyRefused(err) {
			t.Fatalf("the %d. time it was told: %v", i+1, err)
		}
	}
	h := n.hub()
	// Told, the hub forgets them at once; not told, only after hubShake. Half of
	// that leaves a busy computer time and tells the two apart.
	awaitHub(t, hubShake/2, "the hub to forget them", func() bool {
		h.mu.Lock()
		defer h.mu.Unlock()
		return h.shaking == unfinished{} && len(h.places) == 0
	})
	if err := asks(n.laptop.key); err != nil {
		t.Error(err)
	}
}

// A caller asked to show where it is stays asked, also with room again: the
// second datagram of its hello, or one sent again, would else leave the hub a
// handshake beside the one the caller goes on with, which nobody ends.
func TestWhoIsAskedToShowItsAddressStaysAsked(t *testing.T) {
	h := &hub{places: map[netip.Addr]*unfinished{}, asked: map[string]time.Time{}}
	from := func(port int) *hubPeer {
		a := &net.UDPAddr{IP: net.IPv4(192, 0, 2, 1), Port: port}
		return &hubPeer{name: a.String(), addr: a}
	}
	h.places[netip.MustParseAddr("192.0.2.1")] = &unfinished{others: mostShakingPer}
	if !h.crowded(from(1)) {
		t.Fatal("at a crowded place it isn't asked")
	}
	clear(h.places)
	if !h.crowded(from(1)) {
		t.Error("with room again, what it sent before is let in")
	}
	if h.crowded(from(2)) {
		t.Error("another caller there is asked too")
	}
	h.asked[from(1).name] = time.Now().Add(-hubShake)
	if h.crowded(from(1)) {
		t.Error("it is asked for ever")
	}

	// No more are remembered than mostAsked, those from long ago the first to go.
	h.shaking.others = mostShaking
	for port := range mostAsked + 10 {
		if !h.crowded(from(1000 + port)) {
			t.Fatal("at a crowded hub it isn't asked")
		}
	}
	if len(h.asked) != mostAsked {
		t.Errorf("%d are remembered", len(h.asked))
	}
	if _, ok := h.asked[from(1).name]; ok {
		t.Error("one from long ago is remembered still")
	}
}

// ownV4 are 127.0.0.1 and this computer's other IPv4 addresses, with the hub's port.
func (n *wgNet) ownV4(t *testing.T) []string {
	t.Helper()
	port := strconv.Itoa(int(n.bound.Port()))
	out := []string{"127.0.0.1:" + port}
	for _, a := range twoAddrs(t) {
		if a != netip.MustParseAddr("127.0.0.1") && a.Is4() {
			out = append(out, a.String()+":"+port)
		}
	}
	return out
}

// Who asks the hub while a connection is being made, since before the hub was there,
// doesn't fail with it: QUIC asks ever more seldom, so that one may never hear the hub.
func TestHubAnswersWhoJoinedAConnectionThatFails(t *testing.T) {
	n := newHubNet(t)
	way := newUDPWay(t, n.bound)
	pool := &HubPool{}
	way.quiet(true)
	first := make(chan error, 1)
	began := time.Now()
	go func() {
		_, err := n.over(way.name, n.laptop.key, pool).Rosters(ctx(t), 0)
		first <- err
	}()
	// Its last packet goes out about 3 s after its first, and it ends after 5 s.
	time.Sleep(4 * time.Second)
	way.quiet(false)
	if _, err := n.over(way.name, n.laptop.key, pool).Rosters(ctx(t), 0); err != nil {
		t.Errorf("the hub has answered for %v, and it says: %v", time.Since(began)-4*time.Second, err)
	}
	if err := <-first; err == nil {
		t.Error("the first one got through, so this tested nothing")
	}
}

// A try that lost, and that hears the hub only after a while, still tells the hub
// that it ends: dropped unheard, it would leave the hub a handshake it is never
// told of, and the hub keeps that one's place until hubShake after it last heard
// the try.
func TestHubIsToldOfATryThatHearsItLate(t *testing.T) {
	n := newHubNet(t)
	// The try that wins goes a slow way, so the other is under way by then.
	fast, late := newUDPWay(t, n.bound), newUDPWay(t, n.bound)
	fast.set(func() { fast.delay = 50 * time.Millisecond })
	_, unknown, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	// What the hub says the late way comes through only after 1.2 s, past the
	// second that a try that lost went on for before it was dropped. The hub sends
	// its first words again after 1 s and then after 4.2 s, so that is when the
	// late try hears it.
	deaf := time.Now().Add(1200 * time.Millisecond)
	var last atomic.Int64
	late.set(func() {
		late.fromHub = func([]byte) bool { return time.Now().After(deaf) }
		late.toHub = func([]byte) bool {
			last.Store(time.Now().UnixNano())
			return true
		}
	})
	c := n.over(fast.name, unknown, nil)
	c.Hub.Addrs = []string{late.name}
	if _, err := c.Rosters(ctx(t), 0); !KeyRefused(err) {
		t.Fatalf("it was told: %v", err)
	}
	c.Close()
	h := n.hub()
	forgot := func() bool {
		h.mu.Lock()
		defer h.mu.Unlock()
		return h.shaking == unfinished{} && len(h.places) == 0
	}
	if forgot() {
		t.Fatal("the hub doesn't know of the late try, so this tests nothing")
	}
	awaitHub(t, 3*hubShake, "the hub to forget the try that heard it late", forgot)
	// Told, the hub forgets the try as its last datagram comes; not told, only
	// hubShake after that. Half of that tells the two apart however slow this is.
	if after := time.Since(time.Unix(0, last.Load())); after > hubShake/2 {
		t.Errorf("the hub forgot the late try %v after it last heard it: it wasn't told", after)
	}
}
