//go:build !js

package relay

import (
	"context"
	"crypto/ed25519"
	"io"
	"net"
	"net/netip"
	"slices"
	"sync/atomic"
	"time"

	"github.com/quic-go/quic-go"

	"github.com/marrasen/kakel/network"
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

// cameFromAway reports whether a connection from a came in from outside: a is
// an address out on the internet, and not on a network of this computer's own. A
// test sets another.
var cameFromAway = func(a netip.Addr) bool { return fromAway(a) && !onOwnLinks(a) }

// AwayIn is a kakel or a phone that came in from out on the internet: its ID,
// a kakel's device ID or a phone's, when, and from where.
type AwayIn struct {
	ID   string
	At   time.Time
	From netip.Addr
	// By is the address that it called, as it says itself, for a kakel that does
	// (LastFromAwayBy).
	By netip.Addr
	// nth counts those that came in: the clock may say the same of two.
	nth uint64
}

// V6 reports whether it came in over IPv6, which the router lets in with no port
// forward: it says nothing of the forward, and a kakel on a network with IPv4
// alone may still not get in.
func (in AwayIn) V6() bool { return in.From.Is6() }

// sawFrom notes a QUIC connection let in from a, by the kakel with the device
// key key: past the door key and the client certificate. Only UDP counts: a TCP
// connection proves nothing of the forwarded UDP port, and anybody may open
// one. It returns the visit, nil for one that isn't from outside.
func (s *NetworkServer) sawFrom(a net.Addr, key ed25519.PublicKey) *AwayIn {
	id := ""
	if len(key) == ed25519.PublicKeySize {
		id = network.DeviceID(key)
	}
	return s.saw(addrOf(a), id)
}

// sawFromAt notes the WireGuard handshake of the phone with the ID phone from
// at, as host:port.
func (s *NetworkServer) sawFromAt(at, phone string) {
	if ap, err := netip.ParseAddrPort(at); err == nil {
		s.saw(ap.Addr(), phone)
	}
}

// saw notes that the kakel or phone id came in from a, if that is outside: nil when
// it isn't.
func (s *NetworkServer) saw(a netip.Addr, id string) *AwayIn {
	a = a.Unmap().WithZone("")
	if !a.IsValid() || !cameFromAway(a) || s.homeOwn(a) {
		return nil
	}
	in := &AwayIn{ID: id, At: time.Now(), From: a, nth: s.awayCount.Add(1)}
	if in.V6() {
		s.fromAway6.Store(in)
	} else {
		s.fromAway4.Store(in)
	}
	return in
}

// awayEvery is how often the address of a kakel's connection is looked at,
// where the server's own awayEvery, which tests set, is 0.
const awayEvery = 5 * time.Second

// watchMoves notes a visit each time the kakel with key comes from another
// address on its connection, as remote gives it, until done: QUIC moves the
// connection with a laptop that goes from home to a phone's hotspot, and it isn't
// made anew, but it comes from outside all the same (#475).
func (s *NetworkServer) watchMoves(remote func() net.Addr, key ed25519.PublicKey, done <-chan struct{}) {
	was := addrOf(remote())
	every := s.awayEvery
	if every <= 0 {
		every = awayEvery
	}
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		select {
		case <-done:
			return
		case <-t.C:
		}
		a := remote()
		if now := addrOf(a); now == was || !now.IsValid() {
			continue
		} else {
			was = now
		}
		if in := s.sawFrom(a, key); in != nil {
			s.logf("hub: a kakel's connection moved to an address out on the internet")
		}
	}
}

// The hub sees where a kakel comes from, and not which of home's addresses it
// called: the router writes the hub's own in its place. So the kakel says it, on a
// QUIC stream of one way, as it has connected. An older hub takes no such stream,
// and of an older kakel, or a phone, the address isn't known.

const (
	// mostCalled is the longest address a kakel may say.
	mostCalled = 64
	// calledWithin is how long the hub waits for it.
	calledWithin = 10 * time.Second
)

// sayCalled tells the hub at the other end of c that it was called at to.
func sayCalled(c *quic.Conn, to *net.UDPAddr) {
	st, err := c.OpenUniStream()
	if err != nil {
		return
	}
	_, _ = io.WriteString(st, to.AddrPort().Addr().Unmap().WithZone("").String())
	_ = st.Close()
}

// hearCalled notes which address the kakel of the visit in called, as it says on c.
func (s *NetworkServer) hearCalled(c *quic.Conn, in *AwayIn) {
	ctx, stop := context.WithTimeout(c.Context(), calledWithin)
	defer stop()
	st, err := c.AcceptUniStream(ctx)
	if err != nil {
		return
	}
	_ = st.SetReadDeadline(time.Now().Add(calledWithin))
	b, err := io.ReadAll(io.LimitReader(st, mostCalled+1))
	if err != nil || len(b) > mostCalled {
		st.CancelRead(hubDone)
		return
	}
	if by, err := netip.ParseAddr(string(b)); err == nil && in != nil && !in.V6() {
		said := *in
		said.By = by.Unmap().WithZone("")
		s.fromAwayBy.Store(&said)
	}
}

// LastFromAwayBy is the kakel that came in last from out on the internet over IPv4
// and said which address it called (By), and false while none has.
func (s *NetworkServer) LastFromAwayBy() (AwayIn, bool) {
	in := s.from(&s.fromAwayBy)
	if in == nil {
		return AwayIn{}, false
	}
	return *in, true
}

// SetHomeAddrs gives the addresses that home is known to have on the internet
// now, besides those among the hub's names (SetHubHosts).
func (s *NetworkServer) SetHomeAddrs(at []netip.Addr) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.homeAddrs = slices.Clone(at)
}

// homeOwn reports whether a is home's own address on the internet, as far as that
// is known. Some routers send a connection from home to that address back in with
// it as the sender: it came from inside.
func (s *NetworkServer) homeOwn(a netip.Addr) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	is := func(h netip.Addr) bool { return h.Unmap().WithZone("") == a }
	return slices.ContainsFunc(s.homeAddrs, is) || slices.ContainsFunc(s.hubHosts, func(h string) bool {
		at, err := netip.ParseAddr(h)
		return err == nil && is(at)
	})
}

// from is what p holds, nil also for one from an address known by now to be
// home's own.
func (s *NetworkServer) from(p *atomic.Pointer[AwayIn]) *AwayIn {
	in := p.Load()
	if in == nil || s.homeOwn(in.From) {
		return nil
	}
	return in
}

// LastFromAway is the kakel or phone that came in last from an address out on
// the internet, over IPv4 or IPv6, and false while none has since the hub
// started.
func (s *NetworkServer) LastFromAway() (AwayIn, bool) {
	four, six := s.from(&s.fromAway4), s.from(&s.fromAway6)
	if four == nil || six != nil && six.nth > four.nth {
		four = six
	}
	if four == nil {
		return AwayIn{}, false
	}
	return *four, true
}

// ReachedFromAway reports whether any has over IPv4, which shows that the router
// forwards the hub's port.
func (s *NetworkServer) ReachedFromAway() bool { return s.from(&s.fromAway4) != nil }

// HubAway is what the kakels of the network are told of who came in to the hub from
// outside: as the hub's own Network page has it.
type HubAway struct {
	// By is which kakel or phone came in last, by its ID, "" when that isn't
	// known, or isn't for the kakel told to know. Its address is never said.
	By string `json:"by,omitempty"`
	// At is when, in Unix seconds.
	At int64 `json:"at"`
	// V6 says that nobody has come in but over IPv6, which says nothing of the port
	// forward.
	V6 bool `json:"v6,omitzero"`
}

// SayAway has the network's kakels told who came in from outside last, those online
// now and each that comes. The page shows the minute, so one that comes again within
// it is told of no more.
func (s *NetworkServer) SayAway(w HubAway) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if was := s.awaySaid; was != nil && was.By == w.By && was.V6 == w.V6 && was.At/60 == w.At/60 {
		return
	}
	s.awaySaid = &w
	for id, ctl := range s.controls {
		s.sendLocked(ctl, NetEvent{Event: EventAway, Away: s.awayForLocked(id)})
	}
}

// awayForLocked is awaySaid as the kakel id may know it. Every kakel sees which others
// are online. How the phones stand is for laptops and desktops alone (EventPhones), and
// one that the roster no longer lists is nobody's to hear of.
func (s *NetworkServer) awayForLocked(id string) *HubAway {
	w := *s.awaySaid
	r := s.rosters.newest()
	known := r != nil && (slices.ContainsFunc(r.Devices, func(d network.Device) bool { return d.ID == w.By }) ||
		s.adminLocked(id) && slices.ContainsFunc(r.Phones, func(p network.Phone) bool { return p.ID == w.By }))
	if !known {
		w.By = ""
	}
	return &w
}
