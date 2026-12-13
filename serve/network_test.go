package serve

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"
)

// peer is a kakel's side of meeting another in a test: a network and the
// roster version it holds, what it heard, and the rosters it took.
type peer struct {
	mu      sync.Mutex
	network string
	roster  uint64
	heard   []NetHello
	// stranger says the caller is not a kakel the roster lets in.
	stranger bool
	// hash is its newest version's hash, and yields says a version at
	// the same height with another hash wins over it, as one the
	// recovery key signed does.
	hash   string
	yields bool
}

func (p *peer) net() *NetPeer {
	return &NetPeer{
		Of: func([]byte) bool { return !p.stranger },
		Hello: func() (NetHello, bool) {
			p.mu.Lock()
			defer p.mu.Unlock()
			return NetHello{Network: p.network, Roster: p.roster, Hash: []byte(p.hash), Heads: json.RawMessage(`{"d1":3}`)}, p.network != ""
		},
		After: func(v uint64) json.RawMessage {
			p.mu.Lock()
			defer p.mu.Unlock()
			var out []uint64
			for n := v + 1; n <= p.roster; n++ {
				out = append(out, n)
			}
			raw, _ := json.Marshal(out)
			return raw
		},
		Heard: func(h NetHello) error {
			p.mu.Lock()
			defer p.mu.Unlock()
			p.heard = append(p.heard, h)
			var took []uint64
			if len(h.Rosters) > 0 {
				_ = json.Unmarshal(h.Rosters, &took)
			}
			for _, v := range took {
				switch {
				case v == p.roster+1:
					p.roster = v
				case v == p.roster && p.yields && len(h.Hash) > 0 && string(h.Hash) != p.hash:
					p.hash = string(h.Hash)
				}
			}
			return nil
		},
	}
}

func (p *peer) version() uint64 {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.roster
}

// meeting serves a kakel of network on roster there, and connects to it
// from one on roster here.
func meeting(t *testing.T, there, here *peer) (*Window, *Server) {
	t.Helper()
	return meetingWith(t, there.net())
}

// meetingWith serves a kakel meeting as p, and connects to it.
func meetingWith(t *testing.T, p *NetPeer) (*Window, *Server) {
	t.Helper()
	mine, line := aKey(t, "laptop")
	host, err := HostKey(filepath.Join(t.TempDir(), "host_key"))
	if err != nil {
		t.Fatal(err)
	}
	keys, err := ParseAllowed([]byte(line), "the test")
	if err != nil {
		t.Fatal(err)
	}
	s, err := Listen(Config{Addr: "127.0.0.1:0", HostKey: host, Allowed: keys, OnError: func(error) {}, Net: p})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	w, err := Dial(context.Background(), DialConfig{Addr: s.Addr(), Keys: []ssh.Signer{mine}, HostKey: ssh.FixedHostKey(host.PublicKey())})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = w.Close() })
	return w, s
}

// A kakel behind is handed the newer rosters by the one it connects to.
func TestMeetingHandsTheCallerTheNewerRoster(t *testing.T) {
	there, here := &peer{network: "n1", roster: 4}, &peer{network: "n1", roster: 2}
	w, _ := meeting(t, there, here)
	they, ok, err := w.MeetNetwork(here.net())
	if err != nil || !ok {
		t.Fatalf("met: %v, %v", ok, err)
	}
	if they.Roster != 4 || string(they.Heads) != `{"d1":3}` {
		t.Fatalf("the other said %+v", they)
	}
	if got := here.version(); got != 4 {
		t.Fatalf("the caller holds version %d after meeting, want 4", got)
	}
	waitFor(t, "the server to hear the caller's heads", func() bool {
		there.mu.Lock()
		defer there.mu.Unlock()
		return len(there.heard) == 1 && string(there.heard[0].Heads) == `{"d1":3}` && there.heard[0].Roster == 2
	})
}

// A caller ahead hands the kakel it connects to the newer rosters.
func TestMeetingHandsTheServerTheNewerRoster(t *testing.T) {
	there, here := &peer{network: "n1", roster: 1}, &peer{network: "n1", roster: 3}
	w, _ := meeting(t, there, here)
	if _, ok, err := w.MeetNetwork(here.net()); err != nil || !ok {
		t.Fatalf("met: %v, %v", ok, err)
	}
	waitFor(t, "the server to take version 3", func() bool { return there.version() == 3 })
}

func (p *peer) hashNow() string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.hash
}

// Two kakels at the same roster version on two forks hand each other
// their version at that height, whichever called, so the one that
// yields, as to a version the recovery key signed, takes the other.
func TestMeetingSwapsTwoVersionsAtOneHeight(t *testing.T) {
	for _, callerWins := range []bool{true, false} {
		there := &peer{network: "n1", roster: 3, hash: "admin", yields: callerWins}
		here := &peer{network: "n1", roster: 3, hash: "recovery", yields: !callerWins}
		if !callerWins {
			there.hash, here.hash = "recovery", "admin"
		}
		w, _ := meeting(t, there, here)
		if _, ok, err := w.MeetNetwork(here.net()); err != nil || !ok {
			t.Fatalf("met: %v, %v", ok, err)
		}
		waitFor(t, "both to hold the recovery fork", func() bool {
			return there.hashNow() == "recovery" && here.hashNow() == "recovery"
		})
		if there.version() != 3 || here.version() != 3 {
			t.Fatalf("versions %d and %d after the swap, want 3", there.version(), here.version())
		}
	}
	// One too old to say its hash is handed nothing at the same version.
	if _, _, ok := handOver(NetHello{Roster: 3, Hash: []byte("a")}, NetHello{Roster: 3}); ok {
		t.Fatal("a kakel that said no hash was handed a version it holds")
	}
}

// A caller the roster does not let in, as a key added by hand, hears
// nothing of the network and hands over nothing, even saying the same
// network ID and roster 0.
func TestACallerNotOnTheRosterIsToldNothing(t *testing.T) {
	there, here := &peer{network: "n1", roster: 4, stranger: true}, &peer{network: "n1", roster: 0}
	w, _ := meeting(t, there, here)
	if _, ok, _ := w.MeetNetwork(here.net()); ok {
		t.Fatal("a caller not on the roster met the kakel")
	}
	if here.version() != 0 {
		t.Fatalf("a caller not on the roster was handed up to version %d", here.version())
	}
	// Nor is a roster it hands over taken.
	raw, _ := json.Marshal(NetHello{Network: "n1", Roster: 5, Rosters: json.RawMessage(`[5]`)})
	ok, _, err := w.client.SendRequest(reqNetworkRosters, true, ssh.Marshal(netSaid{JSON: string(raw)}))
	if err != nil || ok {
		t.Fatalf("rosters from a caller not on the roster: %v, %v", ok, err)
	}
	time.Sleep(50 * time.Millisecond)
	there.mu.Lock()
	defer there.mu.Unlock()
	if len(there.heard) != 0 {
		t.Fatalf("the kakel heard a caller not on the roster: %+v", there.heard)
	}
}

// Kakels of two networks say nothing to each other's.
func TestMeetingAnotherNetworkSaysNothing(t *testing.T) {
	there, here := &peer{network: "n1", roster: 5}, &peer{network: "n2", roster: 1}
	w, _ := meeting(t, there, here)
	if _, ok, _ := w.MeetNetwork(here.net()); ok {
		t.Fatal("kakels of two networks met")
	}
	if here.version() != 1 || there.version() != 5 {
		t.Fatal("a roster went from one network to another")
	}
}

// A listener with a host key of its own shows that one; the port shows
// the server's.
func TestAListenerShowsItsOwnHostKey(t *testing.T) {
	mine, line := aKey(t, "laptop")
	s := serving(t, line)
	netKey, _ := aKey(t, "")
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Serve(WithHostKey(ln, netKey)); err != nil {
		t.Fatal(err)
	}
	shown := func(addr string) ssh.PublicKey {
		var got ssh.PublicKey
		c, err := ssh.Dial("tcp", addr, &ssh.ClientConfig{User: "kakel", Auth: []ssh.AuthMethod{ssh.PublicKeys(mine)},
			HostKeyCallback: func(_ string, _ net.Addr, k ssh.PublicKey) error { got = k; return nil }, Timeout: 5 * time.Second})
		if err != nil {
			t.Fatalf("connect to %s: %v", addr, err)
		}
		_ = c.Close()
		return got
	}
	if got := shown(ln.Addr().String()); string(got.Marshal()) != string(netKey.PublicKey().Marshal()) {
		t.Fatal("the network's listener showed another host key than its own")
	}
	if got := shown(s.Addr()); string(got.Marshal()) != string(s.HostKey().Marshal()) {
		t.Fatal("the port showed another host key than the server's")
	}
}

// The LAN way in lets in the network's kakels and nobody else: a key in
// the list of keys let in, which gets in by the port, is turned away
// there.
func TestTheNetworkOnlyWayLetsInTheNetworkAlone(t *testing.T) {
	kakel, kakelLine := aKey(t, "a kakel of the network")
	listed, listedLine := aKey(t, "a key added by hand")
	host, err := HostKey(filepath.Join(t.TempDir(), "host_key"))
	if err != nil {
		t.Fatal(err)
	}
	keys, err := ParseAllowed([]byte(kakelLine+"\n"+listedLine), "the test")
	if err != nil {
		t.Fatal(err)
	}
	of := string(kakel.PublicKey().Marshal())
	s, err := Listen(Config{Addr: "127.0.0.1:0", HostKey: host, Allowed: keys, OnError: func(error) {},
		Net: &NetPeer{Of: func(key []byte) bool { return string(key) == of }}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	netKey, _ := aKey(t, "")
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Serve(NetworkOnly(ln, netKey)); err != nil {
		t.Fatal(err)
	}
	dial := func(addr string, key ssh.Signer, check ssh.PublicKey) error {
		w, err := Dial(t.Context(), DialConfig{Addr: addr, Keys: []ssh.Signer{key}, HostKey: ssh.FixedHostKey(check)})
		if err == nil {
			_ = w.Close()
		}
		return err
	}
	if err := dial(ln.Addr().String(), kakel, netKey.PublicKey()); err != nil {
		t.Fatalf("the kakel of the network was turned away on its way in: %v", err)
	}
	if err := dial(ln.Addr().String(), listed, netKey.PublicKey()); err == nil {
		t.Fatal("a key added by hand got in by the network's way in")
	}
	if err := dial(s.Addr(), listed, host.PublicKey()); err != nil {
		t.Fatalf("the key added by hand was turned away at the port: %v", err)
	}
}

// chainLink is one roster version in a chainPeer: its height, its hash and
// the hash of the version it follows, and whether the recovery key
// signed it.
type chainLink struct {
	V          uint64
	Hash, Prev string
	Rec        bool
}

// chainPeer holds a chain of roster versions and settles a fork as
// network.Store.PutRoster does: a version the recovery key signed wins
// at a height held, and drops what followed the loser. Like the app, it
// hears asynchronously and takes synchronously.
type chainPeer struct {
	mu      sync.Mutex
	chain   []chainLink
	refused []string
	wg      sync.WaitGroup
}

func (c *chainPeer) put(l chainLink) error {
	top := c.chain[len(c.chain)-1]
	switch {
	case l.V > top.V+1:
		return fmt.Errorf("gap at %d", l.V)
	case l.V == top.V+1:
		if l.Prev != top.Hash {
			return fmt.Errorf("%s doesn't follow %s", l.Hash, top.Hash)
		}
		c.chain = append(c.chain, l)
		return nil
	}
	i := int(l.V - 1)
	if c.chain[i].Hash == l.Hash {
		return nil
	}
	if !l.Rec || c.chain[i].Prev != l.Prev {
		return fmt.Errorf("fork: %s against %s", l.Hash, c.chain[i].Hash)
	}
	for _, h := range c.chain[i:] {
		if h.Rec {
			return fmt.Errorf("drops %s", h.Hash)
		}
	}
	c.chain = append(c.chain[:i], l)
	return nil
}

func (c *chainPeer) take(h NetHello) {
	c.mu.Lock()
	defer c.mu.Unlock()
	var ls []chainLink
	_ = json.Unmarshal(h.Rosters, &ls)
	for _, l := range ls {
		if err := c.put(l); err != nil {
			c.refused = append(c.refused, err.Error())
		}
	}
}

func (c *chainPeer) net() *NetPeer {
	return &NetPeer{
		Of: func([]byte) bool { return true },
		Hello: func() (NetHello, bool) {
			c.mu.Lock()
			defer c.mu.Unlock()
			top := c.chain[len(c.chain)-1]
			return NetHello{Network: "n1", Roster: top.V, Hash: []byte(top.Hash)}, true
		},
		After: func(v uint64) json.RawMessage {
			c.mu.Lock()
			defer c.mu.Unlock()
			raw, _ := json.Marshal(c.chain[min(int(v), len(c.chain)):])
			return raw
		},
		Heard: func(h NetHello) error {
			c.wg.Add(1)
			go func() {
				defer c.wg.Done()
				c.take(h)
			}()
			return nil
		},
		Take: func(h NetHello) error {
			c.take(h)
			return nil
		},
	}
}

func (c *chainPeer) hashes() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	var out []string
	for _, l := range c.chain {
		out = append(out, l.Hash)
	}
	return strings.Join(out, " ")
}

func (c *chainPeer) said() []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return slices.Clone(c.refused)
}

// A fork two versions deep settles over serve: a thief signed v5 and v6
// with a stolen admin key; the recovery key signed v5 and an admin v6
// after it. The two kakels stand at v6 with different hashes, and each
// must be handed back to v5 to settle it, whichever called. The kakel
// that called takes what it was handed before it says where it stands,
// so it hands the winner nothing that just lost.
func TestMeetingSettlesAForkTwoDeep(t *testing.T) {
	common := []chainLink{{1, "c1", "", false}, {2, "c2", "c1", false}, {3, "c3", "c2", false}, {4, "c4", "c3", false}}
	thief := append(slices.Clone(common), chainLink{5, "t5", "c4", false}, chainLink{6, "t6", "t5", false})
	winner := append(slices.Clone(common), chainLink{5, "r5", "c4", true}, chainLink{6, "a6", "r5", false})
	want := "c1 c2 c3 c4 r5 a6"
	for _, callerWins := range []bool{true, false} {
		t.Run(fmt.Sprintf("caller wins %v", callerWins), func(t *testing.T) {
			there, here := &chainPeer{chain: slices.Clone(thief)}, &chainPeer{chain: slices.Clone(winner)}
			if !callerWins {
				there.chain, here.chain = slices.Clone(winner), slices.Clone(thief)
			}
			w, _ := meetingWith(t, there.net())
			if _, ok, err := w.MeetNetwork(here.net()); err != nil || !ok {
				t.Fatalf("met: %v, %v", ok, err)
			}
			waitFor(t, "both to hold the recovery fork", func() bool { return there.hashes() == want && here.hashes() == want })
			there.wg.Wait()
			if r := there.said(); len(r) > 0 {
				t.Errorf("the kakel called refused %q", r)
			}
			if !callerWins {
				if r := here.said(); len(r) > 0 {
					t.Errorf("the losing caller refused %q", r)
				}
			}
		})
	}
}

// Rosters that would not fit in one SSH request are cut: a kakel
// behind gets the first ones, which follow what it holds, and one on
// another fork the newest, which reach its top.
func TestRostersHandedOverFitOneRequest(t *testing.T) {
	big := strings.Repeat("x", 10<<10)
	p := &NetPeer{After: func(v uint64) json.RawMessage {
		var out []string
		for n := v + 1; n <= 40; n++ {
			out = append(out, fmt.Sprintf("%d %s", n, big))
		}
		raw, _ := json.Marshal(out)
		return raw
	}}
	for _, fork := range []bool{false, true} {
		raw := p.give(0, fork)
		var got []string
		if err := json.Unmarshal(raw, &got); err != nil || len(raw) > mostRostersBytes || len(got) == 0 || len(got) == 40 {
			t.Fatalf("fork %v: %d bytes, %d versions, %v", fork, len(raw), len(got), err)
		}
		first, last := strings.Fields(got[0])[0], strings.Fields(got[len(got)-1])[0]
		if !fork && first != "1" {
			t.Errorf("a kakel behind was handed from version %s", first)
		}
		if fork && last != "40" {
			t.Errorf("a kakel on another fork was handed up to version %s", last)
		}
	}
}
