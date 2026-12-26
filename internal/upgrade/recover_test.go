package upgrade_test

import (
	"bufio"
	"bytes"
	"errors"
	"io"
	"net"
	"os"
	"os/exec"
	"regexp"
	"strconv"
	"testing"
	"time"

	"github.com/marrasen/kakel/internal/keyseal"
	"github.com/marrasen/kakel/internal/testport"
	"github.com/marrasen/kakel/netmember"
	"github.com/marrasen/kakel/network"
	"github.com/marrasen/kakel/relay"
)

// rescueOf starts a recovery with the code on a new computer.
func rescueOf(t *testing.T, code string) *netmember.Rescue {
	t.Helper()
	c, err := network.ParseRecoveryCode(code)
	if err != nil {
		t.Fatal(err)
	}
	r, err := netmember.NewRescue(t.TempDir(), "fresh", c, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { r.Stop() })
	return r
}

// rescueHub runs the hub of r at at, with the door key of the old one, and is
// how the network will name it.
func rescueHub(t *testing.T, r *netmember.Rescue, at string, door []byte) (*relay.NetworkServer, network.Relay) {
	t.Helper()
	srv, err := relay.NewNetworkServer(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = srv.Close() })
	if err := srv.Gather(r.Gathering()); err != nil {
		t.Fatal(err)
	}
	bound, err := srv.StartHub(at, door)
	if err != nil {
		t.Fatal(err)
	}
	_, p, err := net.SplitHostPort(bound.String())
	if err != nil {
		t.Fatal(err)
	}
	port, _ := strconv.Atoi(p)
	rl := network.Relay{Address: network.HubAddress(), Pin: srv.Pin(), Hub: &network.Hub{Port: port, Hosts: []string{"127.0.0.1"}}}
	if key, ok := srv.WireGuardKey(); ok {
		rl.WireGuard = &network.RelayWG{Key: key[:], Port: port}
	}
	return srv, rl
}

// signs has r's user keep everybody but gone, with srv as the hub.
func signs(t *testing.T, r *netmember.Rescue, srv *relay.NetworkServer, rl network.Relay, door []byte, gone ...string) *netmember.Member {
	t.Helper()
	was, err := r.Member().Roster()
	if err != nil {
		t.Fatal(err)
	}
	old := was.Relays[0].Address
	look, err := r.Look(ctx(t), old)
	if err != nil {
		t.Fatal(err)
	}
	look.Drop(gone...)
	admin, err := netmember.NewAdminKey()
	if err != nil {
		t.Fatal(err)
	}
	rl.Hub.Device = r.Member().Info.Device
	m, _, err := r.Sign(ctx(t), netmember.RescueSign{Look: look, Admin: admin, Old: old, Hub: rl, Door: door})
	if err != nil {
		t.Fatal(err)
	}
	if err := m.FoundHub(srv); err != nil {
		t.Fatal(err)
	}
	m.SetHubAt(rl.Address, []string{net.JoinHostPort("127.0.0.1", strconv.Itoa(rl.Hub.Port))})
	if err := m.FillHub(ctx(t), rl); err != nil {
		t.Fatal(err)
	}
	return m
}

func oldNetworks(t *testing.T) {
	t.Helper()
	if testing.Short() {
		t.Skip("builds the released kakel")
	}
	if os.Geteuid() == 0 {
		t.Skip("the relay's WireGuard must run as a normal user: run the tests as one")
	}
	keyseal.Off = true
	t.Setenv("KAKEL_KEYSEAL", "off")
}

// A network made by beta.31, its relay still that release: a kakel that is
// updated keeps what a recovery needs at its next sync, with nothing for its
// user to do, and the backup file it saves brings the network back with the
// code of the old sheet, once everything is lost.
func TestRecoverANetworkOfBeta31(t *testing.T) {
	oldNetworks(t)
	rootA, rootB := t.TempDir(), t.TempDir()
	var at struct{ Addr, Fingerprint, Claim string }
	gone := beta31.start(t, &at, "relay", t.TempDir(), "127.0.0.1:0")
	var made struct{ Code string }
	beta31.run(t, &made, "create", rootA, at.Addr, at.Fingerprint, at.Claim)
	joinOld(t, beta31, rootA, rootB)
	beta31.run(t, nil, "sync", rootB)

	b := open(t, rootB)
	syncAll(t, b)
	if !b.CanRecover() {
		t.Fatal("updated and synced, the desktop lacks what a recovery needs")
	}
	if !b.Sheet().Unknown {
		t.Error("the sheet of an older kakel isn't said to be old")
	}
	file, err := b.Backup()
	if err != nil {
		t.Fatal(err)
	}
	_ = gone.Process.Kill()
	_ = gone.Wait()

	r := rescueOf(t, made.Code)
	if err := r.TakeFile(file); err != nil {
		t.Fatal(err)
	}
	door := relay.NewDoorKey()
	srv, rl := rescueHub(t, r, "127.0.0.1:0", door)
	was := open(t, rootA).Info.Device
	m := signs(t, r, srv, rl, door, was)
	now, err := m.Roster()
	if err != nil {
		t.Fatal(err)
	}
	if _, in := now.Device(was); in || len(now.Devices) != 2 || m.Info.Name != "Home" {
		t.Errorf("recovered, the network %q is of %d kakels, the lost one in it: %v", m.Info.Name, len(now.Devices), in)
	}
}

// The relay still runs, and is that of beta.31: it gives who is in the network
// before this computer is, but none of the names, and that is said, so that the
// list of who stays can say why (app.recoverListWords).
func TestAnOldRelayGivesNoNames(t *testing.T) {
	oldNetworks(t)
	rootA, rootB := t.TempDir(), t.TempDir()
	var at struct{ Addr, Fingerprint, Claim string }
	beta31.start(t, &at, "relay", t.TempDir(), "127.0.0.1:0")
	var made struct{ Code string }
	beta31.run(t, &made, "create", rootA, at.Addr, at.Fingerprint, at.Claim)
	joinOld(t, beta31, rootA, rootB)
	beta31.run(t, nil, "sync", rootB)

	pin, err := relay.ParseFingerprint(at.Fingerprint)
	if err != nil {
		t.Fatal(err)
	}
	r := rescueOf(t, made.Code)
	if err := r.TakeRelay(ctx(t), network.Relay{Address: at.Addr, Pin: pin}, nil); err != nil {
		t.Fatal(err)
	}
	now, err := r.Member().Roster()
	if err != nil {
		t.Fatal(err)
	}
	if len(now.Devices) != 2 {
		t.Errorf("the list is of %d kakels", len(now.Devices))
	}
	// Its own name this computer knows.
	if st, names := r.State(), r.Member().Names(); names[r.Member().Info.Device] == "" || len(names) != 1 || len(st.Nameless) != 1 {
		t.Errorf("with the names %v, the recovery says that these gave none: %v", names, st.Nameless)
	}
}

// A network made by beta.32 with its hub at home: everything is lost but a
// kakel that was updated once and synced. The sheet alone brings it back.
func TestRecoverANetworkOfBeta32(t *testing.T) {
	oldNetworks(t)
	rootA, rootB := t.TempDir(), t.TempDir()
	hub, line := beta32Hub(t)
	var made struct{ Code string }
	beta32.run(t, &made, "createhub", rootA, line)
	joinOld(t, beta32, rootA, rootB)
	beta32.run(t, nil, "sync", rootB)

	b := open(t, rootB)
	syncAll(t, b)
	if !b.CanRecover() {
		t.Fatal("updated and synced, the kakel left lacks what a recovery needs")
	}
	said, err := relay.ParseClaimLine(line)
	if err != nil {
		t.Fatal(err)
	}
	_ = hub.Process.Kill()
	_ = hub.Wait()

	r := rescueOf(t, made.Code)
	srv, rl := rescueHub(t, r, "127.0.0.1:"+strconv.Itoa(said.Port), said.Door)
	_, _ = b.AskNewHubs(ctx(t))
	if st := r.State(); !st.Found || st.Name != "Home" || len(st.From) != 1 {
		t.Fatalf("after the kakel left called: %+v", st)
	}
	m := signs(t, r, srv, rl, said.Door, open(t, rootA).Info.Device)
	if took, err := b.AskNewHubs(ctx(t)); err != nil || !took {
		t.Fatalf("the kakel left doesn't follow: %v, %v", took, err)
	}
	syncAll(t, b)
	x, err := b.Roster()
	if err != nil {
		t.Fatal(err)
	}
	if y, err := m.Roster(); err != nil || x.Version != y.Version || len(x.Devices) != 2 {
		t.Errorf("the kakel left is at version %d with %d kakels: %v", x.Version, len(x.Devices), err)
	}
}

// joinOld has the released kakel at root b join the network of the one at a.
func joinOld(t *testing.T, rel *release, a, b string) {
	t.Helper()
	var inv struct{ Link, ID string }
	rel.run(t, &inv, "invite", a, "admin")
	joined := make(chan error, 1)
	go func() { joined <- rel.try(t, nil, "join", b, inv.Link) }()
	rel.run(t, nil, "approve", a, inv.ID)
	if err := <-joined; err != nil {
		t.Fatalf("the old desktop joins: %v", err)
	}
}

// beta32Hub runs the hub of beta.32, and is its claim line.
func beta32Hub(t *testing.T) (*exec.Cmd, string) {
	t.Helper()
	// A test starts a hub of its own on this one's port once it is gone, so
	// the port is one the system hands out to nobody by itself meanwhile.
	cmd := exec.Command(beta32.program(t), "hub", t.TempDir(), testport.Local(testport.UDP(t)))
	cmd.Env = append(os.Environ(), "KAKEL_KEYSEAL=off")
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
	})
	found := make(chan string, 1)
	go func() {
		at := regexp.MustCompile(`kakel-claim [^\n]+`)
		in := bufio.NewScanner(out)
		for in.Scan() {
			if line := at.FindString(in.Text()); line != "" {
				found <- line
				break
			}
		}
		_, _ = io.Copy(io.Discard, out)
	}()
	select {
	case line := <-found:
		return cmd, line
	case <-time.After(20 * time.Second):
		t.Fatal("the hub of beta.32 printed no claim line")
		return nil, ""
	}
}

// The hub that still runs is beta.32's, and gives no records before this computer
// is in. A list that leaves it out isn't signed, as the names and all else that
// the network keeps would go with it, unless its user was told. With it ticked
// all of that comes.
func TestAnOldHubIsKeptUntilItHandedOver(t *testing.T) {
	oldNetworks(t)
	rootA, rootB := t.TempDir(), t.TempDir()
	_, line := beta32Hub(t)
	var made struct{ Code string }
	beta32.run(t, &made, "createhub", rootA, line)
	joinOld(t, beta32, rootA, rootB)
	beta32.run(t, nil, "sync", rootB)
	said, err := relay.ParseClaimLine(line)
	if err != nil {
		t.Fatal(err)
	}
	r := rescueOf(t, made.Code)
	found, err := r.TakeHub(ctx(t), network.SheetFacts{Name: "Home", Hosts: []string{"127.0.0.1"}, Port: said.Port, Door: said.Door})
	if !found {
		t.Fatal(err)
	}
	st := r.State()
	if len(st.Holding) != 1 || !bytes.Equal(st.Holding[0], st.Through.Pin) {
		t.Fatalf("the hub didn't hand its records over, and these are said to hold some: %d", len(st.Holding))
	}
	_, rl := rescueHub(t, r, "127.0.0.1:0", said.Door)
	rl.Hub.Device = r.Member().Info.Device
	look, err := r.Look(ctx(t), "")
	if err != nil {
		t.Fatal(err)
	}
	admin, err := netmember.NewAdminKey()
	if err != nil {
		t.Fatal(err)
	}
	look.Row(st.Through.Address).Keep = false
	if out := look.Leaving(st.Holding); len(out) != 1 {
		t.Errorf("unticked, %d that hold records leave", len(out))
	}
	if _, _, err := r.Sign(ctx(t), netmember.RescueSign{Look: look, Admin: admin, Old: st.Through.Address, Hub: rl, Door: said.Door}); !errors.Is(err, netmember.ErrHoldsRecords) {
		t.Fatalf("the hub goes with all it holds: %v", err)
	}
	look.Row(st.Through.Address).Keep = true
	m, _, err := r.Sign(ctx(t), netmember.RescueSign{Look: look, Admin: admin})
	if err != nil {
		t.Fatal(err)
	}
	if names := m.Names(); len(names) < 3 || m.Info.Name != "Home" {
		t.Errorf("recovered as %q, with the names %v", m.Info.Name, names)
	}
}
