// Package stallproxy is a TCP proxy for tests, in front of a relay, that
// can stall it, as a bad relay could: connections made from then on are
// taken and never answered, and nor is what is asked on those open before,
// which still carry what the relay says of its own accord.
package stallproxy

import (
	"net"
	"sync"
	"sync/atomic"
)

// How says how far a stalled connection gets.
type How int

const (
	// Not stalls nothing.
	Not How = iota
	// BeforeTLS answers nothing at all.
	BeforeTLS
	// AfterTLS lets the TLS handshake through, and then nothing.
	AfterTLS
)

// Proxy is one proxy. Close ends it and all it carries.
type Proxy struct {
	ln net.Listener
	to string

	mu      sync.Mutex
	how     How
	stalled int
	mute    bool
	closed  bool
	conns   []net.Conn
}

// New starts a proxy to the address to.
func New(to string) (*Proxy, error) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	p := &Proxy{ln: ln, to: to}
	go p.serve()
	return p, nil
}

// Addr is where it listens, as host:port.
func (p *Proxy) Addr() string { return p.ln.Addr().String() }

// Stall stalls what is asked from now on.
func (p *Proxy) Stall(how How) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.how, p.stalled = how, 0
}

// Mute keeps from every connection, those open too, all the relay says.
func (p *Proxy) Mute() {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.mute = true
}

func (p *Proxy) isMute() bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.mute
}

// asked notes that the client wrote on a connection that began as how, and
// reports whether it is stalled from now on.
func (p *Proxy) asked(how How) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	if how != Not || p.how == Not {
		return false
	}
	p.stalled++
	return true
}

// Stalled is how many connections were stalled since Stall.
func (p *Proxy) Stalled() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.stalled
}

// Close ends the proxy, and every connection through it.
func (p *Proxy) Close() {
	_ = p.ln.Close()
	p.mu.Lock()
	defer p.mu.Unlock()
	p.closed = true
	for _, c := range p.conns {
		_ = c.Close()
	}
}

// keep keeps c to close with the proxy, and reports whether it is open.
func (p *Proxy) keep(c net.Conn) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.closed {
		_ = c.Close()
		return false
	}
	p.conns = append(p.conns, c)
	return true
}

func (p *Proxy) serve() {
	for {
		in, err := p.ln.Accept()
		if err != nil {
			return
		}
		if !p.keep(in) {
			return
		}
		p.mu.Lock()
		how := p.how
		if how != Not {
			p.stalled++
		}
		p.mu.Unlock()
		if how != BeforeTLS {
			go p.carry(in, how)
		}
	}
}

// carry joins in to the relay. One stalled after TLS hears the relay only
// until it has said its second word: the first is its hello, which the
// relay answers with all its part of the handshake (TLS 1.3).
func (p *Proxy) carry(in net.Conn, how How) {
	out, err := net.Dial("tcp", p.to)
	if err != nil {
		_ = in.Close()
		return
	}
	if !p.keep(out) {
		return
	}
	end := func() { _ = in.Close(); _ = out.Close() }
	var said atomic.Int32
	var late atomic.Bool
	go func() {
		b := make([]byte, 32<<10)
		for {
			n, err := out.Read(b)
			if err != nil {
				if how == Not && !late.Load() && !p.isMute() {
					end()
				}
				return
			}
			if p.isMute() || late.Load() || how == AfterTLS && said.Load() > 1 {
				continue
			}
			if _, err := in.Write(b[:n]); err != nil {
				end()
				return
			}
		}
	}()
	b := make([]byte, 32<<10)
	for {
		n, err := in.Read(b)
		if err != nil {
			end()
			return
		}
		said.Add(1)
		if !late.Load() && p.asked(how) {
			late.Store(true)
		}
		if _, err := out.Write(b[:n]); err != nil {
			return
		}
	}
}
