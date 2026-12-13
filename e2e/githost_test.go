package e2e_test

import (
	"crypto/ed25519"
	"crypto/rand"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"

	"golang.org/x/crypto/ssh"
)

// gitHost stands in for github.com in the network test's key steps: an
// SSH server on the loopback that lets in the keys it is given, and
// answers a sign-in as GitHub does to ssh -T, naming the key that
// signed. Nothing ever reaches the real github.com.
type gitHost struct {
	addr    string
	hostKey ssh.PublicKey
	ln      net.Listener

	mu   sync.Mutex
	keys map[string]bool
}

// startGitHost starts the stand-in, letting in the public keys lines,
// as authorized_keys writes them.
func startGitHost(t *testing.T, lines ...string) *gitHost {
	t.Helper()
	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	host, err := ssh.NewSignerFromKey(priv)
	if err != nil {
		t.Fatal(err)
	}
	g := &gitHost{hostKey: host.PublicKey(), keys: map[string]bool{}}
	for _, l := range lines {
		pk, _, _, _, err := ssh.ParseAuthorizedKey([]byte(l))
		if err != nil {
			t.Fatalf("the stand-in for github.com: %v", err)
		}
		g.keys[ssh.FingerprintSHA256(pk)] = true
	}
	cfg := &ssh.ServerConfig{
		PublicKeyCallback: func(_ ssh.ConnMetadata, key ssh.PublicKey) (*ssh.Permissions, error) {
			print := ssh.FingerprintSHA256(key)
			g.mu.Lock()
			ok := g.keys[print]
			g.mu.Unlock()
			if !ok {
				return nil, errors.New("that key is not let in")
			}
			return &ssh.Permissions{Extensions: map[string]string{"print": print}}, nil
		},
	}
	cfg.AddHostKey(host)
	g.ln, err = net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	g.addr = g.ln.Addr().String()
	t.Cleanup(func() { _ = g.ln.Close() })
	go func() {
		for {
			c, err := g.ln.Accept()
			if err != nil {
				return
			}
			go g.serve(c, cfg)
		}
	}()
	return g
}

// letIn lets in only the public keys lines from now on.
func (g *gitHost) letIn(t *testing.T, lines ...string) {
	t.Helper()
	keys := map[string]bool{}
	for _, l := range lines {
		pk, _, _, _, err := ssh.ParseAuthorizedKey([]byte(l))
		if err != nil {
			t.Fatalf("the stand-in for github.com: %v", err)
		}
		keys[ssh.FingerprintSHA256(pk)] = true
	}
	g.mu.Lock()
	g.keys = keys
	g.mu.Unlock()
}

// serve answers one connection: each session, shell or command, is told
// who signed in, and with which key, and ends with status 1, as GitHub
// gives no shell.
func (g *gitHost) serve(c net.Conn, cfg *ssh.ServerConfig) {
	sc, chans, reqs, err := ssh.NewServerConn(c, cfg)
	if err != nil {
		_ = c.Close()
		return
	}
	defer func() { _ = sc.Close() }()
	go ssh.DiscardRequests(reqs)
	for nc := range chans {
		if nc.ChannelType() != "session" {
			_ = nc.Reject(ssh.UnknownChannelType, "only sessions here")
			continue
		}
		ch, creqs, err := nc.Accept()
		if err != nil {
			continue
		}
		go func() {
			defer func() { _ = ch.Close() }()
			for req := range creqs {
				switch req.Type {
				case "shell", "exec":
					_ = req.Reply(true, nil)
					_, _ = fmt.Fprintf(ch.Stderr(), "Hi %s! You signed in with %s, but this stand-in for github.com gives no shell.\r\n",
						sc.User(), sc.Permissions.Extensions["print"])
					_, _ = ch.SendRequest("exit-status", false, ssh.Marshal(struct{ Status uint32 }{1}))
					return
				default:
					_ = req.Reply(false, nil)
				}
			}
		}()
	}
}

// sshConfigFor writes the ssh client's config for the stand-in on the
// computer at home, and returns its path: github.com is the stand-in,
// its host key known, and nothing of the user running the tests is read
// or written. ssh reads ~/.ssh from the password file, not from HOME, so
// the config names every file it would otherwise take from there, and a
// key file that is never there keeps ssh from trying the real home's
// keys: only the agent signs.
func (g *gitHost) sshConfigFor(t *testing.T, home string) string {
	t.Helper()
	known := filepath.Join(home, "github_known_hosts")
	line := "github.com " + strings.TrimSpace(string(ssh.MarshalAuthorizedKey(g.hostKey)))
	if err := os.WriteFile(known, []byte(line+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	h, p, _ := net.SplitHostPort(g.addr)
	port, _ := strconv.Atoi(p)
	conf := filepath.Join(home, "github.conf")
	body := fmt.Sprintf(`Host github.com
  HostName %s
  Port %d
  User git
  HostKeyAlias github.com
  UserKnownHostsFile %s
  GlobalKnownHostsFile /dev/null
  StrictHostKeyChecking yes
  UpdateHostKeys no
  IdentityFile %s
  BatchMode yes
  PasswordAuthentication no
  KbdInteractiveAuthentication no
  ControlMaster no
  ControlPath none
`, h, port, known, filepath.Join(home, "no-such-key"))
	if err := os.WriteFile(conf, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	return conf
}
