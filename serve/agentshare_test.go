package serve

import (
	"context"
	"errors"
	"io"
	"net"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"
)

// takesAgentShares serves a kakel that takes agent shares, and gives a
// way to connect to it as user with the one key it lets in.
func takesAgentShares(t *testing.T, change func(*Config)) (*Server, func(user string) *Window) {
	t.Helper()
	host, err := HostKey(filepath.Join(t.TempDir(), "host_key"))
	if err != nil {
		t.Fatal(err)
	}
	mine, line := aKey(t, "desk")
	keys, err := ParseAllowed([]byte(line), "the test")
	if err != nil {
		t.Fatal(err)
	}
	cfg := Config{Addr: "127.0.0.1:0", HostKey: host, Allowed: keys, OnError: func(error) {},
		AgentShares: func(*Client, int) (AgentPlace, error) { return AgentPlace{Exe: "/bin/kakel", OS: "linux"}, nil }}
	if change != nil {
		change(&cfg)
	}
	s, err := Listen(cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return s, func(user string) *Window {
		w, err := Dial(context.Background(), DialConfig{Addr: s.Addr(), User: user, Keys: []ssh.Signer{mine}, HostKey: ssh.FixedHostKey(host.PublicKey())})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = w.Close() })
		return w
	}
}

var tagA, tagB = strings.Repeat("a", agentTagSize), strings.Repeat("b", agentTagSize)

// echoes answers each connection with name and what it is sent.
func echoes(name string) func(net.Conn) {
	return func(c net.Conn) {
		go func() {
			_, _ = io.WriteString(c, name)
			_, _ = io.Copy(c, c)
			_ = c.Close()
		}()
	}
}

// offered says any window offers s an agent share.
func offered(s *Server) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.agentShares) > 0
}

func openShare(t *testing.T, s *Server, tag string) (net.Conn, *Client, error) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	return s.OpenAgentShare(ctx, tag)
}

// A share offered is opened by its tag, over a connection that keeps
// deadlines and ends as either end closes it; an offer takes the place of
// the one before it.
func TestAnAgentShareIsOpenedByItsTag(t *testing.T) {
	s, dial := takesAgentShares(t, nil)
	w := dial(AgentsUser)
	if conn, c, err := openShare(t, s, tagA); conn != nil || c != nil || err != nil {
		t.Fatalf("with nothing offered, it opened %v, %v, %v", conn, c, err)
	}
	at, err := w.OfferAgentShares([]string{tagA}, echoes("desk"))
	if err != nil || at.Exe != "/bin/kakel" || at.OS != "linux" {
		t.Fatalf("offered, an agent there runs at %+v, %v", at, err)
	}
	conn, c, err := openShare(t, s, tagA)
	if err != nil || c.Name != "desk" || !c.OffersOnly() {
		t.Fatalf("it opened on %+v, %v", c, err)
	}
	buf := make([]byte, 4)
	if _, err := io.ReadFull(conn, buf); err != nil || string(buf) != "desk" {
		t.Fatalf("read %q, %v", buf, err)
	}
	_ = conn.SetReadDeadline(time.Now().Add(20 * time.Millisecond))
	if _, err := conn.Read(buf); err == nil {
		t.Fatal("the connection kept no deadline")
	}
	_ = conn.Close()

	if _, err := w.OfferAgentShares([]string{tagB}, echoes("desk")); err != nil {
		t.Fatal(err)
	}
	if conn, _, err := openShare(t, s, tagA); conn != nil || err != nil {
		t.Errorf("a share no longer offered opened %v, %v", conn, err)
	}
	if !offered(s) {
		t.Error("the share offered is not known of")
	}
	if _, err := w.OfferAgentShares(nil, nil); err != nil || offered(s) {
		t.Errorf("with none offered, the server has some: %v", err)
	}
}

// A window that goes takes its offer with it, which an agent is told of,
// and one that comes back takes the place of what it left.
func TestAnOfferGoesWithItsConnection(t *testing.T) {
	s, dial := takesAgentShares(t, nil)
	old := dial(AgentsUser)
	if _, err := old.OfferAgentShares([]string{tagA}, echoes("old")); err != nil {
		t.Fatal(err)
	}
	// The kakel comes again while the old connection is still listed, as
	// one whose network went without a word is.
	now := dial(AgentsUser)
	if _, err := now.OfferAgentShares([]string{tagA}, echoes("new")); err != nil {
		t.Fatal(err)
	}
	conn, _, err := openShare(t, s, tagA)
	if err != nil {
		t.Fatal(err)
	}
	buf := make([]byte, 3)
	if _, err := io.ReadFull(conn, buf); err != nil || string(buf) != "new" {
		t.Errorf("the share opened on %q, %v", buf, err)
	}
	_ = old.Close()
	_ = now.Close()
	waitFor(t, "the offer to go", func() bool { return !offered(s) })
	if _, _, err := openShare(t, s, tagA); !errors.Is(err, ErrAgentShareAway) || !strings.Contains(err.Error(), "desk") {
		t.Errorf("with its window gone, the share says %v", err)
	}
	if _, err := dial(AgentsUser).OfferAgentShares([]string{tagB}, echoes("")); err != nil {
		t.Fatal(err)
	}
	if conn, _, err := openShare(t, s, tagA); conn != nil || err != nil {
		t.Errorf("back without the share, its window says %v, %v", conn, err)
	}
}

// An offer still being taken as its connection ends, or as its kakel
// comes again, leaves nothing behind, and the newer offer alone.
func TestAnOlderOfferLeavesTheNewerAlone(t *testing.T) {
	in, out := make(chan struct{}), make(chan struct{})
	var asked atomic.Int32
	s, dial := takesAgentShares(t, func(c *Config) {
		c.AgentShares = func(*Client, int) (AgentPlace, error) {
			if asked.Add(1) > 1 {
				return AgentPlace{}, nil
			}
			close(in)
			<-out
			return AgentPlace{}, errors.New("not now")
		}
	})
	old := dial(AgentsUser)
	ended := make(chan struct{})
	go func() { defer close(ended); _, _ = old.OfferAgentShares([]string{tagA}, nil) }()
	<-in
	s.mu.Lock()
	first := s.clients[0]
	s.mu.Unlock()
	if _, err := dial(AgentsUser).OfferAgentShares([]string{tagB}, echoes("")); err != nil {
		t.Fatal(err)
	}
	// The older one is listed still, and offers again.
	if s.keepAgentShares(first, []string{tagA}) {
		t.Error("the older connection took the newer one's place")
	}
	close(out)
	<-ended
	if conn, _, err := openShare(t, s, tagB); conn == nil || err != nil {
		t.Errorf("refused, the older offer took the newer one with it: %v", err)
	}
	_ = old.Close()
	waitFor(t, "the older window to go", func() bool {
		s.mu.Lock()
		defer s.mu.Unlock()
		return len(s.clients) == 1
	})
	if s.keepAgentShares(first, []string{tagA}) {
		t.Error("a window gone offers")
	}
	if conn, _, err := openShare(t, s, tagB); conn == nil || err != nil {
		t.Errorf("gone, the older window took the newer offer with it: %v", err)
	}
}

// Only a kakel let in to the whole of this one offers agent shares.
func TestOnlyYourOwnKakelsOfferAgentShares(t *testing.T) {
	s, dial := takesAgentShares(t, func(c *Config) {
		c.ScopeFor = func(*Client) *Scope { return &Scope{} }
	})
	if _, err := dial(AgentsUser).OfferAgentShares([]string{tagA}, nil); err == nil {
		t.Error("one shown only some panes offered agent shares")
	}
	for name, c := range map[string]*Client{"a guest": {seat: &seat{}}, "a borrower": {borrow: true}} {
		if _, err := s.takeAgentShares(c, []byte(`{"tags":[]}`)); err == nil {
			t.Errorf("%s offered agent shares", name)
		}
	}
	if offered(s) {
		t.Error("an offer refused was kept")
	}
}

// A connection signed in to offer agent shares does nothing else.
func TestAnOfferingConnectionDoesNothingElse(t *testing.T) {
	_, dial := takesAgentShares(t, func(c *Config) {
		c.Port = func(context.Context, *Client, string, string) (net.Conn, error) {
			t.Error("a port was dialled")
			return nil, errors.New("no")
		}
	})
	w := dial(AgentsUser)
	if _, err := w.DialPort(context.Background(), "web", ""); err == nil || !strings.Contains(err.Error(), onlyOffers) {
		t.Errorf("a port says %v", err)
	}
	if err := w.ForwardAgent(func() (io.ReadWriteCloser, error) { return nil, errors.New("no") }, nil); err == nil {
		t.Error("it forwarded an SSH agent")
	}
}

// A kakel that takes no agent shares says it as one too old to know of
// them, and one that refuses says why. An offer that is none is refused.
func TestAgentSharesRefused(t *testing.T) {
	_, dial := takesAgentShares(t, func(c *Config) { c.AgentShares = nil })
	if _, err := dial("").OfferAgentShares([]string{tagA}, nil); !errors.Is(err, ErrNoAgentShares) {
		t.Errorf("a kakel that takes none says %v", err)
	}
	s, dial := takesAgentShares(t, func(c *Config) {
		c.AgentShares = func(*Client, int) (AgentPlace, error) { return AgentPlace{}, errors.New("not from you") }
	})
	w := dial("")
	if _, err := w.OfferAgentShares([]string{tagA}, nil); err == nil || err.Error() != "not from you" {
		t.Errorf("a kakel that refuses says %v", err)
	}
	for _, tags := range [][]string{{"short"}, {strings.Repeat("A", agentTagSize)}, make([]string, mostAgentShares+1)} {
		if _, err := w.OfferAgentShares(tags, nil); err == nil || !strings.Contains(err.Error(), "understands") {
			t.Errorf("an offer of %d tags says %v", len(tags), err)
		}
	}
	if offered(s) {
		t.Error("an offer refused was kept")
	}
}
