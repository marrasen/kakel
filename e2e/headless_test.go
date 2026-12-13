package e2e_test

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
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
)

// dump logs what every window of k shows, for finding one's way.
func (k *kakel) dump(why string) {
	k.t.Helper()
	for _, w := range k.windows() {
		nodes, err := k.read(w.ID)
		if err != nil {
			k.t.Logf("%s, window %s: %v", k.name, w.ID, err)
			continue
		}
		k.t.Logf("%s: %s, window %s (front %v) shows:\n%s", k.name, why, w.ID, w.Front, said(nodes))
	}
	st := k.state()
	k.t.Logf("%s: asks %+v, notices %q, kakels %+v, joined %+v", k.name, st.Asks, st.Notices, st.Kakels, st.Joined)
}

// sshKey makes an SSH key in the computer's ~/.ssh, as most people who
// use ssh have, and returns its public half.
func sshKey(t *testing.T, home string) string {
	t.Helper()
	dir := filepath.Join(home, ".ssh")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	key := filepath.Join(dir, "id_ed25519")
	if out, err := exec.Command("ssh-keygen", "-q", "-t", "ed25519", "-N", "", "-C", "laptop", "-f", key).CombinedOutput(); err != nil {
		t.Fatalf("ssh-keygen: %v\n%s", err, out)
	}
	pub, err := os.ReadFile(key + ".pub")
	if err != nil {
		t.Fatal(err)
	}
	return strings.TrimSpace(string(pub))
}

// TestServerKeepsShellsWhileLidIsClosed is the trial of a kakel on a
// server with no screen: a laptop opens shells there through
// Everything, closes its lid, and carries on where it left off.
//
// It is the goal of the milestone "Headless kakel" (#308), and fails
// until that is done. It takes about eight minutes, so it runs only
// when KAKEL_E2E_HEADLESS is set.
func TestServerKeepsShellsWhileLidIsClosed(t *testing.T) {
	if os.Getenv("KAKEL_E2E_HEADLESS") == "" {
		t.Skip("the headless goal: set KAKEL_E2E_HEADLESS=1 to run it")
	}
	if end, ok := t.Deadline(); ok && time.Until(end) < 20*time.Minute {
		t.Fatal("the headless goal takes about 8 minutes and waits up to 2 minutes a step: run it with -timeout 25m")
	}
	w := newWorld(t)
	serverHome, laptopHome := w.newComputer("server"), w.newComputer("laptop")
	sshKey(t, laptopHome)

	// Step 1: the server runs kakel -serve, with no display, through the relay. No key is let in yet, so the link
	// it prints carries a one-time code.
	s := w.startServer("server's kakel", serverHome, "-relay", w.relay)
	start := time.Now()
	link := s.printedLink()
	if !strings.Contains(link, "+") {
		t.Fatalf("step 1: with no key let in, the link %q carries no one-time code", link)
	}
	s.await("Everything on, on the relay", func() string {
		if sv := s.state().Serving; !sv.On || !sv.Reached || sv.Code == "" {
			return fmt.Sprintf("serving %+v", sv)
		}
		return ""
	})
	t.Logf("step 1: kakel -serve printed its link and was reached on the relay in %v; code %q",
		time.Since(start).Round(time.Millisecond), s.state().Serving.Code)
	// The link without the one-time code, as kept once it is used
	plain, _, _ := strings.Cut(link, "+")

	s.usage("step 7, Everything on, nobody in", 30*time.Second)

	// Step 2: the laptop connects with that link.
	l := w.start("laptop's kakel", laptopHome)
	lw := l.front()
	l.connectByLink(link)
	tw, _ := l.findAny("Trust this server?", named("button", "Trust and Connect"))
	l.click(tw, "Trust and Connect", named("button", "Trust and Connect"))
	start = time.Now()
	l.await("connected to the server's Everything", func() string {
		for _, k := range l.state().Kakels {
			if k.Connected {
				return ""
			}
		}
		return fmt.Sprintf("kakels %+v, asks %+v, notices %q", l.state().Kakels, l.state().Asks, l.state().Notices)
	})
	t.Logf("step 2: connected in %v after Trust and Connect; laptop asks %+v, notices %q; server asks %+v, clients %+v",
		time.Since(start).Round(time.Millisecond), l.state().Asks, l.state().Notices, s.state().Asks, s.state().Serving.Clients)

	// Step 3: a shell on the server, from the laptop. Connecting opened
	// the server's tabs here: its own shell, and no new one there.
	l.command(lw, "Machines")
	l.dump("step 3: the laptop's Machines")
	pane := l.serverPane("")
	t.Logf("step 3: the server's shell is pane %s here, %q", pane.ID, pane.Title)
	l.click(lw, "its tab", func(n node) bool { return n.shown() && n.Role == "tab" && strings.HasPrefix(n.Name, pane.Title+" on ") })
	l.intoTerminal(lw)
	l.typeUntil(lw, "X=kept-$$; echo \"rea\"\"dy $X\"\r", func() bool { return readyIn(l.screenOf(pane.ID)) != "" })
	x := readyIn(l.screenOf(pane.ID))
	t.Logf("step 3: the shell on the server says %q", x)
	var serverPanes []string
	for _, p := range s.state().Panes {
		serverPanes = append(serverPanes, fmt.Sprintf("%s %q kind %q in window %d", p.ID, p.Title, p.Kind, p.Window))
		if strings.Contains(p.Screen, "ready "+x) {
			t.Logf("step 3: on the server it is pane %s %q, in window %d", p.ID, p.Title, p.Window)
		}
	}
	t.Logf("step 3: the server's panes: %q", serverPanes)
	if len(serverPanes) != 1 {
		t.Errorf("step 3: connecting opened a new shell on the server: its panes are %q", serverPanes)
	}

	// Step 7, first half: the server idle, with the laptop in.
	s.usage("step 7, the laptop connected and idle", 30*time.Second)

	// Step 4: the lid closed. The laptop's kakel stops dead, as a laptop
	// asleep does, longer than any keep-alive, and wakes. The relay
	// pings a stream quiet for 25 s and drops it when the ping is not
	// answered within 2 minutes (relay/alive.go): 3 minutes is past both.
	const asleep = 3 * time.Minute
	if err := freeze(l.cmd.Process); err != nil {
		t.Fatal(err)
	}
	// Woken however the test ends, so its cleanup can stop it
	t.Cleanup(func() { _ = thaw(l.cmd.Process) })
	stopped := time.Now()
	serverSaw := time.Duration(0)
	for time.Since(stopped) < asleep {
		time.Sleep(5 * time.Second)
		if serverSaw == 0 && len(s.state().Serving.Clients) == 0 {
			serverSaw = time.Since(stopped)
			t.Logf("step 4: the server saw the laptop go after %v", serverSaw.Round(time.Second))
		}
	}
	if serverSaw == 0 {
		t.Logf("step 4: after %v asleep, the server still lists the laptop in: %+v", time.Since(stopped).Round(time.Second), s.state().Serving.Clients)
	}
	if err := thaw(l.cmd.Process); err != nil {
		t.Fatal(err)
	}
	woke := time.Now()
	// Does the laptop notice, and say so?
	lost := l.awaitFor(60*time.Second, func() bool {
		st := l.state()
		for _, k := range st.Kakels {
			if !k.Connected || k.Dropped {
				return true
			}
		}
		return false
	})
	st := l.state()
	t.Logf("step 4: %v after waking, the laptop noticed a loss: %v; kakels %+v, asks %+v, notices %q",
		time.Since(woke).Round(time.Second), lost, st.Kakels, st.Asks, st.Notices)
	t.Logf("step 4: the server's clients now %+v", s.state().Serving.Clients)
	if lost {
		// Back by itself, with nothing asked
		if l.awaitFor(20*time.Second, func() bool { return l.connected() }) {
			t.Logf("step 4: the laptop reconnected by itself, %v after waking", time.Since(woke).Round(time.Second))
			for _, q := range l.state().Asks {
				t.Errorf("step 4: reconnected by itself, the laptop asks %+v", q)
			}
		} else {
			t.Errorf("step 4: the laptop did not reconnect by itself within 20s of waking")
			l.dump("step 4: lost, not back by itself")
			again := time.Now()
			win, _ := l.findAny("Reconnect", named("button", "Reconnect"))
			l.click(win, "Reconnect", named("button", "Reconnect"))
			if l.awaitFor(longest, func() bool { return l.connected() }) {
				t.Logf("step 4: Reconnect took %v", time.Since(again).Round(time.Millisecond))
			} else {
				t.Errorf("step 4: Reconnect did not connect again")
			}
		}
	}
	l.dump("step 4: after waking")
	if dead, why := l.sameShell(lw, x, nil); why != "" {
		t.Errorf("step 4: after Reconnect, %s", why)
		// The shell may live on over there: opened again from the
		// server's card in Machines.
		l.dump("step 4: Machines after Reconnect")
		if !l.fromCard(lw, pane.Title) {
			t.Errorf("step 4: the server's card does not list %q", pane.Title)
		} else if _, why := l.sameShell(lw, x, map[string]bool{dead: true}); why != "" {
			t.Errorf("step 4: clicked %q on the card: %s", pane.Title, why)
			// The card's row is the ended pane here: closed first, the
			// row may be the shell over there again.
			l.dump("step 4: after clicking the card's row")
			l.click(lw, "the ended tab", func(n node) bool { return n.shown() && n.Role == "tab" && strings.HasPrefix(n.Name, pane.Title+" on ") })
			l.command(lw, "Close Tab")
			l.awaitFor(10*time.Second, func() bool {
				for _, p := range l.state().Panes {
					if p.ID == dead {
						return false
					}
				}
				return true
			})
			if !l.fromCard(lw, pane.Title) {
				l.dump("step 4: Machines, the ended pane closed")
				t.Errorf("step 4: with the ended pane closed, the server's card does not list %q", pane.Title)
			} else if _, why := l.sameShell(lw, x, map[string]bool{dead: true}); why != "" {
				t.Errorf("step 4: with the ended pane closed, clicked %q on the card: %s", pane.Title, why)
			} else {
				t.Logf("step 4: with the ended pane closed, %q opened from the server's card: the same shell", pane.Title)
			}
		} else {
			t.Logf("step 4: opened %q from the server's card again: the same shell", pane.Title)
		}
	}

	// Step 5: the laptop quits, and starts again.
	l.command(lw, "Exit")
	qw, _ := l.findAny("Exit kakel?", func(n node) bool { return n.shown() && n.Name == "Exit kakel?" })
	l.click(qw, "Exit", named("button", "Exit"))
	l.ended()
	serverHad := len(s.state().Panes)
	l = w.start("laptop's kakel again", laptopHome)
	lw = l.front()
	// Started again, the laptop knows the server, connects to it by
	// itself, and opens its tabs as they were.
	if l.awaitFor(longest, func() bool { return l.connected() }) {
		t.Logf("step 5: started again, the laptop connected to the server by itself: kakels %+v", l.state().Kakels)
	} else {
		st = l.state()
		t.Errorf("step 5: started again, the laptop did not connect to the server by itself: kakels %+v, panes %d, asks %+v, notices %q",
			st.Kakels, len(st.Panes), st.Asks, st.Notices)
		l.command(lw, "Machines")
		l.dump("step 5: the laptop started again")
		l.connectByLink(plain)
		if tw, ok := l.anyShows(named("button", "Trust and Connect"), 10*time.Second); ok {
			t.Logf("step 5: asked to trust the server again")
			l.click(tw, "Trust and Connect", named("button", "Trust and Connect"))
		}
		if !l.awaitFor(longest, func() bool { return l.connected() }) {
			t.Fatalf("step 5: the laptop did not connect again")
		}
	}
	if saved := l.state().SavedKakels; len(saved) != 1 {
		t.Errorf("step 5: started again, the laptop does not know the server: Machines saves %q", saved)
	} else {
		t.Logf("step 5: the server is saved in Machines as %q", saved[0])
	}
	l.dump("step 5: the laptop started again, connected")
	// Opened behind the shell kakel starts with, the server's tab is looked at
	tab := l.serverPane("")
	l.click(lw, "the server's tab", starting("tab", tab.Title+" on "))
	if _, why := l.sameShell(lw, x, nil); why != "" {
		t.Errorf("step 5: started again: %s", why)
	} else {
		t.Logf("step 5: started again, the server's shell %s is open here: the same shell", x)
	}
	if n := len(s.state().Panes); n != serverHad {
		t.Errorf("step 5: connecting again opened a new shell on the server: it had %d panes, and now %d", serverHad, n)
	}

	// Step 6: the server stops, as a service manager stops it, with
	// SIGTERM, and starts again.
	if err := s.cmd.Process.Signal(syscall.SIGTERM); err != nil {
		t.Fatal(err)
	}
	ended := time.Now()
	select {
	case <-s.done:
		t.Logf("step 6: SIGTERM ended the server's kakel in %v: %v", time.Since(ended).Round(time.Millisecond), s.err)
	case <-time.After(20 * time.Second):
		t.Logf("step 6: SIGTERM did not end the server's kakel within 20s; interrupting")
		s.stop()
	}
	if l.awaitFor(60*time.Second, func() bool { return !l.connected() }) {
		st := l.state()
		t.Logf("step 6: the laptop saw the server go: kakels %+v, asks %+v, notices %q", st.Kakels, st.Asks, st.Notices)
	} else {
		t.Logf("step 6: the laptop still thinks it is connected, a minute after the server ended")
	}
	// It comes back as a newer kakel: another copy of the program, which the holder is updated to
	heldBy, err := holderOf(serverHome)
	if err != nil {
		t.Fatalf("step 6: the holder's process ID: %v", err)
	}
	newer := filepath.Join(t.TempDir(), "kakel")
	if raw, err := os.ReadFile(w.exe); err != nil {
		t.Fatal(err)
	} else if err := os.WriteFile(newer, raw, 0o755); err != nil {
		t.Fatal(err)
	}
	s = w.startServerFrom(newer, "server's kakel again", serverHome, "-relay", w.relay)
	if again := s.printedLink(); again != plain {
		t.Errorf("step 6: started again, kakel -serve prints the link %q, want %q: the same code, and no one-time code", again, plain)
	}
	back := time.Now()
	if s.awaitFor(60*time.Second, func() bool { sv := s.state().Serving; return sv.On && sv.Reached }) {
		t.Logf("step 6: Everything came back on by itself, on the relay, in %v, code %q", time.Since(back).Round(time.Millisecond), s.state().Serving.Code)
	} else {
		st := s.state()
		t.Errorf("step 6: Everything did not come back on by itself: serving %+v, asks %+v, notices %q", st.Serving, st.Asks, st.Notices)
		s.dump("step 6: the server started again")
	}
	if l.awaitFor(30*time.Second, func() bool { return l.connected() }) {
		t.Logf("step 6: the laptop reconnected by itself")
	} else {
		l.dump("step 6: the laptop, the server back")
		if win, ok := l.anyShows(named("button", "Reconnect"), 0); ok {
			l.click(win, "Reconnect", named("button", "Reconnect"))
			if !l.awaitFor(longest, func() bool { return l.connected() }) {
				t.Errorf("step 6: Reconnect did not connect again")
			}
		}
	}
	var after []string
	for _, p := range s.state().Panes {
		after = append(after, fmt.Sprintf("%s %q: %q", p.ID, p.Title, strings.TrimSpace(p.Screen)))
	}
	t.Logf("step 6: the server's panes after its restart: %q", after)
	shellBack := false
	for _, p := range s.state().Panes {
		shellBack = shellBack || strings.Contains(p.Screen, "ready "+x)
	}
	if shellBack {
		t.Logf("step 6: the server's shell %s is back, with its screen", x)
	} else {
		t.Errorf("step 6: after its restart, no pane of the server's shows the shell %s", x)
	}
	runs, err := os.Readlink(fmt.Sprintf("/proc/%d/exe", heldBy))
	switch now, perr := holderOf(serverHome); {
	case err != nil || perr != nil:
		t.Errorf("step 6: the holder: %v, %v", err, perr)
	case now != heldBy || runs != newer:
		t.Errorf("step 6: the holder was process %d, and is %d running %s, not %s", heldBy, now, runs, newer)
	default:
		t.Logf("step 6: the holder was updated to the newer kakel, in the same process %d", now)
	}
	if l.connected() {
		l.dump("step 6: the laptop connected again")
		// The laptop lands in the same shell, its variables and all
		if !l.fromCard(lw, pane.Title) {
			t.Errorf("step 6: the server's card does not list %q", pane.Title)
		} else if _, why := l.sameShell(lw, x, nil); why != "" {
			t.Errorf("step 6: opened %q from the server's card: %s", pane.Title, why)
		} else {
			t.Logf("step 6: opened %q from the server's card: the same shell", pane.Title)
		}
	}

	// Step 7, second half: the server idle, started again, the laptop
	// in with no pane of the server's open; then with one.
	s.usage("step 7, started again, the laptop in, no pane of the server's open there", 30*time.Second)
	if l.connected() && l.fromCard(lw, "bash") {
		l.serverPaneOpen("bash")
		s.usage("step 7, started again, the server's bash open on the laptop", 30*time.Second)
	}
}

// connected reports whether the kakel is connected to another kakel.
func (k *kakel) connected() bool {
	for _, c := range k.state().Kakels {
		if c.Connected {
			return true
		}
	}
	return false
}

// anyShows reports whether a window comes to show what m picks within
// a while, and which.
func (k *kakel) anyShows(m match, within time.Duration) (string, bool) {
	for end := time.Now().Add(within); ; time.Sleep(200 * time.Millisecond) {
		for _, w := range k.windows() {
			if nodes, err := k.read(w.ID); err == nil {
				for _, n := range nodes {
					if m(n) {
						return w.ID, true
					}
				}
			}
		}
		if time.Now().After(end) {
			return "", false
		}
	}
}

// serverPane is a pane here showing a shell on the connected kakel:
// one with a tab "… on …", but none of skip.
func (k *kakel) serverPane(skip ...string) (got struct {
	ID, Title, Kind, Joined, Layout, Slot string
	Machine                               string
	Window                                int
	Screen                                string
	Ended                                 bool
}) {
	k.t.Helper()
	k.await("a pane of the server's", func() string {
		st := k.state()
		var tabs []string
		for _, w := range k.windows() {
			for _, n := range k.findAll(w.ID, func(n node) bool { return n.Role == "tab" }) {
				tabs = append(tabs, n.Name)
			}
		}
		for _, p := range st.Panes {
			if slices.Contains(skip, p.ID) || p.Kind != "" || p.Machine == "" {
				continue
			}
			for _, tab := range tabs {
				if strings.HasPrefix(tab, p.Title+" on ") {
					got = p
					return ""
				}
			}
		}
		return fmt.Sprintf("tabs %q", tabs)
	})
	return got
}

// readyIn is the X the shell said it was ready with, "" before it has.
func readyIn(screen string) string {
	if m := regexp.MustCompile(`ready (kept-[0-9]+)`).FindStringSubmatch(screen); m != nil {
		return m[1]
	}
	return ""
}

// sameShell reports whether the laptop has the server's shell back,
// the same one: a pane of the server's, not one of skip, in which $X is
// still x. It returns the pane it tried, and why not where it is not.
func (k *kakel) sameShell(win, x string, skip map[string]bool) (id string, why string) {
	k.t.Helper()
	var p struct {
		ID, Title, Kind, Joined, Layout, Slot string
		Machine                               string
		Window                                int
		Screen                                string
		Ended                                 bool
	}
	found := k.awaitFor(30*time.Second, func() bool {
		for _, q := range k.state().Panes {
			if q.Kind == "" && !skip[q.ID] && strings.Contains(q.Screen, "ready "+x) {
				p = q
				return true
			}
		}
		return false
	})
	if !found {
		var panes []string
		for _, q := range k.state().Panes {
			panes = append(panes, fmt.Sprintf("%s %q kind %q: %q", q.ID, q.Title, q.Kind, strings.TrimSpace(q.Screen)))
		}
		return "", fmt.Sprintf("no pane here shows the shell %s: panes %q", x, panes)
	}
	// A pane of the server's has a tab "… on …"
	tab := p.Title
	if p.Machine != "" {
		tab += " on "
	}
	k.click(win, "its tab", func(n node) bool { return n.shown() && n.Role == "tab" && strings.HasPrefix(n.Name, tab) })
	k.intoTerminal(win)
	k.typeIn(win, "echo \"sa\"\"me $X\"\r")
	if !k.awaitFor(30*time.Second, func() bool { return strings.Contains(k.screenOf(p.ID), "same "+x) }) {
		return p.ID, fmt.Sprintf("pane %s %q shows the shell %s, but echo $X did not answer there; it shows %q", p.ID, p.Title, x, strings.TrimSpace(k.screenOf(p.ID)))
	}
	k.t.Logf("%s: pane %s %q: echo $X says %s, the same shell", k.name, p.ID, p.Title, x)
	return p.ID, ""
}

// fromCard opens the server's pane called title from the server's card
// in Machines, in window win: the label title after the card's switch
// "connected", not this computer's pane of the same title above it.
func (k *kakel) fromCard(win, title string) bool {
	k.t.Helper()
	// Opened first where no tab shows it, as in a kakel just started
	if len(k.findAll(win, named("tab", "Machines"))) == 0 {
		k.command(win, "Machines")
	}
	k.click(win, "the Machines tab", named("tab", "Machines"))
	var got node
	if !k.awaitFor(10*time.Second, func() bool {
		seen := false
		for _, n := range k.findAll(win, func(n node) bool { return n.shown() }) {
			switch {
			case named("switch", "connected")(n):
				seen = true
			case seen && named("label", title)(n):
				got = n
				return true
			}
		}
		return false
	}) {
		return false
	}
	k.clickAt(win, got)
	return true
}

// idleMost is the most of one core a kakel idle on a server should use,
// in percent.
const idleMost = 10

// usage logs the kakel's CPU and memory over a while, idle.
func (k *kakel) usage(what string, over time.Duration) {
	k.t.Helper()
	pid := k.cmd.Process.Pid
	ticks := func() int64 {
		b, err := os.ReadFile(fmt.Sprintf("/proc/%d/stat", pid))
		if err != nil {
			k.t.Fatal(err)
		}
		// After the name in brackets: state is field 3, utime 14, stime 15.
		f := strings.Fields(string(b[bytes.LastIndexByte(b, ')')+2:]))
		return cpuTicks(k.t, f)
	}
	rss := func() string {
		b, err := os.ReadFile(fmt.Sprintf("/proc/%d/status", pid))
		if err != nil {
			k.t.Fatal(err)
		}
		var out []string
		for _, line := range strings.Split(string(b), "\n") {
			if strings.HasPrefix(line, "VmRSS:") || strings.HasPrefix(line, "VmHWM:") || strings.HasPrefix(line, "Threads:") {
				out = append(out, strings.Join(strings.Fields(line), " "))
			}
		}
		return strings.Join(out, ", ")
	}
	// Each thread's ticks, by its name: a GL driver's threads are not
	// Go's, and a Go profile does not see them.
	threads := func() map[string]int64 {
		out := map[string]int64{}
		dirs, _ := filepath.Glob(fmt.Sprintf("/proc/%d/task/*/stat", pid))
		for _, d := range dirs {
			b, err := os.ReadFile(d)
			if errors.Is(err, fs.ErrNotExist) || errors.Is(err, syscall.ESRCH) {
				// The thread ended since the glob
				continue
			}
			if err != nil {
				k.t.Fatal(err)
			}
			open, shut := bytes.IndexByte(b, '('), bytes.LastIndexByte(b, ')')
			f := strings.Fields(string(b[shut+2:]))
			out[string(b[open+1:shut])] += cpuTicks(k.t, f)
		}
		return out
	}
	t0, th0, at := ticks(), threads(), time.Now()
	time.Sleep(over)
	used := float64(ticks()-t0) / 100 // clock ticks are 1/100 s here
	var by []string
	for name, n := range threads() {
		if d := n - th0[name]; d > 0 {
			by = append(by, fmt.Sprintf("%s %.2fs", name, float64(d)/100))
		}
	}
	slices.Sort(by)
	pct := 100 * used / time.Since(at).Seconds()
	k.t.Logf("%s: %s used %.2f s of CPU in %v (%.1f%% of one core); %s; by thread name: %s", what, k.name, used, time.Since(at).Round(time.Second),
		pct, rss(), strings.Join(by, ", "))
	// A server left idle should cost next to nothing.
	if pct > idleMost {
		k.t.Errorf("%s: %s idle used %.1f%% of one core, more than %v%%", what, k.name, pct, idleMost)
	}
}

// connectByLink pastes link into Connect to Another kakel, and presses
// Connect.
func (k *kakel) connectByLink(link string) {
	k.t.Helper()
	win := k.front()
	k.command(win, "Connect to Another kakel")
	dw, _ := k.findAny("Connect to Another kakel", func(n node) bool { return n.shown() && n.Role == "dialog" && n.Name == "Connect to Another kakel" })
	// The dialog opens as it was used last: through the relay used last,
	// with Address greyed out. Then the code is typed into Code.
	if addr := k.find(dw, "Address", named("text field", "Address")); addr.Disabled {
		_, code, _ := strings.Cut(link, "#")
		k.t.Logf("%s: Connect to Another kakel opens through a relay, with the relay picked and Address greyed out; the code typed into Code", k.name)
		k.click(dw, "Code", named("text field", "Code"))
		k.typeIn(dw, code)
	} else {
		k.click(dw, "Address", named("text field", "Address"))
		k.pasteIn(dw, link)
	}
	k.find(dw, "the code filled in", func(n node) bool { return named("text field", "Code")(n) && n.Value != "" })
	k.click(dw, "Connect", named("button", "Connect"))
}

// serverPaneOpen waits for a pane of the server's called title to be
// open here.
func (k *kakel) serverPaneOpen(title string) {
	k.t.Helper()
	k.find(k.front(), "the tab "+title+" on the server", starting("tab", title+" on "))
}

// cpuTicks is the user and system clock ticks in f, the fields of a
// /proc stat line after the name in brackets.
func cpuTicks(t *testing.T, f []string) int64 {
	t.Helper()
	if len(f) < 13 {
		t.Fatalf("a stat line of %d fields", len(f))
	}
	u, err := strconv.ParseInt(f[11], 10, 64)
	if err != nil {
		t.Fatal(err)
	}
	s, err := strconv.ParseInt(f[12], 10, 64)
	if err != nil {
		t.Fatal(err)
	}
	return u + s
}

// printedLink waits for kakel -serve to print the link to connect with, and returns it.
func (k *kakel) printedLink() string {
	k.t.Helper()
	var link string
	k.await("kakel -serve to print its link", func() string {
		m := regexp.MustCompile(`(?m)^\s*Link:\s+(\S+)`).FindStringSubmatch(k.log.String())
		if m == nil {
			return "no link printed yet"
		}
		link = m[1]
		return ""
	})
	return link
}
