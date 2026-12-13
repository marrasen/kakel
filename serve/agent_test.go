package serve

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"errors"
	"io"
	"net"
	"path/filepath"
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
	if err := w.ForwardAgent(dial); err != nil {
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
	if err := w.ForwardAgent(dial); err != nil {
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
	if err := w1.ForwardAgent(d1); err != nil {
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
	if err := w2.ForwardAgent(d2); err != nil {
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
