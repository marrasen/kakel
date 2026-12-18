package relay

import (
	"net"
	"net/netip"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

// alone has the hub's socket take its port to itself
// (SO_EXCLUSIVEADDRUSE). Without it Windows lets another program's socket
// on the same port live beside it, and even take its datagrams: a port in
// use would not be said, and another program could listen in.
func alone(_, _ string, c syscall.RawConn) error {
	var serr error
	if err := c.Control(func(fd uintptr) {
		serr = windows.SetsockoptInt(windows.Handle(fd), windows.SOL_SOCKET, ^windows.SO_REUSEADDR, 1)
	}); err != nil {
		return err
	}
	return serr
}

// askOwnAddr has the system say, with each datagram c gets, which address
// of this computer it was sent to.
func askOwnAddr(c *net.UDPConn, is4 bool) error {
	raw, err := c.SyscallConn()
	if err != nil {
		return err
	}
	level, opt := windows.IPPROTO_IPV6, windows.IPV6_PKTINFO
	if is4 {
		level, opt = windows.IPPROTO_IP, windows.IP_PKTINFO
	}
	var serr error
	if err := raw.Control(func(fd uintptr) { serr = windows.SetsockoptInt(windows.Handle(fd), level, opt, 1) }); err != nil {
		return err
	}
	return serr
}

// controlHead is how long the head of a control message is (WSACMSGHDR):
// what follows starts at a multiple of 8.
const controlHead = (unsafe.Sizeof(windows.WSACMSGHDR{}) + 7) &^ 7

// ownAddr is that address, and its network card. It is the one thing asked
// for, so it comes first.
func ownAddr(said []byte, is4 bool) (netip.Addr, int) {
	if uintptr(len(said)) < controlHead {
		return netip.Addr{}, 0
	}
	h := (*windows.WSACMSGHDR)(unsafe.Pointer(&said[0]))
	data := said[controlHead:]
	switch {
	case is4 && h.Level == windows.IPPROTO_IP && h.Type == windows.IP_PKTINFO && len(data) >= int(unsafe.Sizeof(windows.IN_PKTINFO{})):
		p := (*windows.IN_PKTINFO)(unsafe.Pointer(&data[0]))
		return netip.AddrFrom4(p.Addr), int(p.Ifindex)
	case !is4 && h.Level == windows.IPPROTO_IPV6 && h.Type == windows.IPV6_PKTINFO && len(data) >= int(unsafe.Sizeof(windows.IN6_PKTINFO{})):
		p := (*windows.IN6_PKTINFO)(unsafe.Pointer(&data[0]))
		return netip.AddrFrom16(p.Addr).Unmap(), int(p.Ifindex)
	}
	return netip.Addr{}, 0
}

// fromOwnAddr tells the system to send from a.
func fromOwnAddr(a netip.Addr, dev int) []byte {
	size := unsafe.Sizeof(windows.IN6_PKTINFO{})
	if a.Is4() {
		size = unsafe.Sizeof(windows.IN_PKTINFO{})
	}
	b := make([]byte, controlHead+(size+7)&^7)
	h := (*windows.WSACMSGHDR)(unsafe.Pointer(&b[0]))
	h.Len = controlHead + size
	if a.Is4() {
		h.Level, h.Type = windows.IPPROTO_IP, windows.IP_PKTINFO
		p := (*windows.IN_PKTINFO)(unsafe.Pointer(&b[controlHead]))
		p.Addr, p.Ifindex = a.As4(), uint32(dev)
	} else {
		h.Level, h.Type = windows.IPPROTO_IPV6, windows.IPV6_PKTINFO
		p := (*windows.IN6_PKTINFO)(unsafe.Pointer(&b[controlHead]))
		p.Addr, p.Ifindex = a.As16(), uint32(dev)
	}
	return b
}
