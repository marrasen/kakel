package app

import (
	"net"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/marrasen/kakel/internal/sshtest"
	"github.com/marrasen/kakel/internal/testhome"
	"github.com/marrasen/kakel/machines"
	"github.com/marrasen/kakel/relay"
	"github.com/marrasen/kakel/remote"
)

// withBastion gives a a saved server, bastion, which is the test SSH
// server and forwards anywhere, and says how to answer its sign-in.
func withBastion(t *testing.T, a *app) (*sshtest.Server, machines.ID, func()) {
	t.Helper()
	s := sshtest.New(t)
	host, port := s.Host()
	book, err := remote.LoadBook(filepath.Join(testhome.Dir(t), "servers.json"))
	if err != nil {
		t.Fatal(err)
	}
	if err := book.Put(remote.Host{Name: "bastion", Address: host, Port: port, User: "tester"}, ""); err != nil {
		t.Fatal(err)
	}
	h, _ := book.Lookup("bastion")
	a.book = book
	a.st.Saved = book.Hosts()
	t.Cleanup(a.hangUp)
	return s, machines.ID(h.ID), func() {
		for _, q := range a.st.Asks {
			ans := AskAnswered{ID: q.ID, Yes: true}
			if len(q.Prompts) > 0 {
				ans.Answers = []string{sshtest.Password}
			}
			a.handle(ans)
		}
	}
}

func TestAWindowIsReachedThroughASavedServer(t *testing.T) {
	t.Setenv("SSH_AUTH_SOCK", "")
	a, _ := agentApp(t)
	dir := testhome.Dir(t)
	a.serving.hostKey, a.serving.allowed = filepath.Join(dir, "host_key"), filepath.Join(dir, "authorized_keys")
	b, keyFile := clientOf(t, a)
	s, bastion, answering := withBastion(t, b)
	addr := a.st.Serving.Addr

	b.handle(ConnectWindow{Addr: addr, KeyFile: keyFile, Via: bastion})
	pumpBoth(t, a, b, "a terminal on the window", func() bool { answering(); return oneShell(b) })
	if !slices.Contains(s.Forwarded(), addr) {
		t.Fatalf("the bastion carried %v, not %s", s.Forwarded(), addr)
	}
	if b.machines.Get(bastion).Conn == nil {
		t.Fatal("the bastion is not connected")
	}
}

func TestARelayIsReachedThroughASavedServer(t *testing.T) {
	t.Setenv("SSH_AUTH_SOCK", "")
	a, _ := agentApp(t)
	dir := testhome.Dir(t)
	a.serving.hostKey, a.serving.allowed = filepath.Join(dir, "host_key"), filepath.Join(dir, "authorized_keys")
	b, keyFile := clientOf(t, a)
	if err := a.stopServing(); err != nil {
		t.Fatal(err)
	}
	url := testRelay(t)
	u, _ := relay.ParseURL(url)

	// The served end through its own bastion.
	sa, abastion, aanswering := withBastion(t, a)
	a.handle(StartServing{NoPort: true, Relay: true, Pick: RelayPick{URL: url, Via: abastion}})
	t.Cleanup(func() { _ = a.stopServing() })
	waitFor(t, a, "the relay to have it", func() bool { aanswering(); return a.st.Serving.Reached })
	if !slices.Contains(sa.Forwarded(), u.Host()) {
		t.Fatalf("the served end's bastion carried %v, not the relay at %s", sa.Forwarded(), u.Host())
	}

	// The connecting end through another.
	sb, bbastion, banswering := withBastion(t, b)
	b.handle(ConnectWindow{Addr: a.st.Serving.Link, KeyFile: keyFile, Via: bbastion})
	pumpBoth(t, a, b, "a terminal on the window", func() bool { aanswering(); banswering(); return oneShell(b) })
	if !slices.Contains(sb.Forwarded(), u.Host()) {
		t.Fatalf("the connecting end's bastion carried %v, not the relay at %s", sb.Forwarded(), u.Host())
	}
}

func TestAServerIsReachedThroughAKakelWindow(t *testing.T) {
	t.Setenv("SSH_AUTH_SOCK", "")
	a, _ := agentApp(t)
	dir := testhome.Dir(t)
	a.serving.hostKey, a.serving.allowed = filepath.Join(dir, "host_key"), filepath.Join(dir, "authorized_keys")
	b, keyFile := clientOf(t, a)
	s := sshtest.New(t)
	host, port := s.Host()
	wHost, wPort, err := net.SplitHostPort(a.st.Serving.Addr)
	if err != nil {
		t.Fatal(err)
	}
	n, _ := strconv.Atoi(wPort)
	book, err := remote.LoadBook(filepath.Join(testhome.Dir(t), "servers.json"))
	if err != nil {
		t.Fatal(err)
	}
	if err := book.Put(remote.Host{Name: "desk", Address: wHost, Port: n, Window: true, Identities: []string{keyFile}}, ""); err != nil {
		t.Fatal(err)
	}
	desk, _ := book.Lookup("desk")
	if err := book.Put(remote.Host{Name: "inner", Address: host, Port: port, User: "tester", Via: desk.ID}, ""); err != nil {
		t.Fatal(err)
	}
	inner, _ := book.Lookup("inner")
	b.book = book
	b.st.Saved = book.Hosts()
	t.Cleanup(b.hangUp)
	answering := func() {
		for _, q := range b.st.Asks {
			ans := AskAnswered{ID: q.ID, Yes: true}
			if len(q.Prompts) > 0 {
				ans.Answers = []string{sshtest.Password}
			}
			b.handle(ans)
		}
	}

	b.handle(ConnectTo{Server: machines.ID(inner.ID)})
	pumpBoth(t, a, b, "the server behind the window", func() bool {
		answering()
		return b.machines.Get(machines.ID(inner.ID)).Conn != nil
	})
	if b.machines.Get(machines.ID(desk.ID)).Window == nil {
		t.Fatal("the window it goes through is not connected")
	}
	pumpBoth(t, a, b, "a terminal on the server", func() bool { return oneShell(b) })
	if err := b.machines.SavedOtherwise(machines.ID(inner.ID)); err != nil {
		t.Fatalf("the route is not the one saved: %v", err)
	}
}

func TestAServerIsReachedThroughAWindowBehindAJumpHost(t *testing.T) {
	t.Setenv("SSH_AUTH_SOCK", "")
	a, _ := agentApp(t)
	dir := testhome.Dir(t)
	a.serving.hostKey, a.serving.allowed = filepath.Join(dir, "host_key"), filepath.Join(dir, "authorized_keys")
	b, keyFile := clientOf(t, a)
	s := sshtest.New(t)
	host, port := s.Host()
	wHost, wPort, err := net.SplitHostPort(a.st.Serving.Addr)
	if err != nil {
		t.Fatal(err)
	}
	n, _ := strconv.Atoi(wPort)
	book, err := remote.LoadBook(filepath.Join(testhome.Dir(t), "servers.json"))
	if err != nil {
		t.Fatal(err)
	}
	put := func(h remote.Host) machines.ID {
		t.Helper()
		if err := book.Put(h, ""); err != nil {
			t.Fatal(err)
		}
		got, _ := book.Lookup(h.Name)
		return machines.ID(got.ID)
	}
	bastion := put(remote.Host{Name: "bastion", Address: host, Port: port, User: "tester"})
	desk := put(remote.Host{Name: "desk", Address: wHost, Port: n, Window: true, Identities: []string{keyFile}, Via: string(bastion)})
	inner := put(remote.Host{Name: "inner", Address: host, Port: port, User: "tester", Via: string(desk)})
	b.book = book
	b.st.Saved = book.Hosts()
	t.Cleanup(b.hangUp)
	answering := func() {
		for _, q := range b.st.Asks {
			ans := AskAnswered{ID: q.ID, Yes: true}
			if len(q.Prompts) > 0 {
				ans.Answers = []string{sshtest.Password}
			}
			b.handle(ans)
		}
	}

	b.handle(ConnectTo{Server: inner, Only: true})
	pumpBoth(t, a, b, "the server behind the window", func() bool {
		answering()
		return b.machines.Get(inner).Conn != nil
	})
	if !slices.Contains(s.Forwarded(), a.st.Serving.Addr) {
		t.Fatalf("the bastion carried %v, not the window at %s", s.Forwarded(), a.st.Serving.Addr)
	}
	if got := b.machines.Get(inner).Behind; got != desk {
		t.Fatalf("inner is behind %q, want desk", got)
	}

	// Let go of the window, the server behind it goes with it, let go
	// of rather than dropped.
	if err := b.disconnectWindow(desk); err != nil {
		t.Fatal(err)
	}
	pumpBoth(t, a, b, "the server behind it to go", func() bool { return b.machines.Get(inner).Conn == nil })
	if b.machines.Get(inner).Dropped {
		t.Fatal("the server behind the window let go of was marked as dropped")
	}
}

func TestATurnedDownSignInIsNotAskedForAgain(t *testing.T) {
	t.Setenv("SSH_AUTH_SOCK", "")
	a, _ := agentApp(t)
	_, bastion, _ := withBastion(t, a)
	refused := &throughRefused{}
	dial := a.dialThrough(bastion, refused)
	got := make(chan error, 1)
	go func() {
		_, err := dial(t.Context(), "tcp", "127.0.0.1:1")
		got <- err
	}()
	waitFor(t, a, "the sign-in question", func() bool { return len(a.st.Asks) > 0 })
	a.handle(AskAnswered{ID: a.st.Asks[0].ID})
	var err error
	waitFor(t, a, "the dial to give up", func() bool {
		select {
		case err = <-got:
			return true
		default:
			return false
		}
	})
	if err == nil {
		t.Fatal("dialled with the sign-in turned down")
	}
	go func() {
		_, err := dial(t.Context(), "tcp", "127.0.0.1:1")
		got <- err
	}()
	waitFor(t, a, "the second dial", func() bool {
		select {
		case err = <-got:
			return true
		default:
			return false
		}
	})
	if err == nil || !strings.Contains(err.Error(), "turned down") || len(a.st.Asks) > 0 {
		t.Fatalf("the second dial said %v, with %d questions up", err, len(a.st.Asks))
	}
}
