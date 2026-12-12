package keyseal

import (
	"bytes"
	"errors"
	"io/fs"
	"path/filepath"
	"testing"
)

// A plain file keeps the secret, says so, and is gone after Remove.
func TestAPlainFileKeepsTheSecret(t *testing.T) {
	was := Off
	Off = true
	t.Cleanup(func() { Off = was })
	path := filepath.Join(t.TempDir(), "keys")
	how, err := Write(path, "test-id", []byte("the secret"))
	if err != nil || how != Plain {
		t.Fatalf("Write = %v, %v", how, err)
	}
	if _, err := Write(path, "test-id", []byte("another")); !errors.Is(err, fs.ErrExist) {
		t.Fatalf("a second Write over it = %v, want fs.ErrExist", err)
	}
	got, how, err := Read(path, "test-id")
	if err != nil || how != Plain || !bytes.Equal(got, []byte("the secret")) {
		t.Fatalf("Read = %q, %v, %v", got, how, err)
	}
	if err := Remove(path, "test-id"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := Read(path, "test-id"); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("Read after Remove = %v", err)
	}
	if Plain.Words() == "" || DPAPI.Words() == Keyring.Words() {
		t.Fatal("each way says itself")
	}
}
