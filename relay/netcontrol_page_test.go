//go:build !js

package relay

import (
	"testing"
)

// A kakel that takes the page's knocks says page=1 beside phones=1, and the
// hub takes it as such. A hub of before page=1 read the query by its names
// alone, and opened the socket all the same.
func TestAControlSocketSaysPage(t *testing.T) {
	for _, c := range []struct {
		phones, page bool
		want         string
	}{
		{false, false, netControl},
		{false, true, netControl},
		{true, false, netControl + "?phones=1&asks=1"},
		{true, true, netControl + "?phones=1&asks=1&page=1"},
	} {
		if got := (&NetworkClient{Phones: c.phones, Page: c.page}).controlDoor(); got != c.want {
			t.Errorf("phones %v, page %v: %s, want %s", c.phones, c.page, got, c.want)
		}
	}

	n := newPageNet(t)
	srv, addr := n.running()
	laptop := func() *control {
		srv.mu.Lock()
		defer srv.mu.Unlock()
		return srv.controls[n.laptop.dev.ID]
	}
	n.old.stop()
	waitFor(t, func() bool { return laptop() == nil })
	c := &NetworkClient{Addr: addr, Pin: srv.Pin(), Key: n.laptop.key, Phones: true, Page: true}
	t.Cleanup(c.Close)
	ctl, err := c.Control(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ctl.Close() })
	if e, err := ctl.Next(t.Context()); err != nil || e.Event != EventRoster {
		t.Fatalf("the hub said %+v, %v", e, err)
	}
	waitFor(t, func() bool { return laptop() != nil })
	if got := laptop(); !got.phones || !got.asks || !got.page {
		t.Fatalf("the hub took phones %v, asks %v, page %v", got.phones, got.asks, got.page)
	}
}
