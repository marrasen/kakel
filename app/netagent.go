package app

import (
	"bufio"
	"bytes"
	"io"
	"log"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/agent"
	"golang.org/x/crypto/ssh/knownhosts"

	"github.com/marrasen/kakel/agentsock"
	"github.com/marrasen/kakel/serve"
)

// The agent a program on this kakel reaches through its agent socket
// (#356, #357): the keys of the kakel forwarding its agent now, the keys
// carried into this kakel's vault, and the keys the others lend, in that
// order. agentsock filters in front of it, so only SSH sign-ins reach
// it, and it checks again before a carried or lent key signs.

// netAgent is the agent one program on this kakel talks to, for one
// connection to the socket.
type netAgent struct {
	a    *app
	srv  *serve.Server
	peer agentsock.Peer
	// from is the device key of the kakel the program's shell was opened
	// from, nil for none known: its forwarded agent is tried first.
	from ssh.PublicKey
	// via names the socket, for the log.
	via string

	mu sync.Mutex
	// fwd is the forwarded agent, reached at the first request and kept
	// for the connection, nil when no kakel forwards one; fwdName names
	// the kakel it comes from.
	tried   bool
	fwd     agent.ExtendedAgent
	fwdConn io.Closer
	fwdName string
	// bind is OpenSSH's session-bind, as the program sent it, for a lent
	// key's kakel to check.
	bind []byte
}

// netAgentOpener is the agent socket's opener: a netAgent for each
// program, over a pipe.
func (a *app) netAgentOpener(srv *serve.Server, from ssh.PublicKey, via string) agentsock.OpenerFor {
	return func(peer agentsock.Peer) (io.ReadWriteCloser, error) {
		here, there := net.Pipe()
		n := &netAgent{a: a, srv: srv, peer: peer, from: from, via: via}
		go func() {
			defer func() {
				_ = there.Close()
				n.close()
			}()
			_ = agent.ServeAgent(n, there)
		}()
		return here, nil
	}
}

// forwarded is the agent of the kakel forwarding one now, nil for none.
func (n *netAgent) forwarded() agent.ExtendedAgent {
	n.mu.Lock()
	defer n.mu.Unlock()
	if n.tried {
		return n.fwd
	}
	n.tried = true
	if n.srv == nil {
		return nil
	}
	ch, c, err := n.srv.OpenAgentFrom(n.from)
	if err != nil {
		return nil
	}
	n.fwdConn, n.fwd, n.fwdName = ch, agent.NewClient(ch), c.Name
	log.Printf("network: %s uses the SSH agent of %s", n.via, c.Name)
	return n.fwd
}

func (n *netAgent) close() {
	n.mu.Lock()
	defer n.mu.Unlock()
	if n.fwdConn != nil {
		_ = n.fwdConn.Close()
	}
}

// List lists the forwarded agent's keys, then the carried keys, then the
// lent ones, each key once.
func (n *netAgent) List() ([]*agent.Key, error) {
	var out []*agent.Key
	seen := map[string]bool{}
	if fwd := n.forwarded(); fwd != nil {
		if keys, err := fwd.List(); err == nil {
			for _, k := range keys {
				seen[string(k.Blob)] = true
				out = append(out, k)
			}
		}
	}
	for _, c := range n.a.carriedList() {
		if b := string(c.pub.Marshal()); !seen[b] {
			seen[b] = true
			out = append(out, &agent.Key{Format: c.pub.Type(), Blob: c.pub.Marshal(), Comment: c.comment + " (carried here)"})
		}
	}
	for b, srcs := range n.a.lentList() {
		if !seen[b] && len(srcs) > 0 {
			seen[b] = true
			names := make([]string, len(srcs))
			for i, l := range srcs {
				names[i] = l.name
			}
			l := srcs[0]
			out = append(out, &agent.Key{Format: l.pub.Type(), Blob: []byte(b), Comment: l.comment + " (lent by " + strings.Join(names, ", ") + ")"})
		}
	}
	return out, nil
}

// Sign is SignWithFlags with none.
func (n *netAgent) Sign(key ssh.PublicKey, data []byte) (*ssh.Signature, error) {
	return n.SignWithFlags(key, data, 0)
}

// SignWithFlags signs an SSH sign-in with the key, wherever it is.
func (n *netAgent) SignWithFlags(key ssh.PublicKey, data []byte, flags agent.SignatureFlags) (*ssh.Signature, error) {
	if !agentsock.SignIn(data) {
		log.Printf("network: refused a request to sign %d bytes with %s that are not an SSH sign-in, asked by a program at %s", len(data), ssh.FingerprintSHA256(key), n.via)
		return nil, agentsock.ErrRefused
	}
	want := key.Marshal()
	if fwd := n.forwarded(); fwd != nil {
		if keys, err := fwd.List(); err == nil {
			for _, k := range keys {
				if bytes.Equal(k.Blob, want) {
					return fwd.SignWithFlags(key, data, flags)
				}
			}
		}
	}
	host := n.host()
	user := agentsock.SignInUser(data)
	print := ssh.FingerprintSHA256(key)
	if _, ok := n.a.carriedKey(key); ok {
		sig, err := n.a.carriedSign(key, data, flags)
		if err != nil {
			log.Printf("network: couldn't sign in to %s as %s with the carried key %s: %v", host, user, print, err)
			return nil, err
		}
		log.Printf("network: a program at %s signed in to %s as %s with the key %s carried here", n.via, host, user, print)
		return sig, nil
	}
	if srcs, ok := n.a.lentList()[string(want)]; ok && len(srcs) > 0 {
		n.mu.Lock()
		bind := n.bind
		n.mu.Unlock()
		log.Printf("network: asking the kakels lending %s to sign in to %s as %s, for a program at %s", print, host, user, n.via)
		sig, err := n.a.borrowSign(srcs, data, flags, host, bind)
		if err != nil {
			log.Printf("network: no kakel lending %s signed in to %s as %s: %v", print, host, user, err)
			return nil, err
		}
		return sig, nil
	}
	return nil, agentsock.ErrRefused
}

// host is where the program signs in to, in words: the machine its ssh
// command line names, the name known_hosts gives the host key session-
// bind named, or "" for none known.
func (n *netAgent) host() string {
	if h := agentsock.Destination(n.peer.Command); h != "" {
		return h
	}
	n.mu.Lock()
	bind := n.bind
	n.mu.Unlock()
	if bind == nil {
		return ""
	}
	b, err := agentsock.ReadSessionBind(bind)
	if err != nil {
		return ""
	}
	return knownHostOf(b.HostKey)
}

// knownHostOf is the first name ~/.ssh/known_hosts gives key, "" when it
// names it only hashed, or not at all.
func knownHostOf(key ssh.PublicKey) string {
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	f, err := os.Open(filepath.Join(home, ".ssh", "known_hosts"))
	if err != nil {
		return ""
	}
	defer func() { _ = f.Close() }()
	want := key.Marshal()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		_, hosts, pk, _, _, err := ssh.ParseKnownHosts(sc.Bytes())
		if err != nil || !bytes.Equal(pk.Marshal(), want) {
			continue
		}
		for _, h := range hosts {
			if !strings.HasPrefix(h, "|") {
				return strings.Trim(strings.SplitN(knownhosts.Normalize(h), "]:", 2)[0], "[")
			}
		}
	}
	return ""
}

// Add refuses: keys are added on the kakel the agent comes from.
func (n *netAgent) Add(agent.AddedKey) error { return agentsock.ErrRefused }

// Remove refuses.
func (n *netAgent) Remove(ssh.PublicKey) error { return agentsock.ErrRefused }

// RemoveAll refuses.
func (n *netAgent) RemoveAll() error { return agentsock.ErrRefused }

// Lock refuses.
func (n *netAgent) Lock([]byte) error { return agentsock.ErrRefused }

// Unlock refuses.
func (n *netAgent) Unlock([]byte) error { return agentsock.ErrRefused }

// Signers is never served.
func (n *netAgent) Signers() ([]ssh.Signer, error) { return nil, agentsock.ErrRefused }

// Extension keeps session-bind for a lent key's kakel, and passes it on
// to the forwarded agent, so its own limits on where a key may be used
// still hold. It knows no other.
func (n *netAgent) Extension(kind string, contents []byte) ([]byte, error) {
	if kind != sessionBind {
		return nil, agent.ErrExtensionUnsupported
	}
	n.mu.Lock()
	n.bind = bytes.Clone(contents)
	n.mu.Unlock()
	if fwd := n.forwarded(); fwd != nil {
		return fwd.Extension(kind, contents)
	}
	return nil, nil
}
