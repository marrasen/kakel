package netmember

import (
	"errors"
	"fmt"
	"maps"
	"math/rand/v2"
	"net/http"
	"os"
	"slices"
	"strconv"
	"testing"
	"time"

	"github.com/marrasen/kakel/network"
	"github.com/marrasen/kakel/relay"
)

// Three kakels and two relays, where most things go wrong at random: pushes
// lost before they arrive or after, relays that refuse a record or all of
// them, and kakels that start again. Whatever happens, no relay is ever given
// a head that names what it lacks, and no kakel is told that one hides
// something. Once it is over every kakel and both relays hold the last edit
// of each record, and nothing waits.
//
// KAKEL_FAULTS is a seed to run in place of the usual ones.
func TestTheLastEditGetsEverywhere(t *testing.T) {
	seeds := []uint64{1, 2, 3}
	if s, err := strconv.ParseUint(os.Getenv("KAKEL_FAULTS"), 10, 64); err == nil {
		seeds = []uint64{s}
	}
	for _, seed := range seeds {
		t.Run(fmt.Sprint("seed ", seed), func(t *testing.T) { lastEditGetsEverywhere(t, seed) })
	}
}

func lastEditGetsEverywhere(t *testing.T, seed uint64) {
	logTo(t)
	rnd := rand.New(rand.NewPCG(seed, 479))
	laptop, desktop, admin, home, picard := homeAndPicard(t)
	tablet, _ := joinAdmin(t, laptop, admin, "tablet")
	kakels := []*Member{laptop, desktop, tablet}
	relays := []*dirRelay{home, picard}

	ids := make([]string, 8)
	for i := range ids {
		ids[i] = network.NewID()
	}
	for i, k := range kakels {
		t.Logf("%s is %s", k.Info.DeviceName, k.Info.Device)
		t.Logf("relay %s", relays[i%2].rl.Address)
	}
	// want is the last edit of each record, "" for a deletion.
	want := map[string]string{}

	// faults says things go wrong, and refuses the records each relay won't
	// take now.
	faults, refuses := true, map[string]string{}
	onPushTo(t, func(to string, p relay.RecordPush, send func() error) error {
		if !faults {
			return send()
		}
		if id := refuses[to]; id != "" && has(p, id) {
			return refusesNow(http.StatusBadRequest, "not a record the relay keeps", 0)
		}
		switch rnd.IntN(12) {
		case 0:
			return errors.New("connection reset by peer")
		case 1:
			return errors.Join(send(), errors.New("connection reset by peer"))
		case 2:
			return &relay.NetStatusError{Status: http.StatusServiceUnavailable}
		case 3:
			return refusesNow(http.StatusForbidden, "a record's sealer", 99)
		case 4:
			return &relay.NetStatusError{Status: http.StatusRequestEntityTooLarge}
		}
		return send()
	})
	// look reads what d holds, as k.
	look := func(k *Member, d *dirRelay) (held map[string]network.Sealed, heads network.Heads) {
		c := k.ClientOf(d.rl)
		defer c.Close()
		p, err := c.Records(ctxOf(t), 0)
		for busy(err) {
			time.Sleep(200 * time.Millisecond)
			p, err = c.Records(ctxOf(t), 0)
		}
		if err != nil {
			t.Fatal(err)
		}
		held, heads = map[string]network.Sealed{}, network.Heads{}
		for _, sl := range p.Records {
			held[sl.ID] = sl
		}
		r, _ := k.Roster()
		for _, sh := range p.Heads {
			h, err := network.OpenHead(r, sh)
			if err != nil {
				t.Fatal(err)
			}
			_ = heads.Add(h)
		}
		return held, heads
	}
	sync := func(k *Member, d *dirRelay) {
		c := k.ClientOf(d.rl)
		defer c.Close()
		_, rep, err := k.Sync(ctxOf(t), c, 0)
		for !faults && busy(err) {
			time.Sleep(200 * time.Millisecond)
			_, rep, err = k.Sync(ctxOf(t), c, 0)
		}
		if err != nil && !faults {
			t.Fatalf("%s with %s: %v", k.Info.DeviceName, c.Addr, err)
		}
		said := rep.Stale
		if !faults {
			said = slices.Concat(rep.Stale, rep.Problems)
		}
		t.Logf("%s synced with %s, sent %d, took %d, aside %d: %v", k.Info.DeviceName, c.Addr, rep.Sent, rep.Took, rep.Aside, err)
		for _, line := range said {
			t.Errorf("%s: %s", k.Info.DeviceName, line)
		}
		held, heads := look(k, d)
		for w, h := range heads {
			t.Logf("  the head of %s there is %d: %v", shortID(w), h.Seq, h.Revisions)
			for id, rev := range h.Revisions {
				if held[id].Revision < rev {
					t.Errorf("after %s synced, the head of %s at %s names revision %d of %s, and it holds %d",
						k.Info.DeviceName, w, c.Addr, rev, id, held[id].Revision)
				}
			}
		}
	}

	for step := range 60 {
		i := rnd.IntN(len(kakels))
		k := kakels[i]
		switch n := rnd.IntN(20); {
		case n < 8:
			id := ids[rnd.IntN(len(ids))]
			// Edits are told apart by their time, to the millisecond.
			time.Sleep(2 * time.Millisecond)
			if want[id] = fmt.Sprintf("edit %d", step); rnd.IntN(4) == 0 {
				want[id] = ""
				if _, err := k.Write(id, network.KindMachine, "", nil, true); err != nil {
					t.Fatal(err)
				}
			} else {
				share(t, k, id, want[id])
			}
			t.Logf("%s wrote %s, %q", k.Info.DeviceName, id, want[id])
		case n < 17:
			sync(k, relays[rnd.IntN(len(relays))])
		case n < 19:
			addr := relays[rnd.IntN(len(relays))].rl.Address
			refuses[addr] = append(ids, "", "")[rnd.IntN(len(ids)+2)]
			t.Logf("%s refuses %q", addr, refuses[addr])
		default:
			again, err := Open(k.Dir)
			if err != nil {
				t.Fatal(err)
			}
			kakels[i] = again
			t.Logf("%s started again", k.Info.DeviceName)
		}
		if t.Failed() {
			t.Fatalf("at step %d", step)
		}
	}

	faults = false
	for i, k := range kakels {
		again, err := Open(k.Dir)
		if err != nil {
			t.Fatal(err)
		}
		kakels[i] = again
	}
	const rounds = 4
	for range rounds {
		for _, k := range kakels {
			for _, d := range relays {
				sync(k, d)
			}
		}
	}
	var held [2]map[string]network.Sealed
	var heads [2]network.Heads
	for i, d := range relays {
		held[i], heads[i] = look(laptop, d)
	}
	wrong := func() (out []string) {
		for _, k := range kakels {
			for _, id := range slices.Sorted(maps.Keys(want)) {
				sl, ok, err := k.Store.Record(id)
				if err != nil || !ok {
					out = append(out, fmt.Sprintf("%s holds no %s: %v", k.Info.DeviceName, id, err))
					continue
				}
				r, _ := k.Roster()
				ring, _ := k.Store.Keyring(k.Keys.Box)
				_, rec, err := network.Unseal(r.Network, sl, ring)
				if err != nil {
					t.Fatal(err)
				}
				name := ""
				if !rec.Deleted {
					name, _ = nameOf(t, k, id)
				}
				if name != want[id] {
					out = append(out, fmt.Sprintf("%s holds %q of %s, want %q", k.Info.DeviceName, name, id, want[id]))
				}
				for i, d := range relays {
					// The same edit: it may have been sealed more than once, as
					// after an answer that was lost.
					_, got, err := network.Unseal(r.Network, held[i][id], ring)
					if err != nil || got.Revision != rec.Revision || !sameEdit(got, rec) {
						out = append(out, fmt.Sprintf("%s holds revision %d of %s, by %s at %d, and %s %d, by %s at %d: %v", d.rl.Address,
							got.Revision, id, shortID(got.Writer), got.Time, k.Info.DeviceName, rec.Revision, shortID(rec.Writer), rec.Time, err))
					}
				}
			}
			if n := k.Waiting(); n > 0 {
				out = append(out, fmt.Sprintf("%s has %d waiting", k.Info.DeviceName, n))
			}
		}
		return out
	}
	for _, line := range wrong() {
		t.Error(line)
	}
	// The heads got there too, the same at both, naming all each kakel wrote.
	for _, k := range kakels {
		me := k.Info.Device
		h, p := heads[0][me], heads[1][me]
		if h.Seq != p.Seq || !maps.Equal(h.Revisions, p.Revisions) {
			t.Errorf("%s's head is %d at home and %d at picard", k.Info.DeviceName, h.Seq, p.Seq)
		}
	}
}

// busy reports whether err is a relay asked too much at once.
func busy(err error) bool {
	var st *relay.NetStatusError
	return errors.As(err, &st) && st.Status == http.StatusTooManyRequests
}
