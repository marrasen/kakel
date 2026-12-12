package sealbox

import (
	"bytes"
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
