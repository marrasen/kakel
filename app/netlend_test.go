package app

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/pem"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/agent"

	"github.com/marrasen/kakel/agentsock"
	"github.com/marrasen/kakel/netmember"
	"github.com/marrasen/kakel/network"
	"github.com/marrasen/kakel/serve"
)

// testAgent starts an SSH agent of the test's own, holding a new key,
// and points SSH_AUTH_SOCK at it. It returns the key's signer. On
// Windows, where kakel reaches the agent by its named pipe and not by
// SSH_AUTH_SOCK, the key is a key file in the test's home's .ssh
// instead, which kakel finds and signs with as well.
func testAgent(t *testing.T) ssh.Signer {
	t.Helper()
	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	s, _ := ssh.NewSignerFromKey(priv)
	if runtime.GOOS == "windows" {
		home, err := os.UserHomeDir()
		if err != nil {
			t.Fatal(err)
		}
		block, err := ssh.MarshalPrivateKey(priv, "desk@home")
		if err != nil {
			t.Fatal(err)
		}
		dir := filepath.Join(home, ".ssh")
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		writeFile(t, filepath.Join(dir, "id_lend"), pemOf(block))
		writeFile(t, filepath.Join(dir, "id_lend.pub"), ssh.MarshalAuthorizedKey(s.PublicKey()))
		return s
	}
	kr := agent.NewKeyring()
	if err := kr.Add(agent.AddedKey{PrivateKey: priv, Comment: "desk@home"}); err != nil {
		t.Fatal(err)
	}
	dir, err := shortTemp(t)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "a.sock")
	ln, err := net.Listen("unix", path)
	if err != nil {
		t.Skipf("no Unix socket here: %v", err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func() { _ = agent.ServeAgent(kr, c); _ = c.Close() }()
		}
	}()
	t.Setenv("SSH_AUTH_SOCK", path)
	return s
}

// signInData is what ssh signs to sign in as user with key.
func signInData(user string, key ssh.PublicKey) []byte {
	type req struct {
		Session []byte
		Msg     byte
		User    string
		Service string
		Method  string
		Signed  bool
		Algo    string
		Key     []byte
	}
	session := make([]byte, 32)
	_, _ = rand.Read(session)
	return ssh.Marshal(req{session, 50, user, "ssh-connection", "publickey", true, key.Type(), key.Marshal()})
}

// lendRig is a server kakel and a desktop of one network. The desktop
// shares nothing: lending a key is what lets the server reach it, to
// borrow only.
func lendRig(t *testing.T) (l netLaptop, srv, desk *app) {
	t.Helper()
	l, srv, desk = deskOnServer(t)
	t.Cleanup(desk.netLendUnserve)
	return l, srv, desk
}

// lend has desk lend its agent's key as mode says, and waits for srv to
// see it lent.
func lend(t *testing.T, srv, desk *app, key ssh.Signer, mode string) {
	t.Helper()
	waitAll(t, "the desktop to find its key", func() bool {
		if !desk.net.lend.looking {
			desk.handle(NetworkLookForKeys{})
		}
		return slices.ContainsFunc(desk.net.lend.have, func(k NetLendKey) bool { return k.Fingerprint == ssh.FingerprintSHA256(key.PublicKey()) })
	}, srv, desk)
	line := strings.TrimSpace(string(ssh.MarshalAuthorizedKey(key.PublicKey()))) + " desk@home"
	desk.handle(NetworkLend{Line: line, Mode: mode})
	waitAll(t, "the server to see the key lent", func() bool {
		desk.netKick("")
		srv.netKick("")
		_, ok := srv.lentList()[string(key.PublicKey().Marshal())]
		return ok == (mode != "")
	}, srv, desk)
}

// aProgram is a program on srv, ssh -T git@github.com, talking to its
// agent socket.
func aProgram(srv *app) *netAgent {
	return &netAgent{a: srv, peer: agentsock.Peer{Command: []string{"ssh", "-T", "git@github.com"}}, via: "a test"}
}

// The goal, lent: with no laptop forwarding, ssh on the server finds the
// desktop's key lent, and signing asks on the desktop, naming the server,
// github.com and the user, and rings; allowed, it signs, and the key
// never leaves the desktop. Refused, nothing is signed. Allowed for 10
// minutes, the next sign-in asks nothing.
func TestALentKeySignsOnceTheHolderAllows(t *testing.T) {
	_, srv, desk := lendRig(t)
	key := testAgent(t)
	lend(t, srv, desk, key, lendAsk)
	prog := aProgram(srv)
	keys, err := prog.List()
	if err != nil || !slices.ContainsFunc(keys, func(k *agent.Key) bool {
		return string(k.Blob) == string(key.PublicKey().Marshal()) && strings.Contains(k.Comment, "lent by")
	}) {
		t.Fatalf("the server's agent lists %v, %v: want the desktop's key, lent", keys, err)
	}
	server, _ := device(desk, "server")
	type signed struct {
		sig *ssh.Signature
		err error
	}
	signOnce := func(data []byte) chan signed {
		got := make(chan signed, 1)
		go func() {
			sig, err := prog.Sign(key.PublicKey(), data)
			got <- signed{sig, err}
		}()
		return got
	}
	answerLend := func(yes bool, choice string) {
		t.Helper()
		rang := desk.pingsIn(desk.cur).Asks
		var q Ask
		waitAll(t, "the desktop to ask", func() bool {
			if len(desk.st.Asks) == 0 {
				return false
			}
			q = desk.st.Asks[0]
			return true
		}, srv, desk)
		for _, want := range []string{server.Name, "github.com", "as git", "desk@home"} {
			if !strings.Contains(q.Text, want) {
				t.Fatalf("the question says %q, not naming %q", q.Text, want)
			}
		}
		if desk.pingsIn(desk.cur).Asks <= rang && rang == 0 {
			t.Fatal("the question didn't ring")
		}
		desk.handle(AskAnswered{ID: q.ID, Yes: yes, Answers: []string{choice}})
	}
	wait := func(got chan signed) signed {
		t.Helper()
		var s signed
		waitAll(t, "the sign-in to be answered", func() bool {
			select {
			case s = <-got:
				return true
			default:
				return false
			}
		}, srv, desk)
		return s
	}

	// Refused.
	got := signOnce(signInData("git", key.PublicKey()))
	answerLend(false, "")
	if s := wait(got); s.err == nil {
		t.Fatal("a refused sign-in was signed")
	}

	// Allowed once.
	data := signInData("git", key.PublicKey())
	got = signOnce(data)
	answerLend(true, lendAllow)
	s := wait(got)
	if s.err != nil {
		t.Fatal(s.err)
	}
	if err := key.PublicKey().Verify(data, s.sig); err != nil {
		t.Fatalf("the signature doesn't hold: %v", err)
	}

	// Allowed for 10 minutes: the next asks nothing.
	got = signOnce(signInData("git", key.PublicKey()))
	answerLend(true, lendAllow10)
	if s := wait(got); s.err != nil {
		t.Fatal(s.err)
	}
	got = signOnce(signInData("git", key.PublicKey()))
	if s := wait(got); s.err != nil || len(desk.st.Asks) > 0 {
		t.Fatalf("within 10 minutes: %v, asks %+v", s.err, desk.st.Asks)
	}
}

// A kakel borrowing a key, as a stolen or changed server would, can't
// have the desktop sign anything but an SSH sign-in, nor add, remove or
// lock keys, even over a channel of its own past the server's filters;
// nothing it asks reaches the user. Lent Without asking, a sign-in is
// signed with no question.
func TestALentKeySignsOnlySignIns(t *testing.T) {
	_, srv, desk := lendRig(t)
	key := testAgent(t)
	lend(t, srv, desk, key, lendFree)
	src := srv.lentList()[string(key.PublicKey().Marshal())]
	type result struct {
		errs []error
		sig  *ssh.Signature
		data []byte
	}
	got := make(chan result, 1)
	go func() {
		var r result
		conn, err := src.link.dialLent(t.Context())
		if err != nil {
			r.errs = append(r.errs, err)
			got <- r
			return
		}
		defer conn.Close()
		ag := agent.NewClient(conn)
		challenge := append([]byte("gridterm-secrets-v1\x00"), make([]byte, 32)...)
		_, priv, _ := ed25519.GenerateKey(rand.Reader)
		for _, do := range []func() error{
			func() error { _, err := ag.Sign(key.PublicKey(), challenge); return err },
			func() error { return ag.Add(agent.AddedKey{PrivateKey: priv}) },
			func() error { return ag.Remove(key.PublicKey()) },
			func() error { return ag.RemoveAll() },
			func() error { return ag.Lock([]byte("x")) },
			func() error { return ag.Unlock([]byte("x")) },
		} {
			r.errs = append(r.errs, do())
		}
		r.data = signInData("git", key.PublicKey())
		r.sig, err = ag.Sign(key.PublicKey(), r.data)
		r.errs = append(r.errs, err)
		got <- r
	}()
	var r result
	waitAll(t, "the raw channel's requests", func() bool {
		select {
		case r = <-got:
			return true
		default:
			return false
		}
	}, srv, desk)
	if len(r.errs) != 7 {
		t.Fatalf("the channel: %v", r.errs)
	}
	for i, err := range r.errs[:6] {
		if err == nil {
			t.Errorf("request %d was done", i)
		}
	}
	if r.errs[6] != nil {
		t.Fatalf("a sign-in lent without asking: %v", r.errs[6])
	}
	if err := key.PublicKey().Verify(r.data, r.sig); err != nil {
		t.Fatal(err)
	}
	if len(desk.st.Asks) > 0 {
		t.Fatalf("the desktop asked %+v", desk.st.Asks)
	}
}

// A kakel removed from the network borrows no more: once the desktop
// knows, it refuses it itself, and the server's sign-in fails.
func TestARemovedKakelBorrowsNoMore(t *testing.T) {
	l, srv, desk := lendRig(t)
	key := testAgent(t)
	lend(t, srv, desk, key, lendFree)
	srvKey, _ := ssh.NewPublicKey(srv.net.m.Keys.Device.Public())
	if _, ok := desk.lendLetsIn(srvKey); !ok {
		t.Fatal("the desktop doesn't lend to the server")
	}
	if _, err := l.m.Remove(t.Context(), netmember.RemoveRequest{Device: srv.net.info.Device, Admin: l.admin}); err != nil {
		t.Fatal(err)
	}
	waitAll(t, "the desktop to take the server off", func() bool {
		_, still := desk.net.roster.Device(srv.net.info.Device)
		return !still
	}, desk)
	// The desktop itself refuses it, whatever the relay does.
	if _, ok := desk.lendLetsIn(srvKey); ok {
		t.Fatal("the desktop still lends to the removed server")
	}
	got := make(chan error, 1)
	go func() {
		_, err := aProgram(srv).Sign(key.PublicKey(), signInData("git", key.PublicKey()))
		got <- err
	}()
	var signErr error
	waitAll(t, "the removed server's sign-in to be answered", func() bool {
		select {
		case signErr = <-got:
			return true
		default:
			return false
		}
	}, srv, desk)
	if signErr == nil {
		t.Fatal("a removed kakel borrowed the desktop's key")
	}
}

// A carried key signs on the server with nothing else on, sealed in a
// vault its own device key opens: the vault on disk holds no key in the
// clear, and only SSH sign-ins are signed. Unticked, it is taken out.
func TestACarriedKeySignsWithEverythingElseOff(t *testing.T) {
	_, srv, desk := deskOnServer(t)
	file := filepath.Join(t.TempDir(), "id_carried")
	_, priv, _ := ed25519.GenerateKey(rand.Reader)
	block, err := ssh.MarshalPrivateKey(priv, "me@laptop")
	if err != nil {
		t.Fatal(err)
	}
	writeFile(t, file, pemOf(block))
	s, _ := ssh.NewSignerFromKey(priv)
	pub := s.PublicKey()
	print := ssh.FingerprintSHA256(pub)
	server, _ := device(desk, "server")
	desk.handle(NetworkCarry{Device: server.ID, File: file, Fingerprint: print, On: true})
	waitAll(t, "the key carried and listed", func() bool {
		_, ok := srv.carriedKey(pub)
		return ok && slices.ContainsFunc(desk.net.keys.auth.Carried[server.ID], func(c carriedRec) bool { return c.Print == print })
	}, srv, desk)
	if len(desk.st.Notices) > 0 && desk.st.Notices[len(desk.st.Notices)-1].Kind == NoticeFailed {
		t.Fatalf("carrying said %+v", desk.st.Notices)
	}
	sealed := readFile(t, filepath.Join(srv.net.m.Dir, carriedName))
	if strings.Contains(sealed, "PRIVATE KEY") || strings.Contains(sealed, string(priv.Seed())) {
		t.Fatal("the vault of carried keys holds the key in the clear")
	}
	prog := aProgram(srv)
	data := signInData("git", pub)
	sig, err := prog.Sign(pub, data)
	if err != nil {
		t.Fatal(err)
	}
	if err := pub.Verify(data, sig); err != nil {
		t.Fatal(err)
	}
	challenge := append([]byte("gridterm-secrets-v1\x00"), make([]byte, 32)...)
	if _, err := prog.Sign(pub, challenge); err == nil {
		t.Fatal("the carried key signed the vault's challenge")
	}
	if _, err := srv.carriedSign(pub, challenge, 0); err == nil {
		t.Fatal("the carried key signed the vault's challenge, asked directly")
	}

	desk.handle(NetworkCarry{Device: server.ID, File: file, Fingerprint: print, On: false})
	waitAll(t, "the key taken out", func() bool {
		_, ok := srv.carriedKey(pub)
		return !ok && len(desk.net.keys.auth.Carried[server.ID]) == 0
	}, srv, desk)
	if _, err := prog.Sign(pub, signInData("git", pub)); err == nil {
		t.Fatal("a key taken out still signs")
	}
}

// Only a laptop or desktop carries keys: a server kakel carrying one to
// the desktop is refused.
func TestAServerCarriesNoKey(t *testing.T) {
	_, srv, desk := lendRig(t)
	var deskDev NetDevice
	for _, d := range srv.st.Network.Devices {
		if d.ID == desk.net.info.Device {
			deskDev = d
		}
	}
	// The desktop lends a key, so it lets the server in, to borrow only.
	key := testAgent(t)
	lend(t, srv, desk, key, lendFree)
	sign, through, err := srv.netReach(deskDev.ID)
	if err != nil {
		t.Fatal(err)
	}
	_, priv, _ := ed25519.GenerateKey(rand.Reader)
	block, _ := ssh.MarshalPrivateKey(priv, "")
	s, _ := ssh.NewSignerFromKey(priv)
	got := make(chan error, 1)
	go func() {
		got <- carryOver(t.Context(), sign, through, deskDev.Name, func(win *serve.Window) error {
			return win.CarryKey(serve.CarryPut, pemOf(block), ssh.FingerprintSHA256(s.PublicKey()), "")
		})
	}()
	var carryErr error
	waitAll(t, "the carry to be answered", func() bool {
		select {
		case carryErr = <-got:
			return true
		default:
			return false
		}
	}, srv, desk)
	// A borrower is refused at the door of every request; a server let
	// in some other way would be refused by the carry itself.
	if carryErr == nil || !strings.Contains(carryErr.Error(), "only to borrow") && !strings.Contains(carryErr.Error(), "laptop or desktop") {
		t.Fatalf("a server carried a key to the desktop: %v", carryErr)
	}
	if len(desk.carriedList()) > 0 {
		t.Fatal("the desktop keeps a key a server carried")
	}
}

// A kakel removed takes its carried keys off the list, and the user is
// told to replace them; the remove question says so first.
func TestARemovedKakelsCarriedKeysAreToBeReplaced(t *testing.T) {
	_, srv, desk := deskOnServer(t)
	server, _ := device(desk, "server")
	rec := carriedRec{Print: "SHA256:abc", Type: "ssh-ed25519", Comment: "me@laptop"}
	body := desk.net.keys.auth
	body.Carried = map[string][]carriedRec{server.ID: {rec}}
	desk.netWriteAuthRecord("list a key", body)
	words := removeWords(server.Name, network.RoleServer, body.Carried[server.ID])
	if !strings.Contains(words, "me@laptop (SHA256:abc)") || !strings.Contains(words, "Replace the key") {
		t.Fatalf("the remove question says %q", words)
	}
	desk.netCarriedGone(server.ID, server.Name)
	if len(desk.net.keys.auth.Carried) != 0 {
		t.Fatalf("still listed: %+v", desk.net.keys.auth.Carried)
	}
	n := desk.st.Notices[len(desk.st.Notices)-1]
	if !strings.Contains(n.Title, "Replace") || !strings.Contains(n.Body, "me@laptop (SHA256:abc)") || !strings.Contains(n.Body, "replace it") {
		t.Fatalf("the notice says %+v", n)
	}
	_ = srv
}

// shortTemp is a folder short enough to hold a socket, gone with the
// test.
func shortTemp(t *testing.T) (string, error) {
	dir, err := os.MkdirTemp("", "kl")
	if err == nil {
		t.Cleanup(func() { _ = os.RemoveAll(dir) })
	}
	return dir, err
}

func writeFile(t *testing.T, path string, b []byte) {
	t.Helper()
	if err := os.WriteFile(path, b, 0o600); err != nil {
		t.Fatal(err)
	}
}

func readFile(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func pemOf(b *pem.Block) []byte { return pem.EncodeToMemory(b) }
