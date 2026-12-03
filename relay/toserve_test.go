//go:build !js

package relay

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"strings"
	"sync"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/marrasen/kakel/serve"
	"github.com/marrasen/kakel/session"
)

// caddy is a proxy on this machine in front of u, as Caddy is on
// picard: it passes the Host header and WebSockets on, and says whom
// each request came from in X-Forwarded-For, in place of whatever the
// caller sent. As every caller in a test is on this machine, the
// address it says is the one set with as, or none at all for "".
type caddy struct {
	URL
	mu   sync.Mutex
	from string
}

func behindCaddy(t *testing.T, u URL) *caddy {
	t.Helper()
	c := &caddy{}
	c.URL = behind(t, u, func(r *httputil.ProxyRequest) {
		r.Out.Host = r.In.Host
		c.mu.Lock()
		from := c.from
		c.mu.Unlock()
		r.Out.Header.Del("X-Forwarded-For")
		r.Out.Header.Del("X-Real-IP")
		if from != "" {
			r.Out.Header.Set("X-Forwarded-For", from)
		}
	})
	return c
}

// as has the next requests come from the address from.
func (c *caddy) as(from string) {
	c.mu.Lock()
	c.from = from
	c.mu.Unlock()
}

// served is a kakel serving the shares through l and its doors, with an
// owner whose key reaches it as remote access.
func served(t *testing.T, shares []serve.Share, doors ...net.Listener) (*serve.Server, ssh.Signer) {
	t.Helper()
	owner := newKey(t)
	host, err := serve.HostKey(t.TempDir() + "/host_key")
	if err != nil {
		t.Fatal(err)
	}
	allowed, err := serve.ParseAllowed(ssh.MarshalAuthorizedKey(owner.PublicKey()), "the test")
	if err != nil {
		t.Fatal(err)
	}
	srv, err := serve.Listen(serve.Config{
		Addr: "127.0.0.1:0", HostKey: host, Allowed: allowed, OnError: func(error) {},
		Listeners: doors, Shares: shares,
		Opens:    func() serve.Snapshot { return serve.Snapshot{Window: "kakel", Run: "r1"} },
		ScopeFor: func(*serve.Client) *serve.Scope { return &serve.Scope{} },
		Attach: func(serve.Attached, int, int) (session.Session, error) {
			return nil, errors.New("nothing to attach")
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = srv.Close() })
	return srv, owner
}

// newKey is a key nobody knows.
func newKey(t *testing.T) ssh.Signer {
	t.Helper()
	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	k, err := ssh.NewSignerFromKey(priv)
	if err != nil {
		t.Fatal(err)
	}
	return k
}

// servedShare registers the share id with u for serve, and waits until
// it is.
func servedShare(t *testing.T, u URL, id, bundle string) *ShareListener {
	t.Helper()
	st := newStates()
	l, err := ListenShare(ShareConfig{Relay: u, ID: id, Token: NewToken(), Bundle: bundle, Serve: true,
		OnState: func(err error) { st.tell("", err) }})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = l.Close() })
	if err := st.next(t); err != nil {
		t.Fatalf("registering: %v", err)
	}
	return l
}

// signIn reaches the share behind link through the relay as user, with
// key, checking the window by check.
func signIn(t *testing.T, link ShareLink, user string, check ssh.HostKeyCallback, key ssh.Signer) (*serve.Window, error) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	w, err := serve.Dial(ctx, serve.DialConfig{
		Addr: link.Host(), Shown: link.Shown(), User: user, Keys: []ssh.Signer{key}, HostKey: check,
		Reach: func(ctx context.Context) (net.Conn, error) { return JoinShare(ctx, link, Dialer{}) },
	})
	if err == nil {
		t.Cleanup(func() { _ = w.Close() })
	}
	return w, err
}

// A share link through the relay, behind a proxy as on picard, lands on
// serve and signs in with the link's key: once, to its own share, with
// the stranger's own address. Nothing else gets in through it: not the
// owner's remote access, nor any key by the share's code.
func TestAShareLinkThroughTheRelayLandsOnServe(t *testing.T) {
	_, u, bundle := sharing(t)
	through := behindCaddy(t, u)
	id := NewShareID()
	l := servedShare(t, through.URL, id, bundle)
	srv, owner := served(t, []serve.Share{{ID: "s1", Code: true}, {ID: "s2"}}, serve.ShareDoor(l, "s1"))

	secret, err := srv.NewLink("s1", 0)
	if err != nil {
		t.Fatal(err)
	}
	link, err := NewShareLink(through.URL, id, secret.String())
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(link.String(), "http://"+through.Host()+"/kakel/s/"+id+"/#") {
		t.Fatalf("the link is %s", link)
	}
	// Whoever opens it reads it as it was sent.
	opened, err := ParseShareLink(link.String())
	if err != nil {
		t.Fatal(err)
	}
	got, err := serve.ParseLinkSecret(opened.Secret)
	if err != nil {
		t.Fatal(err)
	}
	key, err := got.Key()
	if err != nil {
		t.Fatal(err)
	}

	through.as("203.0.113.5")
	if _, err := signIn(t, opened, serve.ShareUser("s1"), got.HostKeyCallback(), key); err != nil {
		t.Fatalf("the link did not sign in: %v", err)
	}
	clients := srv.Clients()
	if len(clients) != 1 || clients[0].Share() != "s1" || clients[0].Via() != serve.ViaLink {
		t.Fatalf("signed in as %+v", clients)
	}
	if want := "203.0.113.5 through " + through.Host(); clients[0].Addr != want {
		t.Errorf("the client is from %q, not %q", clients[0].Addr, want)
	}
	// Once.
	if _, err := signIn(t, opened, serve.ShareUser("s1"), got.HostKeyCallback(), key); err == nil {
		t.Error("the link signed in twice")
	}

	hostKey := ssh.FixedHostKey(srv.HostKey())
	if _, err := signIn(t, opened, "", hostKey, owner); err == nil {
		t.Error("remote access was reached through a share's link")
	}
	if _, err := signIn(t, opened, serve.ShareUser("s1"), hostKey, newKey(t)); err == nil {
		t.Error("a key nobody knows got in by the share's code")
	}
	other, err := srv.NewLink("s2", 0)
	if err != nil {
		t.Fatal(err)
	}
	k2, err := other.Key()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := signIn(t, opened, "", other.HostKeyCallback(), k2); err == nil {
		t.Error("another share's link got in through this one's")
	}
}

// Through the relay, serve counts sign-ins by a code by each stranger's
// own address: one guessing is slowed down, and the next stranger is
// not. One whose address the relay cannot tell is counted to the share
// alone, never as the relay's or the proxy's address, which every such
// stranger would share.
func TestSignInsThroughTheRelayAreCountedByTheStrangersAddress(t *testing.T) {
	_, u, bundle := sharing(t)
	through := behindCaddy(t, u)
	id := NewShareID()
	l := servedShare(t, through.URL, id, bundle)
	srv, _ := served(t, []serve.Share{{ID: "s1", Code: true}}, serve.CodeDoor(l, "s1", 0))
	link, err := NewShareLink(through.URL, id, "")
	if err != nil {
		t.Fatal(err)
	}
	hostKey := ssh.FixedHostKey(srv.HostKey())
	byCode := func(from string) error {
		through.as(from)
		_, err := signIn(t, link, serve.ShareUser("s1"), hostKey, newKey(t))
		return err
	}
	// serve lets five in from one address a minute without waiting, and
	// the next has the one after wait a second.
	for i := range 6 {
		if err := byCode("203.0.113.7"); err != nil {
			t.Fatalf("sign-in %d from one stranger: %v", i+1, err)
		}
	}
	if err := byCode("203.0.113.7"); err == nil {
		t.Fatal("a seventh sign-in in a row from one stranger was let in")
	}
	if err := byCode("198.51.100.20"); err != nil {
		t.Fatalf("the next stranger was turned away for the first one's: %v", err)
	}
	// Were they counted as one address, the seventh would be turned
	// away.
	for i := range 7 {
		if err := byCode(""); err != nil {
			t.Fatalf("sign-in %d from addresses not told: %v", i+1, err)
		}
	}
	for _, c := range srv.Clients() {
		if strings.HasPrefix(c.Addr, "127.") {
			t.Errorf("a client is said to be from %q, the proxy's address", c.Addr)
		}
	}
}

// A new kakel sharing for serve is told plainly that a relay from before
// is too old, and keeps its windows shared with a link as they were.
func TestARelayTooOldForServeIsToldToBeUpdated(t *testing.T) {
	quick(t, time.Minute, time.Second)
	s, _, bundle := sharing(t)
	// The relay of the last release: the same, saying the version it did.
	old := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, s.secret+"/"+doorAbout) {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"shares":1,"bundle":1000000}`))
			return
		}
		s.ServeHTTP(w, r)
	}))
	t.Cleanup(old.Close)
	at, err := ParseURL(old.URL + "/k/" + s.secret)
	if err != nil {
		t.Fatal(err)
	}
	st := newStates()
	l, err := ListenShare(ShareConfig{Relay: at, ID: NewShareID(), Token: NewToken(), Bundle: bundle, Serve: true,
		OnState: func(err error) { st.tell("", err) }})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = l.Close() })
	err = st.next(t)
	if !errors.Is(err, ErrUpdateRelay) || !strings.Contains(err.Error(), "has to be updated") {
		t.Fatalf("got %v", err)
	}
	if strings.Contains(err.Error(), s.secret) {
		t.Errorf("the error holds the relay's secret: %v", err)
	}
	s.mu.Lock()
	n := len(s.shares)
	s.mu.Unlock()
	if n != 0 {
		t.Error("the share was registered with a relay too old for it")
	}
	// A window shared with a link, to guest, goes as before.
	g, _ := sharedAs(t, at, NewShareID(), NewToken(), bundle)
	echoing(g)
	c, err := JoinShare(context.Background(), linkTo(t, at, g.ID()), Dialer{})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = c.Close() }()
	says(t, c)

	// A relay from before shares at all is too old as well.
	older := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		for _, door := range []string{doorAbout, doorBundle, doorShare} {
			if strings.Contains(r.URL.Path, s.secret+"/"+door) {
				http.NotFound(w, r)
				return
			}
		}
		s.ServeHTTP(w, r)
	}))
	t.Cleanup(older.Close)
	at, err = ParseURL(older.URL + "/k/" + s.secret)
	if err != nil {
		t.Fatal(err)
	}
	if err := (Client{Relay: at}).servesShares(context.Background()); !errors.Is(err, ErrUpdateRelay) {
		t.Fatalf("a relay from before shares: %v", err)
	}
}
