//go:build !js

package relay

import (
	"bytes"
	"context"
	"crypto/rand"
	"errors"
	"net"
	"net/netip"
	"slices"
	"sync/atomic"
	"syscall"
	"time"

	"golang.zx2c4.com/wireguard/conn"
)

// The search on the LAN: a kakel at home whose hub got another address
// there sends one tagged datagram to the whole LAN, and only its own hub
// answers (review/network-from-nothing-plan.md, "Which way first").
//
// The question is the door key's tag, a mark, a random nonce and the pin
// of the certificate looked for. The hub answers only a question tagged
// with its door key that asks for one of its own certificates, once for
// each question, with an answer shorter than the question: the tag of
// the other way, a mark and the nonce. A stranger, who can't tag, gets
// nothing; one who caught a question and sends it again gets nothing
// either. The answer only says where to try: the certificate decides, as
// QUIC's handshake checks it after.
//
// A question with a pin of zeros asks any hub with the door key: a new hub,
// whose certificate and address nobody knows yet. Who was once in the
// network can ask that too, and learns what knocking would tell.

const (
	// searchMark starts a question, and answerMark an answer. A QUIC
	// packet never starts with a 0 byte: its fixed bit is set.
	searchLen   = 4 + 16 + 32
	answerLen   = 4 + 16
	searchWait  = 800 * time.Millisecond
	mostSearchs = 16
	// mostSearches is how many questions the hub remembers having
	// answered.
	mostSearches = 4096
)

var (
	searchMark = [4]byte{0, 'k', 'h', 's'}
	answerMark = [4]byte{0, 'k', 'h', 'a'}
)

// anyHub stands for the pin in a question to any hub.
var anyHub = make([]byte, 32)

// SearchAnyHub is SearchHub for any hub with the door key door: its
// certificate is still to be looked at (PeekHubs).
func SearchAnyHub(ctx context.Context, port int, door []byte) ([]netip.AddrPort, error) {
	return SearchHub(ctx, port, door, anyHub)
}

// isSearch reports whether q, a datagram without its tag, is a question.
func isSearch(q []byte) bool { return len(q) == searchLen && [4]byte(q[:4]) == searchMark }

// answerSearch answers the question q, which came tagged as d from ep,
// when it asks for one of the hub's own certificates, once.
func (b *hubBind) answerSearch(door *hubDoor, d, q []byte, ep conn.Endpoint, h *hub) {
	if b.searches.again([hubTag]byte(d[:hubTag])) {
		return
	}
	at, err := netip.ParseAddrPort(ep.DstToString())
	if err != nil || !b.few.allow(at.Addr(), time.Now()) || !bytes.Equal(q[20:], anyHub) && !h.s.ownsPin(q[20:]) {
		return
	}
	var a [answerLen]byte
	copy(a[:4], answerMark[:])
	copy(a[4:], q[4:20])
	buf := datagrams.Get().(*[mostDatagram]byte)
	defer datagrams.Put(buf)
	_ = b.Send([][]byte{door.from.seal(buf[:], a[:])}, ep)
}

// ownsPin reports whether pin is one of the relay's certificates: its
// own, the next one, or the old one while that still answers.
func (s *NetworkServer) ownsPin(pin []byte) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	switch {
	case bytes.Equal(s.cur.pin, pin):
		return true
	case s.next != nil && bytes.Equal(s.next.pin, pin):
		return true
	case s.old != nil && time.Now().Before(s.old.until) && bytes.Equal(s.old.pin, pin):
		return true
	}
	return false
}

// ErrNoHubOnLAN is a search on the LAN that nobody answered.
var ErrNoHubOnLAN = errors.New("no hub of this network answered on this computer's networks")

// SearchHub looks for the hub whose certificate has pin on this
// computer's LANs, at port, with the door key door. It returns where it
// answered from, the first answer first, once searchWait is over or ctx
// ends; ErrNoHubOnLAN when nobody did.
func SearchHub(ctx context.Context, port int, door, pin []byte) ([]netip.AddrPort, error) {
	d, err := newHubDoor(door)
	if err != nil {
		return nil, err
	}
	at := searchTargets
	if f := searchIs.Load(); f != nil {
		at = *f
	}
	targets := at(uint16(port))
	if len(targets) == 0 {
		return nil, ErrNoHubOnLAN
	}
	var q [searchLen]byte
	copy(q[:4], searchMark[:])
	_, _ = rand.Read(q[4:20])
	copy(q[20:], pin)
	var buf [mostDatagram]byte
	out := d.to.seal(buf[:], q[:])
	var found []netip.AddrPort
	var socks []*net.UDPConn
	for _, family := range []string{"udp4", "udp6"} {
		lc := net.ListenConfig{Control: canBroadcast}
		pc, err := lc.ListenPacket(ctx, family, "")
		if err != nil {
			continue
		}
		c := pc.(*net.UDPConn)
		socks = append(socks, c)
		for _, t := range targets {
			if t.Addr().Is4() == (family == "udp4") {
				_, _ = c.WriteToUDPAddrPort(out, t)
			}
		}
	}
	defer func() {
		for _, c := range socks {
			_ = c.Close()
		}
	}()
	until := time.Now().Add(searchWait)
	if dl, ok := ctx.Deadline(); ok && dl.Before(until) {
		until = dl
	}
	got := make(chan netip.AddrPort, mostSearchs)
	for _, c := range socks {
		_ = c.SetReadDeadline(until)
		go func() {
			var in [mostDatagram]byte
			for {
				n, from, err := c.ReadFromUDPAddrPort(in[:])
				if err != nil {
					return
				}
				a, ok := d.from.open(in[:n])
				if !ok || len(a) != answerLen || [4]byte(a[:4]) != answerMark || !bytes.Equal(a[4:], q[4:20]) {
					continue
				}
				select {
				case got <- netip.AddrPortFrom(from.Addr().Unmap(), from.Port()):
				default:
				}
			}
		}()
	}
	wait := time.NewTimer(time.Until(until))
	defer wait.Stop()
	for {
		select {
		case a := <-got:
			if !slices.Contains(found, a) {
				found = append(found, a)
			}
		case <-wait.C:
			if len(found) == 0 {
				return nil, ErrNoHubOnLAN
			}
			return found, nil
		case <-ctx.Done():
			if len(found) > 0 {
				return found, nil
			}
			return nil, ctx.Err()
		}
	}
}

// SetSearch has every search on the LAN ask at f, for the tests, as nobody
// hears a broadcast on loopback. It returns what undoes it.
func SetSearch(f func(port uint16) []netip.AddrPort) (undo func()) {
	searchIs.Store(&f)
	return func() { searchIs.Store(nil) }
}

var searchIs atomic.Pointer[func(port uint16) []netip.AddrPort]

// searchTargets are where a question goes: the broadcast address of
// each private IPv4 network this computer is on, and IPv6's all-nodes
// address on each interface with a private or link-local IPv6 address. A
// variable, so a test can ask its own hubs on loopback.
var searchTargets = func(port uint16) []netip.AddrPort {
	ifs, err := net.Interfaces()
	if err != nil {
		return nil
	}
	var out []netip.AddrPort
	for _, ifc := range ifs {
		if ifc.Flags&net.FlagUp == 0 || ifc.Flags&net.FlagLoopback != 0 {
			continue
		}
		addrs, err := ifc.Addrs()
		if err != nil {
			continue
		}
		six := false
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
			switch {
			case ip.Is4() && lanPrivate(ip) && ifc.Flags&net.FlagBroadcast != 0:
				mask := net.IP(n.Mask).To4()
				v4 := ip.As4()
				if mask == nil {
					continue
				}
				for i := range v4 {
					v4[i] |= ^mask[i]
				}
				t := netip.AddrPortFrom(netip.AddrFrom4(v4), port)
				if !slices.Contains(out, t) {
					out = append(out, t)
				}
			case ip.Is6() && (ip.IsLinkLocalUnicast() || lanPrivate(ip)) && ifc.Flags&net.FlagMulticast != 0:
				six = true
			}
		}
		if six {
			out = append(out, netip.AddrPortFrom(netip.MustParseAddr("ff02::1").WithZone(ifc.Name), port))
		}
	}
	if len(out) > mostSearchs {
		out = out[:mostSearchs]
	}
	return out
}

// canBroadcast lets a socket send to a broadcast address.
func canBroadcast(_, _ string, c syscall.RawConn) error {
	var serr error
	err := c.Control(func(fd uintptr) { serr = setBroadcast(fd) })
	if err != nil {
		return err
	}
	return serr
}
