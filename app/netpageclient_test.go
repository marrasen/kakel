package app

import (
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// A released kakel gives its web client to its hub once the roster ticks
// the hub to show kakel on the phones, over the connection it keeps there:
// the hub reads all of it. This one isn't a client at all, so the hub turns
// it away, and the kakel logs why, and doesn't give it again this run. A
// build whose client isn't signed gives none.
func TestAKakelGivesItsHubItsWebClient(t *testing.T) {
	p := phoneTestOn(t, false, func() netLaptop { return startHubLaptop(t) })
	a := p.a
	var signed atomic.Bool
	a.net.pageBundle = func() ([]byte, []byte, string, bool) {
		if !signed.Load() {
			return []byte("a web client"), nil, "v0.12.3", true
		}
		return []byte("a web client"), []byte("c2lnbmVk\n"), "v0.12.3", true
	}
	tick := func(on bool) {
		t.Helper()
		if _, err := p.m.TickKakelHub(t.Context(), p.admin, p.addr, on); err != nil {
			t.Fatal(err)
		}
	}
	tick(true)
	waitFor(t, a, "the hub ticked", func() bool { return p.said.count("shows kakel on your phones now") > 0 })
	time.Sleep(time.Second)
	if n := p.said.count("web client", "kakel's page"); n != 0 {
		t.Fatalf("a client that isn't signed was given %d times:\n%s", n, p.said)
	}
	signed.Store(true)
	tick(false)
	tick(true)
	waitFor(t, a, "the client given to the hub", func() bool {
		return p.said.count("didn't take this kakel's web client for kakel's page", "not a zip") > 0
	})
	tick(false)
	tick(true)
	time.Sleep(time.Second)
	if n := p.said.count("web client", "kakel's page"); n != 1 {
		t.Errorf("refused, the client was given %d times:\n%s", n, p.said)
	}
	if strings.Contains(p.said.String(), "c2lnbmVk") {
		t.Errorf("the signature is in the log:\n%s", p.said)
	}
}
