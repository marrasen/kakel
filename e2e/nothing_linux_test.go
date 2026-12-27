package e2e_test

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"net/http"
	"net/netip"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/marrasen/kakel/e2e/wgphone"
	"github.com/marrasen/kakel/netmember"
	"github.com/marrasen/kakel/relay"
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
		{name: "make", what: "the desktop makes the network, as its hub, and one UDP port is forwarded", needs: []int{460, 461, 462, 466}, on: true,
			real: (*newcomer).make},
		{name: "laptop", what: "the laptop joins at home, and windows open both ways", needs: []int{462, 467}, on: true,
			real: (*newcomer).laptopJoins},
		{name: "cabin", what: "kakel -serve joins from behind another router, and the first computer opens a window there", needs: []int{462, 466, 467}, on: true,
			real: (*newcomer).cabinJoins},
		{name: "away", what: "the laptop is carried to the office, and windows still open both ways", needs: []int{461, 462, 481, 483}, on: true,
			real: (*newcomer).laptopAway},
		{name: "office", what: "a workstation joins at the office with an invite the laptop made there", needs: []int{462, 466, 467, 483}, on: true,
			real: (*newcomer).officeJoins},
		{name: "machine", what: "a machine shared on the desktop arrives on the others", needs: []int{462}, on: true,
			real: (*newcomer).machine, standIn: (*newcomer).machine},
		{name: "secret", what: "a password saved on the desktop arrives on the laptop, and on no server", needs: []int{472, 473, 474}, on: true,
			real: (*newcomer).secret},
		{name: "phone", what: "a phone on mobile data opens a service in the cabin", needs: []int{462, 468}, on: true,
			real: (*newcomer).phone},
		{name: "restart", what: "the hub is restarted, and the others come back by themselves", needs: []int{462, 481, 482, 483}, on: true,
			real: (*newcomer).restart},
		{name: "remove", what: "the workstation is removed, and its old keys open nothing", needs: []int{462}, on: true,
			real: (*newcomer).remove, standIn: (*newcomer).remove},
		{name: "newhub", what: "the desktop dies, and the laptop takes over as the hub", needs: []int{464}, on: true,
			real: (*newcomer).newHub},
		{name: "lost", what: "every laptop and desktop is lost, and a new computer recovers all from the cabin's copy", needs: []int{465, 474, 483}, on: true,
			real: (*newcomer).lost},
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
	share, all := nothingShare(t), nothingStages()
	err = enterNetworks(t, share, "KAKEL_E2E_EXE="+exe, "TMPDIR="+filepath.Join(share, "tmp"))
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
	d := &newcomer{day: &day{w: w, t: t, skip: map[int]bool{}, answersPassphrase: true}, net: net, everyone: map[string]bool{}, alone: map[string]bool{}, rawSeen: map[string][]string{}}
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
	defer d.watching.Wait()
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
		// A first click on Open Window that does nothing is clicked again
		// only while the stage waits for #481.
		d.clicksAgainIfNothing = ""
		if slices.Contains(r.Waits, 481) {
			d.clicksAgainIfNothing = "#481"
		}
		d.standIn = r.State == "STAND-IN"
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
			d.rawIDs()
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
	// everyone are the computers, by home folder, whose kakel the others
	// may use: Everything is on there, which listens at 127.0.0.1:2222.
	everyone map[string]bool
	// alone are those of them that only the network's own computers may use,
	// as the steps have it.
	alone map[string]bool
	// watching are the looks asksNothing takes while the day goes on.
	watching sync.WaitGroup
	// rawSeen are the notices naming a kakel by an ID seen so far, by
	// the home folder of the kakel that showed them.
	rawSeen map[string][]string
}

// hub is where the kakels meet.
type hub struct {
	// home is the computer it runs on, and port its one port.
	home string
	port int
	// relay is the stand-in: today's network relay, over TCP. nil once
	// the hub is a kakel, and then no TCP is let through.
	relay *netRelay
	// everything says Everything is on there, with step 4's switch
	// (whatToShare), which listens at 127.0.0.1:2222 too.
	everything bool
}

// setHub says where the hub is from now on, and watches it.
func (d *newcomer) setHub(h hub) {
	d.t.Helper()
	h.everything = d.everyone[h.home]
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
// may at the port Direct at home uses, on its address on the LAN, and,
// with the stand-in, at the relay's port, where TCP is forwarded. All
// else is excused on loopback only, where no other computer gets: where
// the tests drive kakel, where kakel takes the command lines of kakels
// started after it (running.json), Everything, and the stand-in's other
// ports.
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
	// The one kakel running for the user takes the command lines of
	// those started after it there, on loopback (gunim's single).
	if b, err := os.ReadFile(filepath.Join(h.home, ".config", "kakel", "running.json")); err == nil {
		var one struct {
			Addr string `json:"addr"`
		}
		if json.Unmarshal(b, &one) == nil && one.Addr != "" {
			may = append(may, one.Addr)
		}
	}
	direct, err := directPorts(h.home)
	if err != nil {
		return nil, err
	}
	var out []string
	for _, a := range at {
		switch {
		case a.Addr().IsPrivate() && slices.Contains(direct, int(a.Port())):
		case h.relay != nil && int(a.Port()) == h.relay.port:
		case !a.Addr().IsLoopback():
			out = append(out, a.String())
		case slices.Contains(may, a.String()):
		case h.relay != nil:
		case h.everything && a.Port() == 2222:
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
		var whose []string
		for _, s := range seen {
			if at, err := netip.ParseAddrPort(s); err == nil {
				whose = append(whose, s+" "+d.net.whoHolds(d.net.computer(d.hub.home), at))
			}
		}
		d.t.Fatalf("step %d: the hub's computer listens on TCP at %v: it may only at the port of Direct at home (%s)", d.n, seen, strings.Join(whose, ", "))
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

// describedAs is something whose line under its name says text, as a card
// in Machines.
func describedAs(text string) match {
	return func(n node) bool { return n.shown() && strings.Contains(n.Desc, text) }
}

// field is a text field whose name says text.
func field(text string) match {
	return func(n node) bool { return n.Role == "text field" && saying(text)(n) }
}

// next goes on to a page's next step. The plan doesn't say what the
// button is called: "Next", until the mockups of #466 do.
func (d *newcomer) next(k *kakel, win, issue string) {
	d.t.Helper()
	d.click(k, win, issue, "Next", func(n node) bool { return named("button", "Next")(n) && !n.Disabled })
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
		d.click(k, win, "#350", "Open Window", onCard(name, open))
		k.await("the window open on "+name+" in front", func() string {
			if f := k.state().Focus[win]; f != pane {
				return f + " is"
			}
			return ""
		})
		k.intoTerminal(win)
	}
	// A tab that says it is connecting again takes no keys: a person waits
	// for it to be back.
	d.awaitNet(k, "#462", "the tab on "+name+" connected", longest, func() string {
		for _, p := range k.state().Panes {
			if p.ID == pane && (p.Reconnecting || p.Ended) {
				return fmt.Sprintf("%+v", p)
			}
		}
		return ""
	})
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
	// and one on loopback alone, that no excuse covers
	if err := d.net.on(d.desktopHome, func() error {
		l, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			return err
		}
		defer func() { _ = l.Close() }()
		got, err := strayTCP(d.net, desk, hub{home: d.desktopHome, port: port})
		if err == nil && !slices.Contains(got, l.Addr().String()) {
			err = fmt.Errorf("a TCP port is open at %s, and the check for one says %q", l.Addr(), got)
		}
		return err
	}); err != nil {
		d.t.Fatal(err)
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
	last, began := "", time.Now()
	for end := time.Now().Add(longest); ; time.Sleep(200 * time.Millisecond) {
		if last = why(); last == "" {
			saySlow(d.t, began, what)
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
	d.needs(k, np, at, "what a network is for", saying("Your computers, together"))
	d.needs(k, np, at, "Join a network", named("button", "Join a network"))
	d.needs(k, np, at, "Recover a network", named("button", "Recover a network"))
	d.click(k, np, at, "Create a network", named("button", "Create a network"))

	// Step 1, Name
	d.needs(k, np, at, "the name, filled in", func(n node) bool { return n.shown() && n.Role == "text field" && n.Value == networkName })
	d.next(k, np, at)

	// Step 2, Hub
	d.needs(k, np, at, "the question where they meet", saying("Where do your computers meet?"))
	d.needs(k, np, at, "This computer, picked", checked("This computer", true))
	// The kakel the test runs isn't installed, so it can't start by itself,
	// and says so.
	d.needs(k, np, at, "Start kakel when I sign in, not to be ticked", func(n node) bool {
		return checked("Start kakel when I sign in", false)(n) && n.Disabled
	})
	d.needs(k, np, at, "Keep this computer awake, ticked", checked("Keep this computer awake", true))
	d.next(k, np, at)

	// Step 3, Router: what the page says goes into the router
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
	d.typeInto(k, np, at, "the address the router shows", field("Address, as"), homeAddr)
	d.needs(k, np, at, "that it can work", saying("This is a public address"))
	d.next(k, np, at)

	// Step 4, Address
	d.typeInto(k, np, at, "the home's name", field("Name, as home.example.com"), homeName)
	d.needs(k, np, at, "that the name leads home", saying(homeName+" leads to "+homeAddr))
	d.next(k, np, at)

	// Step 5, Passphrase, as there is none yet, and step 6, Share
	d.passphraseAsked(k, np, at)
	d.next(k, np, at)
	d.whatToShare(k, np, at, sharedMachine)
	d.click(k, np, at, "Create", named("button", "Create"))

	// Step 7, Recovery
	d.keepSheet(k, np, at)

	// What is next
	d.needs(k, np, at, "that Home is ready", saying(networkName+" is ready"))
	d.needs(k, np, at, "that nobody came in yet", saying("Nobody has come in from outside yet"))
	d.needs(k, np, at, "Add a computer…", named("button", "Add a computer…"))
	d.awaitNet(k, at, "the network made", longest, func() string {
		if n := k.state().Network; n.ID == "" || n.Name != networkName || len(n.Devices) != 1 {
			return fmt.Sprintf("network %+v", n)
		}
		return ""
	})
	d.awaitNet(k, at, "the others let in", longest, func() string {
		if sv := k.state().Serving; !sv.On {
			return fmt.Sprintf("serving %+v", sv)
		}
		return ""
	})
	d.setHub(hub{home: d.desktopHome, port: port})
	d.asksNothing(k, at)
	d.click(k, np, at, "Close", named("button", "Close"))
	d.back(k)
}

// asksNothing fails where a window of k asks for the vault's password or
// a passphrase in the 5 s from now, which go by while the day goes on: the plan asks for the passphrase on the page that makes
// or joins the network, and nowhere after it ("The passphrase has its
// place").
func (d *newcomer) asksNothing(k *kakel, issue string) {
	d.t.Helper()
	asks := func(n node) bool {
		if !n.shown() {
			return false
		}
		name := strings.ToLower(n.Name)
		return n.Name == "No secrets yet" || strings.HasPrefix(n.Name, "Create the secrets on ") ||
			n.Role == "text field" && (strings.Contains(name, "passphrase") || strings.Contains(name, "password"))
	}
	step := d.n
	d.watching.Go(func() {
		for end := time.Now().Add(5 * time.Second); time.Now().Before(end); time.Sleep(200 * time.Millisecond) {
			var wins []win
			if k.call("GET", "/windows", nil, &wins) != nil {
				continue // It may be closed by now.
			}
			for _, w := range wins {
				nodes, err := k.read(w.ID)
				if err == nil && slices.ContainsFunc(nodes, asks) {
					d.t.Errorf("step %d: %s: %s: window %s asks for a password or a passphrase, outside the page that makes or joins the network; it shows:\n%s",
						step, k.name, issue, w.ID, said(nodes))
					return
				}
			}
		}
	})
}

// whatToShare goes through What to share as it is filled in: the other
// computers may use this one, and the passwords stay here. The servers
// saved on k, machines, are offered each with a tick, and are ticked. What
// goes on from there is the caller's.
func (d *newcomer) whatToShare(k *kakel, win, issue string, machines ...string) {
	d.t.Helper()
	d.needs(k, win, issue, "Let my other computers use this one, on", checked("Let my other computers use this one", true))
	if len(machines) > 0 {
		d.needs(k, win, issue, "Share these machines", saying("Share these machines"))
	}
	for _, m := range machines {
		box := func(n node) bool { return n.shown() && n.Role == "checkbox" && strings.HasPrefix(n.Name, m) }
		if n := d.needs(k, win, issue, m+", with a tick", box); !n.Checked {
			k.clickAt(win, n)
		}
		k.find(win, m+" ticked", checked(m, true))
	}
	d.everyone[k.home], d.alone[k.home] = true, true
	if k.home == d.hub.home {
		d.setHub(d.hub)
	}
}

// keepSheet keeps the recovery sheet, as Robin does on paper. It says
// where home is, beside the code.
func (d *newcomer) keepSheet(k *kakel, win, issue string) {
	d.t.Helper()
	d.needs(k, win, issue, "Save a backup…", named("button", "Save a backup…"))
	d.paper, d.code = d.keepsPaper(k, win, d.code)
	d.sheet = d.paper
	if !strings.Contains(d.sheet, homeName) {
		d.t.Fatalf("step %d: the recovery sheet doesn't say %s (%s): %q", d.n, homeName, issue, d.sheet)
	}
}

// doorKey is the door key of the hub on the computer at home
// (review/network-from-nothing-plan.md, "QUIC and WireGuard on one
// port"). Where the desktop's kakel keeps it is up to #461 and #462:
// this looks for a file called as the network relay's (relay.DoorKeyFile)
// in its home. Change it here if it is kept elsewhere.
func (d *newcomer) doorKey(home string) []byte {
	d.t.Helper()
	var found []string
	_ = filepath.WalkDir(home, func(path string, e fs.DirEntry, err error) error {
		if err == nil && !e.IsDir() && e.Name() == relay.DoorKeyFile {
			found = append(found, path)
		}
		return nil
	})
	if len(found) != 1 {
		d.t.Fatalf("step %d: not built yet: #461: the hub's door key, in a file called %s under %s: found %q", d.n, relay.DoorKeyFile, home, found)
	}
	b, err := os.ReadFile(found[0])
	if err != nil {
		d.t.Fatal(err)
	}
	door, err := relay.ParseDoorKey(string(b))
	if err != nil {
		d.t.Fatalf("step %d: %s: %v", d.n, found[0], err)
	}
	return door
}

// everythingAgain says yes to the question today's kakel asks as it
// starts, where Everything was on as it closed. Where only the network's own
// computers come in, as the steps have it, nothing is asked.
func (d *newcomer) everythingAgain(k *kakel) {
	d.t.Helper()
	if !d.alone[k.home] {
		win, _ := k.findAny("the question whether to turn Everything on again", saying("Turn on the Everything share again?"))
		k.click(win, "Turn On", named("button", "Turn On"))
	}
	k.await("Everything on again", func() string {
		if st := k.state(); !st.Serving.On || len(st.Asks) > 0 {
			return fmt.Sprintf("serving %+v, asks %+v", st.Serving, st.Asks)
		}
		return ""
	})
}

// line has by make the one line that adds a computer of the kind named as
// the page names it, "Laptop or desktop" or "Server".
func (d *newcomer) line(by *kakel, win, kind string) string {
	d.t.Helper()
	np := d.networkPane(by, win)
	before := by.state().Copied
	d.click(by, np, "#467", "Add a computer…", named("button", "Add a computer…"))
	line := d.copiesInvite(by, np, kind, before)
	if strings.ContainsAny(strings.TrimSpace(line), " \n") {
		d.t.Fatalf("step %d: Add a computer… copied %q, not one line (#467)", d.n, line)
	}
	return line
}

// joinsWith has k join with line, in Settings › Network › Join a network: the
// line, the passphrase and what to share are on one page. Then by lets it in by
// the four words it shows, and devices kakels are in the network.
func (d *newcomer) joinsWith(by, k *kakel, win, line string, devices int) {
	d.t.Helper()
	const at = "#467"
	np := d.networkPane(k, win)
	d.click(k, np, at, "Join a network", named("button", "Join a network"))
	d.typeInto(k, np, at, "the line", inviteField, line)
	d.needs(k, np, at, "whose invite it is", saying("An invite to "+networkName+" for a laptop or desktop"))
	d.passphraseAsked(k, np, at)
	d.whatToShare(k, np, at)
	d.click(k, np, at, "Join", func(n node) bool { return named("button", "Join")(n) && !n.Disabled })
	words := d.needs(k, np, at, "four words", func(n node) bool { return n.shown() && fourWords.MatchString(n.Name) }).Name
	d.letIn(by, filepath.Base(k.home), func(w string) bool { return w == words })
	d.joinedTo(by, k, devices)
	d.asksNothing(by, at)
	d.asksNothing(k, at)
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
	line := d.line(d.desktop, d.dw, "Laptop or desktop")
	d.startLaptop()
	d.joinsWith(d.desktop, d.laptop, d.lw, line, 2)
	d.meetAtHome()
	d.bothWays()
	d.directAtHome()
}

// meetAtHome waits for the desktop and the laptop, both at home, to learn
// that they are on the hub's LAN, listen there, and hear where the other
// listens: soon after the laptop joined (#507).
func (d *newcomer) meetAtHome() {
	d.t.Helper()
	for _, k := range []struct {
		k     *kakel
		other string
	}{{d.desktop, robinLaptop}, {d.laptop, robinDesktop}} {
		d.awaitNet(k.k, "#507", "where "+k.other+" listens at home", 30*time.Second, func() string {
			for _, dev := range k.k.state().Network.Devices {
				if dev.Name == k.other && len(dev.Direct) > 0 {
					return ""
				}
			}
			return fmt.Sprintf("devices %+v", k.k.state().Network.Devices)
		})
	}
}

// directAtHome checks that the windows bothWays opened at home, between
// the desktop and the laptop, went straight over the LAN, not through the
// hub (#507).
func (d *newcomer) directAtHome() {
	d.t.Helper()
	for _, k := range []struct {
		k     *kakel
		other string
	}{{d.desktop, robinLaptop}, {d.laptop, robinDesktop}} {
		for _, dev := range k.k.state().Network.Devices {
			if dev.Name == k.other && dev.Path != "direct" {
				d.t.Fatalf("step %d: at home, %s reaches %s through the hub, not directly on the LAN (#507): %+v", d.n, k.k.name, k.other, dev)
			}
		}
	}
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
//
// It is the first computer to come in from outside, so the hub's line on
// the Network page turns to "Reached from outside" now, on all of them.
// The laptop came in at home, which doesn't count.
func (d *newcomer) cabinJoins() {
	d.t.Helper()
	const at = "#466"
	d.needs(d.desktop, d.networkPane(d.desktop, d.dw), at, "that nobody came in from outside yet", saying("Nobody has come in from outside yet"))
	d.startCabin(d.line(d.laptop, d.lw, "Server"))
	d.letInPrinted(d.laptop)
	d.asksNothing(d.laptop, "#467")
	d.joinedTo(d.desktop, d.server, 3)
	for _, k := range []struct {
		k   *kakel
		win string
	}{{d.desktop, d.dw}, {d.laptop, d.lw}} {
		np := d.networkPane(k.k, k.win)
		if !k.k.shows(np, saying("Reached from outside"), longest) {
			d.needs(k.k, np, at, "that the hub was reached from outside", saying("Reached from outside"))
		}
	}
	d.cabinIn()
	// Only now: its kakel of the network comes in from outside too, with the
	// first computer's key, and the hub would say so above.
	d.strangersGetNoAnswer(d.doorKey(d.desktopHome), d.copyNetwork(d.desktop))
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
	line := d.line(d.laptop, d.lw, "Laptop or desktop")
	d.startOffice()
	d.joinsWith(d.laptop, d.office, d.ow, line, 4)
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
		d.click(k, d.dw, "#353", "Share with your computers", named("menu item", "Share with your computers"))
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
const syncSwitch = "Keep passwords, notes and SSH keys the same on my laptops and desktops"

// Stage secret, "Syncing secrets". The laptop and the workstation get
// the desktop's password; the cabin, a server, none of it.
func (d *newcomer) secret() {
	d.t.Helper()
	const at = "#474"
	k := d.desktop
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
	// It says who gets them, who can't read them, and that the recovery
	// sheet opens them too.
	q, ok := k.anyShows(saying("Your recovery sheet"), longest)
	if !ok {
		d.t.Fatalf("step %d: %s: turning syncing on asks nothing", d.n, at)
	}
	d.click(k, q, at, "Turn On", named("button", "Turn On"))
	// The desktop let the laptop in itself, so it knows its key and asks
	// with no words; the workstation the laptop let in, it asks by them.
	d.givesSecrets(d.laptop, d.lw, robinLaptop, false)
	d.givesSecrets(d.office, d.ow, robinOffice, true)
	d.synced = true
	d.holdsSecret(d.laptop, d.lw)
	d.holdsSecret(d.office, d.ow)
	// The cabin is a server: it holds sealed records, and none of the words.
	d.saysNowhere(d.serverHome, secretValue)
	d.saysNowhere(d.serverHome, secretName)
}

// givesSecrets turns syncing on on l, called name, and has the desktop
// give it the passwords. It joined before there was anything to sync, so
// the desktop asks. Where the desktop didn't let it into the network itself,
// as the workstation (byWords), the question asks which four words it shows,
// a button each for three sets, and Robin picks the one l shows; else it asks
// with Allow. Either way the desktop says that l gets them.
func (d *newcomer) givesSecrets(l *kakel, lw, name string, byWords bool) {
	d.t.Helper()
	const at = "#474"
	k := d.desktop
	lsw := d.secretsIn(l, lw)
	d.click(l, lsw, at, "the switch to sync", checked(syncSwitch, false))
	// Where its page hadn't heard yet that the desktop has it on, it asks
	// whether to turn it on, as on the first; its yes asks the desktop.
	if q, ok := l.anyShows(saying("Your recovery sheet"), 3*time.Second); ok {
		d.click(l, q, at, "Turn On", named("button", "Turn On"))
	}
	win, ok := k.anyShows(saying("Give "+name+" your "), longest)
	if !ok {
		d.t.Fatalf("step %d: not built yet: %s: the desktop doesn't ask whether to give %s the passwords", d.n, at, name)
	}
	d.needs(k, win, at, "Refuse", named("button", "Refuse"))
	asksWords := len(k.findAll(win, saying("Which four words does "+name+" show?"))) > 0
	switch {
	case asksWords != byWords:
		d.t.Fatalf("step %d: %s: the desktop asks about %s by its words %v, want %v", d.n, at, name, asksWords, byWords)
	case byWords:
		// A button each for three sets, none picked, and Refuse with the
		// keyboard: the set l shows is the yes.
		right := d.needs(l, lsw, at, name+"'s four words", func(n node) bool { return n.shown() && fourWords.MatchString(n.Name) }).Name
		var seen []string
		for end := time.Now().Add(30 * time.Second); len(seen) < 3 && time.Now().Before(end); time.Sleep(200 * time.Millisecond) {
			seen = seen[:0]
			for _, n := range k.findAll(win, func(n node) bool { return n.shown() && fourWords.MatchString(n.Name) && n.Role == "button" }) {
				if !slices.Contains(seen, n.Name) {
					seen = append(seen, n.Name)
				}
			}
		}
		if len(seen) != 3 || !slices.Contains(seen, right) {
			d.t.Fatalf("step %d: %s: the desktop offers the sets %q, and %s shows %q: want three, one of them its", d.n, at, seen, name, right)
		}
		// A click in the first moment after a question came picks nothing.
		time.Sleep(time.Second)
		d.click(k, win, at, name+"'s words", named("button", right))
	default:
		d.click(k, win, at, "Allow", named("button", "Allow"))
	}
	// The desktop says that it gets them, and never that it doesn't.
	gets, no := saying(name+" gets your passwords, notes and SSH keys"), saying(name+" doesn't get your secrets")
	for end := time.Now().Add(longest); ; time.Sleep(200 * time.Millisecond) {
		if _, ok := k.anyShows(no, 0); ok {
			d.t.Fatalf("step %d: %s: the desktop says that %s doesn't get the passwords", d.n, at, name)
		}
		if _, ok := k.anyShows(gets, 0); ok {
			break
		}
		if time.Now().After(end) {
			d.t.Fatalf("step %d: %s: the desktop never says that %s gets the passwords", d.n, at, name)
		}
	}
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
	// Show is in the bar where the window has room for it, and in the row's
	// menu where it has not: either way, as a person would.
	if len(k.findAll(sw, named("button", "Show"))) > 0 {
		d.click(k, sw, "#474", "Show", named("button", "Show"))
	} else {
		d.click(k, sw, "#474", "the row's menu", named("button", "More"))
		d.click(k, sw, "#474", "Show, in the row's menu", named("menu item", "Show"))
	}
	// Shown in a question of its own, which may be a window of its own:
	// closed after, so it lies over nothing later.
	shown, ok := k.anyShows(saying(secretValue), longest)
	if !ok {
		d.t.Fatalf("step %d: #474: Show shows no %s", d.n, "value")
	}
	d.click(k, shown, "#474", "Done", named("button", "Done"))
	for end := time.Now().Add(30 * time.Second); ; time.Sleep(200 * time.Millisecond) {
		if _, still := k.anyShows(saying(secretValue), 0); !still {
			break
		}
		if time.Now().After(end) {
			d.t.Fatalf("step %d: #474: the value stays shown after Done", d.n)
		}
	}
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
	d.asksNothing(l, at)
	// A phone for programs alone: None of the computers (#601), and the
	// program picked in Other programs, which None opens.
	d.needs(l, np, "#601", "the step Computers", saying("Which computers may this phone use?"))
	d.click(l, np, "#601", "None", named("radio button", "None"))
	d.click(l, np, at, portName+", to pick", checked(portName, false))
	d.next(l, np, at)
	p := &phones{day: d.day}
	// Then the name, as the second step.
	d.needs(l, np, at, "the phone's name", func(n node) bool {
		return n.shown() && n.Role == "text field" && n.Value == "phone"
	})
	p.nameIt(np, phoneName)
	d.onPhone(p.code(":"+strconv.Itoa(d.hub.port), ""))
	d.click(l, np, at, "Done", named("button", "Done"))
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
	had := d.connectedTo(k)
	d.click(k, win, "#462", "Exit", named("button", "Exit"))
	k.ended()
	// The bad days: "The desktop is off". The laptop, away at the office,
	// says so on the cards, and when it last saw the hub.
	d.laptop.command(d.lw, "Go to Machines")
	if away := describedAs("Can't reach the hub, last seen "); !d.laptop.shows(d.lw, away, longest) {
		d.needs(d.laptop, d.lw, "#462", "\"Can't reach the hub, last seen …\" on the cards, with the hub off", away)
	}
	d.startDeskAgain()
	d.everythingAgain(d.desktop)
	d.allBack()
	d.connectsAgain(had)
}

// connectedTo are the names of the kakels k has windows on now.
func (d *newcomer) connectedTo(k *kakel) []string {
	d.t.Helper()
	var out []string
	for _, o := range k.state().Kakels {
		if o.Connected {
			out = append(out, o.Name)
		}
	}
	return out
}

// connectsAgain wants the desktop, started again, to connect again by
// itself to each of the kakels called had, that it had windows on as it
// closed (#482).
func (d *newcomer) connectsAgain(had []string) {
	d.t.Helper()
	if len(had) == 0 {
		d.t.Logf("stage %d: the desktop had no windows on the others as it closed, so none to connect again to", d.n)
		return
	}
	d.bug(482, d.desktop, "the desktop connected again to "+strings.Join(had, ", "), longest, func() string {
		now := d.connectedTo(d.desktop)
		for _, name := range had {
			if !slices.Contains(now, name) {
				return fmt.Sprintf("it is connected to %q, and notices say %q", now, d.desktop.state().Notices)
			}
		}
		return ""
	})
}

// bug waits for why to say nothing is wrong, where issue is a bug the
// goal found. Once NOTHING.md ticks issue as done, it fails as awaitNet
// does. Until then it waits 30 s at most, and only logs what is still
// wrong, so a stand-in that waits for the bug's fix goes on.
func (d *newcomer) bug(issue int, k *kakel, what string, within time.Duration, why func() string) {
	d.t.Helper()
	at := "#" + strconv.Itoa(issue)
	if slices.Contains(nothingDone(d.t), issue) {
		d.awaitNet(k, at, what, within, why)
		return
	}
	last := ""
	for end := time.Now().Add(min(within, 30*time.Second)); ; time.Sleep(200 * time.Millisecond) {
		if last = why(); last == "" {
			d.t.Logf("stage %d: %s: %s, though %s isn't ticked as done", d.n, k.name, what, at)
			return
		}
		if time.Now().After(end) {
			d.t.Logf("!!!!! stage %d: %s: NOT %s, the bug %s: %s", d.n, k.name, what, at, last)
			return
		}
	}
}

// rawID finds an ID where a kakel's name belongs: "net:8c29…", or the
// start of one of the network's IDs.
var rawID = regexp.MustCompile(`\bnet:[0-9a-f]{4}`)

// rawIDs wants every notice shown on the kakels running to name the
// others by name, not by an ID (#483). A notice stays until it is
// closed, so only those new since the stage before count.
func (d *newcomer) rawIDs() {
	d.t.Helper()
	var running []*kakel
	for _, k := range []*kakel{d.desktop, d.laptop, d.office, d.server, d.fresh} {
		if k == nil {
			continue
		}
		select {
		case <-k.done:
		default:
			running = append(running, k)
		}
	}
	var ids []string
	for _, k := range running {
		for _, dev := range k.state().Network.Devices {
			if len(dev.ID) >= 8 && !slices.Contains(ids, dev.ID[:8]) {
				ids = append(ids, dev.ID[:8])
			}
		}
	}
	for _, k := range running {
		d.bug(483, k, "every notice naming a kakel by its name", 0, func() string {
			var raw []string
			for _, s := range k.state().Noticed {
				if slices.Contains(d.rawSeen[k.home], s) {
					continue
				}
				if rawID.MatchString(s) || slices.ContainsFunc(ids, func(id string) bool { return strings.Contains(s, id) }) {
					raw = append(raw, s)
					d.rawSeen[k.home] = append(d.rawSeen[k.home], s)
				}
			}
			if len(raw) > 0 {
				return fmt.Sprintf("notices name kakels by an ID: %q", raw)
			}
			return ""
		})
	}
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
	// The click comes while the connection let go of is still closing
	// (#481). Robin clicks again only where told it failed.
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
	if d.synced {
		// "It lists the synced passwords to change": the workstation
		// could read them.
		d.listsToChange(l, "#474", robinOffice)
	}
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

// listsToChange has k ask to look at what who, gone from the network, could
// read, and shows it, in the window it returns.
func (d *newcomer) listsToChange(k *kakel, issue, who string) string {
	d.t.Helper()
	win, ok := k.anyShows(saying("Change the important ones"), longest)
	if !ok {
		d.t.Fatalf("step %d: %s: %s could read the synced passwords, and is gone, and none are listed to change", d.n, issue, who)
	}
	d.click(k, win, issue, "Show", named("button", "Show"))
	list, ok := k.anyShows(saying(who+" could read these"), longest)
	if !ok {
		d.t.Fatalf("step %d: %s: Show opens no list of what %s could read", d.n, issue, who)
	}
	d.needs(k, list, issue, secretName+" among the passwords to change", saying(secretName))
	return list
}

// removeFrom has k remove dev with Remove from network… on its card.
func (d *newcomer) removeFrom(k *kakel, win string, dev netDevice) {
	d.t.Helper()
	(&phones{day: d.day}).removeKakel(k, win, dev)
	d.asksNothing(k, "#467")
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
	old, spent := d.sheet, d.code
	np := d.networkPane(l, d.lw)
	// A dead hub is silent: the laptop knows after QUIC's 30 s.
	d.awaitNet(l, at, "the laptop to say the desktop can't be reached", longest, func() string {
		if rs := l.state().Network.Relays; len(rs) > 0 && rs[0].Reached {
			return "it says the hub is reached"
		}
		return ""
	})
	d.click(l, np, at, "Make this computer the hub", named("button", "Make this computer the hub"))
	d.typeInto(l, np, at, "the recovery sheet", field("recovery sheet"), onOneLine(old))
	d.next(l, np, at)
	// The port forward is pointed at it. Its router remembers flows to
	// the old one for a while, as a real one may: a kakel that never
	// changes the port it sends from would go on calling the dead one.
	d.net.forward("udp", d.hub.port, d.laptopHome)
	d.keepSheet(l, np, at)
	if d.sheet == old || strings.Contains(d.sheet, spent) {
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
	// Killed, not closed, it lets the others in again by itself.
	d.everythingAgain(d.desktop)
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
	d.click(k, np, at, "Recover a network", named("button", "Recover a network"))
	d.typeInto(k, np, at, "the recovery sheet", paperField, onOneLine(d.sheet))
	// A new computer has no secrets: their passphrase is asked on the page,
	// as on Create and Join, and nowhere after it.
	d.passphraseAsked(k, np, at)
	d.next(k, np, at)
	// The page says which port to forward, and the cabin comes by itself.
	d.needs(k, np, at, "the UDP port to forward", saying("forward UDP port "+strconv.Itoa(d.hub.port)))
	d.net.forward("udp", d.hub.port, home)
	d.setHub(hub{home: home, port: d.hub.port})
	d.saysWhoStays(k, np, robinDesktop, robinLaptop)
	d.keepSheet(k, np, at)
	d.recovered(k, at)
	if d.synced {
		// A thief, not a fire, may have them: what they could read.
		list := d.listsToChange(k, "#475", robinDesktop+" and "+robinLaptop)
		// Changed, the list ends, and Secrets is back.
		d.click(k, list, "#475", "All of them are changed", named("checkbox", "All of them are changed"))
	}
	d.asksNothing(k, at)
	d.opens(k, d.fw, robinCabin)
	if d.synced {
		// Opened by the recovery sheet, from the cabin's copy.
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

// strangersGetNoAnswer sends the hub, from the internet, where a
// stranger is, what a stranger could: junk, a datagram with a wrong tag,
// and a first datagram caught on its way and sent again. None gets an
// answer within 2 s ("Strangers get no answer", in the plan). A kakel
// of the network, member a copy of its folder, gets in over QUIC with
// door first, from the same place, so silence is not for want of a way.
func (d *newcomer) strangersGetNoAnswer(door []byte, member string) {
	d.t.Helper()
	hub := net.JoinHostPort(homeName, strconv.Itoa(d.hub.port))
	m, err := netmember.Open(member)
	if err != nil {
		d.t.Fatal(err)
	}
	// Between the kakel and the hub, a catcher keeps what it sends.
	catch := newCatcher(d.t, hub)
	c, err := m.Client()
	if err != nil {
		d.t.Fatal(err)
	}
	c.Hub = &relay.HubWay{Addr: catch.addr, Door: door}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	_, err = c.Rosters(ctx, 0)
	c.Close()
	if err != nil {
		d.t.Fatalf("step %d: a kakel of the network, from the internet, gets no roster from the hub over QUIC at %s: %v", d.n, hub, err)
	}
	first := catch.first()
	if len(first) == 0 {
		d.t.Fatalf("step %d: the kakel got in at %s, and sent nothing through the catcher", d.n, hub)
	}
	wrong := slices.Clone(first)
	wrong[0] ^= 0xff
	tries := []struct {
		what string
		b    []byte
	}{
		{"1 byte of junk", junk(1)},
		{"148 bytes of junk", junk(148)},
		{"1200 bytes of junk", junk(1200)},
		{"a first datagram with a wrong tag", wrong},
		{"a first datagram caught and sent again", first},
	}
	var wg sync.WaitGroup
	said := make([]string, len(tries))
	for i, try := range tries {
		wg.Go(func() { said[i] = silent(hub, try.b) })
	}
	wg.Wait()
	for i, try := range tries {
		if said[i] != "" {
			d.t.Errorf("step %d: a stranger sent the hub %s, and %s", d.n, try.what, said[i])
		}
	}
	if d.t.Failed() {
		d.t.FailNow()
	}
	d.t.Logf("stage %d: strangers got no answer at %s, to junk, a wrong tag and a caught datagram, where a kakel got in", d.n, hub)
}

// junk is n random bytes.
func junk(n int) []byte {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return b
}

// silent sends b to addr over UDP from a socket of its own, and says
// what came back within 2 s, "" for nothing.
func silent(addr string, b []byte) string {
	c, err := net.Dial("udp4", addr)
	if err != nil {
		return err.Error()
	}
	defer func() { _ = c.Close() }()
	if _, err := c.Write(b); err != nil {
		return err.Error()
	}
	_ = c.SetReadDeadline(time.Now().Add(2 * time.Second))
	got := make([]byte, 2048)
	n, err := c.Read(got)
	var ne net.Error
	if errors.As(err, &ne) && ne.Timeout() {
		return ""
	}
	if err != nil {
		// An ICMP "port unreachable" is an answer too.
		return "it answered: " + err.Error()
	}
	return fmt.Sprintf("it answered with %d bytes", n)
}

// catcher passes datagrams on between one client and the hub, and keeps
// the first the client sent, as somebody on the way could.
type catcher struct {
	addr string
	mu   sync.Mutex
	kept []byte
}

func newCatcher(t *testing.T, hub string) *catcher {
	t.Helper()
	in, err := net.ListenPacket("udp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	up, err := net.Dial("udp4", hub)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = in.Close(); _ = up.Close() })
	c := &catcher{addr: in.LocalAddr().String()}
	var client net.Addr
	var mu sync.Mutex
	go func() {
		b := make([]byte, 2048)
		for {
			n, from, err := in.ReadFrom(b)
			if err != nil {
				return
			}
			mu.Lock()
			client = from
			mu.Unlock()
			c.mu.Lock()
			if c.kept == nil {
				c.kept = slices.Clone(b[:n])
			}
			c.mu.Unlock()
			_, _ = up.Write(b[:n])
		}
	}()
	go func() {
		b := make([]byte, 2048)
		for {
			n, err := up.Read(b)
			if errors.Is(err, net.ErrClosed) {
				return
			}
			mu.Lock()
			to := client
			mu.Unlock()
			if err == nil && to != nil {
				_, _ = in.WriteTo(b[:n], to)
			}
		}
	}()
	return c
}

// first is the first datagram the client sent.
func (c *catcher) first() []byte {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.kept
}

// nothingShare is the folder the test shares with its process in the
// pretend internet. That process keeps its temporary folders in it,
// the computers' homes among them, so they all go with it at the end. A
// run killed, or out of time, leaves it: the next run removes those of
// runs that have ended. The name is short, as the homes hold sockets,
// whose paths may have 107 bytes at most.
func nothingShare(t *testing.T) string {
	t.Helper()
	old, _ := filepath.Glob(filepath.Join(os.TempDir(), "kn-*"))
	for _, dir := range old {
		b, err := os.ReadFile(filepath.Join(dir, "pid"))
		if err != nil {
			// Its run may have made it just now, and not written its
			// number yet.
			if st, serr := os.Stat(dir); serr != nil || time.Since(st.ModTime()) < time.Minute {
				continue
			}
		} else if pid, err := strconv.Atoi(strings.TrimSpace(string(b))); err != nil ||
			!errors.Is(syscall.Kill(pid, 0), syscall.ESRCH) {
			continue
		}
		if err := os.RemoveAll(dir); err != nil {
			t.Logf("the folder of a run that ended, %s: %v", dir, err)
		} else {
			t.Logf("removed %s, the folder of a run that ended without removing it", dir)
		}
	}
	dir, err := os.MkdirTemp("", "kn-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := os.RemoveAll(dir); err != nil {
			t.Error(err)
		}
	})
	if err := os.WriteFile(filepath.Join(dir, "pid"), []byte(strconv.Itoa(os.Getpid())), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(dir, "tmp"), 0o700); err != nil {
		t.Fatal(err)
	}
	return dir
}
