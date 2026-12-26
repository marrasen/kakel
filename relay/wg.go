//go:build !js

package relay

import (
	"bufio"
	"context"
	"crypto/ecdh"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"net"
	"net/http"
	"net/netip"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"golang.zx2c4.com/wireguard/conn"
	"golang.zx2c4.com/wireguard/device"

	"github.com/marrasen/kakel/network"
)

// WireGuard in the network relay (review/phones-plan.md, "The relay"):
// phones with the stock WireGuard app are its peers, one per phone in
// the newest roster, and reach the addresses of the roster's map
// through the stack in memory (wgstack.go).

// WireGuardKeyFile is where a network relay keeps its WireGuard private
// key, beside its TLS key. Losing it means every phone scans its code
// again, so it is kept across starts and certificate replacements.
const WireGuardKeyFile = "wireguard_key"

// netWireGuard is the door that answers the relay's WireGuard key and
// port, to admin kakels: they write them into the roster.
const netWireGuard = "wireguard"

const (
	// wgWatchEvery is how often the relay reads its peers' handshakes
	// and endpoints, to log them, and to tell a phone's first handshake
	// at once.
	wgWatchEvery = time.Second
	// wgStatusEvery is how often admin kakels are sent the phones'
	// status (EventPhones), besides at a phone's first handshake.
	wgStatusEvery = 15 * time.Second
	// wgQuiet is how long a phone sends nothing before its next
	// handshake is logged again.
	wgQuiet = 2 * time.Minute
	// wgErrEvery is how often one kind of wireguard-go error may be
	// logged: a busy phone whose packets fail would fill the log.
	wgErrEvery = time.Minute
)

// The tunnel's addresses on the relay's side: its own, and the range
// the phones open.
var (
	tunnelSelf  = netip.MustParseAddr("10.98.99.1")
	tunnelRange = netip.MustParsePrefix(network.ServicesRange)
)

// WireGuardInfo is what the wireguard door answers: the relay's
// WireGuard public key, and the UDP port it listens on.
type WireGuardInfo struct {
	Key  []byte `json:"key"`
	Port int    `json:"port"`
	// Door is the door key of the hub beside WireGuard, on the same
	// port; none when the relay runs no hub (-network-quic=false, or a
	// relay from before hubs).
	Door []byte `json:"door,omitempty"`
	// LAN are where the hub answers on its LANs, as ip:port: never in the
	// roster, so an admin kakel hands them on in invites.
	LAN []string `json:"lan,omitempty"`
	// Hosts are the public names the relay was given (-network-host).
	Hosts []string `json:"hosts,omitempty"`
}

// relayWG is a network relay's WireGuard: the device, its stack, and
// the phone peers it holds.
type relayWG struct {
	pub   [32]byte
	dev   *device.Device
	stack *WGStack
	// bound is where it listens, as bound: the port is never 0.
	bound netip.AddrPort
	logf  func(format string, args ...any)
	stop  chan struct{}
	once  sync.Once

	// mu keeps the roster syncs in order, one at a time. It is taken
	// before the server's mu, never while holding it.
	mu sync.Mutex
	// peers are the phone peers set, by WireGuard key.
	peers map[[32]byte]wgPeer
	// why is why it serves no phones, "" while it serves them; said
	// says it was logged.
	why  string
	said bool
	// unsure says a failed IpcSet left the device's peers unknown: the
	// next sync sets them all again, in place of whatever it holds.
	unsure bool
	// retrying says a sync after a failed IpcSet is set to run, so
	// failures meanwhile set no more of them; retryAfter is how long
	// after the failure it runs: wgRetryAfter, shorter in a test.
	retrying   bool
	retryAfter time.Duration
	// ipcSet is dev.IpcSet; tests make it fail.
	ipcSet func(string) error
	// tests are the wgtest peers, by key (wgtest.go). The phones' diff
	// never touches them.
	tests map[[32]byte]*wgTest
	// testLife is how long a wgtest peer lives: wgTestLife, shorter in
	// a test.
	testLife time.Duration
	// logs keeps the phones' lines to one a minute each (wgcarry.go).
	logs wgLogs
	// carries are the phones' connections being brought to their kakels,
	// or open there (wgcarry.go), and carryMu keeps them.
	carryMu sync.Mutex
	carries map[*wgCarry]struct{}
	// carriesTo counts them by kakel, by device ID; pagesBy counts those of
	// kakel's page by phone, and pagesTo by kakel.
	carriesTo        map[string]int
	pagesBy, pagesTo map[string]int
	// dns counts the name server's answers for the log (wgdns.go).
	dns dnsCounts
	// forwards are the names being looked up outside the map now.
	forwards dnsForwards
	// pages serves the relay's own pages to phones (wgpage.go), and
	// kakelPages kakel's page (wgkakel.go).
	pages, kakelPages *wgPages
	// asks are the start page's questions to the kakels (wgpage.go).
	asks wgAsks
	// hub is QUIC for the kakels on the same port, nil without it
	// (hubserve.go).
	hub *hub
}

// wgPeer is a phone peer: its ID in the roster, and its address.
type wgPeer struct {
	id   string
	addr netip.Addr
}

// StartWireGuard runs WireGuard for phones on listen, a UDP host:port
// as 127.0.0.1:51820 or :51820, with the key kept in the relay's -dir.
// Its peers are the newest roster's phones, from the roster on disk
// until a kakel pushes a newer one. It returns where it listens, with
// the port it bound.
func (s *NetworkServer) StartWireGuard(listen string) (netip.AddrPort, error) {
	return s.startWireGuard(listen, nil)
}

// wrapBind, when not nil, is put round the socket by a test.
var wrapBind func(conn.Bind) conn.Bind

// startWireGuard runs WireGuard on listen, and with a door QUIC beside it
// (StartHub).
func (s *NetworkServer) startWireGuard(listen string, door *hubDoor) (netip.AddrPort, error) {
	host, portText, err := net.SplitHostPort(listen)
	if err != nil {
		return netip.AddrPort{}, fmt.Errorf("-wireguard-listen %q: give host:port, as :51820", listen)
	}
	port, err := strconv.ParseUint(portText, 10, 16)
	if err != nil {
		return netip.AddrPort{}, fmt.Errorf("-wireguard-listen %q: %q is not a port", listen, portText)
	}
	var ip netip.Addr
	if host != "" {
		if ip, err = netip.ParseAddr(host); err != nil {
			return netip.AddrPort{}, fmt.Errorf("-wireguard-listen %q: give an address, not a name, or none for every address", listen)
		}
		ip = ip.Unmap()
	}
	priv, pub, err := wireGuardKey(filepath.Join(s.dir, WireGuardKeyFile), s.logf)
	if err != nil {
		return netip.AddrPort{}, err
	}
	w := &relayWG{pub: pub, logf: s.logf, stop: make(chan struct{}), peers: map[[32]byte]wgPeer{},
		tests: map[[32]byte]*wgTest{}, testLife: wgTestLife, retryAfter: wgRetryAfter}
	w.pages, w.kakelPages = newWGPages(s, false), newWGPages(s, true)
	w.stack, err = NewWGStack(WGStackConfig{Self: tunnelSelf, Range: tunnelRange, Also: []netip.Prefix{kakelRange}, TCP: s.wgTCP, Logf: s.logf,
		PhoneConns: WGPhoneConns, PhoneBigConns: WGPhoneBigConns, PhoneRate: WGPhoneRate, PhoneBurst: WGPhoneBurst, DNSRate: WGDNSRate})
	if err != nil {
		return netip.AddrPort{}, err
	}
	// No host, 0.0.0.0 or :: listens on every address, IPv4 and IPv6,
	// with wireguard-go's ordinary bind: it answers from the address a
	// phone sent to, and sends in batches, where the system can. One named
	// address listens on that address only.
	//
	// Never conn.NewDefaultBind: on Windows that is registered I/O, which
	// frees the memory datagrams land in before it closes the socket. One
	// that lands then takes the whole program down (0xc0000374).
	var bind conn.Bind
	switch {
	case ip.IsValid() && !ip.IsUnspecified():
		bind = &hostBind{host: ip, quic: door != nil}
	case door != nil:
		// Its answers have to come from where a kakel called.
		bind = &everyBind{}
	default:
		bind = conn.NewStdNetBind()
	}
	if wrapBind != nil {
		bind = wrapBind(bind)
	}
	var shared *hubBind
	if door != nil {
		shared = newHubBind(bind, door)
		bind = shared
	}
	errs := &wgErrLog{logf: s.logf, last: map[string]time.Time{}}
	logger := &device.Logger{Verbosef: device.DiscardLogf, Errorf: errs.errorf}
	w.dev = device.NewDevice(w.stack, bind, logger)
	w.ipcSet = w.dev.IpcSet
	fail := func(err error) (netip.AddrPort, error) {
		w.dev.Close()
		return netip.AddrPort{}, err
	}
	if err := w.dev.IpcSet(fmt.Sprintf("private_key=%s\nlisten_port=%d\n", hex.EncodeToString(priv[:]), port)); err != nil {
		return fail(fmt.Errorf("WireGuard on %s: %w", listen, err))
	}
	if err := w.dev.Up(); err != nil {
		return fail(fmt.Errorf("WireGuard on UDP %s: %w", listen, err))
	}
	asked := port
	got, err := w.dev.IpcGet()
	if err != nil {
		return fail(fmt.Errorf("WireGuard on %s: %w", listen, err))
	}
	for line := range strings.SplitSeq(got, "\n") {
		if v, ok := strings.CutPrefix(line, "listen_port="); ok {
			if n, err := strconv.ParseUint(v, 10, 16); err == nil {
				port = n
			}
		}
	}
	if port == 0 {
		return fail(fmt.Errorf("WireGuard on %s: it bound no port", listen))
	}
	if asked != 0 && port != asked {
		return fail(fmt.Errorf("WireGuard on %s: it bound UDP port %d instead", listen, port))
	}
	if !ip.IsValid() {
		ip = netip.IPv6Unspecified()
	}
	w.bound = netip.AddrPortFrom(ip, uint16(port))
	if shared != nil {
		if w.hub, err = newHub(s, w, shared, w.bound, priv[:]); err != nil {
			return fail(fmt.Errorf("QUIC on UDP %s: %w", listen, err))
		}
	}

	s.mu.Lock()
	if s.closed || s.wg != nil {
		s.mu.Unlock()
		if w.hub != nil {
			_ = w.hub.Close()
		}
		return fail(errors.New("WireGuard: the hub is closed, or runs WireGuard already"))
	}
	s.wg = w
	s.followDoorLocked(s.rosters.newest())
	s.mu.Unlock()
	s.syncPhones(" from its stored roster")
	go s.watchPhones(w)
	go s.countNames(w)
	if w.hub != nil {
		go w.hub.run()
	}
	return w.bound, nil
}

// WireGuardKey is the relay's WireGuard public key, and false when it
// runs no WireGuard.
func (s *NetworkServer) WireGuardKey() ([32]byte, bool) {
	w := s.wireGuard()
	if w == nil {
		return [32]byte{}, false
	}
	return w.pub, true
}

// wireGuard is the relay's WireGuard, nil when it runs none.
func (s *NetworkServer) wireGuard() *relayWG {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.wg
}

// close stops WireGuard: every phone's connections end.
func (w *relayWG) close() {
	w.once.Do(func() {
		close(w.stop)
		// QUIC first: it says goodbye through WireGuard's socket.
		if w.hub != nil {
			_ = w.hub.Close()
		}
		// Closing the device closes its stack too.
		w.dev.Close()
		w.pages.close()
		w.kakelPages.close()
	})
}

// wgTCP decides a phone's new TCP connection. A wgtest peer reaches
// only the relay's own test page; a phone, the kakel its address is
// mapped to (wgcarry.go). A test may serve phones itself.
func (s *NetworkServer) wgTCP(req *WGRequest) {
	if wgTestRange.Contains(req.From.Addr()) {
		if req.To == wgTestPageAt {
			serveTestPage(req)
			return
		}
		req.s.logRefused(req.From.Addr(), "hub: WireGuard: reset %s → %s: a test peer reaches only %s",
			req.From, req.To, wgTestPageAt)
		req.Reset()
		return
	}
	if s.wgServe != nil {
		s.wgServe(req)
		return
	}
	s.wgPhone(req)
}

// wgErrLog logs wireguard-go's errors, each format at most once every
// wgErrEvery.
type wgErrLog struct {
	logf func(format string, args ...any)
	mu   sync.Mutex
	last map[string]time.Time
}

func (l *wgErrLog) errorf(format string, args ...any) {
	now := time.Now()
	l.mu.Lock()
	if t, ok := l.last[format]; ok && now.Sub(t) < wgErrEvery {
		l.mu.Unlock()
		return
	}
	// The formats are wireguard-go's own, a few dozen at most, but keep
	// the map small all the same.
	if len(l.last) >= 256 {
		for f, t := range l.last {
			if now.Sub(t) >= wgErrEvery {
				delete(l.last, f)
			}
		}
	}
	l.last[format] = now
	l.mu.Unlock()
	l.logf("hub: WireGuard: "+format+" (like errors are left out for a minute)", args...)
}

// wireGuardKey reads the private key kept at path, or makes one and
// keeps it there the first time, and returns it with its public half.
// A file there that holds no key is an error, never written over: the
// phones' codes name the key it held. A file others may read is logged.
func wireGuardKey(path string, logf func(format string, args ...any)) (priv, pub [32]byte, err error) {
	b, err := os.ReadFile(path)
	switch {
	case err == nil:
		// Windows keeps no such mode bits: there the folder's access
		// list guards the key.
		if fi, serr := os.Stat(path); serr == nil && runtime.GOOS != "windows" && fi.Mode().Perm()&0o077 != 0 {
			logf("hub: %s may be read by others (mode %04o): anybody who reads it can pose as this hub to every phone."+
				" Make it 0600: chmod 600 %s", path, fi.Mode().Perm(), path)
		}
		raw, derr := base64.StdEncoding.DecodeString(strings.TrimSpace(string(b)))
		if derr != nil || len(raw) != 32 {
			return priv, pub, fmt.Errorf("%s holds no WireGuard key. Put back the one it held,"+
				" or move it away to make a new one: every phone then needs this hub's code again,"+
				" and an admin kakel says so in Settings › Network › Every hub, in order: This hub's WireGuard key changed", path)
		}
		k, kerr := ecdh.X25519().NewPrivateKey(raw)
		if kerr != nil {
			return priv, pub, fmt.Errorf("%s: %w", path, kerr)
		}
		copy(priv[:], raw)
		copy(pub[:], k.PublicKey().Bytes())
		return priv, pub, nil
	case !errors.Is(err, fs.ErrNotExist):
		return priv, pub, err
	}
	k, err := ecdh.X25519().GenerateKey(rand.Reader)
	if err != nil {
		return priv, pub, err
	}
	copy(priv[:], k.Bytes())
	copy(pub[:], k.PublicKey().Bytes())
	if err := writeWhole(path, []byte(base64.StdEncoding.EncodeToString(priv[:])+"\n")); err != nil {
		return priv, pub, fmt.Errorf("keep the WireGuard key: %w", err)
	}
	return priv, pub, nil
}

// wgResetsOut is how long a peer whose connections were cut stays before
// it goes: WireGuard drops what is still queued for a peer it removes, and
// doesn't say when a packet is out. A phone that missed the reset would
// wait on a connection that is gone. A handshake it makes meanwhile gives it
// nothing: the stack refuses its new connections until the peer is gone
// (Refuse), and the session goes with the peer. The roster alone wouldn't:
// a phone with a new key keeps its address, so the old key looks the same.
const wgResetsOut = 100 * time.Millisecond

// wgRetryAfter is how long after a failed IpcSet the relay sets every
// peer again.
const wgRetryAfter = 30 * time.Second

// retrySoon has the phones' peers set again in w.retryAfter, after a
// failed IpcSet: not only at the next roster, as a phone removed or a
// test peer ended meanwhile may keep its peer until then. One sync is
// set at a time. Called with w.mu held.
func (s *NetworkServer) retrySoon(w *relayWG) {
	if w.retrying {
		return
	}
	w.retrying = true
	time.AfterFunc(w.retryAfter, func() {
		w.mu.Lock()
		w.retrying = false
		w.mu.Unlock()
		select {
		case <-w.stop:
		default:
			s.syncPhones(" after a failed set")
		}
	})
}

// syncPhones makes the relay's phone peers those of the newest roster:
// it adds the phones new to it, removes the ones gone or with a new key
// or address, and cuts their connections. Phones it keeps are not
// touched, so their sessions stay up, and so do their connections but for
// those the roster no longer allows (endCarries). when ends the log line,
// as " from its stored roster" at start.
//
// The peers are worked out under s.mu; the WireGuard calls run after
// it is released, so a slow one never holds up the relay's doors.
func (s *NetworkServer) syncPhones(when string) {
	w := s.wireGuard()
	if w == nil {
		return
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	s.mu.Lock()
	want, why := s.phonePeersLocked(w.pub)
	names := why == "" && namesWanted(s.rosters.newest())
	s.mu.Unlock()
	defer s.setNames(w, names)
	s.endCarries(w)

	var uapi strings.Builder
	var cut []netip.Addr
	var added, gone []string
	if w.unsure {
		// Every wanted peer is set again, below, and every other peer
		// the device holds goes, but for the test peers, which are set
		// again too. Peers set again in place keep their sessions:
		// replace_peers would drop every phone's and test's.
		got, err := w.dev.IpcGet()
		if err != nil {
			uapi.WriteString("replace_peers=true\n")
		} else {
			for k := range readPeers(got) {
				_, wanted := want[k]
				_, had := w.peers[k]
				if !wanted && !had && w.tests[k] == nil {
					fmt.Fprintf(&uapi, "public_key=%s\nremove=true\n", hex.EncodeToString(k[:]))
				}
			}
		}
		for k, t := range w.tests {
			if _, phone := want[k]; !phone {
				fmt.Fprintf(&uapi, "public_key=%s\nreplace_allowed_ips=true\nallowed_ip=%s/32\n", hex.EncodeToString(k[:]), t.addr)
			}
		}
	}
	for k, p := range w.peers {
		if q, ok := want[k]; ok && q.addr == p.addr {
			continue
		}
		fmt.Fprintf(&uapi, "public_key=%s\nremove=true\n", hex.EncodeToString(k[:]))
		cut = append(cut, p.addr)
		gone = append(gone, phoneLabel(p))
	}
	for k, p := range want {
		q, ok := w.peers[k]
		if ok && q.addr == p.addr && !w.unsure {
			continue
		}
		// A test peer with a phone's key gives way to the phone: its
		// test address goes, and its timer leaves the phone alone.
		if t := w.tests[k]; t != nil {
			delete(w.tests, k)
			t.timer.Stop()
			cut = append(cut, t.addr)
		}
		fmt.Fprintf(&uapi, "public_key=%s\nreplace_allowed_ips=true\nallowed_ip=%s/32\n", hex.EncodeToString(k[:]), p.addr)
		if !ok || q.addr != p.addr {
			added = append(added, phoneLabel(p))
		}
	}
	// A phone that left, or took a new key or address, keeps nothing it
	// had open: cut while its peer is still there, so the resets reach
	// it, and again after. It opens none meanwhile.
	w.stack.Refuse(cut...)
	n := w.stack.CloseFrom(cut...)
	if len(cut) > 0 {
		select {
		case <-time.After(wgResetsOut):
		case <-w.stop:
		}
	}
	if uapi.Len() > 0 {
		if err := w.ipcSet(uapi.String()); err != nil {
			s.logf("hub: WireGuard: set the phones' peers: %v; every peer is set again in %v", err, w.retryAfter)
			// What the device holds is unsure now: some lines may have
			// taken, some not. The next sync replaces every peer.
			w.unsure = true
			// Try again soon, not only at the next roster: a phone
			// removed meanwhile may keep its peer until then.
			s.retrySoon(w)
		} else {
			w.unsure = false
		}
		w.peers = want
	} else if w.unsure {
		// Nothing to set: the device was read above and holds what it
		// should.
		w.unsure = false
	}
	n += w.stack.CloseFrom(cut...)
	if !w.unsure {
		// After a failed set a peer may still be there, with its old key:
		// its address stays refused until a set takes.
		w.stack.RefuseNone()
	}
	slices.Sort(gone)
	slices.Sort(added)
	for _, p := range gone {
		s.logf("hub: WireGuard: phone %s is a peer no more", p)
	}
	if n > 0 {
		s.logf("hub: WireGuard: cut %d connections of phones that left", n)
	}
	for _, p := range added {
		s.logf("hub: WireGuard: phone %s is a peer", p)
	}
	switch {
	case why != "" && (why != w.why || !w.said):
		s.logf("hub: WireGuard serves no phones%s: %s", when, why)
	case why == "" && (w.why != "" || !w.said || len(added)+len(gone) > 0 || when != ""):
		s.logf("hub: WireGuard serves %s%s", countPhones(len(w.peers)), when)
	}
	w.why, w.said = why, true
}

// phoneLabel names a phone in the log: its ID's start and its address.
func phoneLabel(p wgPeer) string {
	return network.IDPrefix(p.id) + "… at " + p.addr.String()
}

// countPhones is "1 phone" or "n phones".
func countPhones(n int) string {
	if n == 1 {
		return "1 phone"
	}
	return strconv.Itoa(n) + " phones"
}

// phonePeersLocked are the phone peers the relay should have, by key,
// and why it should have none when that is so: it finds itself in the
// newest roster by its certificate's pin, and serves phones only while
// its entry there names its own WireGuard key.
func (s *NetworkServer) phonePeersLocked(own [32]byte) (map[[32]byte]wgPeer, string) {
	want := map[[32]byte]wgPeer{}
	newest := s.rosters.newest()
	if newest == nil {
		return want, "the hub holds no roster yet"
	}
	i := slices.IndexFunc(newest.Relays, func(rl network.Relay) bool { return string(rl.Pin) == string(s.cur.pin) })
	if i < 0 {
		return want, "the newest roster does not list this hub"
	}
	rw := newest.Relays[i].WireGuard
	switch {
	case !rw.LiveWG():
		return want, "this hub's entry in the roster has no WireGuard key yet. An admin kakel adds it:" +
			" Settings › Network › Every hub, in order › Add to the network"
	case string(rw.Key) != string(own[:]):
		return want, fmt.Sprintf("the roster names another WireGuard key for this hub (%s), not its own (%s)."+
			" If its %s was lost or replaced, an admin kakel says so: This hub's WireGuard key changed",
			base64.StdEncoding.EncodeToString(rw.Key), base64.StdEncoding.EncodeToString(own[:]), WireGuardKeyFile)
	}
	for _, p := range newest.LivePhones() {
		var k [32]byte
		copy(k[:], p.WireGuard)
		if k == own {
			continue
		}
		want[k] = wgPeer{id: p.ID, addr: p.Addr}
	}
	return want, ""
}

// peerSeen is what the watch last read of a peer.
type peerSeen struct {
	handshake time.Time
	endpoint  string
	rx, tx    uint64
	// rxAt is when rx last grew.
	rxAt time.Time
}

// phoneMoves are the phones' changes of endpoint, by key, kept to one line
// a minute for each phone about its address, and one about its port alone:
// whoever holds a phone's code can change either as often as they like.
type phoneMoves map[[32]byte]phoneMove

// phoneMove is where a phone was last seen, and what there is to say of it.
type phoneMove struct {
	endpoint string
	// moves counts the changes since a line last said where the phone is,
	// and said and portSaid are when one said so for a new address, and for
	// a new port alone.
	moves          int
	said, portSaid time.Time
	// hosts are the addresses it was at since the last line, without their
	// ports, the first phoneMoveHosts of them, and more counts the times it
	// came to another.
	hosts []string
	more  int
}

// phoneMoveHosts is how many addresses one line about a phone names besides
// the one it is at. An address that came and went is the one to look at: a
// stranger with a copy of the code.
const phoneMoveHosts = 5

// came notes the phone k at endpoint, which the log has just said.
func (m phoneMoves) came(k [32]byte, endpoint string) {
	v := m[k]
	m[k] = phoneMove{endpoint: endpoint, said: v.said, portSaid: v.portSaid}
}

// hostOf is endpoint without its port.
func hostOf(endpoint string) string {
	if at, err := netip.ParseAddrPort(endpoint); err == nil {
		return at.Addr().String()
	}
	return endpoint
}

// saw notes the phone k, called p, at endpoint at now, and returns the
// line that is due about its moves, or "". One held back comes once its
// minute is over, so the log always ends on where the phone is, and names
// each address it was at meanwhile, up to phoneMoveHosts.
func (m phoneMoves) saw(k [32]byte, p wgPeer, endpoint string, now time.Time) string {
	v := m[k]
	host := hostOf(endpoint)
	if v.endpoint != "" && endpoint != v.endpoint {
		v.moves++
		if was := hostOf(v.endpoint); was != host {
			// The one it left too: a line before may have named only that.
			for _, h := range []string{was, host} {
				switch {
				case slices.Contains(v.hosts, h):
				case len(v.hosts) <= phoneMoveHosts:
					v.hosts = append(v.hosts, h)
				case h == host:
					v.more++
				}
			}
		}
	}
	v.endpoint = endpoint
	said := &v.said
	if len(v.hosts) == 0 {
		said = &v.portSaid
	}
	if v.moves == 0 || now.Sub(*said) < wgLogEvery {
		m[k] = v
		return ""
	}
	*said = now
	line := fmt.Sprintf("phone %s now from %s", phoneLabel(p), endpoint)
	if v.moves > 1 {
		line += fmt.Sprintf(", after %d moves since this was last said", v.moves)
	}
	if v.more > 0 && !slices.Contains(v.hosts, host) {
		// The one it is at now is among those.
		v.more--
	}
	others := slices.DeleteFunc(v.hosts, func(h string) bool { return h == host })
	if over := len(others) - phoneMoveHosts; over > 0 {
		others = others[:phoneMoveHosts]
		v.more += over
	}
	if len(others) > 0 {
		line += "; before that from " + strings.Join(others, ", ")
	}
	switch {
	case v.more == 1:
		line += ", and once more from another"
	case v.more > 1:
		line += fmt.Sprintf(", and %d more times from others", v.more)
	}
	v.moves, v.hosts, v.more = 0, nil, 0
	m[k] = v
	return line
}

// watchPhones reads the phones' handshakes and endpoints every
// wgWatchEvery until WireGuard stops, and logs a phone's handshake after
// wgQuiet without a word from it, and its changes of endpoint, a line or
// two a minute (phoneMoves).
func (s *NetworkServer) watchPhones(w *relayWG) {
	t := time.NewTicker(wgWatchEvery)
	defer t.Stop()
	seen := map[[32]byte]peerSeen{}
	moves := phoneMoves{}
	var sent time.Time
	for {
		select {
		case <-w.stop:
			return
		case <-t.C:
		}
		got, err := w.dev.IpcGet()
		if err != nil {
			continue
		}
		w.mu.Lock()
		peers := make(map[[32]byte]wgPeer, len(w.peers))
		for k, p := range w.peers {
			peers[k] = p
		}
		w.mu.Unlock()
		now := time.Now()
		next := map[[32]byte]peerSeen{}
		first := false
		for k, cur := range readPeers(got) {
			p, ok := peers[k]
			if !ok {
				continue
			}
			was, known := seen[k]
			first = first || !cur.handshake.IsZero() && was.handshake.IsZero()
			if cur.handshake.After(was.handshake) && (!known || was.handshake.IsZero() || now.Sub(was.rxAt) >= wgQuiet) {
				s.logf("hub: WireGuard: phone %s in from %s", phoneLabel(p), cur.endpoint)
				moves.came(k, cur.endpoint)
				s.sawFromAt(cur.endpoint, p.id)
			} else if line := moves.saw(k, p, cur.endpoint, now); line != "" {
				s.logf("hub: WireGuard: %s", line)
			}
			cur.rxAt = was.rxAt
			if !known || cur.rx > was.rx {
				cur.rxAt = now
			}
			next[k] = cur
		}
		seen = next
		for k := range moves {
			if _, ok := next[k]; !ok {
				delete(moves, k)
			}
		}
		if first || now.Sub(sent) >= wgStatusEvery {
			sent = now
			s.sendPhones(phoneStatus(peers, next))
		}
	}
}

// PhoneStatus is one phone's line in EventPhones: its ID, the WireGuard
// public key the rest is about (in base64, as a phone may get a new one),
// its last handshake (Unix seconds, 0 for none yet), where it last sent
// from, and the bytes it sent the relay (Rx) and the relay sent it (Tx).
type PhoneStatus struct {
	ID        string `json:"id"`
	Key       string `json:"key,omitempty"`
	Handshake int64  `json:"handshake,omitempty"`
	Endpoint  string `json:"endpoint,omitempty"`
	Rx        uint64 `json:"rx"`
	Tx        uint64 `json:"tx"`
}

// phoneStatus is each phone peer's status, in ID order.
func phoneStatus(peers map[[32]byte]wgPeer, seen map[[32]byte]peerSeen) []PhoneStatus {
	out := make([]PhoneStatus, 0, len(peers))
	for k, p := range peers {
		st := PhoneStatus{ID: p.id, Key: base64.StdEncoding.EncodeToString(k[:])}
		if cur, ok := seen[k]; ok {
			if !cur.handshake.IsZero() {
				st.Handshake = cur.handshake.Unix()
			}
			st.Endpoint, st.Rx, st.Tx = cur.endpoint, cur.rx, cur.tx
		}
		out = append(out, st)
	}
	slices.SortFunc(out, func(a, b PhoneStatus) int { return strings.Compare(a.ID, b.ID) })
	return out
}

// sendPhones keeps the phones' status, and sends it to the admin
// kakels whose control socket said phones=1.
func (s *NetworkServer) sendPhones(st []PhoneStatus) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.phones = st
	for id, ctl := range s.controls {
		if ctl.phones && s.adminLocked(id) {
			s.sendLocked(ctl, NetEvent{Event: EventPhones, Phones: st})
		}
	}
}

// adminLocked reports whether the newest roster holds the device id as
// an admin.
func (s *NetworkServer) adminLocked(id string) bool {
	newest := s.rosters.newest()
	if newest == nil {
		return false
	}
	return slices.ContainsFunc(newest.Devices, func(d network.Device) bool { return d.ID == id && d.Role == network.RoleAdmin })
}

// readPeers reads each peer's handshake, endpoint and bytes received
// from what IpcGet says.
func readPeers(got string) map[[32]byte]peerSeen {
	out := map[[32]byte]peerSeen{}
	var k [32]byte
	var cur *peerSeen
	var sec, nsec int64
	flush := func() {
		if cur != nil {
			if sec != 0 || nsec != 0 {
				cur.handshake = time.Unix(sec, nsec)
			}
			out[k] = *cur
		}
	}
	sc := bufio.NewScanner(strings.NewReader(got))
	for sc.Scan() {
		key, v, _ := strings.Cut(sc.Text(), "=")
		switch key {
		case "public_key":
			flush()
			cur, sec, nsec = nil, 0, 0
			if b, err := hex.DecodeString(v); err == nil && len(b) == 32 {
				copy(k[:], b)
				cur = &peerSeen{}
			}
		case "endpoint":
			if cur != nil {
				cur.endpoint = v
			}
		case "last_handshake_time_sec":
			sec, _ = strconv.ParseInt(v, 10, 64)
		case "last_handshake_time_nsec":
			nsec, _ = strconv.ParseInt(v, 10, 64)
		case "rx_bytes":
			if cur != nil {
				cur.rx, _ = strconv.ParseUint(v, 10, 64)
			}
		case "tx_bytes":
			if cur != nil {
				cur.tx, _ = strconv.ParseUint(v, 10, 64)
			}
		}
	}
	flush()
	return out
}

// serveWireGuard answers the relay's WireGuard key and port, to an
// admin kakel, which writes them into the roster.
func (s *NetworkServer) serveWireGuard(w http.ResponseWriter, r *http.Request, c caller) {
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", "GET")
		http.Error(w, "wireguard takes GET", http.StatusMethodNotAllowed)
		return
	}
	if !c.isAdmin() {
		http.Error(w, "only an admin kakel asks for the hub's WireGuard key", http.StatusForbidden)
		return
	}
	wg := s.wireGuard()
	if wg == nil {
		http.Error(w, "this hub runs no WireGuard: start it with -wireguard-listen", http.StatusNotFound)
		return
	}
	info := WireGuardInfo{Key: wg.pub[:], Port: int(wg.bound.Port())}
	if wg.hub != nil {
		info.Door = s.DoorKey()
		info.LAN = lanAddrs(net.UDPAddrFromAddrPort(wg.bound))
		s.mu.Lock()
		info.Hosts = slices.Clone(s.hubHosts)
		s.mu.Unlock()
	}
	answerJSON(w, http.StatusOK, info.cut())
}

// WireGuard asks the relay for its WireGuard key and port. Only an
// admin kakel may. A relay that runs no WireGuard answers an error.
func (c *NetworkClient) WireGuard(ctx context.Context) (WireGuardInfo, error) {
	var out WireGuardInfo
	if _, err := c.do(ctx, http.MethodGet, netWireGuard, nil, &out); err != nil {
		return WireGuardInfo{}, err
	}
	if len(out.Key) != 32 || out.Port < 1 || out.Port > 65535 || len(out.Door) != 0 && len(out.Door) != DoorKeyBytes {
		return WireGuardInfo{}, fmt.Errorf("hub %s: a garbled WireGuard key or port", c.where())
	}
	// A relay of this branch's first days said every LAN address it had,
	// as many as a computer with Docker's bridges has: the first ones
	// are kept.
	return out.cut(), nil
}

// cut keeps the first network.MostInviteLAN LAN addresses and the first
// network.MostHubHosts names, as many as an invite and the roster take.
func (i WireGuardInfo) cut() WireGuardInfo {
	i.LAN = i.LAN[:min(len(i.LAN), network.MostInviteLAN)]
	i.Hosts = i.Hosts[:min(len(i.Hosts), network.MostHubHosts)]
	return i
}

// hostBind is WireGuard's UDP socket on one address, as -wireguard-listen
// 127.0.0.1:51820 asks, or on every address of one family, for 0.0.0.0
// or ::. wireguard-go's own bind listens on every address of both.
type hostBind struct {
	host netip.Addr
	// quic says a hub's QUIC shares the socket, which then gets large
	// buffers, as everyBind's do.
	quic bool
	mu   sync.Mutex
	c    *net.UDPConn
}

func (b *hostBind) Open(port uint16) ([]conn.ReceiveFunc, uint16, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.c != nil {
		return nil, 0, conn.ErrBindAlreadyOpen
	}
	// One family only: "udp" on 0.0.0.0 would take [::] too.
	family := "udp6"
	if b.host.Is4() {
		family = "udp4"
	}
	lc := net.ListenConfig{Control: alone}
	pc, err := lc.ListenPacket(context.Background(), family, netip.AddrPortFrom(b.host, port).String())
	if err != nil {
		return nil, 0, err
	}
	c := pc.(*net.UDPConn)
	if b.quic {
		_ = c.SetReadBuffer(hubBuffer)
		_ = c.SetWriteBuffer(hubBuffer)
	}
	b.c = c
	recv := func(packets [][]byte, sizes []int, eps []conn.Endpoint) (int, error) {
		n, from, err := c.ReadFromUDPAddrPort(packets[0])
		if err != nil {
			return 0, err
		}
		sizes[0] = n
		eps[0] = hostEndpoint(netip.AddrPortFrom(from.Addr().Unmap(), from.Port()))
		return 1, nil
	}
	return []conn.ReceiveFunc{recv}, uint16(c.LocalAddr().(*net.UDPAddr).Port), nil
}

func (b *hostBind) Close() error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.c == nil {
		return nil
	}
	err := b.c.Close()
	b.c = nil
	return err
}

func (b *hostBind) SetMark(uint32) error { return nil }

func (b *hostBind) Send(bufs [][]byte, ep conn.Endpoint) error {
	to, ok := ep.(hostEndpoint)
	if !ok {
		return conn.ErrWrongEndpointType
	}
	b.mu.Lock()
	c := b.c
	b.mu.Unlock()
	if c == nil {
		return net.ErrClosed
	}
	for _, p := range bufs {
		if _, err := c.WriteToUDPAddrPort(p, netip.AddrPort(to)); err != nil {
			return err
		}
	}
	return nil
}

func (b *hostBind) ParseEndpoint(s string) (conn.Endpoint, error) {
	a, err := netip.ParseAddrPort(s)
	if err != nil {
		return nil, err
	}
	return hostEndpoint(netip.AddrPortFrom(a.Addr().Unmap(), a.Port())), nil
}

func (b *hostBind) BatchSize() int { return 1 }

// hostEndpoint is a phone's address and port, as hostBind sees it.
type hostEndpoint netip.AddrPort

func (e hostEndpoint) ClearSrc()           {}
func (e hostEndpoint) SrcToString() string { return "" }
func (e hostEndpoint) DstToString() string { return netip.AddrPort(e).String() }
func (e hostEndpoint) DstToBytes() []byte {
	b, _ := netip.AddrPort(e).MarshalBinary()
	return b
}
func (e hostEndpoint) DstIP() netip.Addr { return netip.AddrPort(e).Addr() }
func (e hostEndpoint) SrcIP() netip.Addr { return netip.Addr{} }
