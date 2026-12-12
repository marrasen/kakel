package network

import (
	"crypto/ecdh"
	"crypto/ed25519"
	"crypto/hkdf"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base32"
	"errors"
	"fmt"
	"strings"
)

// The recovery code is 18 random bytes (144 bits) and 2 check bytes,
// written as 32 base32 letters in groups of four.
const (
	recoveryRandom = 18
	recoveryCheck  = 2
)

var recoveryEncoding = base32.StdEncoding.WithPadding(base32.NoPadding)

// ErrBadCode says a recovery code was mistyped.
var ErrBadCode = errors.New("network: that is not a recovery code; check it for typing mistakes")

// RecoveryCode is the code written on paper when a network is made. It
// derives one more admin key and one more box key, so a fresh kakel can
// take the network back and read its config. It is replaced after use.
type RecoveryCode struct {
	secret [recoveryRandom]byte
}

// NewRecoveryCode returns a fresh code.
func NewRecoveryCode() (RecoveryCode, error) {
	var c RecoveryCode
	if _, err := rand.Read(c.secret[:]); err != nil {
		return c, fmt.Errorf("network: create a recovery code: %w", err)
	}
	return c, nil
}

// ParseRecoveryCode reads a code as String writes it. Case, spaces and
// dashes do not matter.
func ParseRecoveryCode(s string) (RecoveryCode, error) {
	var c RecoveryCode
	s = strings.Map(func(r rune) rune {
		switch r {
		case ' ', '-', '\t', '\n', '\r':
			return -1
		}
		return r
	}, strings.ToUpper(s))
	raw, err := recoveryEncoding.DecodeString(s)
	if err != nil || len(raw) != recoveryRandom+recoveryCheck {
		return c, ErrBadCode
	}
	copy(c.secret[:], raw)
	want := c.check()
	if subtle.ConstantTimeCompare(want, raw[recoveryRandom:]) != 1 {
		return c, ErrBadCode
	}
	return c, nil
}

func (c RecoveryCode) check() []byte {
	sum := sha256.Sum256(c.secret[:])
	return sum[:recoveryCheck]
}

// String writes the code as eight groups of four letters.
func (c RecoveryCode) String() string {
	s := recoveryEncoding.EncodeToString(append(c.secret[:], c.check()...))
	var b strings.Builder
	for i := 0; i < len(s); i += 4 {
		if i > 0 {
			b.WriteByte('-')
		}
		b.WriteString(s[i:min(i+4, len(s))])
	}
	return b.String()
}

func (c RecoveryCode) derive(info string) []byte {
	k, err := hkdf.Key(sha256.New, c.secret[:], nil, info, 32)
	if err != nil {
		// HKDF fails only for a length it cannot make, and 32 is not one.
		panic(err)
	}
	return k
}

// AdminKey is the admin signing key the code stands for. Its public
// half is the roster's RecoveryKey.
func (c RecoveryCode) AdminKey() ed25519.PrivateKey {
	return ed25519.NewKeyFromSeed(c.derive("kakel network recovery admin key v1"))
}

// BoxKey is the box key the code stands for. Its public half is the
// roster's RecoveryBoxKey, and the data key is wrapped for it.
func (c RecoveryCode) BoxKey() *ecdh.PrivateKey {
	k, err := ecdh.X25519().NewPrivateKey(c.derive("kakel network recovery box key v1"))
	if err != nil {
		// Any 32 bytes are an X25519 key.
		panic(err)
	}
	return k
}

// Vouch signs r's hash with the code's admin key. The kakel that makes
// the code calls it for the first version naming that key as its
// RecoveryKey, and keeps the vouch beside the roster (Store.PutVouch),
// so Recover can start from it.
func (c RecoveryCode) Vouch(r *Roster) ([]byte, error) {
	if len(r.hash) == 0 {
		return nil, errors.New("network: vouch for a roster that is signed")
	}
	return sign(c.AdminKey(), domainVouch, r.Network, r.hash)
}

// CheckVouch reports whether vouch is the recovery code's signature over
// r's hash, made with r's recovery key: what RecoveryCode.Vouch makes.
// It needs only the public roster, so a relay can refuse a vouch that is
// rubbish before it keeps it.
func CheckVouch(r *Roster, vouch []byte) error {
	if r == nil || len(r.hash) == 0 {
		return ErrUntrusted
	}
	return verify(r.RecoveryKey, domainVouch, r.Network, r.hash, vouch)
}
