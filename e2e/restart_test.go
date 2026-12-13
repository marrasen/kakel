package e2e_test

import (
	"fmt"
	"os"
	"strconv"
	"strings"
	"testing"
)

// TestARestartedServerKeepsItsShell stops kakel -serve as the network
// test's step 8 does, with SIGINT, while a laptop watches its shell,
// and starts it again: the holder keeps the shell, and the laptop
// carries on in it (#381). The headless driver hears the signal too,
// and closing the windows first ended the shells in most runs.
//
// It runs only when KAKEL_E2E_RESTART is set; KAKEL_E2E_RESTARTS is how
// many times the server restarts, 3 if unset. Run it with -count=20 to
// catch a race.
func TestARestartedServerKeepsItsShell(t *testing.T) {
	if os.Getenv("KAKEL_E2E_RESTART") == "" {
		t.Skip("a restarted kakel -serve: set KAKEL_E2E_RESTART=1 to run it")
	}
	restarts := 3
	if n, err := strconv.Atoi(os.Getenv("KAKEL_E2E_RESTARTS")); err == nil && n > 0 {
		restarts = n
	}
	w := newWorld(t)
	serverHome, laptopHome := w.newComputer("server"), w.newComputer("laptop")
	s := w.startServer("server's kakel", serverHome, "-relay", w.relay)
	link := s.printedLink()
	s.await("Everything on, on the relay", func() string {
		if sv := s.state().Serving; !sv.On || !sv.Reached {
			return fmt.Sprintf("serving %+v", sv)
		}
		return ""
	})

	// The laptop connects, and watches the server's shell
	l := w.start("laptop's kakel", laptopHome)
	lw := l.front()
	l.connectByLink(link)
	tw, _ := l.findAny("Trust this server?", named("button", "Trust and Connect"))
	l.click(tw, "Trust and Connect", named("button", "Trust and Connect"))
	l.await("connected to the server's Everything", func() string {
		if !l.connected() {
			return fmt.Sprintf("kakels %+v, asks %+v, notices %q", l.state().Kakels, l.state().Asks, l.state().Notices)
		}
		return ""
	})
	l.command(lw, "Machines")
	pane := l.serverPane("")
	l.click(lw, "its tab", starting("tab", pane.Title+" on "))
	l.intoTerminal(lw)
	l.typeUntil(lw, "X=kept-$$; echo \"rea\"\"dy $X\"\r", func() bool { return readyIn(l.screenOf(pane.ID)) != "" })
	x := readyIn(l.screenOf(pane.ID))

	for i := 1; i <= restarts; i++ {
		// Stopped as step 8 stops it
		s.stop()
		if line := closedLine(s.log.String()); line != "" {
			t.Fatalf("restart %d: stopped, kakel -serve closed its shell: %q", i, line)
		}
		if strings.Contains(s.log.String(), "though kakel did not close it") {
			t.Logf("restart %d: the driver closed the window before kakel heard the signal", i)
		}
		s = w.startServer(fmt.Sprintf("server's kakel, started again %d", i), serverHome, "-relay", w.relay)
		s.await("its shell back", func() string {
			for _, p := range s.state().Panes {
				if strings.Contains(p.Screen, "ready "+x) {
					return ""
				}
			}
			if strings.Contains(s.log.String(), "no longer keeps") {
				t.Fatalf("restart %d: started again, the holder no longer keeps the shell:\n%s", i, s.log.String())
			}
			return fmt.Sprintf("panes %+v", s.state().Panes)
		})
		l.await("connected again", func() string {
			if !l.connected() {
				return fmt.Sprintf("kakels %+v", l.state().Kakels)
			}
			return ""
		})
		// The laptop's pane carries on in it, or else the server's card opens it
		cur, why := l.sameShell(lw, x, nil)
		if why != "" {
			dead := cur
			t.Logf("restart %d: the laptop's pane: %s; opened from the server's card", i, why)
			if !l.fromCard(lw, pane.Title) {
				t.Fatalf("restart %d: the server's card does not list %q", i, pane.Title)
			}
			if cur, why = l.sameShell(lw, x, map[string]bool{dead: true}); why != "" {
				t.Fatalf("restart %d: %s", i, why)
			}
		}
		t.Logf("restart %d: the server's shell %s is the same shell", i, x)
		// Its screen cleared, so the line it is known by never scrolls away
		l.typeUntil(lw, "clear; echo \"rea\"\"dy $X\"\r", func() bool {
			sc := l.screenOf(cur)
			return readyIn(sc) == x && !strings.Contains(sc, "same "+x)
		})
	}
}

// closedLine is the line of log in which kakel says it closed a pane, or "".
func closedLine(log string) string {
	for line := range strings.Lines(log) {
		if strings.Contains(line, " closed \"") {
			return strings.TrimSpace(line)
		}
	}
	return ""
}
