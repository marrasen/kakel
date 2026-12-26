package serve

import (
	"context"
	"net"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/agent"

	"github.com/marrasen/kakel/session"
)

// windowWith serves a window that lets mine in, with cfg changed by
// change, and connects to it.
func windowWith(t *testing.T, change func(*Config)) *Window {
	t.Helper()
	host, err := HostKey(filepath.Join(t.TempDir(), "host_key"))
	if err != nil {
		t.Fatal(err)
	}
	mine, line := aKey(t, "server")
	keys, err := ParseAllowed([]byte(line), "the test")
	if err != nil {
		t.Fatal(err)
	}
	cfg := Config{Addr: "127.0.0.1:0", HostKey: host, Allowed: keys, OnError: func(error) {}}
	change(&cfg)
	s, err := Listen(cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	w, err := Dial(context.Background(), DialConfig{Addr: s.Addr(), Keys: []ssh.Signer{mine}, HostKey: ssh.FixedHostKey(host.PublicKey())})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = w.Close() })
	return w
}

// An agent@kakel channel reaches the keys the kakel lends, as an agent,
// and Lend hears which client asked.
func TestALentChannelReachesTheKeysLent(t *testing.T) {
	key, dial := agentWith(t)
	var asked *Client
	w := windowWith(t, func(c *Config) {
		c.Lend = func(_ context.Context, cl *Client) (net.Conn, error) {
			asked = cl
			rw, err := dial()
			if err != nil {
				return nil, err
			}
			return rw.(net.Conn), nil
		}
	})
	conn, err := w.OpenLent(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close() }()
	keys, err := agent.NewClient(conn).List()
	if err != nil || len(keys) != 1 || string(keys[0].Blob) != string(key.Marshal()) {
		t.Fatalf("the lent channel lists %v, %v: want the key lent", keys, err)
	}
	if asked == nil || asked.Key() == nil {
		t.Fatal("Lend didn't hear the client")
	}
}

// A kakel that lends nothing says so.
func TestAKakelLendingNothingSaysSo(t *testing.T) {
	w := windowWith(t, func(*Config) {})
	if _, err := w.OpenLent(context.Background()); err == nil || !strings.Contains(err.Error(), "lends no keys") {
		t.Fatalf("OpenLent = %v, want it to say it lends no keys", err)
	}
}

// A key carried reaches Carry with its fingerprint and name, and the
// key's bytes are wiped once Carry is done with them.
func TestACarriedKeyReachesCarryAndIsWiped(t *testing.T) {
	var (
		mu                  sync.Mutex
		gotOp, gotP, gotCom string
		held                []byte
	)
	w := windowWith(t, func(c *Config) {
		c.Carry = func(_ *Client, op string, key []byte, print, comment string) error {
			mu.Lock()
			defer mu.Unlock()
			gotOp, gotP, gotCom, held = op, print, comment, key
			return nil
		}
	})
	if err := w.CarryKey(CarryPut, []byte("PRIVATE KEY"), "SHA256:abc", "me@laptop"); err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	defer mu.Unlock()
	if gotOp != CarryPut || gotP != "SHA256:abc" || gotCom != "me@laptop" {
		t.Fatalf("Carry heard %q %q %q", gotOp, gotP, gotCom)
	}
	for _, b := range held {
		if b != 0 {
			t.Fatalf("the carried key was left in memory: %q", held)
		}
	}
}

// Carry's refusal is said back in its words, and a kakel keeping no
// carried keys says so.
func TestACarryRefusedSaysWhy(t *testing.T) {
	w := windowWith(t, func(c *Config) {
		c.Carry = func(*Client, string, []byte, string, string) error {
			return errString("only a laptop or desktop carries keys here")
		}
	})
	if err := w.CarryKey(CarryDrop, nil, "SHA256:abc", ""); err == nil || !strings.Contains(err.Error(), "only a laptop") {
		t.Fatalf("CarryKey = %v, want the refusal's words", err)
	}
	none := windowWith(t, func(*Config) {})
	if err := none.CarryKey(CarryDrop, nil, "SHA256:abc", ""); err == nil || !strings.Contains(err.Error(), "keeps no carried keys") {
		t.Fatalf("CarryKey = %v, want it to say it keeps none", err)
	}
}

type errString string

func (e errString) Error() string { return string(e) }

// A share's guest neither carries a key here nor borrows one.
func TestAGuestCarriesAndBorrowsNoKey(t *testing.T) {
	called := false
	s := &Server{cfg: Config{
		Carry: func(*Client, string, []byte, string, string) error { called = true; return nil },
		Lend:  func(context.Context, *Client) (net.Conn, error) { called = true; return nil, nil },
	}}
	c := &Client{seat: &seat{}}
	if !s.answerCarry(c, &ssh.Request{Type: reqCarry, Payload: ssh.Marshal(carryKey{Op: CarryPut, Key: []byte("k"), Print: "p"})}) {
		t.Fatal("the request was not taken as a carry request")
	}
	nc := &refusedChannel{}
	s.runLend(context.Background(), nc, c)
	if called {
		t.Fatal("a guest reached Carry or Lend")
	}
	if nc.reason != ssh.Prohibited {
		t.Fatalf("a guest's lent channel was answered %v, want refused", nc.reason)
	}
}

// refusedChannel is a channel being opened, that notes its refusal.
type refusedChannel struct {
	reason ssh.RejectionReason
}

func (c *refusedChannel) Accept() (ssh.Channel, <-chan *ssh.Request, error) {
	return nil, nil, errString("not accepted in this test")
}
func (c *refusedChannel) Reject(r ssh.RejectionReason, _ string) error { c.reason = r; return nil }
func (c *refusedChannel) ChannelType() string                          { return chanLend }
func (c *refusedChannel) ExtraData() []byte                            { return nil }

// A borrower, as a server kakel is on a desktop lending keys, reaches
// the keys lent and nothing else: no shell, no log, no request. Taken
// off the borrowers, it is hung up on.
func TestABorrowerReachesOnlyTheKeysLent(t *testing.T) {
	host, err := HostKey(filepath.Join(t.TempDir(), "host_key"))
	if err != nil {
		t.Fatal(err)
	}
	key, dial := agentWith(t)
	_, adminLine := aKey(t, "laptop")
	admins, err := ParseAllowed([]byte(adminLine), "the test")
	if err != nil {
		t.Fatal(err)
	}
	s, err := Listen(Config{Addr: "127.0.0.1:0", HostKey: host, Allowed: admins, OnError: func(error) {},
		Open: func(int, int) (session.Session, Attached, error) {
			t.Error("a borrower opened a shell")
			return nil, Attached{}, errString("no")
		},
		Lend: func(context.Context, *Client) (net.Conn, error) {
			rw, err := dial()
			if err != nil {
				return nil, err
			}
			return rw.(net.Conn), nil
		},
		Carry: func(*Client, string, []byte, string, string) error { t.Error("a borrower carried a key"); return nil },
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	mine, line := aKey(t, "nas")
	borrowers, err := ParseAllowed([]byte(line), "the test")
	if err != nil {
		t.Fatal(err)
	}
	s.SetBorrowers(borrowers)
	w, err := Dial(context.Background(), DialConfig{Addr: s.Addr(), Keys: []ssh.Signer{mine}, HostKey: ssh.FixedHostKey(host.PublicKey())})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = w.Close() })
	conn, err := w.OpenLent(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	keys, err := agent.NewClient(conn).List()
	_ = conn.Close()
	if err != nil || len(keys) != 1 || string(keys[0].Blob) != string(key.Marshal()) {
		t.Fatalf("the borrower lists %v, %v", keys, err)
	}
	if _, err := w.Open(80, 24, nil); err == nil {
		t.Fatal("a borrower opened a shell")
	}
	if _, err := w.OpenLog(""); err == nil {
		t.Fatal("a borrower read a log")
	}
	if err := w.CarryKey(CarryPut, []byte("k"), "p", ""); err == nil {
		t.Fatal("a borrower carried a key")
	}
	if s.Forwarding() {
		t.Fatal("a borrower forwards its agent")
	}
	s.SetBorrowers(&Allowed{})
	waitFor(t, "the borrower to be hung up on", func() bool { return len(s.Clients()) == 0 })
}

// A server lending keys only starts with no key allowed, lets a
// borrower borrow, and lets no other key in at all. It refuses to start
// with keys allowed besides.
func TestALendOnlyServerLetsOnlyBorrowersIn(t *testing.T) {
	host, err := HostKey(filepath.Join(t.TempDir(), "host_key"))
	if err != nil {
		t.Fatal(err)
	}
	_, adminLine := aKey(t, "laptop")
	admins, err := ParseAllowed([]byte(adminLine), "the test")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Listen(Config{Addr: "127.0.0.1:0", HostKey: host, Allowed: admins, LendOnly: true}); err == nil {
		t.Fatal("a server lending keys only started with keys allowed")
	}
	key, dial := agentWith(t)
	s, err := Listen(Config{Addr: "127.0.0.1:0", HostKey: host, LendOnly: true, OnError: func(error) {},
		Lend: func(context.Context, *Client) (net.Conn, error) {
			rw, err := dial()
			if err != nil {
				return nil, err
			}
			return rw.(net.Conn), nil
		}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	mine, line := aKey(t, "nas")
	borrowers, err := ParseAllowed([]byte(line), "the test")
	if err != nil {
		t.Fatal(err)
	}
	s.SetBorrowers(borrowers)
	other, _ := aKey(t, "stranger")
	if w, err := Dial(context.Background(), DialConfig{Addr: s.Addr(), Keys: []ssh.Signer{other}, HostKey: ssh.FixedHostKey(host.PublicKey())}); err == nil {
		_ = w.Close()
		t.Fatal("a key neither allowed nor borrowing got in")
	}
	w, err := Dial(context.Background(), DialConfig{Addr: s.Addr(), Keys: []ssh.Signer{mine}, HostKey: ssh.FixedHostKey(host.PublicKey())})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = w.Close() })
	conn, err := w.OpenLent(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	keys, err := agent.NewClient(conn).List()
	_ = conn.Close()
	if err != nil || len(keys) != 1 || string(keys[0].Blob) != string(key.Marshal()) {
		t.Fatalf("the borrower lists %v, %v", keys, err)
	}
	if _, err := w.Open(80, 24, nil); err == nil {
		t.Fatal("a borrower opened a shell")
	}
}
