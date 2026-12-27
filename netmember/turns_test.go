package netmember

import (
	"context"
	"crypto/ed25519"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/marrasen/kakel/internal/longtest"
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
			return Part(ctx, 12*time.Second, "stalled", func(ctx context.Context) error {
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
	if err == nil || errors.Is(err, context.Canceled) || !errors.Is(err, ErrKeptWaiting) {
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
			return Part(ctx, time.Minute, "any", func(ctx context.Context) error {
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
			// Both are 3 s, or 6 as it is given the change; given up on, the
			// relay took 10 at least.
			if taken == 0 || taken > 9500*time.Millisecond {
				t.Errorf("picard held the change after %v", taken)
			}
			if longest > 9500*time.Millisecond {
				t.Errorf("others waited %v for their turn", longest)
			}
		})
	}
}

// ClientOf is a client of d as k.
func (d *dirRelay) ClientOf(k *Member) *relay.NetworkClient { return k.ClientOf(d.rl) }

// slowRelay is a relay reached through a proxy that can be slow.
func slowRelay(t *testing.T) (*dirRelay, *stallproxy.Slow) {
	t.Helper()
	d := startDirRelay(t)
	p, err := stallproxy.NewSlow(d.rl.Address)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(p.Close)
	d.rl.Address = p.Addr()
	return d, p
}

// twoRelays is a laptop on two relays.
func twoRelays(t *testing.T, home, picard *dirRelay) (*Member, ed25519.PrivateKey) {
	t.Helper()
	laptop, _, admin := create(t, home.testRelay)
	if err := laptop.AddRelay(ctxOf(t), picard.rl, picard.claim, admin); err != nil {
		t.Fatal(err)
	}
	return laptop, admin
}

// syncPart syncs k with d in full with the turn, as the app does.
func syncPart(t *testing.T, turns *Turns, k *Member, d *dirRelay, since uint64) (uint64, SyncReport, error) {
	t.Helper()
	c := d.ClientOf(k)
	defer c.Close()
	var next uint64
	var rep SyncReport
	err := turns.Do(t.Context(), func(ctx context.Context) (err error) {
		next, rep, err = k.SyncPart(ctx, c, since, func(ctx context.Context) {
			if _, err := k.MendKeysOn(ctx, c); err != nil && ctx.Err() == nil {
				t.Logf("send keys: %v", err)
			}
		})
		return err
	})
	return next, rep, err
}

// Two relays that are slow but answer, with round trips of half a second,
// both finish their syncs, though each waits for the other.
func TestTwoSlowRelaysBothSync(t *testing.T) {
	t.Parallel()
	home, slowHome := slowRelay(t)
	picard, slowPicard := slowRelay(t)
	laptop, _ := twoRelays(t, home, picard)
	share(t, laptop, network.NewID(), "box")
	slowHome.Set(250*time.Millisecond, 0)
	slowPicard.Set(250*time.Millisecond, 0)
	began, taken := time.Now(), slowHome.Taken()+slowPicard.Taken()
	var turns Turns
	var both sync.WaitGroup
	for _, d := range []*dirRelay{home, picard} {
		both.Go(func() {
			if _, rep, err := syncPart(t, &turns, laptop, d, 0); err != nil || rep.Waiting != 0 {
				t.Errorf("after %v: %d records wait, %v", time.Since(began), rep.Waiting, err)
			}
		})
	}
	both.Wait()
	conns := slowHome.Taken() + slowPicard.Taken() - taken
	t.Logf("both synced after %v, with %d connections", time.Since(began), conns)
	if conns > 12 {
		t.Errorf("they took %d connections", conns)
	}
}

// A slow sync finishes though somebody asks for the turn every two seconds,
// as the page of an open invite does: one whose round trips are shorter than
// what a relay is first let be quiet for, and one whose are longer.
func TestASlowSyncGetsPastAPoller(t *testing.T) {
	for _, c := range []struct {
		name  string
		delay time.Duration
	}{{"answers in 0.8 s", 400 * time.Millisecond}, {"answers in 1.4 s", 700 * time.Millisecond}} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			home, slow := slowRelay(t)
			laptop, _, _ := create(t, home.testRelay)
			slow.Set(c.delay, 0)
			var turns Turns
			ctx, stop := context.WithCancel(t.Context())
			var poller sync.WaitGroup
			poller.Go(func() {
				for sleepCtx(ctx, 2*time.Second) {
					turns.Lock()
					turns.Unlock() //nolint:staticcheck // Waiting for it is the test.
				}
			})
			began := time.Now()
			_, _, err := syncPart(t, &turns, laptop, home, 0)
			t.Logf("synced after %v", time.Since(began))
			if err != nil {
				t.Error(err)
			}
			stop()
			poller.Wait()
		})
	}
}

// A relay that stalls for good is given longer turns, but seldom, however
// often its sync starts again: others have the turn most of the time, and a
// step of the user's never waits for more than about a second.
func TestAStalledRelaysLongTurnsAreSeldom(t *testing.T) {
	synctest.Test(t, stalledRelaysLongTurnsAreSeldom)
}

// stalls asks nobody, and is to turns what a NetworkClient is as it asks a
// relay that takes the connection and never says a word. No real relay can
// be asked on synctest's clock, which stands still while a socket is waited
// for. TestAStalledPartGivesWay asks one.
func stalls(ctx context.Context, turns *Turns) error {
	turns.mu.Lock()
	p := turns.part
	turns.mu.Unlock()
	heard, over := turns.began(p)
	defer over()
	heard()
	<-ctx.Done()
	return ctx.Err()
}

func stalledRelaysLongTurnsAreSeldom(t *testing.T) {
	var turns Turns
	ctx, stop := context.WithTimeout(t.Context(), time.Minute)
	defer stop()
	var all sync.WaitGroup
	all.Go(func() {
		for ctx.Err() == nil {
			_ = turns.Do(ctx, func(ctx context.Context) error {
				return Part(ctx, syncWithin, "stalled", func(ctx context.Context) error {
					return stalls(ctx, &turns)
				})
			})
			// As the app's first wait before another try.
			sleepCtx(ctx, 5*time.Second)
		}
	})
	var mu sync.Mutex
	var waited, longest, users time.Duration
	all.Go(func() {
		for ctx.Err() == nil {
			asked := time.Now()
			turns.Lock()
			d := time.Since(asked)
			turns.Unlock()
			mu.Lock()
			waited, longest = waited+d, max(longest, d)
			mu.Unlock()
			sleepCtx(ctx, 50*time.Millisecond)
		}
	})
	all.Go(func() {
		for sleepCtx(ctx, 3*time.Second) {
			asked := time.Now()
			turns.LockNow()
			users = max(users, time.Since(asked))
			turns.Unlock()
		}
	})
	all.Wait()
	t.Logf("others waited %v of a minute, %v at most; the user's steps %v at most", waited, longest, users)
	if waited > 25*time.Second {
		t.Errorf("others waited %v of a minute for a relay that stalls", waited)
	}
	if longest > quietMost+2*time.Second {
		t.Errorf("others waited %v at once", longest)
	}
	if users > giveWayAfter+2*time.Second {
		t.Errorf("a step of the user's waited %v", users)
	}
}

// What the user waits for goes first, and a relay that answers, but slowly,
// holds it up for a second, not for its whole turn. Its sync then still
// finishes.
func TestTheUsersStepsGoFirst(t *testing.T) {
	t.Parallel()
	home, slow := slowRelay(t)
	laptop, _, _ := create(t, home.testRelay)
	slow.Set(350*time.Millisecond, 0)
	var turns Turns
	done := make(chan error, 1)
	go func() {
		_, _, err := syncPart(t, &turns, laptop, home, 0)
		done <- err
	}()
	time.Sleep(200 * time.Millisecond)
	var order []string
	var all sync.WaitGroup
	asked := time.Now()
	all.Go(func() { turns.Lock(); order = append(order, "other"); turns.Unlock() })
	time.Sleep(100 * time.Millisecond)
	all.Go(func() {
		_ = turns.DoNow(t.Context(), func(context.Context) error {
			order = append(order, "user")
			return nil
		})
		if d := time.Since(asked); d > 2*time.Second {
			t.Errorf("the user's step waited %v", d)
		}
	})
	all.Wait()
	if !slices.Equal(order, []string{"user", "other"}) {
		t.Errorf("their turns came in the order %v", order)
	}
	if err := <-done; err != nil {
		t.Error(err)
	}
}

// A relay that lost its records, on a slow line, has them all back though
// the refill is cut off again and again; and one cut off for good says so,
// with no line for each record, and is asked for everything next time.
func TestARefillCutOffGoesOn(t *testing.T) {
	longtest.Only(t, "a refill over a slow line")
	t.Parallel()
	const records = 40
	home, slow := slowRelay(t)
	laptop, _, _ := create(t, home.testRelay)
	for i := range records {
		share(t, laptop, network.NewID(), fmt.Sprint("box ", i, strings.Repeat("x", 20_000)))
	}
	syncOK(t, laptop)
	// The proxy stays, and its relay starts again behind it.
	proxied := home.rl.Address
	home.stop()
	if err := os.Remove(filepath.Join(home.dir, relay.RecordsFile)); err != nil {
		t.Fatal(err)
	}
	home.start(t, slow.To())
	past := home.rl
	home.rl.Address = proxied
	slow.Set(20*time.Millisecond, 100_000)

	// Cut off by hand in the refill, with a sync that only asks what
	// changed: it finds that the relay lost what it held.
	c, straight := home.ClientOf(laptop), laptop.ClientOf(past)
	defer c.Close()
	defer straight.Close()
	ctx, cancel := context.WithCancel(t.Context())
	time.AfterFunc(9*time.Second, cancel)
	next, rep, err := laptop.Sync(ctx, c, 50)
	if !errors.Is(err, context.Canceled) {
		t.Errorf("a sync cut off in the refill: %v", err)
	}
	if next != 0 {
		t.Errorf("the next sync asks for what changed after %d, not everything", next)
	}
	// No head names a record the relay hasn't been given yet.
	if p, err := straight.Records(t.Context(), 0); err != nil || len(p.Records) < records && len(p.Heads) > 0 {
		t.Errorf("the relay holds %d records of %d, and %d heads, %v", len(p.Records), records, len(p.Heads), err)
	}
	if len(rep.Problems) > 2 {
		t.Errorf("%d problems for the Window Log, the first %q", len(rep.Problems), rep.Problems[0])
	}

	// And by those who wait.
	var turns Turns
	began := time.Now()
	polled, stop := context.WithCancel(t.Context())
	var poller sync.WaitGroup
	poller.Go(func() {
		for sleepCtx(polled, 300*time.Millisecond) {
			_ = turns.DoNow(polled, func(context.Context) error { return nil })
			if time.Since(began) > 6*time.Second {
				return
			}
		}
	})
	_, rep, err = syncPart(t, &turns, laptop, home, next)
	t.Logf("given back after %v", time.Since(began))
	stop()
	poller.Wait()
	if err != nil {
		t.Error(err)
	}
	slow.Set(0, 0)
	p, err := c.Records(t.Context(), 0)
	if err != nil || len(p.Records) < records {
		t.Errorf("the relay holds %d records of %d, %v", len(p.Records), records, err)
	}
	if len(rep.Problems) > 0 {
		t.Errorf("%d problems, the first %q", len(rep.Problems), rep.Problems[0])
	}
}

// A relay that lost the network's keys has them back though the sync was cut
// off as they went, when the sync itself had nothing left to say.
func TestKeysCutOffAreSentAgain(t *testing.T) {
	t.Parallel()
	home := startDirRelay(t)
	laptop, _, _ := create(t, home.testRelay)
	home.wipe(t, relay.KeysFile)
	c := home.ClientOf(laptop)
	defer c.Close()
	stalled := hangingRelay(t)
	var turns Turns
	tries := 0
	err := turns.Do(t.Context(), func(ctx context.Context) error {
		_, _, err := laptop.SyncPart(ctx, c, 0, func(ctx context.Context) {
			if tries++; tries == 1 {
				// The relay stalls here, and somebody waits.
				go func() { turns.Lock(); turns.Unlock() }() //nolint:staticcheck // Waiting for it is the test.
				_, _ = stalled.Rosters(ctx, 0)
			}
			_, _ = laptop.MendKeysOn(ctx, c)
		})
		return err
	})
	if err != nil || tries != 2 {
		t.Errorf("%d tries, %v", tries, err)
	}
	if kp, err := c.Keys(t.Context()); err != nil || len(kp.Keys) == 0 {
		t.Errorf("the relay holds %d keys, %v", len(kp.Keys), err)
	}

	// Cut off and out of time, the sync says that it isn't done.
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	if _, _, err := laptop.SyncPart(ctx, c, 0, func(context.Context) { cancel() }); err == nil {
		t.Error("a sync cut off in the keys says it is done")
	}
}

// The first relay holds another admin's newer version, and takes three
// seconds to say so: the change waits for that no, and is signed on top,
// rather than given to the second relay, which would part the roster in two.
func TestALateNoDoesNotPartTheRoster(t *testing.T) {
	t.Parallel()
	home, slow := slowRelay(t)
	picard := startDirRelay(t)
	laptop, admin := twoRelays(t, home, picard)
	desktop, deskAdmin := joinAdmin(t, laptop, admin, "desktop")
	for _, d := range []*dirRelay{home, picard} {
		syncWith(t, desktop, d)
	}
	first := true
	id := network.NewID()
	_, err := laptop.changeRoster(ctxOf(t), admin, nil, func(next *network.Roster) (bool, error) {
		if first {
			first = false
			// The desktop's, on Home alone.
			r := rosterOf(t, desktop).Next()
			r.PhoneNames = !r.PhoneNames
			sr, _, err := network.Sign(r, deskAdmin)
			if err != nil {
				t.Fatal(err)
			}
			c := home.ClientOf(desktop)
			defer c.Close()
			if _, err := c.PushRosters(ctxOf(t), relay.RosterPush{Base: r.Version - 1, Rosters: []network.SignedRoster{sr}}); err != nil {
				t.Fatal(err)
			}
			if err := desktop.Store.PutRoster(sr); err != nil {
				t.Fatal(err)
			}
			slow.Set(1500*time.Millisecond, 0)
		}
		next.Phones = append(next.Phones, network.Phone{ID: id, WireGuard: wgPub(t), Addr: netip.MustParseAddr("10.98.98.2")})
		return true, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	slow.Set(0, 0)
	for range 2 {
		for _, k := range []*Member{laptop, desktop} {
			for _, d := range []*dirRelay{home, picard} {
				c := d.ClientOf(k)
				if _, _, err := k.Sync(ctxOf(t), c, 0); err != nil {
					t.Errorf("%s: %v", k.Info.DeviceName, err)
				}
				c.Close()
			}
		}
	}
	l, d := rosterOf(t, laptop), rosterOf(t, desktop)
	if l.Version != d.Version || !slices.Equal(l.Hash(), d.Hash()) {
		t.Errorf("the laptop holds version %d, %x, and the desktop %d, %x", l.Version, l.Hash()[:4], d.Version, d.Hash()[:4])
	}
	if _, in := d.Phone(id); !in || !d.PhoneNames {
		t.Errorf("a change was lost: %+v", d)
	}
}

// One change of the user's after another doesn't keep a relay that answers,
// but slowly, from being synced.
func TestManyChangesDoNotStarveASync(t *testing.T) {
	t.Parallel()
	home, slow := slowRelay(t)
	laptop, _, _ := create(t, home.testRelay)
	slow.Set(250*time.Millisecond, 0)
	var turns Turns
	ctx, stop := context.WithCancel(t.Context())
	var user sync.WaitGroup
	var longest time.Duration
	user.Go(func() {
		for sleepCtx(ctx, 300*time.Millisecond) {
			asked := time.Now()
			_ = turns.DoNow(ctx, func(context.Context) error { return nil })
			longest = max(longest, time.Since(asked))
		}
	})
	began := time.Now()
	_, _, err := syncPart(t, &turns, laptop, home, 0)
	t.Logf("synced after %v", time.Since(began))
	stop()
	user.Wait()
	if err != nil {
		t.Error(err)
	}
	if longest > userMost+2*time.Second {
		t.Errorf("a change waited %v", longest)
	}
}

// A part cut off is tried again though it says nothing went wrong.
func TestAPartGivesWayWhateverItSays(t *testing.T) {
	t.Parallel()
	stalled := hangingRelay(t)
	var turns Turns
	tries := 0
	err := turns.Do(t.Context(), func(ctx context.Context) error {
		return Part(ctx, 30*time.Second, "stalled", func(ctx context.Context) error {
			if tries++; tries == 1 {
				go func() { turns.Lock(); turns.Unlock() }() //nolint:staticcheck // Waiting for it is the test.
				_, _ = stalled.Rosters(ctx, 0)
			}
			return nil
		})
	})
	if err != nil || tries != 2 {
		t.Errorf("tried %d times, %v", tries, err)
	}
}

// A part whose relay says nothing until its time runs out, with nobody
// waiting to cut it off, was kept waiting all the same, and says so.
func TestAPartThatRunsOutWasKeptWaiting(t *testing.T) {
	t.Parallel()
	stalled := hangingRelay(t)
	var turns Turns
	err := turns.Do(t.Context(), func(ctx context.Context) error {
		return Part(ctx, 300*time.Millisecond, "stalled", func(ctx context.Context) error {
			_, err := stalled.Rosters(ctx, 0)
			return err
		})
	})
	if !errors.Is(err, ErrKeptWaiting) || !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("a part that ran out ended with %v", err)
	}
	// One that fails by itself, in its time, was not.
	err = turns.Do(t.Context(), func(ctx context.Context) error {
		return Part(ctx, time.Minute, "any", func(context.Context) error { return errors.New("refused") })
	})
	if err == nil || errors.Is(err, ErrKeptWaiting) {
		t.Errorf("a part that was refused ended with %v", err)
	}
}
