//go:build !js

package relay

import (
	"context"
	"errors"
	"io"
	"sync/atomic"
	"testing"
	"time"
)

// stayOf keeps the control socket of m on the test network's relay, as
// it is now, counting the times it opened and was lost.
func (n *testNet) stayOf(m netMember, waits []time.Duration) (*NetStay, *atomic.Int32, *atomic.Int32) {
	var opened, lost atomic.Int32
	s := &NetStay{
		Client: func() (*NetworkClient, error) {
			srv, addr := n.running()
			return &NetworkClient{Addr: addr, Pin: srv.Pin(), Key: m.key}, nil
		},
		Opened: func(*NetworkClient) { opened.Add(1) },
		Lost:   func(error) { lost.Add(1) },
		Waits:  waits,
	}
	return s, &opened, &lost
}

// within waits up to 10 seconds for ok.
func within(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for end := time.Now().Add(10 * time.Second); !ok(); time.Sleep(20 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatalf("waited 10s for %s", what)
		}
	}
}

// The control socket opens again by itself when the relay comes back.
func TestNetStayReconnects(t *testing.T) {
	n := newTestNet(t)
	n.pushed()
	s, opened, lost := n.stayOf(n.laptop, []time.Duration{50 * time.Millisecond})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go s.Run(ctx)
	within(t, "the socket to open", func() bool { return opened.Load() == 1 })
	n.restart()
	within(t, "the socket to be lost", func() bool { return lost.Load() >= 1 })
	within(t, "the socket to open again", func() bool { return opened.Load() == 2 })
}

// A socket that goes while its first sync still runs is said to be down at
// once: Lost waits for the sync to end.
func TestNetStaySaysItIsDownAtOnce(t *testing.T) {
	n := newTestNet(t)
	n.pushed()
	s, opened, lost := n.stayOf(n.laptop, []time.Duration{50 * time.Millisecond})
	end := make(chan struct{})
	s.Opened = func(*NetworkClient) { opened.Add(1); <-end }
	var down atomic.Int32
	s.Down = func() { down.Add(1) }
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go s.Run(ctx)
	within(t, "the socket to open", func() bool { return opened.Load() == 1 })
	n.restart()
	within(t, "the socket said to be down", func() bool { return down.Load() == 1 })
	if lost.Load() != 0 {
		t.Error("Lost came before the sync was over")
	}
	close(end)
	within(t, "the socket to be lost", func() bool { return lost.Load() >= 1 })
}

// A nudge, as the computer wakes, tries at once rather than after the
// wait.
func TestNetStayNudgeTriesAtOnce(t *testing.T) {
	n := newTestNet(t)
	n.pushed()
	var down atomic.Bool
	down.Store(true)
	var opened, tries atomic.Int32
	s := &NetStay{
		Client: func() (*NetworkClient, error) {
			tries.Add(1)
			if down.Load() {
				return nil, errors.New("asleep")
			}
			srv, addr := n.running()
			return &NetworkClient{Addr: addr, Pin: srv.Pin(), Key: n.laptop.key}, nil
		},
		Opened: func(*NetworkClient) { opened.Add(1) },
		Waits:  []time.Duration{time.Hour},
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go s.Run(ctx)
	within(t, "the first try", func() bool { return tries.Load() == 1 })
	down.Store(false)
	time.Sleep(100 * time.Millisecond)
	if opened.Load() != 0 {
		t.Fatal("it tried again before the hour's wait with no nudge")
	}
	s.Nudge()
	within(t, "the socket to open after the nudge", func() bool { return opened.Load() == 1 })
}

// A knock on a kakel that listens brings the stream to its listener; one
// on a kakel that listens to nothing is turned away at once.
func TestNetDoorBringsKnocks(t *testing.T) {
	n := newTestNet(t)
	n.pushed()
	var door NetDoor
	s, opened, _ := n.stayOf(n.server, nil)
	s.Knock = func(c *NetworkClient, ticket, from string, _ <-chan struct{}) {
		go door.Knocked(context.Background(), c, ticket, from)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go s.Run(ctx)
	within(t, "the server's socket to open", func() bool { return opened.Load() == 1 })
	laptop := n.client(n.laptop.key)

	// Nobody listens yet: refused, and soon.
	began := time.Now()
	if c, err := laptop.Join(ctx, n.server.dev.ID); err == nil {
		buf := make([]byte, 1)
		if _, err := c.Read(buf); err == nil {
			t.Fatal("a stream came from a kakel that listens to nothing")
		}
		_ = c.Close()
	}
	if time.Since(began) > 10*time.Second {
		t.Fatal("the knock was let wait rather than turned away")
	}

	ln := door.Listen()
	defer func() { _ = ln.Close() }()
	got := make(chan string, 1)
	go func() {
		c, err := ln.Accept()
		if err != nil {
			got <- err.Error()
			return
		}
		defer func() { _ = c.Close() }()
		buf := make([]byte, 5)
		_, _ = io.ReadFull(c, buf)
		got <- string(buf)
	}()
	c, err := laptop.Join(ctx, n.server.dev.ID)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = c.Close() }()
	if _, err := c.Write([]byte("hello")); err != nil {
		t.Fatal(err)
	}
	select {
	case s := <-got:
		if s != "hello" {
			t.Fatalf("the server heard %q", s)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the stream never reached the server's listener")
	}
	if !door.Open() {
		t.Fatal("the door says nobody listens")
	}
	door.Close()
	if door.Open() {
		t.Fatal("the door listens after Close")
	}
}

// TestStayQueue checks that events that say how all of it stands cost one
// handling however many wait, that all else keeps its order, that behind
// closes once what came before is handled and no sooner, and that a full
// queue waits rather than grows.
func TestStayQueue(t *testing.T) {
	q := newStayQueue()
	closed := func(ch <-chan struct{}) bool {
		select {
		case <-ch:
			return true
		default:
			return false
		}
	}
	first := q.behind()
	if closed(first) {
		t.Fatal("Opened isn't handled yet, and nothing waits for it")
	}
	q.did()
	if !closed(first) || !closed(q.behind()) {
		t.Fatal("with everything handled, a knock still waits")
	}
	for v := range uint64(100) {
		q.put(NetEvent{Event: EventRoster, Roster: v + 1})
		if v == 50 {
			first = q.behind()
			q.put(NetEvent{Event: EventRemoved})
			q.put(NetEvent{Event: EventRecords, Records: 7})
		}
	}
	last := q.behind()
	take := func(want NetEvent) {
		t.Helper()
		e, ok := q.next()
		if !ok || e.Event != want.Event || e.Roster != want.Roster {
			t.Fatalf("came %+v, %v; want %+v", e, ok, want)
		}
	}
	take(NetEvent{Event: EventRoster, Roster: 100})
	if closed(first) {
		t.Error("a knock was let go while the roster before it was being read")
	}
	q.did()
	if !closed(first) || closed(last) {
		t.Error("handling the roster let go of other knocks than those behind it alone")
	}
	take(NetEvent{Event: EventRemoved})
	q.did()
	// One told of now, with the last one taken, is a reading of its own.
	q.put(NetEvent{Event: EventRoster, Roster: 101})
	take(NetEvent{Event: EventRecords})
	q.did()
	if !closed(last) {
		t.Error("a knock waits for an event that came after it")
	}
	take(NetEvent{Event: EventRoster, Roster: 101})

	for range stayQueueMost {
		q.put(NetEvent{Event: EventPhones})
	}
	put := make(chan struct{})
	go func() { q.put(NetEvent{Event: EventPhones}); close(put) }()
	select {
	case <-put:
		t.Error("a full queue took one more")
	case <-time.After(50 * time.Millisecond):
	}
	take(NetEvent{Event: EventPhones})
	<-put
	q.close()
	for range stayQueueMost {
		take(NetEvent{Event: EventPhones})
	}
	if _, ok := q.next(); ok {
		t.Error("more came than was put")
	}
}

// A sync that stalls, as the socket opens or as the relay tells of a
// change, holds up no knock: each is told at once, and that there is
// something before it.
func TestNetStayKnocksPastAStalledSync(t *testing.T) {
	n := newTestNet(t)
	n.pushed()
	s, _, lost := n.stayOf(n.server, nil)
	stalled, knocked := make(chan struct{}), make(chan (<-chan struct{}), 1)
	opened := make(chan struct{})
	s.Opened = func(*NetworkClient) { close(opened); <-stalled }
	s.Knock = func(c *NetworkClient, ticket, from string, behind <-chan struct{}) {
		knocked <- behind
		go func() { _ = c.Refuse(context.Background(), ticket, "") }()
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go s.Run(ctx)
	defer func() {
		select {
		case <-stalled:
		default:
			close(stalled)
		}
	}()
	<-opened
	go func() { _, _ = n.client(n.laptop.key).Join(ctx, n.server.dev.ID) }()
	var behind <-chan struct{}
	select {
	case behind = <-knocked:
	case <-time.After(10 * time.Second):
		t.Fatal("the knock waits for the sync")
	}
	select {
	case <-behind:
		t.Fatal("the knock was told that all before it is handled")
	default:
	}
	close(stalled)
	select {
	case <-behind:
	case <-time.After(10 * time.Second):
		t.Fatal("the knock was never told that the sync is over")
	}
	if lost.Load() != 0 {
		t.Fatal("the socket was lost meanwhile")
	}
}
