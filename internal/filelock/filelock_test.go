package filelock

import (
	"os"
	"path/filepath"
	"testing"
)

// One open of a file holds the lock at a time, and the others read and write
// it all the same. Closing the file lets go of it.
func TestOneAtATime(t *testing.T) {
	path := filepath.Join(t.TempDir(), "lock")
	open := func() *os.File {
		f, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE, 0o600)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = f.Close() })
		return f
	}
	try := func(f *os.File, want bool) {
		t.Helper()
		if got, err := Try(f); err != nil || got != want {
			t.Fatalf("took it: %v, %v, want %v", got, err, want)
		}
	}
	a, b := open(), open()
	try(a, true)
	try(b, false)
	if _, err := b.WriteAt([]byte("said"), 0); err != nil {
		t.Fatal(err)
	}
	if got, err := os.ReadFile(path); err != nil || string(got) != "said" {
		t.Fatalf("read %q, %v", got, err)
	}
	if err := Unlock(a); err != nil {
		t.Fatal(err)
	}
	try(b, true)
	try(a, false)
	if err := b.Close(); err != nil {
		t.Fatal(err)
	}
	try(a, true)
}
