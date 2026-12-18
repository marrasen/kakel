//go:build !js

package relay

import (
	"net"
	"net/netip"
)

// What the hub saw of the world: whether a kakel or a phone came in from
// an address out on the internet. Until one has, a hub at home can't
// know that the router forwards its port: the Network page says it
// must, not that it does.

// cgnat is the carrier's shared space, 100.64.0.0/10: a provider's own
// network, not the internet.
var cgnat = netip.MustParsePrefix("100.64.0.0/10")

// fromAway reports whether a is an address out on the internet: not
// this computer's, a home's, a link's or a carrier's own.
func fromAway(a netip.Addr) bool {
	a = a.Unmap().WithZone("")
	return a.IsValid() && a.IsGlobalUnicast() && !a.IsPrivate() && !cgnat.Contains(a)
}

// addrOf is where a, as a connection gives it, is.
func addrOf(a net.Addr) netip.Addr {
	if p := hubPeerOf(a); p != nil {
		a = p.addr
	}
	switch a := a.(type) {
	case *net.UDPAddr:
		return a.AddrPort().Addr()
	case *net.TCPAddr:
		return a.AddrPort().Addr()
	}
	if a == nil {
		return netip.Addr{}
	}
	ap, err := netip.ParseAddrPort(a.String())
	if err != nil {
		return netip.Addr{}
	}
	return ap.Addr()
}

// onOwnLinks reports whether a is on one of the networks this computer's
// own interfaces are on: a kakel of the house with a global IPv6 address
// comes in from one, and that proves nothing of the router.
func onOwnLinks(a netip.Addr) bool {
	ifcs, err := lanInterfaces()
	if err != nil {
		return false
	}
	a = a.Unmap().WithZone("")
	for _, ifc := range ifcs {
		for _, ad := range ifc.addrs {
			n, ok := ad.(*net.IPNet)
			if !ok {
				continue
			}
			ip, ok := netip.AddrFromSlice(n.IP)
			if !ok {
				continue
			}
			bits, _ := n.Mask.Size()
			if ip.Unmap().Is4() && bits > 32 {
				bits -= 96
			}
			if p, err := ip.Unmap().Prefix(bits); err == nil && p.Contains(a) {
				return true
			}
		}
	}
	return false
}

// cameFromAway reports whether a connection from a proves the router
// forwards the hub's UDP port: a is an IPv4 address out on the internet,
// and not on a network of this computer's own. IPv6 proves nothing of
// it: over IPv6 the hub is reached with no forward, and a kakel on an
// IPv4-only network still can't get in. A test sets another.
var cameFromAway = func(a netip.Addr) bool { return a.Unmap().Is4() && fromAway(a) && !onOwnLinks(a) }

// sawFrom notes a QUIC connection let in from a: past the door key and
// the client certificate. Only UDP counts: a TCP connection proves
// nothing of the forwarded UDP port, and anybody may open one.
func (s *NetworkServer) sawFrom(a net.Addr) {
	if s.fromAway.Load() {
		return
	}
	if at := addrOf(a); at.IsValid() && cameFromAway(at) {
		s.fromAway.Store(true)
	}
}

// sawFromAt notes a phone's WireGuard handshake from at, as host:port.
func (s *NetworkServer) sawFromAt(at string) {
	if s.fromAway.Load() {
		return
	}
	if ap, err := netip.ParseAddrPort(at); err == nil && cameFromAway(ap.Addr()) {
		s.fromAway.Store(true)
	}
}

// ReachedFromAway reports whether a kakel or a phone has come in from an
// address out on the internet since the hub started: then the router
// forwards its port.
func (s *NetworkServer) ReachedFromAway() bool { return s.fromAway.Load() }
