package app

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/netip"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/marrasen/kakel/conf"
	"github.com/marrasen/kakel/netmember"
	"github.com/marrasen/kakel/network"
	"github.com/marrasen/kakel/relay"
)

// The hub on a server (review/network-from-nothing-plan.md, "The hub on
// a server"): kakel -serve -hub runs the network's hub as the desktop's
// kakel does (hubhere.go), in the same folder, on the port -hub names.
// With no network it waits to be claimed, and prints one line once,
// kakelhub1., that holds all claiming takes: the hub's addresses, its
// pin, door key and WireGuard key, its claim token, and this kakel's
// keys. The line stays good until it is used, across restarts;
// kakel -hub-claim prints it again. Pasted into Create a network, or Add
// a hub…, it claims the hub, and the roster names this kakel as a server
// and as the hub's kakel: it reads the roster from its own hub, and is
// one of your kakels.

// hubClaimEvery is how often kakel -serve -hub looks whether its hub was
// claimed.
var hubClaimEvery = time.Second

// keepHubFlags keeps what kakel -serve -hub was started with in the
// hub's folder dir, for kakel -hub-claim to print the same line: the port,
// the public names and TCP.
func keepHubFlags(dir string, o serveOptions) error {
	k := loadHubKept(dir)
	k.Port, k.Hosts, k.TCP, k.On, k.Asleep = o.hub, o.hubHosts(), o.hubTCP, true, true
	return saveHubKept(dir, k)
}

// serveHub starts the hub kakel -serve -hub asks for, in a network or
// before it is in one, and waits for it to be claimed when no network
// has it yet. Started without -hub, a kakel the roster names a hub's
// says so.
func (a *app) serveHub() error {
	o := a.opts.serve
	if o.hub == 0 {
		if rl, named := a.hubNamed(a.net.roster); named {
			log.Printf("hub: the network names this kakel the hub at %s, but kakel -serve was started without -hub: "+
				"your computers can't reach it", rl.Where())
		}
		return nil
	}
	if a.net.m != nil {
		err := hubRole(a.net.m)
		if err != nil {
			return fmt.Errorf("-hub: %w", err)
		}
	} else if root, err := a.networkRoot(); err != nil {
		return err
	} else if _, err := hubMember(root); err != nil {
		return fmt.Errorf("-hub: %w", err)
	}
	a.hub.keptRead = false
	if m := a.net.m; m != nil && m.Joined() {
		a.serveHubAsks(m)
	}
	if err := a.hubOpen(); err != nil {
		return fmt.Errorf("-hub: %w", err)
	}
	a.hub.srv.SetHubHosts(o.hubHosts())
	out := a.serveOut()
	tcp := ""
	if o.hubTCP && a.hub.tcp != nil {
		// Why it can't listen on TCP is logged, and so said here too.
		tcp = ", and on TCP port " + strconv.Itoa(a.hub.port)
	}
	forward := " Forward it on your router to this computer."
	if rl, ok := a.hubInRoster(); ok && rl.Hub.Port != a.hub.port {
		// The network sends nobody here: hubSayDiffers says what to do.
		forward = ""
	}
	_, _ = fmt.Fprintf(out, "kakel's hub runs on UDP port %d%s.%s\n", a.hub.port, tcp, forward)
	a.hubSayDiffers()
	if a.hub.srv.Owned() {
		if rl, named := a.hubNamed(a.net.roster); named && a.net.m != nil {
			a.hubBeside(a.net.m, rl)
		}
		if a.net.m == nil {
			a.hubAwaitClaim()
		}
		return nil
	}
	if m := a.net.m; m != nil && !m.Joined() {
		// Its keys in the line are the member's: they are in the
		// roster once it is approved.
		_, _ = fmt.Fprintln(out, "kakel is still joining its network: once it is in, kakel -hub-claim prints the line that adds its hub.")
		a.hubAwaitClaim()
		return nil
	}
	root, err := a.networkRoot()
	if err != nil {
		return err
	}
	line, fresh, err := hubLineAt(root)
	if err != nil {
		return fmt.Errorf("-hub: %w", err)
	}
	if fresh && !keptSomewhere(out) {
		printHubLine(out, line, a.net.m != nil)
	} else {
		// The line holds the claim token, which a log keeps for others to
		// read.
		_, _ = fmt.Fprintln(out, "kakel's hub belongs to no network yet. Type kakel -hub-claim here: it prints the line that claims it.")
	}
	if why := hubNowhere(line); why != "" {
		log.Printf("hub: %s", why)
	}
	a.hubAwaitClaim()
	return nil
}

// serveHubAsks asks the home's name whether another hub took the place of
// the one kakel -serve -hub runs, before it serves, and sets that one aside
// when it did. A hub started again after that is a new one.
func (a *app) serveHubAsks(m *netmember.Member) {
	if !a.hubOwned() {
		return
	}
	if _, named := a.hubNamed(a.net.roster); named {
		if err := a.net.mu.Do(a.ctx, func(ctx context.Context) error {
			ctx, cancel := context.WithTimeout(ctx, hubAskFirst)
			defer cancel()
			_, err := m.AskNewHubs(ctx)
			return err
		}); err != nil {
			log.Printf("hub: ask for a newer roster before it serves: %v", err)
		}
		if r, err := m.Roster(); err == nil {
			was := a.net.roster
			a.netNames()
			a.net.roster, a.net.names = r, m.Names()
			a.netChanged(was, r)
		}
	}
	if was, handing := a.hubWas(m); was && !handing {
		a.hubStandsDown(false)
	}
}

// hubMember is the network this kakel, kept under root, is in or joins,
// nil for none. A laptop or desktop is refused: its hub is its own.
func hubMember(root string) (*netmember.Member, error) {
	m, err := netmember.Find(root)
	if err != nil || m == nil {
		return nil, err
	}
	return m, hubRole(m)
}

// hubRole refuses a laptop or desktop of a network, whose hub kakel
// -serve -hub must leave alone.
func hubRole(m *netmember.Member) error {
	if m.Info.Role != network.RoleServer {
		return errors.New("this kakel is a laptop or desktop of its network: it runs a hub from Settings › Network")
	}
	return nil
}

// hubKakelKeys are the keys of the kakel that runs the hub kept in dir:
// those of its network m, or with none the ones kept for the hub to name.
func hubKakelKeys(dir string, m *netmember.Member) (netmember.Keys, error) {
	if m != nil {
		return m.KeysNow(), nil
	}
	return netmember.HubKeys(dir)
}

// hubNowhere says that no other computer can reach a hub by its line,
// which names no address, and what to do; "" when it names one.
func hubNowhere(l relay.HubLine) string {
	if len(l.Hosts) > 0 || len(l.LAN) > 0 {
		return ""
	}
	return "The hub's line has no address your other computers can reach the hub at: start it with -hub-name and its public name " +
		"or address, as -hub-name home.example.net, and use the line it has then"
}

// hubInRoster is the network's entry for the hub this kakel runs: as the
// kakel's own roster has it, or the hub's before the kakel is in.
func (a *app) hubInRoster() (network.Relay, bool) {
	if rl, named := a.hubNamed(a.net.roster); named {
		return rl, true
	}
	if a.hub.srv == nil {
		return network.Relay{}, false
	}
	return a.hub.srv.HubEntry()
}

// hubDiffers says what kakel -serve -hub was started with, o, that the
// network doesn't have for the hub, rl: the kakels go by the network, so
// they can't find the hub by what changed here. Each says what to do.
func hubDiffers(rl network.Relay, o serveOptions) []string {
	if rl.Hub == nil {
		return nil
	}
	var out []string
	if rl.Hub.Port != o.hub {
		out = append(out, fmt.Sprintf("-hub is %d, but the network has UDP port %d for this hub: your computers and phones look for it there, and can't reach it. "+
			"Start it with -hub %d", o.hub, rl.Hub.Port, rl.Hub.Port))
	}
	var fresh []string
	for _, h := range o.hubHosts() {
		if !slices.Contains(rl.Hub.Hosts, h) {
			fresh = append(fresh, h)
		}
	}
	if len(fresh) > 0 {
		has := "no public name"
		if len(rl.Hub.Hosts) > 0 {
			has = strings.Join(rl.Hub.Hosts, ", ")
		}
		out = append(out, fmt.Sprintf("-hub-name gives %s, but the network has %s for this hub: your computers don't try the new name. "+
			"-hub-name counts only until the hub is claimed. Once they can't reach the hub, type the new name on a laptop or desktop, "+
			"in Settings › Network, under the hub", strings.Join(fresh, ", "), has))
	}
	switch {
	case rl.Hub.TCP && !o.hubTCP:
		out = append(out, "the network says this hub also listens on TCP, but it was started without -hub-tcp: "+
			"your computers can't reach it from networks that block UDP. Start it with -hub-tcp")
	case !rl.Hub.TCP && o.hubTCP:
		out = append(out, "-hub-tcp is given, but the network doesn't say this hub listens on TCP, so your computers don't try it: "+
			"-hub-tcp counts only until the hub is claimed. Leave it out")
	}
	return out
}

// hubSayDiffers logs what hubDiffers says, once for each change. The log
// of kakel -serve is also what it prints.
func (a *app) hubSayDiffers() {
	var say []string
	if rl, ok := a.hubInRoster(); ok {
		say = hubDiffers(rl, a.opts.serve)
	}
	all := strings.Join(say, "\n")
	if all == a.hub.differs {
		return
	}
	a.hub.differs = all
	for _, s := range say {
		log.Printf("hub: %s", s)
	}
}

// hubLineAt is the line of the hub kept under root, as kakel -serve -hub
// started it last, and whether its claim token is new, so the line was
// never printed. The kakel's keys in it are those of its network when it
// is in one, or else the keys kept for the hub to name.
func hubLineAt(root string) (relay.HubLine, bool, error) {
	dir := filepath.Join(root, "hub")
	k := loadHubKept(dir)
	if k.Port == 0 {
		return relay.HubLine{}, false, errors.New("no hub runs here: start one with kakel -serve -hub and a UDP port, as 24873")
	}
	m, err := hubMember(root)
	if err != nil {
		return relay.HubLine{}, false, err
	}
	if m != nil && !m.Joined() {
		return relay.HubLine{}, false, errors.New("this kakel is still joining its network: once it is in, kakel -hub-claim prints the line that adds its hub")
	}
	keys, err := hubKakelKeys(dir, m)
	if err != nil {
		return relay.HubLine{}, false, err
	}
	c, err := relay.KeptHubClaim(dir)
	if err != nil {
		return relay.HubLine{}, false, err
	}
	dev := keys.Line(network.RoleServer)
	l := relay.HubLine{Port: k.Port, Hosts: slices.Clone(k.Hosts), TCP: k.TCP,
		LAN: relay.LANAddrs(&net.UDPAddr{Port: k.Port}),
		Pin: c.Pin, Door: c.Door, WireGuard: c.WireGuard[:], Token: c.Token,
		Device: dev.DeviceKey, Host: dev.HostKey, Box: dev.BoxKey}
	return l, c.Fresh, nil
}

// printHubLine says the hub's line, and what to do with it. inNetwork
// says this kakel is in a network already, which the line adds the hub
// to.
func printHubLine(out io.Writer, l relay.HubLine, inNetwork bool) {
	where := "Settings › Network › Create a network, or Add a hub… in the network you have"
	if inNetwork {
		where = "Settings › Network › Add a hub…, in this kakel's network"
	}
	_, _ = fmt.Fprintf(out, "The hub belongs to no network yet. To claim it, paste this one line into kakel on a laptop or desktop, in %s. "+
		"It also makes this kakel one of yours:\n\n    %s\n\n"+
		"  Device key:  %s\n\n"+
		"kakel there asks first, and shows a device key: check that it is this one.\n"+
		"The line stays good until it is used. kakel -hub-claim prints it again.\n", where, l, l.Kakel().Fingerprint())
}

// PrintHubClaim prints the line of the hub kakel -serve -hub runs on this
// computer again, for kakel -hub-claim.
func PrintHubClaim(out io.Writer) error {
	root, err := conf.Private()
	if err != nil {
		return err
	}
	return printHubClaimAt(out, root)
}

func printHubClaimAt(out io.Writer, root string) error {
	m, _ := netmember.Find(root)
	l, _, err := hubLineAt(root)
	if errors.Is(err, relay.ErrHubClaimed) {
		return errors.New("kakel -hub-claim: the hub here belongs to a network already, so it has no line to print")
	}
	if err != nil {
		return fmt.Errorf("kakel -hub-claim: %w", err)
	}
	printHubLine(out, l, m != nil)
	if why := hubNowhere(l); why != "" {
		_, _ = fmt.Fprintf(out, "\n%s.\n", why)
	}
	return nil
}

// hubAwaitClaim looks every hubClaimEvery whether the hub kakel -serve
// -hub runs was claimed, and once it is, makes this kakel a member of the
// network that claimed it. In a network already, the roster names the
// hub once it is added, and nothing more is waited for.
func (a *app) hubAwaitClaim() {
	if a.hub.awaiting {
		return
	}
	a.hub.awaiting = true
	ctx, every := a.ctx, hubClaimEvery
	go func() {
		for sleepFor(ctx, every) {
			over := make(chan bool, 1)
			a.toLoop(func() { over <- a.hubClaimed() })
			select {
			case o := <-over:
				if o {
					return
				}
			case <-ctx.Done():
				return
			}
		}
	}()
}

// hubClaimed looks whether the hub was claimed, and starts making this
// kakel a member of the network that did. It reports whether nothing is
// left to wait for.
func (a *app) hubClaimed() bool {
	srv := a.hub.srv
	if srv == nil || a.net.m != nil && a.net.m.Joined() {
		a.hub.awaiting = false
		return true
	}
	if !srv.Owned() || a.net.m != nil || a.hub.joining {
		return false
	}
	root, err := a.networkRoot()
	if err != nil {
		log.Printf("hub: %v", err)
		return false
	}
	dir, _ := a.hubDir()
	h := netmember.OwnHub{Dir: dir, Pin: srv.Pin(), Door: srv.DoorKey(), Genesis: srv.Genesis(), DeviceName: deviceName(),
		At: []string{netip.AddrPortFrom(netip.MustParseAddr("127.0.0.1"), uint16(a.hub.port)).String()}}
	a.hub.joining = true
	var m *netmember.Member
	a.netStep(func(ctx context.Context) error {
		var err error
		m, err = netmember.JoinOwnHub(ctx, root, h)
		return err
	}, func(err error) {
		a.hub.joining = false
		if m == nil {
			if why := err.Error(); why != a.hub.joinProblem {
				a.hub.joinProblem = why
				log.Printf("hub: claimed, but this kakel isn't in the network yet: %v", err)
			}
			return
		}
		a.hub.joinProblem = ""
		if err != nil {
			log.Printf("hub: in the network, waiting for its key: %v", err)
		}
		log.Printf("hub: claimed: this kakel is in the network now, as %s", m.Told().DeviceName)
		_, _ = fmt.Fprintf(a.serveOut(), "The hub was claimed: this kakel is in the network now, as a server.\n")
		a.netTake(m)
	})
	return false
}

// hubServedKnows has a kakel -serve -hub that the roster names its hub's
// reach it on loopback, as the roster names it: claimed in a network it
// was in already, the roster says so only as the hub is added.
func (a *app) hubServedKnows() {
	if !a.opts.serve.on || a.hub.srv == nil || a.net.m == nil {
		return
	}
	if rl, named := a.hubNamed(a.net.roster); named {
		a.hubBeside(a.net.m, rl)
		a.hubSayDiffers()
	}
}
