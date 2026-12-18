package app

import (
	"bytes"
	"errors"
	"log"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/marrasen/kakel/internal/keyseal"
	"github.com/marrasen/kakel/netmember"
	"github.com/marrasen/kakel/network"
	"github.com/marrasen/kakel/relay"
)

// hubLineIn is the hub's line in what kakel printed, "" for none.
var hubLineIn = regexp.MustCompile(`kakelhub1\.\S+`)

// serveHubApp is kakel -serve -hub on a free port, with no network, and
// what it printed.
func serveHubApp(t *testing.T) (*app, *lockedBuf) {
	t.Helper()
	if os.Geteuid() == 0 {
		t.Skip("the hub's WireGuard must run as a normal user")
	}
	was := keyseal.Off
	keyseal.Off = true
	t.Cleanup(func() { keyseal.Off = was })
	wasEvery := hubClaimEvery
	hubClaimEvery = 20 * time.Millisecond
	t.Cleanup(func() { hubClaimEvery = wasEvery })
	withFakeAwake(t)
	s, _ := freshApp(t)
	out := &lockedBuf{}
	s.out = out
	port, err := pickHubPort()
	if err != nil {
		t.Fatal(err)
	}
	s.opts.serve = serveOptions{on: true, hub: port, hubName: "home.example.net"}
	t.Cleanup(s.hubClose)
	if err := s.serveAsAsked(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.stopServing() })
	return s, out
}

// kakel -serve -hub with no network runs the hub on the port it names,
// and prints its line once: started again, it says kakel -hub-claim
// prints it, and that prints the same line. The line names the hub's
// public name, its port and the kakel's own keys, and no TCP.
func TestAServerHubPrintsItsLineOnce(t *testing.T) {
	s, out := serveHubApp(t)
	if s.hub.srv == nil || s.hub.srv.Owned() || s.hub.port != s.opts.serve.hub {
		t.Fatalf("the hub runs on %d, owned %v", s.hub.port, s.hub.srv != nil && s.hub.srv.Owned())
	}
	line := hubLineIn.FindString(out.String())
	if line == "" {
		t.Fatalf("no line printed:\n%s", out.String())
	}
	l, err := relay.ParseHubLine(line)
	if err != nil {
		t.Fatal(err)
	}
	if l.Port != s.hub.port || !slices.Equal(l.Hosts, []string{"home.example.net"}) || l.TCP || !bytes.Equal(l.Pin, s.hub.srv.Pin()) ||
		!bytes.Equal(l.Door, s.hub.srv.DoorKey()) {
		t.Fatalf("the line says %+v", l)
	}
	s.hubClose()
	s.hub.awaiting = false
	out.mu.Lock()
	out.b.Reset()
	out.mu.Unlock()
	if err := s.serveHub(); err != nil {
		t.Fatal(err)
	}
	if again := out.String(); hubLineIn.MatchString(again) || !strings.Contains(again, "kakel -hub-claim prints") {
		t.Fatalf("started again, it printed:\n%s", again)
	}
	root, _ := s.networkRoot()
	var printed bytes.Buffer
	if err := printHubClaimAt(&printed, root); err != nil {
		t.Fatal(err)
	}
	if got := hubLineIn.FindString(printed.String()); got != line {
		t.Fatalf("kakel -hub-claim printed another line:\n%s", printed.String())
	}
}

// A desktop makes the network with the line kakel -serve -hub printed:
// the hub is claimed, and the server's kakel reads the roster from its
// own hub, is one of the network's kakels, as a server and the hub's
// kakel, reaches its hub on loopback, and serves the network. Its line
// is gone: kakel -hub-claim says the hub belongs to a network.
func TestADesktopClaimsAServerHubWithItsLine(t *testing.T) {
	s, out := serveHubApp(t)
	line := hubLineIn.FindString(out.String())
	d, _ := freshApp(t)
	d.settings = mustSettings(t)
	d.handle(NetworkCreate{Name: "Home", Relay: line})
	answerNewKey(t, d, "create-pass")
	waitFor(t, d, "the network made", func() bool { return d.st.Network.In })
	if d.st.Network.Problem != "" {
		t.Fatalf("creating said %q", d.st.Network.Problem)
	}
	waitFor(t, s, "the server in the network", func() bool { return s.net.m != nil && s.net.m.Joined() })
	r, err := d.net.m.Roster()
	if err != nil {
		t.Fatal(err)
	}
	dev, in := r.Device(s.net.m.Info.Device)
	switch {
	case !in || dev.Role != network.RoleServer:
		t.Fatalf("the roster lists the server as %+v", dev)
	case len(r.Relays) != 1 || r.Relays[0].Hub == nil || r.Relays[0].Hub.Device != dev.ID || !network.MadeUp(r.Relays[0].Address):
		t.Fatalf("the hub in the roster: %+v", r.Relays)
	case !slices.Equal(r.Relays[0].Hub.Hosts, []string{"home.example.net"}) || r.Relays[0].WireGuard == nil:
		t.Fatalf("the hub in the roster: %+v", r.Relays[0])
	}
	if _, named := d.hubNamed(d.net.roster); named {
		t.Error("the desktop takes itself for the hub's kakel")
	}
	rl, named := s.hubNamed(s.net.roster)
	if !named {
		t.Fatal("the server doesn't know it runs the network's hub")
	}
	if at := s.net.m.HubAt(rl.Address); len(at) == 0 || !strings.HasPrefix(at[0], "127.0.0.1:") {
		t.Errorf("the server doesn't reach its hub on loopback: %v", at)
	}
	waitFor(t, s, "the server serving its network", func() bool { return s.serving.server != nil })
	if !strings.Contains(out.String(), "The hub was claimed") {
		t.Errorf("the claim wasn't said:\n%s", out.String())
	}
	if strings.Contains(out.String(), ".invalid") {
		t.Errorf("the hub's made-up name was printed:\n%s", out.String())
	}
	root, _ := s.networkRoot()
	if err := printHubClaimAt(&bytes.Buffer{}, root); err == nil || !strings.Contains(err.Error(), "belongs to a network") {
		t.Errorf("kakel -hub-claim of a claimed hub: %v", err)
	}
	waitFor(t, d, "the desktop to see the server", func() bool {
		d.showNetwork()
		return slices.ContainsFunc(d.st.Network.Devices, func(x NetDevice) bool { return x.ID == dev.ID })
	})
}

// A network with a hub adds a server's hub from its line, Add a hub…:
// the roster names the second hub and its kakel, which joins from it.
func TestAddAHubFromItsLine(t *testing.T) {
	d, _ := hubApp(t)
	s, out := serveHubApp(t)
	line := hubLineIn.FindString(out.String())
	d.handle(NetworkRelayAdd{Relay: line})
	waitFor(t, d, "the hub added", func() bool { return d.net.relaysAdded == 1 || d.st.Network.Problem != "" })
	if p := d.st.Network.Problem; p != "" {
		t.Fatalf("adding the hub said %q", p)
	}
	waitFor(t, s, "the server in the network", func() bool { return s.net.m != nil && s.net.m.Joined() })
	if s.net.m.Info.Network != d.net.info.Network {
		t.Fatal("the hub's kakel joined another network")
	}
	r, _ := d.net.m.Roster()
	if len(r.Relays) != 2 || r.Relays[1].Hub == nil || r.Relays[1].Hub.Device != s.net.m.Info.Device {
		t.Fatalf("relays %+v", r.Relays)
	}
	if !slices.ContainsFunc(d.st.Notices, func(n Notice) bool { return strings.HasPrefix(n.Title, "Added the hub at home.example.net") }) {
		t.Errorf("notices %+v", d.st.Notices)
	}
}

// kakel -serve -hub -install keeps the hub's settings, prints its line
// where the user is, writes the unit and starts it with systemctl, and
// prints the one sudo line when the service would stop at log out. The
// service's own start then prints no line. When systemctl fails, the
// commands are printed, and the error is said and logged.
func TestInstallStartsTheService(t *testing.T) {
	was := keyseal.Off
	keyseal.Off = true
	t.Cleanup(func() { keyseal.Off = was })
	root := netTemp(t)
	units := t.TempDir()
	var ran []string
	s := serviceSetup{exe: "/opt/kakel/kakel", unitDir: units, root: root, allowedAt: filepath.Join(t.TempDir(), "authorized_keys"),
		systemctl: func(args ...string) (string, error) { ran = append(ran, strings.Join(args, " ")); return "", nil },
		lingers:   func() (bool, error) { return false, nil }}
	opts := Options{serve: serveOptions{on: true, install: true, hub: 24873, hubName: "home.example.net"}}
	args := []string{"-serve", "-hub", "24873", "-hub-name", "home.example.net", "-install"}
	var out bytes.Buffer
	if err := installService(&out, opts, args, s); err != nil {
		t.Fatal(err)
	}
	said := out.String()
	if want := []string{"daemon-reload", "enable kakel", "restart kakel"}; !slices.Equal(ran, want) {
		t.Errorf("ran systemctl --user %q", ran)
	}
	line := hubLineIn.FindString(said)
	if line == "" || !strings.Contains(said, "sudo loginctl enable-linger") || !strings.Contains(said, "Started it") {
		t.Fatalf("the install printed:\n%s", said)
	}
	unit, err := os.ReadFile(filepath.Join(units, ServiceName))
	if err != nil || !strings.Contains(string(unit), `"-hub" "24873"`) || strings.Contains(string(unit), "-install") {
		t.Fatalf("the unit %s, %v", unit, err)
	}
	if k := loadHubKept(filepath.Join(root, "hub")); k.Port != 24873 || !slices.Equal(k.Hosts, []string{"home.example.net"}) {
		t.Errorf("kept %+v", k)
	}
	if l, fresh, err := hubLineAt(root); err != nil || fresh || l.String() != line {
		t.Errorf("the service's start would find %v, fresh %v, %v", l.String() == line, fresh, err)
	}

	// Lingering already: no sudo line. systemctl failing: the commands,
	// and the error.
	ran = nil
	s.lingers = func() (bool, error) { return true, nil }
	s.systemctl = func(args ...string) (string, error) {
		if args[0] == "enable" {
			return "Failed to connect to bus", errors.New("exit status 1")
		}
		return "", nil
	}
	logged := &lockedBuf{}
	wasLog := log.Writer()
	log.SetOutput(logged)
	t.Cleanup(func() { log.SetOutput(wasLog) })
	out.Reset()
	err = installService(&out, opts, args, s)
	if err == nil || !strings.Contains(err.Error(), "Failed to connect to bus") {
		t.Fatalf("a failed systemctl gave %v", err)
	}
	said = out.String()
	if strings.Contains(said, "sudo") || !strings.Contains(said, "systemctl --user enable --now kakel") {
		t.Fatalf("with systemctl failing, the install printed:\n%s", said)
	}
	if !strings.Contains(logged.String(), "couldn't start the service") {
		t.Errorf("the failure wasn't logged: %q", logged.String())
	}
	if _, err := netmember.Find(root); err != nil {
		t.Fatal(err)
	}
}
