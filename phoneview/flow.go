package phoneview

import (
	"context"
	"errors"
	"log"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/marrasen/gunim"

	"github.com/marrasen/kakel/look"
	"github.com/marrasen/kakel/network"
	"github.com/marrasen/kakel/phoneconn"
	"github.com/marrasen/kakel/screen"
	"github.com/marrasen/kakel/serve"
	"github.com/marrasen/kakel/session"
)

// Config is what the page is made with.
type Config struct {
	// Conns are the page's connections, which Run runs.
	Conns *phoneconn.Conns
	// Theme is what the page is drawn in, and Touch says a finger works
	// it.
	Theme look.Themed
	Touch bool
	// Secret is the pairing secret from the page's address, "" for none,
	// and DropSecret takes it off the address. Neither is ever logged or
	// kept.
	Secret     string
	DropSecret func()
	// Secrets has each pairing secret the address is given while the page
	// is open, as the browser opens a code scanned in the same tab.
	Secrets <-chan string
	// Back has word as the browser's own Back is pressed, and OnTerminal
	// is told as a terminal comes to fill the page, and goes: the browser
	// is given a step of its history to go back from.
	Back       <-chan struct{}
	OnTerminal func(open bool)
	// TextSize is the size of the terminal's text chosen last, 0 for
	// none, and SaveTextSize keeps the size chosen now.
	TextSize     float32
	SaveTextSize func(size float32)
	// Logf logs, nil for log.Printf. Nothing it is given has a secret.
	Logf func(format string, args ...any)
	// Drawn is called as the first frame is drawn, and OnState with each
	// state the page shows.
	Drawn   func()
	OnState func(State)
	// Shells holds the terminal's shell by its State.Term.Key, for a
	// test build to read what it shows; nil for one of the page's own.
	Shells *screen.Shells
}

// The intents of the view.
type (
	// PINTyped is a PIN typed on the PIN's screen.
	PINTyped struct{ PIN string }
	// PINAsked shows the PIN's screen, and PINLeft goes back from it to the
	// list.
	PINAsked struct{}
	PINLeft  struct{}
	// OpenTerm takes over the terminal ID of the computer Comp, and
	// NewTerm opens a new one there.
	OpenTerm struct{ Comp, ID string }
	NewTerm  struct{ Comp string }
	// Back goes back from the terminal to the list.
	Back struct{}
	// Retry tries the computer Comp again now, and Connect connects to one
	// that rests.
	Retry   struct{ Comp string }
	Connect struct{ Comp string }
	// TextSized makes the terminal's text step larger, or smaller.
	TextSized struct{ Step float32 }
)

// outputArrived says the terminal's program wrote.
type outputArrived struct{}

// copied is text a terminal's program copied, for the clipboard.
type copied struct{ text string }

// notCopiedFor is how long the terminal's line says a copy failed.
const notCopiedFor = 8 * time.Second

// topic is what the page is published on.
const topic = "phone"

// The size of the terminal's text: to begin with, the least and most.
const (
	firstText, leastText, mostText float32 = 13, 8, 28
)

// Run shows the page in w, and runs its connections, until ctx ends or the
// window closes.
func Run(ctx context.Context, w *gunim.Window, cfg Config) error {
	if cfg.Logf == nil {
		cfg.Logf = log.Printf
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	shells := cfg.Shells
	if shells == nil {
		shells = screen.NewShells()
	}
	f := &flow{cfg: cfg, ctx: ctx, conns: cfg.Conns, c: w.Client(), shells: shells,
		posts: make(chan func(), 16), wrote: make(chan struct{}, 1), secret: cfg.Secret}
	f.st.TextSize = textIn(cfg.TextSize)
	defer f.closeTerm()
	go func() {
		if err := f.conns.Run(ctx); err != nil && !errors.Is(err, context.Canceled) {
			cfg.Logf("kakel's page: %v", err)
		}
	}()
	if f.secret != "" {
		f.conns.Pair(f.secret)
	}
	gunim.RegisterView(w, topic, func(st State) *pageView { return newPageView(f.shells, cfg, st) }, (*pageView).update)
	gunim.RegisterPatch(w, topic, func(p *pageView, _ outputArrived, u *gunim.UI) { p.output.Arrived(u) })
	gunim.RegisterPatch(w, topic, func(_ *pageView, c copied, u *gunim.UI) { u.SetClipboard(c.text) })
	f.make(time.Now())
	if err := f.c.Mount(gunim.Root, topic, topic, f.st, topic); err != nil {
		return err
	}
	f.told()
	return f.run()
}

// textIn is size as the size of the terminal's text can be.
func textIn(size float32) float32 {
	if !(size > 0) {
		return firstText
	}
	return min(max(size, leastText), mostText)
}

// flow is the program's half of the page, on its own goroutine but for
// what says otherwise.
type flow struct {
	cfg    Config
	ctx    context.Context
	conns  *phoneconn.Conns
	c      gunim.Client
	shells *screen.Shells
	st     State
	posts  chan func()
	wrote  chan struct{}
	// secret is the pairing secret, and dropped says it is off the
	// page's address.
	secret  string
	dropped bool
	// pin is what the PIN's screen does now: the computers given a PIN,
	// which it is checked at, since when, the first PIN chosen while the
	// same is asked for again, and whether the person asked for the
	// screen from the list.
	checking map[string]bool
	checkAt  time.Time
	// checkWoken says the flow is woken as checkLeast is over.
	checkWoken bool
	chosen     string
	// pairing says the PIN given is one chosen, as the browser pairs.
	pairing bool
	asked   bool
	// askers are the computers that ask for the PIN, kept while they
	// reconnect: a wait over, or a PIN given, reconnects them.
	askers map[string]bool
	// wrong counts the wrong PINs heard of, by computer, to shake the
	// dots once for each.
	wrong map[string]int
	// copyNote is what the terminal's line says of a copy the browser
	// refused, once: saidCopy says it was said.
	copyNote string
	saidCopy bool
	shake    int
	// differ says the two PINs chosen differed, until one is typed.
	differ bool
	// taken counts the PINs typed, for PIN.Taken.
	taken int
	// term is the terminal open, nil for none, and gen counts them.
	term *liveTerm
	gen  int
	// view is the page's connections as last read.
	view phoneconn.View
}

// liveTerm is the terminal open.
type liveTerm struct {
	comp string
	// open is it as the computer last said it, its ID "" until a new one is
	// named.
	open serve.Open
	key  string
	sess session.Session
	sh   *screen.Shell
	// taking says it is being taken over, or opened; says is what is wrong
	// with it, "" while it works.
	taking bool
	says   string
	// on is the connection it was last taken over or opened on, and
	// failed says taking it over there failed: it is tried again on the
	// computer's next connection, as when the one it was taken over on
	// went under it, the computer hanging up to ask the PIN again.
	on     *serve.Window
	failed bool
	// title is what its program last called it, and told says the
	// computer was told it shows.
	title string
	told  bool
}

// run does what comes, until the window closes.
func (f *flow) run() error {
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	for {
		select {
		case <-f.ctx.Done():
			return nil
		case <-f.conns.Changed():
		case <-tick.C:
		case do := <-f.posts:
			do()
		case <-f.wrote:
			if err := f.c.Patch(topic, outputArrived{}); err != nil {
				return err
			}
			continue
		case <-f.cfg.Back:
			f.back(false)
		case s := <-f.cfg.Secrets:
			f.newSecret(s)
		case e, ok := <-f.c.Intents():
			if !ok {
				return nil
			}
			f.intent(e.Intent)
		}
		f.make(time.Now())
		f.tendTerm()
		if err := f.c.Publish(topic, f.st); err != nil {
			return err
		}
		f.told()
	}
}

// told tells the program round the page what it shows.
func (f *flow) told() {
	if f.cfg.OnState != nil {
		f.cfg.OnState(f.st)
	}
}

// post has the flow's goroutine do something.
func (f *flow) post(do func()) {
	select {
	case f.posts <- do:
	case <-f.ctx.Done():
	}
}

// intent does what the person asked.
func (f *flow) intent(in gunim.Intent) {
	switch in := in.(type) {
	case gunim.ClipboardFailed:
		// Never what was copied: only why it wasn't.
		f.cfg.Logf("kakel's page: the clipboard could not be written: %s", in.Reason)
		if !f.saidCopy {
			// Said once: a browser that refuses one copy refuses them all.
			f.saidCopy, f.copyNote = true, notCopiedSays
			time.AfterFunc(notCopiedFor, func() { f.post(func() { f.copyNote = "" }) })
		}
	case PINTyped:
		f.typed(in.PIN)
	case PINAsked:
		f.asked = true
	case PINLeft:
		f.asked = false
	case OpenTerm:
		f.openTerm(in.Comp, in.ID)
	case NewTerm:
		f.newTerm(in.Comp)
	case Back:
		f.back(true)
	case Retry:
		f.conns.Retry(in.Comp)
	case Connect:
		f.conns.Want(in.Comp)
	case TextSized:
		size := textIn(f.st.TextSize + in.Step)
		if size != f.st.TextSize {
			f.st.TextSize = size
			if f.cfg.SaveTextSize != nil {
				f.cfg.SaveTextSize(size)
			}
		}
	}
}

// typed takes a PIN typed: given to the computers that ask for it, or
// chosen, twice, as the browser pairs.
func (f *flow) typed(pin string) {
	f.taken++
	switch f.st.PIN.Mode {
	case PINChoose:
		if !serve.PhonePINRight(pin) {
			f.shake++
			return
		}
		f.chosen, f.differ = pin, false
	case PINAgain:
		if pin != f.chosen {
			f.cfg.Logf("kakel's page: the two PINs chosen differ")
			f.chosen, f.differ = "", true
			f.shake++
			return
		}
		f.chosen = ""
		f.pairing, f.checkAt, f.checkWoken = true, time.Now(), false
		f.checking = f.kindsOf(phoneconn.ChoosePIN)
		f.conns.ChoosePIN(pin)
	default:
		f.checking, f.checkAt, f.checkWoken = f.kindsOf(phoneconn.AsksPIN, phoneconn.Wait), time.Now(), false
		for id := range f.kindsOf(phoneconn.Connecting) {
			if f.askers[id] {
				// Connecting again after a wait: given the PIN too.
				f.checking[id] = true
			}
		}
		f.conns.PIN(pin)
	}
}

// kindsOf is the computers that stand as one of kinds now.
func (f *flow) kindsOf(kinds ...phoneconn.Kind) map[string]bool {
	out := map[string]bool{}
	for _, c := range f.view.Computers {
		if slices.Contains(kinds, c.State.Kind) {
			out[c.ID] = true
		}
	}
	return out
}

// newSecret pairs with s, a secret come to the address while the page is
// open: a browser paired already chooses a new PIN with it too.
func (f *flow) newSecret(s string) {
	if s == "" || s == f.secret {
		return
	}
	f.secret, f.dropped = s, false
	f.differ, f.chosen = false, ""
	f.conns.Pair(s)
	if f.term != nil {
		// The code is for the PIN: the list, and the PIN's screen, come
		// first.
		f.back(false)
	}
}

// dropSecret takes the secret off the page's address, once: a copy of the
// page on the home screen is better without it.
func (f *flow) dropSecret() {
	if f.secret != "" && !f.dropped && f.cfg.DropSecret != nil {
		f.dropped = true
		f.cfg.DropSecret()
	}
}

// checkFor is how long a PIN given is waited on before the screen asks
// again.
const checkFor = 30 * time.Second

// checkLeast is how long Checking the PIN… shows at least, so it is
// read, not a flash.
const checkLeast = 300 * time.Millisecond

// make makes the state from the connections, at now.
func (f *flow) make(now time.Time) {
	v := f.conns.View()
	f.view = v
	closed := false
	for _, c := range v.Computers {
		closed = closed || c.State.Kind == phoneconn.Unpaired && c.State.Wrong
	}
	if v.InWithout && !v.Paired || closed {
		// Paired before, or the step closed: nothing more needs the
		// secret.
		f.dropSecret()
	}
	phone := v.Phone
	var asking, choosing, open, unpaired, soon, used, busy int
	if f.wrong == nil {
		f.wrong = map[string]int{}
	}
	if f.askers == nil {
		f.askers = map[string]bool{}
	}
	cards := make([]Card, 0, len(v.Computers))
	for _, c := range v.Computers {
		name := nameOf(c)
		card := Card{ID: c.ID, Name: name, Says: says(c, name, phone, now)}
		s := c.State
		switch s.Kind {
		case phoneconn.Open:
			open++
			card.Open, card.Dot = true, DotOn
			for _, o := range c.Opens {
				if o.Kind != serve.OpenTerminal || o.Window {
					continue
				}
				card.Terms = append(card.Terms, Row{ID: o.ID, Title: termTitle(o), End: termEnd(o)})
			}
		case phoneconn.Connecting:
			card.Dot = DotBusy
			busy++
		case phoneconn.Lost, phoneconn.Busy, phoneconn.Behind:
			card.Dot = DotBusy
			card.Link, card.LinkWords = LinkRetry, retryNow
		case phoneconn.AsksPIN, phoneconn.Wait, phoneconn.Locked:
			asking++
			card.Dot = DotAsks
			if s.Kind != phoneconn.Locked {
				card.Link, card.LinkWords = LinkPIN, typePIN
			}
		case phoneconn.ChoosePIN:
			choosing++
			card.Dot = DotAsks
		case phoneconn.Failed:
			// The secret was right, and not saved there: nothing was
			// counted, and the person tries again.
			card.Dot = DotAsks
			card.Link, card.LinkWords = LinkRetry, retryNow
		case phoneconn.Unpaired:
			switch {
			case s.Soon:
				soon++
				card.Dot = DotBusy
			case s.Wrong, f.secret != "" && !v.Paired:
				// Refused, or not asked for, as the step that took
				// it has closed.
				used++
			}
			unpaired++
		case phoneconn.Resting:
			card.Link, card.LinkWords = LinkConnect, connect
		case phoneconn.EverythingOff, phoneconn.NotAllowed, phoneconn.Old, phoneconn.OtherVersion, phoneconn.Offline:
			card.Link, card.LinkWords = LinkRetry, retryNow
			if s.Kind == phoneconn.Offline {
				card.Link = LinkNone
			}
		}
		switch s.Kind {
		case phoneconn.AsksPIN, phoneconn.Wait, phoneconn.Locked:
			if !f.askers[c.ID] && s.Kind == phoneconn.AsksPIN && f.term != nil && f.term.comp == c.ID {
				// The terminal on the screen waits for this PIN, as after
				// kakel there restarted: it is asked, as if its link was
				// tapped.
				f.asked = true
			}
			f.askers[c.ID] = true
		case phoneconn.Connecting:
		default:
			delete(f.askers, c.ID)
		}
		pinKind := s.Kind == phoneconn.AsksPIN || s.Kind == phoneconn.Wait
		if pinKind && s.Wrong && f.wrong[c.ID] != s.Tries+1 {
			// A wrong PIN heard of anew, with a wait or not: the dots
			// shake once, and not again as the wait ends.
			f.wrong[c.ID] = s.Tries + 1
			f.shake++
		} else if !pinKind || !s.Wrong {
			delete(f.wrong, c.ID)
		}
		cards = append(cards, card)
	}
	f.st.Cards = cards
	f.st.Empty, f.st.Under = "", ""
	switch {
	case len(cards) > 0:
	case v.Hub.Answered:
		f.st.Empty, f.st.Under = noneTitle, noneSays(phone)
	default:
		f.st.Empty = lookingTitle
	}
	f.st.Hub, f.st.HubSays = "", ""
	if !v.Hub.Answered && v.Hub.Err != nil {
		if st, ok := errors.AsType[*phoneconn.HubStatusError](v.Hub.Err); ok && st.Status == 403 {
			f.st.Hub, f.st.HubSays = hubNotTitle, hubNotSays
		} else {
			f.st.Hub, f.st.HubSays = hubTitle, hubSays
		}
	}
	f.st.Note = ""
	if !v.KeyKept {
		f.st.Note = keptNothing
	}

	// The PIN: given and waited on, until the computers it was given to
	// have answered.
	if f.checking != nil {
		waiting := false
		for _, c := range v.Computers {
			if f.checking[c.ID] && c.State.Kind == phoneconn.Connecting {
				waiting = true
			}
		}
		switch since := now.Sub(f.checkAt); {
		case !waiting && since > checkLeast || since > checkFor:
			f.checking, f.pairing = nil, false
		case !waiting && !f.checkWoken:
			// Answered already: the page goes on as Checking has been
			// seen, not at the next tick.
			f.checkWoken = true
			time.AfterFunc(checkLeast-since+time.Millisecond, func() { f.post(func() {}) })
		}
	}
	for id := range f.askers {
		if !slices.ContainsFunc(v.Computers, func(c phoneconn.Computer) bool { return c.ID == id }) {
			delete(f.askers, id)
		}
	}
	if len(f.askers) == 0 && f.checking == nil {
		// Nothing asks for the PIN, nor reconnects to ask again, and none
		// given is checked: the screen asked for is done.
		f.asked = false
	}
	pairing := choosing > 0 || f.chosen != "" || f.pairing
	if !pairing {
		f.differ = false
	}
	pin := PIN{Title: pinTitle(phone), Forgot: forgotSays(phone), Shake: f.shake, Back: open > 0, Taken: f.taken}
	switch {
	case pairing:
		pin.Mode, pin.Title, pin.Says, pin.Back = PINChoose, chooseTitle, chooseSays, false
		switch {
		case f.pairing:
			pin.Mode, pin.Title, pin.Says = PINAgain, againTitle, checking
		case f.chosen != "":
			pin.Mode, pin.Title, pin.Says = PINAgain, againTitle, ""
		case f.differ:
			pin.Says = differSays
		}
	case f.checking != nil:
		pin.Says = checking
	default:
		pin.Says = f.pinSays(v, phone, now, &pin)
	}
	f.st.PIN = pin

	f.st.Unpaired, f.st.UnpairedSays = "", ""
	switch {
	case pairing, f.checking != nil:
		f.st.Screen = ScreenPIN
	case (asking > 0 || len(f.askers) > 0) && (open == 0 || f.asked):
		f.st.Screen = ScreenPIN
		// Up, it stays up as another computer comes in: it doesn't go
		// from under a PIN being typed. Back goes to the list.
		f.asked = true
	case unpaired > 0 && soon == 0 && open == 0 && busy == 0:
		f.st.Screen = ScreenUnpaired
		f.st.Unpaired, f.st.UnpairedSays = unpairedTitle, unpairedSays(phone)
		if used > 0 {
			f.st.Unpaired, f.st.UnpairedSays = usedTitle, usedSays(phone)
			f.dropSecret()
		}
	default:
		f.st.Screen = ScreenList
	}
}

// pinSays is what the PIN's screen says of the computers that ask for it:
// a lock, what became of the PIN typed, and the tries left before the lock
// from five. Where all of them wait a moment after a wrong PIN, it sets the
// wait on pin: the pad counts it down, and rests until it is over. Where one
// waits and another still takes the PIN, the keys don't rest, and what is
// typed goes to that one.
func (f *flow) pinSays(v phoneconn.View, phone string, now time.Time, pin *PIN) string {
	waiting := time.Time{}
	var lockers, askers []string
	// The fewest tries left of those that wait, and of those that ask.
	waitTries, askTries := -1, -1
	fewest := func(a, b int) int {
		if b >= 0 && (a < 0 || b < a) {
			return b
		}
		return a
	}
	wrong := false
	for _, c := range v.Computers {
		s := c.State
		switch s.Kind {
		case phoneconn.Locked:
			lockers = append(lockers, nameOf(c))
		case phoneconn.Wait, phoneconn.AsksPIN:
			wrong = wrong || s.Wrong
			if s.Kind == phoneconn.Wait && s.Until.After(now) {
				if s.Until.After(waiting) {
					waiting = s.Until
				}
				waitTries = fewest(waitTries, s.Tries)
				break
			}
			askers = append(askers, nameOf(c))
			askTries = fewest(askTries, s.Tries)
		}
	}
	switch {
	case len(askers) == 0 && waiting.After(now):
		pin.Until = waiting
		return triesLeft(waitTries)
	case len(askers) == 0 && len(lockers) > 0:
		pin.Locked = true
		return lockedSays(phone)
	}
	says := triesLeft(askTries)
	if wrong {
		says = wrongPIN(askTries)
	}
	if len(lockers) > 0 {
		// Locked at some, which the others haven't heard of yet: the PIN
		// still goes to those.
		says = strings.TrimSpace(says + " " + othersTake(lockers, askers))
	}
	return says
}

// The terminal.

// openTerm takes over the terminal id of the computer comp.
func (f *flow) openTerm(comp, id string) {
	c, ok := f.computer(comp)
	if !ok || c.Window == nil {
		return
	}
	o, ok := c.Window.OpenNamed(id)
	if !ok || f.term != nil && f.term.comp == comp && f.term.open.ID == id {
		return
	}
	f.closeTerm()
	f.term = &liveTerm{comp: comp, open: o}
	f.conns.Want(comp)
	f.conns.Keep(comp, o)
	f.attach(c.Window, o)
	if f.cfg.OnTerminal != nil {
		f.cfg.OnTerminal(true)
	}
}

// newTerm opens a new terminal on the computer comp, which goes in the
// phone's own window there.
func (f *flow) newTerm(comp string) {
	c, ok := f.computer(comp)
	if !ok || c.Window == nil {
		return
	}
	f.closeTerm()
	t := &liveTerm{comp: comp, taking: true, on: c.Window}
	f.term = t
	f.conns.Want(comp)
	f.gen++
	gen := f.gen
	w := c.Window
	cols, rows := f.size()
	go func() {
		sess, err := w.Open(cols, rows, func(a serve.Attached) {
			f.post(func() {
				if f.term == t && t.open.ID == "" {
					t.open = serve.Open{ID: a.ID, Host: a.Host, Kind: a.Kind}
					f.conns.Keep(comp, t.open)
				}
			})
		})
		f.post(func() { f.took(t, gen, sess, err, termNotOpen) })
	}()
	if f.cfg.OnTerminal != nil {
		f.cfg.OnTerminal(true)
	}
}

// size is the size a terminal is opened or taken over at, before the
// page lays it out: the size its screen here starts at. The page tells
// the computer a new size only when its own screen's changes, so a
// terminal taken over at any other size would keep it, on a page whose
// room fits the screen as it starts.
func (f *flow) size() (cols, rows int) { return screen.Cols, screen.Rows }

// attach takes over o on w, for the terminal open.
func (f *flow) attach(w *serve.Window, o serve.Open) {
	t := f.term
	t.taking, t.says, t.on, t.failed = true, "", w, false
	f.gen++
	gen := f.gen
	cols, rows := f.size()
	go func() {
		sess, err := w.Attach(o, cols, rows)
		f.post(func() { f.took(t, gen, sess, err, termNotTaken) })
	}()
}

// took takes the session opened for t, or what failed.
func (f *flow) took(t *liveTerm, gen int, sess session.Session, err error, failed string) {
	if f.term != t || gen != f.gen {
		if sess != nil {
			_ = sess.Close()
		}
		return
	}
	t.taking = false
	if err != nil {
		f.cfg.Logf("kakel's page: computer %s…: %s: %v", network.IDPrefix(t.comp), failed, err)
		t.says = failed + ": " + serve.Line(err.Error())
		t.failed = failed == termNotTaken
		return
	}
	t.sess = sess
	key := "t" + strconv.Itoa(gen)
	t.sh = screen.Open(sess, f.cfg.Theme.Palette, screen.Hooks{
		Output: func() {
			select {
			case f.wrote <- struct{}{}:
			default:
			}
		},
		Title: func(s string) { f.post(func() { t.title = s }) },
		Exit:  func() { f.post(func() { f.ended(t, gen) }) },
		// What a program copies (OSC 52) goes on the phone's clipboard,
		// as on the computer's own screen.
		Clipboard: func(text string) {
			f.post(func() {
				if f.term == t {
					_ = f.c.Patch(topic, copied{text})
				}
			})
		},
		Bell: func() {},
	})
	f.shells.Set(key, t.sh)
	if old := t.key; old != "" {
		f.shells.Set(old, nil)
	}
	t.key = key
	t.told = false
}

// ended takes the end of t's session: the program ended there, the
// terminal closed, or the connection was lost, which it is taken over
// again after.
func (f *flow) ended(t *liveTerm, gen int) {
	if f.term != t || gen != f.gen {
		return
	}
	t.sess = nil
	c, ok := f.computer(t.comp)
	switch {
	case !ok || c.Window == nil || c.State.Kind != phoneconn.Open:
		t.says = termLost
	default:
		if o, ok := c.Window.OpenNamed(t.open.ID); ok && o.Ended {
			t.says = termEnded
		} else if !ok {
			t.says = termGone
		} else {
			// Ended while the computer is there: as the connection went
			// under it a moment ago. Taken over again by tendTerm.
			t.says = termLost
		}
	}
}

// tendTerm keeps the terminal open taken over: again once its computer is
// reached after a lost connection, a sleep or a restart of kakel there.
func (f *flow) tendTerm() {
	t := f.term
	if t == nil {
		f.st.Term = nil
		return
	}
	c, ok := f.computer(t.comp)
	if ok && c.Window != nil && t.open.ID != "" {
		if o, ok := c.Window.OpenNamed(t.open.ID); ok {
			t.open = o
			f.conns.Keep(t.comp, o)
		}
	}
	if t.sess != nil && (!ok || c.Window == nil || c.Window != t.on) {
		// Its connection is gone, though the session hasn't ended by
		// itself yet, as one carried through a hub that stopped may not
		// for a while: the keys would go nowhere. Lost, and taken over
		// again once the computer is reached; the session's own end, when
		// it comes, is the one before.
		_ = t.sess.Close()
		t.sess, t.says = nil, termLost
		f.gen++
	}
	again := t.says == termLost || t.failed && c.Window != t.on
	if t.sess == nil && !t.taking && again && ok && c.State.Kind == phoneconn.Open {
		if o, ok := f.conns.Kept(t.comp); ok {
			t.open = o
			f.attach(c.Window, o)
		} else if c.Window.Heard() {
			t.says = termGone
		}
	}
	if t.sess != nil && !t.told && t.open.ID != "" {
		t.told = true
		f.conns.Showing(t.comp, []string{t.open.ID})
	}
	title := t.title
	if t.open.Label != "" {
		title = termTitle(t.open)
	}
	if title == "" {
		title = "Terminal"
	}
	says := t.says
	if t.failed && (!ok || c.State.Kind != phoneconn.Open || c.Window != t.on) {
		// Its connection went as it was taken over: lost, and taken over
		// again once the computer is reached.
		says = termLost
	}
	switch {
	case t.taking && t.key == "":
		says = termOpening
	case t.taking:
		says = termLost
	case says == termLost && ok && c.State.Kind != phoneconn.Open && c.State.Kind != phoneconn.Connecting:
		// Why it isn't reached, as the list says it.
		says = termLost + " " + say(c, f.view.Phone)
	}
	f.st.Term = &Term{Key: t.key, Comp: t.comp, Title: title, Says: says, Note: f.copyNote, Working: t.sess != nil && says == ""}
}

// say is what the list says of c.
func say(c phoneconn.Computer, phone string) string {
	return says(c, nameOf(c), phone, time.Now())
}

// back goes back to the list, and leaves the terminal running there.
// fromPage says the page went back, not the browser: its step of history
// is taken back too.
func (f *flow) back(fromPage bool) {
	if f.term == nil {
		return
	}
	f.closeTerm()
	f.st.Term = nil
	if fromPage && f.cfg.OnTerminal != nil {
		f.cfg.OnTerminal(false)
	}
}

// closeTerm lets go of the terminal open: it runs on, on its computer,
// with its own size again.
func (f *flow) closeTerm() {
	t := f.term
	if t == nil {
		return
	}
	f.term = nil
	f.gen++
	f.conns.Showing(t.comp, nil)
	f.conns.Forget(t.comp)
	if t.sess != nil {
		_ = t.sess.Close()
	}
	// The screen shows what it showed last as it slides away, and lets
	// go of it once it has gone.
	sh, key := t.sh, t.key
	time.AfterFunc(goneAfter, func() {
		if sh != nil {
			sh.Close()
		}
		if key != "" {
			f.post(func() { f.shells.Set(key, nil) })
		}
	})
}

// goneAfter is how long a terminal left is kept drawn, as its screen
// slides away.
const goneAfter = time.Second

// computer is the computer id, as last read.
func (f *flow) computer(id string) (phoneconn.Computer, bool) {
	for _, c := range f.view.Computers {
		if c.ID == id {
			return c, true
		}
	}
	return phoneconn.Computer{}, false
}
