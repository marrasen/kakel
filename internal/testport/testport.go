// Package testport gives tests ports they may let go of and bind again.
//
// A test that asks the system for a free port by listening on port 0, and
// lets it go to start a server there later, or stops a server and starts
// it again on the same port, can find the port taken: the system hands
// out ports from its ephemeral range to any program that dials or listens
// on port 0, and tests run in several processes at once. So the ports
// here come from below that range, where the system hands out nothing by
// itself: 20000 to 32000, less on a system whose range starts lower.
//
// Each port is picked at random and checked free. It is then this
// process's for as long as it runs: no other test in it is given it
// again, and kakel's tests in other processes on this computer aren't
// either, as each port given out holds a lock on a file of its own in
// the temp folder until the process ends. The folder is this user's alone,
// and the files of ports nobody holds any more are cleared from it as the
// first port is picked.
//
// Where the system's range starts so low that too few ports are left
// below it, the tests that need one are skipped.
package testport

import (
	"errors"
	"fmt"
	"math/rand/v2"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"sync"
	"testing"

	"github.com/marrasen/kakel/internal/filelock"
)

// low and high are the ports picked from, both included, unless the
// system's ephemeral range starts at or below high.
const low, high = 20000, 32000

// services are ports in that span that programs often listen on by
// themselves, which are never picked.
var services = map[int]bool{
	20000: true, // DNP3, Usermin
	22000: true, // Syncthing
	24800: true, // Synergy, Barrier
	25565: true, // Minecraft
	26257: true, // CockroachDB
	27015: true, // Steam game servers
	27017: true, // MongoDB
	27036: true, // Steam
	28015: true, // RethinkDB
	31337: true,
}

// ErrTooFew says the system's own range starts so low that too few ports
// are left below it for tests.
var ErrTooFew = errors.New("too few ports below the range the system hands out")

// lockDir is where the locks are kept, one folder for each user, read as
// the process starts: a test may move the temp folder for itself later, and
// the locks must be where the other processes look.
var lockDir = filepath.Join(os.TempDir(), "kakel-test-ports-"+strconv.Itoa(os.Getuid()))

var (
	mu    sync.Mutex
	given = map[int]bool{}
	// held keeps the files whose locks this process holds open, and so
	// locked, until it ends.
	held []*os.File
	// cleared is whether the files nobody holds were cleared away yet.
	cleared bool
)

// UDP is a port nothing has on UDP, at 127.0.0.1 or on every address.
func UDP(t testing.TB) int { t.Helper(); return pick(t, "udp") }

// TCP is a port nothing listens on over TCP, at 127.0.0.1 or on every
// address.
func TCP(t testing.TB) int { t.Helper(); return pick(t, "tcp") }

// Both is a port free on UDP and TCP both, for a server that listens on
// the two.
func Both(t testing.TB) int { t.Helper(); return pick(t, "udp", "tcp") }

// Local is 127.0.0.1 at port.
func Local(port int) string { return net.JoinHostPort("127.0.0.1", strconv.Itoa(port)) }

func pick(t testing.TB, nets ...string) int {
	t.Helper()
	p, err := Pick(nets...)
	if errors.Is(err, ErrTooFew) {
		t.Skip(err)
	}
	if err != nil {
		t.Fatal(err)
	}
	return p
}

// Pick is a port free on each of nets, "udp" or "tcp", for code that has
// no testing.TB at hand. The error is ErrTooFew where the system's own
// range starts too low.
func Pick(nets ...string) (int, error) {
	top := min(high, ephemeralLow()-1)
	if top-low < 1000 {
		return 0, fmt.Errorf("%w: this system hands out ports from %d up", ErrTooFew, top+1)
	}
	mu.Lock()
	defer mu.Unlock()
	if !cleared {
		if err := ownDir(); err != nil {
			return 0, err
		}
		clearUnheld()
		cleared = true
	}
	for range 200 {
		p := low + rand.IntN(top-low+1)
		if services[p] || given[p] {
			continue
		}
		f, ok := lock(p)
		if !ok {
			continue
		}
		if !free(p, nets) {
			if f != nil {
				_ = f.Close()
			}
			continue
		}
		given[p] = true
		if f != nil {
			held = append(held, f)
		}
		return p, nil
	}
	return 0, fmt.Errorf("found no free port from %d to %d", low, top)
}

// lock takes the lock on port p's file, and says whether it could. The file
// is nil when the locks can't be had here at all: the port is checked free
// all the same.
func lock(p int) (*os.File, bool) {
	path := filepath.Join(lockDir, strconv.Itoa(p))
	// A file cleared away by another process as this one opened it is
	// opened anew.
	for range 3 {
		f, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE, 0o600)
		if err != nil {
			// Not had: a file another process is clearing away, which
			// Windows keeps "delete pending" while a scanner has it open,
			// or no file handles left. Handed out unlocked, the port could
			// be another process's.
			return nil, false
		}
		ok, err := filelock.Try(f)
		if errors.Is(err, filelock.ErrUnsupported) {
			_ = f.Close()
			return nil, true
		}
		if !ok || err != nil {
			_ = f.Close()
			return nil, false
		}
		if stillThere(f, path) {
			return f, true
		}
		_ = f.Close()
	}
	return nil, false
}

// stillThere is whether f, locked, is the file at path yet. Another
// process clears a file away only with its lock held, so one locked and
// still there is this process's alone; one locked after it was cleared
// away locks nothing that others look at.
func stillThere(f *os.File, path string) bool {
	held, err := f.Stat()
	if err != nil {
		return false
	}
	now, err := os.Stat(path)
	return err == nil && os.SameFile(held, now)
}

// clearUnheld clears away the files of the ports no process holds: each
// that can be locked, so that the folder holds the ports held now, and
// not each one ever given.
func clearUnheld() {
	names, err := os.ReadDir(lockDir)
	if err != nil {
		return
	}
	for _, n := range names {
		p, err := strconv.Atoi(n.Name())
		if err != nil || n.IsDir() {
			continue
		}
		f, ok := lock(p)
		if !ok || f == nil {
			continue
		}
		removeHeld(f, filepath.Join(lockDir, n.Name()))
	}
}

// removeHeld removes the file at path, f, whose lock this process holds,
// and closes it. Removed as it is held, no other process can lock it and
// take it for the file there: it sees it gone once it has the lock. Windows
// removes no file another has open, nor one this process has, so there it
// is closed first, and left where another opened it meanwhile.
func removeHeld(f *os.File, path string) {
	if runtime.GOOS == "windows" {
		_ = f.Close()
		_ = os.Remove(path)
		return
	}
	_ = os.Remove(path)
	_ = f.Close()
}

// free is whether p can be had on each of nets, at 127.0.0.1 and on every
// address: Windows lets a program have a port on every address while
// another has it on one.
func free(p int, nets []string) bool {
	for _, n := range nets {
		for _, host := range []string{"127.0.0.1", ""} {
			addr := net.JoinHostPort(host, strconv.Itoa(p))
			if n == "udp" {
				c, err := net.ListenPacket(n, addr)
				if err != nil {
					return false
				}
				_ = c.Close()
				continue
			}
			l, err := net.Listen(n, addr)
			if err != nil {
				return false
			}
			_ = l.Close()
		}
	}
	return true
}

// ephemeralLow is the first port of the range the system hands out by
// itself: as the system says where it can, and 49152 elsewhere, as on
// Windows.
func ephemeralLow() int {
	if n, ok := systemLow(); ok && n >= 1024 {
		return n
	}
	return 49152
}
