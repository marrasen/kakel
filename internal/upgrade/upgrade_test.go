package upgrade_test

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"encoding/base64"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/marrasen/kakel/internal/keyseal"
	"github.com/marrasen/kakel/internal/testport"
	"github.com/marrasen/kakel/netmember"
	"github.com/marrasen/kakel/network"
	"github.com/marrasen/kakel/relay"
)

// A network made by the released kakel moves to UDP alone, as an owner
// does it (USAGE.md, "Moving to UDP alone"): the relay is updated and
// runs QUIC beside WireGuard, an admin kakel says yes, and the TCP port
// is closed. A kakel left on the released version goes on over TCP while
// TCP is open, signs on what it doesn't know, and loses nothing; a new
// kakel joins from outside over UDP alone, with a kakelnet2. invite,
// which says to an older kakel that it needs a newer one.
func TestNetworkMovesToUDPAlone(t *testing.T) {
	if testing.Short() {
		t.Skip("builds the released kakel")
	}
	if os.Geteuid() == 0 {
		t.Skip("the relay's WireGuard must run as a normal user: run the tests as one")
	}
	keyseal.Off = true
	t.Setenv("KAKEL_KEYSEAL", "off")
	beta31.program(t)
	relayDir, rootA, rootB, rootC := t.TempDir(), t.TempDir(), t.TempDir(), t.TempDir()

	// The network as the released kakel makes it: its relay over TCP, an
	// old laptop that makes the network, and an old desktop that joins.
	var r struct{ Addr, Fingerprint, Claim string }
	// The relay starts again on its addresses as it is updated, and later,
	// so its ports are ones the system hands out to nobody by itself
	// meanwhile.
	relayOld := beta31.start(t, &r, "relay", relayDir, testport.Local(testport.TCP(t)))
	beta31.run(t, nil, "create", rootA, r.Addr, r.Fingerprint, r.Claim)
	var inv struct{ Link, ID string }
	beta31.run(t, &inv, "invite", rootA, "admin")
	joined := make(chan error, 1)
	go func() { joined <- beta31.try(t, nil, "join", rootB, inv.Link) }()
	beta31.run(t, nil, "approve", rootA, inv.ID)
	if err := <-joined; err != nil {
		t.Fatalf("the old desktop joins: %v", err)
	}
	_ = relayOld.Process.Kill()
	_ = relayOld.Wait()

	// The relay is updated: the same folder, TCP as before, and QUIC on
	// WireGuard's port without being asked.
	rl := startRelay(t, relayDir, r.Addr, testport.Local(testport.UDP(t)))
	udpPort := rl.udpPort

	// The desktop is updated, syncs over TCP as before, and its owner
	// says yes to UDP.
	b := open(t, rootB)
	adminB := adminOf(t, rootB)
	in := ctx(t)
	syncAll(t, b)
	rls, err := b.Relays()
	if err != nil {
		t.Fatal(err)
	}
	home := rls[0]
	c := b.ClientOf(home)
	info, err := c.WireGuard(in)
	c.Close()
	if err != nil || len(info.Door) != network.DoorKeySize || info.Port != udpPort {
		t.Fatalf("the relay's hub: %+v, %v", info, err)
	}
	hosts := netmember.HubHosts(home, info.Hosts)
	if len(hosts) != 1 || hosts[0] != "127.0.0.1" {
		t.Errorf("the hub's hosts from its address: %v", hosts)
	}
	if err := b.SetRelayHub(in, adminB, home.Address, network.Hub{Port: info.Port, Hosts: hosts, TCP: true}, info.Door); err != nil {
		t.Fatal(err)
	}

	// The old laptop goes on over TCP, keeps the hub and the door key,
	// and signs them on in a change of its own.
	var said struct{ Roster string }
	beta31.run(t, &said, "sync", rootA)
	if !strings.Contains(said.Roster, `"hub":`) || !strings.Contains(said.Roster, `"doorKey":`) {
		t.Fatalf("the old laptop's roster lacks the hub:\n%s", said.Roster)
	}
	// The relay's own, as it knows its key and refuses another.
	wgKey := info.Key
	beta31.run(t, nil, "wireguard", rootA, base64.StdEncoding.EncodeToString(wgKey), strconv.Itoa(udpPort))
	syncAll(t, b)
	now, err := b.Roster()
	if err != nil {
		t.Fatal(err)
	}
	h := now.Relays[0]
	if h.Hub == nil || h.Hub.Port != udpPort || !h.Hub.TCP || len(now.DoorKey) != network.DoorKeySize {
		t.Fatalf("after the old laptop's change: %+v, door key %d bytes", h.Hub, len(now.DoorKey))
	}
	if h.WireGuard == nil || !bytes.Equal(h.WireGuard.Key, wgKey) {
		t.Errorf("the old laptop's own change is lost: %+v", h.WireGuard)
	}

	// The owner closes the TCP forward: nothing answers at the relay's
	// TCP address any more. The desktop goes on over UDP.
	rl.stop()
	rl = startRelay(t, relayDir, "127.0.0.1:0", "127.0.0.1:"+strconv.Itoa(udpPort))
	_ = rl
	start := time.Now()
	syncAll(t, b)
	t.Logf("over UDP alone after %v", time.Since(start).Round(time.Millisecond))
	// The old laptop can't: it knows TCP alone.
	if err := beta31.try(t, nil, "sync", rootA); err == nil {
		t.Error("the old laptop synced with the TCP port closed")
	}

	// While the roster still has TCP, invites let older kakels join.
	invited, err := b.Invite(in, network.RoleServer, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(invited.Link, "kakelnet1.") {
		t.Errorf("the network still has TCP in its roster, so older kakels may join: %s", invited.Link)
	}

	// TCP off in the roster too: invites say so to older kakels.
	if err := b.SetRelayHubTCP(in, adminB, home.Address, false); err != nil {
		t.Fatal(err)
	}
	only, err := b.Invite(in, network.RoleServer, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(only.Link, "kakelnet2.") {
		t.Errorf("an invite over UDP alone: %s", only.Link)
	}
	var parsed struct{ Error string }
	beta31.run(t, &parsed, "parse", only.Link)
	if !strings.Contains(parsed.Error, "newer kakel") {
		t.Errorf("the released kakel says of it: %q", parsed.Error)
	}

	// A new kakel joins from elsewhere with that invite, over UDP alone.
	var cm *netmember.Member
	var joinErr error
	var wg sync.WaitGroup
	wg.Go(func() {
		cm, joinErr = netmember.Join(in, rootC, netmember.JoinRequest{Link: only.Link, DeviceName: "cabin"}, time.Now())
	})
	approve(t, b, adminB, only.Invite.ID())
	wg.Wait()
	if joinErr != nil {
		t.Fatalf("joining over UDP: %v", joinErr)
	}
	awaitApproved(t, cm)
	syncAll(t, cm)
}

// aRelay is a relay of this release, run as kakel -relay runs it.
type aRelay struct {
	udpPort int
	stop    func()
	out     *said
}

// startRelay runs kakel -relay on dir, with TCP at tcp and WireGuard and
// QUIC at udp, and waits for it to say where QUIC listens.
func startRelay(t *testing.T, dir, tcp, udp string, more ...string) *aRelay {
	t.Helper()
	run, stop := context.WithCancel(context.Background())
	out := &said{}
	done := make(chan error, 1)
	args := append([]string{"-relay", "-network-listen", tcp, "-wireguard-listen", udp, "-dir", dir}, more...)
	go func() {
		done <- relay.Main(run, args, dir, out)
	}()
	port := regexp.MustCompile(`QUIC for your computers on UDP \S+, port (\d+)`)
	for end := time.Now().Add(10 * time.Second); !port.MatchString(out.String()); time.Sleep(10 * time.Millisecond) {
		if time.Now().After(end) {
			stop()
			t.Fatalf("the relay didn't start QUIC:\n%s", out)
		}
	}
	p, _ := strconv.Atoi(port.FindStringSubmatch(out.String())[1])
	r := &aRelay{udpPort: p, out: out, stop: func() {
		stop()
		<-done
	}}
	t.Cleanup(func() {
		stop()
		select {
		case <-done:
		case <-time.After(10 * time.Second):
		}
	})
	return r
}

// said keeps what the relay prints.
type said struct {
	mu sync.Mutex
	b  strings.Builder
}

func (s *said) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

func (s *said) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}

func ctx(t *testing.T) context.Context {
	c, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
	t.Cleanup(cancel)
	return c
}

func open(t *testing.T, root string) *netmember.Member {
	t.Helper()
	m, err := netmember.Find(root)
	if err != nil || m == nil {
		t.Fatalf("no network under %s: %v", root, err)
	}
	return m
}

func adminOf(t *testing.T, root string) ed25519.PrivateKey {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(root, "admin_seed"))
	if err != nil {
		t.Fatal(err)
	}
	seed, err := base64.StdEncoding.DecodeString(string(b))
	if err != nil {
		t.Fatal(err)
	}
	return ed25519.NewKeyFromSeed(seed)
}

// syncAll syncs m with each of its relays.
func syncAll(t *testing.T, m *netmember.Member) {
	t.Helper()
	rls, err := m.Relays()
	if err != nil {
		t.Fatal(err)
	}
	for _, rl := range rls {
		c := m.ClientOf(rl)
		_, _, err := m.Sync(ctx(t), c, 0)
		c.Close()
		if err != nil {
			t.Fatalf("sync with %s: %v", rl.Where(), err)
		}
	}
}

// approve waits for the enrolment of the invite id, and approves it.
func approve(t *testing.T, m *netmember.Member, admin ed25519.PrivateKey, id string) {
	t.Helper()
	for end := time.Now().Add(time.Minute); ; time.Sleep(100 * time.Millisecond) {
		e, ok, err := m.Enrolment(ctx(t), id, time.Now())
		if err != nil {
			t.Fatal(err)
		}
		if ok {
			if err := m.Approve(ctx(t), e, admin); err != nil {
				t.Fatal(err)
			}
			return
		}
		if time.Now().After(end) {
			t.Fatal("no enrolment came")
		}
	}
}

// awaitApproved waits for m to be in the network.
func awaitApproved(t *testing.T, m *netmember.Member) {
	t.Helper()
	for end := time.Now().Add(time.Minute); ; time.Sleep(100 * time.Millisecond) {
		ok, err := m.Approved(ctx(t))
		if err != nil {
			t.Fatal(err)
		}
		if ok {
			return
		}
		if time.Now().After(end) {
			t.Fatal("not approved")
		}
	}
}
