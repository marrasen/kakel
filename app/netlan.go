package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"math"
	"net"
	"net/netip"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/marrasen/kakel/internal/newfile"
	"github.com/marrasen/kakel/machines"
	"github.com/marrasen/kakel/netmember"
	"github.com/marrasen/kakel/network"
	"github.com/marrasen/kakel/relay"
	"github.com/marrasen/kakel/remote"
	"github.com/marrasen/kakel/serve"
)

// Direct on the same LAN. A kakel of a network listens for its other
// kakels on its private LAN addresses, so copies at home never leave the
// house, and home keeps working with the internet down. It listens only
// on a network that is home: one it has seen the relay's LAN address on,
// or one the user marked as home. Never on a café's: there no port is
// open. Its device record carries the addresses it listens on, and a
// kakel reaching it tries them before the relay (see remote.Reach); the
// host key the roster pins decides who answered, so an address is only
// a hint. This way in lets in the network's kakels and nobody else
// (serve.NetworkOnly).
//
// A network is known by its prefix and its gateway (lanGateway):
// 192.168.1.0/24 at home and at a café are not the same network. One
// whose gateway the system doesn't name in full is never home, as it
// can't be told apart from others with its prefix: a VPN's, Docker's, a
// WSL bridge's, Tailscale's. Neither is any network where kakel can't
// read gateways yet (lanDirect).

// NetworkHome marks the networks this computer is on now as home, so
// your kakels on them reach this one directly, or with On false, as not
// home: kakel doesn't listen on them, even where it sees the relay.
type NetworkHome struct{ On bool }

// lanFile keeps, in a network's folder, the networks that are home, the
// port listened on, and whether the Windows firewall prompt was
// explained.
const lanFile = "lan.json"

// lanWhy are why a network is home, or not: kakel saw the relay's LAN
// address on it, the user said it is, kakel -serve -home said it is, or
// the user said it is not. A mark -home made lasts only while kakel is
// started with -home: the flags given are the whole list.
const (
	lanWhyRelay = "relay"
	lanWhyYou   = "you"
	lanWhyFlag  = "flag"
	lanWhyNot   = "not"
)

// lanKept is lanFile.
type lanKept struct {
	Homes     []lanHome `json:"homes,omitempty"`
	Port      int       `json:"port,omitempty"`
	Explained bool      `json:"explained,omitempty"`
}

// lanHome is a network marked: home, or not.
type lanHome struct {
	Key   string    `json:"key"`
	Why   string    `json:"why"`
	Since time.Time `json:"since"`
}

// lanNet is a network this computer is on now: its private address on
// it, its prefix, and the key it is known by. Known says the key holds
// the gateway in full, so the network is told apart from others with
// its prefix: only a known network can be home.
type lanNet struct {
	Addr   netip.Addr
	Prefix netip.Prefix
	Key    string
	Known  bool
}

// lanRoute is where the relay was last reached: the address it went out
// from, and the relay's.
type lanRoute struct {
	local, remote netip.Addr
	// key is the network the connection went out on, as it was then:
	// a route seen at home says nothing of a café that gives this
	// computer the same address.
	key string
}

// netLAN is the program's hold on its LAN way in.
type netLAN struct {
	kept lanKept
	// way is serve's way in on the LAN, and addrs where it listens, as
	// host:port; listened what they were listened on for.
	way      *serve.Way
	addrs    []string
	listened []netip.Addr
	// nets are the networks this computer is on now.
	nets []lanNet
	// asking says the Windows firewall prompt is being explained, and
	// declined that the user said Not now, until they mark a network
	// home again.
	asking, declined bool
	problem          string
	// routes are where each relay was last reached, written by the
	// dials to them.
	routes lanRoutes
	// nudge has the networks looked at again at once.
	nudge chan struct{}
	// paths are how each kakel connected to was reached, by machine.
	paths map[machines.ID]netPath
	// pushing is held while the device record is written, and push
	// is the newest addresses to write, set on the program's goroutine.
	pushing sync.Mutex
	push    atomic.Pointer[[]string]
}

// netPath is how a kakel of the network is connected to: direct, its
// LAN address, or "" through the relay; and the round trip last pinged.
type netPath struct {
	direct  string
	rtt     time.Duration
	pinging bool
}

// lanLoad reads lanFile in dir.
func lanLoad(dir string) lanKept {
	var k lanKept
	if raw, err := newfile.ReadShared(filepath.Join(dir, lanFile)); err == nil {
		if err := json.Unmarshal(raw, &k); err != nil {
			log.Printf("network: %s: %v", lanFile, err)
		}
	}
	return k
}

// lanSave writes k to lanFile in dir, whole: a crash leaves the old one or
// the new one, and nobody reads half of it.
func lanSave(dir string, k lanKept) error {
	raw, err := json.MarshalIndent(k, "", "\t")
	if err != nil {
		return err
	}
	return newfile.Replace(filepath.Join(dir, lanFile), raw, 0o600)
}

// why is how the network key is marked, "" for not at all.
func (k lanKept) why(key string) string {
	for _, h := range k.Homes {
		if h.Key == key {
			return h.Why
		}
	}
	return ""
}

// mark marks the network key why, and reports whether that changed it.
func (k *lanKept) mark(key, why string, now time.Time) bool {
	for i, h := range k.Homes {
		if h.Key == key {
			if h.Why == why {
				return false
			}
			k.Homes[i] = lanHome{Key: key, Why: why, Since: now}
			return true
		}
	}
	k.Homes = append(k.Homes, lanHome{Key: key, Why: why, Since: now})
	return true
}

// isHome reports whether the network n is home: known, and marked so.
func (k lanKept) isHome(n lanNet) bool {
	w := k.why(n.Key)
	return n.Known && (w == lanWhyRelay || w == lanWhyYou || w == lanWhyFlag)
}

// dropFlagged takes away the marks kakel -serve -home made, for a start
// without -home, and reports whether there were any.
func (k *lanKept) dropFlagged() bool {
	n := len(k.Homes)
	k.Homes = slices.DeleteFunc(k.Homes, func(h lanHome) bool { return h.Why == lanWhyFlag })
	return len(k.Homes) != n
}

// lanPrivate reports whether a is an address a LAN way in may listen
// on: private (RFC 1918, or an IPv6 ULA), and not loopback or link-local.
func lanPrivate(a netip.Addr) bool {
	return a.IsValid() && a.IsPrivate() && !a.IsLoopback() && !a.IsLinkLocalUnicast()
}

// lanNets are the networks this computer is on now, by its private
// addresses.
func lanNets() []lanNet {
	if f := lanNetsFor.Load(); f != nil {
		return (*f)()
	}
	return readLANNets()
}

// lanNetsFor, when set, says which networks this computer is on in
// place of reading them, for a test. It is atomic, as dials made off
// the program's goroutine read it while a test puts it back.
var lanNetsFor atomic.Pointer[func() []lanNet]

func readLANNets() []lanNet {
	ifs, err := net.Interfaces()
	if err != nil {
		return nil
	}
	var out []lanNet
	for _, ifc := range ifs {
		if ifc.Flags&net.FlagUp == 0 || ifc.Flags&net.FlagLoopback != 0 {
			continue
		}
		addrs, err := ifc.Addrs()
		if err != nil {
			continue
		}
		gw, known, read := "", false, false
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
			if !lanPrivate(ip) {
				continue
			}
			ones, _ := n.Mask.Size()
			p := netip.PrefixFrom(ip, ones).Masked()
			if !read {
				gw, known, read = "", false, true
				// A point-to-point link, a VPN's, has no LAN behind it.
				if ifc.Flags&net.FlagPointToPoint == 0 {
					gw, known = lanGateway(ifc.Name, ifc.Index)
				}
			}
			out = append(out, lanNet{Addr: ip, Prefix: p, Key: lanKey(p, gw), Known: known})
		}
	}
	return out
}

// lanKey is the key a network is known by: its prefix, and its gateway
// where the system says.
func lanKey(p netip.Prefix, gw string) string {
	if gw == "" {
		return p.String()
	}
	return p.String() + " " + gw
}

// lanSeesRelay is the network of nets the relay was reached on at a LAN
// address, by route: the relay's address private and in the prefix the
// connection went out from, and the network known. false for none.
func lanSeesRelay(nets []lanNet, route *lanRoute) (lanNet, bool) {
	if route == nil || !lanPrivate(route.remote) {
		return lanNet{}, false
	}
	for _, n := range nets {
		if n.Known && n.Key == route.key && n.Addr == route.local && n.Prefix.Contains(route.remote) {
			return n, true
		}
	}
	return lanNet{}, false
}

// lanWanted are the addresses to listen on: those of nets that are home.
func lanWanted(nets []lanNet, k lanKept) []netip.Addr {
	var out []netip.Addr
	for _, n := range nets {
		if k.isHome(n) && !slices.Contains(out, n.Addr) {
			out = append(out, n.Addr)
		}
	}
	slices.SortFunc(out, func(a, b netip.Addr) int { return a.Compare(b) })
	return out
}

// lanListen listens on each of addrs, on port where it can, so the
// addresses other kakels hold stay right after a restart; else on a
// port the system picks, the same for all where it can. It returns one
// listener for them all.
func lanListen(addrs []netip.Addr, port int) (net.Listener, error) {
	var ls []net.Listener
	closeAll := func() {
		for _, l := range ls {
			_ = l.Close()
		}
		ls = nil
	}
	for _, try := range []int{port, 0} {
		if try == 0 && port == 0 && len(ls) > 0 {
			break
		}
		closeAll()
		p := try
		var err error
		for _, a := range addrs {
			var l net.Listener
			l, err = net.Listen("tcp", netip.AddrPortFrom(a, uint16(p)).String())
			if err != nil && p != 0 {
				// That port is taken on this address: any other here.
				l, err = net.Listen("tcp", netip.AddrPortFrom(a, 0).String())
			}
			if err != nil {
				break
			}
			ls = append(ls, l)
			if p == 0 {
				p = l.Addr().(*net.TCPAddr).Port
			}
		}
		if err == nil {
			return newMultiListener(ls), nil
		}
		if try == 0 {
			closeAll()
			return nil, err
		}
	}
	return newMultiListener(ls), nil
}

// multiListener is several listeners as one: Accept takes from any.
type multiListener struct {
	ls    []net.Listener
	conns chan net.Conn
	done  chan struct{}
	once  sync.Once
	errMu sync.Mutex
	err   error
}

func newMultiListener(ls []net.Listener) *multiListener {
	m := &multiListener{ls: ls, conns: make(chan net.Conn), done: make(chan struct{})}
	for _, l := range ls {
		go func() {
			for {
				c, err := l.Accept()
				if err != nil {
					m.errMu.Lock()
					if m.err == nil {
						m.err = err
					}
					m.errMu.Unlock()
					_ = m.Close()
					return
				}
				select {
				case m.conns <- c:
				case <-m.done:
					_ = c.Close()
					return
				}
			}
		}()
	}
	return m
}

func (m *multiListener) Accept() (net.Conn, error) {
	select {
	case c := <-m.conns:
		return c, nil
	case <-m.done:
		m.errMu.Lock()
		defer m.errMu.Unlock()
		if m.err != nil {
			return nil, m.err
		}
		return nil, net.ErrClosed
	}
}

func (m *multiListener) Close() error {
	var err error
	m.once.Do(func() {
		close(m.done)
		for _, l := range m.ls {
			err = errors.Join(err, l.Close())
		}
	})
	return err
}

func (m *multiListener) Addr() net.Addr { return m.ls[0].Addr() }

// addrs are where it listens, as host:port.
func (m *multiListener) addrs() []string {
	out := make([]string, len(m.ls))
	for i, l := range m.ls {
		out[i] = l.Addr().String()
	}
	return out
}

// lanRoutes are where each relay of the roster was last reached, by its
// address. A relay at home on the LAN and one on picard are both
// reached at once, each its own way.
type lanRoutes struct {
	mu sync.Mutex
	by map[string]*lanRoute
}

// set notes rt as the way the relay at addr was reached.
func (r *lanRoutes) set(addr string, rt *lanRoute) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.by == nil {
		r.by = map[string]*lanRoute{}
	}
	r.by[addr] = rt
}

// drop forgets the way the relay at addr was reached.
func (r *lanRoutes) drop(addr string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	delete(r.by, addr)
}

// clear forgets every way.
func (r *lanRoutes) clear() {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.by = nil
}

// of is the way the relay at addr was last reached, nil for none.
func (r *lanRoutes) of(addr string) *lanRoute {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.by[addr]
}

// all are the ways every relay was last reached.
func (r *lanRoutes) all() []*lanRoute {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make([]*lanRoute, 0, len(r.by))
	for _, rt := range r.by {
		out = append(out, rt)
	}
	return out
}

// netRouteTo notes the route a connection to the relay at addr took,
// from its two ends: whether the relay is on a LAN this computer is on.
// Only a connection whose certificate matched the network's pin is
// noted (relay.NetworkClient.Verified): something else answering at the
// relay's address, a café's captive portal say, makes nothing home.
func (a *app) netRouteTo(addr string) func(local, remote net.Addr) {
	return func(local, remote net.Addr) {
		// Over TCP, or over QUIC, whose ends are UDP's.
		la, lok := relay.HostOfAddr(local)
		ra, rok := relay.HostOfAddr(remote)
		if !lok || !rok {
			return
		}
		rt := &lanRoute{local: la, remote: ra}
		for _, n := range lanNets() {
			if n.Addr == rt.local {
				rt.key = n.Key
				break
			}
		}
		a.net.lan.routes.set(addr, rt)
	}
}

// lanLookEvery is how often the networks this computer is on are looked
// at again, for a network joined or left.
const lanLookEvery = 15 * time.Second

// lanLookSoon are the waits between the extra looks after a nudge: as
// the computer wakes, the network it joins may take a few seconds to
// show, and a port open on the last one shuts within them, not at the
// next lanLookEvery.
var lanLookSoon = []time.Duration{time.Second, 2 * time.Second, 3 * time.Second}

// netLANWatch looks at the networks this computer is on, now, every
// lanLookEvery, and when nudged and a few times soon after, and has the
// program listen on those that are home.
func (a *app) netLANWatch(ctx context.Context, m *netmember.Member) {
	t := time.NewTicker(lanLookEvery)
	defer t.Stop()
	var soon *time.Timer
	var soonC <-chan time.Time
	var next []time.Duration
	defer func() {
		if soon != nil {
			soon.Stop()
		}
	}()
	for {
		nets := lanNets()
		routes := a.net.lan.routes.all()
		select {
		case a.events <- func() { a.netLANSee(m, nets, routes) }:
		case <-ctx.Done():
			return
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			continue
		case <-soonC:
		case <-a.net.lan.nudge:
			next = lanLookSoon
		}
		soonC = nil
		if len(next) > 0 {
			if soon == nil {
				soon = time.NewTimer(next[0])
			} else {
				soon.Reset(next[0])
			}
			soonC, next = soon.C, next[1:]
		}
	}
}

// netLANNudge has the networks looked at again at once.
func (a *app) netLANNudge() {
	select {
	case a.net.lan.nudge <- struct{}{}:
	default:
	}
}

// netLANSee takes the networks this computer is on now, on the program's
// goroutine: one the relay was reached on at a LAN address is home from
// now on, unless the user said it is not.
func (a *app) netLANSee(m *netmember.Member, nets []lanNet, routes []*lanRoute) {
	if a.net.m != m {
		return
	}
	changed := !slices.Equal(nets, a.net.lan.nets)
	a.net.lan.nets = nets
	for _, route := range routes {
		if n, ok := lanSeesRelay(nets, route); ok && a.net.lan.kept.why(n.Key) == "" {
			a.net.lan.kept.mark(n.Key, lanWhyRelay, time.Now())
			log.Printf("network: a hub is on this computer's LAN, at %s: kakel listens for your computers on %s", route.remote, n.Prefix)
			a.netLANKeep(m)
			changed = true
		}
	}
	if a.opts.serve.on && a.opts.serve.home {
		// kakel -serve -home: every known network it is on is home, as
		// Settings › Network › Direct at home marks one. A network
		// already marked, home or not, keeps its mark: -home never
		// undoes "not home" said in Settings.
		for _, n := range nets {
			if n.Known && a.net.lan.kept.why(n.Key) == "" && a.net.lan.kept.mark(n.Key, lanWhyFlag, time.Now()) {
				log.Printf("network: %s marked as home by -home: your computers on it reach this one directly", n.Prefix)
				a.netLANKeep(m)
				changed = true
			}
		}
	}
	if a.netLANApply() || changed {
		a.showNetwork()
		return
	}
	// Looked at and found the same: nothing to publish.
	a.quiet = true
}

// netLANKeep writes what is kept of the LAN, and says when it can't.
func (a *app) netLANKeep(m *netmember.Member) {
	if err := lanSave(m.Dir, a.net.lan.kept); err != nil {
		log.Printf("network: couldn't keep which networks are home: %v", err)
	}
}

// netLANHome marks the networks this computer is on now home, or not.
// Only known ones: a network that can't be told apart from others with
// its prefix would be home at the café too.
func (a *app) netLANHome(on bool) {
	m := a.net.m
	if m == nil {
		return
	}
	why := lanWhyNot
	if on {
		why = lanWhyYou
		a.net.lan.declined = false
	}
	for _, n := range a.net.lan.nets {
		if !n.Known {
			continue
		}
		if a.net.lan.kept.mark(n.Key, why, time.Now()) {
			if on {
				log.Printf("network: %s marked as home: your computers on it reach this one directly", n.Prefix)
			} else {
				log.Printf("network: %s marked as not home: kakel doesn't listen on it", n.Prefix)
			}
		}
	}
	a.netLANKeep(m)
	a.netLANApply()
	a.showNetwork()
}

// lanExplains says that the first listen brings a question of the system's firewall,
// as on Windows. Tests set it.
var lanExplains = runtime.GOOS == "windows"

// netLANApply listens on the addresses of the networks that are home,
// while this kakel serves its network, and on nothing else. On Windows
// the first listen brings the firewall's question, so kakel explains it
// first. It reports whether anything changed.
func (a *app) netLANApply() bool {
	m := a.net.m
	var want []netip.Addr
	if m != nil && a.netServes() && a.serving.server != nil {
		want = lanWanted(a.net.lan.nets, a.net.lan.kept)
	}
	if slices.Equal(want, a.net.lan.listened) && (a.net.lan.way != nil) == (len(want) > 0) {
		return false
	}
	if len(want) > 0 && lanExplains && !a.net.lan.kept.Explained {
		if a.opts.serve.on {
			// kakel -serve has nobody to ask: it says so where it prints.
			a.sayServedNetwork("kakel listens for your computers on this computer's LAN. Windows may ask whether to let it: allow it on private networks.\n")
		} else {
			a.netLANExplain(m)
			return true
		}
		a.net.lan.kept.Explained = true
		a.netLANKeep(m)
	}
	a.netLANStop()
	if len(want) > 0 {
		a.netLANStart(m, want)
	}
	a.netLANPush(m)
	return true
}

// netLANExplain explains the Windows firewall prompt before the first
// listen, and listens once the user says to.
func (a *app) netLANExplain(m *netmember.Member) {
	if a.net.lan.asking || a.net.lan.declined {
		return
	}
	a.net.lan.asking = true
	go func() {
		_, err := a.ask(a.ctx, Ask{
			Title: "Let your computers at home reach this one directly?",
			Text: "On this network, your other computers can connect to this one straight over the LAN, " +
				"without the hub. Copies then stay in the house, and work with the internet down.\n\n" +
				"Windows will ask next whether to let kakel take connections. Allow it on private networks. " +
				"Only your own computers get in: the network's roster decides.",
			Yes: "Continue", No: "Not now",
		})
		a.events <- func() {
			a.net.lan.asking = false
			if a.net.m != m {
				return
			}
			if err != nil {
				a.net.lan.declined = true
				log.Printf("network: not listening on the LAN: the Windows firewall prompt was not wanted now")
				a.showNetwork()
				return
			}
			a.net.lan.kept.Explained = true
			a.netLANKeep(m)
			a.netLANApply()
			a.showNetwork()
		}
	}()
}

// netLANStart listens on want, and has Everything take the network's
// kakels from there, shown the network host key.
func (a *app) netLANStart(m *netmember.Member, want []netip.Addr) {
	failed := func(why string) {
		// Tried again each time the networks are looked at: said once.
		if why != a.net.lan.problem {
			log.Printf("network: listening for your computers on the LAN: %s", why)
		}
		a.net.lan.problem = why
	}
	host, err := m.HostSigner()
	if err != nil {
		failed("the network host key: " + err.Error())
		return
	}
	ln, err := lanListen(want, a.net.lan.kept.Port)
	if err != nil {
		failed(err.Error())
		return
	}
	ml := ln.(*multiListener)
	way, err := a.serving.server.Serve(serve.NetworkOnly(ml, host))
	if err != nil {
		failed(err.Error())
		return
	}
	a.net.lan.problem = ""
	a.net.lan.way, a.net.lan.addrs, a.net.lan.listened = way, ml.addrs(), want
	if p := ml.Addr().(*net.TCPAddr).Port; p != a.net.lan.kept.Port {
		a.net.lan.kept.Port = p
		a.netLANKeep(m)
	}
	log.Printf("network: listening for your computers on the LAN at %v", a.net.lan.addrs)
}

// netLANStop stops listening on the LAN. Whoever came in by it stays in:
// a connection over an address gone ends by itself.
func (a *app) netLANStop() {
	if a.net.lan.way != nil {
		_ = a.net.lan.way.Stop()
		log.Printf("network: no longer listening for your computers on the LAN")
	}
	a.net.lan.way, a.net.lan.addrs, a.net.lan.listened = nil, nil, nil
}

// netLANGone is the LAN way gone with Everything, which closed it.
func (a *app) netLANGone() {
	a.net.lan.way, a.net.lan.addrs, a.net.lan.listened = nil, nil, nil
	if m := a.net.m; m != nil {
		a.netLANPush(m)
	}
}

// netLANPush writes this kakel's device record with the addresses it
// listens on now, when they changed, off the program's goroutine.
func (a *app) netLANPush(m *netmember.Member) {
	if !m.Joined() {
		return
	}
	addrs := slices.Clone(a.net.lan.addrs)
	a.net.lan.push.Store(&addrs)
	go func() {
		a.net.lan.pushing.Lock()
		defer a.net.lan.pushing.Unlock()
		// The newest, read under the lock: a push that waited behind a
		// newer one writes what that one wrote, not older addresses.
		addrs := *a.net.lan.push.Load()
		ctx, cancel := context.WithTimeout(a.ctx, time.Minute)
		defer cancel()
		err := a.net.mu.Do(ctx, func(ctx context.Context) error { return m.SetLAN(ctx, addrs) })
		if err != nil {
			log.Printf("network: telling your computers where this one listens on the LAN: %v", err)
		}
	}()
}

// NetLAN is how this kakel stands on the LAN, for Settings › Network.
type NetLAN struct {
	// Private says this computer has a private LAN address now; Home
	// that the network it is on is home, and Why why: "relay", kakel saw
	// the relay's LAN address on it, or "you", the user said so.
	Private, Home bool
	Why           string
	// Unknown says none of the networks it is on can be told apart from
	// others with the same prefix: no gateway named in full, so none
	// can be home. Unsupported says kakel doesn't listen on a home LAN
	// on this system yet.
	Unknown, Unsupported bool
	// Listening are where it listens for your kakels, as host:port.
	Listening []string
	// Serving says it serves the network now: Everything is on.
	Serving bool
	// Waiting says it waits for the user to say go on, past the
	// explanation of the Windows firewall's question, and Declined that
	// they said Not now to it.
	Waiting, Declined bool
	Problem           string
}

// netLANState is how this kakel stands on the LAN now.
func (a *app) netLANState() NetLAN {
	l := &a.net.lan
	out := NetLAN{Private: len(l.nets) > 0, Listening: slices.Clone(l.addrs), Problem: l.problem,
		Serving: a.netServes() && a.serving.server != nil, Waiting: l.asking, Declined: l.declined,
		Unknown: len(l.nets) > 0, Unsupported: !lanDirect}
	for _, n := range l.nets {
		if n.Known {
			out.Unknown = false
		}
		if l.kept.isHome(n) {
			out.Home = true
			if w := l.kept.why(n.Key); out.Why == "" || w != lanWhyRelay {
				out.Why = w
				if w == lanWhyFlag {
					out.Why = lanWhyYou
				}
			}
		}
	}
	return out
}

// netDirects are the LAN addresses the kakel of the network device
// listens on, as its device record says: only private addresses with a
// port. Any member writes its own record, so anything else is dropped
// unseen, or one could have every kakel open connections to any host,
// or look up any name.
func (a *app) netDirects(device string) []string {
	if a.net.m == nil {
		return nil
	}
	var out []string
	for _, s := range a.net.m.LANs()[device] {
		if lanDialable(s) {
			out = append(out, s)
		}
	}
	return out
}

// lanDialable reports whether s, from a device record, is an address a
// kakel may be reached at directly: an IP address and port, the address
// private (lanPrivate). A variable so a test can let loopback in.
var lanDialable = dialableLAN

func dialableLAN(s string) bool {
	ap, err := netip.ParseAddrPort(s)
	return err == nil && ap.Port() != 0 && lanPrivate(ap.Addr().Unmap())
}

// netWent keeps how the kakel at machine id was reached: direct, its LAN
// address, or "" through the relay.
func (a *app) netWent(id machines.ID, direct string) {
	if a.net.lan.paths == nil {
		a.net.lan.paths = map[machines.ID]netPath{}
	}
	a.net.lan.paths[id] = netPath{direct: direct}
	a.showNetwork()
	if direct != "" {
		log.Printf("network: reached %s directly, on the LAN at %s", a.machines.Name(id), direct)
	} else {
		log.Printf("network: reached %s through the hub", a.machines.Name(id))
	}
}

// pingKakels pings each kakel of the network connected to, for the round
// trip its card's chip shows.
func (a *app) pingKakels() {
	for id, p := range a.net.lan.paths {
		w := a.machines.Get(id).Window
		if w == nil {
			delete(a.net.lan.paths, id)
			continue
		}
		if p.pinging {
			continue
		}
		p.pinging = true
		a.net.lan.paths[id] = p
		win := w.Serve
		go func() {
			start := time.Now()
			err := win.Ping(pingPatience)
			rtt := time.Since(start)
			a.events <- func() {
				p, ok := a.net.lan.paths[id]
				if !ok {
					return
				}
				p.pinging = false
				was := p.rtt
				if err == nil && (a.machines.Get(id).Window == nil || a.machines.Get(id).Window.Serve == win) {
					p.rtt = rtt
				}
				a.net.lan.paths[id] = p
				if rttShown(was) == rttShown(p.rtt) {
					a.quiet = true
					return
				}
				a.showNetwork()
			}
		}()
	}
}

// rttShown is the round trip d as a chip says it.
func rttShown(d time.Duration) string {
	if d <= 0 {
		return ""
	}
	ms := d.Milliseconds()
	if ms < 1 {
		ms = 1
	}
	return strconv.FormatInt(ms, 10) + " ms"
}

// netFilesWindow opens a connection of its own to the kakel of the
// network at machine id for its files, when it is reached through the
// relay: a copy then has its own stream, and doesn't queue behind
// typing. It returns nil, with nothing to close, when it is reached
// directly, or isn't a kakel of the network.
func (a *app) netFilesWindow(id machines.ID) func(ctx context.Context) (*serve.Window, error) {
	device, ok := id.NetDevice()
	if !ok || a.machines.Get(id).Window == nil {
		return nil
	}
	if p, ok := a.net.lan.paths[id]; !ok || p.direct != "" {
		return nil
	}
	signIn, through, err := a.netReach(device)
	if err != nil {
		return nil
	}
	shown := a.machines.Name(id)
	forCopies := func(ctx context.Context) (net.Conn, error) { return through(relay.ForCopies(ctx)) }
	return func(ctx context.Context) (*serve.Window, error) {
		ctx, cancel := context.WithTimeout(ctx, time.Minute)
		defer cancel()
		r := remote.Reach{Addr: string(id), Shown: shown, Device: signIn, Through: forCopies, Known: knownWindows}
		win, err := remote.ReachWindow(ctx, r)
		if err != nil {
			return nil, fmt.Errorf("a stream of its own for the files on %s: %w", shown, err)
		}
		return win, nil
	}
}

// netKey reports whether key is one of the network's kakels in allowed.
func netKey(allowed *serve.Allowed, key ssh.PublicKey) bool {
	_, ok := allowed.Who(key)
	return ok
}

// lanRouteSuffix follows a relay's address in lanRoutes for the way it
// was reached at one of its own LAN addresses (netRelayLAN), beside the
// way it was reached at the address the roster names.
const lanRouteSuffix = " lan"

// lanRelayWithin is how long the relay is given to answer at one of its
// LAN addresses.
const lanRelayWithin = 5 * time.Second

// netRelayLAN tries the relay rl at the LAN addresses it said it listens
// on, over TCP at lans and, a hub, over UDP at hubLANs, off the program's
// goroutine. The roster may name it by a public name, which gives its
// public address even at home, and a hub is reached every way at once,
// loopback too for the kakel beside it: whichever way won the control
// socket may say nothing of the LAN. So each address at home is tried on
// its own, and this is how kakel learns it is on the relay's LAN (#507).
// Only an address in the prefix of a known network this computer is on now
// is tried, and only a connection whose certificate matched the roster's
// pin is noted, so a café with the same prefix makes nothing home. A
// network the relay was reached on so is home from the next look on
// (netLANSee).
func (a *app) netRelayLAN(ctx context.Context, m *netmember.Member, rl network.Relay, lans, hubLANs []string) {
	nets := lanNets()
	type way struct {
		at  string
		hub bool
	}
	var ways []way
	for _, s := range hubLANs {
		ways = append(ways, way{s, true})
	}
	for _, s := range lans {
		ways = append(ways, way{s, false})
	}
	for _, w := range ways {
		s := w.at
		if !lanDialable(s) {
			continue
		}
		at := netip.MustParseAddrPort(s).Addr().Unmap()
		if !slices.ContainsFunc(nets, func(n lanNet) bool { return n.Known && n.Prefix.Contains(at) }) {
			continue
		}
		var c *relay.NetworkClient
		if w.hub {
			c = m.ClientAtHome(rl, s)
		} else {
			c = m.ClientOf(network.Relay{Address: s, Pin: rl.Pin})
		}
		if c == nil {
			continue
		}
		c.Verified = a.netRouteTo(rl.Address + lanRouteSuffix)
		tctx, cancel := context.WithTimeout(ctx, lanRelayWithin)
		_, err := c.Rosters(tctx, math.MaxUint64)
		cancel()
		c.Close()
		if a.net.lan.routes.of(rl.Address+lanRouteSuffix) != nil {
			if err != nil {
				log.Printf("network: the hub at %s answered at %s on this computer's LAN, then: %v", rl.Where(), s, err)
			}
			a.netLANNudge()
			return
		}
		if err != nil {
			log.Printf("network: the hub at %s can't be reached at %s on this computer's LAN: %v", rl.Where(), s, err)
		}
	}
}
