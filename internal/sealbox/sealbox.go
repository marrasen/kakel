// Package sealbox seals bytes with a 32-byte key, using
// XChaCha20-Poly1305 and a random nonce.
//
// The secrets vault and the network's shared config both seal this way,
// so the scheme lives here once. The nonce is 24 bytes, large enough to
// pick at random for every seal without counting.
package sealbox

import (
	"crypto/rand"
	"errors"
	"fmt"

	"golang.org/x/crypto/chacha20poly1305"
)

// KeySize is the length of a key.
const KeySize = chacha20poly1305.KeySize

// ErrOpen says the box did not open: a wrong key, wrong extra data, or
// bytes that were changed.
var ErrOpen = errors.New("sealbox: the box did not open")

// Seal encrypts plain with key, returning the nonce and the ciphertext.
// extra is authenticated and not encrypted: Open must be handed the same
// bytes.
func Seal(key, plain, extra []byte) (nonce, box []byte, err error) {
	aead, err := chacha20poly1305.NewX(key)
	if err != nil {
		return nil, nil, fmt.Errorf("set up the cipher: %w", err)
	}
	nonce = make([]byte, aead.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return nil, nil, fmt.Errorf("create a nonce: %w", err)
	}
	return nonce, aead.Seal(nil, nonce, plain, extra), nil
}

// Open decrypts what Seal wrote. It returns ErrOpen when the key, the
// extra data or the box is not what Seal had.
func Open(key, nonce, box, extra []byte) ([]byte, error) {
	aead, err := chacha20poly1305.NewX(key)
	if err != nil {
		return nil, fmt.Errorf("set up the cipher: %w", err)
	}
	if len(nonce) != aead.NonceSize() {
		return nil, fmt.Errorf("the nonce is %d bytes and should be %d",
			len(nonce), aead.NonceSize())
	}
	plain, err := aead.Open(nil, nonce, box, extra)
	if err != nil {
		return nil, ErrOpen
	}
	return plain, nil
}
