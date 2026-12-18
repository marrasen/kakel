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

// sawFrom notes a connection let in from a.
func (s *NetworkServer) sawFrom(a net.Addr) {
	if at := addrOf(a); fromAway(at) {
		s.fromAway.Store(true)
	}
}

// sawFromAt notes a phone's handshake from at, as host:port.
func (s *NetworkServer) sawFromAt(at string) {
	if ap, err := netip.ParseAddrPort(at); err == nil && fromAway(ap.Addr()) {
		s.fromAway.Store(true)
	}
}

// ReachedFromAway reports whether a kakel or a phone has come in from an
// address out on the internet since the hub started: then the router
// forwards its port.
func (s *NetworkServer) ReachedFromAway() bool { return s.fromAway.Load() }
