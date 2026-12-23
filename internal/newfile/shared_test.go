package newfile

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"
)

// errBusy is what Windows says of a file another process has open.
var errBusy = errors.New("the process cannot access the file because it is being used by another process")

// failing makes the first n calls of a file's read and rename fail as
// Windows does while another process has it open, and quickens the tries.
func failing(t *testing.T, n int) {
	t.Helper()
	wasRead, wasRename, wasTries := readFile, rename, Tries
	t.Cleanup(func() { readFile, rename, Tries = wasRead, wasRename, wasTries })
	Tries = []time.Duration{0, time.Millisecond, time.Millisecond, time.Millisecond}
	var mu sync.Mutex
	reads, renames := 0, 0
	readFile = func(path string) ([]byte, error) {
		mu.Lock()
		reads++
		r := reads
		mu.Unlock()
		if r <= n {
			return nil, errBusy
		}
		return wasRead(path)
	}
	rename = func(from, to string) error {
		mu.Lock()
		renames++
		r := renames
		mu.Unlock()
		if r <= n {
			return errBusy
		}
		return wasRename(from, to)
	}
}

func TestAFileHeldOpenForAMomentIsReadAndReplacedAfter(t *testing.T) {
	failing(t, 2)
	path := filepath.Join(t.TempDir(), "notes.json")
	if err := Replace(path, []byte("one"), 0o600); err != nil {
		t.Fatalf("a replace refused twice for the moment: %v", err)
	}
	b, err := ReadShared(path)
	if err != nil || string(b) != "one" {
		t.Fatalf("a read refused twice for the moment: %q, %v", b, err)
	}
}

func TestAFileHeldOpenForLongerIsAnError(t *testing.T) {
	failing(t, 100)
	path := filepath.Join(t.TempDir(), "notes.json")
	err := Replace(path, []byte("one"), 0o600)
	if !errors.Is(err, errBusy) {
		t.Errorf("a replace refused every time: %v", err)
	}
	if left, _ := filepath.Glob(filepath.Join(filepath.Dir(path), "*")); len(left) != 0 {
		t.Errorf("a replace that failed left %v", left)
	}
	if _, err := ReadShared(path); !errors.Is(err, errBusy) {
		t.Errorf("a read refused every time: %v", err)
	}
}

func TestAFileThatIsntThereIsSaidAtOnce(t *testing.T) {
	failing(t, 0)
	Tries = []time.Duration{0, time.Hour}
	if _, err := ReadShared(filepath.Join(t.TempDir(), "none")); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("a file that isn't there: %v", err)
	}
}

// Writers of one file that take turns, as those of each of kakel's files do
// under its lock, a reader at the same time, which waits for nobody, and the
// file held open elsewhere for moments, as a virus scanner holds it: on
// Windows the refusals pass, and each read is one whole file or another.
func TestAFileReadAndReplacedAtOnceIsAlwaysWhole(t *testing.T) {
	path := filepath.Join(t.TempDir(), "notes.json")
	if err := Replace(path, []byte("0000"), 0o600); err != nil {
		t.Fatal(err)
	}
	stop := make(chan struct{})
	var holder, wg sync.WaitGroup
	var turn sync.Mutex
	holder.Go(func() {
		for {
			select {
			case <-stop:
				return
			default:
			}
			if f, err := os.Open(path); err == nil {
				time.Sleep(time.Millisecond)
				_ = f.Close()
			}
			time.Sleep(10 * time.Millisecond)
		}
	})
	for i := range 4 {
		wg.Go(func() {
			for j := range 25 {
				body := []byte{byte('a' + i), byte('a' + j%26), byte('a' + i), byte('a' + j%26)}
				turn.Lock()
				err := Replace(path, body, 0o600)
				turn.Unlock()
				if err != nil {
					t.Errorf("writer %d: %v", i, err)
					return
				}
			}
		})
	}
	wg.Go(func() {
		for range 100 {
			b, err := ReadShared(path)
			if err != nil {
				t.Errorf("the reader: %v", err)
				return
			}
			if len(b) != 4 || b[0] != b[2] || b[1] != b[3] {
				t.Errorf("read half a file: %q", b)
				return
			}
			time.Sleep(5 * time.Millisecond)
		}
	})
	wg.Wait()
	close(stop)
	holder.Wait()
}
