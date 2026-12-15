//go:build !js

package relay

import (
	"context"
	"errors"
	"net"
	"net/netip"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"golang.org/x/net/dns/dnsmessage"

	"github.com/marrasen/kakel/network"
)

// Names for phones (review/phones-plan.md, "What the phone sees"): with
// the roster's PhoneNames on, the relay answers DNS at 10.98.99.1:53 in
// the tunnel. A name of the address map gets its address, start.kakel
// the start page's; any other .kakel name is not found; AAAA for a
// .kakel name is an empty answer. Every other name is looked up with the
// relay host's own resolver. With PhoneNames off, nothing listens there.
//
// The answers never set the truncated bit: DNS over TCP to .1:53 is
// reset, so a phone told to ask again over TCP would get nothing. Each
// fits the size the query allows, at most 1232 bytes, with records left
// out until it does. The log counts queries; it never names one.

// startName is the start page's name, with names on.
const startName = "start.kakel."

const (
	// dnsMapTTL is how long a phone may keep a name of the map, in
	// seconds: a change to the map reaches it soon.
	dnsMapTTL = 30
	// dnsForwardTTL is how long a phone may keep a name looked up for
	// it. net.Resolver doesn't say the record's own.
	dnsForwardTTL = 60
	// dnsPlainMax is the largest answer to a query without EDNS (RFC
	// 1035).
	dnsPlainMax = 512
	// dnsCountEvery is how often the log counts the queries answered.
	dnsCountEvery = 10 * time.Minute
)

// wgTunnel holds every address of the tunnel: the phones', the
// services' and the test peers' ranges, and the spare /24 beside them.
// No outside name may point into it: a page on the internet could
// otherwise have the phone's browser read a service here as its own (DNS
// rebinding).
var wgTunnel = netip.MustParsePrefix("10.98.96.0/22")

// wgResolve looks up a name the map doesn't hold, with the relay host's
// own resolver. host ends in a dot: without it, the resolver would try
// the host's own search domains too, and tell them what phones look up.
// Tests replace it.
var wgResolve = func(ctx context.Context, host string) ([]netip.Addr, error) {
	return net.DefaultResolver.LookupNetIP(ctx, "ip", host)
}

// dnsCounts counts what the name server answered, for the log.
type dnsCounts struct {
	mapped, forwarded, notFound, failed, dropped atomic.Int64
}

// dnsForwards counts the names being looked up outside the map now, by
// phone and in all.
type dnsForwards struct {
	mu  sync.Mutex
	all int
	by  map[netip.Addr]int
}

// take takes a place for a lookup by from, false when from or all phones
// together have as many as they may. Each one taken is given back.
func (f *dnsForwards) take(from netip.Addr) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.all >= wgDNSForwards || f.by[from] >= wgDNSForwardsPerPhone {
		return false
	}
	if f.by == nil {
		f.by = map[netip.Addr]int{}
	}
	f.all++
	f.by[from]++
	return true
}

func (f *dnsForwards) give(from netip.Addr) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.all--
	if f.by[from]--; f.by[from] <= 0 {
		delete(f.by, from)
	}
}

// dnsLookup is what a name comes to: its addresses, whether it is a
// .kakel name (answered here, with authority), and its response code.
type dnsLookup struct {
	v4, v6 []netip.Addr
	own    bool
	rcode  dnsmessage.RCode
	// drop says to answer nothing: too many lookups are under way, and
	// the phone asks again.
	drop bool
}

// answerDNS answers one query from the phone at from, or is nil to drop
// it.
func (s *NetworkServer) answerDNS(ctx context.Context, w *relayWG, from netip.Addr, query []byte) []byte {
	var p dnsmessage.Parser
	h, err := p.Start(query)
	if err != nil || h.Response {
		return nil
	}
	qs, err := p.AllQuestions()
	if err != nil {
		return nil
	}
	limit := dnsPlainMax
	edns := false
	if err := p.SkipAllAnswers(); err == nil {
		if err := p.SkipAllAuthorities(); err == nil {
			for {
				ah, err := p.AdditionalHeader()
				if err != nil {
					break
				}
				if ah.Type == dnsmessage.TypeOPT {
					edns = true
					limit = min(max(int(ah.Class), dnsPlainMax), wgDNSMax)
					break
				}
				if err := p.SkipAdditional(); err != nil {
					break
				}
			}
		}
	}
	reply := dnsmessage.Header{ID: h.ID, Response: true, OpCode: h.OpCode, RecursionDesired: h.RecursionDesired, RecursionAvailable: true}
	if h.OpCode != 0 {
		reply.RCode = dnsmessage.RCodeNotImplemented
		return packDNS(reply, qs, nil, edns, limit)
	}
	if len(qs) != 1 {
		reply.RCode = dnsmessage.RCodeFormatError
		return packDNS(reply, qs, nil, edns, limit)
	}
	q := qs[0]
	if q.Class != dnsmessage.ClassINET && q.Class != dnsmessage.ClassANY {
		reply.RCode = dnsmessage.RCodeNotImplemented
		return packDNS(reply, qs, nil, edns, limit)
	}
	look := s.lookupName(ctx, w, from, strings.ToLower(q.Name.String()), q.Type)
	if look.drop {
		w.dns.dropped.Add(1)
		return nil
	}
	reply.Authoritative = look.own
	reply.RCode = look.rcode
	var ans []dnsmessage.Resource
	ttl := uint32(dnsForwardTTL)
	if look.own {
		ttl = dnsMapTTL
	}
	if look.rcode == dnsmessage.RCodeSuccess {
		if q.Type == dnsmessage.TypeA || q.Type == dnsmessage.TypeALL {
			for _, a := range look.v4 {
				ans = append(ans, dnsmessage.Resource{
					Header: dnsmessage.ResourceHeader{Name: q.Name, Type: dnsmessage.TypeA, Class: dnsmessage.ClassINET, TTL: ttl},
					Body:   &dnsmessage.AResource{A: a.As4()},
				})
			}
		}
		if (q.Type == dnsmessage.TypeAAAA || q.Type == dnsmessage.TypeALL) && !look.own {
			for _, a := range look.v6 {
				ans = append(ans, dnsmessage.Resource{
					Header: dnsmessage.ResourceHeader{Name: q.Name, Type: dnsmessage.TypeAAAA, Class: dnsmessage.ClassINET, TTL: ttl},
					Body:   &dnsmessage.AAAAResource{AAAA: a.As16()},
				})
			}
		}
	}
	switch {
	case look.rcode == dnsmessage.RCodeNameError:
		w.dns.notFound.Add(1)
	case look.rcode != dnsmessage.RCodeSuccess:
		w.dns.failed.Add(1)
	case look.own:
		w.dns.mapped.Add(1)
	default:
		w.dns.forwarded.Add(1)
	}
	return packDNS(reply, qs, ans, edns, limit)
}

// lookupName is what the name (lower case, ending in a dot) comes to,
// asked by from as typ: from the map for a .kakel name, at once; from the
// relay host's resolver for any other A or AAAA, while from has a place
// for it (dnsForwards). Addresses inside the tunnel are left out of what
// the resolver says (wgTunnel). Other types of other names get an
// empty answer: the resolver can't be asked them, and a browser goes on
// with A and AAAA.
func (s *NetworkServer) lookupName(ctx context.Context, w *relayWG, from netip.Addr, name string, typ dnsmessage.Type) dnsLookup {
	if name == "kakel." || strings.HasSuffix(name, ".kakel.") {
		out := dnsLookup{own: true, rcode: dnsmessage.RCodeNameError}
		if name == startName {
			out.v4, out.rcode = []netip.Addr{tunnelSelf}, dnsmessage.RCodeSuccess
			return out
		}
		s.mu.Lock()
		r := s.rosters.newest()
		if r != nil && r.PhoneNames {
			for _, a := range r.LivePhoneAddrs() {
				if a.Name != "" && a.Name+"." == name {
					ip := a.Addr.Addr()
					if len(out.v4) == 0 || out.v4[0] != ip {
						out.v4 = append(out.v4, ip)
					}
					out.rcode = dnsmessage.RCodeSuccess
				}
			}
		}
		s.mu.Unlock()
		return out
	}
	if typ != dnsmessage.TypeA && typ != dnsmessage.TypeAAAA && typ != dnsmessage.TypeALL {
		return dnsLookup{rcode: dnsmessage.RCodeSuccess}
	}
	if !w.forwards.take(from) {
		return dnsLookup{drop: true}
	}
	defer w.forwards.give(from)
	addrs, err := wgResolve(ctx, name)
	if err != nil {
		var no *net.DNSError
		if errors.As(err, &no) && no.IsNotFound {
			return dnsLookup{rcode: dnsmessage.RCodeNameError}
		}
		return dnsLookup{rcode: dnsmessage.RCodeServerFailure}
	}
	out := dnsLookup{rcode: dnsmessage.RCodeSuccess}
	for _, a := range addrs {
		a = a.Unmap().WithZone("")
		switch {
		case wgTunnel.Contains(a):
		case a.Is4():
			out.v4 = append(out.v4, a)
		default:
			out.v6 = append(out.v6, a)
		}
	}
	return out
}

// packDNS packs the reply with ans, leaving records out until it fits
// limit. It never sets the truncated bit: a phone told to ask again over
// TCP would get nothing. With edns, the reply carries an OPT record
// saying the size this server takes.
func packDNS(h dnsmessage.Header, qs []dnsmessage.Question, ans []dnsmessage.Resource, edns bool, limit int) []byte {
	for n := len(ans); ; n /= 2 {
		msg := dnsmessage.Message{Header: h, Questions: qs, Answers: ans[:n]}
		if edns {
			var opt dnsmessage.ResourceHeader
			if err := opt.SetEDNS0(wgDNSMax, dnsmessage.RCodeSuccess, false); err == nil {
				msg.Additionals = []dnsmessage.Resource{{Header: opt, Body: &dnsmessage.OPTResource{}}}
			}
		}
		b, err := msg.Pack()
		if err != nil {
			return nil
		}
		if len(b) <= limit {
			return b
		}
		if n == 0 {
			// Not even the question fits: a query that big was dropped
			// before it came here.
			return nil
		}
	}
}

// setNames serves names in the tunnel while on, and stops them else.
func (s *NetworkServer) setNames(w *relayWG, on bool) {
	if on == w.stack.DNSOn() {
		return
	}
	var hook func(ctx context.Context, from netip.AddrPort, query []byte) []byte
	if on {
		hook = func(ctx context.Context, from netip.AddrPort, query []byte) []byte {
			return s.answerDNS(ctx, w, from.Addr().Unmap(), query)
		}
	}
	if err := w.stack.SetDNS(hook); err != nil {
		s.logf("network relay: WireGuard: names for phones at %s:53: %v", tunnelSelf, err)
		return
	}
	if on {
		s.logf("network relay: WireGuard: names for phones on, at %s:53", tunnelSelf)
	} else {
		s.logf("network relay: WireGuard: names for phones off: nothing listens at %s:53", tunnelSelf)
	}
}

// countNames logs, every dnsCountEvery until WireGuard stops, how many
// queries the name server answered, and how. It never names one.
func (s *NetworkServer) countNames(w *relayWG) {
	t := time.NewTicker(dnsCountEvery)
	defer t.Stop()
	for {
		select {
		case <-w.stop:
			return
		case <-t.C:
		}
		m, f, n, e := w.dns.mapped.Swap(0), w.dns.forwarded.Swap(0), w.dns.notFound.Swap(0), w.dns.failed.Swap(0)
		d := w.dns.dropped.Swap(0)
		if m+f+n+e+d > 0 {
			s.logf("network relay: WireGuard: names for phones in the last %v: %d from the map, %d looked up, %d not found, %d failed, %d left unanswered with too many at once",
				dnsCountEvery, m, f, n, e, d)
		}
	}
}

// namesWanted reports whether the newest roster turns names on, with
// s.mu held.
func namesWanted(r *network.Roster) bool { return r != nil && r.PhoneNames }
