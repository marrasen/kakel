package serve

import (
	"crypto/subtle"
	"errors"
	"fmt"
	"net"

	"golang.org/x/crypto/ssh"
)

// claimTriesMost is how many wrong claims spend the one-time claim, from any callers.
const claimTriesMost = 20

// ErrClaimSpent is what a caller hears for a one-time claim already used, or spent by wrong tries.
var ErrClaimSpent = errors.New("serve: the one-time code has been used")

// spendClaim lets key in as the owner where claim is the one-time claim, and spends it: Config.Claimed keeps the key
// and names it, and the key may connect from then on. It returns that name.
func (s *Server) spendClaim(key ssh.PublicKey, claim string) (string, error) {
	wasted := false
	s.mu.Lock()
	want := s.claim
	right := want != "" && subtle.ConstantTimeCompare([]byte(claim), []byte(want)) == 1
	switch {
	case right:
		s.claim = ""
	case want != "":
		s.claimTries++
		if s.claimTries >= claimTriesMost {
			s.claim = ""
			wasted = true
		}
	}
	s.mu.Unlock()
	if wasted && s.cfg.ClaimWasted != nil {
		s.cfg.ClaimWasted()
	}
	switch {
	case want == "":
		return "", ErrClaimSpent
	case !right:
		return "", errors.New("serve: that is not the one-time code")
	case s.cfg.Claimed == nil:
		return "", errors.New("serve: nothing keeps the key of a kakel that claims this one")
	}
	name, err := s.cfg.Claimed(key)
	if err != nil {
		return "", fmt.Errorf("serve: keeping the key that claimed this kakel: %w", err)
	}
	s.allowed.Store(s.allowed.Load().Plus(&Allowed{keys: []ssh.PublicKey{key}, names: []string{name}}))
	return name, nil
}

// Claiming reports whether the one-time claim waits to be used.
func (s *Server) Claiming() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.claim != ""
}

// portConn is a connection to the server's own port, where the one-time claim lets nobody in.
type portConn struct{ net.Conn }
