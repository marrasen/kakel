//go:build !js

package relay

import (
	"context"
	"net"
	"sync"
	"time"
)

// NetStay keeps a kakel's control socket on the network relay open: it
// opens it, hands on what the relay says, and opens it again whenever it
// is lost, waiting longer after each failure in a row, as a window's
// place on a relay does. Nudge cuts a wait short, as the computer wakes
// or its network changes.
type NetStay struct {
	// Client is the client to reach the relay with, asked for each time
	// the socket is opened, so a newer roster's relay is the one used.
	Client func() (*NetworkClient, error)
	// Opened is told each time the socket is open, before any event,
	// with the client it was opened with. It may be nil.
	Opened func(c *NetworkClient)
	// Event is told each event the relay sends, one after another, after
	// Opened. It may take its time: the socket is read meanwhile, and
	// Lost and the next Opened come after it.
	Event func(e NetEvent)
	// Knock is told each knock: the kakel from wants a stream, to bring
	// with c.Accept(ticket) or turn away with c.Refuse(ticket). It comes
	// as the relay sends it, not after the events before it: behind is
	// closed once those are handled, for one who wants to wait for what
	// they tell of. The socket isn't read until Knock returns, so it hands
	// the knock off. Phone and Asked are called the same way.
	Knock func(c *NetworkClient, ticket, from string, behind <-chan struct{})
	// Phone is told each phone's knock: the phone with ID phone opened
	// addr in the tunnel, as 10.98.99.2:3773, and wants a stream to the
	// port mapped there. A phone's knock never reaches Knock: with Phone
	// nil it is refused.
	Phone func(c *NetworkClient, ticket, phone, addr string, behind <-chan struct{})
	// Asked is told each time the relay asks, for the phone with ID
	// phone, at which port this kakel offers what each of the addresses
	// addrs in the tunnel leads to, to answer with c.AnswerPorts. With
	// Asked nil the question is refused.
	Asked func(c *NetworkClient, ticket, phone string, addrs []string, behind <-chan struct{})
	// Down is told as soon as an open socket is gone, while Opened or
	// Event may still work on what came before. Lost follows. It may be
	// nil.
	Down func()
	// Lost is told each time the socket is lost or could not be opened,
	// and why.
	Lost func(err error)
	// Waits are how long to wait after each failure in a row, the last
	// one again after that: tryAgainAfter when nil.
	Waits []time.Duration

	nudge chan struct{}
	once  sync.Once
}

func (s *NetStay) init() { s.once.Do(func() { s.nudge = make(chan struct{}, 1) }) }

// Nudge has a wait for the relay end now: the next try is made at once.
// It is safe from any goroutine, and does nothing while the socket is
// open.
func (s *NetStay) Nudge() {
	s.init()
	select {
	case s.nudge <- struct{}{}:
	default:
	}
}

// Run keeps the socket until ctx ends.
func (s *NetStay) Run(ctx context.Context) {
	s.init()
	waits := s.Waits
	if len(waits) == 0 {
		waits = tryAgainAfter
	}
	tries := 0
	for ctx.Err() == nil {
		began := time.Now()
		err := s.once1(ctx)
		if ctx.Err() != nil {
			return
		}
		if s.Lost != nil {
			s.Lost(err)
		}
		// One that held for a while had the relay; losing it is a fresh
		// start, not one more failure in a row.
		if time.Since(began) > time.Minute {
			tries = 0
		}
		wait := waits[min(tries, len(waits)-1)]
		tries++
		// A nudge from before this wait is old news.
		select {
		case <-s.nudge:
		default:
		}
		t := time.NewTimer(wait)
		select {
		case <-ctx.Done():
			t.Stop()
			return
		case <-s.nudge:
			t.Stop()
			tries = 0
		case <-t.C:
		}
	}
}

// once1 opens the socket once and hands on what comes down it until it
// is lost.
func (s *NetStay) once1(ctx context.Context) error {
	c, err := s.Client()
	if err != nil {
		return err
	}
	defer c.Close()
	ctl, err := c.Control(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = ctl.Close() }()
	// What the relay says is handled on a goroutine of its own, so a
	// knock isn't kept waiting by it. This returns once it is done.
	said := newStayQueue()
	handled := make(chan struct{})
	go func() {
		defer close(handled)
		if s.Opened != nil {
			s.Opened(c)
		}
		said.did()
		for {
			e, ok := said.next()
			if !ok {
				return
			}
			if s.Event != nil && ctx.Err() == nil {
				s.Event(e)
			}
			said.did()
		}
	}()
	defer func() { <-handled }()
	defer said.close()
	for {
		e, err := ctl.Next(ctx)
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if err != nil {
			if s.Down != nil {
				s.Down()
			}
			return err
		}
		switch {
		case e.Knock != "" && len(e.Ask) > 0:
			if s.Asked != nil {
				s.Asked(c, e.Knock, e.Phone, e.Ask, said.behind())
			} else {
				go refuseNow(ctx, c, e.Knock, "this kakel answers no questions")
			}
		case e.Knock != "" && e.Phone != "":
			if s.Phone != nil {
				s.Phone(c, e.Knock, e.Phone, e.Addr, said.behind())
			} else {
				go refuseNow(ctx, c, e.Knock, "this kakel takes no phones' streams")
			}
		case e.Knock != "":
			if s.Knock != nil {
				s.Knock(c, e.Knock, e.From, said.behind())
			} else {
				go refuseNow(ctx, c, e.Knock, "")
			}
		default:
			said.put(e)
		}
	}
}

// stayQueueMost is how many events a relay sent may wait to be handled.
// Past that the socket isn't read until one is taken.
const stayQueueMost = 64

// stayQueue is the events a relay sent down a control socket that aren't
// handled yet, in order. One that says how all of something stands now, as
// the roster's version or who is online, takes the place of one like it
// that waits: handling it once, after both came, does for both. So a
// hundred quick changes of the roster cost a reading or two and not a
// hundred, and a relay whose syncs stall fills no queue.
type stayQueue struct {
	mu   sync.Mutex
	cond *sync.Cond
	wait []NetEvent
	// in counts the events taken in but those that took another's place,
	// and handled those done with, Opened counted in both.
	in, handled int
	// marks are what behind handed out, each closed once handled is at
	// its number.
	marks []stayMark
	done  bool
}

// stayMark is closed at once the event number at is handled.
type stayMark struct {
	at int
	ch chan struct{}
}

// newStayQueue is a queue whose first thing to handle is Opened.
func newStayQueue() *stayQueue {
	q := &stayQueue{in: 1}
	q.cond = sync.NewCond(&q.mu)
	return q
}

// did says the thing being handled is done with: Opened, or the event next
// gave last.
func (q *stayQueue) did() {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.handled++
	for len(q.marks) > 0 && q.marks[0].at <= q.handled {
		close(q.marks[0].ch)
		q.marks = q.marks[1:]
	}
}

// behind is closed once every event put so far is handled.
func (q *stayQueue) behind() <-chan struct{} {
	q.mu.Lock()
	defer q.mu.Unlock()
	if n := len(q.marks); n > 0 && q.marks[n-1].at == q.in {
		return q.marks[n-1].ch
	}
	ch := make(chan struct{})
	if q.handled >= q.in {
		close(ch)
		return ch
	}
	q.marks = append(q.marks, stayMark{q.in, ch})
	return ch
}

// wholeNow reports whether an event of this kind says how all of it stands
// now, so a newer one makes an older one that waits worth nothing.
func wholeNow(event string) bool {
	switch event {
	// Not EventPhones: each may name an address a phone came from that the
	// next one doesn't, and the Window Log says each.
	case EventRoster, EventRecords, EventPresence, EventLAN, EventAway:
		return true
	}
	return false
}

// put adds e, waiting while the queue is full.
func (q *stayQueue) put(e NetEvent) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if wholeNow(e.Event) {
		for i, w := range q.wait {
			if w.Event == e.Event {
				q.wait[i] = e
				return
			}
		}
	}
	for len(q.wait) >= stayQueueMost {
		q.cond.Wait()
	}
	q.wait = append(q.wait, e)
	q.in++
	q.cond.Broadcast()
}

// next takes the first event, waiting for one, and reports false once the
// queue is closed and all are taken.
func (q *stayQueue) next() (NetEvent, bool) {
	q.mu.Lock()
	defer q.mu.Unlock()
	for len(q.wait) == 0 && !q.done {
		q.cond.Wait()
	}
	if len(q.wait) == 0 {
		return NetEvent{}, false
	}
	e := q.wait[0]
	q.wait = q.wait[1:]
	q.cond.Broadcast()
	return e, true
}

// close says no more come: next gives what waits, and then ends.
func (q *stayQueue) close() {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.done = true
	q.cond.Broadcast()
}

// refuseNow turns the knock with ticket away, saying why, within
// dialWithin.
func refuseNow(ctx context.Context, c *NetworkClient, ticket, why string) {
	rctx, cancel := context.WithTimeout(ctx, dialWithin)
	defer cancel()
	_ = c.Refuse(rctx, ticket, why)
}

// NetDoor hands the streams of kakels knocking on this one's control
// socket to whoever listens. With nobody listening, as while this kakel
// serves nothing, a knock is turned away at once.
type NetDoor struct {
	mu sync.Mutex
	ln *netListener
}

// Listen is a listener for the streams of the knocks from now on, in
// place of the one before, which closes.
func (d *NetDoor) Listen() net.Listener {
	ln := &netListener{conns: make(chan net.Conn), done: make(chan struct{})}
	d.mu.Lock()
	old := d.ln
	d.ln = ln
	d.mu.Unlock()
	if old != nil {
		_ = old.Close()
	}
	return ln
}

// Close closes the listener: knocks are turned away from now on.
func (d *NetDoor) Close() {
	d.mu.Lock()
	old := d.ln
	d.ln = nil
	d.mu.Unlock()
	if old != nil {
		_ = old.Close()
	}
}

// Open reports whether somebody listens.
func (d *NetDoor) Open() bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.ln != nil && !d.ln.closed()
}

// Knocked brings the stream for a knock with ticket from the kakel from,
// with c, and hands it to the listener; with nobody listening it turns
// the knock away. It blocks until it is done: run it on a goroutine.
func (d *NetDoor) Knocked(ctx context.Context, c *NetworkClient, ticket, from string) {
	d.mu.Lock()
	ln := d.ln
	d.mu.Unlock()
	if ln == nil || ln.closed() {
		refuseNow(ctx, c, ticket, "")
		return
	}
	conn, err := c.Accept(ctx, ticket, from)
	if err != nil {
		return
	}
	select {
	case ln.conns <- conn:
	case <-ln.done:
		_ = conn.Close()
	case <-ctx.Done():
		_ = conn.Close()
	}
}

// netListener is the streams of the knocks, one by one.
type netListener struct {
	conns chan net.Conn
	done  chan struct{}
	once  sync.Once
}

func (l *netListener) Accept() (net.Conn, error) {
	select {
	case c := <-l.conns:
		return c, nil
	case <-l.done:
		return nil, net.ErrClosed
	}
}

func (l *netListener) Close() error {
	l.once.Do(func() { close(l.done) })
	return nil
}

func (l *netListener) closed() bool {
	select {
	case <-l.done:
		return true
	default:
		return false
	}
}

// Addr names the listener: the network relay's streams.
func (l *netListener) Addr() net.Addr { return linkAddr("your network") }
