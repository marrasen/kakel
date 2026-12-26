package agentsock

import (
	"crypto/ed25519"
	"crypto/rand"
	"errors"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/agent"

	"github.com/marrasen/kakel/secrets"
)

// laptop is an agent holding one key, as the laptop's is, and an opener
// that reaches it as a forwarded agent would.
func laptop(t *testing.T) (ssh.Signer, Opener) {
	t.Helper()
	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	kr := agent.NewKeyring()
	if err := kr.Add(agent.AddedKey{PrivateKey: priv, Comment: "laptop"}); err != nil {
		t.Fatal(err)
	}
	signer, err := ssh.NewSignerFromKey(priv)
	if err != nil {
		t.Fatal(err)
	}
	return signer, func() (io.ReadWriteCloser, error) {
		a, b := net.Pipe()
		go func() { _ = agent.ServeAgent(kr, b) }()
		return a, nil
	}
}

// socket serves open at a socket of its own, and dials it.
func socket(t *testing.T, open Opener) (agent.ExtendedAgent, *[]string) {
	t.Helper()
	path := Path(t.TempDir())
	if runtime.GOOS == "windows" {
		path += "-" + strings.ReplaceAll(t.Name(), "/", "-")
	}
	ln, err := Listen(path)
	if err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	var refused []string
	s := Serve(ln, open, func(what string) {
		mu.Lock()
		refused = append(refused, what)
		mu.Unlock()
	})
	t.Cleanup(func() { _ = s.Close() })
	c, err := dial(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = c.Close() })
	return agent.NewClient(c), &refused
}

// The forwarded agent's keys are listed, and a real SSH sign-in signs
// through the socket.
func TestASignInSignsThroughTheSocket(t *testing.T) {
	quick(t)
	key, open := laptop(t)
	a, _ := socket(t, open)
	keys, err := a.List()
	if err != nil || len(keys) != 1 || string(keys[0].Blob) != string(key.PublicKey().Marshal()) {
		t.Fatalf("listed %v, %v: want the laptop's key", keys, err)
	}
	// A server that lets that key in, and a client signing with the
	// socket's signers.
	cfg := &ssh.ServerConfig{PublicKeyCallback: func(_ ssh.ConnMetadata, k ssh.PublicKey) (*ssh.Permissions, error) {
		if string(k.Marshal()) == string(key.PublicKey().Marshal()) {
			return nil, nil
		}
		return nil, errors.New("not that key")
	}}
	_, hostPriv, _ := ed25519.GenerateKey(rand.Reader)
	host, _ := ssh.NewSignerFromKey(hostPriv)
	cfg.AddHostKey(host)
	tcp, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tcp.Close() }()
	go func() {
		c2, err := tcp.Accept()
		if err != nil {
			return
		}
		conn, chans, reqs, err := ssh.NewServerConn(c2, cfg)
		if err != nil {
			return
		}
		go ssh.DiscardRequests(reqs)
		go func() {
			for nc := range chans {
				_ = nc.Reject(ssh.Prohibited, "no")
			}
		}()
		_ = conn.Wait()
	}()
	c1, err := net.Dial("tcp", tcp.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	conn, _, _, err := ssh.NewClientConn(c1, "server", &ssh.ClientConfig{
		User: "git", Auth: []ssh.AuthMethod{ssh.PublicKeysCallback(a.Signers)}, HostKeyCallback: ssh.InsecureIgnoreHostKey(),
	})
	if err != nil {
		t.Fatalf("signing in through the socket: %v", err)
	}
	_ = conn.Close()
}

// The secrets vault's challenge is not an SSH sign-in, so a program on
// the server can't open the user's vault with the forwarded agent.
func TestTheVaultsChallengeIsRefused(t *testing.T) {
	quick(t)
	_, open := laptop(t)
	a, refused := socket(t, open)
	signers, err := a.Signers()
	if err != nil || len(signers) != 1 {
		t.Fatalf("signers %v, %v", signers, err)
	}
	_, err = secrets.Create(filepath.Join(t.TempDir(), "secrets"), signers[0], "")
	if err == nil {
		t.Fatal("a vault was made with the forwarded agent")
	}
	if len(*refused) == 0 {
		t.Fatal("the refusal was not told")
	}
	for _, data := range [][]byte{[]byte("anything at all"), make([]byte, 64)} {
		if _, err := a.Sign(signers[0].PublicKey(), data); err == nil {
			t.Fatalf("signed %q", data)
		}
	}
}

// Keys are added, removed and locked on the kakel the agent comes from,
// never through the socket.
func TestTheSocketChangesNothing(t *testing.T) {
	quick(t)
	key, open := laptop(t)
	a, _ := socket(t, open)
	_, priv, _ := ed25519.GenerateKey(rand.Reader)
	if err := a.Add(agent.AddedKey{PrivateKey: priv}); err == nil {
		t.Fatal("a key was added")
	}
	if err := a.Remove(key.PublicKey()); err == nil {
		t.Fatal("a key was removed")
	}
	if err := a.RemoveAll(); err == nil {
		t.Fatal("every key was removed")
	}
	if err := a.Lock([]byte("x")); err == nil {
		t.Fatal("the agent was locked")
	}
	if keys, err := a.List(); err != nil || len(keys) != 1 {
		t.Fatalf("after all that, listed %v, %v", keys, err)
	}
}

// With no kakel forwarding, the socket is an agent with no keys.
func TestWithNoAgentTheSocketHasNoKeys(t *testing.T) {
	quick(t)
	a, _ := socket(t, func() (io.ReadWriteCloser, error) { return nil, errors.New("none") })
	keys, err := a.List()
	if err != nil || len(keys) != 0 {
		t.Fatalf("listed %v, %v: want none", keys, err)
	}
}

// ssh-add, as a shell on the server runs it, lists the forwarded key,
// and says there are none without one.
func TestSSHAddListsTheForwardedKey(t *testing.T) {
	quick(t)
	if runtime.GOOS == "windows" {
		t.Skip("ssh-add on Windows is tried by hand")
	}
	bin, err := exec.LookPath("ssh-add")
	if err != nil {
		t.Skip("no ssh-add here")
	}
	key, open := laptop(t)
	path := Path(t.TempDir())
	ln, err := Listen(path)
	if err != nil {
		t.Fatal(err)
	}
	s := Serve(ln, open, nil)
	t.Cleanup(func() { _ = s.Close() })
	cmd := exec.Command(bin, "-l")
	cmd.Env = append(os.Environ(), "SSH_AUTH_SOCK="+path)
	out, err := cmd.CombinedOutput()
	if err != nil || !strings.Contains(string(out), ssh.FingerprintSHA256(key.PublicKey())) {
		t.Fatalf("ssh-add -l said %q, %v", out, err)
	}
	ln2, err := Listen(Path(t.TempDir()))
	if err != nil {
		t.Fatal(err)
	}
	s2 := Serve(ln2, func() (io.ReadWriteCloser, error) { return nil, errors.New("none") }, nil)
	t.Cleanup(func() { _ = s2.Close() })
	cmd = exec.Command(bin, "-l")
	cmd.Env = append(os.Environ(), "SSH_AUTH_SOCK="+ln2.Addr().String())
	out, _ = cmd.CombinedOutput()
	if !strings.Contains(string(out), "no identities") {
		t.Fatalf("with no agent, ssh-add -l said %q", out)
	}
}

// Only data shaped like a sign-in passes.
func TestOnlyASignInIsSigned(t *testing.T) {
	quick(t)
	_, priv, _ := ed25519.GenerateKey(rand.Reader)
	k, _ := ssh.NewSignerFromKey(priv)
	blob := k.PublicKey().Marshal()
	session := make([]byte, 32)
	signIn := func(method string, extra ...[]byte) []byte {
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
		out := ssh.Marshal(req{session, 50, "git", "ssh-connection", method, true, "ssh-ed25519", blob})
		for _, e := range extra {
			out = append(out, ssh.Marshal(struct{ B []byte }{e})...)
		}
		return out
	}
	cases := []struct {
		name string
		data []byte
		want bool
	}{
		{"publickey", signIn("publickey"), true},
		{"host-bound", signIn("publickey-hostbound-v00@openssh.com", blob), true},
		{"host-bound without its host key", signIn("publickey-hostbound-v00@openssh.com"), false},
		{"another method", signIn("password"), false},
		{"bytes after", append(signIn("publickey"), 0), false},
		{"the vault's challenge", append([]byte("gridterm-secrets-v1\x00"), make([]byte, 32)...), false},
		{"empty", nil, false},
	}
	for _, c := range cases {
		if got := SignIn(c.data); got != c.want {
			t.Errorf("%s: SignIn = %v, want %v", c.name, got, c.want)
		}
	}
}

// Close ends a program's connection that is open and idle, waiting in a
// read, and the socket can be listened on again at once.
func TestCloseEndsAnIdleConnection(t *testing.T) {
	quick(t)
	_, open := laptop(t)
	path := Path(t.TempDir())
	if runtime.GOOS == "windows" {
		path += "-" + strings.ReplaceAll(t.Name(), "/", "-")
	}
	ln, err := Listen(path)
	if err != nil {
		t.Fatal(err)
	}
	s := Serve(ln, open, nil)
	c, err := dial(path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = c.Close() }()
	// One request answered, so the server is reading the next.
	if _, err := agent.NewClient(c).List(); err != nil {
		t.Fatal(err)
	}
	closed := make(chan error, 1)
	go func() { closed <- s.Close() }()
	select {
	case <-closed:
	case <-time.After(10 * time.Second):
		t.Fatal("Close hung with an idle program connected")
	}
	again, err := Listen(path)
	if err != nil {
		t.Fatalf("listening again after Close: %v", err)
	}
	_ = again.Close()
}

// quick fails the run, naming t, when t hasn't ended in 30 s: a test
// here that hangs says so in seconds, with every goroutine's stack,
// rather than at the package's timeout.
func quick(t *testing.T) {
	timer := time.AfterFunc(30*time.Second, func() {
		panic(t.Name() + " hung: not ended after 30 s")
	})
	t.Cleanup(func() { timer.Stop() })
}
