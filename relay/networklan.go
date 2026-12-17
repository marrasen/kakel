package relay

import (
	"net"
	"net/netip"
	"slices"
)

// The relay's LAN addresses. A kakel marks a network home when it
// reaches the relay there at a private address (see app/netlan.go). A
// relay the roster names by a public name, as USAGE.md has the user set
// it up, is reached at a public address even from inside the house, so
// the relay says on each control socket where it listens on its own
// LANs too: a kakel that reaches it at one of those, with the pin
// checked, is on the relay's LAN.

// interfaceAddrs are this computer's addresses. A test sets others.
var interfaceAddrs = net.InterfaceAddrs

// lanPrivate reports whether a is an address a kakel may reach the relay
// at on a LAN: private (RFC 1918, or an IPv6 ULA), and not loopback or
// link-local.
func lanPrivate(a netip.Addr) bool {
	return a.IsValid() && a.IsPrivate() && !a.IsLoopback() && !a.IsLinkLocalUnicast()
}

// lanAddrs are where a relay listening at bound answers on its LANs, as
// host:port: the private address it is bound to, or each private
// address of this computer when it listens on all of them. None for one
// bound to a public or loopback address.
func lanAddrs(bound net.Addr) []string {
	var port uint16
	var ip net.IP
	switch t := bound.(type) {
	case *net.TCPAddr:
		port, ip = uint16(t.Port), t.IP
	case *net.UDPAddr:
		port, ip = uint16(t.Port), t.IP
	}
	if port == 0 {
		return nil
	}
	at, _ := netip.AddrFromSlice(ip)
	at = at.Unmap()
	if at.IsValid() && !at.IsUnspecified() {
		if lanPrivate(at) {
			return []string{netip.AddrPortFrom(at, port).String()}
		}
		return nil
	}
	addrs, err := interfaceAddrs()
	if err != nil {
		return nil
	}
	var out []string
	for _, a := range addrs {
		n, ok := a.(*net.IPNet)
		if !ok {
			continue
		}
		ip, ok := netip.AddrFromSlice(n.IP)
		if !ok {
			continue
		}
		ip = ip.Unmap()
		// One bound to 0.0.0.0 alone takes no IPv6.
		if !lanPrivate(ip) || (at.Is4() && !ip.Is4()) {
			continue
		}
		out = append(out, netip.AddrPortFrom(ip, port).String())
	}
	slices.Sort(out)
	return slices.Compact(out)
}
