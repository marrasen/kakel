package serve

import (
	"context"
	"net"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/marrasen/kakel/session"
	"golang.org/x/crypto/ssh"
)

// shareRig is a window serving three panes to its owner's key, as remote
// access, and to shares: on a port, and through a CodeDoor.
type shareRig struct {
	srv  *Server
	host ssh.Signer
	// owner is the key remote access lets in.
	owner ssh.Signer
	// code is the address of the CodeDoor.
	code string
	// asks are the questions put to the user, for the test to answer.
	asks chan *asked
}

// asked is one question put to the user.
type asked struct {
	c      *Client
	ctx    context.Context
	answer chan bool
}

// shareScopes are what a client of each share reaches.
var shareScopes = map[string]*Scope{
	"s1": {Panes: []string{"p1"}, Type: true},
	"s2": {Panes: []string{"p2"}},
}

// serveShares starts a rig with shares, cfg changing anything else.
func serveShares(t *testing.T, shares []Share, cfg Config) *shareRig {
	t.Helper()
	owner, line := aKey(t, "owner@desk")
	host, err := HostKey(t.TempDir() + "/host_key")
	if err != nil {
		t.Fatalf("host key: %v", err)
	}
	keys, err := ParseAllowed([]byte(line), "the test")
	if err != nil {
		t.Fatalf("allowed: %v", err)
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen for the code: %v", err)
	}
	r := &shareRig{host: host, owner: owner, code: ln.Addr().String(), asks: make(chan *asked, 8)}
	snap := Snapshot{Window: "kakel", Run: "r1", Open: []Open{
		{ID: "p1", Host: "Local", Kind: "terminal", Label: "one", Shell: true, Cols: 80, Rows: 24},
		{ID: "p2", Host: "Local", Kind: "terminal", Label: "two", Shell: true, Cols: 80, Rows: 24},
		{ID: "p3", Host: "Local", Kind: "terminal", Label: "secret", Shell: true, Cols: 80, Rows: 24},
	}, Machines: []Machine{{Key: "m1", Name: "server"}}}
	cfg.Addr, cfg.HostKey, cfg.Allowed = "127.0.0.1:0", host, keys
	if cfg.OnError == nil {
		cfg.OnError = func(error) {}
	}
	cfg.Listeners = append(cfg.Listeners, CodeDoor(ln, "s1", 0))
	cfg.Shares = shares
	cfg.Opens = func() Snapshot { return snap }
	cfg.Attach = func(want Attached, cols, rows int) (session.Session, error) {
		return newEchoSession(cols, rows), nil
	}
	cfg.ScopeFor = func(c *Client) *Scope {
		if c.Share() == "" || c.Share() == "all" {
			// Remote access, and a share of everything.
			return nil
		}
		if sc := shareScopes[c.Share()]; sc != nil {
			return sc
		}
		return &Scope{}
	}
	cfg.Ask = func(ctx context.Context, c *Client) bool {
		a := &asked{c: c, ctx: ctx, answer: make(chan bool, 1)}
		r.asks <- a
		select {
		case yes := <-a.answer:
			return yes
		case <-ctx.Done():
			return false
		}
	}
	s, err := Listen(cfg)
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	r.srv = s
	t.Cleanup(func() { _ = s.Close() })
	return r
}

// dial reaches the rig at addr as user, offering keys, checking the
// host key with check, or by the rig's own key when nil.
func (r *shareRig) dial(t *testing.T, addr, user string, check ssh.HostKeyCallback, keys ...ssh.Signer) (*Window, error) {
	t.Helper()
	if check == nil {
		check = ssh.FixedHostKey(r.host.PublicKey())
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	w, err := Dial(ctx, DialConfig{Addr: addr, User: user, Keys: keys, HostKey: check})
	if err == nil {
		t.Cleanup(func() { _ = w.Close() })
	}
	return w, err
}

// link makes a link to share id and opens it.
func (r *shareRig) link(t *testing.T, id string) (*Window, LinkSecret) {
	t.Helper()
	secret, err := r.srv.NewLink(id, 0)
	if err != nil {
		t.Fatalf("make a link: %v", err)
	}
	w, err := r.dialLink(t, secret)
	if err != nil {
		t.Fatalf("open the link: %v", err)
	}
	return w, secret
}

// dialLink signs in with a link, as whoever opens it does.
func (r *shareRig) dialLink(t *testing.T, secret LinkSecret) (*Window, error) {
	t.Helper()
	key, err := secret.Key()
	if err != nil {
		t.Fatalf("the link's key: %v", err)
	}
	return r.dial(t, r.srv.Addr(), "", secret.HostKeyCallback(), key)
}

// question waits for the user to be asked.
func (r *shareRig) question(t *testing.T) *asked {
	t.Helper()
	select {
	case a := <-r.asks:
		return a
	case <-time.After(5 * time.Second):
		t.Fatal("the user was never asked")
	}
	return nil
}

// client waits for the server's client that says ok.
func (r *shareRig) client(t *testing.T, what string, ok func(*Client) bool) *Client {
	t.Helper()
	var got *Client
	waitFor(t, what, func() bool {
		for _, c := range r.srv.Clients() {
			if ok(c) {
				got = c
				return true
			}
		}
		return false
	})
	return got
}

// ids are the IDs of what a window says it has open.
func ids(open []Open) []string {
	var out []string
	for _, o := range open {
		out = append(out, o.ID)
	}
	return out
}

// reaches waits for w to be told it reaches just want.
func reaches(t *testing.T, w *Window, want ...string) {
	t.Helper()
	waitForOpens(t, w, func(open []Open) bool { return slices.Equal(ids(open), want) }, "the panes "+join(want))
}

func join(s []string) string {
	out := ""
	for i, x := range s {
		if i > 0 {
			out += ", "
		}
		out += x
	}
	return out
}

// ended waits for w's connection to end, and is why it was told.
func ended(t *testing.T, w *Window) string {
	t.Helper()
	done := make(chan struct{})
	go func() {
		_ = w.Wait()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("the connection never ended")
	}
	return w.Going()
}

// A link lets one caller in, to its share's scope, and nobody after.
func TestALinkLetsInOnce(t *testing.T) {
	r := serveShares(t, []Share{{ID: "s1"}}, Config{})
	w, secret := r.link(t, "s1")
	reaches(t, w, "p1")
	c := r.client(t, "the link's client", func(c *Client) bool { return c.Share() == "s1" })
	if c.Via() != ViaLink || c.Back() || c.Waiting() {
		t.Errorf("the link's client came in via %q, back %v, waiting %v", c.Via(), c.Back(), c.Waiting())
	}
	if c.Key() != nil {
		t.Error("a link's own key is offered to be remembered")
	}
	if _, err := w.Attach(Open{ID: "p1"}, 80, 24); err != nil {
		t.Errorf("the link's client could not attach to its pane: %v", err)
	}
	if _, err := r.dialLink(t, secret); err == nil {
		t.Fatal("a link let a second caller in")
	}
	// Even after the first has gone.
	_ = w.Close()
	waitFor(t, "the first to go", func() bool { return len(r.srv.Clients()) == 0 })
	if _, err := r.dialLink(t, secret); err == nil {
		t.Fatal("a used link let a caller in once its first had gone")
	}
}

// Of two callers who open the same link at the same moment, one gets in.
func TestALinkOpenedTwiceAtOnceLetsInOne(t *testing.T) {
	r := serveShares(t, []Share{{ID: "s1"}}, Config{})
	for round := range 10 {
		secret, err := r.srv.NewLink("s1", 0)
		if err != nil {
			t.Fatalf("make a link: %v", err)
		}
		var in atomic.Int32
		var wg sync.WaitGroup
		for range 2 {
			wg.Go(func() {
				if _, err := r.dialLink(t, secret); err == nil {
					in.Add(1)
				}
			})
		}
		wg.Wait()
		if got := in.Load(); got != 1 {
			t.Fatalf("round %d: %d callers got in with one link", round, got)
		}
	}
}

// A link that has run out lets nobody in, and nor does one of a share
// that has gone.
func TestALinkThatRanOutLetsNobodyIn(t *testing.T) {
	r := serveShares(t, []Share{{ID: "s1"}, {ID: "s2"}}, Config{})
	secret, err := r.srv.NewLink("s1", 30*time.Millisecond)
	if err != nil {
		t.Fatalf("make a link: %v", err)
	}
	time.Sleep(80 * time.Millisecond)
	if _, err := r.dialLink(t, secret); err == nil {
		t.Fatal("a link that ran out let a caller in")
	}
	secret, err = r.srv.NewLink("s2", 0)
	if err != nil {
		t.Fatalf("make a link: %v", err)
	}
	r.srv.SetShares([]Share{{ID: "s1"}})
	if _, err := r.dialLink(t, secret); err == nil {
		t.Fatal("a link to a share that has gone let a caller in")
	}
	if _, err := r.srv.NewLink("s2", 0); err == nil {
		t.Fatal("a link was made to a share that is not there")
	}
}

// The link checks the window by its host key, with no known_hosts: a
// window that did not make it is not taken for the one that did.
func TestALinkChecksTheHostKey(t *testing.T) {
	r := serveShares(t, []Share{{ID: "s1"}}, Config{})
	other := serveShares(t, []Share{{ID: "s1"}}, Config{})
	secret, err := r.srv.NewLink("s1", 0)
	if err != nil {
		t.Fatalf("make a link: %v", err)
	}
	if !secret.MadeBy(r.host.PublicKey()) || secret.MadeBy(other.host.PublicKey()) || secret.MadeBy(nil) {
		t.Fatal("the link does not tell its window's host key from another")
	}
	read, err := ParseLinkSecret(secret.String())
	if err != nil || read != secret {
		t.Fatalf("the link read back as %v, %v", read, err)
	}
	if _, err := ParseLinkSecret(secret.String()[1:]); err == nil {
		t.Error("a link cut short was read")
	}
	if _, err := ParseLinkSecret(secret.String() + "A"); err == nil {
		t.Error("a link with more on the end was read")
	}
	key, _ := secret.Key()
	// The link's window is the other: nothing reaches it.
	if _, err := other.dial(t, other.srv.Addr(), "", secret.HostKeyCallback(), key); err == nil {
		t.Fatal("the link was taken to a window that did not make it")
	}
	if _, err := r.dialLink(t, secret); err != nil {
		t.Fatalf("the link did not reach its own window: %v", err)
	}
}

// Nobody gets in by a key no way in knows, through the port or by the
// code, nor comes back to a seat it never had.
func TestAnUnknownKeyGetsInNowhere(t *testing.T) {
	r := serveShares(t, []Share{{ID: "s1"}}, Config{})
	stranger, _ := aKey(t, "stranger")
	for _, try := range []struct{ what, addr, user string }{
		{"the port", r.srv.Addr(), ""},
		{"the code, with no share taking it", r.code, ""},
		{"the port, coming back", r.srv.Addr(), BackUser},
		{"the code, coming back", r.code, BackUser},
	} {
		if _, err := r.dial(t, try.addr, try.user, nil, stranger); err == nil {
			t.Errorf("an unknown key got in through %s", try.what)
		}
	}
	// Remote access does not come back to a seat either.
	if _, err := r.dial(t, r.srv.Addr(), BackUser, nil, r.owner); err == nil {
		t.Error("the owner's key came back to a seat it never had")
	}
}

// Remote access is as it was, with shares beside it: the owner's key
// reaches everything, held to no scope.
func TestRemoteAccessIsAsBeforeBesideShares(t *testing.T) {
	r := serveShares(t, []Share{{ID: "s1", Code: true, Ask: true}}, Config{})
	for _, addr := range []string{r.srv.Addr(), r.code} {
		w, err := r.dial(t, addr, "", nil, r.owner)
		if err != nil {
			t.Fatalf("the owner could not connect through %s: %v", addr, err)
		}
		reaches(t, w, "p1", "p2", "p3")
		if share, err := w.Share(); err == nil {
			t.Errorf("the owner was told it is in share %q", share)
		}
		if len(w.Machines()) != 1 || w.Waiting() || w.WatchOnly() {
			t.Errorf("the owner was told machines %v, waiting %v, watch %v", w.Machines(), w.Waiting(), w.WatchOnly())
		}
		_ = w.Close()
	}
	for _, c := range r.srv.Clients() {
		if c.Share() != "" || c.Scope() != nil {
			t.Errorf("the owner signed in to share %q, scope %v", c.Share(), c.Scope())
		}
	}
	// The owner is not asked about.
	select {
	case a := <-r.asks:
		t.Fatalf("the user was asked about %s", a.c.Name)
	default:
	}
}

// A known person signs in to the share that lists them, to its scope,
// even when remote access knows their key too.
func TestAKnownPersonSignsInToTheirShare(t *testing.T) {
	anna, line := aKey(t, "anna@home")
	people, err := ParseAllowed([]byte(line), "the test")
	if err != nil {
		t.Fatal(err)
	}
	r := serveShares(t, []Share{{ID: "s2", People: people}}, Config{})
	w, err := r.dial(t, r.srv.Addr(), "", nil, anna)
	if err != nil {
		t.Fatalf("anna could not sign in: %v", err)
	}
	reaches(t, w, "p2")
	if !w.WatchOnly() {
		t.Error("anna was not told she only watches")
	}
	c := r.client(t, "anna", func(c *Client) bool { return c.Share() == "s2" })
	if c.Via() != ViaPerson || c.Name != "anna@home" {
		t.Errorf("anna came in via %q as %q", c.Via(), c.Name)
	}
	if k := c.Key(); k == nil || string(k.Marshal()) != string(anna.PublicKey().Marshal()) {
		t.Error("anna's own key is not the one to remember")
	}
	// Taken off the share's people, she is sent away.
	r.srv.SetShares([]Share{{ID: "s2"}})
	if why := ended(t, w); why != GoingKicked {
		t.Errorf("anna was told %q", why)
	}
	if _, err := r.dial(t, r.srv.Addr(), "", nil, anna); err == nil {
		t.Error("anna got in once taken off")
	}
}

// The code lets any key in, but only through the CodeDoor.
func TestTheCodeLetsAnyKeyIn(t *testing.T) {
	r := serveShares(t, []Share{{ID: "s1", Code: true}}, Config{})
	someone, _ := aKey(t, "someone")
	if _, err := r.dial(t, r.srv.Addr(), "", nil, someone); err == nil {
		t.Fatal("an unknown key got in through the port, not the code")
	}
	w, err := r.dial(t, r.code, "", nil, someone)
	if err != nil {
		t.Fatalf("the code did not let a key in: %v", err)
	}
	reaches(t, w, "p1")
	c := r.client(t, "the code's client", func(c *Client) bool { return c.Share() == "s1" })
	if c.Via() != ViaCode {
		t.Errorf("came in via %q", c.Via())
	}
}

// A share that asks lets a caller in to nothing, waiting; yes widens it
// to the share's scope.
func TestAskingWaitsAndAllowWidens(t *testing.T) {
	r := serveShares(t, []Share{{ID: "s1", Ask: true}}, Config{})
	w, _ := r.link(t, "s1")
	a := r.question(t)
	waitFor(t, "the caller to be told it waits", w.Waiting)
	if got := w.Opens(); len(got) != 0 {
		t.Fatalf("a caller waiting was told of %v", ids(got))
	}
	if !a.c.Waiting() || a.c.Share() != "s1" {
		t.Fatalf("the caller asked about is waiting %v, share %q", a.c.Waiting(), a.c.Share())
	}
	if _, err := w.Attach(Open{ID: "p1"}, 80, 24); err == nil {
		t.Fatal("a caller waiting attached to a pane")
	}
	// Nothing else lets it in meanwhile.
	if r.srv.SetScope(a.c, &Scope{Panes: []string{"p1", "p2", "p3"}, Type: true}) {
		t.Fatal("SetScope let in a caller the user has not answered about")
	}
	a.answer <- true
	reaches(t, w, "p1")
	waitFor(t, "the caller to be told it is in", func() bool { return !w.Waiting() })
	if a.c.Waiting() {
		t.Error("the server still has the caller waiting")
	}
	if _, err := w.Attach(Open{ID: "p1"}, 80, 24); err != nil {
		t.Errorf("a caller let in could not attach: %v", err)
	}
	select {
	case <-a.ctx.Done():
	case <-time.After(5 * time.Second):
		t.Error("the question still stands once answered")
	}
}

// A share that asks lets a caller in to everything, when that is what
// it shares.
func TestAllowWidensToEverything(t *testing.T) {
	r := serveShares(t, []Share{{ID: "all", Ask: true}}, Config{})
	w, _ := r.link(t, "all")
	a := r.question(t)
	waitFor(t, "the caller to be told it waits", w.Waiting)
	a.answer <- true
	reaches(t, w, "p1", "p2", "p3")
	if a.c.Scope() != nil {
		t.Errorf("held to %v, not everything", a.c.Scope())
	}
}

// No ends the connection with the reason, and the caller cannot come
// back.
func TestRefusedGetsInNowhere(t *testing.T) {
	r := serveShares(t, []Share{{ID: "s1", Ask: true}}, Config{})
	w, _ := r.link(t, "s1")
	mine, _ := aKey(t, "tab")
	if err := w.Keep(mine); err != nil {
		t.Fatalf("keep a key: %v", err)
	}
	a := r.question(t)
	a.answer <- false
	if why := ended(t, w); why != GoingRefused {
		t.Errorf("a caller refused was told %q", why)
	}
	if _, err := r.dial(t, r.srv.Addr(), BackUser, nil, mine); err == nil {
		t.Error("a caller refused came back")
	}
}

// Nobody answering in time is a no, said so.
func TestNobodyAnsweringEndsIt(t *testing.T) {
	r := serveShares(t, []Share{{ID: "s1", Ask: true}}, Config{AskFor: 100 * time.Millisecond})
	w, _ := r.link(t, "s1")
	a := r.question(t)
	if why := ended(t, w); why != GoingUnanswered {
		t.Errorf("a caller nobody answered was told %q", why)
	}
	select {
	case <-a.ctx.Done():
	case <-time.After(5 * time.Second):
		t.Error("the question still stands")
	}
	// A late yes changes nothing.
	a.answer <- true
	time.Sleep(20 * time.Millisecond)
	if n := len(r.srv.Clients()); n != 0 {
		t.Errorf("%d clients are in after a late yes", n)
	}
}

// Known people and the code are asked about too, when the share asks.
func TestPeopleAndTheCodeAreAskedAbout(t *testing.T) {
	anna, line := aKey(t, "anna@home")
	people, _ := ParseAllowed([]byte(line), "the test")
	r := serveShares(t, []Share{{ID: "s1", People: people, Code: true, Ask: true}}, Config{})
	someone, _ := aKey(t, "someone")
	for _, try := range []struct {
		what, addr string
		key        ssh.Signer
		via        Via
	}{
		{"anna", r.srv.Addr(), anna, ViaPerson},
		{"the code", r.code, someone, ViaCode},
	} {
		w, err := r.dial(t, try.addr, "", nil, try.key)
		if err != nil {
			t.Fatalf("%s could not sign in: %v", try.what, err)
		}
		a := r.question(t)
		if a.c.Via() != try.via {
			t.Errorf("%s came in via %q", try.what, a.c.Via())
		}
		waitFor(t, try.what+" to wait", w.Waiting)
		a.answer <- true
		reaches(t, w, "p1")
	}
}

// A caller that came by the code is remembered by the key it signed in with,
// also where the key it comes back to its seat with is here before the user
// is asked: that one is gone once its kakel closes.
func TestTheKeyToRememberIsTheOneSignedInWith(t *testing.T) {
	r := serveShares(t, []Share{{ID: "s1", Code: true, Ask: true}}, Config{})
	own, _ := aKey(t, "own")
	w, err := r.dial(t, r.code, "", nil, own)
	if err != nil {
		t.Fatal(err)
	}
	tab, _ := aKey(t, "tab")
	if err := w.Keep(tab); err != nil {
		t.Fatalf("keep a key: %v", err)
	}
	a := r.question(t)
	if k := a.c.KeyToRemember(); k == nil || string(k.Marshal()) != string(own.PublicKey().Marshal()) {
		t.Error("the key to remember is not the one it signed in with")
	}
	a.answer <- true
	reaches(t, w, "p1")
}

// A caller that hands over a key comes back with it, to the same scope
// and not asked again.
func TestComingBackWithAKeptKey(t *testing.T) {
	r := serveShares(t, []Share{{ID: "s1", Ask: true}}, Config{})
	w, secret := r.link(t, "s1")
	mine, _ := aKey(t, "tab")
	if err := w.Keep(mine); err != nil {
		t.Fatalf("keep a key: %v", err)
	}
	r.question(t).answer <- true
	reaches(t, w, "p1")
	first := r.client(t, "the first", func(c *Client) bool { return c.Share() == "s1" })
	if k := first.Key(); k == nil || string(k.Marshal()) != string(mine.PublicKey().Marshal()) {
		t.Error("the key handed over is not the one to remember")
	}
	_ = w.Close()
	waitFor(t, "the first to go", func() bool { return len(r.srv.Clients()) == 0 })

	back, err := r.dial(t, r.srv.Addr(), BackUser, secret.HostKeyCallback(), mine)
	if err != nil {
		t.Fatalf("could not come back: %v", err)
	}
	reaches(t, back, "p1")
	c := r.client(t, "the one back", func(c *Client) bool { return c.Share() == "s1" })
	if !c.Back() || c.Via() != ViaLink || c.Waiting() {
		t.Errorf("came back %v via %q waiting %v", c.Back(), c.Via(), c.Waiting())
	}
	if k := c.Key(); k == nil || string(k.Marshal()) != string(mine.PublicKey().Marshal()) {
		t.Error("the key it came back with is not the one to remember")
	}
	select {
	case a := <-r.asks:
		t.Fatalf("the user was asked again about %v", a.c.Name)
	default:
	}

	// Back once more while that one is still there: the newer has the
	// seat, and the older is told why it goes.
	again, err := r.dial(t, r.srv.Addr(), BackUser, nil, mine)
	if err != nil {
		t.Fatalf("could not come back a second time: %v", err)
	}
	reaches(t, again, "p1")
	if why := ended(t, back); why != GoingReplaced {
		t.Errorf("the older connection was told %q", why)
	}
	// A key handed over is no way in as anything else.
	if _, err := r.dial(t, r.srv.Addr(), "", nil, mine); err == nil {
		t.Error("a kept key got in without coming back")
	}
}

// A known person comes back to their seat by their own key, not asked
// again; signing in as usual is a new seat, asked about.
func TestAPersonComesBackByTheirKey(t *testing.T) {
	anna, line := aKey(t, "anna@home")
	people, _ := ParseAllowed([]byte(line), "the test")
	r := serveShares(t, []Share{{ID: "s1", People: people, Ask: true}}, Config{})
	w, err := r.dial(t, r.srv.Addr(), "", nil, anna)
	if err != nil {
		t.Fatal(err)
	}
	r.question(t).answer <- true
	reaches(t, w, "p1")
	_ = w.Close()
	waitFor(t, "anna to go", func() bool { return len(r.srv.Clients()) == 0 })
	back, err := r.dial(t, r.srv.Addr(), BackUser, nil, anna)
	if err != nil {
		t.Fatalf("anna could not come back: %v", err)
	}
	reaches(t, back, "p1")
	select {
	case <-r.asks:
		t.Fatal("anna was asked about again coming back")
	default:
	}
}

// A person who leaves while being asked about and signs in again as
// usual takes the same seat: still waiting, not asked a second time,
// and the one answer covers them. A no sends the new connection away;
// nothing lets it in unasked.
func TestSigningInAgainWhileAskedIsTheSameQuestion(t *testing.T) {
	anna, line := aKey(t, "anna@home")
	people, _ := ParseAllowed([]byte(line), "the test")
	r := serveShares(t, []Share{{ID: "s1", People: people, Ask: true}}, Config{AskAwayFor: time.Hour})
	w, err := r.dial(t, r.srv.Addr(), "", nil, anna)
	if err != nil {
		t.Fatal(err)
	}
	a := r.question(t)
	waitFor(t, "anna to be told she waits", w.Waiting)
	_ = w.Close()
	waitFor(t, "anna to go", func() bool { return len(r.srv.Clients()) == 0 })
	again, err := r.dial(t, r.srv.Addr(), "", nil, anna)
	if err != nil {
		t.Fatalf("anna could not sign in again: %v", err)
	}
	waitFor(t, "anna, again, to be told she waits", again.Waiting)
	select {
	case <-r.asks:
		t.Fatal("anna was asked about a second time")
	default:
	}
	if got := again.Opens(); len(got) != 0 {
		t.Fatalf("anna, waiting again, was told of %v", ids(got))
	}
	a.answer <- false
	if why := ended(t, again); why != GoingRefused {
		t.Errorf("anna, refused after signing in again, was told %q", why)
	}
}

// A seat is kept for as long as the share says, and no longer.
func TestTheTimeAwayRunsOut(t *testing.T) {
	r := serveShares(t, []Share{{ID: "s1", AwayFor: 50 * time.Millisecond}}, Config{})
	w, _ := r.link(t, "s1")
	mine, _ := aKey(t, "tab")
	if err := w.Keep(mine); err != nil {
		t.Fatal(err)
	}
	_ = w.Close()
	waitFor(t, "the seat to end", func() bool {
		r.srv.mu.Lock()
		defer r.srv.mu.Unlock()
		return len(r.srv.seats) == 0
	})
	if _, err := r.dial(t, r.srv.Addr(), BackUser, nil, mine); err == nil {
		t.Fatal("came back after the time away ran out")
	}
}

// The time away running out as the caller comes back: either it is
// turned away at the door, or it comes back to its seat and stays.
// Never let past the door and then hung up on.
func TestTheTimeAwayRunningOutWhileComingBack(t *testing.T) {
	const away = 20 * time.Millisecond
	r := serveShares(t, []Share{{ID: "s1", AwayFor: away}}, Config{})
	var back, out int
	for round := range 60 {
		w, _ := r.link(t, "s1")
		mine, _ := aKey(t, "tab")
		if err := w.Keep(mine); err != nil {
			t.Fatal(err)
		}
		_ = w.Close()
		waitFor(t, "the first to go", func() bool { return len(r.srv.Clients()) == 0 })
		time.Sleep(time.Duration(round%12) * 2 * time.Millisecond)
		again, err := r.dial(t, r.srv.Addr(), BackUser, nil, mine)
		if err != nil {
			out++
			continue
		}
		back++
		// Past the door: it has its seat, and keeps it well past the
		// time away it was coming back in.
		reaches(t, again, "p1")
		time.Sleep(3 * away)
		r.srv.mu.Lock()
		n := len(r.srv.clients)
		for _, c := range r.srv.clients {
			if c.seat == nil {
				t.Errorf("round %d: a client came in with no seat", round)
			} else if _, ok := r.srv.seats[c.seat]; !ok || c.seat.over {
				t.Errorf("round %d: a client is in with a seat that has ended", round)
			}
		}
		r.srv.mu.Unlock()
		if n != 1 {
			t.Fatalf("round %d: let past the door, then hung up on", round)
		}
		_ = again.Close()
		waitFor(t, "the one back to go", func() bool { return len(r.srv.Clients()) == 0 })
	}
	t.Logf("%d came back, %d were too late", back, out)
}

// A yes after the caller has gone lets its seat in, for when it comes
// back; a yes after the seat has ended changes nothing.
func TestAllowAfterTheCallerLeft(t *testing.T) {
	r := serveShares(t, []Share{{ID: "s1", Ask: true}}, Config{AskAwayFor: 300 * time.Millisecond})
	w, _ := r.link(t, "s1")
	mine, _ := aKey(t, "tab")
	if err := w.Keep(mine); err != nil {
		t.Fatal(err)
	}
	a := r.question(t)
	_ = w.Close()
	waitFor(t, "the caller to go", func() bool { return len(r.srv.Clients()) == 0 })
	a.answer <- true
	waitFor(t, "the seat to be let in", func() bool {
		r.srv.mu.Lock()
		defer r.srv.mu.Unlock()
		for st := range r.srv.seats {
			return st.allowed
		}
		return false
	})
	back, err := r.dial(t, r.srv.Addr(), BackUser, nil, mine)
	if err != nil {
		t.Fatalf("could not come back once let in: %v", err)
	}
	reaches(t, back, "p1")

	// Again, the seat ending before the yes.
	w, _ = r.link(t, "s1")
	other, _ := aKey(t, "tab two")
	if err := w.Keep(other); err != nil {
		t.Fatal(err)
	}
	a = r.question(t)
	_ = w.Close()
	select {
	case <-a.ctx.Done():
	case <-time.After(5 * time.Second):
		t.Fatal("the question still stands once the caller was away too long")
	}
	a.answer <- true
	time.Sleep(20 * time.Millisecond)
	if _, err := r.dial(t, r.srv.Addr(), BackUser, nil, other); err == nil {
		t.Error("came back to a seat that ended before the yes")
	}
}

// A caller by a link that handed over no key cannot come back, so its
// seat ends as it goes, and the question about it is withdrawn.
func TestALinkWithNoKeptKeyIsNotKept(t *testing.T) {
	r := serveShares(t, []Share{{ID: "s1", Ask: true}}, Config{})
	w, _ := r.link(t, "s1")
	a := r.question(t)
	_ = w.Close()
	select {
	case <-a.ctx.Done():
	case <-time.After(5 * time.Second):
		t.Fatal("the question still stands for a caller that cannot come back")
	}
	r.srv.mu.Lock()
	defer r.srv.mu.Unlock()
	if n := len(r.srv.seats); n != 0 {
		t.Errorf("%d seats are kept", n)
	}
}

// A key is only kept when the one handing it over holds it, signed for
// this connection.
func TestKeepWantsProof(t *testing.T) {
	r := serveShares(t, []Share{{ID: "s1"}}, Config{})
	w, _ := r.link(t, "s1")
	mine, _ := aKey(t, "tab")
	other, _ := aKey(t, "not mine")
	sig, err := other.Sign(nil, keepData(w.client.SessionID()))
	if err != nil {
		t.Fatal(err)
	}
	payload := ssh.Marshal(keepKey{Key: mine.PublicKey().Marshal(), Sig: ssh.Marshal(sig)})
	if ok, _, _ := w.client.SendRequest(reqKeep, true, payload); ok {
		t.Fatal("a key was kept on another key's signature")
	}
	if _, err := r.dial(t, r.srv.Addr(), BackUser, nil, mine); err == nil {
		t.Fatal("a key kept without proof brings the caller back")
	}
	// Remote access keeps no key.
	owner, err := r.dial(t, r.srv.Addr(), "", nil, r.owner)
	if err != nil {
		t.Fatal(err)
	}
	if err := owner.Keep(mine); err == nil {
		t.Error("remote access kept a key")
	}
}

// Closing the server ends every question.
func TestClosingEndsTheQuestions(t *testing.T) {
	r := serveShares(t, []Share{{ID: "s1", Ask: true}}, Config{})
	r.link(t, "s1")
	a := r.question(t)
	_ = r.srv.Close()
	select {
	case <-a.ctx.Done():
	case <-time.After(5 * time.Second):
		t.Fatal("the question still stands once the server closed")
	}
}

// A server with shares and nobody allowed starts; one with neither does
// not.
func TestSharesAloneAreSomebodyToServe(t *testing.T) {
	host, err := HostKey(t.TempDir() + "/host_key")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Listen(Config{Addr: "127.0.0.1:0", HostKey: host}); err == nil {
		t.Fatal("a server with nobody to let in started")
	}
	s, err := Listen(Config{Addr: "127.0.0.1:0", HostKey: host, Shares: []Share{{ID: "s1"}}})
	if err != nil {
		t.Fatalf("a server with a share did not start: %v", err)
	}
	_ = s.Close()
}

// codeListener is a CodeDoor for the share named share at version, for
// a rig to listen on beside its own: its listener, and its address.
func codeListener(t *testing.T, share string, version uint64) (net.Listener, string) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen for a code: %v", err)
	}
	return CodeDoor(ln, share, version), ln.Addr().String()
}

// seatCount is how many seats the rig's server holds.
func (r *shareRig) seatCount() int {
	r.srv.mu.Lock()
	defer r.srv.mu.Unlock()
	return len(r.srv.seats)
}

// A code door is for its own share. A caller through it signs in to that
// share, never to another share with a code, and gets in nowhere while
// its share has no code on.
func TestACodeDoorIsForItsShareOnly(t *testing.T) {
	s2, s2Addr := codeListener(t, "s2", 0)
	gone, goneAddr := codeListener(t, "gone", 0)
	r := serveShares(t, []Share{{ID: "all", Code: true}, {ID: "s1", Code: true}, {ID: "s2"}},
		Config{Listeners: []net.Listener{s2, gone}})
	someone, _ := aKey(t, "someone")
	w, err := r.dial(t, r.code, "", nil, someone)
	if err != nil {
		t.Fatalf("s1's code did not let a key in: %v", err)
	}
	reaches(t, w, "p1")
	c := r.client(t, "the code's client", func(c *Client) bool { return c.Share() != "" })
	if c.Share() != "s1" {
		t.Errorf("a caller with s1's code signed in to %q", c.Share())
	}
	for _, try := range []struct{ what, addr string }{
		{"a share with no code on", s2Addr},
		{"a share there is not", goneAddr},
	} {
		k, _ := aKey(t, "stranger")
		if _, err := r.dial(t, try.addr, "", nil, k); err == nil {
			t.Errorf("a code door to %s let a key in", try.what)
		}
	}
}

// Turning the code off sends away whoever came in by it, and nobody
// comes back by it, nor signs in by it again.
func TestTurningTheCodeOffSendsItsCallersAway(t *testing.T) {
	r := serveShares(t, []Share{{ID: "s1", Code: true}}, Config{})
	someone, _ := aKey(t, "someone")
	w, err := r.dial(t, r.code, "", nil, someone)
	if err != nil {
		t.Fatal(err)
	}
	reaches(t, w, "p1")
	r.srv.SetShares([]Share{{ID: "s1"}})
	if why := ended(t, w); why != GoingKicked {
		t.Errorf("a caller by the code was told %q", why)
	}
	if n := r.seatCount(); n != 0 {
		t.Errorf("%d seats are kept once the code is off", n)
	}
	if _, err := r.dial(t, r.srv.Addr(), BackUser, nil, someone); err == nil {
		t.Error("a caller by the code came back once it was off")
	}
	if _, err := r.dial(t, r.code, "", nil, someone); err == nil {
		t.Error("a caller signed in by a code that is off")
	}
}

// A new code sends away whoever came in by the one before. The old
// code's door lets nobody in after, and the new one's does.
func TestANewCodeSendsTheOldCodesCallersAway(t *testing.T) {
	newer, newerAddr := codeListener(t, "s1", 1)
	r := serveShares(t, []Share{{ID: "s1", Code: true}}, Config{Listeners: []net.Listener{newer}})
	someone, _ := aKey(t, "someone")
	w, err := r.dial(t, r.code, "", nil, someone)
	if err != nil {
		t.Fatal(err)
	}
	reaches(t, w, "p1")
	if _, err := r.dial(t, newerAddr, "", nil, someone); err == nil {
		t.Fatal("a code not yet given out let a key in")
	}
	r.srv.SetShares([]Share{{ID: "s1", Code: true, CodeVersion: 1}})
	if why := ended(t, w); why != GoingKicked {
		t.Errorf("a caller by the old code was told %q", why)
	}
	if _, err := r.dial(t, r.srv.Addr(), BackUser, nil, someone); err == nil {
		t.Error("a caller by the old code came back")
	}
	other, _ := aKey(t, "other")
	if _, err := r.dial(t, r.code, "", nil, other); err == nil {
		t.Error("the old code let a key in")
	}
	n, err := r.dial(t, newerAddr, "", nil, other)
	if err != nil {
		t.Fatalf("the new code did not let a key in: %v", err)
	}
	reaches(t, n, "p1")
}

// The way in is checked again as the seat is given, under the lock the
// shares change under: a code turned off, or changed, after the key got
// past the door gives it no seat.
func TestTheCodeIsCheckedAgainOnTheWayIn(t *testing.T) {
	r := serveShares(t, []Share{{ID: "s1", Code: true}}, Config{})
	for _, then := range []Share{{ID: "s1"}, {ID: "s1", Code: true, CodeVersion: 7}} {
		r.srv.SetShares([]Share{{ID: "s1", Code: true}})
		k, _ := aKey(t, "someone")
		d, err := r.srv.doorFor(k.PublicKey(), WindowUser, codeWay{share: "s1"})
		if err != nil || d.via != ViaCode {
			t.Fatalf("the code's door: %v, %v", d, err)
		}
		r.srv.SetShares([]Share{then})
		c := &Client{key: string(k.PublicKey().Marshal())}
		r.srv.mu.Lock()
		_, ok := r.srv.seatLocked(c, d)
		r.srv.mu.Unlock()
		if ok {
			t.Errorf("a key past the door got a seat once the share was %+v", then)
		}
	}
}

// onlySeat waits for the rig's one seat.
func (r *shareRig) onlySeat(t *testing.T) *seat {
	t.Helper()
	var st *seat
	waitFor(t, "a seat", func() bool {
		r.srv.mu.Lock()
		defer r.srv.mu.Unlock()
		for x := range r.srv.seats {
			st = x
		}
		return st != nil
	})
	return st
}

// A time away that has been begun again is not cut short by the timer
// of the time before, fired as the new one began.
func TestAStaleAwayTimerEndsNothing(t *testing.T) {
	r := serveShares(t, []Share{{ID: "s1", Ask: true, AwayFor: time.Hour}}, Config{AskAwayFor: time.Millisecond})
	w, _ := r.link(t, "s1")
	mine, _ := aKey(t, "tab")
	if err := w.Keep(mine); err != nil {
		t.Fatal(err)
	}
	r.question(t)
	st := r.onlySeat(t)
	r.srv.mu.Lock()
	// Away, with the short time of a seat being asked about: its timer
	// fires, and waits for the lock.
	st.client = nil
	r.srv.awayLocked(st)
	time.Sleep(50 * time.Millisecond)
	// The yes comes meanwhile, and begins the long time away.
	st.allowed = true
	r.srv.stopAskingLocked(st)
	r.srv.awayLocked(st)
	r.srv.mu.Unlock()
	time.Sleep(100 * time.Millisecond)
	r.srv.mu.Lock()
	over := st.over
	r.srv.mu.Unlock()
	if over {
		t.Fatal("the timer of the time away before ended the seat")
	}
	back, err := r.dial(t, r.srv.Addr(), BackUser, nil, mine)
	if err != nil {
		t.Fatalf("could not come back: %v", err)
	}
	reaches(t, back, "p1")
}

// A yes that comes as nobody answering runs out wins: the time to
// answer, fired as the yes came, sends nobody away.
func TestAYesAsTheTimeToAnswerRunsOut(t *testing.T) {
	r := serveShares(t, []Share{{ID: "s1", Ask: true}}, Config{})
	w, _ := r.link(t, "s1")
	r.question(t)
	st := r.onlySeat(t)
	r.srv.mu.Lock()
	// The time to answer runs out, and its timer waits for the lock.
	r.srv.askEndLocked(st, time.Millisecond)
	time.Sleep(50 * time.Millisecond)
	// The yes comes meanwhile, as answered gives it.
	st.allowed = true
	r.srv.stopAskingLocked(st)
	c := st.client
	r.srv.mu.Unlock()
	r.srv.letIn(c, true)
	reaches(t, w, "p1")
	time.Sleep(50 * time.Millisecond)
	if w.Going() != "" || len(r.srv.Clients()) != 1 {
		t.Fatalf("the caller let in was sent away, told %q", w.Going())
	}
}

// Signing in again with a key a seat knows takes that seat over: one
// seat, the older connection told it was replaced, and not asked again.
func TestSigningInAgainTakesTheSeat(t *testing.T) {
	anna, line := aKey(t, "anna@home")
	people, _ := ParseAllowed([]byte(line), "the test")
	r := serveShares(t, []Share{{ID: "s1", People: people, Code: true, Ask: true}}, Config{})
	someone, _ := aKey(t, "someone")
	for _, try := range []struct {
		what, addr string
		key        ssh.Signer
	}{
		{"anna", r.srv.Addr(), anna},
		{"the code", r.code, someone},
	} {
		first, err := r.dial(t, try.addr, "", nil, try.key)
		if err != nil {
			t.Fatalf("%s could not sign in: %v", try.what, err)
		}
		r.question(t).answer <- true
		reaches(t, first, "p1")
		second, err := r.dial(t, try.addr, "", nil, try.key)
		if err != nil {
			t.Fatalf("%s could not sign in again: %v", try.what, err)
		}
		reaches(t, second, "p1")
		if why := ended(t, first); why != GoingReplaced {
			t.Errorf("%s's older connection was told %q", try.what, why)
		}
		select {
		case <-r.asks:
			t.Errorf("%s was asked about again", try.what)
		default:
		}
	}
	if n := r.seatCount(); n != 2 {
		t.Errorf("two callers who each signed in twice have %d seats", n)
	}
}

// A share holds at most MostSeats seats by a code or a link, away or
// not. A caller with a seat still takes it over when the share is full.
func TestAShareHoldsMostSeats(t *testing.T) {
	r := serveShares(t, []Share{{ID: "s1", Code: true, MostSeats: 2}}, Config{})
	a, _ := aKey(t, "a")
	b, _ := aKey(t, "b")
	wa, err := r.dial(t, r.code, "", nil, a)
	if err != nil {
		t.Fatal(err)
	}
	reaches(t, wa, "p1")
	if _, err := r.dial(t, r.code, "", nil, b); err != nil {
		t.Fatal(err)
	}
	// Away still holds a seat.
	_ = wa.Close()
	waitFor(t, "a to go", func() bool { return len(r.srv.Clients()) == 1 })
	c, _ := aKey(t, "c")
	if _, err := r.dial(t, r.code, "", nil, c); err == nil {
		t.Error("a third caller signed in by the code to a share of two seats")
	}
	secret, err := r.srv.NewLink("s1", 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := r.dialLink(t, secret); err == nil {
		t.Error("a link signed in to a full share")
	}
	again, err := r.dial(t, r.code, "", nil, a)
	if err != nil {
		t.Fatalf("a could not sign in again to its own seat: %v", err)
	}
	reaches(t, again, "p1")
	if n := r.seatCount(); n != 2 {
		t.Errorf("%d seats, not 2", n)
	}
}

// Sign-ins by a code from one address are slowed down after a few: one
// too soon is turned away, and one after the wait is let in.
func TestSignInsByACodeAreSlowedDown(t *testing.T) {
	r := serveShares(t, []Share{{ID: "s1", Code: true}}, Config{})
	r.srv.mu.Lock()
	r.srv.triesFrom = tryRule{free: 3, quiet: time.Minute, first: 300 * time.Millisecond, most: time.Second}
	r.srv.mu.Unlock()
	for i := range 3 {
		k, _ := aKey(t, "someone")
		if _, err := r.dial(t, r.code, "", nil, k); err != nil {
			t.Fatalf("sign-in %d was turned away: %v", i+1, err)
		}
	}
	k, _ := aKey(t, "someone")
	if _, err := r.dial(t, r.code, "", nil, k); err != nil {
		t.Fatalf("the first sign-in past the free ones was turned away: %v", err)
	}
	k, _ = aKey(t, "someone")
	if _, err := r.dial(t, r.code, "", nil, k); err == nil {
		t.Fatal("a sign-in too soon was let in")
	}
	time.Sleep(350 * time.Millisecond)
	if _, err := r.dial(t, r.code, "", nil, k); err != nil {
		t.Fatalf("a sign-in after the wait was turned away: %v", err)
	}
	// Remote access through the same door is not counted.
	if _, err := r.dial(t, r.code, "", nil, r.owner); err != nil {
		t.Fatalf("the owner was turned away: %v", err)
	}
}

// The count is kept for each address and each share: one address's
// sign-ins do not slow another's, nor another share's, until the share
// has had many from everywhere. The wait doubles, up to a most.
func TestCodeTriesAreCountedByAddressAndShare(t *testing.T) {
	s := &Server{
		triesFrom: tryRule{free: 2, quiet: time.Minute, first: time.Hour, most: 4 * time.Hour},
		triesTo:   tryRule{free: 4, quiet: time.Minute, first: time.Hour, most: 4 * time.Hour},
	}
	addr := func(host string) net.Addr { return &net.TCPAddr{IP: net.ParseIP(host), Port: 1} }
	try := func(share, host string) bool { return s.tryCode(share, addr(host)) == nil }
	for i := range 3 {
		if !try("s1", "10.0.0.1") {
			t.Fatalf("sign-in %d from one address was turned away", i+1)
		}
	}
	if try("s1", "10.0.0.1") {
		t.Fatal("a sign-in too soon from one address was let in")
	}
	if !try("s1", "10.0.0.2") {
		t.Fatal("another address was turned away for the first's sign-ins")
	}
	if !try("s2", "10.0.0.1") {
		t.Fatal("another share was turned away for the first's sign-ins")
	}
	// s1 has had 4 from everywhere now: one more is let in, then none.
	if !try("s1", "10.0.0.3") || try("s1", "10.0.0.4") {
		t.Fatal("the share's own count is not kept")
	}
	// Nor is one with no address it can tell let past the share's.
	if s.tryCode("s1", nil) == nil {
		t.Fatal("a sign-in with no address was let past the share's count")
	}
	var c tries
	r := tryRule{free: 1, quiet: time.Hour, first: time.Second, most: 3 * time.Second}
	now := time.Now()
	var waits []time.Duration
	for range 5 {
		c.count(r, now)
		waits = append(waits, c.next.Sub(now))
	}
	if want := []time.Duration{0, time.Second, 2 * time.Second, 3 * time.Second, 3 * time.Second}; !slices.Equal(waits[1:], want[1:]) {
		t.Errorf("the waits went %v, not %v", waits, want)
	}
}

// One key brings back one seat in a share: a second seat in the same
// share keeps it not, so coming back by it to that share is to one place
// only. A seat in another share may keep it, and then coming back names
// the share.
func TestOneKeyBringsBackOneSeatInAShare(t *testing.T) {
	r := serveShares(t, []Share{{ID: "s1", Code: true}, {ID: "s2"}}, Config{})
	w2, _ := r.link(t, "s2")
	mine, _ := aKey(t, "tab")
	if err := w2.Keep(mine); err != nil {
		t.Fatal(err)
	}
	other, _ := r.link(t, "s2")
	if err := other.Keep(mine); err == nil {
		t.Error("one key was kept by two seats in one share")
	}
	w1, _ := r.link(t, "s1")
	if err := w1.Keep(mine); err != nil {
		t.Errorf("a seat in s1 could not keep a key a seat in s2 knows: %v", err)
	}
	if back, err := r.dial(t, r.srv.Addr(), BackUser, nil, mine); err == nil {
		_ = back.Close()
		t.Error("plain BackUser came back to one of two shares")
	}
	back, err := r.dial(t, r.srv.Addr(), BackTo("s2"), nil, mine)
	if err != nil {
		t.Fatalf("could not come back: %v", err)
	}
	if why := ended(t, w2); why != GoingReplaced {
		t.Errorf("the seat's older connection was told %q", why)
	}
	c := r.client(t, "the one back", func(c *Client) bool { return c.Back() })
	if c.Share() != "s2" {
		t.Errorf("came back to %q", c.Share())
	}
	if got, err := back.Share(); err != nil || got != "s2" {
		t.Errorf("the one back was told it is in %q, %v", got, err)
	}
	r.srv.mu.Lock()
	defer r.srv.mu.Unlock()
	knowing := map[string]int{}
	for st := range r.srv.seats {
		if st.knows(string(mine.PublicKey().Marshal())) {
			knowing[st.share]++
		}
	}
	if knowing["s1"] != 1 || knowing["s2"] != 1 {
		t.Errorf("seats knowing the key, by share: %v", knowing)
	}
}

// A guest the host disconnects does not come back: the seat ends with
// the connection, and no key it knew brings it back.
func TestAKickedGuestDoesNotComeBack(t *testing.T) {
	r := serveShares(t, []Share{{ID: "s1", Code: true}}, Config{})
	k, _ := aKey(t, "stranger")
	w, err := r.dial(t, r.code, "", nil, k)
	if err != nil {
		t.Fatal(err)
	}
	reaches(t, w, "p1")
	kept, _ := aKey(t, "kept")
	if err := w.Keep(kept); err != nil {
		t.Fatal(err)
	}
	c := r.client(t, "the stranger", func(c *Client) bool { return c.Share() == "s1" })
	if err := r.srv.Kick(c); err != nil {
		t.Fatalf("kick: %v", err)
	}
	if why := ended(t, w); why != GoingKicked {
		t.Fatalf("told %q", why)
	}
	waitFor(t, "gone", func() bool { return len(r.srv.Clients()) == 0 })
	for _, key := range []ssh.Signer{k, kept} {
		for _, user := range []string{BackUser, BackTo("s1")} {
			if back, err := r.dial(t, r.srv.Addr(), user, nil, key); err == nil {
				_ = back.Close()
				t.Errorf("a kicked guest came back as %s", user)
			}
		}
	}
	if n := r.seatCount(); n != 0 {
		t.Errorf("%d seats after the kick", n)
	}
}

// Disconnecting everyone ends every seat, away ones too, and hangs up on
// remote access as well.
func TestKickingEveryoneEndsEverySeat(t *testing.T) {
	r := serveShares(t, []Share{{ID: "s1", Code: true}}, Config{})
	a, _ := aKey(t, "a")
	b, _ := aKey(t, "b")
	wa, err := r.dial(t, r.code, "", nil, a)
	if err != nil {
		t.Fatal(err)
	}
	reaches(t, wa, "p1")
	_ = wa.Close()
	wb, err := r.dial(t, r.code, "", nil, b)
	if err != nil {
		t.Fatal(err)
	}
	reaches(t, wb, "p1")
	wo, err := r.dial(t, r.srv.Addr(), "", nil, r.owner)
	if err != nil {
		t.Fatal(err)
	}
	reaches(t, wo, "p1", "p2", "p3")
	waitFor(t, "a away", func() bool { return len(r.srv.Clients()) == 2 })
	if err := r.srv.KickAll(); err != nil {
		t.Fatalf("kick all: %v", err)
	}
	for _, w := range []*Window{wb, wo} {
		if why := ended(t, w); why != GoingKicked {
			t.Errorf("told %q", why)
		}
	}
	if n := r.seatCount(); n != 0 {
		t.Errorf("%d seats after kicking everyone", n)
	}
	for _, key := range []ssh.Signer{a, b} {
		if back, err := r.dial(t, r.srv.Addr(), BackUser, nil, key); err == nil {
			_ = back.Close()
			t.Error("a kicked guest came back")
		}
	}
}

// One key may hold a seat in each of two shares, and names the share it
// comes back to. Plain BackUser is refused when it would be to either.
func TestOneKeyInTwoShares(t *testing.T) {
	ln2, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	r := serveShares(t, []Share{{ID: "s1", Code: true}, {ID: "s2", Code: true}},
		Config{Listeners: []net.Listener{CodeDoor(ln2, "s2", 0)}})
	bob, _ := aKey(t, "bob")
	w1, err := r.dial(t, r.code, "", nil, bob)
	if err != nil {
		t.Fatal(err)
	}
	reaches(t, w1, "p1")
	w2, err := r.dial(t, ln2.Addr().String(), "", nil, bob)
	if err != nil {
		t.Fatalf("bob, in s1 by its code, could not join s2 by its code: %v", err)
	}
	reaches(t, w2, "p2")
	for _, x := range []struct {
		w    *Window
		want string
	}{{w1, "s1"}, {w2, "s2"}} {
		if got, err := x.w.Share(); err != nil || got != x.want {
			t.Errorf("a window of %s was told it is in %q, %v", x.want, got, err)
		}
	}
	_ = w1.Close()
	_ = w2.Close()
	waitFor(t, "bob away", func() bool { return len(r.srv.Clients()) == 0 })
	if back, err := r.dial(t, r.srv.Addr(), BackUser, nil, bob); err == nil {
		_ = back.Close()
		t.Error("plain BackUser came back to one of two seats")
	}
	back, err := r.dial(t, r.srv.Addr(), BackTo("s2"), nil, bob)
	if err != nil {
		t.Fatalf("bob could not come back to s2: %v", err)
	}
	reaches(t, back, "p2")
	c := r.client(t, "bob back", func(c *Client) bool { return c.Back() })
	if c.Share() != "s2" {
		t.Errorf("came back to %q", c.Share())
	}
	if n := r.seatCount(); n != 2 {
		t.Errorf("%d seats, not 2", n)
	}
	// A share it has no seat in is no place to come back to.
	if _, err := r.dial(t, r.srv.Addr(), BackTo("nowhere"), nil, bob); err == nil {
		t.Error("came back to a share with no seat")
	}
}

// A known person of several shares names the one to sign in to, and
// otherwise gets the first. A code door's own share decides: a person of
// another share comes through it as a code caller, never to their share.
func TestTheShareIsNamedOrTheDoorsOwn(t *testing.T) {
	anna, line := aKey(t, "anna")
	people, _ := ParseAllowed([]byte(line), "t")
	r := serveShares(t, []Share{{ID: "s1", Code: true}, {ID: "s2", People: people}, {ID: "s3", People: people}}, Config{})
	in := func(user, addr string) *Client {
		t.Helper()
		w, err := r.dial(t, addr, user, nil, anna)
		if err != nil {
			t.Fatalf("anna as %q through %s: %v", user, addr, err)
		}
		var c *Client
		waitFor(t, "anna", func() bool {
			for _, have := range r.srv.Clients() {
				if have.conn.SessionID() != nil && string(have.conn.SessionID()) == string(w.client.SessionID()) {
					c = have
					return true
				}
			}
			return false
		})
		return c
	}
	if c := in("", r.srv.Addr()); c.Share() != "s2" || c.Via() != ViaPerson {
		t.Errorf("anna on the port is in %q via %q, not s2 as a person", c.Share(), c.Via())
	}
	if c := in(ShareUser("s3"), r.srv.Addr()); c.Share() != "s3" || c.Via() != ViaPerson || c.Name != "anna" {
		t.Errorf("anna naming s3 is in %q via %q as %q", c.Share(), c.Via(), c.Name)
	}
	if c := in("", r.code); c.Share() != "s1" || c.Via() != ViaCode {
		t.Errorf("anna through s1's code door is in %q via %q", c.Share(), c.Via())
	}
	if w, err := r.dial(t, r.code, ShareUser("s2"), nil, anna); err == nil {
		_ = w.Close()
		t.Error("anna named s2 through s1's code door and got in")
	}
	if w, err := r.dial(t, r.srv.Addr(), ShareUser("s1"), nil, anna); err == nil {
		_ = w.Close()
		t.Error("anna named s1, which does not list her, on the port and got in")
	}
	// Anna has a seat in each of three shares now: she names the one she
	// comes back to, and takes her own seat there over.
	if w, err := r.dial(t, r.srv.Addr(), BackUser, nil, anna); err == nil {
		_ = w.Close()
		t.Error("plain BackUser came back to one of three seats")
	}
	if w, err := r.dial(t, r.code, BackTo("s3"), nil, anna); err == nil {
		_ = w.Close()
		t.Error("anna came back to s3 through s1's code door")
	}
	if n := r.seatCount(); n != 3 {
		t.Errorf("%d seats, not 3", n)
	}
	if c := in(BackTo("s3"), r.srv.Addr()); c.Share() != "s3" || !c.Back() || c.Via() != ViaPerson {
		t.Errorf("anna came back to %q via %q, back %v", c.Share(), c.Via(), c.Back())
	}
	waitFor(t, "anna's older s3 connection to go", func() bool { return len(r.srv.Clients()) == 3 })
	// The owner naming a share is not remote access.
	if w, err := r.dial(t, r.srv.Addr(), ShareUser("s2"), nil, r.owner); err == nil {
		_ = w.Close()
		t.Error("the owner named s2 and got in")
	}
}

// A person of the door's own share comes through its code door as that
// person, by name.
func TestAPersonThroughTheirSharesCodeDoor(t *testing.T) {
	anna, line := aKey(t, "anna")
	people, _ := ParseAllowed([]byte(line), "t")
	r := serveShares(t, []Share{{ID: "s1", Code: true, People: people}}, Config{})
	if _, err := r.dial(t, r.code, "", nil, anna); err != nil {
		t.Fatal(err)
	}
	c := r.client(t, "anna", func(c *Client) bool { return c.Share() == "s1" })
	if c.Via() != ViaPerson || c.Name != "anna" {
		t.Errorf("anna came in via %q as %q", c.Via(), c.Name)
	}
}

// Code and link seats share a share's cap; its people do not count
// against it, so callers by the code cannot lock them out.
func TestCodeCallersDoNotLockOutPeople(t *testing.T) {
	anna, line := aKey(t, "anna")
	people, _ := ParseAllowed([]byte(line), "t")
	r := serveShares(t, []Share{{ID: "s1", Code: true, People: people, MostSeats: 2}}, Config{})
	for _, n := range []string{"x", "y"} {
		k, _ := aKey(t, n)
		w, err := r.dial(t, r.code, "", nil, k)
		if err != nil {
			t.Fatal(err)
		}
		reaches(t, w, "p1")
		_ = w.Close()
	}
	waitFor(t, "both away", func() bool { return len(r.srv.Clients()) == 0 })
	w, err := r.dial(t, r.srv.Addr(), "", nil, anna)
	if err != nil {
		t.Fatalf("anna, a known person, is locked out by away code seats: %v", err)
	}
	reaches(t, w, "p1")
	secret, err := r.srv.NewLink("s1", 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := r.dialLink(t, secret); err == nil {
		t.Error("a link signed in past the cap")
	}
}

// A link's key is never kept, even once NewLink has let go of the used
// link: whoever has the link would come back by it.
func TestASpentLinksKeyIsNeverKept(t *testing.T) {
	r := serveShares(t, []Share{{ID: "s1"}}, Config{})
	w, secret := r.link(t, "s1")
	reaches(t, w, "p1")
	lk, _ := secret.Key()
	if _, err := r.srv.NewLink("s1", 0); err != nil {
		t.Fatal(err)
	}
	if err := w.Keep(lk); err == nil {
		t.Error("the link's own key was kept once the used link was let go of")
	}
	if other, err := r.dial(t, r.srv.Addr(), BackUser, secret.HostKeyCallback(), lk); err == nil {
		_ = other.Close()
		t.Error("the old link came back to the seat")
	}
}

// Sign-ins refused for coming too soon add no counts, and a full table
// lets go of none still making callers wait.
func TestCodeCountsStayBounded(t *testing.T) {
	s := &Server{
		triesFrom: tryRule{free: 1, quiet: time.Minute, first: time.Hour, most: time.Hour},
		triesTo:   tryRule{free: 1, quiet: time.Minute, first: time.Hour, most: time.Hour},
	}
	addr := func(i int) net.Addr { return &net.TCPAddr{IP: net.IPv4(10, byte(i>>16), byte(i>>8), byte(i)), Port: 1} }
	for i := range 2 {
		_ = s.tryCode("s1", addr(i))
	}
	before := len(s.codeTries)
	for i := range 3000 {
		if s.tryCode("s1", addr(100+i)) == nil {
			t.Fatal("a sign-in past the share's count was let in")
		}
	}
	if len(s.codeTries) != before {
		t.Errorf("refused sign-ins grew the counts from %d to %d", before, len(s.codeTries))
	}
	// A table full of counts that still make callers wait keeps them
	// all, and the next new address is turned away rather than counted
	// in place of one.
	s = &Server{
		triesFrom: tryRule{free: 1, quiet: time.Minute, first: time.Hour, most: time.Hour},
		triesTo:   tryRule{free: 1 << 30, quiet: time.Minute, first: time.Hour, most: time.Hour},
	}
	for i := range mostTries * 2 {
		if s.tryCode("s1", addr(i)) == nil {
			_ = s.tryCode("s1", addr(i))
		}
	}
	if len(s.codeTries) > mostTries {
		t.Errorf("%d counts kept, more than %d", len(s.codeTries), mostTries)
	}
	waiting := 0
	now := time.Now()
	for _, c := range s.codeTries {
		if !c.ok(now) {
			waiting++
		}
	}
	if waiting < len(s.codeTries)-1 {
		t.Errorf("only %d of %d counts still make callers wait", waiting, len(s.codeTries))
	}
}

// A seat a caller has been let past the door to come back to is held for
// it: its time away running out meanwhile does not end it, and it ends
// once the caller fails to take it.
func TestASeatIsHeldForTheCallerPastTheDoor(t *testing.T) {
	// The seat has to be held before its time away runs out. A computer
	// that stood still for longer than that gets a new try with more time.
	for away := 20 * time.Millisecond; ; away *= 5 {
		r := serveShares(t, []Share{{ID: "s1", AwayFor: away}}, Config{})
		w, _ := r.link(t, "s1")
		mine, _ := aKey(t, "tab")
		if err := w.Keep(mine); err != nil {
			t.Fatal(err)
		}
		_ = w.Close()
		waitFor(t, "the first to go", func() bool { return len(r.srv.Clients()) == 0 })
		st, ok := r.srv.claimSeat(door{share: "s1"}, string(mine.PublicKey().Marshal()))
		if !ok {
			if away < 2*time.Second {
				continue
			}
			t.Fatalf("the seat was not there to hold, with %s to take it", away)
		}
		time.Sleep(2 * away)
		if n := r.seatCount(); n != 1 {
			t.Fatalf("the seat ended while held: %d seats", n)
		}
		r.srv.unclaimSeat(st)
		if n := r.seatCount(); n != 0 {
			t.Errorf("the seat nobody took outlived its time away: %d seats", n)
		}
		return
	}
}

// A caller by a code that the host disconnects does not get in again by
// the same code with the same key, though others still do. A new code
// forgets who was sent away.
func TestAKickedCodeGuestStaysOutUntilANewCode(t *testing.T) {
	r := serveShares(t, []Share{{ID: "s1", Code: true}}, Config{})
	k, _ := aKey(t, "stranger")
	w, err := r.dial(t, r.code, "", nil, k)
	if err != nil {
		t.Fatal(err)
	}
	reaches(t, w, "p1")
	c := r.client(t, "the stranger", func(c *Client) bool { return c.Share() == "s1" })
	if err := r.srv.Kick(c); err != nil {
		t.Fatalf("kick: %v", err)
	}
	if why := ended(t, w); why != GoingKicked {
		t.Fatalf("told %q", why)
	}
	for _, user := range []string{"", ShareUser("s1")} {
		if again, err := r.dial(t, r.code, user, nil, k); err == nil {
			_ = again.Close()
			t.Errorf("the kicked caller got in again by the code as %q", user)
		}
	}
	other, _ := aKey(t, "other")
	w2, err := r.dial(t, r.code, "", nil, other)
	if err != nil {
		t.Fatalf("another caller was turned away: %v", err)
	}
	reaches(t, w2, "p1")
	r.srv.SetShares([]Share{{ID: "s1", Code: true, CodeVersion: 1}})
	r.srv.mu.Lock()
	n := len(r.srv.kicked)
	r.srv.mu.Unlock()
	if n != 0 {
		t.Errorf("a new code still remembers %d shares' kicked callers", n)
	}
}

// The owner's key naming a share is refused, through the share's code
// door too: it takes no seat there.
func TestTheOwnerNamingAShareIsRefused(t *testing.T) {
	r := serveShares(t, []Share{{ID: "s1", Code: true}}, Config{})
	for _, addr := range []string{r.code, r.srv.Addr()} {
		if w, err := r.dial(t, addr, ShareUser("s1"), nil, r.owner); err == nil {
			_ = w.Close()
			t.Errorf("the owner naming s1 got in at %s", addr)
		}
	}
	if n := r.seatCount(); n != 0 {
		t.Errorf("%d seats taken", n)
	}
}

// A caller taking its own seat again by the code is not counted, so one
// seat coming and going does not keep other callers out.
func TestTakingOnesSeatAgainIsNotCounted(t *testing.T) {
	r := serveShares(t, []Share{{ID: "s1", Code: true}}, Config{})
	r.srv.mu.Lock()
	r.srv.triesTo = tryRule{free: 2, quiet: time.Minute, first: time.Hour, most: time.Hour}
	r.srv.mu.Unlock()
	k, _ := aKey(t, "again")
	for i := range 5 {
		w, err := r.dial(t, r.code, "", nil, k)
		if err != nil {
			t.Fatalf("coming in %d was turned away: %v", i+1, err)
		}
		reaches(t, w, "p1")
		_ = w.Close()
	}
	other, _ := aKey(t, "other")
	if _, err := r.dial(t, r.code, "", nil, other); err != nil {
		t.Fatalf("another caller was turned away: %v", err)
	}
}

// A listener taken on while the server runs lets callers in, and once
// stopped lets nobody in, while the server and its other ways in go on.
func TestServeTakesAListenerOnAndLetsItGo(t *testing.T) {
	r := serveShares(t, []Share{{ID: "s1", Code: true}, {ID: "s2", Code: true}}, Config{})
	ln, addr := codeListener(t, "s2", 0)
	way, err := r.srv.Serve(ln)
	if err != nil {
		t.Fatalf("serve: %v", err)
	}
	someone, _ := aKey(t, "someone")
	w, err := r.dial(t, addr, "", nil, someone)
	if err != nil {
		t.Fatalf("the new door let nobody in: %v", err)
	}
	reaches(t, w, "p2")
	if err := way.Stop(); err != nil {
		t.Fatalf("stop: %v", err)
	}
	if _, err := r.dial(t, addr, "", nil, someone); err == nil {
		t.Fatal("a door let go of still let a caller in")
	}
	if _, err := r.dial(t, r.code, "", nil, someone); err != nil {
		t.Fatalf("the server's own door stopped with the other: %v", err)
	}
	if err := way.Stop(); err != nil {
		t.Errorf("stopping twice: %v", err)
	}
	_ = r.srv.Close()
	ln2, _ := codeListener(t, "s2", 0)
	if _, err := r.srv.Serve(ln2); err == nil {
		t.Error("a closed server took a listener on")
	}
}

// A share door is for its share and nothing else: its links, its
// people and its seats come in, and neither its code nor remote access
// does, nor another share's link or person.
func TestAShareDoorLetsInItsShareAlone(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	door := ln.Addr().String()
	anna, annaLine := aKey(t, "anna@home")
	bo, boLine := aKey(t, "bo@home")
	people := func(line string) *Allowed {
		a, err := ParseAllowed([]byte(line), "the test")
		if err != nil {
			t.Fatal(err)
		}
		return a
	}
	r := serveShares(t, []Share{{ID: "s1", Code: true, People: people(annaLine)}, {ID: "s2", People: people(boLine)}},
		Config{Listeners: []net.Listener{ShareDoor(ln, "s1")}})

	secret, err := r.srv.NewLink("s1", 0)
	if err != nil {
		t.Fatal(err)
	}
	key, err := secret.Key()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := r.dial(t, door, ShareUser("s1"), secret.HostKeyCallback(), key); err != nil {
		t.Fatalf("the share's link was turned away: %v", err)
	}
	if _, err := r.dial(t, door, "", nil, anna); err != nil {
		t.Fatalf("the share's person was turned away: %v", err)
	}
	if c := r.client(t, "anna", func(c *Client) bool { return c.Name == "anna@home" }); c.Share() != "s1" || c.Via() != ViaPerson {
		t.Fatalf("anna is in %q by %q", c.Share(), c.Via())
	}

	if _, err := r.dial(t, door, "", nil, r.owner); err == nil {
		t.Error("remote access was reached through a share door")
	}
	if _, err := r.dial(t, door, ShareUser("s1"), nil, r.owner); err == nil {
		t.Error("the owner was let in to the share through its door")
	}
	stranger, _ := aKey(t, "stranger")
	if _, err := r.dial(t, door, ShareUser("s1"), nil, stranger); err == nil {
		t.Error("a key nobody knows got in by the share's code through its share door")
	}
	if _, err := r.dial(t, door, "", nil, bo); err == nil {
		t.Error("another share's person got in through this share's door")
	}
	other, err := r.srv.NewLink("s2", 0)
	if err != nil {
		t.Fatal(err)
	}
	okey, err := other.Key()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := r.dial(t, door, "", other.HostKeyCallback(), okey); err == nil {
		t.Error("another share's link got in through this share's door")
	}
	// The code still lets a stranger in through the share's code door.
	if _, err := r.dial(t, r.code, ShareUser("s1"), nil, stranger); err != nil {
		t.Errorf("the code door turned the stranger away: %v", err)
	}
}

// farAddr is an address as a relay's stream has it: shown for people,
// with the far machine's address apart.
type farAddr struct{ shown, host string }

func (farAddr) Network() string   { return "relay" }
func (a farAddr) String() string  { return a.shown }
func (a farAddr) FarHost() string { return a.host }

// Through a relay, each stranger is counted by their own address, which
// the address names apart from how it is shown. One the relay could not
// tell is counted to the share alone, even when how it is shown reads as
// an address: the relay's own, which every such stranger would have.
func TestCodeTriesThroughARelayAreCountedByTheFarAddress(t *testing.T) {
	s := &Server{
		triesFrom: tryRule{free: 1, quiet: time.Minute, first: time.Hour, most: time.Hour},
		triesTo:   tryRule{free: 100, quiet: time.Minute, first: time.Hour, most: time.Hour},
	}
	through := func(host string) net.Addr { return farAddr{shown: "127.0.0.1:443", host: host} }
	for i := range 2 {
		if err := s.tryCode("s1", through("203.0.113.1")); err != nil {
			t.Fatalf("sign-in %d from one stranger: %v", i+1, err)
		}
	}
	if s.tryCode("s1", through("203.0.113.1")) == nil {
		t.Fatal("one stranger was not counted")
	}
	if err := s.tryCode("s1", through("203.0.113.2")); err != nil {
		t.Fatalf("another stranger was counted with the first: %v", err)
	}
	for i := range 5 {
		if err := s.tryCode("s1", through("")); err != nil {
			t.Fatalf("sign-in %d from addresses not told: %v", i+1, err)
		}
	}
	for k := range s.codeTries {
		if strings.Contains(k, "127.0.0.1") {
			t.Errorf("counted as the relay's own address: %q", k)
		}
	}
}

// Ending a way in ends the seats that came in by it, those of callers
// away too, and nobody else's. A person of the share may sign in again
// by a way still open, to a new seat; a link's caller has nothing to come
// back with.
func TestEndingAWayEndsTheSeatsThatCameByIt(t *testing.T) {
	anna, annaLine := aKey(t, "anna@home")
	bo, boLine := aKey(t, "bo@home")
	people, err := ParseAllowed([]byte(annaLine+"\n"+boLine), "the test")
	if err != nil {
		t.Fatal(err)
	}
	r := serveShares(t, []Share{{ID: "s1", People: people, AwayFor: time.Hour}}, Config{})
	door := func() (*Way, string) {
		ln, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		w, err := r.srv.Serve(ShareDoor(ln, "s1"))
		if err != nil {
			t.Fatal(err)
		}
		return w, ln.Addr().String()
	}
	port, portAddr := door()
	_, otherAddr := door()
	w, err := r.dial(t, portAddr, "", nil, anna)
	if err != nil {
		t.Fatalf("anna: %v", err)
	}
	if _, err := r.dial(t, otherAddr, "", nil, bo); err != nil {
		t.Fatalf("bo: %v", err)
	}
	secret, err := r.srv.NewLink("s1", 0)
	if err != nil {
		t.Fatal(err)
	}
	key, err := secret.Key()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := r.dial(t, portAddr, "", secret.HostKeyCallback(), key); err != nil {
		t.Fatalf("the link: %v", err)
	}
	waitFor(t, "three in", func() bool { return len(r.srv.Clients()) == 3 })
	// anna steps away: her seat is kept for her.
	_ = w.Close()
	waitFor(t, "anna away", func() bool { return len(r.srv.Clients()) == 2 })
	if n := r.seatCount(); n != 3 {
		t.Fatalf("%d seats before the way ended, want 3", n)
	}

	if err := port.End(); err != nil {
		t.Fatalf("end: %v", err)
	}
	waitFor(t, "the link's caller sent away", func() bool { return len(r.srv.Clients()) == 1 })
	if n := r.seatCount(); n != 1 {
		t.Errorf("%d seats after the way ended, want bo's alone", n)
	}
	if !slices.ContainsFunc(r.srv.Clients(), func(c *Client) bool { return c.Name == "bo@home" }) {
		t.Error("bo, who came by the other way, was sent away too")
	}
	if _, err := r.dial(t, portAddr, "", nil, anna); err == nil {
		t.Error("the ended way still let anna in")
	}
	if _, err := r.dial(t, otherAddr, BackTo("s1"), nil, anna); err == nil {
		t.Error("anna came back to a seat that ended with its way")
	}
	if _, err := r.dial(t, otherAddr, "", nil, anna); err != nil {
		t.Errorf("anna could not sign in again by the way still open: %v", err)
	}
}

// An IPv6 address is counted by its /64, which one stranger has all of:
// going through addresses in it does not give a stranger more tries. One
// in another /64 is counted apart, and an IPv4 address on its own.
func TestCodeTriesCountIPv6ByItsNetwork(t *testing.T) {
	s := &Server{
		triesFrom: tryRule{free: 1, quiet: time.Minute, first: time.Hour, most: time.Hour},
		triesTo:   tryRule{free: 100, quiet: time.Minute, first: time.Hour, most: time.Hour},
	}
	through := func(host string) net.Addr { return farAddr{shown: "x", host: host} }
	// One free, and the first past it, then a wait.
	for _, host := range []string{"2001:db8::1", "2001:db8::2"} {
		if err := s.tryCode("s1", through(host)); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.tryCode("s1", through("2001:db8::3")); err == nil {
		t.Error("a third address in the same /64 was counted apart")
	}
	if err := s.tryCode("s1", through("2001:db8:0:1::1")); err != nil {
		t.Errorf("another /64 was counted with the first: %v", err)
	}
	if err := s.tryCode("s1", through("198.51.100.7")); err != nil {
		t.Errorf("an IPv4 address was turned away: %v", err)
	}
}

// A share's door that names no share lets nobody in: not a link to a
// share, nor its people.
func TestAShareDoorToNoShareLetsNobodyIn(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	door := ln.Addr().String()
	r := serveShares(t, []Share{{ID: "s1"}, {ID: "s2"}}, Config{Listeners: []net.Listener{ShareDoor(ln, "")}})
	secret, err := r.srv.NewLink("s2", 0)
	if err != nil {
		t.Fatal(err)
	}
	key, err := secret.Key()
	if err != nil {
		t.Fatal(err)
	}
	for _, user := range []string{"", ShareUser("s2")} {
		if w, err := r.dial(t, door, user, secret.HostKeyCallback(), key); err == nil {
			_ = w.Close()
			t.Errorf("a door to no share let in a link to s2 as %q", user)
		}
	}
}
