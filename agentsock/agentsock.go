// Package agentsock is the SSH agent socket a kakel gives the shells it
// holds (#356, layer 3 of review/network-plan.md): one stable path, so
// a shell outlives the connection that brought the agent, which reaches
// the agent of whichever of the user's kakels forwards it now.
//
// kakel is the forwarder, so it filters. The socket lists the keys the
// forwarded agent holds, and signs only data shaped like an SSH
// sign-in. Anything else, the secrets vault's challenge among it, is
// refused, so a program on this kakel can't use the user's agent to
// open their vault. Adding, removing and locking keys are refused too:
// those belong to the kakel the agent comes from.
//
// With no kakel forwarding, the socket answers as an agent with no
// keys, so ssh says so in its own words and goes on to its other ways
// of signing in.
package agentsock

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"strings"
	"sync"
	"time"

	"golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/agent"
)

// Opener opens the forwarded agent, or says why there is none.
type Opener func() (io.ReadWriteCloser, error)

// Peer is the program at the other end of an agent connection, as the
// system tells it: its process ID and command line. Both are zero where
// the system doesn't tell (see peerOf).
type Peer struct {
	PID     int
	Command []string
}

// OpenerFor opens the agent for the program peer.
type OpenerFor func(peer Peer) (io.ReadWriteCloser, error)

// Server serves the agent on a listener.
type Server struct {
	ln   net.Listener
	open OpenerFor
	// Refused, when set, hears what was refused and why, for the Window
	// Log. It is called from the goroutine serving that connection.
	refused func(what string)

	mu    sync.Mutex
	conns map[net.Conn]struct{}
	// closing is closed by Close, done by the accept loop as it ends.
	closing   chan struct{}
	closeOnce sync.Once
	done      chan struct{}
}

// Serve answers agent requests on ln with the agent open opens, until
// Close. refused hears each request refused.
func Serve(ln net.Listener, open Opener, refused func(what string)) *Server {
	return ServeFor(ln, func(Peer) (io.ReadWriteCloser, error) { return open() }, refused)
}

// ServeFor is Serve, with an agent opened for each program that
// connects, knowing which program it is: a kakel uses it to name the
// machine a program signs in to when it asks another kakel to sign.
func ServeFor(ln net.Listener, open OpenerFor, refused func(what string)) *Server {
	s := &Server{ln: ln, open: open, refused: refused, conns: map[net.Conn]struct{}{}, closing: make(chan struct{}), done: make(chan struct{})}
	go s.accept()
	return s
}

// Addr is where the socket listens, as SSH_AUTH_SOCK names it.
func (s *Server) Addr() string { return s.ln.Addr().String() }

// Close stops listening and ends every connection.
func (s *Server) Close() error {
	s.closeOnce.Do(func() { close(s.closing) })
	err := s.ln.Close()
	s.mu.Lock()
	for c := range s.conns {
		_ = c.Close()
	}
	s.mu.Unlock()
	<-s.done
	return err
}

// accept takes programs' connections until the socket closes. An Accept
// that fails is tried again, for as long as the socket is open, after a
// wait that doubles up to a second, as net/http's server does. Only the
// first failure in a row is logged, and each one that fails otherwise
// after it, so a socket failing on and on doesn't fill the log.
func (s *Server) accept() {
	defer close(s.done)
	wait, said := 5*time.Millisecond, ""
	for {
		c, err := s.ln.Accept()
		if errors.Is(err, net.ErrClosed) {
			return
		}
		if err != nil {
			if msg := err.Error(); msg != said {
				said = msg
				log.Printf("agentsock: take a program's connection at %s: %v; trying again until it works", s.Addr(), err)
			}
			select {
			case <-time.After(wait):
			case <-s.closing:
				return
			}
			wait = min(2*wait, time.Second)
			continue
		}
		if said != "" {
			log.Printf("agentsock: the agent socket %s takes connections again", s.Addr())
		}
		wait, said = 5*time.Millisecond, ""
		s.mu.Lock()
		s.conns[c] = struct{}{}
		s.mu.Unlock()
		go func() {
			defer func() {
				s.mu.Lock()
				delete(s.conns, c)
				s.mu.Unlock()
				_ = c.Close()
			}()
			peer := peerOf(c)
			_ = ServeConn(c, func() (io.ReadWriteCloser, error) { return s.open(peer) }, s.refused)
		}()
	}
}

// ServeConn answers agent requests read from c, until c ends, with the
// agent open opens, filtered as the socket filters: only SSH sign-ins
// are signed, and adding, removing and locking keys are refused, each
// told to refused. The kakel an agent comes from serves each channel
// back to it this way too, so a kakel at the far end that is not what
// it should be still can't have the agent sign anything else.
func ServeConn(c io.ReadWriter, open Opener, refused func(what string)) error {
	f := &filtered{open: open, refused: refused}
	defer f.close()
	return agent.ServeAgent(f, c)
}

// ErrRefused is what a request the filter turns away fails with.
var ErrRefused = errors.New("refused by kakel: a forwarded agent signs only SSH sign-ins")

// filtered is the agent one program on this kakel talks to: the
// forwarded one, reached at its first request and kept for the rest of
// that program's connection, as OpenSSH binds a session to one agent
// connection.
type filtered struct {
	open    Opener
	refused func(string)

	once     sync.Once
	upstream agent.ExtendedAgent
	conn     io.Closer
}

// far is the forwarded agent, nil when no kakel forwards one.
func (f *filtered) far() agent.ExtendedAgent {
	f.once.Do(func() {
		if f.open == nil {
			return
		}
		c, err := f.open()
		if err != nil {
			return
		}
		f.conn, f.upstream = c, agent.NewClient(c)
	})
	return f.upstream
}

func (f *filtered) close() {
	if f.conn != nil {
		_ = f.conn.Close()
	}
}

func (f *filtered) refuse(what string) error {
	if f.refused != nil {
		f.refused(what)
	}
	return ErrRefused
}

// List lists the forwarded agent's keys, none when there is none.
func (f *filtered) List() ([]*agent.Key, error) {
	a := f.far()
	if a == nil {
		return nil, nil
	}
	return a.List()
}

// Sign signs data shaped like an SSH sign-in, and refuses anything else.
func (f *filtered) Sign(key ssh.PublicKey, data []byte) (*ssh.Signature, error) {
	return f.SignWithFlags(key, data, 0)
}

// SignWithFlags is Sign with the agent's flags, which pick the RSA hash.
func (f *filtered) SignWithFlags(key ssh.PublicKey, data []byte, flags agent.SignatureFlags) (*ssh.Signature, error) {
	if !SignIn(data) {
		return nil, f.refuse(fmt.Sprintf("a request to sign %d bytes with %s that are not an SSH sign-in", len(data), ssh.FingerprintSHA256(key)))
	}
	a := f.far()
	if a == nil {
		return nil, errors.New("no kakel forwards its SSH agent here now")
	}
	return a.SignWithFlags(key, data, flags)
}

// Add refuses: keys are added on the kakel the agent comes from.
func (f *filtered) Add(agent.AddedKey) error { return f.refuse("a request to add a key") }

// Remove refuses.
func (f *filtered) Remove(ssh.PublicKey) error { return f.refuse("a request to remove a key") }

// RemoveAll refuses.
func (f *filtered) RemoveAll() error { return f.refuse("a request to remove every key") }

// Lock refuses.
func (f *filtered) Lock([]byte) error { return f.refuse("a request to lock the agent") }

// Unlock refuses.
func (f *filtered) Unlock([]byte) error { return f.refuse("a request to unlock the agent") }

// Signers is not served over the socket.
func (f *filtered) Signers() ([]ssh.Signer, error) { return nil, ErrRefused }

// sessionBind is OpenSSH's extension binding an agent connection to the
// server it signs in to, passed on so the far agent's own limits on
// where a key may be used still hold.
const sessionBind = "session-bind@openssh.com"

// Extension passes session-bind on, and knows no other.
func (f *filtered) Extension(kind string, contents []byte) ([]byte, error) {
	if kind != sessionBind {
		return nil, agent.ErrExtensionUnsupported
	}
	a := f.far()
	if a == nil {
		return nil, agent.ErrExtensionUnsupported
	}
	return a.Extension(kind, contents)
}

// The sign-in methods whose data a forwarded agent signs.
const (
	methodPublicKey = "publickey"
	methodHostBound = "publickey-hostbound-v00@openssh.com"
	msgUserAuth     = 50
)

// SignIn reports whether data is what an SSH client signs to sign in
// with a key (RFC 4252, section 7, and OpenSSH's host-bound form): the
// session identifier, a user authentication request for publickey with
// its signature to follow, the algorithm and the key, and nothing else.
func SignIn(data []byte) bool {
	r := bytes.NewReader(data)
	session, ok := str(r)
	// A session identifier is a hash: SHA-1 to SHA-512.
	if !ok || len(session) < 20 || len(session) > 64 {
		return false
	}
	if b, err := r.ReadByte(); err != nil || b != msgUserAuth {
		return false
	}
	if _, ok := str(r); !ok { // user
		return false
	}
	if service, ok := str(r); !ok || string(service) != "ssh-connection" {
		return false
	}
	method, ok := str(r)
	if !ok || string(method) != methodPublicKey && string(method) != methodHostBound {
		return false
	}
	if b, err := r.ReadByte(); err != nil || b != 1 {
		return false
	}
	if algo, ok := str(r); !ok || len(algo) == 0 {
		return false
	}
	blob, ok := str(r)
	if !ok {
		return false
	}
	if _, err := ssh.ParsePublicKey(blob); err != nil {
		return false
	}
	if string(method) == methodHostBound {
		host, ok := str(r)
		if !ok {
			return false
		}
		if _, err := ssh.ParsePublicKey(host); err != nil {
			return false
		}
	}
	return r.Len() == 0
}

// str reads an SSH string: a 32-bit length and that many bytes.
func str(r *bytes.Reader) ([]byte, bool) {
	var n [4]byte
	if _, err := io.ReadFull(r, n[:]); err != nil {
		return nil, false
	}
	size := int(n[0])<<24 | int(n[1])<<16 | int(n[2])<<8 | int(n[3])
	if size < 0 || size > r.Len() {
		return nil, false
	}
	out := make([]byte, size)
	if _, err := io.ReadFull(r, out); err != nil {
		return nil, false
	}
	return out, true
}

// PathFrom is where the socket for shells opened from the kakel device
// listens, beside Path's: it reaches that kakel's agent first, while it
// forwards one, and otherwise the agent Path reaches.
func PathFrom(private, device string) string {
	sum := sha256.Sum256([]byte(device))
	return tagged(Path(private), hex.EncodeToString(sum[:6]))
}

// SignInUser is the user name SSH sign-in data asks to sign in as, ""
// when data isn't a sign-in (see SignIn).
func SignInUser(data []byte) string {
	if !SignIn(data) {
		return ""
	}
	r := bytes.NewReader(data)
	_, _ = str(r)
	_, _ = r.ReadByte()
	user, _ := str(r)
	return string(user)
}

// SignInSession is the session identifier SSH sign-in data is bound to,
// nil when data isn't a sign-in.
func SignInSession(data []byte) []byte {
	if !SignIn(data) {
		return nil
	}
	session, _ := str(bytes.NewReader(data))
	return session
}

// SessionBind is what OpenSSH's session-bind@openssh.com extension says:
// the host key of the server a connection signs in to, and the session
// it is bound to, proved by the host key's signature over it.
type SessionBind struct {
	HostKey    ssh.PublicKey
	Session    []byte
	Forwarding bool
}

// ReadSessionBind reads and checks a session-bind@openssh.com
// extension's contents: the host key's signature over the session
// identifier must hold, or it is an error.
func ReadSessionBind(contents []byte) (SessionBind, error) {
	r := bytes.NewReader(contents)
	blob, ok := str(r)
	if !ok {
		return SessionBind{}, errors.New("agentsock: session-bind has no host key")
	}
	key, err := ssh.ParsePublicKey(blob)
	if err != nil {
		return SessionBind{}, fmt.Errorf("agentsock: session-bind's host key: %w", err)
	}
	session, ok := str(r)
	if !ok || len(session) < 20 || len(session) > 64 {
		return SessionBind{}, errors.New("agentsock: session-bind has no session")
	}
	sigBlob, ok := str(r)
	if !ok {
		return SessionBind{}, errors.New("agentsock: session-bind has no signature")
	}
	var sig ssh.Signature
	if err := ssh.Unmarshal(sigBlob, &sig); err != nil {
		return SessionBind{}, fmt.Errorf("agentsock: session-bind's signature: %w", err)
	}
	if err := key.Verify(session, &sig); err != nil {
		return SessionBind{}, fmt.Errorf("agentsock: session-bind's signature doesn't hold: %w", err)
	}
	fwd, err := r.ReadByte()
	if err != nil || r.Len() != 0 {
		return SessionBind{}, errors.New("agentsock: session-bind doesn't end where it should")
	}
	return SessionBind{HostKey: key, Session: session, Forwarding: fwd != 0}, nil
}

// sshArgOptions are ssh's options that take an argument (ssh(1)).
const sshArgOptions = "BbcDEeFIiJLlmOoPpQRSWw"

// Destination is the machine an ssh command line signs in to, as it was
// typed: github.com for ssh -T git@github.com, or for git's own ssh -o
// SendEnv=GIT_PROTOCOL git@github.com git-upload-pack 'me/repo'. "" when
// command isn't ssh or names no destination.
func Destination(command []string) string {
	if len(command) == 0 {
		return ""
	}
	base := command[0]
	if i := strings.LastIndexAny(base, `/\`); i >= 0 {
		base = base[i+1:]
	}
	base = strings.TrimSuffix(strings.ToLower(base), ".exe")
	if base != "ssh" {
		return ""
	}
	args := command[1:]
	for i := 0; i < len(args); i++ {
		a := args[i]
		if a == "--" {
			if i+1 < len(args) {
				return hostOf(args[i+1])
			}
			return ""
		}
		if len(a) < 2 || a[0] != '-' {
			return hostOf(a)
		}
		// A cluster of flags, the last of which may take an argument,
		// joined or as the next word.
		for j := 1; j < len(a); j++ {
			if strings.IndexByte(sshArgOptions, a[j]) >= 0 {
				if j == len(a)-1 {
					i++
				}
				break
			}
		}
	}
	return ""
}

// hostOf is the machine a destination names: user@host, host, or
// ssh://user@host:port.
func hostOf(dest string) string {
	if rest, ok := strings.CutPrefix(dest, "ssh://"); ok {
		dest = rest
		if i := strings.IndexByte(dest, '/'); i >= 0 {
			dest = dest[:i]
		}
		if h, _, err := net.SplitHostPort(dest[strings.LastIndexByte(dest, '@')+1:]); err == nil {
			return h
		}
	}
	if i := strings.LastIndexByte(dest, '@'); i >= 0 {
		dest = dest[i+1:]
	}
	if len(dest) > 253 {
		return ""
	}
	return dest
}
