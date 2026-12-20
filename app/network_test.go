package app

import (
	"context"
	"crypto/ed25519"
	"net"
	"strings"
	"testing"
	"time"

	"github.com/marrasen/kakel/internal/keyseal"
	"github.com/marrasen/kakel/internal/testhome"
	"github.com/marrasen/kakel/netmember"
	"github.com/marrasen/kakel/network"
	"github.com/marrasen/kakel/relay"
	"github.com/marrasen/kakel/secrets"
)

// netLaptop is a network made on another kakel, with a relay of its own
// on a port, and that kakel's admin key, to make invites and approve.
type netLaptop struct {
	// of is the kakel that m is in use by, nil for none.
	of    *app
	m     *netmember.Member
	admin ed25519.PrivateKey
	code  network.RecoveryCode
	// dir is the relay's folder, and srv the relay serving from it.
	dir string
	srv *relay.NetworkServer
	// addr is where the relay listens.
	addr string
}

func startNetLaptop(t *testing.T) netLaptop {
	t.Helper()
	return startNetLaptopBehind(t, func(addr string) string { return addr })
}

// startNetLaptopBehind is startNetLaptop with the relay reached at what
// behind makes of its own address, as a proxy in front of it.
func startNetLaptopBehind(t *testing.T, behind func(addr string) string) netLaptop {
	t.Helper()
	was := keyseal.Off
	keyseal.Off = true
	t.Cleanup(func() { keyseal.Off = was })
	dir := testhome.Dir(t)
	claim, err := relay.NewNetworkClaim(dir)
	if err != nil {
		t.Fatal(err)
	}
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
	admin, err := netmember.NewAdminKey()
	if err != nil {
		t.Fatal(err)
	}
	addr := behind(ln.Addr().String())
	m, code, err := netmember.Create(t.Context(), netTemp(t), netmember.CreateRequest{Name: "Home", DeviceName: "laptop",
		Relay: network.Relay{Address: addr, Pin: s.Pin()}, Claim: claim, Admin: admin})
	if err != nil {
		t.Fatal(err)
	}
	return netLaptop{m: m, admin: admin, code: code, dir: dir, srv: s, addr: addr}
}

func (l netLaptop) invite(t *testing.T, role network.Role) netmember.Invited {
	t.Helper()
	var inv netmember.Invited
	if err := l.turn(t.Context(), func(ctx context.Context) (err error) {
		inv, err = l.m.Invite(ctx, role, time.Now())
		return err
	}); err != nil {
		t.Fatal(err)
	}
	return inv
}

// turn runs do while no step of l's own kakel uses its network, as each of
// that kakel's steps does.
func (l netLaptop) turn(ctx context.Context, do func(ctx context.Context) error) error {
	if l.of == nil {
		return do(ctx)
	}
	return l.of.net.mu.DoNow(ctx, do)
}

func (l netLaptop) enrolment(ctx context.Context, id string) (e network.Enrolment, ok bool, err error) {
	err = l.turn(ctx, func(ctx context.Context) (err error) {
		e, ok, err = l.m.Enrolment(ctx, id, time.Now())
		return err
	})
	return e, ok, err
}

func (l netLaptop) approve(ctx context.Context, e network.Enrolment) error {
	return l.turn(ctx, func(ctx context.Context) error { return l.m.Approve(ctx, e, l.admin) })
}

// netApp is the program side of a kakel with an SSH key and no network.
func netApp(t *testing.T) *app {
	t.Helper()
	a, _ := secretsApp(t)
	a.networkAt = netTemp(t)
	ctx, cancel := context.WithCancel(t.Context())
	a.ctx = ctx
	// The waits for approval end with the test, before its folders go.
	t.Cleanup(cancel)
	return a
}

// netTemp is a folder for a kakel's network, gone with the test. What the
// kakel still did as the test ended, as a sync, may write one more file
// there after its context is cancelled: see testhome.Dir.
func netTemp(t *testing.T) string {
	t.Helper()
	return testhome.Dir(t)
}

// A kakel://network link never joins by itself: it fills the Join form
// and asks, naming the network and its relay. Only a yes joins.
func TestANetworkLinkAsksBeforeJoining(t *testing.T) {
	l := startNetLaptop(t)
	a := netApp(t)
	inv := l.invite(t, network.RoleAdmin)
	a.takeNetworkJoin(Options{networkJoin: inv.Link})
	if a.st.Network.JoinInvite != inv.Link || a.st.Network.JoinFills == 0 {
		t.Fatalf("the Join form was given %q", a.st.Network.JoinInvite)
	}
	answer(t, a, "Join the network Home at relay 127.0.0.1?", false)
	// Some time for anything that would join to do it.
	waitFor(t, a, "a moment", func() bool { time.Sleep(50 * time.Millisecond); return true })
	if a.net.m != nil || a.st.Network.Joining {
		t.Fatal("a link joined with the question answered no")
	}
	if m, err := netmember.Find(a.networkAt); m != nil || err != nil {
		t.Fatalf("a link left a network on disk: %+v, %v", m, err)
	}
	a.takeNetworkJoin(Options{networkJoin: inv.Link})
	answer(t, a, "Join the network Home at relay 127.0.0.1?", true)
	answer(t, a, "No secrets yet", true)
	waitFor(t, a, "the join", func() bool { return a.st.Network.Joining })
}

// Typed with -network-join, an invite joins at once; a link handed in
// the same words to -join asks first.
func TestOnlyATypedNetworkJoinJoinsAtOnce(t *testing.T) {
	link := "kakel://network?v=1&invite=x"
	o, err := ParseOptions([]string{"-network-join", link})
	if err != nil || o.networkJoin != link || !o.networkTyped {
		t.Fatalf("-network-join: %+v, %v", o, err)
	}
	o, err = ParseOptions([]string{"-join", link})
	if err != nil || o.networkJoin != link || o.networkTyped {
		t.Fatalf("-join with a network link: %+v, %v", o, err)
	}
}

// A laptop or desktop joins with an admin key of its own, kept in its
// secrets: approved, the roster names it, and this kakel can add kakels.
func TestAJoiningLaptopGetsItsOwnAdminKey(t *testing.T) {
	l := startNetLaptop(t)
	a := netApp(t)
	inv := l.invite(t, network.RoleAdmin)
	a.handle(NetworkJoin{Invite: inv.Link})
	answer(t, a, "No secrets yet", true)
	waitFor(t, a, "the join", func() bool { return a.st.Network.Joining })
	item := a.net.info.AdminItem
	if item == "" {
		t.Fatal("the join made no admin key")
	}
	raw, err := a.secrets.Secret(item)
	if err != nil {
		t.Fatal(err)
	}
	own, err := decodeAdmin(raw)
	if err != nil {
		t.Fatal(err)
	}
	e, ok, err := l.enrolment(t.Context(), inv.Invite.ID())
	if err != nil || !ok {
		t.Fatalf("no enrolment: %v, %v", ok, err)
	}
	if !e.Admin.Equal(own.Public()) {
		t.Fatal("the enrolment carries another admin key than the one in the secrets")
	}
	if err := l.approve(t.Context(), e); err != nil {
		t.Fatal(err)
	}
	waitFor(t, a, "the approval", func() bool { return a.st.Network.In })
	r, err := a.net.m.Roster()
	if err != nil || !r.IsAdminKey(own.Public().(ed25519.PublicKey)) {
		t.Fatalf("the roster doesn't name this kakel's admin key: %v", err)
	}
	if !a.st.Network.Admin {
		t.Fatal("Settings › Network says this kakel holds no admin key")
	}
}

// A join cancelled, or one that fails, takes its admin key out of the
// secrets again. A server's join makes none.
func TestAJoinThatEndsTakesItsAdminKeyOut(t *testing.T) {
	l := startNetLaptop(t)
	a := netApp(t)
	a.handle(NetworkJoin{Invite: l.invite(t, network.RoleAdmin).Link})
	answer(t, a, "No secrets yet", true)
	waitFor(t, a, "the join", func() bool { return a.st.Network.Joining })
	a.handle(NetworkCancelJoin{})
	waitFor(t, a, "the join let go", func() bool { return !a.st.Network.Joining })
	if n := adminItems(t, a); n != 0 {
		t.Fatalf("%d admin keys left in the secrets after cancelling", n)
	}
	// A used invite fails: the key made for it goes.
	used := l.invite(t, network.RoleAdmin)
	other := netApp(t)
	other.handle(NetworkJoin{Invite: used.Link})
	answer(t, other, "No secrets yet", true)
	waitFor(t, other, "the other join", func() bool { return other.st.Network.Joining })
	a.handle(NetworkJoin{Invite: used.Link})
	waitFor(t, a, "the join refused", func() bool { return a.st.Network.Problem != "" })
	if !strings.Contains(a.st.Network.Problem, "used already") {
		t.Fatalf("the problem is %q", a.st.Network.Problem)
	}
	if n := adminItems(t, a); n != 0 {
		t.Fatalf("%d admin keys left in the secrets after a failed join", n)
	}
	// A server: no admin key at all.
	srv := netApp(t)
	srv.handle(NetworkJoin{Invite: l.invite(t, network.RoleServer).Link})
	waitFor(t, srv, "the server's join", func() bool { return srv.st.Network.Joining })
	if srv.secrets != nil && srv.secrets.Exists() {
		t.Fatal("a server's join started the secrets")
	}
}

func adminItems(t *testing.T, a *app) int {
	t.Helper()
	items, err := a.secrets.Items()
	if err != nil {
		t.Fatal(err)
	}
	n := 0
	for _, it := range items {
		if it.Kind == secrets.NetworkAdminKey {
			n++
		}
	}
	return n
}

// The approve dialog shows the name another kakel chose without the
// characters that could make it read as something else, and short.
func TestCleanNameDropsControlAndBidi(t *testing.T) {
	if got := cleanName("desk\u202etop\x1b[31m\n", 40); got != "desktop[31m" {
		t.Fatalf("cleanName = %q", got)
	}
	if got := cleanName(strings.Repeat("a", 60), 40); got != strings.Repeat("a", 40)+"…" {
		t.Fatalf("a long name = %q", got)
	}
}

// The network admin key is neither edited nor typed: kakel made it, and
// the roster names it.
func TestTheAdminKeyIsNotEditedOrTyped(t *testing.T) {
	a, _ := secretsApp(t)
	startVault(t, a)
	a.handle(PutSecret{Name: "Network admin key: Home", Kind: secrets.NetworkAdminKey, Value: "ed25519:x"})
	id := a.st.Secrets.Items[0].ID
	a.handle(EditSecret{ID: id})
	if len(a.secretEditing) != 0 {
		t.Fatal("the admin key went to a form to edit")
	}
	if n := a.st.Notices[len(a.st.Notices)-1]; n.Title != "The network admin key can't be edited" {
		t.Fatalf("editing said %+v", n)
	}
	a.handle(TypeSecret{ID: id, Into: "p1"})
	if n := a.st.Notices[len(a.st.Notices)-1]; n.Title != "The network admin key isn't typed" {
		t.Fatalf("typing said %+v", n)
	}
}

// A recovery that couldn't reach a relay names it, and says a kakel
// removed only there may be back.
func TestARecoveryNamesTheRelaysItCouldNotReach(t *testing.T) {
	one := recoveredUnreached([]string{"picard.example:45923"})
	if !strings.Contains(one, "the relay at picard.example:45923,") || !strings.Contains(one, "may be back in your network") {
		t.Errorf("one relay: %q", one)
	}
	two := recoveredUnreached([]string{"home.example:7443", "picard.example:45923"})
	if !strings.Contains(two, "the relays at home.example:7443, picard.example:45923,") {
		t.Errorf("two relays: %q", two)
	}
}

// An invite pasted into the launcher, as its link or its one line, is a
// line that names the network and its relay; anything else is none.
func TestTheLauncherOffersToJoinANetwork(t *testing.T) {
	l := startNetLaptop(t)
	inv := l.invite(t, network.RoleAdmin)
	for text, title := range map[string]string{
		inv.Link:                               "Join Home",
		"  " + inv.Link + "\n":                 "Join Home",
		inv.Invite.String():                    "Join Network",
		"kakel://network?v=9&invite=abc":       "Join Network",
		"kakelnet9." + strings.Repeat("A", 80): "Join Network",
	} {
		line, ok := NetworkJoinLine(text)
		if !ok || line.Title != title || line.Kind != "network" {
			t.Fatalf("%q offers %+v, %v; want %q", text, line, ok, title)
		}
	}
	if line, _ := NetworkJoinLine(inv.Link); line.Note != "through 127.0.0.1" {
		t.Fatalf("the line's note is %q", line.Note)
	}
	for _, text := range []string{"", "home", "kakel://network?v=1", "kakelnetwork", "https://relay.example.com/s/abc"} {
		if line, ok := NetworkJoinLine(text); ok {
			t.Fatalf("%q offers %+v", text, line)
		}
	}
}

// Picked in the launcher, the invite joins as Join in Settings › Network
// does, and that page shows it in its Join form. A kakel in a network
// already says so in a notice.
func TestTheLauncherJoinsANetwork(t *testing.T) {
	l := startNetLaptop(t)
	a := netApp(t)
	inv := l.invite(t, network.RoleAdmin)
	a.handleLaunch(NetworkJoin{Invite: inv.Link})
	if a.st.SettingsTab != SettingsTabNetwork {
		t.Fatalf("the launcher's join showed Settings at %q", a.st.SettingsTab)
	}
	if a.st.Network.JoinInvite != inv.Link || a.st.Network.JoinFills == 0 {
		t.Fatalf("the Join form was given %q", a.st.Network.JoinInvite)
	}
	answer(t, a, "No secrets yet", true)
	waitFor(t, a, "the join", func() bool { return a.st.Network.Joining })
	if _, ok, err := l.enrolment(t.Context(), inv.Invite.ID()); err != nil || !ok {
		t.Fatalf("the laptop has no enrolment from the launcher's join: %v, %v", ok, err)
	}

	n := len(a.st.Notices)
	a.handleLaunch(NetworkJoin{Invite: l.invite(t, network.RoleAdmin).Link})
	if len(a.st.Notices) != n+1 || a.st.Notices[n].Title != "Couldn't join the network" {
		t.Fatalf("a second join gave the notices %+v", a.st.Notices[n:])
	}
}

// The invite a join waits with, given again after it ran out, is the
// same invite: kakel says nothing about an earlier one.
func TestTheSameInviteRunOutIsNotAnEarlierOne(t *testing.T) {
	inv := network.Invite{Network: strings.Repeat("ab", 16), Relays: []network.Relay{{Address: "relay.example.net:7443"}},
		RosterHash: make([]byte, 32), Role: network.RoleServer, Secret: make([]byte, 32), Expires: time.Now().Add(-time.Hour).Unix()}
	if _, err := network.ParseInvite(inv.String()); err != nil {
		t.Fatalf("the test invite doesn't parse: %v", err)
	}
	m := &netmember.Member{Info: netmember.Info{Joining: &netmember.Joining{Invite: inv.String(), Expires: inv.Expires}}}
	var out strings.Builder
	sayOtherInvite(&out, m, inv.String())
	if out.Len() != 0 {
		t.Fatalf("the same invite, run out, said: %q", out.String())
	}
	other := inv
	other.Secret = append(make([]byte, 31), 1)
	sayOtherInvite(&out, m, other.String())
	if !strings.Contains(out.String(), "earlier invite") {
		t.Fatalf("another invite said: %q", out.String())
	}
}
