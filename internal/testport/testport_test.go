package testport

import (
	"net"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/marrasen/kakel/internal/filelock"
)

// The ports given are below the system's own range, free, and never the
// same twice.
func TestPortsAreFreeOutsideTheSystemsRange(t *testing.T) {
	seen := map[int]bool{}
	for range 50 {
		p := Both(t)
		if p < low || p >= ephemeralLow() || services[p] {
			t.Fatalf("port %d is outside %d to %d", p, low, ephemeralLow()-1)
		}
		if seen[p] {
			t.Fatalf("port %d was given twice", p)
		}
		seen[p] = true
		c, err := net.ListenPacket("udp", Local(p))
		if err != nil {
			t.Fatal(err)
		}
		_ = c.Close()
		l, err := net.Listen("tcp", Local(p))
		if err != nil {
			t.Fatal(err)
		}
		_ = l.Close()
	}
}

// A port another program has is never given.
func TestATakenPortIsntGiven(t *testing.T) {
	for range 20 {
		p := UDP(t)
		c, err := net.ListenPacket("udp", Local(p))
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = c.Close() })
		mu.Lock()
		delete(given, p)
		mu.Unlock()
		if free(p, []string{"udp"}) {
			t.Fatalf("port %d is held, and counts as free", p)
		}
	}
}

// inDir has the locks kept in a folder of the test's own for the rest of
// it, cleared anew as the first port is picked.
func inDir(t *testing.T) string {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "locks")
	mu.Lock()
	wasDir, wasCleared := lockDir, cleared
	lockDir, cleared = dir, false
	mu.Unlock()
	t.Cleanup(func() {
		mu.Lock()
		defer mu.Unlock()
		lockDir, cleared = wasDir, wasCleared
		// Let go of the files held in dir, or Windows can't remove it.
		kept := held[:0]
		for _, f := range held {
			if strings.HasPrefix(f.Name(), dir) {
				_ = f.Close()
				continue
			}
			kept = append(kept, f)
		}
		held = kept
	})
	return dir
}

// The files of ports nobody holds are cleared away as the first port is
// picked; one another holds stays, and its port isn't given.
func TestFilesNobodyHoldsAreCleared(t *testing.T) {
	dir := inDir(t)
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"21000", "21001", "21002"} {
		if err := os.WriteFile(filepath.Join(dir, name), nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	other, err := os.OpenFile(filepath.Join(dir, "21001"), os.O_RDWR, 0)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = other.Close() })
	if ok, err := filelock.Try(other); !ok || err != nil {
		t.Skipf("no locks here: %v, %v", ok, err)
	}
	p := UDP(t)
	names, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var left []string
	for _, n := range names {
		left = append(left, n.Name())
	}
	if want := []string{"21001", strconv.Itoa(p)}; !slices.Equal(left, want) && !slices.Equal(left, []string{want[1], want[0]}) {
		t.Fatalf("the folder holds %v, want %v", left, want)
	}
	if _, ok := lock(21001); ok {
		t.Fatal("the port another holds could be locked")
	}
}

// A file locked once another process cleared it away isn't taken for the
// port's: the one there now is.
func TestAFileClearedAwayIsntHeld(t *testing.T) {
	dir := inDir(t)
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "21000")
	late, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = late.Close() })
	clearer, err := os.OpenFile(path, os.O_RDWR, 0)
	if err != nil {
		t.Fatal(err)
	}
	if ok, err := filelock.Try(clearer); !ok || err != nil {
		t.Skipf("no locks here: %v, %v", ok, err)
	}
	removeHeld(clearer, path)
	if _, err := os.Stat(path); err == nil {
		t.Skip("this system keeps a file another has open")
	}
	if ok, err := filelock.Try(late); !ok || err != nil {
		t.Fatalf("the file cleared away couldn't be locked: %v, %v", ok, err)
	}
	if stillThere(late, path) {
		t.Fatal("the file cleared away counts as the port's")
	}
	f, ok := lock(21000)
	if !ok || f == nil {
		t.Fatal("the port couldn't be had once its file was cleared away")
	}
	_ = f.Close()
}
