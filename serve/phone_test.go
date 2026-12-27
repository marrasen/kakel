package serve

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"net"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"
)

// fakeGate is a PhoneGate of keys for phones through hubs, with one PIN for
// them all: 5 wrong ones may be tried, and a word may refuse every browser
// before its PIN.
type fakeGate struct {
	mu sync.Mutex
	// keys are phone, hub and the key's wire bytes, joined by NUL.
	keys   map[string]bool
	pin    string
	left   int
	refuse string
	// took are the keys that gave the PIN.
	took map[string]bool
	// asked and tried count the calls, pins the PINs tried.
	asked, tried int
	pins         []string
	// asking, when set, is called with the count as Ask is about to let a
	// browser in, under mu.
	asking func(n int)
}

func newFakeGate(pin string) *fakeGate {
	return &fakeGate{keys: map[string]bool{}, pin: pin, left: 5, took: map[string]bool{}}
}

func gateKey(phone, hub string, key []byte) string {
	return phone + "\x00" + hub + "\x00" + string(key)
}

func (g *fakeGate) add(phone, hub string, key ssh.PublicKey) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.keys[gateKey(phone, hub, key.Marshal())] = true
}

func (g *fakeGate) drop(phone, hub string, key ssh.PublicKey) {
	g.mu.Lock()
	defer g.mu.Unlock()
	delete(g.keys, gateKey(phone, hub, key.Marshal()))
}

func (g *fakeGate) set(do func(g *fakeGate)) {
	g.mu.Lock()
	defer g.mu.Unlock()
	do(g)
}

func (g *fakeGate) counts() (asked, tried int) {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.asked, g.tried
}

func (g *fakeGate) Ask(phone, hub string, key []byte) (string, PhoneSays, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.asked++
	if !g.keys[gateKey(phone, hub, key)] {
		return "", PhoneSays{}, &PhoneRefusedError{Says: PhoneSays{Word: PhoneUnpaired}}
	}
	if g.refuse != "" {
		says := PhoneSays{Word: g.refuse}
		if g.refuse == PhoneWait {
			says.N, says.Wait = 5, 3
		}
		return "", PhoneSays{}, &PhoneRefusedError{Says: says}
	}
	if g.pin == "" || g.took[string(key)] {
		if g.asking != nil {
			g.asking(g.asked)
		}
		return "pixel", PhoneSays{}, nil
	}
	return "pixel", PhoneSays{Word: PhonePIN, N: g.left}, nil
}

func (g *fakeGate) PIN(phone, hub string, key []byte, pin string) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.pins = append(g.pins, pin)
	if pin == "" {
		return &PhoneRefusedError{Says: PhoneSays{Word: PhonePIN, N: g.left}}
	}
	g.tried++
	if pin == g.pin {
		g.took[string(key)] = true
		return nil
	}
	g.left--
	return &PhoneRefusedError{Says: PhoneSays{Word: PhonePIN, N: g.left}}
}

// fakePairer pairs while pairing is on, with the secret given, and a PIN
// chosen with it where choose says so.
type fakePairer struct {
	gate    *fakeGate
	mu      sync.Mutex
	pairing bool
	choose  bool
	secret  string
	// tries counts the answers taken, and got is the last.
	tries int
	got   PhonePairing
}

// last is how many answers were taken, and the last.
func (p *fakePairer) last() (int, PhonePairing) {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.tries, p.got
}

func (p *fakePairer) Pairing(phone, hub string) string {
	p.mu.Lock()
	defer p.mu.Unlock()
	switch {
	case !p.pairing || phone != "pixel-id":
		return ""
	case p.choose:
		return PhonePairPIN
	}
	return PhonePair
}

func (p *fakePairer) Pair(phone, hub string, key []byte, ask string, got PhonePairing) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.tries++
	p.got = got
	if !p.pairing || got.Secret != p.secret {
		return &PhoneRefusedError{Says: PhoneSays{Word: PhoneUnpaired}}
	}
	if ask == PhonePairPIN && !PhonePINRight(got.PIN) {
		return &PhoneRefusedError{Says: PhoneSays{Word: PhonePairPIN}}
	}
	pub, err := ssh.ParsePublicKey(key)
	if err != nil {
		return err
	}
	p.gate.add(phone, hub, pub)
	p.gate.set(func(g *fakeGate) { g.took[string(key)] = true })
	return nil
}

// phoneDoors is a server with every way in it has: its port, a relay's
// listener, a plain way, the network's way with its host key, the network
// alone, a share's code, its own door and its link door, and the phones'
// door; the owner's key, a share's person, a kakel of the network, a
// borrower, a link and the one-time claim. Of those only the phones' door
// lets a phone's browser in.
type phoneDoors struct {
	srv                         *Server
	gate                        *fakeGate
	pairer                      *fakePairer
	door                        *PhoneDoor
	host                        ssh.Signer
	owner, anna, kakel, borrows ssh.Signer
	link                        ssh.Signer
	// at are the addresses of the other doors, by name.
	at      map[string]string
	joined  chan *Client
	claimed chan ssh.PublicKey
	// errs are what the server said went wrong.
	errsMu sync.Mutex
	errs   []string
}

// said reports whether the server said something went wrong with words in it.
func (p *phoneDoors) said(words string) bool {
	p.errsMu.Lock()
	defer p.errsMu.Unlock()
	return slices.ContainsFunc(p.errs, func(e string) bool { return strings.Contains(e, words) })
}

const testClaim = "ABCD-EFGH-JKMN"

func servePhones(t *testing.T, pin string) *phoneDoors {
	t.Helper()
	host, err := HostKey(filepath.Join(t.TempDir(), "host_key"))
	if err != nil {
		t.Fatal(err)
	}
	netHost, err := HostKey(filepath.Join(t.TempDir(), "net_host_key"))
	if err != nil {
		t.Fatal(err)
	}
	p := &phoneDoors{host: netHost, gate: newFakeGate(pin), at: map[string]string{}, joined: make(chan *Client, 16),
		claimed: make(chan ssh.PublicKey, 4)}
	p.pairer = &fakePairer{gate: p.gate}
	var ownerLine, annaLine, borrowLine string
	p.owner, ownerLine = aKey(t, "robin@laptop")
	p.anna, annaLine = aKey(t, "anna@home")
	p.kakel, _ = aKey(t, "")
	p.borrows, borrowLine = aKey(t, "a server")
	parse := func(line string) *Allowed {
		a, err := ParseAllowed([]byte(line), "the test")
		if err != nil {
			t.Fatal(err)
		}
		return a
	}
	listen := func(name string) net.Listener {
		ln, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		p.at[name] = ln.Addr().String()
		return ln
	}
	kakelWire := string(p.kakel.PublicKey().Marshal())
	srv, err := Listen(Config{
		Addr: "127.0.0.1:0", Listeners: []net.Listener{listen("relay")}, HostKey: host, Allowed: parse(ownerLine),
		// s2's code is off: a code lets any key in, whoever's it is.
		Shares:  []Share{{ID: "s1", People: parse(annaLine)}, {ID: "s2"}},
		OnError: func(err error) { p.errsMu.Lock(); p.errs = append(p.errs, err.Error()); p.errsMu.Unlock() }, Claim: testClaim,
		Claimed: func(key ssh.PublicKey) (string, error) { p.claimed <- key; return "claimed", nil },
		Net: &NetPeer{
			Of:    func(key []byte) bool { return string(key) == kakelWire },
			Hello: func() (NetHello, bool) { return NetHello{Network: "n1"}, true },
		},
		Phones: p.gate, PhonePairs: p.pairer,
		OnJoin: func(c *Client) { p.joined <- c },
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = srv.Close() })
	p.srv = srv
	p.at["port"] = srv.Addr()
	srv.SetBorrowers(parse(borrowLine))
	for name, ln := range map[string]net.Listener{
		"plain": listen("plain"), "network": WithHostKey(listen("network"), netHost),
		"network alone": NetworkOnly(listen("network alone"), netHost), "code": CodeDoor(listen("code"), "s2", 0),
		"share": ShareDoor(listen("share"), "s1"), "link door": LinkDoor(listen("link door"), "s1"),
	} {
		if _, err := srv.Serve(ln); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
	}
	p.door = NewPhoneDoor(netHost)
	if _, err := srv.Serve(p.door); err != nil {
		t.Fatal(err)
	}
	secret, err := srv.NewLink("s1", 0)
	if err != nil {
		t.Fatal(err)
	}
	if p.link, err = secret.Key(); err != nil {
		t.Fatal(err)
	}
	return p
}

// dialPhone signs in through the phones' door as a browser with key of the
// phone phone through hub, answering what is asked with secret.
func (p *phoneDoors) dialPhone(t *testing.T, phone, hub string, key ssh.Signer, secret string) (*Window, []PhoneSays, error) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	var asked []PhoneSays
	w, err := Dial(ctx, DialConfig{
		Addr: "pixel's browser",
		Reach: func(ctx context.Context) (net.Conn, error) {
			a, b := tcpPair(t)
			go func() { _ = p.door.Bring(ctx, b, phone, hub) }()
			return a, nil
		},
		Keys:    []ssh.Signer{key},
		HostKey: ssh.FixedHostKey(p.host.PublicKey()),
		Phone: func(ask PhoneSays) (string, error) {
			asked = append(asked, ask)
			return secret, nil
		},
	})
	if err == nil {
		t.Cleanup(func() { _ = w.Close() })
	}
	return w, asked, err
}

// tcpPair is both ends of a connection on 127.0.0.1, as a hub's stream
// carries one: unlike net.Pipe's, a write doesn't wait for the other end.
func tcpPair(t *testing.T) (net.Conn, net.Conn) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = ln.Close() }()
	a, err := net.Dial("tcp", ln.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	b, err := ln.Accept()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = a.Close(); _ = b.Close() })
	return a, b
}

// dialAt signs in at addr with key as user, and a password where there is
// one.
func dialAt(addr, user string, key ssh.Signer, password string) error {
	auth := []ssh.AuthMethod{ssh.PublicKeys(key)}
	if password != "" {
		auth = append(auth, ssh.Password(password))
	}
	c, err := ssh.Dial("tcp", addr, &ssh.ClientConfig{User: user, Auth: auth, HostKeyCallback: ssh.InsecureIgnoreHostKey(), Timeout: 5 * time.Second})
	if err == nil {
		_ = c.Close()
	}
	return err
}

// refusedWith reports whether err is a refusal that says want.
func refusedWith(err error, want PhoneSays) bool {
	r, ok := errors.AsType[*PhoneRefusedError](err)
	return ok && r.Says == want
}

// joinedPhone waits for the phone's browser to be in.
func (p *phoneDoors) joinedPhone(t *testing.T) *Client {
	t.Helper()
	for {
		select {
		case c := <-p.joined:
			if c.Phone.ID != "" {
				return c
			}
		case <-time.After(5 * time.Second):
			t.Fatal("no phone's browser came in")
		}
	}
}

// A browser's key the gate knows gets in through the phones' door, by the
// phone's name, and one it doesn't is refused as unpaired, in words a
// program reads.
func TestAPhonesBrowserSignsIn(t *testing.T) {
	p := servePhones(t, "")
	browser, _ := aKey(t, "")
	if _, _, err := p.dialPhone(t, "pixel-id", "home", browser, ""); !refusedWith(err, PhoneSays{Word: PhoneUnpaired}) {
		t.Fatalf("an unknown browser: %v", err)
	}
	p.gate.add("pixel-id", "home", browser.PublicKey())
	// For another hub, or another phone, the key is unknown.
	if _, _, err := p.dialPhone(t, "pixel-id", "picard", browser, ""); !refusedWith(err, PhoneSays{Word: PhoneUnpaired}) {
		t.Fatalf("through another hub: %v", err)
	}
	if _, _, err := p.dialPhone(t, "other-id", "home", browser, ""); !refusedWith(err, PhoneSays{Word: PhoneUnpaired}) {
		t.Fatalf("for another phone: %v", err)
	}
	w, asked, err := p.dialPhone(t, "pixel-id", "home", browser, "")
	if err != nil {
		t.Fatal(err)
	}
	if len(asked) != 0 {
		t.Fatalf("with no PIN, asked %v", asked)
	}
	c := p.joinedPhone(t)
	if c.Name != "pixel" || c.Phone.ID != "pixel-id" || c.PhoneHub() != "home" || c.Scope() != nil || c.Share() != "" {
		t.Fatalf("in as %q, phone %q through %q, scope %v, share %q", c.Name, c.Phone.ID, c.PhoneHub(), c.Scope(), c.Share())
	}
	// Told its phone's name, for the page to say. Published again until
	// heard, as the browser may not watch yet when it is first.
	published := time.Time{}
	waitFor(t, "the phone's name", func() bool {
		if time.Since(published) > 100*time.Millisecond {
			p.srv.Publish(Snapshot{Window: "desk", Open: []Open{}})
			published = time.Now()
		}
		return w.Phone() == "pixel"
	})
	// The network's own are not a phone's.
	if ok, _, _ := w.client.SendRequest(reqNetwork, true, ssh.Marshal(netSaid{JSON: `{"network":"n1"}`})); ok {
		t.Error("a phone's browser was told where this kakel stands in its network")
	}
	for _, kind := range []string{chanLend, chanPort} {
		if ch, _, err := w.client.OpenChannel(kind, ssh.Marshal(portOn{Name: "T3 Code"})); err == nil {
			_ = ch.Close()
			t.Errorf("a phone's browser opened %s", kind)
		} else if !strings.Contains(err.Error(), phoneOnly) {
			t.Errorf("%s: %v", kind, err)
		}
	}
}

// The PIN follows the key, as part of the sign-in: nothing is let in before
// it is right, a wrong one is refused with the tries left, and an empty
// answer tries none. The gate's own refusals, as a wait or a lock, are said
// before any PIN is asked for.
func TestAPhonesPINIsPartOfSigningIn(t *testing.T) {
	p := servePhones(t, "123456")
	browser, _ := aKey(t, "")
	p.gate.add("pixel-id", "home", browser.PublicKey())
	_, asked, err := p.dialPhone(t, "pixel-id", "home", browser, "")
	if !refusedWith(err, PhoneSays{Word: PhonePIN, N: 5}) || !slices.Equal(asked, []PhoneSays{{Word: PhonePIN, N: 5}}) {
		t.Fatalf("no PIN given: %v, asked %v", err, asked)
	}
	_, asked, err = p.dialPhone(t, "pixel-id", "home", browser, "000000")
	if !refusedWith(err, PhoneSays{Word: PhonePIN, N: 4}) || len(asked) != 1 {
		t.Fatalf("a wrong PIN: %v, asked %v", err, asked)
	}
	if len(p.srv.Clients()) != 0 {
		t.Fatal("a client is in before its PIN")
	}
	for _, word := range []string{PhoneWait, PhoneLocked} {
		p.gate.set(func(g *fakeGate) { g.refuse = word })
		_, tried := p.gate.counts()
		_, asked, err := p.dialPhone(t, "pixel-id", "home", browser, "123456")
		want := PhoneSays{Word: word}
		if word == PhoneWait {
			want.N, want.Wait = 5, 3
		}
		if !refusedWith(err, want) || len(asked) != 0 {
			t.Fatalf("%s: %v, asked %v", word, err, asked)
		}
		if _, now := p.gate.counts(); now != tried {
			t.Fatalf("%s: a PIN was tried", word)
		}
	}
	p.gate.set(func(g *fakeGate) { g.refuse = "" })
	if _, _, err := p.dialPhone(t, "pixel-id", "home", browser, "123456"); err != nil {
		t.Fatal(err)
	}
	p.joinedPhone(t)
	// Taken, it isn't asked for again while the gate says so.
	if _, asked, err := p.dialPhone(t, "pixel-id", "home", browser, "999999"); err != nil || len(asked) != 0 {
		t.Fatalf("again: %v, asked %v", err, asked)
	}
}

// The phone's keys open no other door, and the phones' door takes no key
// of another list: not the owner's, a share's person's, a kakel's of the
// network, a borrower's, a link's or the one-time claim's. The gate is asked
// about the phones' door alone, and nothing of the others is spent there.
func TestAPhonesKeysOpenNoOtherDoor(t *testing.T) {
	p := servePhones(t, "")
	browser, _ := aKey(t, "")
	p.gate.add("pixel-id", "home", browser.PublicKey())
	for name, addr := range p.at {
		for _, user := range []string{WindowUser, ShareUser("s1"), ShareUser("s2"), "kakel", AgentsUser} {
			if err := dialAt(addr, user, browser, ""); err == nil {
				t.Errorf("the phone's key got in at %s, as %s", name, user)
			}
		}
	}
	if asked, _ := p.gate.counts(); asked != 0 {
		t.Fatalf("the gate was asked %d times about the other doors", asked)
	}
	// Every other key the server knows works where it does, and not at the
	// phones' door.
	if err := dialAt(p.at["port"], WindowUser, p.owner, ""); err != nil {
		t.Fatalf("the owner at the port: %v", err)
	}
	others := map[string]ssh.Signer{"the owner": p.owner, "a share's person": p.anna, "a kakel": p.kakel,
		"a borrower": p.borrows, "a link": p.link}
	for name, key := range others {
		if _, _, err := p.dialPhone(t, "pixel-id", "home", key, testClaim); !refusedWith(err, PhoneSays{Word: PhoneUnpaired}) {
			t.Errorf("%s at the phones' door: %v", name, err)
		}
	}
	if !p.srv.Claiming() {
		t.Error("the one-time claim was spent at the phones' door")
	}
	select {
	case <-p.claimed:
		t.Error("a key was kept by the claim at the phones' door")
	default:
	}
	// The link is still good where it is for.
	if err := dialAt(p.at["share"], ShareUser("s1"), p.link, ""); err != nil {
		t.Errorf("the link, at its share's door, after: %v", err)
	}
}

// RecheckPhones sends away the browsers the gate no longer lets in, and
// leaves the rest, the user's own computers too, as they are. A new list of
// allowed keys sends no phone away.
func TestRecheckPhonesEndsWhatIsNoLongerLetIn(t *testing.T) {
	p := servePhones(t, "")
	one, _ := aKey(t, "")
	two, _ := aKey(t, "")
	p.gate.add("pixel-id", "home", one.PublicKey())
	p.gate.add("pixel-id", "home", two.PublicKey())
	w1, _, err := p.dialPhone(t, "pixel-id", "home", one, "")
	if err != nil {
		t.Fatal(err)
	}
	w2, _, err := p.dialPhone(t, "pixel-id", "home", two, "")
	if err != nil {
		t.Fatal(err)
	}
	p.joinedPhone(t)
	p.joinedPhone(t)
	if err := dialAt(p.at["port"], WindowUser, p.owner, ""); err != nil {
		t.Fatal(err)
	}
	p.srv.SetAllowed(p.srv.allowed.Load())
	if got := p.srv.RecheckPhones(); len(got) != 0 {
		t.Fatalf("nothing changed, and %d were sent away", len(got))
	}
	p.gate.drop("pixel-id", "home", one.PublicKey())
	got := p.srv.RecheckPhones()
	if len(got) != 1 || !refusedWith(got[0].Why, PhoneSays{Word: PhoneUnpaired}) {
		t.Fatalf("sent away %+v", got)
	}
	_ = w1.Wait()
	if w1.Going() != GoingKicked {
		t.Errorf("the first was told %q", w1.Going())
	}
	// A PIN asked for now sends the other away too.
	p.gate.set(func(g *fakeGate) { g.pin = "123456" })
	if got := p.srv.RecheckPhones(); len(got) != 1 || !refusedWith(got[0].Why, PhoneSays{Word: PhonePIN, N: 5}) {
		t.Fatalf("with a PIN asked for, sent away %+v", got)
	}
	_ = w2.Wait()
	waitFor(t, "no phone's browser to be left", func() bool {
		return !slices.ContainsFunc(p.srv.Clients(), func(c *Client) bool { return c.Phone.ID != "" })
	})
}

// A browser the gate doesn't know signs in with the pairing secret while its
// phone is being paired, and is unpaired otherwise.
func TestAPhonePairsWithItsSecret(t *testing.T) {
	p := servePhones(t, "123456")
	browser, _ := aKey(t, "")
	if _, asked, err := p.dialPhone(t, "pixel-id", "home", browser, "the secret"); !refusedWith(err, PhoneSays{Word: PhoneUnpaired}) || len(asked) != 0 {
		t.Fatalf("not pairing: %v, asked %v", err, asked)
	}
	p.pairer.mu.Lock()
	p.pairer.pairing, p.pairer.secret = true, "the secret"
	p.pairer.mu.Unlock()
	if _, asked, err := p.dialPhone(t, "pixel-id", "home", browser, PhonePairing{Secret: "not it"}.Encode()); !refusedWith(err, PhoneSays{Word: PhoneUnpaired}) ||
		!slices.Equal(asked, []PhoneSays{{Word: PhonePair}}) {
		t.Fatalf("a wrong secret: %v, asked %v", err, asked)
	}
	if _, _, err := p.dialPhone(t, "pixel-id", "home", browser, ""); !refusedWith(err, PhoneSays{Word: PhonePair}) {
		t.Fatalf("no answer: %v", err)
	}
	if _, _, err := p.dialPhone(t, "pixel-id", "home", browser, "the secret"); !refusedWith(err, PhoneSays{Word: PhoneUnpaired}) {
		t.Fatalf("an answer that is no JSON: %v", err)
	}
	if _, _, err := p.dialPhone(t, "other-id", "home", browser, PhonePairing{Secret: "the secret"}.Encode()); !refusedWith(err, PhoneSays{Word: PhoneUnpaired}) {
		t.Fatalf("another phone, not being paired: %v", err)
	}
	if _, _, err := p.dialPhone(t, "pixel-id", "home", browser, PhonePairing{Secret: "the secret", Browser: "Firefox"}.Encode()); err != nil {
		t.Fatal(err)
	}
	if _, got := p.pairer.last(); got.Browser != "Firefox" {
		t.Fatalf("the browser's name came as %q", got.Browser)
	}
	if c := p.joinedPhone(t); c.Phone.ID != "pixel-id" {
		t.Fatalf("in as %q", c.Phone.ID)
	}
	if _, tried := p.gate.counts(); tried != 0 {
		t.Fatalf("a pairing tried %d PINs", tried)
	}
}

// Where a PIN is to be chosen, the browser is asked for it with the secret.
// No answer tries nothing, and a right secret without a PIN of six digits is
// refused so, until one comes with it.
func TestAPhoneChoosesItsPINAsItPairs(t *testing.T) {
	p := servePhones(t, "123456")
	browser, _ := aKey(t, "")
	p.pairer.mu.Lock()
	p.pairer.pairing, p.pairer.choose, p.pairer.secret = true, true, "the secret"
	p.pairer.mu.Unlock()
	if _, asked, err := p.dialPhone(t, "pixel-id", "home", browser, ""); !refusedWith(err, PhoneSays{Word: PhonePairPIN}) ||
		!slices.Equal(asked, []PhoneSays{{Word: PhonePairPIN}}) {
		t.Fatalf("no answer: %v, asked %v", err, asked)
	}
	if n, _ := p.pairer.last(); n != 0 {
		t.Fatalf("no answer was taken %d times", n)
	}
	for _, pin := range []string{"", "12345", "1234567", "12345a"} {
		if _, _, err := p.dialPhone(t, "pixel-id", "home", browser, PhonePairing{Secret: "the secret", PIN: pin}.Encode()); !refusedWith(err, PhoneSays{Word: PhonePairPIN}) {
			t.Fatalf("PIN %q: %v", pin, err)
		}
	}
	if _, _, err := p.dialPhone(t, "pixel-id", "home", browser, PhonePairing{Secret: "not it", PIN: "654321"}.Encode()); !refusedWith(err, PhoneSays{Word: PhoneUnpaired}) {
		t.Fatalf("a wrong secret: %v", err)
	}
	if _, _, err := p.dialPhone(t, "pixel-id", "home", browser, PhonePairing{Secret: "the secret", PIN: "654321"}.Encode()); err != nil {
		t.Fatal(err)
	}
	if _, got := p.pairer.last(); got.PIN != "654321" {
		t.Fatalf("the PIN came as %q", got.PIN)
	}
	if _, tried := p.gate.counts(); tried != 0 {
		t.Fatalf("a pairing tried %d PINs", tried)
	}
}

// A pairing's answer is JSON of at most MostPhonePairing bytes, with a
// secret.
func TestPhonePairingOnTheWire(t *testing.T) {
	p := PhonePairing{Secret: "c2VjcmV0c2VjcmV0c2VjcmV0", PIN: "123456", Browser: "Firefox"}
	if got, ok := ParsePhonePairing(p.Encode()); !ok || got != p {
		t.Fatalf("%+v read as %+v, %v", p, got, ok)
	}
	long := PhonePairing{Secret: "c2VjcmV0c2VjcmV0c2VjcmV0", Browser: strings.Repeat("x", 300)}
	if got, ok := ParsePhonePairing(long.Encode()); !ok || got.Browser != "" || got.Secret != long.Secret {
		t.Fatalf("a long browser's name: %+v, %v", got, ok)
	}
	for _, bad := range []string{"", "secret", `{}`, `{"secret":""}`, `{"secret":"` + strings.Repeat("x", 300) + `"}`} {
		if got, ok := ParsePhonePairing(bad); ok {
			t.Errorf("%q read as %+v", bad, got)
		}
	}
}

// The phones' browsers part way through signing in are counted apart: a hub
// that holds many keeps nobody else out.
func TestPhonesSigningInKeepNobodyOut(t *testing.T) {
	p := servePhones(t, "")
	var held []net.Conn
	for range phoneHandshakesAtOnce + 1 {
		a, b := tcpPair(t)
		held = append(held, a)
		go func() { _ = p.door.Bring(t.Context(), b, "pixel-id", "home") }()
	}
	t.Cleanup(func() {
		for _, c := range held {
			_ = c.Close()
		}
	})
	waitFor(t, "the phones' handshakes to fill", func() bool {
		p.srv.mu.Lock()
		defer p.srv.mu.Unlock()
		return len(p.srv.arriving) == phoneHandshakesAtOnce
	})
	if err := dialAt(p.at["port"], WindowUser, p.owner, ""); err != nil {
		t.Fatalf("the owner was kept out: %v", err)
	}
	// The one past them was turned away, said with the phones' limit.
	waitFor(t, "the one past them to be turned away", func() bool { return p.said("was turned away") })
	if want := fmt.Sprintf("%d of the phones' browsers are already signing in", phoneHandshakesAtOnce); !p.said(want) {
		t.Fatalf("said %q, not %q", p.errs, want)
	}
}

// ParsePhoneSays reads what String wrote, and nothing else.
func TestPhoneSaysOnTheWire(t *testing.T) {
	for _, s := range []PhoneSays{{Word: PhonePIN, N: 3}, {Word: PhonePIN, N: 5, Wait: 3}, {Word: PhoneWait, N: 4, Wait: 2}, {Word: PhoneWait, N: 4}, {Word: PhoneLocked}, {Word: PhoneUnpaired}, {Word: PhonePair}, {Word: PhonePairPIN}, {Word: PhoneFailed}} {
		if got, ok := ParsePhoneSays(s.String()); !ok || got != s {
			t.Errorf("%v read as %v, %v", s, got, ok)
		}
	}
	for _, bad := range []string{"", "pin", "pin -1", "pin 03", "wait x", "locked 1", "failed 1", "pin 3 ", "pin 3 0", "pin 3 1 1", "wait 3", "wait 3 x", "nope"} {
		if got, ok := ParsePhoneSays(bad); ok {
			t.Errorf("%q read as %v", bad, got)
		}
	}
}

// A browser asked about just before a RecheckPhones is asked again before it
// is let in: the key taken off as it signed in keeps it out.
func TestARecheckAsABrowserSignsIn(t *testing.T) {
	p := servePhones(t, "")
	browser, _ := aKey(t, "")
	p.gate.add("pixel-id", "home", browser.PublicKey())
	p.gate.set(func(g *fakeGate) {
		g.asking = func(n int) {
			// The second Ask is the one as it is let in: a new roster
			// takes the key off, and is checked, then.
			if n == 2 {
				g.keys = map[string]bool{}
				p.srv.RecheckPhones()
			}
		}
	})
	_, _, err := p.dialPhone(t, "pixel-id", "home", browser, "")
	if err == nil {
		// The sign-in had passed: it is hung up on at once.
		time.Sleep(50 * time.Millisecond)
	}
	if slices.ContainsFunc(p.srv.Clients(), func(c *Client) bool { return c.Phone.ID != "" }) {
		t.Fatal("a browser whose key went as it signed in is in")
	}
	if asked, _ := p.gate.counts(); asked != 3 {
		t.Fatalf("the gate was asked %d times, want 3", asked)
	}
}

// Ending the phones' way sends every browser that came by it away, and the
// user's own computers stay.
func TestEndingThePhonesWay(t *testing.T) {
	p := servePhones(t, "")
	browser, _ := aKey(t, "")
	p.gate.add("pixel-id", "home", browser.PublicKey())
	door := NewPhoneDoor(p.host)
	way, err := p.srv.Serve(door)
	if err != nil {
		t.Fatal(err)
	}
	p.door = door
	w, _, err := p.dialPhone(t, "pixel-id", "home", browser, "")
	if err != nil {
		t.Fatal(err)
	}
	p.joinedPhone(t)
	owner, err := ssh.Dial("tcp", p.at["port"], &ssh.ClientConfig{User: WindowUser, Auth: []ssh.AuthMethod{ssh.PublicKeys(p.owner)},
		HostKeyCallback: ssh.InsecureIgnoreHostKey(), Timeout: 5 * time.Second})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = owner.Close() }()
	if err := way.End(); err != nil {
		t.Fatal(err)
	}
	_ = w.Wait()
	if w.Going() != GoingStopped {
		t.Errorf("the browser was told %q", w.Going())
	}
	waitFor(t, "the owner alone to be in", func() bool {
		cs := p.srv.Clients()
		return len(cs) == 1 && cs[0].Phone.ID == ""
	})
	_, end := tcpPair(t)
	if err := door.Bring(t.Context(), end, "pixel-id", "home"); !errors.Is(err, ErrDoorClosed) {
		t.Errorf("a door whose way ended took a stream: %v", err)
	}
}

// A phone's page that goes out of sight says it shows no pane, and stays connected: the terminal it set the size of
// gets the served window's size back at once, not once the connection times out. Back in sight, it takes it again.
func TestAPageOutOfSightGivesTheSizeBackAtOnce(t *testing.T) {
	v := serveViewed(t, 1, nil, nil)
	w := v.wins[0]
	sess := attached(t, w, "p1", 40, 60)
	v.sizes.waitSized(t, "p1 40x60")
	if err := w.Shown(nil); err != nil {
		t.Fatal(err)
	}
	v.sizes.waitSized(t, "p1 0x0")
	if _, err := sess.Write([]byte("x")); err != nil {
		t.Fatalf("out of sight, the terminal can't be written to: %v", err)
	}
	if err := w.Shown([]string{"p1"}); err != nil {
		t.Fatal(err)
	}
	v.sizes.waitSized(t, "p1 40x60")
}

// Whose phone's window a pane stands in is said to a client that reaches the whole window, and to none held to some
// of its panes. A client of an older build reads the list as it did.
func TestOnlyAWholeClientHearsWhosePhonesWindowAPaneIsIn(t *testing.T) {
	snap := Snapshot{Run: "r1", Open: []Open{
		{ID: "p1", Host: "Local", Kind: "terminal", Label: "one", Shell: true, Phone: "phone-1"},
		{ID: "p2", Host: "Local", Kind: "terminal", Label: "two", Shell: true},
	}}
	if got := (&Scope{Panes: []string{"p1"}}).filtered(snap); len(got.Open) != 1 || got.Open[0].Phone != "" {
		t.Fatalf("a scoped client is told %+v", got.Open)
	}
	raw, err := json.Marshal(snap)
	if err != nil {
		t.Fatal(err)
	}
	var back Snapshot
	if err := json.Unmarshal(raw, &back); err != nil || back.Open[0].Phone != "phone-1" || back.Open[1].Phone != "" {
		t.Fatalf("read back, the list is %+v: %v", back.Open, err)
	}
	// An older build's Open has no Phone, and reads the rest.
	var older struct {
		Open []struct {
			ID    string `json:"id"`
			Label string `json:"label"`
		} `json:"open"`
	}
	if err := json.Unmarshal(raw, &older); err != nil || len(older.Open) != 2 || older.Open[0].Label != "one" {
		t.Fatalf("an older build reads %+v: %v", older, err)
	}
}

// phoneMay is what a phone's browser may open and ask here, for every
// channel and request type serve has: what the user's own other computer
// may, but the network's kakels' own, the SSH agent and the shares'.
var phoneMay = map[string]bool{
	chanControl: true, SessionChannel: true, AttachInChannel: true, SessionOnChannel: true, SessionInChannel: true,
	SessionWindowChannel: true, chanFiles: true, chanScreens: true, chanClipboard: true, chanLog: true,
	chanDirect: true, chanDial: true,
	chanLend: false, chanPort: false, chanAgent: false, chanAgentShare: false,

	reqTunnels: true, reqDisconnect: true, reqStartAgain: true, reqStartAgainConnected: true,
	reqAgent: false, reqNoAgent: false, reqAgentShares: false, reqCarry: false,
	reqNetwork: false, reqNetworkHeads: false, reqNetworkRosters: false,
	reqShareOf: false, reqKeep: false, reqKeepLasting: false, reqName: false, reqLeave: false,
	// What goes on a channel, or from the served window, and never as a
	// request of the connection's own.
	reqArrange: false, reqEnd: false, reqRename: false, reqIn: false, reqShown: false, reqFocus: false,
	reqLayout: false, reqTheme: false, reqSizeBy: false, reqWait: false, reqShareView: false, reqTook: false,
	reqOpened: false, reqCloseThere: false, reqWindowChange: false, reqExitStatus: false, reqExitSignal: false,
	reqPing: false, reqAlive: false,
}

// serveTypes are the names of serve's channel and request types, read from
// its source: each constant whose name begins with chan or req, or ends with
// Channel, and is a string.
func serveTypes(t *testing.T) map[string]string {
	t.Helper()
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]string{}
	fset := token.NewFileSet()
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") {
			continue
		}
		file, err := parser.ParseFile(fset, f, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		for _, d := range file.Decls {
			g, ok := d.(*ast.GenDecl)
			if !ok || g.Tok != token.CONST {
				continue
			}
			for _, spec := range g.Specs {
				v := spec.(*ast.ValueSpec)
				for i, name := range v.Names {
					n := name.Name
					if !strings.HasPrefix(n, "chan") && !strings.HasPrefix(n, "req") && !strings.HasSuffix(n, "Channel") {
						continue
					}
					if i >= len(v.Values) {
						continue
					}
					lit, ok := v.Values[i].(*ast.BasicLit)
					if !ok || lit.Kind != token.STRING {
						continue
					}
					s, err := strconv.Unquote(lit.Value)
					if err != nil {
						t.Fatal(err)
					}
					out[n] = s
				}
			}
		}
	}
	return out
}

// What a phone's browser may open and ask is a list of what it may: every
// other channel and request is refused, one added later too, until somebody
// opens it to phones on purpose.
func TestAPhoneMayOnlyWhatItIsLetDo(t *testing.T) {
	types := serveTypes(t)
	isChannel := map[string]bool{}
	for name, kind := range types {
		if _, ok := phoneMay[kind]; !ok {
			t.Errorf("%s (%q) is new: say in phoneMay whether a phone's browser may use it", name, kind)
		}
		isChannel[kind] = !strings.HasPrefix(name, "req")
	}
	if t.Failed() {
		return
	}
	p := servePhones(t, "")
	browser, _ := aKey(t, "")
	p.gate.add("pixel-id", "home", browser.PublicKey())
	w, _, err := p.dialPhone(t, "pixel-id", "home", browser, "")
	if err != nil {
		t.Fatal(err)
	}
	p.joinedPhone(t)
	for kind, may := range phoneMay {
		if isChannel[kind] {
			ch, _, err := w.client.OpenChannel(kind, nil)
			if err == nil {
				_ = ch.Close()
			}
			var refused *ssh.OpenChannelError
			if denied := errors.As(err, &refused) && refused.Message == phoneOnly; denied == may {
				t.Errorf("the channel %q: %v, and a phone may: %v", kind, err, may)
			}
			continue
		}
		_, said, err := w.client.SendRequest(kind, true, nil)
		if err != nil {
			t.Fatalf("ask %q: %v", kind, err)
		}
		if denied := string(said) == phoneOnly; denied == may {
			t.Errorf("the request %q: %q, and a phone may: %v", kind, said, may)
		}
	}
	// One that serve doesn't know is no more a phone's.
	if _, said, err := w.client.SendRequest("new@kakel", true, nil); err != nil || string(said) != phoneOnly {
		t.Errorf("a request serve doesn't know: %q, %v", said, err)
	}
	if _, _, err := w.client.OpenChannel("new@kakel", nil); err == nil || !strings.Contains(err.Error(), phoneOnly) {
		t.Errorf("a channel serve doesn't know: %v", err)
	}
}

// What a refusal says counts its tries and seconds in plain English: one
// is "1 try", not "1 tries".
func TestPhoneRefusedSaysOneAndMany(t *testing.T) {
	for _, c := range []struct {
		says PhoneSays
		want string
	}{
		{PhoneSays{Word: PhonePIN, N: 1, Wait: 3}, "serve: wrong PIN, 1 try left before the phone is locked: wait 3 seconds for the next"},
		{PhoneSays{Word: PhonePIN, N: 7}, "serve: wrong PIN, 7 tries left before the phone is locked"},
		{PhoneSays{Word: PhoneWait, N: 5, Wait: 1}, "serve: wait 1 second after a wrong PIN, 5 tries left before the phone is locked"},
		{PhoneSays{Word: PhoneWait, N: 1, Wait: 2}, "serve: wait 2 seconds after a wrong PIN, 1 try left before the phone is locked"},
	} {
		if got := (&PhoneRefusedError{Says: c.says}).Error(); got != c.want {
			t.Errorf("%+v says %q, not %q", c.says, got, c.want)
		}
	}
}
