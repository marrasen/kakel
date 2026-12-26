package serve

import (
	"context"
	"errors"
	"fmt"
	"net"

	"golang.org/x/crypto/ssh"
)

// Keys while no laptop is open (#357), layer 4 of
// review/network-plan.md.
//
// Lent keys: a kakel left on, such as a desktop, lends some of its SSH
// keys to the user's other kakels. A kakel that wants one opens an
// agent@kakel channel to it and speaks the SSH agent protocol over it,
// as over an agent socket. The kakel lending answers through its own
// filter: it signs only SSH sign-ins, may ask its user first, and never
// adds, removes or locks a key. The private key never leaves it.
//
// Carried keys: an admin kakel seals a copy of a private key into
// another kakel's vault with a carry-key@kakel request, inside the SSH
// connection between the two, so the relay that carries the stream
// sees none of it.

const (
	// chanLend is a channel to the keys the kakel it is opened on lends,
	// speaking the SSH agent protocol. Only a client let in to the whole
	// of that kakel opens one (Config.Lend), and a window of an older
	// build refuses it as a channel it doesn't know.
	chanLend = "agent@kakel"
	// reqCarry asks the other kakel to seal a copy of a private key in
	// its vault, or to take one out again. Its payload is carryKey.
	reqCarry = "carry-key@kakel"
)

// Carry operations.
const (
	// CarryPut seals the key in, CarryDrop takes it out again.
	CarryPut  = "put"
	CarryDrop = "drop"
)

// carryKey is a carry-key@kakel request: Op, one of CarryPut and
// CarryDrop; Key, the private key in OpenSSH's form, unencrypted, for a
// put; Print, the SHA256 fingerprint of its public key; Comment, what
// the key is called.
type carryKey struct {
	Op      string
	Key     []byte
	Print   string
	Comment string
}

// mostCarried is the longest private key a carry request takes: an RSA
// key of 16384 bits is well under it.
const mostCarried = 32 << 10

// ErrNoLending is what OpenLent says when the window over there does not
// know lent keys: a build from before kakels lent them.
var ErrNoLending = errors.New("serve: that kakel is too old to lend SSH keys")

// ErrNoCarrying is what CarryKey says when the window over there does
// not know carried keys.
var ErrNoCarrying = errors.New("serve: that kakel is too old to keep a carried SSH key")

// OpenLent opens a channel to the SSH keys the other kakel lends, as an
// agent connection: agent.NewClient speaks over it. It gives up when ctx
// ends.
func (w *Window) OpenLent(ctx context.Context) (net.Conn, error) {
	return w.openStream(ctx, chanLend, nil, "lent keys", ErrNoLending)
}

// CarryKey asks the other kakel to seal key, a private key in OpenSSH's
// form called comment, whose public key has the fingerprint print, into
// its vault (op
// CarryPut), or to take the key with that fingerprint out again
// (CarryDrop, key nil). The request travels inside this connection,
// sealed end to end.
func (w *Window) CarryKey(op string, key []byte, print, comment string) error {
	if w.isClosed() {
		return ErrDisconnected
	}
	ok, reply, err := w.client.SendRequest(reqCarry, true, ssh.Marshal(carryKey{Op: op, Key: key, Print: print, Comment: comment}))
	switch {
	case err != nil:
		return fmt.Errorf("serve: carry the key to %s: %w", w.addr, err)
	case ok:
		return nil
	case len(reply) == 0:
		return ErrNoCarrying
	}
	return errors.New(Plain(string(reply)))
}

// answerCarry answers client c asking this kakel to keep a carried key,
// and reports whether req was such a request. Only a client let in to
// the whole of this kakel asks, and Config.Carry decides whether it may.
func (s *Server) answerCarry(c *Client, req *ssh.Request) bool {
	if req.Type != reqCarry {
		return false
	}
	reply := func(err error) {
		if !req.WantReply {
			return
		}
		if err != nil {
			_ = req.Reply(false, []byte(err.Error()))
			return
		}
		_ = req.Reply(true, nil)
	}
	var want carryKey
	var err error
	switch {
	case c.seat != nil:
		err = errors.New("only your own computers carry keys here")
	case s.cfg.Carry == nil:
		err = errors.New("this kakel keeps no carried keys")
	case ssh.Unmarshal(req.Payload, &want) != nil || want.Op != CarryPut && want.Op != CarryDrop ||
		len(want.Key) > mostCarried || len(want.Print) > mostID || len(want.Comment) > mostID:
		err = errors.New("that is not a carried key this kakel understands")
	default:
		err = s.cfg.Carry(c, want.Op, want.Key, want.Print, Plain(want.Comment))
	}
	// Wipe the key before answering: the asker may take the answer as
	// the sign it is gone from this kakel's memory.
	clear(want.Key)
	clear(req.Payload)
	reply(err)
	return true
}

// runLend carries the channel nch to the keys this kakel lends client c.
func (s *Server) runLend(ctx context.Context, nch ssh.NewChannel, c *Client) {
	switch {
	case c.seat != nil:
		_ = nch.Reject(ssh.Prohibited, "only your own computers borrow keys here")
		return
	case s.cfg.Lend == nil:
		_ = nch.Reject(ssh.Prohibited, "this kakel lends no keys")
		return
	}
	s.carry(ctx, nch, dialWait, func(ctx context.Context) (net.Conn, error) { return s.cfg.Lend(ctx, c) })
}

// onlyBorrows is what a borrower is told when it asks for anything but
// the keys lent.
const onlyBorrows = "this kakel lets that kakel in only to borrow the SSH keys it lends"

// SetBorrowers changes the keys let in only to borrow the keys this
// kakel lends: a server kakel of the network, which gets nothing else on
// a laptop or desktop. Such a client may open agent@kakel channels, and
// nothing else: no shell, no pane, no file, no tunnel, no request. It
// hangs up on the borrowers a key no longer among them let in, and
// returns them.
func (s *Server) SetBorrowers(a *Allowed) []*Client {
	if a == nil {
		a = &Allowed{}
	}
	s.mu.Lock()
	s.borrowers.Store(a)
	var out []*Client
	for _, c := range s.clients {
		if c.borrow && !c.AllowedBy(a) {
			s.sendingAwayLocked(c, GoingKicked)
			out = append(out, c)
		}
	}
	s.mu.Unlock()
	for _, c := range out {
		s.sendAway(c, GoingKicked)
	}
	return out
}

// Borrows reports whether the client is let in only to borrow the keys
// this kakel lends.
func (c *Client) Borrows() bool { return c != nil && c.borrow }
