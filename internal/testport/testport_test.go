package testport

import (
	"net"
	"testing"
)

// The ports given are below the system's own range, free, and never the
// same twice.
func TestPortsAreFreeOutsideTheSystemsRange(t *testing.T) {
	seen := map[int]bool{}
	for range 50 {
		p := Both(t)
		if p < low || p >= ephemeralLow() || services[p] {
			t.Fatalf("port %d is outside %d to %d", p, low, ephemeralLow()-1)
		}
		if seen[p] {
			t.Fatalf("port %d was given twice", p)
		}
		seen[p] = true
		c, err := net.ListenPacket("udp", Local(p))
		if err != nil {
			t.Fatal(err)
		}
		_ = c.Close()
		l, err := net.Listen("tcp", Local(p))
		if err != nil {
			t.Fatal(err)
		}
		_ = l.Close()
	}
}

// A port another program has is never given.
func TestATakenPortIsntGiven(t *testing.T) {
	for range 20 {
		p := UDP(t)
		c, err := net.ListenPacket("udp", Local(p))
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = c.Close() })
		mu.Lock()
		delete(given, p)
		mu.Unlock()
		if free(p, []string{"udp"}) {
			t.Fatalf("port %d is held, and counts as free", p)
		}
	}
}
