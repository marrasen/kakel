//go:build !js

package relay

import (
	"net/netip"
	"testing"
	"time"

	"golang.zx2c4.com/wireguard/conn"
)

// A caught datagram sent to another of the hub's addresses, with the
// kakel's address on it, doesn't change where the kakel is answered from.
func TestHubAnswersFromWhereItWasCalledAllTheSame(t *testing.T) {
	from := func(hub string) conn.Endpoint {
		return &everyEndpoint{to: netip.MustParseAddrPort("192.0.2.7:4000"), from: netip.MustParseAddr(hub)}
	}
	ps := &hubPeers{by: map[string]*hubPeer{}, most: 4}
	kakel := ps.at(from("198.51.100.1"), time.Now())
	caught := ps.at(from("198.51.100.2"), time.Now())
	if got := (*kakel.ep.Load()).SrcToString(); got != "198.51.100.1" {
		t.Errorf("the kakel is answered from %s", got)
	}
	if got := (*caught.ep.Load()).SrcToString(); caught == kakel || got != "198.51.100.2" {
		t.Errorf("the other datagram is answered from %s", got)
	}
	if ps.at(from("198.51.100.1"), time.Now()) != kakel || ps.count() != 1 {
		t.Error("the kakel is not the peer kept any more")
	}
}

// A connection whose router gives it a new port goes on at once, also when
// the hub has given all the small answers it gives to strangers.
func TestHubMovedConnectionIsNoStranger(t *testing.T) {
	n := newHubNet(t)
	way := newUDPWay(t, n.bound)
	pool := &HubPool{}
	laptop := n.over(way.name, n.laptop.key, pool)
	if _, err := laptop.Rosters(ctx(t), 0); err != nil {
		t.Fatal(err)
	}
	l := link(t, pool, laneTyping)
	few := &n.hub().bind.few
	few.mu.Lock()
	// As if given for the next minute.
	few.since, few.all, few.by = time.Now().Add(time.Minute), mostResets, map[netip.Addr]int{}
	few.mu.Unlock()
	for range 3 {
		way.newPorts()
		start := time.Now()
		// Something short a few times, as keys typed are: the hub's first
		// answer to a new port is a long one, and those after are short.
		for range 4 {
			time.Sleep(20 * time.Millisecond)
			heard := l.c.ConnectionStats().PacketsReceived
			if err := l.c.SendDatagram(make([]byte, 32)); err != nil {
				t.Fatal(err)
			}
			awaitHub(t, 5*time.Second, "an answer at the new port", func() bool { return l.c.ConnectionStats().PacketsReceived > heard })
		}
		if took := time.Since(start); took > 500*time.Millisecond {
			t.Errorf("from its new port it was answered after %v", took)
		}
		if _, err := laptop.Rosters(ctx(t), 0); err != nil {
			t.Fatal(err)
		}
		if link(t, pool, laneTyping) != l {
			t.Fatal("it made a new connection")
		}
	}
}

// A kakel whose beat the restarted hub couldn't answer says it again soon.
func TestHubBeatIsSaidAgain(t *testing.T) {
	n := newHubNet(t)
	way := newUDPWay(t, n.bound)
	pool := &HubPool{}
	ctl, err := n.over(way.name, n.laptop.key, pool).Control(ctx(t))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = ctl.Close() }()
	l := link(t, pool, laneTyping)
	way.quiet(true)
	port := int(n.bound.Port())
	n.restart()
	n.withWireGuard(port)
	time.Sleep(200 * time.Millisecond)
	// The answer to the first beat is lost.
	lost := 0
	way.set(func() {
		way.toHub = nil
		way.fromHub = func([]byte) bool { lost++; return lost > 1 }
	})
	start := time.Now()
	go hubBeats(l.c, 5*time.Second, nil)
	select {
	case <-l.c.Context().Done():
	case <-time.After(9 * time.Second):
		t.Fatal("the beat wasn't said again")
	}
	t.Logf("noticed after %v", time.Since(start).Round(time.Millisecond))
}
