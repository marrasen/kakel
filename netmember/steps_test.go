package netmember

import (
	"context"
	"crypto/ed25519"
	"errors"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/marrasen/kakel/internal/keyseal"
	"github.com/marrasen/kakel/internal/testport"
	"github.com/marrasen/kakel/internal/unhurried"
	"github.com/marrasen/kakel/network"
	"github.com/marrasen/kakel/relay"
)

func TestMain(m *testing.M) {
	// Never the keyring of the person running the tests.
	keyseal.Off = true
	unhurried.Off = true
	os.Exit(m.Run())
}

// testRelay is a network relay on a port of its own, and its claim
// token.
type testRelay struct {
	rl    network.Relay
	claim string
	// stop shuts the relay, as when it goes away mid-step.
	stop func()
	dir  string
}

// again starts the relay anew at the address it had, with what it has on disk.
func (r testRelay) again(t testing.TB) {
	t.Helper()
	r.stop()
	s, err := relay.NewNetworkServer(r.dir)
	if err != nil {
		t.Fatal(err)
	}
	var ln net.Listener
	for end := time.Now().Add(10 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		if ln, err = net.Listen("tcp", r.rl.Address); err == nil {
			break
		}
		if time.Now().After(end) {
			t.Fatal(err)
		}
	}
	go func() { _ = s.Serve(ln) }()
	t.Cleanup(func() { _ = s.Close() })
}

func startRelay(t testing.TB) testRelay {
	t.Helper()
	dir := t.TempDir()
	claim, err := relay.NewNetworkClaim(dir)
	if err != nil {
		t.Fatal(err)
	}
	s, err := relay.NewNetworkServer(dir)
	if err != nil {
		t.Fatal(err)
	}
	// again starts it on this port anew, so it is one the system hands out
	// to nobody by itself meanwhile.
	ln, err := net.Listen("tcp", testport.Local(testport.TCP(t)))
	if err != nil {
		t.Fatal(err)
	}
	go func() { _ = s.Serve(ln) }()
	t.Cleanup(func() { _ = s.Close() })
	return testRelay{rl: network.Relay{Address: ln.Addr().String(), Pin: s.Pin()}, claim: claim, stop: func() { _ = s.Close() }, dir: dir}
}

func ctxOf(t testing.TB) context.Context {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	t.Cleanup(cancel)
	return ctx
}

func adminKey(t testing.TB) ed25519.PrivateKey {
	k, err := NewAdminKey()
	if err != nil {
		t.Fatal(err)
	}
	return k
}

// create makes a network on a laptop.
func create(t testing.TB, tr testRelay) (*Member, network.RecoveryCode, ed25519.PrivateKey) {
	t.Helper()
	admin := adminKey(t)
	m, code, err := Create(ctxOf(t), t.TempDir(), CreateRequest{Name: "Home", DeviceName: "laptop", Relay: tr.rl, Claim: tr.claim, Admin: admin})
	if err != nil {
		t.Fatal(err)
	}
	return m, code, admin
}

// join has a kakel called name join with an invite of role, and the
// laptop approve it.
func join(t *testing.T, laptop *Member, admin ed25519.PrivateKey, role network.Role, name string) *Member {
	t.Helper()
	ctx := ctxOf(t)
	inv, err := laptop.Invite(ctx, role, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(inv.Link, "kakel://network?") {
		t.Fatalf("the link is %q", inv.Link)
	}
	k, _ := enrol(t, inv, name)
	if ok, err := k.Approved(ctx); ok || err != nil {
		t.Fatalf("approved before the laptop approved: %v, %v", ok, err)
	}
	e, ok, err := laptop.Enrolment(ctx, inv.Invite.ID(), time.Now())
	if err != nil || !ok {
		t.Fatalf("the laptop got no enrolment: %v, %v", ok, err)
	}
	if e.Name != name || e.Device.Fingerprint() != k.Fingerprint() || e.Device.Role != role {
		t.Fatalf("the enrolment is %s (%s) %s, the kakel shows %s", e.Name, e.Device.Role, e.Device.Fingerprint(), k.Fingerprint())
	}
	if err := laptop.Approve(ctx, e, admin); err != nil {
		t.Fatal(err)
	}
	if ok, err := k.Approved(ctx); !ok || err != nil {
		t.Fatalf("not approved after the laptop approved: %v, %v", ok, err)
	}
	return k
}

// enrol has a kakel called name use the invite, with an admin key of its
// own for an admin invite, which it returns.
func enrol(t *testing.T, inv Invited, name string) (*Member, ed25519.PrivateKey) {
	t.Helper()
	var admin ed25519.PrivateKey
	req := JoinRequest{Link: inv.Link, DeviceName: name}
	if inv.Invite.Role == network.RoleAdmin {
		admin = adminKey(t)
		req.Admin, req.AdminItem = admin.Public().(ed25519.PublicKey), "item-"+name
	}
	k, err := Join(ctxOf(t), t.TempDir(), req, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	return k, admin
}

// joinAdmin is join for an admin, which returns its own admin key too.
func joinAdmin(t *testing.T, laptop *Member, admin ed25519.PrivateKey, name string) (*Member, ed25519.PrivateKey) {
	t.Helper()
	ctx := ctxOf(t)
	inv, err := laptop.Invite(ctx, network.RoleAdmin, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	k, own := enrol(t, inv, name)
	e, ok, err := laptop.Enrolment(ctx, inv.Invite.ID(), time.Now())
	if err != nil || !ok {
		t.Fatalf("no enrolment: %v, %v", ok, err)
	}
	if err := laptop.Approve(ctx, e, admin); err != nil {
		t.Fatal(err)
	}
	if ok, err := k.Approved(ctx); !ok || err != nil {
		t.Fatalf("not approved: %v, %v", ok, err)
	}
	return k, own
}

// The laptop makes a network, the desktop and a server join and are
// approved, and every kakel names the others.
func TestCreateInviteJoinApprove(t *testing.T) {
	tr := startRelay(t)
	laptop, code, admin := create(t, tr)
	if laptop.KeysHow != keyseal.Plain || !strings.HasPrefix(laptop.Fingerprint(), "SHA256:") {
		t.Fatalf("keys %s, fingerprint %s", laptop.KeysHow, laptop.Fingerprint())
	}
	if _, err := network.ParseRecoveryCode(code.String()); err != nil {
		t.Fatal(err)
	}
	// Opened again from disk, it is the same network.
	again, err := Find(filepath.Dir(filepath.Dir(laptop.Dir)))
	if err != nil || again == nil || again.Info.Network != laptop.Info.Network || again.Info.Name != "Home" {
		t.Fatalf("Find = %+v, %v", again, err)
	}
	desktop := join(t, laptop, admin, network.RoleAdmin, "desktop")
	server := join(t, laptop, admin, network.RoleServer, "server")
	ctx := ctxOf(t)
	for _, k := range []*Member{laptop, desktop, server} {
		if _, err := k.Pull(ctx); err != nil {
			t.Fatal(err)
		}
		if _, err := k.PullRecords(ctx, 0); err != nil {
			t.Fatal(err)
		}
		r, err := k.Roster()
		if err != nil || len(r.Devices) != 3 {
			t.Fatalf("%s holds %v, %v", k.Info.DeviceName, r, err)
		}
		names := k.Names()
		for _, want := range []string{"laptop", "desktop", "server"} {
			found := false
			for _, n := range names {
				found = found || n == want
			}
			if !found {
				t.Errorf("%s names %v, not %s", k.Info.DeviceName, names, want)
			}
		}
	}
	if desktop.Info.Name != "Home" || server.Info.Role != network.RoleServer {
		t.Fatalf("desktop %+v, server %+v", desktop.Info, server.Info)
	}
}

// An invite used once is refused the second time, and one run out is
// refused too, each with a sentence saying which, before and after the
// first join is settled, and one closed says so.
func TestAReusedOrLateInviteIsRefused(t *testing.T) {
	tr := startRelay(t)
	laptop, _, admin := create(t, tr)
	ctx := ctxOf(t)
	inv, err := laptop.Invite(ctx, network.RoleAdmin, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	enrol(t, inv, "desktop")
	ak := adminKey(t).Public().(ed25519.PublicKey)
	_, err = Join(ctx, t.TempDir(), JoinRequest{Link: inv.Link, DeviceName: "another", Admin: ak}, time.Now())
	if err == nil || !strings.Contains(err.Error(), "used already") {
		t.Fatalf("a second join = %v, want one saying it was used already", err)
	}
	_, err = Join(ctx, t.TempDir(), JoinRequest{Link: inv.Link, DeviceName: "late", Admin: ak}, time.Now().Add(InviteLasts+time.Minute))
	if err == nil || !strings.Contains(err.Error(), "ran out") {
		t.Fatalf("a late join = %v, want one saying it ran out", err)
	}
	// Once the first join is approved, the invite is closed on the
	// relay, and a second join still says it was used.
	e, ok, err := laptop.Enrolment(ctx, inv.Invite.ID(), time.Now())
	if err != nil || !ok {
		t.Fatalf("no enrolment: %v, %v", ok, err)
	}
	if err := laptop.Approve(ctx, e, admin); err != nil {
		t.Fatal(err)
	}
	_, err = Join(ctx, t.TempDir(), JoinRequest{Link: inv.Link, DeviceName: "after", Admin: ak}, time.Now())
	if err == nil || !strings.Contains(err.Error(), "was used already") || errors.Is(err, ErrInviteGone) {
		t.Fatalf("a join after the approval = %v, want one saying it was used already", err)
	}
	// One closed before anybody used it says it was closed.
	shut, err := laptop.Invite(ctx, network.RoleAdmin, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if err := laptop.CloseInvite(ctx, shut.Invite.ID()); err != nil {
		t.Fatal(err)
	}
	_, err = Join(ctx, t.TempDir(), JoinRequest{Link: shut.Link, DeviceName: "shut", Admin: ak}, time.Now())
	if err == nil || !strings.Contains(err.Error(), "was closed") || errors.Is(err, ErrInviteGone) {
		t.Fatalf("a join of a closed invite = %v, want one saying it was closed", err)
	}
	// A link from a newer kakel says so.
	newer := strings.Replace(inv.Link, "v=1", "v=2", 1)
	if _, err := Join(ctx, t.TempDir(), JoinRequest{Link: newer, DeviceName: "x", Admin: ak}, time.Now()); err == nil || !strings.Contains(err.Error(), "newer kakel") {
		t.Fatalf("a newer link = %v", err)
	}
}

// A relay that is not the one printed, by its fingerprint, is not
// talked to, and a wrong claim token is refused; neither leaves
// anything on disk.
func TestCreateRefusedLeavesNothing(t *testing.T) {
	tr := startRelay(t)
	root := t.TempDir()
	wrong := tr.rl
	wrong.Pin = make([]byte, 32)
	_, _, err := Create(ctxOf(t), root, CreateRequest{Name: "Home", Relay: wrong, Claim: tr.claim, Admin: adminKey(t)})
	if err == nil || !strings.Contains(err.Error(), "fingerprint") {
		t.Fatalf("a wrong pin = %v", err)
	}
	_, _, err = Create(ctxOf(t), root, CreateRequest{Name: "Home", Relay: tr.rl, Claim: "nope", Admin: adminKey(t)})
	if err == nil || !strings.Contains(err.Error(), "claim token") {
		t.Fatalf("a wrong claim = %v", err)
	}
	if m, err := Find(root); m != nil || err != nil {
		t.Fatalf("left %+v, %v", m, err)
	}
	if entries, _ := os.ReadDir(Base(root)); len(entries) != 0 {
		t.Fatalf("left %v", entries)
	}
}

// Every admin lost, a fresh kakel recovers with the code: it is an
// admin, it reads the config, and the old code is spent.
func TestRecoverWithTheCode(t *testing.T) {
	tr := startRelay(t)
	laptop, code, admin := create(t, tr)
	server := join(t, laptop, admin, network.RoleServer, "server")
	ctx := ctxOf(t)
	freshAdmin := adminKey(t)
	fresh, out2, err := recoverThrough(ctx, t.TempDir(), recoverRequest{Relay: tr.rl, Code: code, DeviceName: "fresh", Admin: freshAdmin})
	if err != nil {
		t.Fatal(err)
	}
	if out2.Code.String() == code.String() {
		t.Fatal("the new code is the old one")
	}
	r, err := fresh.Roster()
	if err != nil {
		t.Fatal(err)
	}
	if d, ok := r.Device(fresh.Info.Device); !ok || d.Role != network.RoleAdmin || len(r.Devices) != 3 {
		t.Fatalf("the roster after recovery: %+v", r.Devices)
	}
	// The network's name comes back from the device records (#382).
	if fresh.Info.Name != "Home" {
		t.Fatalf("recovered, the network is called %q", fresh.Info.Name)
	}
	// Records that reach the relay after the recovery give it later.
	fresh.Info.Name = ""
	if name, err := fresh.LearnName(); err != nil || name != "Home" || fresh.Info.Name != "Home" {
		t.Fatalf("learnt the name %q, %v", name, err)
	}
	// Its own device record carries the name on, for the next recovery.
	if _, err := fresh.PullRecords(ctx, 0); err != nil {
		t.Fatal(err)
	}
	if _, err := server.PullRecords(ctx, 0); err != nil {
		t.Fatal(err)
	}
	if got := server.devices()[fresh.Info.Device].Network; got != "Home" {
		t.Fatalf("the recovered kakel's device record names the network %q", got)
	}
	if names := fresh.Names(); names[server.Info.Device] != "server" {
		t.Fatalf("the config read back names %v", names)
	}
	// The server follows the new roster.
	if _, err := server.Pull(ctx); err != nil {
		t.Fatal(err)
	}
	// The old code is spent: the relay no longer lets it in.
	if _, _, err := recoverThrough(ctx, t.TempDir(), recoverRequest{Relay: tr.rl, Code: code, DeviceName: "again", Admin: adminKey(t)}); err == nil {
		t.Fatal("the old code recovered again")
	}
	// The fresh kakel, an admin now, adds a kakel.
	join(t, fresh, freshAdmin, network.RoleAdmin, "new desktop")
}

// A kakel that joins as an admin holds an admin key of its own, which
// the roster names once it is approved, and with which it adds kakels
// itself. A server's join adds no admin key.
func TestAnAdminJoinsWithItsOwnAdminKey(t *testing.T) {
	tr := startRelay(t)
	laptop, _, admin := create(t, tr)
	desktop, own := joinAdmin(t, laptop, admin, "desktop")
	if desktop.Info.AdminItem != "item-desktop" {
		t.Fatalf("the desktop keeps its admin key in item %q", desktop.Info.AdminItem)
	}
	r, err := desktop.Roster()
	if err != nil {
		t.Fatal(err)
	}
	if !r.IsAdminKey(own.Public().(ed25519.PublicKey)) || len(r.Admins) != 2 {
		t.Fatalf("the roster's admins after the desktop joined: %d, its own key named %v",
			len(r.Admins), r.IsAdminKey(own.Public().(ed25519.PublicKey)))
	}
	// The desktop adds a server with its own key; a server adds none.
	join(t, desktop, own, network.RoleServer, "server")
	if r, err = desktop.Roster(); err != nil || len(r.Admins) != 2 || len(r.Devices) != 3 {
		t.Fatalf("after the server joined: %+v, %v", r, err)
	}
	// A kakel holding no admin key is told an admin invite is not for it.
	inv, err := laptop.Invite(ctxOf(t), network.RoleAdmin, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Join(ctxOf(t), t.TempDir(), JoinRequest{Link: inv.Link, DeviceName: "nas"}, time.Now()); !errors.Is(err, ErrServerInvite) {
		t.Fatalf("a join with no admin key = %v", err)
	}
}

// Two admins approving at the same moment both get their kakel in: the
// one second fetches the other's version and signs again on top.
func TestTwoAdminsApproveAtOnce(t *testing.T) {
	tr := startRelay(t)
	laptop, _, admin := create(t, tr)
	desktop, own := joinAdmin(t, laptop, admin, "desktop")
	ctx := ctxOf(t)
	open := func(by *Member, name string) (*Member, network.Enrolment) {
		inv, err := by.Invite(ctx, network.RoleServer, time.Now())
		if err != nil {
			t.Fatal(err)
		}
		k, _ := enrol(t, inv, name)
		e, ok, err := by.Enrolment(ctx, inv.Invite.ID(), time.Now())
		if err != nil || !ok {
			t.Fatalf("no enrolment: %v, %v", ok, err)
		}
		return k, e
	}
	nas, nasE := open(laptop, "nas")
	pi, piE := open(desktop, "pi")
	// The laptop signs; before it pushes, the desktop is first.
	once := false
	beforeApprovePush = func() {
		if once {
			return
		}
		once = true
		beforeApprovePush = nil
		if err := desktop.Approve(ctx, piE, own); err != nil {
			t.Errorf("the desktop's approval: %v", err)
		}
	}
	t.Cleanup(func() { beforeApprovePush = nil })
	if err := laptop.Approve(ctx, nasE, admin); err != nil {
		t.Fatalf("the laptop's approval, second: %v", err)
	}
	for _, k := range []*Member{nas, pi} {
		if ok, err := k.Approved(ctx); !ok || err != nil {
			t.Fatalf("%s not approved: %v, %v", k.Info.DeviceName, ok, err)
		}
	}
	if r, err := laptop.Roster(); err != nil || len(r.Devices) != 4 {
		t.Fatalf("the roster: %+v, %v", r, err)
	}
}

// A kakel the roster lists whose key the relay never got is not given
// up on: the next refresh of an admin kakel wraps the key for it.
func TestAMissingKeyIsSentOnTheNextRefresh(t *testing.T) {
	tr := startRelay(t)
	laptop, _, admin := create(t, tr)
	ctx := ctxOf(t)
	inv, err := laptop.Invite(ctx, network.RoleServer, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	nas, _ := enrol(t, inv, "nas")
	e, _, err := laptop.Enrolment(ctx, inv.Invite.ID(), time.Now())
	if err != nil {
		t.Fatal(err)
	}
	// The roster goes; the key push is lost.
	c, err := laptop.Client()
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	sr, r, _, err := laptop.signApproval(ctx, c, e, admin, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.PushRosters(ctx, relay.RosterPush{Base: r.Version, Rosters: []network.SignedRoster{sr}}); err != nil {
		t.Fatal(err)
	}
	if ok, err := nas.Approved(ctx); ok || err != nil {
		t.Fatalf("approved with no key: %v, %v", ok, err)
	}
	late := time.Unix(nas.Info.Joining.Expires, 0).Add(2 * time.Hour)
	if nas.GaveUp(late) {
		t.Fatal("a kakel in the roster gave up waiting for its key")
	}
	if sent, err := laptop.MendKeys(ctx); !sent || err != nil {
		t.Fatalf("MendKeys = %v, %v", sent, err)
	}
	if sent, err := laptop.MendKeys(ctx); sent || err != nil {
		t.Fatalf("MendKeys again = %v, %v: nothing was missing", sent, err)
	}
	if ok, err := nas.Approved(ctx); !ok || err != nil {
		t.Fatalf("not approved once the key went: %v, %v", ok, err)
	}
}

// The admin key's vault item is in member.json from the start.
func TestCreateKeepsTheAdminItem(t *testing.T) {
	tr := startRelay(t)
	root := t.TempDir()
	if _, _, err := Create(ctxOf(t), root, CreateRequest{Name: "Home", DeviceName: "laptop", Relay: tr.rl, Claim: tr.claim,
		Admin: adminKey(t), AdminItem: "item-1"}); err != nil {
		t.Fatal(err)
	}
	m, err := Find(root)
	if err != nil || m == nil || m.Info.AdminItem != "item-1" {
		t.Fatalf("Find = %+v, %v", m, err)
	}
}

// loseFirstAnswer has Create's first push land on the relay with its
// answer lost, and then runs then.
func loseFirstAnswer(t *testing.T, then func()) {
	t.Helper()
	was := pushFirst
	t.Cleanup(func() { pushFirst = was })
	pushFirst = func(c *relay.NetworkClient, ctx context.Context, p relay.RosterPush) (uint64, error) {
		if _, err := was(c, ctx, p); err != nil {
			t.Errorf("the push itself failed: %v", err)
		}
		then()
		return 0, errors.New("connection reset by peer")
	}
}

// A push whose answer is lost, to a relay that holds the roster after
// all, is a network made.
func TestCreateWithALostAnswerAsksAgain(t *testing.T) {
	tr := startRelay(t)
	loseFirstAnswer(t, func() {})
	m, code, err := Create(ctxOf(t), t.TempDir(), CreateRequest{Name: "Home", DeviceName: "laptop", Relay: tr.rl, Claim: tr.claim, Admin: adminKey(t)})
	if err != nil || m == nil || code == (network.RecoveryCode{}) {
		t.Fatalf("Create = %v, %v, %v", m, code, err)
	}
}

// A push whose answer is lost, to a relay that then goes away, keeps
// the network and its code: the relay may hold it, its claim spent.
func TestCreateKeepsANetworkTheRelayMayHold(t *testing.T) {
	tr := startRelay(t)
	was := holdsWithin
	holdsWithin = 2 * time.Second
	t.Cleanup(func() { holdsWithin = was })
	loseFirstAnswer(t, tr.stop)
	root := t.TempDir()
	m, code, err := Create(ctxOf(t), root, CreateRequest{Name: "Home", DeviceName: "laptop", Relay: tr.rl, Claim: tr.claim, Admin: adminKey(t)})
	if err == nil || !strings.Contains(err.Error(), "couldn't tell") {
		t.Fatalf("Create said %v", err)
	}
	if m == nil || code == (network.RecoveryCode{}) {
		t.Fatalf("Create kept %v, code %v", m, code)
	}
	if found, err := Find(root); found == nil || err != nil {
		t.Fatalf("nothing kept on disk: %v, %v", found, err)
	}
}
