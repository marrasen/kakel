package app

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log"
	"net"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"

	"golang.org/x/crypto/ssh"

	"github.com/marrasen/kakel/netmember"
	"github.com/marrasen/kakel/remote"
	"github.com/marrasen/kakel/serve"
)

// Ports of your kakels. A kakel offers named ports to the others of its
// network, as T3 Code at 127.0.0.1:3773: from Settings › Network, or
// with kakel -serve -offer-port. Each other kakel lists them there, and
// turns one on by hand: it listens on 127.0.0.1 at the same port, and
// carries each connection to the kakel offering it, over serve, as the
// port's name. That kakel dials only the address it offers the port at,
// and only for the kakels of its network; for a SOCKS port it offered,
// anything it reaches. Turned on, a port opens at start too, unless the
// user says otherwise, and that choice is kept here, never taken from
// the network.

// Intents for the ports of the network's kakels.
type (
	// NetworkPort turns the port Name that the kakel Kakel offers on or
	// off here. On, it opens at start too; off, it doesn't.
	NetworkPort struct {
		Kakel, Name string
		On          bool
	}
	// NetworkPortAtStart says whether the port opens as this kakel
	// starts.
	NetworkPortAtStart struct {
		Kakel, Name string
		AtStart     bool
	}
	// NetworkOffer makes Ports the ports this kakel offers its network.
	NetworkOffer struct{ Ports []netmember.Port }
	// NetworkOfferRefused says the Offer form couldn't offer a port, and
	// Why, for the Window Log: the form shows it already.
	NetworkOfferRefused struct{ Why string }
)

// NetPort is a port another kakel of the network offers, as this kakel
// has it.
type NetPort struct {
	// Kakel is the device ID of the kakel offering it, and KakelName
	// what that kakel is called.
	Kakel, KakelName string
	Name             string
	// Where is where it goes on that kakel, in words: its address, or
	// "SOCKS proxy".
	Where string
	SOCKS bool
	// Local is where it listens here while On, and where it will
	// listen while off: 127.0.0.1 at its port.
	Local string
	// On says it listens here now, and AtStart that it opens as this
	// kakel starts.
	On, AtStart bool
	// Problem says why it isn't on, as the port being in use here.
	Problem string
	// Stream says why the last connection through it failed while it is
	// on, as the kakel offering it not answering; "" once one gets
	// through again.
	Stream string
}

// portsHere is the program's hold on the ports: what this kakel offers,
// and those of the others it has on.
type portsHere struct {
	// own is what this kakel offers, and letIn the kakels the roster
	// lets in as the program knows it, for serve's goroutines to read.
	own   atomic.Pointer[[]netmember.Port]
	letIn atomic.Pointer[serve.Allowed]
	// shut says Everything is off here, which the ports record tells the
	// others.
	shut atomic.Bool
	// dial, when a test sets it, dials the ports this kakel offers.
	dial func(ctx context.Context, network, addr string) (net.Conn, error)
	// The rest is the program goroutine's. offered are the others'
	// ports, by device ID; choices what the user chose here; runs the
	// ports listening here; problems why one didn't open, until the user
	// tries it again; links the connection to each kakel the runs go
	// over.
	offered map[string][]netmember.Port
	// away are the kakels offering ports that say Everything is off
	// there, by device ID.
	away     map[string]bool
	choices  []netmember.PortChoice
	runs     map[portKey]*portRun
	problems map[portKey]string
	links    map[string]*portLink
	// used are the ports kakel -serve -use-port turned on in this run,
	// and useSaid what was last said of each -use-port, so it is said
	// once.
	used    map[portKey]bool
	useSaid map[portUse]string
}

// portKey names a port of the network: the kakel offering it, and its
// name.
type portKey struct{ kakel, name string }

// portRun is a port listening here.
type portRun struct {
	port netmember.Port
	f    *remote.Forwarder
	// woe says why the last stream through it failed, until one gets
	// through.
	woe string
}

// netPortsTake reads what m keeps of the ports, as this kakel takes it
// as its network: what it offers, and which of the others' open at
// start. kakel -serve offers what -offer-port names, and nothing else.
func (a *app) netPortsTake(m *netmember.Member) {
	p := &a.net.ports
	p.choices = m.PortChoices()
	own, err := m.OwnPorts()
	if err != nil {
		log.Printf("network: the ports this kakel offers: %v", err)
	}
	if a.opts.serve.on {
		// What -offer-port names is offered at once, and written to the
		// network as the record says something else.
		own = a.opts.serve.ports()
		a.netOwnStore(&own)
		a.netOffer(own)
		return
	}
	a.netOwnStore(&own)
}

// netPortsDrop closes every port listening here, as this kakel leaves
// its network, and forgets what it offered.
func (a *app) netPortsDrop() {
	p := &a.net.ports
	for k := range p.runs {
		a.netPortClose(k, "")
	}
	for _, l := range p.links {
		l.close()
	}
	p.offered, p.away, p.choices, p.problems, p.links, p.used, p.useSaid = nil, nil, nil, nil, nil, nil, nil
	a.netOwnStore(nil)
	p.letIn.Store(nil)
}

// netPortsKnow takes, on the program's goroutine, the ports the others
// offer now, from the copy held: a port no longer offered closes here,
// and one that opens at start opens as soon as it is offered. A port
// that now listens somewhere else here, or became or stopped being a
// SOCKS proxy, never opens without a click: it closes, stops opening at
// start, and the user is told. With changed, the roster changed too,
// and each connection the ports go over signs in by the roster as it is
// now.
func (a *app) netPortsKnow(changed bool) {
	m := a.net.m
	if m == nil || !m.Joined() {
		return
	}
	p := &a.net.ports
	p.letIn.Store(a.netAllowed())
	p.offered, p.away = m.OfferedNow()
	for k, run := range p.runs {
		q, ok := a.netPortOffered(k)
		switch {
		case !ok:
			a.netPortClose(k, "")
			log.Printf("network: %s no longer shares %s; it closed here", a.netPortKakelName(k.kakel), k.name)
		case q == run.port:
		case q.Local() != run.port.Local() || q.SOCKS != run.port.SOCKS:
			a.netPortClose(k, "")
			a.netPortChanged(k)
		default:
			// Only where it goes on that kakel changed: it listens here
			// as agreed, so it opens again at once.
			a.netPortClose(k, "")
			log.Printf("network: %s on %s now goes to %s", k.name, a.netPortKakelName(k.kakel), q.Where())
			a.netPortOpen(k)
		}
	}
	if changed {
		for device, l := range p.links {
			if sign, through, err := a.netReach(device); err == nil {
				l.signWith(sign, through)
			} else {
				l.close()
				delete(p.links, device)
			}
		}
	}
	if a.opts.serve.on {
		a.netPortsUse()
	}
	for _, c := range slices.Clone(p.choices) {
		k := portKey{c.Kakel, c.Name}
		if _, on := p.runs[k]; on || !c.AtStart || p.problems[k] != "" {
			continue
		}
		q, ok := a.netPortOffered(k)
		switch {
		case !ok:
		case !c.Agreed(q):
			a.netPortChanged(k)
		default:
			a.netPortOpen(k)
		}
	}
}

// netPortsUse makes the ports kakel -serve -use-port names the ports on
// here, as Settings › Network turns one on: each opens at start, as it
// is offered when it is first seen in this run. One that -use-port
// turned on and no longer names is turned off; one turned on in
// Settings is never touched. A port that changes while it runs is turned off as
// netPortChanged says, and opens again at the next start.
func (a *app) netPortsUse() {
	m := a.net.m
	p := &a.net.ports
	uses := a.opts.serve.used()
	if p.used == nil {
		p.used, p.useSaid = map[portKey]bool{}, map[portUse]string{}
	}
	say := func(u portUse, why string) {
		if p.useSaid[u] != why {
			p.useSaid[u] = why
			if why != "" {
				log.Printf("network: -use-port %s/%s: %s", u.kakel, u.name, why)
			}
		}
	}
	named := func(device, port string) bool {
		n := a.net.names[device]
		return slices.ContainsFunc(uses, func(u portUse) bool { return strings.EqualFold(u.kakel, n) && u.name == port })
	}
	for _, c := range slices.Clone(p.choices) {
		k := portKey{c.Kakel, c.Name}
		if !c.UsePort || a.net.names[c.Kakel] == "" || named(c.Kakel, c.Name) {
			continue
		}
		a.netPortClose(k, "")
		if err := m.SetPortChoice(netmember.PortChoice{Kakel: c.Kakel, Name: c.Name}); err != nil {
			log.Printf("network: forget that %s opens at start: %v", c.Name, err)
		}
		p.choices = slices.DeleteFunc(p.choices, func(o netmember.PortChoice) bool { return o.Kakel == c.Kakel && o.Name == c.Name })
		log.Printf("network: %s on %s is off: -use-port no longer names it", c.Name, a.netPortKakelName(c.Kakel))
	}
	for _, u := range uses {
		var found []string
		for id, n := range a.net.names {
			if id == m.Told().Device || !strings.EqualFold(n, u.kakel) {
				continue
			}
			if a.net.roster != nil {
				if _, in := a.net.roster.Device(id); !in {
					continue
				}
			}
			found = append(found, id)
		}
		switch len(found) {
		case 0:
			say(u, "no kakel of the network is called "+strconv.Quote(u.kakel)+" yet")
			continue
		case 1:
		default:
			say(u, fmt.Sprintf("%d kakels of the network are called %q, so the name doesn't say which", len(found), u.kakel))
			continue
		}
		k := portKey{found[0], u.name}
		q, ok := a.netPortOffered(k)
		if !ok {
			say(u, u.kakel+" offers no port called "+strconv.Quote(u.name)+" yet")
			continue
		}
		say(u, "")
		if p.used[k] {
			continue
		}
		// Agreed to as it is offered now, once in this run: kept from an
		// earlier run or not.
		p.used[k] = true
		c := netmember.ChoiceFor(k.kakel, q, true)
		// A port already turned on in Settings stays the user's choice:
		// -use-port taken out later must not turn it off.
		c.UsePort = !slices.ContainsFunc(p.choices, func(o netmember.PortChoice) bool {
			return o.Kakel == k.kakel && o.Name == k.name && o.AtStart && !o.UsePort
		})
		if err := m.SetPortChoice(c); err != nil {
			log.Printf("network: -use-port %s/%s: couldn't keep that it opens at start: %v", u.kakel, u.name, err)
		}
		p.choices = append(slices.DeleteFunc(p.choices, func(o netmember.PortChoice) bool { return o.Kakel == k.kakel && o.Name == k.name }), c)
		log.Printf("network: -use-port turns on %s on %s, at %s here", u.name, u.kakel, q.Local())
	}
}

// netPortChanged turns the port k off here, as its kakel offers it
// listening somewhere else here now, or as a SOCKS proxy or no longer
// one: it stops opening at start, and the user is told, in a notice
// that goes to the Window Log too, to turn it on again.
func (a *app) netPortChanged(k portKey) {
	p := &a.net.ports
	if m := a.net.m; m != nil {
		if err := m.SetPortChoice(netmember.PortChoice{Kakel: k.kakel, Name: k.name}); err != nil {
			log.Printf("network: forget that %s opens at start: %v", k.name, err)
		}
	}
	p.choices = slices.DeleteFunc(p.choices, func(o netmember.PortChoice) bool { return o.Kakel == k.kakel && o.Name == k.name })
	why := k.name + " on " + a.netPortKakelName(k.kakel) + " changed; turn it on again."
	if q, ok := a.netPortOffered(k); ok {
		where := "at " + q.Local()
		if q.SOCKS {
			where = "as a SOCKS proxy at " + q.Local()
		}
		why += " It would listen here " + where + ". It stays off until you turn it on."
	}
	a.failed(k.name+" changed", why)
}

// netPortOffered is the port k as its kakel offers it now.
func (a *app) netPortOffered(k portKey) (netmember.Port, bool) {
	for _, q := range a.net.ports.offered[k.kakel] {
		if q.Name == k.name {
			return q, true
		}
	}
	return netmember.Port{}, false
}

// netPortKakelName is what the kakel device, known by its ID, is called here.
func (a *app) netPortKakelName(device string) string {
	if n := a.newsName(device); n != "" {
		return n
	}
	return "a kakel of the network"
}

// netPort turns the port k on or off here, as the user asked: on, it
// opens at start too; off, it doesn't.
func (a *app) netPort(k portKey, on bool) {
	m := a.net.m
	if m == nil || !m.Joined() {
		a.failed("Couldn't turn the port on", errNotInNetwork.Error())
		return
	}
	delete(a.net.ports.problems, k)
	if on {
		if _, ok := a.netPortOffered(k); !ok {
			a.failed("Couldn't turn "+k.name+" on", a.netPortKakelName(k.kakel)+" doesn't share it any more.")
			return
		}
		if !a.netPortOpen(k) {
			return
		}
	} else {
		a.netPortClose(k, "")
	}
	a.netPortAtStart(k, on)
}

// netPortAtStart keeps whether the port k opens as this kakel starts.
func (a *app) netPortAtStart(k portKey, at bool) {
	m := a.net.m
	if m == nil {
		return
	}
	// What the user agrees to: the port as it listens here now, or as
	// it is offered now while off.
	port := netmember.Port{Name: k.name}
	if run := a.net.ports.runs[k]; run != nil {
		port = run.port
	} else if q, ok := a.netPortOffered(k); ok {
		port = q
	} else if at {
		a.failed("Couldn't keep whether "+k.name+" opens at start", a.netPortKakelName(k.kakel)+" doesn't share it any more.")
		return
	}
	c := netmember.ChoiceFor(k.kakel, port, at)
	if err := m.SetPortChoice(c); err != nil {
		a.failed("Couldn't keep whether "+k.name+" opens at start", err.Error())
		return
	}
	p := &a.net.ports
	p.choices = slices.DeleteFunc(p.choices, func(o netmember.PortChoice) bool { return o.Kakel == k.kakel && o.Name == k.name })
	if at {
		p.choices = append(p.choices, c)
	}
}

// netPortOpen opens the port k here: it listens on 127.0.0.1 at its
// port, and each connection goes to the kakel offering it. A port in use
// here is said so, and logged; no other is picked. It reports whether
// it opened.
func (a *app) netPortOpen(k portKey) bool {
	p := &a.net.ports
	port, ok := a.netPortOffered(k)
	if !ok {
		return false
	}
	if _, on := p.runs[k]; on {
		return true
	}
	l := p.links[k.kakel]
	if l == nil {
		sign, through, err := a.netReach(k.kakel)
		if err != nil {
			a.netPortFailed(k, err.Error())
			return false
		}
		l = &portLink{shown: a.netPortKakelName(k.kakel)}
		l.signWith(sign, through)
		if p.links == nil {
			p.links = map[string]*portLink{}
		}
		p.links[k.kakel] = l
	}
	t := remote.Tunnel{Kind: remote.LocalForward, Listen: port.Local(), Target: port.Addr}
	if port.SOCKS {
		t = remote.Tunnel{Kind: remote.DynamicForward, Listen: port.Local()}
	}
	name := port.Name
	// woe is set while the last stream failed, so the one after that
	// gets through says so once.
	var woe atomic.Bool
	setWoe := func(why string) {
		a.events <- func() {
			if run := p.runs[k]; run != nil && run.woe != why {
				run.woe = why
				a.showNetwork()
			}
		}
	}
	dial := func(ctx context.Context, target string) (net.Conn, error) {
		if !port.SOCKS {
			target = ""
		}
		c, err := l.dialPort(ctx, name, target)
		if err == nil && woe.Swap(false) {
			setWoe("")
		}
		return c, err
	}
	f, err := remote.OpenTunnelThrough(k.name+" on "+l.shown, dial, remote.TunnelConfig{
		Tunnel: t,
		OnError: func(err error) {
			log.Printf("network: a stream to %s on %s: %v", name, l.shown, err)
			woe.Store(true)
			setWoe("A connection failed: " + err.Error())
		},
		OnStopped: func(err error) {
			a.events <- func() {
				if run := p.runs[k]; run != nil {
					a.netPortClose(k, fmt.Sprintf("it stopped listening: %v", err))
					a.showNetwork()
				}
			}
		},
	})
	if err != nil {
		a.netPortFailed(k, portWords(port, err))
		return false
	}
	if p.runs == nil {
		p.runs = map[portKey]*portRun{}
	}
	p.runs[k] = &portRun{port: port, f: f}
	log.Printf("network: %s on %s listens at %s", name, l.shown, f.Addr())
	return true
}

// portWords says why port didn't open here: a port in use, plainly.
func portWords(port netmember.Port, err error) string {
	if errors.Is(err, syscall.EADDRINUSE) || strings.Contains(err.Error(), "address already in use") ||
		strings.Contains(err.Error(), "Only one usage of each socket address") {
		return fmt.Sprintf("%s is in use on this computer: something else listens there. Stop it, then turn %s on again.",
			port.Local(), port.Name)
	}
	return err.Error()
}

// netPortFailed says why the port k didn't open, in a notice that goes
// to the Window Log too, and beside the port until it is tried again.
func (a *app) netPortFailed(k portKey, why string) {
	p := &a.net.ports
	if p.problems == nil {
		p.problems = map[portKey]string{}
	}
	p.problems[k] = why
	a.failed("Couldn't open "+k.name+" from "+a.netPortKakelName(k.kakel), why)
}

// netPortClose stops the port k listening here, and says why where why
// isn't "".
func (a *app) netPortClose(k portKey, why string) {
	p := &a.net.ports
	run := p.runs[k]
	if run == nil {
		return
	}
	delete(p.runs, k)
	_ = run.f.Close()
	if why != "" {
		a.netPortFailed(k, why)
	}
	// The connection to its kakel goes with its last port.
	for o := range p.runs {
		if o.kakel == k.kakel {
			return
		}
	}
	if l := p.links[k.kakel]; l != nil {
		l.close()
		delete(p.links, k.kakel)
	}
}

// netOffer makes ports the ports this kakel offers, and syncs it.
func (a *app) netOffer(ports []netmember.Port) { a.netOfferThen(ports, func() {}) }

// netOfferThen is netOffer, with done run once it went through or failed.
func (a *app) netOfferThen(ports []netmember.Port, done func()) {
	m := a.net.m
	if m == nil || !m.Joined() {
		a.failed("Couldn't share the programs", errNotInNetwork.Error())
		done()
		return
	}
	ports = slices.Clone(ports)
	var wrote bool
	a.netStep(func(ctx context.Context) error {
		var err error
		wrote, err = m.OfferPorts(ports, a.net.ports.shut.Load())
		return err
	}, func(err error) {
		defer done()
		if a.net.m != m {
			return
		}
		if err != nil {
			a.failed("Couldn't share the programs", err.Error())
			return
		}
		a.netOwnStore(&ports)
		if !wrote {
			return
		}
		names := make([]string, len(ports))
		for i, q := range ports {
			names[i] = q.Name + " at " + q.Where()
		}
		if len(names) == 0 {
			log.Printf("network: this kakel offers no ports now")
		} else {
			log.Printf("network: this kakel offers %s", strings.Join(names, ", "))
		}
		go a.netRefresh(a.ctx, m, nil, 0)
	})
}

// netPortsShut notes whether Everything is off here, and tells the
// others, in the record of the ports this kakel offers, if it offers any:
// nobody reaches them then, and their lists say why.
func (a *app) netPortsShut(shut bool) {
	a.net.ports.shut.Store(shut)
	m := a.net.m
	if m == nil || !m.Joined() || a.net.info.Device == "" {
		return
	}
	wrote := false
	a.netStep(func(context.Context) error {
		own, err := m.OwnPorts()
		if err == nil {
			wrote, err = m.OfferPorts(own, a.net.ports.shut.Load())
		}
		return err
	}, func(err error) {
		if err != nil {
			log.Printf("network: say whether the ports this kakel offers can be reached: %v", err)
		}
		if wrote && a.net.m == m {
			go a.netRefresh(a.net.ctx, m, nil, 0)
		}
	})
}

// netPortsShown are the ports as Settings › Network shows them: those
// the others offer, each kakel's by name, and those this kakel offers.
func (a *app) netPortsShown() ([]NetPort, []netmember.Port) {
	p := &a.net.ports
	var out []NetPort
	for device, ports := range p.offered {
		for _, q := range ports {
			k := portKey{device, q.Name}
			np := NetPort{Kakel: device, KakelName: a.netPortKakelName(device), Name: q.Name, Where: q.Where(), SOCKS: q.SOCKS,
				Local: q.Local(), Problem: p.problems[k]}
			if run := p.runs[k]; run != nil {
				np.On, np.Local, np.Stream = true, run.f.Addr(), run.woe
			}
			np.AtStart = slices.ContainsFunc(p.choices, func(c netmember.PortChoice) bool {
				return c.Kakel == device && c.Name == q.Name && c.AtStart
			})
			out = append(out, np)
		}
	}
	slices.SortFunc(out, func(x, y NetPort) int {
		if c := strings.Compare(strings.ToLower(x.KakelName), strings.ToLower(y.KakelName)); c != 0 {
			return c
		}
		if c := strings.Compare(x.Kakel, y.Kakel); c != 0 {
			return c
		}
		return strings.Compare(strings.ToLower(x.Name), strings.ToLower(y.Name))
	})
	var own []netmember.Port
	if o := p.own.Load(); o != nil {
		own = slices.Clone(*o)
	}
	return out, own
}

// portFor is serve's way to the ports this kakel offers, for client c
// (see portTo). It runs on serve's goroutines.
func (a *app) portFor(ctx context.Context, c *serve.Client, name, target string) (net.Conn, error) {
	var key []byte
	if c != nil && c.Key() != nil {
		key = c.Key().Marshal()
	}
	return a.portTo(ctx, key, clientAddr(c), name, target)
}

// portTo opens a stream to the port name this kakel offers, for the
// client signed in with key, from who: only for a kakel of its network,
// only to a port it offers, at the address it offers it at; for a SOCKS
// port it offers, to target. Each refusal is logged. A phone's stream
// has checks of its own (phoneTo); both dial with dialOffered.
func (a *app) portTo(ctx context.Context, key []byte, who, name, target string) (net.Conn, error) {
	m := a.net.cur.Load()
	if m == nil || key == nil || !a.portLetsIn(key) || !m.LetsIn(key) {
		log.Printf("network: refused a stream to the port %q from %s: only the kakels of this kakel's network reach its ports", name, who)
		return nil, errors.New("only the kakels of this kakel's network reach its ports")
	}
	return a.dialOffered(ctx, name, target, who, false)
}

// dialOffered dials the port name this kakel offers, for who: at the
// address it offers it at, or, for a SOCKS port, at target. A phone
// never reaches a SOCKS port: it would hand the relay all this kakel
// reaches. Each refusal and failure is logged; a phone's by phoneTo,
// which keeps them to one a minute.
func (a *app) dialOffered(ctx context.Context, name, target, who string, phone bool) (net.Conn, error) {
	logf := log.Printf
	if phone {
		logf = func(string, ...any) {}
	}
	var port *netmember.Port
	if own := a.net.ports.own.Load(); own != nil {
		for i := range *own {
			if (*own)[i].Name == name {
				port = &(*own)[i]
			}
		}
	}
	if port == nil {
		logf("network: refused a stream to the port %q from %s: this kakel doesn't offer it", name, who)
		return nil, fmt.Errorf("this kakel offers no port called %q", name)
	}
	addr := port.Addr
	if port.SOCKS {
		if phone {
			logf("network: refused a stream to the port %q from %s: it is a SOCKS proxy, which phones can't reach", name, who)
			return nil, fmt.Errorf("%s is a SOCKS proxy, which phones can't reach", name)
		}
		if h, _, err := net.SplitHostPort(target); err != nil || h == "" {
			return nil, fmt.Errorf("the SOCKS port %q needs an address and a port to go to, not %q", name, target)
		}
		addr = target
	}
	dial := a.net.ports.dial
	if dial == nil {
		dial = (&net.Dialer{}).DialContext
	}
	conn, err := dial(ctx, "tcp", addr)
	if err != nil {
		logf("network: the port %s at %s, for %s: %v", name, addr, who, err)
		return nil, fmt.Errorf("%s at %s doesn't answer on this kakel: %v", name, addr, err)
	}
	return conn, nil
}

// portLetsIn reports whether the roster, as the program knows it now,
// lets in the kakel whose device key is key: a kakel taken off it loses
// the ports at once, before the copy on disk says so.
func (a *app) portLetsIn(key []byte) bool {
	allowed := a.net.ports.letIn.Load()
	pub, err := ssh.ParsePublicKey(key)
	if allowed == nil || err != nil {
		return false
	}
	_, ok := allowed.Who(pub)
	return ok
}

// clientAddr is where c came from, for the log.
func clientAddr(c *serve.Client) string {
	if c == nil {
		return "nobody"
	}
	return c.Addr
}

// portLink is the connection the ports of one kakel go over: made as the
// first stream needs it, and again after it drops.
type portLink struct {
	shown string
	// user is the user name it signs in as, "" for a window's.
	user string
	// dialing lets one stream connect at a time; the others wait for it.
	dialing sync.Mutex

	// mu guards the rest, and is never held while connecting, so
	// closing doesn't wait on a connection on its way.
	mu      sync.Mutex
	win     *serve.Window
	sign    *remote.DeviceSignIn
	through func(ctx context.Context) (net.Conn, error)
	closed  bool
}

// signWith is how the link signs in from now on, by the roster as it is.
// Where the other kakel's host key, or this kakel's own key, is not the
// one the open connection was made with, that connection ends: a key
// replaced because it was stolen must not keep a connection made with
// it. The next stream connects again with the new keys. It reports
// whether the keys are other than before.
func (l *portLink) signWith(sign *remote.DeviceSignIn, through func(ctx context.Context) (net.Conn, error)) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	other := !sameSignIn(l.sign, sign)
	if l.win != nil && !sameSignIn(l.sign, sign) {
		_ = l.win.Close()
		l.win = nil
	}
	l.sign, l.through = sign, through
	return other
}

// sameSignIn says a and b sign in with the same key, to the same host key.
func sameSignIn(a, b *remote.DeviceSignIn) bool {
	if a == nil || b == nil || a.HostKey == nil || b.HostKey == nil || a.Key == nil || b.Key == nil {
		return a == b
	}
	return bytes.Equal(a.HostKey.Marshal(), b.HostKey.Marshal()) &&
		bytes.Equal(a.Key.PublicKey().Marshal(), b.Key.PublicKey().Marshal())
}

// window is the connection, made now if there is none: signed in with
// this kakel's device key, and the other must show the host key the
// roster pins for it.
func (l *portLink) window(ctx context.Context) (*serve.Window, error) {
	l.dialing.Lock()
	defer l.dialing.Unlock()
	l.mu.Lock()
	win, closed, sign, through := l.win, l.closed, l.sign, l.through
	l.mu.Unlock()
	switch {
	case closed:
		return nil, errors.New("the port was closed")
	case win != nil:
		return win, nil
	}
	win, err := serve.Dial(ctx, serve.DialConfig{
		Addr: "kakel " + l.shown, Shown: l.shown, User: l.user, Reach: through, Keys: []ssh.Signer{sign.Key},
		HostKey: func(_ string, _ net.Addr, key ssh.PublicKey) error {
			if sign.HostKey == nil || !bytes.Equal(key.Marshal(), sign.HostKey.Marshal()) {
				return remote.ErrWrongHostKey
			}
			return nil
		},
	})
	if err != nil {
		return nil, err
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.closed {
		_ = win.Close()
		return nil, errors.New("the port was closed")
	}
	if !sameSignIn(l.sign, sign) {
		// Signed in with keys replaced meanwhile.
		_ = win.Close()
		return nil, errors.New("the keys changed while connecting")
	}
	l.win = win
	go func() {
		_ = win.Wait()
		l.drop(win)
	}()
	return win, nil
}

// drop forgets win, once it has gone, so the next stream connects again.
func (l *portLink) drop(win *serve.Window) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.win == win {
		l.win = nil
	}
}

// dialPort opens a stream to the port name, and for a SOCKS port on to
// target. A connection found gone is made again, once.
func (l *portLink) dialPort(ctx context.Context, name, target string) (net.Conn, error) {
	for try := 0; ; try++ {
		win, err := l.window(ctx)
		if err != nil {
			return nil, err
		}
		c, err := win.DialPort(ctx, name, target)
		if errors.Is(err, serve.ErrDisconnected) && try == 0 && ctx.Err() == nil {
			_ = win.Close()
			l.drop(win)
			continue
		}
		return c, err
	}
}

// close closes the connection, and makes no other.
func (l *portLink) close() {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.closed = true
	if l.win != nil {
		_ = l.win.Close()
		l.win = nil
	}
}
