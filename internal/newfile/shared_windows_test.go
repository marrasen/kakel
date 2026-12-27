package newfile

import (
	"io"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// A file kakel is reading is replaced at the first try all the same, and
// the read goes on to the end of the file it began, whole. It used to be
// refused for as long as any read of it was open, and readers one after
// another could refuse it for longer than Again tries (#619).
func TestAFileBeingReadIsReplacedAtOnce(t *testing.T) {
	was := Tries
	t.Cleanup(func() { Tries = was })
	Tries = []time.Duration{0}
	path := filepath.Join(t.TempDir(), "notes.json")
	if err := Replace(path, []byte("the old notes"), 0o600); err != nil {
		t.Fatal(err)
	}
	f, err := openShared(path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	first := make([]byte, 4)
	if _, err := io.ReadFull(f, first); err != nil {
		t.Fatal(err)
	}
	if err := Replace(path, []byte("the new notes"), 0o600); err != nil {
		t.Fatalf("replacing a file being read: %v", err)
	}
	rest, err := io.ReadAll(f)
	if err != nil || string(first)+string(rest) != "the old notes" {
		t.Errorf("the read begun before reads %q, %v", string(first)+string(rest), err)
	}
	if b, err := ReadShared(path); err != nil || string(b) != "the new notes" {
		t.Errorf("a read after reads %q, %v", b, err)
	}
	if left, _ := filepath.Glob(filepath.Join(filepath.Dir(path), ".*")); len(left) != 0 {
		t.Errorf("left beside it: %v", left)
	}
	if _, err := os.Stat(path); err != nil {
		t.Error(err)
	}
}
