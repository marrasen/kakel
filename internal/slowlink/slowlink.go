// Package slowlink is a network connection made in memory that is as
// slow as a slow line: so many bytes a second each way, a delay before
// any of them arrives, and only so much held on the way. It is for tests
// and measurements of how kakel copes with such a line, with no root and
// no real network.
package slowlink

import (
	"errors"
	"io"
	"net"
	"sync"
	"time"
)

// Line is how slow a line is, the same each way.
type Line struct {
	// Rate is how many bytes a second go each way. Zero is no limit.
	Rate int
	// Delay is how long a byte takes to arrive once it is sent: half the
	// time there and back.
	Delay time.Duration
	// Held is how much may be on the way each way, sent and not read:
	// what the sending machine, the network and the receiving machine
	// hold between them. A writer waits while there is more. Zero holds
	// four megabytes, as a relay's buffers and a phone network's may.
	Held int
}

// piece is how much goes as one: a write is cut into these, so a long
// one arrives a piece at a time, as it does on a real line.
const piece = 16 << 10

// Pipe is two ends of one line, a and b. What is written at one end is
// read at the other.
func Pipe(l Line) (a, b *Conn) {
	if l.Held <= 0 {
		l.Held = 4 << 20
	}
	ab, ba := newLane(l), newLane(l)
	return &Conn{in: ba, out: ab, name: "a"}, &Conn{in: ab, out: ba, name: "b"}
}

// lane is one way of a line.
type lane struct {
	l    Line
	mu   sync.Mutex
	cond *sync.Cond
	// waiting are pieces sent, each with when it arrives.
	waiting []arriving
	// held is how much is sent and not read, free when it is sent last
	// finishes going out, and sent how much has been sent altogether.
	held int
	free time.Time
	sent int64
	// shut says the writing end closed, and gone the reading end.
	shut, gone bool
}

type arriving struct {
	b  []byte
	at time.Time
}

func newLane(l Line) *lane {
	ln := &lane{l: l}
	ln.cond = sync.NewCond(&ln.mu)
	return ln
}

func (ln *lane) write(p []byte) (int, error) {
	n := 0
	for len(p) > 0 {
		k := min(len(p), piece)
		ln.mu.Lock()
		for ln.held > 0 && ln.held+k > ln.l.Held && !ln.shut && !ln.gone {
			ln.cond.Wait()
		}
		if ln.shut || ln.gone {
			ln.mu.Unlock()
			return n, net.ErrClosed
		}
		now := time.Now()
		start := now
		if ln.free.After(now) {
			start = ln.free
		}
		done := start
		if ln.l.Rate > 0 {
			done = start.Add(time.Duration(float64(k) / float64(ln.l.Rate) * float64(time.Second)))
		}
		ln.free = done
		ln.waiting = append(ln.waiting, arriving{b: append([]byte(nil), p[:k]...), at: done.Add(ln.l.Delay)})
		ln.held += k
		ln.sent += int64(k)
		ln.cond.Broadcast()
		ln.mu.Unlock()
		n += k
		p = p[k:]
	}
	return n, nil
}

func (ln *lane) read(p []byte) (int, error) {
	ln.mu.Lock()
	defer ln.mu.Unlock()
	for {
		switch {
		case ln.gone:
			return 0, net.ErrClosed
		case len(ln.waiting) > 0:
			first := &ln.waiting[0]
			if wait := time.Until(first.at); wait > 0 {
				ln.mu.Unlock()
				time.Sleep(wait)
				ln.mu.Lock()
				continue
			}
			n := copy(p, first.b)
			if first.b = first.b[n:]; len(first.b) == 0 {
				ln.waiting = ln.waiting[1:]
			}
			ln.held -= n
			ln.cond.Broadcast()
			return n, nil
		case ln.shut:
			return 0, io.EOF
		}
		ln.cond.Wait()
	}
}

func (ln *lane) close(writer bool) {
	ln.mu.Lock()
	defer ln.mu.Unlock()
	if writer {
		ln.shut = true
	} else {
		ln.gone = true
	}
	ln.cond.Broadcast()
}

// Conn is one end of a line.
type Conn struct {
	in, out *lane
	name    string
	once    sync.Once
}

var _ net.Conn = (*Conn)(nil)

func (c *Conn) Read(p []byte) (int, error)  { return c.in.read(p) }
func (c *Conn) Write(p []byte) (int, error) { return c.out.write(p) }

// Close ends both ways: what was written still arrives at the other end,
// and then it reads the end.
func (c *Conn) Close() error {
	c.once.Do(func() {
		c.out.close(true)
		c.in.close(false)
	})
	return nil
}

// Sent is how many bytes this end has written.
func (c *Conn) Sent() int64 {
	c.out.mu.Lock()
	defer c.out.mu.Unlock()
	return c.out.sent
}

// Received is how many bytes the other end has written to this one.
func (c *Conn) Received() int64 {
	c.in.mu.Lock()
	defer c.in.mu.Unlock()
	return c.in.sent
}

type addr string

func (addr) Network() string         { return "slowlink" }
func (a addr) String() string        { return string(a) }
func (c *Conn) LocalAddr() net.Addr  { return addr(c.name) }
func (c *Conn) RemoteAddr() net.Addr { return addr("192.0.2.1:22") }

// SetDeadline and the two after it keep no deadline: nothing that
// measures waits on one.
func (*Conn) SetDeadline(time.Time) error      { return nil }
func (*Conn) SetReadDeadline(time.Time) error  { return nil }
func (*Conn) SetWriteDeadline(time.Time) error { return nil }

// Listener hands out the far ends of lines dialled with Dial.
type Listener struct {
	l     Line
	conns chan net.Conn
	done  chan struct{}
	once  sync.Once
}

// Listen is a listener whose connections are lines like l.
func Listen(l Line) *Listener {
	return &Listener{l: l, conns: make(chan net.Conn), done: make(chan struct{})}
}

// Dial makes a line to the listener, and returns this end of it.
func (ln *Listener) Dial() (*Conn, error) {
	a, b := Pipe(ln.l)
	select {
	case ln.conns <- b:
		return a, nil
	case <-ln.done:
		return nil, errors.New("slowlink: the listener is closed")
	}
}

func (ln *Listener) Accept() (net.Conn, error) {
	select {
	case c := <-ln.conns:
		return c, nil
	case <-ln.done:
		return nil, net.ErrClosed
	}
}

func (ln *Listener) Close() error {
	ln.once.Do(func() { close(ln.done) })
	return nil
}

func (*Listener) Addr() net.Addr { return addr("slowlink") }
