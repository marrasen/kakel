package awake

import (
	"errors"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// fakePower stands in for the system: whether it has mains power, and
// the holds taken and let go.
type fakePower struct {
	mains        atomic.Bool
	taken, freed atomic.Int32
	refuse       error
	// lost ends the hold last taken, as the system would.
	mu   sync.Mutex
	lost func(error)
}

func withFake(t *testing.T, f *fakePower) {
	t.Helper()
	was, wasMains, wasEvery := takeHold, mainsNow, checkEvery
	takeHold = func(_ string, lost func(error)) (func(), error) {
		if f.refuse != nil {
			return nil, f.refuse
		}
		f.taken.Add(1)
		f.mu.Lock()
		f.lost = lost
		f.mu.Unlock()
		return func() { f.freed.Add(1) }, nil
	}
	mainsNow = func() (bool, error) { return f.mains.Load(), nil }
	checkEvery = 10 * time.Millisecond
	t.Cleanup(func() { takeHold, mainsNow, checkEvery = was, wasMains, wasEvery })
}

func await(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for end := time.Now().Add(5 * time.Second); !ok(); time.Sleep(5 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatalf("waited for %s", what)
		}
	}
}

// On mains the computer is held awake; unplugged it is let go, and held
// again when plugged in. Stop lets it go for good.
func TestHeldOnMainsOnly(t *testing.T) {
	f := &fakePower{}
	f.mains.Store(true)
	withFake(t, f)
	var told sync.Map
	n := atomic.Int32{}
	h := Start("the hub", func() { told.Store(n.Add(1), true) })
	await(t, "held", func() bool { held, _, _ := h.State(); return held })
	f.mains.Store(false)
	await(t, "let go on the battery", func() bool { held, bat, _ := h.State(); return !held && bat })
	if f.freed.Load() != 1 {
		t.Fatalf("let go %d times", f.freed.Load())
	}
	f.mains.Store(true)
	await(t, "held again", func() bool { held, _, _ := h.State(); return held })
	h.Stop()
	if f.taken.Load() != 2 || f.freed.Load() != 2 {
		t.Fatalf("taken %d, let go %d", f.taken.Load(), f.freed.Load())
	}
	if held, _, _ := h.State(); held {
		t.Fatal("still held after Stop")
	}
	if n.Load() == 0 {
		t.Fatal("changed was never told")
	}
}

// A system that refuses says why, and holds nothing.
func TestRefusedSaysWhy(t *testing.T) {
	f := &fakePower{refuse: errors.New("no bus")}
	f.mains.Store(true)
	withFake(t, f)
	h := Start("the hub", nil)
	defer h.Stop()
	await(t, "the refusal", func() bool { _, _, err := h.State(); return err != nil })
	if held, _, _ := h.State(); held {
		t.Fatal("held, though refused")
	}
}

// A hold that ends by itself, not let go, isn't said to hold: it is
// taken again, and said again.
func TestALostHoldIsTakenAgain(t *testing.T) {
	f := &fakePower{}
	f.mains.Store(true)
	withFake(t, f)
	checkEvery = time.Hour
	h := Start("the hub", nil)
	defer h.Stop()
	await(t, "held", func() bool { held, _, _ := h.State(); return held })
	f.mu.Lock()
	lost := f.lost
	f.mu.Unlock()
	lost(errors.New("logind restarted"))
	await(t, "held again", func() bool { return f.taken.Load() == 2 })
	await(t, "said to hold again", func() bool { held, _, err := h.State(); return held && err == nil })
	if f.freed.Load() != 0 {
		t.Fatalf("a lost hold was let go %d times", f.freed.Load())
	}
	// Lost again at once, it waits for the next look, and says so.
	f.mu.Lock()
	lost = f.lost
	f.mu.Unlock()
	lost(errors.New("logind restarted again"))
	await(t, "said lost", func() bool {
		held, _, err := h.State()
		return !held && err != nil && strings.Contains(err.Error(), "logind restarted again")
	})
	if f.taken.Load() != 2 {
		t.Fatalf("lost twice in a while, taken %d times", f.taken.Load())
	}
}
