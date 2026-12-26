package app

import (
	"crypto/ed25519"
	"crypto/rand"
	jsonv2 "encoding/json/v2"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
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

// A key listed on one kakel is in the block every admin kakel writes to
// a shared machine, beside the admin kakels' own device keys, and a dial
// to a shared machine offers this kakel's device key first.
func TestAListedKeyGoesToTheSharedMachines(t *testing.T) {
	l := startNetLaptop(t)
	a := sharingApp(t, l.m, testhome.Dir(t))
	r, err := l.m.Roster()
	must(t, err)
	a.net.roster = r
	must(t, a.book.Put(remote.Host{Name: "picard", Address: "picard.example"}, ""))
	picard, _ := a.book.Lookup("picard")
	a.st.Saved = a.book.Hosts()
	a.handle(ShareMachine{Machine: machines.ID(picard.ID)})
	waitFor(t, a, "picard shared", func() bool { _, ok := sharedNamed(a, "picard"); return ok && a.netsh.writing == 0 })
	sh, _ := sharedNamed(a, "picard")

	const line = "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIOqYLvL0QOBpn1xRmq7qhP9qWnYCi1l8k6s3oBzVbJ9d robin@phone"
	a.handle(NetworkAddKey{Line: line})
	waitFor(t, a, "the key written", func() bool { return a.netsh.writing == 0 })
	a.handle(NetworkAddKey{Line: "not a key"})
	if !failedNotice(a, "Couldn't add the key") {
		t.Error("a line that isn't a key was not refused")
	}

	b := sharingApp(t, otherOnFolder(t, l.m), testhome.Dir(t))
	b.net.roster = r
	b.netReadShared()
	waitFor(t, b, "the list on the other kakel", func() bool { return len(b.netKeysState().Listed) == 1 })
	sm := b.netsh.machines[sh.ID]
	lines := b.netAuthLines(sm)
	device, err := l.m.DeviceSigner()
	must(t, err)
	mine := strings.TrimSpace(string(ssh.MarshalAuthorizedKey(device.PublicKey())))
	if len(lines) != 2 || !strings.HasPrefix(lines[0], mine+" kakel:") || lines[1] != line {
		t.Fatalf("the block holds %q", lines)
	}

	cfg := b.hostConfig(sh)
	if cfg.First == nil || string(cfg.First.PublicKey().Marshal()) != string(device.PublicKey().Marshal()) {
		t.Fatal("a dial to a shared machine doesn't offer the device key first")
	}
	// A server kakel's key is on a machine only when ticked for it, and
	// offered first only there.
	b.net.info.Role = network.RoleServer
	if b.hostConfig(sh).First != nil {
		t.Fatal("a server kakel not ticked for the machine offers its device key first")
	}
	b.net.keys.auth.Servers = map[string][]string{sm.Rec: {b.net.info.Device}}
	if b.hostConfig(sh).First == nil {
		t.Fatal("a server kakel ticked for the machine doesn't offer its device key first")
	}
	b.net.info.Role, b.net.keys.auth.Servers = network.RoleAdmin, nil

	// Taken off the list, it leaves the block.
	b.handle(NetworkRemoveKey{Fingerprint: b.netKeysState().Listed[0].Fingerprint})
	waitFor(t, b, "the key removed", func() bool { return b.netsh.writing == 0 && len(b.netKeysState().Listed) == 0 })
	if lines := b.netAuthLines(sm); len(lines) != 1 {
		t.Fatalf("after removing, the block holds %q", lines)
	}
}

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

// authWritten is a write authReach was asked for.
type authWritten struct {
	id    machines.ID
	lines []string
}

// recordAuth has authReach record each write, and say it worked, for
// the rest of the test.
func recordAuth(t *testing.T) *[]authWritten {
	t.Helper()
	var got []authWritten
	authReachTest = func(_ *app, id machines.ID, b remote.AuthBlock, done func([]string, string, error)) {
		got = append(got, authWritten{id, slices.Clone(b.Lines)})
		done([]string{"authorized_keys"}, "", nil)
	}
	t.Cleanup(func() { authReachTest = nil })
	return &got
}

// mustSSH is pub as an SSH public key.
func mustSSH(t *testing.T, pub ed25519.PublicKey) ssh.PublicKey {
	t.Helper()
	k, err := ssh.NewPublicKey(pub)
	must(t, err)
	return k
}

// A kakel removed from the roster leaves the block of every shared
// machine at the next write, and a machine kept on this computer only has
// kakel's block taken off it.
func TestKeysLeaveWhatKakelNoLongerKeeps(t *testing.T) {
	written := recordAuth(t)
	l := startNetLaptop(t)
	a := sharingApp(t, l.m, testhome.Dir(t))
	r, err := l.m.Roster()
	must(t, err)
	must(t, a.book.Put(remote.Host{Name: "picard", Address: "picard.example"}, ""))
	picard, _ := a.book.Lookup("picard")
	a.st.Saved = a.book.Hosts()
	a.handle(ShareMachine{Machine: machines.ID(picard.ID)})
	waitFor(t, a, "picard shared", func() bool { _, ok := sharedNamed(a, "picard"); return ok && a.netsh.writing == 0 })
	sh, _ := sharedNamed(a, "picard")

	// A second admin kakel, then removed.
	pub, _, err := ed25519.GenerateKey(rand.Reader)
	must(t, err)
	more := *r
	more.Devices = append(slices.Clone(r.Devices), network.Device{ID: "dev2", Role: network.RoleAdmin, DeviceKey: pub})
	a.net.roster = &more
	a.netAuthWrite()
	last := (*written)[len(*written)-1]
	if last.id != machines.ID(sh.ID) || len(last.lines) != 2 {
		t.Fatalf("with two admins, wrote %+v", last)
	}
	a.net.roster = r
	a.netAuthWrite()
	last = (*written)[len(*written)-1]
	if len(last.lines) != 1 || strings.Contains(last.lines[0], strings.TrimSpace(string(ssh.MarshalAuthorizedKey(mustSSH(t, pub))))) {
		t.Fatalf("after removing the desktop, wrote %+v", last)
	}

	// Kept here: the block goes, written to it under its new ID.
	n := len(*written)
	a.handle(KeepMachineHere{Machine: machines.ID(sh.ID)})
	waitFor(t, a, "picard kept here", func() bool {
		_, shared := sharedNamed(a, "picard")
		return !shared && a.netsh.writing == 0
	})
	back, _ := a.book.Lookup("picard")
	if len(*written) != n+1 {
		t.Fatalf("keeping picard here wrote %+v", (*written)[n:])
	}
	if got := (*written)[n]; got.id != machines.ID(back.ID) || got.lines != nil {
		t.Fatalf("keeping picard here wrote %+v, want no lines to %s", got, back.ID)
	}
}

// Removing a shared machine takes kakel's block off it first, reached
// under its ID while it is still there; where it can't be reached, it
// is still removed, and the user told kakel's keys may still be on it.
func TestRemovingASharedMachineTakesTheKeysOff(t *testing.T) {
	quickAuth(t)
	written := recordAuth(t)
	l := startNetLaptop(t)
	a := sharingApp(t, l.m, testhome.Dir(t))
	for _, name := range []string{"picard", "riker"} {
		must(t, a.book.Put(remote.Host{Name: name, Address: name + ".example"}, ""))
		h, _ := a.book.Lookup(name)
		a.st.Saved = a.book.Hosts()
		a.handle(ShareMachine{Machine: machines.ID(h.ID)})
		waitFor(t, a, name+" shared", func() bool { _, ok := sharedNamed(a, name); return ok && a.netsh.writing == 0 })
	}
	picard, _ := sharedNamed(a, "picard")
	riker, _ := sharedNamed(a, "riker")

	n := len(*written)
	var stillThere bool
	authReachTest = func(_ *app, id machines.ID, b remote.AuthBlock, done func([]string, string, error)) {
		if id == machines.ID(picard.ID) {
			_, stillThere = a.netsh.machines[string(id)]
		}
		*written = append(*written, authWritten{id, slices.Clone(b.Lines)})
		done([]string{"authorized_keys"}, "", nil)
	}
	must(t, sharedWriter{a}.RemoveShared(picard))
	waitFor(t, a, "picard removed", func() bool {
		_, shared := sharedNamed(a, "picard")
		return !shared && a.netsh.writing == 0
	})
	// riker's own write may land meanwhile: only picard's count.
	var toPicard []authWritten
	for _, w := range (*written)[n:] {
		if w.id == machines.ID(picard.ID) {
			toPicard = append(toPicard, w)
		}
	}
	if len(toPicard) != 1 {
		t.Fatalf("removing picard wrote %+v", (*written)[n:])
	}
	if got := toPicard[0]; got.lines != nil || !stillThere {
		t.Fatalf("removing picard wrote %+v (still shared then: %v), want no lines to %s while it was there", got, stillThere, picard.ID)
	}

	authReachTest = func(_ *app, _ machines.ID, _ remote.AuthBlock, done func([]string, string, error)) {
		done(nil, "", errors.New("it can't be reached without asking"))
	}
	must(t, sharedWriter{a}.RemoveShared(riker))
	waitFor(t, a, "riker removed", func() bool {
		_, shared := sharedNamed(a, "riker")
		return !shared && a.netsh.writing == 0
	})
	if !slices.ContainsFunc(a.st.Notices, func(n Notice) bool {
		return n.Kind == NoticeFailed && strings.Contains(n.Title, "kakel's keys may still be on it")
	}) {
		t.Fatalf("removing riker unreached said %+v", a.st.Notices)
	}
}

// quickAuth makes the waits of the keys' writes and clears short for one
// test.
func quickAuth(t *testing.T) {
	t.Helper()
	oldDelay, oldPause := authDelay, authClearPause
	authDelay, authClearPause = 10*time.Millisecond, 10*time.Millisecond
	t.Cleanup(func() { authDelay, authClearPause = oldDelay, oldPause })
}

// shareNamed shares a new machine called name on a, and returns it as
// shared.
func shareNamed(t *testing.T, a *app, name string) remote.Host {
	t.Helper()
	must(t, a.book.Put(remote.Host{Name: name, Address: name + ".example"}, ""))
	h, _ := a.book.Lookup(name)
	a.st.Saved = a.book.Hosts()
	a.handle(ShareMachine{Machine: machines.ID(h.ID)})
	waitFor(t, a, name+" shared", func() bool { _, ok := sharedNamed(a, name); return ok && a.netsh.writing == 0 && a.netsh.read })
	sh, _ := sharedNamed(a, name)
	return sh
}

// Removing a shared machine while a write of its block is on its way
// takes the block off only after that write is in, so the write can't
// put it back; a clear that fails is tried again.
func TestRemovingWaitsForAWriteOnItsWay(t *testing.T) {
	quickAuth(t)
	recordAuth(t)
	l := startNetLaptop(t)
	a := sharingApp(t, l.m, testhome.Dir(t))
	picard := shareNamed(t, a, "picard")
	id := machines.ID(picard.ID)
	waitFor(t, a, "picard written", func() bool { w := a.net.keys.machines[id]; return w != nil && w.sum != "" && !w.busy })

	var got []authWritten
	var held func([]string, string, error)
	fails := 0
	authReachTest = func(_ *app, id machines.ID, b remote.AuthBlock, done func([]string, string, error)) {
		got = append(got, authWritten{id, slices.Clone(b.Lines)})
		switch {
		case b.Lines != nil && held == nil:
			held = done
		case b.Lines == nil && fails < 2:
			fails++
			done(nil, "", errors.New("the connection dropped"))
		default:
			done([]string{"authorized_keys"}, "", nil)
		}
	}
	a.net.keys.machines[id].sum = ""
	a.netAuthWrite()
	if held == nil || !a.net.keys.machines[id].busy {
		t.Fatalf("no write on its way: %+v", got)
	}
	must(t, sharedWriter{a}.RemoveShared(picard))
	if len(got) != 1 {
		t.Fatalf("with a write on its way, removing wrote %+v", got)
	}
	held([]string{"authorized_keys"}, "", nil)
	waitFor(t, a, "picard removed", func() bool {
		_, shared := sharedNamed(a, "picard")
		return !shared && a.netsh.writing == 0
	})
	if len(got) != 4 || got[0].lines == nil || got[1].lines != nil || got[3].lines != nil {
		t.Fatalf("want the write, then three tries at the clear: %+v", got)
	}
	if slices.ContainsFunc(a.st.Notices, func(n Notice) bool { return n.Kind == NoticeFailed }) {
		t.Fatalf("a clear that worked at the third try said %+v", a.st.Notices)
	}
}

// A machine another admin kakel removed is taken out of kakel's block
// here too, as a write of this kakel's may have put it back; one shared
// again meanwhile has its block written instead.
func TestAMachineRemovedElsewhereIsClearedHere(t *testing.T) {
	quickAuth(t)
	written := recordAuth(t)
	l := startNetLaptop(t)
	a := sharingApp(t, l.m, testhome.Dir(t))
	picard := shareNamed(t, a, "picard")
	id := machines.ID(picard.ID)
	sm := a.netsh.machines[picard.ID]
	body, err := jsonv2.Marshal(sm.Body)
	must(t, err)
	waitFor(t, a, "picard written", func() bool { w := a.net.keys.machines[id]; return w != nil && w.sum != "" && !w.busy })

	// Removed on another kakel.
	n := len(*written)
	a.net.mu.Lock()
	must(t, l.m.DeleteShared(sm.Rec, network.KindMachine))
	a.net.mu.Unlock()
	a.netReadShared()
	waitFor(t, a, "picard cleared", func() bool {
		return slices.ContainsFunc((*written)[n:], func(w authWritten) bool { return w.id == id && w.lines == nil })
	})

	// Shared again, then removed while a write is on its way, and back
	// before that write is in: the clear held back by the write finds it
	// back, and writes its block instead.
	a.net.mu.Lock()
	must(t, l.m.WriteShared(sm.Rec, network.KindMachine, body))
	a.net.mu.Unlock()
	a.netReadShared()
	waitFor(t, a, "picard back", func() bool { _, ok := a.netsh.machines[picard.ID]; return ok })
	waitFor(t, a, "picard written again", func() bool { w := a.net.keys.machines[id]; return w != nil && w.sum != "" && !w.busy })
	var held func([]string, string, error)
	authReachTest = func(_ *app, gid machines.ID, b remote.AuthBlock, done func([]string, string, error)) {
		*written = append(*written, authWritten{gid, slices.Clone(b.Lines)})
		if b.Lines != nil && held == nil {
			held = done
			return
		}
		done([]string{"authorized_keys"}, "", nil)
	}
	a.net.keys.machines[id].sum = ""
	a.netAuthWrite()
	if held == nil {
		t.Fatal("no write on its way")
	}
	a.net.mu.Lock()
	must(t, l.m.DeleteShared(sm.Rec, network.KindMachine))
	a.net.mu.Unlock()
	a.netReadShared()
	waitFor(t, a, "picard gone again", func() bool { _, ok := a.netsh.machines[picard.ID]; return !ok && !a.netsh.reading })
	a.net.mu.Lock()
	must(t, l.m.WriteShared(sm.Rec, network.KindMachine, body))
	a.net.mu.Unlock()
	a.netReadShared()
	waitFor(t, a, "picard back again", func() bool { _, ok := a.netsh.machines[picard.ID]; return ok })
	n = len(*written)
	held([]string{"authorized_keys"}, "", nil)
	waitFor(t, a, "picard written after", func() bool {
		return slices.ContainsFunc((*written)[n:], func(w authWritten) bool { return w.id == id && w.lines != nil })
	})
	if slices.ContainsFunc((*written)[n:], func(w authWritten) bool { return w.lines == nil }) {
		t.Fatalf("a machine shared again was cleared: %+v", (*written)[n:])
	}
}

// Removing one of two shared machines on the same server and user
// leaves kakel's block: the other still signs in with it.
func TestRemovingATwinKeepsTheKeys(t *testing.T) {
	quickAuth(t)
	written := recordAuth(t)
	l := startNetLaptop(t)
	a := sharingApp(t, l.m, testhome.Dir(t))
	for _, name := range []string{"picard", "picard-too"} {
		must(t, a.book.Put(remote.Host{Name: name, Address: "picard.example"}, ""))
		h, _ := a.book.Lookup(name)
		a.st.Saved = a.book.Hosts()
		a.handle(ShareMachine{Machine: machines.ID(h.ID)})
		waitFor(t, a, name+" shared", func() bool { _, ok := sharedNamed(a, name); return ok && a.netsh.writing == 0 })
	}
	twin, _ := sharedNamed(a, "picard-too")
	n := len(*written)
	authReachTest = func(_ *app, id machines.ID, b remote.AuthBlock, done func([]string, string, error)) {
		*written = append(*written, authWritten{id, slices.Clone(b.Lines)})
		done([]string{"authorized_keys"}, "", nil)
	}
	must(t, sharedWriter{a}.RemoveShared(twin))
	waitFor(t, a, "picard-too removed", func() bool {
		_, shared := sharedNamed(a, "picard-too")
		return !shared && a.netsh.writing == 0
	})
	for _, w := range (*written)[n:] {
		if w.lines == nil {
			t.Fatalf("removing a twin took kakel's block off %s: %+v", w.id, (*written)[n:])
		}
	}
	if _, ok := sharedNamed(a, "picard"); !ok {
		t.Fatal("picard is no longer shared")
	}
}

// A shared machine whose sign-in needs the user says so. Sign in asks what it
// needs, the keys are written as it connects, and the connection made for that
// alone is closed again. authReach is stood in for, so nothing is written to
// any authorized_keys.
func TestKeysWaitForOneSignIn(t *testing.T) {
	quickAuth(t)
	t.Setenv("SSH_AUTH_SOCK", "")
	l := startNetLaptop(t)
	a := sharingApp(t, l.m, testhome.Dir(t))
	written := 0
	authReachTest = func(a *app, id machines.ID, _ remote.AuthBlock, done func([]string, string, error)) {
		if a.machines.Get(id).Conn == nil {
			done(nil, "", errNoAsking)
			return
		}
		written++
		go func() { a.toLoop(func() { done([]string{"authorized_keys"}, "", nil) }) }()
	}
	t.Cleanup(func() { authReachTest = nil })
	s := sshtest.New(t)
	host, port := s.Host()
	must(t, a.book.Put(remote.Host{Name: "picard", Address: host, Port: port, User: "tester"}, ""))
	h, _ := a.book.Lookup("picard")
	a.st.Saved = a.book.Hosts()
	t.Cleanup(a.hangUp)
	a.handle(ShareMachine{Machine: machines.ID(h.ID)})
	row := func() NetKeysMachine {
		if k := a.netKeysState().Machines; len(k) == 1 {
			return k[0]
		}
		return NetKeysMachine{}
	}
	waitFor(t, a, "the row to ask for a sign-in", func() bool { return row().State == "asks" && a.netsh.writing == 0 })
	if says := row().Says; !strings.Contains(says, "Sign in once") || strings.Contains(says, "asking") {
		t.Errorf("the row says %q", says)
	}

	a.handle(NetworkKeysSignIn{Machine: row().ID})
	waitFor(t, a, "the keys written", func() bool {
		for _, q := range a.st.Asks {
			ans := AskAnswered{ID: q.ID, Yes: true}
			if len(q.Prompts) > 0 {
				ans.Answers = []string{sshtest.Password}
			}
			a.handle(ans)
		}
		return row().State == "written"
	})
	if written != 1 {
		t.Errorf("the keys were written %d times", written)
	}
	waitFor(t, a, "the connection closed again", func() bool { return a.machines.Get(row().ID).Conn == nil })
}

// Writing the keys by itself, kakel connects without a word: the machine's
// card never says it connects, nothing asks, and no tunnel of its own opens.
func TestKeysAreWrittenOnAQuietConnection(t *testing.T) {
	quickAuth(t)
	t.Setenv("SSH_AUTH_SOCK", "")
	a := sharingApp(t, startNetLaptop(t).m, testhome.Dir(t))
	t.Cleanup(a.hangUp)
	s := sshtest.New(t)
	// The server's files are this computer's own: none is ever reached.
	s.RefuseSFTP()
	host, port := s.Host()
	must(t, a.book.Put(remote.Host{Name: "picard", Address: host, Port: port, User: "tester"}, ""))
	h, _ := a.book.Lookup("picard")
	id := machines.ID(h.ID)
	a.st.Saved = a.book.Hosts()
	nothingToAsk(t, a, id)

	var failed error
	over := false
	authReach(a, id, remote.AuthBlock{}, func(_ []string, _ string, err error) { failed, over = err, true })
	waitFor(t, a, "the write over", func() bool {
		if m := a.machines.Get(id); m.Dialing != nil || m.Conn != nil {
			t.Fatal("the card shows a connection the user didn't ask for")
		}
		if len(a.st.Asks) != 0 {
			t.Fatalf("it asks: %+v", a.st.Asks)
		}
		return over
	})
	// It got in: what failed is the SFTP after that.
	if failed == nil || strings.Contains(failed.Error(), "can't be reached") || errors.Is(failed, errNoAsking) {
		t.Errorf("the write ended with %v", failed)
	}
}

// A machine that can't be reached is tried less and less often, and one that
// needs the user not at all.
func TestKeysAreTriedLessAndLessOften(t *testing.T) {
	for failed, want := range map[int]time.Duration{1: 5 * time.Minute, 2: 15 * time.Minute, 3: time.Hour, 4: 6 * time.Hour, 50: 6 * time.Hour} {
		if got := (&authWrite{failed: failed}).wait(); got != want {
			t.Errorf("after %d failures it waits %v, want %v", failed, got, want)
		}
	}
	quickAuth(t)
	was := authRetry
	authRetry = 20 * time.Millisecond
	t.Cleanup(func() { authRetry = was })
	tries := map[string]int{}
	l := startNetLaptop(t)
	a := sharingApp(t, l.m, testhome.Dir(t))
	authReachTest = func(a *app, id machines.ID, _ remote.AuthBlock, done func([]string, string, error)) {
		name := a.machines.Name(id)
		tries[name]++
		if name == "asks" {
			done(nil, "", errNoAsking)
			return
		}
		done(nil, "", errors.New("it is off"))
	}
	t.Cleanup(func() { authReachTest = nil })
	asks, off := shareNamed(t, a, "asks"), shareNamed(t, a, "off")
	// The third try comes only from the timer for the longer wait.
	waitFor(t, a, "a third try", func() bool { return tries["off"] >= 3 })
	settled := tries["asks"]
	waitFor(t, a, "a fourth try", func() bool { return tries["off"] >= 4 })
	if tries["asks"] != settled {
		t.Errorf("the one that asks was tried again: %d times, was %d", tries["asks"], settled)
	}
	if w := a.net.keys.machines[machines.ID(asks.ID)]; w == nil || !w.asks {
		t.Errorf("the one that asks: %+v", w)
	}
	if w := a.net.keys.machines[machines.ID(off.ID)]; w == nil || w.failed < 4 {
		t.Errorf("the one that is off: %+v", w)
	}
}

// Sharing another kakel says how it joins instead, with a button for it.
func TestSharingAKakelSaysHowItJoins(t *testing.T) {
	quickAuth(t)
	recordAuth(t)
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
