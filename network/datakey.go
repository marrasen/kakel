package network

import (
	"crypto/ecdh"
	"crypto/hkdf"
	"crypto/hpke"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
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

// ErrKeyCheck says a data key does not match the check value in the
// roster: someone other than an admin chose it.
var ErrKeyCheck = errors.New("network: the data key is not the one the roster names")

// keyCheckSize is the length of a data key's check value.
const keyCheckSize = 32

// Check is the key's check value, for the roster's KeyCheck. It is
// derived one way from the key, so it gives nothing of the key away.
func (k DataKey) Check() []byte {
	c, err := hkdf.Key(sha256.New, k[:], nil, "kakel-network-data-key-check-v1", keyCheckSize)
	if err != nil {
		// HKDF fails only for a length it cannot make, and 32 is not one.
		panic(err)
	}
	return c
}

// matches reports whether k is the key a check value names.
func (k DataKey) matches(check []byte) bool {
	return len(check) == keyCheckSize && subtle.ConstantTimeCompare(k.Check(), check) == 1
}

// NewDataKey returns a fresh data key.
func NewDataKey() (DataKey, error) {
	var k DataKey
	if _, err := rand.Read(k[:]); err != nil {
		return k, fmt.Errorf("network: create a data key: %w", err)
	}
	return k, nil
}

// NewEpoch starts a new epoch on n, a roster being edited: the epoch one
// up, a fresh data key, and its check in n. Once n is signed, wrap the
// key with WrapForAll, so the recovery code reads the new epoch too.
// Removing a device does this, so it reads nothing sealed after.
func NewEpoch(n *Roster) (DataKey, error) {
	if n.Epoch >= MaxRevision {
		return DataKey{}, fmt.Errorf("%w: no epoch left", ErrMalformed)
	}
	k, err := NewDataKey()
	if err != nil {
		return k, err
	}
	n.Epoch++
	n.KeyCheck = k.Check()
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

// WrapDataKey wraps key, the data key of r's epoch, for the box key
// whose public half is to, with HPKE: DHKEM(X25519), HKDF-SHA256 and
// ChaCha20-Poly1305. It refuses a key that does not match r's check.
func WrapDataKey(r *Roster, key DataKey, to []byte) ([]byte, error) {
	if !key.matches(r.KeyCheck) {
		return nil, ErrKeyCheck
	}
	pub, err := ecdh.X25519().NewPublicKey(to)
	if err != nil {
		return nil, fmt.Errorf("network: the box key: %w", err)
	}
	pk, err := hpke.NewDHKEMPublicKey(pub)
	if err != nil {
		return nil, fmt.Errorf("network: the box key: %w", err)
	}
	box, err := hpke.Seal(pk, hpke.HKDFSHA256(), hpke.ChaCha20Poly1305(), wrapInfo(r.Network, r.Epoch), key[:])
	if err != nil {
		return nil, fmt.Errorf("network: wrap the data key: %w", err)
	}
	return box, nil
}

// UnwrapDataKey opens what WrapDataKey made for r's epoch, with the box
// key it was made for.
//
// HPKE in base mode does not say who wrapped a key: anyone who knows a
// box key's public half, a relay too, can wrap a key of their own for
// it. So the key is taken only when it matches r's KeyCheck, which an
// admin signed. For an older epoch, pass a roster version of that
// epoch.
func UnwrapDataKey(r *Roster, wrapped []byte, box *ecdh.PrivateKey) (DataKey, error) {
	return unwrap(r.Network, r.Epoch, r.KeyCheck, wrapped, box)
}

func unwrap(network string, epoch uint64, check, wrapped []byte, box *ecdh.PrivateKey) (DataKey, error) {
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
	if !k.matches(check) {
		return DataKey{}, ErrKeyCheck
	}
	return k, nil
}

// Wrapped is an epoch's data key wrapped for everyone who reads it:
// each device, by ID, and the recovery code.
type Wrapped struct {
	Devices  map[string][]byte
	Recovery []byte
}

// WrapForAll wraps key, the data key of r's epoch, for the box key of
// every device that reads the data (ReadsData) and for the recovery box
// key. Rotate an epoch with it, not
// with WrapDataKey one device at a time: a key not wrapped for the
// recovery box key is one the recovery code cannot read.
func WrapForAll(r *Roster, key DataKey) (Wrapped, error) {
	w := Wrapped{Devices: map[string][]byte{}}
	for _, d := range r.Devices {
		if !ReadsData(d) {
			continue
		}
		box, err := WrapDataKey(r, key, d.BoxKey)
		if err != nil {
			return Wrapped{}, err
		}
		w.Devices[d.ID] = box
	}
	box, err := WrapDataKey(r, key, r.RecoveryBoxKey)
	if err != nil {
		return Wrapped{}, err
	}
	w.Recovery = box
	return w, nil
}
