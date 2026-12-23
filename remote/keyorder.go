package remote

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"

	"golang.org/x/crypto/ssh"
)

// keyLedger is what became of the keys a connection offered.
//
// A server hangs up on a client that offers it too many keys it refuses:
// MaxAuthTries, 6 in OpenSSH and in x/crypto, and some set it lower. A user
// with more keys than that, from their key files, their agent and their
// secrets together, is let in only if the key the server takes comes before
// it hangs up, so the connection is made again with the keys not offered yet
// (connect). Each key is offered once over all of them.
type keyLedger struct {
	// tried are the keys a server was asked about, by their wire form.
	tried map[string]bool
	// handed are the keys handed to x/crypto on this connection, to offer.
	handed map[string]bool
	// waiting are the keys handed to x/crypto, on any connection, that it
	// has not asked the server about yet.
	waiting map[string]bool
	// signed is the key that signed last: the one the server took.
	signed ssh.PublicKey
}

// sameKey says a and b are one key.
func sameKey(a, b ssh.PublicKey) bool {
	return a != nil && b != nil && bytes.Equal(a.Marshal(), b.Marshal())
}

// offer is signers less those offered already, each wrapped so the ledger
// learns when it is offered and when it signs.
func (a *auth) offer(signers []ssh.Signer) []ssh.Signer {
	a.mu.Lock()
	defer a.mu.Unlock()
	l := &a.keys
	if l.tried == nil {
		l.tried, l.handed, l.waiting = map[string]bool{}, map[string]bool{}, map[string]bool{}
	}
	var out []ssh.Signer
	for _, s := range signers {
		id := string(s.PublicKey().Marshal())
		if l.tried[id] || l.handed[id] {
			continue
		}
		l.handed[id] = true
		l.waiting[id] = true
		out = append(out, ledgered(s, a, id))
	}
	return out
}

// unoffered says whether any of signers would still be offered.
func (a *auth) unoffered(signers []ssh.Signer) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	for _, s := range signers {
		b := s.PublicKey().Marshal()
		if !a.keys.tried[string(b)] && !a.keys.handed[string(b)] {
			return true
		}
	}
	return false
}

// wasTried says whether a server was asked about pk already.
func (a *auth) wasTried(pk ssh.PublicKey) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.keys.tried[string(pk.Marshal())]
}

// asked notes that the server is being asked about key id.
func (a *auth) asked(id string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.keys.tried[id] = true
	delete(a.keys.waiting, id)
}

// signing notes that pk signs, which x/crypto has it do only for a key the
// server said it would take.
func (a *auth) signing(pk ssh.PublicKey) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.keys.signed = pk
}

// triedCount is how many keys a server was asked about, over every
// connection made for this one.
func (a *auth) triedCount() int {
	a.mu.Lock()
	defer a.mu.Unlock()
	return len(a.keys.tried)
}

// keysLeft says whether a key may be left to offer: one handed over and not
// asked about, or a rung of keys not reached.
func (a *auth) keysLeft() bool {
	a.mu.Lock()
	waiting := len(a.keys.waiting) > 0
	a.mu.Unlock()
	if waiting {
		return true
	}
	for _, r := range a.ladder[min(a.at, len(a.ladder)):] {
		if r.method == methodPublicKey && (r.left == nil || r.left()) {
			return true
		}
	}
	return false
}

// agentLeft says whether the agent may hold a key not offered yet: one it
// hasn't been asked about yet may.
func (a *auth) agentLeft() bool {
	a.mu.Lock()
	keys, asked := a.agentKeys, a.agentAsked
	a.mu.Unlock()
	return !asked || a.unoffered(keys)
}

// othersLeft says whether a way in that isn't a key, which the server takes,
// was never reached: a connection the server hung up on as the keys ran out
// never asked for the password.
func (a *auth) othersLeft() bool {
	for _, r := range a.ladder[min(a.at, len(a.ladder)):] {
		if r.method != methodPublicKey && slices.Contains(a.allowed, r.method) {
			return true
		}
	}
	return false
}

// again starts the ladder over, for a connection made again: what was
// offered stays offered, and nothing handed over earlier is in hand.
func (a *auth) again() {
	a.mu.Lock()
	a.keys.handed = map[string]bool{}
	a.keys.signed = nil
	a.mu.Unlock()
	a.at = 0
}

// noteWorked notes, on this computer, the key that let this login in.
func (a *auth) noteWorked() {
	a.mu.Lock()
	pk := a.keys.signed
	a.mu.Unlock()
	if pk != nil {
		a.ring.NoteWorked(a.login, ssh.FingerprintSHA256(pk))
	}
}

// keysRung offers the keys get gives, less those offered already.
func (a *auth) keysRung(what string, saying func(string), get func() []ssh.Signer) rung {
	return rung{method: methodPublicKey, what: what,
		left: func() bool { return a.unoffered(get()) },
		build: func() ssh.AuthMethod {
			return ssh.PublicKeysCallback(func() ([]ssh.Signer, error) {
				signers := a.offer(get())
				saySo(saying, fmt.Sprintf("offering %d keys: %s", len(signers), what))
				a.offered(len(signers))
				return signers, nil
			})
		}}
}

// maxAgain is how many times a connection is made again after a server hung
// up for too many keys refused: with OpenSSH's MaxAuthTries of 6, 18 keys in
// all. No more, as OpenSSH since 9.8 (PerSourcePenalties) shuts out an
// address for a while once four of its connections failed to sign in, 5
// seconds each against 15: three that fail leave the user's own next one in.
const maxAgain = 2

// tooManyTries says err is a server hanging up for too many keys refused.
// OpenSSH says "Too many authentication failures", x/crypto the same in
// lower case.
func tooManyTries(err error) bool {
	return err != nil && strings.Contains(strings.ToLower(err.Error()), "too many authentication failures")
}

// errTooManyTries is a server that hung up for too many keys refused, after
// every key was offered and nothing else was tried: the keys were refused, as
// Refused says.
var errTooManyTries = errors.New("ssh: unable to authenticate: it hung up after refusing every key offered")

// keysLeftError is a server given up on after it hung up for too many keys
// refused as often as kakel connects again, with keys not offered yet. Not a
// refusal: a key never offered may be the one it takes.
func keysLeftError(tried int, err error) error {
	return fmt.Errorf("remote: it hung up after refusing %d keys, and kakel stopped connecting again "+
		"with keys not offered yet. Choose the key for this server under Key file in its settings, "+
		"so it is offered first: %w", tried, err)
}

// ledgered wraps s so a learns when it is offered and when it signs. The
// wrapper signs the ways s does, and no other: an RSA key wrapped as a plain
// Signer would sign with SHA-1 only, which servers refuse.
func ledgered(s ssh.Signer, a *auth, id string) ssh.Signer {
	base := &ledgerSigner{Signer: s, a: a, id: id}
	switch t := s.(type) {
	case ssh.MultiAlgorithmSigner:
		return &ledgerMulti{ledgerAlgo{base, t}, t}
	case ssh.AlgorithmSigner:
		return &ledgerAlgo{base, t}
	}
	return base
}

type ledgerSigner struct {
	ssh.Signer
	a  *auth
	id string
}

// PublicKey is asked for as x/crypto asks the server about the key.
func (l *ledgerSigner) PublicKey() ssh.PublicKey {
	l.a.asked(l.id)
	return l.Signer.PublicKey()
}

func (l *ledgerSigner) Sign(rand io.Reader, data []byte) (*ssh.Signature, error) {
	l.a.signing(l.Signer.PublicKey())
	return l.Signer.Sign(rand, data)
}

type ledgerAlgo struct {
	*ledgerSigner
	as ssh.AlgorithmSigner
}

func (l *ledgerAlgo) SignWithAlgorithm(rand io.Reader, data []byte, algorithm string) (*ssh.Signature, error) {
	l.a.signing(l.Signer.PublicKey())
	return l.as.SignWithAlgorithm(rand, data, algorithm)
}

type ledgerMulti struct {
	ledgerAlgo
	ms ssh.MultiAlgorithmSigner
}

func (l *ledgerMulti) Algorithms() []string { return l.ms.Algorithms() }
