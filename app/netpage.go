package app

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"errors"
	"fmt"
	"log"
	"net"
	"slices"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/marrasen/kakel/netmember"
	"github.com/marrasen/kakel/network"
	"github.com/marrasen/kakel/relay"
	"github.com/marrasen/kakel/serve"
)

// The computer's door for kakel on the phone (review/phone-kakel-plan.md,
// "Reaching a computer"). The hub knocks with the phone's ID and the address
// relay.PageAddr. This kakel believes none of it on the hub's word: it checks,
// against its own roster, that the phone may use this computer, that the hub
// that knocked is ticked to show kakel, found by its certificate pin, and that
// Everything is on. Only then does it take the stream, and hand it to serve on
// a door of its own (serve.PhoneDoor), which lets in this phone's browsers'
// keys for that hub alone, the PIN after the key.
//
// The checks run again at every roster and every sync, and as Everything goes
// off: what they no longer let in is sent away at once (pageFollow).

// The words a knock for the page is refused with, beside phoneNotIn,
// phoneEverythingOff and phoneBusy, as the hub knows them (relay's
// pageReason). The hub knocks only for what its own roster allows, so it
// takes a phone not in, not listed, or a hub not shown as this computer
// being behind.
const (
	// pageNotListed: the phone's entry hasn't kakel, or not this computer.
	pageNotListed phoneWhy = relay.RefusePageNotListed
	// pageHubNot: the hub that knocked isn't ticked to show kakel here, or
	// this roster hasn't it.
	pageHubNot phoneWhy = relay.RefusePageHub
	// pageOff: this computer lets no phone in to kakel now, as while it
	// serves nothing, or can't read its roster.
	pageOff phoneWhy = relay.RefusePageOff
	// pageOld: a newer kakel wrote the phone's entry, and this one can't
	// read it. The hub has no word of its own for it, and tells the page
	// not-allowed; it tells it old by its own roster first.
	pageOld phoneWhy = "a newer kakel wrote what that phone may use; update kakel on this computer"
)

// pageRemembers is how long a browser that gave its PIN is taken in again
// without it once it is out of sight: from when its last connection here in
// sight said it went out of sight, ended, or went silent (as it was last
// heard from). Coming into sight again within it stops the clock. Run out
// while connections of it are open, they are ended, so coming back asks for
// the PIN.
const pageRemembers = 15 * time.Minute

// pageSweepEvery is the longest the door goes between looks at the browsers
// out of sight with connections still open: so the 15 minutes run out on
// the wall clock too, within it, after this computer slept.
var pageSweepEvery = 30 * time.Second

// pageClockBack is how far the wall clock may go back before the time out of
// sight is taken as run out: a clock set back says nothing of how long it
// was.
const pageClockBack = 5 * time.Second

// pageStamp is a moment on both of this computer's clocks: Go's monotonic
// one, which stands still while a Linux computer sleeps, and the wall clock.
type pageStamp struct{ mono, wall time.Time }

// stampAt is t on both clocks.
func stampAt(t time.Time) pageStamp { return pageStamp{mono: t, wall: t.Round(0)} }

// over reports whether d has passed from s to now on either clock, or the
// wall clock went back by more than a moment.
func (s pageStamp) over(now pageStamp, d time.Duration) bool {
	wall := now.wall.Sub(s.wall)
	return now.mono.Sub(s.mono) >= d || wall >= d || wall < -pageClockBack
}

// pageAllowed runs the roster's checks for the phone phone through the relay
// at hub, its Address in r, on the kakel self, with on whether Everything is
// on. It returns the phone's entry and the hub's address for the page, or why
// not.
func pageAllowed(r *network.Roster, self, phone, hub string, on bool) (network.PhoneKakel, network.KakelHub, phoneWhy) {
	none, noHub := network.PhoneKakel{}, network.KakelHub{}
	if r == nil {
		return none, noHub, pageOff
	}
	// 1. The phone, with kakel, and this computer among those it uses.
	i := slices.IndexFunc(r.LivePhones(), func(p network.Phone) bool { return p.ID == phone })
	if i < 0 {
		return none, noHub, phoneNotIn
	}
	if k := r.LivePhones()[i].Kakel; k != nil && !k.Read() {
		return none, noHub, pageOld
	}
	k, ok := r.PhoneKakelOf(phone)
	if !ok {
		// The hub's roster gave it kakel: this one has yet to.
		return none, noHub, pageNotListed
	}
	if !k.Uses(self) {
		return none, noHub, pageNotListed
	}
	// 2. The hub, ticked to show kakel.
	addr, ok := r.KakelHubOf(hub)
	if !ok {
		return none, noHub, pageHubNot
	}
	// 3. Everything on: this computer lets its owner's other computers in.
	if !on {
		return none, noHub, phoneEverythingOff
	}
	return k, network.KakelHub{Hub: hub, Addr: addr}, ""
}

// pageCheck runs a knock's checks against r, the roster held now: the phone
// phone, knocked for by the relay whose certificate pin is pin. It returns
// the relay's Address in r, or why not.
func pageCheck(r *network.Roster, self string, pin []byte, on bool, phone string) (string, phoneWhy) {
	if r == nil {
		return "", pageOff
	}
	rl := phoneRelayBy(r, pin, nil)
	if rl == nil {
		// A hub this roster doesn't have, as after its certificate was
		// replaced and before this kakel heard. The phone's own no, where
		// it has one, says more.
		_, _, why := pageAllowed(r, self, phone, "", on)
		if why == phoneNotIn || why == pageNotListed || why == pageOld {
			return "", why
		}
		return "", pageHubNot
	}
	_, _, why := pageAllowed(r, self, phone, rl.Address, on)
	return rl.Address, why
}

// pageBrowser is one browser of a phone, by its key's wire bytes.
type pageBrowser struct{ phone, key string }

// pageTook is a browser's PIN this computer took, by its salt: its
// connections in, each with whether it is in sight, and when the browser went
// out of sight, nil while it is in sight.
type pageTook struct {
	salt  []byte
	conns map[*serve.Client]bool
	away  *pageStamp
}

// inSight reports whether a connection of t's is in sight.
func (t *pageTook) inSight() bool {
	for _, in := range t.conns {
		if in {
			return true
		}
	}
	return false
}

// settle notes, after a connection of t's came, went or said where it is,
// whether t is out of sight now, as of at when it went.
func (t *pageTook) settle(at pageStamp) {
	switch {
	case t.inSight():
		t.away = nil
	case t.away == nil || at.mono.Before(t.away.mono):
		t.away = &at
	}
}

// forgotten reports whether t is no longer taken without the PIN at now.
func (t *pageTook) forgotten(now pageStamp) bool {
	return t.away != nil && t.away.over(now, pageRemembers)
}

// pageDoor is the computer's end of the phones' page: serve's gate
// (serve.PhoneGate), the door serve takes the streams on, and what it
// remembers of the PINs it took. Its calls come from serve's and the hubs'
// goroutines.
type pageDoor struct {
	// member is the network this kakel is in, nil for none, and on says
	// whether Everything takes the phones now.
	member func() *netmember.Member
	on     func() bool
	// door is the door the streams are handed to, nil while there is
	// none, and srv the server it is served by.
	door atomic.Pointer[serve.PhoneDoor]
	srv  atomic.Pointer[serve.Server]

	mu   sync.Mutex
	took map[pageBrowser]*pageTook
	// in are the browsers in now, each as it counts in took.
	in map[*serve.Client]pageBrowser
	// watching says a sweep is due, and forgot are the connections of
	// browsers whose time out of sight ran out, until they are ended.
	watching bool
	forgot   map[*serve.Client]bool
	// now is the time, for a test to move on; sightOf and heardOf say where
	// a connection is, as serve has it, and after runs f in d, for a test
	// to stand in for.
	now     func() pageStamp
	sightOf func(c *serve.Client) bool
	heardOf func(c *serve.Client) (time.Time, bool)
	after   func(d time.Duration, f func())
	// ending ends what the checks no longer let in: follow, or a test's.
	ending func()
	// spread sends what this computer just wrote to the hubs: a lock, so
	// every computer has it now, not at some later sync. Nil for none.
	spread func()
}

func (g *pageDoor) clock() pageStamp {
	if g.now != nil {
		return g.now()
	}
	return stampAt(time.Now())
}

// inSight reports whether the connection c is in sight: until it says it
// shows no pane, it is.
func (g *pageDoor) inSight(c *serve.Client) bool {
	if g.sightOf != nil {
		return g.sightOf(c)
	}
	shown, known := c.Shown()
	return !known || len(shown) > 0
}

// left is when c, gone, was last in sight: now, or when it was last heard
// from if it went silent.
func (g *pageDoor) left(c *serve.Client, now pageStamp) pageStamp {
	heardOf := (*serve.Client).PhoneHeard
	if g.heardOf != nil {
		heardOf = g.heardOf
	}
	if heard, silent := heardOf(c); silent && !heard.IsZero() {
		at := stampAt(heard)
		if g.now != nil {
			// A test's clock: as far before its now as heard is before
			// the computer's.
			back := time.Since(heard)
			at = pageStamp{mono: now.mono.Add(-back), wall: now.wall.Add(-back)}
		}
		return at
	}
	return now
}

// remembered reports whether the browser b gave the PIN whose salt is salt,
// and has been out of sight for less than pageRemembers at now.
func (g *pageDoor) remembered(b pageBrowser, salt []byte, now pageStamp) bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	t := g.took[b]
	return t != nil && bytes.Equal(t.salt, salt) && !t.forgotten(now)
}

// remember notes that the browser b gave the PIN whose salt is salt, now.
func (g *pageDoor) remember(b pageBrowser, salt []byte, now pageStamp) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.took == nil {
		g.took = map[pageBrowser]*pageTook{}
	}
	for k, t := range g.took {
		if len(t.conns) == 0 && t.forgotten(now) {
			delete(g.took, k)
		}
	}
	t := g.took[b]
	if t == nil || !bytes.Equal(t.salt, salt) {
		t = &pageTook{salt: bytes.Clone(salt), conns: map[*serve.Client]bool{}}
		g.took[b] = t
	}
	// Given now, in front: the clock starts again, from here when no
	// connection of it is in sight yet, as before the one it gave it on.
	t.away = nil
	t.settle(now)
}

// joined notes that the browser c is in, as serve says it.
func (g *pageDoor) joined(c *serve.Client) {
	b := pageBrowser{c.Phone.ID, string(c.Key().Marshal())}
	g.mu.Lock()
	defer g.mu.Unlock()
	if t := g.took[b]; t != nil {
		if g.in == nil {
			g.in = map[*serve.Client]pageBrowser{}
		}
		g.in[c] = b
		t.conns[c] = g.inSight(c)
		g.settleLocked(b, t, g.clock())
	}
}

// said notes where the browser c is now, as it said: in sight, or not.
func (g *pageDoor) said(c *serve.Client) {
	g.mu.Lock()
	defer g.mu.Unlock()
	b, ok := g.in[c]
	if t := g.took[b]; ok && t != nil {
		t.conns[c] = g.inSight(c)
		g.settleLocked(b, t, g.clock())
	}
}

// gone notes that the browser c left.
func (g *pageDoor) gone(c *serve.Client) {
	g.mu.Lock()
	defer g.mu.Unlock()
	delete(g.forgot, c)
	b, ok := g.in[c]
	if !ok {
		return
	}
	delete(g.in, c)
	if t := g.took[b]; t != nil {
		delete(t.conns, c)
		g.settleLocked(b, t, g.left(c, g.clock()))
	}
}

// settleLocked settles t, the browser b's, as of at, and has its time out of
// sight watched while connections of it are open. One whose time ran out is
// forgotten for good, whatever it says now.
func (g *pageDoor) settleLocked(b pageBrowser, t *pageTook, at pageStamp) {
	if t.forgotten(g.clock()) {
		g.forgetLocked(b, t)
		return
	}
	t.settle(at)
	if t.away != nil && len(t.conns) > 0 && !g.watching {
		g.watching = true
		g.later(g.sweepIn(g.clock()), g.sweep)
	}
}

func (g *pageDoor) later(d time.Duration, f func()) {
	if g.after != nil {
		g.after(d, f)
		return
	}
	time.AfterFunc(d, f)
}

// sweepIn is how long until the next sweep at now: when the soonest time out
// of sight runs out on the monotonic clock, and pageSweepEvery at most, for
// the wall clock's sake. Under g.mu.
func (g *pageDoor) sweepIn(now pageStamp) time.Duration {
	in := pageSweepEvery
	for _, t := range g.took {
		if t.away != nil && len(t.conns) > 0 {
			in = min(in, max(0, pageRemembers-now.mono.Sub(t.away.mono)))
		}
	}
	return in
}

// forgetLocked forgets the PIN the browser b gave, t, and notes its
// connections as ended for being out of sight, for the Window Log.
func (g *pageDoor) forgetLocked(b pageBrowser, t *pageTook) {
	delete(g.took, b)
	for c := range t.conns {
		if g.forgot == nil {
			g.forgot = map[*serve.Client]bool{}
		}
		g.forgot[c] = true
	}
}

// sweep ends the connections of browsers out of sight for pageRemembers, and
// watches on while others are out of sight with connections open.
func (g *pageDoor) sweep() {
	g.mu.Lock()
	g.watching = false
	now := g.clock()
	over, more := false, false
	for b, t := range g.took {
		switch {
		case t.away == nil:
		case t.forgotten(now):
			over = over || len(t.conns) > 0
			g.forgetLocked(b, t)
		case len(t.conns) > 0:
			more = true
		}
	}
	if more {
		g.watching = true
		g.later(g.sweepIn(now), g.sweep)
	}
	ending := g.ending
	g.mu.Unlock()
	if !over {
		return
	}
	if ending == nil {
		ending = g.follow
	}
	ending()
}

// pageAsk is what Ask found: the phone's name, what to ask for, the PIN's
// salt where it asks for the PIN, and the browser's name.
type pageAsk struct {
	name, browser string
	ask           serve.PhoneSays
	salt          []byte
}

// gateAsk is Ask, and what it found besides. It runs on serve's goroutines,
// never the program's.
func (g *pageDoor) gateAsk(phone, hub string, key []byte) (pageAsk, error) {
	m := g.member()
	if m == nil {
		return pageAsk{}, errors.New("this kakel is in no network")
	}
	r, err := m.Roster()
	if err != nil {
		return pageAsk{}, err
	}
	k, at, why := pageAllowed(r, m.Told().Device, phone, hub, g.on())
	if why != "" {
		return pageAsk{}, errors.New(string(why))
	}
	// 4. One of this phone's browsers' keys for that hub, and no other.
	keys := k.KeysFor(at.Addr)
	i := slices.IndexFunc(keys, func(b network.PhoneBrowser) bool { return bytes.Equal(sshKeyOf(b.Key), key) })
	if i < 0 {
		return pageAsk{}, &serve.PhoneRefusedError{Says: serve.PhoneSays{Word: serve.PhoneUnpaired}}
	}
	out := pageAsk{name: phoneName(m, phone), browser: keys[i].Browser}
	// 5. Not locked. Unread, it is taken for locked.
	locked, err := m.PhoneLocked(phone)
	if err != nil {
		return pageAsk{}, fmt.Errorf("can't tell whether %s is locked: %w", phoneCalled(m, phone), err)
	}
	if locked {
		return pageAsk{}, &serve.PhoneRefusedError{Says: serve.PhoneSays{Word: serve.PhoneLocked}}
	}
	switch {
	case k.NoPIN:
		return out, nil
	case k.PIN == nil:
		// A PIN asked for and not chosen lets nobody in.
		return pageAsk{}, &serve.PhoneRefusedError{Says: serve.PhoneSays{Word: serve.PhoneUnpaired}}
	case g.remembered(pageBrowser{phone, string(key)}, k.PIN.Salt, g.clock()):
		return out, nil
	}
	// 6. The PIN, unless it waits or is locked here.
	st, err := m.PhonePIN(phone)
	if err != nil {
		return pageAsk{}, err
	}
	if says := pinSays(st); says.Word != serve.PhonePIN {
		return pageAsk{}, &serve.PhoneRefusedError{Says: says}
	}
	out.ask, out.salt = serve.PhoneSays{Word: serve.PhonePIN, N: st.Left}, k.PIN.Salt
	return out, nil
}

// pinSays is what st, not right, says to the browser: locked, or the tries
// left before the lock, with the wait there is. A wait after a PIN tried now
// goes with the PIN refused; one a PIN wasn't tried in is a wait.
func pinSays(st netmember.PINTry) serve.PhoneSays {
	if st.Locked {
		return serve.PhoneSays{Word: serve.PhoneLocked}
	}
	says := serve.PhoneSays{Word: serve.PhonePIN, N: st.Left}
	if st.Wait > 0 {
		says.Wait = int((st.Wait + time.Second - 1) / time.Second)
		if !st.Tried {
			says.Word = serve.PhoneWait
		}
	}
	return says
}

// Ask is serve.PhoneGate's.
func (g *pageDoor) Ask(phone, hub string, key []byte) (string, serve.PhoneSays, error) {
	a, err := g.gateAsk(phone, hub, key)
	return a.name, a.ask, err
}

// PIN is serve.PhoneGate's: it tries pin, counted for the phone on this
// computer (netmember.TryPhonePIN), and says each wrong one in the Window
// Log.
func (g *pageDoor) PIN(phone, hub string, key []byte, pin string) error {
	a, err := g.gateAsk(phone, hub, key)
	if err != nil {
		return err
	}
	if a.ask.Word != serve.PhonePIN {
		return nil
	}
	m := g.member()
	st, err := m.TryPhonePIN(phone, pin)
	if err != nil {
		log.Printf("network: no PIN of %s is tried: %v", phoneCalled(m, phone), err)
		return err
	}
	if st.Right {
		g.remember(pageBrowser{phone, string(key)}, a.salt, g.clock())
		return nil
	}
	says := pinSays(st)
	if st.Tried {
		// A PIN that was hashed: one that waited, or wasn't given, is none.
		pageSay(phone, "pin", "network: a wrong PIN for %s, from %s through the hub at %s: %s (like ones are left out for a minute)",
			phoneCalled(m, phone), a.browser, hubWhere(m, hub), says)
	}
	if st.Locked {
		// A lock ends what is open of the phone at once, and goes to the
		// other computers: till they have it, each takes the PIN still.
		go g.follow()
		if g.spread != nil {
			g.spread()
		}
	}
	return &serve.PhoneRefusedError{Says: says}
}

// refused says in the Window Log that a browser of phone through hub was
// turned away, and why. A wrong PIN PIN says itself.
func (g *pageDoor) refused(phone, hub string, err error) {
	m := g.member()
	if r, ok := errors.AsType[*serve.PhoneRefusedError](err); m == nil || ok && r.Says.Word == serve.PhonePIN {
		return
	}
	pageSay(phone, "refused "+pageWord(err, false), "network: refused %s's browser through the hub at %s: %v (like ones are left out for a minute)",
		phoneCalled(m, phone), hubWhere(m, hub), err)
}

// follow sends away the browsers the checks no longer let in, as a roster or a
// lock arrives, or Everything goes off, saying each in the Window Log.
func (g *pageDoor) follow() {
	srv := g.srv.Load()
	if srv == nil {
		return
	}
	m := g.member()
	for _, e := range srv.RecheckPhones() {
		who := "phone " + network.IDPrefix(e.Client.Phone.ID)
		if m != nil {
			who = phoneCalled(m, e.Client.Phone.ID)
		}
		g.mu.Lock()
		away := g.forgot[e.Client]
		delete(g.forgot, e.Client)
		g.mu.Unlock()
		why := e.Why.Error()
		if r, ok := errors.AsType[*serve.PhoneRefusedError](e.Why); ok && r.Says.Word == serve.PhonePIN && away {
			why = "out of sight for 15 minutes, so its PIN is asked for again"
		}
		pageSay(e.Client.Phone.ID, "ended "+pageWord(e.Why, away), "network: ended %s's connection through the hub at %s: %s", who, hubWhere(m, e.Client.PhoneHub()), why)
	}
}

// serve takes the phones' browsers on srv, shown the network's host key
// host, while it runs, and returns the way they come in by.
func (g *pageDoor) serve(srv *serve.Server, host ssh.Signer) (*serve.Way, error) {
	door := serve.NewPhoneDoor(host)
	way, err := srv.Serve(door)
	if err != nil {
		return nil, err
	}
	g.srv.Store(srv)
	g.door.Store(door)
	return way, nil
}

// unserve takes no more of them; ending their way sends those in away.
func (g *pageDoor) unserve() {
	g.door.Store(nil)
	g.srv.Store(nil)
}

// pageWord is what a Window Log line of err is kept to once a minute by: the
// word of a refusal, not the number it says, which changes each second of a
// wait, nor any other error's text. away says it ended out of sight.
func pageWord(err error, away bool) string {
	if away {
		return "out of sight"
	}
	if r, ok := errors.AsType[*serve.PhoneRefusedError](err); ok {
		return r.Says.Word
	}
	return "other"
}

// pageSay says line in the Window Log, at most once a minute for the phone
// and what, and with every other phone line at most phoneLogMost a minute.
func pageSay(phone, what, line string, args ...any) {
	if phoneLog.say(phoneLogKey{who: phone, addr: relay.PageAddr, why: what}, time.Now()) {
		log.Printf(line, args...)
	}
}

// hubWhere is where the hub at address is, for a person.
func hubWhere(m *netmember.Member, address string) string {
	if m == nil {
		return strconv.Quote(address)
	}
	return m.Current(network.Relay{Address: address}).Where()
}

// phoneName is what the phone id is called, as serve shows its browsers.
func phoneName(m *netmember.Member, id string) string {
	if n := m.Phones()[id].Name; n != "" {
		return oneLine(n)
	}
	return "phone " + network.IDPrefix(id)
}

// sshKeyOf is an Ed25519 key's SSH wire bytes, nil for one that isn't.
func sshKeyOf(key ed25519.PublicKey) []byte {
	pub, err := ssh.NewPublicKey(key)
	if err != nil {
		return nil
	}
	return pub.Marshal()
}

// pageHub is the hub that knocked: what answers the knock, its Address in
// the roster as it said it, and its certificate's pin.
type pageHub struct {
	knock interface {
		Accept(ctx context.Context, ticket, from string) (net.Conn, error)
		Refuse(ctx context.Context, ticket, why string) error
	}
	addr string
	pin  []byte
}

// pageKnocked takes a knock for the phone's page from the hub h, as
// phoneKnocked does a phone's stream, within the same limits: what one hub
// has this kakel do for its phones, knocks and streams both.
func (a *app) pageKnocked(ctx context.Context, m *netmember.Member, h pageHub, ticket, phone string, behind <-chan struct{}) {
	s := &a.net.phones
	if !s.takeKnock(h.addr) {
		if s.takeRefusal(h.addr) {
			go func() {
				defer s.giveRefusal(h.addr)
				a.pageRefuse(ctx, m, h, ticket, phone, phoneBusy)
			}()
		}
		return
	}
	go func() {
		conn, hub := a.pageKnock(ctx, m, h, ticket, phone, behind)
		s.giveKnock(h.addr, conn != nil)
		if conn == nil {
			return
		}
		counted := &pageConn{Conn: conn, done: func() { s.giveStream(h.addr) }}
		door := a.net.page.door.Load()
		if door == nil {
			_ = counted.Close()
			return
		}
		bctx, cancel := context.WithTimeout(ctx, phoneAnswerWithin)
		defer cancel()
		// Bring closes it, unless serve took it: serve closes it then.
		_ = door.Bring(bctx, counted, phone, hub)
	}()
}

// pageKnock runs a knock's checks and takes the stream, which it returns with
// the hub's Address in the roster; or refuses it, and is nil.
func (a *app) pageKnock(ctx context.Context, m *netmember.Member, h pageHub, ticket, phone string, behind <-chan struct{}) (net.Conn, string) {
	kctx, done := context.WithTimeout(ctx, phoneAnswerWithin)
	defer done()
	check := func() (string, phoneWhy) {
		r, err := m.Roster()
		if err != nil {
			return "", pageOff
		}
		return pageCheck(r, m.Told().Device, h.pin, a.net.phones.isOn(), phone)
	}
	synced := waitClosed(kctx, behind, knockWaits)
	hub, why := check()
	if !synced && (why == phoneNotIn || why == pageNotListed || why == pageHubNot) {
		// The sync the hub told of may bring the phone, or the tick.
		waitClosed(kctx, behind, phoneRosterWaits)
		hub, why = check()
	}
	if why == "" && a.net.page.door.Load() == nil {
		why = pageOff
	}
	if why != "" {
		a.pageRefuse(kctx, m, h, ticket, phone, why)
		return nil, ""
	}
	conn, err := h.knock.Accept(kctx, ticket, phoneCalled(m, phone)+"'s browser")
	if err != nil {
		if ctx.Err() == nil {
			pageSay(phone, "accept", "network: %s's page through the hub at %s: %v (like ones are left out for a minute)",
				phoneCalled(m, phone), hubWhere(m, h.addr), err)
		}
		return nil, ""
	}
	return conn, hub
}

// pageRefuse refuses the knock with ticket, saying why to the hub h and in
// the Window Log, once a minute (phoneLogFor).
func (a *app) pageRefuse(ctx context.Context, m *netmember.Member, h pageHub, ticket, phone string, why phoneWhy) {
	// A phone this kakel doesn't know is the hub's word: a hub making up
	// phones gets one line, not one a knock.
	key := phoneLogKey{who: phone, addr: relay.PageAddr, why: string(why)}
	if why == phoneNotIn || why == pageHubNot || why == phoneBusy {
		key = phoneLogKey{who: "relay " + h.addr, addr: relay.PageAddr, why: string(why)}
	}
	if phoneLog.say(key, time.Now()) {
		log.Printf("network: refused %s's page, knocked by the hub at %s: %s (like ones are left out for a minute)",
			phoneCalled(m, phone), hubWhere(m, h.addr), why)
	}
	rctx, cancel := context.WithTimeout(ctx, phoneDialWithin)
	defer cancel()
	if err := h.knock.Refuse(rctx, ticket, string(why)); err != nil && ctx.Err() == nil &&
		phoneLog.say(phoneLogKey{who: "relay " + h.addr, why: "refuse"}, time.Now()) {
		log.Printf("network: tell the hub at %s that %s's page is refused: %v (like ones are left out for a minute)", hubWhere(m, h.addr), phoneCalled(m, phone), err)
	}
}

// pageConn is a page's stream, which gives its place back as it closes.
type pageConn struct {
	net.Conn
	once sync.Once
	done func()
}

func (c *pageConn) Close() error {
	err := c.Conn.Close()
	c.once.Do(c.done)
	return err
}

// pageGate is the door of the phones' page, made the first time.
func (a *app) pageGate() *pageDoor {
	a.net.pageOnce.Do(func() {
		a.net.page.member = a.net.cur.Load
		a.net.page.on = a.net.phones.isOn
		a.net.page.spread = func() { go func() { a.events <- a.netKickAll }() }
	})
	return &a.net.page
}

// pageUnserve takes no more of the phones' browsers, and with end sends
// those in away. Without, the server is closing, which sends everybody away.
func (a *app) pageUnserve(end bool) {
	a.pageGate().unserve()
	if a.net.pageWay != nil && end {
		_ = a.net.pageWay.End()
	}
	a.net.pageWay = nil
}
