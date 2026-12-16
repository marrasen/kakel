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
	// Event is told each event the relay sends, and Knock each knock:
	// the kakel from wants a stream, to bring with c.Accept(ticket) or
	// turn away with c.Refuse(ticket). Both are called from Run's
	// goroutine; a knock is best handed off.
	Event func(e NetEvent)
	Knock func(c *NetworkClient, ticket, from string)
	// Phone is told each phone's knock: the phone with ID phone opened
	// addr in the tunnel, as 10.98.99.2:3773, and wants a stream to the
	// port mapped there. It is called from Run's goroutine too. A phone's
	// knock never reaches Knock: with Phone nil it is refused.
	Phone func(c *NetworkClient, ticket, phone, addr string)
	// Asked is told each time the relay asks, for the phone with ID
	// phone, at which port this kakel offers what each of the addresses
	// addrs in the tunnel leads to, to answer with c.AnswerPorts. It is called from Run's goroutine too.
	// With Asked nil the question is refused.
	Asked func(c *NetworkClient, ticket, phone string, addrs []string)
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
	if s.Opened != nil {
		s.Opened(c)
	}
	// Closing the socket, as this returns, ends the goroutine too.
	said := newStayQueue()
	defer said.close()
	go said.fill(ctx, ctl)
	for {
		e, err := said.next()
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if err != nil {
			return err
		}
		switch {
		case e.Knock != "" && len(e.Ask) > 0:
			if s.Asked != nil {
				s.Asked(c, e.Knock, e.Phone, e.Ask)
			} else {
				go refuseNow(ctx, c, e.Knock, "this kakel answers no questions")
			}
		case e.Knock != "" && e.Phone != "":
			if s.Phone != nil {
				s.Phone(c, e.Knock, e.Phone, e.Addr)
			} else {
				go refuseNow(ctx, c, e.Knock, "this kakel takes no phones' streams")
			}
		case e.Knock != "":
			if s.Knock != nil {
				s.Knock(c, e.Knock, e.From)
			} else {
				go refuseNow(ctx, c, e.Knock, "")
			}
		case s.Event != nil:
			s.Event(e)
		}
	}
}

// stayQueueMost is how many things a relay said may wait for Run's
// goroutine. Past that the socket isn't read until one is taken.
const stayQueueMost = 64

// stayQueue is what a relay said down a control socket that Run's
// goroutine hasn't come to yet, in order. An EventRoster or EventRecords
// that comes while one like it waits becomes that one: reading the relay
// once, after both came, brings what both tell of. So a hundred quick
// changes of the roster cost a reading or two and not a hundred, and a
// phone's knock behind them isn't kept waiting until the phone gives up.
// The knock still comes after a reading begun once every change before it
// was told of.
type stayQueue struct {
	mu   sync.Mutex
	cond *sync.Cond
	wait []NetEvent
	err  error
	done bool
}

func newStayQueue() *stayQueue {
	q := &stayQueue{}
	q.cond = sync.NewCond(&q.mu)
	return q
}

// fill puts what ctl says in the queue until ctl ends.
func (q *stayQueue) fill(ctx context.Context, ctl *NetControl) {
	for {
		e, err := ctl.Next(ctx)
		if !q.put(e, err) {
			return
		}
	}
}

// put adds e, or the err the socket ended with, and reports whether more
// may come.
func (q *stayQueue) put(e NetEvent, err error) bool {
	q.mu.Lock()
	defer q.mu.Unlock()
	defer q.cond.Broadcast()
	if err != nil {
		q.err = err
		return false
	}
	if e.Knock == "" && (e.Event == EventRoster || e.Event == EventRecords) {
		for i, w := range q.wait {
			if w.Knock == "" && w.Event == e.Event {
				q.wait[i] = e
				return !q.done
			}
		}
	}
	for len(q.wait) >= stayQueueMost && !q.done {
		q.cond.Wait()
	}
	if q.done {
		return false
	}
	q.wait = append(q.wait, e)
	return true
}

// next takes the first thing said, waiting for one; once all are taken it
// returns the error the socket ended with.
func (q *stayQueue) next() (NetEvent, error) {
	q.mu.Lock()
	defer q.mu.Unlock()
	for len(q.wait) == 0 && q.err == nil {
		q.cond.Wait()
	}
	if len(q.wait) == 0 {
		return NetEvent{}, q.err
	}
	e := q.wait[0]
	q.wait = q.wait[1:]
	q.cond.Broadcast()
	return e, nil
}

// close lets fill end.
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
