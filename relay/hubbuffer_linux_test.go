package relay

import (
	"net"
	"net/netip"
	"syscall"
	"testing"

	"golang.zx2c4.com/wireguard/conn"
)

// A hub on one named address has the large buffers one on every address
// has. WireGuard alone has the system's.
func TestHubOnOneAddressHasLargeBuffers(t *testing.T) {
	sizes := func(c *net.UDPConn) (got [2]int) {
		t.Helper()
		raw, err := c.SyscallConn()
		if err != nil {
			t.Fatal(err)
		}
		err = raw.Control(func(fd uintptr) {
			for i, opt := range []int{syscall.SO_RCVBUF, syscall.SO_SNDBUF} {
				got[i], _ = syscall.GetsockoptInt(int(fd), syscall.SOL_SOCKET, opt)
			}
		})
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	open := func() *net.UDPConn {
		t.Helper()
		c, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = c.Close() })
		return c
	}
	plain, large := open(), open()
	_ = large.SetReadBuffer(hubBuffer)
	_ = large.SetWriteBuffer(hubBuffer)
	if sizes(plain) == sizes(large) {
		t.Skipf("this system gives no socket more than %v bytes", sizes(plain))
	}
	for quic, want := range map[bool][2]int{false: sizes(plain), true: sizes(large)} {
		b := &hostBind{host: netip.MustParseAddr("127.0.0.1"), quic: quic}
		if _, _, err := b.Open(0); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = b.Close() })
		if got := sizes(b.c); got != want {
			t.Errorf("with QUIC %v the buffers are %v, not %v", quic, got, want)
		}
	}
	// And the hub asks for them.
	var bind conn.Bind
	wrapBind = func(b conn.Bind) conn.Bind { bind = b; return b }
	defer func() { wrapBind = nil }()
	newHubNet(t)
	if b, ok := bind.(*hostBind); !ok || !b.quic {
		t.Errorf("a hub on one address has the socket %+v", bind)
	}
}
