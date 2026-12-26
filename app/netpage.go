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

// pageRemembers is how long after a browser was last in this computer takes
// it in again without its PIN: a browser is taken for out of sight once its
// last connection here ended, and a connection open for it as in sight.
const pageRemembers = 15 * time.Minute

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

// pageTook is when this computer last took a browser's PIN: open counts its
// connections in, and left is when the last ended, or when the PIN was taken.
type pageTook struct {
	salt []byte
	open int
	left time.Time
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
	// now is the time, for a test to move on.
	now func() time.Time
}

func (g *pageDoor) clock() time.Time {
	if g.now != nil {
		return g.now()
	}
	return time.Now()
}

// remembered reports whether the browser b gave the PIN whose salt is salt
// within pageRemembers of now, counting the time it has been in as none.
func (g *pageDoor) remembered(b pageBrowser, salt []byte, now time.Time) bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	t := g.took[b]
	return t != nil && bytes.Equal(t.salt, salt) && (t.open > 0 || now.Sub(t.left) < pageRemembers)
}

// remember notes that the browser b gave the PIN whose salt is salt, now.
func (g *pageDoor) remember(b pageBrowser, salt []byte, now time.Time) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.took == nil {
		g.took = map[pageBrowser]*pageTook{}
	}
	for k, t := range g.took {
		if t.open == 0 && now.Sub(t.left) >= pageRemembers {
			delete(g.took, k)
		}
	}
	t := g.took[b]
	if t == nil || !bytes.Equal(t.salt, salt) {
		t = &pageTook{salt: bytes.Clone(salt)}
		g.took[b] = t
	}
	t.left = now
}

// joined notes that the browser c is in, as serve says it.
func (g *pageDoor) joined(c *serve.Client) {
	b := pageBrowser{c.Phone.ID, string(c.Key().Marshal())}
	g.mu.Lock()
	defer g.mu.Unlock()
	if t := g.took[b]; t != nil {
		t.open++
		if g.in == nil {
			g.in = map[*serve.Client]pageBrowser{}
		}
		g.in[c] = b
	}
}

// gone notes that the browser c left.
func (g *pageDoor) gone(c *serve.Client) {
	g.mu.Lock()
	defer g.mu.Unlock()
	b, ok := g.in[c]
	if !ok {
		return
	}
	delete(g.in, c)
	if t := g.took[b]; t != nil {
		t.open--
		if t.open == 0 {
			t.left = g.clock()
		}
	}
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

// pinSays is what st, not right, says to the browser: locked, a wait, or the
// tries left.
func pinSays(st netmember.PINTry) serve.PhoneSays {
	switch {
	case st.Locked:
		return serve.PhoneSays{Word: serve.PhoneLocked}
	case st.Wait > 0:
		return serve.PhoneSays{Word: serve.PhoneWait, N: int((st.Wait + time.Second - 1) / time.Second)}
	}
	return serve.PhoneSays{Word: serve.PhonePIN, N: st.Left}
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
	if pin != "" {
		pageSay(phone, "pin", "network: a wrong PIN for %s, from %s through the hub at %s: %s (like ones are left out for a minute)",
			phoneCalled(m, phone), a.browser, hubWhere(m, hub), says)
	}
	if st.Locked {
		// A lock ends what is open of the phone at once.
		go g.follow()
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
	pageSay(phone, "refused "+err.Error(), "network: refused %s's browser through the hub at %s: %v (like ones are left out for a minute)",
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
		pageSay(e.Client.Phone.ID, "ended "+e.Why.Error(), "network: ended %s's connection through the hub at %s: %v", who, hubWhere(m, e.Client.PhoneHub()), e.Why)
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
