package serve

import (
	"bytes"
	"encoding/json"
	"errors"
	"net"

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
	// them.
	Heads json.RawMessage `json:"heads,omitempty"`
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
	// Heard is what the other kakel said: its heads, and rosters newer
	// than this one's when it had any. It checks them, keeps what
	// checks, and says why not. It is called off the caller's goroutine.
	Heard func(h NetHello) error
}

// hello is what to say to a kakel that said they, and whether they are
// in the same network.
func (p *NetPeer) hello(they NetHello) (NetHello, bool) {
	me, ok := p.Hello()
	if !ok || me.Network != they.Network || me.Network == "" {
		return NetHello{}, false
	}
	if give, ok := handOver(me, they); ok && p.After != nil {
		me.Rosters = p.After(give)
	}
	return me, true
}

// handOver says whether a kakel standing at me hands the one at they
// roster versions, and after which version: those it lacks when it is
// behind, or, at the same version with another hash, the version held
// at that height, so the two forks meet and each kakel settles which
// stands (network.Fork). A kakel too old to say its hash is handed only
// what it lacks.
func handOver(me, they NetHello) (after uint64, ok bool) {
	switch {
	case me.Roster > they.Roster:
		return they.Roster, true
	case me.Roster == they.Roster && me.Roster > 0 && len(me.Hash) > 0 && len(they.Hash) > 0 && !bytes.Equal(me.Hash, they.Hash):
		return me.Roster - 1, true
	}
	return 0, false
}

// netSaid is a NetHello on the wire.
type netSaid struct{ JSON string }

// answerNetwork answers a kakel the roster lets in saying where it
// stands in its network, and tells anyone else nothing. It reports
// whether req was that.
func (s *Server) answerNetwork(c *Client, req *ssh.Request) bool {
	if req.Type != reqNetwork && req.Type != reqNetworkRosters {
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
// another network, or none, or too old to say.
func (w *Window) MeetNetwork(p *NetPeer) (NetHello, bool, error) {
	if p == nil {
		return NetHello{}, false, nil
	}
	me, ok := p.Hello()
	if !ok {
		return NetHello{}, false, nil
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
	err = p.Heard(they)
	// Where this one stands once it took what it was handed.
	if now, ok := p.Hello(); ok {
		me = now
	}
	if after, ok := handOver(me, they); ok && p.After != nil {
		// This one is ahead, or on another fork: the other is handed what
		// it lacks.
		give := NetHello{Network: me.Network, Roster: me.Roster, Hash: me.Hash, Rosters: p.After(after)}
		raw, _ := json.Marshal(give)
		ok, why, sendErr := w.client.SendRequest(reqNetworkRosters, true, ssh.Marshal(netSaid{JSON: string(raw)}))
		switch {
		case sendErr != nil:
			err = errors.Join(err, sendErr)
		case !ok:
			err = errors.Join(err, errors.New("serve: the other kakel took no roster: "+Plain(string(why))))
		}
	}
	return they, true, err
}
