package app

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/json/jsontext"
	"errors"
	"fmt"
	"math/rand/v2"
	"net/http"
	"net/netip"
	"os"
	"path/filepath"
	"runtime/debug"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/marrasen/kakel/internal/testhome"
	"github.com/marrasen/kakel/netmember"
	"github.com/marrasen/kakel/network"
	"github.com/marrasen/kakel/relay"
)

// The tests of the recovery sheet looked long at whoever signs with it. What
// counts is everybody else. So this one plays a whole network of real kakels:
// a desktop, a laptop, a server, one that is often away and one that is
// behind, with a hub, two hubs or a relay. Up to two of them are thieves', who
// work against the sheet as fast as they can while the good ones change things
// too. Then each kakel is asked what it holds, with nobody connecting again by
// hand.
//
// KAKEL_SHEET_SEEDS plays more of them: "40" the first forty, "7-9" those. Only
// then do thieves fill a hub too: that takes a minute or more and some 2 GB, and
// far longer with the race detector. Tests of their own, in relay and netmember,
// always do it.

// world is one network of them.
type world struct {
	t    *testing.T
	rng  *rand.Rand
	seed uint64
	desk *app
	// good are the user's other kakels by name, and gone those that the sheet
	// or a thief dropped, with their device then.
	good map[string]*app
	// behind is one that syncs once at the end, nil for none.
	behind  *netmember.Member
	thieves []*thief
	// hub2 is the server of the second hub, nil for none.
	hub2 *app
	// full says a thief filled a hub: it takes nobody in until the sheet.
	full bool
	code string
	log  *lockedBuf
	// made are the addresses that honest computers added, as text.
	made  []string
	ids   map[string]string
	addrs int
	story []string
}

// thief is somebody with a computer of the network, or with keys it let in.
type thief struct {
	m    *netmember.Member
	a    *app
	mu   sync.Mutex
	keys []ed25519.PrivateKey
	// lines are the devices of the thief's own making.
	lines []string
	stop  chan struct{}
	done  chan struct{}
}

func (w *world) says(format string, args ...any) {
	w.story = append(w.story, fmt.Sprintf(format, args...))
}

func (w *world) all() []*app {
	out := []*app{w.desk}
	for _, n := range []string{"laptop", "server", "away", "late", "hub2"} {
		if a := w.good[n]; a != nil {
			out = append(out, a)
		}
	}
	for _, th := range w.thieves {
		out = append(out, th.a)
	}
	return out
}

// holds is what each kakel holds, and how it stands with each hub.
func (w *world) holds() string {
	var b strings.Builder
	for i, a := range w.all() {
		if a == nil || a.net.m == nil || a.net.roster == nil {
			fmt.Fprintf(&b, "%d is in no network\n", i)
			continue
		}
		fmt.Fprintf(&b, "%d, %s: version %d, %d names", i, network.IDPrefix(a.net.info.Device), a.net.roster.Version, len(a.net.names))
		for at, h := range a.net.relays {
			fmt.Fprintf(&b, "; %s reached %v, synced %v, %s", at, h.reached, h.synced, h.problem)
		}
		b.WriteString("\n")
	}
	return b.String()
}

// pushAs has the hub or relay at rl take what edit makes of its newest version,
// signed with key, as m.
func pushAs(ctx context.Context, m *netmember.Member, rl network.Relay, key ed25519.PrivateKey, edit func(*network.Roster)) error {
	c := m.ClientOf(m.Current(rl))
	defer c.Close()
	ctx, cancel := context.WithTimeout(ctx, 25*time.Second)
	defer cancel()
	p, err := c.Rosters(ctx, 0)
	if err != nil {
		return err
	}
	last := p.Rosters[len(p.Rosters)-1]
	sum := sha256.Sum256(last.Data)
	cur, err := network.Trust(last, sum[:])
	if err != nil {
		return err
	}
	n := cur.Next()
	edit(&n)
	sr, _, err := network.Sign(n, key)
	if err != nil {
		return err
	}
	_, err = c.PushRosters(ctx, relay.RosterPush{Base: cur.Version, Rosters: []network.SignedRoster{sr}})
	return err
}

// relays are those of the network, as the desktop has them.
func (w *world) relays() []network.Relay { return w.desk.net.roster.Relays }

func (w *world) anyRelay() network.Relay {
	rls := w.relays()
	if w.hub2 != nil && w.hub2.hub.srv == nil {
		return rls[0]
	}
	return rls[w.rng.IntN(len(rls))]
}

// addr is an address of its own for phones, that goes to device.
func (w *world) addr(device string, via network.Relay) network.PhoneAddr {
	w.addrs++
	a := network.PhoneAddr{Addr: netip.MustParseAddrPort("10.98.99." + strconv.Itoa(2+w.addrs%40) + ":" + strconv.Itoa(4000+w.addrs)), Device: device, Port: "Web"}
	if via.WireGuard != nil {
		a.Via = [][]byte{via.WireGuard.Key}
	}
	return a
}

// steal is one thing a thief does, and what it is.
func (w *world) steal(th *thief) (string, func(*network.Roster)) {
	dev := th.m.Info.Device
	switch w.rng.IntN(7) {
	case 0:
		return "lets one of its own in", func(r *network.Roster) {
			k, err := netmember.NewKeys()
			pub, priv, err2 := ed25519.GenerateKey(nil)
			if err != nil || err2 != nil {
				return
			}
			d := k.Line(network.RoleAdmin)
			d.Admin = pub
			r.Devices, r.Admins = append(r.Devices, d), append(r.Admins, pub)
			th.mu.Lock()
			th.keys, th.lines = append(th.keys, priv), append(th.lines, d.ID)
			th.mu.Unlock()
		}
	case 1:
		a := w.addr(dev, w.relays()[0])
		return "adds an address to itself", func(r *network.Roster) { r.PhoneAddrs = append(r.PhoneAddrs, a) }
	case 2:
		return "points the addresses at itself", func(r *network.Roster) {
			r.PhoneAddrs = slices.Clone(r.PhoneAddrs)
			for i := range r.PhoneAddrs {
				r.PhoneAddrs[i].Device = dev
			}
			r.PhoneNames = !r.PhoneNames
		}
	case 3:
		for _, n := range []string{"server", "away"} {
			if a := w.good[n]; a != nil && a.net.m != nil && w.rng.IntN(2) == 0 {
				id := a.net.info.Device
				return "takes the " + n + " off", func(r *network.Roster) { r.Drop(id) }
			}
		}
	case 4:
		return "adds settings that nobody knows", func(r *network.Roster) {
			r.Unknown = strange(20)
			r.Devices = slices.Clone(r.Devices)
			for i := range r.Devices {
				if r.Devices[i].ID == dev {
					r.Devices[i].Unknown = strange(20)
				}
			}
		}
	}
	return "turns the names over", func(r *network.Roster) { r.PhoneNames = !r.PhoneNames }
}

// strange is a setting that no kakel knows, n bytes long.
func strange(n int) jsontext.Value {
	return jsontext.Value(`{"strange":"` + strings.Repeat("s", n) + `"}`)
}

// patience is how long to wait: d, in a world where no thief filled a hub.
// Where one did, each kakel reads some hundred versions of 400 KB again for
// each change, 8 ms each, and more where the network went two ways. Here nine
// of them do that on one computer, with one lock between them (netmember's
// hubsMu). It goes on by itself, and takes minutes.
func (w *world) patience(d time.Duration) time.Duration {
	if w.full {
		return 5 * time.Minute
	}
	return d
}

// fills has the thief fill a hub with versions as large as it takes: with
// computers that don't exist, or with a setting that nobody knows.
func (w *world) fills(th *thief) {
	// Nine kakels hold it all beside each other, some 2 GB: what the world
	// before this one used goes first.
	debug.FreeOSMemory()
	rl, key, what := w.anyRelay(), th.keys[0], "a setting that nobody knows"
	grown := func(r *network.Roster) { r.Unknown = strange(400 << 10) }
	if w.rng.IntN(2) == 0 {
		what = "made-up computers"
		var made []network.Device
		for range 800 {
			k, err := netmember.NewKeys()
			if err != nil {
				w.t.Fatal(err)
			}
			made = append(made, k.Line(network.RoleServer))
		}
		grown = func(r *network.Roster) {
			r.Devices = append(slices.Clone(r.Devices), made...)
			r.Unknown = strange(400<<10 - 400*len(made))
		}
	}
	// Its own kakel asks the hub no more, as both have one key and one pace.
	th.a.net.stop()
	w.full = true
	n, size := 0, 0
	err := w.does(func(ctx context.Context) error {
		c := th.m.ClientOf(th.m.Current(rl))
		defer c.Close()
		p, err := c.Rosters(ctx, 0)
		if err != nil {
			return err
		}
		last := p.Rosters[len(p.Rosters)-1]
		sum := sha256.Sum256(last.Data)
		cur, err := network.Trust(last, sum[:])
		if err != nil {
			return err
		}
		for ; size < 34<<20; n++ {
			next := cur.Next()
			if n == 0 {
				grown(&next)
			}
			next.PhoneNames = !next.PhoneNames
			sr, _, err := network.Sign(next, key)
			if err != nil {
				return err
			}
			push := relay.RosterPush{Base: cur.Version, Rosters: []network.SignedRoster{sr}}
			_, err = c.PushRosters(ctx, push)
			for range 100 {
				if ref, ok := errors.AsType[*relay.NetRefusedError](err); !ok || ref.Status != http.StatusTooManyRequests {
					break
				}
				time.Sleep(200 * time.Millisecond)
				_, err = c.PushRosters(ctx, push)
			}
			if err != nil {
				return err
			}
			if cur, err = network.Verify(cur, sr); err != nil {
				return err
			}
			size += len(sr.Data)
		}
		return nil
	})
	w.says("a thief fills a hub with %s, %d versions and %d KiB: %v", what, n, size>>10, err)
}

// acts has a thief do one thing, with one of its keys.
func (w *world) acts(th *thief) {
	what, edit := w.steal(th)
	th.mu.Lock()
	key := th.keys[w.rng.IntN(len(th.keys))]
	th.mu.Unlock()
	rl := w.anyRelay()
	err := w.does(func(ctx context.Context) error { return pushAs(ctx, th.m, rl, key, edit) })
	w.says("a thief %s: %v", what, err)
}

// does runs do beside the kakels, which go on.
func (w *world) does(do func(ctx context.Context) error) error {
	w.t.Helper()
	done := make(chan error, 1)
	go func() { done <- do(w.t.Context()) }()
	var err error
	waitAllFor(w.t, w.patience(30*time.Second), "something done to the network", func() bool {
		select {
		case err = <-done:
			return true
		default:
			return false
		}
	}, w.all()...)
	return err
}

// busy has the thief change the network without a pause, on each of rls, until
// it is stopped.
func (th *thief) busy(t *testing.T, rls []network.Relay) {
	th.stop, th.done = make(chan struct{}), make(chan struct{})
	go func() {
		defer close(th.done)
		for i := 0; ; i++ {
			select {
			case <-th.stop:
				return
			case <-t.Context().Done():
				return
			case <-time.After(5 * time.Millisecond):
			}
			th.mu.Lock()
			key := th.keys[i%len(th.keys)]
			th.mu.Unlock()
			_ = pushAs(t.Context(), th.m, rls[i%len(rls)], key, func(r *network.Roster) { r.PhoneNames = !r.PhoneNames })
		}
	}()
}

func (th *thief) rests() {
	if th.stop != nil {
		close(th.stop)
		<-th.done
		th.stop = nil
	}
}

// helps has the laptop add an address for the phones, or the server's.
func (w *world) helps() {
	lap := w.good["laptop"]
	if lap.net.m == nil {
		return
	}
	a := w.addr(w.good["server"].net.info.Device, w.relays()[0])
	if a.Device == "" {
		a.Device = w.desk.net.info.Device
	}
	m, key, rl := lap.net.m, adminOf(w.t, lap), w.anyRelay()
	err := w.does(func(ctx context.Context) error {
		return pushAs(ctx, m, rl, key, func(r *network.Roster) { r.PhoneAddrs = append(r.PhoneAddrs, a) })
	})
	if err == nil {
		w.made = append(w.made, a.Addr.String())
	}
	w.says("the laptop adds %s: %v", a.Addr, err)
}

// newWorld makes the network that seed says.
func newWorld(t *testing.T, seed uint64) *world {
	t.Helper()
	w := &world{t: t, seed: seed, rng: rand.New(rand.NewPCG(seed, 7)), good: map[string]*app{}, log: logInto(t)}
	kind := []string{"one hub", "two hubs", "a relay"}[seed%3]
	thieves := int(seed/3) % 3
	w.says("%s, %d thieves", kind, thieves)
	made := false
	defer func() {
		if !made {
			t.Logf("seed %d isn't made:\n  %s\n%s\n%s", seed, strings.Join(w.story, "\n  "), w.holds(), w.log.String())
		}
	}()
	in := func(a *app, l netLaptop, role network.Role, others ...*app) {
		t.Helper()
		if err := w.letsIn(a, l, role, others); err != nil {
			t.Fatal(err)
		}
		waitAll(t, "the approval", func() bool { return a.st.Network.In }, append(others, a)...)
		// No user lets the next one in within the same second, and a hub has a
		// kakel that asks that much wait.
		forAWhile(t, 700*time.Millisecond, append(others, a)...)
	}
	var l netLaptop
	var lap *app
	if kind == "a relay" {
		l = startNetLaptop(t)
		w.desk, w.behind, w.code = netApp(t), l.m, l.code.String()
		lap = netApp(t)
		in(w.desk, l, network.RoleAdmin)
		l.joined(t, lap, network.RoleAdmin, w.desk)
		l = netLaptop{of: w.desk, m: w.desk.net.m, admin: adminOf(t, w.desk)}
	} else {
		w.desk, lap, _ = hubAndLaptop(t)
		w.code = w.desk.st.Network.Code
		l = netLaptop{of: w.desk, m: w.desk.net.m, admin: adminOf(t, w.desk)}
	}
	w.good["laptop"] = lap
	srv := netApp(t)
	dir := testhome.Dir(t)
	srv.serving.hostKey, srv.serving.allowed = filepath.Join(dir, "host_key"), filepath.Join(dir, "authorized_keys")
	srv.out = &bytes.Buffer{}
	t.Cleanup(func() { _ = srv.stopServing() })
	in(srv, l, network.RoleServer, w.all()...)
	if err := srv.serveNetworkOnly(); err != nil {
		t.Fatal(err)
	}
	w.good["server"] = srv
	away := netApp(t)
	in(away, l, network.RoleServer, w.all()...)
	w.good["away"] = away
	if kind == "two hubs" {
		s, out := serveHubApp(t)
		w.good["hub2"], w.hub2 = s, s
		w.desk.handle(NetworkRelayAdd{Relay: hubLineIn.FindString(out.String())})
		waitAll(t, "the hub's question", func() bool { return len(w.desk.st.Asks) > 0 }, w.all()...)
		answerHubLine(t, w.desk, s, out, true)
		waitAll(t, "the second hub", func() bool {
			return s.net.m != nil && s.net.info.Joining == nil && len(w.desk.net.roster.Relays) == 2 && w.desk.net.busy == ""
		}, w.all()...)
	}
	for i := range max(thieves, 1) {
		a := netApp(t)
		t.Cleanup(a.hubClose)
		in(a, l, network.RoleAdmin, w.all()...)
		th := &thief{a: a, m: a.net.m, keys: []ed25519.PrivateKey{adminOf(t, a)}}
		w.thieves = append(w.thieves, th)
		if i >= thieves {
			// An old laptop that is sold: it does nothing.
			th.keys = nil
		}
	}
	// A sync that a hub doesn't answer has it rest up to half a minute before
	// it is asked again.
	waitAllFor(t, 90*time.Second, "everybody", func() bool { return sameAll(w.all()...) && len(w.desk.net.names) >= len(w.all()) }, w.all()...)
	made = true
	return w
}

// meanwhile plays n things that happen to the network.
func (w *world) meanwhile(n int) {
	for range n {
		th := w.thieves[w.rng.IntN(len(w.thieves))]
		if len(th.keys) == 0 || w.rng.IntN(3) == 0 {
			w.helps()
			continue
		}
		w.acts(th)
	}
}

// joins has a new laptop join by the good laptop's invite.
func (w *world) joins() {
	lap := w.good["laptop"]
	late := netApp(w.t)
	w.t.Cleanup(late.hubClose)
	others := w.all()
	w.good["late"] = late
	if err := w.letsIn(late, netLaptop{of: lap, m: lap.net.m, admin: adminOf(w.t, lap)}, network.RoleAdmin, others); err != nil {
		if w.hub2 == nil && !w.full {
			w.t.Fatal(err)
		}
		// The hub is full, or the thieves have the hubs hold two ways just
		// then, and it asked the other one.
		w.says("a new laptop can't join now: %v", err)
		delete(w.good, "late")
		return
	}
	w.says("a new laptop joins while the list is read")
}

// letsIn has a join by an invite of l's.
func (w *world) letsIn(a *app, l netLaptop, role network.Role, others []*app) error {
	t := w.t
	t.Helper()
	// A hub that was asked much says to wait a moment, as it does in a world
	// that is played this fast, and a user tries again.
	again := func(what string, do func(ctx context.Context) error) error {
		t.Helper()
		var err error
		for range 40 {
			if err = w.does(do); err == nil {
				return nil
			}
			forAWhile(t, 500*time.Millisecond, others...)
		}
		return fmt.Errorf("%s: %w", what, err)
	}
	var inv netmember.Invited
	if err := again("the invite", func(ctx context.Context) error {
		return l.turn(ctx, func(ctx context.Context) (err error) {
			inv, err = l.m.Invite(ctx, role, time.Now())
			return err
		})
	}); err != nil {
		return err
	}
	a.handle(NetworkJoin{Invite: inv.Link})
	if role == network.RoleAdmin {
		answer(t, a, "No secrets yet", true)
	}
	start := time.Now()
	waitAllFor(t, w.patience(30*time.Second), "the join", func() bool {
		return a.st.Network.Joining || a.st.Network.Problem != "" && time.Since(start) > 5*time.Second
	}, append(others, a)...)
	if !a.st.Network.Joining {
		return errors.New(a.st.Network.Problem)
	}
	var e network.Enrolment
	if err := again("the enrolment", func(ctx context.Context) error {
		got, ok, err := l.enrolment(ctx, inv.Invite.ID())
		if err == nil && !ok {
			err = errors.New("no enrolment yet")
		}
		e = got
		return err
	}); err != nil {
		return err
	}
	return again("the approval", func(ctx context.Context) error { return l.approve(ctx, e) })
}

// honest are the devices that are the user's own.
func (w *world) honest() map[string]string {
	out := map[string]string{w.desk.net.info.Device: "desk"}
	for n, a := range w.good {
		if a.net.m != nil {
			out[a.net.info.Device] = n
		}
	}
	if w.behind != nil {
		out[w.behind.Info.Device] = "behind"
	}
	return out
}

// signed is what the sheet signed: the rows kept.
type signed struct{ kept, off []netmember.SheetRow }

// sheet removes th with the sheet. during plays what happens while the list is
// read. all unticks every row that isn't the user's, or only th's.
func (w *world) sheet(th *thief, all bool, during func()) signed {
	t := w.t
	t.Helper()
	honest := w.honest()
	if w.ids == nil {
		w.ids = map[string]string{}
	}
	for id, n := range honest {
		w.ids[n] = id
	}
	dev := th.m.Info.Device
	d, in := w.desk.net.roster.Device(dev)
	if !in {
		// A thief took another one's computer off, or its own: the question is
		// about a line that isn't there.
		d = network.Device{ID: dev}
	}
	rm := &removal{m: w.desk.net.m, d: d, name: w.desk.netKakelName(d), opened: w.desk.net.roster}
	w.desk.removalAsk(rm)
	w.desk.removalSheet(rm, "Why.")
	waitAllFor(t, w.patience(30*time.Second), "the list to sign", func() bool {
		q := removing(w.desk)
		return q.Later.Open && !q.Later.Wait && q.Busy == ""
	}, w.all()...)
	q := sheetListed(t, w.desk, w.all()...)
	during()
	var off, on []string
	for _, r := range rm.look.Rows {
		switch {
		case r.Kind == netmember.SheetKakel && r.In && honest[r.ID] == "" && all:
			off = append(off, r.ID)
		case r.Kind == netmember.SheetKakel && !r.In && honest[r.ID] != "" && !r.Invite:
			on = append(on, r.ID)
			w.says("the user puts the %s back", honest[r.ID])
		case r.Kind == netmember.SheetAddr && r.In && w.rng.IntN(4) == 0:
			off = append(off, r.ID)
		}
	}
	for _, r := range q.part().Rows {
		// An address, or a key, goes with its computer.
		if r.With != "" && (r.With == dev || slices.Contains(off, r.With)) {
			off = append(off, r.ID)
		}
	}
	yes, tries := asIs(q, w.code, off, on), 0
	w.desk.handle(yes)
	// A hub that is off is waited for three times: to read it, to give it what
	// is signed, and to ask what it holds.
	waitAllFor(t, w.patience(90*time.Second), "the sheet to be used", func() bool {
		if q := removing(w.desk); strings.HasPrefix(q.Problem, "Couldn't reach the hub") && tries < 2 {
			// All the computers of this test call from one address, and a hub
			// leaves some unanswered for a few seconds when more than 12 calls
			// from one are under way. Its user tries again.
			tries++
			w.says("no hub answers the sheet in time, and the user tries again")
			w.desk.handle(yes)
		} else if q.Problem != "" {
			t.Fatalf("seed %d: the sheet says %q\n%s", w.seed, q.Problem, strings.Join(w.story, "\n"))
		}
		_, in := w.desk.net.roster.Device(dev)
		return !in && w.desk.net.busy == "" && removing(w.desk).ID == 0
	}, w.all()...)
	w.code = w.desk.st.Network.Code
	var out signed
	for _, r := range rm.look.Rows {
		switch {
		case r.Keep && !(r.Invite && !r.In):
			out.kept = append(out.kept, r)
		case r.In:
			out.off = append(out.off, r)
		}
	}
	return out
}

// says what is wrong with what the sheet signed: it is the rows kept, and no
// more.
func (s signed) differs(r *network.Roster, left []string) string {
	devs, addrs, phones, hubs, names := 0, 0, 0, 0, false
	for _, w := range s.kept {
		ok := true
		switch w.Kind {
		case netmember.SheetKakel:
			if _, ok = r.Device(w.ID); !ok && slices.Contains(left, w.ID) {
				continue
			}
			devs++
		case netmember.SheetPhone:
			_, ok = r.Phone(w.ID)
			phones++
		case netmember.SheetHub:
			ok = r.RelayByPin(w.Hub.Pin) != nil
			hubs++
		case netmember.SheetAddr:
			if _, stays := r.Device(w.Addr.Device); stays || w.Of == "" {
				addrs++
				ok = slices.ContainsFunc(r.PhoneAddrs, func(a network.PhoneAddr) bool {
					return a.Addr == w.Addr.Addr && a.Device == w.Addr.Device && a.Port == w.Addr.Port
				})
			}
		case netmember.SheetNames:
			names = true
		}
		if !ok {
			return fmt.Sprintf("it lacks the row %s", w.ID)
		}
	}
	if devs != len(r.Devices) || addrs != len(r.PhoneAddrs) || phones != len(r.Phones) || hubs != len(r.Relays) || names != r.PhoneNames {
		return fmt.Sprintf("it has %d computers, %d addresses, %d phones, %d hubs and names %v, and the list had %d, %d, %d, %d, %v",
			len(r.Devices), len(r.PhoneAddrs), len(r.Phones), len(r.Relays), r.PhoneNames, devs, addrs, phones, hubs, names)
	}
	return ""
}

// play is one world from its making to its end.
func play(t *testing.T, seed uint64) {
	w := newWorld(t, seed)
	defer func() {
		for _, th := range w.thieves {
			th.rests()
		}
		t.Logf("seed %d:\n  %s", seed, strings.Join(w.story, "\n  "))
		if t.Failed() {
			t.Logf("%s\n%s", w.holds(), w.log.String())
		}
	}()
	was := w.desk.net.roster
	isAway, hubOff := w.rng.IntN(2) == 0, w.hub2 != nil && w.rng.IntN(2) == 0
	if isAway {
		w.says("one goes away")
		w.good["away"].net.stop()
	}
	if hubOff {
		w.says("the second hub stops")
		w.hub2.hubClose()
	}
	w.meanwhile(w.rng.IntN(4))
	if th := w.thieves[0]; len(th.keys) > 0 && w.rng.IntN(4) == 0 && os.Getenv("KAKEL_SHEET_SEEDS") != "" {
		w.fills(th)
	}
	twice := w.rng.IntN(3) == 0
	var last signed
	use := func(th *thief, all bool) {
		joins := w.good["late"] == nil && w.rng.IntN(2) == 0
		last = w.sheet(th, all, func() {
			w.meanwhile(w.rng.IntN(4))
			if joins && w.good["laptop"].net.m != nil {
				w.joins()
			}
			for _, th := range w.thieves {
				if len(th.keys) > 0 && th.stop == nil && w.rng.IntN(2) == 0 {
					w.says("a thief changes the network without a pause")
					th.busy(t, w.relays())
				}
			}
		})
		w.says("the sheet is used")
	}
	use(w.thieves[0], !twice)
	if hubOff {
		w.says("the second hub is on again")
		if err := w.hub2.hubOpen(); err != nil {
			t.Fatal(err)
		}
	}
	if isAway {
		w.says("the one away is back")
		w.good["away"] = wokenUp(t, w.good["away"])
	}
	if twice {
		// Whoever the user didn't see the first time.
		of := w.thieves[len(w.thieves)-1]
		if _, in := w.desk.net.roster.Device(of.m.Info.Device); in {
			use(of, true)
		} else {
			for _, d := range w.desk.net.roster.Devices {
				if w.honest()[d.ID] == "" {
					use(&thief{m: &netmember.Member{Info: netmember.Info{Device: d.ID}}}, true)
					break
				}
			}
		}
	}
	w.ends(was, last)
}

// cutOff reports whether a computer that holds r can't follow any more: a thief
// filled the hubs, and none of them has the version after r. It needs another
// computer that has it, or a new invite.
func (w *world) cutOff(r *network.Roster) bool {
	if !w.full || r.Version >= w.desk.net.roster.Version {
		return false
	}
	cut := true
	err := w.does(func(ctx context.Context) error {
		for _, rl := range w.desk.net.roster.Relays {
			c := w.desk.net.m.ClientOf(rl)
			p, err := c.Rosters(ctx, 0)
			c.Close()
			if err != nil {
				return err
			}
			if v, err := p.Rosters[0].Version(); err != nil || v <= r.Version+1 {
				cut = false
			}
		}
		return nil
	})
	return cut && err == nil
}

// ends asks everybody what they hold, once the ordinary syncs had their time.
func (w *world) ends(was *network.Roster, last signed) {
	t := w.t
	t.Helper()
	fails := func(format string, args ...any) {
		t.Helper()
		t.Errorf("seed %d: "+format, append([]any{w.seed}, args...)...)
	}
	settled := func() bool {
		for _, a := range w.good {
			if a.net.leaving {
				// Its user is told once its copy is removed.
				return false
			}
			if a.net.m != nil && a.st.Network.Joining {
				if _, in := w.desk.net.roster.Device(a.net.info.Device); !in {
					// Removed before it was in: its join ends, and its user is told.
					return false
				}
			}
			if a.net.m == nil || a.st.Network.Joining || w.cutOff(a.net.roster) {
				continue
			}
			if !sameRoster(w.desk, a) || a.net.split != nil {
				return false
			}
		}
		return w.desk.net.split == nil
	}
	start := time.Now()
	for !settled() && time.Since(start) < w.patience(90*time.Second) {
		forAWhile(t, 200*time.Millisecond, w.all()...)
	}
	w.says("settled after %v", time.Since(start).Round(time.Second))
	for _, th := range w.thieves {
		th.rests()
	}
	top := w.desk.net.roster
	if w.behind != nil {
		if r, err := w.behind.Roster(); err == nil && w.cutOff(r) {
			w.says("the one that was behind can't follow")
		} else if err := w.does(func(ctx context.Context) error { return w.behind.SyncAll(ctx) }); err != nil {
			fails("the one that was behind syncs: %v", err)
		} else if r, err := w.behind.Roster(); err != nil || !bytes.Equal(r.Hash(), top.Hash()) {
			fails("the one that was behind holds another version: %v", err)
		}
	}
	// What the sheet signed is the list, and what came after it is the user's.
	held, err := w.desk.net.m.Store.Rosters(0)
	if err != nil {
		t.Fatal(err)
	}
	var rs []*network.Roster
	by := -1
	for i, sr := range held {
		sum := sha256.Sum256(sr.Data)
		r, err := network.Trust(sr, sum[:])
		if err != nil {
			t.Fatal(err)
		}
		if rs = append(rs, r); i > 0 && rs[i-1].IsRecoveryKey(sr.Signer) {
			by = i
		}
	}
	if by < 0 {
		t.Fatalf("seed %d: no version that the sheet signed is held", w.seed)
	}
	// One that a thief took off while the list was read, and that heard so, has
	// to be invited again: the user is told.
	var left []string
	for n, a := range w.good {
		if a.net.m == nil && strings.Contains(w.log.String(), "was removed by somebody else, and heard of it") {
			left = append(left, w.ids[n])
		}
	}
	if s := last.differs(rs[by], left); s != "" {
		fails("what the sheet signed isn't the list that was shown: %s", s)
	}
	if _, strange := rs[by].WithoutUnknown(); len(strange) > 0 {
		fails("the sheet signed settings that nobody could be shown: %v", strange)
	}
	mine := w.honest()
	for i := by + 1; i < len(held); i++ {
		if d := slices.IndexFunc(rs[i-1].Devices, func(d network.Device) bool { return bytes.Equal(d.Admin, held[i].Signer) }); d < 0 || mine[rs[i-1].Devices[d].ID] == "" {
			fails("version %d, after the sheet's, is signed by somebody else", rs[i].Version)
		}
	}
	for _, d := range top.Devices {
		if mine[d.ID] != "" {
			continue
		}
		if a := w.good[w.ids[d.ID]]; a != nil && a.net.m == nil && w.hub2 != nil {
			// A thief took it off at one hub, which told it, and was given the
			// network's versions back before the sheet's user asked it. It is
			// told to join again, and its old line stays until then.
			w.says("the %s dropped its keys, and is listed still", w.ids[d.ID])
			continue
		}
		fails("%s is in the network, and is nobody's", network.IDPrefix(d.ID))
	}
	if k := top.LooseKeys(); len(k) > 0 {
		fails("%d admin keys belong to nobody", len(k))
	}
	var dropped *app
	for n, a := range w.good {
		if a.net.m == nil {
			w.says("the %s was dropped, and knows", n)
			if len(w.notices(a, "was removed from")) == 0 {
				fails("the %s left the network, and its user isn't told", n)
			}
			dropped = a
			continue
		}
		if _, in := top.Device(a.net.info.Device); a.st.Network.Joining && !in {
			// The sheet was used before it was in, and its join ends: its user is
			// told that it was removed.
			fails("the %s waits to be let in, and isn't in the network", n)
			continue
		}
		if w.cutOff(a.net.roster) {
			w.says("the %s was away and can't follow", n)
			continue
		}
		if !sameRoster(w.desk, a) {
			_, in := top.Device(a.net.info.Device)
			fails("the %s holds version %d, and the desktop %d; it is in the desktop's: %v; it says %q", n, a.net.roster.Version, top.Version, in, a.st.Network.Sync)
		}
		if a.net.split != nil {
			fails("the %s says the network went two ways", n)
		}
		for _, d := range last.off {
			if d.Kind != netmember.SheetKakel {
				continue
			}
			// Windows, shells and the agent all ask this.
			key, err := ssh.NewPublicKey(d.Device.DeviceKey)
			if err != nil {
				t.Fatal(err)
			}
			if _, ok := a.netAllowed().Who(key); ok {
				fails("the %s lets one in that was removed", n)
			}
		}
	}
	if w.desk.net.split != nil {
		fails("the desktop says the network went two ways")
	}
	if w.hub2 == nil && strings.Contains(w.log.String(), "went two ways") {
		fails("somebody was told that the network went two ways, and it has one hub")
	}
	// Nobody removed gets anything from a hub, whatever key it tries.
	for _, th := range w.thieves {
		for _, rl := range top.Relays {
			asks := func() error {
				return w.does(func(ctx context.Context) error {
					c := th.m.ClientOf(th.m.Current(rl))
					defer c.Close()
					_, err := c.Rosters(ctx, 0)
					return err
				})
			}
			err, since := asks(), time.Now()
			for w.full && err == nil && time.Since(since) < w.patience(0) {
				// One that was off is given all of a filled one's versions.
				forAWhile(t, time.Second, w.all()...)
				err = asks()
			}
			if err == nil {
				fails("a hub still answers a computer that was removed")
			}
		}
	}
	// All that was done is told, or said to be undone.
	// Who never said what it is called is told of once its name was waited for.
	w.desk.saysWaiting()
	logged := w.log.String()
	for _, at := range w.made {
		if !slices.ContainsFunc(top.PhoneAddrs, func(a network.PhoneAddr) bool { return a.Addr.String() == at }) && !strings.Contains(logged, at) {
			fails("the address %s that the laptop added is gone, and nobody says so", at)
		}
	}
	for _, n := range w.desk.net.m.News(was, nil) {
		if title, _ := w.desk.newsWords(n); n.By != w.desk.net.info.Device && !n.Follows && !n.Here {
			_, rest, _ := strings.Cut(title, " ")
			// Of two with one name, one is told of by its key while it is in,
			// and by its ID once it is out.
			in := title
			if len(n.Device.DeviceKey) > 0 {
				in = strings.Replace(title, "("+netmember.Nameless(n.Device.ID)+")", "(key "+startOfKey(n.Device)+")", 1)
			}
			if !strings.Contains(logged, title) && !strings.Contains(logged, rest) && !strings.Contains(logged, in) {
				fails("nobody is told: %q", title)
			}
		}
	}
	if dropped != nil && !t.Failed() {
		w.comesBack(dropped)
	}
}

// notices are those of a that say s, in the log too, as only the last are kept.
func (w *world) notices(a *app, s string) (out []Notice) {
	for _, n := range a.st.Notices {
		if strings.Contains(n.Title, s) {
			out = append(out, n)
		}
	}
	return out
}

// comesBack has a, which was dropped, join again.
func (w *world) comesBack(a *app) {
	w.says("a dropped one joins again")
	if err := w.letsIn(a, netLaptop{of: w.desk, m: w.desk.net.m, admin: adminOf(w.t, w.desk)}, network.RoleServer, w.all()); err != nil {
		w.t.Fatal(err)
	}
	waitAllFor(w.t, w.patience(30*time.Second), "the dropped one back in", func() bool { return a.st.Network.In && sameRoster(a, w.desk) }, w.all()...)
}

// Whatever happens while the recovery sheet is used, every good computer ends
// with what its user was shown and ticked, and the others are out.
func TestTheSheetHoldsForEverybody(t *testing.T) {
	from, to := uint64(1), uint64(5)
	if s := os.Getenv("KAKEL_SHEET_SEEDS"); s != "" {
		a, b, ranged := strings.Cut(s, "-")
		n, err := strconv.ParseUint(a, 10, 64)
		if to = n + 1; err != nil {
			t.Fatal(err)
		}
		if from = 0; ranged {
			from = n
			if to, err = strconv.ParseUint(b, 10, 64); err != nil {
				t.Fatal(err)
			}
			to++
		}
	}
	for seed := from; seed < to; seed++ {
		t.Run(strconv.FormatUint(seed, 10), func(t *testing.T) { play(t, seed) })
	}
}
