package app

import (
	"crypto/ed25519"
	"crypto/rand"
	"errors"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/marrasen/kakel/agentsock"
	"github.com/marrasen/kakel/internal/sshtest"
	"github.com/marrasen/kakel/internal/testhome"
	"github.com/marrasen/kakel/machines"
	"github.com/marrasen/kakel/network"
	"github.com/marrasen/kakel/remote"
	"github.com/marrasen/kakel/serve"
)

// A shell that isn't held, on a kakel with no agent of its own, is
// given kakel's agent socket only while it listens (Everything on):
// otherwise ssh says it can't reach the agent before it goes on (N16).
func TestAShellIsGivenTheAgentSocketOnlyWhileItListens(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("whether Windows has an agent of its own is the pipe's business, not SSH_AUTH_SOCK's")
	}
	t.Setenv("SSH_AUTH_SOCK", "")
	l := startNetLaptop(t)
	a := sharingApp(t, l.m, testhome.Dir(t))
	if env := a.netAgentEnv(false); env != nil {
		t.Fatalf("with Everything off, a shell is given %q", env)
	}
	host, err := serve.HostKey(filepath.Join(testhome.Dir(t), "host_key"))
	must(t, err)
	pub, _, err := ed25519.GenerateKey(rand.Reader)
	must(t, err)
	allowed, err := serve.ParseAllowed(ssh.MarshalAuthorizedKey(mustSSH(t, pub)), "the test")
	must(t, err)
	srv, err := serve.Listen(serve.Config{Addr: "127.0.0.1:0", HostKey: host, Allowed: allowed, OnError: func(error) {}})
	must(t, err)
	t.Cleanup(func() { _ = srv.Close() })
	a.netAgentServe(srv)
	t.Cleanup(a.netAgentStop)
	if env := a.netAgentEnv(false); len(env) != 1 || !strings.HasPrefix(env[0], "SSH_AUTH_SOCK=") {
		t.Fatalf("with the socket listening, a shell is given %q", env)
	}
}

// Forward agent is kept on this kakel alone, and held shells are given
// the agent socket while it is in a network.
func TestForwardAgentIsKeptHere(t *testing.T) {
	l := startNetLaptop(t)
	a := sharingApp(t, l.m, testhome.Dir(t))
	a.handle(NetworkForwardAgent{Device: "dev1", On: true})
	if !a.netForwards("dev1") {
		t.Fatal("Forward agent didn't turn on")
	}
	if got := readHere(l.m).Kakels["dev1"]; !got.ForwardAgent {
		t.Fatal("Forward agent isn't kept in here.json")
	}
	a.handle(NetworkForwardAgent{Device: "dev1", On: false})
	if a.netForwards("dev1") || readHere(l.m).Kakels["dev1"].ForwardAgent {
		t.Fatal("Forward agent didn't turn off")
	}
	env := a.netAgentEnv(true)
	if len(env) != 1 || !strings.HasPrefix(env[0], "SSH_AUTH_SOCK=") {
		t.Fatalf("a held shell is given %q", env)
	}

	// A shell opened for another kakel gets that kakel's own socket,
	// which reaches its agent first.
	r, err := l.m.Roster()
	must(t, err)
	pub, _, err := ed25519.GenerateKey(rand.Reader)
	must(t, err)
	more := *r
	more.Devices = append(slices.Clone(r.Devices), network.Device{ID: "dev2", Role: network.RoleAdmin, DeviceKey: pub})
	a.net.roster = &more
	host, err := serve.HostKey(filepath.Join(testhome.Dir(t), "host_key"))
	must(t, err)
	allowed, err := serve.ParseAllowed(ssh.MarshalAuthorizedKey(mustSSH(t, pub)), "the test")
	must(t, err)
	srv, err := serve.Listen(serve.Config{Addr: "127.0.0.1:0", HostKey: host, Allowed: allowed, OnError: func(error) {}})
	must(t, err)
	t.Cleanup(func() { _ = srv.Close() })
	a.netAgentServe(srv)
	t.Cleanup(a.netAgentStop)
	root, err := a.networkRoot()
	must(t, err)
	if a.net.keys.from["dev2"] == nil {
		t.Fatal("serving opened no socket for the other kakel")
	}
	done := a.openingFor(mustSSH(t, pub))
	env = a.netAgentEnv(true)
	done()
	if want := "SSH_AUTH_SOCK=" + agentsock.PathFrom(root, "dev2"); len(env) != 1 || env[0] != want {
		t.Fatalf("a shell opened for the other kakel is given %q, want %q", env, want)
	}
	if env := a.netAgentEnv(true); len(env) != 1 || env[0] != "SSH_AUTH_SOCK="+agentsock.Path(root) {
		t.Fatalf("after the open, a held shell is given %q", env)
	}

	// The other kakel taken off the roster: its socket closes, and on
	// Unix its file goes.
	a.net.roster = r
	a.netAgentPrune()
	if a.net.keys.from["dev2"] != nil {
		t.Fatal("the socket of a kakel taken off the roster is kept")
	}
	if runtime.GOOS != "windows" {
		sock := agentsock.PathFrom(root, "dev2")
		deadline := time.Now().Add(5 * time.Second)
		for _, err := os.Stat(sock); err == nil; _, err = os.Stat(sock) {
			if time.Now().After(deadline) {
				t.Fatalf("the socket %s of a kakel taken off the roster is still there", sock)
			}
			time.Sleep(10 * time.Millisecond)
		}
	}
}

// mustSSH is pub as an SSH public key.
func mustSSH(t *testing.T, pub ed25519.PublicKey) ssh.PublicKey {
	t.Helper()
	k, err := ssh.NewPublicKey(pub)
	must(t, err)
	return k
}

// kakel changes nothing on the user's machines, and goes near none by itself:
// a machine shared, kept here again and removed, and a computer added to the
// network, make no connection to it.
func TestSharingNeverConnectsToTheMachine(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	must(t, err)
	var came atomic.Int32
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			came.Add(1)
			_ = c.Close()
		}
	}()
	t.Cleanup(func() { _ = ln.Close() })
	host, p, err := net.SplitHostPort(ln.Addr().String())
	must(t, err)
	port, err := strconv.Atoi(p)
	must(t, err)

	l := startNetLaptop(t)
	a := sharingApp(t, l.m, testhome.Dir(t))
	share := func(name string) remote.Host {
		must(t, a.book.Put(remote.Host{Name: name, Address: host, Port: port, User: "robin-" + name}, ""))
		h, _ := a.book.Lookup(name)
		a.st.Saved = a.book.Hosts()
		a.handle(ShareMachine{Machine: machines.ID(h.ID)})
		waitFor(t, a, name+" shared", func() bool { _, ok := sharedNamed(a, name); return ok && a.netsh.writing == 0 && a.netsh.read })
		sh, _ := sharedNamed(a, name)
		return sh
	}
	quiet := func(after string) {
		t.Helper()
		// Longer than the two seconds the write used to wait.
		for end := time.Now().Add(2500 * time.Millisecond); time.Now().Before(end); {
			select {
			case f := <-a.events:
				f()
			case <-time.After(10 * time.Millisecond):
			}
		}
		if n := came.Load(); n != 0 {
			t.Fatalf("%s, kakel connected to the machine %d times", after, n)
		}
	}
	one, two := share("one"), share("two")
	pub, _, err := ed25519.GenerateKey(rand.Reader)
	must(t, err)
	r, err := l.m.Roster()
	must(t, err)
	more := *r
	more.Devices = append(slices.Clone(r.Devices), network.Device{ID: "dev2", Role: network.RoleAdmin, DeviceKey: pub})
	a.net.roster = &more
	a.netReadShared()
	quiet("two machines shared and a computer added")
	a.handle(KeepMachineHere{Machine: machines.ID(one.ID)})
	must(t, sharedWriter{a}.RemoveShared(two))
	waitFor(t, a, "neither shared", func() bool { return len(a.netsh.machines) == 0 && a.netsh.writing == 0 })
	quiet("one kept here and the other removed")
}

// Sharing another kakel says how it joins instead, with a button for it.
func TestSharingAKakelSaysHowItJoins(t *testing.T) {
	l := startNetLaptop(t)
	a := sharingApp(t, l.m, testhome.Dir(t))
	must(t, a.book.Put(remote.Host{Name: "Nine", Address: "nine.example", Window: true}, ""))
	h, _ := a.book.Lookup("Nine")
	a.st.Saved = a.book.Hosts()
	a.handle(ShareMachine{Machine: machines.ID(h.ID)})
	if len(a.st.Notices) == 0 {
		t.Fatal("it says nothing")
	}
	n := a.st.Notices[len(a.st.Notices)-1]
	if n.Title != "Couldn't share Nine" || !strings.Contains(n.Body, "Join a network") || len(n.Buttons) != 1 {
		t.Fatalf("the notice says %+v", n)
	}
	a.handle(n.Buttons[0].On)
	waitFor(t, a, "an invite to give it", func() bool { return a.st.Network.Invite.Link != "" })
}

// Taking an earlier kakel's keys off a machine happens on the button alone: it
// signs in as a click on the card does, looks, closes the connection it made,
// and keeps that they are off. One that fails says why and can be tried again,
// and the next goes on.
func TestOldKeysComeOffOnTheButton(t *testing.T) {
	t.Setenv("SSH_AUTH_SOCK", "")
	was := removeAuthKeys
	t.Cleanup(func() { removeAuthKeys = was })
	var asked []string
	fail := true
	removeAuthKeys = func(_ *remote.Files, network string, _ ...string) (remote.AuthKeysGone, error) {
		asked = append(asked, network)
		if fail {
			fail = false
			return remote.AuthKeysGone{}, errors.New("the disk is full")
		}
		return remote.AuthKeysGone{Files: []string{"/home/robin/.ssh/authorized_keys"}}, nil
	}
	l := startNetLaptop(t)
	a := sharingApp(t, l.m, testhome.Dir(t))
	t.Cleanup(a.hangUp)
	s := sshtest.New(t)
	host, port := s.Host()
	for _, name := range []string{"one", "two"} {
		must(t, a.book.Put(remote.Host{Name: name, Address: host, Port: port, User: "tester"}, ""))
		h, _ := a.book.Lookup(name)
		a.st.Saved = a.book.Hosts()
		a.handle(ShareMachine{Machine: machines.ID(h.ID)})
		waitFor(t, a, name+" shared", func() bool { _, ok := sharedNamed(a, name); return ok && a.netsh.writing == 0 && a.netsh.read })
		if name == "one" {
			// The same server and user can't be shared twice.
			host = "localhost"
		}
	}
	rows := func() []NetOldKeys { return a.netKeysState().Old }
	if r := rows(); len(r) != 2 || r[0].State != "" || r[1].State != "" || len(asked) != 0 {
		t.Fatalf("before the button: %+v, asked %v", r, asked)
	}
	a.handle(NetworkKeysOff{Machines: []machines.ID{rows()[0].ID, rows()[1].ID}})
	if r := rows(); r[0].State != "working" || r[1].State != "waiting" {
		t.Fatalf("after it: %+v", r)
	}
	over := func() bool {
		for _, q := range slices.Clone(a.st.Asks) {
			ans := AskAnswered{ID: q.ID, Yes: true}
			if len(q.Prompts) > 0 {
				ans.Answers = []string{sshtest.Password}
			}
			a.handle(ans)
		}
		r := rows()
		return r[0].State == "failed" && r[1].State == "off"
	}
	waitFor(t, a, "both done", over)
	r := rows()
	if !strings.Contains(r[0].Says, "the disk is full") || !strings.Contains(r[1].Says, ".ssh/authorized_keys") || r[1].When.IsZero() {
		t.Errorf("they say %+v", r)
	}
	for _, o := range r {
		waitFor(t, a, o.Name+" disconnected again", func() bool { return a.machines.Get(o.ID).Conn == nil })
	}
	if len(asked) != 2 || asked[0] != a.net.info.Network {
		t.Errorf("it took off the keys of %v", asked)
	}
	if readHere(l.m).Machines[string(r[1].ID)].KeysOff == 0 {
		t.Error("that they are off isn't kept")
	}
	a.handle(NetworkKeysOff{Machines: []machines.ID{r[0].ID}})
	waitFor(t, a, "the first, tried again", func() bool { over(); return rows()[0].State == "off" })
	// Started again, there is nothing left to list.
	a.net.keys.old = nil
	if r := rows(); len(r) != 0 {
		t.Errorf("all done, it still lists %+v", r)
	}
}

// Another kakel network's keys on a machine are taken off only on a yes, which says whose they are.
func TestAnotherNetworksKeysAreAskedAbout(t *testing.T) {
	t.Setenv("SSH_AUTH_SOCK", "")
	was := removeAuthKeys
	t.Cleanup(func() { removeAuthKeys = was })
	other := remote.AuthNetwork{ID: "n0", Name: "Cabin", Computers: []string{"desk", "laptop"}}
	var also []string
	removeAuthKeys = func(_ *remote.Files, _ string, and ...string) (remote.AuthKeysGone, error) {
		if len(and) == 0 {
			return remote.AuthKeysGone{Others: []remote.AuthNetwork{other}}, nil
		}
		also = append(also, and...)
		return remote.AuthKeysGone{Files: []string{"/home/robin/.ssh/authorized_keys"}}, nil
	}
	l := startNetLaptop(t)
	a := sharingApp(t, l.m, testhome.Dir(t))
	t.Cleanup(a.hangUp)
	host, port := sshtest.New(t).Host()
	must(t, a.book.Put(remote.Host{Name: "one", Address: host, Port: port, User: "tester"}, ""))
	h, _ := a.book.Lookup("one")
	a.st.Saved = a.book.Hosts()
	a.handle(ShareMachine{Machine: machines.ID(h.ID)})
	waitFor(t, a, "it shared", func() bool { _, ok := sharedNamed(a, "one"); return ok && a.netsh.writing == 0 && a.netsh.read })
	row := func() NetOldKeys { return a.netKeysState().Old[0] }
	press := func(yes bool) {
		t.Helper()
		asked := false
		a.handle(NetworkKeysOff{Machines: []machines.ID{row().ID}})
		waitFor(t, a, "it done", func() bool {
			for _, q := range slices.Clone(a.st.Asks) {
				ans := AskAnswered{ID: q.ID, Yes: true}
				if len(q.Prompts) > 0 {
					ans.Answers = []string{sshtest.Password}
				}
				if strings.HasPrefix(q.Title, "Another network's keys") {
					asked, ans.Yes = true, yes
					if f := q.Facts[0]; f.Name != "Cabin" || !strings.Contains(f.Note, "desk and laptop") {
						t.Errorf("it asks about %+v", f)
					}
				}
				a.handle(ans)
			}
			if row().State == "failed" {
				t.Fatal(row().Says)
			}
			return row().State == "off"
		})
		waitFor(t, a, "it disconnected again", func() bool { return a.machines.Get(row().ID).Conn == nil })
		if !asked {
			t.Fatal("it didn't ask")
		}
	}
	press(false)
	if len(also) != 0 || !strings.Contains(row().Says, "Cabin") || !strings.Contains(row().Says, "stay there") {
		t.Fatalf("on a no, it took off %v and says %q", also, row().Says)
	}
	press(true)
	if !slices.Equal(also, []string{"n0"}) || !strings.HasPrefix(row().Says, "Took kakel's keys out of") {
		t.Fatalf("on a yes, it took off %v and says %q", also, row().Says)
	}
}
