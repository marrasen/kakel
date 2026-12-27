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
	"unicode"

	"github.com/marrasen/kakel/netmember"
	"github.com/marrasen/kakel/network"
	"github.com/marrasen/kakel/secrets"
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
// home's public name, or couldn't be tried there, in time or at all. show
// says the codes are those of a phone in the network: it may have a
// tunnel at home already, which a new key makes dead, so it gets that
// code whatever a test from here says.
func (pr *phoneRelay) homeToo(show bool) bool {
	if pr.rl.Hub == nil || pr.home == "" || pr.homeOnly() {
		return false
	}
	h := pr.here
	switch {
	case show:
		return true
	case !h.done:
		return pr.waited
	}
	return !h.ok && !h.noName
}

// phoneAtHome reports whether endpoint, where a phone's handshake came
// from, is on a home's own network: a private address. The carrier's
// shared ones (100.64.0.0/10) are not, and neither is one not told.
// Tests give another: their phones are on loopback.
var phoneAtHome = func(endpoint string) bool {
	ap, err := netip.ParseAddrPort(endpoint)
	return err == nil && ap.Addr().Unmap().IsPrivate()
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
		if alone || pr.homeToo(add.show) {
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

// phoneHomeTunnels is the name of each hub's tunnel at home, in the
// roster's order, "" for a relay that is no hub: the name of its other
// one with -at-home, and a number when another tunnel has that. Each is at
// most 15 characters, as the WireGuard app takes.
func phoneHomeTunnels(r *network.Roster) []string {
	tunnels := r.TunnelNames()
	used := map[string]bool{}
	for _, t := range tunnels {
		used[t] = true
	}
	out := make([]string, len(tunnels))
	for i, t := range tunnels {
		if r.Relays[i].Hub == nil {
			continue
		}
		name := phoneHomeTunnel(t, 1)
		for n := 2; used[name]; n++ {
			name = phoneHomeTunnel(t, n)
		}
		used[name], out[i] = true, name
	}
	return out
}

// phoneHomeTunnel is the n'th name for the tunnel at home beside tunnel.
func phoneHomeTunnel(tunnel string, n int) string {
	end := "-at-home"
	if n > 1 {
		end += "-" + strconv.Itoa(n)
	}
	base := strings.TrimRight(tunnel[:min(len(tunnel), 15-len(end))], "-")
	if base == "" {
		base = "kakel"
	}
	return base + end
}

// phoneHomeWords says what the code at home of the hub called name is
// for. tunnel is the name of its other tunnel.
func phoneHomeWords(name, tunnel string, c phoneCodeAt) string {
	if c.alone {
		return capital(name) + " has no public name, so this code works on the Wi-Fi at home only."
	}
	return "This second code is for when you are at home. Turn it on there, and " + tunnel + " when you are out."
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
// nothing is set up for phones yet, but for what waits to be taken back.
func (a *app) phoneAsksFor() bool {
	r := a.net.roster
	if r == nil || len(r.PhoneAddrs) == 0 || a.net.phoneFor.note == nil {
		return r != nil && len(r.PhoneAddrs) == 0
	}
	f, err := a.net.m.FindPhoneFor(r, *a.net.phoneFor.note)
	return err == nil && !f.InUse && len(f.There) == len(r.PhoneAddrs)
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

// phoneForNext takes what the phone is for, and goes on to its name. The
// port of this computer's SSH, typed, is heard there first, as Offer this
// computer's SSH does.
func (a *app) phoneForNext(in NetworkPhoneFor) {
	add := a.net.adding
	if add == nil || add.show || add.forDone || add.step != 0 || a.net.busy != "" {
		return
	}
	if in.Use != "" {
		add.use = phoneUse{kind: in.Use, only: slices.Clone(in.Only), pin: in.PIN}
	}
	if err := a.phoneUseCheck(add.use); err != nil {
		a.netProblem("phone", err)
		return
	}
	if add.edit {
		a.phoneUseSave(add)
		return
	}
	if !add.asksFor {
		a.netProblem("phone", nil)
		add.forPassed = true
		return
	}
	add.forPicked, add.forOther = slices.Clone(in.Picked), strings.TrimSpace(in.Other)
	at, err := phoneOtherPort(add.forOther)
	a.netProblem("phone", err)
	if err != nil {
		return
	}
	if _, had := phoneOwnAt(a.phoneOwnPorts(), at); !atSSHHere(at) || had {
		add.forPassed = true
		return
	}
	const busy = "Looking for this computer's SSH server…"
	a.net.busy = busy
	system := sshHereOS
	go func() {
		err := sshAnswers(at, system)
		a.events <- func() {
			if a.net.busy == busy {
				a.net.busy = ""
			}
			if a.net.adding == add {
				a.netProblem("phone", err)
				add.forPassed = err == nil
			}
			a.showNetwork()
		}
	}()
}

// phoneOtherPort is where the port typed for one more port of this
// computer answers, "" for none.
func phoneOtherPort(typed string) (string, error) {
	typed = strings.TrimSpace(typed)
	if typed == "" {
		return "", nil
	}
	host, port := "127.0.0.1", typed
	if h, p, err := net.SplitHostPort(typed); err == nil && h != "" {
		switch {
		case strings.EqualFold(h, "localhost"), h == "127.0.0.1":
		case h == "::1":
			host = h
		default:
			return "", fmt.Errorf("%q is not on this computer: type the number of a port here, as 8080. A port of another computer is shared by the kakel there", typed)
		}
		port = p
	}
	n, err := strconv.Atoi(port)
	if err != nil && port == typed && strings.ContainsFunc(port, unicode.IsLetter) {
		// As seen in use: the phone's name typed here (#601). It comes on
		// the next step.
		return "", fmt.Errorf("%q is a name: this field takes a program's port number, as 8080. The phone's name comes on the next step", typed)
	}
	if err != nil || n < 1 || n > 65535 {
		return "", fmt.Errorf("%q is not a port: type its number, as 8080", typed)
	}
	return net.JoinHostPort(host, strconv.Itoa(n)), nil
}

// phoneOwnPorts are the ports this kakel offers, the caller's own.
func (a *app) phoneOwnPorts() []netmember.Port {
	if o := a.net.ports.own.Load(); o != nil {
		return slices.Clone(*o)
	}
	return nil
}

// phoneOwnAt is the port of own that answers at at, as phoneOtherPort
// gives it, and whether there is one.
func phoneOwnAt(own []netmember.Port, at string) (netmember.Port, bool) {
	_, port, _ := net.SplitHostPort(at)
	i := slices.IndexFunc(own, func(p netmember.Port) bool {
		return at != "" && p.ForPhones() && (p.Addr == at || strings.EqualFold(p.Addr, net.JoinHostPort("localhost", port)))
	})
	if i < 0 {
		return netmember.Port{}, false
	}
	return own[i], true
}

// atSSHHere reports whether at, on this computer, is the port its SSH
// server answers at.
func atSSHHere(at string) bool {
	_, port, _ := net.SplitHostPort(at)
	_, ssh, _ := net.SplitHostPort(sshHere)
	return port == ssh && port != ""
}

// phoneOfferNew is what the port of this computer at at is offered as
// beside own: SSH, or by its number.
func phoneOfferNew(own []netmember.Port, at string) netmember.Port {
	if atSSHHere(at) {
		return netmember.Port{Name: sshNameFree(own), Addr: at}
	}
	_, number, _ := net.SplitHostPort(at)
	port := netmember.Port{Name: "Port " + number, Addr: at}
	for n := 2; slices.ContainsFunc(own, func(p netmember.Port) bool { return strings.EqualFold(p.Name, port.Name) }); n++ {
		port.Name = fmt.Sprintf("Port %s (%d)", number, n)
	}
	return port
}

// phoneFor gives the ports picked on the first step, and the port of
// this computer typed there, their addresses for phones, and then adds
// the phone called name. The port typed is offered to the network first,
// unless this kakel offers it already. What can fail is asked before
// anything is offered: whether the picks stand, the secrets open and every
// relay takes a change. What an earlier page couldn't take back goes first,
// or this phone would open it. When the phone isn't added after all,
// phoneForUndo takes back what was made.
func (a *app) phoneFor(add *phoneAdding, name string) {
	refused := func(err error) { a.netProblem("phone", err) }
	at, err := phoneOtherPort(add.forOther)
	if err != nil {
		refused(err)
		return
	}
	picks, own := slices.Clone(add.forPicked), a.phoneOwnPorts()
	var offer *netmember.Port
	if at != "" {
		port, had := phoneOwnAt(own, at)
		if !had {
			port = phoneOfferNew(own, at)
			offer = &port
		}
		if p := (NetPhonePick{Kakel: a.net.info.Device, Port: port.Name}); !slices.Contains(picks, p) {
			picks = append(picks, p)
		}
	}
	if len(picks) == 0 && a.net.phoneFor.note == nil {
		add.forDone = true
		a.phoneMake(add, name)
		return
	}
	if offer != nil {
		if err := netmember.CheckPorts(append(own, *offer)); err != nil {
			refused(err)
			return
		}
	}
	if _, err := a.phoneForMap(picks, offer); err != nil {
		refused(err)
		return
	}
	if a.phoneMapWait() != "" {
		refused(errPhoneMapBusy)
		return
	}
	m := a.net.m
	here := func() bool { return a.net.adding == add && add.step == 0 && a.net.m == m }
	a.withSecrets("Couldn't add "+name, func(v *secrets.Vault) error {
		if !here() || a.net.busy != "" {
			return nil
		}
		if _, err := a.netAdminKey(v); err != nil {
			return err
		}
		goOn := func(err error) {
			a.net.busy = ""
			switch {
			case !here():
				if err != nil {
					log.Printf("network: before adding %s, whose page is closed: %v", name, err)
				}
			case err != nil:
				refused(fmt.Errorf("couldn't add %s: %w", name, err))
			case len(picks) == 0:
				add.forDone = true
				a.phoneMake(add, name)
			case offer == nil:
				a.phoneForAddrs(add, picks, name)
			default:
				a.phoneForOffer(add, *offer, picks, name)
			}
		}
		a.net.busy = "Asking every hub…"
		a.netStep(func(ctx context.Context) error {
			if err := m.EveryRelayHolds(ctx); err != nil {
				return err
			}
			// A relay may hold a newer version than this kakel, with a
			// phone added elsewhere: the note must know of it.
			return m.SyncAll(ctx)
		}, func(err error) {
			if err != nil || !here() {
				goOn(err)
				return
			}
			a.phoneRosterNow(m)
			if !a.phoneForAgain() {
				goOn(nil)
				return
			}
			left := a.net.phoneFor.note.Offer
			a.phoneForTake(func(portErr, err error) {
				if err := errors.Join(portErr, err); err != nil || !here() {
					goOn(err)
					return
				}
				// Looked at anew: the port picked may be the one just
				// taken back.
				a.net.busy = ""
				a.phoneForTyped(add, left)
				a.phoneFor(add, name)
			})
		})
		a.showNetwork()
		return nil
	})
}

// phoneForTyped has add offer port again, where it was picked on the first
// step and has just been taken back, as if it was typed there.
func (a *app) phoneForTyped(add *phoneAdding, port *netmember.Port) {
	if port == nil {
		return
	}
	if _, still := a.phonePort(a.net.info.Device, port.Name); still {
		return
	}
	i := slices.Index(add.forPicked, NetPhonePick{Kakel: a.net.info.Device, Port: port.Name})
	if typed, err := phoneOtherPort(add.forOther); i < 0 || err != nil || typed != "" && typed != port.Addr {
		return
	}
	add.forPicked = slices.Delete(slices.Clone(add.forPicked), i, i+1)
	add.forOther = port.Addr
}

// phoneForOffer offers port to the network, and goes on to the addresses.
func (a *app) phoneForOffer(add *phoneAdding, port netmember.Port, picks []NetPhonePick, name string) {
	own := a.phoneOwnPorts()
	if slices.ContainsFunc(own, func(p netmember.Port) bool { return strings.EqualFold(p.Name, port.Name) }) {
		// Offered by hand this moment: not this page's to take back.
		a.netProblem("phone", fmt.Errorf("this kakel shares a program called %s by now: try again", port.Name))
		return
	}
	if err := a.phoneForNoted(add, func(n *netmember.PhoneForNote) { n.Offer = &port }); err != nil {
		a.netProblem("phone", err)
		return
	}
	add.forWorks = true
	a.net.busy = "Sharing " + strings.ToLower(port.Name[:1]) + port.Name[1:] + " with your computers…"
	if atSSHHere(port.Addr) {
		a.net.busy = "Sharing SSH with your computers…"
	}
	a.netOfferThen(append(own, port), func() {
		a.net.busy, add.forWorks = "", false
		_, ok := a.phonePort(a.net.info.Device, port.Name)
		if !ok && a.net.adding == add {
			// netOfferThen said why, and logged it.
			a.netProblem("phone", fmt.Errorf("couldn't share %s with your computers", port.Name))
		}
		if !ok || a.net.adding != add || add.step != 0 {
			a.phoneForUndo(add)
			return
		}
		a.phoneForAddrs(add, picks, name)
	})
}

// phoneForAddrsNew is the map of addresses with one more for each port
// picked on the first step of Add a phone: base is the roster's, addrs
// the new one, made what is new in it, and said those in words.
type phoneForAddrsNew struct {
	base, addrs, made []network.PhoneAddr
	said              []string
}

// phoneForMap works that out. Every relay whose WireGuard is in the
// network carries each address, so the phone opens them by any one of its
// tunnels: one hub's death is no trouble. offer is a port this kakel is
// about to offer, nil for none.
func (a *app) phoneForMap(picks []NetPhonePick, offer *netmember.Port) (phoneForAddrsNew, error) {
	none := phoneForAddrsNew{}
	r := a.net.roster
	if r == nil {
		return none, errNotInNetwork
	}
	var via [][]byte
	for _, rl := range r.Relays {
		if rl.WireGuard.LiveWG() {
			via = append(via, slices.Clone(rl.WireGuard.Key))
		}
	}
	if len(via) == 0 {
		return none, errors.New("no hub runs WireGuard for the phone yet")
	}
	out := phoneForAddrsNew{base: slices.Clone(r.PhoneAddrs), addrs: slices.Clone(r.PhoneAddrs)}
	for _, p := range picks {
		d, in := r.Device(p.Kakel)
		port, ok := a.phonePort(p.Kakel, p.Port)
		if offer != nil && p.Kakel == a.net.info.Device && p.Port == offer.Name {
			port, ok = *offer, true
		}
		if !in || !ok {
			on := "that kakel"
			if in {
				on = a.netKakelName(d)
			}
			return none, fmt.Errorf("%s no longer shares %s: pick another", on, p.Port)
		}
		if slices.ContainsFunc(out.addrs, func(pa network.PhoneAddr) bool { return pa.Device == p.Kakel && pa.Port == p.Port }) {
			continue
		}
		at, _ := phoneAddrFree(out.addrs, p.Kakel, port)
		ap, err := netip.ParseAddrPort(at)
		if err != nil || len(out.addrs) >= network.MostPhoneAddrs {
			return none, errors.New("every address for phones is taken")
		}
		on := a.netKakelName(d)
		pa := network.PhoneAddr{Addr: ap, Device: p.Kakel, Port: p.Port, Via: slices.Clone(via)}
		if r.PhoneNames {
			pa.Name = netmember.PhoneNameFor(p.Port, on, out.addrs)
		}
		if err := netmember.CheckPhoneAddr(pa); err != nil {
			return none, err
		}
		out.addrs, out.made = append(out.addrs, pa), append(out.made, pa)
		out.said = append(out.said, p.Port+" on "+on+" at "+ap.String())
	}
	return out, nil
}

// phoneForAddrs gives each port picked an address for phones, in one
// version of the roster; then it adds the phone called name.
func (a *app) phoneForAddrs(add *phoneAdding, picks []NetPhonePick, name string) {
	next, err := a.phoneForMap(picks, nil)
	if err == nil && len(next.made) > 0 {
		err = a.phoneForNoted(add, func(n *netmember.PhoneForNote) { n.Addrs = next.made })
	}
	if err != nil {
		a.netProblem("phone", err)
		a.phoneForUndo(add)
		return
	}
	goOn := func() {
		add.forDone = true
		a.phoneMake(add, name)
	}
	if len(next.made) == 0 {
		goOn()
		return
	}
	keep := ""
	if a.net.phoneMap.set.Via == nil && len(a.net.roster.Relays) > 0 {
		keep = a.net.roster.Relays[0].Address
	}
	// stands says the addresses may be in the network.
	stands := false
	c := &phoneMapChange{form: "phone", busy: "Giving the phone its addresses…"}
	m := a.net.m
	c.not = func() {
		add.forWorks = false
		if !stands && a.net.m == m {
			if err := a.phoneForNoted(add, func(n *netmember.PhoneForNote) { n.Addrs = nil }); err != nil {
				log.Printf("network: %v", err)
			}
		}
		a.phoneForUndo(add)
	}
	add.forWorks = true
	a.phoneMapChanges(c, func(ctx context.Context, m *netmember.Member, admin ed25519.PrivateKey) error {
		err := m.SetPhoneAddrs(ctx, admin, next.base, next.addrs)
		stands = err == nil || netmember.MayStand(err)
		if err != nil {
			return err
		}
		if keep != "" {
			if err := phoneDefaultKeep(m, []string{keep}); err != nil {
				log.Printf("network: keep which hubs carry new phone addresses: %v", err)
			}
		}
		return nil
	}, func() {
		add.forWorks = false
		a.net.phoneMap.added++
		log.Printf("network: phones reach %s", strings.Join(next.said, ", "))
		if a.net.adding != add || add.step != 0 {
			a.phoneForUndo(add)
			return
		}
		goOn()
	})
}
