package secrets

import (
	"bytes"
	"encoding/hex"
	"errors"
	"testing"
)

// TestUnsealOpensWhatTheOldCodeSealed pins the vault's sealing format.
// The box was sealed by this file's seal as it was before it moved to
// internal/sealbox (XChaCha20-Poly1305, a 24-byte nonce), with the key
// 0..31 and the nonce 0xa0..0xb7.
func TestUnsealOpensWhatTheOldCodeSealed(t *testing.T) {
	key := make([]byte, keyLen)
	for i := range key {
		key[i] = byte(i)
	}
	nonce := make([]byte, 24)
	for i := range nonce {
		nonce[i] = byte(0xa0 + i)
	}
	box, err := hex.DecodeString("3ece7978d42fc1d8124d17d20a12cda156cfbd168868abaa3f6ca99786d08d41" +
		"bef5ce0d7c6414b9cb9f0b24a916d273d8212f253bd7a729eb6cbbe614c4046fba")
	if err != nil {
		t.Fatal(err)
	}
	plain, err := unseal(key, nonce, box, []byte(signedPrefix+"vault"))
	if err != nil || !bytes.Equal(plain, []byte(`{"secrets":[{"name":"nas","password":"hunter2"}]}`)) {
		t.Fatalf("the old box: %q %v", plain, err)
	}
	if _, err := unseal(key, nonce, box, []byte("other")); !errors.Is(err, ErrWrongKey) {
		t.Fatalf("other extra data: %v", err)
	}
}
