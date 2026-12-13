package e2e_test

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

// The steps of keys while no laptop is open (#357): a key lent by the
// desktop, which asks each time, and a key carried into the server's own
// vault, which just works. Both sign in from a shell on the server to a
// stand-in for github.com, with every laptop closed.

// signIn is what the shell on the server types to sign in to the
// stand-in, ending with a line saying it is done, marked so the command
// typed is never taken for it.
func signIn(mark string) string {
	return `ssh -F ~/github.conf -T git@github.com; echo "` + mark[:2] + `""` + mark[2:] + ` $?"` + "\r"
}

// Step 15: the laptop ticks its key to be carried to the server in
// Settings › Network › Carry keys to your kakels. The key is sealed into
// the server's own vault, and the network's keys record lists it under
// the server.
func (d *day) carryToServer() {
	d.t.Helper()
	l := d.laptop
	server := d.device(l, "server")
	np := d.networkPane(l, d.lw)
	tick := func(n node) bool {
		return n.shown() && n.Role == "checkbox" && strings.HasPrefix(n.Name, "Carry ") && strings.HasSuffix(n.Name, " to "+server.Name)
	}
	d.needs(l, np, "#357", "a tick to carry the laptop's key to "+server.Name, tick)
	box := l.reveal(np, "the tick to carry the laptop's key", tick)
	l.clickAt(np, box)
	d.awaitNet(l, "#357", "the laptop's key "+d.laptopKey+" listed as carried to the server", longest, func() string {
		if got := l.state().Network.Carried[server.ID]; !slices.Contains(got, d.laptopKey) {
			return fmt.Sprintf("carried %+v", l.state().Network.Carried)
		}
		return ""
	})
	l.find(np, "the tick ticked", func(n node) bool { return tick(n) && n.Checked })
}

// Step 16: the desktop has a key of its own for github.com and lends it,
// Ask each time, in Settings › Network › Lend your keys. The stand-in
// for github.com lets in only that key. Every laptop is closed. In the
// desktop's shell on the server, ssh -T git@github.com finds the key
// carried, which the stand-in refuses, and then the desktop's, lent: the
// desktop asks, naming the server, github.com and the user, and once
// allowed the stand-in greets the desktop's key.
func (d *day) lentKey() {
	d.t.Helper()
	k := d.desktop
	key := filepath.Join(k.home, ".ssh", "id_github")
	if out, err := exec.Command("ssh-keygen", "-q", "-t", "ed25519", "-N", "", "-C", "desktop", "-f", key).CombinedOutput(); err != nil {
		d.t.Fatalf("ssh-keygen: %v\n%s", err, out)
	}
	d.deskKey = fingerprintOf(d, key+".pub")
	d.gh = startGitHost(d.t, readLine(d, key+".pub"))
	d.gh.sshConfigFor(d.t, d.serverHome)
	// Every laptop closed.
	d.laptop.stop()

	np := d.networkPane(k, d.dw)
	d.click(k, np, "#357", "Look for keys again", named("button", "Look for keys again"))
	how := func(n node) bool { return n.shown() && n.Role == "group" && strings.Contains(n.Name, d.deskKey) }
	d.needs(k, np, "#357", "how the desktop's key "+d.deskKey+" is lent", how)
	group := k.reveal(np, "how the desktop's key is lent", how)
	d.click(k, np, "#357", "Ask each time", inside(named("button", "Ask each time"), group))
	d.awaitNet(k, "#357", "the desktop's key lent, asking each time", 30*time.Second, func() string {
		for _, l := range k.state().Network.Lend {
			if l.Fingerprint == d.deskKey && l.Mode == "ask" {
				return ""
			}
		}
		return fmt.Sprintf("lends %+v", k.state().Network.Lend)
	})
	d.awaitNet(d.server, "#357", "the server to see the desktop's key lent", longest, func() string {
		if got := d.server.state().Network.Borrowed; !slices.Contains(got, d.deskKey) {
			return fmt.Sprintf("borrowed %q", got)
		}
		return ""
	})

	pane := d.backToServerShell()
	server := d.device(k, "server")
	k.typeIn(d.dw, signIn("gh-lent"))
	var ask string
	d.awaitNet(k, "#357", "the desktop to ask to lend its key, naming the server and github.com", time.Minute, func() string {
		st := k.state()
		for _, q := range st.Asks {
			if strings.Contains(q.Title, server.Name) && strings.Contains(q.Text, "github.com") && strings.Contains(q.Text, "as git") {
				ask = q.Title + " " + q.Text
				return ""
			}
		}
		return fmt.Sprintf("asks %+v; the shell shows %q", st.Asks, k.screenOf(pane))
	})
	d.t.Logf("step %d: the desktop asks: %s", d.n, ask)
	allow := named("button", "Allow")
	win, ok := k.anyShows(allow, 30*time.Second)
	if !ok {
		d.t.Fatalf("step %d: the desktop's question has no Allow", d.n)
	}
	k.click(win, "Allow", allow)
	d.awaitNet(k, "#357", "the stand-in for github.com to greet the desktop's key", time.Minute, func() string {
		sc := k.screenOf(pane)
		if !strings.Contains(sc, "Hi git! You signed in with "+d.deskKey) || !strings.Contains(sc, "gh-lent 1") {
			return fmt.Sprintf("the shell shows %q", sc)
		}
		return ""
	})
}

// Step 17: the stand-in now lets in only the laptop's key, which step 15
// carried to the server. With the laptop still closed, the same command
// signs with the key carried: nothing is asked anywhere. Then the laptop
// opens again, for the steps after.
func (d *day) carriedKey() {
	d.t.Helper()
	k := d.desktop
	d.gh.letIn(d.t, readLine(d, filepath.Join(d.laptop.home, ".ssh", "id_ed25519.pub")))
	pane := d.backToServerShell()
	k.typeIn(d.dw, "clear; "+signIn("gh-carried"))
	d.awaitNet(k, "#357", "the stand-in for github.com to greet the key carried", time.Minute, func() string {
		st := k.state()
		if len(st.Asks) > 0 {
			d.t.Fatalf("step %d: the key carried asked %+v: it should just work", d.n, st.Asks)
		}
		sc := k.screenOf(pane)
		if !strings.Contains(sc, "Hi git! You signed in with "+d.laptopKey) || !strings.Contains(sc, "gh-carried 1") {
			return fmt.Sprintf("the shell shows %q", sc)
		}
		return ""
	})
	// The laptop opens again, for steps 11 and 12.
	home := d.laptop.home
	d.laptop = d.w.startWith("laptop's kakel", home, append(d.w.env(home), "SSH_AUTH_SOCK="+agentSock(home)))
	d.lw = d.laptop.front()
	d.awaitNet(d.laptop, "#349", "the laptop back in its network", longest, func() string {
		if n := d.laptop.state().Network; n.Name != networkName || len(n.Devices) != 3 {
			return fmt.Sprintf("network %+v", n)
		}
		return ""
	})
}

// Step 18: the kakel recovered in step 12 removes the server. The key
// carried to it leaves the list, and the user is told to replace it, as
// the server may have kept a copy.
func (d *day) removeServer() {
	d.t.Helper()
	k, win := d.fresh, d.fw
	if k == nil {
		d.t.Logf("!!!!! step %d SKIPPED: step 12 recovered no kakel to remove the server from", d.n)
		return
	}
	server := d.device(k, "server")
	d.awaitNet(k, "#357", "the fresh kakel to list the key carried to the server", longest, func() string {
		if got := k.state().Network.Carried[server.ID]; !slices.Contains(got, d.laptopKey) {
			return fmt.Sprintf("carried %+v", k.state().Network.Carried)
		}
		return ""
	})
	k.command(win, "Go to Machines")
	k.reveal(win, server.Name+"'s card", named("group", server.Name))
	card := stillCard(k, win, server.Name)
	d.click(k, win, "#355", server.Name+"'s menu", inside(named("button", "ellipsis"), card))
	d.click(k, win, "#355", "Remove from network…", named("menu item", "Remove from network…"))
	d.vaultIfAsked(k)
	remove := func(n node) bool { return n.shown() && named("button", "Remove")(n) }
	asked, ok := k.anyShows(remove, 30*time.Second)
	if !ok {
		d.notBuilt("#355", "Remove from network… asks no question with a Remove button")
	}
	// The question says the key carried there should be replaced.
	d.needs(k, asked, "#357", "the question naming the key carried there", func(n node) bool {
		return n.shown() && strings.Contains(n.Name+n.Value+n.Desc, "Replace the key")
	})
	d.click(k, asked, "#355", "Remove", remove)
	d.vaultIfAsked(k)
	told := "Replace the keys " + server.Name + " carried"
	d.awaitNet(k, "#357", "the key carried to the server off the list, and the user told to replace it", longest, func() string {
		st := k.state()
		if _, still := st.Network.Carried[server.ID]; still {
			return fmt.Sprintf("carried %+v", st.Network.Carried)
		}
		if !slices.Contains(st.Notices, told) {
			return fmt.Sprintf("notices %q", st.Notices)
		}
		for _, x := range st.Network.Devices {
			if x.ID == server.ID {
				return fmt.Sprintf("the server is still listed: %+v", x)
			}
		}
		return ""
	})
}

// backToServerShell goes back to the desktop's shell on the server,
// step 5's, or opens one if that one is gone, and returns its pane.
func (d *day) backToServerShell() string {
	d.t.Helper()
	k := d.desktop
	title := ""
	for _, p := range k.state().Panes {
		if p.ID == d.serverShell && !p.Ended {
			title = p.Title
		}
	}
	if title == "" {
		d.serverShell = d.openShellOn(k, d.dw, d.device(k, "server"), false)
		d.serverX = readyIn(k.screenOf(d.serverShell))
		return d.serverShell
	}
	k.click(d.dw, "the shell on the server's tab", func(n node) bool {
		return n.shown() && n.Role == "tab" && strings.HasPrefix(n.Name, title+" on ")
	})
	k.intoTerminal(d.dw)
	return d.serverShell
}

// fingerprintOf is the fingerprint of the public key in file, as
// ssh-keygen -l says it.
func fingerprintOf(d *day, file string) string {
	d.t.Helper()
	out, err := exec.Command("ssh-keygen", "-lf", file).Output()
	if err != nil {
		d.t.Fatalf("ssh-keygen -lf: %v", err)
	}
	f := strings.Fields(string(out))
	if len(f) < 2 {
		d.t.Fatalf("ssh-keygen -lf said %q", out)
	}
	return f[1]
}

// readLine is the file's one line.
func readLine(d *day, file string) string {
	d.t.Helper()
	b, err := os.ReadFile(file)
	if err != nil {
		d.t.Fatal(err)
	}
	return strings.TrimSpace(string(b))
}
