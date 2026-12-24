package relay

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"sync"
	"sync/atomic"
	"time"

	"github.com/coder/websocket"
)

// The doors of a relay, after its secret.
const (
	// doorHost is where a served window registers its code and hears
	// of each window that wants it.
	doorHost = "host"
	// doorJoin, then the code, is where a window connecting comes in.
	doorJoin = "join"
	// doorAccept, then the ticket, is where a served window brings the
	// stream for one window connecting.
	doorAccept = "accept"
	// doorAbout says what the relay can do.
	doorAbout = "about"
	// doorBundle, then its hash, is where a host gives the relay the web
	// client its guests are sent.
	doorBundle = "bundle"
	// doorShare is where a host registers a share, and ends it.
	doorShare = "share"
)

// dialWithin bounds reaching the relay and its answer: the connection,
// any proxy, TLS and the WebSocket handshake.
var dialWithin = 30 * time.Second

// reachErr says the relay could not be reached, and why.
func reachErr(r URL, err error) error {
	return fmt.Errorf("relay %s: %w", r.Host(), err)
}

// Join reaches the window served through a relay under link's code: the
// stream it returns is the window's, for the serve protocol.
func Join(ctx context.Context, link Link, d Dialer) (net.Conn, error) {
	ws, err := d.open(ctx, link.Relay.to(doorJoin+"/"+link.Code), nil)
	if err != nil {
		return nil, reachErr(link.Relay, err)
	}
	return stream(ws, linkAddr(link.Shown())), nil
}

// stream is a WebSocket as a connection, pinged while it is quiet, so
// a relay that has gone is noticed and a proxy sees it in use.
func stream(ws *websocket.Conn, far net.Addr) net.Conn {
	ctx, cancel := context.WithCancel(context.Background())
	return &wsConn{Conn: carried(ctx, ws), cancel: cancel, far: far}
}

// wsConn is a stream through a relay.
type wsConn struct {
	net.Conn
	cancel context.CancelFunc
	far    net.Addr
	closed atomic.Bool
	// saidLost says the stream breaking was logged.
	saidLost atomic.Bool
	// device is the kakel at the other end, as Join opened it, and names
	// names it: "" and nil for a stream accepted, or to a phone.
	device string
	names  func(string) string
}

func (c *wsConn) Close() error {
	c.closed.Store(true)
	err := c.Conn.Close()
	c.cancel()
	return err
}

// FarLostError says a stream through a hub or relay broke under it: the
// computer at the other end went away, or the way to it, which may be this
// computer's own line or the hub. In its own words, "failed to get reader:
// failed to read frame header: EOF", which says nothing to a person. Err is
// those words, for the log. Device is the kakel at the other end, when known:
// its name is looked up once, as the error is said.
type FarLostError struct {
	Err    error
	Device string
	names  func(string) string
	once   sync.Once
	name   string
}

// Error says that the computer at the other end can't be reached, not that
// it doesn't answer: the way there may be what broke.
func (e *FarLostError) Error() string {
	if n := e.Name(); n != "" {
		return n + " can't be reached"
	}
	return "the computer at the other end can't be reached"
}

// Name is the name of the kakel at the other end, "" when it isn't known.
func (e *FarLostError) Name() string {
	e.once.Do(func() {
		if e.names != nil && e.Device != "" {
			e.name = e.names(e.Device)
		}
	})
	return e.name
}

func (e *FarLostError) Unwrap() error { return e.Err }

// lost is err, from reading or writing c, in words: one that the stream ending
// as it should, a wait run out, or c's own Close gives is as it is.
func (c *wsConn) lost(err error) error {
	// A stream that ended as it should gives io.EOF itself; one cut under it
	// gives one that wraps it.
	if err == nil || err == io.EOF || c.closed.Load() || errors.Is(err, net.ErrClosed) { //nolint:errorlint // io.EOF itself, as Read gives it
		return err
	}
	if ne, ok := errors.AsType[net.Error](err); ok && ne.Timeout() {
		return err
	}
	lost := &FarLostError{Err: err, Device: c.device, names: c.names}
	if !c.saidLost.Swap(true) {
		// The words shown name no cause: the log keeps it.
		log.Printf("relay: the stream to %s broke: %v", cmp.Or(c.device, c.far.String()), err)
	}
	return lost
}

func (c *wsConn) Read(p []byte) (int, error) {
	n, err := c.Conn.Read(p)
	return n, c.lost(err)
}

func (c *wsConn) Write(p []byte) (int, error) {
	n, err := c.Conn.Write(p)
	return n, c.lost(err)
}

// RemoteAddr is the window at the other end, as the relay named it.
func (c *wsConn) RemoteAddr() net.Addr { return c.far }

// linkAddr is the other end of a stream through a relay.
type linkAddr string

func (linkAddr) Network() string  { return "relay" }
func (a linkAddr) String() string { return string(a) }
