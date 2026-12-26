package app

import (
	"bytes"
	"cmp"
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
	"sync"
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
	// NetworkShown says Settings › Network was shown: the firewall is
	// looked at again.
	NetworkShown struct{}
)

// NetHubHere is the hub this kakel runs, as Settings › Network shows it.
type NetHubHere struct {
	// Runs says it runs now. Port is its one UDP port, and At this
	// computer's address at home, which the router's port forward
	// leads to.
	Runs bool
	Port int
	At   string
	// Problem says why it doesn't run, or why it doesn't listen on TCP,
	// in words; Firewall what may keep the others out, each with what to
	// change.
	Problem  string
	Firewall []string
	// Away says a kakel or a phone has come in from out on the
	// internet: the router forwards the port. Until then it must.
	Away bool
	// Away6 says that they came in over IPv6 only, so far: that needs no port
	// forward, and says nothing of it.
	Away6 bool
	// AwayBy is what came in last is called, "" when that isn't known, and
	// AwayAt when, zero for a hub reached before kakel noted it.
	AwayBy string
	AwayAt time.Time
	// Blocked says that Windows keeps the others out, for a reason in
	// Firewall. Doubt says what may keep others from finding home.
	Blocked bool
	Doubt   NetPhoneLine
	// NoTray says this desktop has no tray, and TrayOff that kakel's
	// tray is off: closing kakel's last window then asks whether to
	// stop the hub.
	NoTray, TrayOff bool
	// Awake says it keeps the computer awake, Held that it does now, and
	// Battery that the computer runs on its battery, so it doesn't.
	// AwakeProblem says why it can't.
	Awake, Held, Battery bool
	AwakeProblem         string
	// TCP says it also listens on TCP, and Named that the roster gives
	// it a public name, which TCP needs.
	TCP, Named bool
	// Starting says it asks whether another computer took its place,
	// before it runs.
	Starting bool
	// Moved is who hasn't come to it, taken over in another place, since
	// it is known by another name: nil for nobody.
	Moved *NetHubMoved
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
	tcp  *hubTCP
	// port is the one UDP port, and bound where the hub listens.
	port  int
	bound netip.AddrPort
	// problem says why it doesn't run, and tcpProblem why it doesn't
	// listen on TCP; firewall what may keep the others out, as last
	// looked; checks counts the hub's starts and stops, so a look from
	// before is dropped; looking says a look runs now, looked when the
	// last one began, and afterLook is called as the one running ends.
	problem, tcpProblem string
	firewall            []string
	checks              int
	looking             bool
	looked              time.Time
	afterLook           []func()
	hold                holder
	// told says the tray was turned on for it once already.
	told bool
	// kept is hub.json as last read or written, once keptRead; plan is
	// the Create form's, once made.
	kept     hubKept
	keptRead bool
	plan     *NetHubPlan
	// planPort is the port the Create form showed, picked and not yet
	// kept: kept once the hub starts here.
	planPort int
	// awaiting says kakel -serve -hub looks whether its hub was claimed,
	// joining that it is making itself a member of the network that
	// claimed it, and joinProblem why it couldn't last, logged once.
	awaiting, joining bool
	joinProblem       string
	// becoming is this kakel taking a dead hub's place, before anything is
	// signed (newhub.go). handing says the hub gave its place up, and
	// waits for the new one to read what it holds; starting that it asks
	// for a newer roster before it serves.
	becoming          *becoming
	handing, starting bool
	// stuckSince is when a move of the hub here first failed while the old
	// hub answered, zero for none, and anyway the question Take over anyway
	// open about it, 0 for none (newhub.go).
	// declined says its user said no to it: it isn't offered again until
	// Move the hub here… is clicked again.
	stuckSince time.Time
	anyway     uint64
	declined   bool
	// righting says that what the network says of the hub here is being put
	// right, and wrongSaid why it isn't yet, as last said (hubPutsRight).
	righting  bool
	wrongSaid string
	// differs is what kakel -serve -hub was started with that the network
	// doesn't have, as last said (hubSayDiffers).
	differs string
	// doubt says what may keep others from finding home (hubDoubtLook),
	// doubtLooks that the home's name is looked up now, doubtLooked when that
	// last started, and homeLooked when it last ended.
	doubt                   NetPhoneLine
	doubtLooks              bool
	doubtLooked, homeLooked time.Time
	// homeAt is where the home's name led then, and homeElse when it last was
	// known to lead elsewhere, or was another name.
	homeAt   []netip.Addr
	homeElse time.Time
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
	// Away says a kakel or a phone came in from out on the internet
	// once: the router forwards the port.
	Away bool `json:"away,omitzero"`
	// Away6 says that one came in over IPv6, which needs no port forward.
	Away6 bool `json:"away6,omitzero"`
	// AwayBy is which of them came in last, by ID, "" when that isn't known,
	// and AwayAt when.
	AwayBy string    `json:"awayBy,omitempty"`
	AwayAt time.Time `json:"awayAt,omitzero"`
	// WAN is the address that the router showed for the internet as the hub
	// was set up, "" when nobody looked.
	WAN string `json:"wan,omitempty"`
	// Proven is the address that the home's name led to as a computer or a
	// phone last came in by it over IPv4. The provider may change the home's
	// address, and then WAN is out of date while the name is right.
	Proven string `json:"proven,omitempty"`
	// Recover says the folder was made for a recovery, and goes with it when
	// that is given up.
	Recover bool `json:"recover,omitzero"`
	// Hosts are the public names kakel -serve -hub was started with
	// (-hub-name), for kakel -hub-claim to print the same line.
	Hosts []string `json:"hosts,omitempty"`
	// Handing is since when the hub, which gave its place up, waits for the
	// new one to read what it holds, so the wait goes on after a restart.
	Handing time.Time `json:"handing,omitzero"`
	// MovedFrom is the name or address the hub was found by when this
	// computer took it over in another place, and MovedAt when
	// (hubelsewhere.go).
	MovedFrom string    `json:"movedFrom,omitempty"`
	MovedAt   time.Time `json:"movedAt,omitzero"`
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
// on this computer has now. The tests set their own, which no test in
// another process on this computer is given too.
var pickHubPort = pickFreeHubPort

// pickFreeHubPort is a UDP port from hubPortLow to hubPortHigh that
// nothing on this computer has now.
func pickFreeHubPort() (int, error) {
	for range 40 {
		p := hubPortLow + rand.IntN(hubPortHigh-hubPortLow+1)
		if udpPortFree(p) {
			return p, nil
		}
	}
	return 0, errors.New("found no free UDP port from 20000 to 32000")
}

// udpPortFree is whether nothing on this computer has the UDP port p. It
// tries this computer's own address too: Windows gives out a port on every
// address also while another program has it on that one.
func udpPortFree(p int) bool {
	for _, host := range []string{"", "127.0.0.1"} {
		c, err := net.ListenPacket("udp", net.JoinHostPort(host, strconv.Itoa(p)))
		if err != nil {
			return false
		}
		_ = c.Close()
	}
	return true
}

// hubPort is the hub's port, kept in dir: planned, the port the Create
// form showed, or picked, the first time.
func hubPort(dir string, planned int) (int, error) {
	k := loadHubKept(dir)
	if k.Port != 0 {
		return k.Port, nil
	}
	p := planned
	if p == 0 {
		var err error
		if p, err = pickHubPort(); err != nil {
			return 0, err
		}
	}
	k.Port = p
	if err := saveHubKept(dir, k); err != nil {
		return 0, err
	}
	return p, nil
}

// hubPlan is what making the network with the hub here would take: the
// port, picked the first time, and this computer's address at home.
// Nothing is written: the port is kept when the hub starts here.
func (a *app) hubPlan() *NetHubPlan {
	if a.hub.plan == nil {
		p := a.hubPlanning()
		a.hub.plan = &p
	}
	return a.hub.plan
}

func (a *app) hubPlanning() NetHubPlan {
	plan := NetHubPlan{Laptop: hasBattery()}
	switch {
	case a.hub.port != 0:
		plan.Port = a.hub.port
	case a.hubKept().Port != 0:
		plan.Port = a.hubKept().Port
	case a.hub.planPort != 0:
		plan.Port = a.hub.planPort
	default:
		p, err := pickHubPort()
		if err != nil {
			log.Printf("hub: %v", err)
			break
		}
		a.hub.planPort, plan.Port = p, p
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
		if !a.opts.serve.on {
			// kakel -serve ends with it, which says and logs it once.
			log.Printf("hub: %v", err)
		}
		return err
	}
	a.hub.problem = ""
	return nil
}

// hubPortTaken says that another program has the hub's port, and again what to do
// once it is closed.
type hubPortTaken struct {
	port  int
	again string
}

func (e *hubPortTaken) Error() string {
	return fmt.Sprintf("UDP port %d is in use by another program, or by kakel of another user on this computer. Close it, and %s", e.port, e.again)
}

func (a *app) hubOpening() error {
	dir, err := a.hubDir()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("couldn't make the hub's folder: %w", err)
	}
	lock, err := lockHub(dir)
	if err != nil {
		return err
	}
	fail := func(err error) error {
		unlockHub(lock)
		return err
	}
	port := a.opts.serve.hub
	if !a.opts.serve.on {
		if port, err = hubPort(dir, a.hub.planPort); err != nil {
			return fail(err)
		}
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
	srv.SetHubHooks(a.hubHooks())
	if re := &a.net.recover; re.r != nil {
		srv.SetHubHosts(re.sheet.Hosts)
		if err := srv.Gather(re.r.Gathering()); err != nil {
			_ = srv.Close()
			return fail(err)
		}
	} else if b := a.hub.becoming; b != nil {
		srv.SetHubHosts(b.old.Hub.Hosts)
		if err := srv.Gather(a.gathering(a.net.m, b)); err != nil {
			_ = srv.Close()
			return fail(err)
		}
	} else if m := a.net.m; m != nil && m.Joined() && !srv.Owned() {
		if now, _ := m.HubNames(srv.Pin()); now {
			// The roster names it, and it was stopped before it was given
			// its network, or it moved here.
			if err := m.FoundHub(srv); err != nil {
				_ = srv.Close()
				return fail(fmt.Errorf("couldn't give the hub its network: %w", err))
			}
		}
	}
	if a.opts.serve.on && !srv.Owned() {
		// Claimed, the network must list this kakel.
		keys, err := hubKakelKeys(dir, a.net.m)
		if err != nil {
			_ = srv.Close()
			return fail(err)
		}
		srv.SetHubKakel(keys.Line(network.RoleServer))
	}
	bound, err := srv.StartHub(":"+strconv.Itoa(port), door)
	if err != nil {
		_ = srv.Close()
		if relay.PortTaken(err) {
			again := "turn the hub on again"
			if a.net.recover.r != nil {
				again = "kakel tries again by itself"
			}
			if a.net.m == nil && a.net.recover.r == nil {
				again = "choose Create again"
			}
			if a.opts.serve.on {
				again = "start kakel -serve again, or give -hub another port"
			}
			return fail(&hubPortTaken{port: port, again: again})
		}
		return fail(fmt.Errorf("couldn't listen on UDP port %d: %w", port, err))
	}
	if a.opts.serve.on {
		// Kept once the folder is this kakel's and the port is taken: a
		// start refused leaves the hub that was here as it is.
		if err := keepHubFlags(dir, a.opts.serve); err != nil {
			_ = srv.Close()
			return fail(fmt.Errorf("couldn't keep the hub's settings: %w", err))
		}
	}
	a.hub.srv, a.hub.lock, a.hub.port, a.hub.bound = srv, lock, port, bound
	log.Printf("hub: runs on UDP port %d, for your computers and phones; its fingerprint is %s", port, relay.Fingerprint(srv.Pin()))
	k := loadHubKept(dir)
	a.hub.kept, a.hub.keptRead = k, true
	if k.TCP {
		// Said on the Network page, and logged: the hub runs on UDP.
		_ = a.hubListenTCP()
	}
	if !k.Asleep {
		a.hubAwake(true)
	}
	a.hubCheckFirewall()
	return nil
}

// errHubLocked says another kakel runs the hub kept in a folder.
var errHubLocked = errors.New("another kakel on this computer runs this hub already: close it first")

// lockHub takes the lock on the hub's folder dir, and writes in it which
// process has it, for kakel -serve -install to know its own service by
// (hubLockedBy). Another kakel's lock is errHubLocked.
func lockHub(dir string) (*os.File, error) {
	lock, err := os.OpenFile(filepath.Join(dir, hubLockFile), os.O_RDWR|os.O_CREATE, 0o600)
	if err != nil {
		return nil, fmt.Errorf("couldn't open the hub's folder: %w", err)
	}
	ok, err := filelock.Try(lock)
	if err != nil && !errors.Is(err, filelock.ErrUnsupported) {
		_ = lock.Close()
		return nil, fmt.Errorf("couldn't lock the hub's folder: %w", err)
	}
	if err == nil && !ok {
		_ = lock.Close()
		return nil, errHubLocked
	}
	if err := lock.Truncate(0); err == nil {
		_, _ = lock.WriteAt([]byte(strconv.Itoa(os.Getpid())), 0)
	}
	return lock, nil
}

// unlockHub lets go of what lockHub took.
func unlockHub(lock *os.File) {
	_ = filelock.Unlock(lock)
	_ = lock.Close()
}

// hubLockedBy is the process that took the lock on dir last, 0 when that
// isn't known.
func hubLockedBy(dir string) int {
	b, err := os.ReadFile(filepath.Join(dir, hubLockFile))
	if err != nil {
		return 0
	}
	pid, _ := strconv.Atoi(strings.TrimSpace(string(b)))
	return pid
}

// hubListenTCP has the hub also listen on TCP, at its port, on every
// address: Also listen on TCP. Why it can't is kept as the hub's
// tcpProblem, logged, and given.
func (a *app) hubListenTCP() error {
	if a.hub.srv == nil || a.hub.tcp != nil {
		return nil
	}
	ln, err := net.Listen("tcp", ":"+strconv.Itoa(a.hub.port))
	if err != nil {
		err = fmt.Errorf("couldn't listen on TCP port %d: %w", a.hub.port, err)
		if relay.PortTaken(err) {
			err = fmt.Errorf("TCP port %d is in use by another program, or by kakel of another user on this computer", a.hub.port)
		}
		a.hub.tcpProblem = capital(err.Error())
		log.Printf("hub: %v", err)
		return err
	}
	a.hub.tcpProblem = ""
	tcp := &hubTCP{Listener: ln, conns: map[net.Conn]struct{}{}}
	a.hub.tcp = tcp
	srv := a.hub.srv
	go func() {
		if err := srv.Serve(tcp); err != nil && !errors.Is(err, http.ErrServerClosed) && !errors.Is(err, net.ErrClosed) {
			log.Printf("hub: TCP stopped: %v", err)
		}
	}()
	log.Printf("hub: also listens on TCP port %d", a.hub.port)
	return nil
}

// hubStopTCP stops listening on TCP, and closes the connections it took.
func (a *app) hubStopTCP() {
	a.hub.tcpProblem = ""
	if a.hub.tcp != nil {
		a.hub.tcp.close()
		a.hub.tcp = nil
		log.Printf("hub: listens on TCP no more")
	}
}

// hubTCP is the hub's TCP listener, keeping the connections it took, so
// that turning TCP off ends them too.
type hubTCP struct {
	net.Listener
	mu     sync.Mutex
	conns  map[net.Conn]struct{}
	closed bool
}

func (l *hubTCP) Accept() (net.Conn, error) {
	c, err := l.Listener.Accept()
	if err != nil {
		return nil, err
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.closed {
		_ = c.Close()
		return nil, net.ErrClosed
	}
	tc := &hubTCPConn{Conn: c, l: l}
	l.conns[tc] = struct{}{}
	return tc, nil
}

// close stops listening, and closes every connection taken.
func (l *hubTCP) close() {
	_ = l.Listener.Close()
	l.mu.Lock()
	l.closed = true
	conns := l.conns
	l.conns = nil
	l.mu.Unlock()
	for c := range conns {
		_ = c.Close()
	}
}

// hubTCPConn is a connection hubTCP took, which leaves its list when it
// closes.
type hubTCPConn struct {
	net.Conn
	l    *hubTCP
	once sync.Once
}

func (c *hubTCPConn) Close() error {
	err := c.Conn.Close()
	c.once.Do(func() {
		c.l.mu.Lock()
		delete(c.l.conns, c)
		c.l.mu.Unlock()
	})
	return err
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
// the others from the hub, and shows it on the Network page, a few
// times over the hub's first minutes: Windows asks its question as the
// hub starts, and the answer may come late. Each cause found is logged.
func (a *app) hubCheckFirewall() {
	n, ctx, waits := a.hub.checks, a.ctx, hubFirewallAfter
	go func() {
		for _, after := range waits {
			select {
			case <-time.After(after):
			case <-ctx.Done():
				return
			}
			gone := make(chan bool, 1)
			looked := make(chan struct{}, 1)
			a.toLoop(func() {
				gone <- a.hub.checks != n || a.hub.srv == nil
				if a.hub.checks == n {
					a.hubLookAtFirewall(false)
				}
				a.hubAfterLook(func() { looked <- struct{}{} })
			})
			select {
			case g := <-gone:
				if g {
					return
				}
			case <-ctx.Done():
				return
			}
			// The next wait is from the end of this look: a slow one is not
			// cut short by the next
			select {
			case <-looked:
			case <-ctx.Done():
				return
			}
		}
	}()
}

// hubFirewallAfter are the waits between the looks at the firewall
// after the hub starts, each from the end of the look before.
var hubFirewallAfter = []time.Duration{5 * time.Second, 25 * time.Second, time.Minute, 3 * time.Minute}

// firewallCheck is hubFirewallCheck, or a test's.
var firewallCheck = hubFirewallCheck

// hubFirewallEvery is the least time between two looks at the firewall
// when the Network page is shown: PowerShell is slow.
var hubFirewallEvery = 20 * time.Second

// hubLookAtFirewall looks at the firewall now, off the program's
// goroutine, unless a look runs already; shown says the Network page
// was shown, and looks no more often than hubFirewallEvery. One look
// runs at a time, across a stop and a start of the hub too: a look of
// a hub stopped meanwhile says nothing, and has a look of the hub
// running now made in its place.
func (a *app) hubLookAtFirewall(shown bool) {
	if a.hub.srv == nil || a.hub.looking || shown && time.Since(a.hub.looked) < hubFirewallEvery {
		return
	}
	a.hub.looking, a.hub.looked = true, time.Now()
	n, port, tcp, ctx := a.hub.checks, a.hub.port, a.hub.tcp != nil, a.ctx
	go func() {
		got := firewallCheck(ctx, port, tcp)
		a.toLoop(func() {
			// The one look running ends: no other started meanwhile.
			a.hub.looking = false
			after := a.hub.afterLook
			a.hub.afterLook = nil
			for _, f := range after {
				f()
			}
			if a.hub.checks != n {
				// Of a hub stopped since: the one running now is
				// looked at afresh.
				a.hubLookAtFirewall(false)
				return
			}
			if a.hub.srv == nil {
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

// hubAfterLook calls f once no look at the firewall runs: as the one
// running ends, or now.
func (a *app) hubAfterLook(f func()) {
	if !a.hub.looking {
		f()
		return
	}
	a.hub.afterLook = append(a.hub.afterLook, f)
}

// hubClose stops the hub, saying goodbye to the kakels first so they try
// again at once, and lets go of its folder. What it holds stays there.
func (a *app) hubClose() { a.hubLetGo()() }

// hubLetGo is hubClose, but for what waits for the kakels to hear the goodbye,
// and for the disk: the caller does that with close, which any goroutine may
// call.
func (a *app) hubLetGo() (closes func()) {
	if a.hub.srv == nil {
		return func() {}
	}
	a.hubStopTCP()
	a.hubAwake(false)
	srv, lock := a.hub.srv, a.hub.lock
	a.hub.srv, a.hub.lock, a.hub.bound, a.hub.firewall = nil, nil, netip.AddrPort{}, nil
	// A look at the firewall running goes on to its end: until then no
	// other starts (hubLookAtFirewall).
	a.hub.checks++
	log.Printf("hub: stopped")
	return func() {
		_ = srv.Close()
		unlockHub(lock)
	}
}

// hubSetAside moves the hub's folder aside, as this kakel leaves the
// network it was the hub of: to hub-left-<network>, beside it, where
// what it holds stays. A new network then makes a hub anew, on a port
// picked anew.
func (a *app) hubSetAside(networkID string) {
	a.hub.kept, a.hub.keptRead, a.hub.plan, a.hub.planPort, a.hub.port = hubKept{}, false, nil, 0, 0
	dir, err := a.hubDir()
	if err != nil {
		log.Printf("hub: %v", err)
		return
	}
	to, err := hubFolderAside(dir, networkID)
	switch {
	case err != nil:
		log.Printf("hub: set its folder aside: %v", err)
		a.failed("Couldn't set the hub's folder aside", "A new network can't make its hub here until the folder "+dir+
			" is moved away: "+err.Error())
	case to != "":
		log.Printf("hub: out of the network, its folder is set aside as %s", to)
	}
}

// hubFolderAside moves the hub's folder dir aside, and returns where it is now,
// "" when there was none.
func hubFolderAside(dir, networkID string) (string, error) {
	if _, err := os.Stat(dir); errors.Is(err, fs.ErrNotExist) {
		return "", nil
	}
	left := cmp.Or(hubLeftName(networkID), time.Now().Format("20060102-150405"))
	to := dir + "-left-" + left
	for i := 2; ; i++ {
		if _, err := os.Lstat(to); errors.Is(err, fs.ErrNotExist) {
			break
		}
		to = dir + "-left-" + left + "-" + strconv.Itoa(i)
	}
	err := os.Rename(dir, to)
	if errors.Is(err, fs.ErrNotExist) {
		// Another kakel, having this one leave, was first.
		return "", nil
	}
	return to, err
}

// hubLeftName is how the folder of a hub set aside names its network.
func hubLeftName(networkID string) string {
	return strings.Map(func(r rune) rune {
		if r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '-' || r == '_' {
			return r
		}
		return -1
	}, networkID)
}

// hubLeft are the folders set aside of hubs that this kakel ran for the
// network (hubSetAside).
func (a *app) hubLeft(networkID string) []string {
	dir, err := a.hubDir()
	if err != nil {
		return nil
	}
	return hubFoldersLeft(dir, networkID)
}

// hubFoldersLeft is hubLeft for the hub's folder dir.
func hubFoldersLeft(dir, networkID string) []string {
	name := hubLeftName(networkID)
	if name == "" {
		return nil
	}
	in, err := os.ReadDir(filepath.Dir(dir))
	if err != nil {
		log.Printf("hub: look for folders set aside: %v", err)
	}
	var out []string
	for _, e := range in {
		if one := filepath.Base(dir) + "-left-" + name; e.Name() == one || strings.HasPrefix(e.Name(), one+"-") {
			out = append(out, filepath.Join(filepath.Dir(dir), e.Name()))
		}
	}
	return out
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
	return hubOf(r, a.net.info.Device)
}

// hubOf is the relay of r that names the kakel device as its hub's.
func hubOf(r *network.Roster, device string) (network.Relay, bool) {
	if r == nil || device == "" {
		return network.Relay{}, false
	}
	for _, rl := range r.Relays {
		if rl.Hub != nil && rl.Hub.Device == device {
			return rl, true
		}
	}
	return network.Relay{}, false
}

// hubTake starts the hub with the network m, when it ran as kakel last
// closed and the roster still names this kakel its hub's.
func (a *app) hubTake(m *netmember.Member) {
	if a.opts.serve.on {
		// kakel -serve runs the hub -hub names, from serveHub.
		a.hubServedKnows()
		return
	}
	if old, moving := m.MovingFrom(); moving && !a.hubOwned() {
		// The move was cut short: it goes on.
		a.hubMoveOn(m, old, a.hubCalled(old), 0)
		return
	}
	if a.hubKept().Recover {
		// A recovery stands. The folder made for it is the hub's now, or no use
		// where another hub lives.
		if _, named := a.hubNamed(a.net.roster); !named {
			a.recoverHubGone(nil)
			return
		}
		a.hubKeep(func(k *hubKept) { k.Recover = false })
	}
	if !a.hubKept().On || a.hub.srv != nil {
		return
	}
	if _, named := a.hubNamed(a.net.roster); named && !a.hubOwned() {
		// Stopped as it became the hub: nobody else can be it yet.
		a.hubRuns(m)
		return
	}
	a.hubAsksFirst(m, func() {
		if a.hubKept().On {
			a.hubRuns(m)
		}
	})
}

// hubRuns starts the hub here, when the roster still names this kakel its
// hub's, or when a new hub is still to read what it holds. Else it stands
// down.
func (a *app) hubRuns(m *netmember.Member) {
	if a.hub.srv != nil {
		return
	}
	rl, named := a.hubNamed(a.net.roster)
	if !named {
		was, handing := a.hubWas(m)
		if was && !handing {
			a.hubStandsDown(false)
		}
		if !handing {
			return
		}
	}
	if err := a.hubOpen(); err != nil {
		a.failed("Couldn't start the hub", capital(err.Error()))
		a.showNetwork()
		return
	}
	if !named {
		a.hubFollows()
		return
	}
	a.hubBeside(m, rl)
	netmember.HubPool().Moved()
	a.netWake()
	a.hubTray()
	if m.MovingHub() {
		a.hubMoveEnds(m)
	}
	a.hubPutsRight()
	a.hubKnowsHome()
	a.hubDoubtLook()
	a.showNetwork()
}

// hubBeside has the kakel beside the hub reach it on loopback too, as a
// computer with no network but its own does.
func (a *app) hubBeside(m *netmember.Member, rl network.Relay) {
	at := netip.AddrPortFrom(netip.MustParseAddr("127.0.0.1"), uint16(a.hub.port)).String()
	if !slices.Contains(m.HubAt(rl.Address), at) {
		m.SetHubAt(rl.Address, append(m.HubAt(rl.Address), at))
	}
}

// hubRightAgain is how long the hub's own kakel waits before it tries again
// to put right what the network says of the hub. Tests make it shorter.
var hubRightAgain = time.Minute

// hubPutsRight puts right what the network says of the hub here, when it
// isn't so: another port, or another key for phones, than the hub runs
// with. The others look for it there and can't reach it, and only this kakel
// knows better. It signs the change with its admin key and the hub says yes;
// nothing is asked, but it is said. With the secrets locked it says what to
// do, and goes on by itself once they are open. A server has no admin key:
// hubSayDiffers says what to do there.
func (a *app) hubPutsRight() {
	m, srv := a.net.m, a.hub.srv
	rl, named := a.hubNamed(a.net.roster)
	if a.opts.serve.on || m == nil || !m.Joined() || srv == nil || !srv.Owned() || !named || a.hub.becoming != nil || m.MovingHub() || a.net.info.AdminItem == "" {
		return
	}
	port := a.hub.port
	var key []byte
	if k, ok := srv.WireGuardKey(); ok {
		key = k[:]
	}
	wrongPort := rl.Hub.Port != port || rl.WireGuard != nil && rl.WireGuard.Port != port
	wrongKey := rl.WireGuard != nil && len(key) > 0 && !bytes.Equal(rl.WireGuard.Key, key)
	if !wrongPort && !wrongKey {
		a.hub.wrongSaid = ""
		return
	}
	if a.hub.righting {
		return
	}
	a.hub.righting = true
	later := func() {
		time.AfterFunc(hubRightAgain, func() {
			a.toLoop(func() {
				a.hub.righting = false
				a.hubPutsRight()
			})
		})
	}
	// say says why once, for as long as it stays the same.
	say := func(title, why string) {
		if a.hub.wrongSaid != why {
			a.hub.wrongSaid = why
			a.failed(title, why)
		}
	}
	const wrong = "The network is wrong about the hub here"
	was := fmt.Sprintf("It says UDP port %d, and the hub runs on %d. ", rl.Hub.Port, port)
	if !wrongPort {
		was = "It names another key for phones than the hub has. "
	}
	if a.net.busy != "" {
		later()
		return
	}
	v, err := a.vault()
	if err == nil && v.Locked() {
		err = v.Unlock(a.ring.Signers())
	}
	if err != nil {
		say(wrong, was+"Your other computers can't reach it like that. Unlock your secrets on this computer, and kakel puts it right by itself.")
		later()
		return
	}
	raw, err := v.Secret(a.net.info.AdminItem)
	var admin ed25519.PrivateKey
	if err == nil {
		admin, err = decodeAdmin(raw)
	}
	if err != nil {
		say(wrong, was+"Your other computers can't reach it like that, and this computer can't sign the change: "+err.Error())
		later()
		return
	}
	log.Printf("hub: the network is wrong about the hub here: %skakel puts it right", was)
	a.netStep(func(ctx context.Context) error { return m.PutHubRight(ctx, admin, rl.Pin, port, key) }, func(err error) {
		if a.net.m != m {
			a.hub.righting = false
			return
		}
		if err != nil {
			say(wrong, was+"kakel couldn't put it right, and tries again: "+err.Error())
			later()
			return
		}
		a.hub.righting, a.hub.wrongSaid = false, ""
		body := was + "Your other computers and phones find it again as they hear of it."
		if wrongKey {
			if phones := a.phonesRescan(); phones != "" {
				body += " Your phones need new codes: " + phones + "."
			}
		}
		log.Printf("hub: what the network says of the hub here is right again")
		a.notify("What the network says of the hub here is right again", body, "")
		if r, rerr := m.Roster(); rerr == nil {
			a.netKnows(r, m.Names())
		}
		netmember.HubPool().Moved()
		a.netWake()
	})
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
	// Only the hub of no network is started, or set aside.
	if err := a.netNone(); err != nil {
		return rl, nil, nil, nil, "", err
	}
	if err := a.hubOpen(); err != nil {
		return rl, nil, nil, nil, "", err
	}
	if a.hub.srv.Owned() {
		// It belongs to a network already, and this kakel is in none: kakel
		// closed as it made one, before it kept its copy. A hub is not handed
		// from one network to another, so a new one starts, on the same port:
		// it may be forwarded in the router.
		port := a.hub.port
		a.hubClose()
		a.hubSetAside("")
		a.hub.planPort = port
		if err := a.hubOpen(); err != nil {
			return rl, nil, nil, nil, "", err
		}
		if a.hub.srv.Owned() {
			a.hubClose()
			dir, _ := a.hubDir()
			return rl, nil, nil, nil, "", fmt.Errorf("this computer's hub belongs to another network still. To start anew, move the folder %s away", dir)
		}
	}
	srv := a.hub.srv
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
	_, named := a.hubNamed(a.net.roster)
	if on {
		m := a.net.m
		if a.hub.srv != nil || !named || m == nil || a.hub.starting {
			return
		}
		a.hubKeep(func(k *hubKept) { k.On = true })
		a.hubAsksFirst(m, func() {
			if !a.hubKept().On {
				// Turned off again as it asked.
				return
			}
			a.hubRuns(m)
			if a.hub.srv == nil {
				a.hubKeep(func(k *hubKept) { k.On = false })
			}
		})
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
		// With the hub off, it listens on TCP as it starts.
		if err := a.hubListenTCP(); err != nil {
			// Nothing listens: the roster is left as it is, and the
			// switch goes back.
			a.failed(what, capital(err.Error()))
			a.showNetwork()
			return
		}
		a.hubKeep(func(k *hubKept) { k.TCP = true })
	}
	a.netWithAdmin(what, "Writing how your computers reach the hub…",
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
	if !named && a.hub.srv == nil || a.hub.becoming != nil {
		return nil
	}
	k := a.hubKept()
	if a.hub.srv != nil {
		if in, ok := a.hubLastAway(); ok {
			k = a.hubNotesAway(in)
			k.AwayAt = in.At
		}
		if k.Away || k.Away6 {
			// The others' pages say it as this one does.
			a.hub.srv.SayAway(relay.HubAway{By: k.AwayBy, At: k.AwayAt.Unix(), V6: !k.Away})
		}
	}
	problem := a.hub.problem
	if a.hub.srv != nil && a.hub.tcpProblem != "" {
		problem = a.hub.tcpProblem
	}
	h := &NetHubHere{Runs: a.hub.srv != nil, Port: a.hub.port, Problem: problem, Firewall: slices.Clone(a.hub.firewall),
		Awake: !k.Asleep, TCP: k.TCP, Away: k.Away, Away6: k.Away6 && !k.Away, AwayBy: a.awayName(k.AwayBy), AwayAt: k.AwayAt, Starting: a.hub.starting}
	h.Blocked = onWindows && h.Runs && len(h.Firewall) > 0
	h.Doubt = a.hub.doubt
	h.NoTray = a.traySet.Set == nil || !a.opts.Trays()
	h.TrayOff = !h.NoTray && a.settings != nil && !a.settings.Tray()
	if h.Port == 0 {
		h.Port = k.Port
	}
	if named {
		h.Named = len(rl.Hub.Hosts) > 0
		h.Port = rl.Hub.Port
	}
	h.At = hubAtHome(h.Port)
	h.Moved = a.hubMovedState()
	if a.hub.hold != nil {
		var err error
		h.Held, h.Battery, err = a.hub.hold.State()
		if err != nil {
			h.AwakeProblem = capital(err.Error())
		}
	}
	return h
}

// lastFromAway, reachedFromAway and lastFromAwayBy ask the hub srv who came in from outside.
// Tests set them, as no test comes from there.
var (
	lastFromAway    = (*relay.NetworkServer).LastFromAway
	reachedFromAway = (*relay.NetworkServer).ReachedFromAway
	lastFromAwayBy  = (*relay.NetworkServer).LastFromAwayBy
)

// hubLastAway is who came in last from outside. Some routers send a connection
// from home to the home's own address back in with that address as the sender. So
// a visitor counts once the home's name was looked up after they came in: then
// the hub knows home's own address, and leaves them out if they had it.
func (a *app) hubLastAway() (relay.AwayIn, bool) {
	in, ok := lastFromAway(a.hub.srv)
	if !ok {
		return in, false
	}
	// A look shortly before is as good.
	if host := a.hubHome(); !canLookUp(host) || in.At.Sub(a.hub.homeLooked) < time.Minute {
		return in, true
	}
	a.hubHomeLook()
	return in, false
}

// hubNotesAway keeps that in came in from outside, and gives what is kept. It is
// written for each new minute, which is what the page shows, so that the page doesn't
// go back in time as the hub starts again.
func (a *app) hubNotesAway(in relay.AwayIn) hubKept {
	k := a.hubKept()
	four, proven := reachedFromAway(a.hub.srv), k.Proven
	if by, ok := lastFromAwayBy(a.hub.srv); ok && by.At.After(a.hub.homeElse) && slices.Contains(publicIn(a.hub.homeAt, false), by.By) {
		// They called the address that the home's name leads to, and got here. One
		// that called another address, as the name's old one, says nothing of it.
		proven = by.By.String()
	}
	if (k.Away || !four) && (k.Away6 || !in.V6()) && in.ID == k.AwayBy && in.At.Unix()/60 <= k.AwayAt.Unix()/60 && proven == k.Proven {
		return k
	}
	if four && !k.Away {
		log.Printf("hub: reached from out on the internet: the router forwards UDP port %d", a.hub.port)
	} else if in.V6() && !k.Away6 && !k.Away {
		log.Printf("hub: reached from out on the internet over IPv6, which says nothing of whether the router forwards UDP port %d", a.hub.port)
	}
	a.hubKeep(func(k *hubKept) {
		k.Away, k.Away6 = k.Away || four, k.Away6 || in.V6()
		k.AwayBy, k.AwayAt, k.Proven = in.ID, in.At, proven
	})
	return a.hubKept()
}

// hubHome is the home's name or address on the internet, "" for none.
func (a *app) hubHome() string {
	if hosts := a.hubHosts(a.net.roster); len(hosts) > 0 {
		return hosts[0]
	}
	return ""
}

// hubKnowsHome tells the hub home's own addresses on the internet, as far as they
// are known: what the router showed, and where the home's name leads.
func (a *app) hubKnowsHome() {
	if a.hub.srv == nil {
		return
	}
	own := publicIn(a.hub.homeAt, true)
	if wan := JudgeWAN(a.hubKept().WAN, "", ""); wan.Kind == WANPublic || wan.Kind == WANIPv6 {
		own = append(own, wan.Addr)
	}
	a.hub.srv.SetHomeAddrs(own)
}

// awayName is what the kakel or phone with the ID id is called, "" for one that
// the network doesn't list.
func (a *app) awayName(id string) string {
	r := a.net.roster
	if r == nil || id == "" {
		return ""
	}
	if _, ok := r.Device(id); ok {
		return a.kakelListed(id)
	}
	if slices.ContainsFunc(r.Phones, func(p network.Phone) bool { return p.ID == id }) {
		return a.phoneNameOf(id)
	}
	return ""
}

// hubKeepsKakel reports whether the hub keeps kakel running with no
// window: it runs here, and kakel isn't on its way out.
func (a *app) hubKeepsKakel() bool { return a.hub.srv != nil && !a.gone }

// hubLastWindowGone is kakel's last window gone, with no tray to stay
// in, while the hub runs here: Exit's question, in a window of its own.
// Yes ends kakel, and the hub with it; No opens a window again.
func (a *app) hubLastWindowGone() {
	if a.leaving {
		return
	}
	log.Printf("hub: kakel has no window left and no tray to stay in: asking whether to stop the hub")
	a.askToLeave("Exit", func() {
		if len(a.shownWins()) == 0 && !a.gone {
			a.newWindow(func() {})
		}
	})
}

// hubLeaving is what Exit says of the hub first, "" when this kakel runs
// none.
func (a *app) hubLeaving() string {
	if a.hub.srv == nil {
		return ""
	}
	if re := &a.net.recover; re.admin != nil {
		return "Your network is being recovered here, and that is signed. Exit, and kakel goes on with it when it starts."
	} else if re.r != nil {
		return "Your network is being recovered here. Exit, and nothing changes: start again then with the recovery sheet."
	}
	return "This computer is " + hubNetName(a.net.info.Name) + "'s hub. While kakel is closed, your computers can't reach each other from different places."
}
