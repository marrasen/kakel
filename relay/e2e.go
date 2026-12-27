//go:build e2e && !js

package relay

import (
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
)

// A relay built with the tag e2e plays a compromised relay while the
// file E2ECarryAll is in its -dir: it carries every phone's connection
// to the kakel mapped there, whether or not the map names it to carry
// it. So the end-to-end tests forge the knocks a compromised relay
// would make, and see the kakel refuse them (its check 2). A release is
// never built with the tag.

// E2ECarryAll is the file in a relay's -dir that has it skip its own
// check of an address's Via.
const E2ECarryAll = "e2e-carry-all"

// E2ENoOutside is the file in a relay's -dir that has its probes of
// other relays go where nothing answers, as they do from the internet
// when a router forwards no port.
const E2ENoOutside = "e2e-no-outside"

// E2EReleaseKey names the environment variable that gives a relay built
// for the tests a key of the tests' own to take web clients signed with,
// in place of kakel's release key: a throwaway, made by the test that
// starts it, so that a hub shows kakel's page on the phone with a client
// the test built.
const E2EReleaseKey = "KAKEL_E2E_RELEASE_KEY"

// E2ENames is the end of the public names the tests give their relays:
// a probe of home.phones.test goes to 127.0.0.1. No real name ends so.
const E2ENames = ".phones.test"

// E2EProbes are the kakel's own probes in a build for the tests: where
// each went, as host:port, and the host those to which go where nothing
// answers, as behind a router that sends nothing back in.
var E2EProbes struct {
	sync.Mutex
	Drop string
	Went []string
}

// e2eHole is a UDP port that takes what is sent it and never answers.
var e2eHole = sync.OnceValue(func() netip.AddrPort {
	c, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		return netip.MustParseAddrPort("127.0.0.1:9")
	}
	return c.LocalAddr().(*net.UDPAddr).AddrPort()
})

func init() {
	if k := os.Getenv(E2EReleaseKey); k != "" {
		releaseKey = k
	}
	probeAt = func(dir, host string, port uint16) (netip.AddrPort, bool) {
		drop := false
		if dir == "" {
			E2EProbes.Lock()
			E2EProbes.Went = append(E2EProbes.Went, net.JoinHostPort(host, strconv.Itoa(int(port))))
			drop = E2EProbes.Drop != "" && E2EProbes.Drop == host
			E2EProbes.Unlock()
		} else if _, err := os.Stat(filepath.Join(dir, E2ENoOutside)); err == nil {
			drop = true
		}
		switch {
		case !strings.HasSuffix(host, E2ENames):
			return netip.AddrPort{}, false
		case drop:
			return e2eHole(), true
		}
		return netip.AddrPortFrom(netip.AddrFrom4([4]byte{127, 0, 0, 1}), port), true
	}
	carryAll = func(dir string) bool {
		_, err := os.Stat(filepath.Join(dir, E2ECarryAll))
		return err == nil
	}
}
