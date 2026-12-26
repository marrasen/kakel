package serve

import (
	"bytes"
	"cmp"
	"encoding/json"
	"errors"
	"net"
	"slices"

	"golang.org/x/crypto/ssh"
)

// Your network: the user's own kakels reach each other through the
// network relay, and each shows them a host key of its own for that
// network, which the roster pins. WithHostKey gives a listener that key.
//
// Whenever two kakels of one network meet over serve, by any way in,
// each says which roster version it holds and the record heads, and the
// one that holds the newer roster hands it over. So a relay that hides a
// change, as a removal, is caught by the next two kakels that meet.
// Serve carries what they say and leaves checking it to NetPeer: a
// roster is signed, and taken only when it follows the chain held.

// WithHostKey is ln, whose connections are shown key in place of the
// server's own host key.
func WithHostKey(ln net.Listener, key ssh.Signer) net.Listener {
	return &keyedListener{Listener: ln, key: key}
}

// NetworkOnly is ln, whose connections are shown key in place of the
// server's own host key, and let in only kakels of the network: keys
// the server's NetPeer.Of lets in. A key in the list of keys let in,
// a share's code or a claim gets nothing by it. It is the way in for a
// kakel's own on the LAN, which is no business of anyone else's.
func NetworkOnly(ln net.Listener, key ssh.Signer) net.Listener {
	return &keyedListener{Listener: ln, key: key, only: true}
}

type keyedListener struct {
	net.Listener
	key  ssh.Signer
	only bool
}

func (l *keyedListener) Accept() (net.Conn, error) {
	nc, err := l.Listener.Accept()
	if err != nil {
		return nil, err
	}
	return &keyedConn{Conn: nc, key: l.key, only: l.only}, nil
}

// keyedConn is a connection shown a host key of its own. only says it
// lets in kakels of the network and nobody else.
type keyedConn struct {
	net.Conn
	key  ssh.Signer
	only bool
}

// networkOnly reports whether nc lets in kakels of the network and
// nobody else, and whether key is one of them.
func (s *Server) networkOnly(nc net.Conn, key ssh.PublicKey) (only, ok bool) {
	kc, isKeyed := nc.(*keyedConn)
	if !isKeyed || !kc.only {
		return false, true
	}
	p := s.cfg.Net
	return true, p != nil && (p.Of != nil && p.Of(key.Marshal()) || p.Borrows != nil && p.Borrows(key.Marshal()))
}

// hostKeyFor is the host key nc is shown.
func (s *Server) hostKeyFor(nc net.Conn) ssh.Signer {
	if kc, ok := nc.(*keyedConn); ok && kc.key != nil {
		return kc.key
	}
	if pc, ok := nc.(*phoneConn); ok && pc.key != nil {
		return pc.key
	}
	return s.cfg.HostKey
}

// reqNetwork is a kakel saying where it stands in its network, and
// hearing where the other stands: NetHello both ways.
const reqNetwork = "network@kakel"

// reqNetworkRosters hands over the rosters a kakel holds newer than the
// other's, as NetHello.Rosters.
const reqNetworkRosters = "network-rosters@kakel"

// NetHello is where a kakel stands in its network.
type NetHello struct {
	// Network is the network's ID.
	Network string `json:"network"`
	// Roster is the newest roster version held, and Hash its hash: two
	// kakels at the same version may hold different ones, as when the
	// recovery key signed a version at the height an admin did.
	Roster uint64 `json:"roster"`
	Hash   []byte `json:"hash,omitempty"`
	// Heads are the record heads held, as the network package writes
	// them. On the wire they may be only those that fit, and AllHeads is the
	// sum of all then (netheads.go).
	Heads    json.RawMessage `json:"heads,omitempty"`
	AllHeads []byte          `json:"allHeads,omitempty"`
	// Rosters are the signed versions after the other's, when this one
	// holds newer, as the network package writes them.
	Rosters json.RawMessage `json:"rosters,omitempty"`
}

// NetPeer is this kakel's side of meeting another of its network.
type NetPeer struct {
	// Of reports whether the client that signed in with key, as its
	// wire bytes, is a kakel the roster lets in to this one. Only those
	// hear where this kakel stands, or hand it a roster: anyone else,
	// as a key added by hand or a claim, is told nothing. A nil Of lets
	// nobody meet.
	Of func(key []byte) bool
	// Borrows reports whether the client that signed in with key is a
	// kakel of the network let in only to borrow the keys this one lends
	// (see Server.SetBorrowers): it comes in by the network's way, and
	// hears nothing else. A nil Borrows lets none in so.
	Borrows func(key []byte) bool
	// Hello is where this kakel stands now. ok false says it is in no
	// network, and nothing is said.
	Hello func() (h NetHello, ok bool)
	// After is the signed roster versions after version v, to hand to a
	// kakel behind.
	After func(v uint64) json.RawMessage
	// Back says whether the other kakel, standing at they, is on another
	// side of a fork, and then reads that side with ask, which hands over the
	// other's versions after one: rosters are those from the newest that both
	// hold on, and parted is that one's number, 0 when there is none. With ask
	// nil it only says whether the two are apart. Nil knows of no forks but
	// at the same version.
	Back func(they NetHello, ask func(after uint64) (json.RawMessage, error)) (rosters json.RawMessage, parted uint64, apart bool)
	// Heard is what the other kakel said: its heads, and rosters newer
	// than this one's when it had any. It checks them, keeps what
	// checks, and says why not. It is called off the caller's goroutine.
	Heard func(h NetHello) error
	// Take is Heard for a kakel that called: it returns only once the
	// rosters handed over are taken, or refused, so the caller hands
	// back nothing the other just won over (MeetNetwork). Nil uses
	// Heard, which then must take them before it returns.
	Take func(h NetHello) error
}

// forkTail is how many versions below its newest a kakel hands one at
// the same height with another hash: enough for a fork a few versions
// deep, as a thief's two versions against the recovery key's and an
// admin's, to reach back to where the two parted (network.Fork).
const forkTail = 64

// mostRostersBytes is the most roster bytes handed over in one request,
// well under the 256 KiB an SSH packet may hold.
const mostRostersBytes = 128 << 10

// give is the signed versions after v, as many as fit in one request:
// the first ones for a kakel behind, so they follow what it holds, and
// the newest ones for one on another fork, so they reach its top.
func (p *NetPeer) give(v uint64, fork bool) json.RawMessage {
	raw := p.After(v)
	if len(raw) <= mostRostersBytes {
		return raw
	}
	var rs []json.RawMessage
	if json.Unmarshal(raw, &rs) != nil {
		return nil
	}
	size := 2
	for _, r := range rs {
		size += len(r) + 1
	}
	for len(rs) > 0 && size > mostRostersBytes {
		i := len(rs) - 1
		if fork {
			i = 0
		}
		size -= len(rs[i]) + 1
		rs = slices.Delete(rs, i, i+1)
	}
	if len(rs) == 0 {
		return nil
	}
	out, _ := json.Marshal(rs)
	return out
}

// hello is what to say to a kakel that said they, and whether they are
// in the same network.
func (p *NetPeer) hello(they NetHello) (NetHello, bool) {
	me, ok := p.Hello()
	if !ok || me.Network != they.Network || me.Network == "" {
		return NetHello{}, false
	}
	if after, fork, ok := handOver(me, they); ok && p.After != nil {
		me.Rosters = p.give(after, fork)
	}
	return me, true
}

// handOver says whether a kakel standing at me hands the one at they
// roster versions, and after which version: those it lacks when it is
// behind, or, at the same version with another hash, the forkTail
// versions up to the newest, so the two forks meet where they parted,
// however deep, and each kakel settles which stands (network.Fork). The
// versions both hold are taken as already held. fork says it is the
// second. A kakel too old to say its hash is handed only what it lacks.
func handOver(me, they NetHello) (after uint64, fork, ok bool) {
	switch {
	case me.Roster > they.Roster:
		return they.Roster, false, true
	case me.Roster == they.Roster && me.Roster > 0 && len(me.Hash) > 0 && len(they.Hash) > 0 && !bytes.Equal(me.Hash, they.Hash):
		if me.Roster <= forkTail {
			return 0, true, true
		}
		return me.Roster - forkTail, true, true
	}
	return 0, false, false
}

// netSaid is a NetHello on the wire.
type netSaid struct{ JSON string }

// answerNetwork answers a kakel the roster lets in saying where it
// stands in its network, and tells anyone else nothing. It reports
// whether req was that.
func (s *Server) answerNetwork(c *Client, req *ssh.Request) bool {
	if req.Type != reqNetwork && req.Type != reqNetworkRosters && (req.Type != reqNetworkHeads || !answersHeads) {
		return false
	}
	p := s.cfg.Net
	var said netSaid
	var they NetHello
	if p == nil || p.Of == nil || !p.Of([]byte(c.key)) || ssh.Unmarshal(req.Payload, &said) != nil || json.Unmarshal([]byte(said.JSON), &they) != nil {
		if req.WantReply {
			_ = req.Reply(false, nil)
		}
		return true
	}
	if req.Type == reqNetworkHeads {
		answer, err := s.answerHeads(c, p, said.JSON)
		if err != nil {
			answer = []byte(err.Error())
		}
		if req.WantReply {
			_ = req.Reply(err == nil, answer)
		}
		return true
	}
	if req.Type == reqNetworkRosters {
		// Rosters newer than this kakel's, handed over.
		err := errors.New("not of this network")
		if me, ok := p.Hello(); ok && me.Network == they.Network {
			err = p.Heard(they)
		}
		if req.WantReply {
			if err != nil {
				_ = req.Reply(false, []byte(err.Error()))
			} else {
				_ = req.Reply(true, nil)
			}
		}
		return true
	}
	me, ok := p.hello(they)
	if !ok {
		if req.WantReply {
			_ = req.Reply(false, nil)
		}
		return true
	}
	if answersHeads {
		me = me.fitting()
	}
	raw, _ := json.Marshal(me)
	if req.WantReply {
		_ = req.Reply(true, ssh.Marshal(netSaid{JSON: string(raw)}))
	}
	// What they said is heard once they are answered: taking a roster
	// may hang up on somebody, never on the caller waiting for this.
	go func() { _ = p.Heard(NetHello{Network: they.Network, Roster: they.Roster, Heads: they.Heads}) }()
	return true
}

// MeetNetwork says to the other kakel where this one stands in its
// network, and hears where it stands: the newer roster goes over, either
// way. It returns what the other said, and false when the other is in
// another network, or none, or too old to say. Heads that don't fit in one
// request go over in parts (netheads.go).
func (w *Window) MeetNetwork(p *NetPeer) (NetHello, bool, error) {
	if p == nil {
		return NetHello{}, false, nil
	}
	me, ok := p.Hello()
	if !ok {
		return NetHello{}, false, nil
	}
	here := me.Heads
	me = me.fitting()
	var first *headsPart
	if len(here) > mostHeadsBytes {
		// The other holds about as many, so it must know how to leave them
		// out of its answer.
		part, err := w.sendPart(headsPart{Network: me.Network, Ask: true})
		if errors.Is(err, errNoParts) {
			return NetHello{}, false, w.meetOld(p, NetHello{Network: me.Network, Roster: me.Roster, Hash: me.Hash, Heads: here})
		}
		if err != nil {
			return NetHello{}, false, err
		}
		first = &part
	}
	raw, err := json.Marshal(me)
	if err != nil {
		return NetHello{}, false, err
	}
	ok, reply, err := w.client.SendRequest(reqNetwork, true, ssh.Marshal(netSaid{JSON: string(raw)}))
	if err != nil || !ok {
		return NetHello{}, false, err
	}
	var said netSaid
	var they NetHello
	if ssh.Unmarshal(reply, &said) != nil || json.Unmarshal([]byte(said.JSON), &they) != nil {
		return NetHello{}, false, errors.New("serve: the other kakel's word on its network could not be read")
	}
	if they.Network != me.Network {
		return NetHello{}, false, nil
	}
	differ := !bytes.Equal(they.AllHeads, me.AllHeads)
	var headsErr error
	if differ && len(they.AllHeads) > 0 {
		all, err := w.askHeads(me.Network, first)
		if err == nil {
			they.Heads = all
		}
		headsErr = err
	}
	if differ && len(me.AllHeads) > 0 {
		headsErr = errors.Join(headsErr, w.giveHeads(me.Network, here))
	}
	parted, apart := uint64(0), false
	if p.Back != nil {
		// On two sides of a fork, each is to see all that the other did since
		// they parted, however long the one is and the other isn't.
		var rosters json.RawMessage
		if rosters, parted, apart = p.Back(they, w.rostersAfter(me.Network)); apart {
			they.Rosters = rosters
		}
	}
	// Taken before this one says where it stands now: handing back a
	// version the other's just won over would only be refused there.
	take := p.Take
	if take == nil {
		take = p.Heard
	}
	err = errors.Join(headsErr, take(they))
	if now, ok := p.Hello(); ok {
		me = now
	}
	if apart {
		_, _, apart = p.Back(they, nil)
	}
	if apart && parted > 0 && p.After != nil {
		return they, true, errors.Join(err, w.giveSide(p, me, parted))
	}
	if after, fork, ok := handOver(me, they); ok && p.After != nil {
		// This one is ahead, or on another fork: the other is handed what
		// it lacks.
		err = errors.Join(err, w.giveRosters(NetHello{Network: me.Network, Roster: me.Roster, Hash: me.Hash, Rosters: p.give(after, fork)}))
	}
	return they, true, err
}

// giveRosters hands the other kakel the versions in give.
func (w *Window) giveRosters(give NetHello) error {
	raw, err := json.Marshal(give)
	if err != nil {
		return err
	}
	ok, why, err := w.client.SendRequest(reqNetworkRosters, true, ssh.Marshal(netSaid{JSON: string(raw)}))
	if err == nil && !ok {
		err = errTookNone{Plain(string(why))}
	}
	return err
}

// errTookNone says the other kakel took none of the rosters, and why.
type errTookNone struct{ why string }

func (e errTookNone) Error() string { return "serve: the other kakel took no roster: " + e.why }

// rostersAfter asks the other kakel for its versions after one, as many as
// fit in one answer: as a kakel that holds only those up to it says where it
// stands, which every kakel answers so.
func (w *Window) rostersAfter(network string) func(after uint64) (json.RawMessage, error) {
	return func(after uint64) (json.RawMessage, error) {
		raw, err := json.Marshal(NetHello{Network: network, Roster: after})
		if err != nil {
			return nil, err
		}
		ok, reply, err := w.client.SendRequest(reqNetwork, true, ssh.Marshal(netSaid{JSON: string(raw)}))
		if err != nil {
			return nil, err
		}
		var said netSaid
		var they NetHello
		if !ok || ssh.Unmarshal(reply, &said) != nil || json.Unmarshal([]byte(said.JSON), &they) != nil {
			return nil, errors.New("serve: the other kakel's rosters could not be read")
		}
		return they.Rosters, nil
	}
}

// mostSideParts is how many requests this kakel's side of a fork goes over
// in, at the most.
const mostSideParts = 64

// giveSide hands the other kakel, on another side of a fork, this one's
// versions from the one numbered parted, which both hold, up to the newest at
// me, in as many requests as they need. Each begins with the last of the one
// before, so that it goes on from what the other was given. The other takes
// none of them as its own, and may say so: it is still given the rest, to see
// all that was done on this side.
func (w *Window) giveSide(p *NetPeer, me NetHello, parted uint64) error {
	var said error
	for range mostSideParts {
		part := p.give(parted-1, false)
		var rs []json.RawMessage
		if json.Unmarshal(part, &rs) != nil || len(rs) < 2 {
			break
		}
		err := w.giveRosters(NetHello{Network: me.Network, Roster: me.Roster, Hash: me.Hash, Rosters: part})
		if none := (errTookNone{}); err != nil && !errors.As(err, &none) {
			return err
		}
		said = cmp.Or(said, err)
		parted += uint64(len(rs) - 1)
	}
	return said
}
