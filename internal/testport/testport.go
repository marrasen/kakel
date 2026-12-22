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
// the temp folder until the process ends.
package testport

import (
	"errors"
	"fmt"
	"math/rand/v2"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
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
	if err != nil {
		t.Fatal(err)
	}
	return p
}

// Pick is a port free on each of nets, "udp" or "tcp", for code that has
// no testing.TB at hand.
func Pick(nets ...string) (int, error) {
	top := min(high, ephemeralLow()-1)
	if top-low < 1000 {
		return 0, fmt.Errorf("this system hands out ports from %d up: too few are left below that for tests", top+1)
	}
	mu.Lock()
	defer mu.Unlock()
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
	if err := os.MkdirAll(lockDir, 0o777); err != nil {
		return nil, true
	}
	f, err := os.OpenFile(filepath.Join(lockDir, strconv.Itoa(p)), os.O_RDWR|os.O_CREATE, 0o666)
	if err != nil {
		return nil, true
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
	return f, true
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
// itself: on Linux as it says, and 49152 elsewhere, as on Windows and
// macOS.
func ephemeralLow() int {
	b, err := os.ReadFile("/proc/sys/net/ipv4/ip_local_port_range")
	if err != nil {
		return 49152
	}
	f := strings.Fields(string(b))
	if len(f) < 1 {
		return 49152
	}
	n, err := strconv.Atoi(f[0])
	if err != nil || n < 1024 {
		return 49152
	}
	return n
}
