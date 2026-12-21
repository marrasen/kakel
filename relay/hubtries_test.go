//go:build !js

package relay

import (
	"crypto/ed25519"
	"net/netip"
	"strconv"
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
