//go:build !js && !windows

package relay

import (
	"net"
	"net/netip"
	"syscall"

	"golang.org/x/net/ipv4"
	"golang.org/x/net/ipv6"
)

// alone is nothing here: a port in use is already refused.
func alone(_, _ string, _ syscall.RawConn) error { return nil }

// askOwnAddr has the system say, with each datagram c gets, which address
// of this computer it was sent to.
func askOwnAddr(c *net.UDPConn, is4 bool) error {
	if is4 {
		return ipv4.NewPacketConn(c).SetControlMessage(ipv4.FlagDst|ipv4.FlagInterface, true)
	}
	return ipv6.NewPacketConn(c).SetControlMessage(ipv6.FlagDst|ipv6.FlagInterface, true)
}

// ownAddr is that address, and its network card.
func ownAddr(said []byte, is4 bool) (netip.Addr, int) {
	var (
		ip  net.IP
		dev int
	)
	if is4 {
		var cm ipv4.ControlMessage
		if cm.Parse(said) != nil {
			return netip.Addr{}, 0
		}
		ip, dev = cm.Dst, cm.IfIndex
	} else {
		var cm ipv6.ControlMessage
		if cm.Parse(said) != nil {
			return netip.Addr{}, 0
		}
		ip, dev = cm.Dst, cm.IfIndex
	}
	a, _ := netip.AddrFromSlice(ip)
	return a.Unmap(), dev
}

// fromOwnAddr tells the system to send from a.
func fromOwnAddr(a netip.Addr, dev int) []byte {
	if !a.IsLinkLocalUnicast() {
		dev = 0
	}
	if a.Is4() {
		return (&ipv4.ControlMessage{Src: a.AsSlice(), IfIndex: dev}).Marshal()
	}
	return (&ipv6.ControlMessage{Src: a.AsSlice(), IfIndex: dev}).Marshal()
}
