package upgrade_test

import (
	"crypto/ed25519"
	"net"
	"path/filepath"
	"testing"
	"time"

	"github.com/marrasen/kakel/internal/keyseal"
	"github.com/marrasen/kakel/netmember"
	"github.com/marrasen/kakel/network"
	"github.com/marrasen/kakel/relay"
)

// A kakel of beta.31 and one of beta.32 don't know the four words. Joining
// works with them on either side, over a relay of theirs and of this release,
// and neither side shows words: they compare the fingerprint as before.
func TestJoiningWithAKakelWithoutTheWords(t *testing.T) {
	for name, rel := range map[string]*release{"beta31": beta31, "beta32": beta32} {
		for _, relays := range []string{"old relay", "new relay"} {
			t.Run(name+", "+relays, func(t *testing.T) {
				oldAndNewJoin(t, rel, relays == "old relay")
			})
		}
	}
}

func oldAndNewJoin(t *testing.T, rel *release, oldRelay bool) {
	keyseal.Off = true
	dir := t.TempDir()
	rootA, rootB, rootC := filepath.Join(dir, "a"), filepath.Join(dir, "b"), filepath.Join(dir, "c")
	at := map[string]string{}
	if oldRelay {
		rel.start(t, &at, "relay", t.TempDir(), "127.0.0.1:0")
	} else {
		at = newRelay(t, t.TempDir())
	}
	rel.run(t, nil, "create", rootA, at["addr"], at["fingerprint"], at["claim"])

	// The old laptop lets a new desktop in.
	var inv struct{ Link, ID string }
	rel.run(t, &inv, "invite", rootA, string(network.RoleAdmin))
	key, err := netmember.NewAdminKey()
	if err != nil {
		t.Fatal(err)
	}
	b, err := netmember.Join(ctx(t), rootB, netmember.JoinRequest{Link: inv.Link, DeviceName: "desktop",
		Admin: key.Public().(ed25519.PublicKey), AdminItem: "item"}, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if w := b.Joining().Words; w != "" {
		t.Errorf("it shows %q, which the old laptop can't", w)
	}
	if st, err := b.StandOfJoin(ctx(t), time.Now()); st != netmember.JoinWaits || err != nil {
		t.Fatalf("it stands as %v, %v", st, err)
	}
	rel.run(t, nil, "approve", rootA, inv.ID)
	awaitStand(t, b, netmember.JoinIn)

	// A no of the old laptop reaches a new server.
	rel.run(t, &inv, "invite", rootA, string(network.RoleServer))
	c, err := netmember.Join(ctx(t), rootC, netmember.JoinRequest{Link: inv.Link, DeviceName: "cabin"}, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if err := b.CloseInvite(ctx(t), inv.ID); err != nil {
		t.Fatal(err)
	}
	awaitStand(t, c, netmember.JoinRefused)

	// The new desktop lets an old one in, and is shown no words to compare.
	asked, err := b.Invite(ctx(t), network.RoleAdmin, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	joined := make(chan error, 1)
	go func() { joined <- rel.try(t, nil, "join", filepath.Join(dir, "d"), asked.Link) }()
	for end := time.Now().Add(time.Minute); ; time.Sleep(50 * time.Millisecond) {
		e, ok, err := b.Asked(ctx(t), asked.Invite, time.Now())
		if ok {
			if e.Words != "" {
				t.Errorf("the old desktop can't show %q", e.Words)
			}
			if err := b.Approve(ctx(t), e.Enrolment, key); err != nil {
				t.Fatal(err)
			}
			break
		}
		if time.Now().After(end) {
			t.Fatalf("the old desktop didn't ask: %v", err)
		}
	}
	if err := <-joined; err != nil {
		t.Fatal(err)
	}
}

// A hub of this kakel tells who came in from outside. A kakel of beta.31 or beta.32
// passes that by, and stays on.
func TestAnOldKakelPassesByWhoCameFromOutside(t *testing.T) {
	for name, rel := range map[string]*release{"beta31": beta31, "beta32": beta32} {
		t.Run(name, func(t *testing.T) {
			s, at := newRelayOf(t, t.TempDir())
			root := filepath.Join(t.TempDir(), "a")
			rel.run(t, nil, "create", root, at["addr"], at["fingerprint"], at["claim"])
			stop := make(chan struct{})
			defer close(stop)
			go func() {
				for n := int64(1); ; n++ {
					s.SayAway(relay.HubAway{At: 1_800_000_000 + 60*n})
					select {
					case <-stop:
						return
					case <-time.After(100 * time.Millisecond):
					}
				}
			}()
			var heard map[string]int
			rel.run(t, &heard, "listen", root)
			if heard["away"] != 2 || heard[relay.EventPresence] == 0 {
				t.Errorf("it heard %v", heard)
			}
		})
	}
}

func awaitStand(t *testing.T, m *netmember.Member, want netmember.JoinStand) {
	t.Helper()
	var st netmember.JoinStand
	var err error
	for end := time.Now().Add(30 * time.Second); time.Now().Before(end); time.Sleep(100 * time.Millisecond) {
		if st, err = m.StandOfJoin(ctx(t), time.Now()); st == want {
			return
		}
	}
	t.Fatalf("it stands as %v, %v, not %v", st, err, want)
}

// newRelay is a relay of this release over TCP, as oldMain's says it.
func newRelay(t *testing.T, dir string) map[string]string {
	t.Helper()
	_, at := newRelayOf(t, dir)
	return at
}

func newRelayOf(t *testing.T, dir string) (*relay.NetworkServer, map[string]string) {
	t.Helper()
	s, err := relay.NewNetworkServer(dir)
	if err != nil {
		t.Fatal(err)
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	go func() { _ = s.Serve(ln) }()
	t.Cleanup(func() { _ = s.Close() })
	claim, err := relay.NewNetworkClaim(dir)
	if err != nil {
		t.Fatal(err)
	}
	return s, map[string]string{"addr": ln.Addr().String(), "fingerprint": relay.Fingerprint(s.Pin()), "claim": claim}
}
