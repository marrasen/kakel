package netmember

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"sync"
	"time"

	"github.com/marrasen/kakel/relay"
)

// Turns lets one at a time work on this kakel's copy of its network: a
// sync with a relay, or a step such as removing a phone. Each reads the
// copy, talks to a relay and writes what came of it, so two at once could
// sign two versions of the roster at one height, or two heads with one
// number, or move to new keys twice. Those who wait get their turn in the
// order they came, but for the user's own steps (DoNow), which go first.
//
// A relay that stalls must not keep the turn from what goes by another.
// So the parts of the work that are about one relay, and may fail at any
// moment as a lost connection makes them, are run with Part: one that
// holds others up too long is cut off, the turn goes round, and the part
// is tried again from the start. Nothing else ever works on the copy while
// a part runs. What a part cut off has written is whole, as after a lost
// connection, and what it has not done yet is left: the next try does it,
// or, when the part's time is up, the part fails, and the relay is synced
// in full later (OnLeft).
//
// How long is too long depends on who waits:
//
//   - A step of the user's: the relay has said nothing for giveWayAfter,
//     or kept the part waiting that long in all. The last doubles, up to
//     userMost, each time it cuts off a relay that does answer, so one
//     change after another doesn't keep a slow relay from ever being synced.
//   - Anyone else, as a sync with another relay: the relay has said
//     nothing for its quiet time, or kept the part for its turn. Both
//     start short (giveWayAfter, turnFirst), and double each time they cut
//     a part off (patience), so a relay that is slow and honest gets
//     through. One that stalls would get long turns that way too, so they
//     come seldom: it rests after each, quietRest times as long as the
//     next. In between it has the short ones.
//
// The zero value is ready to use.
type Turns struct {
	mu   sync.Mutex
	held bool
	line []waiter
	// part is the part running now that may be cut off, nil for none.
	part *turnPart
	// relays is how much patience each relay is shown, by its address.
	relays map[string]*patience
	// left is what OnLeft set, nil for nothing.
	left func(addr string)
}

// OnLeft has f called each time the part of some work that is about one
// relay was cut off and given up on, with the relay's address: what that
// relay then lacks is for a full sync with it, which is f's to start. f runs
// on a goroutine of its own.
func (t *Turns) OnLeft(f func(addr string)) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.left = f
}

// leave says that the relay at addr was given up on.
func (t *Turns) leave(addr string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.left != nil && addr != "" {
		go t.left(addr)
	}
}

// waiter is one who waits for the turn: mine closes as it is theirs, and
// now says the user waits for it.
type waiter struct {
	mine chan struct{}
	now  bool
}

const (
	// giveWayAfter is how long a relay may keep a part waiting in all, at
	// first, while a step of the user's waits for the turn, and how long it
	// may say nothing, at first, while anyone does.
	giveWayAfter = time.Second
	// userMost is the longest a relay that answers keeps a step of the
	// user's waiting.
	userMost = 4 * time.Second
	// quietMost is the longest a relay may say nothing while others wait.
	quietMost = 8 * time.Second
	// quietRest is how long a relay that said nothing rests before its
	// next longer turn, in times that turn's quiet time.
	quietRest = 3
	// turnFirst and turnMost are how long a relay that does answer may
	// keep others waiting in all, at first and at most. It then rests as
	// long as the turn was.
	turnFirst = 8 * time.Second
	turnMost  = syncWithin
)

// patience is how long one relay may hold others up.
type patience struct {
	quiet, turn time.Duration
	// user is how long it may keep a step of the user's waiting.
	user time.Duration
	// after is when those count. Until then the relay has the first ones.
	after time.Time
}

// Lock takes the turn, once it is this caller's.
func (t *Turns) Lock() { t.lock(false) }

// LockNow is Lock for what the user waits for: before all who used Lock,
// and a relay that stalls holds it up for giveWayAfter at most, unless it is
// in the middle of what can't be cut off.
func (t *Turns) LockNow() { t.lock(true) }

func (t *Turns) lock(now bool) {
	t.mu.Lock()
	if !t.held {
		t.held = true
		t.mu.Unlock()
		return
	}
	w := waiter{make(chan struct{}), now}
	at := len(t.line)
	if now {
		for at = 0; at < len(t.line) && t.line[at].now; at++ {
		}
	}
	t.line = append(t.line, waiter{})
	copy(t.line[at+1:], t.line[at:])
	t.line[at] = w
	t.part.waitedForLocked()
	t.checkLocked(t.part)
	t.mu.Unlock()
	<-w.mine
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
	close(t.line[0].mine)
	t.line = t.line[1:]
}

type turnKey struct{}

// turn is the turn a context from Do carries.
type turn struct {
	*Turns
	now bool
}

// Do runs do with the turn. With the context it is given, the parts of a
// Member's work that may be cut off give way to others.
func (t *Turns) Do(ctx context.Context, do func(ctx context.Context) error) error {
	t.Lock()
	defer t.Unlock()
	return do(context.WithValue(ctx, turnKey{}, turn{t, false}))
}

// DoNow is Do for a step the user waits for (LockNow).
func (t *Turns) DoNow(ctx context.Context, do func(ctx context.Context) error) error {
	t.LockNow()
	defer t.Unlock()
	return do(context.WithValue(ctx, turnKey{}, turn{t, true}))
}

// turnOf is the turn ctx carries, nil for none, and for one whose part runs
// now: what is in a part is cut off with it.
func turnOf(ctx context.Context) *turn {
	t, ok := ctx.Value(turnKey{}).(turn)
	if !ok {
		return nil
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.part != nil {
		return nil
	}
	return &t
}

// cutWhy says why a part was cut off.
type cutWhy int

const (
	notCut cutWhy = iota
	// cutForUser: a step of the user's waits.
	cutForUser
	// cutQuiet: the relay said nothing for its quiet time.
	cutQuiet
	// cutLong: it had its whole turn.
	cutLong
	// partOver: there is nothing left to cut.
	partOver
)

// turnPart is a part that may be cut off. Its fields are under Turns.mu.
type turnPart struct {
	cancel context.CancelFunc
	// quiet, turn and user are the relay's as the part started.
	quiet, turn, user time.Duration
	// asking counts the requests under way, since is when the first of
	// them began, and waited what those before took.
	asking int
	since  time.Time
	waited time.Duration
	// heard is when the relay last got further with what it is asked, or
	// when the first request under way began, and silent the longest it has
	// said nothing.
	heard  time.Time
	silent time.Duration
	// held is what asked was as others began to wait, -1 while nobody has.
	held  time.Duration
	timer *time.Timer
	cut   cutWhy
}

// asked is how long p has waited for its relay in all.
func (p *turnPart) asked() time.Duration {
	if p.asking > 0 {
		return p.waited + time.Since(p.since)
	}
	return p.waited
}

// heardLocked notes that the relay got further.
func (p *turnPart) heardLocked() {
	now := time.Now()
	p.silent = max(p.silent, now.Sub(p.heard))
	p.heard = now
}

// waitedForLocked notes that somebody waits for p to end.
func (p *turnPart) waitedForLocked() {
	if p != nil && p.held < 0 {
		p.held = p.asked()
	}
}

// checkLocked cuts p off when it has held those who wait up too long, or
// sets when to look again.
func (t *Turns) checkLocked(p *turnPart) {
	if p == nil {
		return
	}
	if p.timer != nil {
		p.timer.Stop()
		p.timer = nil
	}
	if p.asking == 0 || len(t.line) == 0 || p.cut != notCut {
		return
	}
	left, why := p.quiet-time.Since(p.heard), cutQuiet
	if d := p.turn - (p.asked() - p.held); d < left {
		left, why = d, cutLong
	}
	// Those the user waits for are first in line.
	if t.line[0].now {
		if d := min(giveWayAfter-time.Since(p.heard), p.user-p.asked()); d < left {
			left, why = d, cutForUser
		}
	}
	if left <= 0 {
		p.cut = why
		p.cancel()
		return
	}
	var timer *time.Timer
	timer = time.AfterFunc(left, func() {
		t.mu.Lock()
		defer t.mu.Unlock()
		// One stopped too late is nobody's any more.
		if p.timer == timer {
			t.checkLocked(p)
		}
	})
	p.timer = timer
}

// began notes a request that starts, and what it returns that the relay
// got further with it, and that it is over.
func (t *Turns) began(p *turnPart) (heard, over func()) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if p.asking++; p.asking == 1 {
		p.since = time.Now()
		p.heard = p.since
	}
	t.checkLocked(p)
	return func() {
			t.mu.Lock()
			defer t.mu.Unlock()
			// The timer set looks again, and finds it.
			if p.asking > 0 {
				p.heardLocked()
			}
		}, func() {
			t.mu.Lock()
			defer t.mu.Unlock()
			if p.cut == notCut {
				p.heardLocked()
			}
			if p.asking--; p.asking == 0 {
				p.waited += time.Since(p.since)
			}
			t.checkLocked(p)
		}
}

// once runs do, about the relay at addr, as a part that may be cut off, and
// reports why it was, and how long the relay rests now.
func (t *Turns) once(ctx context.Context, addr string, do func(ctx context.Context) error) (cut cutWhy, rest time.Duration, err error) {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	p := &turnPart{cancel: cancel, held: -1}
	t.mu.Lock()
	pat := t.relays[addr]
	if pat == nil {
		pat = &patience{quiet: giveWayAfter, turn: turnFirst, user: giveWayAfter}
		if t.relays == nil {
			t.relays = map[string]*patience{}
		}
		t.relays[addr] = pat
	}
	p.quiet, p.turn, p.user = giveWayAfter, turnFirst, pat.user
	if !time.Now().Before(pat.after) {
		p.quiet, p.turn = pat.quiet, pat.turn
	}
	if len(t.line) > 0 {
		p.waitedForLocked()
	}
	t.part = p
	t.mu.Unlock()
	defer func() {
		t.mu.Lock()
		defer t.mu.Unlock()
		t.part = nil
		cut = p.cut
		p.cut = partOver
		t.checkLocked(p)
		rest = pat.learnLocked(p, cut, err)
	}()
	return notCut, 0, do(relay.WithAsking(ctx, func() (heard, over func()) { return t.began(p) }))
}

// learnLocked changes how much patience the relay is shown by how p went,
// and returns how long it rests from now on.
func (pat *patience) learnLocked(p *turnPart, cut cutWhy, err error) time.Duration {
	now := time.Now()
	switch {
	case cut == cutQuiet && p.quiet >= pat.quiet:
		pat.quiet = min(2*pat.quiet, quietMost)
		pat.after = now.Add(quietRest * pat.quiet)
	case cut == cutForUser && now.Sub(p.heard) >= giveWayAfter:
		// It was quiet too, though it didn't have its whole time: it rests
		// as before, or the user's steps would take its rests away.
		if !now.Before(pat.after) {
			pat.after = now.Add(quietRest * pat.quiet)
		}
	case cut == cutForUser:
		pat.user = min(2*pat.user, userMost)
	case cut == cutLong && p.turn >= pat.turn:
		pat.after = now.Add(pat.turn)
		pat.turn = min(2*pat.turn, turnMost)
	case cut == notCut && err == nil && p.waited > 0:
		// It got through: twice what it took is enough for the next, and
		// what was needed before isn't forgotten at once.
		pat.quiet = min(max(giveWayAfter, pat.quiet/2, 2*p.silent), quietMost)
		pat.turn = min(max(turnFirst, pat.turn/2, 2*p.waited), turnMost)
		pat.user = giveWayAfter
		pat.after = time.Time{}
	}
	return max(pat.after.Sub(now), 0)
}

// errKeptWaiting says a part was cut off and not finished in its time,
// which is how long it took in all.
type errKeptWaiting struct{ after time.Duration }

// ErrKeptWaiting is what a part that was given up on is (errors.Is): one
// cut off whose time ran out, when a full sync with its relay follows at
// once (OnLeft), and one whose time ran out with nobody to cut it off. Its
// relay was slow, which is not to say it refused.
var ErrKeptWaiting = errors.New("netmember: a hub kept this kakel waiting")

func (e errKeptWaiting) Is(target error) bool { return target == ErrKeptWaiting }

// ranOut is what a part whose time ran out ends with, err as it was, and
// ErrKeptWaiting too.
type ranOut struct{ err error }

func (e ranOut) Error() string        { return e.err.Error() }
func (e ranOut) Unwrap() error        { return e.err }
func (e ranOut) Is(target error) bool { return target == ErrKeptWaiting }

func (e errKeptWaiting) Error() string {
	return fmt.Sprintf("it kept this kakel waiting, and others waited behind it, so kakel gave up on it after %v", e.after.Round(100*time.Millisecond))
}

// Part runs do, which is about the relay at addr ("" for work about several),
// within the time given.
// With a context Turns.Do made, do is cut off when its relay holds others
// up too long (Turns). They get the turn, and once the relay has rested do
// is run again from its start, as long as its time lasts. So do must start
// over from what the copy holds each time it is run, and its caller must
// carry nothing read from the copy past it. With an error, do may be half
// done: what is left is for a full sync with the relay later.
func Part(ctx context.Context, within time.Duration, addr string, do func(ctx context.Context) error) error {
	return part(ctx, within, true, addr, do)
}

// part is Part. Without again, do is run once only, and the turn is kept:
// for the middle of work nobody else may come into.
func part(ctx context.Context, within time.Duration, again bool, addr string, do func(ctx context.Context) error) error {
	began := time.Now()
	ctx, cancel := context.WithTimeout(ctx, within)
	defer cancel()
	t := turnOf(ctx)
	if t == nil {
		return do(ctx)
	}
	for wasCut := false; ; wasCut = true {
		cut, rest, err := t.once(ctx, addr, do)
		if cut == notCut {
			if err != nil && errors.Is(ctx.Err(), context.DeadlineExceeded) {
				// Its time ran out with nobody to cut it off: the relay
				// kept it waiting all the same.
				return ranOut{err}
			}
			if !wasCut || !stillBusy(err) {
				return err
			}
			rest = giveWayAfter
		}
		if !again {
			t.leave(addr)
			return err
		}
		// Cut off, it may have left things out, though it returns no error.
		if by, _ := ctx.Deadline(); ctx.Err() != nil || time.Now().Add(rest).After(by) {
			t.leave(addr)
			return gaveUp(ctx, began)
		}
		t.Unlock()
		sleepCtx(ctx, rest)
		// Behind the others, a step of the user's too: it only waits for
		// this relay now.
		t.Lock()
		if ctx.Err() != nil {
			t.leave(addr)
			return gaveUp(ctx, began)
		}
	}
}

// stillBusy reports whether err is a relay saying that it works on as much
// for this kakel as it does at once: what was cut off may be under way
// there for a moment more, as on a slow line.
func stillBusy(err error) bool {
	var st *relay.NetStatusError
	return errors.As(err, &st) && (st.Status == http.StatusTooManyRequests || st.Status == http.StatusServiceUnavailable)
}

// gaveUp is what a part that was cut off and isn't tried again ends with.
func gaveUp(ctx context.Context, began time.Time) error {
	if errors.Is(ctx.Err(), context.Canceled) {
		// Nobody wants it any more.
		return ctx.Err()
	}
	return errKeptWaiting{time.Since(began)}
}

// Aside runs do, which only asks relays and touches nothing of the copy,
// with the turn given to others meanwhile. The caller must carry nothing
// read from the copy past it, and not be in a part.
func Aside(ctx context.Context, do func()) {
	t := turnOf(ctx)
	if t == nil {
		do()
		return
	}
	t.Unlock()
	defer t.lock(t.now)
	do()
}
