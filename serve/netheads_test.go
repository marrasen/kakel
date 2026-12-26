package serve

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"
)

// headsPeer is a kakel's side of a meeting that holds heads, and the rosters
// up to roster, each a string here.
type headsPeer struct {
	mu     sync.Mutex
	roster uint64
	heads  []string
	heard  []NetHello
}

// someHeads are the heads of three writers, size bytes or so in all: one
// small, and one with most of it.
func someHeads(of string, size int) []string {
	return []string{of + " small", of + strings.Repeat("a", size/4), of + strings.Repeat("b", size*3/4)}
}

func (p *headsPeer) net() *NetPeer {
	return &NetPeer{
		Of: func([]byte) bool { return true },
		Hello: func() (NetHello, bool) {
			p.mu.Lock()
			defer p.mu.Unlock()
			h := NetHello{Network: "n1", Roster: p.roster, Hash: []byte(fmt.Sprint(p.roster))}
			if len(p.heads) > 0 {
				h.Heads, _ = json.Marshal(p.heads)
			}
			return h, true
		},
		After: func(v uint64) json.RawMessage {
			raw, _ := json.Marshal([]uint64{v + 1})
			return raw
		},
		Heard: func(h NetHello) error {
			p.mu.Lock()
			defer p.mu.Unlock()
			p.heard = append(p.heard, h)
			return nil
		},
	}
}

// hears waits until p was told all of want.
func (p *headsPeer) hears(t *testing.T, want []string) {
	t.Helper()
	var missing int
	for range 200 {
		p.mu.Lock()
		got := map[string]bool{}
		for _, h := range p.heard {
			var heads []string
			_ = json.Unmarshal(h.Heads, &heads)
			for _, one := range heads {
				got[one] = true
			}
		}
		p.mu.Unlock()
		missing = 0
		for _, w := range want {
			if !got[w] {
				missing++
			}
		}
		if missing == 0 {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("%d of %d heads were never told", missing, len(want))
}

// Two kakels with heads of any size tell each other all of them, and the
// connection they share with everything else stays.
func TestHeadsOfAnySizeGoOver(t *testing.T) {
	for _, size := range [][2]int{{100, 100}, {100, 3 << 20}, {3 << 20, 100}, {3 << 20, 2 << 20}, {0, 300 << 10}, {240 << 10, 240 << 10}} {
		t.Run(fmt.Sprint(size), func(t *testing.T) {
			here, there := &headsPeer{roster: 3}, &headsPeer{roster: 5}
			here.heads = someHeads("here", size[0])
			there.heads = someHeads("there", size[1])
			w, _ := meetingWith(t, there.net())
			they, ok, err := w.MeetNetwork(here.net())
			if err != nil || !ok || they.Roster != 5 {
				t.Fatalf("met: %v, %v, %+v", ok, err, they.Roster)
			}
			here.hears(t, there.heads)
			there.hears(t, here.heads)
			if _, ok, err := w.MeetNetwork(here.net()); err != nil || !ok {
				t.Fatalf("the connection is gone after it: %v", err)
			}
		})
	}
}

// Two that hold the same heads send none of them twice over.
func TestTheSameHeadsGoOverOnce(t *testing.T) {
	here, there := &headsPeer{roster: 3}, &headsPeer{roster: 3}
	here.heads = someHeads("same", 2<<20)
	there.heads = slices.Clone(here.heads)
	slices.Reverse(there.heads)
	w, _ := meetingWith(t, there.net())
	if _, ok, err := w.MeetNetwork(here.net()); err != nil || !ok {
		t.Fatal(ok, err)
	}
	time.Sleep(50 * time.Millisecond)
	for _, p := range []*headsPeer{here, there} {
		p.mu.Lock()
		for _, h := range p.heard {
			if len(h.Heads) > mostHeadsBytes {
				t.Errorf("%d bytes of the same heads went over", len(h.Heads))
			}
		}
		p.mu.Unlock()
	}
}

// oldKakel answers as v0.12.2-beta.31 does: where it stands, with all its
// heads in one answer, and false to a request it doesn't know.
func oldKakel(t *testing.T, p *headsPeer) *Window {
	t.Helper()
	was := answersHeads
	answersHeads = false
	t.Cleanup(func() { answersHeads = was })
	w, _ := meetingWith(t, p.net())
	return w
}

// A kakel released before this one, in a network too large for one packet:
// the connection stays, and it is handed the newest rosters and the heads
// that fit.
func TestAnOldKakelInALargeNetwork(t *testing.T) {
	here, there := &headsPeer{roster: 90}, &headsPeer{roster: 5}
	here.heads, there.heads = someHeads("here", 1<<20), someHeads("there", 1<<20)
	w := oldKakel(t, there)
	_, ok, err := w.MeetNetwork(here.net())
	if ok || err == nil || !strings.Contains(err.Error(), "too old") {
		t.Fatalf("met an old kakel: %v, %v", ok, err)
	}
	there.hears(t, here.heads[:1])
	there.mu.Lock()
	if got := string(there.heard[0].Rosters); got != "[27]" {
		t.Errorf("it was handed the rosters %s", got)
	}
	there.mu.Unlock()
	if _, _, err := w.client.SendRequest(reqNetworkHeads, true, ssh.Marshal(netSaid{JSON: "{}"})); err != nil {
		t.Fatalf("the connection is gone after it: %v", err)
	}
	// In a small one nothing changed.
	here.mu.Lock()
	here.heads = someHeads("here", 1000)
	here.mu.Unlock()
	there.mu.Lock()
	there.heads = someHeads("there", 1000)
	there.mu.Unlock()
	if they, ok, err := w.MeetNetwork(here.net()); !ok || err != nil || they.Roster != 5 {
		t.Fatalf("a small network: %v, %v", ok, err)
	}
	here.hears(t, there.heads)
	there.hears(t, here.heads)
}

// What isn't the next part, or doesn't add up, is taken as nothing.
func TestPartsThatDontAddUp(t *testing.T) {
	raw, _ := json.Marshal(someHeads("x", 1000))
	sum := headsSum(raw)
	part := func(from, to int) headsPart {
		return headsPart{Sum: sum, Total: len(raw), From: from, Part: raw[from:to]}
	}
	for name, parts := range map[string][]headsPart{
		"a gap":         {part(0, 10), part(20, 30)},
		"none before":   {part(10, 20)},
		"another's sum": {part(0, 10), {Sum: []byte("x"), Total: len(raw), From: 10, Part: raw[10:]}},
		"a wrong sum":   {{Sum: []byte("x"), Total: len(raw), Part: raw}},
		"too much":      {{Sum: sum, Total: 10, Part: raw}},
		"too large":     {{Sum: sum, Total: mostAllHeads + 1, Part: raw}},
		"nothing":       {{Sum: sum, Total: len(raw)}},
	} {
		var p headsParts
		var err error
		for _, next := range parts {
			var all bool
			if all, err = p.add(next); all {
				t.Errorf("%s: taken", name)
			}
		}
		if err == nil || len(p.raw) != 0 {
			t.Errorf("%s: %v, %d bytes kept", name, err, len(p.raw))
		}
	}
}
