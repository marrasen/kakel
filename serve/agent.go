package serve

import (
	"errors"
	"fmt"
	"io"
	"slices"
	"sync"

	"golang.org/x/crypto/ssh"

	"github.com/marrasen/kakel/agentsock"
)

// Agent forwarding between kakels (#356), as ssh -A does it: a window
// connected to another asks it to take its SSH agent, and the other
// opens a channel back to that agent each time something there wants
// it. The request is for the whole connection, not for one session,
// since a kakel's shells are not sessions of the connection.
//
// The other end keeps the windows that forward, newest last, and hands
// a channel to the newest that still answers: see OpenAgent.

// The names OpenSSH gives these, so the wire says what it is.
const (
	// reqAgent asks the other window to take this one's agent, and
	// reqNoAgent to let go of it again.
	reqAgent   = "auth-agent-req@openssh.com"
	reqNoAgent = "no-agent@kakel"
	// chanAgent is a channel back to the agent of the window that
	// forwards it.
	chanAgent = "auth-agent@openssh.com"
)

// ErrNoAgent says no window connected now forwards its agent.
var ErrNoAgent = errors.New("no kakel connected now forwards its SSH agent")

// agentFrom is this window's side of forwarding its agent: how to reach
// the agent here, for each channel the other window opens.
type agentFrom struct {
	mu      sync.Mutex
	dial    func() (io.ReadWriteCloser, error)
	refused func(what string)
	handle  sync.Once
}

// ForwardAgent lets the other window reach this one's SSH agent, which
// dial opens, from then on: each time a program there asks for it, a
// channel comes back here and dial is called for it. Calling it again
// changes the dial. A kakel too old to take an agent says so.
//
// The agent is filtered here, on this side, as agentsock filters it on
// the other: only SSH sign-ins are signed, and adding, removing and
// locking keys are refused. The other side filters too, but this side
// can't count on that: a kakel there that was stolen or changed opens
// channels itself. refused, when set, hears each request refused.
func (w *Window) ForwardAgent(dial func() (io.ReadWriteCloser, error), refused func(what string)) error {
	if dial == nil {
		return errors.New("serve: no agent to forward")
	}
	w.agent.mu.Lock()
	w.agent.dial, w.agent.refused = dial, refused
	w.agent.mu.Unlock()
	w.agent.handle.Do(func() {
		chans := w.client.HandleChannelOpen(chanAgent)
		if chans == nil {
			return
		}
		go w.carryAgent(chans)
	})
	ok, msg, err := w.client.SendRequest(reqAgent, true, nil)
	switch {
	case err != nil:
		return fmt.Errorf("serve: forward the SSH agent: %w", err)
	case !ok && len(msg) > 0:
		return fmt.Errorf("serve: the other kakel won't take the SSH agent: %s", msg)
	case !ok:
		return errors.New("serve: the other kakel is too old to take the SSH agent: update it")
	}
	return nil
}

// StopAgent tells the other window to let go of this one's agent, and
// refuses any channel to it that still comes.
func (w *Window) StopAgent() error {
	w.agent.mu.Lock()
	w.agent.dial = nil
	w.agent.mu.Unlock()
	if _, _, err := w.client.SendRequest(reqNoAgent, true, nil); err != nil {
		return fmt.Errorf("serve: stop forwarding the SSH agent: %w", err)
	}
	return nil
}

// carryAgent answers each channel the other window opens with the agent
// here, filtered, while forwarding is on.
func (w *Window) carryAgent(chans <-chan ssh.NewChannel) {
	for nc := range chans {
		w.agent.mu.Lock()
		dial, refused := w.agent.dial, w.agent.refused
		w.agent.mu.Unlock()
		if dial == nil {
			_ = nc.Reject(ssh.Prohibited, "this kakel no longer forwards its SSH agent")
			continue
		}
		local, err := dial()
		if err != nil {
			_ = nc.Reject(ssh.ConnectionFailed, err.Error())
			continue
		}
		ch, reqs, err := nc.Accept()
		if err != nil {
			_ = local.Close()
			continue
		}
		go ssh.DiscardRequests(reqs)
		go func() {
			defer func() {
				_ = ch.Close()
				_ = local.Close()
			}()
			_ = agentsock.ServeConn(ch, func() (io.ReadWriteCloser, error) { return local, nil }, refused)
		}()
	}
}

// answerAgent answers client c asking to forward its agent, or to stop,
// and reports whether the request was one of those. Only a client let
// in to the whole of this kakel forwards: a share's guest's agent must
// not reach the shells here.
func (s *Server) answerAgent(c *Client, req *ssh.Request) bool {
	switch req.Type {
	case reqAgent:
		if c.seat != nil {
			if req.WantReply {
				_ = req.Reply(false, []byte("only your own computers forward their SSH agent here"))
			}
			return true
		}
		s.mu.Lock()
		s.agents = append(slices.DeleteFunc(s.agents, func(have *Client) bool { return have == c }), c)
		s.mu.Unlock()
	case reqNoAgent:
		s.forgetAgent(c)
	default:
		return false
	}
	if req.WantReply {
		_ = req.Reply(true, nil)
	}
	return true
}

// forgetAgent stops handing out client c's agent.
func (s *Server) forgetAgent(c *Client) {
	s.mu.Lock()
	s.agents = slices.DeleteFunc(s.agents, func(have *Client) bool { return have == c })
	s.mu.Unlock()
}

// Forwarding reports whether any window connected now forwards its
// agent here.
func (s *Server) Forwarding() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.agents) > 0
}

// OpenAgent opens a channel to the SSH agent of the window that
// forwarded it last and still answers, and names that window. With
// none, it is ErrNoAgent.
func (s *Server) OpenAgent() (io.ReadWriteCloser, *Client, error) {
	return s.OpenAgentFrom(nil)
}

// OpenAgentFrom is OpenAgent, but a window signed in with the key from
// is tried first, newest first, and the others only after: the plan's
// rule for whose agent a shell reaches, the kakel it was opened from if
// that one forwards, otherwise the one that forwarded last. A nil from
// is OpenAgent.
func (s *Server) OpenAgentFrom(from ssh.PublicKey) (io.ReadWriteCloser, *Client, error) {
	s.mu.Lock()
	agents := slices.Clone(s.agents)
	s.mu.Unlock()
	if from != nil {
		key := string(from.Marshal())
		// Stable, so each side keeps its newest last.
		slices.SortStableFunc(agents, func(x, y *Client) int {
			switch xs, ys := x.key == key, y.key == key; {
			case xs == ys:
				return 0
			case xs:
				return 1
			}
			return -1
		})
	}
	var errs []error
	for i := len(agents) - 1; i >= 0; i-- {
		c := agents[i]
		ch, reqs, err := c.conn.OpenChannel(chanAgent, nil)
		if err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", c.Name, err))
			continue
		}
		go ssh.DiscardRequests(reqs)
		return ch, c, nil
	}
	if len(errs) > 0 {
		return nil, nil, fmt.Errorf("%w: %w", ErrNoAgent, errors.Join(errs...))
	}
	return nil, nil, ErrNoAgent
}
