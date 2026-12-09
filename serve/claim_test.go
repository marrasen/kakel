package serve

import (
	"errors"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"
)

// claiming starts a server with no key allowed and the one-time claim given, and returns it with the keys Claimed
// was handed.
func claiming(t *testing.T, claim string) (*Server, func() []ssh.PublicKey) {
	t.Helper()
	host, err := HostKey(filepath.Join(t.TempDir(), "host_key"))
	if err != nil {
		t.Fatalf("host key: %v", err)
	}
	var mu sync.Mutex
	var kept []ssh.PublicKey
	s, err := Listen(Config{
		Addr: "127.0.0.1:0", HostKey: host, Allowed: &Allowed{}, OnError: func(error) {},
		Claim: claim,
		Claimed: func(key ssh.PublicKey) (string, error) {
			mu.Lock()
			defer mu.Unlock()
			kept = append(kept, key)
			return "the first kakel", nil
		},
	})
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return s, func() []ssh.PublicKey {
		mu.Lock()
		defer mu.Unlock()
		return append([]ssh.PublicKey(nil), kept...)
	}
}

// connectClaiming dials the server with a key, and the claim as a password after it.
func connectClaiming(s *Server, as ssh.Signer, claim string) (*ssh.Client, error) {
	return ssh.Dial("tcp", s.Addr(), &ssh.ClientConfig{
		User:            "kakel",
		Auth:            []ssh.AuthMethod{ssh.PublicKeys(as), ssh.Password(claim)},
		HostKeyCallback: ssh.InsecureIgnoreHostKey(),
		Timeout:         5 * time.Second,
	})
}

// The first kakel with the claim gets in, its key is kept, and it gets in by the key alone from then on.
func TestTheClaimLetsTheFirstKeyIn(t *testing.T) {
	s, kept := claiming(t, "ABCD-EFGH-JKMN")
	mine, _ := aKey(t, "")
	c, err := connectClaiming(s, mine, "ABCD-EFGH-JKMN")
	if err != nil {
		t.Fatalf("connect with the claim: %v", err)
	}
	_ = c.Close()
	if got := kept(); len(got) != 1 || string(got[0].Marshal()) != string(mine.PublicKey().Marshal()) {
		t.Fatalf("Claimed was handed %d keys, want the one that claimed", len(got))
	}
	if s.Claiming() {
		t.Error("the claim still waits after it was used")
	}
	c, err = connect(t, s, mine)
	if err != nil {
		t.Fatalf("the key that claimed, alone: %v", err)
	}
	_ = c.Close()
	if who, ok := s.allowed.Load().Who(mine.PublicKey()); !ok || who != "the first kakel" {
		t.Errorf("the key is allowed as %q, %v; want the name Claimed gave", who, ok)
	}
}

// A used claim lets nobody else in.
func TestAUsedClaimLetsNobodyElseIn(t *testing.T) {
	s, _ := claiming(t, "ABCD-EFGH-JKMN")
	first, _ := aKey(t, "")
	c, err := connectClaiming(s, first, "ABCD-EFGH-JKMN")
	if err != nil {
		t.Fatalf("connect with the claim: %v", err)
	}
	_ = c.Close()
	other, _ := aKey(t, "")
	if c, err := connectClaiming(s, other, "ABCD-EFGH-JKMN"); err == nil {
		_ = c.Close()
		t.Fatal("a second key got in with a used claim")
	}
}

// A key with no claim, or a wrong one, is refused, and enough wrong claims spend it.
func TestAWrongClaimIsRefused(t *testing.T) {
	s, kept := claiming(t, "ABCD-EFGH-JKMN")
	mine, _ := aKey(t, "")
	if c, err := connect(t, s, mine); err == nil {
		_ = c.Close()
		t.Fatal("a key with no claim got in")
	}
	for range claimTriesMost {
		if c, err := connectClaiming(s, mine, "WRNG-WRNG-WRNG"); err == nil {
			_ = c.Close()
			t.Fatal("a wrong claim got in")
		}
	}
	if s.Claiming() {
		t.Errorf("the claim still waits after %d wrong tries", claimTriesMost)
	}
	if c, err := connectClaiming(s, mine, "ABCD-EFGH-JKMN"); err == nil {
		_ = c.Close()
		t.Fatal("the right claim got in after it was spent by wrong ones")
	}
	if len(kept()) != 0 {
		t.Error("Claimed was called for a refused key")
	}
}

// A claim Claimed cannot keep lets nobody in, and is spent.
func TestAClaimThatCannotBeKeptIsRefused(t *testing.T) {
	host, err := HostKey(filepath.Join(t.TempDir(), "host_key"))
	if err != nil {
		t.Fatal(err)
	}
	s, err := Listen(Config{
		Addr: "127.0.0.1:0", HostKey: host, Allowed: &Allowed{}, OnError: func(error) {}, Claim: "ABCD-EFGH-JKMN",
		Claimed: func(ssh.PublicKey) (string, error) { return "", errors.New("the disk is full") },
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	mine, _ := aKey(t, "")
	if c, err := connectClaiming(s, mine, "ABCD-EFGH-JKMN"); err == nil {
		_ = c.Close()
		t.Fatal("a claim whose key could not be kept got in")
	}
	if _, ok := s.allowed.Load().Who(mine.PublicKey()); ok {
		t.Error("a key that could not be kept is allowed")
	}
}
