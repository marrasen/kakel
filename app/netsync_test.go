package app

import (
	"bytes"
	"encoding/json"
	"errors"
	"log"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/marrasen/kakel/internal/testhome"
	"github.com/marrasen/kakel/netmember"
	"github.com/marrasen/kakel/network"
	"github.com/marrasen/kakel/relay"
)

// lockedBuf is a buffer the log writes to from many goroutines.
type lockedBuf struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (l *lockedBuf) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Write(p)
}

func (l *lockedBuf) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.String()
}

// A kakel of the network pulls what another changed as the relay tells
// it, says "Synced" at the foot of the Machines pane, and writes an edit
// of its own that lost to a later one to the Window Log.
func TestTheAppSyncsAndSaysSo(t *testing.T) {
	logged := &lockedBuf{}
	was := log.Writer()
	log.SetOutput(logged)
	t.Cleanup(func() { log.SetOutput(was) })
	l := startNetLaptop(t)
	desk := netApp(t)
	l.joined(t, desk, network.RoleAdmin)
	waitAll(t, "the desktop to say it is synced", func() bool { return desk.st.Network.Sync == "Synced" }, desk)
	if desk.st.Network.SyncTone != "synced" {
		t.Fatalf("tone %q", desk.st.Network.SyncTone)
	}

	id := network.NewID()
	write := func(name string) {
		body, _ := json.Marshal(map[string]string{"name": name})
		if _, err := l.m.Write(id, network.KindMachine, "", body, false); err != nil {
			t.Fatal(err)
		}
		if _, err := l.m.PullRecords(t.Context(), 0); err != nil {
			t.Fatal(err)
		}
	}
	write("picard")
	m := desk.net.m
	waitAll(t, "the desktop to pull picard", func() bool {
		_, ok, _ := m.Store.Record(id)
		return ok
	}, desk)

	// The desktop edits picard, and the laptop does a moment later. The
	// desktop syncs nothing until the laptop's edit is on the relay, so
	// the desktop is the one to settle the clash and log its loss.
	body, _ := json.Marshal(map[string]string{"name": "the desktop's"})
	desk.net.mu.Lock()
	_, err := m.Write(id, network.KindMachine, "", body, false)
	if err != nil {
		desk.net.mu.Unlock()
		t.Fatal(err)
	}
	time.Sleep(5 * time.Millisecond)
	write("the laptop's")
	desk.net.mu.Unlock()
	waitAll(t, "the desktop's edit that lost in the Window Log", func() bool {
		return strings.Contains(logged.String(), "This kakel's edit of the shared machine "+id)
	}, desk)
	waitAll(t, "the desktop to say it is synced again", func() bool { return desk.st.Network.Sync == "Synced" }, desk)
	if !strings.Contains(logged.String(), "lost to laptop's later edit") || strings.Contains(logged.String(), "the desktop's\"") {
		t.Fatalf("the Window Log says:\n%s", logged.String())
	}
}

// The foot of the Machines pane says the sync state in words.
func TestSyncWords(t *testing.T) {
	for _, c := range []struct {
		reached, synced bool
		waiting, aside  int
		problem, stale  string
		words, tone     string
	}{
		{true, true, 0, 0, "", "", "Synced", "synced"},
		{true, false, 0, 0, "", "", "Syncing…", "busy"},
		{false, false, 2, 0, "", "", "2 changes waiting: the relay can't be reached", "waiting"},
		{false, true, 1, 0, "", "", "1 change waiting: the relay can't be reached", "waiting"},
		{false, false, 0, 0, "", "", "The relay can't be reached: working from this kakel's copy", "away"},
		{true, true, 0, 0, "", "x", "Refused an old copy the relay offered: see the Window Log", "problem"},
		{true, false, 3, 0, "refused", "", "3 changes waiting: the relay didn't take them, see the Window Log", "waiting"},
		{true, false, 3, 0, "", "", "Sending 3 changes…", "busy"},
		{true, false, 1, 0, "", "", "Sending 1 change…", "busy"},
		{true, false, 0, 0, "refused", "", "Not synced: see the Window Log", "problem"},
		{true, true, 0, 1, "", "", "The relay didn't take 1 change: see the Window Log", "problem"},
		{true, true, 0, 2, "", "", "The relay didn't take 2 changes: see the Window Log", "problem"},
		{true, true, 1, 2, "", "", "Sending 1 change…", "busy"},
		{true, false, 0, 2, "", "", "Syncing…", "busy"},
	} {
		words, tone := syncWords("the relay", c.reached, c.synced, c.waiting, c.aside, c.problem, c.stale)
		if words != c.words || tone != c.tone {
			t.Errorf("%+v: %q, %q", c, words, tone)
		}
	}
}

// A record the relay won't take goes past nobody: the foot of the Machines
// pane says so, the Window Log names it, what is shared after it gets
// there, and it is tried again by itself when it is due.
func TestTheAppSaysWhatTheRelayWontTake(t *testing.T) {
	logged := &lockedBuf{}
	was := log.Writer()
	log.SetOutput(logged)
	t.Cleanup(func() { log.SetOutput(was) })
	soonAside(t)
	l := startNetLaptop(t)
	desk := netApp(t)
	l.joined(t, desk, network.RoleAdmin)
	synced := func() bool { return desk.st.Network.Sync == "Synced" }
	waitAll(t, "the desktop to say it is synced", synced, desk)

	m, large, small := desk.net.m, network.NewID(), network.NewID()
	// Written in one turn, so no sync goes between two.
	write := func(names map[string]string) {
		t.Helper()
		desk.net.mu.Lock()
		defer desk.net.mu.Unlock()
		for id, name := range names {
			body, _ := json.Marshal(map[string]string{"name": name})
			if _, err := m.Write(id, network.KindMachine, "", body, false); err != nil {
				t.Fatal(err)
			}
		}
	}
	refresh := func() { go desk.netRefresh(desk.net.ctx, m, nil, 0) }
	write(map[string]string{large: strings.Repeat("very long ", 40000), small: "picard"})
	refresh()
	waitAll(t, "the desktop to say what the relay didn't take", func() bool {
		return desk.st.Network.Sync == "The relay didn't take 1 change: see the Window Log" && desk.st.Network.SyncTone == "problem"
	}, desk)
	if !strings.Contains(logged.String(), "the shared machine "+large) || strings.Contains(logged.String(), "very long") {
		t.Fatalf("the Window Log says:\n%.2000s", logged.String())
	}
	if _, err := l.m.PullRecords(t.Context(), 0); err != nil {
		t.Fatal(err)
	}
	if _, ok, err := l.m.Store.Record(small); !ok || err != nil {
		t.Fatalf("the laptop lacks picard: %v", err)
	}

	addr := desk.net.roster.Relays[0].Address
	again := func() time.Time {
		desk.net.mu.Lock()
		defer desk.net.mu.Unlock()
		_, at := m.Aside(addr)
		return at
	}
	first := again()
	waitAll(t, "the record to be tried again by itself", func() bool { return again().After(first) }, desk)
	second := again()
	waitAll(t, "it to be tried a third time", func() bool { return again().After(second) }, desk)

	write(map[string]string{large: "short"})
	refresh()
	waitAll(t, "the desktop to say it is synced again", synced, desk)
}

// soonAside has a record the relay won't take tried again after two seconds.
func soonAside(t *testing.T) {
	t.Helper()
	t.Cleanup(netmember.SetAsideEvery(2 * time.Second))
	was := asideLeast
	asideLeast = 50 * time.Millisecond
	t.Cleanup(func() { asideLeast = was })
}

// A relay that fails once a record it wouldn't take is due, with its control
// socket open, is asked again after the waits of a sync that failed, and not
// each second, as the record stays due.
func TestAFailingRelayIsntAskedEachSecond(t *testing.T) {
	logged := &lockedBuf{}
	wasLog, wasWaits := log.Writer(), netSyncWaits
	log.SetOutput(logged)
	netSyncWaits = []time.Duration{2 * time.Second, time.Hour}
	t.Cleanup(func() { log.SetOutput(wasLog); netSyncWaits = wasWaits })
	soonAside(t)
	l := startNetLaptop(t)
	desk := netApp(t)
	l.joined(t, desk, network.RoleAdmin)
	waitAll(t, "the desktop to say it is synced", func() bool { return desk.st.Network.Sync == "Synced" }, desk)

	large := network.NewID()
	var failed atomic.Int32
	var failing atomic.Bool
	t.Cleanup(netmember.SetPush(func(p relay.RecordPush, send func() error) error {
		if !failing.Load() {
			return send()
		}
		failed.Add(1)
		return errors.New("the relay is busy")
	}))
	m := desk.net.m
	body, _ := json.Marshal(map[string]string{"name": strings.Repeat("very long ", 40000)})
	desk.net.mu.Lock()
	_, err := m.Write(large, network.KindMachine, "", body, false)
	desk.net.mu.Unlock()
	if err != nil {
		t.Fatal(err)
	}
	go desk.netRefresh(desk.net.ctx, m, nil, 0)
	rh := desk.net.relays[desk.net.roster.Relays[0].Address]
	waitAll(t, "the record to be set aside", func() bool { return rh.aside == 1 && rh.synced }, desk)

	failing.Store(true)
	waitAll(t, "the sync to fail twice", func() bool { return failed.Load() >= 2 && rh.problem != "" }, desk)
	until := time.Now().Add(5 * time.Second)
	waitAll(t, "five seconds", func() bool { return time.Now().After(until) }, desk)
	if n := failed.Load(); n != 2 {
		t.Errorf("the failing relay was asked %d times, want 2: when the record was due, and after the first wait", n)
	}
}

// The acceptance line: the relay's roster and records wiped and the
// relay started again; a kakel holding the control socket gives it its
// copy back within a minute, with no click.
func TestAWipedRelayIsFilledAgainByItself(t *testing.T) {
	l := startNetLaptop(t)
	srv := netApp(t)
	l.joined(t, srv, network.RoleServer)
	waitAll(t, "the server to say it is synced", func() bool { return srv.st.Network.Sync == "Synced" }, srv)
	c, err := l.m.Client()
	if err != nil {
		t.Fatal(err)
	}
	addr := c.Addr
	c.Close()
	before, err := c.Records(t.Context(), 0)
	if err != nil {
		t.Fatal(err)
	}

	_ = l.srv.Close()
	for _, f := range []string{relay.RosterFile, relay.RecordsFile} {
		if err := os.Remove(filepath.Join(l.dir, f)); err != nil {
			t.Fatal(err)
		}
	}
	s, err := relay.NewNetworkServer(l.dir)
	if err != nil {
		t.Fatal(err)
	}
	var ln net.Listener
	for range 50 {
		if ln, err = net.Listen("tcp", addr); err == nil {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	if err != nil {
		t.Fatal(err)
	}
	go func() { _ = s.Serve(ln) }()
	t.Cleanup(func() { _ = s.Close() })
	wiped := time.Now()

	waitAll(t, "the relay to hold the records again", func() bool {
		p, err := c.Records(t.Context(), 0)
		return err == nil && len(p.Records) >= len(before.Records)
	}, srv)
	if took := time.Since(wiped); took > time.Minute {
		t.Fatalf("the relay was filled again after %v", took)
	}
	waitAll(t, "the server to say it is synced again", func() bool { return srv.st.Network.Sync == "Synced" }, srv)
}

// A recovery, a roster version the recovery code signed, waits while a
// relay in the roster can't be read. After an hour Settings › Network
// names that relay and offers Take it anyway; the syncs take nothing
// until it is clicked, and the click is in the Window Log.
func TestARecoveryThatWaitedIsTakenOnlyByTheClick(t *testing.T) {
	logged := &lockedBuf{}
	was := log.Writer()
	log.SetOutput(logged)
	t.Cleanup(func() { log.SetOutput(was) })
	l := startNetLaptop(t)
	desk := netApp(t)
	l.joined(t, desk, network.RoleAdmin)
	waitAll(t, "the desktop to say it is synced", func() bool { return desk.st.Network.Sync == "Synced" }, desk)
	m := desk.net.m

	// A second relay joins the roster, and holds it too.
	bDir := testhome.Dir(t)
	claim, err := relay.NewNetworkClaim(bDir)
	if err != nil {
		t.Fatal(err)
	}
	bs, err := relay.NewNetworkServer(bDir)
	if err != nil {
		t.Fatal(err)
	}
	bln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	go func() { _ = bs.Serve(bln) }()
	t.Cleanup(func() { _ = bs.Close() })
	rb := network.Relay{Address: bln.Addr().String(), Pin: bs.Pin()}
	cur, _ := l.m.Roster()
	ra := cur.Relays[0]
	next := cur.Next()
	next.Relays = []network.Relay{ra, rb}
	s2, _, err := network.Sign(next, l.admin)
	if err != nil {
		t.Fatal(err)
	}
	ca, _ := l.m.Client()
	defer ca.Close()
	if _, err := ca.PushRosters(t.Context(), relay.RosterPush{Base: cur.Version, Rosters: []network.SignedRoster{s2}}); err != nil {
		t.Fatal(err)
	}
	if err := l.m.Store.PutRoster(s2); err != nil {
		t.Fatal(err)
	}
	chain, _ := l.m.Store.Rosters(0)
	cb := &relay.NetworkClient{Addr: rb.Address, Pin: rb.Pin, Key: l.m.Keys.Device}
	if _, err := cb.PushRosters(t.Context(), relay.RosterPush{Rosters: chain, Claim: claim}); err != nil {
		t.Fatal(err)
	}
	cb.Close()
	waitAll(t, "the desktop to take the second relay", func() bool {
		r := desk.net.roster
		return r != nil && len(r.Relays) == 2
	}, desk)

	// The recovery: the same height, signed with the code, the second
	// relay gone from it. Then the second relay goes away.
	fork := cur.Next()
	fork.Relays = []network.Relay{ra}
	f2, _, err := network.Sign(fork, l.code.AdminKey())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ca.PushRosters(t.Context(), relay.RosterPush{Base: cur.Version, Rosters: []network.SignedRoster{f2}}); err != nil {
		t.Fatal(err)
	}
	_ = bs.Close()

	refresh := func() {
		done := make(chan struct{})
		go func() { desk.netRefresh(t.Context(), m, nil, 0); close(done) }()
		waitAll(t, "a full sync", func() bool {
			select {
			case <-done:
				return true
			default:
				return false
			}
		}, desk)
		// The sync's outcome, posted before it returned.
		for len(desk.events) > 0 {
			(<-desk.events)()
		}
	}
	refresh()
	if !m.ForkWaits() || len(desk.st.Network.ForkWait) != 0 {
		t.Fatalf("waits %v, shown %q: want it waiting, not shown before the hour", m.ForkWaits(), desk.st.Network.ForkWait)
	}

	t.Cleanup(netmember.SetNow(func() time.Time { return time.Now().Add(netmember.ForkWaitLong + time.Minute) }))
	refresh()
	if fw := desk.st.Network.ForkWait; len(fw) != 1 || fw[0] != rb.Address {
		t.Fatalf("shown %q, want the relay at %s", fw, rb.Address)
	}
	refresh()
	if r := desk.net.roster; len(r.Relays) != 2 {
		t.Fatalf("taken with no click: %d relays", len(r.Relays))
	}

	desk.handle(NetworkTakeFork{})
	waitAll(t, "the recovery to be taken", func() bool {
		r := desk.net.roster
		return r != nil && len(r.Relays) == 1 && len(desk.st.Network.ForkWait) == 0
	}, desk)
	if !strings.Contains(logged.String(), "took the recovery anyway, as asked in Settings › Network, without checking it against the relay at "+rb.Address) {
		t.Fatalf("not in the Window Log:\n%s", logged.String())
	}
}

// What can't be reached is named as it is: the hub, the relay, one or the
// other. Nothing is said to be out of reach while one answers, before any
// was tried, or where one turns this kakel away.
func TestWhatCantBeReachedIsNamed(t *testing.T) {
	hub, hub2 := network.Relay{Address: "a", Hub: &network.Hub{}}, network.Relay{Address: "b", Hub: &network.Hub{}}
	relay, relay2 := network.Relay{Address: "c"}, network.Relay{Address: "d"}
	down, up, refused, fresh := netRelayHere{down: true}, netRelayHere{reached: true}, netRelayHere{down: true, refused: true}, netRelayHere{}
	for _, c := range []struct {
		relays []network.Relay
		here   []netRelayHere
		away   string
		foot   string
	}{
		{[]network.Relay{hub}, []netRelayHere{down}, "the hub", "The hub can't be reached: working from this kakel's copy"},
		{[]network.Relay{relay}, []netRelayHere{down}, "the relay", "The relay can't be reached: working from this kakel's copy"},
		{[]network.Relay{hub, relay}, []netRelayHere{down, down}, "the hub or the relay", "The hub and the relay can't be reached: working from this kakel's copy"},
		{[]network.Relay{hub, hub2}, []netRelayHere{down, down}, "the hubs", "The hubs can't be reached: working from this kakel's copy"},
		{[]network.Relay{relay, hub, relay2}, []netRelayHere{down, down, down}, "the hub or the relays", "The hub and the relays can't be reached: working from this kakel's copy"},
		{[]network.Relay{hub, relay}, []netRelayHere{down, up}, "", ""},
		{[]network.Relay{hub, relay}, []netRelayHere{down, fresh}, "", ""},
		{[]network.Relay{hub, relay}, []netRelayHere{down, refused}, "", ""},
		{[]network.Relay{hub}, []netRelayHere{fresh}, "", ""},
	} {
		a := &app{}
		a.net.roster, a.net.relays = &network.Roster{Relays: c.relays}, map[string]*netRelayHere{}
		for i, rl := range c.relays {
			h := c.here[i]
			a.net.relays[rl.Address] = &h
		}
		if got := a.netAway(); got != c.away {
			t.Errorf("%+v, %+v: out of reach is %q, want %q", c.relays, c.here, got, c.away)
		}
		if foot, _ := a.netSyncWords(); c.foot != "" && foot != c.foot {
			t.Errorf("%+v: the foot says %q, want %q", c.relays, foot, c.foot)
		}
	}
}
