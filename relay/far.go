//go:build !js

package relay

import (
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"slices"
	"strings"
)

// Where a caller is.
//
// The relay tells a host the address of each stranger it brings a stream
// for, and the host counts sign-ins by that address: one stranger
// guessing is slowed down, and a group joining at once is not. So the
// address has to be the stranger's own. Behind a proxy, the connection
// comes from the proxy, which says whom it came from in
// X-Forwarded-For, or X-Real-IP. Only a proxy the relay trusts is
// believed, and only for what it added: anybody else can send those
// headers with whatever they like in them. When the address cannot be
// told, it is "", and never the proxy's own or the relay's: that one
// address would be every stranger's, and they would all be counted as
// one.

// onThisMachine are the proxies a relay trusts when nobody says: those
// on this machine, as Caddy on the relay's own machine is.
var onThisMachine = []netip.Prefix{netip.MustParsePrefix("127.0.0.0/8"), netip.MustParsePrefix("::1/128")}

// ParseProxies reads the proxies a relay is to trust, as -trust-proxy
// takes them: addresses and networks, as 10.0.0.2 or 10.0.0.0/8, with
// commas between, or "none".
func ParseProxies(s string) ([]netip.Prefix, error) {
	s = strings.TrimSpace(s)
	if strings.EqualFold(s, "none") {
		return []netip.Prefix{}, nil
	}
	var all []netip.Prefix
	for part := range strings.SplitSeq(s, ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		if p, err := netip.ParsePrefix(part); err == nil {
			all = append(all, p.Masked())
			continue
		}
		a, err := netip.ParseAddr(part)
		if err != nil {
			return nil, fmt.Errorf("%q is not an address or a network, as 10.0.0.2 or 10.0.0.0/8", part)
		}
		a = a.Unmap().WithZone("")
		all = append(all, netip.PrefixFrom(a, a.BitLen()))
	}
	if len(all) == 0 {
		return nil, errors.New("name the proxies to trust, or say none")
	}
	return all, nil
}

// SetProxies has the relay believe what the proxies at these addresses
// say of whom a request came from: none for an empty list. A relay not
// told trusts those on this machine.
func (s *Server) SetProxies(p []netip.Prefix) {
	p = slices.Clone(p)
	s.proxies.Store(&p)
}

// trusts reports whether a is a proxy the relay believes.
func (s *Server) trusts(a netip.Addr) bool {
	a = a.Unmap().WithZone("")
	for _, p := range *s.proxies.Load() {
		if p.Contains(a) {
			return true
		}
	}
	return false
}

// peerOf is the address that connected, and whether it could be read.
func peerOf(r *http.Request) (netip.Addr, bool) {
	ap, err := netip.ParseAddrPort(r.RemoteAddr)
	if err != nil {
		return netip.Addr{}, false
	}
	return ap.Addr().Unmap().WithZone(""), true
}

// clientAddr is where a request came from, as an address alone: the one
// that connected, or for a proxy the relay trusts, whom that proxy says
// it came from. It is "" when that cannot be told.
func (s *Server) clientAddr(r *http.Request) string {
	peer, ok := peerOf(r)
	if !ok {
		return ""
	}
	if !s.trusts(peer) {
		return peer.String()
	}
	if a, ok := s.forwardedFor(r); ok {
		return a.String()
	}
	return ""
}

// forwardedFor is whom a trusted proxy says a request came from. Each
// proxy adds the address it was connected from to the end of
// X-Forwarded-For, so the list is read from the end: past the proxies
// the relay trusts, to the first address that is not one. That one was
// added by a trusted proxy, and is the caller. Anything before it is
// whatever the caller sent. A proxy that sends no X-Forwarded-For may
// send X-Real-IP instead.
func (s *Server) forwardedFor(r *http.Request) (netip.Addr, bool) {
	var hops []string
	for _, v := range r.Header.Values("X-Forwarded-For") {
		for hop := range strings.SplitSeq(v, ",") {
			hops = append(hops, strings.TrimSpace(hop))
		}
	}
	if len(hops) == 0 {
		real := r.Header.Values("X-Real-IP")
		if len(real) == 0 {
			return netip.Addr{}, false
		}
		return hopAddr(real[len(real)-1])
	}
	var a netip.Addr
	for i := len(hops) - 1; i >= 0; i-- {
		var ok bool
		if a, ok = hopAddr(hops[i]); !ok {
			// Nothing after it can be told apart from what a caller made
			// up.
			return netip.Addr{}, false
		}
		if !s.trusts(a) {
			return a, true
		}
	}
	// Every one a trusted proxy's: the caller is on one of their
	// machines, and the first is its own address.
	return a, true
}

// hopAddr reads one address of X-Forwarded-For: as it is, with a port,
// or in brackets.
func hopAddr(s string) (netip.Addr, bool) {
	s = strings.TrimSpace(s)
	if a, err := netip.ParseAddr(s); err == nil {
		return a.Unmap().WithZone(""), true
	}
	if ap, err := netip.ParseAddrPort(s); err == nil {
		return ap.Addr().Unmap().WithZone(""), true
	}
	if a, err := netip.ParseAddr(strings.TrimSuffix(strings.TrimPrefix(s, "["), "]")); err == nil {
		return a.Unmap().WithZone(""), true
	}
	return netip.Addr{}, false
}

// askedHost is the host a request was sent to: what a proxy the relay
// trusts says was asked for in X-Forwarded-Host, which no page can set,
// and the request's own Host otherwise.
func (s *Server) askedHost(r *http.Request) string {
	if peer, ok := peerOf(r); ok && s.trusts(peer) {
		all := r.Header.Values("X-Forwarded-Host")
		if len(all) > 0 {
			parts := strings.Split(all[len(all)-1], ",")
			if last := strings.TrimSpace(parts[len(parts)-1]); last != "" {
				return last
			}
		}
	}
	return r.Host
}

// shownAddr is an address as a log says it.
func shownAddr(addr string) string {
	if addr == "" {
		return "an address not told"
	}
	return addr
}

// farAddr is the other end of a stream a relay brought: as it is shown,
// and the address of the machine there, or "" when the relay could not
// tell it.
type farAddr struct {
	shown, host string
}

func (farAddr) Network() string  { return "relay" }
func (a farAddr) String() string { return a.shown }

// FarHost is the address of the machine at the far end, for whatever
// counts callers by where they are: serve's limits on sign-ins by a
// code. It is "" when the relay could not tell it, and is never the
// relay's own then.
func (a farAddr) FarHost() string { return a.host }

// farFrom is the far end a knock names, through the relay at relay.
func farFrom(from, relay string) farAddr {
	a, err := netip.ParseAddr(from)
	if err != nil {
		// Not an address: a relay too old to tell, or one gone wrong.
		return farAddr{shown: "somewhere through " + relay}
	}
	a = a.Unmap().WithZone("")
	return farAddr{shown: a.String() + " through " + relay, host: a.String()}
}

var _ net.Addr = farAddr{}
