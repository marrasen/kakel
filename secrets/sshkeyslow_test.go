//go:build !windows

package secrets

import (
	"errors"
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

// A passphrase naming a pipe, which nobody writes to, doesn't stall the
// settling: only a regular file is read, and the pipe stays a passphrase.
func TestAKeyFileThatIsAPipeDoesntStallTheSettling(t *testing.T) {
	dir := t.TempDir()
	at := filepath.Join(dir, "id_on_nfs")
	if err := syscall.Mkfifo(at, 0o600); err != nil {
		t.Skipf("no fifo here: %v", err)
	}
	t.Cleanup(func() {
		// Lets a stuck open go, so the test ends.
		if f, err := os.OpenFile(at, os.O_WRONLY|syscall.O_NONBLOCK, 0); err == nil {
			_ = f.Close()
		}
	})
	v, _, _ := aVault(t)
	if _, err := v.Put(Item{Name: "id_on_nfs", Kind: Passphrase, File: at}, "p"); err != nil {
		t.Fatal(err)
	}
	type res struct {
		out []NotAdopted
	}
	done := make(chan res, 1)
	go func() {
		_, out, _ := v.AdoptKeyFiles(nil)
		done <- res{out}
	}()
	select {
	case r := <-done:
		if len(r.out) != 1 || !errors.Is(r.out[0].Why, ErrNotAKeyFile) {
			t.Errorf("it says %+v", r.out)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("AdoptKeyFiles is still reading a key file that doesn't answer, after 5s")
	}
}

// A key file on a disk that doesn't answer is left after KeyFileWait, said so,
// and the rest are still read, all within AdoptsWait.
func TestAKeyFileThatDoesntAnswerIsLeftInTime(t *testing.T) {
	v, _, _ := aVault(t)
	hang := make(chan struct{})
	t.Cleanup(func() { close(hang) })
	was, wait, all := readKey, KeyFileWait, AdoptsWait
	t.Cleanup(func() { readKey, KeyFileWait, AdoptsWait = was, wait, all })
	KeyFileWait, AdoptsWait = 100*time.Millisecond, time.Second
	readKey = func(path string) ([]byte, error) {
		if filepath.Base(path) == "id_hangs" {
			<-hang
		}
		return was(path)
	}
	dir := t.TempDir()
	for _, name := range []string{"id_hangs", "id_gone"} {
		if _, err := v.Put(Item{Name: name, Kind: Passphrase, File: filepath.Join(dir, name)}, "p"); err != nil {
			t.Fatal(err)
		}
	}
	start := time.Now()
	_, out, err := v.AdoptKeyFiles(nil)
	if took := time.Since(start); took > time.Second {
		t.Errorf("it took %v", took)
	}
	if err != nil || len(out) != 2 {
		t.Fatalf("%+v, %v", out, err)
	}
	slow, gone := 0, 0
	for _, o := range out {
		switch {
		case errors.Is(o.Why, ErrKeyFileSlow):
			slow++
		case errors.Is(o.Why, os.ErrNotExist):
			gone++
		}
	}
	if slow != 1 || gone != 1 {
		t.Errorf("%+v", out)
	}
}
