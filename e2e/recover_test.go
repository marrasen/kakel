package e2e_test

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// TestRecoverWhenEverythingIsLost is "Everything is lost" (#465), through the
// real pages: a laptop makes a network with itself as the hub, a server joins,
// and the laptop is lost. A new computer takes the network back with the
// recovery sheet alone, as the server finds it. It saves a backup file, and is
// lost with the server: the next computer needs the new sheet's code and that
// file, and nobody else.
//
// The computers share this one's network: TestFromNothing has the same day
// with a router between them, where the system lets it.
//
// It runs only when KAKEL_E2E_NETWORK is set.
func TestRecoverWhenEverythingIsLost(t *testing.T) {
	if os.Getenv("KAKEL_E2E_NETWORK") == "" {
		t.Skip("recovering a network: set KAKEL_E2E_NETWORK=1 to run it")
	}
	w := newKakelWorld(t)
	d := &day{w: w, t: t, skip: map[int]bool{}}
	newKakel := func(name string) (*kakel, string) {
		home := w.newComputer(name)
		sshKey(t, home)
		k := w.start(name+"'s kakel", home)
		return k, k.front()
	}
	lost := func(k *kakel) {
		_ = k.cmd.Process.Kill()
		<-k.done
	}
	// back waits for the network on k, the hub now, with devices kakels.
	back := func(k *kakel, devices int) {
		t.Helper()
		d.awaitNet(k, "#465", "the network back, "+sharedMachine+" in it", longest, func() string {
			n := k.state().Network
			if n.Name != networkName || !n.Admin || n.HubPort == 0 || len(n.Devices) != devices {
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
	recovers := func(k *kakel, win, paper string) string {
		t.Helper()
		np := d.networkPane(k, win)
		d.click(k, np, "#465", "Recover a network", named("button", "Recover a network"))
		d.typeInto(k, np, "#465", "the recovery sheet", paperField, onOneLine(paper))
		return np
	}
	goOn := func(k *kakel, np string) {
		t.Helper()
		d.click(k, np, "#465", "Next", func(n node) bool { return named("button", "Next")(n) && !n.Disabled })
	}

	d.step(1, "the laptop makes the network, as its hub, and shares a machine", func() {
		home := w.newComputer("laptop")
		d.laptopHome = home
		sshKey(t, home)
		d.saveMachine(home, sharedMachine)
		d.laptop = w.start("laptop's kakel", home)
		d.lw = d.laptop.front()
		d.createHere(d.laptop, d.lw, "127.0.0.1")
		d.sharesTheMachine()
	})
	d.step(2, "a server joins, and gets all of it", func() {
		invite := d.invite("Server")
		d.serverHome = w.newComputer("server")
		d.server = w.startServer("server's kakel", d.serverHome, "-network-join", invite)
		var fp string
		d.awaitNet(d.server, "#349", "its fingerprint printed", longest, func() string {
			if fp = deviceKeyIn(d.server.log.String()); fp == "" {
				return "none yet"
			}
			return ""
		})
		d.approve(fp)
		d.joined(d.server, 2)
		d.awaitNet(d.server, "#465", "the server to hold all of it", longest, func() string {
			if n := d.server.state().Network; n.Roster != d.laptop.state().Network.Roster || n.Sync != d.laptop.state().Network.Sync {
				return fmt.Sprintf("%+v", n)
			}
			return ""
		})
		// What the laptop shared comes with the sync after it is let in.
		time.Sleep(3 * time.Second)
	})
	var backup string
	d.step(3, "the laptop is lost: a new computer recovers the network with the sheet alone", func() {
		lost(d.laptop)
		k, win := newKakel("new")
		d.fresh, d.fw = k, win
		np := recovers(k, win, d.paper)
		goOn(k, np)
		d.saysWhoStays(k, np, "laptop")
		// The sheet's page offers a backup too. With no dialog to choose
		// where, it goes to the home folder.
		d.click(k, np, "#465", "Save a backup…", named("button", "Save a backup…"))
		d.awaitNet(k, "#465", "the backup file", 30*time.Second, func() string {
			found, _ := filepath.Glob(filepath.Join(k.home, "*.kakelbackup"))
			if len(found) != 1 {
				return fmt.Sprintf("%q", found)
			}
			backup = found[0]
			return ""
		})
		d.paper, d.code = d.keepsPaper(k, np, d.code)
		back(k, 2)
		d.awaitNet(d.server, "#465", "the server in the recovered network, by itself", longest, func() string {
			if n := d.server.state().Network; n.Roster != k.state().Network.Roster || len(n.Devices) != 2 {
				return fmt.Sprintf("%+v", n)
			}
			return ""
		})
		d.openShellOn(k, win, d.device(k, "server"), false)
	})
	d.step(4, "every computer is lost: the backup file and the code bring the network back", func() {
		lost(d.fresh)
		d.server.stop()
		k, win := newKakel("last")
		np := recovers(k, win, d.code)
		d.click(k, np, "#465", "Open a file…", named("button", "Open a file…"))
		d.typeInto(k, np, "#465", "the path of the backup file", starting("text field", "Where the file is"), backup)
		d.click(k, np, "#465", "Open", named("button", "Open"))
		d.needs(k, np, "#465", "the file's name", func(n node) bool { return n.shown() && n.Name == "Backup file: "+filepath.Base(backup) })
		goOn(k, np)
		d.saysWhoStays(k, np, "new", "server")
		d.paper, d.code = d.keepsPaper(k, np, d.code)
		back(k, 1)
	})
}
