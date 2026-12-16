package stallproxy

import (
	"net"
	"sync"
	"time"
)

// Slow is a TCP proxy for tests, in front of a relay, that is as a slow
// line to it: all it carries comes late, and at a pace.
type Slow struct {
	ln net.Listener
	to string

	mu     sync.Mutex
	delay  time.Duration
	rate   int
	taken  int
	closed bool
	conns  map[net.Conn]struct{}
}

// NewSlow starts a proxy to the address to that is not slow yet.
func NewSlow(to string) (*Slow, error) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	s := &Slow{ln: ln, to: to, conns: map[net.Conn]struct{}{}}
	go s.serve()
	return s, nil
}

// Addr is where it listens, as host:port.
func (s *Slow) Addr() string { return s.ln.Addr().String() }

// To is the address it carries to.
func (s *Slow) To() string { return s.to }

// Set has what is carried from now on come delay late each way, and at no
// more than rate bytes a second on one connection, 0 for any.
func (s *Slow) Set(delay time.Duration, rate int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.delay, s.rate = delay, rate
}

// Taken is how many connections it took.
func (s *Slow) Taken() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.taken
}

// Cut ends every connection there is now, as a line that drops.
func (s *Slow) Cut() {
	s.mu.Lock()
	defer s.mu.Unlock()
	for c := range s.conns {
		_ = c.Close()
	}
}

// Close ends the proxy, and every connection through it.
func (s *Slow) Close() {
	_ = s.ln.Close()
	s.mu.Lock()
	s.closed = true
	s.mu.Unlock()
	s.Cut()
}

func (s *Slow) keep(c net.Conn) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		_ = c.Close()
		return false
	}
	s.conns[c] = struct{}{}
	return true
}

func (s *Slow) drop(c net.Conn) {
	_ = c.Close()
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.conns, c)
}

func (s *Slow) serve() {
	for {
		in, err := s.ln.Accept()
		if err != nil {
			return
		}
		// Small buffers, so a writer feels the pace.
		if tc, ok := in.(*net.TCPConn); ok {
			_ = tc.SetReadBuffer(16 << 10)
		}
		if !s.keep(in) {
			return
		}
		s.mu.Lock()
		s.taken++
		s.mu.Unlock()
		go s.carry(in)
	}
}

func (s *Slow) carry(in net.Conn) {
	defer s.drop(in)
	out, err := net.Dial("tcp", s.to)
	if err != nil || !s.keep(out) {
		return
	}
	defer s.drop(out)
	done := make(chan struct{}, 2)
	go func() { s.pass(in, out); done <- struct{}{} }()
	go func() { s.pass(out, in); done <- struct{}{} }()
	<-done
}

// pass copies from into to, late and at the pace set, until either ends.
func (s *Slow) pass(to, from net.Conn) {
	type piece struct {
		b  []byte
		at time.Time
	}
	// A short line: what doesn't fit waits at the sender.
	line := make(chan piece, 8)
	over := make(chan struct{})
	defer close(over)
	go func() {
		defer close(line)
		for {
			b := make([]byte, 4<<10)
			n, err := from.Read(b)
			if err != nil {
				return
			}
			s.mu.Lock()
			at := time.Now().Add(s.delay)
			s.mu.Unlock()
			select {
			case line <- piece{b[:n], at}:
			case <-over:
				return
			}
		}
	}()
	for p := range line {
		time.Sleep(time.Until(p.at))
		if _, err := to.Write(p.b); err != nil {
			return
		}
		s.mu.Lock()
		rate := s.rate
		s.mu.Unlock()
		if rate > 0 {
			time.Sleep(time.Duration(len(p.b)) * time.Second / time.Duration(rate))
		}
	}
}
