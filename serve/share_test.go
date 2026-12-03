package serve

import (
	"context"
	"net"
	"slices"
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
	cfg.Addr, cfg.HostKey, cfg.Allowed, cfg.OnError = "127.0.0.1:0", host, keys, func(error) {}
	cfg.Listeners = []net.Listener{CodeDoor(ln)}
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

// The time away running out as the caller comes back: either it comes
// back to its seat, or it gets in nowhere. Never in with a seat that has
// ended.
func TestTheTimeAwayRunningOutWhileComingBack(t *testing.T) {
	r := serveShares(t, []Share{{ID: "s1", AwayFor: 25 * time.Millisecond}}, Config{})
	var back, out int
	for round := range 30 {
		w, _ := r.link(t, "s1")
		mine, _ := aKey(t, "tab")
		if err := w.Keep(mine); err != nil {
			t.Fatal(err)
		}
		_ = w.Close()
		waitFor(t, "the first to go", func() bool { return len(r.srv.Clients()) == 0 })
		time.Sleep(time.Duration(round%10) * 4 * time.Millisecond)
		again, err := r.dial(t, r.srv.Addr(), BackUser, nil, mine)
		if err != nil {
			out++
			continue
		}
		<-again.Listed()
		// In, or hung up on once past the door: one of the two, and in
		// only with a seat that stands.
		r.srv.mu.Lock()
		for _, c := range r.srv.clients {
			if c.seat == nil {
				t.Errorf("round %d: a client came in with no seat", round)
			} else if _, ok := r.srv.seats[c.seat]; !ok || c.seat.over {
				t.Errorf("round %d: a client is in with a seat that has ended", round)
			}
		}
		r.srv.mu.Unlock()
		if slices.Equal(ids(again.Opens()), []string{"p1"}) {
			back++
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
