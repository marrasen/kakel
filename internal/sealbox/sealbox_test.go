package sealbox

import (
	"bytes"
	"encoding/hex"
	"errors"
	"testing"
)

func TestABoxOpensOnlyWithItsKeyAndExtra(t *testing.T) {
	key := bytes.Repeat([]byte{7}, KeySize)
	nonce, box, err := Seal(key, []byte("hello"), []byte("where"))
	if err != nil {
		t.Fatal(err)
	}
	plain, err := Open(key, nonce, box, []byte("where"))
	if err != nil || string(plain) != "hello" {
		t.Fatalf("open: %q %v", plain, err)
	}
	other := bytes.Repeat([]byte{8}, KeySize)
	if _, err := Open(other, nonce, box, []byte("where")); !errors.Is(err, ErrOpen) {
		t.Errorf("another key: %v", err)
	}
	if _, err := Open(key, nonce, box, []byte("elsewhere")); !errors.Is(err, ErrOpen) {
		t.Errorf("other extra data: %v", err)
	}
	if _, err := Open(key, nonce[:5], box, []byte("where")); err == nil || errors.Is(err, ErrOpen) {
		t.Errorf("a short nonce: %v", err)
	}
	n2, _, _ := Seal(key, []byte("hello"), nil)
	if bytes.Equal(n2, nonce) {
		t.Error("two seals shared a nonce")
	}
}

// sealedByOldCode was sealed by secrets/seal.go as it was before this
// package: XChaCha20-Poly1305 from golang.org/x/crypto, a 24-byte nonce,
// the box with its tag after it. The key is the bytes 0 to 31 and the
// nonce 0xa0 to 0xb7. Vaults on disk are sealed that way, so this pins
// the format: if it stops opening, those vaults stop opening too.
const sealedByOldCode = "3ece7978d42fc1d8124d17d20a12cda156cfbd168868abaa3f6ca99786d08d41bef5ce0d7c6414b9cb9f0b24a916d273d8212f253bd7a729eb6cbbe614c4046fba"

// oldSealVector is the fixed vector above, and what it opens to.
func oldSealVector() (key, nonce, box, extra, plain []byte) {
	key = make([]byte, KeySize)
	for i := range key {
		key[i] = byte(i)
	}
	nonce = make([]byte, 24)
	for i := range nonce {
		nonce[i] = byte(0xa0 + i)
	}
	box, _ = hex.DecodeString(sealedByOldCode)
	return key, nonce, box, []byte("gridterm-secrets-v1\x00vault"),
		[]byte(`{"secrets":[{"name":"nas","password":"hunter2"}]}`)
}

func TestABoxSealedByTheOldVaultCodeOpens(t *testing.T) {
	key, nonce, box, extra, want := oldSealVector()
	plain, err := Open(key, nonce, box, extra)
	if err != nil || !bytes.Equal(plain, want) {
		t.Fatalf("the old vault's box: %q %v", plain, err)
	}
}
