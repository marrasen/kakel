package netmember

import (
	"context"
	"fmt"
	"sync"
	"time"

	"github.com/marrasen/kakel/relay"
)

// Turns lets one at a time work on this kakel's copy of its network: a
// sync with a relay, or a step such as removing a phone. Each reads the
// copy, talks to a relay and writes what came of it, so two at once could
// sign two versions of the roster at one height, or two heads with one
// number, or move to new keys twice. Those who wait get their turn in the
// order they came.
//
// A relay that stalls must not keep the turn from what goes by another.
// So the parts of the work that are about one relay, and may fail at any
// moment as a lost connection makes them, are run with Part: one whose
// relay has kept it waiting giveWayAfter in all, while somebody waits for
// the turn, is cut off there, the turn goes round, and the part is tried
// again from the start. Nothing else ever works on the copy while a part
// runs, and what a part cut off leaves is what a lost connection leaves,
// which the next sync puts right.
//
// The zero value is ready to use.
type Turns struct {
	mu   sync.Mutex
	held bool
	line []chan struct{}
	// part is the part running now that may be cut off, nil for none.
	part *turnPart
}

// giveWayAfter is how long a relay may keep a part waiting in all while
// others wait for the turn.
const giveWayAfter = time.Second

// Lock takes the turn, once it is this caller's.
func (t *Turns) Lock() {
	t.mu.Lock()
	if !t.held {
		t.held = true
		t.mu.Unlock()
		return
	}
	mine := make(chan struct{})
	t.line = append(t.line, mine)
	t.part.setLocked(t)
	t.mu.Unlock()
	<-mine
}

// Unlock gives the turn to the first who waits.
func (t *Turns) Unlock() {
	t.mu.Lock()
	defer t.mu.Unlock()
	if !t.held {
		panic("netmember: a turn given back that nobody has")
	}
	if len(t.line) == 0 {
		t.held = false
		return
	}
	close(t.line[0])
	t.line = t.line[1:]
}

type turnKey struct{}

// Do runs do with the turn. With the context it is given, the parts of a
// Member's work that may be cut off give way to others.
func (t *Turns) Do(ctx context.Context, do func(ctx context.Context) error) error {
	t.Lock()
	defer t.Unlock()
	return do(context.WithValue(ctx, turnKey{}, t))
}

// turnPart is a part that may be cut off. Its fields are under Turns.mu.
type turnPart struct {
	cancel context.CancelFunc
	// asking counts the requests under way, since is when the first of
	// them began, and waited what those before took.
	asking int
	since  time.Time
	waited time.Duration
	timer  *time.Timer
	cut    bool
}

// setLocked sets when p is cut off, as it stands now.
func (p *turnPart) setLocked(t *Turns) {
	if p == nil {
		return
	}
	if p.timer != nil {
		p.timer.Stop()
		p.timer = nil
	}
	if p.asking == 0 || len(t.line) == 0 || p.cut {
		return
	}
	var timer *time.Timer
	timer = time.AfterFunc(giveWayAfter-p.waited-time.Since(p.since), func() {
		t.mu.Lock()
		defer t.mu.Unlock()
		// One stopped too late is nobody's any more.
		if p.timer == timer {
			p.cut = true
			p.cancel()
		}
	})
	p.timer = timer
}

// began notes a request that starts, and what it returns that it is over.
func (t *Turns) began(p *turnPart) func() {
	t.mu.Lock()
	defer t.mu.Unlock()
	if p.asking++; p.asking == 1 {
		p.since = time.Now()
	}
	p.setLocked(t)
	return func() {
		t.mu.Lock()
		defer t.mu.Unlock()
		if p.asking--; p.asking == 0 {
			p.waited += time.Since(p.since)
		}
		p.setLocked(t)
	}
}

// once runs do as a part that may be cut off, and reports whether it was.
func (t *Turns) once(ctx context.Context, do func(ctx context.Context) error) (cut bool, err error) {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	p := &turnPart{cancel: cancel}
	t.mu.Lock()
	t.part = p
	t.mu.Unlock()
	defer func() {
		t.mu.Lock()
		defer t.mu.Unlock()
		t.part = nil
		cut = p.cut
		// Nothing left to cut.
		p.cut = true
		p.setLocked(t)
	}()
	return false, do(relay.WithAsking(ctx, func() func() { return t.began(p) }))
}

// errKeptWaiting says a part was cut off until its time was up.
type errKeptWaiting struct{ within time.Duration }

func (e errKeptWaiting) Error() string {
	return fmt.Sprintf("it kept this kakel waiting, and others waited behind it, so kakel gave up on it after %v", e.within)
}

// Part runs do, which is about one relay, within the time given. With a
// context Turns.Do made, do is cut off when its relay stalls and others
// wait for the turn (Turns). They get it, and do is run again from its
// start, as long as its time lasts. So do must start over from what the
// copy holds each time it is run, and its caller must carry nothing read
// from the copy past it.
func Part(ctx context.Context, within time.Duration, do func(ctx context.Context) error) error {
	return part(ctx, within, true, do)
}

// part is Part. Without again, do is run once only, and the turn is kept:
// for the middle of work nobody else may come into.
func part(ctx context.Context, within time.Duration, again bool, do func(ctx context.Context) error) error {
	ctx, cancel := context.WithTimeout(ctx, within)
	defer cancel()
	t, _ := ctx.Value(turnKey{}).(*Turns)
	if t == nil || t.inPart() {
		return do(ctx)
	}
	for {
		cut, err := t.once(ctx, do)
		if err == nil || !cut {
			return err
		}
		if !again {
			return err
		}
		if ctx.Err() != nil {
			return errKeptWaiting{within}
		}
		t.Unlock()
		t.Lock()
		if ctx.Err() != nil {
			return errKeptWaiting{within}
		}
	}
}

// inPart reports whether a part runs now: one inside it is cut off with it.
func (t *Turns) inPart() bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.part != nil
}

// Aside runs do, which only asks relays and touches nothing of the copy,
// with the turn given to others meanwhile. The caller must carry nothing
// read from the copy past it, and not be in a part.
func Aside(ctx context.Context, do func()) {
	t, _ := ctx.Value(turnKey{}).(*Turns)
	if t == nil || t.inPart() {
		do()
		return
	}
	t.Unlock()
	defer t.Lock()
	do()
}
