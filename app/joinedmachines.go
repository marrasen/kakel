package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"maps"
	"net"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/marrasen/gunim/widget/dock"
	"golang.org/x/crypto/ssh"

	"github.com/marrasen/kakel/guestlook"
	"github.com/marrasen/kakel/guestview"
	"github.com/marrasen/kakel/machines"
	"github.com/marrasen/kakel/relay"
	"github.com/marrasen/kakel/remote"
	"github.com/marrasen/kakel/screen"
	"github.com/marrasen/kakel/serve"
	"github.com/marrasen/kakel/settings"
)

// Saved shares joined from Connect to Another kakel: by the share's code,
// a one-time link, or this kakel's own key. They are reached as another
// kakel is, by serve, and the other kakel says the connection is to one
// of its shares rather than its remote access. Such a connection stands
// in the Machines pane under Shared with you, on the same card a window
// link's share has: what this kakel may do, the host's panes, the switch
// to leave, Arrange like and Follow. Its panes are the machine's, opened
// as any pane of another kakel is. Remote access, reached with this
// kakel's key, stays a machine under Connected.

// machineShare is a share joined as a machine.
type machineShare struct {
	id machines.ID
	// key tells it from the other shares joined, and lasts from one run
	// to the next for a layout to name it by: the saved machine's id, or
	// the address typed.
	key string
	// share is the host's name for it, "" before the host has said.
	share string
	// again is how it is reached again.
	again ConnectWindow
	// since is when it was let in, and ended when it ended; title and why
	// say how.
	since, ended time.Time
	title, why   string
	// follows says its panes here follow the host, and told is the
	// host's pane this kakel last said it is in.
	follows bool
	told    string
	// seen is what the host said last, to tell what changed, and
	// seenOnce says it has said anything on this connection.
	seen     machineSeen
	seenOnce bool
	// first says the pane the host is in opens here once let in, in
	// window firstWin.
	first    bool
	firstWin int
	// waits is what waits for it to be in, or over: a layout's panes.
	waits []*func()
	// back is the key this kakel handed the host to come back to its
	// seat with (serve.Window.Keep), and link the one-time link it came
	// in by, nil for its code or a key: a link lets in once, and checks
	// the host's key itself.
	back ssh.Signer
	link *serve.LinkSecret
	// lost says its connection was lost, at lostAt, rather than ended
	// on purpose: the host keeps this kakel's seat for a while.
	lost   bool
	lostAt time.Time
	// was is the host's panes, by ID, the panes here showed as the
	// connection ended, in the host's run wasRun: joined again, they
	// show them again.
	was    map[string]string
	wasRun string
	// say sends what this kakel tells the host, in order, over the
	// connection it is for: see sayTo.
	say *sayQueue
	// folder is the host's folders the share gives, once a Files pane
	// opened them, and folderPanes the Files panes showing them.
	// folderOver is the connection their channel was asked over, and
	// folderStop calls the asking off. lookOnly is what the panes were
	// last told: to show the folders as read only.
	folder      *guestview.SharedFolder
	folderPanes map[string]bool
	folderOver  *serve.Window
	folderStop  context.CancelFunc
	lookOnly    bool
	// folderTried is the folders the host gave, as foldersSeen says
	// them, as the channel was last asked for, and folderFailed says it
	// could not be had.
	folderTried  string
	folderFailed bool
}

// sayTo is the queue for what this kakel tells the host of ms over s. A
// new connection has a queue of its own: what was said over the last one
// runs on there, or fails with it, and never holds up what is said now,
// as over a half-open link it would.
func (ms *machineShare) sayTo(s *serve.Window) *sayQueue {
	if ms.say == nil || ms.say.over != s {
		ms.say = &sayQueue{over: s}
	}
	return ms.say
}

// sayQueue runs what is told to it in order, one at a time, off the
// program's goroutine: Follow and In reach the host as they were said.
type sayQueue struct {
	// over is the connection it says things over.
	over *serve.Window
	mu   sync.Mutex
	todo []func()
	busy bool
}

// send runs f once all sent before it have run.
func (q *sayQueue) send(f func()) {
	q.mu.Lock()
	q.todo = append(q.todo, f)
	if q.busy {
		q.mu.Unlock()
		return
	}
	q.busy = true
	q.mu.Unlock()
	go func() {
		for {
			q.mu.Lock()
			if len(q.todo) == 0 {
				q.busy = false
				q.mu.Unlock()
				return
			}
			f := q.todo[0]
			q.todo = q.todo[1:]
			q.mu.Unlock()
			f()
		}
	}()
}

// machineSeen is what a share's host said last.
type machineSeen struct {
	hostIn             string
	watchOnly, waiting bool
	sizeBy             serve.SizeBy
	open               int
	whole              bool
	// folders is the folders the share gives, as foldersSeen says them.
	folders string
}

// foldersSeen says folders in a few words, to tell a change by.
func foldersSeen(folders []serve.SharedFolder) string {
	var b strings.Builder
	for _, f := range folders {
		b.WriteString(strconv.Quote(f.Name))
		b.WriteString(strconv.Itoa(int(f.May)))
	}
	return b.String()
}

// machineSharePrefix starts the key of a share joined as a machine. No
// relay's host has an @ in it, so no window link's share has it.
const machineSharePrefix = "kakel@"

// isMachineShareKey reports whether key is a share joined as a machine.
func isMachineShareKey(key string) bool { return strings.HasPrefix(key, machineSharePrefix) }

// machineShareKey is the key of the share joined as machine id, reached
// at addr.
func (a *app) machineShareKey(id machines.ID, addr string) string {
	if _, saved := a.machines.Saved(id); saved {
		return machineSharePrefix + "saved/" + string(id)
	}
	return machineSharePrefix + addr
}

// machineShareOf is the share joined as a machine with key, nil for none.
func (a *app) machineShareOf(key string) *machineShare {
	if !isMachineShareKey(key) {
		return nil
	}
	for _, ms := range a.mshares {
		if ms.key == key {
			return ms
		}
	}
	return nil
}

// machineShareHost is who shares ms: what the machine is called here.
func (a *app) machineShareHost(ms *machineShare) string {
	return oneLine(a.machines.Name(ms.id))
}

// keepMachineShare makes machine id a share joined, reached again as
// again says. share is the host's name for it, "" while it has not said.
func (a *app) keepMachineShare(id machines.ID, share string, again ConnectWindow) *machineShare {
	ms := a.mshares[id]
	if ms == nil {
		ms = &machineShare{id: id, key: a.machineShareKey(id, again.Addr)}
		if a.mshares == nil {
			a.mshares = map[machines.ID]*machineShare{}
		}
		a.mshares[id] = ms
		a.mshareOrder = append(a.mshareOrder, id)
	}
	if share != "" {
		ms.share = share
	}
	again.ID, again.ViaSet = id, true
	ms.again = again
	return ms
}

// machineShareDialing says a share joined as a machine is being reached
// again: how it ended last is said no more.
func (a *app) machineShareDialing(id machines.ID) {
	if ms := a.mshares[id]; ms != nil {
		ms.title, ms.why, ms.ended = "", "", time.Time{}
	}
}

// machineShareMissed says machine id, a share joined, could not be
// reached, and why.
func (a *app) machineShareMissed(id machines.ID, err error) {
	ms := a.mshares[id]
	if ms == nil {
		return
	}
	ms.ended, ms.first = time.Now(), false
	defer a.runMachineShareWaits(ms)
	switch {
	case ms.title != "":
		// Said already, as by Leave while it was joining.
	case errors.Is(err, errDeclined), errors.Is(err, context.Canceled):
		ms.title, ms.why = "Cancelled", ""
	default:
		ms.title, ms.why = "Couldn't join", serve.Plain(err.Error())
		log.Printf("couldn't join the share of the kakel %s: %s", a.machineShareHost(ms), oneLine(ms.why))
	}
}

// machineShareIn takes machine id, just connected, as the share the host
// says it is: its card goes under Shared with you, and where open says,
// the pane the host is in opens here, in window win, once let in.
func (a *app) machineShareIn(id machines.ID, share string, again ConnectWindow, open bool, win int, back ssh.Signer, link *serve.LinkSecret) {
	ms := a.keepMachineShare(id, share, again)
	ms.since, ms.ended, ms.title, ms.why = time.Now(), time.Time{}, "", ""
	ms.follows, ms.told, ms.seen, ms.seenOnce, ms.lost = false, "", machineSeen{}, false, false
	ms.first, ms.firstWin = open, win
	if back != nil {
		ms.back = back
	}
	// Come in by its own keys, it is no longer a link's.
	ms.link = link
	log.Printf("joined the share %q of the kakel %s", share, oneLine(a.machines.Name(id)))
	a.machineShareMoved(id, a.machines.Get(id).Window)
}

// machineShareStands is how far the share joined as machine id has come.
func (a *app) machineShareStands(id machines.ID) JoinedStands {
	m := a.machines.Get(id)
	switch {
	case m.Dialing != nil:
		return JoinedJoining
	case m.Window != nil && m.Window.Serve.Waiting():
		return JoinedWaiting
	case m.Window != nil:
		return JoinedIn
	}
	return JoinedOver
}

// machineShareMoved notes what the host of the share joined as machine
// id, connected by w, says now, and reports whether it changed: once let
// in, the first pane opens and what waits for it runs, and the pane the
// host is in comes to the front where its panes follow the host.
func (a *app) machineShareMoved(id machines.ID, w *machines.Window) bool {
	ms := a.mshares[id]
	if ms == nil || w == nil || a.machines.Get(id).Window != w {
		return false
	}
	now := machineSeen{hostIn: w.Serve.HostIn(), watchOnly: w.Serve.WatchOnly(), waiting: w.Serve.Waiting(),
		sizeBy: w.Serve.SizeBy(), open: len(w.Serve.Opens()), whole: w.Serve.Whole(),
		folders: foldersSeen(w.Serve.Shared())}
	was, seen := ms.seen, ms.seenOnce
	changed := now != was || !seen
	ms.seen, ms.seenOnce = now, true
	a.tendMachineFolder(ms)
	if now.waiting {
		return changed
	}
	// The first pane, and what waits for the share to be in, are tried
	// on every look until done: the host's list may come later than
	// what else it says.
	a.openFirstMachineShared(ms)
	a.runMachineShareWaits(ms)
	if changed && ms.follows && now.hostIn != was.hostIn {
		a.followMachineHost(ms)
	}
	return changed
}

// machineShareGone notes that the connection to the share joined as
// machine id, w, ended, and says how.
func (a *app) machineShareGone(id machines.ID, w *machines.Window) {
	ms := a.mshares[id]
	if ms == nil {
		return
	}
	ms.ended, ms.follows, ms.told, ms.first = time.Now(), false, "", false
	// Its folders' Files panes fail until it is in again, those that
	// wait for them now too.
	a.letGoMachineFolder(ms)
	if ms.folder != nil {
		ms.folder.Fail(fmt.Errorf("not connected to %s's share now", a.machineShareHost(ms)))
	}
	// Joined again, what was open here shows the same panes again.
	ms.was, ms.wasRun = maps.Clone(w.Bound), w.Serve.Run()
	defer a.runMachineShareWaits(ms)
	if ms.title != "" {
		// Said already, as by Leave.
		return
	}
	host := a.machineShareHost(ms)
	switch going := w.Serve.Going(); going {
	case "":
		ms.title = "Connection lost"
		if w.Leaving {
			ms.title = "Disconnected"
		} else {
			// The host keeps the seat a while: Leave tells it later.
			ms.lost, ms.lostAt = true, time.Now()
		}
	case serve.GoingStopped:
		ms.title = "Sharing stopped"
	case serve.GoingKicked:
		ms.title = host + " disconnected you"
	case serve.GoingRefused:
		ms.title = host + " refused you"
	case serve.GoingUnanswered:
		ms.title = host + " did not answer"
	case serve.GoingLeft:
		ms.title = "You left"
	default:
		ms.title = "Ended"
		ms.why = goingSaid(going)
	}
}

// machineSharesState is the shares joined as machines, for the Machines
// pane.
func (a *app) machineSharesState() []JoinedShare {
	var out []JoinedShare
	for _, id := range a.mshareOrder {
		ms := a.mshares[id]
		if ms == nil {
			continue
		}
		s := JoinedShare{
			Key: ms.key, Host: a.machineShareHost(ms), Machine: id, Stands: a.machineShareStands(id),
			Follows: ms.follows, Since: ms.since, Ended: ms.ended, Retry: true,
		}
		if l, err := relay.ParseLink(ms.again.Addr); err == nil {
			s.Relay = l.Relay.Host()
		} else {
			s.Relay, s.Direct = ms.again.Addr, true
		}
		if s.Stands == JoinedOver {
			s.Title, s.Why = ms.title, ms.why
			if s.Title == "" {
				s.Title = "Ended"
			}
		}
		if w := a.machines.Get(id).Window; w != nil {
			s.CanType = !w.Serve.WatchOnly()
			s.HostSizes = w.Serve.SizeBy() != serve.SizeByClient
			s.Whole = w.Serve.Whole()
			if folders := a.machineFolders(ms); len(folders) > 0 {
				s.Files, s.Folder = foldersMay(folders), foldersName(folders)
			}
			in := w.Serve.HostIn()
			for _, o := range w.Seen {
				if !o.HasScreen() {
					continue
				}
				here := w.Bound[o.ID]
				if !a.has(here) {
					here = ""
				}
				s.Panes = append(s.Panes, JoinedPane{ID: o.ID, Title: o.Label, Ended: o.Ended, Here: here, HostIn: o.ID == in})
			}
		}
		out = append(out, s)
	}
	return out
}

// sharedOpen is the host's pane hostID of the share joined as ms, a
// terminal it shows, and false for none.
func (a *app) sharedOpen(ms *machineShare, hostID string) (serve.Open, bool) {
	w := a.machines.Get(ms.id).Window
	if w == nil || hostID == "" {
		return serve.Open{}, false
	}
	i := slices.IndexFunc(w.Seen, func(o serve.Open) bool { return o.ID == hostID && o.HasScreen() })
	if i < 0 {
		return serve.Open{}, false
	}
	return w.Seen[i], true
}

// machineHostOf is the host's pane that pane id here shows, of the share
// joined as ms, "" for none.
func (a *app) machineHostOf(ms *machineShare, id string) string {
	w := a.machines.Get(ms.id).Window
	if w == nil || id == "" {
		return ""
	}
	for host, here := range w.Bound {
		if here == id {
			return host
		}
	}
	return ""
}

// machineShareHere is every pane here showing one of ms's, in the order
// they stand in the panes.
func (a *app) machineShareHere(ms *machineShare) []string {
	var out []string
	for _, p := range a.st.Panes {
		if a.machineHostOf(ms, p.ID) != "" {
			out = append(out, p.ID)
		}
	}
	return out
}

// openMachineShared opens the host's pane hostID of the share ms here,
// where at says, or goes to the pane showing it.
func (a *app) openMachineShared(ms *machineShare, hostID string, at Placement) error {
	w := a.machines.Get(ms.id).Window
	if w == nil || a.machineShareStands(ms.id) != JoinedIn {
		return fmt.Errorf("not connected to %s's share now", a.machineShareHost(ms))
	}
	if id := w.Bound[hostID]; id != "" && a.has(id) {
		a.focusRaised(id)
		return nil
	}
	return a.attachWindowAt(ms.id, hostID, a.asked(at), false, nil)
}

// openFirstMachineShared opens here the pane the host of ms is in, or
// else its first terminal, once, as it is let in.
func (a *app) openFirstMachineShared(ms *machineShare) {
	if !ms.first {
		return
	}
	w := a.machines.Get(ms.id).Window
	if w == nil {
		return
	}
	pick := ""
	if _, ok := a.sharedOpen(ms, w.Serve.HostIn()); ok {
		pick = w.Serve.HostIn()
	} else if i := slices.IndexFunc(w.Seen, serve.Open.HasScreen); i >= 0 {
		pick = w.Seen[i].ID
	}
	if pick == "" {
		// Nothing to show yet: the host's list may come later.
		return
	}
	ms.first = false
	if a.showMachineAgain(ms) > 0 || len(a.machineShareHere(ms)) > 0 {
		// What was open here shows again, or something is open already.
		return
	}
	if err := a.attachWindowAt(ms.id, pick, Placement{Win: ms.firstWin}, false, nil); err != nil {
		a.failed("Couldn't open the shared pane", err.Error())
	}
}

// showMachineAgain shows again in the panes here that showed them the host's
// panes of ms they showed as the connection ended, each a tab where that
// pane is, which closes once the new one is in. It says how many it
// opens. Each is done once.
func (a *app) showMachineAgain(ms *machineShare) int {
	was, run := ms.was, ms.wasRun
	ms.was, ms.wasRun = nil, ""
	w := a.machines.Get(ms.id).Window
	if w == nil || run == "" || run != w.Serve.Run() {
		// The host started again since: its panes are others now.
		return 0
	}
	n := 0
	for _, hostID := range slices.Sorted(maps.Keys(was)) {
		old := was[hostID]
		if !a.has(old) || w.Bound[hostID] != "" {
			continue
		}
		if _, ok := a.sharedOpen(ms, hostID); !ok {
			continue
		}
		at := Placement{}
		if g := a.layout.GroupOf(old); g != nil {
			at.Group = g.ID
		}
		focused := a.st.Focus == old
		landed := func(id string, err error) {
			if err != nil {
				log.Printf("couldn't show the pane of the share of the kakel %s again: %v", a.machineShareHost(ms), err)
				return
			}
			if focused && a.has(id) {
				a.focus(id)
			}
			a.closePane(old)
		}
		if err := a.attachWindowAt(ms.id, hostID, at, true, landed); err != nil {
			landed("", err)
			continue
		}
		n++
	}
	return n
}

// leaveMachineShare leaves the share ms: the host is told this kakel
// goes for good, the connection closes, and its panes here close. Left
// once its connection was lost, the host is told in the background, as
// the seat is kept there a while (tellMachineLeft).
func (a *app) leaveMachineShare(ms *machineShare) error {
	if a.machineShareStands(ms.id) == JoinedOver {
		if !ms.lost {
			return nil
		}
		ms.lost, ms.was = false, nil
		ms.title, ms.why = "You left", ""
		a.withdrawLost(ms.id)
		a.machines.At(ms.id).Dropped = false
		log.Printf("left the share of the kakel %s", a.machineShareHost(ms))
		for _, id := range a.machineSharePanes(ms) {
			a.closePane(id)
		}
		a.tellMachineLeft(ms)
		return nil
	}
	host := a.machineShareHost(ms)
	ms.title, ms.why = "You left", ""
	if a.machineShareStands(ms.id) != JoinedIn {
		ms.title = "Cancelled"
	}
	log.Printf("left the share of the kakel %s", host)
	ms.was = nil
	for _, id := range a.machineSharePanes(ms) {
		a.closePane(id)
	}
	if a.giveUp(ms.id) {
		return nil
	}
	w := a.machines.Get(ms.id).Window
	if w == nil {
		return nil
	}
	// Let go of on purpose: nothing to offer to reconnect.
	w.Leaving = true
	id, s, wait := ms.id, w.Serve, leaveWait
	go func() {
		// The host is waited for a moment, not for ever: over a link that
		// stalls, the connection closes anyway, and the host lets the
		// seat go as its time away runs out.
		told := make(chan error, 1)
		go func() { told <- s.Leave() }()
		var err error
		select {
		case err = <-told:
		case <-time.After(wait):
			err = errors.New("it did not answer in time")
		}
		post(a, func() {
			if err != nil && !serve.Ended(err) {
				log.Printf("couldn't tell the kakel %s this kakel left its share: %v", host, err)
			}
			if a.machines.Get(id).Window != w {
				return
			}
			if err := a.disconnectWindow(id); err != nil {
				a.failed("Couldn't leave the share", err.Error())
			}
		})
	}()
	return nil
}

// leaveWait is how long Leave waits for the host to hear it before it
// closes the connection anyway. A variable for the tests.
var leaveWait = 3 * time.Second

// machineSharePanes is every pane here of the share ms: those showing
// the host's panes now, and those of its machine that ended with an
// earlier connection.
func (a *app) machineSharePanes(ms *machineShare) []string {
	var out []string
	for _, p := range a.st.Panes {
		if p.Machine == ms.id && p.On == "" && p.Kind != KindLog {
			out = append(out, p.ID)
		}
	}
	return out
}

// tellMachineLeft tells the host of ms, whose connection was lost, that
// this kakel left: it comes back to its seat in the background, at the
// paces a lost share is, says it leaves and lets go. Where it cannot
// before the host would give up waiting, or kakel stops first, the log
// says so, and the seat ends as its time away runs out.
func (a *app) tellMachineLeft(ms *machineShare) {
	host := a.machineShareHost(ms)
	untold := func(why string) {
		log.Printf("couldn't tell the kakel %s that this kakel left its share (%s): its place ends as its time away runs out", host, why)
	}
	if ms.back == nil || ms.share == "" {
		untold("this kakel has no way back to its place there")
		return
	}
	r, err := a.backReach(ms)
	if err != nil {
		untold(err.Error())
		return
	}
	// Nothing is asked: the host's key is known by now. Joining it again
	// stops this (tellingLeft): the seat is this kakel's again.
	ctx, stop := context.WithCancel(context.WithValue(a.ctx, noAsking{}, true))
	if a.tellingLeft == nil {
		a.tellingLeft = map[machines.ID]context.CancelFunc{}
	}
	if was := a.tellingLeft[ms.id]; was != nil {
		was()
	}
	a.tellingLeft[ms.id] = stop
	lost := ms.lostAt
	if lost.IsZero() {
		lost = time.Now()
	}
	until := lost.Add(joinedPaces.giveUp)
	go func() {
		defer stop()
		for try := 0; ; try++ {
			win, err := remote.ReachWindow(ctx, r)
			if err == nil && ctx.Err() != nil {
				// Joined again meanwhile.
				_ = win.Close()
				return
			}
			if err == nil {
				err = win.Leave()
				_ = win.Close()
				if err != nil && !serve.Ended(err) {
					untold(err.Error())
					return
				}
				log.Printf("told the kakel %s that this kakel left its share", host)
				return
			}
			if errors.Is(err, remote.ErrSeatGone) {
				// Not kept there any more: there is nobody to tell.
				return
			}
			wait := joinedPaces.tries[min(try, len(joinedPaces.tries)-1)]
			if time.Now().Add(wait).After(until) {
				untold(err.Error())
				return
			}
			select {
			case <-time.After(wait):
			case <-ctx.Done():
				if a.ctx.Err() != nil {
					untold("kakel stopped trying")
				}
				return
			}
		}
	}()
}

// backReach is how the seat of ms is come back to, and nothing else: no
// other key, and nothing asked.
func (a *app) backReach(ms *machineShare) (remote.Reach, error) {
	addr := ms.again.Addr
	r := remote.Reach{Addr: addr, Ring: a.ring, Known: knownWindows,
		Back: &remote.BackSeat{Share: ms.share, Key: ms.back, Only: true, Again: true}}
	if ms.link != nil {
		r.Back.HostKey = ms.link.HostKeyCallback()
	}
	r.Ask = newAsker(a, ms.id)
	switch {
	case relay.IsLink(addr):
		l, err := relay.ParseLink(addr)
		if err != nil {
			return r, err
		}
		dialer := a.relayDialer(ms.again.Via, nil)
		r.Addr, r.Shown = l.KnownAs(), l.Shown()
		r.Through = func(ctx context.Context) (net.Conn, error) { return relay.Join(ctx, l, dialer) }
	case ms.again.Via != "":
		through := a.dialThrough(ms.again.Via, nil)
		r.Through = func(ctx context.Context) (net.Conn, error) { return through(ctx, "tcp", addr) }
	}
	return r, nil
}

// rejoinMachineShare connects to the share ms again, once it ended.
func (a *app) rejoinMachineShare(ms *machineShare) error {
	if a.machineShareStands(ms.id) != JoinedOver {
		return nil
	}
	a.machines.At(ms.id).Dropped = false
	ms.lost = false
	again := ms.again
	again.Only, again.win, again.rejoin = true, a.askedIn(), true
	log.Printf("joining the share of the kakel %s again", a.machineShareHost(ms))
	return a.reachWindow(again, false, nil)
}

// forgetMachineShare takes the share ms, once over, off the Machines
// pane, with its panes here. One whose connection was lost is left first,
// which the host is told.
func (a *app) forgetMachineShare(ms *machineShare) {
	if a.machineShareStands(ms.id) != JoinedOver {
		return
	}
	if ms.lost {
		// Lost, not left: the host is told, as by Leave.
		_ = a.leaveMachineShare(ms)
	}
	a.withdrawLost(ms.id)
	a.machines.At(ms.id).Dropped = false
	// Its panes go with it: none stays as a pane of the machine.
	for _, id := range a.machineSharePanes(ms) {
		a.closePane(id)
	}
	a.dropMachineShare(ms)
}

// dropMachineShare lets go of ms as a share: its machine is a machine
// again.
func (a *app) dropMachineShare(ms *machineShare) {
	// Its folders' Files panes close: the machine's own files are not
	// theirs to show.
	for id := range ms.folderPanes {
		if a.fmPanes[id] != nil {
			a.closePane(id)
		}
	}
	a.letGoMachineFolder(ms)
	ms.folder, ms.folderPanes = nil, nil
	delete(a.mshares, ms.id)
	a.mshareOrder = slices.DeleteFunc(a.mshareOrder, func(id machines.ID) bool { return id == ms.id })
	a.runMachineShareWaits(ms)
}

// followMachine has the panes of the share ms follow the host, or no
// longer.
func (a *app) followMachine(ms *machineShare, on bool) error {
	w := a.machines.Get(ms.id).Window
	if w == nil || a.machineShareStands(ms.id) != JoinedIn {
		return fmt.Errorf("not connected to %s's share now", a.machineShareHost(ms))
	}
	ms.follows, ms.told = on, ""
	// Turning it on is no pick of another pane: the pane with the
	// keyboard is where it was.
	in := a.machineHostOf(ms, a.st.Focus)
	if on {
		ms.told = in
	}
	host, s := a.machineShareHost(ms), w.Serve
	ms.sayTo(s).send(func() {
		var err error
		if on {
			err = s.Follow()
		} else {
			err = s.In(in)
		}
		if err != nil {
			log.Printf("couldn't tell the kakel %s where this kakel is: %v", host, err)
		}
	})
	if on {
		a.followMachineHost(ms)
	}
	return nil
}

// followMachineHost brings the pane the host of ms is in to the front
// of its tabs, opened beside the share's other panes where it is not
// open. It takes the keyboard only in a window whose keyboard is in a
// pane of the same share, and never brings a window to the front.
func (a *app) followMachineHost(ms *machineShare) {
	w := a.machines.Get(ms.id).Window
	if w == nil || a.machineShareStands(ms.id) != JoinedIn {
		return
	}
	in := w.Serve.HostIn()
	if _, ok := a.sharedOpen(ms, in); !ok {
		return
	}
	if id := w.Bound[in]; id != "" && a.has(id) {
		win := a.ownerOf(id)
		if win == nil {
			return
		}
		if mine := a.focusIn(win); mine != id && a.machineHostOf(ms, mine) != "" {
			a.setFocusIn(win, id)
			if win == a.cur {
				ms.told = in
			}
		}
		if g := a.layout.GroupOf(id); g != nil && g.Front != id {
			a.layout.Show(id)
		}
		return
	}
	at := Placement{}
	if here := a.machineShareHere(ms); len(here) > 0 {
		if g := a.layout.GroupOf(here[0]); g != nil {
			at.Group = g.ID
		}
	}
	if err := a.attachWindowAt(ms.id, in, a.asked(at), true, nil); err != nil {
		log.Printf("couldn't follow the host of the share of the kakel %s: %v", a.machineShareHost(ms), err)
	}
}

// tellMachineShareFocus tells the host of the share the pane with the
// keyboard is of which of its panes this kakel is in, following the host
// there while it follows. Picking another pane stops following.
func (a *app) tellMachineShareFocus() {
	if len(a.mshares) == 0 {
		return
	}
	p := a.paneNamed(a.st.Focus)
	ms := a.mshares[p.Machine]
	if ms == nil || p.On != "" {
		return
	}
	w := a.machines.Get(ms.id).Window
	in := a.machineHostOf(ms, p.ID)
	if w == nil || in == "" || ms.told == in {
		return
	}
	ms.told = in
	s, host := w.Serve, a.machineShareHost(ms)
	follow := ms.follows && in == s.HostIn()
	if ms.follows && !follow {
		ms.follows = false
		log.Printf("stopped following the host of the share of the kakel %s", host)
	}
	ms.sayTo(s).send(func() {
		var err error
		if follow {
			err = s.Follow()
		} else {
			err = s.In(in)
		}
		if err != nil {
			log.Printf("couldn't tell the kakel %s where this kakel is: %v", host, err)
		}
	})
}

// arrangeLikeMachine arranges the panes of the share ms in the window
// asked in as the host has them. Those not open here open first, and
// then all of them move to their places.
func (a *app) arrangeLikeMachine(ms *machineShare) error {
	host := a.machineShareHost(ms)
	w := a.machines.Get(ms.id).Window
	if w == nil || a.machineShareStands(ms.id) != JoinedIn {
		return fmt.Errorf("not connected to %s's share now", host)
	}
	root := a.machineShareTree(ms)
	if root == nil {
		return fmt.Errorf("%s's share does not say how its panes stand", host)
	}
	var missing []string
	walkItems(root, func(hostID string) {
		if _, ok := a.sharedOpen(ms, hostID); !ok {
			return
		}
		if id := w.Bound[hostID]; id == "" || !a.has(id) {
			missing = append(missing, hostID)
		}
	})
	win := a.askedIn()
	arrange := func() {
		if a.machines.Get(ms.id).Window != w {
			return
		}
		if win != 0 && a.winByID(win) != nil {
			a.front(a.winByID(win))
		}
		err := a.arrangeAs(root, host, func(hostID string) string {
			if _, ok := a.sharedOpen(ms, hostID); !ok {
				return ""
			}
			id := w.Bound[hostID]
			if id == "" || !a.has(id) {
				return ""
			}
			a.layout.Remove(id)
			return id
		})
		if err != nil {
			a.failed("Couldn't open the shared pane", err.Error())
			return
		}
		log.Printf("arranged the panes of the share of the kakel %s as the host has them", host)
	}
	if len(missing) == 0 {
		arrange()
		return nil
	}
	// Each opened first, beside the others: then all are put in place.
	left := len(missing)
	landed := func(string, error) {
		left--
		if left == 0 {
			arrange()
		}
	}
	for _, hostID := range missing {
		if err := a.attachWindowAt(ms.id, hostID, a.asked(Placement{}), true, landed); err != nil {
			landed("", err)
		}
	}
	return nil
}

// machineShareTree is what the share ms gives, as gunim's dock writes
// it: every window of the host's it says, each its own branch, side by
// side. nil where the host says none.
func (a *app) machineShareTree(ms *machineShare) *dock.Node {
	w := a.machines.Get(ms.id).Window
	if w == nil {
		return nil
	}
	return shareTree(w.Serve.Layout())
}

// shareTree joins the windows wins into one tree, as joinedTree does a
// guest's: each window with panes its own branch, side by side. nil where
// none has a pane.
func shareTree(wins []serve.WindowLayout) *dock.Node {
	var roots []*dock.Node
	for _, l := range wins {
		if l.Root == nil {
			continue
		}
		raw, err := json.Marshal(l.Root)
		if err != nil {
			continue
		}
		var root dock.Node
		if json.Unmarshal(raw, &root) != nil {
			continue
		}
		roots = append(roots, &root)
	}
	return guestlook.JoinWindows(roots...)
}

// walkItems calls f with the ID of each pane in n.
func walkItems(n *dock.Node, f func(id string)) {
	if n == nil {
		return
	}
	if n.Kind == dock.Item {
		f(n.ID)
		return
	}
	for _, k := range n.Kids {
		walkItems(k, f)
	}
}

// machineShareRecipe is how pane p, of the share ms, is opened again by
// a layout: the host's pane, from the share, while this kakel is in it.
func (a *app) machineShareRecipe(ms *machineShare, p Pane) (settings.SavedPane, bool) {
	hostID := a.machineHostOf(ms, p.ID)
	if p.Kind != KindTerminal || hostID == "" {
		return settings.SavedPane{}, false
	}
	r := settings.SavedPane{Kind: settings.LayoutTerminal, Share: ms.key, SharePane: hostID, ShareHost: a.machineShareHost(ms)}
	if p.Named {
		r.Title = p.Title
	}
	return r, true
}

// startMachineSlot opens in waiting pane id the host's pane r keeps, of
// a share joined as a machine, while this kakel is in it. One on its way
// in is waited for, for joinedWait.
func (a *app) startMachineSlot(id string, r settings.SavedPane, still func() bool, fail failure, waited bool) {
	ms := a.machineShareOf(r.Share)
	host := hostOr(r.ShareHost)
	if ms != nil {
		host = a.machineShareHost(ms)
	}
	title := "Couldn't open it from " + host + "'s share"
	stands := JoinedOver
	if ms != nil {
		stands = a.machineShareStands(ms.id)
	}
	switch {
	case stands == JoinedOver:
		fail(title, fmt.Errorf("join %s's share, then try again", host), false)
		return
	case stands != JoinedIn && !waited:
		a.whenMachineShareIn(ms, func() {
			if still() {
				a.startMachineSlot(id, r, still, fail, true)
			}
		})
		return
	case stands != JoinedIn:
		fail(title, fmt.Errorf("not connected to %s's share now", host), false)
		return
	}
	if r.Kind == settings.LayoutFiles {
		if err := a.openMachineFolderAt(ms, Placement{Instead: id}); err != nil {
			fail(title, err, false)
		}
		return
	}
	w := a.machines.Get(ms.id).Window
	if other := w.Bound[r.SharePane]; other != "" && a.has(other) {
		fail(title, errors.New("it is open in another pane here"), false)
		return
	}
	if _, ok := a.sharedOpen(ms, r.SharePane); !ok {
		fail(title, fmt.Errorf("%s no longer shares it", host), false)
		return
	}
	failed := func(_ string, err error) {
		if err != nil {
			fail(title, err, false)
		}
	}
	if err := a.attachWindowAt(ms.id, r.SharePane, Placement{Instead: id}, true, failed); err != nil {
		fail(title, err, false)
	}
}

// whenMachineShareIn runs then once ms is in, or is over, or joinedWait
// has passed, whichever comes first, on the program's goroutine.
func (a *app) whenMachineShareIn(ms *machineShare, then func()) {
	done := false
	var run func()
	run = func() {
		if !done {
			done = true
			ms.waits = slices.DeleteFunc(ms.waits, func(f *func()) bool { return f == &run })
			then()
		}
	}
	ms.waits = append(ms.waits, &run)
	time.AfterFunc(joinedWait, func() { post(a, run) })
}

// runMachineShareWaits runs what waits for ms to be in or over.
func (a *app) runMachineShareWaits(ms *machineShare) {
	waits := ms.waits
	ms.waits = nil
	for _, f := range waits {
		(*f)()
	}
}

// attachWindowAt works in what window has open as openID, in a pane here
// where at says, quietly where quiet says (see addPaneQuietly), or goes
// to the pane already showing it. then, when set, hears the pane or why
// there is none, which is then not said otherwise.
func (a *app) attachWindowAt(window machines.ID, openID string, at Placement, quiet bool, then func(string, error)) error {
	return a.attachWindowWhile(window, openID, at, quiet, nil, then)
}

// attachWindowWhile is attachWindowAt, letting go of what it attached to, with then hearing errNotWanted, where still,
// when set, says by then that it is not wanted any more.
func (a *app) attachWindowWhile(window machines.ID, openID string, at Placement, quiet bool, still func() bool, then func(string, error)) error {
	w := a.machines.Get(window).Window
	if w == nil {
		return fmt.Errorf("kakel is not connected to %s any more", a.machines.Name(window))
	}
	if pane, ok := w.Bound[openID]; ok && a.has(pane) {
		if !quiet {
			a.bringHere(pane)
		}
		if then != nil {
			then(pane, nil)
		}
		return nil
	}
	// One a layout's pane is about to watch again is shown there, rather
	// than watched twice; one asked for twice is attached to once.
	claim := claimOf(window, openID)
	if pane, ok := a.claimed[claim]; ok {
		if a.has(pane) && !quiet {
			a.bringHere(pane)
		}
		if then != nil {
			then("", errOpeningElsewhere)
		}
		return nil
	}
	open, ok := w.Serve.OpenNamed(openID)
	if !ok {
		return fmt.Errorf("%s no longer has that open", a.machines.Name(window))
	}
	// A label that may be a command line is not for the Window Log.
	called := fmt.Sprintf("%q", oneLine(open.Label))
	if !open.Shell {
		called = "a terminal"
	}
	if !open.HasScreen() {
		return fmt.Errorf("%s on %s has no screen to work in", called, a.machines.Name(window))
	}
	a.next++
	id := "p" + strconv.Itoa(a.next)
	a.claimed[claim] = ""
	go func() {
		sess, err := w.Serve.Attach(open, screen.Cols, screen.Rows)
		a.events <- func() {
			delete(a.claimed, claim)
			if err != nil {
				if then != nil {
					then("", err)
					return
				}
				a.failed("Couldn't work in "+called+" on "+a.machines.Name(window), err.Error())
				return
			}
			if still != nil && !still() {
				_ = sess.Close()
				if then != nil {
					then("", errNotWanted)
				}
				// A window here opened since may have left it to this one
				a.mirrorsHeard(window)
				return
			}
			// Its links and paths are followed where it runs: beyond the
			// window, for one on a machine the window reaches.
			on := window
			if open.Key() != "" {
				on = machines.FarID(window, open.Key())
			}
			p := Pane{ID: id, Title: open.Label, Machine: window, On: open.Key(), MaybeCommand: !open.Shell}
			sh := screen.Open(sess, a.palette, a.windowHooks(id, window, on, open.Key()))
			if quiet {
				a.addPaneQuietly(p, sh, at)
			} else {
				a.addPane(p, sh, at)
			}
			if open.Key() != "" {
				a.farHost[id] = open.Key()
				a.machines.NameFar(window, open.Key(), open.Host)
			}
			w.Bound[openID] = id
			a.showWindows()
			// A window here showing one of its windows may wait for it
			a.mirrorsHeard(window)
			if then != nil {
				then(id, nil)
			}
		}
	}()
	return nil
}

// errOpeningElsewhere is what attachWindowAt says of a pane already being opened in another pane here.
var errOpeningElsewhere = errors.New("it is opening in another pane here")

// errNotWanted is what attachWindowWhile says of a pane let go of, as what it was for went meanwhile.
var errNotWanted = errors.New("it is not wanted here any more")

// windowHooks are the hooks of pane id, which shows something window has
// open: on window's own machine where key is "", or else the machine it
// reaches by key, on. A share's panes are the host's, and get a share's
// hooks (joinedHooks): nothing of the host's acts on this computer.
func (a *app) windowHooks(id string, window, on machines.ID, key string) screen.Hooks {
	if a.mshares[window] != nil {
		// The host's, whether on its own machine or one it reaches.
		return a.joinedHooks(id)
	}
	return a.withLinks(a.hooks(id), id, on)
}

// isMachineSharePane reports whether pane id is of a share joined as a
// machine: on that machine's own, or one it reaches.
func (a *app) isMachineSharePane(id string) bool {
	if len(a.mshares) == 0 {
		return false
	}
	p := a.paneNamed(id)
	return p.ID != "" && a.mshares[p.Machine] != nil
}
