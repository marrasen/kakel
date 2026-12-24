package app

import (
	"bufio"
	"bytes"
	"cmp"
	"context"
	"crypto/ed25519"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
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
	// NetworkHeal settles a network that went two ways for this
	// computer's side, with the recovery sheet as typed or pasted.
	NetworkHeal struct{ Sheet string }
)

// NetSplit is a network that went two ways: another kakel signed versions
// that this one's don't follow, nor those these.
type NetSplit struct {
	// Says is what happened, and Does what the sheet does about it, or
	// what to do when it can't settle it: Heals says it can.
	Says, Does string
	Heals      bool
}

// NetHubElse is the hub another computer runs, for the Network page.
type NetHubElse struct {
	// Name is whose it is, or where it is, to start a sentence with, and
	// Reached says it answers.
	Name    string
	Reached bool
}

// NetNewHub is this computer becoming the hub, while the page for it is
// open.
type NetNewHub struct {
	// Old is the hub's kakel it takes the place of, to start a sentence
	// with, Port the UDP port,
	// and At this computer's address at home, "" when unknown.
	Old  string
	Port int
	At   string
	// Anyway says the old hub answers, and won't give its place up: only the
	// recovery sheet takes it.
	Anyway bool
	// Heard are the kakels that swapped rosters with this one, and
	// Missing the others. Since is when this kakel last reached the hub.
	Heard, Missing []string
	Since          string
	Phones         bool
	// Home is the old hub's name on the internet, "" for none, and
	// Elsewhere what to do as it leads to another place than this
	// computer's. AskWAN says the page asks for this place's address on the
	// internet, as its router shows it, as that isn't known: WAN is what was
	// typed, and WANSays what it is.
	Home, Elsewhere string
	AskWAN          bool
	WAN             string
	WANSays         NetPhoneLine
}

// NetHubAsk is a hub that nobody this kakel trusts for it named.
type NetHubAsk struct {
	Question, Hash string
}

// becoming is this kakel becoming the hub.
type becoming struct {
	old  network.Relay
	name string
	// since is when the old hub was last reached, zero when unknown.
	since time.Time
	heard map[string]bool
	// oldAt is where the old hub's name leads, on the internet, once
	// oldLooked; wan is this place's address as typed on the page, and askWAN
	// says the page asks for it. saidElsewhere is what was logged of it.
	oldAt              []netip.Addr
	oldLooked, askWAN  bool
	wan, saidElsewhere string
	// anyway says the old hub answers, and won't give its place up: it is
	// taken with the recovery sheet alone (Take over anyway).
	anyway bool
}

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
	// hubStartedEvery is how often a hub that was found starting is looked at,
	// to see whether it has its network by now.
	hubStartedEvery = 2 * time.Second
	// hubTellEvery is how often old hubs are told, at first, and
	// hubTellLongest how seldom at last.
	hubTellEvery, hubTellLongest = time.Minute, 6 * time.Hour
	// hubAskWait is how long a hub that nobody vouched for waits before the
	// user is asked. An older relay (v0.12.2-beta.31) drops the old hub's
	// yes, and the new hub, found meanwhile, brings the version with it: then
	// there is nothing to ask. Until then this kakel keeps to the old hub.
	hubAskWait = time.Minute
	// hubAskSoon is how long after it started the hub here asks again
	// whether another took its place: at the start the computer's network
	// may not be up yet, nor the new hub. Each wait after is twice as long,
	// up to hubAskOften, which it stays at.
	hubAskSoon, hubAskOften = 30 * time.Second, 10 * time.Minute
	// hubStallFor is how long moving the hub here may keep failing, while
	// the old hub answers, before kakel offers Take over anyway. A hub that is
	// healthy and only slow gets the move through in that time.
	hubStallFor = 2 * time.Minute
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
	case NetworkNewHubWAN:
		a.newHubWAN(in.WAN)
	case NetworkHeal:
		a.networkHeal(in.Sheet)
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
		if n := a.newsName(rl.Hub.Device); n != "" {
			return n
		}
	}
	return "the hub at " + rl.Where()
}

// hubCalledFirst is hubCalled to start a sentence with: a computer's name
// keeps its own letters.
func (a *app) hubCalledFirst(rl network.Relay) string { return startSentence(a.hubCalled(rl)) }

// startSentence is name to start a sentence with: a computer's name keeps
// its own letters, and what hubCalled says of a hub with none gets a
// capital.
func startSentence(name string) string {
	if rest, ok := strings.CutPrefix(name, "the hub at "); ok {
		return "The hub at " + rest
	}
	if name == "another computer" {
		return "Another computer"
	}
	return name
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
		a.failed(what, a.hubCalledFirst(old)+" answers: use Move the hub here…, and nobody is asked anything.")
		return
	}
	a.newHubBegin(old, false)
}

// newHubBegin has this kakel start becoming the hub in place of old. anyway
// says old answers, and won't give its place up: then it takes the recovery
// sheet.
func (a *app) newHubBegin(old network.Relay, anyway bool) {
	const what = "Couldn't start becoming the hub"
	if _, err := a.hubFolderFor(old); err != nil {
		a.failed(what, capital(err.Error()))
		return
	}
	b := &becoming{old: old, name: a.hubCalled(old), since: a.hubSince(old), heard: map[string]bool{}, anyway: anyway}
	a.hub.becoming = b
	if err := a.hubOpen(); err != nil {
		a.hub.becoming, a.hub.problem = nil, ""
		a.failed(what, capital(err.Error()))
		return
	}
	a.netProblem("newhub", nil)
	if anyway {
		log.Printf("hub: starting to take the place of %s, which answers and won't give it up: gathering", b.name)
	} else {
		log.Printf("hub: starting to take the place of %s: gathering", b.name)
	}
	a.hubLookOld(b)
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
		Key:    m.KeysNow().Device,
		After:  func(after uint64) []network.SignedRoster { rs, _ := m.Store.Rosters(after); return rs },
		Roster: func() *network.Roster { r, _ := m.Roster(); return r },
		Heard: func(device string) {
			a.toLoop(func() {
				if a.hub.becoming == b && !b.heard[device] {
					b.heard[device] = true
					log.Printf("hub: heard from %s", a.kakelCalled(device))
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
	if h := a.net.relays[b.old.Address]; h != nil && h.reached && !b.anyway {
		a.netProblem("newhub", fmt.Errorf("now %s answers again. Click Cancel, and use Move the hub here…", b.name))
		return
	}
	if in.Without && b.anyway {
		a.netProblem("newhub", fmt.Errorf("%s answers still, so only your recovery sheet can take its place", b.name))
		return
	}
	if !in.Without {
		code, err := network.FindRecoveryCode(in.Sheet)
		if err != nil {
			a.netProblem("newhub", errors.New("there is no recovery code in that: copy the whole sheet, or type its code"))
			return
		}
		a.netProblem("newhub", nil)
		a.net.busy = newHubBusy
		a.sheetLook(m, b.old.Address, func(look netmember.SheetLook, err error) {
			a.net.busy = ""
			if a.hub.becoming != b {
				return
			}
			if err != nil {
				a.netProblem("newhub", err)
				return
			}
			if b.anyway {
				a.oldHubUnticked(&look, b.old)
			}
			a.sheetListAsk(look, "Who stays in "+hubNetName(a.net.info.Name)+"?", "Make this computer the hub", b.anyway, func(look netmember.SheetLook) {
				a.newHubSheet(b, m, code, look)
			}, func() {})
		})
		return
	}
	for addr, h := range a.net.relays {
		if _, listed := a.relayAt(addr); listed && h != nil && h.reached && addr != b.old.Address {
			a.netProblem("newhub", fmt.Errorf("%s still runs, and takes another hub in place of %s only with the recovery sheet", a.relayWhere(addr), b.name))
			return
		}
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
			a.newHubSign(b, nil, sheetKeys{}, func(step func(context.Context, *netmember.Member, ed25519.PrivateKey, *network.RecoveryCode) error, done func(error)) {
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

// oldHubUnticked leaves the kakel of the hub old unticked in look, the list
// the recovery sheet signs: it won't give its place up, so it may be in a
// thief's hands. Its user can tick it again.
func (a *app) oldHubUnticked(look *netmember.SheetLook, old network.Relay) {
	if old.Hub == nil || old.Hub.Device == "" {
		return
	}
	if row := look.Row(old.Hub.Device); row != nil && !row.Fixed {
		row.Keep = false
	}
}

// hubMoveFailed takes that moving the hub here from old failed with err. It
// offers Take over anyway when old answers and turned the move down, or kept
// it from going through for hubStallFor: a hub that is only slow gets
// through in that time. It reports whether it offered.
func (a *app) hubMoveFailed(old network.Relay, name string, err error) bool {
	if h := a.net.relays[old.Address]; h == nil || !h.reached {
		a.hub.stuckSince = time.Time{}
		return false
	}
	// One too old to move is to be updated first: Take over anyway is
	// offered only once it hasn't been for hubStallFor, as for a slow one.
	var no *netmember.MoveRefusedError
	refused := errors.As(err, &no) && !no.Old
	now := time.Now()
	if a.hub.stuckSince.IsZero() || now.Sub(a.hub.stuckSince) > 10*hubStallFor {
		// The first failure, or the first in a long while.
		a.hub.stuckSince = now
	}
	if a.hub.declined || !refused && now.Sub(a.hub.stuckSince) < hubStallFor {
		return false
	}
	a.hubOfferAnyway(old, name, err, refused)
	return true
}

// hubOfferAnyway asks whether to take the place of the hub old, which answers
// and won't give it up, with the recovery sheet. The question closes by itself
// once the move goes through after all (hubMoveSettled).
func (a *app) hubOfferAnyway(old network.Relay, name string, err error, refused bool) {
	why := startSentence(name) + " answers, but turned the move down: " + err.Error() + "."
	if !refused {
		why = startSentence(name) + " answers, but hasn't taken the move in " + strconv.Itoa(int(hubStallFor/time.Minute)) + " minutes: " + err.Error() + "."
	}
	log.Printf("hub: %s won't give its place up: %v", name, err)
	q := Ask{Title: "Take over from " + name + " anyway?", Icon: "network", Careful: true, Yes: "Take over anyway",
		Text: why + "\n\n" +
			"If it was stolen or broken into, your recovery sheet can take its place all the same. " +
			"kakel also takes it off the network, unless you tick it again in the list that follows.\n\n" +
			"If it is healthy after all, your network may go two ways for a while. Computers that haven't heard of the new hub keep to the old one. " +
			"At home, they find the new hub within " + strconv.Itoa(int(hubAskOften/time.Minute)) + " minutes. " +
			"Away, they find it once the hub's name leads here, or once you type this computer's address on them, with The hub's new address… in Settings › Network. " +
			"Your phones need new codes."}
	if a.hub.anyway != 0 && a.askChanges(a.hub.anyway, func(was *Ask) { was.Text = q.Text }) {
		return
	}
	m := a.net.m
	a.hub.anyway = a.askStays(q, func(ans AskAnswered) {
		a.hub.anyway = 0
		if !ans.Yes {
			a.hub.declined = true
			return
		}
		a.dropAsk(ans.ID)
		if a.net.m != m {
			return
		}
		if why := a.newHubWhy(); why != "" {
			a.failed("Couldn't start becoming the hub", capital(why)+".")
			return
		}
		r := a.net.roster
		if r == nil || r.RelayByPin(old.Pin) == nil {
			a.failed("Couldn't start becoming the hub", "The network has another hub by now.")
			return
		}
		a.newHubBegin(*r.RelayByPin(old.Pin), true)
		a.showNetwork()
	})
}

// hubMoveSettled forgets that a move of the hub here failed, and closes Take
// over anyway: the move went through, or the network has its hub another way.
func (a *app) hubMoveSettled() {
	a.hub.stuckSince = time.Time{}
	if a.hub.anyway != 0 {
		a.dropAsk(a.hub.anyway)
		a.hub.anyway = 0
	}
}

// newHubSheet goes on becoming the hub with code, and look, the list the
// recovery sheet signs, as its user ticked it.
func (a *app) newHubSheet(b *becoming, m *netmember.Member, code network.RecoveryCode, look netmember.SheetLook) {
	if a.hub.becoming != b || a.net.busy != "" {
		return
	}
	a.sheetWithKeys("Couldn't make this computer the hub", look, func(keys sheetKeys) {
		if a.hub.becoming != b || a.net.busy != "" {
			return
		}
		a.newHubSign(b, &look, keys, func(step func(context.Context, *netmember.Member, ed25519.PrivateKey, *network.RecoveryCode) error, done func(error)) {
			a.net.busy = newHubBusy
			a.netStep(func(ctx context.Context) error { return step(ctx, m, nil, &code) }, done)
		})
	}, func() {})
	a.showNetwork()
}

// newHubSign is newHubGo's signing, run by run, off the program's
// goroutine. look is the list the recovery sheet signs, nil without one, and keys
// what it lets this computer in to the synced secrets with.
func (a *app) newHubSign(b *becoming, look *netmember.SheetLook, keys sheetKeys, run func(step func(context.Context, *netmember.Member, ed25519.PrivateKey, *network.RecoveryCode) error, done func(error))) {
	srv, port, me, m0 := a.hub.srv, a.hub.port, a.net.info.Device, a.net.m
	// Who goes, of those who could open the synced secrets: the list unticked.
	had, w, gone := a.secretsHad(), goneWatch{}, []string(nil)
	var lost netmember.Lost
	var problems []string
	a.netProblem("newhub", nil)
	hosts := slices.Clone(b.old.Hub.Hosts)
	if b.anyway {
		hosts = anywayHosts(hosts, a.hubHereWAN(b))
	}
	rl := network.Relay{Address: network.HubAddress(), Pin: srv.Pin(),
		Hub: &network.Hub{Device: me, Port: port, Hosts: hosts, TCP: b.old.Hub.TCP}}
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
		if code != nil {
			admin = keys.Admin
		}
		w = a.watchGoneOf(m, me, had)
		if err := m.TakeOverHub(ctx, netmember.TakeOverHub{Old: b.old.Address, Hub: rl, Admin: admin, Code: code, Look: look, Lost: &lost,
			Vault: keys.Vault, OldVaults: keys.Old, Nobody: keys.nobody, Problems: &problems}); err != nil {
			a.hubKeepQuietly(func(k *hubKept) { k.On = false })
			return err
		}
		signed = true
		if now, err := m.Roster(); err == nil {
			// Those this dropped: one removed before isn't listed again.
			gone = w.goneIn(now)
		}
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
			a.unwatchGone()
			if errors.Is(err, errHubAgain) {
				a.netKnows(r, m0.Names())
				return
			}
			a.netProblem("newhub", err)
			return
		}
		elsewhere := a.hubElsewhere(b)
		a.hubMoveSettled()
		a.hubMovedHere(b)
		a.hub.becoming = nil
		if err != nil {
			log.Printf("hub: the network names this computer the hub, but it can't serve yet: %v", err)
			a.hubClose()
			a.failed("The hub here didn't start", "The network names this computer its hub now. Turn the hub on in Settings › Network. "+capital(err.Error()))
		}
		a.newHubIs(m0, r, b.old, b.name, elsewhere != "")
		a.sheetSaidLost(lost)
		a.sheetTrouble(problems)
		a.goneListed(w, gone)
		if code, ok := m0.NewCode(); ok {
			sheet := &newSheet{old: b.name, phones: a.phonesRescan(), elsewhere: elsewhere}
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

// sheetTrouble tells what went wrong after the recovery sheet was used.
func (a *app) sheetTrouble(problems []string) {
	if len(problems) > 0 {
		a.failed("Your recovery sheet was used, with trouble", strings.Join(problems, "\n"))
	}
}

// newHubIs follows the roster r that names this kakel the hub.
// elsewhere says it is in another place than the old one.
func (a *app) newHubIs(m *netmember.Member, r *network.Roster, old network.Relay, oldName string, elsewhere bool) {
	log.Printf("hub: this computer is %s's hub now, in place of %s", netName(a.net.info), oldName)
	if rl, named := a.hubNamed(r); named && a.hub.srv != nil {
		a.hub.srv.SetHubHosts(rl.Hub.Hosts)
		a.hubBeside(m, rl)
	}
	a.netKnows(r, m.Names())
	netmember.HubPool().Moved()
	a.netWake()
	a.hubTray()
	says := a.hubForwardWords(old.Hub.Port)
	if elsewhere {
		says = a.hubForwardHere(old.Hub.Port)
	}
	a.worked("This computer is "+hubNetName(a.net.info.Name)+"'s hub now", says, "")
}

// hubForwardWords says what to do on the router.
func (a *app) hubForwardWords(port int) string {
	return "On your router, forward UDP port " + strconv.Itoa(port) + " to " + hubForwardTo(port) + ", and no longer to the old hub."
}

// hubForwardHere is hubForwardWords for a hub in another place than the old
// one: the router there is another.
func (a *app) hubForwardHere(port int) string {
	return "On the router here, forward UDP port " + strconv.Itoa(port) + " to " + hubForwardTo(port) + "."
}

// hubForwardTo is the computer a port forward to the hub here leads to.
func hubForwardTo(port int) string {
	to := "this computer"
	if at := hubAtHome(port); at != "" {
		to += ", " + at
	}
	return to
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

// anywayHosts are the old hub's hosts, for a hub that takes its place
// anyway: the old one answers still, and an address of its, as of a server
// it is on, would lead every computer to it on and on. Names stay, as their
// user moves them; an address goes, but for here, this place's own, which
// takes its place when it is known.
func anywayHosts(hosts []string, here netip.Addr) []string {
	var out []string
	dropped := false
	for _, h := range hosts {
		at, err := netip.ParseAddr(h)
		if err == nil && (!here.IsValid() || at.Unmap() != here.Unmap()) {
			dropped = true
			continue
		}
		out = append(out, h)
	}
	if dropped && here.IsValid() && !slices.Contains(out, here.String()) {
		out = append(out, here.String())
	}
	return out
}

// moveHub has the old hub give its place up. Tests swap it for an old hub
// that won't.
var moveHub = (*netmember.Member).MoveHub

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
		a.failed(what, startSentence(name)+" doesn't answer. If it is gone for good, use Make this computer the hub.")
		return
	}
	m := a.net.m
	a.hub.declined = false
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
				if err := moveHub(m, ctx, admin, old.Address, rl); err != nil {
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
		if !a.hubMoveFailed(old, name, err) {
			a.failed("The hub's move isn't over", "Not known yet whether "+name+" took it: "+err.Error()+". kakel goes on trying, also after it was closed.")
		}
		a.hubMoveOn(m, old, name, hubMoveAgain)
		return
	case err != nil:
		a.hub.port = 0
		if !a.hubMoveFailed(old, name, err) {
			a.failed(what, capital(err.Error()))
		}
		return
	}
	a.hubMoveSettled()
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
	a.newHubIs(m, r, old, name, false)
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
			log.Printf("hub: the old hub went away before it handed over its key for phones: the one here has its own")
		}
		a.hubPutsRight()
		a.netTell()
	})
}

// hubMoveOn goes on with a move of the hub here that isn't over, after
// wait, and again until it is, or until the network has its hub another
// way: this kakel with the recovery sheet, or another one.
func (a *app) hubMoveOn(m *netmember.Member, old network.Relay, name string, wait time.Duration) {
	ctx := a.net.ctx
	go func() {
		if !sleepFor(ctx, wait) {
			return
		}
		a.toLoop(func() {
			switch {
			case a.net.m != m:
				return
			case !m.MovingHub():
				a.hubMoveSettled()
				log.Printf("hub: the move of the hub here is not tried again: the network has its hub another way")
				return
			case a.hub.becoming != nil:
				// The user takes the old hub's place with the sheet, or gives
				// that up.
				a.hubMoveOn(m, old, name, hubMoveAgain)
				return
			}
			a.netStep(func(ctx context.Context) error { return a.hubTakesOver(ctx, m) }, func(err error) {
				if a.net.m != m {
					return
				}
				if err != nil && m.MovingHub() && !errors.Is(err, netmember.ErrNotMoved) {
					log.Printf("hub: the move of the hub here: %v", err)
					a.hubMoveFailed(old, name, err)
					a.hubMoveOn(m, old, name, hubMoveAgain)
					return
				}
				if r, rerr := m.Roster(); err != nil && rerr == nil && r.RelayByPin(old.Pin) == nil {
					a.hubMoveSettled()
					log.Printf("hub: the move of the hub here ends: the network has its hub another way")
					a.netKnows(r, m.Names())
					return
				}
				a.hubMoveWent(m, old, name, err)
			})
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
				return rl.Hub != nil && rl.Hub.Device == m.Told().Device
			})
		},
		Asked: func(device string) {
			a.toLoop(func() {
				log.Printf("hub: %s asked this hub to give its place up, and it said yes", a.kakelCalled(device))
			})
		},
		Moved: func() { a.toLoop(func() { a.hubStandsDown(true) }) },
	}
}

// hubLooked is what the hub kept in this kakel's folder is, false for
// none. It only reads: the hub may run, in this kakel or another.
func (a *app) hubLooked() (relay.HubLook, bool) {
	if a.hub.srv != nil {
		return a.hub.srv.Look(), true
	}
	dir, err := a.hubDir()
	if err != nil {
		return relay.HubLook{}, false
	}
	if _, err := os.Stat(filepath.Join(dir, hubFile)); err != nil {
		return relay.HubLook{}, false
	}
	l, err := relay.LookHub(dir)
	if err != nil {
		log.Printf("hub: look into its folder: %v", err)
		return l, false
	}
	return l, true
}

// hubWas reports whether the roster named the hub kept in this kakel's
// folder once, and names this kakel no more: it is to stand down. So is one
// whose whole side of a split lost: no version held names it any more, and
// it doesn't hold the newest. handing says it holds what the new hub is
// still to read.
func (a *app) hubWas(m *netmember.Member) (was, handing bool) {
	r := a.net.roster
	if _, named := a.hubNamed(r); named || a.hub.becoming != nil || r == nil {
		return false, false
	}
	l, ok := a.hubLooked()
	if !ok || l.Network == "" {
		return false, false
	}
	now, once := m.HubNames(l.Pin)
	lost := l.Network == m.Told().Network && !l.Holds(r.Hash())
	return !now && (once || lost), l.Moved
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
			name = a.hubCalledFirst(r.Relays[0])
		}
		a.notify(name+" is the hub now", "This computer stopped becoming it. Nothing was signed here.", "")
		return
	}
	if a.hub.srv == nil {
		return
	}
	if rl, named := a.hubNamed(r); named && a.hub.srv.Owned() {
		a.hubBeside(m, rl)
		a.hubPutsRight()
	}
	was, handing := a.hubWas(m)
	switch {
	case !was || a.hub.handing:
	case handing:
		wait := a.hubHandingLeft(time.Now())
		if wait <= 0 {
			log.Printf("hub: gave its place up, and the new hub didn't come to read what it holds: it waits no more")
			a.hubStandsDown(false)
			return
		}
		a.hub.handing = true
		log.Printf("hub: gave its place up, and waits for the new hub to read what it holds")
		srv := a.hub.srv
		time.AfterFunc(wait, func() {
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

// hubHandingLeft is how long the hub here still waits, at now, for the new
// one to read what it holds: hubHandLimit in all, from when it gave its place
// up, however often kakel starts meanwhile.
func (a *app) hubHandingLeft(now time.Time) time.Duration {
	since := a.hubKept().Handing
	if since.IsZero() || since.After(now) {
		// The first time, or the clock was set back.
		since = now
		a.hubKeep(func(k *hubKept) { k.Handing = now })
	}
	return hubHandLimit - now.Sub(since)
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
	most := hubAskFirst
	a.netStep(func(ctx context.Context) error {
		ctx, cancel := context.WithTimeout(ctx, most)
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
	l, ok := a.hubLooked()
	return ok && l.Network != ""
}

// hubOnLoopback has m reach its own hub rl on loopback, at port.
func (a *app) hubOnLoopback(m *netmember.Member, rl network.Relay, port int) {
	at := netip.AddrPortFrom(netip.MustParseAddr("127.0.0.1"), uint16(port)).String()
	if !slices.Contains(m.HubAt(rl.Address), at) {
		m.SetHubAt(rl.Address, append(m.HubAt(rl.Address), at))
	}
}

// netAskNewHubs asks at the hub's addresses whether a new one took its
// place, and takes it when it may be, or keeps it to ask about. It says where
// the one taken answered, "" for none.
func (a *app) netAskNewHubs(ctx context.Context, m *netmember.Member) (at string) {
	var took bool
	var r *network.Roster
	var names map[string]string
	err := a.net.mu.Do(ctx, func(ctx context.Context) (err error) {
		took, at, err = m.FindNewHub(ctx)
		r, _ = m.Roster()
		names = m.Names()
		return err
	})
	if err != nil && ctx.Err() == nil {
		log.Printf("network: look for a new hub: %v", err)
	}
	a.netHubStarts(ctx, m)
	if !took || r == nil {
		return ""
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
	return at
}

// hubStartedWithin is how long a hub that was found starting is followed. After
// that it is found as any other new hub is.
const hubStartedWithin = 15 * time.Minute

// netHubStarts follows a hub that was found starting, as one that a new
// computer recovers the network with, off this goroutine: once its user has
// signed, it is asked again at once. The tries at the old hub are far apart
// by then.
func (a *app) netHubStarts(ctx context.Context, m *netmember.Member) {
	if !a.net.follows.CompareAndSwap(false, true) {
		return
	}
	every := time.Duration(a.net.followEvery.Load())
	go func() {
		within, cancel := context.WithTimeout(ctx, hubStartedWithin)
		started := m.HubStarted(within, every)
		cancel()
		a.net.follows.Store(false)
		if started {
			a.netAskNewHubs(ctx, m)
		}
	}()
}

// hubMovedWords is how the hub now is reached otherwise than old.
func hubMovedWords(old, now network.Relay) string {
	var s string
	if old.Where() != now.Where() {
		s += "It is at " + now.Where() + " now, and was at " + old.Where() + ". "
	}
	if old.Hub != nil && now.Hub != nil && old.Hub.TCP != now.Hub.TCP {
		if now.Hub.TCP {
			s += "It is reached over TCP too now. "
		} else {
			s += "It is no longer reached over TCP. "
		}
	}
	if a, b := old.WireGuard, now.WireGuard; (a == nil) != (b == nil) || a != nil && (!bytes.Equal(a.Key, b.Key) || a.Port != b.Port || a.Host != b.Host) {
		s += "Phones reach it another way now. "
	}
	return s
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

// netHubAsks goes on asking, until ctx ends, whether another hub took the
// place of the one the roster names, less and less often. The hub here asks
// so: as it started, nobody may have answered, nor the new hub run yet, and
// the hub's addresses may lead back to this one. Every other kakel asks too,
// while its hub answers: a hub that won't give its place up, taken over with
// the recovery sheet, never tells it (#577). It finds the new hub on the LAN,
// or once the hub's name leads there.
func (a *app) netHubAsks(ctx context.Context, m *netmember.Member, soon, often time.Duration) {
	for wait := soon; sleepFor(ctx, wait); wait = min(2*wait, often) {
		if r, err := m.Roster(); err != nil || !slices.ContainsFunc(r.Relays, func(rl network.Relay) bool { return rl.Hub != nil }) {
			continue
		}
		a.netAskNewHubs(ctx, m)
	}
}

// netHubWatch looks every so often, until ctx ends, whether a version that names a hub
// waits for a yes, and whether it got one meanwhile from
// kakel -network-accept-hub, which is another process. It looks too whether
// the network went two ways.
func (a *app) netHubWatch(ctx context.Context, m *netmember.Member, every, wait time.Duration) {
	var was [3]string
	var hash []byte
	for sleepFor(ctx, every) {
		ask, asks := hubAskNow(m, wait)
		no, said := m.HubTurnedDown()
		split, parted := m.Split()
		var now [3]string
		if asks {
			now[0] = hex.EncodeToString(ask.Hash)
		}
		if said {
			now[1] = hex.EncodeToString(no.Hash)
		}
		if parted {
			now[2] = fmt.Sprint(split)
		}
		if now == was && !asks && !said {
			continue
		}
		r, err := m.Roster()
		if err != nil {
			continue
		}
		moved := hash != nil && !bytes.Equal(hash, r.Hash()) || now != was
		was, hash = now, r.Hash()
		if !moved {
			continue
		}
		names := m.Names()
		a.toLoop(func() {
			if a.net.m != m {
				return
			}
			a.net.split = nil
			if parted {
				a.netParted(split)
			}
			// Read again: it may have been answered since, and r be the
			// roster that answer took.
			a.hubAsksNow(m)
			a.netKnows(r, names)
			if q := a.net.hubAsk; q != nil {
				a.hubAskUser(m, *q)
			}
			a.showNetwork()
		})
	}
}

// netParted takes that the network went two ways, as sp says, and says so
// once for each time it did.
func (a *app) netParted(sp netmember.SplitSide) {
	a.net.split = &sp
	if a.net.splitSaid == sp.Key {
		return
	}
	a.net.splitSaid = sp.Key
	s := a.splitWords(sp)
	a.failed(hubNetName(a.net.info.Name)+" went two ways", s.Says+" "+s.Does)
}

// splitWords is sp as the Network page and the notice say it.
func (a *app) splitWords(sp netmember.SplitSide) *NetSplit {
	who := sp.By
	if who == "" {
		who = "one of your computers"
	}
	out := &NetSplit{Heals: sp.Heals, Says: "This computer and " + who + " each changed the network without knowing of the other, so your computers are on two sides now. " +
		"Neither side sees what the other changes."}
	if sp.Left {
		out.Says += " On this side, " + who + " was removed: if it is stolen, the other side is the thief's."
	}
	both := func(side string, removed, added []string) {
		if len(removed) > 0 {
			out.Says += " " + side + " removed " + wordsAnd(removed) + "."
		}
		if len(added) > 0 {
			out.Says += " " + side + " let in " + wordsAnd(added) + "."
		}
	}
	both("The other side", sp.Removed, sp.Added)
	both("This side", sp.OursRemoved, sp.OursAdded)
	if sp.More {
		out.Says += " The other side changed more than this, too much to list here: look at Settings › Network on a computer of that side before you settle it."
	}
	if sp.Unread {
		out.Says += " What the other side handed over doesn't reach back to where the two parted, so kakel can't say whom it removed or let in."
	}
	if sp.Unread && !sp.Heals {
		out.Does = "kakel reads the rest as a computer of the other side answers: have both on at home. Then your recovery sheet settles it."
		return out
	}
	if !sp.Heals {
		out.Does = "The recovery sheet can't settle it, as it was used on one side since. Pick the side to keep. " +
			"Have each computer of the other side leave the network, and join again with a new invite."
		return out
	}
	out.Does = "Your recovery sheet settles it: use it on a computer of the side to keep. What the other side changed is undone."
	return out
}

// networkHeal settles a network that went two ways for this kakel's side,
// with the recovery sheet.
func (a *app) networkHeal(sheet string) {
	m := a.net.m
	if m == nil || a.net.split == nil || a.net.busy != "" {
		return
	}
	code, err := network.FindRecoveryCode(sheet)
	if err != nil {
		a.netProblem("split", errors.New("there is no recovery code in that: copy the whole sheet, or type its code"))
		return
	}
	a.netProblem("split", nil)
	a.net.busy = settlingBusy
	a.sheetLook(m, "", func(look netmember.SheetLook, err error) {
		a.net.busy = ""
		if err != nil {
			a.netProblem("split", err)
			return
		}
		a.sheetListAsk(look, "Who stays in "+hubNetName(a.net.info.Name)+"?", "Settle it", true, func(look netmember.SheetLook) {
			if a.net.busy != "" {
				a.netProblem("split", errors.New("wait for "+strings.TrimSuffix(a.net.busy, "…")+" to finish, and then try again"))
				return
			}
			a.sheetWithKeys("Couldn't settle the network", look, func(keys sheetKeys) {
				if a.net.m == m && a.net.busy == "" {
					a.networkHealAs(m, code, look, keys)
				}
			}, func() {})
			a.showNetwork()
		}, func() {})
	})
}

const settlingBusy = "Settling the network for this computer's side…"

// networkHealAs signs look, the list its user was shown, with code, and lets this
// computer in to the synced secrets with keys where nobody else is left.
func (a *app) networkHealAs(m *netmember.Member, code network.RecoveryCode, look netmember.SheetLook, keys sheetKeys) {
	a.net.busy = settlingBusy
	srv := a.hub.srv
	var lost netmember.Lost
	var problems []string
	me, had, w, gone := a.net.info.Device, a.secretsHad(), goneWatch{}, []string(nil)
	a.netStep(func(ctx context.Context) error {
		w = a.watchGoneOf(m, me, had)
		out, err := m.HealSplit(ctx, code, &look, keys.Unlocked, keys.nobody)
		if err != nil {
			return err
		}
		lost, problems, gone = out.Lost, out.Problems, devicesOf(out.Gone)
		if r, err := m.Roster(); err == nil && srv != nil {
			if _, named := a.hubNamed(r); named {
				// The hub here takes it from its own kakel.
				return m.FoundHub(srv)
			}
		}
		return nil
	}, func(err error) {
		a.net.busy = ""
		if a.net.m != m {
			return
		}
		fresh, ok := m.NewCode()
		if err != nil {
			a.netProblem("split", err)
			if !ok {
				a.unwatchGone()
				return
			}
		}
		if ok {
			a.net.code, a.net.sheet = fresh.String(), &newSheet{}
		}
		a.sheetSaidLost(lost)
		a.sheetTrouble(problems)
		a.goneListed(w, gone)
		a.net.split = nil
		if sp, parted := m.Split(); parted {
			a.net.split = &sp
		} else if err == nil {
			a.worked(hubNetName(a.net.info.Name)+" is one again", "This computer's side counts. The other side follows as it hears of it.", "")
		}
		if r, rerr := m.Roster(); rerr == nil {
			a.netKnows(r, m.Names())
		}
		a.netTell()
		a.netWake()
	})
}

// hubAskAgain is how long after an answer the same question, by the same
// computer about the same hub, opens no dialog again. A stolen computer can
// sign version after version, and would cover the screen with them.
const hubAskAgain = time.Hour

// hubAskUser asks whether the hub q is the user's doing: in a dialog, or on
// a server by what to type there. Versions by one computer about one hub make
// one question (netmember.HubAsk.Key), and one dialog. The question also
// waits in Settings › Network, in the words of the newest.
func (a *app) hubAskUser(m *netmember.Member, q netmember.HubAsk) {
	hash := hex.EncodeToString(q.Hash)
	if at, asked := a.net.hubAsked[q.Key]; asked && (at.IsZero() || time.Since(at) < hubAskAgain) {
		return
	}
	if a.net.hubAsked == nil {
		a.net.hubAsked = map[string]time.Time{}
	}
	a.net.hubAsked[q.Key] = time.Time{}
	a.onceNamed([]string{q.Device}, func() {
		if a.net.m == m {
			q.Name = cmp.Or(a.newsName(q.Device), q.Name)
			a.hubAskNamed(m, q, hash)
		}
	})
}

// hubAskNamed is hubAskUser, the kakel it is about called what it is.
func (a *app) hubAskNamed(m *netmember.Member, q netmember.HubAsk, hash string) {
	words := q.Question(a.net.info.Name)
	if a.opts.serve.on {
		a.net.hubAsked[q.Key] = time.Now()
		log.Printf("hub: %s If you did, type kakel -network-accept-hub here. Until then this kakel keeps to the old hub", words)
		return
	}
	log.Printf("hub: %s", words)
	ctx, name := a.net.ctx, hubNetName(a.net.info.Name)
	go func() {
		ans, err := a.ask(ctx, hubQuestion(q, name, words))
		a.toLoop(func() {
			if a.net.m != m {
				return
			}
			a.net.hubAsked[q.Key] = time.Now()
			// Declined is the No.
			if err != nil && !errors.Is(err, errDeclined) {
				return
			}
			a.hubAnswer(NetworkHubAnswer{Hash: hash, Yes: ans.Yes})
		})
	}()
}

// hubQuestion is q, words in full, as a dialog about the network name. The
// title is short, as a longer one is cut, and what it is about is in the body.
func hubQuestion(q netmember.HubAsk, name, words string) Ask {
	title := "A hub of " + name + " changed"
	switch {
	case q.Drops:
		title = "Take a hub off " + name + "?"
	case q.Replaces:
		title = "A new hub for " + name + "?"
	case !q.Moves:
		title = "Another hub for " + name + "?"
	}
	why := "wants the others to meet at theirs"
	if q.Drops || q.Stays {
		why = "wants to cut the others off"
	}
	out := Ask{Title: title, Icon: "network",
		Text: words + "\n\nIf you didn't, say No: somebody may have one of your computers, and " + why + ". " +
			"This computer then keeps to the old hub.",
		Facts: []AskFact{{Label: "Hub", Name: q.Where}},
		Yes:   "Yes, I did", No: "No", Careful: true, Wide: true}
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
			if q := a.net.hubAsk; q != nil {
				// Another version took its place: a yes is for what was
				// read, so the new words are asked about.
				delete(a.net.hubAsked, q.Key)
				a.hubAskUser(m, *q)
			}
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

// hubAskNow is the question about a hub that waits for the user's answer,
// once it waited wait (hubAskWait) for the old hub's yes.
func hubAskNow(m *netmember.Member, wait time.Duration) (netmember.HubAsk, bool) {
	q, ok := m.HubAsks()
	if ok && netmember.Now().Sub(q.Since) < wait {
		return netmember.HubAsk{}, false
	}
	return q, ok
}

// hubAsksNow takes which questions about a hub wait.
func (a *app) hubAsksNow(m *netmember.Member) {
	a.net.hubAsk, a.net.hubNo = nil, nil
	if q, ok := hubAskNow(m, hubAskWait); ok {
		a.net.hubAsk = &q
	}
	if q, ok := m.HubTurnedDown(); ok {
		a.net.hubNo = &q
	}
}

// newHubState fills in what the Network page shows of a new hub.
func (a *app) newHubState(n *NetworkState) {
	if rl, reached, ok := a.hubElse(); ok && n.In {
		n.HubElse = &NetHubElse{Name: a.hubCalledFirst(rl), Reached: reached}
	}
	show := func(q *netmember.HubAsk) *NetHubAsk {
		if q == nil {
			return nil
		}
		named := *q
		named.Name = cmp.Or(a.newsName(q.Device), q.Name)
		return &NetHubAsk{Question: named.Question(a.net.info.Name), Hash: hex.EncodeToString(q.Hash)}
	}
	n.HubAsk, n.HubNo = show(a.net.hubAsk), show(a.net.hubNo)
	if b := a.hub.becoming; b != nil {
		nh := &NetNewHub{Old: startSentence(b.name), Port: a.hub.port, At: hubAtHome(a.hub.port), Since: hubSinceWords(b.since, time.Now()), Anyway: b.anyway}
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
		a.newHubWhere(b, nh)
		n.NewHub = nh
	}
	if sp := a.net.split; sp != nil {
		n.Split = a.splitWords(*sp)
	}
	n.SheetAge = a.net.sheetAge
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
// today, the date and the time before that, and the year once it is another.
func hubSinceWords(t, now time.Time) string {
	if t.IsZero() {
		return ""
	}
	if y, m, d := now.Date(); t.Year() == y && t.Month() == m && t.Day() == d {
		return t.Format("15:04")
	}
	if t.Year() != now.Year() {
		return t.Format("2 January 2006")
	}
	return t.Format("2 January 15:04")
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
	q := Ask{Title: name + " is " + hubNetName(a.net.info.Name) + "'s hub", Icon: "network",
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
	_, _ = fmt.Fprintf(out, "%s\n\n  Hub:  %s\n", q.Question(m.Info.Name), q.Where)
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
