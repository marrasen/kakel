package serve

import (
	"crypto/ed25519"
	"crypto/hkdf"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"fmt"
	"net"
	"time"

	"golang.org/x/crypto/ssh"
)

// LinkSecret is what a one-time link to a share carries: the seed its
// key is made from, and the start of the hash of the served window's
// host key, which the one who opens the link checks the window by.
// Whoever has it may sign in once, while the link lasts.
//
// It is made the way guest/secret.go makes a link's secret, so a link
// reads the same whichever protocol carries it.
type LinkSecret struct {
	seed [linkSeedLen]byte
	host [linkHashLen]byte
}

const (
	linkSeedLen = 16
	linkHashLen = 16
)

// LinkFor is how long a link lasts when nobody says: as long as a link
// to a shared window does today.
const LinkFor = 15 * time.Minute

// linkText is how a LinkSecret is written: with no padding, and only one
// way to write each.
var linkText = base64.RawURLEncoding.Strict()

// String is the secret as a link carries it: 43 characters a URL's
// fragment holds as they are.
func (s LinkSecret) String() string {
	return linkText.EncodeToString(append(s.seed[:], s.host[:]...))
}

// ParseLinkSecret reads what String wrote.
func ParseLinkSecret(text string) (LinkSecret, error) {
	const n = linkSeedLen + linkHashLen
	raw, err := linkText.DecodeString(text)
	if err != nil || len(raw) != n || len(text) != linkText.EncodedLen(n) {
		return LinkSecret{}, errors.New("the link is not whole: it was cut short, or has something added")
	}
	var s LinkSecret
	copy(s.seed[:], raw)
	copy(s.host[:], raw[linkSeedLen:])
	return s, nil
}

// Key is the key the link signs in with. Anyone with the link can make
// it, so it is good for one sign-in and nothing after.
func (s LinkSecret) Key() (ssh.Signer, error) {
	seed, err := hkdf.Key(sha256.New, s.seed[:], nil, "kakel serve link key v1", ed25519.SeedSize)
	if err != nil {
		return nil, fmt.Errorf("serve: make the link's key: %w", err)
	}
	return ssh.NewSignerFromKey(ed25519.NewKeyFromSeed(seed))
}

// MadeBy reports whether key is the host key the link was made by.
func (s LinkSecret) MadeBy(key ssh.PublicKey) bool {
	if key == nil {
		return false
	}
	sum := sha256.Sum256(key.Marshal())
	return subtle.ConstantTimeCompare(sum[:linkHashLen], s.host[:]) == 1
}

// HostKeyCallback checks that the window answering is the one that made
// the link, and nothing else: no known_hosts file is asked, so it works
// as well in a browser as in kakel. A relay in between cannot stand in
// for the window, as it does not hold its host key.
func (s LinkSecret) HostKeyCallback() ssh.HostKeyCallback {
	return func(_ string, _ net.Addr, key ssh.PublicKey) error {
		if !s.MadeBy(key) {
			return errors.New("serve: this is not the kakel that made the link")
		}
		return nil
	}
}

// newLinkSecret makes a secret for a window with host key host.
func newLinkSecret(host ssh.PublicKey) (LinkSecret, error) {
	var s LinkSecret
	if _, err := rand.Read(s.seed[:]); err != nil {
		return LinkSecret{}, fmt.Errorf("serve: make the link's secret: %w", err)
	}
	sum := sha256.Sum256(host.Marshal())
	copy(s.host[:], sum[:])
	return s, nil
}
