package serve

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"io"
	"net"
	"sync"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"
)

// These tests use no network of the computer's, so they run in a browser's
// build too, as the phone's page is: GOOS=js GOARCH=wasm go test -exec
// "$(go env GOROOT)/lib/wasm/go_js_wasm_exec" -run SignOfLife ./serve

// memBuf is one way of a memPair: what was written and not yet read.
type memBuf struct {
	mu     sync.Mutex
	cond   *sync.Cond
	buf    bytes.Buffer
	closed bool
}

func newMemBuf() *memBuf {
	b := &memBuf{}
	b.cond = sync.NewCond(&b.mu)
	return b
}

// memEnd is one end of a memPair. Cut, it takes what is written and gives
// nothing, as a phone that lost its network does, until it is closed.
type memEnd struct {
	in, out *memBuf
	mu      sync.Mutex
	cut     bool
}

// memPair is both ends of a connection in memory: unlike net.Pipe's, a write
// doesn't wait for the other end.
func memPair() (*memEnd, *memEnd) {
	a, b := newMemBuf(), newMemBuf()
	return &memEnd{in: a, out: b}, &memEnd{in: b, out: a}
}

func (e *memEnd) isCut() bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.cut
}

// Cut has e answer no more, and hear no more.
func (e *memEnd) Cut() {
	e.mu.Lock()
	e.cut = true
	e.mu.Unlock()
}

func (e *memEnd) Read(p []byte) (int, error) {
	e.in.mu.Lock()
	defer e.in.mu.Unlock()
	for (e.in.buf.Len() == 0 || e.isCut()) && !e.in.closed {
		e.in.cond.Wait()
	}
	if e.in.closed {
		return 0, io.EOF
	}
	return e.in.buf.Read(p)
}

func (e *memEnd) Write(p []byte) (int, error) {
	e.out.mu.Lock()
	defer e.out.mu.Unlock()
	if e.out.closed {
		return 0, net.ErrClosed
	}
	if !e.isCut() {
		e.out.buf.Write(p)
		e.out.cond.Broadcast()
	}
	return len(p), nil
}

func (e *memEnd) Close() error {
	for _, b := range []*memBuf{e.in, e.out} {
		b.mu.Lock()
		b.closed = true
		b.cond.Broadcast()
		b.mu.Unlock()
	}
	return nil
}

type memAddr struct{}

func (memAddr) Network() string { return "memory" }
func (memAddr) String() string  { return "memory" }

func (e *memEnd) LocalAddr() net.Addr              { return memAddr{} }
func (e *memEnd) RemoteAddr() net.Addr             { return memAddr{} }
func (e *memEnd) SetDeadline(time.Time) error      { return nil }
func (e *memEnd) SetReadDeadline(time.Time) error  { return nil }
func (e *memEnd) SetWriteDeadline(time.Time) error { return nil }

// aliveRig is a server with the phones' door alone, which asks for a sign of
// life every 50ms and waits 200ms for it, and the owner's key.
type aliveRig struct {
	srv           *Server
	door          *PhoneDoor
	host          ssh.Signer
	gate          *fakeGate
	browser, mine ssh.Signer
	joined        chan *Client
}

func signerOf(t *testing.T) ssh.Signer {
	t.Helper()
	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	s, err := ssh.NewSignerFromKey(priv)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func newAliveRig(t *testing.T) *aliveRig {
	t.Helper()
	r := &aliveRig{host: signerOf(t), gate: newFakeGate(""), browser: signerOf(t), mine: signerOf(t), joined: make(chan *Client, 8)}
	r.gate.add("pixel-id", "home", r.browser.PublicKey())
	mine, err := ParseAllowed(ssh.MarshalAuthorizedKey(r.mine.PublicKey()), "the test")
	if err != nil {
		t.Fatal(err)
	}
	r.srv, err = Listen(Config{Later: true, HostKey: r.host, Allowed: mine, OnError: func(error) {}, Phones: r.gate,
		PhoneAliveEvery: 50 * time.Millisecond, PhoneAliveWithin: 200 * time.Millisecond,
		OnJoin: func(c *Client) { r.joined <- c }})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = r.srv.Close() })
	r.door = NewPhoneDoor(r.host)
	if _, err := r.srv.Serve(r.door); err != nil {
		t.Fatal(err)
	}
	return r
}

// dial signs in as the phone's browser, or with the owner's key by a plain
// way when phone is false, and returns the window, the server's client, and
// the window's end of the connection.
func (r *aliveRig) dial(t *testing.T, phone bool) (*Window, *Client, *memEnd) {
	t.Helper()
	near, far := memPair()
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	key := r.browser
	if phone {
		go func() { _ = r.door.Bring(ctx, far, "pixel-id", "home") }()
	} else {
		key = r.mine
		ln := &oneConn{c: make(chan net.Conn, 1)}
		ln.c <- far
		if _, err := r.srv.Serve(ln); err != nil {
			t.Fatal(err)
		}
	}
	w, err := Dial(ctx, DialConfig{Addr: "pixel's browser", Reach: func(context.Context) (net.Conn, error) { return near, nil },
		Keys: []ssh.Signer{key}, HostKey: ssh.FixedHostKey(r.host.PublicKey())})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = w.Close() })
	select {
	case c := <-r.joined:
		return w, c, near
	case <-time.After(5 * time.Second):
		t.Fatal("nobody came in")
	}
	return nil, nil, nil
}

// oneConn is a listener of one connection.
type oneConn struct {
	c    chan net.Conn
	once sync.Once
	done chan struct{}
}

func (l *oneConn) Accept() (net.Conn, error) {
	l.once.Do(func() { l.done = make(chan struct{}) })
	select {
	case c := <-l.c:
		return c, nil
	case <-l.done:
		return nil, net.ErrClosed
	}
}

func (l *oneConn) Close() error {
	l.once.Do(func() { l.done = make(chan struct{}) })
	select {
	case <-l.done:
	default:
		close(l.done)
	}
	return nil
}

func (l *oneConn) Addr() net.Addr { return memAddr{} }

// The page's window answers the sign of life serve asks a phone's browser
// for, as Dial makes it, in a browser too: it stays, and is heard from.
func TestAPhonesPageGivesASignOfLife(t *testing.T) {
	r := newAliveRig(t)
	_, c, _ := r.dial(t, true)
	first, silent := c.PhoneHeard()
	if first.IsZero() || silent {
		t.Fatalf("heard at %v, silent %v", first, silent)
	}
	time.Sleep(time.Second)
	last, silent := c.PhoneHeard()
	if !last.After(first) || silent {
		t.Fatalf("after a second, heard at %v (first %v), silent %v", last, first, silent)
	}
	if !r.srv.hasClient(c) {
		t.Fatal("the page's window was sent away")
	}
}

// A phone that answers no more is sent away, and said to have gone silent
// when it was last heard from. Another client that is as silent is not asked.
func TestASilentPhoneIsSentAway(t *testing.T) {
	r := newAliveRig(t)
	_, mine, mineEnd := r.dial(t, false)
	_, c, end := r.dial(t, true)
	if heard, _ := mine.PhoneHeard(); !heard.IsZero() {
		t.Fatalf("the owner's window was heard at %v", heard)
	}
	time.Sleep(100 * time.Millisecond)
	cut := time.Now()
	end.Cut()
	mineEnd.Cut()
	waitFor(t, "the silent phone to be sent away", func() bool { return !r.srv.hasClient(c) })
	heard, silent := c.PhoneHeard()
	if !silent || heard.After(cut) || cut.Sub(heard) > time.Second {
		t.Fatalf("heard at %v, cut at %v, silent %v", heard, cut, silent)
	}
	time.Sleep(500 * time.Millisecond)
	if !r.srv.hasClient(mine) {
		t.Fatal("the owner's window, as silent, was sent away")
	}
}

// hasClient reports whether c is among s's clients.
func (s *Server) hasClient(c *Client) bool {
	for _, have := range s.Clients() {
		if have == c {
			return true
		}
	}
	return false
}
