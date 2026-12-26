package agent

import (
	"errors"
	"strconv"
	"sync"
	"testing"
	"time"
)

// twoShares is a window offering two shares, each with one pane, by a
// code each: share 1 by "gt1-<port>-one", share 2 by "gt1-<port>-two".
type twoShares struct {
	fakeWindow
	codes map[string]uint64
}

func (w *twoShares) Use(code string) (Share, error) {
	if id, ok := w.codes[code]; ok {
		return Share{ID: id, Panes: []Pane{{ID: strconv.FormatUint(id, 10) + ".1", Label: "bash"}}}, nil
	}
	return Share{}, errors.New("that code does not name a share this window is offering")
}

func (w *twoShares) Look(id string, lines int) (Look, error) {
	if id != "1.1" && id != "2.1" {
		return Look{}, errors.New("no such pane")
	}
	return Look{Screen: "$ "}, nil
}

func (w *twoShares) Shared(id uint64) ([]Pane, error) {
	return []Pane{{ID: strconv.FormatUint(id, 10) + ".1", Label: "bash"}}, nil
}

// HangUp puts a connection out of the one share it names, and keeps it
// in the others: kakel -mcp holds one connection to a kakel for every
// share it has a code for. It hangs up only on a connection left with
// nothing.
func TestHangUpPutsOutOfOneShareOnly(t *testing.T) {
	w := &twoShares{fakeWindow: fakeWindow{screen: "$ "}}
	var mu sync.Mutex
	gone := map[uint64]int{}
	s, err := Listen(Config{Window: w, OnError: func(error) {}, OnGone: func(id uint64, _ string) {
		mu.Lock()
		gone[id]++
		mu.Unlock()
	}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	one := "gt1-" + strconv.Itoa(s.Port()) + "-one"
	two := "gt1-" + strconv.Itoa(s.Port()) + "-two"
	w.codes = map[string]uint64{one: 1, two: 2}

	c, err := Dial(one)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = c.Close() }()
	for _, code := range []string{one, two} {
		if _, err := c.Use(code); err != nil {
			t.Fatal(err)
		}
	}
	s.HangUp(1)
	if _, err := c.Read("1.1", 0); err == nil {
		t.Fatal("put out of share 1, the agent still reads its pane")
	}
	if _, err := c.Read("2.1", 0); err != nil {
		t.Fatalf("put out of share 1, the agent lost share 2: %v", err)
	}
	if panes, err := c.Panes(); err != nil || len(panes) != 1 || panes[0].ID != "2.1" {
		t.Fatalf("put out of share 1, the agent holds %+v, %v", panes, err)
	}
	mu.Lock()
	if gone[1] != 1 || gone[2] != 0 {
		t.Fatalf("OnGone was called %v", gone)
	}
	mu.Unlock()

	// Out of its last share, the connection is hung up on.
	s.HangUp(2)
	deadline := time.Now().Add(5 * time.Second)
	for !c.Gone() {
		if _, err := c.Panes(); err != nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("out of every share, the connection is still up")
		}
		time.Sleep(10 * time.Millisecond)
	}
	mu.Lock()
	defer mu.Unlock()
	if gone[2] != 1 || gone[1] != 1 {
		t.Fatalf("OnGone was called %v", gone)
	}
}

// A connection that ends while HangUp puts it out of a share is said to
// be gone from that share once, not twice.
func TestOnGoneOnceWhenHangUpMeetsAnEnd(t *testing.T) {
	w := &twoShares{fakeWindow: fakeWindow{screen: "$ "}}
	var mu sync.Mutex
	gone := 0
	s, err := Listen(Config{Window: w, OnError: func(error) {}, OnGone: func(uint64, string) {
		mu.Lock()
		gone++
		mu.Unlock()
	}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	one := "gt1-" + strconv.Itoa(s.Port()) + "-one"
	w.codes = map[string]uint64{one: 1}

	const times = 30
	for range times {
		c, err := Dial(one)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := c.Use(one); err != nil {
			t.Fatal(err)
		}
		var both sync.WaitGroup
		both.Go(func() { _ = c.Close() })
		both.Go(func() { s.HangUp(1) })
		both.Wait()
	}
	deadline := time.Now().Add(5 * time.Second)
	for {
		s.mu.Lock()
		left := len(s.talking)
		s.mu.Unlock()
		if left == 0 || time.Now().After(deadline) {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	mu.Lock()
	defer mu.Unlock()
	if gone != times {
		t.Fatalf("OnGone was called %d times for %d agents", gone, times)
	}
}
