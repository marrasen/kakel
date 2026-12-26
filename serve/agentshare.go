package serve

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"slices"
	"strings"
	"sync"

	"golang.org/x/crypto/ssh"
)

// Agent shares on another kakel: see review/remote-agent-plan.md.
//
// A window connected to another offers it the agent shares its user lets
// an agent there use: an agent-shares@kakel request names each by a tag,
// which is a hash of the share's code. The other end keeps the offer for
// as long as the connection lasts, and opens an agent-share@kakel channel
// back for each agent there that gives a code with one of the tags. What
// goes over the channel is the agent package's, and the window with the
// shares answers it.

const (
	// reqAgentShares offers agent shares, as agentSharesSaid in JSON, in
	// place of those offered before. The answer is an AgentPlace in JSON.
	reqAgentShares = "agent-shares@kakel"
	// chanAgentShare is a channel back to the window that offered the
	// share whose tag is its payload.
	chanAgentShare = "agent-share@kakel"

	// mostAgentShares is how many shares one window may offer, and
	// agentTagSize how long a tag is.
	mostAgentShares = 64
	agentTagSize    = 64

	// mostAgentSharesLost is how many tags are kept of shares whose
	// windows have gone.
	mostAgentSharesLost = 256
)

// AgentsUser is the user name a kakel signs in with to offer its agent
// shares and for nothing else: it opens no channel and asks nothing
// more, so a connection kept up for days, and made again whenever it
// drops, can do no more than it is for. It has to be let in to the whole
// of the other kakel even so.
const AgentsUser = "kakel-agents"

// onlyOffers is what such a client is told when it asks for more.
const onlyOffers = "this connection is only for offering agent shares"

// OffersOnly reports whether the client signed in only to offer agent
// shares.
func (c *Client) OffersOnly() bool { return c != nil && c.offers }

// agentSharesSaid is an agent-shares@kakel request.
type agentSharesSaid struct {
	Tags []string `json:"tags"`
}

// AgentPlace is where an agent on the other kakel runs: that kakel's own
// program, which serves the agent as kakel -mcp, and the system it runs
// on, as Go names it. They are the other kakel's words, not checked.
type AgentPlace struct {
	Exe string `json:"exe"`
	OS  string `json:"os"`
}

// ErrNoAgentShares is what OfferAgentShares says when the window over
// there does not know agent shares of others': an older build.
var ErrNoAgentShares = errors.New("serve: that kakel is too old to take agent shares: update it")

// agentShares is this window's side of offering its agent shares.
type agentShares struct {
	mu     sync.Mutex
	tags   []string
	take   func(net.Conn)
	handle sync.Once
}

// OfferAgentShares offers the other kakel the agent shares with tags, in
// place of any offered before, and says where an agent there runs. take
// is given a connection for each agent there that uses one, which keeps
// deadlines. The offer lasts as long as this connection.
func (w *Window) OfferAgentShares(tags []string, take func(net.Conn)) (AgentPlace, error) {
	var at AgentPlace
	w.agentShares.mu.Lock()
	w.agentShares.tags, w.agentShares.take = slices.Clone(tags), take
	w.agentShares.mu.Unlock()
	w.agentShares.handle.Do(func() {
		if chans := w.client.HandleChannelOpen(chanAgentShare); chans != nil {
			go w.carryAgentShares(chans)
		}
	})
	raw, err := json.Marshal(agentSharesSaid{Tags: tags})
	if err != nil {
		return at, fmt.Errorf("serve: offer agent shares: %w", err)
	}
	ok, reply, err := w.client.SendRequest(reqAgentShares, true, raw)
	switch {
	case err != nil:
		return at, fmt.Errorf("serve: offer agent shares: %w", gone{err})
	case !ok && len(reply) > 0:
		return at, errors.New(Plain(string(reply)))
	case !ok:
		return at, ErrNoAgentShares
	}
	if err := json.Unmarshal(reply, &at); err != nil {
		return at, fmt.Errorf("serve: offer agent shares: the answer can't be read: %w", err)
	}
	return at, nil
}

// carryAgentShares takes each channel the other kakel opens for an agent
// there, while the share it names is offered.
func (w *Window) carryAgentShares(chans <-chan ssh.NewChannel) {
	for nc := range chans {
		w.agentShares.mu.Lock()
		ok, take := slices.Contains(w.agentShares.tags, string(nc.ExtraData())), w.agentShares.take
		w.agentShares.mu.Unlock()
		if !ok || take == nil {
			_ = nc.Reject(ssh.Prohibited, "this kakel no longer offers that share")
			continue
		}
		ch, reqs, err := nc.Accept()
		if err != nil {
			continue
		}
		take(piped(ch, reqs))
	}
}

// piped is ch as a connection that keeps deadlines, which a channel has
// none of. Either end closing closes the other.
func piped(ch ssh.Channel, reqs <-chan *ssh.Request) net.Conn {
	here, there := net.Pipe()
	go ssh.DiscardRequests(reqs)
	for _, way := range []struct {
		to   io.Writer
		from io.Reader
	}{{ch, there}, {there, ch}} {
		go func() {
			_, _ = io.Copy(way.to, way.from)
			_ = ch.Close()
			_ = there.Close()
		}()
	}
	return here
}

// answerAgentShares answers client c offering its agent shares, and
// reports whether req was that. Only a client let in to the whole of
// this kakel offers any, and Config.AgentShares decides whether it may.
func (s *Server) answerAgentShares(c *Client, req *ssh.Request) bool {
	if req.Type != reqAgentShares {
		return false
	}
	at, err := s.takeAgentShares(c, req.Payload)
	var reply []byte
	if err == nil {
		reply, err = json.Marshal(at)
	}
	if err != nil {
		reply = []byte(err.Error())
	}
	if errors.Is(err, errNoWords) {
		reply = nil
	}
	if req.WantReply {
		_ = req.Reply(err == nil, reply)
	}
	return true
}

func (s *Server) takeAgentShares(c *Client, payload []byte) (AgentPlace, error) {
	var want agentSharesSaid
	switch {
	case c.seat != nil || c.borrow || c.scopeOf() != nil:
		return AgentPlace{}, errors.New("only your own computers offer agent shares here")
	case s.cfg.AgentShares == nil:
		// Refused as by a kakel that doesn't know the request.
		return AgentPlace{}, errNoWords
	case json.Unmarshal(payload, &want) != nil || len(want.Tags) > mostAgentShares ||
		slices.ContainsFunc(want.Tags, func(tag string) bool { return !isAgentTag(tag) }):
		return AgentPlace{}, errors.New("that is not an offer of agent shares this kakel understands")
	}
	// Kept first, so Config.AgentShares finds it as it looks at what is
	// offered.
	if !s.keepAgentShares(c, want.Tags) {
		return AgentPlace{}, errors.New("the connection is closing, or your kakel has connected again since")
	}
	at, err := s.cfg.AgentShares(c, len(want.Tags))
	if err != nil {
		s.mu.Lock()
		s.agentShares = slices.DeleteFunc(s.agentShares, func(o agentOffer) bool { return o.from == c })
		s.mu.Unlock()
	}
	return at, err
}

// errNoWords is a refusal with nothing said.
var errNoWords = errors.New("")

// isAgentTag says tag is a hash in hex.
func isAgentTag(tag string) bool {
	return len(tag) == agentTagSize && strings.Trim(tag, "0123456789abcdef") == ""
}

// keepAgentShares keeps tags as what c offers, and reports whether it
// did: not for one no longer connected, nor once c's kakel offered over a
// connection made after this one. What it offered over an older one goes:
// it has come again, and that one may be dead with nobody told.
func (s *Server) keepAgentShares(c *Client, tags []string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	// s.clients is in the order they connected.
	at := slices.Index(s.clients, c)
	if at < 0 || slices.ContainsFunc(s.agentShares, func(o agentOffer) bool {
		return o.from.key == c.key && slices.Index(s.clients, o.from) > at
	}) {
		return false
	}
	s.agentShares = slices.DeleteFunc(s.agentShares, func(o agentOffer) bool { return o.from.key == c.key })
	s.agentSharesLost = slices.DeleteFunc(s.agentSharesLost, func(l lostOffer) bool { return l.key == c.key })
	if len(tags) > 0 {
		s.agentShares = append(s.agentShares, agentOffer{from: c, tags: tags})
	}
	return true
}

// agentOffer is the agent shares one client offers here.
type agentOffer struct {
	from *Client
	tags []string
}

// lostOffer is a share offered by a window that has gone: its tag, and
// the window's key and name.
type lostOffer struct{ tag, key, name string }

// loseAgentShares drops what c offers, as it goes. s.mu is held.
func (s *Server) loseAgentShares(c *Client) {
	s.agentShares = slices.DeleteFunc(s.agentShares, func(o agentOffer) bool {
		if o.from != c {
			return false
		}
		for _, tag := range o.tags {
			s.agentSharesLost = append(s.agentSharesLost, lostOffer{tag, c.key, c.Name})
		}
		return true
	})
	if n := len(s.agentSharesLost) - mostAgentSharesLost; n > 0 {
		s.agentSharesLost = slices.Delete(s.agentSharesLost, 0, n)
	}
}

// ErrAgentShareAway says the window that offered an agent share is not
// connected now.
var ErrAgentShareAway = errors.New("disconnected")

// OpenAgentShare opens a connection to the agent share with tag, on the
// window that offered it last and still answers, and names that window.
// For a share no window offered, all three are nil. One whose window has
// gone is ErrAgentShareAway. The connection keeps deadlines. It gives up
// when ctx ends.
func (s *Server) OpenAgentShare(ctx context.Context, tag string) (net.Conn, *Client, error) {
	s.mu.Lock()
	offers, lost := slices.Clone(s.agentShares), slices.Clone(s.agentSharesLost)
	s.mu.Unlock()
	var errs []error
	for _, o := range slices.Backward(offers) {
		if !slices.Contains(o.tags, tag) {
			continue
		}
		conn, err := o.from.openPiped(ctx, chanAgentShare, []byte(tag))
		if err == nil {
			return conn, o.from, nil
		}
		errs = append(errs, fmt.Errorf("%s: %w", o.from.Name, err))
	}
	if len(errs) == 0 {
		if i := slices.IndexFunc(lost, func(l lostOffer) bool { return l.tag == tag }); i >= 0 {
			return nil, nil, fmt.Errorf("%s: %w", lost[i].name, ErrAgentShareAway)
		}
	}
	return nil, nil, errors.Join(errs...)
}

// openPiped opens a channel of kind to client c. One that opens after ctx
// ends is closed.
func (c *Client) openPiped(ctx context.Context, kind string, payload []byte) (net.Conn, error) {
	type opened struct {
		conn net.Conn
		err  error
	}
	got := make(chan opened)
	go func() {
		ch, reqs, err := c.conn.OpenChannel(kind, payload)
		o := opened{err: err}
		if err == nil {
			o.conn = piped(ch, reqs)
		}
		select {
		case got <- o:
		case <-ctx.Done():
			if o.conn != nil {
				_ = o.conn.Close()
			}
		}
	}()
	select {
	case o := <-got:
		var open *ssh.OpenChannelError
		if errors.As(o.err, &open) {
			return nil, errors.New(Plain(open.Message))
		}
		return o.conn, o.err
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}
