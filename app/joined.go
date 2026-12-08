package app

import (
	"context"
	"errors"
	"log"
	"math/rand/v2"
	"net"
	"runtime"
	"slices"
	"strings"
	"sync/atomic"
	"time"

	"github.com/marrasen/kakel/conf"
	"github.com/marrasen/kakel/guestconn"
	"github.com/marrasen/kakel/guestview"
	"github.com/marrasen/kakel/internal/build"
	"github.com/marrasen/kakel/machines"
	"github.com/marrasen/kakel/relay"
	"github.com/marrasen/kakel/serve"
)

// Shares this kakel joined: a link to a window another kakel shares,
// opened here, makes the share a machine of its own in the Machines
// pane, under Shared with you. Its terminals open as ordinary panes, to
// split, tab, move between windows, save in a layout and hand to an
// agent, and its folder in an ordinary Files pane. The host's
// arrangement is offered, not imposed: Arrange like the host, and
// Follow the host.
//
// The connection is guestconn's, as a browser's is: the link signs in
// once, and the guest's own key brings it back after that, while the
// host keeps its place. A lost connection is made again, ever less
// often, for as long as the host waits for a guest who is away.

// Intents for the shares this kakel joined.
type (
	// JoinShare joins the share Link is a link to, asking first for the
	// name to join with, or shows the one joined already.
	JoinShare struct {
		Link string
		// Outside says the link came from outside kakel, on the command
		// line, as from a web page: the question opens on Cancel, so a
		// stray Enter joins nobody.
		Outside bool
	}
	// LeaveShare leaves a share joined, for good: Share is its key.
	LeaveShare struct{ Share string }
	// RejoinShare joins a share again whose connection gave up, or
	// whose host can let this kakel back.
	RejoinShare struct{ Share string }
	// ForgetShare takes a share that is over off the Machines pane.
	ForgetShare struct{ Share string }
	// OpenShared opens the host's pane Pane in a pane here, or goes to
	// the one that shows it.
	OpenShared struct{ Share, Pane string }
	// OpenSharedFolder opens the share's folder in a Files pane here.
	OpenSharedFolder struct{ Share string }
	// ArrangeLikeHost arranges the share's panes in the window asked in
	// as the host has them, opening those not open here.
	ArrangeLikeHost struct{ Share string }
	// FollowHost has the share's panes here follow the host: the pane
	// the host is in comes to the front, opened where it is not open.
	FollowHost struct {
		Share string
		On    bool
	}
)

// JoinedStands is how far a share joined has come.
type JoinedStands uint8

// How far a share joined has come.
const (
	// JoinedAsking asks the user for the name to join with.
	JoinedAsking JoinedStands = iota
	// JoinedJoining reaches the host.
	JoinedJoining
	// JoinedWaiting waits for the host to let this kakel in.
	JoinedWaiting
	// JoinedIn is in.
	JoinedIn
	// JoinedLost has lost the connection, and makes it again.
	JoinedLost
	// JoinedOver is over: Title and Why say how.
	JoinedOver
)

// JoinedShare is a share this kakel joined, as the Machines pane shows
// it.
type JoinedShare struct {
	// Key tells it from the others: its relay and its ID there.
	Key string
	// Host is who shares it, once said, and Relay what it is reached
	// through.
	Host, Relay string
	Stands      JoinedStands
	// Title and Why say how it ended, and Why what keeps it from being
	// reached while it is lost. Retry says joining it again may get back
	// in, and Browser that a browser may do what this kakel cannot.
	Title, Why     string
	Retry, Browser bool
	// CanType says this kakel may type, and Files what it may do with the
	// share's folder, called Folder. HostSizes says the host sets the
	// size of the panes; otherwise this kakel does.
	CanType   bool
	Files     guestconn.FilesMay
	Folder    string
	HostSizes bool
	// Follows says the panes here follow the host.
	Follows bool
	// Panes are the host's terminals the share shows.
	Panes []JoinedPane
	// Machine is the machine the share is reached as, for one joined
	// from Connect to Another kakel by its code, a one-time link or a
	// key: its panes are that machine's. "" for a window link's share.
	// Direct says Relay is the address it is reached at, not a relay.
	Machine machines.ID
	Direct  bool
	// Whole says the share joined as a machine gives everything, as
	// remote access does: new shells and Files on that machine.
	Whole bool
	// Since is when it was joined, and Ended when it ended.
	Since, Ended time.Time
}

// JoinedPane is one of the host's terminals in a share joined.
type JoinedPane struct {
	// ID is the host's name for it, and Title its title.
	ID, Title string
	// Ended says its program has ended there.
	Ended bool
	// Here is the pane here that shows it, "" for none.
	Here string
	// HostIn says the host is in it.
	HostIn bool
}

// joinedShare is a share this kakel joined.
type joinedShare struct {
	key string
	// link is the share's, without its secret, and whole with it, for a
	// browser to open.
	link   relay.ShareLink
	whole  string
	secret guestconn.Secret
	keep   *guestKeep
	// name is what this kakel joins as, and outside says the link came
	// from outside kakel.
	name    string
	outside bool

	// ctx ends as kakel leaves, or the share is forgotten.
	ctx  context.Context
	stop context.CancelFunc

	// s is the connection, nil while there is none; gen counts the dials,
	// so what a dial gone before brings back late is let go.
	s   *guestconn.Session
	gen int
	// st is the window as the host said it last.
	st     guestconn.State
	stands JoinedStands
	// everIn says the host has let this kakel in; first says the panes
	// to show as it first came in have been opened.
	everIn, first bool
	over          guestview.Over
	why           string
	since, ended  time.Time
	// The connection's tries: when it was made and lost, the tries since,
	// the next, and what the last failure said.
	madeAt, lostAt, notBefore time.Time
	tries                     int
	retry                     *time.Timer
	said                      string

	follows bool
	// told is the host's pane this kakel last said it is in.
	told string
	// bound is the pane here showing each of the host's, by the host's
	// ID; panes is what each pane here has of it.
	bound map[string]string
	panes map[string]*joinedPane
	// guestSizes says this kakel sets the size of the panes, read on the
	// windows' goroutines as they lay the panes out.
	guestSizes atomic.Bool
	// folder is the share's folder, once a Files pane opened it, and
	// folderAt the connection it was reached over.
	folder   *guestview.SharedFolder
	folderAt int
	// lookOnly is what the folder's Files panes were last told: to show
	// the files to look at only.
	lookOnly bool
	// waits is what waits for it to be in, or over: a layout's panes.
	waits []*func()
}

// joinedPane is a pane here showing a host's pane.
type joinedPane struct {
	host string
	// sp is the host's terminal it shows, read on the window's goroutine
	// as it lays the pane out.
	sp atomic.Pointer[serve.ScreenPane]
	// next is the host's terminal over the connection made again, which
	// waits for the pane to see the one before end.
	next *serve.ScreenPane
	// gen is the connection it was opened over.
	gen int
	// room is the room it has here, in cells, as last laid out.
	room atomic.Uint64
}

// The paces of a lost connection: the waits before it is made again, the
// last over and over, how long it has to have held for the waits to
// begin anew, how long it is tried for where the host does not say, and
// past how long the host says, and how many times a join that does not
// get there is tried before it is given up on.
var joinedPaces = struct {
	tries                []time.Duration
	held, giveUp, beyond time.Duration
	joins                int
	blocked              time.Duration
}{
	tries: []time.Duration{300 * time.Millisecond, time.Second, 2 * time.Second, 4 * time.Second, 6 * time.Second},
	held:  30 * time.Second, giveUp: guestconn.AwayFor + 5*time.Minute, beyond: 5 * time.Minute,
	joins: 3, blocked: 30 * time.Second,
}

// errNotShareLink says what was given to join with is no whole link to a
// shared window. It says nothing of what it was.
var errNotShareLink = errors.New("invalid link to a shared window")

// ShareLinkOf reads s as a link to a shared window with its secret, the
// only kind a guest joins with. The error says nothing of s.
func ShareLinkOf(s string) (relay.ShareLink, guestconn.Secret, error) {
	l, err := relay.ParseShareLink(s)
	if err != nil || l.Secret == "" {
		return relay.ShareLink{}, guestconn.Secret{}, errNotShareLink
	}
	secret, err := guestconn.ParseSecret(l.Secret)
	if err != nil {
		return relay.ShareLink{}, guestconn.Secret{}, errNotShareLink
	}
	return l, secret, nil
}

// IsShareLink reports whether s is a link to a shared window that kakel
// can join as a guest.
func IsShareLink(s string) bool {
	_, _, err := ShareLinkOf(s)
	return err == nil
}

// guestKey is what the shares joined are told apart by: the relay, and
// the share's ID there.
func guestKey(l relay.ShareLink) string { return l.Host() + "/" + l.ID }

// joinShare joins the share in.Link is a link to: a card in the Machines
// pane, and a question for the name to join with. A share joined already
// is shown, and one whose key is kept comes back in without asking.
func (a *app) joinShare(in JoinShare) error {
	l, secret, err := ShareLinkOf(in.Link)
	if err != nil {
		return err
	}
	key := guestKey(l)
	if j := a.joined[key]; j != nil && j.stands != JoinedOver {
		a.showJoinedCards()
		return nil
	}
	whole := l.String()
	l.Secret = ""
	if old := a.joined[key]; old != nil {
		// Ended, and opened again: the card starts anew.
		a.dropJoined(old)
	}
	ctx, stop := context.WithCancel(a.ctx)
	j := &joinedShare{
		key: key, link: l, whole: whole, secret: secret, outside: in.Outside,
		ctx: ctx, stop: stop, keep: newGuestKeep(guestKeepDir(), l.Host(), l.ID, secret),
		bound: map[string]string{}, panes: map[string]*joinedPane{},
	}
	if a.joined == nil {
		a.joined = map[string]*joinedShare{}
	}
	a.joined[key] = j
	a.joinedOrder = append(a.joinedOrder, key)
	// What is logged of a link is its short name and its relay: never the
	// secret, nor the key.
	log.Printf("joining the share %s", l.Shown())
	a.showJoinedCards()
	if _, kept := j.keep.Load(); kept {
		// Come back in by the key kept, as the host lets it: nobody is
		// asked, as the user was the first time.
		j.stands = JoinedJoining
		a.reachJoined(j)
		return nil
	}
	a.askToJoin(j, "")
	return nil
}

// showJoinedCards shows the Machines pane, where the shares joined stand,
// in a window of its own where kakel has none open, as in the tray.
func (a *app) showJoinedCards() {
	if len(a.liveWins()) == 0 {
		a.newWindow(a.showServers)
		return
	}
	a.showServers()
	if a.cur != nil && !a.cur.gone {
		a.cur.c.ToFront()
	}
}

// askToJoin asks for the name to join j with, and joins once it is
// given. problem says what was wrong with the last answer.
func (a *app) askToJoin(j *joinedShare, problem string) {
	j.stands = JoinedAsking
	name := a.guestName()
	if j.name != "" {
		name = j.name
	}
	q := Ask{
		Title: "Join a shared window",
		Text:  "The host must allow you. The host sees your name, your kakel and what you type.",
		Facts: []AskFact{{Label: "Through", Name: j.link.Host()}},
		// Where it came from outside kakel, Enter alone cancels.
		Prompts: []string{"Your name"}, Values: []string{name},
		Yes: "Join", Careful: j.outside, Problem: problem, Icon: "log-in",
	}
	ctx := j.ctx
	go func() {
		ans, err := a.ask(ctx, q)
		post(a, func() {
			if a.joined[j.key] != j || j.stands != JoinedAsking {
				return
			}
			if err != nil {
				log.Printf("didn't join the share %s", j.link.Shown())
				a.dropJoined(j)
				return
			}
			name := ""
			if len(ans.Answers) > 0 {
				name = oneLine(strings.TrimSpace(ans.Answers[0]))
			}
			if name == "" {
				a.askToJoin(j, "Type a name the host knows you by.")
				return
			}
			j.name = name
			a.saveGuestName(name)
			j.stands = JoinedJoining
			a.reachJoined(j)
		})
	}()
}

// reachJoined dials j's host, now, or once another dial may be made.
func (a *app) reachJoined(j *joinedShare) {
	a.stopJoinedRetry(j)
	if d := time.Until(j.notBefore); d > 0 {
		a.joinedIn(j, d)
		return
	}
	j.gen++
	gen := j.gen
	key, kept := j.keep.Load()
	lasting := kept && j.keep.fromLasting.Load()
	if !kept {
		var err error
		if key, err = guestconn.NewKey(); err != nil {
			a.endJoined(j, guestview.Over{Title: "Couldn't join", Text: err.Error()}, err)
			return
		}
	}
	d := a.relayDialer("", nil)
	l, secret, ctx := j.link, j.secret, j.ctx
	go func() {
		reach := func(ctx context.Context) (net.Conn, error) { return relay.JoinShare(ctx, l, d) }
		s, err := guestconn.Dial(ctx, reach, guestconn.Options{Secret: secret, Key: key, Lasting: lasting})
		post(a, func() { a.joinedDialed(j, gen, key, s, err) })
	}()
}

// joinedDialed goes on with the dial gen of j: in, as the guest with key.
func (a *app) joinedDialed(j *joinedShare, gen int, key guestconn.Key, s *guestconn.Session, err error) {
	if a.joined[j.key] != j || gen != j.gen || j.stands == JoinedOver {
		if err == nil {
			go func() { _ = s.Close() }()
		}
		return
	}
	if err != nil {
		a.joinedMissed(j, err)
		return
	}
	j.s = s
	if s.View().Phase != guestconn.PhaseJoin {
		a.joinedFollow(j, s, gen)
		return
	}
	if j.name == "" {
		// A key kept that never joined: the host was not asked, and the
		// link is good still. The user is.
		a.letGoJoined(j)
		a.askToJoin(j, "")
		return
	}
	// Kept first: the moment the host has it, a kakel started again
	// needs it.
	j.keep.Save(key)
	name, ctx := j.name, j.ctx
	go func() {
		err := s.Join(ctx, name, GuestAbout())
		post(a, func() {
			switch {
			case a.joined[j.key] != j || gen != j.gen || j.stands == JoinedOver:
			case err != nil:
				a.letGoJoined(j)
				a.joinedMissed(j, err)
			default:
				a.joinedFollow(j, s, gen)
			}
		})
	}()
}

// joinedFollow follows what the host says over s, the dial gen of j.
func (a *app) joinedFollow(j *joinedShare, s *guestconn.Session, gen int) {
	// In by a key kept past a run, the session made this one a key of its
	// own.
	if k := s.Key(); k != (guestconn.Key{}) {
		j.keep.Save(k)
	}
	j.keep.Joined()
	j.lostAt, j.madeAt, j.said = time.Time{}, time.Now(), ""
	a.lookJoined(j, s)
	ctx := j.ctx
	go func() {
		for {
			select {
			case <-s.Changed():
				post(a, func() {
					if a.joined[j.key] == j && gen == j.gen && j.s == s {
						a.lookJoined(j, s)
					}
				})
			case <-s.Done():
				post(a, func() {
					if a.joined[j.key] == j && gen == j.gen && j.s == s {
						a.joinedGone(j, s.Err())
					}
				})
				return
			case <-ctx.Done():
				return
			}
		}
	}()
}

// lookJoined takes what the host says of j now.
func (a *app) lookJoined(j *joinedShare, s *guestconn.Session) {
	v := s.View()
	switch v.Phase {
	case guestconn.PhaseWaiting:
		if j.stands != JoinedWaiting {
			log.Printf("waiting for the host of the share %s to let this kakel in", j.link.Shown())
		}
		j.stands = JoinedWaiting
	case guestconn.PhaseIn:
		if !j.everIn {
			log.Printf("in the share %s", j.link.Shown())
			j.since = time.Now()
		}
		if j.stands == JoinedLost {
			log.Printf("the connection to the share %s is back", j.link.Shown())
		}
		j.everIn, j.stands, j.why = true, JoinedIn, ""
		j.st = v.State
		j.guestSizes.Store(j.st.GuestSizes)
		if j.st.KeepPast != guestconn.KeepWait {
			// Waiting, the file stays as it is: see KeepWait.
			j.keep.Lasting(j.st.KeepPast == guestconn.KeepOn)
		}
		a.tendJoinedPanes(j)
		// The folder's Files panes read over the connection made again.
		a.reachJoinedFolder(j)
		if len(j.st.Panes) > 0 {
			// The host's panes may come a moment after it lets this
			// kakel in: what waits for them waits on.
			a.runJoinedWaits(j)
		}
	case guestconn.PhaseJoin, guestconn.PhaseOver:
	}
}

// joinedGone hears that j's connection ended, and why.
func (a *app) joinedGone(j *joinedShare, err error) {
	a.letGoJoined(j)
	if err == nil {
		err = guestconn.ErrLost
	}
	if o, ok := guestview.Ending(err, j.st.HostName, j.everIn); ok {
		a.endJoined(j, o, err)
		return
	}
	a.lostJoined(j, err)
}

// joinedMissed hears that j's host was not reached.
func (a *app) joinedMissed(j *joinedShare, err error) {
	if o, ok := guestview.Ending(err, j.st.HostName, j.everIn); ok {
		a.endJoined(j, o, err)
		return
	}
	tooMany := errors.Is(err, relay.RefusedTooMany)
	if tooMany {
		j.notBefore = time.Now().Add(joinedPaces.blocked)
	}
	if !j.everIn {
		if j.tries++; j.tries < joinedPaces.joins && !tooMany {
			a.joinedAgain(j)
			return
		}
		a.endJoined(j, guestview.Over{Title: "Couldn't join", Text: guestview.Trouble(err), Act: guestview.ActRetry}, err)
		return
	}
	a.lostJoined(j, err)
}

// lostJoined says j's connection is lost, and has it made again.
func (a *app) lostJoined(j *joinedShare, err error) {
	now := time.Now()
	if j.lostAt.IsZero() {
		j.lostAt = now
		if now.Sub(j.madeAt) >= joinedPaces.held {
			// One that keeps being lost is made ever less often.
			j.tries = 0
		}
	}
	if up := joinedGiveUp(j.st.AwayFor); up > 0 && now.Sub(j.lostAt) > up {
		a.endJoined(j, guestview.Unreached(), err)
		return
	}
	if said := err.Error(); said != j.said {
		j.said = said
		log.Printf("the connection to the share %s is lost: %v; trying again", j.link.Shown(), err)
	}
	j.stands, j.why = JoinedLost, ""
	var refused relay.Refused
	if errors.As(err, &refused) && refused == relay.RefusedAway && j.tries > 0 {
		j.why = hostOr(j.st.HostName) + " is not connected."
	}
	j.tries++
	a.joinedAgain(j)
}

// joinedGiveUp is how long a lost connection is tried for, 0 for as long
// as the share goes on: as long as the host keeps it, and a little
// longer.
func joinedGiveUp(awayFor time.Duration) time.Duration {
	switch {
	case awayFor < 0:
		return 0
	case awayFor > 0:
		return awayFor + joinedPaces.beyond
	}
	return joinedPaces.giveUp
}

// hostOr is the host's name at the start of a sentence, or what stands
// for it.
func hostOr(host string) string {
	if host == "" {
		return "The host"
	}
	return host
}

// joinedAgain has j's host dialled once more in a while.
func (a *app) joinedAgain(j *joinedShare) {
	d := joinedPaces.tries[min(max(j.tries-1, 0), len(joinedPaces.tries)-1)]
	// Not all at the same moment, where many lost the same relay.
	d += time.Duration(rand.Int64N(int64(d)/2 + 1))
	a.joinedIn(j, max(d, time.Until(j.notBefore)))
}

// joinedIn dials j's host in d.
func (a *app) joinedIn(j *joinedShare, d time.Duration) {
	a.stopJoinedRetry(j)
	var t *time.Timer
	t = time.AfterFunc(d, func() {
		post(a, func() {
			if a.joined[j.key] == j && j.retry == t && j.stands != JoinedOver {
				j.retry = nil
				a.reachJoined(j)
			}
		})
	})
	j.retry = t
}

// stopJoinedRetry calls off j's next dial.
func (a *app) stopJoinedRetry(j *joinedShare) {
	if j.retry != nil {
		j.retry.Stop()
		j.retry = nil
	}
}

// letGoJoined lets go of j's connection. Its panes here end with it, and
// are shown again as it is made again.
func (a *app) letGoJoined(j *joinedShare) {
	if s := j.s; s != nil {
		j.s = nil
		go func() { _ = s.Close() }()
	}
	if j.folder != nil {
		j.folder.Set(nil)
		j.folderAt = 0
	}
}

// endJoined shows how j ended, as o says, err why. What is kept of it is
// of no more use, unless this kakel may come back.
func (a *app) endJoined(j *joinedShare, o guestview.Over, err error) {
	if err != nil {
		log.Printf("the share %s is over for this kakel: %v", j.link.Shown(), err)
	}
	// Shown on the card, and so said in the Window Log.
	if o.Text != "" {
		log.Printf("%s: %s", o.Title, o.Text)
	} else {
		log.Print(o.Title)
	}
	j.gen++
	a.stopJoinedRetry(j)
	a.letGoJoined(j)
	if o.Act == guestview.ActNone && !errors.Is(err, guestconn.ErrWrongHost) && !errors.Is(err, guestconn.ErrOtherVersion) {
		j.keep.Joined()
		j.keep.Clear()
	}
	j.stands, j.over, j.ended = JoinedOver, o, time.Now()
	a.endJoinedPanes(j)
	a.runJoinedWaits(j)
}

// leaveShare leaves the share key, for good: the host is told, and its
// panes here close. Left while its connection is lost, the host is told
// in the background, as the connection can be made again (tellLeft).
func (a *app) leaveShare(key string) error {
	if ms := a.machineShareOf(key); ms != nil {
		return a.leaveMachineShare(ms)
	}
	j := a.joined[key]
	if j == nil {
		return errors.New("that share is no longer joined")
	}
	if j.stands == JoinedOver {
		return nil
	}
	o := guestview.Ended(guestconn.ReasonLeft, j.st.HostName)
	if j.stands == JoinedWaiting || j.stands == JoinedAsking || j.stands == JoinedJoining {
		o = guestview.Cancelled()
	}
	if s := j.s; s != nil {
		// Told in its own time; the card goes on at once.
		j.s = nil
		go s.Leave()
	} else if j.stands == JoinedLost {
		if key, kept := j.keep.Load(); kept {
			a.tellLeft(j, key)
		}
	}
	log.Printf("left the share %s", j.link.Shown())
	a.closeJoinedPanes(j)
	a.endJoined(j, o, nil)
	return nil
}

// tellLeft tells j's host that this kakel left, j's connection being
// lost as it did: the connection is made again with key, in the
// background, at the paces a lost one is, and left at once. Where it
// cannot be made before the host would give up waiting, or kakel leaves
// first, the log says so, and the host ends the guest's place as its
// time away runs out.
func (a *app) tellLeft(j *joinedShare, key guestconn.Key) {
	d := a.relayDialer("", nil)
	l, secret, ctx, shown := j.link, j.secret, j.ctx, j.link.Shown()
	up := joinedGiveUp(j.st.AwayFor)
	if up <= 0 {
		up = joinedPaces.giveUp
	}
	lost := j.lostAt
	if lost.IsZero() {
		lost = time.Now()
	}
	until := lost.Add(up)
	go func() {
		untold := func(why string) {
			log.Printf("couldn't tell the host of the share %s that this kakel left (%s): its place ends as its time away runs out", shown, why)
		}
		reach := func(ctx context.Context) (net.Conn, error) { return relay.JoinShare(ctx, l, d) }
		for try := 0; ; try++ {
			s, err := guestconn.Dial(ctx, reach, guestconn.Options{Secret: secret, Key: key})
			if err == nil {
				if s.View().Phase == guestconn.PhaseJoin {
					// Not known there any more: there is nobody to tell.
					_ = s.Close()
					return
				}
				s.Leave()
				log.Printf("told the host of the share %s that this kakel left", shown)
				return
			}
			if _, over := guestview.Ending(err, "", true); over {
				// The share is over there, and the place with it.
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
				untold("kakel stopped trying")
				return
			}
		}
	}()
}

// rejoinShare joins the share key again: one whose connection gave up,
// or whose host may let this kakel back.
func (a *app) rejoinShare(key string) error {
	if ms := a.machineShareOf(key); ms != nil {
		return a.rejoinMachineShare(ms)
	}
	j := a.joined[key]
	if j == nil {
		return errors.New("that share is no longer joined")
	}
	if j.stands != JoinedOver {
		return nil
	}
	j.over, j.tries, j.notBefore = guestview.Over{}, 0, time.Time{}
	if _, kept := j.keep.Load(); !kept && !j.everIn {
		a.askToJoin(j, "")
		return nil
	}
	if j.everIn {
		j.stands, j.lostAt = JoinedLost, time.Now()
	} else {
		j.stands = JoinedJoining
	}
	log.Printf("joining the share %s again", j.link.Shown())
	a.reachJoined(j)
	return nil
}

// forgetShare takes a share that is over off the Machines pane.
func (a *app) forgetShare(key string) {
	if ms := a.machineShareOf(key); ms != nil {
		a.forgetMachineShare(ms)
		return
	}
	if j := a.joined[key]; j != nil && j.stands == JoinedOver {
		a.dropJoined(j)
	}
}

// dropJoined forgets j: its card goes, and what it holds is let go.
func (a *app) dropJoined(j *joinedShare) {
	j.gen++
	a.stopJoinedRetry(j)
	a.letGoJoined(j)
	j.stop()
	delete(a.joined, j.key)
	a.joinedOrder = slices.DeleteFunc(a.joinedOrder, func(k string) bool { return k == j.key })
	// Its panes close: none of them is ever a pane of this computer.
	a.closeJoinedPanes(j)
	a.runJoinedWaits(j)
}

// closeJoinedPanes closes j's panes here: its terminals and its folder's.
func (a *app) closeJoinedPanes(j *joinedShare) {
	for _, p := range slices.Clone(a.st.Panes) {
		if p.Joined == j.key || j.panes[p.ID] != nil {
			a.closePane(p.ID)
		}
	}
}

// joinedOpen says, for Exit to ask, how many shares this kakel is in.
func (a *app) joinedOpen() int {
	n := 0
	for _, j := range a.joined {
		if j.stands != JoinedOver {
			n++
		}
	}
	return n
}

// closeJoined lets go of every share joined, as kakel leaves: the host
// waits for a guest that is away as for one whose connection was lost,
// and the link opened again comes back in where it may.
func (a *app) closeJoined() {
	for _, j := range a.joined {
		j.gen++
		a.stopJoinedRetry(j)
		a.letGoJoined(j)
		j.stop()
	}
}

// joinedState is the shares joined, for the Machines pane.
func (a *app) joinedState() []JoinedShare {
	if len(a.joinedOrder) == 0 && len(a.mshareOrder) == 0 {
		return nil
	}
	out := make([]JoinedShare, 0, len(a.joinedOrder)+len(a.mshareOrder))
	for _, key := range a.joinedOrder {
		j := a.joined[key]
		if j == nil {
			continue
		}
		s := JoinedShare{
			Key: key, Host: j.st.HostName, Relay: j.link.Host(), Stands: j.stands, Why: j.why,
			CanType: j.st.CanType, Files: j.st.Files, Folder: j.st.Folder, HostSizes: !j.st.GuestSizes,
			Follows: j.follows, Since: j.since, Ended: j.ended,
		}
		if j.stands == JoinedOver {
			s.Title, s.Why = j.over.Title, j.over.Text
			s.Retry, s.Browser = j.over.Act == guestview.ActRetry, j.over.Browser
		}
		for _, p := range j.st.Panes {
			if p.Kind != guestconn.KindTerminal {
				continue
			}
			here := j.bound[p.ID]
			if !a.has(here) {
				here = ""
			}
			s.Panes = append(s.Panes, JoinedPane{ID: p.ID, Title: p.Title, Ended: p.Ended, Here: here, HostIn: p.ID == j.st.HostIn})
		}
		out = append(out, s)
	}
	return append(out, a.machineSharesState()...)
}

// guestName is what the user called itself as it last joined a shared
// window, or else the name it shares its own windows under.
func (a *app) guestName() string {
	if a.settings != nil {
		if n := a.settings.GuestName(); n != "" {
			return n
		}
		if n := a.settings.ShareLink().Name; n != "" {
			return n
		}
	}
	return a.ownName()
}

// saveGuestName keeps what the user calls itself as a guest.
func (a *app) saveGuestName(name string) {
	if a.settings == nil {
		return
	}
	if err := a.settings.PutGuestName(oneLine(name)); err != nil {
		log.Printf("couldn't save the name to join shared windows with: %v", err)
	}
}

// GuestAbout is what a host is told of kakel as its guest: kakel, its
// version, and the system, as "kakel v0.12.2 on Windows".
func GuestAbout() string {
	system := map[string]string{"windows": "Windows", "linux": "Linux", "darwin": "macOS", "freebsd": "FreeBSD"}[runtime.GOOS]
	if system == "" {
		system = runtime.GOOS
	}
	return build.Name + " " + build.Version() + " on " + system
}

// guestKeepDir is the folder a guest's keys are kept in, readable by the
// user alone, or "" where there is none.
func guestKeepDir() string {
	dir, err := conf.Private()
	if err != nil {
		return ""
	}
	return dir
}

// joinArg is the link to join with that -join names, or a bare share
// link on the command line: a share link, or a kakel link with one in
// it, kakel://join?link=…, as the system starts kakel with. Only a share
// link with its secret is taken, and the error says nothing of what was
// given. A kakel link asks for a name, as the share link in it does: it
// never joins by itself.
func joinArg(s string) (string, error) {
	s = strings.TrimSpace(s)
	if isKakelLink(s) {
		l, err := relay.ParseKakelLink(s)
		if err != nil {
			return "", errNotShareLink
		}
		s = l.String()
	}
	if _, _, err := ShareLinkOf(s); err != nil {
		return "", err
	}
	return s, nil
}

// isKakelLink reports whether s is written as a kakel link, kakel:….
func isKakelLink(s string) bool {
	n := len(relay.KakelScheme) + 1
	return len(s) >= n && strings.EqualFold(s[:n], relay.KakelScheme+":")
}

// OpenShareInBrowser opens a share joined in the browser, as its card
// offers for a host whose kakel speaks another protocol: the browser
// runs the host's own page.
type OpenShareInBrowser struct{ Share string }

// openShareInBrowser opens the share key's link whole, its secret and
// all, in the browser. What is logged names it without the secret.
func (a *app) openShareInBrowser(key string) {
	j := a.joined[key]
	if j == nil {
		return
	}
	if err := openInBrowser(j.whole); err != nil {
		// Its error names the link, secret and all.
		a.failed("Couldn't open the browser", "The link to "+j.link.Shown()+" did not open.")
	}
}
