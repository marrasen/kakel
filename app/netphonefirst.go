package app

import (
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

	"github.com/marrasen/kakel/netmember"
	"github.com/marrasen/kakel/network"
)

// The phone's first time (review/network-from-nothing-plan.md, "5. The
// phone", issue #468). With nothing set up for phones yet, Add a phone
// first asks what the phone is for: the ports the network's kakels offer
// now, each a tick, and a field for one more port of this computer. Each
// one picked gets an address for phones, carried by the hubs, before the
// phone is added, so its start page lists something from the first scan.
//
// Some home routers don't send a connection to the home's own name back
// in. kakel tries a hub's tunnel from the computer at hand, and when that
// fails, the phone gets a second code, at home, with the hub's address on
// the LAN. A hub with no public name gives that code alone. Each hub, and
// each relay that runs WireGuard, has a code of its own.

// NetPhonePick is a port ticked in Add a phone: the kakel offering it, by
// device ID, and the port's name.
type NetPhonePick struct{ Kakel, Port string }

// NetPhoneFor asks what a phone is for: the ports the network's kakels
// offer that phones can use, this kakel's first, and Other, the port of
// this computer typed, "" for none.
type NetPhoneFor struct {
	Ports []NetPhoneForPort
	Other string
}

// NetPhoneForPort is a port a phone can be given: the kakel offering it,
// by device ID, and its name; Label is what its tick says, as "T3 Code on
// cabin", and Where where it answers there. On says it is ticked.
type NetPhoneForPort struct {
	Kakel, Port  string
	Label, Where string
	SSH, On      bool
}

// phoneCodeAt is one code Add a phone shows: the relay's, by its address
// in the roster, and home, where the hub answers at home when it is its
// code at home, else "". alone says the hub has no public name, so that
// code is its only one.
type phoneCodeAt struct {
	addr, home string
	alone      bool
}

// phoneHomeOf is where the hub rl answers on the LAN at home, host:port
// at its one port, as this kakel last heard it, "" for a relay that is
// no hub or a hub whose address at home isn't known. IPv4 first: a phone
// at home has one. Tests give another: their hubs are on loopback.
var phoneHomeOf = func(m *netmember.Member, rl network.Relay) string {
	if rl.Hub == nil || rl.Hub.Port == 0 {
		return ""
	}
	var hosts []netip.Addr
	for _, at := range m.HubLAN(rl.Address) {
		if ap, err := netip.ParseAddrPort(at); err == nil {
			hosts = append(hosts, ap.Addr().Unmap())
		}
	}
	if len(hosts) == 0 {
		return ""
	}
	i := max(slices.IndexFunc(hosts, netip.Addr.Is4), 0)
	return netip.AddrPortFrom(hosts[i].WithZone(""), uint16(rl.Hub.Port)).String()
}

// homeOnly reports whether the relay is a hub with no public name whose
// address at home is known: the phone gets its code at home alone.
func (pr *phoneRelay) homeOnly() bool {
	rl := pr.rl
	if rl.Hub == nil || pr.home == "" || len(rl.Hub.Hosts) > 0 || rl.WireGuard != nil && rl.WireGuard.Host != "" {
		return false
	}
	return network.MadeUp(rl.Address)
}

// homeToo reports whether the phone gets the hub's code at home beside
// its other one: from this computer the tunnel didn't answer at the
// home's public name.
func (pr *phoneRelay) homeToo() bool {
	h := pr.here
	return pr.rl.Hub != nil && pr.home != "" && !pr.homeOnly() && h.done && h.tried && !h.ok && !h.noName
}

// codesOf are the codes add shows for the relays that has says have one,
// in the roster's order: a hub's code at home after its other one.
func (add *phoneAdding) codesOf(has func(pr *phoneRelay) bool) []phoneCodeAt {
	var out []phoneCodeAt
	for _, pr := range add.relays {
		if !has(pr) {
			continue
		}
		alone := pr.homeOnly()
		if !alone {
			out = append(out, phoneCodeAt{addr: pr.rl.Address})
		}
		if alone || pr.homeToo() {
			out = append(out, phoneCodeAt{addr: pr.rl.Address, home: pr.home, alone: alone})
		}
	}
	return out
}

// phoneCodeName is what the code at step of add is called: its relay's
// name, and for a code at home "at home" after it, or alone where no
// other relay has a code.
func (a *app) phoneCodeName(add *phoneAdding, step int) string {
	if step < 1 || step > len(add.codes) {
		return ""
	}
	c := add.codes[step-1]
	name := a.phoneRelayName(c.addr)
	if c.home == "" {
		return name
	}
	if !slices.ContainsFunc(add.codes, func(o phoneCodeAt) bool { return o.addr != c.addr }) {
		return "At home"
	}
	return name + " at home"
}

// phoneHomeTunnel is the name of a hub's tunnel at home, made from the
// name of its other one, tunnel: at most 15 characters, as the
// WireGuard app takes.
func phoneHomeTunnel(tunnel string) string {
	const end = "-at-home"
	base := strings.TrimRight(tunnel[:min(len(tunnel), 15-len(end))], "-")
	if base == "" {
		base = "kakel"
	}
	return base + end
}

// phoneHomeWords says what the code at home of the hub called name is
// for. tunnel is the name of its other tunnel.
func phoneHomeWords(name, tunnel string, c phoneCodeAt) string {
	host, _, _ := net.SplitHostPort(c.home)
	if c.alone {
		return capital(name) + " has no public name, so this code works on the Wi-Fi at home alone, where it reaches " + name + " at " + host + "."
	}
	return "This code is for the Wi-Fi at home: the router there doesn't send " + name + "'s other code back in. " +
		"Turn this tunnel on at home, and " + tunnel + " when you are out."
}

// phoneHomeLines are the lines of the hub pr, called name, with no public
// name: it is reached at home alone, so that is where it is tried.
func (a *app) phoneHomeLines(out NetPhoneRelay, pr *phoneRelay, name string) NetPhoneRelay {
	big := capital(name)
	host, _, _ := net.SplitHostPort(pr.home)
	out.Says = NetPhoneLine{Text: big + " has no public name, so the phone gets a code for home alone: it reaches " + name +
		" on the Wi-Fi at home, at " + host + ". Give a public name for a code that works anywhere.", Tone: "unsure"}
	h := pr.here
	switch {
	case !h.done:
		out.Here = NetPhoneLine{Text: "From this Wi-Fi: trying…"}
	case h.ok:
		out.Here = NetPhoneLine{Text: big + " answers at " + host + " from this Wi-Fi.", Tone: "good"}
	case !h.tried:
		out.Here = NetPhoneLine{Text: "kakel couldn't try " + name + " from this Wi-Fi: " + h.why + ".", Tone: "unsure"}
	default:
		out.Here = NetPhoneLine{Text: "From this Wi-Fi, " + name + " can't be reached at " + host +
			". If this computer is away from home, that is why: the code works on the Wi-Fi at home.", Tone: "unsure"}
	}
	return out
}

// phoneAsksFor reports whether Add a phone asks what the phone is for:
// nothing is set up for phones yet.
func (a *app) phoneAsksFor() bool {
	r := a.net.roster
	return r != nil && len(r.PhoneAddrs) == 0
}

// phoneForState is what the first step of add asks the phone is for.
func (a *app) phoneForState(add *phoneAdding) *NetPhoneFor {
	out := &NetPhoneFor{Other: add.forOther}
	for _, k := range a.phoneMapKakels() {
		for _, p := range k.Ports {
			on := slices.Contains(add.forPicked, NetPhonePick{Kakel: k.ID, Port: p.Name})
			out.Ports = append(out.Ports, NetPhoneForPort{Kakel: k.ID, Port: p.Name, Label: p.Name + " on " + k.Name, Where: p.Where, SSH: p.SSH, On: on})
		}
	}
	return out
}

// phoneForNext takes what the phone is for, and goes on to its name.
func (a *app) phoneForNext(in NetworkPhoneFor) {
	add := a.net.adding
	if add == nil || !add.asksFor || add.forDone || add.step != 0 || a.net.busy != "" {
		return
	}
	add.forPicked, add.forOther = slices.Clone(in.Picked), strings.TrimSpace(in.Other)
	if _, err := phoneOtherPort(add.forOther); err != nil {
		a.netProblem("phone", err)
		return
	}
	a.netProblem("phone", nil)
	add.forPassed = true
}

// phoneOtherPort is the port typed for one more port of this computer, 0
// for none.
func phoneOtherPort(typed string) (int, error) {
	typed = strings.TrimSpace(typed)
	if typed == "" {
		return 0, nil
	}
	if _, p, err := net.SplitHostPort(typed); err == nil {
		typed = p
	}
	n, err := strconv.Atoi(typed)
	if err != nil || n < 1 || n > 65535 {
		return 0, fmt.Errorf("%q is not a port: type its number, as 8080", typed)
	}
	return n, nil
}

// phoneFor gives the ports picked on the first step, and the port of
// this computer typed there, their addresses for phones, and then adds
// the phone called name. The port typed is offered to the network first,
// unless this kakel offers it already.
func (a *app) phoneFor(add *phoneAdding, name string) {
	other, err := phoneOtherPort(add.forOther)
	if err != nil {
		a.netProblem("phone", err)
		return
	}
	picks := slices.Clone(add.forPicked)
	if other == 0 {
		a.phoneForAddrs(add, picks, name)
		return
	}
	me := a.net.info.Device
	var own []netmember.Port
	if o := a.net.ports.own.Load(); o != nil {
		own = slices.Clone(*o)
	}
	at := netip.AddrPortFrom(netip.MustParseAddr("127.0.0.1"), uint16(other)).String()
	if i := slices.IndexFunc(own, func(p netmember.Port) bool { return p.Addr == at && p.ForPhones() }); i >= 0 {
		if !slices.Contains(picks, NetPhonePick{Kakel: me, Port: own[i].Name}) {
			picks = append(picks, NetPhonePick{Kakel: me, Port: own[i].Name})
		}
		a.phoneForAddrs(add, picks, name)
		return
	}
	port := netmember.Port{Name: "Port " + strconv.Itoa(other), Addr: at}
	for n := 2; slices.ContainsFunc(own, func(p netmember.Port) bool { return strings.EqualFold(p.Name, port.Name) }); n++ {
		port.Name = fmt.Sprintf("Port %d (%d)", other, n)
	}
	picks = append(picks, NetPhonePick{Kakel: me, Port: port.Name})
	a.net.busy = "Offering port " + strconv.Itoa(other) + " to your kakels…"
	a.showNetwork()
	a.netOfferThen(append(own, port), func() {
		a.net.busy = ""
		if a.net.adding != add || add.step != 0 {
			return
		}
		if _, ok := a.phonePort(me, port.Name); !ok {
			// netOfferThen said why, and logged it.
			a.netProblem("phone", fmt.Errorf("couldn't offer port %d to your kakels", other))
			return
		}
		a.phoneForAddrs(add, picks, name)
	})
}

// phoneForAddrs gives each port picked an address for phones, carried by
// the relays that carry new addresses, or by every relay whose WireGuard
// is in the network when none of those can, in one version of the
// roster; then it adds the phone called name.
func (a *app) phoneForAddrs(add *phoneAdding, picks []NetPhonePick, name string) {
	r := a.net.roster
	if r == nil {
		return
	}
	if len(picks) == 0 {
		add.forDone = true
		a.phoneMake(add, name)
		return
	}
	var via [][]byte
	defaults := a.phoneDefaults()
	for i, rl := range r.Relays {
		if defaults[i] && rl.WireGuard.LiveWG() {
			via = append(via, slices.Clone(rl.WireGuard.Key))
		}
	}
	if len(via) == 0 {
		for _, rl := range r.Relays {
			if rl.WireGuard.LiveWG() {
				via = append(via, slices.Clone(rl.WireGuard.Key))
			}
		}
	}
	if len(via) == 0 {
		a.netProblem("phone", errors.New("no relay runs WireGuard for the phone yet"))
		return
	}
	base := slices.Clone(r.PhoneAddrs)
	addrs := slices.Clone(base)
	var said []string
	for _, p := range picks {
		d, in := r.Device(p.Kakel)
		port, ok := a.phonePort(p.Kakel, p.Port)
		if !in || !ok {
			on := "that kakel"
			if in {
				on = a.netKakelName(d)
			}
			a.netProblem("phone", fmt.Errorf("%s no longer offers %s: pick another", on, p.Port))
			return
		}
		if slices.ContainsFunc(addrs, func(pa network.PhoneAddr) bool { return pa.Device == p.Kakel && pa.Port == p.Port }) {
			continue
		}
		at, _ := phoneAddrFree(addrs, p.Kakel, port)
		ap, err := netip.ParseAddrPort(at)
		if err != nil {
			a.netProblem("phone", errors.New("every address for phones is taken"))
			return
		}
		on := a.netKakelName(d)
		pa := network.PhoneAddr{Addr: ap, Device: p.Kakel, Port: p.Port, Via: slices.Clone(via)}
		if r.PhoneNames {
			pa.Name = netmember.PhoneNameFor(p.Port, on, addrs)
		}
		if err := netmember.CheckPhoneAddr(pa); err != nil {
			a.netProblem("phone", err)
			return
		}
		addrs = append(addrs, pa)
		said = append(said, p.Port+" on "+on+" at "+ap.String())
	}
	keep := ""
	if a.net.phoneMap.set.Via == nil && len(r.Relays) > 0 {
		keep = r.Relays[0].Address
	}
	c := &phoneMapChange{form: "phone", busy: "Giving the phone its addresses…"}
	a.phoneMapChanges(c, func(ctx context.Context, m *netmember.Member, admin ed25519.PrivateKey) error {
		if err := m.SetPhoneAddrs(ctx, admin, base, addrs); err != nil {
			return err
		}
		if keep != "" {
			if err := phoneDefaultKeep(m, []string{keep}); err != nil {
				log.Printf("network: keep which relays carry new phone addresses: %v", err)
			}
		}
		return nil
	}, func() {
		a.net.phoneMap.added++
		log.Printf("network: phones reach %s", strings.Join(said, ", "))
		if a.net.adding != add || add.step != 0 {
			return
		}
		add.forDone = true
		a.phoneMake(add, name)
	})
}
