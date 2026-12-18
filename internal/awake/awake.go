// Package awake keeps the computer from going to sleep by itself, while
// it has mains power: a computer that is the network's hub must stay
// reachable (review/network-from-nothing-plan.md, "The first
// computer"). The screen may still go dark, and a person may still put
// the computer to sleep.
package awake

import (
	"errors"
	"fmt"
	"sync"
	"time"
)

// ErrUnsupported is what Start gives where kakel can't keep the computer
// awake.
var ErrUnsupported = errors.New("kakel can't keep this computer awake on this system")

// takeHold and mainsNow are inhibit and onMains, or a test's. takeHold
// calls lost, once, when the hold it took ends by itself, not let go.
var (
	takeHold = inhibit
	mainsNow = onMains
)

// checkEvery is how often the power is looked at again: a laptop
// unplugged lets the computer sleep again, and one plugged in holds it.
var checkEvery = time.Minute

// Battery reports whether the computer has a battery of its own: a
// laptop, which makes a poor hub.
func Battery() bool { return hasBattery() }

// Hold keeps the computer awake, while it has mains power, until Stop.
type Hold struct {
	why     string
	stop    chan struct{}
	lost    chan error
	done    chan struct{}
	changed func()

	mu      sync.Mutex
	held    bool
	battery bool
	err     error
	release func()
}

// Start keeps the computer awake for why, said to the system where it
// asks, and looks at the power every minute. changed, which may be nil,
// is told each time what State says changes, on a goroutine of its own.
func Start(why string, changed func()) *Hold {
	h := &Hold{why: why, stop: make(chan struct{}), done: make(chan struct{}), lost: make(chan error, 1), changed: changed}
	go h.run()
	return h
}

// State says whether the computer is kept awake now, whether it runs on
// its battery (when it isn't), and what went wrong keeping it awake.
func (h *Hold) State() (held, battery bool, err error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.held, h.battery, h.err
}

// Stop lets the computer sleep again, and waits for it to be let go.
func (h *Hold) Stop() {
	select {
	case <-h.stop:
	default:
		close(h.stop)
	}
	<-h.done
}

func (h *Hold) run() {
	defer close(h.done)
	defer h.set(false, false, nil)
	t := time.NewTicker(checkEvery)
	defer t.Stop()
	var lostAt time.Time
	for {
		// Not knowing, onMains says mains: a desktop says nothing of a
		// battery it hasn't got.
		mains, _ := mainsNow()
		h.mu.Lock()
		holding := h.release != nil
		h.mu.Unlock()
		switch {
		case mains && !holding:
			release, err := takeHold(h.why, h.lostHold)
			h.mu.Lock()
			h.release = release
			h.mu.Unlock()
			h.set(err == nil, false, err)
		case !mains && holding:
			h.letGo()
			h.set(false, true, nil)
		case !mains:
			h.set(false, true, nil)
		}
		select {
		case <-h.stop:
			h.letGo()
			return
		case <-t.C:
		case err := <-h.lost:
			// It ended by itself: State says so, and the hold is taken
			// again at once, or, lost twice in a while, at the next look.
			h.mu.Lock()
			h.release = nil
			h.mu.Unlock()
			h.set(false, false, fmt.Errorf("the hold on sleep ended by itself: %w", err))
			again := time.Since(lostAt) >= checkEvery
			lostAt = time.Now()
			if !again {
				select {
				case <-h.stop:
					return
				case <-t.C:
				}
			}
		}
	}
}

// lostHold is told that the hold taken ended by itself.
func (h *Hold) lostHold(err error) {
	if err == nil {
		err = errors.New("it ended")
	}
	select {
	case h.lost <- err:
	default:
	}
}

// letGo releases the hold taken, if any.
func (h *Hold) letGo() {
	h.mu.Lock()
	release := h.release
	h.release = nil
	h.mu.Unlock()
	if release != nil {
		release()
	}
}

// set keeps the state, and tells changed when it changed.
func (h *Hold) set(held, battery bool, err error) {
	h.mu.Lock()
	same := h.held == held && h.battery == battery && errText(h.err) == errText(err)
	h.held, h.battery, h.err = held, battery, err
	h.mu.Unlock()
	if !same && h.changed != nil {
		go h.changed()
	}
}

func errText(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}
