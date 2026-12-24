//go:build !js

package relay

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"os"
	"sync"
	"syscall"
	"time"

	"github.com/quic-go/quic-go"
)

// What the two ends of a kakel's way to a hub over QUIC share: the
// settings, a stream as a net.Conn, and QUIC's errors in the words the
// same things have over TCP.
//
// Each net.Conn a kakel would dial over TCP is a stream of one QUIC
// connection. What goes over it is as before: TLS with both certificates,
// and the doors inside.

const (
	// mostHubStreams is how many streams one connection may hold at once:
	// more than a kakel may have (mostLive, mostBrought and
	// WGKnocksPerKakel with WGKakelConns).
	mostHubStreams = 900
	// hubBeat is how often a kakel says something, so a router on the way
	// keeps the way back open, and hubIdle is how long either end hears
	// nothing before it takes the other for gone.
	// hubBeatAgain is how long a beat waits for an answer the first time.
	hubBeat      = 15 * time.Second
	hubBeatAgain = time.Second
	// hubBeatQuiet is how long after a beat was first said, with no answer
	// to it or its tries, the hub is taken for quiet (hubBeats): its tries
	// wait hubBeatAgain, and twice and four times that.
	hubBeatQuiet = 7 * hubBeatAgain
	hubIdle      = 30 * time.Second
	// hubShake is how long a handshake may hear nothing.
	hubShake = 5 * time.Second
	// hubLinger is how long what was written before a stream was closed
	// has to arrive.
	hubLinger = 30 * time.Second

	// How much one stream, and one connection, may have sent that the
	// other end hasn't read. A connection takes as much from the start, as
	// QUIC only raises it while it is read: a stream that nobody reads
	// would hold up the others. It is room for some 128 streams nobody
	// reads.
	hubStreamStart = 512 << 10
	hubStreamMost  = 6 << 20
	hubConnWindow  = 64 << 20
	// hubTypingMost is hubStreamMost on the connection for control and
	// typing.
	hubTypingMost = 512 << 10

	// hubProto is the protocol QUIC's hello names. Anybody watching can
	// read it, so it says what most QUIC says.
	hubProto = "h3"
)

// The codes a stream or a connection is closed with.
const (
	hubDone quic.StreamErrorCode = 0
	// hubCut is a kakel let in no more.
	hubCut quic.ApplicationErrorCode = 1
	// hubBye is a hub that stops, or a kakel done with it.
	hubBye quic.ApplicationErrorCode = 2
	// hubFull is a kakel with mostHubConnsPer connections.
	hubFull quic.ApplicationErrorCode = 3
	// hubMoved is a kakel's connection given up for another, as the
	// computer moved to another network and the hub was silent on it
	// since (hubLink.replace).
	hubMoved quic.ApplicationErrorCode = 4
)

// badCertificate is QUIC's code for TLS's bad_certificate alert: the hub
// doesn't let the key in.
const badCertificate quic.TransportErrorCode = 0x100 + 42

// ErrHubSilent says nothing answered over UDP.
var ErrHubSilent = errors.New("no answer over UDP: the hub is off, its port is not forwarded to it, or this network blocks UDP")

// ErrHubLost says the connection to the hub is gone.
var ErrHubLost = errors.New("the connection to the hub was lost")

// ErrHubMoved says the connection to the hub was given up for another, as
// this computer moved to another network and the hub was silent on it
// since: what was asked on it is asked again over the new one. It is
// ErrHubLost too.
var ErrHubMoved = fmt.Errorf("%w, and a new one took its place", ErrHubLost)

// hubConfig is how QUIC runs on both ends. streamMost is how much one
// stream may have under way unread.
func hubConfig(streamMost uint64) *quic.Config {
	return &quic.Config{
		Versions:             []quic.Version{quic.Version1},
		HandshakeIdleTimeout: hubShake,
		MaxIdleTimeout:       hubIdle,
		// Both, so a datagram with its tag and headers fits everywhere.
		InitialPacketSize:              hubPacket,
		DisablePathMTUDiscovery:        true,
		InitialStreamReceiveWindow:     hubStreamStart,
		MaxStreamReceiveWindow:         streamMost,
		InitialConnectionReceiveWindow: hubConnWindow,
		MaxConnectionReceiveWindow:     hubConnWindow,
		MaxIncomingStreams:             -1,
		MaxIncomingUniStreams:          -1,
		// For hubBeats.
		EnableDatagrams: true,
	}
}

// hubBeats says something to the hub every hubBeat until c ends. QUIC's
// own keep-alive is too short for a hub that started again to answer with
// "I don't know this connection" (a stateless reset), and then it would
// take hubIdle to notice. A beat that nothing answers is said again a few
// times, as a hub that started again has many to answer at once.
//
// quiet, when not nil, is told that a beat went unanswered after all its tries,
// some hubBeatQuiet after it was first said, and told again once the hub is
// heard. Nothing is closed for it: on a bad line the hub may come back, and
// the windows over it go on. The beats are what they were: nothing more is
// sent for it.
func hubBeats(c *quic.Conn, every time.Duration, quiet func(bool)) {
	t := time.NewTicker(every)
	defer t.Stop()
	silent := false
	tell := func(q bool) {
		if q != silent {
			silent = q
			if quiet != nil {
				quiet(q)
			}
		}
	}
	// back looks, while it is silent, whether the hub was heard since.
	var back <-chan time.Time
	heard := c.ConnectionStats().PacketsReceived
	for {
		select {
		case <-c.Context().Done():
			return
		case <-back:
			if n := c.ConnectionStats().PacketsReceived; n != heard {
				heard, back = n, nil
				tell(false)
			} else {
				back = time.After(hubBeatAgain)
			}
			continue
		case <-t.C:
		}
		heard = c.ConnectionStats().PacketsReceived
		answered := false
		for wait := hubBeatAgain; ; wait *= 2 {
			_ = c.SendDatagram(make([]byte, 32))
			if wait > 4*hubBeatAgain {
				break
			}
			select {
			case <-c.Context().Done():
				return
			case <-time.After(wait):
			}
			if n := c.ConnectionStats().PacketsReceived; n != heard {
				heard, answered = n, true
				break
			}
		}
		switch {
		case answered:
			tell(false)
		case !silent:
			tell(true)
			back = time.After(hubBeatAgain)
		}
	}
}

// hubStream is one stream as a net.Conn.
type hubStream struct {
	st            *quic.Stream
	local, remote func() net.Addr
	// gone is told once, when it is closed.
	gone func()

	// wmu is held while writing: QUIC takes no Close beside a Write.
	wmu  sync.Mutex
	once sync.Once
	shut chan struct{}
}

func newHubStream(st *quic.Stream, local, remote func() net.Addr, gone func()) *hubStream {
	return &hubStream{st: st, local: local, remote: remote, gone: gone, shut: make(chan struct{})}
}

func (c *hubStream) closed() bool {
	select {
	case <-c.shut:
		return true
	default:
		return false
	}
}

func (c *hubStream) Read(p []byte) (int, error) {
	n, err := c.st.Read(p)
	return n, c.said("read", err)
}

func (c *hubStream) Write(p []byte) (int, error) {
	c.wmu.Lock()
	defer c.wmu.Unlock()
	if c.closed() {
		return 0, c.said("write", net.ErrClosed)
	}
	n, err := c.st.Write(p)
	return n, c.said("write", err)
}

// said is err as the net package would say it.
func (c *hubStream) said(op string, err error) error {
	if err == nil {
		return nil
	}
	if c.closed() && !errors.Is(err, os.ErrDeadlineExceeded) {
		return &net.OpError{Op: op, Net: "quic", Addr: c.remote(), Err: net.ErrClosed}
	}
	return hubErr(op, err)
}

// Close ends both directions, where a QUIC stream's own Close ends one.
// What was written still arrives, as over TCP, within hubLinger. A Write
// under way is cut short.
func (c *hubStream) Close() error {
	c.once.Do(func() {
		close(c.shut)
		if c.wmu.TryLock() {
			_ = c.st.Close()
			c.wmu.Unlock()
			time.AfterFunc(hubLinger, func() { c.st.CancelWrite(hubDone) })
		} else {
			c.st.CancelWrite(hubDone)
		}
		c.st.CancelRead(hubDone)
		c.gone()
	})
	return nil
}

func (c *hubStream) LocalAddr() net.Addr                { return c.local() }
func (c *hubStream) RemoteAddr() net.Addr               { return c.remote() }
func (c *hubStream) SetDeadline(t time.Time) error      { return c.st.SetDeadline(t) }
func (c *hubStream) SetReadDeadline(t time.Time) error  { return c.st.SetReadDeadline(t) }
func (c *hubStream) SetWriteDeadline(t time.Time) error { return c.st.SetWriteDeadline(t) }

// tlsSaid is a TLS alert in crypto/tls's words, whose own type isn't for
// others to make.
type tlsSaid string

func (e tlsSaid) Error() string { return "tls: " + string(e) }

// hubErr is an error of QUIC's as TCP would have it: a key the hub
// doesn't let in is TLS's "bad certificate" (KeyRefused), and a stream the
// other end closed is a connection reset. None of them is net.ErrClosed,
// as QUIC's own are: that says this end closed it.
func hubErr(op string, err error) error {
	var te *quic.TransportError
	if hubCrowded(err) {
		return errors.New("the hub is busy: too many are connecting to it at once")
	}
	if errors.As(err, &te) && te.Remote {
		if te.ErrorCode == badCertificate {
			return &net.OpError{Op: "remote error", Net: "quic", Err: tlsSaid("bad certificate")}
		}
		return fmt.Errorf("the hub ended the connection: %s", te.Error())
	}
	var se *quic.StreamError
	if errors.As(err, &se) {
		return &net.OpError{Op: op, Net: "quic", Err: syscall.ECONNRESET}
	}
	var ae *quic.ApplicationError
	if errors.As(err, &ae) && !ae.Remote && ae.ErrorCode == hubMoved {
		return ErrHubMoved
	}
	if errors.As(err, &ae) && ae.Remote {
		switch ae.ErrorCode {
		case hubCut:
			return &net.OpError{Op: op, Net: "quic", Err: syscall.ECONNRESET}
		case hubFull:
			return errors.New(ae.ErrorMessage)
		}
		return fmt.Errorf("%w: it was closed at the other end", ErrHubLost)
	}
	var (
		idle  *quic.IdleTimeoutError
		shake *quic.HandshakeTimeoutError
		reset *quic.StatelessResetError
		away  *quic.TransportError
	)
	switch {
	case errors.As(err, &shake), op == "dial" && errors.As(err, &idle):
		return ErrHubSilent
	case errors.As(err, &idle):
		return fmt.Errorf("%w: it has not answered for %v", ErrHubLost, hubIdle)
	case errors.As(err, &reset):
		return fmt.Errorf("%w: the hub started again", ErrHubLost)
	case errors.As(err, &ae), errors.Is(err, quic.ErrTransportClosed):
		return ErrHubLost
	case errors.As(err, &away):
		// Not as it is: it says net.ErrClosed too.
		return errors.New(away.Error())
	}
	return err
}

// hubCrowded reports whether err says the hub refused the connection: too
// many were being made from here at that moment (hub.shake).
func hubCrowded(err error) bool {
	var te *quic.TransportError
	return errors.As(err, &te) && te.Remote && te.ErrorCode == quic.ConnectionRefused
}

// routeTo is the address of this computer that datagrams to addr go out
// from now. The socket itself listens on every address, so it can't say.
// Nothing is sent.
func routeTo(addr *net.UDPAddr, port int) net.Addr {
	out := &net.UDPAddr{Port: port}
	c, err := (&net.Dialer{}).DialContext(context.Background(), "udp", addr.String())
	if err != nil {
		return out
	}
	defer func() { _ = c.Close() }()
	if a, ok := c.LocalAddr().(*net.UDPAddr); ok {
		out.IP, out.Zone = a.IP, a.Zone
	}
	return out
}

// HostOfAddr is the IP address in a, of a TCP or a UDP connection.
func HostOfAddr(a net.Addr) (netip.Addr, bool) {
	var ip net.IP
	switch a := a.(type) {
	case *net.TCPAddr:
		ip = a.IP
	case *net.UDPAddr:
		ip = a.IP
	}
	out, ok := netip.AddrFromSlice(ip)
	return out.Unmap(), ok
}
