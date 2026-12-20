package network

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"slices"
)

// idLen is the length in bytes of a network, device or record ID. They
// are written as hex, so an ID is twice this many characters.
const idLen = 16

// maxSigned caps any signed document read from outside, so a relay
// cannot hand a kakel something huge to parse.
const maxSigned = 1 << 20

// ErrMalformed says a document is not shaped as it should be.
var ErrMalformed = errors.New("network: the document is malformed")

// ErrForged says a signature does not hold.
var ErrForged = errors.New("network: the signature does not match")

// NewID returns a random ID for a network, device or record.
func NewID() string {
	b := make([]byte, idLen)
	if _, err := rand.Read(b); err != nil {
		// crypto/rand does not fail on any system Go supports.
		panic(fmt.Sprintf("network: no random numbers: %v", err))
	}
	return hex.EncodeToString(b)
}

// ValidID reports whether s is shaped as NewID makes IDs: lower-case
// hex of the right length. IDs name files in a Store, so nothing else
// is let through.
func ValidID(s string) bool {
	if len(s) != 2*idLen {
		return false
	}
	for _, c := range []byte(s) {
		if (c < '0' || c > '9') && (c < 'a' || c > 'f') {
			return false
		}
	}
	return true
}

// Domains keep a signature made for one kind of document from standing
// for another.
const (
	domainRoster = "kakel-network-roster-v1"
	domainRecord = "kakel-network-record-v1"
	domainSealed = "kakel-network-sealed-record-v1"
	domainHead   = "kakel-network-head-v1"
	domainEnrol  = "kakel-network-enrol-v1"
	domainVouch  = "kakel-network-recovery-vouch-v1"
	// domainHubConsent is signed by a hub's certificate key (HubYes).
	domainHubConsent = "kakel-network-hub-consent-v1"
	// domainVaultKey is signed by a device key over its computer's vault key.
	domainVaultKey = "kakel-network-vault-key-v1"
)

// message is what is signed: the domain, the network and the data.
func message(domain, network string, data []byte) []byte {
	return slices.Concat([]byte(domain), []byte{0}, []byte(network), []byte{0}, data)
}

// sign signs data for a domain and network.
func sign(key ed25519.PrivateKey, domain, network string, data []byte) ([]byte, error) {
	if len(key) != ed25519.PrivateKeySize {
		return nil, errors.New("network: the signing key is not an ed25519 key")
	}
	return ed25519.Sign(key, message(domain, network, data)), nil
}

// verify checks a signature made by sign.
func verify(pub ed25519.PublicKey, domain, network string, data, sig []byte) error {
	if len(pub) != ed25519.PublicKeySize || len(sig) != ed25519.SignatureSize {
		return ErrForged
	}
	if !ed25519.Verify(pub, message(domain, network, data), sig) {
		return ErrForged
	}
	return nil
}
