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
	s.Knock = func(c *NetworkClient, ticket, from string) {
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
