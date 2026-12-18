//go:build !js

package relay

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"golang.zx2c4.com/wireguard/conn"
	"golang.zx2c4.com/wireguard/device"
	"golang.zx2c4.com/wireguard/tun/netstack"

	"github.com/marrasen/kakel/network"
)

// The wgprobe door (review/phones-plan.md, "The relay"): an admin kakel
// asks this relay to handshake with another relay's WireGuard endpoint,
// as a phone on mobile data would, and fetch that relay's test page
// through it. So "Home answers" means it answers from the internet, not
// only on the kakel's LAN.
//
// The kakel first makes a key pair for the probe alone and sets it up
// on the target with wgtest, then hands the private half here. The
// probe dials only an endpoint some roster relay has in its WireGuard
// entry, resolved here and never to an address that isn't public or
// is this relay's own, so a roster entry can't aim it at this relay's
// host or network.

// netWGProbe is the door that probes another relay.
const netWGProbe = "wgprobe"

const (
	// wgProbeWithin is how long a probe may take, the handshake and the
	// page together.
	wgProbeWithin = 5 * time.Second
	// wgProbesPerMinute is how many probes one kakel may ask for in a
	// minute, one at a time; wgProbesAtOnce how many run at once, all
	// kakels together.
	wgProbesPerMinute = 6
	wgProbesAtOnce    = 8
)

// WGProbeAsk is what the wgprobe door takes.
type WGProbeAsk struct {
	// Endpoint is the target relay's WireGuard endpoint as the roster
	// gives it: its WireGuard Host, or its Address's host, and its
	// WireGuard Port.
	Endpoint string `json:"endpoint"`
	// Key is the target relay's WireGuard public key.
	Key []byte `json:"key"`
	// Private is the probe's own private key, made for this probe and
	// set up on the target with wgtest; Addr is the address wgtest gave
	// it.
	Private []byte     `json:"private"`
	Addr    netip.Addr `json:"addr"`
}

// WGProbeResult is what the wgprobe door answers for a probe that ran:
// whether the target's test page answered, and in how long, or why not.
type WGProbeResult struct {
	OK    bool   `json:"ok"`
	MS    int64  `json:"ms"`
	Error string `json:"error,omitempty"`
	// NoName says the endpoint's host name has no address there.
	NoName bool `json:"noName,omitempty"`
}

// ErrWGNoName says the name of a WireGuard endpoint's host has no address.
var ErrWGNoName = errors.New("the endpoint's host name has no address here")

// wgProbes are the probes asked for, by kakel.
type wgProbes struct {
	mu      sync.Mutex
	by      map[string]*wgProbesBy
	running int
	// allow, set by tests only, is one address a probe may dial though
	// it is not public: the target relay on loopback.
	allow netip.AddrPort
	// own, when a test sets it, lists this relay's own addresses in
	// place of its interfaces'.
	own func() []netip.Addr
}

// wgProbesBy are one kakel's probes: whether one runs, and when the
// last ones started.
type wgProbesBy struct {
	running bool
	starts  []time.Time
}

// start holds a place for a probe of the kakel by, or says why not.
func (p *wgProbes) start(by string, now time.Time) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.by == nil {
		p.by = map[string]*wgProbesBy{}
	}
	b := p.by[by]
	if b == nil {
		b = &wgProbesBy{}
		p.by[by] = b
	}
	b.starts = slices.DeleteFunc(b.starts, func(t time.Time) bool { return now.Sub(t) >= time.Minute })
	switch {
	case b.running:
		return errors.New("a probe of this kakel's runs already; wait for it")
	case len(b.starts) >= wgProbesPerMinute:
		return fmt.Errorf("a kakel may ask for %d probes a minute; wait a moment", wgProbesPerMinute)
	case p.running >= wgProbesAtOnce:
		return errors.New("the relay runs as many probes as it may; try again in a moment")
	}
	b.running = true
	b.starts = append(b.starts, now)
	p.running++
	return nil
}

// done gives back the place start held for by.
func (p *wgProbes) done(by string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.running--
	b := p.by[by]
	b.running = false
	// Keep the map small: one whose starts are all past a minute is
	// the same as none.
	for k, o := range p.by {
		if !o.running && (len(o.starts) == 0 || time.Since(o.starts[len(o.starts)-1]) >= time.Minute) {
			delete(p.by, k)
		}
	}
}

// ownAddrs are this relay's own addresses, on all its interfaces.
func (p *wgProbes) ownAddrs() []netip.Addr {
	if p.own != nil {
		return p.own()
	}
	as, err := net.InterfaceAddrs()
	if err != nil {
		return nil
	}
	var out []netip.Addr
	for _, a := range as {
		if n, ok := a.(*net.IPNet); ok {
			if ip, ok := netip.AddrFromSlice(n.IP); ok {
				out = append(out, ip.Unmap())
			}
		}
	}
	return out
}

// WGEndpoint is the endpoint a phone dials for the relay rl, as its
// code holds it: its WireGuard Host, or its Address's host, and its
// WireGuard Port. It is "" for a hub with no public name: its made-up
// Address is never dialled.
func WGEndpoint(rl network.Relay) string {
	host, port := rl.WireGuard.Host, rl.WireGuard.Port
	if rl.Hub != nil {
		// A hub's one port is WireGuard's, and its public hosts stand
		// beside it: the Address may be a made-up name.
		port = rl.Hub.Port
		if host == "" && len(rl.Hub.Hosts) > 0 {
			host = rl.Hub.Hosts[0]
		}
	}
	if host == "" {
		if network.MadeUp(rl.Address) {
			return ""
		}
		h, _, err := net.SplitHostPort(rl.Address)
		if err != nil {
			h = rl.Address
		}
		host = h
	}
	return net.JoinHostPort(strings.Trim(host, "[]"), strconv.Itoa(port))
}

// serveWGProbe runs a probe for an admin kakel.
func (s *NetworkServer) serveWGProbe(w http.ResponseWriter, r *http.Request, c caller) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", "POST")
		http.Error(w, "wgprobe takes POST", http.StatusMethodNotAllowed)
		return
	}
	if !c.isAdmin() {
		s.logf("network relay: WireGuard: refused %s's probe: not an admin kakel", callerName(c))
		http.Error(w, "only an admin kakel asks the relay to probe another", http.StatusForbidden)
		return
	}
	by := c.device.ID
	who := network.IDPrefix(by) + "…"
	var ask WGProbeAsk
	if !readBody(w, r, 4<<10, &ask) {
		s.logf("network relay: WireGuard: refused %s's probe: the request is not what wgprobe takes", who)
		return
	}
	a := ask.Addr
	if len(ask.Key) != 32 || len(ask.Private) != 32 || !a.Is4() || !wgTestRange.Contains(a) || a.As4()[3] < 2 || a.As4()[3] == 255 {
		s.logf("network relay: WireGuard: refused %s's probe: a key of %d bytes, a private key of %d bytes, test address %s",
			who, len(ask.Key), len(ask.Private), a)
		http.Error(w, "wgprobe takes the target's endpoint and WireGuard key, and the probe's private key and test address", http.StatusBadRequest)
		return
	}
	if err := s.probes.start(by, time.Now()); err != nil {
		s.logf("network relay: WireGuard: refused %s's probe: %v", who, err)
		http.Error(w, err.Error(), http.StatusTooManyRequests)
		return
	}
	defer s.probes.done(by)
	target := base64.StdEncoding.EncodeToString(ask.Key)[:8] + "…"

	s.mu.Lock()
	newest := s.rosters.newest()
	known := false
	var ownHosts []string
	if newest != nil {
		known = slices.ContainsFunc(newest.WireGuardRelays(), func(rl network.Relay) bool {
			ep := WGEndpoint(rl)
			return ep != "" && bytes.Equal(rl.WireGuard.Key, ask.Key) && strings.EqualFold(ep, ask.Endpoint)
		})
		pins := [][]byte{s.cur.pin}
		if s.next != nil {
			pins = append(pins, s.next.pin)
		}
		if s.old != nil {
			pins = append(pins, s.old.pin)
		}
		var own []byte
		if s.wg != nil {
			own = s.wg.pub[:]
		}
		ownHosts = ownRosterHosts(newest.Relays, pins, own)
	}
	s.mu.Unlock()
	if wg := s.wireGuard(); wg != nil && bytes.Equal(ask.Key, wg.pub[:]) {
		s.logf("network relay: WireGuard: refused %s's probe: it names this relay's own WireGuard key", who)
		http.Error(w, "that is this relay's own WireGuard: probe it from another relay", http.StatusForbidden)
		return
	}
	if !known {
		s.logf("network relay: WireGuard: refused %s's probe of relay %s: no roster relay has that endpoint and key", who, target)
		http.Error(w, "no relay in the roster has that WireGuard endpoint and key", http.StatusForbidden)
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), wgProbeWithin)
	defer cancel()
	start := time.Now()
	ep, err := s.probeEndpoint(ctx, ask.Endpoint, ownHosts)
	var refused *probeRefused
	switch {
	case errors.As(err, &refused):
		s.logf("network relay: WireGuard: refused %s's probe of relay %s: %v", who, target, err)
		http.Error(w, err.Error(), http.StatusForbidden)
		return
	case err != nil:
		s.logf("network relay: WireGuard: %s's probe of relay %s: %v", who, target, err)
		answerJSON(w, http.StatusOK, WGProbeResult{Error: err.Error(), MS: time.Since(start).Milliseconds(), NoName: errors.Is(err, ErrWGNoName)})
		return
	}
	err = probeOnce(ctx, ask, ep)
	took := time.Since(start)
	if err != nil {
		s.logf("network relay: WireGuard: %s's probe of relay %s at %s failed after %v: %v", who, target, ep, took.Round(time.Millisecond), err)
		answerJSON(w, http.StatusOK, WGProbeResult{Error: err.Error(), MS: took.Milliseconds()})
		return
	}
	s.logf("network relay: WireGuard: %s's probe of relay %s at %s answered in %v", who, target, ep, took.Round(time.Millisecond))
	answerJSON(w, http.StatusOK, WGProbeResult{OK: true, MS: took.Milliseconds()})
}

// callerName names the caller c in the log: its device ID's start, or
// that it has none. Never its key.
func callerName(c caller) string {
	if c.device.ID == "" {
		return "a kakel outside the roster"
	}
	return network.IDPrefix(c.device.ID) + "…"
}

// ownLookupWithin caps each lookup of this relay's own host names, so
// they leave the probe most of its time.
const ownLookupWithin = 1500 * time.Millisecond

// probeRefused is a probe refused for where it would go.
type probeRefused struct{ why string }

func (e *probeRefused) Error() string { return e.why }

// ownRosterHosts are the hosts this relay's own entry in relays names:
// its Address's host, and its WireGuard Host. The entry is the one with
// any of pins (the relay's certificates now, next and before, so a
// certificate change under way still finds it) or with its WireGuard
// key. A cloud host's public address is mapped to it from outside, so
// it is on none of its interfaces: these name it.
func ownRosterHosts(relays []network.Relay, pins [][]byte, wgKey []byte) []string {
	i := slices.IndexFunc(relays, func(rl network.Relay) bool {
		if len(wgKey) > 0 && rl.WireGuard != nil && bytes.Equal(rl.WireGuard.Key, wgKey) {
			return true
		}
		return slices.ContainsFunc(pins, func(p []byte) bool { return len(p) > 0 && bytes.Equal(rl.Pin, p) })
	})
	if i < 0 {
		return nil
	}
	rl := relays[i]
	var out []string
	// A made-up name is never looked up.
	if h, _, err := net.SplitHostPort(rl.Address); err == nil && !network.MadeUp(rl.Address) {
		out = append(out, h)
	} else if err != nil && rl.Address != "" {
		out = append(out, rl.Address)
	}
	if rl.WireGuard != nil && rl.WireGuard.Host != "" {
		out = append(out, rl.WireGuard.Host)
	}
	if rl.Hub != nil {
		out = append(out, rl.Hub.Hosts...)
	}
	return out
}

// probeEndpoint resolves endpoint here and returns the address the probe
// dials. It refuses, as a *probeRefused, an endpoint any of whose
// addresses is not public or is this relay's own: on its interfaces, or
// one ownHosts resolve to. Checked on the addresses resolved, and the
// probe dials one of those, so a name that resolves elsewhere a moment
// later is never followed. The error names no host name, only
// addresses, for the log.
func (s *NetworkServer) probeEndpoint(ctx context.Context, endpoint string, ownHosts []string) (netip.AddrPort, error) {
	host, portText, err := net.SplitHostPort(endpoint)
	if err != nil {
		return netip.AddrPort{}, &probeRefused{"the endpoint is not host:port"}
	}
	port, err := strconv.ParseUint(portText, 10, 16)
	if err != nil || port == 0 {
		return netip.AddrPort{}, &probeRefused{"the endpoint's port is not a port"}
	}
	if probeAt != nil {
		if at, ok := probeAt(s.dir, host, uint16(port)); ok {
			return at, nil
		}
	}
	var addrs []netip.Addr
	if ip, err := netip.ParseAddr(host); err == nil {
		addrs = []netip.Addr{ip}
	} else if addrs, err = network.LookupHost(ctx, host); err != nil || len(addrs) == 0 {
		return netip.AddrPort{}, ErrWGNoName
	}
	own := s.probes.ownAddrs()
	for _, h := range ownHosts {
		h = strings.Trim(h, "[]")
		if ip, err := netip.ParseAddr(h); err == nil {
			own = append(own, ip.Unmap().WithZone(""))
			continue
		}
		if strings.EqualFold(strings.TrimSuffix(h, "."), strings.TrimSuffix(host, ".")) {
			return netip.AddrPort{}, &probeRefused{"the endpoint is this relay's own host"}
		}
		// A name of its own that can't be looked up now leaves this
		// relay's own addresses unknown: refuse, rather than probe what
		// may be itself.
		lctx, cancel := context.WithTimeout(ctx, ownLookupWithin)
		as, err := network.LookupHost(lctx, h)
		cancel()
		if err != nil || len(as) == 0 {
			return netip.AddrPort{}, &probeRefused{"this relay's own address can't be looked up now: try again later"}
		}
		for _, a := range as {
			own = append(own, a.Unmap().WithZone(""))
		}
	}
	for _, a := range addrs {
		a = a.Unmap().WithZone("")
		ap := netip.AddrPortFrom(a, uint16(port))
		switch {
		case s.probes.allow.IsValid() && ap == s.probes.allow:
		case network.NotPublic(a.String()):
			return netip.AddrPort{}, &probeRefused{fmt.Sprintf("the endpoint is at %s, which is not a public address", a)}
		case slices.Contains(own, a):
			return netip.AddrPort{}, &probeRefused{fmt.Sprintf("the endpoint is at %s, this relay's own address", a)}
		}
	}
	return netip.AddrPortFrom(addrs[0].Unmap().WithZone(""), uint16(port)), nil
}

// probeAt, set only in a build for the end-to-end tests (e2e.go), says
// where a probe of host and port goes there, for the relay with the
// folder dir, or "" for a kakel's own (TryWireGuard): the tests' relays
// listen on this computer, under a public name of their own.
var probeAt func(dir, host string, port uint16) (netip.AddrPort, bool)

// TryWireGuard is the probe the wgprobe door runs, run from this
// computer: it handshakes with the relay at ask.Endpoint, as a phone
// beside it would, and fetches the relay's test page. Nil says the
// tunnel works from here. The error names no key.
func TryWireGuard(ctx context.Context, ask WGProbeAsk) error {
	ctx, cancel := context.WithTimeout(ctx, wgProbeWithin)
	defer cancel()
	host, portText, err := net.SplitHostPort(ask.Endpoint)
	if err != nil {
		return errors.New("the endpoint is not host:port")
	}
	port, err := strconv.ParseUint(portText, 10, 16)
	if err != nil || port == 0 {
		return errors.New("the endpoint's port is not a port")
	}
	if probeAt != nil {
		if at, ok := probeAt("", host, uint16(port)); ok {
			return probeOnce(ctx, ask, at)
		}
	}
	addrs := []netip.Addr{}
	if ip, err := netip.ParseAddr(host); err == nil {
		addrs = append(addrs, ip)
	} else if addrs, err = network.LookupHost(ctx, host); err != nil || len(addrs) == 0 {
		return fmt.Errorf("%s: %w", host, ErrWGNoName)
	}
	// An IPv4 address first: the phone's app takes one too.
	i := max(slices.IndexFunc(addrs, func(a netip.Addr) bool { return a.Unmap().Is4() }), 0)
	return probeOnce(ctx, ask, netip.AddrPortFrom(addrs[i].Unmap().WithZone(""), uint16(port)))
}

// probeOnce brings up a WireGuard tunnel to ep with the probe's key, and
// fetches the target's test page through it. The key is thrown away
// after: the device holding it is closed.
func probeOnce(ctx context.Context, ask WGProbeAsk, ep netip.AddrPort) error {
	tun, tnet, err := netstack.CreateNetTUN([]netip.Addr{ask.Addr}, nil, 1280)
	if err != nil {
		return fmt.Errorf("the probe's tunnel: %w", err)
	}
	quiet := &device.Logger{Verbosef: device.DiscardLogf, Errorf: device.DiscardLogf}
	// Not conn.NewDefaultBind: see StartWireGuard.
	dev := device.NewDevice(tun, conn.NewStdNetBind(), quiet)
	defer dev.Close()
	if err := dev.IpcSet(fmt.Sprintf("private_key=%s\npublic_key=%s\nendpoint=%s\nallowed_ip=%s/32\n",
		hex.EncodeToString(ask.Private), hex.EncodeToString(ask.Key), ep, tunnelSelf)); err != nil {
		return fmt.Errorf("the probe's tunnel: %w", err)
	}
	if err := dev.Up(); err != nil {
		return fmt.Errorf("the probe's tunnel: %w", err)
	}
	tr := &http.Transport{DialContext: tnet.DialContext, DisableKeepAlives: true}
	defer tr.CloseIdleConnections()
	client := &http.Client{Transport: tr, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://"+wgTestPageAt.String()+"/", nil)
	if err != nil {
		return err
	}
	resp, err := client.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return fmt.Errorf("no answer within %v", wgProbeWithin)
		}
		return errors.New("the relay's test page did not answer")
	}
	defer func() { _ = resp.Body.Close() }()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<10))
	if resp.StatusCode != http.StatusOK || string(body) != WGTestPage {
		return fmt.Errorf("the relay's test page answered %s, not the test page", resp.Status)
	}
	return nil
}

// WGProbe asks the relay to probe another relay's WireGuard from where
// it is. Only an admin kakel may. A probe that ran answers its result,
// whether the target answered or not; a probe refused, for where it
// would go or for the limits, is an error.
func (c *NetworkClient) WGProbe(ctx context.Context, ask WGProbeAsk) (WGProbeResult, error) {
	var out WGProbeResult
	if _, err := c.do(ctx, http.MethodPost, netWGProbe, ask, &out); err != nil {
		return WGProbeResult{}, err
	}
	return out, nil
}
