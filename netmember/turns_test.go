package netmember

import (
	"context"
	"errors"
	"net"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/marrasen/kakel/internal/stallproxy"
	"github.com/marrasen/kakel/network"
	"github.com/marrasen/kakel/relay"
)

// hangingRelay is a client of a relay that takes connections and never
// says a word.
func hangingRelay(t *testing.T) *relay.NetworkClient {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	var conns []net.Conn
	t.Cleanup(func() {
		_ = ln.Close()
		mu.Lock()
		defer mu.Unlock()
		for _, c := range conns {
			_ = c.Close()
		}
	})
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			mu.Lock()
			conns = append(conns, c)
			mu.Unlock()
		}
	}()
	keys, err := NewKeys()
	if err != nil {
		t.Fatal(err)
	}
	c := clientFor(network.Relay{Address: ln.Addr().String(), Pin: make([]byte, 32)}, keys.Device)
	t.Cleanup(c.Close)
	return c
}

// A part whose relay stalls gives the turn to those who wait, in the order
// they came, and is tried again until its time is up. With nobody waiting
// it isn't cut off.
func TestAStalledPartGivesWay(t *testing.T) {
	var turns Turns
	stalled := hangingRelay(t)
	tries := 0
	started, over := make(chan struct{}), make(chan error, 1)
	began := time.Now()
	go func() {
		over <- turns.Do(t.Context(), func(ctx context.Context) error {
			return Part(ctx, 12*time.Second, func(ctx context.Context) error {
				if tries++; tries == 1 {
					close(started)
				}
				_, err := stalled.Rosters(ctx, 0)
				return err
			})
		})
	}()
	<-started
	time.Sleep(giveWayAfter + 500*time.Millisecond)
	var order []int
	var all sync.WaitGroup
	for i := range 3 {
		all.Go(func() {
			time.Sleep(time.Duration(i) * 100 * time.Millisecond)
			turns.Lock()
			order = append(order, i)
			turns.Unlock()
		})
	}
	all.Wait()
	// At least a second less than the part's time, or it never gave way.
	if took := time.Since(began); took > 11*time.Second {
		t.Errorf("those who waited had their turn after %v", took)
	}
	if !slices.Equal(order, []int{0, 1, 2}) {
		t.Errorf("their turns came in the order %v", order)
	}
	err := <-over
	if err == nil || errors.Is(err, context.Canceled) {
		t.Errorf("the part ended with %v", err)
	}
	if tries < 2 {
		t.Errorf("the part was tried %d times", tries)
	}
	// The turn is given back.
	turns.Lock()
	turns.Unlock() //nolint:staticcheck // Taking it is the test.
}

// What is in a part but asks no relay is never cut off, however long
// others wait.
func TestAPartThatAsksNobodyIsNotCutOff(t *testing.T) {
	var turns Turns
	started, done := make(chan struct{}), make(chan error, 1)
	tries := 0
	go func() {
		done <- turns.Do(t.Context(), func(ctx context.Context) error {
			return Part(ctx, time.Minute, func(ctx context.Context) error {
				if tries++; tries == 1 {
					close(started)
				}
				time.Sleep(2 * giveWayAfter)
				return ctx.Err()
			})
		})
	}()
	<-started
	turns.Lock()
	turns.Unlock() //nolint:staticcheck // Waiting for it is the test.
	if err := <-done; err != nil || tries != 1 {
		t.Errorf("tried %d times, %v", tries, err)
	}
}

// stallableRelay is a relay reached through a proxy that can stall it.
func stallableRelay(t *testing.T) (*dirRelay, *stallproxy.Proxy) {
	t.Helper()
	d := startDirRelay(t)
	p, err := stallproxy.New(d.rl.Address)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(p.Close)
	d.rl.Address = p.Addr()
	return d, p
}

// The first relay of the roster stalls, before its TLS handshake, after it,
// or as it is given the change: a phone is removed through the second all
// the same, long before the first would have been given up on, and whoever
// waits for the turn meanwhile soon has it.
func TestAStalledRelayHoldsUpNoRemoval(t *testing.T) {
	for _, c := range []struct {
		name string
		how  stallproxy.How
	}{{"before TLS", stallproxy.BeforeTLS}, {"after TLS", stallproxy.AfterTLS}, {"as it is given the change", stallproxy.Not}} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			home, proxy := stallableRelay(t)
			picard := startDirRelay(t)
			laptop, _, admin := create(t, home.testRelay)
			if err := laptop.AddRelay(ctxOf(t), picard.rl, picard.claim, admin); err != nil {
				t.Fatal(err)
			}
			id := network.NewID()
			if _, err := laptop.AddPhone(ctxOf(t), admin, id, "pixel", wgPub(t)); err != nil {
				t.Fatal(err)
			}
			on := picard.ClientOf(laptop)
			defer on.Close()
			gone := func() bool {
				p, err := on.Rosters(t.Context(), rosterOf(t, laptop).Version-1)
				if err != nil || len(p.Rosters) == 0 {
					return false
				}
				r, _, err := laptop.Store.Roster()
				if err != nil {
					return false
				}
				_, in := r.Phone(id)
				return !in && holdsVersion(p, r)
			}

			var turns Turns
			proxy.Stall(c.how)
			done := make(chan error, 1)
			began := time.Now()
			go func() {
				done <- turns.Do(t.Context(), func(ctx context.Context) error {
					_, err := laptop.changeRoster(ctx, admin, nil, func(next *network.Roster) (bool, error) {
						if c.how == stallproxy.Not {
							proxy.Mute()
						}
						next.Phones = nil
						return true, nil
					})
					if err != nil {
						return err
					}
					if laptop.EveryRelayHolds(ctx) == nil {
						return errors.New("a relay that says nothing is said to hold the change")
					}
					return nil
				})
			}()
			var longest time.Duration
			taken := time.Duration(0)
			for over := false; !over; {
				asked := time.Now()
				turns.Lock()
				longest = max(longest, time.Since(asked))
				if taken == 0 && gone() {
					taken = time.Since(began)
				}
				turns.Unlock()
				select {
				case err := <-done:
					if err != nil {
						t.Error(err)
					}
					over = true
				case <-time.After(100 * time.Millisecond):
				}
			}
			t.Logf("picard held it after %v; the longest wait for the turn was %v; all over after %v", taken, longest, time.Since(began))
			// Both are 2 to 3 s; given up on, the relay took 10 at least.
			if taken == 0 || taken > 8*time.Second {
				t.Errorf("picard held the change after %v", taken)
			}
			if longest > 8*time.Second {
				t.Errorf("others waited %v for their turn", longest)
			}
		})
	}
}

// ClientOf is a client of d as k.
func (d *dirRelay) ClientOf(k *Member) *relay.NetworkClient { return k.ClientOf(d.rl) }
