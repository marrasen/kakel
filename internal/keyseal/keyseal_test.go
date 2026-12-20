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

// A secret put in place of another is whole or not there: when the disk is full
// the old one stays, and opens.
func TestReplaceKeepsTheOldOneOnAFullDisk(t *testing.T) {
	was := Off
	Off = true
	t.Cleanup(func() { Off = was })
	path := filepath.Join(t.TempDir(), "keys")
	holds := func(want string) {
		t.Helper()
		if got, _, err := Read(path, "test-id"); err != nil || string(got) != want {
			t.Errorf("it holds %q, not %q: %v", got, want, err)
		}
	}
	for _, s := range []string{"the first", "the second"} {
		if _, err := Replace(path, "test-id", []byte(s)); err != nil {
			t.Fatal(err)
		}
		holds(s)
	}
	full := replaceFile
	t.Cleanup(func() { replaceFile = full })
	replaceFile = func(string, []byte, fs.FileMode) error { return errors.New("no space left on device") }
	if _, err := Replace(path, "test-id", []byte("the third")); err == nil {
		t.Error("with the disk full it says that it is written")
	}
	holds("the second")
}
