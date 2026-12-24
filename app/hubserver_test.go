package app

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log"
	"net"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/marrasen/kakel/internal/keyseal"
	"github.com/marrasen/kakel/internal/sysunit"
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
	if again := out.String(); hubLineIn.MatchString(again) || !strings.Contains(again, "it prints the line that claims it") {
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

// answerHubLine answers d's question about the hub s runs, which shows
// the hub's address, and the device key s printed with its line.
func answerHubLine(t *testing.T, d, s *app, out *lockedBuf, yes bool) {
	t.Helper()
	waitFor(t, d, "the question about the hub", func() bool { return len(d.st.Asks) > 0 })
	q := d.st.Asks[0]
	dir, _ := s.hubDir()
	keys, err := netmember.HubKeys(dir)
	if err != nil {
		t.Fatal(err)
	}
	fp := keys.Line(network.RoleServer).Fingerprint()
	if !strings.HasSuffix(q.Title, "this hub?") || len(q.Facts) != 2 || q.Facts[0].Name != "home.example.net, UDP port "+strconv.Itoa(s.hub.port) ||
		q.Facts[1].Name != fp {
		t.Fatalf("asked %+v", q)
	}
	if !strings.Contains(out.String(), "Device key:  "+fp) {
		t.Fatalf("the server printed no device key %s:\n%s", fp, out.String())
	}
	if d.net.busy == "" {
		t.Error("while it asks, the form takes another")
	}
	d.handle(AskAnswered{ID: q.ID, Yes: yes})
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
	// Enter pressed twice asks once.
	d.handle(NetworkCreate{Name: "Home", Relay: line})
	waitFor(t, d, "the question about the hub", func() bool { return len(d.st.Asks) > 0 })
	if len(d.st.Asks) != 1 {
		t.Fatalf("%d questions were asked", len(d.st.Asks))
	}
	answerHubLine(t, d, s, out, true)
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
	// A relay's claim line is refused in words that say where it goes.
	d.handle(NetworkRelayAdd{Relay: "kakel-claim udp=192.168.1.5:51820 token=abcd-efgh"})
	if p := d.st.Network.Problem; !strings.Contains(p, "only in Create a network") || strings.Contains(p, "abcd") {
		t.Fatalf("a relay's claim line said %q", p)
	}
	// No adds nothing, and the form takes another try.
	d.handle(NetworkRelayAdd{Relay: line})
	answerHubLine(t, d, s, out, false)
	waitFor(t, d, "the question gone", func() bool { return d.net.busy == "" && len(d.st.Asks) == 0 })
	if r, _ := d.net.m.Roster(); len(r.Relays) != 1 {
		t.Fatalf("with No, the roster lists %d hubs", len(r.Relays))
	}
	d.handle(NetworkRelayAdd{Relay: line})
	answerHubLine(t, d, s, out, true)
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
	s := fakeService(t, root, units, &ran)
	port, err := pickHubPort()
	if err != nil {
		t.Fatal(err)
	}
	p := strconv.Itoa(port)
	wasWall := firewallCheck
	firewallCheck = func(_ context.Context, port int, _ bool) []string {
		return []string{"let them in with: sudo ufw allow " + strconv.Itoa(port) + "/udp"}
	}
	t.Cleanup(func() { firewallCheck = wasWall })
	opts := Options{serve: serveOptions{on: true, install: true, hub: port, hubName: "home.example.net"}}
	args := []string{"-serve", "-hub", p, "-hub-name", "home.example.net", "-install"}
	var out bytes.Buffer
	if err := installService(t.Context(), &out, opts, args, s); err != nil {
		t.Fatal(err)
	}
	said := out.String()
	if want := []string{"daemon-reload", "enable kakel", "restart kakel", "is-active kakel"}; !slices.Equal(slices.Compact(ran), want) {
		t.Errorf("ran systemctl --user %q", ran)
	}
	line := hubLineIn.FindString(said)
	if line == "" || !strings.Contains(said, "sudo loginctl enable-linger") || !strings.Contains(said, "Started it") ||
		!strings.Contains(said, "sudo ufw allow "+p+"/udp") {
		t.Fatalf("the install printed:\n%s", said)
	}
	unit, err := os.ReadFile(filepath.Join(units, ServiceName))
	if err != nil || !strings.Contains(string(unit), `"-hub" "`+p+`"`) || strings.Contains(string(unit), "-install") {
		t.Fatalf("the unit %s, %v", unit, err)
	}
	if k := loadHubKept(filepath.Join(root, "hub")); k.Port != port || !slices.Equal(k.Hosts, []string{"home.example.net"}) {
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
	err = installService(t.Context(), &out, opts, args, s)
	if err == nil || !strings.Contains(err.Error(), "Failed to connect to bus") {
		t.Fatalf("a failed systemctl gave %v", err)
	}
	said = out.String()
	if strings.Contains(said, "sudo") || !strings.Contains(said, "systemctl --user enable --now kakel") {
		t.Fatalf("with systemctl failing, the install printed:\n%s", said)
	}
	// The error ends kakel, which says and logs it: once.
	if strings.Contains(said, "Failed to connect") || strings.Contains(logged.String(), "Failed to connect") {
		t.Errorf("the failure is said more than once: printed\n%s\nlogged %q", said, logged.String())
	}
	if _, err := netmember.Find(root); err != nil {
		t.Fatal(err)
	}
}

// fakeService is a computer whose systemd takes every step, and whose
// service runs on; ran is what systemctl was asked.
func fakeService(t *testing.T, root, units string, ran *[]string) serviceSetup {
	t.Helper()
	return serviceSetup{exe: "/opt/kakel/kakel", unitDir: units, root: root, allowedAt: filepath.Join(t.TempDir(), "authorized_keys"),
		systemctl: func(args ...string) (string, error) {
			*ran = append(*ran, strings.Join(args, " "))
			if args[0] == "is-active" {
				return "active\n", nil
			}
			return "", nil
		},
		lingers: func() (bool, error) { return false, nil },
		journal: func(time.Time) (string, error) { return "", nil }}
}

// logInto has the test read what is logged.
func logInto(t *testing.T) *lockedBuf {
	t.Helper()
	logged := &lockedBuf{}
	was := log.Writer()
	log.SetOutput(logged)
	t.Cleanup(func() { log.SetOutput(was) })
	return logged
}

// takenPort is a UDP port another program has.
func takenPort(t *testing.T) int {
	t.Helper()
	c, err := net.ListenPacket("udp", ":0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = c.Close() })
	return c.LocalAddr().(*net.UDPAddr).Port
}

// A service that ends as it starts is not said to be started: -install
// says why, from its log, and how to read that.
func TestInstallSaysAServiceThatEnds(t *testing.T) {
	root := netTemp(t)
	var ran []string
	s := fakeService(t, root, t.TempDir(), &ran)
	s.systemctl = func(args ...string) (string, error) {
		if args[0] == "is-active" {
			return "activating\n", errors.New("exit status 3")
		}
		return "", nil
	}
	s.journal = func(time.Time) (string, error) {
		return "kakel's hub starts\n2026/01/02 03:04:05 kakel -serve: no shell here\nkakel.service: Failed with result 'exit-code'.\n", nil
	}
	var out bytes.Buffer
	err := installService(t.Context(), &out, Options{serve: serveOptions{on: true, install: true, port: 2222}}, []string{"-serve", "-port", "2222", "-install"}, s)
	if err == nil || !strings.HasSuffix(err.Error(), "ended as it started: no shell here") {
		t.Fatalf("it said %v", err)
	}
	if said := out.String(); strings.Contains(said, "Started it") || !strings.Contains(said, "journalctl --user -u kakel") {
		t.Fatalf("it printed:\n%s", said)
	}
}

// With the hub's port taken, -install writes no unit, keeps nothing, and
// lets no key in.
func TestInstallRefusesAPortInUse(t *testing.T) {
	root, units := netTemp(t), t.TempDir()
	var ran []string
	s := fakeService(t, root, units, &ran)
	port := takenPort(t)
	var out bytes.Buffer
	err := installService(t.Context(), &out, Options{serve: serveOptions{on: true, install: true, hub: port, allow: "/nowhere.pub"}}, nil, s)
	if err == nil || !strings.Contains(err.Error(), fmt.Sprintf("UDP port %d is in use", port)) {
		t.Fatalf("it said %v", err)
	}
	if _, err := os.Stat(filepath.Join(units, ServiceName)); err == nil || len(ran) > 0 {
		t.Errorf("the unit was written: %v, and systemctl ran %q", err == nil, ran)
	}
	if k := loadHubKept(filepath.Join(root, "hub")); k.Port != 0 {
		t.Errorf("kept %+v", k)
	}
}

// Installed again, the service that has the hub's folder and its port may
// go on having them; any other kakel may not, and its hub.json stays.
func TestInstallAgainOverItsOwnService(t *testing.T) {
	root := netTemp(t)
	dir := filepath.Join(root, "hub")
	port := takenPort(t)
	if err := saveHubKept(dir, hubKept{Port: port, On: true}); err != nil {
		t.Fatal(err)
	}
	lock, err := lockHub(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { unlockHub(lock) })
	var ran []string
	s := fakeService(t, root, t.TempDir(), &ran)
	was, pid := s.systemctl, "1"
	s.systemctl = func(args ...string) (string, error) {
		if args[0] == "show" {
			return pid + "\n", nil
		}
		return was(args...)
	}
	opts := Options{serve: serveOptions{on: true, install: true, hub: port, hubName: "home.example.net"}}
	var out bytes.Buffer
	if err := installService(t.Context(), &out, opts, nil, s); !errors.Is(err, errHubLocked) {
		t.Fatalf("over another kakel's hub, it said %v", err)
	}
	if k := loadHubKept(dir); len(k.Hosts) != 0 || k.Asleep {
		t.Fatalf("another kakel's hub now keeps %+v", k)
	}
	pid = strconv.Itoa(os.Getpid())
	if err := installService(t.Context(), &out, opts, nil, s); err != nil {
		t.Fatal(err)
	}
	if k := loadHubKept(dir); !slices.Equal(k.Hosts, []string{"home.example.net"}) {
		t.Errorf("kept %+v", k)
	}
}

// -hub=0 at an install has the service run no hub any more: the hub's other
// options go too, and the rest stays.
func TestAnInstallTakesTheHubAway(t *testing.T) {
	before := []string{"-serve", "-hub-name", "home.example.net", "-hub", "24873", "-hub-tcp=false", "-show", "nas"}
	path := filepath.Join(t.TempDir(), ServiceName)
	if err := os.WriteFile(path, []byte(serviceUnit("/opt/kakel/kakel", before)), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, off := range [][]string{{"-hub=0"}, {"--hub", "0"}} {
		again := append([]string{"-serve", "-install"}, off...)
		if _, err := ParseOptions(again); err != nil {
			t.Fatalf("%q alone: %v", off, err)
		}
		args, kept, err := keptFlags(path, again)
		if err != nil {
			t.Fatal(err)
		}
		if args, kept, err = withoutHub(args, kept); err != nil {
			t.Fatal(err)
		}
		o, err := ParseOptions(unitArgs(args))
		if err != nil || o.serve.hub != 0 || o.serve.hubName != "" || o.serve.show != "nas" || !slices.Equal(kept, []string{"-show"}) {
			t.Errorf("%q leaves %q, kept %q: %v", off, args, kept, err)
		}
	}
	if _, err := ParseOptions([]string{"-serve", "-hub=0"}); err == nil {
		t.Error("a kakel that isn't installed takes port 0")
	}
	// An invite is spent once: also given as -join, the service has none.
	if u := serviceUnit("/opt/kakel/kakel", []string{"-serve", "-install", "-join", "kakel://network?invite=x"}); strings.Contains(u, "invite") {
		t.Errorf("the service joins again at each start:\n%s", u)
	}
}

// A server installed with -offer-port, -show and -relay is told, after its
// hub was taken over in another place, to type kakel -serve -install -hub-at
// <name>. That changes -hub-at: the others stay, and are named, without the
// relay's URL, which holds a secret. Given empty, one is taken away. A unit
// whose line can't be read is left as it is.
func TestAnInstallWithSomeFlagsKeepsTheServicesOthers(t *testing.T) {
	root, units := t.TempDir(), t.TempDir()
	var ran []string
	s := fakeService(t, root, units, &ran)
	install := func(args ...string) (string, error) {
		t.Helper()
		opts, err := ParseOptions(args)
		if err != nil {
			t.Fatal(err)
		}
		var out bytes.Buffer
		err = installService(t.Context(), &out, opts, args, s)
		return out.String(), err
	}
	unit := func() string {
		t.Helper()
		b, err := os.ReadFile(filepath.Join(units, ServiceName))
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	const relayURL = "https://relay.example.com/k/SECRET"
	if _, err := install("-serve", "-install", "-offer-port", "SSH=127.0.0.1:22", "-offer-port", "Web=127.0.0.1:80",
		"-show", "nas", "-relay", relayURL, "-home"); err != nil {
		t.Fatal(err)
	}
	said, err := install("-serve", "-install", "-hub-at", "robin-office.example.net")
	if err != nil {
		t.Fatal(err)
	}
	u := unit()
	for _, want := range []string{`"-hub-at" "robin-office.example.net"`, `"-offer-port" "SSH=127.0.0.1:22"`, `"-offer-port" "Web=127.0.0.1:80"`,
		`"-show" "nas"`, `"-relay" "` + relayURL + `"`, `"-home"`} {
		if !strings.Contains(u, want) {
			t.Errorf("the unit lost %s:\n%s", want, u)
		}
	}
	if strings.Contains(u, "-install") {
		t.Errorf("the unit installs again:\n%s", u)
	}
	if !strings.Contains(said, "Kept from the service before: -offer-port, -show, -relay, -home.") || strings.Contains(said, "SECRET") {
		t.Errorf("the install said:\n%s", said)
	}

	// Given again, a flag is the new one; empty or =false, it is off.
	if _, err := install("-serve", "-install", "-show=", "-offer-port=", "-home=false"); err != nil {
		t.Fatal(err)
	}
	u = unit()
	if strings.Contains(u, "nas") || strings.Contains(u, "SSH=") || !strings.Contains(u, `"-home=false"`) || !strings.Contains(u, "robin-office.example.net") {
		t.Errorf("taken away, the unit is:\n%s", u)
	}
	if opts, err := ParseOptions(unitArgsOf(t, u)); err != nil || opts.serve.show != "" || opts.serve.offers != "" || opts.serve.home {
		t.Errorf("the service starts with %+v, %v", opts.serve, err)
	}

	// One it can't read is refused, and stays.
	odd := strings.Replace(u, `"-home=false"`, `-home=false`, 1)
	if err := os.WriteFile(filepath.Join(units, ServiceName), []byte(odd), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := install("-serve", "-install", "-hub-at", "robin-cabin.example.net"); err == nil || !strings.Contains(err.Error(), "deleting it") {
		t.Errorf("over a unit it can't read, the install said %v", err)
	}
	if unit() != odd {
		t.Errorf("the unit it couldn't read was written over")
	}
}

// unitArgsOf is the flags the service of unit starts with.
func unitArgsOf(t *testing.T, unit string) []string {
	t.Helper()
	for l := range strings.SplitSeq(unit, "\n") {
		if v, ok := strings.CutPrefix(l, "ExecStart="); ok {
			w, ok := sysunit.Words(v)
			if !ok {
				t.Fatalf("ExecStart=%s", v)
			}
			return w[1:]
		}
	}
	t.Fatalf("no ExecStart in\n%s", unit)
	return nil
}

// A desktop that is its network's hub keeps its hub's settings when
// kakel -serve -hub is typed there, with -install or without: it is
// refused before anything is written, also with the desktop's kakel
// closed.
func TestAServerHubLeavesADesktopsHubAlone(t *testing.T) {
	withFakeAwake(t)
	d, _ := hubApp(t)
	root, _ := d.networkRoot()
	path := filepath.Join(root, "hub", hubFile)
	d.hubClose()
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	port, err := pickHubPort()
	if err != nil {
		t.Fatal(err)
	}
	same := func(how string, err error) {
		t.Helper()
		if err == nil || !strings.Contains(err.Error(), "laptop or desktop of its network") {
			t.Errorf("%s, it said %v", how, err)
		}
		if now, err := os.ReadFile(path); err != nil || !bytes.Equal(now, before) {
			t.Errorf("%s, the desktop's hub.json went from %s to %s (%v)", how, before, now, err)
		}
	}
	opts := serveOptions{on: true, hub: port, hubName: "other.example.net"}
	d.opts.serve, d.out = opts, &lockedBuf{}
	same("started", d.serveHub())
	if d.hub.srv != nil {
		t.Error("the hub runs")
	}
	d.opts.serve = serveOptions{}
	var ran []string
	units := t.TempDir()
	opts.install = true
	same("installed", installService(t.Context(), &bytes.Buffer{}, Options{serve: opts}, nil, fakeService(t, root, units, &ran)))
	if _, err := os.Stat(filepath.Join(units, ServiceName)); err == nil {
		t.Error("the unit was written")
	}
}

// While another kakel runs the hub, kakel -serve -hub is refused, and
// leaves its settings.
func TestAServerHubWaitsForTheLockBeforeItWrites(t *testing.T) {
	a, _ := freshApp(t)
	dir, _ := a.hubDir()
	if err := saveHubKept(dir, hubKept{Port: 24873, On: true}); err != nil {
		t.Fatal(err)
	}
	lock, err := lockHub(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { unlockHub(lock) })
	a.opts.serve, a.out = serveOptions{on: true, hub: 24999}, &lockedBuf{}
	if err := a.serveHub(); !errors.Is(err, errHubLocked) {
		t.Fatalf("it said %v", err)
	}
	if k := loadHubKept(dir); k.Port != 24873 || k.Asleep {
		t.Errorf("kept %+v", k)
	}
}

// A hub that can't start is said once: in the error kakel ends with,
// which is logged then.
func TestAServerHubThatCantStartIsSaidOnce(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("the hub's WireGuard must run as a normal user")
	}
	was := keyseal.Off
	keyseal.Off = true
	t.Cleanup(func() { keyseal.Off = was })
	a, _ := freshApp(t)
	out, logged := &lockedBuf{}, logInto(t)
	a.opts.serve, a.out = serveOptions{on: true, hub: takenPort(t)}, out
	err := a.serveAsAsked()
	if err == nil || strings.Count(err.Error(), "is in use") != 1 {
		t.Fatalf("it said %v", err)
	}
	if said := out.String() + logged.String(); strings.Contains(said, "is in use") {
		t.Errorf("it was said before too:\n%s", said)
	}
}

// What a hub's line says is the network's once it is claimed: started
// with another port, name or TCP since, it says what differs and what to
// do, once, and tells nobody to forward the port the network doesn't use.
func TestAServerHubSaysWhatTheNetworkDoesntHave(t *testing.T) {
	s, out := serveHubApp(t)
	d, _ := freshApp(t)
	d.settings = mustSettings(t)
	d.handle(NetworkCreate{Name: "Home", Relay: hubLineIn.FindString(out.String())})
	answerHubLine(t, d, s, out, true)
	answerNewKey(t, d, "create-pass")
	waitFor(t, d, "the network made", func() bool { return d.st.Network.In })
	waitFor(t, s, "the server in the network", func() bool { return s.net.m != nil && s.net.m.Joined() })
	old := s.hub.port
	port, err := pickHubPort()
	if err != nil {
		t.Fatal(err)
	}
	again := func() (printed, logs string) {
		t.Helper()
		s.hubClose()
		out.mu.Lock()
		out.b.Reset()
		out.mu.Unlock()
		logged := logInto(t)
		if err := s.serveHub(); err != nil {
			t.Fatal(err)
		}
		return out.String(), logged.String()
	}
	if said, logs := again(); !strings.Contains(said, "Forward it") || strings.Contains(logs, "the network has") {
		t.Errorf("started as before, it printed:\n%s\nand logged:\n%s", said, logs)
	}
	s.opts.serve.hub, s.opts.serve.hubName, s.opts.serve.hubTCP = port, "new.example.net", true
	said, logs := again()
	if strings.Contains(said, "Forward it") {
		t.Errorf("told to forward a port the network doesn't use:\n%s", said)
	}
	for _, want := range []string{"Start it with -hub " + strconv.Itoa(old), "new.example.net, but the network has home.example.net", "-hub-tcp is given"} {
		if strings.Count(logs, want) != 1 {
			t.Errorf("%q was logged %d times:\n%s", want, strings.Count(logs, want), logs)
		}
	}
	if strings.Contains(said+logs, ".invalid") {
		t.Errorf("the hub's made-up name was said:\n%s%s", said, logs)
	}
	root, _ := s.networkRoot()
	var printed bytes.Buffer
	hubInstallDiffers(&printed, s.net.m, s.opts.serve)
	if !strings.Contains(printed.String(), "Start it with -hub "+strconv.Itoa(old)) {
		t.Errorf("installed in %s, it printed:\n%s", root, printed.String())
	}
}

// A line with no address is refused on the laptop, in both forms, with
// what to do on the server, where it is warned of as it is printed.
func TestALineWithNoAddressIsRefused(t *testing.T) {
	_, out := serveHubApp(t)
	l, err := relay.ParseHubLine(hubLineIn.FindString(out.String()))
	if err != nil {
		t.Fatal(err)
	}
	if why := hubNowhere(l); why != "" {
		t.Errorf("a line with a public name is warned of: %s", why)
	}
	l.Hosts, l.LAN = nil, nil
	if !strings.Contains(hubNowhere(l), "-hub-name") {
		t.Errorf("the server says %q", hubNowhere(l))
	}
	d, _ := hubApp(t)
	d.handle(NetworkRelayAdd{Relay: l.String()})
	if p := d.st.Network.Problem; !strings.Contains(p, "-hub-name") || d.net.busy != "" {
		t.Errorf("Add a hub… said %q", p)
	}
	n, _ := freshApp(t)
	n.handle(NetworkCreate{Name: "Home", Relay: l.String()})
	if p := n.st.Network.Problem; !strings.Contains(p, "-hub-name") || n.net.busy != "" {
		t.Errorf("Create said %q", p)
	}
	// With the name typed beside it, the line will do.
	if _, _, _, _, _, err := hubFromLine(l.String(), "home.example.net"); err != nil {
		t.Errorf("with a name typed beside it: %v", err)
	}
}
