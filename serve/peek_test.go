package serve

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"
	"golang.org/x/crypto/ssh"
)

// streamListener hands out the server's ends of websocket streams, as a
// relay's streams reach a kakel.
type streamListener struct {
	conns chan net.Conn
	done  chan struct{}
	once  sync.Once
}

func (l *streamListener) Accept() (net.Conn, error) {
	select {
	case c := <-l.conns:
		return c, nil
	case <-l.done:
		return nil, net.ErrClosed
	}
}

func (l *streamListener) Close() error {
	l.once.Do(func() { close(l.done) })
	return nil
}

func (l *streamListener) Addr() net.Addr { return &net.TCPAddr{} }

// slowConn says nothing until after has gone.
type slowConn struct {
	net.Conn
	after time.Duration
	once  sync.Once
}

func (c *slowConn) Write(b []byte) (int, error) {
	c.once.Do(func() { time.Sleep(c.after) })
	return c.Conn.Write(b)
}

// streams serves websocket streams into a listener, and is a way to
// open one, as a relay carries a caller to a kakel.
func streams(t *testing.T) (*streamListener, func(ctx context.Context) (net.Conn, error)) {
	t.Helper()
	ln := &streamListener{conns: make(chan net.Conn), done: make(chan struct{})}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ws, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		select {
		case ln.conns <- websocket.NetConn(context.Background(), ws, websocket.MessageBinary):
		case <-ln.done:
			return
		}
		<-r.Context().Done()
	}))
	t.Cleanup(srv.Close)
	t.Cleanup(func() { _ = ln.Close() })
	open := func(ctx context.Context) (net.Conn, error) {
		ws, _, err := websocket.Dial(ctx, "ws"+srv.URL[len("http"):], nil)
		if err != nil {
			return nil, err
		}
		return websocket.NetConn(context.Background(), ws, websocket.MessageBinary), nil
	}
	return ln, open
}

// A relay's stream is a websocket's, on which a read deadline that
// passes ends the stream for good. A caller at a link's door that says
// its first line only after the time the door listens for an old kakel
// still signs in.
func TestASlowCallerOnARelayStreamSignsIn(t *testing.T) {
	r := serveShares(t, []Share{{ID: "s1", Named: true}}, Config{})
	ln, open := streams(t)
	if _, err := r.srv.Serve(LinkDoor(ln, "s1")); err != nil {
		t.Fatal(err)
	}
	secret, err := r.srv.NewLink("s1", 0)
	if err != nil {
		t.Fatal(err)
	}
	key, err := secret.Key()
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	w, err := Dial(ctx, DialConfig{
		Addr: "kakel", Keys: []ssh.Signer{key}, HostKey: secret.HostKeyCallback(),
		Reach: func(ctx context.Context) (net.Conn, error) {
			nc, err := open(ctx)
			if err != nil {
				return nil, err
			}
			return &slowConn{Conn: nc, after: 2 * peekFor}, nil
		},
	})
	if err != nil {
		t.Fatalf("a caller slow to speak was not let in: %v", err)
	}
	t.Cleanup(func() { _ = w.Close() })
	waitFor(t, "the caller to wait to say who it is", func() bool { return w.WaitingFor() == WaitName })
}
