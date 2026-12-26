package app

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"encoding/json"
	"errors"
	"io/fs"
	"log"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/marrasen/kakel/machines"
	"github.com/marrasen/kakel/netmember"
	"github.com/marrasen/kakel/network"
	"github.com/marrasen/kakel/relay"
	"github.com/marrasen/kakel/remote"
	"github.com/marrasen/kakel/serve"
)

// Your kakels reach each other. Every kakel in a network keeps its
// control socket on the network relay open, opened again with a pause
// that grows after each failure and at once as the computer wakes. A
// kakel reaches another by its device ID, through the relay: it signs in
// with its device key, and the other must show the network host key the
// roster pins for it, so nothing is asked. A kakel serving Everything
// lets in the roster's laptops and desktops, by their device keys, and
// shows them its network host key; a server kakel serves Everything to
// them with no key to add first. Whenever two kakels of the network meet
// over serve they say which roster they hold, and the newer goes over: a
// kakel taken off it is hung up on at once.

// OpenKakel opens a window on the kakel of the network with device ID
// Device: connected to through the relay, by roster, with no code and
// no fingerprint, its tabs opened here as they are there.
type OpenKakel struct{ Device string }

// seenFile keeps when each kakel of the network was last seen online,
// in the network's folder.
const seenFile = "seen.json"

// netAllowed are the kakels the roster lets in to this one.
func (a *app) netAllowed() *serve.Allowed {
	m := a.net.m
	if m == nil || !m.Joined() || a.net.roster == nil {
		return &serve.Allowed{}
	}
	names := map[string]string{}
	for _, d := range a.net.roster.Devices {
		names[d.ID] = a.newsName(d.ID)
	}
	return netmember.Allowed(a.net.roster, a.net.info.Device, names)
}

// servingLetIn is who serve lets in to Everything: the keys in the file,
// and the kakels the network's roster lets in.
func (a *app) servingLetIn() (*serve.Allowed, string, error) {
	allowed, at, err := a.servingAllowed()
	if err != nil {
		return nil, at, err
	}
	return allowed.Plus(a.netAllowed()), at, nil
}

// netServes reports whether this kakel serves its network: in one, and
// approved.
func (a *app) netServes() bool { return a.net.m != nil && a.net.m.Joined() && a.net.roster != nil }

// netServe has Everything, while it is on, take the streams of the
// network's kakels too, shown the network host key. It does nothing
// while that is done already, or Everything is off.
func (a *app) netServe() {
	srv := a.serving.server
	if srv != nil {
		// Everything takes the streams the server lending keys took.
		a.netLendUnserve()
	}
	if srv != nil && a.netServes() {
		a.netAgentServe(srv)
	}
	if srv == nil || a.net.way != nil || !a.netServes() {
		a.netLANApply()
		return
	}
	host, err := a.net.m.HostSigner()
	if err != nil {
		log.Printf("network: the network host key: %v", err)
		return
	}
	way, err := srv.Serve(serve.WithHostKey(a.net.door.Listen(), host))
	if err != nil {
		log.Printf("network: serve the network: %v", err)
		return
	}
	a.net.way = way
	if a.net.pageWay, err = a.pageGate().serve(srv, host); err != nil {
		log.Printf("network: take the phones' page: %v", err)
	}
	a.net.phones.setOn(true, "")
	a.netPortsShut(false)
	a.netLANApply()
}

// netUnserve stops taking the network's streams, and hangs up on those
// who came by them.
func (a *app) netUnserve() {
	a.netLendUnserve()
	a.netAgentStop()
	a.net.door.Close()
	a.net.phones.setOn(false, "this kakel no longer serves its network")
	a.pageUnserve(true)
	if a.net.way != nil {
		_ = a.net.way.End()
		a.net.way = nil
	}
	a.netLANStop()
}

// netPeer is this kakel's side of meeting another kakel of its network
// over serve: the network it is in when they meet, if any. Its calls
// come from serve's goroutines, so it reads the network from cur.
func (a *app) netPeer() *serve.NetPeer {
	in := func() *netmember.Member {
		return a.net.cur.Load()
	}
	return &serve.NetPeer{
		Of: func(key []byte) bool {
			m := in()
			return m != nil && m.LetsIn(key)
		},
		Borrows: func(key []byte) bool {
			pub, err := ssh.ParsePublicKey(key)
			if err != nil || in() == nil {
				return false
			}
			_, ok := a.net.lend.borrowers.Load().Who(pub)
			return ok
		},
		Hello: func() (serve.NetHello, bool) {
			if m := in(); m != nil {
				return m.Hello()
			}
			return serve.NetHello{}, false
		},
		After: func(v uint64) json.RawMessage {
			if m := in(); m != nil {
				return m.After(v)
			}
			return nil
		},
		Back: func(they serve.NetHello, ask func(uint64) (json.RawMessage, error)) (json.RawMessage, uint64, bool) {
			if m := in(); m != nil {
				return m.Back(they, ask)
			}
			return nil, 0, false
		},
		Heard: func(h serve.NetHello) error {
			if m := in(); m != nil {
				a.netHeardNext(m, h)
			}
			return nil
		},
		// A kakel that called takes the rosters it was handed before it
		// says where it stands, so it hands back no version that just
		// lost; the heads, and the sync they may start, go on behind.
		Take: func(h serve.NetHello) error {
			m := in()
			if m == nil {
				return nil
			}
			rosters := h
			rosters.Heads = nil
			a.netHeard(m, rosters)
			if len(h.Heads) > 0 {
				h.Rosters = nil
				go a.netHeard(m, h)
			}
			return nil
		},
	}
}

// netHeardNext takes what another kakel said behind the caller. The rosters
// are taken in the order they came: a side of a fork comes in parts, and one
// joins on to the one before only once that is taken. The heads, and the sync
// they may start, hold up none of it.
func (a *app) netHeardNext(m *netmember.Member, h serve.NetHello) {
	rosters := h
	rosters.Heads = nil
	a.net.heardMu.Lock()
	before, done := a.net.heardLast, make(chan struct{})
	a.net.heardLast = done
	a.net.heardMu.Unlock()
	go func() {
		if before != nil {
			<-before
		}
		a.netHeard(m, rosters)
		close(done)
		if len(h.Heads) > 0 {
			h.Rosters = nil
			a.netHeard(m, h)
		}
	}()
}

// heardSyncWithin is how long the sync netHeard starts may take.
const heardSyncWithin = time.Minute

// netHeard takes what another kakel said as they met, and a newer roster
// with it. A head that shows this kakel behind starts a sync.
func (a *app) netHeard(m *netmember.Member, h serve.NetHello) {
	var took, gone bool
	var behind []string
	var r *network.Roster
	var names map[string]string
	err := a.net.mu.Do(a.ctx, func(ctx context.Context) (err error) {
		took, behind, err = m.Heard(ctx, h)
		r, _ = m.Roster()
		names = m.Names()
		gone = m.Removed()
		return err
	})
	if gone {
		// The kakel met handed over a roster without this one.
		a.events <- func() { a.netRemoved(m) }
		return
	}
	if err != nil {
		log.Printf("network: what another kakel handed over: %v", err)
	}
	if len(behind) > 0 {
		// A head handed over names records this kakel holds older or not
		// at all: a sync takes them, or names the relay holding them back.
		ctx, cancel := context.WithTimeout(context.Background(), heardSyncWithin)
		a.netRefresh(ctx, m, nil, 0)
		cancel()
	}
	if !took {
		return
	}
	a.events <- func() {
		if a.net.m != m {
			return
		}
		log.Printf("network: another kakel handed over roster version %d", r.Version)
		a.netKnows(r, names)
	}
}

// netKnows takes r as the roster this kakel knows and names as the
// kakels' names, on the program's goroutine: a kakel no longer let in is
// hung up on at once.
func (a *app) netKnows(r *network.Roster, names map[string]string) {
	// A version signed by the recovery key may replace the one held at
	// the same height, so a roster with another hash is a change too.
	changed := r != nil && (a.net.roster == nil || r.Version != a.net.roster.Version || !slices.Equal(r.Hash(), a.net.roster.Hash()))
	if changed && a.net.m != nil && a.net.m.Joined() {
		if old := a.net.roster; old != nil {
			// A kakel taken off: its window here ends, its panes saying
			// why.
			for _, d := range old.Devices {
				if _, still := r.Device(d.ID); !still {
					a.netLetGo(d.ID, a.kakelListed(d.ID)+" was removed from "+netName(a.net.info)+".")
				}
			}
		}
	}
	was := a.net.roster
	if a.net.heard != nil {
		names = a.net.heard(names)
	}
	a.netNames()
	a.net.roster, a.net.names = r, names
	if a.net.m != nil {
		a.sheetLooked(a.net.m)
		a.net.phones.follow(a.net.m.Told().Device, a.net.m.Roster)
		// A sync may bring a lock as well as a roster.
		a.pageGate().follow()
		a.phoneRecords(a.net.m)
		if changed {
			a.phonesChanged(was)
		}
	}
	a.netKakels()
	a.netReadShared()
	if changed {
		a.applyAllowed()
		// Borrowers too, served or not: a kakel taken off borrows no
		// more at once.
		a.netBorrowers()
		a.netServe()
		a.netAgentPrune()
		// A relay added to the roster gets a control socket, and one
		// taken off it loses this kakel's.
		if a.net.m != nil {
			a.netStays(a.net.m)
		}
		a.hubServedKnows()
		a.netChanged(was, r)
		a.hubFollows()
	}
	a.netPortsKnow(changed)
	a.netLentKnow(changed)
	a.netCarryAdmins()
	a.agentsOffer()
	a.showShare()
	a.showNetwork()
	a.showWindows()
}

// netKakels tells the machines the kakels of the network, by name.
func (a *app) netKakels() {
	if a.machines == nil {
		return
	}
	out := map[string]string{}
	if r := a.net.roster; r != nil && a.net.m != nil && a.net.m.Joined() {
		for _, d := range r.Devices {
			if d.ID == a.net.info.Device {
				continue
			}
			name := a.kakelListed(d.ID)
			out[d.ID] = name
		}
	}
	a.machines.SetKakels(out)
	if a.net.roster != nil {
		a.forgetNetWindows(out)
	}
	a.namesHeard()
	a.reconnectKakels()
}

// netStayHere is the control socket kept on one relay of the roster.
type netStayHere struct {
	rl     network.Relay
	stay   *relay.NetStay
	cancel context.CancelFunc
	// kick asks for a full sync with the relay, as another relay told
	// of a change this one may lack.
	kick chan struct{}
	// since is the records' revision to ask this relay from next.
	since atomic.Uint64
	// searched is when its hub was last looked for on the LAN, in Unix
	// nanoseconds, and search how long apart that is at least.
	searched atomic.Int64
	search   time.Duration
}

// netStays keeps a control socket on each relay the roster lists, on the
// program's goroutine: one is opened on a relay added to the roster, and
// the one on a relay taken off it is closed.
func (a *app) netStays(m *netmember.Member) {
	if a.net.m != m || !m.Joined() || a.net.ctx == nil {
		return
	}
	var rls []network.Relay
	if r := a.net.roster; r != nil {
		rls = r.Relays
	}
	if a.net.stays == nil {
		a.net.stays = map[string]*netStayHere{}
	}
	for addr, st := range a.net.stays {
		if slices.ContainsFunc(rls, func(rl network.Relay) bool { return rl.Address == addr && bytes.Equal(rl.Pin, st.rl.Pin) }) {
			continue
		}
		st.cancel()
		delete(a.net.stays, addr)
		delete(a.net.relays, addr)
		a.net.lan.routes.drop(addr)
		a.net.lan.routes.drop(addr + lanRouteSuffix)
		log.Printf("network: the hub at %s is off the roster: this kakel left it", st.rl.Where())
	}
	for _, rl := range rls {
		if _, ok := a.net.stays[rl.Address]; ok {
			continue
		}
		ctx, cancel := context.WithCancel(a.net.ctx)
		st := &netStayHere{rl: rl, cancel: cancel, kick: make(chan struct{}, 1), search: searchHubEvery}
		a.net.stays[rl.Address] = st
		if a.net.relays[rl.Address] == nil {
			a.net.relays[rl.Address] = &netRelayHere{}
		}
		a.netStay(ctx, m, st)
	}
	a.netNoteOn()
}

// netKick asks every relay but the one at done for a full sync: a change
// came by one relay, and the others may lack it. Each sync gives a relay
// what it lacks (netmember.Sync), so a relay hears of every change
// whichever relay it came by.
func (a *app) netKick(done string) {
	a.events <- func() {
		for addr, st := range a.net.stays {
			if addr == done {
				continue
			}
			select {
			case st.kick <- struct{}{}:
			default:
			}
		}
	}
}

// netStay keeps this kakel's control socket on one relay: it hears who
// is online, that the roster or the records changed, and knocks, which
// bring the streams of kakels reaching this one. Each time the socket
// opens, the copy held and the relay's are synced in full; each change
// the relay tells of is pulled. A socket that won't open may be a relay
// that lost its roster and no longer knows this kakel: it is given this
// kakel's copy back (netMend), so it lets the kakel in on the next try.
// It is called on the program's goroutine, and keeps the socket on
// goroutines of its own until ctx ends.
func (a *app) netStay(ctx context.Context, m *netmember.Member, st *netStayHere) {
	addr := st.rl.Address
	// Its connections note the way to the relay, once the relay's
	// certificate matched the pin: a relay on this computer's LAN makes
	// that network home.
	client := func() *relay.NetworkClient {
		c := m.ClientOf(st.rl)
		c.Verified = a.netNoteAway(m, st.rl, a.netRouteTo(addr))
		// This kakel takes phones' streams (phoneTo), says at which
		// ports it offers them (phoneAsked), and, an admin, takes the
		// phones' status.
		c.Phones = true
		// And the knocks of the phones' page (netpage.go).
		c.Page = true
		return c
	}
	var open atomic.Bool
	// online is who the hub said was online last, and quiet that it didn't
	// answer this kakel's beat since: it is shown as not reached until it is
	// heard again, at once, not once it has been silent for 30 seconds.
	var online atomic.Pointer[[]string]
	var quiet atomic.Bool
	pub := m.KeysNow().Device.Public().(ed25519.PublicKey)
	stopQuiet := netmember.HubPool().WatchQuiet(func(q relay.HubQuiet) {
		if !bytes.Equal(q.Pin, st.rl.Pin) || !bytes.Equal(q.Key, pub) || !open.Load() || quiet.Swap(q.Quiet) == q.Quiet {
			return
		}
		if q.Quiet {
			log.Printf("network: the hub at %s didn't answer this kakel's beat: shown as not reached until it does", st.rl.Where())
			a.netReachedHow(m, addr, false, nil, true)
			return
		}
		log.Printf("network: the hub at %s answers again", st.rl.Where())
		var was []string
		if p := online.Load(); p != nil {
			was = *p
		}
		a.netReachedHow(m, addr, true, was, true)
	})
	context.AfterFunc(ctx, stopQuiet)
	st.stay = &relay.NetStay{
		Client: func() (*relay.NetworkClient, error) { return client(), nil },
		Opened: func(c *relay.NetworkClient) {
			quiet.Store(false)
			open.Store(true)
			a.events <- func() {
				if h := a.net.relays[addr]; h != nil {
					h.lost, h.refused = "", false
				}
			}
			a.netReached(m, addr, true, nil)
			a.netLANNudge()
			st.since.Store(a.netRefresh(ctx, m, c, 0))
			a.relayWireGuardAsk(ctx, m, c, st.rl)
			a.netGivePage(ctx, m, st.rl, client)
		},
		Event: func(e relay.NetEvent) {
			switch e.Event {
			case relay.EventPresence:
				// Heard: whatever the beat said.
				online.Store(&e.Online)
				quiet.Store(false)
				a.netReached(m, addr, true, e.Online)
			case relay.EventRoster, relay.EventRecords:
				c := client()
				st.since.Store(a.netRefresh(ctx, m, c, st.since.Load()))
				c.Close()
				// A roster that ticks the hub to show kakel.
				a.netGivePage(ctx, m, st.rl, client)
			case relay.EventRemoved:
				a.netTakeRemoval(ctx, m, e.Rosters)
			case relay.EventPhones:
				a.phonesSeen(m, addr, e.Phones)
			case relay.EventAway:
				if e.Away != nil && m.SetHubAway(addr, *e.Away, time.Now()) {
					a.events <- a.showNetwork
				}
			case relay.EventLAN:
				a.netHeardLAN(ctx, m, st.rl, e)
			}
		},
		Knock: func(c *relay.NetworkClient, ticket, from string, behind <-chan struct{}) {
			go func() {
				// A kakel that joined a moment ago is let in once its
				// roster is here.
				waitClosed(ctx, behind, knockWaits)
				a.net.door.Knocked(ctx, c, ticket, from)
			}()
		},
		Phone: func(c *relay.NetworkClient, ticket, phone, addr string, behind <-chan struct{}) {
			a.phoneKnocked(ctx, m, c, ticket, phone, addr, behind)
		},
		Asked: func(c *relay.NetworkClient, ticket, phone string, addrs []string, behind <-chan struct{}) {
			a.phoneAsked(ctx, m, c, ticket, phone, addrs, behind)
		},
		Down: func() { open.Store(false); a.netReached(m, addr, false, nil) },
		Lost: func(err error) {
			open.Store(false)
			if lost, ok := errors.AsType[*relay.HubLostError](err); ok {
				// The words shown name no cause: the log keeps it.
				log.Printf("network: the hub at %s: %v (%v)", st.rl.Where(), err, lost.Err)
			} else if err != nil {
				log.Printf("network: the hub at %s: %v", st.rl.Where(), err)
			}
			a.events <- func() {
				if h := a.net.relays[addr]; h != nil && err != nil {
					h.lost, h.refused = err.Error(), relay.KeyRefused(err)
				}
			}
			a.netSearchHub(ctx, m, st)
			// Where the relay was reached is known no more: the next
			// network may be another.
			a.net.lan.routes.drop(addr)
			a.net.lan.routes.drop(addr + lanRouteSuffix)
			a.netReached(m, addr, false, nil)
			// A kakel removed while it was off is refused, and told why
			// on one door, with proof.
			a.netAskRemoval(ctx, m)
			a.netMend(ctx, m, st.rl, err)
		},
		Waits: netWaits,
	}
	go func() {
		for {
			select {
			case <-ctx.Done():
				return
			case <-st.kick:
			}
			if !open.Load() {
				// Synced in full as its socket opens.
				continue
			}
			c := client()
			st.since.Store(a.netRefresh(ctx, m, c, 0))
			c.Close()
		}
	}()
	go st.stay.Run(ctx)
}

// netHeardLAN takes what the relay rl said of where it answers on its own
// LANs (relay.EventLAN), off the program's goroutine: kept for the next
// try, and tried now, so this kakel learns whether it is on that LAN.
func (a *app) netHeardLAN(ctx context.Context, m *netmember.Member, rl network.Relay, e relay.NetEvent) {
	if m.SetHubLAN(rl.Address, e.HubLAN) && len(e.HubLAN) > 0 {
		log.Printf("network: the hub at %s answers at home on %s", rl.Where(), strings.Join(e.HubLAN, ", "))
	}
	go a.netRelayLAN(ctx, m, rl, e.LAN, e.HubLAN)
}

// knockWaits is how long a knock waits for what its relay told of before
// it: a sync that takes longer, as another relay stalls, holds it no more.
const knockWaits = time.Second

// waitClosed waits for done to close, or ctx to end, at most d, and reports
// whether done closed.
func waitClosed(ctx context.Context, done <-chan struct{}, d time.Duration) bool {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-done:
		return true
	case <-ctx.Done():
		return false
	case <-t.C:
		return false
	}
}

// netWake has every relay tried again at once, and the LAN looked at, as
// the computer wakes or its network changes.
func (a *app) netWake() {
	// The connections to the hubs go on over new sockets, and those the
	// hub doesn't answer on within a second are made anew, every way
	// tried again.
	netmember.HubPool().Moved()
	// Called on the program's goroutine too.
	a.postAside(func() {
		for _, st := range a.net.stays {
			if st.stay != nil {
				st.stay.Nudge()
			}
		}
	})
	a.netLANNudge()
}

// netWaits are the pauses before the relay is tried again, after each
// failure in a row.
var netWaits = []time.Duration{2 * time.Second, 4 * time.Second, 8 * time.Second, 16 * time.Second, 30 * time.Second}

// netSeen notes, on the program's goroutine, who is online now: a kakel
// that was and is not any more was last seen now. Kept in the network's
// folder, so it is known after kakel starts again.
func (a *app) netSeen(online map[string]bool) {
	now := time.Now()
	if a.net.seen == nil {
		a.net.seen = map[string]time.Time{}
	}
	changed := false
	for id, was := range a.net.online {
		if was && !online[id] {
			a.net.seen[id] = now
			changed = true
		}
	}
	for id, on := range online {
		if on {
			a.net.seen[id] = now
		}
	}
	if changed {
		a.netSaveSeen()
	}
}

// seenEvery is how often the kakels online are noted as seen now, and
// the words saying when each was last seen are said again.
const seenEvery = time.Minute

// netSeenWatch notes the kakels online as seen now every seenEvery,
// until ctx ends, so a kakel that stays online all day is not "last
// seen" when this kakel started, should this one stop without hearing
// it go. The event also has the windows say "last seen 3 min ago" anew.
func (a *app) netSeenWatch(ctx context.Context) {
	for sleepFor(ctx, seenEvery) {
		a.toLoop(func() {
			a.netSeenNow()
			a.showNetwork()
		})
	}
}

// netSeenNow notes, on the program's goroutine, the kakels online, and
// those connected to with no hub in reach, as seen now, and writes seen.json if any is: on seenEvery and as kakel
// quits.
func (a *app) netSeenNow() {
	now := time.Now()
	any := false
	saw := func(id string) {
		if a.net.seen == nil {
			a.net.seen = map[string]time.Time{}
		}
		a.net.seen[id] = now
		any = true
	}
	for id, on := range a.net.online {
		if on {
			saw(id)
		}
	}
	if a.machines != nil {
		a.machines.Each(func(name machines.ID, m *machines.Machine) {
			if device, ok := name.NetDevice(); ok && m.Window != nil {
				saw(device)
			}
		})
	}
	if any {
		a.netSaveSeen()
	}
}

// netSaveSeen writes seen.json in the network's folder. A failure is
// logged, once until it changes.
func (a *app) netSaveSeen() {
	m := a.net.m
	if m == nil {
		return
	}
	err := func() error {
		raw, err := json.Marshal(a.net.seen)
		if err != nil {
			return err
		}
		path := filepath.Join(m.Dir, seenFile)
		tmp := path + ".new"
		if err := os.WriteFile(tmp, raw, 0o600); err != nil {
			return err
		}
		return renameOver(tmp, path)
	}()
	switch {
	case err == nil:
		a.net.seenErr = ""
	case err.Error() != a.net.seenErr:
		a.net.seenErr = err.Error()
		log.Printf("network: couldn't keep when your computers were last seen, so after a restart they may say an older time: %v", err)
	}
}

// netLoadSeen reads when each kakel of m was last seen.
func netLoadSeen(m *netmember.Member) map[string]time.Time {
	out := map[string]time.Time{}
	path := filepath.Join(m.Dir, seenFile)
	raw, err := os.ReadFile(path)
	if err == nil {
		err = json.Unmarshal(raw, &out)
	}
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		log.Printf("network: %s can't be read, so when your computers were last seen is forgotten: %v", path, err)
		return map[string]time.Time{}
	}
	return out
}

// openKakel opens a window on the kakel of the network device: connected
// to through the relay, its tabs opened here as they are there. One
// connected already shows a tab that runs there, or opens its tabs: one
// that ended with an earlier connection shows nothing of it.
//
// What is asked for is kept until a tab is there or the user was told why
// not, whatever the connection does meanwhile (#481). A second click on the
// way asks for nothing more, and Disconnect takes it back.
func (a *app) openKakel(device string) error {
	id := machines.NetID(device)
	if a.focusRunning(id) || a.kakelAsked[id] != nil {
		return nil
	}
	ask := &kakelAsk{id: id, win: a.askedIn()}
	a.kakelAsked[id] = ask
	// Counted as opening, kakel stays while it is on its way
	a.starting++
	if err := a.openAsked(ask); err != nil {
		a.askedDone(ask)
		return err
	}
	return nil
}

// kakelAsk is a window on a kakel of the network that was asked for and is
// not there yet, and the window here it was asked in.
type kakelAsk struct {
	id  machines.ID
	win int
}

// askedDone ends ask, if it has not ended.
func (a *app) askedDone(ask *kakelAsk) {
	if a.kakelAsked[ask.id] == ask {
		delete(a.kakelAsked, ask.id)
		a.starting--
	}
}

// focusRunning goes to a tab that runs on machine id, or is being
// connected to again, and reports whether there is one.
func (a *app) focusRunning(id machines.ID) bool {
	// A tab over a connection that went is about to end, said or not
	w := a.machines.Get(id).Window
	up := w != nil && !w.Leaving && !closed(w.Gone)
	for _, p := range a.st.Panes {
		if p.Machine == id && p.Kind == "" && !p.Ended && (up || p.Reconnecting) {
			a.focusRaised(p.ID)
			return true
		}
	}
	return false
}

// openAsked takes ask one step on from how the connection stands now, and
// is called again once that step is done.
func (a *app) openAsked(ask *kakelAsk) error {
	again := func() {
		if a.gone || a.kakelAsked[ask.id] != ask {
			return
		}
		if a.focusRunning(ask.id) {
			a.askedDone(ask)
			return
		}
		if err := a.openAsked(ask); err != nil {
			a.askedDone(ask)
			a.failed("Couldn't open a window on "+a.machines.Name(ask.id), err.Error())
		}
	}
	w := a.machines.Get(ask.id).Window
	switch {
	case w == nil && a.machines.Get(ask.id).Dialing != nil:
		// One on its way already, as a quiet try of a dropped connection, is taken over: it is the user's now, nothing
		// that wakes or moves gives it up, and it says why should it fail
		d := a.dials[ask.id]
		return a.reachWindow(ConnectWindow{Addr: string(ask.id), ID: ask.id, win: ask.win}, false, func(err error) {
			switch {
			case err == nil:
				again()
			case errors.Is(err, context.Canceled) && (d == nil || !d.givenUp):
				// Given up on by kakel, to be tried anew, as with another way in Machines: the click goes on
				again()
			default:
				// It said why itself, or the user gave it up
				a.askedDone(ask)
			}
		})
	case w == nil:
		if err := a.reachWindow(ConnectWindow{Addr: string(ask.id), ID: ask.id, win: ask.win}, false, nil); err != nil {
			return err
		}
		at := a.machines.At(ask.id)
		at.Waiters = append(at.Waiters, func(err error) {
			if err != nil {
				// It said why itself, or was given up on
				a.askedDone(ask)
				return
			}
			again()
		})
	case w.Leaving || closed(w.Gone):
		// Let go of or dropped, and still closing: a tab opened over it would never
		// come. It is connected to again as soon as it is gone.
		go func() {
			select {
			case <-w.Gone:
			case <-a.ctx.Done():
				return
			}
			select {
			case a.events <- again:
			case <-a.ctx.Done():
			}
		}()
	default:
		a.openOwnTabs(ask.id, ask.win, func() {
			if now := a.machines.Get(ask.id).Window; now == w && !w.Leaving && !closed(w.Gone) {
				// Its tabs are there, or it said why not
				a.askedDone(ask)
				return
			}
			// The connection went before they came
			again()
		})
	}
	return nil
}

// closed reports whether c is closed.
func closed(c <-chan struct{}) bool {
	select {
	case <-c:
		return true
	default:
		return false
	}
}

// netReach is how to reach the kakel of the network device: its device
// sign-in, and the stream to it through the relay.
func (a *app) netReach(device string) (*remote.DeviceSignIn, func(ctx context.Context) (net.Conn, error), error) {
	m := a.net.m
	if m == nil || !m.Joined() {
		return nil, nil, errNotInNetwork
	}
	host, err := netmember.HostKeyOf(a.net.roster, device)
	if err != nil {
		return nil, nil, err
	}
	key, err := m.DeviceSigner()
	if err != nil {
		return nil, nil, err
	}
	rls := a.net.roster.Relays
	through := func(ctx context.Context) (net.Conn, error) {
		return a.netJoin(ctx, m, rls, device)
	}
	return &remote.DeviceSignIn{Key: key, HostKey: host}, through, nil
}

// netJoinEach is how long a relay is given to bring the stream to
// another kakel before the next relay is tried.
const netJoinEach = 15 * time.Second

// netJoin brings a stream to the kakel device through the first relay of
// rls that does: those this kakel holds its control socket on now first,
// in the roster's order, then the others. With the home relay stopped,
// a kakel away goes through the next relay at once, rather than waiting
// on one it can't reach.
func (a *app) netJoin(ctx context.Context, m *netmember.Member, rls []network.Relay, device string) (net.Conn, error) {
	on := map[string]bool{}
	if p := a.net.on.Load(); p != nil {
		on = *p
	}
	order := slices.Clone(rls)
	slices.SortStableFunc(order, func(x, y network.Relay) int {
		switch {
		case on[x.Address] && !on[y.Address]:
			return -1
		case on[y.Address] && !on[x.Address]:
			return 1
		}
		return 0
	})
	var errs []error
	for _, rl := range order {
		c := m.ClientOf(rl)
		each, cancel := context.WithTimeout(ctx, netJoinEach)
		conn, err := c.Join(each, device)
		cancel()
		if err == nil {
			a.net.via.Store(device, rl.Address)
			return conn, nil
		}
		c.Close()
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		errs = append(errs, err)
	}
	if len(errs) == 0 {
		return nil, errors.New("the roster lists no hub")
	}
	return nil, errors.Join(errs...)
}
