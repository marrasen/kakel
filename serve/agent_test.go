package serve

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"net"
	"path/filepath"
	"sync"
	"testing"

	"golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/agent"
)

// agentWith is an agent holding one new key, and a dial to it.
func agentWith(t *testing.T) (ssh.PublicKey, func() (io.ReadWriteCloser, error)) {
	t.Helper()
	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	kr := agent.NewKeyring()
	if err := kr.Add(agent.AddedKey{PrivateKey: priv, Comment: "laptop"}); err != nil {
		t.Fatal(err)
	}
	signer, err := ssh.NewSignerFromKey(priv)
	if err != nil {
		t.Fatal(err)
	}
	return signer.PublicKey(), func() (io.ReadWriteCloser, error) {
		a, b := net.Pipe()
		go func() { _ = agent.ServeAgent(kr, b) }()
		return a, nil
	}
}

// windowOn serves a window that lets mine in, and connects to it.
func windowOn(t *testing.T) (*Server, *Window) {
	t.Helper()
	host, err := HostKey(filepath.Join(t.TempDir(), "host_key"))
	if err != nil {
		t.Fatal(err)
	}
	mine, line := aKey(t, "laptop")
	keys, err := ParseAllowed([]byte(line), "the test")
	if err != nil {
		t.Fatal(err)
	}
	s, err := Listen(Config{Addr: "127.0.0.1:0", HostKey: host, Allowed: keys, OnError: func(error) {}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	w, err := Dial(context.Background(), DialConfig{Addr: s.Addr(), Keys: []ssh.Signer{mine}, HostKey: ssh.FixedHostKey(host.PublicKey())})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = w.Close() })
	return s, w
}

// agentKeys lists the keys of the agent the server hands out.
func agentKeys(t *testing.T, s *Server) ([]*agent.Key, error) {
	t.Helper()
	ch, _, err := s.OpenAgent()
	if err != nil {
		return nil, err
	}
	defer func() { _ = ch.Close() }()
	return agent.NewClient(ch).List()
}

// A window that forwards its agent is reached from the server's side,
// and once it stops, or goes, the server has no agent to hand out.
func TestAForwardedAgentIsReachedFromTheServer(t *testing.T) {
	s, w := windowOn(t)
	if _, _, err := s.OpenAgent(); !errors.Is(err, ErrNoAgent) {
		t.Fatalf("before forwarding, OpenAgent = %v, want ErrNoAgent", err)
	}
	key, dial := agentWith(t)
	if err := w.ForwardAgent(dial, nil); err != nil {
		t.Fatal(err)
	}
	keys, err := agentKeys(t, s)
	if err != nil {
		t.Fatal(err)
	}
	if len(keys) != 1 || string(keys[0].Blob) != string(key.Marshal()) {
		t.Fatalf("the server lists %v, want the window's key", keys)
	}
	if err := w.StopAgent(); err != nil {
		t.Fatal(err)
	}
	if s.Forwarding() {
		t.Fatal("still forwarding after StopAgent")
	}
	if err := w.ForwardAgent(dial, nil); err != nil {
		t.Fatal(err)
	}
	_ = w.Close()
	waitFor(t, "the window gone to be forgotten as an agent", func() bool { return !s.Forwarding() })
}

// Of two windows that forward, the newer one's agent is handed out, and
// the older's again once the newer goes.
func TestTheNewestForwardedAgentIsHandedOut(t *testing.T) {
	s, w1 := windowOn(t)
	k1, d1 := agentWith(t)
	if err := w1.ForwardAgent(d1, nil); err != nil {
		t.Fatal(err)
	}
	// A second client on the same server.
	host := s.HostKey()
	mine, line := aKey(t, "desktop")
	more, err := ParseAllowed([]byte(line), "the test")
	if err != nil {
		t.Fatal(err)
	}
	s.SetAllowed(s.allowed.Load().Plus(more))
	w2, err := Dial(context.Background(), DialConfig{Addr: s.Addr(), Keys: []ssh.Signer{mine}, HostKey: ssh.FixedHostKey(host)})
	if err != nil {
		t.Fatal(err)
	}
	k2, d2 := agentWith(t)
	if err := w2.ForwardAgent(d2, nil); err != nil {
		t.Fatal(err)
	}
	keys, err := agentKeys(t, s)
	if err != nil || len(keys) != 1 || string(keys[0].Blob) != string(k2.Marshal()) {
		t.Fatalf("with two forwarding, listed %v, %v: want the newer's key", keys, err)
	}
	_ = w2.Close()
	waitFor(t, "the newer window to be forgotten", func() bool {
		keys, err := agentKeys(t, s)
		return err == nil && len(keys) == 1 && string(keys[0].Blob) == string(k1.Marshal())
	})
}

// A share's guest can't forward its agent into the shells here.
func TestAGuestDoesNotForwardItsAgent(t *testing.T) {
	s := &Server{}
	c := &Client{seat: &seat{}}
	req := &ssh.Request{Type: reqAgent}
	if !s.answerAgent(c, req) {
		t.Fatal("the request was not taken as an agent request")
	}
	if s.Forwarding() {
		t.Fatal("a guest's agent is handed out")
	}
}

// The window an agent comes from filters it itself: a server side that
// opens an agent channel of its own, as a stolen or changed kakel there
// would, can't have the agent sign the secrets vault's challenge, or
// add, remove or lock keys.
func TestTheForwardingSideRefusesWhatIsNotASignIn(t *testing.T) {
	s, w := windowOn(t)
	key, dial := agentWith(t)
	var mu sync.Mutex
	var refused []string
	if err := w.ForwardAgent(dial, func(what string) {
		mu.Lock()
		refused = append(refused, what)
		mu.Unlock()
	}); err != nil {
		t.Fatal(err)
	}
	// A raw channel, past any filter on the server's side.
	ch, _, err := s.OpenAgent()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = ch.Close() }()
	a := agent.NewClient(ch)
	challenge := append([]byte("gridterm-secrets-v1\x00"), make([]byte, 32)...)
	if _, err := a.Sign(key, challenge); err == nil {
		t.Fatal("the vault's challenge was signed")
	}
	_, priv, _ := ed25519.GenerateKey(rand.Reader)
	if err := a.Add(agent.AddedKey{PrivateKey: priv}); err == nil {
		t.Fatal("a key was added")
	}
	if err := a.Remove(key); err == nil {
		t.Fatal("a key was removed")
	}
	if err := a.RemoveAll(); err == nil {
		t.Fatal("every key was removed")
	}
	if err := a.Lock([]byte("x")); err == nil {
		t.Fatal("the agent was locked")
	}
	if err := a.Unlock([]byte("x")); err == nil {
		t.Fatal("the agent was unlocked")
	}
	keys, err := a.List()
	if err != nil || len(keys) != 1 || string(keys[0].Blob) != string(key.Marshal()) {
		t.Fatalf("after all that, listed %v, %v: want the one key still there", keys, err)
	}
	mu.Lock()
	n := len(refused)
	mu.Unlock()
	if n != 6 {
		t.Fatalf("%d refusals told, want 6: %q", n, refused)
	}
}

// A shell opened from a kakel reaches that kakel's agent while it
// forwards one, even when another forwarded since, and the newest
// otherwise.
func TestTheShellsOwnKakelsAgentAnswersFirst(t *testing.T) {
	s, w1 := windowOn(t)
	k1, d1 := agentWith(t)
	if err := w1.ForwardAgent(d1, nil); err != nil {
		t.Fatal(err)
	}
	host := s.HostKey()
	mine, line := aKey(t, "desktop")
	more, err := ParseAllowed([]byte(line), "the test")
	if err != nil {
		t.Fatal(err)
	}
	s.SetAllowed(s.allowed.Load().Plus(more))
	w2, err := Dial(context.Background(), DialConfig{Addr: s.Addr(), Keys: []ssh.Signer{mine}, HostKey: ssh.FixedHostKey(host)})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = w2.Close() })
	k2, d2 := agentWith(t)
	if err := w2.ForwardAgent(d2, nil); err != nil {
		t.Fatal(err)
	}
	var first *Client
	for _, c := range s.Clients() {
		if string(c.Key().Marshal()) != string(mine.PublicKey().Marshal()) {
			first = c
		}
	}
	if first == nil {
		t.Fatal("the first window's client isn't listed")
	}
	listFrom := func(from ssh.PublicKey) string {
		ch, _, err := s.OpenAgentFrom(from)
		if err != nil {
			return err.Error()
		}
		defer func() { _ = ch.Close() }()
		keys, err := agent.NewClient(ch).List()
		if err != nil || len(keys) != 1 {
			return fmt.Sprint(keys, err)
		}
		return string(keys[0].Blob)
	}
	if got := listFrom(first.Key()); got != string(k1.Marshal()) {
		t.Fatal("a shell opened from the first window doesn't reach its agent")
	}
	if got := listFrom(nil); got != string(k2.Marshal()) {
		t.Fatal("a shell from no kakel known doesn't reach the newest agent")
	}
	if err := w1.StopAgent(); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the first window to stop forwarding", func() bool { return listFrom(first.Key()) == string(k2.Marshal()) })
}
