package app

import (
	"cmp"
	"context"
	"crypto/ed25519"
	"errors"
	"fmt"
	"log"
	"net"
	"net/netip"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/marrasen/kakel/netmember"
	"github.com/marrasen/kakel/network"
	"github.com/marrasen/kakel/relay"
)

// A relay's hub: kakels in over UDP, on the port phones use
// (review/network-from-nothing-plan.md, "Moving from today").

type (
	// NetworkRelayHub puts the hub of the relay at Relay in the roster,
	// after a yes: kakels reach it over UDP from then on, and over TCP
	// still, as before.
	NetworkRelayHub struct{ Relay string }
	// NetworkRelayHubTCP says whether kakels also reach the hub at Relay
	// over TCP, after a yes: off once its TCP port is closed.
	NetworkRelayHubTCP struct {
		Relay string
		On    bool
	}
	// NetworkHubAt gives the hub at Relay's new address by hand, as
	// host or host:port: tried beside the roster's, and put in it by an
	// admin kakel once the hub's certificate answered there.
	NetworkHubAt struct{ Relay, At string }
)

// How a relay stands for kakels over UDP, NetRelay.Hub.
const (
	// NetHubWaits says the relay runs a hub that the roster doesn't name
	// yet.
	NetHubWaits = "waits"
	// NetHubIn says the roster names its hub.
	NetHubIn = "in"
)

// handleNetworkHub does the hub intents.
func (a *app) handleNetworkHub(in any) bool {
	switch in := in.(type) {
	case NetworkRelayHub:
		a.relayHub(in.Relay)
	case NetworkRelayHubTCP:
		a.relayHubTCP(in.Relay, in.On)
	case NetworkHubAt:
		a.hubAt(in.Relay, in.At)
	case NetworkHub:
		a.hubSwitch(in.On)
	case NetworkHubAwake:
		a.hubAwakeSwitch(in.On)
	case NetworkHubTCP:
		a.hubTCPSwitch(in.On)
	case NetworkShown:
		a.hubLookAtFirewall(true)
		a.hubDoubtLook()
	default:
		return false
	}
	return true
}

// relayHubWords is how rl stands for kakels over UDP, for its card: its
// state, its port and whether it has TCP too.
func (a *app) relayHubWords(rl network.Relay, admin bool) (string, int, bool) {
	if rl.Hub != nil {
		return NetHubIn, rl.Hub.Port, rl.TakesTCP()
	}
	if h := a.net.relays[rl.Address]; admin && h != nil && len(h.wireGuard.Door) > 0 {
		return NetHubWaits, h.wireGuard.Port, true
	}
	return "", 0, false
}

// relayHub is Let kakels in over UDP: the hub of the relay at addr goes
// in the roster, with the door key it holds, which becomes the network's
// when it has none yet. Its Address and TCP stay: older kakels go on
// over TCP.
func (a *app) relayHub(addr string) {
	const what = "Couldn't let kakels in over UDP"
	m, r, h := a.net.m, a.net.roster, a.net.relays[addr]
	if m == nil || r == nil || h == nil || len(h.wireGuard.Door) == 0 || a.net.busy != "" {
		return
	}
	i := slices.IndexFunc(r.Relays, func(rl network.Relay) bool { return rl.Address == addr })
	if i < 0 {
		return
	}
	rl, name := r.Relays[i], a.phoneRelayName(addr)
	go func() {
		port := h.wireGuard.Port
		q := Ask{Title: "Let your computers in over UDP?", Icon: "network",
			Text: capital(name) + " takes your computers over UDP port " + strconv.Itoa(port) + " too, the port phones use. " +
				"Your computers then try it first, and TCP after. Kakels older than this one go on over TCP. " +
				"Once every kakel is updated, you can close the TCP port on your router.",
			Yes: "Let them in over UDP"}
		ans, err := a.ask(a.ctx, q)
		if err != nil || !ans.Yes {
			return
		}
		a.events <- func() {
			if a.net.m != m || a.net.busy != "" {
				return
			}
			var hosts []string
			a.netWithAdmin(what, "Letting kakels in to "+name+" over UDP…",
				func(ctx context.Context, m *netmember.Member, admin ed25519.PrivateKey) error {
					// Asked again: the relay may have started with another
					// port or names since.
					c := m.ClientOf(rl)
					info, err := c.WireGuard(ctx)
					c.Close()
					if err != nil {
						return err
					}
					if len(info.Door) == 0 {
						return errors.New("the hub runs no QUIC now: start it with -wireguard-listen, and without -network-quic=false")
					}
					if rl.WireGuard == nil || !slices.Equal(rl.WireGuard.Key, info.Key) {
						if err := m.SetRelayWireGuard(ctx, admin, addr, relayWGKeepingHost(rl, info.Key, info.Port)); err != nil {
							return err
						}
						rl = m.Current(rl)
					}
					hosts = netmember.HubHosts(rl, info.Hosts)
					port = info.Port
					if err := m.SetRelayHub(ctx, admin, addr, network.Hub{Port: info.Port, Hosts: hosts, TCP: true}, info.Door); err != nil {
						return err
					}
					m.SetHubLAN(addr, info.LAN)
					return m.EveryRelayHolds(ctx)
				}, func(err error) {
					if err != nil {
						a.failed(what, err.Error())
						return
					}
					log.Printf("network: kakels reach the hub at %s over UDP port %d now, at %s", a.relayWhere(addr), port, strings.Join(hosts, ", "))
					a.worked(capital(name)+" takes your computers over UDP",
						"Your computers try UDP port "+strconv.Itoa(port)+" first now, and TCP after.", "")
				})
			a.showNetwork()
		}
	}()
}

// relayHubTCP turns TCP to the hub at addr off or on in the roster,
// after a yes.
func (a *app) relayHubTCP(addr string, on bool) {
	what := "Couldn't stop using TCP"
	if on {
		what = "Couldn't use TCP again"
	}
	m, r := a.net.m, a.net.roster
	if m == nil || r == nil || a.net.busy != "" {
		return
	}
	i := slices.IndexFunc(r.Relays, func(rl network.Relay) bool { return rl.Address == addr })
	if i < 0 || r.Relays[i].Hub == nil {
		return
	}
	rl, name := r.Relays[i], a.phoneRelayName(addr)
	_, tcpPort, _ := net.SplitHostPort(rl.Address)
	tried4, tried6 := !m.ReachedFromAway(addr, false).IsZero(), !m.ReachedFromAway(addr, true).IsZero()
	go func() {
		q := Ask{Title: "Stop using TCP for " + name + "?", Icon: "network",
			Text: stopTCPWords(name, tcpPort, rl.Hub.Port, tried4, tried6),
			Yes:  "Stop using TCP"}
		if on {
			q = Ask{Title: "Use TCP for " + name + " again?", Icon: "network",
				Text: "Your computers try TCP port " + tcpPort + " again, half a second after UDP, and older kakels use it. " +
					"Forward the TCP port on your router to the hub again first.",
				Yes: "Use TCP again"}
		}
		ans, err := a.ask(a.ctx, q)
		if err != nil || !ans.Yes {
			return
		}
		a.events <- func() {
			if a.net.m != m || a.net.busy != "" {
				return
			}
			a.netWithAdmin(what, "Writing how kakels reach "+name+"…",
				func(ctx context.Context, m *netmember.Member, admin ed25519.PrivateKey) error {
					if err := m.SetRelayHubTCP(ctx, admin, addr, on); err != nil {
						return err
					}
					return m.EveryRelayHolds(ctx)
				}, func(err error) {
					if err != nil {
						a.failed(what, err.Error())
						return
					}
					if on {
						log.Printf("network: kakels reach the hub at %s over TCP again", rl.Where())
						a.worked("Your computers use TCP for "+name+" again", "", "")
						return
					}
					log.Printf("network: kakels reach the hub at %s over UDP alone now", rl.Where())
					a.worked("Your computers use UDP alone for "+name, "You can close TCP port "+tcpPort+" on your router now.", "")
				})
			a.showNetwork()
		}
	}()
}

// relayWGKeepingHost is the WireGuard of the relay rl with the key and
// port it gives now, keeping the public name phones reach it at: a new
// key doesn't move the relay.
func relayWGKeepingHost(rl network.Relay, key []byte, port int) network.RelayWG {
	wg := network.RelayWG{Key: key, Port: port}
	if rl.WireGuard != nil {
		wg.Host = rl.WireGuard.Host
	}
	return wg
}

// relayWhere says where the relay at addr is, for a person: addr, or for
// a hub's made-up one its public host and UDP port (network.Relay.Where),
// or "the hub" for one the roster no longer lists. The made-up name is
// never said.
func (a *app) relayWhere(addr string) string {
	if r := a.net.roster; r != nil {
		for _, rl := range r.Relays {
			if rl.Address == addr {
				return rl.Where()
			}
		}
	}
	if network.MadeUp(addr) {
		return "the hub"
	}
	return addr
}

// relaysWhere is relayWhere of each of addrs.
func (a *app) relaysWhere(addrs []string) []string {
	out := make([]string, len(addrs))
	for i, addr := range addrs {
		out[i] = a.relayWhere(addr)
	}
	return out
}

// stopTCPWords is the question Stop using TCP… asks for the hub name,
// at TCP port tcpPort and UDP port udpPort. tried4 and tried6 say this
// kakel has reached it over UDP from outside home over IPv4 and IPv6:
// each crosses the router its own way, so one says nothing of the other,
// and most networks away from home have IPv4 alone.
func stopTCPWords(name, tcpPort string, udpPort int, tried4, tried6 bool) string {
	s := "Your computers stop trying TCP port " + tcpPort + " and use UDP port " + strconv.Itoa(udpPort) + " alone. "
	try := "Try it first: put a laptop on your phone's hotspot, open kakel, and see " + name + " answer. "
	switch {
	case tried4 && tried6:
		s += "This kakel has reached " + name + " over UDP from outside your home, over IPv4 and IPv6. "
	case tried4:
		s += "This kakel has reached " + name + " over UDP from outside your home, over IPv4. "
	case tried6:
		s += "This kakel has reached " + name + " over UDP from outside your home over IPv6 only, so it isn't known that the port forward works over IPv4, " +
			"which most networks away from home use. " + try
	default:
		s += "This kakel hasn't reached " + name + " over UDP from outside your home yet, so it isn't known that the UDP port forward works. " + try
	}
	return s + "Close the TCP port on your router after. A kakel older than this one reaches " + name + " over TCP only: update it first. " +
		"To recover the network over UDP one day, you need its door key, kept in the file door_key in the hub's -dir: keep a copy with your recovery code."
}

// hubAtFrom reads an address given by hand for the hub rl: host, or
// host:port with the hub's own port.
func hubAtFrom(rl network.Relay, at string) (string, string, error) {
	at = strings.TrimSpace(at)
	if at == "" {
		return "", "", nil
	}
	host, port := at, strconv.Itoa(rl.Hub.Port)
	if h, p, err := net.SplitHostPort(at); err == nil {
		host, port = h, p
		if n, err := strconv.Atoi(p); err != nil || n < 1 || n > 65535 {
			return "", "", fmt.Errorf("%q is no port: give one from 1 to 65535", p)
		}
	}
	if err := network.CheckHubHost(host); err != nil {
		return "", "", err
	}
	return host, net.JoinHostPort(host, port), nil
}

// hubAt is Give the hub's new address: it is tried beside the roster's
// own at once, and an admin kakel puts it first in the roster once the
// hub's certificate answered there. A wrong one does no harm.
func (a *app) hubAt(addr, at string) {
	const what = "Couldn't reach the hub there"
	m, r := a.net.m, a.net.roster
	if m == nil || r == nil {
		return
	}
	i := slices.IndexFunc(r.Relays, func(rl network.Relay) bool { return rl.Address == addr })
	if i < 0 || r.Relays[i].Hub == nil {
		return
	}
	rl := r.Relays[i]
	host, hostPort, err := hubAtFrom(rl, at)
	if err != nil {
		a.failed(what, err.Error())
		return
	}
	if hostPort == "" {
		m.SetHubAt(addr, nil)
		a.showNetwork()
		return
	}
	// Kept only once a hub of this network answered there: a typo, or a
	// hub of another's, would be called at every connection from now on.
	was := m.HubAt(addr)
	m.SetHubAt(addr, []string{hostPort})
	a.net.hubTrying = addr
	a.showNetwork()
	admin := m.Info.Role == network.RoleAdmin && a.net.info.AdminItem != ""
	go func() {
		ctx, cancel := context.WithTimeout(a.ctx, answerWithinApp)
		defer cancel()
		err := netmember.TryHubAt(ctx, m, rl, hostPort)
		moved, foundAt := false, ""
		if err != nil {
			// Another computer may have taken the hub's place there, in
			// another place, with a certificate of its own: it hands the
			// roster that names it over (#475). It may answer elsewhere
			// than there, as at home.
			foundAt = a.netAskNewHubs(ctx, m)
			if now, rerr := m.Roster(); rerr == nil && now.RelayByPin(rl.Pin) == nil {
				moved, err = true, nil
			}
		}
		a.events <- func() {
			if a.net.hubTrying == addr {
				a.net.hubTrying = ""
			}
			if err != nil || moved && foundAt != hostPort {
				m.SetHubAt(addr, was)
			}
			if moved {
				title, body := "The hub answered at "+hostPort, "Another computer is the hub now, and this one found it there."
				switch {
				case foundAt == "":
					title, body = "Found the new hub", "Another computer is the hub now, and this one found it."
				case foundAt != hostPort:
					title, body = "Found the new hub at "+foundAt, "Another computer is the hub now. This one found it at "+foundAt+", not at "+hostPort+"."
				}
				log.Printf("network: a new hub answered at %s, in place of the one at %s", cmp.Or(foundAt, "an address of the network's"), rl.Where())
				a.worked(title, body, "")
				a.showNetwork()
				return
			}
			if err != nil {
				a.failed(what, err.Error())
				a.showNetwork()
				return
			}
			log.Printf("network: the hub at %s answered at %s", rl.Where(), hostPort)
			// Every way is tried anew, with the new address among them.
			netmember.HubPool().Moved()
			a.netWake()
			if !admin || slices.Contains(rl.Hub.Hosts, host) {
				a.worked("The hub answered at "+hostPort, "", "")
				a.showNetwork()
				return
			}
			a.netWithAdmin("Couldn't write the hub's new address", "Writing the hub's new address…",
				func(ctx context.Context, m *netmember.Member, admin ed25519.PrivateKey) error {
					return m.SetHubHostFirst(ctx, admin, addr, host)
				}, func(err error) {
					if err != nil {
						a.failed("Couldn't write the hub's new address", err.Error())
						return
					}
					m.SetHubAt(addr, nil)
					a.worked("The hub's new address is in the network", "Your other computers try "+host+" from now on.", "")
				})
			a.showNetwork()
		}
	}()
}

// answerWithinApp is how long the hub is given to answer at an address
// given by hand.
const answerWithinApp = 15 * time.Second

// hubLost says why the hub rl can't be reached, in words, from the
// error the last try gave.
func hubLost(err string, rl network.Relay) string {
	switch {
	case strings.Contains(err, relay.ErrHubSilent.Error()):
		return "No answer over UDP: the hub is off, its port is not forwarded to it, or this network blocks UDP. " +
			"kakel can't tell which from here."
	case strings.Contains(err, relay.ErrOtherHub.Error()):
		name := "The hub's address"
		if rl.Hub != nil && len(rl.Hub.Hosts) > 0 {
			name = rl.Hub.Hosts[0]
		}
		return name + " leads to another hub, as to the old one, which still runs where it was. " +
			"Have it lead to this hub, or type this hub's address below. " +
			"If the old hub was stolen, change the password of your dynamic DNS account first: whoever has it can move the name back."
	}
	return err
}

// IsClaimLine reports whether s is a relay's claim line, or a hub's line
// (kakelhub1.), which the relay field of Create a network takes whole.
func IsClaimLine(s string) bool { return relay.IsClaimLine(s) || relay.IsHubLine(s) }

// IsHubLine reports whether s is a hub's line, the one line Add a hub
// takes whole.
func IsHubLine(s string) bool { return relay.IsHubLine(s) }

// ClaimLineHasHost reports whether s is a claim line or a hub's line that
// names the hub's public host, so none need be typed beside it.
func ClaimLineHasHost(s string) bool {
	if relay.IsHubLine(s) {
		l, err := relay.ParseHubLine(s)
		return err == nil && len(l.Hosts) > 0
	}
	l, err := relay.ParseClaimLine(s)
	return err == nil && len(l.Hosts) > 0
}

// hubFromLine reads a hub's line, kakelhub1., with the public host typed
// beside it when the line has none, for the first roster: the hub's
// entry under a made-up address, its kakel, which the roster names as a
// server, its door key, where it answers at home, and its claim token.
func hubFromLine(line, host string) (network.Relay, *network.Device, []byte, []string, string, error) {
	l, err := relay.ParseHubLine(line)
	if err != nil {
		return network.Relay{}, nil, nil, nil, "", err
	}
	if l, err = hubLineHost(l, host); err != nil {
		return network.Relay{}, nil, nil, nil, "", err
	}
	if why := hubNowhere(l); why != "" {
		return network.Relay{}, nil, nil, nil, "", errors.New(why)
	}
	kakel := l.Kakel()
	rl := network.Relay{Address: network.HubAddress(), Pin: l.Pin,
		Hub:       &network.Hub{Device: kakel.ID, Port: l.Port, Hosts: l.Hosts, TCP: l.TCP},
		WireGuard: &network.RelayWG{Key: l.WireGuard, Port: l.Port}}
	return rl, &kakel, l.Door, l.LAN, l.Token, nil
}

// hubLineHost puts the public host typed beside a hub's line first among
// its hosts. A port typed with it must be the hub's: it has one UDP port.
func hubLineHost(l relay.HubLine, host string) (relay.HubLine, error) {
	host = strings.TrimSpace(host)
	if host == "" {
		return l, nil
	}
	if h, p, err := net.SplitHostPort(host); err == nil {
		if n, err := strconv.Atoi(p); err != nil || n != l.Port {
			return l, fmt.Errorf("the hub listens on UDP port %d: forward port %d on your router to it, and give the name alone", l.Port, l.Port)
		}
		host = h
	}
	if err := network.CheckHubHost(host); err != nil {
		return l, err
	}
	l.Hosts = append([]string{host}, slices.DeleteFunc(slices.Clone(l.Hosts), func(x string) bool { return x == host })...)
	if len(l.Hosts) > network.MostHubHosts {
		l.Hosts = l.Hosts[:network.MostHubHosts]
	}
	return l, nil
}

// hubFromClaim reads a claim line, with the public host typed beside it
// when the line has none: the hub's entry for the first roster, under a
// made-up address nothing dials, its door key, where it answers at home,
// and its claim token.
func hubFromClaim(line, host string) (network.Relay, []byte, []string, string, error) {
	l, err := relay.ParseClaimLine(line)
	if err != nil {
		return network.Relay{}, nil, nil, "", err
	}
	hosts := slices.Clone(l.Hosts)
	port := l.Port
	if port == 0 && len(l.UDP) > 0 {
		_, p, _ := net.SplitHostPort(l.UDP[0])
		port, _ = strconv.Atoi(p)
	}
	if host = strings.TrimSpace(host); host != "" {
		if h, p, err := net.SplitHostPort(host); err == nil {
			// A port typed with the name is taken when it is the hub's,
			// or when the line names none. Another can't be: the hub
			// has one UDP port, for every name and for phones too.
			n, err := strconv.Atoi(p)
			switch {
			case err != nil || n < 1 || n > 65535:
				return network.Relay{}, nil, nil, "", fmt.Errorf("%q is no port: give one from 1 to 65535, or the name alone", p)
			case port != 0 && n != port:
				return network.Relay{}, nil, nil, "", fmt.Errorf("the hub listens on UDP port %d, not %d: forward port %d on your router to it, "+
					"and give the name alone", port, n, port)
			}
			host, port = h, n
		}
		if err := network.CheckHubHost(host); err != nil {
			return network.Relay{}, nil, nil, "", err
		}
		hosts = append([]string{host}, slices.DeleteFunc(hosts, func(x string) bool { return x == host })...)
	}
	if len(hosts) > network.MostHubHosts {
		hosts = hosts[:network.MostHubHosts]
	}
	if port < 1 || port > 65535 {
		return network.Relay{}, nil, nil, "", errors.New("the claim line has no UDP port: copy the line whole")
	}
	if len(hosts) == 0 && len(l.UDP) == 0 {
		return network.Relay{}, nil, nil, "", errors.New("give the hub's public name, as home.example.net")
	}
	rl := network.Relay{Address: network.HubAddress(), Pin: l.Pin, Hub: &network.Hub{Port: port, Hosts: hosts}}
	return rl, l.Door, l.UDP, l.Token, nil
}

// netHubAtFlag keeps the address kakel -serve -hub-at gave for each hub
// of m's network, or takes the one it gave before away when it was given
// empty. Not given, it leaves them as they are.
func (a *app) netHubAtFlag(m *netmember.Member) {
	if !a.opts.serve.on || !a.opts.serve.hubAtSet {
		return
	}
	r, err := m.Roster()
	if err != nil {
		return
	}
	for _, rl := range r.Relays {
		if rl.Hub == nil {
			continue
		}
		_, hostPort, err := hubAtFrom(rl, a.opts.serve.hubAt)
		if err != nil {
			log.Printf("network: -hub-at: %v", err)
			return
		}
		if hostPort == "" {
			m.SetHubAt(rl.Address, nil)
			continue
		}
		m.SetHubAt(rl.Address, []string{hostPort})
		log.Printf("network: -hub-at: the hub at %s is also tried at %s", rl.Where(), hostPort)
	}
}

// searchHubEvery is how often a hub lost is looked for on the LAN,
// and whether another took its place. Tests shorten it.
var searchHubEvery = 20 * time.Second

// netSearchHub looks for the hub of st, which can't be reached, on this
// computer's LANs, off the program's goroutine, at most once each
// searchHubEvery: when it got another address at home, it answers there,
// and the socket is tried again at once.
func (a *app) netSearchHub(ctx context.Context, m *netmember.Member, st *netStayHere) {
	if m.Current(st.rl).Hub == nil {
		return
	}
	now := time.Now().UnixNano()
	last := st.searched.Load()
	if now-last < int64(st.search) || !st.searched.CompareAndSwap(last, now) {
		return
	}
	go func() {
		fresh, err := m.SearchHubLAN(ctx, st.rl)
		if err != nil {
			if !errors.Is(err, relay.ErrNoHubOnLAN) && ctx.Err() == nil {
				log.Printf("network: look for the hub at %s on the LAN: %v", st.rl.Where(), err)
			}
			// Another may answer where it did: a new hub.
			a.netAskNewHubs(ctx, m)
			return
		}
		if fresh {
			log.Printf("network: the hub at %s answered on the LAN at %s", st.rl.Where(), strings.Join(m.HubLAN(st.rl.Address), ", "))
			netmember.HubPool().Moved()
			a.netWake()
		}
	}()
}

// awayNoteEvery is how seldom a kakel that reaches a hub from away again
// writes so: once known, the time matters little.
const awayNoteEvery = time.Hour

// cgnat is the range internet providers share one address from (RFC
// 6598), and Tailscale gives its computers: a hub reached there was not
// reached through the home's port forward.
var cgnat = netip.MustParsePrefix("100.64.0.0/10")

// netNoteAway is next, also keeping when this kakel reached the hub of
// the relay at addr from outside home: over UDP, at a public address,
// from a network that isn't home. That says the port forward works, which
// Stop using TCP… asks about. IPv4 and IPv6 are kept apart: each has its
// own way through the router.
func (a *app) netNoteAway(m *netmember.Member, rl network.Relay, next func(local, remote net.Addr)) func(local, remote net.Addr) {
	addr := rl.Address
	return func(local, remote net.Addr) {
		if next != nil {
			next(local, remote)
		}
		if _, udp := remote.(*net.UDPAddr); !udp {
			return
		}
		la, lok := relay.HostOfAddr(local)
		ra, rok := relay.HostOfAddr(remote)
		if !lok || !rok || !ra.IsGlobalUnicast() || ra.IsPrivate() || cgnat.Contains(ra) {
			return
		}
		ifs := ifaceNets()
		if onLink(ifs, ra) {
			// The hub is on a network this computer is on: no router
			// was crossed, as at home over IPv6.
			return
		}
		v6 := ra.Is6()
		select {
		case a.events <- func() {
			// Known, and rare: a kakel away with a full VPN tunnel back
			// home is counted as away here, though its UDP came out of
			// the home's own router and so never crossed the port
			// forward.
			if a.atHomeBy(ifs, la) {
				return
			}
			last := m.ReachedFromAway(addr, v6)
			if time.Since(last) < awayNoteEvery {
				return
			}
			if last.IsZero() {
				log.Printf("network: the hub at %s answered over UDP on %s from outside home: its port forward works", rl.Where(), ipFamily(v6))
			}
			m.SetReachedFromAway(addr, v6, time.Now())
		}:
		default:
			// Busy: the next connection says it again.
		}
	}
}

// ipFamily is IPv6 or IPv4, by v6.
func ipFamily(v6 bool) string {
	if v6 {
		return "IPv6"
	}
	return "IPv4"
}

// atHomeBy reports whether the local address la is home: on an interface
// of ifs that carries a home network, or a home network's own address
// when no interface has it.
func (a *app) atHomeBy(ifs [][]netip.Prefix, la netip.Addr) bool {
	home := func(ip netip.Addr) bool {
		return slices.ContainsFunc(a.net.lan.nets, func(n lanNet) bool { return n.Addr == ip && a.net.lan.kept.isHome(n) })
	}
	for _, ifc := range ifs {
		if slices.ContainsFunc(ifc, func(p netip.Prefix) bool { return p.Addr() == la }) {
			return slices.ContainsFunc(ifc, func(p netip.Prefix) bool { return home(p.Addr()) })
		}
	}
	return home(la)
}

// onLink reports whether ra is on a prefix of an interface of ifs.
func onLink(ifs [][]netip.Prefix, ra netip.Addr) bool {
	for _, ifc := range ifs {
		for _, p := range ifc {
			if p.Masked().Contains(ra) {
				return true
			}
		}
	}
	return false
}

// ifaceNets are this computer's addresses, each with its prefix, by
// interface: all of them, public ones too, which lanNets leaves out.
func ifaceNets() [][]netip.Prefix {
	if f := ifaceNetsFor.Load(); f != nil {
		return (*f)()
	}
	ifs, err := net.Interfaces()
	if err != nil {
		return nil
	}
	var out [][]netip.Prefix
	for _, ifc := range ifs {
		if ifc.Flags&net.FlagUp == 0 || ifc.Flags&net.FlagLoopback != 0 {
			continue
		}
		addrs, err := ifc.Addrs()
		if err != nil {
			continue
		}
		var ps []netip.Prefix
		for _, a := range addrs {
			n, ok := a.(*net.IPNet)
			if !ok {
				continue
			}
			ip, ok := netip.AddrFromSlice(n.IP)
			if !ok {
				continue
			}
			ones, _ := n.Mask.Size()
			ps = append(ps, netip.PrefixFrom(ip.Unmap(), ones))
		}
		if len(ps) > 0 {
			out = append(out, ps)
		}
	}
	return out
}

// ifaceNetsFor, when set, says which interfaces this computer has in
// place of reading them, for a test.
var ifaceNetsFor atomic.Pointer[func() [][]netip.Prefix]
