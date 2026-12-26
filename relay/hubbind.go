//go:build !js

package relay

import (
	"context"
	"errors"
	"net"
	"net/netip"
	"strconv"
	"sync"
	"syscall"

	"golang.zx2c4.com/wireguard/conn"
)

// everyBind is a hub's UDP socket on every address of this computer, IPv4
// and IPv6, on one port. It answers from the address the other end called,
// as a computer on two networks has to: the other's router lets nothing
// else in.
//
// wireguard-go's own bind means to do that, but doesn't: on Linux it loses
// the address when the system hands it several datagrams in one
// (splitCoalescedMessages), and on Windows it never asks for it.
type everyBind struct {
	mu     sync.Mutex
	v4, v6 *net.UDPConn
}

// mostControl is how many bytes the system's word on a datagram's own
// address takes.
const mostControl = 128

// everyEndpoint is where a datagram came from, and the address of this
// computer it was sent to.
type everyEndpoint struct {
	to netip.AddrPort
	// from is invalid when it isn't known, and the system picks one. zone
	// is its network card, for an address that is only good on one.
	from netip.Addr
	zone int
}

func (b *everyBind) Open(port uint16) ([]conn.ReceiveFunc, uint16, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.v4 != nil || b.v6 != nil {
		return nil, 0, conn.ErrBindAlreadyOpen
	}
	for try := 0; ; try++ {
		v4, v6, got, err := openBoth(port)
		if err != nil {
			// Any port will do, and the one IPv4 got is taken for IPv6.
			if port == 0 && try < 100 && portTaken(err) {
				continue
			}
			return nil, 0, err
		}
		b.v4, b.v6 = v4, v6
		var fns []conn.ReceiveFunc
		for _, c := range []*net.UDPConn{v4, v6} {
			if c != nil {
				fns = append(fns, everyReceive(c, c == v4))
			}
		}
		return fns, got, nil
	}
}

// PortTaken reports whether err says the port asked for is in use, by
// another program or another user's.
func PortTaken(err error) bool { return portTaken(err) }

// portTaken reports whether err says another program has the port. Windows
// has numbers of its own for it (WSAEADDRINUSE, WSAEACCES).
func portTaken(err error) bool {
	// WSAEACCES (10013) is Windows' word when a socket that has the port
	// to itself (SO_EXCLUSIVEADDRUSE) is in the way.
	return errors.Is(err, syscall.EADDRINUSE) || errors.Is(err, syscall.Errno(10048)) || errors.Is(err, syscall.Errno(10013))
}

// HubPortFree says why a hub can't listen on UDP port now, nil when it
// can (PortTaken tells a port in use).
func HubPortFree(port int) error {
	v4, v6, _, err := openBoth(uint16(port))
	for _, c := range []*net.UDPConn{v4, v6} {
		if c != nil {
			_ = c.Close()
		}
	}
	return err
}

// openBoth opens port for IPv4 and for IPv6. A computer without one of them
// goes without it.
func openBoth(port uint16) (v4, v6 *net.UDPConn, got uint16, err error) {
	open := func(family string, port uint16) (*net.UDPConn, error) {
		lc := net.ListenConfig{Control: alone}
		pc, err := lc.ListenPacket(context.Background(), family, ":"+strconv.Itoa(int(port)))
		if err != nil {
			return nil, err
		}
		c := pc.(*net.UDPConn)
		_ = c.SetReadBuffer(hubBuffer)
		_ = c.SetWriteBuffer(hubBuffer)
		// Without it the system picks the address to answer from.
		_ = askOwnAddr(c, family == "udp4")
		return c, nil
	}
	if port != 0 {
		// Windows lets a socket for IPv4 alone and one for IPv6 alone
		// live beside another program's socket for both, even when they
		// ask for the port to themselves: try it as one for both first.
		if err := freeForBoth(port); err != nil && portTaken(err) {
			return nil, nil, 0, err
		}
	}
	got = port
	v4, err4 := open("udp4", port)
	if err4 == nil {
		got = uint16(v4.LocalAddr().(*net.UDPAddr).Port)
	} else if portTaken(err4) {
		return nil, nil, 0, err4
	}
	v6, err6 := open("udp6", got)
	switch {
	case err6 == nil:
		return v4, v6, uint16(v6.LocalAddr().(*net.UDPAddr).Port), nil
	case err4 != nil:
		return nil, nil, 0, err4
	case portTaken(err6):
		_ = v4.Close()
		return nil, nil, 0, err6
	}
	return v4, nil, got, nil
}

// freeForBoth tries port as one socket for IPv4 and IPv6 together, and
// lets it go. Elsewhere the separate sockets are refused all the same.
func freeForBoth(port uint16) error {
	lc := net.ListenConfig{Control: alone}
	c, err := lc.ListenPacket(context.Background(), "udp", ":"+strconv.Itoa(int(port)))
	if err != nil {
		return err
	}
	return c.Close()
}

func everyReceive(c *net.UDPConn, is4 bool) conn.ReceiveFunc {
	oob := make([]byte, mostControl)
	return func(packets [][]byte, sizes []int, eps []conn.Endpoint) (int, error) {
		n, oobn, _, from, err := c.ReadMsgUDPAddrPort(packets[0], oob)
		if err != nil {
			return 0, err
		}
		ep := &everyEndpoint{to: netip.AddrPortFrom(from.Addr().Unmap(), from.Port())}
		ep.from, ep.zone = ownAddr(oob[:oobn], is4)
		sizes[0], eps[0] = n, ep
		return 1, nil
	}
}

func (b *everyBind) Close() error {
	b.mu.Lock()
	defer b.mu.Unlock()
	var errs []error
	for _, c := range []*net.UDPConn{b.v4, b.v6} {
		if c != nil {
			errs = append(errs, c.Close())
		}
	}
	b.v4, b.v6 = nil, nil
	return errors.Join(errs...)
}

func (b *everyBind) SetMark(uint32) error { return nil }

func (b *everyBind) Send(bufs [][]byte, ep conn.Endpoint) error {
	e, ok := ep.(*everyEndpoint)
	if !ok {
		return conn.ErrWrongEndpointType
	}
	is4 := e.to.Addr().Is4()
	b.mu.Lock()
	c, open := b.v6, b.v4 != nil || b.v6 != nil
	if is4 {
		c = b.v4
	}
	b.mu.Unlock()
	if c == nil {
		if open {
			return syscall.EAFNOSUPPORT
		}
		return net.ErrClosed
	}
	var own []byte
	if e.from.IsValid() {
		own = fromOwnAddr(e.from, e.zone)
	}
	for _, p := range bufs {
		_, _, err := c.WriteMsgUDPAddrPort(p, own, e.to)
		if err != nil && own != nil {
			// The address is gone, as after this computer moved to another
			// network: let the system pick one.
			own = nil
			_, _, err = c.WriteMsgUDPAddrPort(p, nil, e.to)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

func (b *everyBind) ParseEndpoint(s string) (conn.Endpoint, error) {
	a, err := netip.ParseAddrPort(s)
	if err != nil {
		return nil, err
	}
	return &everyEndpoint{to: netip.AddrPortFrom(a.Addr().Unmap(), a.Port())}, nil
}

func (b *everyBind) BatchSize() int { return 1 }

func (e *everyEndpoint) ClearSrc()           { e.from = netip.Addr{} }
func (e *everyEndpoint) SrcToString() string { return e.from.String() }
func (e *everyEndpoint) DstToString() string { return e.to.String() }
func (e *everyEndpoint) DstToBytes() []byte {
	b, _ := e.to.MarshalBinary()
	return b
}
func (e *everyEndpoint) DstIP() netip.Addr { return e.to.Addr() }
func (e *everyEndpoint) SrcIP() netip.Addr { return e.from }
