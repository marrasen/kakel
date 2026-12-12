package network

import (
	"crypto/ecdh"
	"crypto/hpke"
	"crypto/rand"
	"encoding/binary"
	"errors"
	"fmt"
	"slices"
)

// DataKey is the key records are sealed with. There is one per epoch: a
// new epoch, with a new key, starts when a device is removed.
type DataKey [32]byte

// Keyring holds the data keys a kakel can open, by epoch.
type Keyring map[uint64]DataKey

// ErrNoKey says a box did not open with the key offered, or no key for
// its epoch is held.
var ErrNoKey = errors.New("network: no key held opens it")

// NewDataKey returns a fresh data key.
func NewDataKey() (DataKey, error) {
	var k DataKey
	if _, err := rand.Read(k[:]); err != nil {
		return k, fmt.Errorf("network: create a data key: %w", err)
	}
	return k, nil
}

// NewBoxKey returns a fresh X25519 key to receive data keys with. Its
// public half, PublicKey().Bytes(), goes in the roster.
func NewBoxKey() (*ecdh.PrivateKey, error) {
	k, err := ecdh.X25519().GenerateKey(rand.Reader)
	if err != nil {
		return nil, fmt.Errorf("network: create a box key: %w", err)
	}
	return k, nil
}

// wrapInfo binds a wrapped key to its network and epoch, so it cannot
// be handed over as another epoch's key.
func wrapInfo(network string, epoch uint64) []byte {
	return slices.Concat([]byte("kakel-network-data-key-v1\x00"), []byte(network),
		[]byte{0}, binary.BigEndian.AppendUint64(nil, epoch))
}

// WrapDataKey wraps key for the box key whose public half is to, with
// HPKE: DHKEM(X25519), HKDF-SHA256 and ChaCha20-Poly1305.
func WrapDataKey(network string, epoch uint64, key DataKey, to []byte) ([]byte, error) {
	pub, err := ecdh.X25519().NewPublicKey(to)
	if err != nil {
		return nil, fmt.Errorf("network: the box key: %w", err)
	}
	pk, err := hpke.NewDHKEMPublicKey(pub)
	if err != nil {
		return nil, fmt.Errorf("network: the box key: %w", err)
	}
	box, err := hpke.Seal(pk, hpke.HKDFSHA256(), hpke.ChaCha20Poly1305(), wrapInfo(network, epoch), key[:])
	if err != nil {
		return nil, fmt.Errorf("network: wrap the data key: %w", err)
	}
	return box, nil
}

// UnwrapDataKey opens what WrapDataKey made, with the box key it was
// made for.
func UnwrapDataKey(network string, epoch uint64, wrapped []byte, box *ecdh.PrivateKey) (DataKey, error) {
	var k DataKey
	sk, err := hpke.NewDHKEMPrivateKey(box)
	if err != nil {
		return k, fmt.Errorf("network: the box key: %w", err)
	}
	plain, err := hpke.Open(sk, hpke.HKDFSHA256(), hpke.ChaCha20Poly1305(), wrapInfo(network, epoch), wrapped)
	if err != nil || len(plain) != len(k) {
		return k, ErrNoKey
	}
	copy(k[:], plain)
	return k, nil
}
