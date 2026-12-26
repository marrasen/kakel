package e2e_test

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/marrasen/kakel/internal/sshtest"
	"github.com/marrasen/kakel/internal/testport"
	"github.com/marrasen/kakel/netmember"
	"github.com/marrasen/kakel/network"
	"github.com/marrasen/kakel/relay"
)

// TestYourNetwork is the goal of the milestone "Your network" (#345):
// the user's whole day with kakel's own network in place of Tailscale.
// A network relay, a laptop, a desktop and a kakel -serve, each kakel on
// its own private X server (the server has none).
//
// It fails at the first step not built yet, and says which issue makes
// that step pass. Each step is a small helper, so the issue that builds
// a step fills its helper in. Where a step needs a command line the
// plan (review/network-plan.md) names but kakel does not take yet, the
// test asks kakel's own -help whether it takes it, and stops with "not
// built yet: #NNN" there, never faking it.
//
// The steps keep the order of the user's day. A builder whose issue
// comes before an earlier step's can skip steps not built yet with
// KAKEL_E2E_NETWORK_SKIP, a comma list of step numbers, as "7,8". Each
// step skipped says so loudly in the log. Steps 13 and 14, the second
// relay (#359), came after the others were numbered: they run after
// steps 5 and 10. Steps 15 to 18, keys while no laptop is open (#357),
// came later still: 15 to 17 run after 14, and 18 after 12. They sign
// in to a stand-in for github.com on the loopback, never the real one.
// Step 19, an agent on another kakel, runs after 8.
//
// It runs only when KAKEL_E2E_NETWORK is set.
func TestYourNetwork(t *testing.T) {
	if os.Getenv("KAKEL_E2E_NETWORK") == "" {
		t.Skip("the network goal: set KAKEL_E2E_NETWORK=1 to run it")
	}
	w := newWorld(t)
	if end, ok := t.Deadline(); ok && time.Until(end) < 25*time.Minute {
		t.Fatal("the network goal waits up to 2 minutes a step: run it with -timeout 30m")
	}
	d := &day{w: w, t: t, skip: stepsToSkip(t), lan: privateAddr()}

	d.step(1, "a network relay runs", d.startRelay)
	d.step(2, "the laptop creates the network", d.createOnLaptop)
	d.step(3, "the desktop joins, and the laptop approves it", d.enrolDesktop)
	d.step(4, "the server joins with kakel -serve -network-join, and the laptop approves it", d.enrolServer)
	d.step(5, "all three show in Your computers on all three, online, and the desktop opens a window on the server", d.allThreeOnAllThree)
	d.step(13, "the laptop adds a second relay, picard, and all three keep a control socket on it", d.addPicard)
	d.step(6, "the laptop shares a machine, and the desktop sees it; the server shows one, and the laptop opens a terminal on it", d.shareMachine)
	d.step(7, "a shell on the server from the laptop, forwarding on: ssh-add -l shows the laptop's key", d.agentFollows)
	d.step(8, "a port on the server answers on the desktop's localhost", d.portOnDesktop)
	d.step(19, "an agent on the server reads a pane of the laptop's, in a share ticked for the server", d.agentOnServer)
	d.step(9, "the relay killed: the desktop, on the server's LAN, keeps its shell directly", d.directWithoutRelay)
	d.step(10, "a window shared with a link through a second, public relay", d.shareLink)
	d.step(14, "the home relay gone: within a minute the laptop reaches the server through picard", d.throughPicard)
	d.step(15, "the laptop carries its key to the server, ticked in Settings › Network", d.carryToServer)
	d.step(16, "every laptop closed: ssh -T git@github.com in a shell on the server signs with the desktop's key, lent, the desktop asking and naming github.com", d.lentKey)
	d.step(17, "every laptop still closed: the key carried to the server signs there, nothing asked; then the laptop opens again", d.carriedKey)
	d.step(11, "the desktop removed: refused within 5 seconds", d.removeDesktop)
	d.step(12, "the relay and every admin lost: recovered with the code on a fresh kakel", d.recover)
	d.step(18, "the server removed: the key carried to it leaves the list, and the user is told to replace it", d.removeServer)
}

// The names the plan gives, and the test's own.
const (
	// networkName is what the laptop calls the network.
	networkName = "Home"
	// vaultPassword is the secrets vault's, if creating the network asks
	// for one: the admin key is kept there.
	vaultPassword = "network-goal-vault"
	// sharedMachine is the machine the laptop shares.
	sharedMachine = "picard"
	// portName is the port the server offers.
	portName = "T3 Code"
	// shownMachine is the machine the server saves and shows (#354), a
	// stand-in for nas.lan on the server's LAN.
	shownMachine = "nas"
)

// day is the user's day: the computers, and what each step leaves for
// the next.
type day struct {
	w *world
	t *testing.T
	n int
	// skip are the steps KAKEL_E2E_NETWORK_SKIP names.
	skip map[int]bool
	// lan is a private (RFC 1918 or ULA) address of this computer, ""
	// when it has none. The relay listens there, so the kakels see a
	// LAN, as #352 needs to listen directly.
	lan string

	relay *netRelay
	// picard is the second network relay (#359), on a computer of its
	// own.
	picard  *netRelay
	laptop  *kakel
	desktop *kakel
	server  *kakel
	// laptopHome is the laptop's computer.
	laptopHome string
	// serverHome is the server's computer, which it starts again in.
	serverHome string
	// lw and dw are the laptop's and the desktop's first windows.
	lw, dw string
	// code is the recovery code the laptop showed once, and paper its whole
	// sheet.
	code, paper string
	// laptopKey is the laptop's SSH key's fingerprint, as ssh-add -l says it.
	laptopKey string
	// serverShell is the desktop's pane holding a shell on the server,
	// and the X it said it was ready with.
	serverShell, serverX string
	// nas is the SSH server the server saves and shows (#354), and shows
	// says the server was started with -show for it.
	nas   *sshtest.Server
	shows bool
	// gh is the stand-in for github.com (#357), and deskKey the
	// fingerprint of the key the desktop lends.
	gh      *gitHost
	deskKey string
	// fresh is the kakel recovered with the code in step 12, and fw its
	// window.
	fresh *kakel
	fw    string
	// wireGuard runs every network relay started with -wireguard-listen,
	// on 127.0.0.1 and a UDP port of its own, as TestPhones does.
	wireGuard bool
	// patience is how long openShellOn waits for Open Window to open a
	// window, and goes on clicking it again each time a notice says
	// connecting failed, as a person would; 0 for 10 s and no second
	// click. After a computer moved, the others can take a while to
	// notice.
	patience time.Duration
	// clicksAgainIfNothing names the issue of a first click on Open
	// Window that does nothing (#481). Set while a stand-in waits for it,
	// openShellOn then also clicks again after 15 s with no window and no
	// notice, and logs it. "" for never: silence is then a failure.
	clicksAgainIfNothing string
	// answersPassphrase has vaultIfAsked answer a question for the
	// passphrase of the key kakel made for the secrets too, as a kakel
	// started again on a computer with no SSH key asks it. Only the goal
	// of a network from nothing has such computers; the other tests keep
	// failing on that question.
	answersPassphrase bool
	// standIn says the stage running is done with today's pages, as a
	// stand-in for issues not built yet. Today's pages may ask to make
	// the secrets and need a told retry more than once; a stage that is
	// on may not.
	standIn bool
}

// step runs step n, and logs how long it took. A step named in
// KAKEL_E2E_NETWORK_SKIP is not run, and says so.
func (d *day) step(n int, what string, do func()) {
	d.t.Helper()
	d.n = n
	if d.skip[n] {
		d.t.Logf("!!!!! step %d SKIPPED (KAKEL_E2E_NETWORK_SKIP): %s", n, what)
		return
	}
	start := time.Now()
	d.t.Logf("step %d: %s", n, what)
	do()
	d.t.Logf("step %d: done in %v", n, time.Since(start).Round(time.Millisecond))
}

// stepsToSkip reads KAKEL_E2E_NETWORK_SKIP, as "7,8".
func stepsToSkip(t *testing.T) map[int]bool {
	t.Helper()
	skip := map[int]bool{}
	for f := range strings.SplitSeq(os.Getenv("KAKEL_E2E_NETWORK_SKIP"), ",") {
		if f = strings.TrimSpace(f); f == "" {
			continue
		}
		n, err := strconv.Atoi(f)
		if err != nil || n < 1 || n > 19 {
			t.Fatalf("KAKEL_E2E_NETWORK_SKIP: %q is not a step from 1 to 19", f)
		}
		skip[n] = true
	}
	return skip
}

// privateAddr is the private address (RFC 1918, or an IPv6 ULA) of
// this computer on the network its default route goes out on, "" when
// that one isn't private. kakel takes only a network with a gateway as
// home, so a private address elsewhere, Docker's say, wouldn't do.
func privateAddr() string {
	// A UDP "connection" sends nothing: it only picks the way out.
	c, err := net.Dial("udp4", "192.0.2.1:9")
	if err != nil {
		return ""
	}
	defer func() { _ = c.Close() }()
	if a, ok := c.LocalAddr().(*net.UDPAddr); ok && a.IP.IsPrivate() {
		return a.IP.String()
	}
	return ""
}

// notBuilt stops the test at a step the issue named builds.
func (d *day) notBuilt(issue, what string) {
	d.t.Helper()
	d.t.Fatalf("step %d: not built yet: %s: %s", d.n, issue, what)
}

// awaitNet waits until why says nothing is wrong, and else stops the
// test naming the issue that makes it pass.
func (d *day) awaitNet(k *kakel, issue, what string, within time.Duration, why func() string) {
	d.t.Helper()
	last, began := "", time.Now()
	for end := time.Now().Add(within); ; time.Sleep(200 * time.Millisecond) {
		if last = why(); last == "" {
			saySlow(d.t, began, k.name+": "+what)
			return
		}
		if time.Now().After(end) {
			d.t.Fatalf("step %d: %s: waited %v for %s (%s makes this pass): %s", d.n, k.name, within, what, issue, last)
		}
	}
}

// takes reports whether kakel, started with args and -help, lists the
// option name: what it takes, from its own usage.
func (d *day) takes(name string, args ...string) bool {
	d.t.Helper()
	cmd := exec.Command(d.w.exe, append(args, "-help")...)
	cmd.Env = d.w.screenless(d.t.TempDir())
	out, _ := cmd.CombinedOutput()
	return regexp.MustCompile(`(?m)^\s*-` + regexp.QuoteMeta(name) + `\b`).Match(out)
}

// Step 1: a network relay, as kakel -relay -network-listen :<port>
// runs it (#347). It prints its port and its certificate's fingerprint.
//
// It is set up as USAGE.md has the user set it up: the roster names it
// by a name that resolves to an address that isn't private, as a public
// name does from inside the house, while it listens on every address,
// this computer's private one among them. "localhost" stands in for
// the public name: 127.0.0.1 is not a private address to kakel. So a
// kakel never sees the relay at a private address the roster names: it
// finds the house is home only by the LAN addresses the relay says it
// has (B1 of the final review), which #352 needs to listen directly.
// With no private address, the relay listens on 127.0.0.1, and step 9
// is skipped.
func (d *day) startRelay() {
	d.t.Helper()
	if !d.takes("network-listen", "-relay") {
		d.notBuilt("#347", "kakel -relay takes no -network-listen")
	}
	d.relay = d.startHomeRelay("relay")
}

// startHomeRelay starts a network relay on a computer of its own called
// name, reached by a public name (see startRelay).
func (d *day) startHomeRelay(name string) *netRelay {
	d.t.Helper()
	// Its ports are chosen once, here, so the relay keeps them when it
	// starts again, as the phone's config names them: ports the system
	// hands out to nobody by itself meanwhile.
	wg, extra := 0, []string(nil)
	if d.wireGuard {
		wg = testport.UDP(d.t)
		extra = []string{"-wireguard-listen", "127.0.0.1:" + strconv.Itoa(wg)}
	}
	var r *netRelay
	if d.lan == "" {
		d.t.Logf("this computer's default route has no private address: the relay listens on 127.0.0.1, and step 9 will be skipped")
		r = d.w.startNetworkRelay(d.w.newComputer(name), "127.0.0.1", "127.0.0.1", testport.TCP(d.t), extra...)
	} else {
		r = d.w.startNetworkRelay(d.w.newComputer(name), "", "localhost", testport.TCP(d.t), extra...)
	}
	r.wgPort = wg
	return r
}

// netRelay is a network relay running.
type netRelay struct {
	w    *world
	home string
	// dir is where it keeps its key, roster and records.
	dir string
	// host and port are where it listens, "" for every address, and
	// name what the roster calls it, with the port.
	host, name string
	port       int
	cmd        *exec.Cmd
	done       chan struct{}
	log        *lockedBuffer
	// extra are more arguments it runs with, the same each time it
	// starts.
	extra []string
	// wgPort is the UDP port its WireGuard listens on at 127.0.0.1, 0
	// when it runs none.
	wgPort int
	// addr is where kakels reach it, and pin its certificate's
	// fingerprint, as it printed it. claim is the claim token it printed
	// while it belonged to no network, which creating the network takes.
	addr, pin, claim string
}

// startNetworkRelay starts kakel -relay -network-listen on the computer
// at home, at host and port, and waits for it to print its fingerprint.
// Kakels reach it as name, at port. It runs with extra too.
func (w *world) startNetworkRelay(home, host, name string, port int, extra ...string) *netRelay {
	w.t.Helper()
	r := &netRelay{w: w, home: home, dir: filepath.Join(home, "relay"), host: host, name: name, port: port, extra: extra}
	r.start()
	return r
}

// start starts the relay, again where it ran before.
func (r *netRelay) start() {
	t := r.w.t
	t.Helper()
	r.done, r.log = make(chan struct{}), &lockedBuffer{}
	// Its public listener on a port of its own too: today's -listen
	// defaults to 127.0.0.1:8080, which another program may hold.
	addr := net.JoinHostPort(r.host, strconv.Itoa(r.port))
	r.cmd = exec.Command(r.w.exe, append([]string{"-relay", "-listen", "127.0.0.1:" + strconv.Itoa(testport.TCP(t)),
		"-network-listen", addr, "-dir", r.dir}, r.extra...)...)
	r.cmd.Dir, r.cmd.Env = r.home, r.w.screenless(r.home)
	r.cmd.Stdout, r.cmd.Stderr = r.log, r.log
	if err := r.w.run(r.home, r.cmd.Start); err != nil {
		t.Fatal(err)
	}
	go func() {
		_ = r.cmd.Wait()
		close(r.done)
	}()
	t.Cleanup(r.stop)
	pin := regexp.MustCompile(`SHA256:[A-Za-z0-9+/=]+`)
	claim := regexp.MustCompile(`(?m)claim token is:\s+(\S+)`)
	for end := time.Now().Add(30 * time.Second); ; time.Sleep(100 * time.Millisecond) {
		out := r.log.String()
		// A relay that belongs to no network prints its claim token after
		// its fingerprint; one that belongs to a network prints none, and
		// goes on to its public listener, whose lines say "kakel relay:".
		if m := pin.FindString(out); m != "" && (claim.MatchString(out) || strings.Contains(out, "kakel relay: ")) {
			r.addr, r.pin = net.JoinHostPort(r.name, strconv.Itoa(r.port)), m
			if c := claim.FindStringSubmatch(out); c != nil {
				r.claim = c[1]
			}
			t.Logf("the network relay listens at %s, reached as %s, fingerprint %s", addr, r.addr, r.pin)
			return
		}
		select {
		case <-r.done:
			t.Fatalf("the network relay ended as it started:\n%s", r.log.String())
		default:
		}
		if time.Now().After(end) {
			t.Fatalf("the network relay printed no fingerprint (#347 prints it):\n%s", r.log.String())
		}
	}
}

// stop ends the relay, if it runs.
func (r *netRelay) stop() {
	select {
	case <-r.done:
		return
	default:
	}
	_ = r.cmd.Process.Signal(syscall.SIGTERM)
	select {
	case <-r.done:
	case <-time.After(10 * time.Second):
		_ = r.cmd.Process.Kill()
		<-r.done
	}
}

// running says whether the relay runs now: a step skipped may have
// left it running where the step after expects it stopped.
func (r *netRelay) running() bool {
	if r.done == nil {
		return false
	}
	select {
	case <-r.done:
		return false
	default:
		return true
	}
}

// kill ends the relay at once, as a power cut does.
func (r *netRelay) kill() {
	_ = r.cmd.Process.Kill()
	<-r.done
}

// Step 2: the laptop creates the network in Settings › Network (#349):
// the relay's address, its fingerprint and its claim token, as it
// printed them, Create. The relay answers only a kakel that names its
// fingerprint, so a wrong one fails there. The recovery code is shown
// once on the recovery sheet, with Copy and "I have it on paper".
func (d *day) createOnLaptop() {
	d.t.Helper()
	home := d.w.newComputer("laptop")
	d.laptopHome = home
	d.laptopKey = d.agentWithKey(home)
	d.saveMachine(home, sharedMachine)
	d.laptop = d.w.startWith("laptop's kakel", home, append(d.w.env(home), "SSH_AUTH_SOCK="+agentSock(home)))
	d.lw = d.laptop.front()
	d.createOn(d.laptop, d.lw)
}

// createOn has l create the network on d.relay, from its window win, and
// keeps the recovery code it showed.
func (d *day) createOn(l *kakel, win string) {
	d.t.Helper()
	np := d.stepsNamed(l, win)
	d.click(l, np, "#466", "Another computer of mine", named("radio button", "Another computer of mine"))
	d.click(l, np, "#466", "My hub there is an older kakel -relay", starting("button", "My hub there is an older kakel -relay"))
	d.typeInto(l, np, "#349", "the relay's address", starting("text field", "The hub's address"), d.relay.addr)
	d.typeInto(l, np, "#349", "the relay's fingerprint", starting("text field", "Fingerprint"), d.relay.pin)
	d.typeInto(l, np, "#349", "the relay's claim token", starting("text field", "Claim"), d.relay.claim)
	// The fingerprint the relay printed, as the pane shows it to check
	d.needs(l, np, "#349", "the relay's fingerprint "+d.relay.pin, func(n node) bool {
		return n.shown() && (strings.Contains(n.Name, d.relay.pin) || strings.Contains(n.Value, d.relay.pin))
	})
	d.goesOn(l, np)
	d.created(l, np)
}

// createHere has l create the network with its own computer as the hub,
// reached from elsewhere at host, from its window win, and keeps the recovery
// code it showed (#462, #466).
func (d *day) createHere(l *kakel, win, host string) {
	d.t.Helper()
	const at = "#466"
	np := d.stepsNamed(l, win)
	ticked := func(role, name string) match {
		return func(n node) bool { return n.shown() && n.Role == role && strings.HasPrefix(n.Name, name) && n.Checked }
	}
	d.needs(l, np, at, "This computer, picked", ticked("radio button", "This computer"))
	d.needs(l, np, at, "Keep this computer awake, ticked", ticked("checkbox", "Keep this computer awake"))
	d.goesOn(l, np)
	d.needs(l, np, at, "the UDP port to forward", func(n node) bool {
		p, err := strconv.Atoi(n.Name)
		return err == nil && n.shown() && p >= 20000 && p <= 32000
	})
	d.typeInto(l, np, at, "the address the router shows", starting("text field", "Address, as"), "203.0.113.10")
	d.goesOn(l, np)
	d.typeInto(l, np, at, "the home's name", starting("text field", "Name, as home.example.com"), host)
	d.goesOn(l, np)
	d.created(l, np)
}

// stepsNamed opens Create a network on l, from its window win, and goes on from
// the first step with the network's name. It is the window that shows the steps.
func (d *day) stepsNamed(l *kakel, win string) string {
	d.t.Helper()
	const at = "#466"
	np := d.networkPane(l, win)
	d.click(l, np, at, "Create a network", named("button", "Create a network"))
	// The name Home is filled in, and picked, so that typing puts another there.
	d.needs(l, np, at, "the name "+networkName, func(n node) bool {
		return starting("text field", "Name, as Home")(n) && n.Value == networkName
	})
	d.goesOn(l, np)
	d.needs(l, np, at, "where the computers meet", named("radio button", "This computer"))
	return np
}

// goesOn clicks Next in the steps, and waits for the step to leave.
func (d *day) goesOn(l *kakel, np string) {
	d.t.Helper()
	d.click(l, np, "#466", "Next", func(n node) bool { return named("button", "Next")(n) && !n.Disabled })
}

// recoveryCode finds the code on a recovery sheet.
var recoveryCode = regexp.MustCompile(`(?m)^Recovery code: (\S+)$`)

// keepsPaper keeps the recovery sheet that l shows on np, once, as its user
// does on paper: Copy puts it on the clipboard, and the tick lets them go on.
// old is the code of the sheet before, "" for none. It is the sheet, and its
// code.
func (d *day) keepsPaper(l *kakel, np, old string) (paper, code string) {
	d.t.Helper()
	tick := func(n node) bool {
		return n.shown() && n.Role == "checkbox" && n.Name == "I have it on paper" && !n.Checked
	}
	d.needs(l, np, "#465", "I have it on paper", tick)
	d.click(l, np, "#465", "Copy the recovery sheet", named("button", "Copy"))
	d.awaitNet(l, "#465", "the recovery sheet copied", 30*time.Second, func() string {
		paper = l.state().Copied
		m := recoveryCode.FindStringSubmatch(paper)
		if m == nil || m[1] == old {
			return fmt.Sprintf("copied %q, the old code is %q", paper, old)
		}
		code = m[1]
		return ""
	})
	next := named("button", "Next")
	if n := l.find(np, "Next", next); !n.Disabled {
		d.t.Fatalf("step %d: one goes on without the sheet on paper (#465)", d.n)
	}
	d.click(l, np, "#465", "I have it on paper", tick)
	d.click(l, np, "#465", "Next", func(n node) bool { return next(n) && !n.Disabled })
	// The notice that it was copied is clicked away, as a menu opened over
	// it takes the clicks meant for it.
	copied := func(n node) bool { return n.shown() && n.Role == "label" && n.Name == "Recovery sheet copied" }
	if l.shows(np, copied, 0) {
		l.click(np, "the notice", copied)
		l.awaitFor(10*time.Second, func() bool { return !l.shows(np, copied, 0) })
	}
	return paper, code
}

// paperField is where the recovery sheet is typed.
func paperField(n node) bool {
	return n.shown() && n.Role == "text field" && strings.HasPrefix(n.Name, "Your recovery sheet")
}

// onOneLine is a recovery sheet as typed into a field, with no line ends.
func onOneLine(paper string) string { return strings.Join(strings.Fields(paper), " ") }

// saysWhoStays goes on from the page of a recovery once somebody has come,
// unticks those called gone in the question that lists the whole network, and
// signs.
func (d *day) saysWhoStays(k *kakel, np string, gone ...string) {
	d.t.Helper()
	const at = "#465"
	next := func(n node) bool { return named("button", "Next")(n) && !n.Disabled }
	began := time.Now()
	if !k.shows(np, next, longest) {
		d.needs(k, np, at, "Next, with a copy there", next)
	}
	saySlow(d.t, began, k.name+": somebody to come with a copy of the network")
	d.click(k, np, at, "Next", next)
	yes := named("button", "Recover the network")
	win, ok := k.anyShows(yes, longest)
	if !ok {
		d.needs(k, np, at, "the question who stays", yes)
	}
	for _, name := range gone {
		d.click(k, win, at, name+", ticked", func(n node) bool {
			return n.shown() && n.Role == "checkbox" && strings.HasPrefix(n.Name, name) && n.Checked
		})
	}
	d.click(k, win, at, "Recover the network", yes)
	d.vaultIfAsked(k, func() bool { return k.shows(np, named("button", "Save a backup…"), 0) })
}

// created goes through what follows the hub in the steps: the secrets'
// passphrase, what to share, which is nothing, Create, the recovery sheet, and
// the page that says what is next.
func (d *day) created(l *kakel, np string) {
	d.t.Helper()
	const at = "#466"
	for _, f := range []string{"Passphrase", "Passphrase again"} {
		// What is typed there isn't told to a screen reader, nor here.
		d.click(l, np, at, f, named("text field", f))
		l.typeIn(np, vaultPassword)
	}
	d.goesOn(l, np)
	// Nothing is shared: a day turns Everything on and shares the machine
	// itself, in steps of its own.
	for _, name := range []string{"Let my other computers use this one", sharedMachine} {
		box := func(on bool) match {
			return func(n node) bool {
				return n.shown() && n.Role == "checkbox" && strings.HasPrefix(n.Name, name) && n.Checked == on
			}
		}
		d.click(l, np, at, name+", ticked", box(true))
		d.needs(l, np, at, name+", not ticked", box(false))
	}
	d.click(l, np, at, "Create", named("button", "Create"))
	d.paper, d.code = d.keepsPaper(l, np, "")
	d.awaitNet(l, "#349", "the network made, this kakel its admin", 30*time.Second, func() string {
		n := l.state().Network
		if n.ID == "" || n.Name != networkName || n.Roster < 1 || !n.Admin || len(n.Devices) != 1 {
			return fmt.Sprintf("network %+v", n)
		}
		return ""
	})
	d.needs(l, np, at, "that the network is made", func(n node) bool {
		return n.shown() && strings.HasPrefix(n.Name, networkName+" is ")
	})
	d.click(l, np, at, "Close", named("button", "Close"))
	d.needs(l, np, at, "the page of the network", named("button", "Replace this kakel's keys…"))
}

// agentWithKey starts an ssh-agent for the computer at home, with a new
// key of its own in it, as a laptop has, and returns the key's
// fingerprint.
func (d *day) agentWithKey(home string) string {
	d.t.Helper()
	sshKey(d.t, home)
	key := filepath.Join(home, ".ssh", "id_ed25519")
	agent := exec.Command("ssh-agent", "-D", "-a", agentSock(home))
	if err := agent.Start(); err != nil {
		d.t.Fatalf("ssh-agent: %v", err)
	}
	ended := make(chan struct{})
	go func() {
		_ = agent.Wait()
		close(ended)
	}()
	d.t.Cleanup(func() {
		_ = agent.Process.Signal(syscall.SIGTERM)
		<-ended
	})
	for end := time.Now().Add(10 * time.Second); ; time.Sleep(50 * time.Millisecond) {
		if _, err := os.Stat(agentSock(home)); err == nil {
			break
		}
		if time.Now().After(end) {
			d.t.Fatal("ssh-agent made no socket")
		}
	}
	add := exec.Command("ssh-add", key)
	add.Env = append(os.Environ(), "SSH_AUTH_SOCK="+agentSock(home))
	if out, err := add.CombinedOutput(); err != nil {
		d.t.Fatalf("ssh-add: %v\n%s", err, out)
	}
	out, err := exec.Command("ssh-keygen", "-lf", key+".pub").Output()
	if err != nil {
		d.t.Fatalf("ssh-keygen -lf: %v", err)
	}
	f := strings.Fields(string(out))
	if len(f) < 2 {
		d.t.Fatalf("ssh-keygen -lf said %q", out)
	}
	return f[1]
}

// agentSock is where the agent of the computer at home listens: short,
// as a socket's path must be.
func agentSock(home string) string { return filepath.Join(home, "agent.sock") }

// saveMachine saves a machine called name on the computer at home, as
// Machines › Add does, before kakel starts there.
func (d *day) saveMachine(home, name string) {
	d.t.Helper()
	dir := filepath.Join(home, ".config", "kakel")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		d.t.Fatal(err)
	}
	book := fmt.Sprintf(`{"version": 2, "servers": [{"name": %q, "address": "%s.example", "user": "marcus"}]}`, name, name)
	if err := os.WriteFile(filepath.Join(dir, "servers.json"), []byte(book), 0o600); err != nil {
		d.t.Fatal(err)
	}
}

// networkPane opens Settings › Network from window win (#349), and
// returns the window it is in.
func (d *day) networkPane(k *kakel, win string) string {
	d.t.Helper()
	if !d.offers(k, win, "Network") {
		d.notBuilt("#349", "All Commands has no Network (Settings › Network)")
	}
	k.command(win, "Network")
	np, _ := k.findAny("Settings › Network", named("tab", "Network"))
	return np
}

// offers reports whether All Commands in window win has a command
// called words, and closes the list again.
func (d *day) offers(k *kakel, win, words string) bool {
	d.t.Helper()
	field := func(n node) bool { return n.shown() && named("text field", "Type a command")(n) }
	if !k.shows(win, field, 0) {
		k.key(win, "ctrl+shift+k")
	}
	k.find(win, "All Commands", field)
	k.typeIn(win, words)
	has := k.shows(win, func(n node) bool { return n.shown() && n.Name == words && n.Role != "text field" }, 10*time.Second)
	k.key(win, "escape")
	k.await("All Commands closed", func() string {
		if k.shows(win, field, 0) {
			return "it is open"
		}
		return ""
	})
	return has
}

// needs waits a while for window win to show what m picks, and else
// stops the test naming the issue that builds it.
func (d *day) needs(k *kakel, win, issue, what string, m match) node {
	d.t.Helper()
	began := time.Now()
	for end := began.Add(30 * time.Second); ; time.Sleep(200 * time.Millisecond) {
		nodes, err := k.read(win)
		if err == nil {
			for _, n := range nodes {
				if m(n) {
					saySlow(d.t, began, k.name+": "+what)
					return n
				}
			}
		}
		if time.Now().After(end) {
			if err != nil {
				d.t.Fatalf("step %d: %s: %s: no %s: %v", d.n, k.name, issue, what, err)
			}
			d.t.Fatalf("step %d: %s: not built yet: %s: window %s shows no %s; it shows:\n%s", d.n, k.name, issue, win, what, said(nodes))
		}
	}
}

// click clicks what m picks in window win, once it shows (needs).
func (d *day) click(k *kakel, win, issue, what string, m match) {
	d.t.Helper()
	d.needs(k, win, issue, what, m)
	k.click(win, what, m)
}

// passphraseAsked types a new passphrase for the secrets, which a
// computer with none is asked for on the page that makes, joins or
// recovers a network. What goes on from there is the caller's.
func (d *day) passphraseAsked(k *kakel, win, issue string) {
	d.t.Helper()
	for _, f := range []string{"Passphrase", "Passphrase again"} {
		d.click(k, win, issue, f+", for your secrets", named("text field", f))
		k.typeIn(win, vaultPassword)
	}
}

// typeInto clicks the field m picks in window win and types text there.
func (d *day) typeInto(k *kakel, win, issue, what string, m match, text string) {
	d.t.Helper()
	d.click(k, win, issue, what, m)
	k.typeIn(win, text)
	k.find(win, what+" filled in", func(n node) bool { return m(n) && n.Value == text })
}

// vaultIfAsked types the vault's password where any window asks for
// one: creating a network makes a vault if there is none, and adding or
// removing a kakel asks to unlock it. A vault made on the computer's
// SSH key asks first whether to make it ("No secrets yet"), and then,
// for a key the agent is forwarded with, whether to make it on that key
// ("Create the secrets on …?"): Create, both times. With no SSH key
// at all, the first question asks for the passphrase of the key kakel
// makes, which is typed before Create.
// It reports whether one asked.
//
// Each question is given 5 s to come. after, where one is given, reports
// whether what comes after the questions is there, and then none comes, so
// none is waited for.
func (d *day) vaultIfAsked(k *kakel, after ...func() bool) bool {
	d.t.Helper()
	comes := func(m match) (string, bool) {
		for end := time.Now().Add(5 * time.Second); ; time.Sleep(100 * time.Millisecond) {
			// What is after is looked for first: one that is there by now
			// had its questions before it, or has one over it still.
			past := slices.ContainsFunc(after, func(there func() bool) bool { return there() })
			if win, ok := k.anyShows(m, 0); ok || past || time.Now().After(end) {
				return win, ok
			}
		}
	}
	passphrase := func(n node) bool {
		return n.shown() && n.Role == "text field" && strings.HasPrefix(n.Name, "Passphrase")
	}
	noVault := func(n node) bool {
		return n.shown() && (n.Name == "No secrets yet" || strings.HasPrefix(n.Name, "Create the secrets on "))
	}
	for {
		win, ok := comes(noVault)
		if !ok {
			break
		}
		if d.answersPassphrase && !d.standIn {
			// The newcomer is asked for the secrets' passphrase on the
			// page where the network is made or joined, and never again.
			d.t.Fatalf("step %d: %s asks to make the secrets in the middle of the day", d.n, k.name)
		}
		var asked string
		for _, n := range k.findAll(win, noVault) {
			asked = n.Name
		}
		// On a computer with no SSH key, kakel makes one for the secrets
		// and the question asks for its passphrase, twice (#382).
		for _, f := range k.findAll(win, passphrase) {
			k.clickAt(win, f)
			k.typeIn(win, vaultPassword)
		}
		// The question's Create, over the form's: the last one shown.
		creates := k.findAll(win, named("button", "Create"))
		if len(creates) == 0 {
			d.t.Fatalf("step %d: %s: the vault's question has no Create", d.n, k.name)
		}
		k.clickAt(win, creates[len(creates)-1])
		k.await("the vault's question answered", func() string {
			if k.shows(win, func(n node) bool { return n.shown() && n.Name == asked }, 0) {
				return "it still asks"
			}
			return ""
		})
	}
	// The vault's password, or, with answersPassphrase, the passphrase of
	// the key kakel made for the secrets, as a kakel started again asks.
	asks := func(n node) bool {
		return d.answersPassphrase && passphrase(n) || n.shown() && n.Role == "text field" && strings.Contains(strings.ToLower(n.Name), "password")
	}
	win, ok := comes(asks)
	if !ok {
		return false
	}
	for _, f := range k.findAll(win, asks) {
		k.clickAt(win, f)
		k.typeIn(win, vaultPassword)
	}
	k.key(win, "enter")
	return true
}

// invite has the laptop make a one-use invite with Add a computer… in
// Settings › Network (#349), for a kakel of the kind named as the page
// names it ("Laptop or desktop" or "Server"), and returns it as Copy
// copied it.
func (d *day) invite(kind string) string {
	d.t.Helper()
	return d.inviteFrom(d.laptop, d.lw, kind)
}

// inviteFrom is invite, made on the kakel l, from its window win.
func (d *day) inviteFrom(l *kakel, win, kind string) string {
	d.t.Helper()
	np := d.networkPane(l, win)
	before := l.state().Copied
	d.click(l, np, "#349", "Add a computer…", named("button", "Add a computer…"))
	d.vaultIfAsked(l, func() bool { return l.shows(np, inviteLink, 0) })
	return d.copiesInvite(l, np, kind, before)
}

// inviteLink is the invite that Add a computer… shows.
func inviteLink(n node) bool {
	return n.shown() && strings.HasPrefix(n.Name, "kakel://network?")
}

// copiesInvite copies the invite for a kakel of the kind named that Add a
// computer… shows in window np of l, where before was copied last.
func (d *day) copiesInvite(l *kakel, np, kind, before string) string {
	d.t.Helper()
	first := d.needs(l, np, "#349", "the invite", inviteLink)
	if kind != "Laptop or desktop" {
		// Another kind: a new invite in place of the first.
		d.click(l, np, "#349", "the kind "+kind, named("button", kind))
		d.needs(l, np, "#349", "a new invite for a "+kind, func(n node) bool { return inviteLink(n) && n.Name != first.Name })
	}
	d.click(l, np, "#349", "Copy the invite", named("button", "Copy"))
	var invite string
	d.awaitNet(l, "#349", "the invite copied", 30*time.Second, func() string {
		if invite = l.state().Copied; invite == before || !strings.HasPrefix(invite, "kakel://network?") {
			return fmt.Sprintf("copied %q", invite)
		}
		return ""
	})
	return invite
}

// fourWords is a set of words to compare, as "anchor lemon quiet stone".
var fourWords = regexp.MustCompile(`^[a-z]+ [a-z]+ [a-z]+ [a-z]+$`)

// letIn has by let in the kakel called name, as a person does who looks at
// both screens (#467): by asks which four words the other one shows, and of
// three sets the one that shows says it shows is picked.
func (d *day) letIn(by *kakel, name string, shows func(words string) bool) {
	d.t.Helper()
	win, ok := by.anyShows(func(n node) bool { return n.shown() && strings.Contains(n.Name, "Let "+name+" in?") }, longest)
	if !ok {
		d.t.Fatalf("step %d: not built yet: #467: %s doesn't ask \"Let %s in?\"", d.n, by.name, name)
	}
	d.needs(by, win, "#467", "None of these", named("button", "None of these"))
	var right, seen []string
	for _, n := range by.findAll(win, func(n node) bool { return n.shown() && fourWords.MatchString(n.Name) }) {
		if slices.Contains(seen, n.Name) {
			continue
		}
		seen = append(seen, n.Name)
		if shows(n.Name) {
			right = append(right, n.Name)
		}
	}
	if len(seen) != 3 || len(right) != 1 {
		d.t.Fatalf("step %d: of the sets %q, %q are the other computer's: want three sets, and one of them (#467)", d.n, seen, right)
	}
	d.click(by, win, "#467", "the right words", named("button", right[0]))
}

// letInPrinted is letIn for d.server, which prints its words.
func (d *day) letInPrinted(by *kakel) {
	d.t.Helper()
	d.letIn(by, filepath.Base(d.server.home), func(words string) bool {
		return strings.Contains(d.server.log.String(), "\n  "+words+"\n")
	})
}

// letInByKey has by let in the kakel called name after checking that the
// device key it shows is fingerprint: what an older kakel, which knows no
// words, is let in by.
func (d *day) letInByKey(by *kakel, name, fingerprint string) {
	d.t.Helper()
	win, ok := by.anyShows(func(n node) bool { return n.shown() && strings.Contains(n.Name, fingerprint) }, longest)
	if !ok {
		d.t.Fatalf("step %d: %s asks nothing naming the fingerprint %s of %s", d.n, by.name, fingerprint, name)
	}
	d.click(by, win, "#467", "Let It In", named("button", "Let It In"))
}

// fingerprintIn is the first SHA256 fingerprint in s, "" for none.
func fingerprintIn(s string) string {
	return regexp.MustCompile(`SHA256:[A-Za-z0-9+/=]+`).FindString(s)
}

// Step 3: the desktop joins by pasting the invite into Settings ›
// Network › Join a network (#467), and shows four words; they are picked on
// the laptop.
func (d *day) enrolDesktop() {
	d.t.Helper()
	if !d.takes("network-join") {
		d.notBuilt("#349", "kakel takes no -network-join")
	}
	invite := d.invite("Laptop or desktop")
	home := d.w.newComputer("desktop")
	// The desktop keeps an admin key of its own in its secrets, which
	// lock with an SSH key, as the laptop's do.
	sshKey(d.t, home)
	d.desktop = d.w.start("desktop's kakel", home)
	d.dw = d.desktop.front()
	k := d.desktop
	d.joinAsAdmin(k, d.dw, invite, 2)
}

// joinAsAdmin has k, a kakel with a screen and an SSH key, join the
// laptop's network with invite in Settings › Network, opened from window
// win; the laptop lets it in. Then devices kakels are in it.
func (d *day) joinAsAdmin(k *kakel, win, invite string, devices int) {
	d.t.Helper()
	d.joinBy(d.laptop, k, win, invite, devices)
}

// joinBy is joinAsAdmin into the network of by, which made the invite
// and lets k in. k may be an older kakel, with a page that knows neither words
// nor what to share.
func (d *day) joinBy(by, k *kakel, win, invite string, devices int) {
	d.t.Helper()
	np := d.networkPane(k, win)
	d.click(k, np, "#349", "Join a network", named("button", "Join a network"))
	d.typeInto(k, np, "#349", "the invite", inviteField, invite)
	const at = "#467"
	time.Sleep(time.Second) // The page folds away what the invite needs nothing of.
	for _, f := range []string{"Passphrase", "Passphrase again"} {
		if k.shows(np, func(n node) bool { return n.shown() && named("text field", f)(n) }, 0) {
			d.click(k, np, at, f, named("text field", f))
			k.typeIn(np, vaultPassword)
		}
	}
	// Nothing is shared: a day turns Everything on itself.
	use := "Let my other computers use this one"
	if k.shows(np, checked(use, true), 0) {
		d.click(k, np, at, use+", ticked", checked(use, true))
		d.needs(k, np, at, use+", not ticked", checked(use, false))
	}
	d.click(k, np, at, "Join", func(n node) bool { return named("button", "Join")(n) && !n.Disabled })
	// An older kakel starts its secrets in a question of its own.
	d.vaultIfAsked(k)
	var words, fp string
	if _, ok := k.anyShows(func(n node) bool {
		if n.shown() && fourWords.MatchString(n.Name) {
			words = n.Name
		}
		if n.shown() {
			fp = fingerprintIn(n.Name)
		}
		return words != "" || fp != ""
	}, longest); !ok {
		d.notBuilt(at, k.name+", handed the invite, shows neither four words nor a fingerprint")
	}
	name := filepath.Base(k.home)
	if words != "" {
		d.letIn(by, name, func(w string) bool { return w == words })
	} else {
		d.letInByKey(by, name, fp)
	}
	d.vaultIfAsked(by)
	d.joinedTo(by, k, devices)
}

// inviteField is the field an invite is pasted in, an older kakel's too.
func inviteField(n node) bool {
	return starting("text field", "The line")(n) || starting("text field", "Invite")(n)
}

// checked is a box or switch whose name starts with name, that is on or off.
func checked(name string, on bool) match {
	return func(n node) bool {
		return n.shown() && (n.Role == "checkbox" || n.Role == "switch" || n.Role == "radio button") && strings.HasPrefix(n.Name, name) && n.Checked == on
	}
}

// joined waits for k to be in the network with devices kakels in it.
func (d *day) joined(k *kakel, devices int) {
	d.t.Helper()
	d.joinedTo(d.laptop, k, devices)
}

// joinedTo waits for k to be in the network by is in, with devices
// kakels in it.
func (d *day) joinedTo(by, k *kakel, devices int) {
	d.t.Helper()
	d.awaitNet(k, "#349", fmt.Sprintf("in the network %s, with %d kakels", networkName, devices), longest, func() string {
		n := k.state().Network
		if n.ID == "" || n.ID != by.state().Network.ID || len(n.Devices) != devices {
			return fmt.Sprintf("network %+v", n)
		}
		return ""
	})
}

// Step 4: the server joins with kakel -serve -network-join (#349),
// which prints four words on a line of their own (#467). They are picked on
// the laptop.
func (d *day) enrolServer() {
	d.t.Helper()
	if !d.takes("network-join", "-serve") {
		d.notBuilt("#349", "kakel -serve takes no -network-join")
	}
	invite := d.invite("Server")
	d.serverHome = d.w.newComputer("server")
	args := []string{"-network-join", invite}
	// #354: the server saves nas and shows it to the other kakels, as
	// ticking Show to your kakels does; -show is how a kakel with no
	// screen ticks it.
	if d.takes("show", "-serve") {
		d.saveNas(d.serverHome)
		args, d.shows = append(args, "-show", shownMachine), true
	}
	d.server = d.w.startServer("server's kakel", d.serverHome, args...)
	d.letInPrinted(d.laptop)
	d.vaultIfAsked(d.laptop)
	d.joined(d.server, 3)
}

// Step 5: the three kakels, by their device IDs, on all three, each of
// the others online (#349 lists them, #350 says who is online).
func (d *day) allThreeOnAllThree() {
	d.t.Helper()
	want := d.laptop.state().Network.Devices
	ids := func(n netState) []string {
		var out []string
		for _, dev := range n.Devices {
			out = append(out, dev.ID)
		}
		slices.Sort(out)
		return out
	}
	for _, k := range []*kakel{d.laptop, d.desktop, d.server} {
		d.awaitNet(k, "#349", "the same three kakels as the laptop", longest, func() string {
			n := k.state().Network
			if !slices.Equal(ids(n), ids(netState{Devices: want})) || len(n.Devices) != 3 {
				return fmt.Sprintf("devices %+v, the laptop's %+v", n.Devices, want)
			}
			return ""
		})
		d.awaitNet(k, "#350", "the other two online", longest, func() string {
			for _, dev := range k.state().Network.Devices {
				if !dev.This && !dev.Online {
					return fmt.Sprintf("%s (%s) is away", dev.Name, dev.Role)
				}
			}
			return ""
		})
	}
	roles := map[string]int{}
	for _, dev := range want {
		roles[dev.Role]++
	}
	if roles["admin"] != 2 || roles["server"] != 1 {
		d.t.Fatalf("step %d: the roles are %v, not two admins and a server", d.n, roles)
	}
	// #350's own: from the desktop, the server's card, Open Window: a
	// shell on the server, with no code and no fingerprint asked. Kept
	// for step 9, as the card has no Open Window while it is open.
	d.serverShell = d.openShellOn(d.desktop, d.dw, d.device(d.desktop, "server"), false)
	d.serverX = readyIn(d.desktop.screenOf(d.serverShell))
}

// device is the device in k's network with role, not k itself.
func (d *day) device(k *kakel, role string) netDevice {
	d.t.Helper()
	for _, dev := range k.state().Network.Devices {
		if dev.Role == role && !dev.This {
			return dev
		}
	}
	d.t.Fatalf("step %d: %s knows no other %s in the network", d.n, k.name, role)
	return netDevice{}
}

// Step 13: a second network relay starts on a computer of its own, and
// the laptop adds it in Settings › Network › Add a hub… with the
// address, fingerprint and claim token it printed (#359). Every kakel
// then keeps a control socket on both, home first.
func (d *day) addPicard() {
	d.t.Helper()
	d.picard = d.startHomeRelay("picard-relay")
	l := d.laptop
	np := d.networkPane(l, d.lw)
	d.click(l, np, "#359", "Add a hub…", named("button", "Add a hub…"))
	d.typeInto(l, np, "#359", "picard's address", starting("text field", "The hub's line"), d.picard.addr)
	d.typeInto(l, np, "#359", "picard's fingerprint", starting("text field", "Fingerprint"), d.picard.pin)
	d.typeInto(l, np, "#359", "picard's claim token", starting("text field", "Claim"), d.picard.claim)
	d.click(l, np, "#359", "Add", named("button", "Add"))
	d.vaultIfAsked(l)
	for _, k := range []*kakel{l, d.desktop, d.server} {
		d.awaitNet(k, "#359", "home, then picard, both reached", longest, func() string {
			r := k.state().Network.Relays
			if len(r) != 2 || r[0].Address != d.relay.addr || r[1].Address != d.picard.addr || r[1].Pin != d.picard.pin ||
				!r[0].Reached || !r[1].Reached {
				return fmt.Sprintf("%s's relays %+v", k.name, r)
			}
			return ""
		})
	}
	// Picard listed on the page, with its fingerprint
	d.needs(l, np, "#359", "picard listed", func(n node) bool { return n.shown() && strings.Contains(n.Name, d.picard.addr) })
}

// Step 14: the home relay is still gone (step 9 killed it). The laptop
// is taken away from home: it dials no LAN address from then on, and
// its windows on kakels reached directly lose their connection, as all
// three run on one computer, where the server's LAN address always
// answers. Within a minute the laptop shows picard reached and the home
// relay not, and opens a window on the server through picard.
func (d *day) throughPicard() {
	d.t.Helper()
	l := d.laptop
	if err := l.call("POST", "/away", nil, nil); err != nil {
		d.t.Fatalf("step %d: taking the laptop away from home: %v", d.n, err)
	}
	for _, k := range []*kakel{l, d.server} {
		d.awaitNet(k, "#359", "picard reached, the home relay not", time.Minute, func() string {
			r := k.state().Network.Relays
			if len(r) != 2 || r[0].Reached || !r[1].Reached {
				return fmt.Sprintf("%s's relays %+v", k.name, r)
			}
			return ""
		})
	}
	dev := d.device(l, "server")
	// The window on the server reached directly, if one was open, is let
	// go of with its panes, which end (#380), so the shell opened below
	// is a new one.
	d.awaitNet(l, "#359", "the laptop's panes on the server ended, as it left home", 30*time.Second, func() string {
		for _, p := range l.state().Panes {
			if p.Kind == "" && !p.Ended && strings.Contains(p.Machine, dev.ID) {
				return fmt.Sprintf("the pane %s on %s is still open", p.ID, p.Machine)
			}
		}
		return ""
	})
	began := time.Now()
	d.openShellOn(l, d.lw, dev, false)
	var path string
	d.awaitNet(l, "#359", "a window on the server, through picard", time.Minute, func() string {
		for _, x := range l.state().Network.Devices {
			if x.ID != dev.ID {
				continue
			}
			if x.Path == "relay" && x.Via == d.picard.addr {
				path = x.Path + " " + x.Via
				return ""
			}
			return fmt.Sprintf("the server's path is %q via %q", x.Path, x.Via)
		}
		return "the server is not in the laptop's devices"
	})
	d.t.Logf("step %d: the laptop reached the server %v after asking, %s", d.n, time.Since(began).Round(time.Millisecond), path)
}

// Step 6: the laptop shares picard with Share with your kakels in its
// gear menu (#353); it shows on the desktop.
func (d *day) shareMachine() {
	d.t.Helper()
	d.sharesTheMachine(d.desktop)
	d.showOnServer()
}

// sharesTheMachine shares picard from the laptop, and waits until it shows
// there and on the kakels others.
func (d *day) sharesTheMachine(others ...*kakel) {
	d.t.Helper()
	l := d.laptop
	l.command(d.lw, "Go to Machines")
	d.click(l, d.lw, "#353", sharedMachine+"'s gear menu", starting("button", "Settings for "+sharedMachine))
	d.click(l, d.lw, "#353", "Share with your computers", named("menu item", "Share with your computers"))
	for _, k := range append([]*kakel{l}, others...) {
		d.awaitNet(k, "#353", sharedMachine+" shared", longest, func() string {
			for _, m := range k.state().Network.Machines {
				if m.Name == sharedMachine {
					return ""
				}
			}
			return fmt.Sprintf("shared machines %+v", k.state().Network.Machines)
		})
	}
}

// saveNas starts the stand-in for nas, which lets in the laptop's key
// only, and saves it on the server's computer at home, with its host key
// in known_hosts there, as connecting to it once from the server leaves.
func (d *day) saveNas(home string) {
	d.t.Helper()
	d.nas = sshtest.New(d.t)
	if d.laptopKey != "" {
		d.nas.Accept(d.laptopKey)
	}
	host, port := d.nas.Host()
	dir := filepath.Join(home, ".config", "kakel")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		d.t.Fatal(err)
	}
	book := fmt.Sprintf(`{"version": 2, "servers": [{"name": %q, "address": %q, "port": %d, "user": "marcus"}]}`, shownMachine, host, port)
	if err := os.WriteFile(filepath.Join(dir, "servers.json"), []byte(book), 0o600); err != nil {
		d.t.Fatal(err)
	}
	ssh := filepath.Join(home, ".ssh")
	if err := os.MkdirAll(ssh, 0o700); err != nil {
		d.t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(ssh, "known_hosts"), []byte(d.nas.KnownHostsLine()+"\n"), 0o600); err != nil {
		d.t.Fatal(err)
	}
}

// showOnServer is #354's part of step 6: nas, saved on the server and
// shown, stands on the laptop under the server's card, and the laptop
// opens a terminal on it there, through the server: no question, the
// laptop signing in with its own key.
func (d *day) showOnServer() {
	d.t.Helper()
	if !d.shows {
		d.notBuilt("#354", "kakel -serve takes no -show")
	}
	l := d.laptop
	server := d.device(l, "server")
	var nas string
	d.awaitNet(l, "#354", shownMachine+", shown by the server", longest, func() string {
		for _, m := range l.state().Network.Machines {
			if m.Name == shownMachine && m.Kakel == server.ID {
				nas = m.ID
				return ""
			}
		}
		return fmt.Sprintf("machines %+v", l.state().Network.Machines)
	})
	// Machines toggles: opened only where no tab shows it, as step 6
	// opened it already.
	if len(l.findAll(d.lw, named("tab", "Machines"))) == 0 {
		l.command(d.lw, "Machines")
	}
	l.click(d.lw, "the Machines tab", named("tab", "Machines"))
	d.needs(l, d.lw, "#354", shownMachine+"'s card", named("group", shownMachine))
	d.click(l, d.lw, "#354", "Login Shell on "+shownMachine, onCard(shownMachine, named("button", "Login Shell")))
	var pane string
	for end := time.Now().Add(longest); pane == ""; time.Sleep(200 * time.Millisecond) {
		st := l.state()
		if len(st.Asks) > 0 {
			d.t.Fatalf("step %d: opening %s asks %+v: the server's record gives its host key, and the laptop its own key (#354)", d.n, shownMachine, st.Asks)
		}
		for _, p := range st.Panes {
			if p.Machine == nas && p.Kind == "" {
				pane = p.ID
			}
		}
		if time.Now().After(end) {
			d.t.Fatalf("step %d: no terminal on %s opened in %v (#354)", d.n, shownMachine, longest)
		}
	}
	l.intoTerminal(d.lw)
	l.typeUntil(d.lw, "shown-through-server\r", func() bool { return strings.Contains(l.screenOf(pane), "shown-through-server") })
	if d.nas.Conns() == 0 {
		d.t.Fatalf("step %d: %s was never connected to", d.n, shownMachine)
	}
}

// stillCard is the card of the kakel name in Machines in window win,
// once it stands still: the list moves as Machines opens and as rows
// grow in, and a control picked inside a card's bounds read while it
// moved is looked for in the wrong place.
func stillCard(k *kakel, win, name string) node {
	k.t.Helper()
	card := k.find(win, name+"'s card", named("group", name))
	for end := time.Now().Add(10 * time.Second); time.Now().Before(end); {
		time.Sleep(150 * time.Millisecond)
		now := k.find(win, name+"'s card", named("group", name))
		if now.Bounds == card.Bounds {
			return now
		}
		card = now
	}
	k.t.Fatalf("%s: %s's card kept moving for 10 seconds", k.name, name)
	return card
}

// openShellOn opens a shell on the kakel dev from its card in
// Machines › Your kakels, in window win (#350): no code, no
// fingerprint. With forward on, Forward agent in the card's menu is
// ticked first (#356). It returns the pane.
func (d *day) openShellOn(k *kakel, win string, dev netDevice, forward bool) string {
	d.t.Helper()
	k.command(win, "Go to Machines")
	d.needs(k, win, "#350", "Your computers", named("heading", "YOUR COMPUTERS"))
	d.needs(k, win, "#350", dev.Name+"'s card", named("group", dev.Name))
	// In sight first, below the others as it may be, and standing still.
	k.reveal(win, dev.Name+"'s card", named("group", dev.Name))
	stillCard(k, win, dev.Name)
	k.click(win, dev.Name+"'s card", named("group", dev.Name))
	if forward {
		// The card clicked has the keyboard: Shift+F10 opens its menu.
		k.key(win, "shift+f10")
		item := named("menu item", "Forward agent")
		n := d.needs(k, win, "#356", "Forward agent in the card's menu", item)
		if n.Checked {
			k.key(win, "escape")
		} else {
			k.clickAt(win, n)
		}
		d.awaitNet(k, "#356", "Forward agent on for "+dev.Name, 10*time.Second, func() string {
			for _, got := range k.state().Network.Devices {
				if got.ID == dev.ID && got.ForwardAgent {
					return ""
				}
			}
			return "it is off"
		})
	}
	// Panes open before, such as one on a machine the server shows
	// (#354), are not the server's.
	var before []string
	for _, p := range k.state().Panes {
		before = append(before, p.ID)
	}
	// Its first button says Open Window, or, connected already and
	// short of room, only its icon.
	open := func(n node) bool {
		return named("button", "Open Window")(n) || named("button", "app window")(n)
	}
	d.click(k, win, "#350", "Open Window", onCard(dev.Name, open))
	// A pane on the server, or a question: it opens by roster, with no
	// code and no fingerprint asked
	within := max(10*time.Second, d.patience)
	failed := func(st state) int {
		n := 0
		for _, s := range st.Notices {
			if strings.HasPrefix(s, "Couldn't connect to the kakel at "+dev.Name) {
				n++
			}
		}
		return n
	}
	fails, clicked := failed(k.state()), time.Now()
	toldOnce := false
	for end := time.Now().Add(within); ; time.Sleep(200 * time.Millisecond) {
		st := k.state()
		if len(st.Asks) > 0 {
			d.t.Fatalf("step %d: %s: opening %s asks %+v: no code, no fingerprint, by roster (#350)", d.n, k.name, dev.Name, st.Asks)
		}
		opened := false
		for _, p := range st.Panes {
			opened = opened || p.Kind == "" && p.Machine != "" && !slices.Contains(before, p.ID)
		}
		if opened {
			break
		}
		if time.Now().After(end) {
			if d.patience > 0 {
				d.t.Fatalf("step %d: %s: Open Window on %s opened no pane on it in %v; since the last click, nothing said why (#481). Notices: %q",
					d.n, k.name, dev.Name, within, st.Notices)
			}
			d.t.Fatalf("step %d: %s: not built yet: #350: Open Window on %s opened no pane on it in %v", d.n, k.name, dev.Name, within)
		}
		n := failed(st)
		told := d.patience > 0 && n > fails
		if told && d.clicksAgainIfNothing == "" && !d.standIn && toldOnce {
			// A stage that is on: the others come back by themselves, and a
			// person clicks again once, not for minutes.
			d.t.Fatalf("step %d: %s was told twice that it couldn't connect to %s: %q", d.n, k.name, dev.Name, st.Notices)
		}
		toldOnce = toldOnce || told
		quiet := d.patience > 0 && d.clicksAgainIfNothing != "" && time.Since(clicked) > 15*time.Second
		fails = min(fails, n)
		if told || quiet {
			// Clicked again, as a person does who was told it failed. One
			// who sees nothing happen at all is a bug (#481), and only a
			// stand-in that waits for it clicks again then.
			if told {
				d.t.Logf("step %d: %s was told it couldn't connect to %s (%q), and clicks Open Window again", d.n, k.name, dev.Name, st.Notices)
			} else {
				d.t.Logf("step %d: %s: Open Window on %s did nothing in %v, with no notice either, and it clicks again: %s, which this stage waits for",
					d.n, k.name, dev.Name, time.Since(clicked).Round(time.Second), d.clicksAgainIfNothing)
			}
			fails, clicked = n, time.Now()
			k.command(win, "Go to Machines")
			k.reveal(win, dev.Name+"'s card", named("group", dev.Name))
			d.click(k, win, "#350", "Open Window", onCard(dev.Name, open))
		}
	}
	p := k.serverPane(before...)
	// Tabs of other kakels, and ended ones of this one, can have names
	// that start the same: each is tried until this pane is in front.
	tried := 0
	k.await("its tab in front", func() string {
		st := k.state()
		if st.Focus[win] == p.ID {
			return ""
		}
		tabs := k.findAll(win, func(n node) bool { return n.shown() && n.Role == "tab" && strings.HasPrefix(n.Name, p.Title+" on ") })
		if len(tabs) > 0 {
			k.clickAt(win, tabs[tried%len(tabs)])
			tried++
		}
		time.Sleep(300 * time.Millisecond)
		return fmt.Sprintf("%s is, of the tabs %v", st.Focus[win], tabs)
	})
	k.intoTerminal(win)
	k.typeUntil(win, "X=kept-$$; echo \"rea\"\"dy $X\"\r", func() bool { return readyIn(k.screenOf(p.ID)) != "" })
	return p.ID
}

// Step 7: from the laptop, a shell on the server with forwarding on;
// ssh-add -l there lists the laptop's key (#350 opens it, #356 forwards
// the agent).
func (d *day) agentFollows() {
	d.t.Helper()
	l := d.laptop
	pane := d.openShellOn(l, d.lw, d.device(l, "server"), true)
	l.typeIn(d.lw, "ssh-add -l\r")
	d.awaitNet(l, "#356", "ssh-add -l on the server to list the laptop's key "+d.laptopKey, 30*time.Second, func() string {
		if sc := l.screenOf(pane); !strings.Contains(sc, d.laptopKey) {
			return fmt.Sprintf("the shell shows %q", sc)
		}
		return ""
	})
}

// Step 8: the server offers a port (a stand-in for T3 Code), the
// desktop turns it on by hand in Settings › Network (#358), and it
// answers on the desktop's localhost, at the same port.
//
// All the kakels run on this one computer, and the desktop listens on
// 127.0.0.1 at the port the server offers: so the stand-in listens on
// 127.0.0.2, another address of the loopback, at that port. The port
// is one testport gives, below the ports the system hands out by itself
// and given to no other test, so nothing takes it on 127.0.0.1 before
// the desktop listens.
func (d *day) portOnDesktop() {
	d.t.Helper()
	l, err := net.Listen("tcp", net.JoinHostPort("127.0.0.2", strconv.Itoa(testport.TCP(d.t))))
	if err != nil {
		d.t.Fatalf("step %d: the stand-in for T3 Code on 127.0.0.2: %v", d.n, err)
	}
	d.t.Cleanup(func() { _ = l.Close() })
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			_, _ = c.Write([]byte("t3 code here\n"))
			_ = c.Close()
		}
	}()
	d.offerPort(l.Addr().String())
	k := d.desktop
	np := d.networkPane(k, d.dw)
	d.click(k, np, "#358", "the port "+portName, starting("switch", portName))
	var local string
	d.awaitNet(k, "#358", "the port on, on this kakel's localhost", 30*time.Second, func() string {
		for _, p := range k.state().Network.Ports {
			if p.Name == portName && p.On && p.Local != "" {
				local = p.Local
				return ""
			}
		}
		return fmt.Sprintf("ports %+v", k.state().Network.Ports)
	})
	c, err := net.DialTimeout("tcp", local, 10*time.Second)
	if err != nil {
		d.t.Fatalf("step %d: the port at %s on the desktop: %v (#358)", d.n, local, err)
	}
	defer func() { _ = c.Close() }()
	_ = c.SetReadDeadline(time.Now().Add(10 * time.Second))
	line, err := bufio.NewReader(c).ReadString('\n')
	if err != nil || line != "t3 code here\n" {
		d.t.Fatalf("step %d: the port at %s on the desktop said %q, %v (#358)", d.n, local, line, err)
	}
}

// offerPort has the server offer the port at addr as T3 Code: a ports
// record (#358). It is started again as
//
//	kakel -serve -offer-port 'T3 Code=127.0.0.1:3773'
//
// with addr in place of 127.0.0.1:3773, and says it offers it.
func (d *day) offerPort(addr string) {
	d.t.Helper()
	if !d.takes("offer-port", "-serve") {
		d.notBuilt("#358", "kakel -serve takes no -offer-port")
	}
	d.server.stop()
	d.server = d.w.startServer("server's kakel", d.serverHome, "-offer-port", portName+"="+addr)
	d.joined(d.server, 3)
	d.awaitNet(d.server, "#358", "kakel -serve to say it offers "+portName, longest, func() string {
		if !strings.Contains(d.server.log.String(), "Offers:    "+portName+", at "+addr) {
			return "no \"Offers:    " + portName + "\" line printed"
		}
		return ""
	})
	d.awaitNet(d.desktop, "#358", "the desktop to see "+portName+" offered", longest, func() string {
		for _, p := range d.desktop.state().Network.Ports {
			if p.Name == portName {
				return ""
			}
		}
		return fmt.Sprintf("ports %+v", d.desktop.state().Network.Ports)
	})
}

// Step 19: the laptop shares a terminal of its own with an agent, and
// ticks the server on the share's page. An agent on the server, with
// kakel -mcp there and the share's code, reads that terminal. Unticked,
// it reads nothing more.
func (d *day) agentOnServer() {
	d.t.Helper()
	l, plan := d.laptop, "review/remote-agent-plan.md"
	server := d.device(l, "server")
	// New Tab opens on the machine of the pane in front, which step 7
	// left on the server: the laptop's own bash tab first.
	l.click(d.lw, "the laptop's own bash tab", named("tab", "bash"))
	l.command(d.lw, "New Tab")
	l.titled(d.lw, "for-agent")
	l.command(d.lw, "Share with Agent")
	var code string
	l.await("the agent share", func() string {
		for _, ag := range l.state().Agents {
			if ag.On && len(ag.Panes) == 1 && ag.Code != "" {
				code = ag.Code
				return ""
			}
		}
		return fmt.Sprintf("the agent shares are %+v", l.state().Agents)
	})
	page, _ := l.findAny("the agent share's page", named("label", "Its code"))
	tick := named("checkbox", server.Name)
	// On the box itself: a toast, as of the machine let go before, lies
	// over the middle of the row.
	press := func() {
		d.needs(l, page, plan, "the server's tick", tick)
		box := l.reveal(page, "the server's tick", tick)
		l.clickPoint(page, box.Bounds.Min.X+tall/2, box.Bounds.Min.Y+tall/2)
	}
	press()
	l.find(page, "the server ticked", func(n node) bool { return tick(n) && n.Checked })
	d.awaitNet(l, plan, "the server to be offered the share", longest, func() string {
		if !l.shows(page, named("label", "Connected"), 0) {
			return "the page does not say Connected"
		}
		return ""
	})
	ag := d.w.startAgent(d.serverHome)
	pane := ag.paneIn("for-agent", code)
	if said, failed := ag.tool("read_pane", map[string]any{"pane": pane}); failed || !strings.Contains(said, "$") {
		d.t.Fatalf("step %d: the agent on the server reads %q, failed %v", d.n, said, failed)
	}
	d.awaitNet(l, plan, "the page to show the agent there", longest, func() string {
		if !l.shows(page, named("label", "1 agent working"), 0) {
			return "the page does not say 1 agent working"
		}
		return ""
	})
	press()
	d.awaitNet(l, plan, "the agent to be put out", longest, func() string {
		if said, failed := ag.tool("read_pane", map[string]any{"pane": pane}); !failed {
			return fmt.Sprintf("it still reads %q", said)
		}
		return ""
	})
	if said, failed := ag.tool("use_session_code", map[string]any{"code": code}); !failed {
		d.t.Errorf("step %d: unticked, the code still opens %q on the server", d.n, said)
	}
}

// Step 9: the desktop, on the server's LAN, reaches it directly
// (#352): its chip says direct. The relay killed, its shell there keeps
// answering. Then, with picard killed too, as with the home internet
// down, the desktop lets go of its connection to the server and opens a
// new shell there: it connects directly, with no relay to go through.
// Picard starts again after.
//
// The roster names the relays by a name that isn't a private address
// (step 1), so the house is home only by the LAN addresses the relays
// say they have (B1 of the final review). With no private address on
// this computer, this step is skipped, and says so.
func (d *day) directWithoutRelay() {
	d.t.Helper()
	if d.lan == "" {
		d.t.Logf("!!!!! step %d SKIPPED: this computer's default route has no private (RFC 1918 or ULA) address, and #352 listens directly only on one", d.n)
		return
	}
	k := d.desktop
	dev := d.device(k, "server")
	if d.serverShell == "" {
		// Step 5 skipped: no shell on the server yet.
		d.serverShell = d.openShellOn(k, d.dw, dev, false)
		d.serverX = readyIn(k.screenOf(d.serverShell))
	} else {
		// Back to step 5's shell, which later steps may have left.
		title := ""
		for _, p := range k.state().Panes {
			if p.ID == d.serverShell {
				title = p.Title
			}
		}
		k.click(d.dw, "the shell on the server's tab", func(n node) bool {
			return n.shown() && n.Role == "tab" && strings.HasPrefix(n.Name, title+" on ")
		})
		k.intoTerminal(d.dw)
	}
	direct := func() string {
		for _, x := range k.state().Network.Devices {
			if x.ID == dev.ID {
				if x.Path != "direct" {
					return fmt.Sprintf("the server's path is %q", x.Path)
				}
				return ""
			}
		}
		return fmt.Sprintf("the server %s is not in the desktop's devices", dev.ID)
	}
	d.awaitNet(k, "#352", "the server reached directly", 30*time.Second, direct)
	d.relay.kill()
	k.typeIn(d.dw, "echo \"sa\"\"me $X\"\r")
	d.awaitNet(k, "#352", "the shell on the server to answer with the relay gone", 30*time.Second, func() string {
		if sc := k.screenOf(d.serverShell); !strings.Contains(sc, "same "+d.serverX) {
			return fmt.Sprintf("the shell shows %q", sc)
		}
		return direct()
	})

	// Every relay gone: a new connection goes directly, or nowhere.
	if d.picard != nil {
		d.picard.kill()
		defer d.picard.start()
	}
	if err := k.call("POST", "/hangup", nil, nil); err != nil {
		d.t.Fatalf("step %d: letting go of the desktop's connection to the server: %v", d.n, err)
	}
	title := ""
	d.awaitNet(k, "#352", "the desktop's window on the server to let go", 30*time.Second, func() string {
		for _, p := range k.state().Panes {
			if p.ID == d.serverShell && !p.Ended {
				return fmt.Sprintf("the pane %s is still open", p.ID)
			} else if p.ID == d.serverShell {
				title = p.Title
			}
		}
		return ""
	})
	if title != "" {
		// The ended pane closed, so the steps after find the new
		// shell's tab, not one of the same name.
		k.click(d.dw, "the ended tab", func(n node) bool {
			return n.shown() && n.Role == "tab" && strings.HasPrefix(n.Name, title+" on ")
		})
		k.command(d.dw, "Close Tab")
		d.awaitNet(k, "#352", "the ended pane to close", 10*time.Second, func() string {
			for _, p := range k.state().Panes {
				if p.ID == d.serverShell {
					return fmt.Sprintf("the ended pane %s is still there", p.ID)
				}
			}
			return ""
		})
	}
	d.serverShell = d.openShellOn(k, d.dw, dev, false)
	d.serverX = readyIn(k.screenOf(d.serverShell))
	d.awaitNet(k, "#352", "the new shell on the server to go directly, every relay gone", 30*time.Second, direct)
	d.t.Logf("a new shell on the server with every relay gone: %s", d.serverX)
}

// Step 10: with the network relay still gone, the laptop shares a
// window with a link through the public relay, and a guest in a
// browser types in it (#360 keeps links beside the network).
func (d *day) shareLink() {
	d.t.Helper()
	l := d.laptop
	// New Tab opens on the machine of the pane in front, which step 6
	// left on nas: the laptop's own bash tab first, so alpha is a shell
	// on this computer.
	l.click(d.lw, "the laptop's own bash tab", named("tab", "bash"))
	l.command(d.lw, "New Tab")
	l.titled(d.lw, "alpha")
	sp := l.sharing(d.lw)
	l.addRelay(sp)
	// The network relay is listed, but only for your kakels
	home := networkName + " (your computers only)"
	d.needs(l, sp, "#360", "the network relay listed as "+home, func(n node) bool { return n.shown() && strings.Contains(n.Name, home) })
	id := l.newShareOf(sp, "alpha")
	// and the share's page offers it nowhere
	if nodes, err := l.read(sp); err == nil {
		for _, n := range nodes {
			if n.shown() && (strings.Contains(n.Name, home) || strings.Contains(n.Name, d.relay.addr)) {
				d.t.Fatalf("step %d: the share's page offers the network relay for links: %+v (#360)", d.n, n)
			}
		}
	}
	link := l.newLink(sp, id)
	if strings.Contains(link, d.relay.addr) {
		d.t.Fatalf("step %d: the link %q is on the network relay (#360)", d.n, link)
	}
	p := d.w.guest(link)
	d.w.join(l, p, "Bo")
	alpha := l.paneTitled("alpha")
	p.Await("the pane", fmt.Sprintf(`kakelGuest.state().panes.includes(%q)`, alpha), longest)
	d.w.typeAsGuest(p, "alpha", "echo guest-$((6*7))\r")
	d.awaitNet(l, "#360", "the guest's typing in alpha", longest, func() string {
		if sc := l.screenOf(alpha); !strings.Contains(sc, "guest-42") {
			return fmt.Sprintf("alpha shows %q", sc)
		}
		return ""
	})
}

// Step 11: the relay back, the laptop removes the desktop with Remove
// from network… in its card's ⋯ menu (#355). Within 5 seconds the desktop says
// so, its shell on the server ends, and its next try to open the server
// is refused. From the other side: the server lets go of what it served
// the desktop, the relay refuses the desktop's old device key, and what
// is sealed after the removal doesn't open with the desktop's copy.
func (d *day) removeDesktop() {
	d.t.Helper()
	if !d.relay.running() {
		d.relay.start()
	}
	l, k := d.laptop, d.desktop
	dev := d.device(l, "admin")
	server := d.device(k, "server")
	// Both back on the relay first, so the 5 seconds time the removal
	// only, not the reconnecting
	reached := func(k *kakel) string {
		if r := k.state().Network.Relays; len(r) == 0 || !r[0].Reached {
			return fmt.Sprintf("%s's relays %+v", k.name, r)
		}
		return ""
	}
	d.awaitNet(k, "#350", "the desktop back on the relay", longest, func() string { return reached(k) })
	d.awaitNet(l, "#350", "the laptop back on the relay, the desktop online", longest, func() string {
		if why := reached(l); why != "" {
			return why
		}
		for _, x := range l.state().Network.Devices {
			if x.ID == dev.ID && !x.Online {
				return fmt.Sprintf("the desktop is away: %+v", x)
			}
		}
		return ""
	})
	l.command(d.lw, "Go to Machines")
	l.reveal(d.lw, dev.Name+"'s card", named("group", dev.Name))
	d.click(l, d.lw, "#355", dev.Name+"'s menu", onCard(dev.Name, named("button", "ellipsis")))
	// The desktop forgets its copy and keys once removed: a copy of
	// them is taken first, to try them after, as a thief who kept them
	// would. And what the server serves it now, to see it end.
	deskCopy := d.copyNetwork(k)
	servedBefore := d.server.state().Serving.Clients
	d.click(l, d.lw, "#355", "Remove from network…", named("menu item", "Remove from network…"))
	d.vaultIfAsked(l)
	remove := func(n node) bool { return n.shown() && named("button", "Remove")(n) }
	win, ok := l.anyShows(remove, 30*time.Second)
	if !ok {
		d.notBuilt("#355", "Remove from network… asks no question with a Remove button")
	}
	gone := func(st state) string {
		if !slices.Contains(st.Notices, "This kakel was removed from "+networkName) || st.Network.ID != "" {
			return fmt.Sprintf("notices %q, network %+v", st.Notices, st.Network)
		}
		// Its shell on the server ends: the pane closes, or stays, as
		// panes whose connection was ended do, saying why.
		for _, p := range st.Panes {
			if p.ID == d.serverShell && !p.Ended {
				return fmt.Sprintf("its shell on the server, pane %s, is still open", p.ID)
			}
		}
		return ""
	}
	// The desktop is watched from the click on, on a clock of its own:
	// looking for a vault question that never comes takes seconds of
	// the test's, not of the removal's.
	seen := make(chan time.Time, 1)
	stop := make(chan struct{})
	defer close(stop)
	d.click(l, win, "#355", "Remove", remove)
	removed := time.Now()
	go func() {
		last := ""
		for {
			select {
			case <-stop:
				return
			case <-time.After(100 * time.Millisecond):
			}
			var st state
			if k.call("GET", "/state", nil, &st) != nil {
				continue
			}
			why := gone(st)
			if why == "" {
				seen <- time.Now()
				return
			}
			if why != last {
				// Each new reason once, to read where a slow one waited.
				d.t.Logf("step %d: %v after Remove: %s", d.n, time.Since(removed).Round(time.Millisecond), why)
				last = why
			}
		}
	}()
	// The vault may ask again; the clock starts once it has its password
	if d.vaultIfAsked(l) {
		removed = time.Now()
	}
	// Looking for the vault question may outlast the 5 seconds: a time
	// already seen wins over the deadline, which select would pick
	// between at random.
	var at time.Time
	select {
	case at = <-seen:
	case <-time.After(time.Until(removed.Add(5 * time.Second))):
		select {
		case at = <-seen:
		default:
		}
	}
	if at.IsZero() {
		d.t.Fatalf("step %d: %s: waited 5s for the desktop told it was removed (#355 makes this pass): %s", d.n, k.name, gone(k.state()))
	}
	took := at.Sub(removed)
	if took > 5*time.Second {
		d.t.Fatalf("step %d: the desktop was told it was removed %v after Remove, over 5 seconds (#355)", d.n, took.Round(time.Millisecond))
	}
	d.t.Logf("step %d: the desktop was refused %v after Remove", d.n, took.Round(time.Millisecond))
	for _, x := range l.state().Network.Devices {
		if x.ID == dev.ID {
			d.t.Fatalf("step %d: the laptop still lists the desktop: %+v (#355)", d.n, x)
		}
	}
	d.serverLetGo(servedBefore)
	d.oldKeyRefused(deskCopy, l)
	d.refused(k, server)
}

// networkFolder is the folder kakel k keeps its network in.
func (d *day) networkFolder(k *kakel) string {
	d.t.Helper()
	var dir string
	_ = filepath.WalkDir(k.home, func(path string, e fs.DirEntry, err error) error {
		if err != nil || dir != "" {
			return nil
		}
		if !e.IsDir() && e.Name() == "member.json" && filepath.Base(filepath.Dir(filepath.Dir(path))) == "network" &&
			!strings.HasPrefix(filepath.Base(filepath.Dir(path)), ".") {
			dir = filepath.Dir(path)
			return filepath.SkipAll
		}
		return nil
	})
	if dir == "" {
		d.t.Fatalf("step %d: %s keeps no network folder under %s", d.n, k.name, k.home)
	}
	return dir
}

// copyNetwork copies kakel k's network folder, its keys and copy, to a
// folder of the test's, and returns it.
func (d *day) copyNetwork(k *kakel) string {
	d.t.Helper()
	from := d.networkFolder(k)
	to := filepath.Join(d.t.TempDir(), filepath.Base(from))
	err := filepath.WalkDir(from, func(path string, e fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(from, path)
		if e.IsDir() {
			return os.MkdirAll(filepath.Join(to, rel), 0o700)
		}
		b, err := os.ReadFile(path)
		if errors.Is(err, fs.ErrNotExist) {
			// Replaced while copied.
			return nil
		}
		if err != nil {
			return err
		}
		return os.WriteFile(filepath.Join(to, rel), b, 0o600)
	})
	if err != nil {
		d.t.Fatalf("step %d: copy %s's network folder: %v", d.n, k.name, err)
	}
	return to
}

// serverLetGo checks the server lets go of what it served the desktop
// before the removal: of the clients it listed then, at least one is
// gone, within 5 seconds (#355).
func (d *day) serverLetGo(before []struct{ Name, From, As string }) {
	d.t.Helper()
	if len(before) == 0 {
		d.t.Logf("step %d: the server listed no clients before the removal; the old key is checked at the relay only", d.n)
		return
	}
	d.awaitNet(d.server, "#355", "the server letting go of the desktop", 5*time.Second, func() string {
		now := d.server.state().Serving.Clients
		for _, c := range before {
			if !slices.Contains(now, c) {
				return ""
			}
		}
		return fmt.Sprintf("the server still serves %+v", now)
	})
}

// oldKeyRefused checks, with deskCopy, the desktop's network folder as
// it was before the removal, that the relay refuses its device key, and
// that what the laptop l holds now, sealed again under the new data
// key, doesn't open with the keys the desktop held (#355).
//
// The same requests with the laptop's keys, from the same place, are
// answered first: so a relay this test can't reach, or one that answers
// nobody, isn't taken for one that refuses the old key. Its control
// socket isn't opened with the laptop's keys: a second one with the same
// key turns the laptop's own out.
func (d *day) oldKeyRefused(deskCopy string, l *kakel) {
	d.t.Helper()
	desk, err := netmember.Open(deskCopy)
	if err != nil {
		d.t.Fatalf("step %d: open the copy of the desktop's network: %v", d.n, err)
	}
	lap, err := netmember.Open(d.copyNetwork(l))
	if err != nil {
		d.t.Fatalf("step %d: open the copy of the laptop's network: %v", d.n, err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	now, err := lap.Client()
	if err != nil {
		d.t.Fatal(err)
	}
	defer now.Close()
	if _, err := now.Rosters(ctx, 0); err != nil {
		d.t.Fatalf("step %d: with the laptop's own keys, the relay can't be asked for the roster either, so the old key's refusal would prove nothing: %v", d.n, err)
	}
	if _, err := now.Records(ctx, 0); err != nil {
		d.t.Fatalf("step %d: with the laptop's own keys, the relay can't be asked for the records either, so the old key's refusal would prove nothing: %v", d.n, err)
	}
	c, err := desk.Client()
	if err != nil {
		d.t.Fatal(err)
	}
	defer c.Close()
	refused := func(what string, err error) {
		d.t.Helper()
		switch {
		case err == nil:
			d.t.Fatalf("step %d: the relay lets the desktop's old device key %s (#355)", d.n, what)
		case !relay.KeyRefused(err):
			d.t.Fatalf("step %d: the desktop's old device key, asking to %s, fails, but not as a key the relay refuses: %v (#355)", d.n, what, err)
		}
	}
	_, err = c.Rosters(ctx, 0)
	refused("read the roster", err)
	_, err = c.Records(ctx, 0)
	refused("read the records", err)
	ctl, err := c.Control(ctx)
	if err == nil {
		_ = ctl.Close()
	}
	refused("open its control socket", err)
	ring, err := desk.Store.Keyring(desk.Keys.Box)
	if err != nil {
		d.t.Fatal(err)
	}
	r, err := lap.Roster()
	if err != nil {
		d.t.Fatal(err)
	}
	recs, err := lap.Store.Records()
	if err != nil {
		d.t.Fatal(err)
	}
	after := 0
	for _, sl := range recs {
		if sl.Epoch != r.Epoch {
			continue
		}
		after++
		if _, _, err := network.Unseal(r.Network, sl, ring); !errors.Is(err, network.ErrNoKey) {
			d.t.Fatalf("step %d: the desktop's keys open record %s, sealed after its removal: %v (#355)", d.n, sl.ID, err)
		}
	}
	if after == 0 {
		d.t.Fatalf("step %d: the laptop holds no record sealed under the new data key (#355)", d.n)
	}
	d.t.Logf("step %d: the desktop's old key is refused, and none of %d records sealed after opens with its keys", d.n, after)
}

// refused checks that k, removed, cannot open the kakel dev any more
// (#355): if its card still shows, Open Window opens no pane there and
// a notice says it was refused.
func (d *day) refused(k *kakel, dev netDevice) {
	d.t.Helper()
	k.command(d.dw, "Go to Machines")
	card := func(n node) bool { return n.shown() && named("group", dev.Name)(n) }
	if !k.shows(d.dw, card, 5*time.Second) {
		d.t.Logf("step %d: the desktop shows no card for %s to try any more", d.n, dev.Name)
		return
	}
	panes := len(k.state().Panes)
	k.click(d.dw, dev.Name+"'s card", card)
	d.click(k, d.dw, "#355", "Open Window", onCard(dev.Name, named("button", "Open Window")))
	d.awaitNet(k, "#355", "the desktop's try to open "+dev.Name+" refused", 30*time.Second, func() string {
		st := k.state()
		if len(st.Panes) > panes {
			return fmt.Sprintf("it opened a pane: %+v", st.Panes)
		}
		for _, s := range st.Notices {
			if l := strings.ToLower(s); strings.Contains(l, "refused") || strings.Contains(l, "removed") {
				return ""
			}
		}
		return fmt.Sprintf("notices %q", st.Notices)
	})
}

// Step 12: the relay loses all it held, and every admin is gone. The
// server pushes its copy back to the empty relay (#351). A fresh kakel
// recovers with the code (#349) and reads picard back (#353).
//
// Losing the relay here keeps its certificate (the roster pins it) and
// wipes its roster and records, as #351's "wipe the relay's -dir and
// restart it" does; the server is the one kakel left with a copy.
// An empty relay takes the first roster pushed to it, as it does at
// create; the kakels check the roster's signatures themselves, so a
// relay trusts none of it.
func (d *day) recover() {
	d.t.Helper()
	d.laptop.stop()
	d.desktop.stop()
	d.relay.stop()
	for _, f := range []string{"roster.json", "records.log"} {
		if err := os.Remove(filepath.Join(d.relay.dir, f)); err != nil && !os.IsNotExist(err) {
			d.t.Fatal(err)
		}
	}
	d.relay.start()
	k := d.w.start("a fresh kakel", d.w.newComputer("fresh"))
	d.fresh, d.fw = k, k.front()
	np := d.networkPane(k, d.fw)
	d.click(k, np, "#465", "Recover a network", named("button", "Recover a network"))
	// The sheet of a network with a relay names it, and its fingerprint.
	d.typeInto(k, np, "#465", "the recovery sheet", paperField, onOneLine(d.paper))
	d.passphraseAsked(k, np, "#465")
	d.click(k, np, "#465", "Next", func(n node) bool { return named("button", "Next")(n) && !n.Disabled })
	d.saysWhoStays(k, np)
	// A new code made at once: the old one is spent
	d.paper, d.code = d.keepsPaper(k, np, d.code)
	d.awaitNet(k, "#351", "the config back, "+sharedMachine+" in it", longest, func() string {
		n := k.state().Network
		if n.Name != networkName || !n.Admin {
			return fmt.Sprintf("network %+v", n)
		}
		for _, m := range n.Machines {
			if m.Name == sharedMachine {
				return ""
			}
		}
		return fmt.Sprintf("shared machines %+v", n.Machines)
	})
}

// netState is a kakel's network, as app/e2e.go's e2eNetwork, as JSON.
type netState struct {
	ID       string      `json:"id"`
	Name     string      `json:"name"`
	Roster   int         `json:"roster"`
	Admin    bool        `json:"admin"`
	Sync     string      `json:"sync"`
	Devices  []netDevice `json:"devices"`
	Machines []struct {
		ID, Name, Address string
		Kakel             string
	} `json:"machines"`
	Relays []struct {
		Name, Address, Pin string
		Reached            bool
		WireGuard          string
	} `json:"relays"`
	Ports []struct {
		Kakel, Name, Local string
		On, AtStart        bool
	} `json:"ports"`
	// Lend are this kakel's SSH keys and how each is lent, Carried the
	// keys carried to each kakel by device ID, and Borrowed the keys
	// other kakels lend this one (#357).
	Lend []struct {
		Fingerprint, Mode string
	} `json:"lend"`
	Carried  map[string][]string `json:"carried"`
	Borrowed []string            `json:"borrowed"`
	// Phones, PhoneAddrs, PhoneNames and Code are the network's phones
	// (#406, e2e/phones_test.go): its phones, the address map, the names
	// switch, and the exact text of the QR code shown now.
	Phones     []netPhone     `json:"phones"`
	PhoneAddrs []netPhoneAddr `json:"phoneAddrs"`
	PhoneNames bool           `json:"phoneNames"`
	Code       string         `json:"code"`
	// HubPort is the UDP port of the hub the kakel runs, 0 for none
	// (#462).
	HubPort int `json:"hubPort"`
}

// netDevice is one of the kakels in a network.
type netDevice struct {
	ID, Name, Role string
	This, Online   bool
	Path, Via      string
	ForwardAgent   bool
	// Direct are the LAN addresses it listens on, as its device record
	// says.
	Direct []string
}
