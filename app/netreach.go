package app

import (
	"context"
	"encoding/json"
	"log"
	"net"
	"os"
	"path/filepath"
	"slices"
	"time"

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
	return netmember.Allowed(a.net.roster, a.net.info.Device, a.net.names)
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
	a.netLANApply()
}

// netUnserve stops taking the network's streams, and hangs up on those
// who came by them.
func (a *app) netUnserve() {
	a.netAgentStop()
	a.net.door.Close()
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
		Heard: func(h serve.NetHello) error {
			if m := in(); m != nil {
				go a.netHeard(m, h)
			}
			return nil
		},
	}
}

// heardSyncWithin is how long the sync netHeard starts may take.
const heardSyncWithin = time.Minute

// netHeard takes what another kakel said as they met, and a newer roster
// with it. A head that shows this kakel behind starts a sync.
func (a *app) netHeard(m *netmember.Member, h serve.NetHello) {
	a.net.mu.Lock()
	took, behind, err := m.Heard(h)
	r, _ := m.Roster()
	names := m.Names()
	gone := m.Removed()
	a.net.mu.Unlock()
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
					a.netLetGo(d.ID, capital(a.netKakelName(d))+" was removed from "+netName(a.net.info)+".")
				}
			}
		}
	}
	a.net.roster, a.net.names = r, names
	a.netKakels()
	a.netReadShared()
	if changed {
		a.applyAllowed()
		a.netServe()
		a.netAuthDue()
	}
	a.netPortsKnow(changed)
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
			name := a.net.names[d.ID]
			if name == "" {
				name = "A " + roleWords(d.Role)
			}
			out[d.ID] = name
		}
	}
	a.machines.SetKakels(out)
}

// netStay keeps this kakel's control socket on the relay: it hears who
// is online, that the roster or the records changed, and knocks, which
// bring the streams of kakels reaching this one. Each time the socket
// opens, the copy held and the relay's are synced in full; each change
// the relay tells of is pulled. A socket that won't open may be a relay
// that lost its roster and no longer knows this kakel: it is given this
// kakel's copy back (netMend), so it lets the kakel in on the next try.
func (a *app) netStay(ctx context.Context, m *netmember.Member) {
	var since uint64
	stay := &relay.NetStay{
		// Its connections note the way to the relay, once the relay's
		// certificate matched the pin: a relay on this computer's LAN
		// makes that network home.
		Client: func() (*relay.NetworkClient, error) {
			c, err := m.Client()
			if err == nil {
				c.Verified = a.netNoteRoute
			}
			return c, err
		},
		Opened: func(c *relay.NetworkClient) {
			a.netReached(m, true, nil)
			a.netLANNudge()
			since = a.netRefresh(ctx, m, c, 0)
		},
		Event: func(e relay.NetEvent) {
			switch e.Event {
			case relay.EventPresence:
				a.netReached(m, true, e.Online)
			case relay.EventRoster, relay.EventRecords:
				since = a.netRefresh(ctx, m, nil, since)
			case relay.EventRemoved:
				a.netTakeRemoval(ctx, m, e.Rosters)
			}
		},
		Knock: func(c *relay.NetworkClient, ticket, from string) {
			go a.net.door.Knocked(ctx, c, ticket, from)
		},
		Lost: func(err error) {
			if err != nil {
				log.Printf("network: the relay: %v", err)
			}
			// Where the relay was reached is known no more: the next
			// network may be another.
			a.net.lan.route.Store(nil)
			a.netReached(m, false, nil)
			// A kakel removed while it was off is refused, and told why
			// on one door, with proof.
			a.netAskRemoval(ctx, m)
			a.netMend(ctx, m)
		},
		Waits: netWaits,
	}
	// As the computer wakes or its network changes, the relay is tried
	// again at once.
	go watchWake(ctx, func() {
		stay.Nudge()
		a.netLANNudge()
	})
	go a.netLANWatch(ctx, m)
	go a.netForkWatch(ctx, m)
	// What it knows before the relay answers: its own copy.
	a.netLocal(m)
	stay.Run(ctx)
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
	for id := range online {
		a.net.seen[id] = now
	}
	if changed && a.net.m != nil {
		raw, _ := json.Marshal(a.net.seen)
		_ = os.WriteFile(filepath.Join(a.net.m.Dir, seenFile), raw, 0o600)
	}
}

// netLoadSeen reads when each kakel of m was last seen.
func netLoadSeen(m *netmember.Member) map[string]time.Time {
	out := map[string]time.Time{}
	if raw, err := os.ReadFile(filepath.Join(m.Dir, seenFile)); err == nil {
		_ = json.Unmarshal(raw, &out)
	}
	return out
}

// openKakel opens a window on the kakel of the network device: connected
// to through the relay, its tabs opened here as they are there. One
// connected already shows the window open on it, or opens its tabs.
func (a *app) openKakel(device string) error {
	id := machines.NetID(device)
	if a.machines.Get(id).Window == nil {
		return a.reachWindow(ConnectWindow{Addr: string(id), ID: id}, false, nil)
	}
	for _, p := range a.st.Panes {
		if p.Machine == id && p.Kind == "" {
			a.focusRaised(p.ID)
			return nil
		}
	}
	a.openOwnTabs(id, a.askedIn())
	return nil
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
	through := func(ctx context.Context) (net.Conn, error) {
		c, err := m.Client()
		if err != nil {
			return nil, err
		}
		return c.Join(ctx, device)
	}
	return &remote.DeviceSignIn{Key: key, HostKey: host}, through, nil
}
