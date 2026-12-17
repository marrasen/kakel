package netmember

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math/rand/v2"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/marrasen/kakel/internal/longtest"
	"github.com/marrasen/kakel/internal/stallproxy"
	"github.com/marrasen/kakel/network"
)

// Three kakels write, sync with three relays and change the roster, all at
// once for a while. One relay is slow, one slow with a thin line, and one
// drops its connections now and then; syncs are cut off at random, by those
// who wait and by hand. In the end all hold one roster and every record as
// it was last written, nothing waits to be sent, and nobody has seen two
// rosters at one height.
func TestNothingIsLostToCutOffs(t *testing.T) {
	longtest.Only(t, "a load kept up for half a minute")
	const lasts = 25 * time.Second
	home, slowHome := slowRelay(t)
	picard, slowPicard := slowRelay(t)
	riker, slowRiker := slowRelay(t)
	laptop, admin := twoRelays(t, home, picard)
	if err := laptop.AddRelay(ctxOf(t), riker.rl, riker.claim, admin); err != nil {
		t.Fatal(err)
	}
	desktop, _ := joinAdmin(t, laptop, admin, "desktop")
	tower, _ := joinAdmin(t, laptop, admin, "tower")
	relays := []*dirRelay{home, picard, riker}
	lines := []*stallproxy.Slow{slowHome, slowPicard, slowRiker}
	kakels := []*Member{laptop, desktop, tower}

	var mu sync.Mutex
	seen := map[uint64]string{}
	wrote := map[string]string{}
	for _, k := range kakels {
		k.Store.OnRoster(func() {
			r, err := k.Roster()
			if err != nil {
				t.Error(err)
				return
			}
			mu.Lock()
			defer mu.Unlock()
			if h, ok := seen[r.Version]; ok && h != string(r.Hash()) {
				t.Errorf("two rosters at version %d", r.Version)
			}
			seen[r.Version] = string(r.Hash())
		})
	}

	slowHome.Set(120*time.Millisecond, 0)
	slowPicard.Set(40*time.Millisecond, 60_000)
	slowRiker.Set(300*time.Millisecond, 0)
	ctx, stop := context.WithTimeout(t.Context(), lasts)
	defer stop()
	upTo := func(d time.Duration) time.Duration { return time.Duration(rand.Int64N(int64(d))) }
	var all sync.WaitGroup
	turns := make([]Turns, len(kakels))
	all.Go(func() {
		for sleepCtx(ctx, 500*time.Millisecond+upTo(3*time.Second)) {
			slowRiker.Cut()
		}
	})
	var synced, cut, changed, unchanged int
	for i, k := range kakels {
		turns := &turns[i]
		// Syncs, some given up on before they are done.
		for _, d := range relays {
			all.Go(func() {
				c := d.ClientOf(k)
				defer c.Close()
				since := uint64(0)
				for sleepCtx(ctx, 300*time.Millisecond+upTo(time.Second)) {
					within := time.Minute
					if rand.IntN(3) == 0 {
						within = upTo(2 * time.Second)
					}
					each, cancel := context.WithTimeout(ctx, within)
					var err error
					_ = turns.Do(each, func(ctx context.Context) error {
						var v0, v1 *network.Roster
						v0, _ = k.Roster()
						since, _, err = k.SyncPart(ctx, c, since, func(ctx context.Context) { _, _ = k.MendKeysOn(ctx, c) })
						v1, _ = k.Roster()
						if v1.Version < v0.Version {
							t.Errorf("%s went from version %d back to %d", k.Info.DeviceName, v0.Version, v1.Version)
						}
						return err
					})
					cancel()
					if err != nil {
						since = 0
					}
					mu.Lock()
					if err != nil {
						cut++
					} else {
						synced++
					}
					mu.Unlock()
				}
			})
		}
		// Records of its own, each written a few times.
		all.Go(func() {
			ids := []string{network.NewID(), network.NewID(), network.NewID(), network.NewID()}
			for n := 0; sleepCtx(ctx, upTo(1200*time.Millisecond)); n++ {
				id := ids[rand.IntN(len(ids))]
				if rand.IntN(3) == 0 {
					id = network.NewID()
				}
				name := fmt.Sprintf("%s %d %0*d", k.Info.DeviceName, n, rand.IntN(4000), 0)
				body, _ := json.Marshal(map[string]string{"name": name})
				turns.LockNow()
				_, err := k.Write(id, network.KindMachine, "", body, false)
				turns.Unlock()
				if err != nil {
					t.Error(err)
					continue
				}
				mu.Lock()
				wrote[id] = string(body)
				mu.Unlock()
			}
		})
	}
	// The roster changes, through Home, which never drops a line.
	all.Go(func() {
		for on := true; sleepCtx(ctx, upTo(4*time.Second)); on = !on {
			err := turns[0].DoNow(t.Context(), func(ctx context.Context) error { return laptop.SetPhoneNames(ctx, admin, on) })
			mu.Lock()
			if err != nil {
				t.Logf("a change that failed: %v", err)
				unchanged++
			} else {
				changed++
			}
			mu.Unlock()
		}
	})
	all.Wait()
	t.Logf("%d syncs went through and %d didn't; %d roster changes went through and %d didn't; %d records",
		synced, cut, changed, unchanged, len(wrote))

	for _, l := range lines {
		l.Set(0, 0)
	}
	for range 3 {
		for i, k := range kakels {
			for _, d := range relays {
				var err error
				for try := range 30 {
					// A relay is asked no faster than it allows.
					time.Sleep(time.Duration(min(try, 5)) * 200 * time.Millisecond)
					if _, _, err = syncPart(t, &turns[i], k, d, 0); err == nil {
						break
					}
				}
				if err != nil {
					t.Fatalf("%s: %v", k.Info.DeviceName, err)
				}
			}
		}
	}
	want := rosterOf(t, laptop)
	for _, k := range kakels {
		if r := rosterOf(t, k); r.Version != want.Version || !slices.Equal(r.Hash(), want.Hash()) {
			t.Errorf("%s holds version %d, the laptop %d", k.Info.DeviceName, r.Version, want.Version)
		}
		if n := k.Waiting(); n != 0 {
			t.Errorf("%s has %d records waiting to be sent", k.Info.DeviceName, n)
		}
		r := rosterOf(t, k)
		ring, err := k.Store.Keyring(k.Keys.Box)
		if err != nil {
			t.Fatal(err)
		}
		for id, body := range wrote {
			sl, ok, err := k.Store.Record(id)
			if err != nil || !ok {
				t.Errorf("%s lacks a record: %v", k.Info.DeviceName, err)
				continue
			}
			if _, rec, err := network.Unseal(r.Network, sl, ring); err != nil || string(rec.Body) != body {
				t.Errorf("%s holds %.40s, not %.40s, %v", k.Info.DeviceName, rec.Body, body, err)
			}
		}
	}
	for i, d := range relays {
		held := holdsOn(t, laptop, d)
		for id := range wrote {
			if _, ok := held[id]; !ok {
				t.Error(errors.New("relay " + fmt.Sprint(i) + " lacks a record"))
			}
		}
	}
}
