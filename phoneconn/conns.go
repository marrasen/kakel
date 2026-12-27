package phoneconn

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/marrasen/kakel/network"
	"github.com/marrasen/kakel/serve"
)

// MostOpen is how many computers the page holds connections to at once.
// The hub lets one phone hold 16 streams (relay.WGPagePerPhone), and some
// are left for a connection that opens again before the hub has seen the
// one it replaces end.
const MostOpen = 12

// Config is what a Conns is made of. Only Net is needed.
type Config struct {
	// Net is the way to the hub.
	Net Net
	// Store is what the browser keeps, nil for nothing.
	Store Store
	// Hub is the hub's address for the page, as the browser's key and the
	// computers' names are kept for it.
	Hub string
	// Key is the browser's own key, nil for the one Key keeps in Store.
	Key ssh.Signer
	// Yield lets the browser draw while a computer's screen is read, as
	// serve.DialConfig's.
	Yield func()
	// Browser names the browser, as Firefox, for the computer that pairs
	// it to show the user.
	Browser string
	// Logf logs, nil for log.Printf. Nothing it is given has a secret.
	Logf func(format string, args ...any)

	// Most is how many computers are connected at once, 0 for MostOpen.
	Most int
	// Poll is how often the hub's list is asked for while the page is in
	// sight, 0 for every 15 seconds.
	Poll time.Duration
	// First and Longest are the shortest and the longest wait before a
	// computer is tried again, 0 for 1 and 30 seconds. Each try waits
	// twice the one before.
	First, Longest time.Duration
	// Patience is how long reaching a computer and signing in may take, 0
	// for 30 seconds.
	Patience time.Duration
	// Asleep is how long a connection may be silent as the page comes
	// back into sight before it is taken for lost, 0 for 3 seconds.
	Asleep time.Duration
	// Away is how long the page may be out of sight before its connections
	// are closed, 0 for a minute. They open again as it is back.
	Away time.Duration
}

// Hub is how the hub stands, as the page last asked it for its list.
type Hub struct {
	// Answered says it answered the last time it was asked, and At is when
	// it answered last, zero for never.
	Answered bool
	At       time.Time
	// Err is why it didn't answer the last time: a *HubStatusError for a
	// hub that refused, as one that no longer shows kakel to this phone
	// refuses with 403.
	Err error
}

// Computer is one computer the phone may use, as the page draws it.
type Computer struct {
	// ID is its device ID.
	ID string
	// Name is what it calls itself, or what it called itself last, kept
	// in the browser: "" where it never said.
	Name string
	// State is where its connection stands.
	State State
	// Window is the connection while State is Open, nil otherwise. The
	// page attaches its terminals, opens new ones and reads files on it,
	// and says what it shows by Conns.Showing, not Window.Shown.
	Window *serve.Window
	// Opens is what it has open, as it last said.
	Opens []serve.Open
}

// View is all the page shows.
type View struct {
	// InSight says the page is in sight, as it last said.
	InSight bool
	Hub     Hub
	// Computers are in the order of the hub's list.
	Computers []Computer
	// KeyKept says the browser's key is kept past the page: without it,
	// the browser pairs again once the page is opened anew.
	KeyKept bool
	// Phone is the phone's name, as a computer said it, "" while none
	// did.
	Phone string
	// Paired says a computer took the pairing secret while this page was
	// open, and InWithout that one let the browser in without asking for
	// it: the browser was paired before. The page takes the secret out of
	// its address on an open that is InWithout and not Paired.
	Paired, InWithout bool
}

// Conns are the page's connections to the user's computers.
type Conns struct {
	cfg   Config
	key   ssh.Signer
	kept  bool
	names *names
	// changed has a value once something the page shows changed, and kick
	// once the loop should look again.
	changed, kick chan struct{}

	mu    sync.Mutex
	order []string
	comps map[string]*comp
	shown bool
	hub   Hub
	// asking says the hub's list is being asked for, now that it is asked
	// at once, next when it is asked next, and hubTries how many times in a
	// row it didn't answer.
	asking, now bool
	next        time.Time
	hubTries    int
	// pin is the PIN the person typed, while it is tried: at one computer
	// that asks for it first, and once it is right there, at the others
	// that asked, pinRest. pinAt is when it was typed. pair is the pairing
	// secret.
	pin     string
	pinAt   time.Time
	pinRest []string
	pair    string
	// chosen is the PIN the person chose as the browser pairs, while it is
	// given with the secret, and chosenAt when. pairedAt is when a computer
	// took the secret, and pairPIN the PIN chosen then, which the computers
	// that ask for the PIN in the pairing's first minutes are given once.
	chosen   string
	chosenAt time.Time
	pairedAt time.Time
	pairPIN  string
	// phone is the phone's name, as a computer last said it; inWithout says
	// a computer let the browser in without the secret.
	phone     string
	inWithout bool
	// hidAt is when the page went out of sight, and hungUp says its
	// connections were closed since.
	hidAt  time.Time
	hungUp bool
	// want is the computer the page shows now, opened before any other.
	want string
	// said keeps what was logged of each computer, so a try that fails as
	// the one before is logged once.
	said map[string]string
}

// comp is one computer, as Conns holds it.
type comp struct {
	id     string
	listed Listed
	state  State
	w      *serve.Window
	// dialing is set while a connection is being opened, to cancel it;
	// gen counts the tries, so that the end of an older one is ignored.
	dialing context.CancelFunc
	gen     int
	// tries is how many tries in a row failed, for how long to wait.
	tries int
	// again says a computer that refused is tried once more.
	again bool
	// pin is a PIN to give at the next try, once. pairWrong says the
	// computer refused the pairing secret, which it is given no more, and
	// pairPIN that it was given the PIN chosen as the browser paired.
	pin       string
	pairWrong bool
	pairPIN   bool
	// asks says it last refused for the PIN, or a wait: connecting again,
	// as after a wait, it is given a PIN typed meanwhile.
	asks bool
	// showing is what the page shows of it, and wanted when it last
	// showed it.
	showing []string
	wanted  time.Time
	// kept is the terminal the phone has open there.
	kept *keptTerm
}

// pinHeld is the longest the page holds a PIN the person typed: past it,
// a computer that still asks for it asks the person again.
const pinHeld = time.Minute

// pairedFor is how long after a computer took the pairing secret the others
// that say unpaired are tried again, as they hear of the browser by the
// roster, and are given the PIN chosen where they ask for it.
const pairedFor = 2 * time.Minute

// New makes the page's connections. Nothing is asked of the hub until the
// page says it is in sight, and Run runs.
func New(cfg Config) (*Conns, error) {
	if cfg.Net == nil {
		return nil, errors.New("phoneconn: no way to the hub")
	}
	if cfg.Store == nil {
		cfg.Store = NoStore{}
	}
	if cfg.Logf == nil {
		cfg.Logf = log.Printf
	}
	if cfg.Most <= 0 {
		cfg.Most = MostOpen
	}
	if cfg.Poll <= 0 {
		cfg.Poll = 15 * time.Second
	}
	if cfg.First <= 0 {
		cfg.First = time.Second
	}
	if cfg.Longest <= 0 {
		cfg.Longest = 30 * time.Second
	}
	if cfg.Patience <= 0 {
		cfg.Patience = 30 * time.Second
	}
	if cfg.Asleep <= 0 {
		cfg.Asleep = 3 * time.Second
	}
	if cfg.Away <= 0 {
		cfg.Away = time.Minute
	}
	c := &Conns{cfg: cfg, key: cfg.Key, kept: cfg.Key != nil, names: loadNames(cfg.Store, cfg.Hub),
		changed: make(chan struct{}, 1), kick: make(chan struct{}, 1),
		comps: map[string]*comp{}, said: map[string]string{}}
	if c.key == nil {
		var err error
		if c.key, c.kept, err = Key(cfg.Store, cfg.Hub); err != nil {
			return nil, err
		}
		if !c.kept {
			cfg.Logf("kakel's page: the browser keeps nothing for this page: its key lasts only while the page is open")
		}
	}
	return c, nil
}

// PublicKey is the browser's key's public half, which pairing hands a
// computer.
func (c *Conns) PublicKey() ssh.PublicKey { return c.key.PublicKey() }

// Changed has a value once something the page shows changed.
func (c *Conns) Changed() <-chan struct{} { return c.changed }

// View is all the page shows, now.
func (c *Conns) View() View {
	c.mu.Lock()
	defer c.mu.Unlock()
	v := View{InSight: c.shown, Hub: c.hub, KeyKept: c.kept, Phone: c.phone,
		Paired: !c.pairedAt.IsZero(), InWithout: c.inWithout}
	for _, id := range c.order {
		m := c.comps[id]
		out := Computer{ID: id, Name: c.names.of(id), State: m.state}
		if m.w != nil {
			out.Window = m.w
			out.Opens = m.w.Opens()
			if name := m.w.Name(); name != "" {
				out.Name = name
			}
		}
		v.Computers = append(v.Computers, out)
	}
	return v
}

// Sight says the page came into sight, or went out of it. Coming into
// sight, the hub is asked for its list at once, each connection is tried
// for whether it still works after the phone slept, and each computer not
// connected is tried again, also one that refused; out of sight, each
// computer is told the page shows nothing, so its terminals get the
// computer's size back, and nothing is tried until the page is back. Out of
// sight for Away, the connections are closed: a computer counts an open one
// as the PIN in use, and would never ask for it again.
func (c *Conns) Sight(shown bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if shown == c.shown {
		return
	}
	c.shown = shown
	if !shown {
		c.hidAt = time.Now()
		c.kickLocked()
	} else {
		c.hungUp = false
	}
	for _, id := range c.order {
		m := c.comps[id]
		if m.w != nil {
			panes := []string(nil)
			if shown {
				panes = m.showing
			}
			go sayShown(m.w, panes)
		}
	}
	if shown {
		c.wakeLocked(true)
	}
	c.changedLocked()
}

// Online says the browser is online again: each computer not connected is
// tried at once, and each connection for whether it still works.
func (c *Conns) Online() {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.shown {
		c.wakeLocked(false)
	}
}

// wakeLocked has the hub asked at once, each connection tried, and each
// computer that waits to be tried again tried now. With refused, those
// that refused are tried once more too. c.mu is held.
func (c *Conns) wakeLocked(refused bool) {
	c.now = true
	now := time.Now()
	for _, id := range c.order {
		m := c.comps[id]
		switch {
		case m.w != nil:
			go c.stillThere(m.w)
		case m.state.Kind.tried():
			m.state.Next = now
		case refused && held(m.state.Kind):
			m.again = true
		}
	}
	c.kickLocked()
}

// stillThere closes w where it doesn't answer at once, as a connection the
// network dropped while the phone slept: it is then opened again.
func (c *Conns) stillThere(w *serve.Window) {
	if err := w.Ping(c.cfg.Asleep); err != nil {
		_ = w.Close()
	}
}

// held says a computer that refused as k is not tried again by itself: it
// would refuse again, and a PIN tried counts.
func held(k Kind) bool {
	switch k {
	case Old, NotAllowed, AsksPIN, Locked, Unpaired, ChoosePIN, OtherVersion, Failed:
		return true
	}
	return false
}

// PIN gives pin, as the person typed it, to the computers that ask for the
// PIN, once each: first to one, the one the page shows where it asks, and
// once it is right there, to the others, those that wait a moment after a
// wrong PIN as their wait ends. It is held only for that: it is forgotten
// once they are signed in to, as it is wrong, or after a minute, and never
// kept in the browser.
func (c *Conns) PIN(pin string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.dropPINLocked()
	if pin == "" {
		return
	}
	now := time.Now()
	var asking, waiting []string
	for _, id := range c.order {
		m := c.comps[id]
		switch {
		case m.state.Kind == AsksPIN || m.state.Kind == Wait && !m.state.Until.After(now) || m.state.Kind == Connecting && m.asks:
			if id == c.want {
				asking = append([]string{id}, asking...)
			} else {
				asking = append(asking, id)
			}
		case m.state.Kind == Wait:
			waiting = append(waiting, id)
		}
	}
	if len(asking) == 0 {
		return
	}
	first := c.comps[asking[0]]
	// One connecting takes the PIN as it is asked: a try more would ask
	// with none.
	first.pin, first.again = pin, first.state.Kind != Connecting
	c.pin, c.pinAt, c.pinRest = pin, now, append(asking[1:], waiting...)
	c.kickLocked()
}

// dropPINLocked forgets the PIN the person typed. c.mu is held.
func (c *Conns) dropPINLocked() {
	c.pin, c.pinAt, c.pinRest = "", time.Time{}, nil
	for _, m := range c.comps {
		m.pin = ""
	}
}

// pinRightLocked gives the PIN, right at one computer, to the others that
// asked for it, and forgets it. c.mu is held.
func (c *Conns) pinRightLocked() {
	for _, id := range c.pinRest {
		switch m := c.comps[id]; {
		case m != nil && m.state.Kind == AsksPIN:
			m.pin, m.again = c.pin, true
		case m != nil && m.state.Kind == Wait:
			// Given as its wait ends.
			m.pin = c.pin
		}
	}
	c.pin, c.pinAt, c.pinRest = "", time.Time{}, nil
}

// Pair gives secret, the pairing secret, to each computer that asks for it,
// once each. A new secret, as a code scanned while the page is open, signs
// in again where the page is in or asked for the PIN already: a browser
// paired already is asked for it too, to choose a new PIN.
func (c *Conns) Pair(secret string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if secret != c.pair {
		c.pair = secret
		for _, m := range c.comps {
			m.pairWrong = false
			if secret == "" {
				continue
			}
			switch m.state.Kind {
			case Open, AsksPIN, Wait, Locked, Failed:
				if m.w != nil {
					_ = m.w.Close()
				}
				m.again, m.tries = true, 0
				m.state.Next = time.Now()
			}
		}
	}
	for _, m := range c.comps {
		if m.state.Kind == Unpaired {
			m.again = true
		}
	}
	c.kickLocked()
}

// ChoosePIN gives pin, the PIN the person chose twice as the browser pairs,
// with the pairing secret, to each computer that asks for one, once. It is
// held only for that, for a minute at most, and never kept in the browser.
func (c *Conns) ChoosePIN(pin string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.chosen, c.chosenAt = pin, time.Now()
	if pin == "" {
		return
	}
	for _, m := range c.comps {
		if m.state.Kind == ChoosePIN {
			m.again = true
		}
	}
	c.kickLocked()
}

// Retry tries the computer id again at once, also one that refused. A
// connection there is closed first.
func (c *Conns) Retry(id string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	m := c.comps[id]
	if m == nil {
		return
	}
	if m.w != nil {
		_ = m.w.Close()
	}
	m.again, m.tries = true, 0
	m.state.Next = time.Now()
	c.kickLocked()
}

// Want says the page shows the computer id now, "" for none: it is
// connected first, past Most too, in place of one the page shows least.
func (c *Conns) Want(id string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.want = id
	if m := c.comps[id]; m != nil {
		m.wanted = time.Now()
	}
	c.kickLocked()
}

// Showing says which panes the page shows of the computer id, which it is
// told while the page is in sight. Out of sight, it is told none.
func (c *Conns) Showing(id string, panes []string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	m := c.comps[id]
	if m == nil {
		return
	}
	m.showing = slices.Clone(panes)
	if c.shown && m.w != nil {
		go sayShown(m.w, m.showing)
	}
}

// sayShown tells w what the page shows. A connection that is gone says
// nothing more.
func sayShown(w *serve.Window, panes []string) { _ = w.Shown(panes) }

// Run keeps the connections until ctx ends, and closes them then.
func (c *Conns) Run(ctx context.Context) error {
	timer := time.NewTimer(time.Hour)
	defer timer.Stop()
	defer c.closeAll()
	for {
		wake := c.step(ctx)
		timer.Reset(max(time.Until(wake), 0))
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-c.kick:
		case <-timer.C:
		}
	}
}

// closeAll closes every connection, at the end.
func (c *Conns) closeAll() {
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, m := range c.comps {
		if m.dialing != nil {
			m.dialing()
		}
		if m.w != nil {
			_ = m.w.Close()
		}
	}
}

// step asks the hub and opens connections as they are due, and is when it
// should run again.
func (c *Conns) step(ctx context.Context) time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	now := time.Now()
	wake := now.Add(time.Hour)
	if c.pin != "" && now.Sub(c.pinAt) >= pinHeld {
		c.dropPINLocked()
	}
	if c.chosen != "" && now.Sub(c.chosenAt) >= pinHeld {
		c.chosen = ""
	}
	if c.pairPIN != "" && now.Sub(c.pairedAt) >= pairedFor {
		c.pairPIN = ""
	}
	if !c.shown {
		if c.hungUp {
			return wake
		}
		if at := c.hidAt.Add(c.cfg.Away); now.Before(at) {
			return at
		}
		c.hangUpLocked()
		return wake
	}
	if !c.asking && (c.now || !now.Before(c.next)) {
		c.asking, c.now = true, false
		go c.ask(ctx)
	}
	if !c.asking {
		wake = c.next
	}
	open := 0
	for _, m := range c.comps {
		if m.w != nil || m.dialing != nil {
			open++
		}
	}
	for _, id := range c.order {
		m := c.comps[id]
		if m.w != nil || m.dialing != nil {
			continue
		}
		at, due := c.dueLocked(m, now)
		if !due {
			if !at.IsZero() && at.Before(wake) {
				wake = at
			}
			continue
		}
		if open >= c.cfg.Most && !(id == c.want && c.restLocked()) {
			c.setLocked(m, State{Kind: Resting, Seen: m.listed.Seen})
			continue
		}
		open++
		c.dialLocked(ctx, m)
	}
	return wake
}

// hangUpLocked closes every connection, and stops every try, as the page
// was out of sight for Away. Each is opened again as the page is back.
// c.mu is held.
func (c *Conns) hangUpLocked() {
	c.hungUp = true
	c.dropPINLocked()
	n := 0
	for _, m := range c.comps {
		if m.w == nil && m.dialing == nil {
			continue
		}
		n++
		if m.dialing != nil {
			m.dialing()
			m.dialing = nil
			m.gen++
		}
		if m.w != nil {
			w := m.w
			m.w = nil
			_ = w.Close()
		}
		m.state = State{Kind: Connecting, Seen: m.listed.Seen}
	}
	if n > 0 {
		c.cfg.Logf("kakel's page: out of sight for %v: %d connections closed until it is back", c.cfg.Away, n)
		c.changedLocked()
	}
}

// dueLocked says whether m is to be tried now, and if not, when it is, zero
// for not by itself. c.mu is held.
func (c *Conns) dueLocked(m *comp, now time.Time) (time.Time, bool) {
	switch {
	case !m.listed.Online:
		c.setLocked(m, State{Kind: Offline, Seen: m.listed.Seen})
		return time.Time{}, false
	case !m.listed.Page:
		c.setLocked(m, State{Kind: Old, Seen: m.listed.Seen})
		return time.Time{}, false
	case m.state.Kind == Wait:
		switch {
		case m.state.Until.After(now) && !m.again:
			return m.state.Until, false
		case m.again || m.pin != "":
			return now, true
		}
		// The wait is over: the computer asks for the PIN as it did, and
		// nothing connects until one is typed.
		c.setLocked(m, State{Kind: AsksPIN, Seen: m.state.Seen, Tries: m.state.Tries, Wrong: m.state.Wrong})
		return time.Time{}, false
	case m.state.Kind == Unpaired && m.state.Soon && !m.again:
		if m.state.Next.After(now) {
			return m.state.Next, false
		}
		return now, true
	case held(m.state.Kind):
		return time.Time{}, m.again
	case m.state.Kind.tried() && m.state.Next.After(now):
		return m.state.Next, false
	}
	return now, true
}

// restLocked closes the connection the page shows least, for the one it
// wants, and reports whether there was one. c.mu is held.
func (c *Conns) restLocked() bool {
	var least *comp
	for _, m := range c.comps {
		if m.w == nil || m.id == c.want {
			continue
		}
		if least == nil || m.wanted.Before(least.wanted) {
			least = m
		}
	}
	if least == nil {
		return false
	}
	c.cfg.Logf("kakel's page: computer %s… rests, as the phone holds as many connections as it may", network.IDPrefix(least.id))
	w := least.w
	least.w = nil
	least.state = State{Kind: Resting, Seen: least.listed.Seen}
	_ = w.Close()
	return true
}

// setLocked sets m's state, and says the page changed. c.mu is held.
func (c *Conns) setLocked(m *comp, st State) {
	if st == m.state {
		return
	}
	m.state = st
	c.changedLocked()
}

// changedLocked says the page changed.
func (c *Conns) changedLocked() {
	select {
	case c.changed <- struct{}{}:
	default:
	}
}

// kickLocked has the loop look again.
func (c *Conns) kickLocked() {
	select {
	case c.kick <- struct{}{}:
	default:
	}
}

// ask asks the hub for its list, and takes what it answers.
func (c *Conns) ask(ctx context.Context) {
	actx, cancel := context.WithTimeout(ctx, c.cfg.Patience)
	list, err := c.cfg.Net.Computers(actx)
	cancel()
	c.mu.Lock()
	defer c.mu.Unlock()
	c.asking = false
	defer c.kickLocked()
	now := time.Now()
	if err != nil {
		if ctx.Err() != nil {
			return
		}
		c.hubTries++
		c.next = now.Add(min(c.wait(c.hubTries), c.cfg.Poll))
		if c.hubTries == 1 {
			// The connections are carried through the hub: one that
			// stopped may have taken them with it, with nothing said,
			// as when it runs on a computer that stopped. Each is tried.
			for _, m := range c.comps {
				if m.w != nil {
					go c.stillThere(m.w)
				}
			}
		}
		if c.hub.Answered || c.hub.Err == nil || c.hub.Err.Error() != err.Error() {
			c.cfg.Logf("kakel's page: the hub's list of computers: %v", err)
		}
		c.hub.Answered, c.hub.Err = false, err
		c.changedLocked()
		return
	}
	back := !c.hub.Answered
	c.hubTries = 0
	c.next = now.Add(c.cfg.Poll)
	c.hub = Hub{Answered: true, At: now}
	c.takeLocked(list, back, now)
	c.changedLocked()
}

// takeLocked takes the hub's list. back says the hub answers again after
// it didn't: each computer waiting to be tried again is tried at once, as
// after the hub started again. c.mu is held.
func (c *Conns) takeLocked(list []Listed, back bool, now time.Time) {
	order := make([]string, 0, len(list))
	in := map[string]bool{}
	for _, l := range list {
		order = append(order, l.ID)
		in[l.ID] = true
		m := c.comps[l.ID]
		if m == nil {
			m = &comp{id: l.ID, state: State{Kind: Connecting, Seen: l.Seen}}
			c.comps[l.ID] = m
		}
		was := m.listed
		m.listed = l
		m.state.Seen = l.Seen
		switch {
		case l.Online && !was.Online, l.Page && !was.Page:
			// Back on the hub, or updated: tried at once, also after a
			// refusal.
			m.tries, m.again = 0, true
			m.state.Next = now
		case back && m.state.Kind.tried():
			m.state.Next = now
		}
	}
	for id, m := range c.comps {
		if in[id] {
			continue
		}
		// Taken off the phone's list.
		if m.dialing != nil {
			m.dialing()
		}
		if m.w != nil {
			_ = m.w.Close()
		}
		delete(c.comps, id)
		delete(c.said, id)
	}
	c.order = order
}

// wait is how long to wait before the try after tries failed in a row.
func (c *Conns) wait(tries int) time.Duration {
	d := c.cfg.First
	for i := 1; i < tries && d < c.cfg.Longest; i++ {
		d *= 2
	}
	return min(d, c.cfg.Longest)
}

// dialLocked opens a connection to m. c.mu is held.
func (c *Conns) dialLocked(ctx context.Context, m *comp) {
	dctx, cancel := context.WithTimeout(ctx, c.cfg.Patience)
	m.dialing = cancel
	m.gen++
	gen := m.gen
	m.again = false
	c.setLocked(m, State{Kind: Connecting, Seen: m.listed.Seen})
	go c.dial(dctx, cancel, m, gen)
}

// tried is what a try to sign in gave of the secrets: what was asked for,
// and what was given.
type tried struct {
	asked *asked
	// gave is the secret given, pin says it was the PIN, pairing that it
	// was the pairing secret, and chose that a PIN chosen went with it.
	gave           string
	pin            bool
	pairing, chose bool
}

// dial opens a connection to m, and takes what comes of it.
func (c *Conns) dial(ctx context.Context, cancel context.CancelFunc, m *comp, gen int) {
	defer cancel()
	var t tried
	var seen *watched
	cfg := serve.DialConfig{
		Addr: "kakel", Shown: "computer " + network.IDPrefix(m.id) + "…",
		Reach: func(ctx context.Context) (net.Conn, error) {
			nc, err := c.cfg.Net.Reach(ctx, m.id)
			if err != nil {
				return nil, err
			}
			seen = &watched{Conn: nc}
			return seen, nil
		},
		User: serve.WindowUser,
		Keys: []ssh.Signer{c.key},
		// Any: the hub carries the stream, and whoever runs it could show the
		// phone a page of its own anyway (review/phone-kakel-plan.md, "Security,
		// said plainly"). It is the computer that checks who comes in.
		HostKey:  func(string, net.Addr, ssh.PublicKey) error { return nil },
		Patience: c.cfg.Patience,
		Yield:    c.cfg.Yield,
	}
	signIn(&cfg, func(a asked) string { return c.secretFor(m, a, &t) })
	w, err := serve.Dial(ctx, cfg)
	if err == nil && w.Other().Protocol < serve.Protocol {
		// Told apart from a connection that failed: it fails at once.
	} else if err == nil {
		// Open once it has said what it has, and what it is called.
		select {
		case <-w.Listed():
			if !w.Heard() {
				err = errors.New("it closed the connection before it said what it has open")
			}
		case <-ctx.Done():
			err = fmt.Errorf("it said nothing of what it has open: %w", ctx.Err())
		}
		if err != nil {
			_ = w.Close()
			w = nil
		}
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if m.gen != gen || c.comps[m.id] != m {
		// Replaced, or taken off the list, meanwhile.
		if w != nil {
			_ = w.Close()
		}
		return
	}
	m.dialing = nil
	defer c.kickLocked()
	now := time.Now()
	if err == nil {
		if theirs := w.Other(); theirs.Protocol < serve.Protocol {
			_ = w.Close()
			c.failedLocked(m, State{Kind: OtherVersion, Theirs: theirs},
				"it speaks serve "+strconv.Itoa(theirs.Protocol)+", and the page needs "+strconv.Itoa(serve.Protocol))
			return
		}
		if t.pin {
			c.pinRightLocked()
		}
		if t.pairing {
			c.pairedAt = now
			if t.chose {
				c.pairPIN = c.chosen
			}
			c.chosen = ""
			c.cfg.Logf("kakel's page: computer %s… paired this browser", network.IDPrefix(m.id))
			// The others hear of it by the roster: tried again until
			// they do.
			for _, o := range c.comps {
				switch {
				case o == m:
				case o.state.Kind == Unpaired && !o.state.Wrong:
					o.tries = 0
					o.state.Soon, o.state.Next = true, now
				case o.state.Kind == AsksPIN && c.pairPIN != "" && !o.pairPIN && o.pin == "":
					// It asked for the PIN before the browser paired:
					// the one just chosen is the PIN now.
					o.pairPIN, o.pin, o.again = true, c.pairPIN, true
				}
			}
		} else {
			c.inWithout = true
		}
		m.w, m.tries, m.asks = w, 0, false
		m.state = State{Kind: Open, Seen: m.listed.Seen}
		c.keepNameLocked(m.id, w)
		if c.said[m.id] != "" {
			c.cfg.Logf("kakel's page: computer %s… is reached", network.IDPrefix(m.id))
		}
		delete(c.said, m.id)
		if !c.shown {
			go sayShown(w, nil)
		} else if len(m.showing) > 0 {
			go sayShown(w, m.showing)
		}
		go c.watch(m, w)
		c.changedLocked()
		return
	}
	if ctx.Err() != nil && errors.Is(ctx.Err(), context.Canceled) {
		// Given up on here: as the page ends.
		c.setLocked(m, State{Kind: Lost, Seen: m.listed.Seen, Next: now})
		return
	}
	var closed *ClosedError
	switch {
	case seen != nil && errors.As(seen.first(), &closed), errors.As(err, &closed):
		k := kindOf(closed.Reason)
		if k == Offline {
			// The hub's list is behind: asked again.
			c.now = true
		}
		c.failedLocked(m, State{Kind: k}, err.Error())
		return
	}
	if t.pin {
		// Given, and not right here: given to no other by itself.
		c.dropPINLocked()
	}
	if r, ok := refusedBy(err); ok {
		st := State{Kind: r.kind, Wrong: r.wrong}
		why := err.Error()
		switch r.kind {
		case AsksPIN:
			st.Tries, st.Wrong = r.tries, t.gave != ""
			if t.gave == "" {
				why = "it asks for the PIN"
				if c.pairPIN != "" && !m.pairPIN {
					// The PIN chosen a moment ago, as the browser
					// paired at another computer.
					m.pairPIN, m.pin, m.again = true, c.pairPIN, true
				} else if m.pin != "" {
					// A PIN typed as it connected, after it asked.
					m.again = true
				}
			}
		case Wait:
			st.Until, st.Tries = now.Add(time.Duration(r.wait)*time.Second), r.tries
			st.Wrong = r.counted && t.gave != ""
			if !r.counted && t.pin {
				// The PIN typed wasn't tried, as the wait was still on
				// there: it is given as the wait ends, not lost.
				m.pin = t.gave
			}
		case Unpaired:
			switch {
			case t.pairing:
				// The secret was refused: a code used up, or one whose
				// step has closed.
				m.pairWrong, st.Wrong = true, true
				why = "it refused the pairing secret"
			case !c.pairedAt.IsZero() && now.Sub(c.pairedAt) < pairedFor:
				// It hasn't heard of the pairing yet.
				m.tries++
				st.Soon, st.Next = true, now.Add(c.wait(m.tries))
				why = "it doesn't know this browser yet"
			}
		case ChoosePIN:
			why = "it took the pairing secret, and asks for a PIN to be chosen"
			if !t.pairing {
				// Asked for the secret, and answered as for the PIN, as
				// the page has none: it is unpaired there.
				st = State{Kind: Unpaired, Wrong: m.pairWrong}
				why = "it asks for the pairing secret, and the page has none for it"
				if m.pairWrong {
					why = "it asks for the pairing secret, and refused the one the page has"
				}
				break
			}
			if t.chose {
				// The PIN went, and wasn't taken: asked for again.
				c.chosen = ""
				why = "it took the pairing secret, and not the PIN chosen with it"
			}
		case Failed:
			// The PIN chosen is kept for Retry, for as long as it is
			// held at all.
			why = "it took the pairing secret, and couldn't save the pairing"
		}
		c.failedLocked(m, st, why)
		return
	}
	switch {
	case t.asked != nil && t.asked.pair && t.gave == "":
		why := "it asks for the pairing secret, and the page has none for it"
		if m.pairWrong {
			why = "it asks for the pairing secret, and refused the one the page has"
		}
		c.failedLocked(m, State{Kind: Unpaired, Wrong: m.pairWrong}, why)
		return
	case t.asked == nil && strings.Contains(err.Error(), "unable to authenticate"):
		// Refused without a word: by a kakel that lets no phone in.
		c.failedLocked(m, State{Kind: NotAllowed}, err.Error())
		return
	}
	c.failedLocked(m, State{Kind: Lost}, err.Error())
}

// secretFor is the secret to give m as it asks for a, once, and "" for
// none. t keeps what was asked, and given.
func (c *Conns) secretFor(m *comp, a asked, t *tried) string {
	c.mu.Lock()
	defer c.mu.Unlock()
	t.asked = &a
	switch {
	case a.pair:
		if c.pair != "" && !m.pairWrong {
			p := serve.PhonePairing{Secret: c.pair, Browser: c.cfg.Browser}
			if a.choose && c.chosen != "" {
				p.PIN, t.chose = c.chosen, true
			}
			t.gave, t.pairing = p.Encode(), true
		}
	case m.pin != "":
		t.gave, t.pin = m.pin, true
		m.pin = ""
	}
	return t.gave
}

// failedLocked sets m's state after a try that failed for why, which the
// log is told once for each new why. c.mu is held.
func (c *Conns) failedLocked(m *comp, st State, why string) {
	st.Seen = m.listed.Seen
	m.asks = st.Kind == AsksPIN || st.Kind == Wait
	if st.Kind.tried() {
		m.tries++
		st.Next = time.Now().Add(c.wait(m.tries))
	}
	// An error joined of several is one line in the log.
	why = strings.ReplaceAll(why, "\n", "; ")
	if said := st.Kind.String() + ": " + why; c.said[m.id] != said {
		c.said[m.id] = said
		c.cfg.Logf("kakel's page: computer %s… %s: %s", network.IDPrefix(m.id), st.Kind, why)
	}
	m.state = st
	c.changedLocked()
}

// watch follows w until it ends: what it says, and then that it ended.
func (c *Conns) watch(m *comp, w *serve.Window) {
	ended := make(chan error, 1)
	go func() { ended <- w.Wait() }()
	for {
		select {
		case <-w.Changed():
			c.heard(m, w)
		case err := <-ended:
			c.ended(m, w, err)
			return
		}
	}
}

// heard takes what w said: its name is kept, and the page told.
func (c *Conns) heard(m *comp, w *serve.Window) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if m.w != w {
		return
	}
	c.keepNameLocked(m.id, w)
	c.changedLocked()
}

// keepNameLocked keeps the name w gives the computer id in the browser.
// One the browser can't keep is logged once. c.mu is held.
func (c *Conns) keepNameLocked(id string, w *serve.Window) {
	if phone := w.Phone(); phone != "" {
		c.phone = phone
	}
	name := w.Name()
	if name == "" {
		return
	}
	if err := c.names.set(id, name, c.order); err != nil && c.said["names"] == "" {
		c.said["names"] = err.Error()
		c.cfg.Logf("kakel's page: %v", err)
	}
}

// ended takes the end of w, which is tried again.
func (c *Conns) ended(m *comp, w *serve.Window, err error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if m.w != w {
		return
	}
	m.w = nil
	why := "the connection ended"
	if err != nil {
		why += ": " + err.Error()
	}
	if going := w.Going(); going != "" {
		why = "it closed the connection: " + going
	}
	if w.Going() == serve.GoingKicked {
		// The phone may no longer use it as it was: signed in to again at
		// once, in sight, to hear why, as the PIN asked for after 15
		// minutes out of sight, or a lock. Connecting meanwhile, so the
		// page doesn't show a refusal on the way to what it is.
		c.failedLocked(m, State{Kind: Connecting}, why)
	} else {
		c.failedLocked(m, State{Kind: Lost}, why)
		// The hub's list says whether it went, or is to be tried again.
		c.now = true
	}
	c.kickLocked()
}

// watched is a stream that keeps the first error a read met, which says
// why the hub closed it.
type watched struct {
	net.Conn
	mu  sync.Mutex
	err error
}

func (w *watched) Read(p []byte) (int, error) {
	n, err := w.Conn.Read(p)
	if err != nil {
		w.mu.Lock()
		if w.err == nil {
			w.err = err
		}
		w.mu.Unlock()
	}
	return n, err
}

// first is the first error a read met.
func (w *watched) first() error {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.err
}
