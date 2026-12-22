package app

import (
	"context"
	"errors"
	"fmt"
	"github.com/marrasen/kakel/meter"
	"log"
	"maps"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/marrasen/kakel/machines"

	"github.com/marrasen/kakel/remote"
)

// Connecting to servers, with kakel's remote package, and answering
// what it asks through the window.

// Ask is a question a connection is waiting on the user for, shown as
// a dialog, or in a window of its own when it wants something typed
// (see prompts.go): a title and text in the window's own words, fields
// to fill in, and the words on the button that says yes.
type Ask struct {
	ID      uint64
	Title   string
	Text    string
	Prompts []string
	// Values are what the fields hold as the question opens, by field.
	Values []string
	// Secret says which fields hide what is typed.
	Secret []bool
	// Choose offers answers as buttons, the first the one Enter gives,
	// answered after the fields by the button's words; Yes names the
	// button when there is no Choose. Also is a box to tick, answered
	// after that by "yes" when ticked, and with no by "yes" alone. No
	// names the button that says no, Cancel when empty.
	Choose []string
	// Words are answers to pick from by a button each, over one another and as
	// wide as the question, answered by the words picked. No is then the one
	// button under it, which has the keyboard.
	Words []string
	// FirstIsSafe says the first of Choose is the safe answer, such as
	// Leave It beside Replace: Tab reaches it before the others, so Tab
	// then Enter does what Enter alone does.
	FirstIsSafe bool
	// Pick are answers to pick one of, a round button each, over one another
	// under Text, answered in AskAnswered.Picked; PickNote is a line under
	// them. Nothing is picked as it opens.
	Pick     []string
	PickNote string
	// Ticks are boxes to tick, one a line, each ticked as it opens
	// where Ticked says so; answered after the choice, each by "yes"
	// when ticked and "" when not, before Also.
	Ticks  []string
	Ticked []bool
	Also   string
	Yes    string
	No     string
	// Actions are buttons that do something and leave the question
	// open, answered by AskAction; Copy is what a Copy button copies,
	// and Link what Open Link opens.
	Actions    []string
	Copy, Link string
	// Danger marks a question whose yes can do harm, and colours its
	// button so. Careful opens on Cancel without the colour. Plain has
	// Yes alone, for something only told.
	Danger, Careful, Plain bool
	// Preformatted shows Text as it was written, in the fixed-width
	// face, to be selected: a secret, not a sentence.
	Preformatted bool
	// Wide lays Text out over the question's whole width, above the labels
	// and their fields: for a long text beside a long label.
	Wide bool
	// Saved names saved secrets to answer with instead of typing, in a
	// list under the fields. Its answer comes last: the index of the
	// one picked, or -1 for none.
	Saved []string
	// Facts are what the question is about, each on a line of its own
	// before the fields: a label, a name in bold, and a note under it,
	// faint, as a key's comment. Problem says, in the colour of a
	// failure, what went wrong with the last answer.
	Facts   []AskFact
	Problem string
	// Small are lines said small and faint under Text, as the two
	// items a replace question compares.
	Small []string
	// win is the window it is asked in, and alone says it is asked in a
	// window of its own instead.
	win   int
	alone bool
	// Icon is the Lucide name of the icon before the title, one of
	// askIcons, or empty for none; a Danger question shows a warning.
	Icon string
	// Stays keeps the question open after a yes, for what comes next to
	// show in it: Problem, Busy and Later change while it is open
	// (askStays). It is asked in the kakel window in front, as it grows and
	// shrinks, and a window of its own can't.
	Stays bool
	// Busy says what is being done about the last answer, "" for nothing: no
	// answer is taken meanwhile.
	Busy string
	// List and Later are parts that fold open over the rest, at the top of
	// the question, where they are in view however small the window is. Only
	// one of them is open.
	List, Later AskPart
}

// AskPart is a part of a question that stays, which folds open while Open is
// set: Text, a field named Prompt, unless that is empty, which hides what is
// typed, and Rows to tick. The answer's Later is what the field holds, and its
// Rows those ticked in the part that is open.
type AskPart struct {
	Open         bool
	Text, Prompt string
	Rows         []AskRow
	// Wait says that more is to come before a yes is taken.
	Wait bool
}

// AskRow is a row to tick in a part of a question: what it is, and, under it
// and faint, what is to be known of it.
type AskRow struct {
	ID, Label, Detail string
	// Warn is what its user has to look at, in the colour of a warning under
	// Detail, "" for nothing.
	Warn string
	// Note is under Detail, for what may change while the question is open, as other
	// rows are ticked: the new words fade in, and the rows stay as they are. A row
	// that has one always has one.
	Note string
	// Head is a heading over it, "" for none.
	Head   string
	Ticked bool
	// Fixed has it stay as it is, and With names a row it goes with: it is
	// unticked, and stays so, while that one is.
	Fixed bool
	With  string
}

// AskFact is one thing a question is about: Label, as "Key", the Name,
// in bold, and a Note under it, faint, or "".
type AskFact struct{ Label, Name, Note string }

// errDeclined is the user saying no to a question, which stops the
// connection quietly.
var errDeclined = errors.New("kakel: declined")

// orAsking is then, for one waiting on a connection already on its way
// that may ask what that one could not: when that one failed for want
// of asking, again tries once more, asking, and then hears how that
// went.
func (a *app) orAsking(noAsk bool, again func() error, then func(error)) func(error) {
	if noAsk {
		return then
	}
	return func(err error) {
		if !errors.Is(err, errNoAsking) {
			then(err)
			return
		}
		if err := again(); err != nil {
			then(err)
		}
	}
}

// noAsking marks the context of a connection that asks nothing.
type noAsking struct{}

// errNoAsking is why a connection that asks nothing did not connect.
var errNoAsking = errors.New("signing in needs a question answered on this computer, and none is asked for a connection nobody here started; connect it here first")

// connect connects to a server, through the jump hosts a saved one
// names, and opens a shell there once it is connected.
func (a *app) connect(in ConnectTo) error { return a.connectThen(in, nil) }

// connectThen connects to a server and then runs then, on the
// program's goroutine, with why it could not connect or nil; or opens a
// shell there when then is nil.
func (a *app) connectThen(in ConnectTo, then func(error)) error {
	if in.back != nil && a.rejoins[in.back.name] != in.back {
		// Given up while it waited on a jump host
		return context.Canceled
	}
	if in.win == 0 {
		in.win = a.askedIn()
	}
	var hops []remote.Config
	// names are the hops' IDs, the saved servers they are, and empty for
	// a typed target; shown is what each is called.
	var names []machines.ID
	var shown []string
	// behind is the index of the kakel window the hops after it go
	// through, -1 for none, and first dials from its machine.
	behind := -1
	var first func(ctx context.Context, addr string) (net.Conn, error)
	// typed is a password typed with a quick connection's address, nil
	// for a saved server.
	var typed *typedPass
	name := in.Server
	if in.Server != "" {
		if a.book == nil {
			return fmt.Errorf("kakel: the server list could not be read")
		}
		hosts, err := a.book.RouteID(string(in.Server))
		if err != nil {
			return err
		}
		// A saved kakel window is connected to as one, the same way.
		if last := hosts[len(hosts)-1]; last.Window {
			key := ""
			if len(last.Identities) > 0 {
				key = last.Identities[0]
			}
			return a.reachWindow(ConnectWindow{Addr: last.ServeAddr(), KeyFile: key, ID: machines.ID(last.ID), Only: in.Only, NoAsk: in.NoAsk, InPlace: in.InPlace, win: in.win}, in.Quiet, then)
		}
		// Behind a kakel window: the window first, connected to as a
		// window, and the hops after it dialled from its machine.
		for k := len(hosts) - 2; k >= 0; k-- {
			if !hosts[k].Window {
				continue
			}
			win := machines.ID(hosts[k].ID)
			w := a.machines.Get(win).Window
			if w == nil {
				addr := hosts[k].ServeAddr()
				if remote.IsKakelVia(hosts[k].ID) {
					// A kakel of the network, which a shared machine is
					// reached through: by its ID, through the relay.
					addr = hosts[k].ID
				}
				return a.reachWindow(ConnectWindow{ID: win, Addr: addr, KeyFile: hosts[k].KeyFile(), Only: true, NoAsk: in.NoAsk}, true, func(err error) {
					if err == nil {
						err = a.connectThen(in, then)
						if err == nil {
							return
						}
					} else {
						err = fmt.Errorf("through %s: %w", a.machines.Name(win), err)
					}
					// Said as the dial says it: to whoever asked when
					// someone waits, and in a toast otherwise.
					if then != nil {
						then(err)
						return
					}
					if !in.Quiet && !errors.Is(err, errDeclined) && !errors.Is(err, context.Canceled) {
						a.failed("Couldn't connect to "+a.machines.Name(name), err.Error())
						a.problem()
					}
				})
			}
			behind = k
			first = func(ctx context.Context, addr string) (net.Conn, error) { return w.Serve.DialOn(ctx, "", addr) }
			if host, ok := a.shownDial(machines.ID(hosts[k+1].ID)); ok {
				// A machine the kakel shows: asked for by its record,
				// and dialled there at the address that kakel saved.
				first = func(ctx context.Context, _ string) (net.Conn, error) { return w.Serve.DialOn(ctx, host, "") }
			}
			break
		}
		for _, h := range hosts {
			hops = append(hops, a.hostConfig(h))
			names = append(names, machines.ID(h.ID))
			if remote.IsKakelVia(h.ID) {
				h.Name = a.machines.Name(machines.ID(h.ID))
			}
			shown = append(shown, h.Name)
		}
	} else {
		cfg, err := remote.ParseTarget(strings.TrimSpace(in.Target))
		if err != nil {
			return err
		}
		// Typed at a saved window's address: that window, as a window,
		// not SSH to the port it serves on. A quick connection made
		// again stays SSH, as it was made.
		if h, ok := a.savedWindowAt(cfg); ok && in.As == "" && cfg.Password == "" {
			return a.reachWindow(ConnectWindow{Addr: h.ServeAddr(), KeyFile: h.KeyFile(), ID: machines.ID(h.ID), Only: in.Only, InPlace: in.InPlace, win: in.win}, in.Quiet, then)
		}
		hops = []remote.Config{cfg}
		names, shown = []machines.ID{machines.Local}, []string{cfg.Target()}
		// A quick connection, by the ID it has while it is kept.
		name = in.As
		if !a.machines.IsQuick(name) {
			name = a.machines.NewQuick(cfg.Target(), false)
		}
		// A password typed with the address is kept with the quick
		// connection, never in its name, for connecting again.
		if cfg.Password != "" {
			a.machines.SetQuickPassword(name, cfg.Password)
		}
		typed = &typedPass{pass: a.machines.QuickPassword(name)}
	}
	savedID := in.Server
	called := a.machines.Name(name)
	if _, ok, err := a.connOf(name); ok {
		if err != nil {
			return err
		}
		if then != nil {
			then(nil)
			return nil
		}
		if in.Only {
			return nil
		}
		return a.open(name, Placement{Win: in.win})
	}
	if r := a.rejoins[name]; r != nil && r.server && r.trying && in.back == nil && !in.Quiet && a.machines.Get(name).Dialing != nil {
		// One made by itself gives way to the user's, which may ask
		m := a.machines.At(name)
		m.Waiters = append(m.Waiters, func(error) { a.connectLate(in, name, then) })
		m.Dialing()
		return nil
	}
	if a.machines.Get(name).Dialing != nil {
		if in.Quiet && then != nil {
			// The one on its way will do: nobody is asked.
			a.machines.At(name).Waiters = append(a.machines.At(name).Waiters, a.orAsking(in.NoAsk, func() error { return a.connectThen(in, then) }, then))
			return nil
		}
		a.askAboutTheOneOnItsWay(in, name, then)
		return nil
	}
	if by, ok := a.hopOnItsWay(name, names, hops, behind); ok {
		// A jump host on its way already, for another server: waited for,
		// and then gone through, so it is signed in to once.
		m := a.machines.At(by)
		m.Waiters = append(m.Waiters, func(error) { a.connectLate(in, name, then) })
		return nil
	}
	dctx, cancel := context.WithCancel(a.ctx)
	if in.NoAsk {
		dctx = context.WithValue(dctx, noAsking{}, true)
	}
	a.machines.At(name).Dialing = cancel
	acct := a.dialLog(name)
	logLine(acct, "", "connecting to "+called)
	logPane := ""
	if !in.Quiet && !in.InPlace {
		logPane = a.watchDial(name)
	}
	began := time.Now()
	kept := &signIns{}
	// What went wrong on the way is in the Window Log too: a dial that
	// then got through by another way leaves nothing else there.
	for i := range hops {
		ask := newAsker(a, name).keeping(kept)
		if i == len(hops)-1 {
			// A password typed with the address is the machine's own,
			// not a jump host's.
			ask = ask.typing(typed)
		}
		hops[i].Ask = ask
		hops[i].Ring = a.ring
		hops[i].Saying = func(what string) { logLine(acct, "", what) }
		hops[i].Wrong = func(what string) {
			logLine(acct, badly, what)
			log.Printf("connecting to %s: %s", oneLine(called), oneLine(what))
		}
	}
	// The machine's own connection, the last hop, counts what goes
	// over it, for its traffic to be drawn.
	traffic := meter.New()
	hops[len(hops)-1].Moved = func(in, out int) { traffic.Moved(in, out, time.Now()) }
	a.showStatus()
	// From the nearest hop already connected, so a second server behind
	// a jump host does not sign in to the jump host again.
	start, from := a.machines.HopConnected(names, hops)
	if behind >= 0 && from <= behind {
		// Nothing past the window connected yet: from the window. A hop
		// before it is the window's way in, not one to dial through.
		start, from = nil, behind+1
	}
	if from >= len(hops) {
		// The machine is connected already, as the jump host of another:
		// that connection, dialled with nothing counting it, is taken.
		traffic = nil
	}
	// The jump hosts this dial signs in to, for another dial through them
	// to wait for.
	var through []machines.ID
	for k := from; k < len(hops)-1; k++ {
		if h := names[k]; h != machines.Local {
			if _, taken := a.hopDialing[h]; !taken {
				a.hopDialing[h] = name
				through = append(through, h)
			}
		}
	}
	// Held while the dial goes through it, so it does not close under
	// the dial when what else went through it goes.
	a.machines.Hold(start)
	go func() {
		conn, made, err := machines.DialFromBy(dctx, start, from, hops, shown, first)
		a.events <- func() {
			defer a.machines.Release(start)
			for _, h := range through {
				if a.hopDialing[h] == name {
					delete(a.hopDialing, h)
				}
			}
			a.machines.At(name).Dialing = nil
			cancel()
			if typed.refused() {
				// Wrong, the typed password is not tried again on the
				// next connection, ahead of the secrets.
				a.machines.SetQuickPassword(name, "")
			}
			// Whoever asked for it again waits on this one, and hears
			// how it went once this request has had its turn.
			waiting := a.machines.Get(name).Waiters
			a.machines.At(name).Waiters = nil
			defer func() {
				for _, w := range waiting {
					w(err)
				}
			}()
			a.showStatus()
			if err != nil {
				// The hops reached on the way are no use to anything now.
				for _, h := range made {
					_ = h.Close()
				}
				logLine(acct, badly, "could not connect: "+err.Error())
				if errors.Is(err, context.Canceled) && logPane != "" {
					// Given up on purpose: its log goes with it. A
					// failure leaves the log up, saying why.
					a.closePane(logPane)
				}
				switch {
				case in.Quiet || errors.Is(err, errDeclined) || errors.Is(err, context.Canceled):
				case in.InPlace:
					a.post(Notice{Kind: NoticeFailed, Title: "Couldn't connect to " + called, Body: err.Error(),
						Action: "Show Log", On: ShowMachine{Machine: name, Row: MachineRowLog}})
					a.problem()
				default:
					a.failed("Couldn't connect to "+called, err.Error())
					a.problem()
				}
				if then != nil {
					then(err)
				}
				return
			}
			m := a.machines.At(name)
			m.Conn, m.SavedID = conn, savedID
			m.Behind = ""
			if behind >= 0 {
				m.Behind = names[behind]
			}
			m.Since, m.RTT, m.Traffic = time.Now(), 0, traffic
			a.machines.KeepHops(conn, names, hops, made)
			m.Dropped = false
			m.Reached = hops[len(hops)-1].Target()
			logLine(acct, well, "connected in "+time.Since(began).Round(10*time.Millisecond).String())
			a.keepSignIns(kept)
			log.Printf("connected to %s", oneLine(a.machines.Name(name)))
			if !in.Quiet {
				a.pingsIn(a.cur).Connected++
			}
			go func() {
				err := conn.Wait()
				a.events <- func() {
					a.machines.Release(conn.Via())
					a.machines.Closed(conn)
					if err != nil {
						logLine(acct, badly, "disconnected: "+err.Error())
					} else {
						logLine(acct, "", "disconnected")
					}
					lived := time.Since(a.machines.Get(name).Since)
					a.machines.At(name).Conn = nil
					a.machines.At(name).SavedID = ""
					a.machines.At(name).Since, a.machines.At(name).RTT, a.machines.At(name).Silent = time.Time{}, 0, false
					if err := a.tunnelsDiedOn(name, a.machines.Get(name).LetGo); err != nil {
						a.failed("Trouble closing the tunnels on "+a.machines.Name(name), err.Error())
					}
					if f := a.machines.Get(name).Files; f != nil {
						_ = f.Close()
						a.machines.At(name).Files = nil
						a.forgetFar(name)
						a.fmGone(name)
					}
					if a.machines.Get(name).LetGo {
						a.machines.At(name).LetGo = false
					} else {
						// Gone by itself: its row stays, greyed, until it
						// is cleared.
						a.machines.At(name).Dropped = true
						a.pingsIn(a.cur).Lost++
						a.reconnectServer(name, lived)
					}
					// Why it went is in the toast, and so in the Window
					// Log, not only in the server's own log.
					why := ""
					if err != nil {
						why = err.Error()
					}
					if a.rejoins[name] != nil {
						why = strings.TrimSpace(why + "\n\nReconnecting by itself.")
					}
					a.notify("Disconnected from "+a.machines.Name(name), why, "")
				}
			}()
			a.dialed(logPane, name, then == nil && !in.Only, in.win)
			a.serverBack(name, in.back != nil)
			a.openAutoTunnels(name)
			a.filesBack(name)
			if then != nil {
				then(nil)
			}
		}
	}()
	return nil
}

// connectLate connects to name as in asks, once the connection it waited on has ended, and says why where it cannot.
func (a *app) connectLate(in ConnectTo, name machines.ID, then func(error)) {
	err := a.connectThen(in, then)
	switch {
	case err == nil:
	case then != nil:
		then(err)
	case !in.Quiet:
		a.failed("Couldn't connect to "+a.machines.Name(name), err.Error())
		a.problem()
	}
}

// hopOnItsWay is the machine whose dial is on its way through a jump
// host the route hops to name, under names, has yet to sign in to, and
// whether there is one. behind is the index of a kakel window on the
// route, -1 for none: the hops up to it are its way in.
func (a *app) hopOnItsWay(name machines.ID, names []machines.ID, hops []remote.Config, behind int) (machines.ID, bool) {
	_, from := a.machines.HopConnected(names, hops)
	if behind >= 0 && from <= behind {
		from = behind + 1
	}
	for k := from; k < len(hops)-1; k++ {
		if by, ok := a.hopDialing[names[k]]; ok && names[k] != machines.Local && by != name && a.machines.Get(by).Dialing != nil {
			return by, true
		}
	}
	return "", false
}

// askAboutTheOneOnItsWay asks what to do about a server already being
// connected to: wait for that one, which then does what was asked; give
// it up and connect again; or drop what was asked.
func (a *app) askAboutTheOneOnItsWay(in ConnectTo, name machines.ID, then func(error)) {
	called := a.machines.Name(name)
	go func() {
		ans, err := a.ask(a.ctx, Ask{Title: "Already connecting to " + called, Choose: []string{"Wait", "Retry"}, FirstIsSafe: true, No: "Cancel"})
		if err != nil {
			// Whoever asked for it hears it was not.
			if then != nil {
				a.events <- func() { then(errDeclined) }
			}
			return
		}
		choice := ""
		if len(ans.Answers) > 0 {
			choice = ans.Answers[len(ans.Answers)-1]
		}
		a.events <- func() {
			again := func(error) {
				if err := a.connectThen(in, then); err != nil {
					a.failed("Couldn't connect to "+called, err.Error())
					a.problem()
				}
			}
			if a.machines.Get(name).Dialing == nil {
				// It came back while the question was up.
				again(nil)
				return
			}
			if choice == "Retry" {
				a.giveUp(name)
			}
			m := a.machines.At(name)
			m.Waiters = append(m.Waiters, again)
		}
	}()
}

// ask shows q and waits for the answer, or for ctx to end, which takes
// the question away. It runs on a connection's goroutine.
func (a *app) ask(ctx context.Context, q Ask) (AskAnswered, error) {
	if ctx.Value(noAsking{}) != nil {
		return AskAnswered{}, errNoAsking
	}
	defer putsUp(ctx)()
	q.ID = a.askIDs.Add(1)
	reply := make(chan AskAnswered, 1)
	a.events <- func() {
		a.replies[q.ID] = reply
		if q.Problem != "" {
			// Asked again after what was given failed: so the log says.
			log.Printf("%s: %s", q.Title, q.Problem)
		}
		a.pose(q)
	}
	select {
	case ans := <-reply:
		if !ans.Yes {
			return ans, errDeclined
		}
		return ans, nil
	case <-ctx.Done():
		a.events <- func() { a.dropAsk(q.ID) }
		return AskAnswered{}, ctx.Err()
	}
}

// askStays shows q until dropAsk, on the program's goroutine, and has then
// hear each answer there. A no closes it.
func (a *app) askStays(q Ask, then func(AskAnswered)) uint64 {
	q.ID, q.Stays = a.askIDs.Add(1), true
	if a.staying == nil {
		a.staying = map[uint64]func(AskAnswered){}
	}
	a.staying[q.ID] = then
	a.pose(q)
	return q.ID
}

// askChanges changes the question id, one that stays, and reports whether it
// is open still.
func (a *app) askChanges(id uint64, change func(q *Ask)) bool {
	for i := range a.st.Asks {
		if q := &a.st.Asks[i]; q.ID == id {
			was := q.Problem
			change(q)
			if q.Problem != "" && q.Problem != was {
				log.Printf("%s: %s", q.Title, q.Problem)
			}
			return true
		}
	}
	return false
}

// stayAnswered gives an answer to a question that stays, and reports whether
// it was to one.
func (a *app) stayAnswered(in AskAnswered) bool {
	then, ok := a.staying[in.ID]
	if !ok {
		return false
	}
	if !in.Yes && !in.Ticking {
		a.dropAsk(in.ID)
	}
	then(in)
	return true
}

func (a *app) dropAsk(id uint64) {
	delete(a.replies, id)
	delete(a.staying, id)
	for i, q := range a.st.Asks {
		if q.ID == id {
			a.st.Asks = append(a.st.Asks[:i:i], a.st.Asks[i+1:]...)
			return
		}
	}
}

// asker answers the remote package's questions through the window.
type asker struct {
	a *app
	// name is the machine being connected to, whose log and dial a
	// notice belongs to.
	name machines.ID
	// asked says a password was asked for on this connection already,
	// so asking again means the last one was refused.
	asked *bool
	// kept is what the user typed or picked to sign in with on this
	// connection, kept in the secrets once it connects. Nil for an
	// asker whose answers are kept nowhere, as the one unlocking the
	// secrets themselves.
	kept *signIns
	// savedFor is, while the secrets are opened for a sign-in, what they
	// are opened for, which the passphrase's question names first.
	savedFor *AskFact
	// typed is a password typed with the address, user:password@host,
	// tried first, before the secrets and before asking. Nil for none.
	typed *typedPass
}

// typedPass is a password typed with the address, as one connection
// tries it.
type typedPass struct {
	pass string
	// tried says it was given to the server, and last that it was the
	// last password given: refused, another is asked for after it.
	tried, last bool
}

// refused reports whether the server turned the typed password down.
func (t *typedPass) refused() bool { return t != nil && t.tried && !t.last }

// typing is q, trying typed first.
func (q asker) typing(typed *typedPass) asker {
	q.typed = typed
	return q
}

// opening is q, asking for the passphrase that opens the secrets for
// saved, nil for none.
func (q asker) opening(saved *AskFact) asker {
	q.savedFor = saved
	return q
}

// newAsker asks the user what one connection to name needs to know.
func newAsker(a *app, name machines.ID) asker { return asker{a: a, name: name, asked: new(bool)} }

// keeping is q, keeping what is typed or picked in kept.
func (q asker) keeping(kept *signIns) asker {
	q.kept = kept
	return q
}

// Passphrase implements [remote.Ask].
func (q asker) Passphrase(ctx context.Context, key remote.LockedKey) (string, error) {
	// The one the secrets keep, the first time round: one the key has
	// just refused is worth nothing twice.
	if key.Wrong == 0 {
		kept := make(chan string, 1)
		select {
		case q.a.events <- func() { kept <- q.a.passphraseInHand(key.Path) }:
		case <-ctx.Done():
			return "", ctx.Err()
		}
		select {
		case pass := <-kept:
			if pass != "" {
				return pass, nil
			}
		case <-ctx.Done():
			return "", ctx.Err()
		}
		// Kept in the secrets, which are locked: they are asked to open
		// first, and the passphrase comes from them.
		if q.unlockFor(ctx, hintOf("key", key.Path), AskFact{Label: "Saved for", Name: keyName(key.Path), Note: keyNote(key.Path)}) {
			if pass := q.inHand(ctx, func() string { return q.a.passphraseInHand(key.Path) }); pass != "" {
				return pass, nil
			}
		}
	}
	// The key by its file's name, in bold, with its comment and, where it
	// is not ~/.ssh, its folder under it. Opening the secrets, the
	// question says what for first, and that this key opens them.
	this := AskFact{Label: "Key", Name: keyName(key.Path), Note: keyNote(key.Path)}
	q2 := Ask{Title: "Unlock SSH key", Icon: "key-round", Facts: []AskFact{this}, Prompts: []string{"Passphrase"}, Secret: []bool{true}, Yes: "Unlock"}
	if q.savedFor != nil {
		this.Label = "Opened by"
		q2.Title, q2.Facts = "Unlock your secrets", []AskFact{*q.savedFor, this}
	}
	if key.Wrong > 0 {
		q2.Problem = "That passphrase didn't open it. Try again."
	}
	return q.askSecret(ctx, q2, "Save this passphrase in the secrets", signIn{file: key.Path})
}

// keyName is a key file's name, as a question says it.
func keyName(path string) string { return filepath.Base(path) }

// keyFolder is the folder a key file is in, for a question, home as ~,
// and "" for the usual one, ~/.ssh.
func keyFolder(path string) string {
	dir := filepath.Dir(path)
	if home, err := os.UserHomeDir(); err == nil {
		if same, err := filepath.Rel(filepath.Join(home, ".ssh"), dir); err == nil && same == "." {
			return ""
		}
		if rel, err := filepath.Rel(home, dir); err == nil && !strings.HasPrefix(rel, "..") {
			dir = filepath.Join("~", rel)
		}
	}
	return dir
}

// keyComment is the comment a key was made with, as its public half
// keeps it, or "". The private half keeps it too, but locked, where a
// question for its passphrase can't read it.
func keyComment(path string) string {
	data, err := os.ReadFile(path + ".pub")
	if err != nil {
		return ""
	}
	line, _, _ := strings.Cut(string(data), "\n")
	fields := strings.Fields(line)
	if len(fields) < 3 {
		return ""
	}
	return strings.Join(fields[2:], " ")
}

// keyNote is what a question says under a key's name: its comment, and
// its folder where that is not ~/.ssh.
func keyNote(path string) string {
	var parts []string
	for _, p := range []string{keyComment(path), keyFolder(path)} {
		if p != "" {
			parts = append(parts, p)
		}
	}
	return strings.Join(parts, " · ")
}

// Password implements [remote.Ask].
func (q asker) Password(ctx context.Context, user, host string) (string, error) {
	return q.password(ctx, user, host, "")
}

// password is the password for user at host: the one typed with the
// address, the very first time; the one the secrets keep for the login,
// the first time after; or else asked for, with an offer
// to keep it there. said is what the server said with its question, if
// anything.
func (q asker) password(ctx context.Context, user, host, said string) (string, error) {
	// Asked again, the last one was refused, and the question says so
	// rather than opening again with no word of why.
	login := user + "@" + host
	text := said
	if t := q.typed; t != nil {
		if t.pass != "" && !t.tried {
			// The one typed with the address, the very first time.
			t.tried, t.last = true, true
			return t.pass, nil
		}
		t.last = false
	}
	if q.asked != nil {
		if *q.asked || q.typed.refused() {
			text = strings.TrimSpace("Invalid password. " + said)
		}
		if !*q.asked && q.kept != nil {
			// The one the secrets keep for this login, the first time
			// round. Refused, the question that follows says so.
			*q.asked = true
			pass, refused := q.savedPassword(ctx, login)
			if pass != "" {
				return pass, nil
			}
			if !refused && q.unlockFor(ctx, hintOf("login", login), AskFact{Label: "Saved for", Name: login, Note: "its password"}) {
				if pass, _ := q.savedPassword(ctx, login); pass != "" {
					return pass, nil
				}
			}
		}
		*q.asked = true
	}
	ask := Ask{Title: "Sign in to " + login, Icon: "log-in", Text: text, Prompts: []string{"Password"}, Secret: []bool{true}, Yes: "Sign in"}
	return q.askSecret(ctx, ask, "Save this password in the secrets", signIn{login: login, user: user})
}

// Question implements [remote.Ask]. The server's own words are shown as
// its, under a title in the window's words, so a server cannot pass its
// question off as the window's.
func (q asker) Question(ctx context.Context, rq remote.Question) ([]string, error) {
	var said []string
	for _, s := range []string{rq.Name, rq.Instruction} {
		if s = strings.TrimSpace(s); s != "" {
			said = append(said, s)
		}
	}
	text := ""
	if len(said) > 0 {
		text = "The server says: " + strings.Join(said, " ")
	}
	// A password asked for this way is the login's password, as asked
	// for in the plain way: kept in the secrets, and offered to keep.
	host := loginHost(rq.Host)
	if passwordQuestion(rq) {
		pass, err := q.password(ctx, rq.User, host, text)
		if err != nil {
			return nil, err
		}
		return []string{pass}, nil
	}
	secret := make([]bool, len(rq.Echo))
	for i, e := range rq.Echo {
		secret[i] = !e
	}
	ans, err := q.a.ask(ctx, Ask{Title: rq.User + "@" + host + " asks", Icon: "log-in", Text: text, Prompts: rq.Prompts, Secret: secret, Yes: "Answer"})
	if err != nil {
		return nil, err
	}
	return ans.Answers, nil
}

// passwordQuestion reports whether rq asks for a password alone: one
// answer, hidden as it is typed, its prompt naming a password, and not a
// code of the moment, which is never the same twice.
func passwordQuestion(rq remote.Question) bool {
	if len(rq.Prompts) != 1 || len(rq.Echo) != 1 || rq.Echo[0] {
		return false
	}
	p := strings.ToLower(rq.Prompts[0])
	if !strings.Contains(p, "password") {
		return false
	}
	for _, w := range []string{"code", "token", "otp", "one-time", "verification", "new password", "again", "retype", "confirm"} {
		if strings.Contains(p, w) {
			return false
		}
	}
	return true
}

// loginHost is a host and port as a login names it: the port left out
// where it is SSH's own, 22, as the plain password question names it.
func loginHost(hostPort string) string {
	host, port, err := net.SplitHostPort(hostPort)
	if err != nil || port != "22" {
		return hostPort
	}
	return host
}

// TrustHostKey implements [remote.Ask].
func (q asker) TrustHostKey(ctx context.Context, k remote.HostKey) (bool, error) {
	who := k.Addr
	if k.Shown != "" {
		who = k.Shown
	}
	if len(k.Was) > 0 {
		return q.trustChangedKey(ctx, who, k)
	}
	text := fmt.Sprintf("%s is new to this computer. Its %s key has the fingerprint %s. Connect only if that matches the one its owner gave you.",
		who, k.Type(), k.Fingerprint())
	// Careful: it opens on Cancel, as the one question where yes by
	// reflex is the answer that cannot be taken back.
	ans, err := q.a.ask(ctx, Ask{Title: "Trust this server?", Text: text, Yes: "Trust and Connect", Careful: true, Icon: "shield-alert"})
	if errors.Is(err, errDeclined) {
		return false, nil
	}
	return err == nil && ans.Yes, err
}

// trustChangedKey asks whether to replace the host key known_hosts records for who with the one it presents now.
func (q asker) trustChangedKey(ctx context.Context, who string, k remote.HostKey) (bool, error) {
	var was []string
	for _, old := range k.Was {
		o := remote.HostKey{Key: old}
		was = append(was, o.Type()+" key "+o.Fingerprint())
	}
	text := fmt.Sprintf("The host key for %s has changed. This computer knows it by its %s. "+
		"It now presents the %s key %s. "+
		"A rebuilt server gets a new key. So does a connection someone is listening in on. "+
		"Accept the new key only if the server's owner confirms its fingerprint.",
		who, strings.Join(was, " and its "), k.Type(), k.Fingerprint())
	ans, err := q.a.ask(ctx, Ask{Title: "Host key changed", Text: text, Yes: "Replace Key and Connect", Danger: true, Icon: "shield-alert"})
	if errors.Is(err, errDeclined) {
		return false, nil
	}
	return err == nil && ans.Yes, err
}

// saveServer saves a server in the book, and says so.
func (a *app) saveServer(in SaveServer) error {
	if a.book == nil {
		return fmt.Errorf("kakel: the saved servers could not be read")
	}
	// The key it had, to keep the one it has only when that changed.
	var hadKey string
	if old, ok := a.book.Lookup(in.Under); ok && in.Under != "" && len(old.Identities) > 0 {
		hadKey = old.Identities[0]
	}
	// Everything open on it goes by its ID, so a new name is only a
	// new name.
	if err := a.book.Put(in.Host, in.Under); err != nil {
		return err
	}
	a.st.Saved = a.book.Hosts()
	if h, ok := a.book.Lookup(in.Host.Name); ok {
		a.rejoinSaved(machines.ID(h.ID))
	}
	// Its files say what goes wrong by its name, the new one.
	if h, ok := a.book.Lookup(in.Host.Name); ok {
		a.savedInPane(in.Pane, machines.ID(h.ID))
		if in.Connect {
			defer a.handle(OpenOn{Machine: machines.ID(h.ID)})
		}
		if f, ok := a.machines.Get(machines.ID(h.ID)).Files.(interface{ Renamed(string) }); ok {
			f.Renamed(h.Name)
		}
		// The server list takes no field it does not know, so the
		// profile its new terminal runs is kept with the profiles.
		if a.settings != nil && a.serverShellsNow()[h.ID] != in.Shell {
			if err := a.putServerShell(h.ID, in.Shell); err != nil {
				a.failed("Server saved, but its shell wasn't", err.Error())
			}
		}
	}
	// Its key is kept, to be offered for the next server: a key chosen
	// now, not one it had and was saved with again untouched, which
	// would move to the front of the list for nothing.
	if len(in.Host.Identities) > 0 && in.Host.Identities[0] != hadKey && a.settings != nil {
		if err := a.settings.KeepKey(in.Host.Identities[0], mostKeptKeys); err != nil {
			a.failed("Server saved, but its key wasn't added to saved keys", err.Error())
		}
		a.st.KeyFiles = a.settings.Keys()
	}
	a.worked("Saved "+in.Host.Name, in.Host.Target(), "")
	return nil
}

// removeServer forgets the saved server with ID name.
func (a *app) removeServer(name machines.ID) error {
	if a.book == nil {
		return fmt.Errorf("kakel: the saved servers could not be read")
	}
	called := a.machines.Name(name)
	if err := a.book.RemoveID(string(name)); err != nil {
		return err
	}
	a.st.Saved = a.book.Hosts()
	unfiled := a.unfileServer(name)
	a.forgetFavourites(name)
	a.keepWindowNames(name, nil)
	a.closeMachinePanes(name)
	a.dropProfilesOn(name, called)
	a.dropFoundOn(name, called)
	if a.settings != nil && slices.Contains(a.st.NoDisconnectAsk, name) {
		if err := a.settings.PutDisconnectAsk(string(name), true); err != nil {
			log.Printf("removing %s: %v", oneLine(called), err)
		}
		a.st.NoDisconnectAsk = noAskOf(a.settings)
	}
	// Named still by what is left of it, until that goes.
	a.machines.Removed(name, called)
	// What the window holds under the name goes with it, as the
	// question said: a dial on its way, a window, a connection.
	switch {
	case a.machines.Get(name).Dropped:
		// Its connection went already: what it left goes too, the offer
		// to reconnect, which would bring it back, and a reconnect on
		// its way.
		a.giveUp(name)
		a.clearMachine(name)
	case a.giveUp(name):
	case a.machines.Get(name).Window != nil:
		return errors.Join(a.disconnectWindow(name), unfiled)
	case a.machines.Get(name).Conn != nil:
		// On purpose: no dropped row kept for it to reconnect from.
		a.machines.At(name).LetGo = true
		a.machines.LetGoOfRiders(a.machines.Get(name).Conn)
		return errors.Join(a.machines.Get(name).Conn.Close(), unfiled)
	}
	if unfiled != nil {
		return fmt.Errorf("%s was removed, but not from its folder: %w", called, unfiled)
	}
	a.worked("Removed "+called, "", "")
	return nil
}

// connOf is the connection to machine to open something on, and
// whether there is one. One to a saved server changed since, to another
// address or another setting for the SSH agent, is to where it was:
// opening on it is refused, saying to disconnect it first.
func (a *app) connOf(machine machines.ID) (*remote.Conn, bool, error) {
	c := a.machines.Get(machine).Conn
	if c == nil {
		return nil, false, nil
	}
	if err := a.machines.SavedOtherwise(machine); err != nil {
		return nil, true, err
	}
	return c, true, nil
}

// savedWindowAt is the saved window a typed target names by its address:
// with the port it serves on, when one is typed, or by the address
// alone when none is. One typed with a user is an SSH login, as a
// window has none.
func (a *app) savedWindowAt(cfg remote.Config) (remote.Host, bool) {
	if a.book == nil || cfg.Host == "" || cfg.User != "" {
		return remote.Host{}, false
	}
	for _, h := range a.book.Hosts() {
		if !h.Window || !sameHost(h.Address, cfg.Host) {
			continue
		}
		if cfg.Port == 0 || h.ServeAddr() == net.JoinHostPort(h.Address, strconv.Itoa(cfg.Port)) {
			return h, true
		}
	}
	return remote.Host{}, false
}

// say puts text on the status line for what, beside the rest said
// there, or takes what it said away with text empty.
func (a *app) say(what, text string) {
	if text == "" {
		delete(a.saying, what)
	} else {
		a.saying[what] = text
	}
	a.showStatus()
}

// sameHost is whether two addresses name the same host: names in any
// case, and IP addresses however they are spelled, in brackets or not.
func sameHost(a, b string) bool {
	a, b = strings.Trim(a, "[]"), strings.Trim(b, "[]")
	if ipA, ipB := net.ParseIP(a), net.ParseIP(b); ipA != nil && ipB != nil {
		return ipA.Equal(ipB)
	}
	return strings.EqualFold(a, b)
}

// showStatus says on the status line what is going on in the
// background: the connections on their way, all of them, so one that
// lands does not clear the line while another is still being made;
// the images on their way; and the jobs running.
func (a *app) showStatus() {
	var names []string
	for _, id := range a.machines.Dialing() {
		names = append(names, a.machines.Name(id))
	}
	var said []string
	switch len(names) {
	case 0:
	case 1:
		said = append(said, "Connecting to "+names[0]+"…")
	default:
		said = append(said, "Connecting to "+strings.Join(names[:len(names)-1], ", ")+" and "+names[len(names)-1]+"…")
	}
	switch {
	case a.sending == 1:
		said = append(said, "Sending an image to "+a.sendingTo+"…")
	case a.sending > 1:
		said = append(said, fmt.Sprintf("Sending %d images…", a.sending))
	}
	for _, key := range slices.Sorted(maps.Keys(a.saying)) {
		said = append(said, a.saying[key])
	}
	a.st.Status = strings.Join(append(said, a.jobLines...), "  ·  ")
}
