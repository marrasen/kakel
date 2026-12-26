package upgrade_test

import (
	"crypto/ed25519"
	"os"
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

// udpAloneNet is a network made, as a newcomer makes it, from the claim
// line of a new relay: the hub goes by a made-up address in the roster,
// and the relay's TCP port is moved where nobody knows it, so the kakels
// have UDP alone.
type udpAloneNet struct {
	relay *aRelay
	line  relay.ClaimLine
	m     *netmember.Member
	admin ed25519.PrivateKey
	code  network.RecoveryCode
}

func newUDPAloneNet(t *testing.T) *udpAloneNet {
	t.Helper()
	if os.Geteuid() == 0 {
		t.Skip("the relay's WireGuard must run as a normal user: run the tests as one")
	}
	keyseal.Off = true
	t.Setenv("KAKEL_KEYSEAL", "off")
	dir := t.TempDir()
	// It starts again below with UDP where it was, so that port is one the
	// system hands out to nobody by itself meanwhile.
	rl := startRelay(t, dir, "127.0.0.1:0", testport.Local(testport.UDP(t)), "-network-host", "127.0.0.1")
	lineAt := regexp.MustCompile(`kakel-claim [^\n]+`)
	for end := time.Now().Add(10 * time.Second); !lineAt.MatchString(rl.out.String()); time.Sleep(10 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatalf("the relay printed no claim line:\n%s", rl.out)
		}
	}
	line, err := relay.ParseClaimLine(lineAt.FindString(rl.out.String()))
	if err != nil {
		t.Fatal(err)
	}
	// As the app's Create form does with a claim line (app.hubFromClaim).
	hub := network.Relay{Address: network.HubAddress(), Pin: line.Pin, Hub: &network.Hub{Port: line.Port, Hosts: line.Hosts}}
	admin, err := netmember.NewAdminKey()
	if err != nil {
		t.Fatal(err)
	}
	m, code, err := netmember.Create(ctx(t), t.TempDir(), netmember.CreateRequest{Name: "Home", DeviceName: "laptop",
		Relay: hub, Claim: line.Token, Door: line.Door, LAN: line.UDP, Admin: admin})
	if err != nil {
		t.Fatalf("making the network from the claim line: %v", err)
	}
	// The TCP port is closed: the relay starts again with its TCP on a
	// port nobody was told of, and UDP where it was.
	rl.stop()
	rl = startRelay(t, dir, "127.0.0.1:0", "127.0.0.1:"+strconv.Itoa(line.Port))
	return &udpAloneNet{relay: rl, line: line, m: m, admin: admin, code: code}
}

// A newcomer makes a network from the relay's claim line, and a kakel
// joins it from a kakelnet2. invite, and syncs, over UDP alone.
func TestNewcomerJoinsOverUDPAlone(t *testing.T) {
	n := newUDPAloneNet(t)
	r, err := n.m.Roster()
	if err != nil {
		t.Fatal(err)
	}
	if !network.MadeUp(r.Relays[0].Address) || r.Relays[0].HasTCP() {
		t.Fatalf("the hub in the roster: %+v", r.Relays[0])
	}
	syncAll(t, n.m)
	invited, err := n.m.Invite(ctx(t), network.RoleServer, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(invited.Link, "kakelnet2.") {
		t.Errorf("an invite to a network on UDP alone: %s", invited.Link)
	}
	var cm *netmember.Member
	var joinErr error
	var wg sync.WaitGroup
	wg.Go(func() {
		cm, joinErr = netmember.Join(ctx(t), t.TempDir(), netmember.JoinRequest{Link: invited.Link, DeviceName: "cabin"}, time.Now())
	})
	approve(t, n.m, n.admin, invited.Invite.ID())
	wg.Wait()
	if joinErr != nil {
		t.Fatalf("joining over UDP alone: %v", joinErr)
	}
	awaitApproved(t, cm)
	syncAll(t, cm)
}

// The network is recovered with the code at the hub's UDP port, with the
// door key the relay prints, and TCP closed. Without the door key the
// error says to give it.
func TestRecoverOverUDPAlone(t *testing.T) {
	n := newUDPAloneNet(t)
	at := network.Relay{Address: "127.0.0.1:" + strconv.Itoa(n.line.Port), Pin: n.line.Pin}
	admin, err := netmember.NewAdminKey()
	if err != nil {
		t.Fatal(err)
	}
	recovery := func() *netmember.Rescue {
		r, err := netmember.NewRescue(t.TempDir(), "fresh", n.code, nil)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { r.Stop() })
		return r
	}
	if err := recovery().TakeRelay(ctx(t), at, nil); err == nil || !strings.Contains(err.Error(), "door key") {
		t.Errorf("recovering over UDP without the door key: %v", err)
	}
	r := recovery()
	if err := r.TakeRelay(ctx(t), at, n.line.Door); err != nil {
		t.Fatalf("recovering over UDP: %v", err)
	}
	look, err := r.Look(ctx(t), "")
	if err != nil {
		t.Fatal(err)
	}
	if len(look.Silent) > 0 || len(look.Refuse) > 0 {
		t.Errorf("a relay not reached: %v %v", look.Silent, look.Refuse)
	}
	m, _, err := r.Sign(ctx(t), netmember.RescueSign{Look: look, Admin: admin})
	if err != nil {
		t.Fatalf("recovering over UDP: %v", err)
	}
	syncAll(t, m)
}
