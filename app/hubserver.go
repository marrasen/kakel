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
				"your kakels can't reach it", rl.Where())
		}
		return nil
	}
	dir, err := a.hubDir()
	if err != nil {
		return err
	}
	if err := keepHubFlags(dir, o); err != nil {
		return fmt.Errorf("-hub: couldn't keep the hub's settings: %w", err)
	}
	a.hub.keptRead = false
	if err := a.hubOpen(); err != nil {
		return fmt.Errorf("-hub: %w", err)
	}
	a.hub.srv.SetHubHosts(o.hubHosts())
	out := a.serveOut()
	tcp := ""
	if o.hubTCP && a.hub.tcp != nil {
		tcp = ", and on TCP port " + strconv.Itoa(a.hub.port)
	}
	_, _ = fmt.Fprintf(out, "kakel's hub runs on UDP port %d%s. Forward it on your router to this computer.\n", a.hub.port, tcp)
	if a.hub.tcpProblem != "" {
		_, _ = fmt.Fprintln(out, a.hub.tcpProblem+".")
	}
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
		log.Printf("hub: its line: %v", err)
		return fmt.Errorf("-hub: %w", err)
	}
	if fresh {
		printHubLine(out, line, a.net.m != nil)
	} else {
		say := "kakel's hub belongs to no network yet. kakel -hub-claim prints the line that claims it."
		log.Printf("hub: %s", say)
		_, _ = fmt.Fprintln(out, say)
	}
	a.hubAwaitClaim()
	return nil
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
	m, err := netmember.Find(root)
	if err != nil {
		return relay.HubLine{}, false, err
	}
	var keys netmember.Keys
	switch {
	case m != nil && !m.Joined():
		return relay.HubLine{}, false, errors.New("this kakel is still joining its network: once it is in, kakel -hub-claim prints the line that adds its hub")
	case m != nil && m.Info.Role != network.RoleServer:
		return relay.HubLine{}, false, errors.New("this kakel is a laptop or desktop of its network: it runs a hub from Settings › Network")
	case m != nil:
		keys = m.Keys
	default:
		if keys, err = netmember.HubKeys(dir); err != nil {
			return relay.HubLine{}, false, err
		}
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
		"The line stays good until it is used. kakel -hub-claim prints it again.\n", where, l)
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
	ctx := a.ctx
	go func() {
		for sleepFor(ctx, hubClaimEvery) {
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
		log.Printf("hub: claimed: this kakel is in the network now, as %s", m.Info.DeviceName)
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
	}
}
