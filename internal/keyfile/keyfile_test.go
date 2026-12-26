//go:build !windows

package keyfile

import (
	"errors"
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

// A pipe where the key file is, or where its .pub is, is never read: Public
// says it doesn't know, at once.
func TestAPipeIsNeverRead(t *testing.T) {
	dir := t.TempDir()
	at := filepath.Join(dir, "id_pipe")
	for _, p := range []string{at, at + ".pub"} {
		if err := syscall.Mkfifo(p, 0o600); err != nil {
			t.Skipf("no fifo here: %v", err)
		}
	}
	start := time.Now()
	if pk := Public(at); pk != nil {
		t.Fatalf("a pipe gave %v", pk)
	}
	if took := time.Since(start); took > time.Second {
		t.Fatalf("took %v", took)
	}
	if _, err := Read(at, time.Second); !errors.Is(err, ErrNotRegular) {
		t.Fatalf("read a pipe: %v", err)
	}
}

// A file over Most is too large.
func TestAFileTooLargeIsSaidSo(t *testing.T) {
	at := filepath.Join(t.TempDir(), "big")
	if err := os.WriteFile(at, make([]byte, Most+1), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Read(at, time.Second); !errors.Is(err, ErrTooLarge) {
		t.Fatalf("got %v", err)
	}
}
