package e2e_test

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/marrasen/kakel/e2e/wgphone"
)

// The stages of the goal of "A network from nothing". e2e/NOTHING.md
// tells the builders of its issues how to turn theirs on.

// nothingStage is one stage of Robin's day.
type nothingStage struct {
	// name is what the report and the screenshots call it.
	name, what string
	// needs are the issues it needs built, by their numbers on GitHub,
	// and on is its switch: true once they all are. A stage that is off
	// waits, and is never called passed.
	needs []int
	on    bool
	// real does the stage through the pages the plan has. It must always
	// compile, and say what is missing where it runs too early.
	real func(*newcomer)
	// standIn does as much of the stage as today's kakel can, so the
	// stages after have something to stand on. nil when it can do none.
	standIn func(*newcomer)
	// relayOnly says the stand-in is of use only while the hub is the
	// stand-in relay too.
	relayOnly bool
}

// nothingStages are the stages, in the order of the day.
func nothingStages() []nothingStage {
	return []nothingStage{
		{name: "networks", what: "each computer has a network of its own, and only a forwarded port gets in", on: true,
			real: (*newcomer).networks},
		{name: "make", what: "the desktop makes the network, as its hub, and one UDP port is forwarded", needs: []int{460, 461, 462, 466},
			real: (*newcomer).make, standIn: (*newcomer).makeToday},
		{name: "laptop", what: "the laptop joins at home, and windows open both ways", needs: []int{462, 467},
			real: (*newcomer).laptopJoins, standIn: (*newcomer).laptopJoinsToday},
		{name: "cabin", what: "kakel -serve joins from behind another router, and the first computer opens a window there", needs: []int{462, 467},
			real: (*newcomer).cabinJoins, standIn: (*newcomer).cabinJoinsToday},
		{name: "away", what: "the laptop is carried to the office, and windows still open both ways", needs: []int{461, 462},
			real: (*newcomer).laptopAway, standIn: (*newcomer).laptopAwayToday},
		{name: "office", what: "a workstation joins at the office with an invite the laptop made there", needs: []int{462, 466, 467},
			real: (*newcomer).officeJoins, standIn: (*newcomer).officeJoinsToday},
		{name: "machine", what: "a machine shared on the desktop arrives on the others", needs: []int{462},
			real: (*newcomer).machine, standIn: (*newcomer).machine},
		{name: "secret", what: "a password saved on the desktop arrives on the laptop, and on no server", needs: []int{472, 473, 474},
			real: (*newcomer).secret},
		{name: "phone", what: "a phone on mobile data opens a service in the cabin", needs: []int{462, 468},
			real: (*newcomer).phone, standIn: (*newcomer).phoneToday},
		{name: "restart", what: "the hub is restarted, and the others come back by themselves", needs: []int{462},
			real: (*newcomer).restart, standIn: (*newcomer).restartToday},
		{name: "remove", what: "the workstation is removed, and its old keys open nothing", needs: []int{462},
			real: (*newcomer).remove, standIn: (*newcomer).remove},
		{name: "newhub", what: "the desktop dies, and the laptop takes over as the hub", needs: []int{464},
			real: (*newcomer).newHub},
		{name: "lost", what: "every laptop and desktop is lost, and a new computer recovers all from the cabin's copy", needs: []int{465, 474},
			real: (*newcomer).lost, standIn: (*newcomer).lostToday, relayOnly: true},
	}
}

// TestFromNothing is the goal of the milestone "A network from nothing"
// (#459, review/network-from-nothing-plan.md): Robin, who has never
// heard of a relay, makes a network with one UDP port forwarded at home.
// Each computer is in a network of its own behind a pretend router
// (homenet_linux_test.go), each kakel on a private X server, and Robin
// clicks and types through the real pages.
//
// It fails when the hub listens on a TCP port other than Direct at
// home's, at any moment of the day.
//
// Most of it waits for the issues that build it. A stage that waits is
// either left out, or done over a stand-in: today's network relay, over
// TCP, run beside the desktop's kakel. Neither is called passed: while
// any stage waits, the test ends as skipped, and says which do.
//
// It runs only when KAKEL_E2E_NOTHING is set. What it needs of the
// computer is then no reason to skip: without it, the test fails.
// KAKEL_E2E_NOTHING_ON, as "462,466" or "phone", does the stages of
// those issues, or so called, for real before they are on, for the one
// building them. KAKEL_E2E_SHOTS names a folder for a picture of
// each window after each stage.
func TestFromNothing(t *testing.T) {
	if os.Getenv("KAKEL_E2E_NOTHING") == "" {
		t.Skip("the goal of a network from nothing: set KAKEL_E2E_NOTHING=1 to run it")
	}
	if share := os.Getenv(insideEnv); share != "" {
		nothingInside(t, share)
		return
	}
	for _, name := range []string{"Xvfb", "ip", "nft"} {
		if _, err := exec.LookPath(name); err != nil {
			t.Fatalf("this test needs %s: %v", name, err)
		}
	}
	// Built out here, where modules can still be fetched.
	exe, err := buildKakel()
	if err != nil {
		t.Fatal(err)
	}
	share, all := t.TempDir(), nothingStages()
	err = enterNetworks(t, share, "KAKEL_E2E_EXE="+exe)
	b, readErr := os.ReadFile(filepath.Join(share, "report.json"))
	var rep []nothingResult
	if readErr == nil {
		readErr = json.Unmarshal(b, &rep)
	}
	text := nothingReport(rep)
	t.Logf("\n%s", text)
	if to := os.Getenv("GITHUB_STEP_SUMMARY"); to != "" {
		if f, err := os.OpenFile(to, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644); err == nil {
			_, _ = io.WriteString(f, "### A network from nothing\n\n```\n"+text+"```\n")
			_ = f.Close()
		}
	}
	if err != nil || readErr != nil {
		t.Fatalf("a network from nothing: %v", errors.Join(err, readErr))
	}
	if len(rep) != len(all) {
		t.Fatalf("a network from nothing: %d of %d stages were reported", len(rep), len(all))
	}
	if n := len(slices.DeleteFunc(rep, func(r nothingResult) bool { return r.State == "PASSED" })); n > 0 {
		said := fmt.Sprintf("NOT the goal yet: %d of %d stages wait for the issues named above", n, len(all))
		if os.Getenv("GITHUB_ACTIONS") != "" {
			// Said on the run's page too, where a skipped test is not seen.
			fmt.Printf("\n::warning title=A network from nothing::%s\n", said)
		}
		t.Skip(said)
	}
}

// nothingResult is how a stage went.
type nothingResult struct {
	Name, What string
	// State is PASSED, STAND-IN, WAITS, FAILED, or EARLY for one tried
	// with KAKEL_E2E_NOTHING_ON.
	State string
	Waits []int
	Took  time.Duration
}

// nothingReport says how the stages went, one a line.
func nothingReport(rep []nothingResult) string {
	var b strings.Builder
	for _, r := range rep {
		fmt.Fprintf(&b, "%-9s %-9s %6s  %s\n", r.State, r.Name, r.Took.Round(time.Second), r.What)
		switch r.State {
		case "STAND-IN":
			fmt.Fprintf(&b, "%28sNOT PASSED: done with today's pages. Waits for %s\n", "", numbers(r.Waits))
		case "EARLY":
			fmt.Fprintf(&b, "%28sNOT PASSED: tried early. Waits for %s\n", "", numbers(r.Waits))
		case "WAITS":
			fmt.Fprintf(&b, "%28sNOT RUN. Waits for %s\n", "", numbers(r.Waits))
		}
	}
	return b.String()
}

// nothingInside is the day, in the pretend internet.
func nothingInside(t *testing.T, share string) {
	xvfb, err := exec.LookPath("Xvfb")
	if err != nil {
		t.Fatal(err)
	}
	net := newHomeNet(t, share)
	w := &world{t: t, exe: os.Getenv("KAKEL_E2E_EXE"), xvfb: xvfb, displays: map[string]string{}, on: net.on}
	d := &newcomer{day: &day{w: w, t: t, skip: map[int]bool{}}, net: net}
	stages := nothingStages()
	early := map[string]bool{}
	for f := range strings.FieldsFuncSeq(os.Getenv("KAKEL_E2E_NOTHING_ON"), func(r rune) bool { return r == ',' || r == ' ' }) {
		f = strings.TrimPrefix(f, "#")
		_, err := strconv.Atoi(f)
		if err != nil && !slices.ContainsFunc(stages, func(s nothingStage) bool { return s.name == f }) {
			t.Fatalf("KAKEL_E2E_NOTHING_ON: %q is no issue, and no stage", f)
		}
		early[f] = true
	}
	var rep []nothingResult
	keep := func() {
		b, err := json.Marshal(rep)
		if err == nil {
			err = os.WriteFile(filepath.Join(share, "report.json"), b, 0o600)
		}
		if err != nil {
			t.Error(err)
		}
	}
	defer keep()
	done := nothingDone(t)
	for i, s := range stages {
		d.n = i + 1
		r := nothingResult{Name: s.name, What: s.what, State: "PASSED"}
		do := s.real
		if !s.on {
			r.Waits = slices.DeleteFunc(slices.Clone(s.needs), func(n int) bool { return slices.Contains(done, n) })
		}
		switch {
		case len(r.Waits) > 0 && (early[s.name] || !slices.ContainsFunc(r.Waits, func(n int) bool { return !early[strconv.Itoa(n)] })):
			r.State = "EARLY"
			t.Logf("!!!!! stage %d, %s, TRIED EARLY (KAKEL_E2E_NOTHING_ON), with issues %v not done: %s", d.n, s.name, r.Waits, s.what)
		case len(r.Waits) > 0 && (s.standIn == nil || s.relayOnly && d.hub.relay == nil):
			r.State = "WAITS"
			t.Logf("!!!!! stage %d, %s, WAITS for issues %v, and is not run: %s", d.n, s.name, r.Waits, s.what)
			rep = append(rep, r)
			continue
		case len(r.Waits) > 0:
			r.State, do = "STAND-IN", s.standIn
			t.Logf("!!!!! stage %d, %s, WAITS for issues %v: done with today's pages as a stand-in", d.n, s.name, r.Waits)
		default:
			t.Logf("stage %d, %s: %s", d.n, s.name, s.what)
		}
		start := time.Now()
		func() {
			// FAILED unless it comes back: a Fatal ends the goroutine here.
			state := r.State
			r.State = "FAILED"
			defer func() {
				r.Took = time.Since(start)
				rep = append(rep, r)
				d.shoot(s.name)
			}()
			do(d)
			d.checkHub()
			if s.on && d.hub.relay != nil {
				t.Fatalf("stage %d, %s, is on, but the hub is still the stand-in, a relay over TCP: turn on the stage make first", d.n, s.name)
			}
			if !t.Failed() {
				r.State = state
			}
		}()
		t.Logf("stage %d, %s: %s in %v", d.n, s.name, r.State, r.Took.Round(time.Millisecond))
	}
}

// Robin's computers, as each is called in the network.
const (
	robinDesktop = "robin-desktop"
	robinLaptop  = "robin-laptop"
	robinOffice  = "robin-office"
	robinCabin   = "cabin"
	robinNew     = "robin-new"
)

// secretName and secretValue are the password Robin saves.
const (
	secretName  = "Robins bank"
	secretValue = "correct-horse-from-nothing-7731"
)

// newcomer is Robin's day: day's laptop, desktop and server, which is
// the box in the cabin, with what is only here.
type newcomer struct {
	*day
	net *homeNet
	hub hub
	// office is the workstation, and ow its window.
	office *kakel
	ow     string
	// desktopHome is the desktop's computer.
	desktopHome string
	// t3 stands in for T3 Code in the cabin.
	t3 *standIn
	// sheet is the recovery sheet, as Copy copied it.
	sheet string
	// synced says the stage secret ran.
	synced bool
	// asked counts the shells asked whose they are.
	asked int
	stray *strays
}

// hub is where the kakels meet.
type hub struct {
	// home is the computer it runs on, and port its one port.
	home string
	port int
	// relay is the stand-in: today's network relay, over TCP. nil once
	// the hub is a kakel, and then no TCP is let through.
	relay *netRelay
	// everything says today's switch for Everything was used there
	// (everythingOn), which listens at 127.0.0.1:2222 too.
	everything bool
}

// setHub says where the hub is from now on, and watches it.
func (d *newcomer) setHub(h hub) {
	d.t.Helper()
	d.hub = h
	if d.stray != nil {
		d.stray.stop()
	}
	d.stray = d.watch(h)
}

// strays are TCP ports seen open on the hub's computer that may not be.
type strays struct {
	stop func()
	mu   sync.Mutex
	seen []string
	err  error
}

// watch looks at the hub's computer until stopped, for a TCP port open
// that may not be. One open for a moment only, between two looks, gets
// past; one a stranger could find doesn't.
func (d *newcomer) watch(h hub) *strays {
	d.t.Helper()
	ns := d.net.computer(h.home)
	s := &strays{}
	stop, done := make(chan struct{}), make(chan struct{})
	s.stop = sync.OnceFunc(func() { close(stop); <-done })
	go func() {
		defer close(done)
		var last []string
		for {
			select {
			case <-stop:
				return
			case <-time.After(300 * time.Millisecond):
			}
			now, err := strayTCP(d.net, ns, h)
			s.mu.Lock()
			if err != nil {
				s.err = err
			}
			// Twice in a row: kakel writes down Direct at home's port
			// just after it opens it.
			for _, a := range now {
				if slices.Contains(last, a) && !slices.Contains(s.seen, a) {
					s.seen = append(s.seen, a)
				}
			}
			s.mu.Unlock()
			last = now
		}
	}()
	d.t.Cleanup(s.stop)
	return s
}

// strayTCP lists where the hub's computer listens on TCP and may not: it
// may at the port Direct at home uses, and where the tests drive kakel.
// With the stand-in, at the relay's two ports too.
func strayTCP(n *homeNet, ns *netns, h hub) ([]string, error) {
	at, err := n.boundIn(ns, "tcp")
	if err != nil {
		return nil, err
	}
	driven, err := filepath.Glob(filepath.Join(h.home, "e2e-*.addr"))
	if err != nil {
		return nil, err
	}
	var may []string
	for _, f := range driven {
		b, err := os.ReadFile(f)
		if err != nil {
			return nil, err
		}
		may = append(may, string(b))
	}
	direct, err := directPorts(h.home)
	if err != nil {
		return nil, err
	}
	var out []string
	for _, a := range at {
		switch {
		case slices.Contains(may, a.String()):
		case a.Addr().IsPrivate() && slices.Contains(direct, int(a.Port())):
		case h.relay != nil && (int(a.Port()) == h.relay.port || a.Addr().IsLoopback()):
		case h.everything && a.String() == "127.0.0.1:2222":
		default:
			out = append(out, a.String())
		}
	}
	return out, nil
}

// directPorts are the ports the kakel at home keeps for Direct at home,
// on the same LAN (app/netlan.go): lan.json in its network's folder.
func directPorts(home string) ([]int, error) {
	files, err := filepath.Glob(filepath.Join(home, ".config", "kakel", "network", "*", "lan.json"))
	if err != nil {
		return nil, err
	}
	var out []int
	for _, f := range files {
		b, err := os.ReadFile(f)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, err
		}
		var kept struct {
			Port int `json:"port"`
		}
		if err := json.Unmarshal(b, &kept); err != nil {
			return nil, fmt.Errorf("%s: %w", f, err)
		}
		out = append(out, kept.Port)
	}
	return out, nil
}

// checkHub fails where the hub had a TCP port open, or where something
// but UDP came in from the internet.
func (d *newcomer) checkHub() {
	d.t.Helper()
	if d.stray == nil {
		return
	}
	d.stray.mu.Lock()
	seen, err := slices.Clone(d.stray.seen), d.stray.err
	d.stray.mu.Unlock()
	if err != nil {
		d.t.Fatalf("step %d: the TCP ports open on the hub's computer: %v", d.n, err)
	}
	if len(seen) > 0 {
		d.t.Fatalf("step %d: the hub's computer listens on TCP at %v: it may only at the port of Direct at home", d.n, seen)
	}
	tcp, udp := d.net.cameIn("home", "tcp"), d.net.cameIn("home", "udp")
	d.t.Logf("stage %d: through home's port forward so far: %d UDP, %d TCP", d.n, udp, tcp)
	if d.hub.relay != nil {
		return
	}
	if tcp > 0 {
		d.t.Fatalf("step %d: %d TCP segments came in from the internet: the hub needs one UDP port", d.n, tcp)
	}
	at, err := d.net.bound(d.hub.home, "udp")
	if err != nil {
		d.t.Fatal(err)
	}
	if !slices.ContainsFunc(at, portIs(d.hub.port)) {
		d.t.Fatalf("step %d: nothing on the hub's computer has UDP %d, only %v", d.n, d.hub.port, at)
	}
}

// shoot keeps a picture of each window of each kakel running, where
// KAKEL_E2E_SHOTS names a folder.
func (d *newcomer) shoot(stage string) {
	dir := os.Getenv("KAKEL_E2E_SHOTS")
	if dir == "" {
		return
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		d.t.Error(err)
		return
	}
	// Until what moves has come to rest.
	time.Sleep(time.Second)
	for _, k := range []*kakel{d.desktop, d.laptop, d.office, d.fresh} {
		var wins []win
		if k == nil || k.call("GET", "/windows", nil, &wins) != nil {
			continue
		}
		for _, w := range wins {
			res, err := k.http.Get("http://" + k.addr + "/shot?w=" + w.ID)
			if err != nil {
				continue
			}
			b, err := io.ReadAll(res.Body)
			_ = res.Body.Close()
			if err == nil && res.StatusCode == http.StatusOK {
				err = os.WriteFile(filepath.Join(dir, fmt.Sprintf("%02d-%s-%s-%s.png", d.n, stage, filepath.Base(k.home), w.ID)), b, 0o644)
			}
			if err != nil {
				d.t.Logf("a picture of %s: %v", k.name, err)
			}
		}
	}
}

// saying is anything shown that says text.
func saying(text string) match {
	return func(n node) bool {
		return n.shown() && (strings.Contains(n.Name, text) || strings.Contains(n.Value, text))
	}
}

// field is a text field whose name says text.
func field(text string) match {
	return func(n node) bool { return n.Role == "text field" && saying(text)(n) }
}

// checked is a box or switch called name, that is on or off.
func checked(name string, on bool) match {
	return func(n node) bool {
		return n.shown() && (n.Role == "checkbox" || n.Role == "switch" || n.Role == "radio button") && strings.HasPrefix(n.Name, name) && n.Checked == on
	}
}

// next goes on to a page's next step. The plan doesn't say what the
// button is called: "Next", until the mockups of #466 do.
func (d *newcomer) next(k *kakel, win, issue string) {
	d.t.Helper()
	d.click(k, win, issue, "Next", func(n node) bool { return named("button", "Next")(n) && !n.Disabled })
}

// copies clicks the button called button, and returns what it copied.
func (d *newcomer) copies(k *kakel, win, issue, button string) string {
	d.t.Helper()
	before := k.state().Copied
	d.click(k, win, issue, button, named("button", button))
	var got string
	d.awaitNet(k, issue, button+" to copy", 30*time.Second, func() string {
		if got = k.state().Copied; got == "" || got == before {
			return fmt.Sprintf("copied %q", got)
		}
		return ""
	})
	return got
}

// called is the kakel called name in k's network.
func (d *newcomer) called(k *kakel, name string) netDevice {
	d.t.Helper()
	var got netDevice
	d.awaitNet(k, "#462", name+" among its kakels, online", longest, func() string {
		devs := k.state().Network.Devices
		for _, dev := range devs {
			if dev.Name == name && dev.Online {
				got = dev
				return ""
			}
		}
		return fmt.Sprintf("devices %+v", devs)
	})
	return got
}

// opens has k open a window on the kakel called name from its card, as
// Robin does, and types in the shell there to see whose it is. Where one
// is open on it already, Open Window goes to that.
func (d *newcomer) opens(k *kakel, win, name string) {
	d.t.Helper()
	dev := d.called(k, name)
	pane := ""
	for _, p := range k.state().Panes {
		if p.Kind == "" && !p.Ended && strings.Contains(p.Machine, dev.ID) {
			pane = p.ID
		}
	}
	if pane == "" {
		pane = d.openShellOn(k, win, dev, false)
	} else {
		k.command(win, "Go to Machines")
		k.reveal(win, name+"'s card", named("group", name))
		open := func(n node) bool { return named("button", "Open Window")(n) || named("button", "app window")(n) }
		d.click(k, win, "#350", "Open Window", inside(open, stillCard(k, win, name)))
		k.await("the window open on "+name+" in front", func() string {
			if f := k.state().Focus[win]; f != pane {
				return f + " is"
			}
			return ""
		})
		k.intoTerminal(win)
	}
	d.asked++
	k.typeIn(win, fmt.Sprintf("echo \"at\"-%d-$(basename $HOME)\r", d.asked))
	want := fmt.Sprintf("at-%d-%s", d.asked, name)
	d.awaitNet(k, "#462", "the shell to be on "+name, 30*time.Second, func() string {
		if sc := k.screenOf(pane); !strings.Contains(sc, want) {
			return fmt.Sprintf("it shows %q", sc)
		}
		return ""
	})
	for _, dev := range k.state().Network.Devices {
		if dev.Name == name {
			d.t.Logf("stage %d: %s opened a window on %s: %s %s", d.n, k.name, name, dev.Path, dev.Via)
		}
	}
}

// Stage networks: the pretend internet is what the stages after take it
// for. A test that can't fail proves nothing, so each check is seen to
// catch what it is there to catch.
func (d *newcomer) networks() {
	d.t.Helper()
	d.desktopHome = d.w.newComputer(robinDesktop)
	desk := d.net.computer(d.desktopHome)
	if got := desk.addr.String(); got != "192.168.1.20" {
		d.t.Fatalf("the desktop is at %s", got)
	}
	elsewhere := d.w.newComputer("elsewhere")
	d.net.move(elsewhere, "cabin")
	const port = 24873
	tcpIn, udpIn, stop := d.net.echo(d.desktopHome, port)

	// What the watch must see: a TCP port open on every address
	if got, err := strayTCP(d.net, desk, hub{home: d.desktopHome, port: port}); err != nil || len(got) != 1 || !strings.HasSuffix(got[0], ":"+strconv.Itoa(port)) {
		d.t.Fatalf("a TCP port is open on the desktop, and the check for one says %q, %v", got, err)
	}
	s := d.watch(hub{home: d.desktopHome, port: port})
	d.until("the watch to see the TCP port", func() string {
		s.mu.Lock()
		defer s.mu.Unlock()
		if len(s.seen) == 0 {
			return "it saw none"
		}
		return ""
	})
	s.stop()

	// Before the forward, nothing gets in
	try := func(proto, to string) bool { return d.net.reaches(elsewhere, proto, to, port) }
	for _, proto := range []string{"tcp", "udp"} {
		for _, to := range []string{homeName, "192.168.1.20"} {
			if try(proto, to) {
				d.t.Fatalf("%s to %s got in from the cabin with no port forwarded", proto, to)
			}
		}
	}
	// With UDP forwarded, UDP does, and TCP still doesn't
	d.net.forward("udp", port, d.desktopHome)
	if !try("udp", homeName) {
		d.t.Fatal("UDP to the forwarded port didn't get in from the cabin")
	}
	if try("tcp", homeName) {
		d.t.Fatal("TCP got in from the cabin with only UDP forwarded")
	}
	// The router sends what is for its own name back in
	if !d.net.reaches(d.desktopHome, "udp", homeName, port) {
		d.t.Fatal("UDP to home's own name didn't get back in at home")
	}
	if udpIn() == 0 || tcpIn() != 0 {
		d.t.Fatalf("the desktop heard %d UDP and %d TCP", udpIn(), tcpIn())
	}
	if u, c := d.net.cameIn("home", "udp"), d.net.cameIn("home", "tcp"); u == 0 || c != 0 {
		d.t.Fatalf("home's router counted %d UDP and %d TCP", u, c)
	}
	stop()
	d.net.unforward("udp", port, "home")
	d.net.countAnew("home")
	d.net.unplug(elsewhere)
}

// until waits for why to say nothing is wrong.
func (d *newcomer) until(what string, why func() string) {
	d.t.Helper()
	last := ""
	for end := time.Now().Add(longest); ; time.Sleep(200 * time.Millisecond) {
		if last = why(); last == "" {
			return
		}
		if time.Now().After(end) {
			d.t.Fatalf("step %d: waited for %s: %s", d.n, what, last)
		}
	}
}

// startDesktop starts kakel on the first computer, with a machine saved.
func (d *newcomer) startDesktop() {
	d.t.Helper()
	d.saveMachine(d.desktopHome, sharedMachine)
	d.desktop = d.w.start("the desktop's kakel", d.desktopHome)
	d.dw = d.desktop.front()
}

// Stage make, "1. The first computer" in the plan.
func (d *newcomer) make() {
	d.t.Helper()
	d.startDesktop()
	k := d.desktop
	const at = "#466"
	np := d.networkPane(k, d.dw)
	d.needs(k, np, at, "what a network is for", saying("Your computers, together."))
	d.needs(k, np, at, "Join one", named("button", "Join one"))
	d.needs(k, np, at, "Recover one", named("button", "Recover one"))
	d.click(k, np, at, "Make a network", named("button", "Make a network"))

	// Step 1, Name
	d.needs(k, np, at, "the name, filled in", func(n node) bool { return n.shown() && n.Role == "text field" && n.Value == networkName })
	d.next(k, np, at)

	// Step 2, Where do your computers meet?
	d.needs(k, np, at, "the question where they meet", saying("Where do your computers meet?"))
	d.needs(k, np, at, "This computer, picked", checked("This computer", true))
	d.needs(k, np, at, "Start kakel when I sign in, ticked", checked("Start kakel when I sign in", true))
	d.needs(k, np, at, "Keep this computer awake, ticked", checked("Keep this computer awake", true))
	d.next(k, np, at)

	// Step 3, Away from home: what the page says goes into the router
	d.needs(k, np, at, "the protocol, UDP", func(n node) bool { return n.shown() && n.Name == "UDP" })
	d.needs(k, np, at, "this computer's address", saying("192.168.1.20"))
	d.needs(k, np, at, "Open the router's page", named("button", "Open the router's page"))
	port := 0
	d.needs(k, np, at, "a port from 20000 to 32000", func(n node) bool {
		p, err := strconv.Atoi(n.Name)
		if err != nil || !n.shown() || p < 20000 || p > 32000 {
			return false
		}
		port = p
		return true
	})
	d.net.forward("udp", port, d.desktopHome)
	d.typeInto(k, np, at, "the address the router shows", field("address your router shows"), homeAddr)
	d.typeInto(k, np, at, "the home's name", field("home's name on the internet"), homeName)
	d.next(k, np, at)

	// Step 4, What to share, with a passphrase first, as there is none yet
	d.passphraseAsked(k, np, at)
	d.whatToShare(k, np, at)

	// Step 5, Your way back in
	d.keepSheet(k, np, at)

	// Step 6, Done
	d.needs(k, np, at, "that Home is ready", saying(networkName+" is ready"))
	d.needs(k, np, at, "that nobody came in yet", saying("Nobody has come in from outside yet"))
	d.needs(k, np, at, "Add a computer…", named("button", "Add a computer…"))
	d.awaitNet(k, at, "the network made", longest, func() string {
		if n := k.state().Network; n.ID == "" || n.Name != networkName || len(n.Devices) != 1 {
			return fmt.Sprintf("network %+v", n)
		}
		return ""
	})
	d.setHub(hub{home: d.desktopHome, port: port})
}

// passphraseAsked types a new passphrase for the secrets, which a
// computer with none is asked for.
func (d *newcomer) passphraseAsked(k *kakel, win, issue string) {
	d.t.Helper()
	pass := func(n node) bool {
		return n.shown() && n.Role == "text field" && strings.Contains(strings.ToLower(n.Name), "passphrase")
	}
	d.needs(k, win, issue, "a passphrase for your secrets", pass)
	for _, f := range k.findAll(win, pass) {
		k.clickAt(win, f)
		k.typeIn(win, vaultPassword)
	}
	d.next(k, win, issue)
}

// whatToShare goes through What to share as it is filled in: the other
// computers may use this one, and the passwords stay here.
func (d *newcomer) whatToShare(k *kakel, win, issue string) {
	d.t.Helper()
	d.needs(k, win, issue, "Let my other computers use this one, on", checked("Let my other computers use this one", true))
	d.next(k, win, issue)
}

// keepSheet keeps the recovery sheet, as Robin does on paper. It says
// where home is, beside the code.
func (d *newcomer) keepSheet(k *kakel, win, issue string) {
	d.t.Helper()
	d.sheet = d.copies(k, win, issue, "Copy")
	if !strings.Contains(d.sheet, homeName) {
		d.t.Fatalf("step %d: the recovery sheet doesn't say %s (%s): %q", d.n, homeName, issue, d.sheet)
	}
	d.needs(k, win, issue, "Save a backup…", named("button", "Save a backup…"))
	d.click(k, win, issue, "I have it on paper", checked("I have it on paper", false))
	d.next(k, win, issue)
}

// makeToday is make with today's pages: the hub's place is taken by
// today's network relay, run beside the desktop's kakel, over TCP, with
// a TCP port forwarded.
//
// Once a kakel can be the hub (#462), start it here in the relay's place
// and call setHub with no relay: from then on no stage may use TCP.
func (d *newcomer) makeToday() {
	d.t.Helper()
	d.startDesktop()
	port := 0
	if err := d.net.on(d.desktopHome, func() error { port = freePort(d.t, ""); return nil }); err != nil {
		d.t.Fatal(err)
	}
	d.net.forward("tcp", port, d.desktopHome)
	d.net.forward("udp", port, d.desktopHome)
	d.relay = d.w.startNetworkRelay(d.desktopHome, "", homeName, port, "-wireguard-listen", "0.0.0.0:"+strconv.Itoa(port))
	d.setHub(hub{home: d.desktopHome, port: port, relay: d.relay})
	d.createOn(d.desktop, d.dw)
}

// everythingOn lets the other kakels use k, with today's switch for it.
func (d *newcomer) everythingOn(k *kakel, win string) {
	d.t.Helper()
	sp := k.sharing(win)
	k.click(sp, "Everything", starting("list item", "Everything"))
	k.click(sp, "Everything's switch", func(n node) bool { return starting("switch", "Turn ")(n) && !n.Checked })
	k.await("Everything on", func() string {
		if sv := k.state().Serving; !sv.On {
			return fmt.Sprintf("serving %+v", sv)
		}
		return ""
	})
	if k.home == d.hub.home {
		h := d.hub
		h.everything = true
		d.setHub(h)
	}
}

// everythingAgain says yes to the question today's kakel asks as it
// starts, where Everything was on as it closed.
func (d *newcomer) everythingAgain(k *kakel) {
	d.t.Helper()
	win, _ := k.findAny("the question whether to turn Everything on again", saying("Turn on the Everything share again?"))
	k.click(win, "Turn On", named("button", "Turn On"))
	k.await("Everything on again", func() string {
		if st := k.state(); !st.Serving.On || len(st.Asks) > 0 {
			return fmt.Sprintf("serving %+v, asks %+v", st.Serving, st.Asks)
		}
		return ""
	})
}

// line has by make the one line that adds a computer.
func (d *newcomer) line(by *kakel, win string) string {
	d.t.Helper()
	np := d.networkPane(by, win)
	d.click(by, np, "#467", "Add a computer…", named("button", "Add a computer…"))
	line := d.copies(by, np, "#467", "Copy")
	if strings.ContainsAny(strings.TrimSpace(line), " \n") || !strings.HasPrefix(line, "kakelnet2.") && !strings.Contains(line, "kakel://network?") {
		d.t.Fatalf("step %d: Add a computer… copied %q, not one line (#467)", d.n, line)
	}
	return line
}

// fourWords is a set of words to compare, as "anchor lemon quiet stone".
var fourWords = regexp.MustCompile(`^[a-z]+ [a-z]+ [a-z]+ [a-z]+$`)

// letIn has by let in the computer called name: it shows three sets of
// words, and Robin picks the one shows says the other computer shows.
func (d *newcomer) letIn(by *kakel, name string, shows func(words string) bool) {
	d.t.Helper()
	win, ok := by.anyShows(saying("Let "+name+" in?"), longest)
	if !ok {
		d.t.Fatalf("step %d: not built yet: #467: %s doesn't ask \"Let %s in?\"", d.n, by.name, name)
	}
	d.needs(by, win, "#467", "None of these", named("button", "None of these"))
	sets := by.findAll(win, func(n node) bool { return n.shown() && fourWords.MatchString(n.Name) })
	var right, seen []string
	for _, n := range sets {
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
	d.click(by, win, "#467", "the right words", func(n node) bool { return n.shown() && n.Name == right[0] })
	d.vaultIfAsked(by)
}

// joinsWith has k join with line, in Settings › Network › Join one, and
// by let it in. Then devices kakels are in the network.
func (d *newcomer) joinsWith(by, k *kakel, win, line string, devices int) {
	d.t.Helper()
	const at = "#467"
	np := d.networkPane(k, win)
	d.click(k, np, at, "Join one", named("button", "Join one"))
	d.typeInto(k, np, at, "the line", func(n node) bool { return n.shown() && n.Role == "text field" }, line)
	d.next(k, np, at)
	d.passphraseAsked(k, np, at)
	d.whatToShare(k, np, at)
	d.needs(k, np, at, "four words", func(n node) bool { return n.shown() && fourWords.MatchString(n.Name) })
	d.letIn(by, filepath.Base(k.home), func(words string) bool {
		return len(k.findAll(np, func(n node) bool { return n.shown() && n.Name == words })) > 0
	})
	d.joinedTo(by, k, devices)
}

// startLaptop starts kakel on the laptop, at home.
func (d *newcomer) startLaptop() {
	d.t.Helper()
	d.laptopHome = d.w.newComputer(robinLaptop)
	d.laptop = d.w.start("the laptop's kakel", d.laptopHome)
	d.lw = d.laptop.front()
}

// Stage laptop, "2. The laptop, at home".
func (d *newcomer) laptopJoins() {
	d.t.Helper()
	line := d.line(d.desktop, d.dw)
	d.startLaptop()
	d.joinsWith(d.desktop, d.laptop, d.lw, line, 2)
	d.bothWays()
}

func (d *newcomer) laptopJoinsToday() {
	d.t.Helper()
	invite := d.inviteFrom(d.desktop, d.dw, "Laptop or desktop")
	d.startLaptop()
	d.joinBy(d.desktop, d.laptop, d.lw, invite, 2)
	// Today's switch refuses while there is nobody to let in, so the
	// first computer's goes on now too.
	d.everythingOn(d.desktop, d.dw)
	d.everythingOn(d.laptop, d.lw)
	d.bothWays()
}

// bothWays opens a window on the first computer from the laptop, and on
// the laptop from the first computer.
func (d *newcomer) bothWays() {
	d.t.Helper()
	d.opens(d.laptop, d.lw, robinDesktop)
	d.opens(d.desktop, d.dw, robinLaptop)
}

// startCabin starts kakel -serve in the cabin, joining with line, and
// offering the stand-in for T3 Code there.
func (d *newcomer) startCabin(line string) {
	d.t.Helper()
	d.serverHome = d.w.newComputer(robinCabin)
	d.net.move(d.serverHome, "cabin")
	if err := d.net.on(d.serverHome, func() error { d.t3 = newStandIn(d.t, robinCabin); return nil }); err != nil {
		d.t.Fatal(err)
	}
	d.server = d.w.startServer("the cabin's kakel", d.serverHome, "-network-join", line, "-offer-port", portName+"="+d.t3.addr)
}

// Stage cabin, "4. The box in the cabin". -install, which makes a
// service of it, is left out: the tests may start none on this computer.
func (d *newcomer) cabinJoins() {
	d.t.Helper()
	d.startCabin(d.line(d.laptop, d.lw))
	d.letIn(d.laptop, robinCabin, func(words string) bool { return strings.Contains(d.server.log.String(), words) })
	d.cabinIn()
}

func (d *newcomer) cabinJoinsToday() {
	d.t.Helper()
	d.startCabin(d.invite("Server"))
	var fp string
	d.awaitNet(d.server, "#349", "kakel -serve -network-join to print its fingerprint", longest, func() string {
		if fp = deviceKeyIn(d.server.log.String()); fp == "" {
			return "no \"Device key: SHA256:…\" line printed"
		}
		return ""
	})
	d.approve(fp)
	d.cabinIn()
}

// cabinIn checks that the cabin is in, through home's router, and opens
// windows there.
func (d *newcomer) cabinIn() {
	d.t.Helper()
	d.joinedTo(d.desktop, d.server, 3)
	proto := "udp"
	if d.hub.relay != nil {
		proto = "tcp"
	}
	if d.net.cameIn("home", proto) == 0 {
		d.t.Fatalf("step %d: the cabin joined, and no %s came in through home's router", d.n, proto)
	}
	d.opens(d.desktop, d.dw, robinCabin)
	d.opens(d.laptop, d.lw, robinCabin)
}

// Stage away: the laptop leaves home, on another network with another
// address, and finds the hub from there by itself.
func (d *newcomer) laptopAway() {
	d.t.Helper()
	d.net.move(d.laptopHome, "office")
	d.letGo(d.laptop)
	d.letGo(d.desktop)
	// "Waking and roaming" (#461): it notices within a keep-alive or two,
	// so a click that fails at first works soon.
	d.patience = 45 * time.Second
	d.awayBothWays()
}

// laptopAwayToday is laptopAway with kakel on the laptop started again
// there: over TCP it takes today's relay about two minutes to notice
// that the laptop's old connection is dead, and until then nobody can
// open a window on it.
func (d *newcomer) laptopAwayToday() {
	d.t.Helper()
	d.net.move(d.laptopHome, "office")
	d.laptop.stop()
	d.laptop = d.w.start("the laptop's kakel, at the office", d.laptopHome)
	d.lw = d.laptop.front()
	d.everythingAgain(d.laptop)
	d.back(d.laptop)
	d.letGo(d.desktop)
	d.patience = 45 * time.Second
	d.awayBothWays()
}

// awayBothWays is bothWays with the laptop at the office.
func (d *newcomer) awayBothWays() {
	d.t.Helper()
	defer func() { d.patience = 0 }()
	d.bothWays()
	for _, dev := range d.laptop.state().Network.Devices {
		if dev.Name == robinDesktop && dev.Path == "direct" {
			d.t.Fatalf("step %d: at the office, the laptop says it reaches the desktop directly, at home: %+v", d.n, dev)
		}
	}
}

// letGo waits for k to be back with the hub, and ends its windows on
// other kakels, so the next ones are new.
func (d *newcomer) letGo(k *kakel) {
	d.t.Helper()
	d.back(k)
	if err := k.call("POST", "/hangup", nil, nil); err != nil {
		d.t.Fatalf("step %d: ending %s's windows on the others: %v", d.n, k.name, err)
	}
}

// back waits for k to reach the hub.
func (d *newcomer) back(k *kakel) {
	d.t.Helper()
	d.awaitNet(k, "#461", "the hub reached", longest, func() string {
		if r := k.state().Network.Relays; len(r) == 0 || !r[0].Reached {
			return fmt.Sprintf("hubs %+v", r)
		}
		return ""
	})
}

// startOffice starts kakel on the workstation, at the office.
func (d *newcomer) startOffice() {
	d.t.Helper()
	home := d.w.newComputer(robinOffice)
	d.net.move(home, "office")
	d.office = d.w.start("the workstation's kakel", home)
	d.ow = d.office.front()
}

// Stage office, "3. The office workstation, from the office".
func (d *newcomer) officeJoins() {
	d.t.Helper()
	line := d.line(d.laptop, d.lw)
	d.startOffice()
	d.joinsWith(d.laptop, d.office, d.ow, line, 4)
	np := d.networkPane(d.desktop, d.dw)
	d.needs(d.desktop, np, "#466", "that the hub was reached from outside", saying("Reached from outside"))
	d.opens(d.office, d.ow, robinDesktop)
	d.opens(d.desktop, d.dw, robinOffice)
}

func (d *newcomer) officeJoinsToday() {
	d.t.Helper()
	invite := d.invite("Laptop or desktop")
	d.startOffice()
	d.joinAsAdmin(d.office, d.ow, invite, 4)
	d.everythingOn(d.office, d.ow)
	d.opens(d.office, d.ow, robinDesktop)
	d.opens(d.desktop, d.dw, robinOffice)
}

// Stage machine: the machine saved on the desktop, shared from its gear
// menu, is on all the others, the server too.
func (d *newcomer) machine() {
	d.t.Helper()
	k := d.desktop
	if !d.holdsMachine(k) {
		k.command(d.dw, "Go to Machines")
		d.click(k, d.dw, "#353", sharedMachine+"'s gear menu", starting("button", "Settings for "+sharedMachine))
		d.click(k, d.dw, "#353", "Share with your kakels", named("menu item", "Share with your kakels"))
	}
	for _, k := range []*kakel{k, d.laptop, d.office, d.server} {
		d.awaitNet(k, "#462", sharedMachine+" shared", longest, func() string {
			if !d.holdsMachine(k) {
				return fmt.Sprintf("shared machines %+v", k.state().Network.Machines)
			}
			return ""
		})
	}
	d.laptop.command(d.lw, "Go to Machines")
	d.needs(d.laptop, d.lw, "#353", sharedMachine+"'s card", named("group", sharedMachine))
}

// holdsMachine says whether the shared machine is on k.
func (d *newcomer) holdsMachine(k *kakel) bool {
	d.t.Helper()
	for _, m := range k.state().Network.Machines {
		if m.Name == sharedMachine {
			return true
		}
	}
	return false
}

// syncSwitch is the switch that syncs the secrets.
const syncSwitch = "Keep passwords and notes the same on my laptops and desktops"

// Stage secret, "Syncing secrets".
func (d *newcomer) secret() {
	d.t.Helper()
	const at = "#474"
	k, l := d.desktop, d.laptop
	sw := d.secretsIn(k, d.dw)
	d.click(k, sw, at, "Add Secret", named("button", "Add Secret"))
	for _, f := range []struct{ name, text string }{{"Name", secretName}, {"User name", "robin"}, {"Password", secretValue}} {
		k.click(sw, "the "+f.name, named("text field", f.name))
		k.key(sw, "ctrl+a")
		k.typeIn(sw, f.text)
	}
	k.click(sw, "Save", named("button", "Save"))
	k.find(sw, "the password saved", saying(secretName))
	d.click(k, sw, at, "the switch to sync", checked(syncSwitch, false))
	// The laptop joined before there was anything to sync, so it asks,
	// and both show four words, as for a join.
	lsw := d.secretsIn(l, d.lw)
	d.click(l, lsw, at, "the switch to sync", checked(syncSwitch, false))
	win, ok := k.anyShows(saying("Give "+robinLaptop+" your "), longest)
	if !ok {
		d.t.Fatalf("step %d: not built yet: %s: the desktop doesn't ask whether to give %s the passwords", d.n, at, robinLaptop)
	}
	var right string
	for _, n := range k.findAll(win, func(n node) bool { return n.shown() && fourWords.MatchString(n.Name) }) {
		if len(l.findAll(lsw, func(m node) bool { return m.shown() && m.Name == n.Name })) > 0 {
			right = n.Name
		}
	}
	if right == "" {
		d.t.Fatalf("step %d: the desktop shows none of the laptop's words (%s)", d.n, at)
	}
	d.click(k, win, at, "the laptop's words", func(n node) bool { return n.shown() && n.Name == right })
	d.synced = true
	d.holdsSecret(l, d.lw)
	// The cabin is a server: it holds sealed records, and none of the words.
	d.saysNowhere(d.serverHome, secretValue)
	d.saysNowhere(d.serverHome, secretName)
}

// secretsIn opens Secrets in window win of k, unlocked, and is the
// window it shows in.
func (d *newcomer) secretsIn(k *kakel, win string) string {
	d.t.Helper()
	k.command(win, "Manage Secrets")
	d.vaultIfAsked(k)
	sw, _ := k.findAny("Secrets", named("button", "Add Secret"))
	return sw
}

// holdsSecret wants the desktop's password on k, name and value.
func (d *newcomer) holdsSecret(k *kakel, win string) {
	d.t.Helper()
	sw := d.secretsIn(k, win)
	d.click(k, sw, "#474", secretName, saying(secretName))
	d.click(k, sw, "#474", "Show", named("button", "Show"))
	d.needs(k, sw, "#474", "the password's value", saying(secretValue))
}

// saysNowhere wants text in no file under dir.
func (d *newcomer) saysNowhere(dir, text string) {
	d.t.Helper()
	out, err := exec.Command("grep", "-rlFa", "--devices=skip", "--", text, dir).Output()
	var exit *exec.ExitError
	switch {
	case err == nil:
		d.t.Fatalf("step %d: %q stands in %s", d.n, text, out)
	case errors.As(err, &exit) && exit.ExitCode() == 1:
		// None holds it.
	default:
		d.t.Fatalf("step %d: looking for %q: %v", d.n, text, err)
	}
}

// Stage phone, "5. The phone". The phone is on the internet, on mobile
// data: it gets in through home's port forward, at the hub's one port.
func (d *newcomer) phone() {
	d.t.Helper()
	const at = "#468"
	l := d.laptop
	np := d.networkPane(l, d.lw)
	d.click(l, np, at, "Add a phone…", named("button", "Add a phone…"))
	d.vaultIfAsked(l)
	d.needs(l, np, at, "what the phone is for", saying("A phone opens web pages and SSH on your computers"))
	d.click(l, np, at, portName+", to pick", checked(portName, false))
	d.next(l, np, at)
	p := &phones{day: d.day}
	d.onPhone(p.code(":"+strconv.Itoa(d.hub.port), ""))
}

// phoneToday is phone with today's pages: the relay's WireGuard is put
// in the network by hand, then an address, then the phone.
func (d *newcomer) phoneToday() {
	d.t.Helper()
	l := d.laptop
	np := d.networkPane(l, d.lw)
	if d.hub.relay != nil {
		// A hub's WireGuard is in the network from the start.
		d.click(l, np, "#413", "Add to the network", named("button", "Add to the network"))
		d.vaultIfAsked(l)
	}
	p := &phones{day: d.day}
	p.await("the relay's WireGuard in the network", longest, func() string {
		if r := l.state().Network.Relays; r[0].WireGuard != "in" {
			return fmt.Sprintf("relays %+v", r)
		}
		return ""
	})
	addr := "10.98.99.2:" + d.t3.port
	p.pickPort(np, robinCabin, portName, addr)
	p.addIt(np, d.called(l, robinCabin).ID, portName, addr)
	p.openAddPhone()
	p.nameIt(np, phoneName)
	d.onPhone(p.code(":"+strconv.Itoa(d.hub.port), ""))
	p.click(l, np, "#413", "Done", named("button", "Done"))
}

// onPhone has the phone scan conf, and open T3 Code in the cabin.
func (d *newcomer) onPhone(conf string) {
	d.t.Helper()
	c, err := wgphone.Parse(conf)
	if err != nil {
		d.t.Fatalf("step %d: the phone can't read its code: %v", d.n, err)
	}
	if want := homeName + ":" + strconv.Itoa(d.hub.port); c.Endpoint != want {
		d.t.Fatalf("step %d: the phone's code leads to %s, not to the hub's one port, %s", d.n, c.Endpoint, want)
	}
	ph, err := wgphone.Up(conf)
	if err != nil {
		d.t.Fatalf("step %d: %v", d.n, err)
	}
	defer ph.Close()
	if err := ph.AwaitHandshake(30 * time.Second); err != nil {
		d.t.Fatalf("step %d: the phone, on mobile data: %v", d.n, err)
	}
	d.until("T3 Code in the cabin on the phone", func() string {
		var at string
		for _, a := range d.laptop.state().Network.PhoneAddrs {
			if a.Port == portName {
				at = a.Addr
			}
		}
		if at == "" {
			return "it has no address"
		}
		r, err := ph.HTTP(10 * time.Second).Get("http://" + at + "/")
		if err != nil {
			return err.Error()
		}
		defer func() { _ = r.Body.Close() }()
		if b, err := io.ReadAll(r.Body); err != nil || string(b) != d.t3.says() {
			return fmt.Sprintf("%s: %q, %v", r.Status, b, err)
		}
		return ""
	})
}

// Stage restart: Robin closes kakel on the desktop, which says what that
// means for a hub, and opens it again.
func (d *newcomer) restart() {
	d.t.Helper()
	k := d.desktop
	k.command(d.dw, "Exit")
	win, ok := k.anyShows(saying("This computer is "+networkName+"'s hub"), 30*time.Second)
	if !ok {
		d.t.Fatalf("step %d: not built yet: #462: closing kakel on the hub doesn't say that it is one", d.n)
	}
	d.click(k, win, "#462", "Exit", named("button", "Exit"))
	k.ended()
	d.startDeskAgain()
	d.allBack()
}

func (d *newcomer) restartToday() {
	d.t.Helper()
	d.desktop.stop()
	d.relay.stop()
	d.relay.start()
	d.startDeskAgain()
	d.everythingAgain(d.desktop)
	d.allBack()
}

// startDeskAgain starts the desktop's kakel again.
func (d *newcomer) startDeskAgain() {
	d.t.Helper()
	d.desktop = d.w.start("the desktop's kakel, again", d.desktopHome)
	d.dw = d.desktop.front()
}

// allBack waits for everybody to be back, with nothing clicked.
func (d *newcomer) allBack() {
	d.t.Helper()
	for _, k := range []*kakel{d.desktop, d.laptop, d.office, d.server} {
		d.back(k)
		if n := k.state().Network; len(n.Relays) != 1 {
			d.t.Fatalf("step %d: %s has the hubs %+v", d.n, k.name, n.Relays)
		}
	}
	// Its windows come back by themselves too. One let go of while it is
	// on its way back comes in front later, over what is clicked next.
	d.awaitNet(d.laptop, "#461", "its windows on the others back", longest, func() string {
		for _, o := range d.laptop.state().Kakels {
			if !o.Connected || o.Dropped {
				return fmt.Sprintf("%+v", o)
			}
		}
		return ""
	})
	d.letGo(d.laptop)
	// Let go of just after it came back, a card can miss the first click on
	// Open Window: the button lights up, and nothing opens. Robin clicks
	// again, and the log says so.
	d.patience = longest
	defer func() { d.patience = 0 }()
	d.opens(d.laptop, d.lw, robinDesktop)
	d.opens(d.laptop, d.lw, robinCabin)
}

// Stage remove: the laptop removes the workstation. It is told, its keys
// are refused, and a copy of them put back, as a thief would, gets in
// nowhere.
func (d *newcomer) remove() {
	d.t.Helper()
	l, k := d.laptop, d.office
	dev := d.called(l, robinOffice)
	folder, kept := d.networkFolder(k), d.copyNetwork(k)
	d.removeFrom(l, d.lw, dev)
	removed := func() string {
		if st := k.state(); st.Network.ID != "" || !slices.Contains(st.Notices, "This kakel was removed from "+networkName) {
			return fmt.Sprintf("notices %q, network %+v", st.Notices, st.Network)
		}
		return ""
	}
	d.awaitNet(k, "#355", "the workstation told that it was removed", 30*time.Second, removed)
	gone := func() {
		d.t.Helper()
		for _, o := range []*kakel{l, d.desktop, d.server} {
			d.awaitNet(o, "#355", robinOffice+" gone from its kakels", longest, func() string {
				devs := o.state().Network.Devices
				if slices.ContainsFunc(devs, func(x netDevice) bool { return x.ID == dev.ID }) {
					return fmt.Sprintf("devices %+v", devs)
				}
				return ""
			})
		}
	}
	gone()
	d.oldKeyRefused(kept, l)

	// The thief's go: the old keys and roster back in their place
	k.stop()
	if err := os.RemoveAll(folder); err != nil {
		d.t.Fatal(err)
	}
	if err := os.CopyFS(folder, os.DirFS(kept)); err != nil {
		d.t.Fatal(err)
	}
	d.office = d.w.start("the workstation's kakel, its old keys back", k.home)
	k = d.office
	d.ow = k.front()
	in := ""
	d.awaitNet(k, "#355", "the old keys refused", longest, func() string {
		st := k.state()
		for _, r := range st.Network.Relays {
			if r.Reached {
				in = fmt.Sprintf("it is in at the hub: %+v", r)
			}
		}
		return removed()
	})
	if in != "" {
		d.t.Fatalf("step %d: the workstation, removed, with its old keys: %s", d.n, in)
	}
	gone()
	k.stop()
}

// removeFrom has k remove dev with Remove from network… on its card.
func (d *newcomer) removeFrom(k *kakel, win string, dev netDevice) {
	d.t.Helper()
	(&phones{day: d.day}).removeKakel(k, win, dev)
	d.vaultIfAsked(k)
}

// Stage newhub: "The desktop dies" in the plan's bad days, then "The old
// hub wakes up".
func (d *newcomer) newHub() {
	d.t.Helper()
	const at = "#464"
	l := d.laptop
	// At home again, beside the desktop that is dead
	d.net.move(d.laptopHome, "home")
	_ = d.desktop.cmd.Process.Kill()
	<-d.desktop.done
	d.net.unplug(d.desktopHome)
	old := d.sheet
	np := d.networkPane(l, d.lw)
	d.click(l, np, at, "Make this computer the hub", named("button", "Make this computer the hub"))
	d.typeInto(l, np, at, "the recovery sheet", field("recovery sheet"), d.sheet)
	d.next(l, np, at)
	// The port forward is pointed at it. Its router remembers flows to
	// the old one for a while, as a real one may: a kakel that never
	// changes the port it sends from would go on calling the dead one.
	d.net.forward("udp", d.hub.port, d.laptopHome)
	d.keepSheet(l, np, at)
	if d.sheet == old {
		d.t.Fatalf("step %d: the recovery sheet is the old one, and its code is spent (%s)", d.n, at)
	}
	d.setHub(hub{home: d.laptopHome, port: d.hub.port})
	// The cabin finds it by the home's name, with nobody there
	d.back(d.server)
	d.opens(l, d.lw, robinCabin)

	// The old hub wakes up, and stands down
	d.net.move(d.desktopHome, "home")
	d.desktop = d.w.start("the desktop's kakel, back from the dead", d.desktopHome)
	d.dw = d.desktop.front()
	d.awaitNet(d.desktop, at, "the old hub to hold the new roster", longest, func() string {
		if n, want := d.desktop.state().Network.Roster, l.state().Network.Roster; n != want {
			return fmt.Sprintf("version %d, the laptop has %d", n, want)
		}
		return ""
	})
	d.awaitNet(d.desktop, at, "the old hub to let go of its port", longest, func() string {
		at, err := d.net.bound(d.desktopHome, "udp")
		if err != nil {
			return err.Error()
		}
		if slices.ContainsFunc(at, portIs(d.hub.port)) {
			return fmt.Sprintf("UDP %v", at)
		}
		return ""
	})
	d.opens(d.desktop, d.dw, robinCabin)
}

// Stage lost: "A fire at home takes all laptops and desktops". What is
// left is the recovery sheet, and the box in the cabin.
func (d *newcomer) lost() {
	d.t.Helper()
	const at = "#465"
	for _, k := range []*kakel{d.desktop, d.laptop} {
		_ = k.cmd.Process.Kill()
		<-k.done
		d.net.unplug(k.home)
	}
	home := d.w.newComputer(robinNew)
	k := d.w.start("the new computer's kakel", home)
	d.fresh, d.fw = k, k.front()
	np := d.networkPane(k, d.fw)
	d.click(k, np, at, "Recover one", named("button", "Recover one"))
	d.typeInto(k, np, at, "the recovery sheet", field("recovery sheet"), d.sheet)
	d.next(k, np, at)
	d.passphraseAsked(k, np, at)
	d.net.forward("udp", d.hub.port, home)
	d.setHub(hub{home: home, port: d.hub.port})
	d.keepSheet(k, np, at)
	d.recovered(k, at)
	d.opens(k, d.fw, robinCabin)
	if d.synced {
		d.holdsSecret(k, d.fw)
	}
}

// recovered waits for k to have the network back, with what was shared.
func (d *newcomer) recovered(k *kakel, issue string) {
	d.t.Helper()
	d.awaitNet(k, issue, "the network back, "+sharedMachine+" in it", longest, func() string {
		if n := k.state().Network; n.Name != networkName || !n.Admin || !d.holdsMachine(k) {
			return fmt.Sprintf("network %+v", n)
		}
		return ""
	})
}

// lostToday is lost as far as today's kakel goes: the relay keeps its
// certificate and loses the rest, the cabin fills it again from its
// copy, and today's page recovers from it.
func (d *newcomer) lostToday() {
	d.t.Helper()
	d.recover()
	d.net.unplug(d.laptopHome)
	d.recovered(d.fresh, "#351")
	d.opens(d.fresh, d.fw, robinCabin)
}
