package app

import (
	"bufio"
	"bytes"
	"context"
	"crypto/ed25519"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/marrasen/kakel/conf"
	"github.com/marrasen/kakel/machines"
	"github.com/marrasen/kakel/netmember"
	"github.com/marrasen/kakel/network"
	"github.com/marrasen/kakel/relay"
)

// A new hub (review/network-from-nothing-plan.md, "A new hub, without the
// old one's keys"), in the app. With the old hub dead, Make this computer
// the hub starts a hub here that gathers: it swaps rosters with the
// kakels that call, until the user goes on with the recovery sheet, or
// without it. With the old one alive, Move the hub here… has it say yes.
// The old hub stands down once its kakel holds the roster that names it no
// more. And every kakel asks before it takes a hub that neither the old
// one nor the recovery code named. The rules are kept in network,
// netmember and relay: here is what the user sees of them.

// The intents of a new hub, from Settings › Network.
type (
	// NetworkNewHub starts becoming the hub, the old one gone, and
	// NetworkNewHubStop gives it up.
	NetworkNewHub     struct{}
	NetworkNewHubStop struct{}
	// NetworkNewHubGo goes on, with the recovery sheet as typed or
	// pasted, whole or its code alone. Without it, kakel asks first, and
	// signs with the admin key.
	NetworkNewHubGo struct {
		Sheet   string
		Without bool
	}
	// NetworkMoveHub moves the hub here, after asking; the old one is
	// alive.
	NetworkMoveHub struct{}
	// NetworkHubAnswer answers the question whether a new hub is the
	// user's doing: Hash is NetHubAsk's.
	NetworkHubAnswer struct {
		Hash string
		Yes  bool
	}
)

// NetHubElse is the hub another computer runs, for the Network page.
type NetHubElse struct {
	// Name is whose it is, or where it is, and Reached says it answers.
	Name    string
	Reached bool
}

// NetNewHub is this computer becoming the hub, while the page for it is
// open.
type NetNewHub struct {
	// Old is the hub's kakel it takes the place of, Port the UDP port,
	// and At this computer's address at home, "" when unknown.
	Old  string
	Port int
	At   string
	// Heard are the kakels that swapped rosters with this one, and
	// Missing the others. Since is when this kakel last reached the hub.
	Heard, Missing []string
	Since          string
	Phones         bool
}

// NetHubAsk is a hub that nobody this kakel trusts for it named.
type NetHubAsk struct {
	Question, Hash string
}

// NetSheet is a new recovery sheet, after a new hub used the old one.
type NetSheet struct {
	// Text is the whole sheet, to print or write down.
	Text string
	// Old is the kakel that was the hub, with its device ID, "" for a hub
	// that was no kakel's. Phones names the phones that need new codes.
	Old, OldDevice, Phones string
}

// becoming is this kakel becoming the hub.
type becoming struct {
	old  network.Relay
	name string
	// since is when the old hub was last reached, zero when unknown.
	since time.Time
	heard map[string]bool
}

// newSheet is what the page of a new recovery sheet says besides.
type newSheet struct{ old, oldDevice, phones string }

// Waits of a new hub. Tests shorten them.
var (
	// hubAskFirst is how long a hub asks the home's name for a newer
	// roster before it serves.
	hubAskFirst = 3 * time.Second
	// hubMoveAgain is how often a move whose old hub doesn't answer is
	// tried again.
	hubMoveAgain = 30 * time.Second
	// hubHandLimit is how long an old hub waits for the new one to have
	// read all it holds.
	hubHandLimit = 24 * time.Hour
	// hubWatchEvery is how often a kakel looks whether a question about a
	// hub waits, or was answered by kakel -network-accept-hub.
	hubWatchEvery = 3 * time.Second
	// hubTellEvery is how often old hubs are told, at first, and
	// hubTellLongest how seldom at last.
	hubTellEvery, hubTellLongest = time.Minute, 6 * time.Hour
	// hubAskSoon is how long after it started the hub here asks again
	// whether another took its place, and hubAskOften how often from then
	// on: at the start the computer's network may not be up yet.
	hubAskSoon, hubAskOften = 30 * time.Second, 10 * time.Minute
	// hubPortOf is the port a hub that takes another's place has: the same
	// one, which the others know. Tests run both on one computer, and
	// pick another.
	hubPortOf = func(old int) int { return old }
)

// handleNewHub carries out an intent of a new hub, and reports whether it
// was one.
func (a *app) handleNewHub(in any) bool {
	switch in := in.(type) {
	case NetworkNewHub:
		a.newHubStart()
	case NetworkNewHubStop:
		a.newHubStop()
	case NetworkNewHubGo:
		a.newHubGo(in)
	case NetworkMoveHub:
		a.hubMoveHere()
	case NetworkHubAnswer:
		a.hubAnswer(in)
	default:
		return false
	}
	return true
}

// hubElse is the hub of the network another computer runs, which this one
// could take the place of: the first that can't be reached, or else the
// first. None when this kakel runs one, or the network has none.
func (a *app) hubElse() (rl network.Relay, reached, ok bool) {
	r := a.net.roster
	if r == nil {
		return rl, false, false
	}
	if _, mine := a.hubNamed(r); mine {
		return rl, false, false
	}
	for _, x := range r.Relays {
		if x.Hub == nil {
			continue
		}
		h := a.net.relays[x.Address]
		on := h != nil && h.reached
		if !ok || reached && !on {
			rl, reached, ok = x, on, true
		}
	}
	return rl, reached, ok
}

// hubCalled is what the hub rl is called: its kakel's name, or where it
// is.
func (a *app) hubCalled(rl network.Relay) string {
	if rl.Hub != nil && rl.Hub.Device != "" {
		if r := a.net.roster; r != nil {
			if d, in := r.Device(rl.Hub.Device); in {
				return a.netKakelName(d)
			}
		}
		if n := a.net.names[rl.Hub.Device]; n != "" {
			return n
		}
	}
	return "the hub at " + rl.Where()
}

// newHubWhy is why this kakel can't become the hub now, "" when it can.
func (a *app) newHubWhy() string {
	switch {
	case a.net.m == nil || !a.net.m.Joined() || a.net.roster == nil:
		return errNotInNetwork.Error()
	case a.net.info.Role != network.RoleAdmin || a.opts.serve.on:
		return netmember.ErrHubNotAdmin.Error()
	case a.hub.srv != nil || a.hub.becoming != nil:
		return "this computer runs a hub already"
	case a.net.busy != "":
		return "wait for this to finish first: " + a.net.busy
	}
	return ""
}

// hubFolderFor readies the hub's folder for a hub that takes old's place:
// its port, and the network's door key. A folder of a hub this kakel ran
// before is set aside. It returns the certificate the hub has there.
func (a *app) hubFolderFor(old network.Relay) ([]byte, error) {
	dir, err := a.hubDir()
	if err != nil {
		return nil, err
	}
	look := func() (pin []byte, owned bool, err error) {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return nil, false, fmt.Errorf("couldn't make the hub's folder: %w", err)
		}
		lock, err := lockHub(dir)
		if err != nil {
			return nil, false, err
		}
		defer unlockHub(lock)
		srv, err := relay.NewNetworkServer(dir)
		if err != nil {
			return nil, false, fmt.Errorf("couldn't open the hub: %w", err)
		}
		defer func() { _ = srv.Close() }()
		return srv.Pin(), srv.Owned(), nil
	}
	pin, owned, err := look()
	if err != nil {
		return nil, err
	}
	if owned {
		a.hubSetAside(a.net.info.Network)
		if pin, owned, err = look(); err != nil {
			return nil, err
		} else if owned {
			return nil, fmt.Errorf("the folder %s holds the hub of another network: move it away", dir)
		}
	}
	// The old hub's port: the others know that one.
	k := loadHubKept(dir)
	k.Port, k.TCP, k.On, k.Away = hubPortOf(old.Hub.Port), old.Hub.TCP, false, false
	a.hub.kept, a.hub.keptRead, a.hub.port = k, true, k.Port
	return pin, errors.Join(saveHubKept(dir, k), relay.KeepDoorKey(dir, a.net.roster.DoorKey))
}

// newHubStart has this kakel start becoming the hub: its hub starts, and
// gathers. Nothing is signed.
func (a *app) newHubStart() {
	const what = "Couldn't start becoming the hub"
	if why := a.newHubWhy(); why != "" {
		a.failed(what, capital(why)+".")
		return
	}
	old, reached, ok := a.hubElse()
	switch {
	case !ok:
		a.failed(what, "The network has no hub to take the place of.")
		return
	case reached:
		a.failed(what, capital(a.hubCalled(old))+" answers: use Move the hub here…, and nobody is asked anything.")
		return
	}
	if _, err := a.hubFolderFor(old); err != nil {
		a.failed(what, capital(err.Error()))
		return
	}
	b := &becoming{old: old, name: a.hubCalled(old), since: a.hubSince(old), heard: map[string]bool{}}
	a.hub.becoming = b
	if err := a.hubOpen(); err != nil {
		a.hub.becoming, a.hub.problem = nil, ""
		a.failed(what, capital(err.Error()))
		return
	}
	a.netProblem("newhub", nil)
	log.Printf("hub: starting to take the place of %s: gathering", b.name)
	// Somebody else may be the hub already, or be about to.
	m := a.net.m
	go a.netAskNewHubs(a.net.ctx, m)
	a.netWake()
}

// hubSince is when the hub rl was last reached: as its kakel, or any,
// was last seen online.
func (a *app) hubSince(rl network.Relay) time.Time {
	if h := a.net.relays[rl.Address]; h != nil && !h.reachedAt.IsZero() {
		return h.reachedAt
	}
	var last time.Time
	for _, at := range a.net.seen {
		if at.After(last) {
			last = at
		}
	}
	return last
}

// gathering is the hub here while it gathers, for m.
func (a *app) gathering(m *netmember.Member, b *becoming) relay.Gathering {
	return relay.Gathering{
		Key:    m.Keys.Device,
		After:  func(after uint64) []network.SignedRoster { rs, _ := m.Store.Rosters(after); return rs },
		Roster: func() *network.Roster { r, _ := m.Roster(); return r },
		Heard: func(device string) {
			a.toLoop(func() {
				if a.hub.becoming == b && !b.heard[device] {
					b.heard[device] = true
					log.Printf("hub: heard from %s", a.net.names[device])
					a.showNetwork()
				}
			})
		},
		Swap: func(ctx context.Context, _ string, rs []network.SignedRoster) { a.netHanded(ctx, m, rs) },
	}
}

// netHanded takes roster versions a kakel handed this one's hub, and
// returns the roster held after.
func (a *app) netHanded(ctx context.Context, m *netmember.Member, rs []network.SignedRoster) *network.Roster {
	var r *network.Roster
	var names map[string]string
	if err := a.net.mu.Do(ctx, func(ctx context.Context) error {
		err := m.HandRosters(ctx, rs)
		r, _ = m.Roster()
		names = m.Names()
		return err
	}); err != nil {
		log.Printf("hub: what a kakel handed over: %v", err)
	}
	if r != nil {
		a.toLoop(func() {
			if a.net.m == m {
				a.netKnows(r, names)
			}
		})
	}
	return r
}

// newHubStop gives up becoming the hub: nothing was signed.
func (a *app) newHubStop() {
	if a.hub.becoming == nil || a.net.busy != "" {
		return
	}
	a.hub.becoming = nil
	a.hubClose()
	a.hub.problem, a.hub.port = "", 0
	a.netProblem("newhub", nil)
	log.Printf("hub: gave up becoming the hub: nothing changed")
}

// errHubAgain says why becoming the hub ends before anything is signed.
var errHubAgain = errors.New("the network has another hub by now")

// newHubGo goes on becoming the hub: it signs the roster that names this
// one, with the recovery code or the admin key.
func (a *app) newHubGo(in NetworkNewHubGo) {
	b, m := a.hub.becoming, a.net.m
	if b == nil || m == nil || a.net.busy != "" {
		return
	}
	if h := a.net.relays[b.old.Address]; h != nil && h.reached {
		a.netProblem("newhub", fmt.Errorf("%s answers again. Click Cancel, and use Move the hub here…", b.name))
		return
	}
	if !in.Without {
		code, err := network.FindRecoveryCode(in.Sheet)
		if err != nil {
			a.netProblem("newhub", errors.New("there is no recovery code in that: copy the whole sheet, or type its code"))
			return
		}
		a.newHubSign(b, func(step func(context.Context, *netmember.Member, ed25519.PrivateKey, *network.RecoveryCode) error, done func(error)) {
			a.net.busy = newHubBusy
			a.netStep(func(ctx context.Context) error { return step(ctx, m, nil, &code) }, done)
		})
		return
	}
	go func() {
		ans, err := a.ask(a.ctx, Ask{Title: "Go on without the recovery sheet?", Icon: "network",
			Text: "The others can't tell then that it is you. Each laptop and desktop asks you for a Yes. " +
				"On each server, type kakel -network-accept-hub. Until then they can't reach this computer.\n\n" +
				"With the sheet, nobody is asked anything.",
			Yes: "Go on without it", Careful: true})
		a.toLoop(func() {
			if err != nil || !ans.Yes || a.hub.becoming != b || a.net.busy != "" {
				return
			}
			a.newHubSign(b, func(step func(context.Context, *netmember.Member, ed25519.PrivateKey, *network.RecoveryCode) error, done func(error)) {
				a.netWithAdmin("Couldn't make this computer the hub", newHubBusy,
					func(ctx context.Context, m *netmember.Member, admin ed25519.PrivateKey) error {
						return step(ctx, m, admin, nil)
					}, done)
			})
			a.showNetwork()
		})
	}()
}

const newHubBusy = "Making this computer the hub…"

// newHubSign is newHubGo's signing, run by run, off the program's
// goroutine.
func (a *app) newHubSign(b *becoming, run func(step func(context.Context, *netmember.Member, ed25519.PrivateKey, *network.RecoveryCode) error, done func(error))) {
	srv, port, me, m0 := a.hub.srv, a.hub.port, a.net.info.Device, a.net.m
	a.netProblem("newhub", nil)
	rl := network.Relay{Address: network.HubAddress(), Pin: srv.Pin(),
		Hub: &network.Hub{Device: me, Port: port, Hosts: slices.Clone(b.old.Hub.Hosts), TCP: b.old.Hub.TCP}}
	if key, ok := srv.WireGuardKey(); ok {
		rl.WireGuard = &network.RelayWG{Key: key[:], Port: port}
	}
	var signed bool
	run(func(ctx context.Context, m *netmember.Member, admin ed25519.PrivateKey, code *network.RecoveryCode) error {
		if _, err := m.AskNewHubs(ctx); err != nil {
			log.Printf("hub: before this one takes the old one's place: %v", err)
		}
		if r, err := m.Roster(); err != nil {
			return err
		} else if r.RelayByPin(b.old.Pin) == nil && r.RelayByPin(rl.Pin) == nil {
			return errHubAgain
		}
		// On from here: a kakel that stops now goes on as the hub when it
		// starts, if the roster names it.
		a.hubKeepQuietly(func(k *hubKept) { k.On = true })
		if err := m.TakeOverHub(ctx, netmember.TakeOverHub{Old: b.old.Address, Hub: rl, Admin: admin, Code: code}); err != nil {
			a.hubKeepQuietly(func(k *hubKept) { k.On = false })
			return err
		}
		signed = true
		if now, _ := m.Roster(); now != nil {
			if own := now.RelayByPin(rl.Pin); own != nil {
				a.hubOnLoopback(m, *own, port)
			}
		}
		return m.FoundHub(srv)
	}, func(err error) {
		a.net.busy, a.hub.keptRead = "", false
		if a.net.m != m0 || a.hub.becoming != b {
			return
		}
		r, rerr := m0.Roster()
		if rerr != nil {
			a.netProblem("newhub", rerr)
			return
		}
		if !signed {
			if errors.Is(err, errHubAgain) {
				a.netKnows(r, m0.Names())
				return
			}
			a.netProblem("newhub", err)
			return
		}
		a.hub.becoming = nil
		if err != nil {
			log.Printf("hub: the network names this computer the hub, but it can't serve yet: %v", err)
			a.hubClose()
			a.failed("The hub here didn't start", "The network names this computer its hub now. Turn the hub on in Settings › Network. "+capital(err.Error()))
		}
		a.newHubIs(m0, r, b.old, b.name)
		if code, ok := m0.NewCode(); ok {
			sheet := &newSheet{old: b.name, phones: a.phonesRescan()}
			if d := b.old.Hub.Device; d != "" {
				if _, in := r.Device(d); in {
					sheet.oldDevice = d
				}
			}
			a.net.code, a.net.sheet = code.String(), sheet
			return
		}
		if phones := a.phonesRescan(); phones != "" {
			a.notify("Your phones need new codes", "The old hub's key is gone with it: "+phones+". Choose Show the codes again… from each one's menu under Phones.", "")
		}
	})
}

// newHubIs follows the roster r that names this kakel the hub.
func (a *app) newHubIs(m *netmember.Member, r *network.Roster, old network.Relay, oldName string) {
	log.Printf("hub: this computer is %s's hub now, in place of %s", netName(a.net.info), oldName)
	if rl, named := a.hubNamed(r); named && a.hub.srv != nil {
		a.hub.srv.SetHubHosts(rl.Hub.Hosts)
		a.hubBeside(m, rl)
	}
	a.netKnows(r, m.Names())
	netmember.HubPool().Moved()
	a.netWake()
	a.hubTray()
	a.worked("This computer is "+hubNetName(a.net.info.Name)+"'s hub now", a.hubForwardWords(old.Hub.Port), "")
}

// hubForwardWords says what to do on the router.
func (a *app) hubForwardWords(port int) string {
	to := "this computer"
	if at := hubAtHome(port); at != "" {
		to += ", " + at
	}
	return "On your router, forward UDP port " + strconv.Itoa(port) + " to " + to + ", and no longer to the old hub."
}

// hubKeepQuietly is hubKeep off the program's goroutine: what it can't
// keep is logged. The caller has a.hub.kept read again after.
func (a *app) hubKeepQuietly(change func(k *hubKept)) {
	dir, err := a.hubDir()
	if err == nil {
		k := loadHubKept(dir)
		change(&k)
		err = saveHubKept(dir, k)
	}
	if err != nil {
		log.Printf("hub: keep %s: %v", hubFile, err)
	}
}

// hubMoveHere is Move the hub here…: both hubs are alive.
func (a *app) hubMoveHere() {
	const what = "Couldn't move the hub here"
	if why := a.newHubWhy(); why != "" {
		a.failed(what, capital(why)+".")
		return
	}
	old, reached, ok := a.hubElse()
	if !ok {
		a.failed(what, "The network has no hub to move.")
		return
	}
	name := a.hubCalled(old)
	if !reached {
		a.failed(what, capital(name)+" doesn't answer. If it is gone for good, use Make this computer the hub.")
		return
	}
	m := a.net.m
	q := Ask{Title: "Move the hub here?", Icon: "network",
		Text: "This computer becomes " + hubNetName(a.net.info.Name) + "'s hub in place of " + name + ". Pick one that stays on. " +
			"Your computers and phones find it by themselves.\n\n" + a.hubForwardWords(old.Hub.Port) +
			" Until that is done, your computers reach it at home only.",
		Yes: "Move it here"}
	go func() {
		ans, err := a.ask(a.ctx, q)
		a.toLoop(func() {
			if err != nil || !ans.Yes || a.net.m != m || a.newHubWhy() != "" {
				return
			}
			pin, err := a.hubFolderFor(old)
			if err != nil {
				a.failed(what, capital(err.Error()))
				return
			}
			rl := network.Relay{Address: network.HubAddress(), Pin: pin,
				Hub: &network.Hub{Device: a.net.info.Device, Port: a.hubKept().Port, Hosts: slices.Clone(old.Hub.Hosts), TCP: old.Hub.TCP}}
			a.netWithAdmin(what, "Moving the hub here…", func(ctx context.Context, m *netmember.Member, admin ed25519.PrivateKey) error {
				if err := m.MoveHub(ctx, admin, old.Address, rl); err != nil {
					return err
				}
				return a.hubTakesOver(ctx, m)
			}, func(err error) { a.hubMoveWent(m, old, name, err) })
			a.showNetwork()
		})
	}()
}

// hubTakesOver fetches what the old hub hands over, up to where this one
// can start, off the program's goroutine.
func (a *app) hubTakesOver(ctx context.Context, m *netmember.Member) error {
	got, err := m.GoOnMoving(ctx)
	if err != nil {
		return err
	}
	a.hubKeepQuietly(func(k *hubKept) { k.On = true })
	if len(got.WireGuard) > 0 {
		dir, err := a.hubDir()
		if err != nil {
			return err
		}
		if err := relay.KeepWireGuardKey(dir, got.WireGuard); err != nil {
			return fmt.Errorf("couldn't keep the hub's key for phones: %w", err)
		}
	}
	return nil
}

// hubMoveWent follows a move of the hub here, which ended with err: this
// hub starts, or the move is tried on, or it never happened.
func (a *app) hubMoveWent(m *netmember.Member, old network.Relay, name string, err error) {
	const what = "Couldn't move the hub here"
	a.hub.keptRead = false
	if a.net.m != m {
		return
	}
	switch {
	case err != nil && m.MovingHub() && !errors.Is(err, netmember.ErrNotMoved):
		a.failed("The hub's move isn't over", "Not known yet whether "+name+" took it: "+err.Error()+". kakel goes on trying, also after it was closed.")
		a.hubMoveOn(m, old, name, hubMoveAgain)
		return
	case err != nil:
		a.hub.port = 0
		a.failed(what, capital(err.Error()))
		return
	}
	if err := a.hubOpen(); err != nil {
		a.failed("The hub moved here, but didn't start", capital(err.Error())+". Turn it on in Settings › Network once that is fixed.")
		if r, rerr := m.Roster(); rerr == nil {
			a.netKnows(r, m.Names())
		}
		return
	}
	r, rerr := m.Roster()
	if rerr != nil {
		a.failed(what, rerr.Error())
		return
	}
	a.newHubIs(m, r, old, name)
	a.hubMoveEnds(m)
}

// hubMoveEnds tells the old hub that this one runs, once it holds all the
// old one did.
func (a *app) hubMoveEnds(m *netmember.Member) {
	rl, named := a.hubNamed(a.net.roster)
	srv := a.hub.srv
	if !named || srv == nil {
		return
	}
	a.netStep(func(ctx context.Context) error {
		if err := m.FillHub(ctx, rl); err != nil {
			return err
		}
		if err := m.MoveDone(ctx); err != nil {
			log.Printf("hub: the old hub wasn't told that this one runs: it is told again later: %v", err)
		}
		return nil
	}, func(err error) {
		if a.net.m != m {
			return
		}
		if err != nil {
			log.Printf("hub: fill the hub here with what the old one held: %v", err)
			time.AfterFunc(hubMoveAgain, func() {
				a.toLoop(func() {
					if a.net.m == m {
						a.hubMoveEnds(m)
					}
				})
			})
			return
		}
		if key, ok := srv.WireGuardKey(); ok && rl.WireGuard != nil && !bytes.Equal(key[:], rl.WireGuard.Key) {
			says := ""
			if phones := a.phonesRescan(); phones != "" {
				says = " Your phones need new codes after: " + phones + "."
			}
			a.failed("Phones can't use the hub yet", "The old hub went away before it handed over its key for phones. "+
				"In Settings › Network › Relays, choose This relay's WireGuard key changed… on this computer's row."+says)
		}
		a.netTell()
	})
}

// hubMoveOn goes on with a move of the hub here that isn't over, after
// wait, and again until it is.
func (a *app) hubMoveOn(m *netmember.Member, old network.Relay, name string, wait time.Duration) {
	ctx := a.net.ctx
	go func() {
		if !sleepFor(ctx, wait) {
			return
		}
		a.netStep(func(ctx context.Context) error { return a.hubTakesOver(ctx, m) }, func(err error) {
			if err != nil && a.net.m == m && m.MovingHub() && !errors.Is(err, netmember.ErrNotMoved) {
				log.Printf("hub: the move of the hub here: %v", err)
				a.hubMoveOn(m, old, name, hubMoveAgain)
				return
			}
			a.hubMoveWent(m, old, name, err)
		})
	}()
}

// hubHooks are what the hub here tells this kakel.
func (a *app) hubHooks() relay.HubHooks {
	return relay.HubHooks{
		Told: func(ctx context.Context, rs []network.SignedRoster) bool {
			m := a.net.cur.Load()
			if m == nil {
				return false
			}
			r := a.netHanded(ctx, m, rs)
			return r != nil && !slices.ContainsFunc(r.Relays, func(rl network.Relay) bool {
				return rl.Hub != nil && rl.Hub.Device == m.Info.Device
			})
		},
		Asked: func(device string) {
			a.toLoop(func() {
				log.Printf("hub: %s changes the network's hubs", a.net.names[device])
			})
		},
		Moved: func() { a.toLoop(func() { a.hubStandsDown(true) }) },
	}
}

// hubWas reports whether the roster named the hub kept in this kakel's
// folder once, and names this kakel no more: it is to stand down. handing
// says it holds what the new hub is still to read.
func (a *app) hubWas(m *netmember.Member) (was, handing bool) {
	if _, named := a.hubNamed(a.net.roster); named || a.hub.becoming != nil {
		return false, false
	}
	srv := a.hub.srv
	if srv == nil {
		dir, err := a.hubDir()
		if err != nil {
			return false, false
		}
		if _, err := os.Stat(filepath.Join(dir, hubFile)); err != nil {
			return false, false
		}
		if srv, err = relay.NewNetworkServer(dir); err != nil {
			log.Printf("hub: %v", err)
			return false, false
		}
		defer func() { _ = srv.Close() }()
	}
	if !srv.Owned() {
		return false, false
	}
	now, once := m.HubNames(srv.Pin())
	return once && !now, srv.HandedOver()
}

// hubFollows has the hub here follow the roster, which changed: named no
// more, it stands down, at once or when the new hub has read what it
// holds. It also ends becoming the hub when another one is.
func (a *app) hubFollows() {
	m, r := a.net.m, a.net.roster
	if m == nil || r == nil || !m.Joined() {
		return
	}
	_, mine := a.hubNamed(r)
	if b := a.hub.becoming; b != nil && a.net.busy == "" && !mine && r.RelayByPin(b.old.Pin) == nil {
		a.newHubStop()
		name := "Another computer"
		if len(r.Relays) > 0 {
			name = capital(a.hubCalled(r.Relays[0]))
		}
		a.notify(name+" is the hub now", "This computer stopped becoming it. Nothing was signed here.", "")
		return
	}
	if a.hub.srv == nil {
		return
	}
	was, handing := a.hubWas(m)
	switch {
	case !was || a.hub.handing:
	case handing:
		a.hub.handing = true
		log.Printf("hub: gave its place up, and waits for the new hub to read what it holds")
		srv := a.hub.srv
		time.AfterFunc(hubHandLimit, func() {
			a.toLoop(func() {
				if a.hub.srv == srv && a.hub.handing {
					a.hubStandsDown(false)
				}
			})
		})
	default:
		a.hubStandsDown(false)
	}
}

// hubStandsDown stops the hub here for good, as the network has another,
// and says so. done says the new hub read all it held: its folder is
// deleted then, and else set aside.
func (a *app) hubStandsDown(done bool) {
	if was, _ := a.hubWas(a.net.m); !was {
		return
	}
	a.hubClose()
	a.hub.handing, a.hub.problem = false, ""
	name := "another computer"
	if r := a.net.roster; r != nil && len(r.Relays) > 0 {
		name = a.hubCalled(r.Relays[0])
	}
	if dir, err := a.hubDir(); done && err == nil {
		if err := os.RemoveAll(dir); err != nil {
			log.Printf("hub: delete the old hub's folder: %v", err)
		}
	}
	// What is left there is set aside, and this kakel forgets its port.
	a.hubSetAside(a.net.info.Network)
	body := "The hub here stands down: " + name + " took its place. You can take the port forward to this computer off your router, if it still points here."
	a.notify("This computer is no longer "+hubNetName(a.net.info.Name)+"'s hub", body, "")
	if a.opts.serve.on {
		_, _ = fmt.Fprintf(a.serveOut(), "%s Start kakel -serve without -hub from now on.\n", body)
	}
	netmember.HubPool().Moved()
	a.netWake()
	a.showNetwork()
}

// hubAsksFirst asks the home's name whether another hub has taken over
// before the hub here serves, off the program's goroutine, and runs then
// on it once the answer, or the wait, is over.
func (a *app) hubAsksFirst(m *netmember.Member, then func()) {
	a.hub.starting = true
	a.netStep(func(ctx context.Context) error {
		ctx, cancel := context.WithTimeout(ctx, hubAskFirst)
		defer cancel()
		_, err := m.AskNewHubs(ctx)
		return err
	}, func(err error) {
		a.hub.starting = false
		if a.net.m != m || a.gone {
			return
		}
		if err != nil {
			log.Printf("hub: ask for a newer roster before it serves: %v", err)
		}
		if r, err := m.Roster(); err == nil {
			a.netKnows(r, m.Names())
		}
		then()
	})
}

// hubOwned reports whether the hub kept in this kakel's folder has its
// network.
func (a *app) hubOwned() bool {
	if a.hub.srv != nil {
		return a.hub.srv.Owned()
	}
	dir, err := a.hubDir()
	if err != nil {
		return false
	}
	if _, err := os.Stat(filepath.Join(dir, hubFile)); errors.Is(err, fs.ErrNotExist) {
		return false
	}
	srv, err := relay.NewNetworkServer(dir)
	if err != nil {
		return false
	}
	defer func() { _ = srv.Close() }()
	return srv.Owned()
}

// hubOnLoopback has m reach its own hub rl on loopback, at port.
func (a *app) hubOnLoopback(m *netmember.Member, rl network.Relay, port int) {
	at := netip.AddrPortFrom(netip.MustParseAddr("127.0.0.1"), uint16(port)).String()
	if !slices.Contains(m.HubAt(rl.Address), at) {
		m.SetHubAt(rl.Address, append(m.HubAt(rl.Address), at))
	}
}

// netAskNewHubs asks at the hub's addresses whether a new one took its
// place, and takes it when it may be, or keeps it to ask about.
func (a *app) netAskNewHubs(ctx context.Context, m *netmember.Member) {
	var took bool
	var r *network.Roster
	var names map[string]string
	err := a.net.mu.Do(ctx, func(ctx context.Context) (err error) {
		took, err = m.AskNewHubs(ctx)
		r, _ = m.Roster()
		names = m.Names()
		return err
	})
	if err != nil && ctx.Err() == nil {
		log.Printf("network: look for a new hub: %v", err)
	}
	if !took || r == nil {
		return
	}
	a.toLoop(func() {
		if a.net.m != m {
			return
		}
		log.Printf("network: a new hub gave roster version %d", r.Version)
		a.netKnows(r, names)
		netmember.HubPool().Moved()
		a.netWake()
	})
}

// netHubChanged says that the network's hub is another now, on the
// kakels that aren't it.
func (a *app) netHubChanged(was, now *network.Roster) {
	if was == nil || now == nil || was.Network != now.Network || network.HubChangeOf(was, now) != network.HubReplaced {
		return
	}
	a.netTell()
	fresh := network.NewHubs(was, now)
	if len(fresh) == 0 || fresh[0].Hub == nil || fresh[0].Hub.Device == "" || fresh[0].Hub.Device == a.net.info.Device {
		return
	}
	for _, rl := range was.Relays {
		if rl.Hub != nil && (rl.Hub.Device == fresh[0].Hub.Device || rl.Hub.Device == a.net.info.Device) {
			// A new certificate, or this kakel's own hub, which says so
			// itself.
			return
		}
	}
	a.notify(capital(a.hubCalled(fresh[0]))+" is "+hubNetName(a.net.info.Name)+"'s hub now", "", "")
}

// netTell has the old hubs told again now.
func (a *app) netTell() {
	if a.net.tell != nil {
		select {
		case a.net.tell <- struct{}{}:
		default:
		}
	}
}

// netTellWatch tells the hubs the roster names no more, until each said
// that it stands down: at first each hubTellEvery, and then less often.
func (a *app) netTellWatch(ctx context.Context, m *netmember.Member, nudge <-chan struct{}) {
	wait, said := hubTellEvery, ""
	for {
		left, err := m.TellOldHubs(ctx)
		if err != nil && ctx.Err() == nil && err.Error() != said {
			said = err.Error()
			log.Printf("network: an old hub wasn't told yet that another took its place: %v", err)
		}
		var again <-chan time.Time
		if left > 0 {
			again = time.After(wait)
		}
		select {
		case <-ctx.Done():
			return
		case <-nudge:
			wait = hubTellEvery
		case <-again:
			wait = min(2*wait, hubTellLongest)
		}
	}
}

// netHubAsks has the hub here go on asking, until ctx ends, whether
// another took its place: as it started, nobody may have answered.
func (a *app) netHubAsks(ctx context.Context, m *netmember.Member) {
	for wait := hubAskSoon; sleepFor(ctx, wait); wait = hubAskOften {
		r, err := m.Roster()
		if err != nil || !slices.ContainsFunc(r.Relays, func(rl network.Relay) bool {
			return rl.Hub != nil && rl.Hub.Device == m.Info.Device
		}) {
			continue
		}
		a.netAskNewHubs(ctx, m)
	}
}

// netHubWatch looks, until ctx ends, whether a version that names a hub
// waits for a yes, and whether it got one meanwhile from
// kakel -network-accept-hub, which is another process.
func (a *app) netHubWatch(ctx context.Context, m *netmember.Member) {
	var was [2]string
	var hash []byte
	for sleepFor(ctx, hubWatchEvery) {
		ask, asks := m.HubAsks()
		no, said := m.HubTurnedDown()
		var now [2]string
		if asks {
			now[0] = hex.EncodeToString(ask.Hash)
		}
		if said {
			now[1] = hex.EncodeToString(no.Hash)
		}
		if now == was && !asks && !said {
			continue
		}
		r, err := m.Roster()
		if err != nil {
			continue
		}
		moved := hash != nil && !bytes.Equal(hash, r.Hash()) || now[0] != was[0] || now[1] != was[1]
		was, hash = now, r.Hash()
		if !moved {
			continue
		}
		names := m.Names()
		a.toLoop(func() {
			if a.net.m != m {
				return
			}
			a.net.hubAsk, a.net.hubNo = nil, nil
			if asks {
				a.net.hubAsk = &ask
			}
			if said {
				a.net.hubNo = &no
			}
			a.netKnows(r, names)
			if asks {
				a.hubAskUser(m, ask)
			}
			a.showNetwork()
		})
	}
}

// hubAskUser asks whether the hub q is the user's doing, once for each
// version: in a dialog, or on a server by what to type there. The
// question also waits in Settings › Network.
func (a *app) hubAskUser(m *netmember.Member, q netmember.HubAsk) {
	hash := hex.EncodeToString(q.Hash)
	if a.net.hubAsked[hash] {
		return
	}
	if a.net.hubAsked == nil {
		a.net.hubAsked = map[string]bool{}
	}
	a.net.hubAsked[hash] = true
	words := q.Question(netName(a.net.info))
	if a.opts.serve.on {
		log.Printf("hub: %s If you did, type kakel -network-accept-hub here. Until then this kakel keeps to the old hub", words)
		return
	}
	log.Printf("hub: %s", words)
	ctx := a.net.ctx
	go func() {
		ans, err := a.ask(ctx, hubQuestion(q, words))
		a.toLoop(func() {
			// Declined is the No.
			if err != nil && !errors.Is(err, errDeclined) || a.net.m != m {
				return
			}
			a.hubAnswer(NetworkHubAnswer{Hash: hash, Yes: ans.Yes})
		})
	}()
}

// hubQuestion is q as a dialog.
func hubQuestion(q netmember.HubAsk, words string) Ask {
	out := Ask{Title: strings.TrimSuffix(words, " Did you do this?"), Icon: "network",
		Text: "Did you do this? If you didn't, say No: somebody may have one of your computers, and wants the others to meet at theirs. " +
			"This computer then keeps to the old hub.",
		Facts: []AskFact{{Label: "Hub", Name: q.Where}},
		Yes:   "Yes, I did", No: "No", Careful: true}
	if q.By != "" {
		out.Facts = append(out.Facts, AskFact{Label: "Signed by", Name: q.By})
	}
	return out
}

// hubAnswer answers a question about a hub.
func (a *app) hubAnswer(in NetworkHubAnswer) {
	m := a.net.m
	hash, err := hex.DecodeString(in.Hash)
	if m == nil || err != nil {
		return
	}
	a.netStep(func(context.Context) error { return m.AnswerHub(hash, in.Yes) }, func(err error) {
		if a.net.m != m {
			return
		}
		a.hubAsksNow(m)
		if errors.Is(err, netmember.ErrNoHubAsk) {
			log.Printf("hub: %v", err)
			return
		}
		if err != nil {
			a.failed("Couldn't keep your answer about the hub", capital(err.Error()))
			return
		}
		if !in.Yes {
			log.Printf("hub: turned a new hub down: this kakel keeps to the old one")
			return
		}
		log.Printf("hub: the user said yes to a new hub")
		if r, err := m.Roster(); err == nil {
			a.netKnows(r, m.Names())
		}
		netmember.HubPool().Moved()
		a.netWake()
	})
}

// hubAsksNow takes which questions about a hub wait.
func (a *app) hubAsksNow(m *netmember.Member) {
	a.net.hubAsk, a.net.hubNo = nil, nil
	if q, ok := m.HubAsks(); ok {
		a.net.hubAsk = &q
	}
	if q, ok := m.HubTurnedDown(); ok {
		a.net.hubNo = &q
	}
}

// newHubState fills in what the Network page shows of a new hub.
func (a *app) newHubState(n *NetworkState) {
	if rl, reached, ok := a.hubElse(); ok && n.In {
		n.HubElse = &NetHubElse{Name: a.hubCalled(rl), Reached: reached}
	}
	show := func(q *netmember.HubAsk) *NetHubAsk {
		if q == nil {
			return nil
		}
		return &NetHubAsk{Question: q.Question(netName(a.net.info)), Hash: hex.EncodeToString(q.Hash)}
	}
	n.HubAsk, n.HubNo = show(a.net.hubAsk), show(a.net.hubNo)
	if b := a.hub.becoming; b != nil {
		nh := &NetNewHub{Old: b.name, Port: a.hub.port, At: hubAtHome(a.hub.port), Since: hubSinceWords(b.since, time.Now())}
		nh.Phones = a.net.roster != nil && len(a.net.roster.Phones) > 0
		for _, d := range a.net.roster.Devices {
			if d.ID == a.net.info.Device || b.old.Hub != nil && d.ID == b.old.Hub.Device {
				continue
			}
			name := a.netKakelName(d)
			if b.heard[d.ID] || a.netMeets(d.ID) {
				nh.Heard = append(nh.Heard, name)
			} else {
				nh.Missing = append(nh.Missing, name)
			}
		}
		slices.Sort(nh.Heard)
		slices.Sort(nh.Missing)
		n.NewHub = nh
	}
	if s := a.net.sheet; s != nil && a.net.code != "" {
		n.Sheet = &NetSheet{Text: a.sheetText(), Old: s.old, OldDevice: s.oldDevice, Phones: s.phones}
	}
}

// netMeets reports whether a window is open straight to the kakel device
// on the LAN: the two swap rosters as they meet.
func (a *app) netMeets(device string) bool {
	if a.machines == nil {
		return false
	}
	id := machines.NetID(device)
	p, ok := a.net.lan.paths[id]
	return ok && p.direct != "" && a.machines.Get(id).Window != nil
}

// hubSinceWords is t as the page says it, "" when unknown: the time
// today, and the date before it else.
func hubSinceWords(t, now time.Time) string {
	if t.IsZero() {
		return ""
	}
	if y, m, d := now.Date(); t.Year() == y && t.Month() == m && t.Day() == d {
		return t.Format("15:04")
	}
	return t.Format("2 January 15:04")
}

// sheetText is the recovery sheet: what becoming the hub, or starting
// from nothing, takes.
func (a *app) sheetText() string {
	s := "Recovery sheet for " + netName(a.net.info) + "\n"
	if r := a.net.roster; r != nil {
		for _, rl := range r.Relays {
			if rl.Hub != nil {
				where := "no public name"
				if len(rl.Hub.Hosts) > 0 {
					where = strings.Join(rl.Hub.Hosts, ", ")
				}
				s += "Your home: " + where + ", UDP port " + strconv.Itoa(rl.Hub.Port) + "\n"
				break
			}
		}
	}
	return s + "Recovery code: " + a.net.code + "\n" +
		"Keep it on paper, away from your computers. With it, another computer of yours becomes the hub.\n"
}

// hubRemoving is Remove from network… on the kakel that runs the
// network's only hub: it says what to do first, and offers it. It reports
// whether d is that kakel.
func (a *app) hubRemoving(d network.Device) bool {
	r := a.net.roster
	if r == nil || len(r.Relays) == 0 || slices.ContainsFunc(r.Relays, func(rl network.Relay) bool {
		return rl.Hub == nil || rl.Hub.Device != d.ID
	}) {
		return false
	}
	name := a.netKakelName(d)
	_, reached, _ := a.hubElse()
	q := Ask{Title: capital(name) + " is " + hubNetName(a.net.info.Name) + "'s hub", Icon: "network",
		Text: "Give the network another hub first, and then remove " + name + ". Without one, your computers can't reach each other from different places.",
		Yes:  "Make this computer the hub"}
	var then func()
	then = a.newHubStart
	if reached {
		q.Yes, then = "Move the hub here…", a.hubMoveHere
	}
	if why := a.newHubWhy(); why != "" {
		a.failed("Couldn't remove "+name, "It is the network's hub. Give the network another hub first, from another laptop or desktop.")
		return true
	}
	go func() {
		ans, err := a.ask(a.ctx, q)
		a.toLoop(func() {
			if err == nil && ans.Yes {
				a.handle(ShowSettings{Tab: SettingsTabNetwork})
				then()
				a.showNetwork()
			}
		})
	}()
	return true
}

// AcceptHub shows the new hub that waits for a yes on this computer, and
// takes the answer from in: kakel -network-accept-hub, for a server.
func AcceptHub(in io.Reader, out io.Writer) error {
	root, err := conf.Private()
	if err != nil {
		return err
	}
	return acceptHubAt(in, out, root)
}

func acceptHubAt(in io.Reader, out io.Writer, root string) error {
	fail := func(err error) error { return fmt.Errorf("kakel -network-accept-hub: %w", err) }
	m, err := netmember.Find(root)
	if err != nil {
		return fail(err)
	}
	if m == nil || !m.Joined() {
		return fail(errors.New("this kakel is in no network"))
	}
	q, ok := m.HubAsks()
	if !ok {
		if q, ok = m.HubTurnedDown(); ok {
			_, _ = fmt.Fprintln(out, "You said no to this one before.")
		}
	}
	if !ok {
		_, _ = fmt.Fprintln(out, "No new hub waits for a yes here. A kakel that can't reach its hub looks for a new one by itself: if you made one just now, try again in a minute.")
		return nil
	}
	_, _ = fmt.Fprintf(out, "%s\n\n  Hub:  %s\n", q.Question(netName(m.Info)), q.Where)
	if q.By != "" {
		_, _ = fmt.Fprintf(out, "  Signed by:  %s\n", q.By)
	}
	_, _ = fmt.Fprint(out, "\nIf you didn't, say no: somebody may have one of your computers.\nType yes or no: ")
	line, err := bufio.NewReader(in).ReadString('\n')
	if err != nil && strings.TrimSpace(line) == "" {
		_, _ = fmt.Fprintln(out)
		return fail(errors.New("no answer, so nothing changed"))
	}
	switch strings.ToLower(strings.TrimSpace(line)) {
	case "yes", "y":
		if err := m.AnswerHub(q.Hash, true); err != nil {
			return fail(err)
		}
		_, _ = fmt.Fprintln(out, "Taken. The kakel running here goes to the new hub within seconds.")
	case "no", "n":
		if err := m.AnswerHub(q.Hash, false); err != nil {
			return fail(err)
		}
		_, _ = fmt.Fprintln(out, "Turned down. This kakel keeps to the old hub. kakel -network-accept-hub asks again if you change your mind.")
	default:
		return fail(errors.New("type yes or no: nothing changed"))
	}
	return nil
}
