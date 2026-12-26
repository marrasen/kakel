package netmember

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/marrasen/kakel/network"
	"github.com/marrasen/kakel/relay"
)

// onPush has every push of records go through f, which sends it with send
// or says what came of it itself.
func onPush(t *testing.T, f func(p relay.RecordPush, send func() error) error) {
	t.Helper()
	onPushTo(t, func(_ string, p relay.RecordPush, send func() error) error { return f(p, send) })
}

// onPushTo is onPush, where f is told the relay's address too.
func onPushTo(t *testing.T, f func(addr string, p relay.RecordPush, send func() error) error) {
	t.Helper()
	was := pushRecords
	t.Cleanup(func() { pushRecords = was })
	pushRecords = func(c *relay.NetworkClient, ctx context.Context, p relay.RecordPush) error {
		return f(c.Addr, p, func() error { return was(c, ctx, p) })
	}
}

// refusesNow is a relay's refusal of a push, as it answers one.
func refusesNow(status int, why string, newest uint64) error {
	return &relay.NetRefusedError{Status: status, NetRefused: relay.NetRefused{Why: why, Newest: newest}}
}

// has reports whether p pushes the record id.
func has(p relay.RecordPush, id string) bool {
	for _, pr := range p.Records {
		if pr.Sealed.ID == id {
			return true
		}
	}
	return false
}

// logTo has the log go to the buffer returned until the test ends.
func logTo(t *testing.T) *bytes.Buffer {
	t.Helper()
	var b bytes.Buffer
	was := log.Writer()
	log.SetOutput(&b)
	t.Cleanup(func() { log.SetOutput(was) })
	return &b
}

// trySync syncs k with its relay in full.
func trySync(t *testing.T, k *Member) (SyncReport, error) {
	t.Helper()
	c, err := k.Client()
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	_, rep, err := k.Sync(ctxOf(t), c, 0)
	return rep, err
}

// shareMany writes n shared machines as k, and returns their IDs.
func shareMany(t *testing.T, k *Member, n int) []string {
	t.Helper()
	ids := make([]string, n)
	for i := range ids {
		ids[i] = network.NewID()
		share(t, k, ids[i], fmt.Sprintf("machine %d", i))
	}
	return ids
}

// ownHead is the head k holds of its own.
func ownHead(t *testing.T, k *Member) network.Head {
	t.Helper()
	r, _ := k.Roster()
	heads, err := k.Store.Heads()
	if err != nil {
		t.Fatal(err)
	}
	for _, sh := range heads {
		if h, err := network.OpenHead(r, sh); err == nil && h.Writer == k.Info.Device {
			return h
		}
	}
	return network.Head{}
}

// A record too large for the relay: the others go, it is set aside, said
// once with its kind and ID and never its name, and tried again when it is
// due, after a restart and when it changes.
func TestARefusedRecordHoldsUpNoOther(t *testing.T) {
	logged := logTo(t)
	tr := startRelay(t)
	laptop, _, admin := create(t, tr)
	desktop, _ := joinAdmin(t, laptop, admin, "desktop")
	before := shareMany(t, laptop, 10)
	large := network.NewID()
	secret := strings.Repeat("secret name ", 30000)
	share(t, laptop, large, secret)
	after := shareMany(t, laptop, 10)

	tried, pushes := 0, 0
	onPush(t, func(p relay.RecordPush, send func() error) error {
		pushes++
		if has(p, large) {
			tried++
		}
		return send()
	})
	rep := syncOK(t, laptop)
	if rep.Aside != 1 || rep.Waiting != 0 || rep.AsideAgain.IsZero() || tried != 1 {
		t.Fatalf("%+v, tried %d times", rep, tried)
	}
	syncOK(t, desktop)
	for _, id := range append(before, after...) {
		nameOf(t, desktop, id)
	}
	said := func() int { return strings.Count(logged.String(), large) }
	if said() != 1 || !strings.Contains(logged.String(), "the shared machine "+large) || strings.Contains(logged.String(), "secret name") {
		t.Fatalf("the log says:\n%.2000s", logged)
	}
	if laptop.Waiting() != 1 {
		t.Error("the edit left the outbox")
	}
	if h := ownHead(t, laptop); h.Revisions[large] != 0 || h.Revisions[after[9]] != 1 {
		t.Errorf("the head names the record the relay won't take, or not the others: %v", h.Revisions)
	}

	// Left alone while nothing changed.
	pushes = 0
	if rep := syncOK(t, laptop); tried != 1 || pushes != 0 || rep.Aside != 1 {
		t.Errorf("tried %d times, %d pushes, %+v", tried, pushes, rep)
	}
	// Due after an hour, and not said again.
	undo := SetNow(func() time.Time { return time.Now().Add(asideEvery() + time.Minute) })
	syncOK(t, laptop)
	undo()
	if tried != 2 || said() != 1 {
		t.Errorf("after an hour: tried %d times, said %d", tried, said())
	}
	// And as kakel starts.
	again, err := Open(laptop.Dir)
	if err != nil {
		t.Fatal(err)
	}
	if rep := syncOK(t, again); tried < 3 || rep.Aside != 1 {
		t.Errorf("after a restart: tried %d times, %+v", tried, rep)
	}
	// Made smaller, it goes.
	share(t, again, large, "small")
	if rep := syncOK(t, again); rep.Aside != 0 || rep.Waiting != 0 || rep.Sent != 1 {
		t.Errorf("made smaller: %+v", rep)
	}
	syncOK(t, desktop)
	if n, _ := nameOf(t, desktop, large); n != "small" {
		t.Errorf("the desktop has %q", n)
	}
	if h := ownHead(t, again); h.Revisions[large] != 2 {
		t.Errorf("the head names %d", h.Revisions[large])
	}
}

// One record among many the relay won't take for a reason this kakel
// can't see is found in a few pushes.
func TestTheRefusedRecordIsFoundByHalving(t *testing.T) {
	logTo(t)
	laptop, _, _ := create(t, startRelay(t))
	ids := shareMany(t, laptop, 300)
	bad := map[string]bool{ids[7]: true, ids[211]: true}
	pushes := 0
	onPush(t, func(p relay.RecordPush, send func() error) error {
		pushes++
		for id := range bad {
			if has(p, id) {
				return refusesNow(http.StatusBadRequest, "not a record the relay keeps", 1)
			}
		}
		return send()
	})
	rep := syncOK(t, laptop)
	if rep.Aside != 2 || rep.Sent < 298 || rep.Waiting != 0 {
		t.Fatalf("%+v", rep)
	}
	if pushes > 40 {
		t.Errorf("%d pushes", pushes)
	}
	held := relayHolds(t, laptop)
	for _, id := range ids {
		if _, ok := held[id]; ok == bad[id] {
			t.Errorf("the relay holds %s: %v", id, ok)
		}
	}
	// The head went on its own, after them.
	if h := ownHead(t, laptop); h.Revisions[ids[0]] != 1 || h.Revisions[ids[7]] != 0 {
		t.Error("the head doesn't name what the relay took")
	}
	// A copy to give back, refused, holds up no other either: the edit
	// leaves the outbox, as another relay took it.
	out, _ := laptop.Store.OutboxFor(laptopRelay(t, laptop))
	if err := laptop.Store.Sent(out[0]); err != nil {
		t.Fatal(err)
	}
	if rep := syncOK(t, laptop); rep.Aside != 2 || rep.Refilled != 0 {
		t.Errorf("a refill: %+v", rep)
	}
}

func laptopRelay(t *testing.T, k *Member) string {
	t.Helper()
	r, err := k.Roster()
	if err != nil {
		t.Fatal(err)
	}
	return r.Relays[0].Address
}

// What says nothing of a record sets none aside: the sync fails, and all
// wait for the next.
func TestOnlyAWordOnTheRecordSetsItAside(t *testing.T) {
	logged := logTo(t)
	laptop, _, _ := create(t, startRelay(t))
	syncOK(t, laptop)
	shareMany(t, laptop, 5)
	for name, err := range map[string]error{
		"a network error":         errors.New("connection reset by peer"),
		"a time-out":              context.DeadlineExceeded,
		"busy (429)":              &relay.NetStatusError{Status: http.StatusTooManyRequests},
		"busy (503)":              &relay.NetStatusError{Status: http.StatusServiceUnavailable},
		"this key isn't let in":   &relay.NetStatusError{Status: http.StatusForbidden},
		"a proxy's 400":           &relay.NetStatusError{Status: http.StatusBadRequest},
		"couldn't keep them":      refusesNow(http.StatusInternalServerError, "the relay could not keep the records", 1),
		"an invite's key, closed": refusesNow(http.StatusGone, "closed", 0),
		"another roster":          refusesNow(http.StatusForbidden, "a record's sealer", 7),
		"cut short on the way":    &relay.NetStatusError{Status: http.StatusRequestEntityTooLarge},
	} {
		was := pushRecords
		pushRecords = func(*relay.NetworkClient, context.Context, relay.RecordPush) error { return err }
		rep, got := trySync(t, laptop)
		pushRecords = was
		if got == nil || rep.Aside != 0 || rep.Waiting != 5 {
			t.Errorf("%s: %v, %+v", name, got, rep)
		}
	}
	if strings.Contains(logged.String(), "didn't take") {
		t.Errorf("the log says:\n%s", logged)
	}
	if rep := syncOK(t, laptop); rep.Sent != 5 || rep.Waiting != 0 {
		t.Errorf("after them all: %+v", rep)
	}
}

// A proxy that takes less than the relay does: the parts are made smaller.
func TestAPushTooLargeForAProxyIsHalved(t *testing.T) {
	logTo(t)
	laptop, _, _ := create(t, startRelay(t))
	shareMany(t, laptop, 60)
	large := 0
	onPush(t, func(p relay.RecordPush, send func() error) error {
		if len(p.Records) > 10 {
			large++
			return &relay.NetStatusError{Status: http.StatusRequestEntityTooLarge}
		}
		return send()
	})
	if rep := syncOK(t, laptop); rep.Waiting != 0 || rep.Aside != 0 || large == 0 {
		t.Errorf("%+v, %d pushes too large", rep, large)
	}
}

// A relay that is full: what it holds a copy of still goes, and so do
// delete markers, and it is asked about few of the new ones.
func TestAFullRelayTakesWhatItHolds(t *testing.T) {
	logTo(t)
	laptop, _, _ := create(t, startRelay(t))
	old := shareMany(t, laptop, 20)
	syncOK(t, laptop)
	fresh := shareMany(t, laptop, 200)
	for _, id := range old {
		if err := laptop.DeleteShared(id, network.KindMachine); err != nil {
			t.Fatal(err)
		}
	}
	const room = 3
	pushes, took := 0, 0
	onPush(t, func(p relay.RecordPush, send func() error) error {
		pushes++
		n := 0
		for _, pr := range p.Records {
			if pr.Base == 0 {
				n++
			}
		}
		if took+n > room {
			return refusesNow(http.StatusInsufficientStorage, "the network relay holds as much as it takes", 1)
		}
		took += n
		return send()
	})
	rep := syncOK(t, laptop)
	if rep.Sent != len(old)+room || rep.Aside != len(fresh)-room || rep.Waiting != 0 {
		t.Fatalf("%+v", rep)
	}
	if pushes > 30 {
		t.Errorf("%d pushes", pushes)
	}
}

// More edits than a push may carry go in parts inside the relay's limits,
// as it counts them. A stop between two, or after the last and before its
// answer or the head, loses nothing and sends nothing twice.
func TestAStopBetweenPartsLosesNothing(t *testing.T) {
	logTo(t)
	const n = relay.MostPushed + 300
	for _, stop := range []int{0, 1, 2, 3} {
		// stop is the push that is cut off, 0 for none; an even one
		// reaches the relay, and only its answer is lost.
		t.Run(fmt.Sprint("stop ", stop), func(t *testing.T) {
			tr := startRelay(t)
			laptop, _, admin := create(t, tr)
			desktop, _ := joinAdmin(t, laptop, admin, "desktop")
			syncOK(t, laptop)
			sls := sealMany(t, laptop, n)
			putMany(t, laptop, sls, true)

			pushes := 0
			reached := map[string]int{}
			onPush(t, func(p relay.RecordPush, send func() error) error {
				pushes++
				body, _ := json.Marshal(p)
				counted := 64
				for _, pr := range p.Records {
					counted += pr.Size()
				}
				for _, sh := range p.Heads {
					counted += relay.HeadSize(sh)
				}
				if len(p.Records) > relay.MostPushed || len(body) > counted || counted > relay.MostPushBytes {
					t.Errorf("a push of %d records, %d bytes, counted as %d", len(p.Records), len(body), counted)
				}
				lost := pushes == stop
				if lost && stop%2 == 1 {
					return errors.New("connection reset by peer")
				}
				err := send()
				if err == nil {
					for _, pr := range p.Records {
						reached[pr.Sealed.ID]++
					}
				}
				if lost {
					return errors.New("connection reset by peer")
				}
				return err
			})
			rep, err := trySync(t, laptop)
			if stop > 0 {
				if err == nil || rep.Waiting == 0 {
					t.Fatalf("cut off: %v, %+v", err, rep)
				}
				rep, err = trySync(t, laptop)
			}
			if err != nil || rep.Waiting != 0 || rep.Aside != 0 || len(rep.Lost)+len(rep.Mended)+len(rep.Stale) != 0 {
				t.Fatalf("%v, %+v", err, rep)
			}
			if len(reached) != n {
				t.Errorf("%d records reached the relay", len(reached))
			}
			for id, times := range reached {
				if times != 1 {
					t.Fatalf("%s was sent %d times", id, times)
				}
			}
			if h := ownHead(t, laptop); len(h.Revisions) < n {
				t.Errorf("the head names %d records", len(h.Revisions))
			}
			if rep := syncOK(t, desktop); rep.Took < n || len(rep.Stale) != 0 {
				t.Errorf("the desktop: %+v", rep)
			}
		})
	}
}

// The head is cut off, after a push of records alone: the next full sync
// sends it, though no edit waits.
func TestAHeadCutOffIsMadeGood(t *testing.T) {
	logTo(t)
	laptop, _, _ := create(t, startRelay(t))
	syncOK(t, laptop)
	ids := shareMany(t, laptop, 4)
	cut := true
	onPush(t, func(p relay.RecordPush, send func() error) error {
		switch {
		case len(p.Records) > 0 && len(p.Heads) > 0:
			return refusesNow(http.StatusBadRequest, "a head", 1)
		case len(p.Records) == 0 && cut:
			return errors.New("connection reset by peer")
		}
		return send()
	})
	if rep, err := trySync(t, laptop); err == nil || rep.Sent != 4 || rep.Waiting != 0 || rep.Aside != 0 {
		t.Fatalf("%v, %+v", err, rep)
	}
	if h := ownHead(t, laptop); h.Revisions[ids[0]] != 0 {
		t.Fatal("a head the relay never got is held")
	}
	cut = false
	syncOK(t, laptop)
	if h := ownHead(t, laptop); h.Revisions[ids[0]] != 1 || h.Revisions[ids[3]] != 1 {
		t.Errorf("the head names %v", h.Revisions)
	}
	seq := ownHead(t, laptop).Seq
	syncOK(t, laptop)
	if ownHead(t, laptop).Seq != seq {
		t.Error("a sync of nothing signed another head")
	}
}

// What the store keeps is what it kept before: one file a record, which an
// older kakel reads.
func TestAPulledPageIsKeptAsFiles(t *testing.T) {
	logTo(t)
	tr := startRelay(t)
	laptop, _, admin := create(t, tr)
	desktop, _ := joinAdmin(t, laptop, admin, "desktop")
	ids := shareMany(t, laptop, 50)
	syncOK(t, laptop)
	syncOK(t, desktop)
	for _, id := range ids {
		files, _ := filepath.Glob(filepath.Join(desktop.Dir, storeDir, "records", id+"~*.json"))
		if len(files) != 1 {
			t.Fatalf("%s is in %v", id, files)
		}
		raw, err := os.ReadFile(files[0])
		var sl network.Sealed
		if err != nil || json.Unmarshal(raw, &sl) != nil || sl.ID != id {
			t.Fatalf("%s holds %.80s, %v", files[0], raw, err)
		}
	}
}
