package app

import (
	"context"
	"crypto/ed25519"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"math/rand/v2"
	"net"
	"net/http"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/marrasen/kakel/internal/awake"
	"github.com/marrasen/kakel/internal/filelock"
	"github.com/marrasen/kakel/netmember"
	"github.com/marrasen/kakel/network"
	"github.com/marrasen/kakel/relay"
)

// The hub in this kakel (review/network-from-nothing-plan.md, "The hub
// inside kakel"): the place the network's kakels and phones meet, run in
// the desktop's own kakel, on one UDP port and no TCP. It is a network
// relay (relay.NetworkServer) kept in the folder hub beside the
// networks, locked, as kakel -serve may run beside the desktop's kakel.
// Making a network with it here, the kakel claims it at once, with a
// claim token held in memory. While it runs, kakel stays in the tray
// when its last window closes, keeps the computer awake on mains power
// when asked to, and Exit asks first. The kakel beside it reaches it as
// the others do, over its UDP port, and on loopback too.

// The hub's intents, from Settings › Network.
type (
	// NetworkHub starts the hub this kakel runs, or stops it after a
	// yes.
	NetworkHub struct{ On bool }
	// NetworkHubAwake keeps the computer awake while the hub runs, on
	// mains power, or no longer.
	NetworkHubAwake struct{ On bool }
	// NetworkHubTCP has the hub also listen on TCP, at its one port, for
	// networks that block UDP, or no longer.
	NetworkHubTCP struct{ On bool }
)

// NetHubHere is the hub this kakel runs, as Settings › Network shows it.
type NetHubHere struct {
	// Runs says it runs now. Port is its one UDP port, and At this
	// computer's address at home, which the router's port forward
	// leads to.
	Runs bool
	Port int
	At   string
	// Problem says why it doesn't run, in words; Firewall what may keep
	// the others out, each with what to change.
	Problem  string
	Firewall []string
	// Awake says it keeps the computer awake, Held that it does now, and
	// Battery that the computer runs on its battery, so it doesn't.
	// AwakeProblem says why it can't.
	Awake, Held, Battery bool
	AwakeProblem         string
	// TCP says it also listens on TCP, and Named that the roster gives
	// it a public name, which TCP needs.
	TCP, Named bool
}

// NetHubPlan is what making a network with the hub here would take, for
// the Create form: the port to forward, and where to. Laptop says the
// computer has a battery, which makes a poor hub.
type NetHubPlan struct {
	Port   int
	At     string
	Laptop bool
}

// hubHere is the hub this kakel runs.
type hubHere struct {
	srv  *relay.NetworkServer
	lock *os.File
	tcp  net.Listener
	// port is the one UDP port, and bound where the hub listens.
	port  int
	bound netip.AddrPort
	// problem says why it doesn't run; firewall what may keep the others
	// out, as last looked; checks counts the looks, so an old one is
	// dropped.
	problem  string
	firewall []string
	checks   int
	hold     holder
	// told says the tray was turned on for it once already.
	told bool
	// kept is hub.json as last read or written, once keptRead; plan is
	// the Create form's, once made.
	kept     hubKept
	keptRead bool
	plan     *NetHubPlan
}

// hubKept is what the hub keeps of itself, hub.json in its folder: its
// port, chosen once, whether it runs, and its switches.
type hubKept struct {
	Port int  `json:"port"`
	On   bool `json:"on,omitzero"`
	// Asleep says the computer may sleep while the hub runs: kept
	// awake is the default.
	Asleep bool `json:"asleep,omitzero"`
	TCP    bool `json:"tcp,omitzero"`
}

// hubFile and hubLockFile are the files the hub's folder holds beside
// the network relay's own.
const (
	hubFile     = "hub.json"
	hubLockFile = "lock"
)

// The ports a hub's one port is picked from, once: high enough to be
// nobody's, and below the range systems hand out for outgoing calls.
const (
	hubPortLow  = 20000
	hubPortHigh = 32000
)

// awakeStart keeps the computer awake; a test sets its own.
var awakeStart = func(changed func()) holder { return awake.Start("kakel is your network's hub", changed) }

// holder is what staying awake is, to the hub: an *awake.Hold.
type holder interface {
	State() (held, battery bool, err error)
	Stop()
}

// hubDir is the hub's folder.
func (a *app) hubDir() (string, error) {
	root, err := a.networkRoot()
	if err != nil {
		return "", err
	}
	return filepath.Join(root, "hub"), nil
}

// loadHubKept reads hub.json in dir; nothing kept is the zero hubKept.
func loadHubKept(dir string) hubKept {
	var k hubKept
	b, err := os.ReadFile(filepath.Join(dir, hubFile))
	if err != nil {
		if !errors.Is(err, fs.ErrNotExist) {
			log.Printf("hub: read %s: %v", hubFile, err)
		}
		return k
	}
	if err := json.Unmarshal(b, &k); err != nil {
		log.Printf("hub: %s in %s is damaged, and is made anew: %v", hubFile, dir, err)
		return hubKept{}
	}
	if k.Port < 1 || k.Port > 65535 {
		k.Port = 0
	}
	return k
}

// saveHubKept keeps k as hub.json in dir.
func saveHubKept(dir string, k hubKept) error {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	b, err := json.Marshal(k)
	if err != nil {
		return err
	}
	tmp := filepath.Join(dir, hubFile+".new")
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, filepath.Join(dir, hubFile))
}

// hubKeep changes what the hub keeps with change, and says when it
// can't.
func (a *app) hubKeep(change func(k *hubKept)) {
	dir, err := a.hubDir()
	if err != nil {
		log.Printf("hub: %v", err)
		return
	}
	k := loadHubKept(dir)
	change(&k)
	a.hub.kept, a.hub.keptRead = k, true
	if err := saveHubKept(dir, k); err != nil {
		log.Printf("hub: keep %s: %v", hubFile, err)
		a.failed("Couldn't keep the hub's settings", err.Error())
	}
}

// hubKept is what the hub keeps, as last read or written.
func (a *app) hubKept() hubKept {
	if !a.hub.keptRead {
		if dir, err := a.hubDir(); err == nil {
			a.hub.kept = loadHubKept(dir)
		}
		a.hub.keptRead = true
	}
	return a.hub.kept
}

// pickHubPort is a UDP port from hubPortLow to hubPortHigh that nothing
// on this computer has now.
func pickHubPort() (int, error) {
	for range 40 {
		p := hubPortLow + rand.IntN(hubPortHigh-hubPortLow+1)
		c, err := net.ListenPacket("udp", ":"+strconv.Itoa(p))
		if err != nil {
			continue
		}
		_ = c.Close()
		return p, nil
	}
	return 0, errors.New("found no free UDP port from 20000 to 32000")
}

// hubPort is the hub's port, kept in dir: picked the first time.
func hubPort(dir string) (int, error) {
	k := loadHubKept(dir)
	if k.Port != 0 {
		return k.Port, nil
	}
	p, err := pickHubPort()
	if err != nil {
		return 0, err
	}
	k.Port = p
	if err := saveHubKept(dir, k); err != nil {
		return 0, err
	}
	return p, nil
}

// hubPlan is what making the network with the hub here would take: the
// port, picked the first time and kept, and this computer's address at
// home.
func (a *app) hubPlan() *NetHubPlan {
	if a.hub.plan == nil {
		p := a.hubPlanning()
		a.hub.plan = &p
	}
	return a.hub.plan
}

func (a *app) hubPlanning() NetHubPlan {
	plan := NetHubPlan{Laptop: hasBattery()}
	dir, err := a.hubDir()
	if err != nil {
		return plan
	}
	if a.hub.port != 0 {
		plan.Port = a.hub.port
	} else if p, err := hubPort(dir); err == nil {
		plan.Port = p
		a.hub.keptRead = false
	} else {
		log.Printf("hub: %v", err)
	}
	plan.At = hubAtHome(plan.Port)
	return plan
}

// hasBattery reports whether the computer has a battery; a test sets its
// own.
var hasBattery = awake.Battery

// hubAtHome is this computer's likeliest address at home, with no port:
// what the router forwards to.
func hubAtHome(port int) string {
	if port == 0 {
		return ""
	}
	at := relay.LANAddrs(&net.UDPAddr{Port: port})
	if len(at) == 0 {
		return ""
	}
	host, _, err := net.SplitHostPort(at[0])
	if err != nil {
		return ""
	}
	return host
}

// hubOpen starts the hub kept in its folder, on its port. Its error is
// said in words, and kept as the hub's problem.
func (a *app) hubOpen() error {
	if a.hub.srv != nil {
		return nil
	}
	err := a.hubOpening()
	if err != nil {
		a.hub.problem = capital(err.Error())
		log.Printf("hub: %v", err)
		return err
	}
	a.hub.problem = ""
	return nil
}

func (a *app) hubOpening() error {
	dir, err := a.hubDir()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("couldn't make the hub's folder: %w", err)
	}
	lock, err := os.OpenFile(filepath.Join(dir, hubLockFile), os.O_RDWR|os.O_CREATE, 0o600)
	if err != nil {
		return fmt.Errorf("couldn't open the hub's folder: %w", err)
	}
	if ok, err := filelock.Try(lock); err != nil || !ok {
		_ = lock.Close()
		if err != nil && !errors.Is(err, filelock.ErrUnsupported) {
			return fmt.Errorf("couldn't lock the hub's folder: %w", err)
		}
		if err == nil {
			return errors.New("another kakel on this computer runs this hub already, as kakel -serve does: close it first")
		}
	}
	fail := func(err error) error {
		_ = filelock.Unlock(lock)
		_ = lock.Close()
		return err
	}
	port, err := hubPort(dir)
	if err != nil {
		return fail(err)
	}
	srv, err := relay.NewNetworkServer(dir)
	if err != nil {
		return fail(fmt.Errorf("couldn't open the hub: %w", err))
	}
	srv.SetLog(func(format string, args ...any) { log.Printf("hub: "+format, args...) })
	door, err := relay.KeptDoorKey(dir)
	if err != nil {
		_ = srv.Close()
		return fail(err)
	}
	if r := a.net.roster; r != nil {
		srv.SetHubHosts(a.hubHosts(r))
	}
	bound, err := srv.StartHub(":"+strconv.Itoa(port), door)
	if err != nil {
		_ = srv.Close()
		if relay.PortTaken(err) {
			return fail(fmt.Errorf("UDP port %d is in use by another program, or by kakel of another user on this computer. "+
				"Close it, and turn the hub on again", port))
		}
		return fail(fmt.Errorf("couldn't listen on UDP port %d: %w", port, err))
	}
	a.hub.srv, a.hub.lock, a.hub.port, a.hub.bound = srv, lock, port, bound
	log.Printf("hub: runs on UDP port %d, for your kakels and phones; its fingerprint is %s", port, relay.Fingerprint(srv.Pin()))
	k := loadHubKept(dir)
	a.hub.kept, a.hub.keptRead = k, true
	if k.TCP {
		a.hubListenTCP()
	}
	if !k.Asleep {
		a.hubAwake(true)
	}
	a.hubCheckFirewall()
	return nil
}

// hubListenTCP has the hub also listen on TCP, at its port, on every
// address: Also listen on TCP.
func (a *app) hubListenTCP() {
	if a.hub.srv == nil || a.hub.tcp != nil {
		return
	}
	ln, err := net.Listen("tcp", ":"+strconv.Itoa(a.hub.port))
	if err != nil {
		a.hub.problem = fmt.Sprintf("Couldn't listen on TCP port %d: %v", a.hub.port, err)
		log.Printf("hub: %s", a.hub.problem)
		return
	}
	a.hub.tcp = ln
	srv := a.hub.srv
	go func() {
		if err := srv.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) && !errors.Is(err, net.ErrClosed) {
			log.Printf("hub: TCP stopped: %v", err)
		}
	}()
	log.Printf("hub: also listens on TCP port %d", a.hub.port)
}

// hubStopTCP stops listening on TCP.
func (a *app) hubStopTCP() {
	if a.hub.tcp != nil {
		_ = a.hub.tcp.Close()
		a.hub.tcp = nil
		log.Printf("hub: listens on TCP no more")
	}
}

// hubAwake keeps the computer awake while the hub runs, or no longer.
func (a *app) hubAwake(on bool) {
	switch {
	case on && a.hub.hold == nil && a.hub.srv != nil:
		a.hub.hold = awakeStart(func() { a.toLoop(a.hubAwakeChanged) })
	case !on && a.hub.hold != nil:
		a.hub.hold.Stop()
		a.hub.hold = nil
	}
}

// hubAwakeChanged shows how staying awake stands, and logs why it can't.
func (a *app) hubAwakeChanged() {
	if a.hub.hold == nil {
		return
	}
	held, battery, err := a.hub.hold.State()
	switch {
	case err != nil:
		log.Printf("hub: can't keep this computer awake: %v", err)
	case held:
		log.Printf("hub: keeps this computer awake while it has mains power")
	case battery:
		log.Printf("hub: this computer runs on its battery, and may sleep")
	}
	a.showNetwork()
}

// hubCheckFirewall looks, off the program's goroutine, for what keeps
// the others from the hub, and shows it on the Network page. Each cause
// found is logged too.
func (a *app) hubCheckFirewall() {
	a.hub.checks++
	n, port, ctx := a.hub.checks, a.hub.port, a.ctx
	go func() {
		// Windows asks its question as the hub starts: the answer is
		// looked at once it may have been given.
		select {
		case <-time.After(hubFirewallAfter):
		case <-ctx.Done():
			return
		}
		got := hubFirewallCheck(ctx, port)
		a.toLoop(func() {
			if a.hub.checks != n || a.hub.srv == nil {
				return
			}
			if !slices.Equal(got, a.hub.firewall) {
				for _, s := range got {
					log.Printf("hub: %s", s)
				}
			}
			a.hub.firewall = got
			a.showNetwork()
		})
	}()
}

// hubFirewallAfter is how long after the hub starts the firewall is
// looked at.
var hubFirewallAfter = 5 * time.Second

// hubClose stops the hub, saying goodbye to the kakels first so they try
// again at once, and lets go of its folder. What it holds stays there.
func (a *app) hubClose() {
	if a.hub.srv == nil {
		return
	}
	a.hubStopTCP()
	a.hubAwake(false)
	_ = a.hub.srv.Close()
	_ = filelock.Unlock(a.hub.lock)
	_ = a.hub.lock.Close()
	a.hub.srv, a.hub.lock, a.hub.bound, a.hub.firewall = nil, nil, netip.AddrPort{}, nil
	a.hub.checks++
	log.Printf("hub: stopped")
}

// hubHosts are the public names r gives the hub this kakel runs.
func (a *app) hubHosts(r *network.Roster) []string {
	if rl, ok := a.hubNamed(r); ok {
		return slices.Clone(rl.Hub.Hosts)
	}
	return nil
}

// hubNamed is the relay of r that names this kakel as its hub's.
func (a *app) hubNamed(r *network.Roster) (network.Relay, bool) {
	if r == nil || a.net.info.Device == "" {
		return network.Relay{}, false
	}
	for _, rl := range r.Relays {
		if rl.Hub != nil && rl.Hub.Device == a.net.info.Device {
			return rl, true
		}
	}
	return network.Relay{}, false
}

// hubTake starts the hub with the network m, when it ran as kakel last
// closed and the roster still names this kakel its hub's.
func (a *app) hubTake(m *netmember.Member) {
	rl, ok := a.hubNamed(a.net.roster)
	if !ok || !a.hubKept().On {
		return
	}
	if a.opts.serve.on {
		// kakel -serve runs no hub of the desktop's: that is -hub's,
		// one day.
		return
	}
	if err := a.hubOpen(); err != nil {
		a.failed("Couldn't start the hub", capital(err.Error()))
		return
	}
	a.hubBeside(m, rl)
	a.hubTray()
}

// hubBeside has the kakel beside the hub reach it on loopback too, as a
// computer with no network but its own does.
func (a *app) hubBeside(m *netmember.Member, rl network.Relay) {
	at := netip.AddrPortFrom(netip.MustParseAddr("127.0.0.1"), uint16(a.hub.port)).String()
	if !slices.Contains(m.HubAt(rl.Address), at) {
		m.SetHubAt(rl.Address, append(m.HubAt(rl.Address), at))
	}
}

// hubTray turns the tray on while the hub runs, and says so once: a
// kakel that ends with its last window would end the hub with it.
func (a *app) hubTray() {
	if a.traySet.Set == nil || !a.opts.Trays() || a.settings == nil || a.settings.Tray() {
		return
	}
	if err := a.settings.PutTray(true); err != nil {
		log.Printf("hub: turn the tray on: %v", err)
		return
	}
	a.showTray()
	if !a.hub.told {
		a.hub.told = true
		a.notify("kakel stays in the tray",
			"While this computer is the hub, closing kakel's last window leaves kakel running. Quit kakel from the tray's menu.", "")
	}
}

// hubForCreate starts the hub here for a new network, and claims it: the
// roster's entry for it, under a made-up address, its door key, where it
// answers at home, where this kakel alone reaches it, and the claim
// token, held in memory. host is the home's public name, as typed, or
// "".
func (a *app) hubForCreate(host string) (rl network.Relay, door []byte, lan, at []string, claim string, err error) {
	var hosts []string
	if host = strings.TrimSpace(host); host != "" {
		if h, _, err := net.SplitHostPort(host); err == nil {
			host = h
		}
		if err := network.CheckHubHost(host); err != nil {
			return rl, nil, nil, nil, "", err
		}
		hosts = []string{host}
	}
	if say := hubFirewallAhead(); say != "" && a.hub.srv == nil {
		a.notify("This computer becomes the hub", say, "")
	}
	if err := a.hubOpen(); err != nil {
		return rl, nil, nil, nil, "", err
	}
	srv := a.hub.srv
	if srv.Owned() {
		// It belongs to a network already: one made here before, and
		// left. A hub is not handed from one network to another.
		a.hubClose()
		dir, _ := a.hubDir()
		return rl, nil, nil, nil, "", fmt.Errorf("this computer's hub belongs to another network still. To start anew, move the folder %s away", dir)
	}
	srv.SetHubHosts(hosts)
	if claim, err = srv.ClaimHere(); err != nil {
		return rl, nil, nil, nil, "", err
	}
	key, _ := srv.WireGuardKey()
	port := a.hub.port
	rl = network.Relay{Address: network.HubAddress(), Pin: srv.Pin(),
		Hub:       &network.Hub{Port: port, Hosts: hosts},
		WireGuard: &network.RelayWG{Key: key[:], Port: port}}
	lan = relay.LANAddrs(net.UDPAddrFromAddrPort(a.hub.bound))
	at = []string{netip.AddrPortFrom(netip.MustParseAddr("127.0.0.1"), uint16(port)).String()}
	return rl, srv.DoorKey(), lan, at, claim, nil
}

// hubCreated is the end of making a network with the hub here: took says
// the hub took the network, which then runs it from now on.
func (a *app) hubCreated(took bool) {
	if !took {
		a.hubClose()
		return
	}
	a.hubKeep(func(k *hubKept) { k.On = true })
	a.hubTray()
	a.showNetwork()
}

// hubSwitch is the hub's switch: on starts it again, off stops it after
// a yes.
func (a *app) hubSwitch(on bool) {
	rl, named := a.hubNamed(a.net.roster)
	if on {
		if a.hub.srv != nil || !named {
			return
		}
		if err := a.hubOpen(); err != nil {
			a.failed("Couldn't start the hub", capital(err.Error()))
			a.showNetwork()
			return
		}
		a.hubKeep(func(k *hubKept) { k.On = true })
		if m := a.net.m; m != nil {
			a.hubBeside(m, rl)
		}
		netmember.HubPool().Moved()
		a.netWake()
		a.hubTray()
		a.showNetwork()
		return
	}
	if a.hub.srv == nil {
		a.hubKeep(func(k *hubKept) { k.On = false })
		return
	}
	go func() {
		ans, err := a.ask(a.ctx, Ask{Title: "Stop the hub?", Icon: "network",
			Text: "This computer is " + hubNetName(a.net.info.Name) + "'s hub. While it is off, your computers can't reach each other " +
				"from different places, and phones can't reach them. At home they still reach each other.",
			Yes: "Stop", Danger: true})
		a.toLoop(func() {
			if err != nil || !ans.Yes {
				a.showNetwork()
				return
			}
			a.hubClose()
			a.hubKeep(func(k *hubKept) { k.On = false })
			a.showNetwork()
		})
	}()
}

// hubNetName is a network's name, or words for one with none.
func hubNetName(name string) string {
	if name = strings.TrimSpace(name); name != "" {
		return name
	}
	return "your network"
}

// hubAwakeSwitch is Keep this computer awake.
func (a *app) hubAwakeSwitch(on bool) {
	a.hubKeep(func(k *hubKept) { k.Asleep = !on })
	a.hubAwake(on)
	a.showNetwork()
}

// hubTCPSwitch is Also listen on TCP: the hub listens, and the roster
// says so, for kakels on networks that block UDP. Off, the roster says
// so first, so no kakel waits for TCP.
func (a *app) hubTCPSwitch(on bool) {
	rl, named := a.hubNamed(a.net.roster)
	if !named || a.net.busy != "" {
		a.showNetwork()
		return
	}
	what := "Couldn't have the hub listen on TCP"
	if !on {
		what = "Couldn't stop the hub listening on TCP"
	}
	if on {
		a.hubKeep(func(k *hubKept) { k.TCP = true })
		a.hubListenTCP()
	}
	a.netWithAdmin(what, "Writing how your kakels reach the hub…",
		func(ctx context.Context, m *netmember.Member, admin ed25519.PrivateKey) error {
			if err := m.SetRelayHubTCP(ctx, admin, rl.Address, on); err != nil {
				return err
			}
			return m.EveryRelayHolds(ctx)
		}, func(err error) {
			if err != nil {
				if on {
					a.hubKeep(func(k *hubKept) { k.TCP = false })
					a.hubStopTCP()
				}
				a.failed(what, capital(err.Error()))
				a.showNetwork()
				return
			}
			port := strconv.Itoa(a.hub.port)
			if on {
				log.Printf("hub: kakels may reach it over TCP port %s too", port)
				a.worked("The hub listens on TCP too", "Forward TCP port "+port+" on your router to this computer too.", "")
			} else {
				a.hubKeep(func(k *hubKept) { k.TCP = false })
				a.hubStopTCP()
				a.worked("The hub listens on UDP alone", "You can close TCP port "+port+" on your router.", "")
			}
			a.showNetwork()
		})
	a.showNetwork()
}

// hubState is the hub this kakel runs, for the Network page: nil when it
// runs none, and the roster names none of its.
func (a *app) hubState() *NetHubHere {
	rl, named := a.hubNamed(a.net.roster)
	if !named && a.hub.srv == nil {
		return nil
	}
	k := a.hubKept()
	h := &NetHubHere{Runs: a.hub.srv != nil, Port: a.hub.port, Problem: a.hub.problem, Firewall: slices.Clone(a.hub.firewall),
		Awake: !k.Asleep, TCP: k.TCP}
	if h.Port == 0 {
		h.Port = k.Port
	}
	if named {
		h.Named = len(rl.Hub.Hosts) > 0
		h.Port = rl.Hub.Port
	}
	h.At = hubAtHome(h.Port)
	if a.hub.hold != nil {
		var err error
		h.Held, h.Battery, err = a.hub.hold.State()
		if err != nil {
			h.AwakeProblem = capital(err.Error())
		}
	}
	return h
}

// hubLeaving is what Exit says of the hub first, "" when this kakel runs
// none.
func (a *app) hubLeaving() string {
	if a.hub.srv == nil {
		return ""
	}
	return "This computer is " + hubNetName(a.net.info.Name) + "'s hub. While kakel is closed, your computers can't reach each other from different places."
}
