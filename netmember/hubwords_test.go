package netmember

import (
	"bytes"
	"errors"
	"fmt"
	"log"
	"net/netip"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/marrasen/kakel/internal/testport"
	"github.com/marrasen/kakel/network"
	"github.com/marrasen/kakel/relay"
)

// startDirHub is startDirRelay with the relay a hub that goes by a
// made-up name, as a claim line makes it: reached over its one UDP port
// at 127.0.0.1 alone, with nothing over TCP. wipe starts it again on the
// same port.
func startDirHub(t *testing.T) (*dirRelay, []byte) {
	t.Helper()
	if os.Geteuid() == 0 {
		t.Skip("the relay's WireGuard must run as a normal user")
	}
	dir := t.TempDir()
	claim, err := relay.NewNetworkClaim(dir)
	if err != nil {
		t.Fatal(err)
	}
	door := relay.NewDoorKey()
	d := &dirRelay{dir: dir}
	d.claim = claim
	addr := network.HubAddress()
	// It starts again where it was, so on a port the system hands out to
	// nobody by itself meanwhile.
	listen := testport.Local(testport.UDP(t))
	start := func(t *testing.T) {
		t.Helper()
		s, err := relay.NewNetworkServer(d.dir)
		if err != nil {
			t.Fatal(err)
		}
		var bound netip.AddrPort
		for range 50 {
			if bound, err = s.StartHub(listen, door); err == nil {
				break
			}
			time.Sleep(100 * time.Millisecond)
		}
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = s.Close() })
		listen = netip.AddrPortFrom(netip.MustParseAddr("127.0.0.1"), bound.Port()).String()
		d.srv = s
		d.rl = network.Relay{Address: addr, Pin: s.Pin(), Hub: &network.Hub{Port: int(bound.Port()), Hosts: []string{"127.0.0.1"}}}
		d.stop = func() { _ = s.Close() }
	}
	start(t)
	d.restart = start
	return d, door
}

// logged keeps what the log package writes while the test runs.
type logged struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (l *logged) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Write(p)
}

func (l *logged) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.String()
}

// A sync with a hub that goes by a made-up name, through a relay behind
// a head and a relay that lost what it held: the report names the hub by
// where it is, and nothing it says, nor anything logged, says the made-up
// name.
func TestAHubSyncNeverSaysTheMadeUpName(t *testing.T) {
	said := &logged{}
	log.SetOutput(said)
	t.Cleanup(func() { log.SetOutput(os.Stderr) })
	dr, door := startDirHub(t)
	admin := adminKey(t)
	laptop, _, err := Create(ctxOf(t), t.TempDir(), CreateRequest{Name: "Home", DeviceName: "laptop", Relay: dr.rl, Claim: dr.claim, Door: door, Admin: admin})
	if err != nil {
		t.Fatal(err)
	}
	desktop, _ := joinAdmin(t, laptop, admin, "desktop")
	where := dr.rl.Where()
	if !strings.HasPrefix(where, "127.0.0.1, UDP port ") {
		t.Fatalf("the hub is at %q", where)
	}
	var reps []SyncReport
	check := func(what string, rep SyncReport) {
		t.Helper()
		reps = append(reps, rep)
		if rep.Where != where {
			t.Errorf("%s: the report says the hub is at %q", what, rep.Where)
		}
		words := fmt.Sprintf("%q %q %q %q %q", rep.Where, rep.Stale, rep.Mended, rep.Problems, rep.Lost)
		if strings.Contains(words, ".invalid") {
			t.Errorf("%s: the report says the made-up name: %s", what, words)
		}
	}

	// Behind a head: the laptop writes revision 2, the hub forgets it,
	// and the laptop's head reaches the desktop as they meet.
	a := network.NewID()
	share(t, laptop, a, "old host")
	syncOK(t, laptop)
	syncOK(t, desktop)
	share(t, laptop, a, "new host")
	syncOK(t, laptop)
	dr.wipe(t, relay.RecordsFile)
	hello, _ := laptop.Hello()
	if _, behind, err := desktop.Heard(t.Context(), hello); err != nil || len(behind) != 1 {
		t.Fatalf("heard: %v, behind %v", err, behind)
	}
	rep := syncRestarted(t, desktop)
	if len(rep.Stale) != 1 || !strings.Contains(rep.Stale[0], "The hub at "+where+" holds back") {
		t.Fatalf("stale %q", rep.Stale)
	}
	check("behind a head", rep)

	// Lost what it held: the laptop gives it its copy back.
	dr.wipe(t, relay.RosterFile, relay.RecordsFile)
	rep = syncRestarted(t, laptop)
	if !rep.RosterRefilled || rep.Refilled == 0 {
		t.Fatalf("the laptop gave back %+v", rep)
	}
	check("lost what it held", rep)

	if s := said.String(); strings.Contains(s, ".invalid") {
		t.Errorf("the log says the made-up name:\n%s", s)
	}
	if len(reps) != 2 {
		t.Fatal(len(reps))
	}
}

// syncRestarted is syncOK with a hub that just started again. The connection
// from before may end only as the sync has begun on it, so one that is lost is
// made again, as the app does.
func syncRestarted(t *testing.T, k *Member) SyncReport {
	t.Helper()
	c, err := k.Client()
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	_, rep, err := k.Sync(ctxOf(t), c, 0)
	if errors.Is(err, relay.ErrHubLost) {
		return syncOK(t, k)
	}
	if err != nil {
		t.Fatalf("%s: sync: %v (%+v)", k.Info.DeviceName, err, rep)
	}
	return rep
}
