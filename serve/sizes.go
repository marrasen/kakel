package serve

import (
	"fmt"
	"sync"

	"github.com/marrasen/kakel/internal/ratelimit"
	"github.com/marrasen/kakel/session"
)

// Who sets the size of a pane that clients are in.
//
// Each client in a pane claims it at the size it asks for. Of the claims
// that count, the newest wins: a client takes a pane as it attaches to
// it and again whenever it types in it, so with several in, the last to
// type sets the size. A claim counts while its client sets sizes
// (SizeByClient) and has the pane on screen, as far as it has said: one
// that only watches as well, as the client's size wins. With none that counts, the pane's size goes back to the served
// window's own layout.

// sizing is every claim, by pane.
type sizing struct {
	// mu also puts the calls that size a pane in order: they are made
	// under it. It is taken before a client's held.mu, never after.
	mu    sync.Mutex
	seq   uint64
	panes map[string]*paneClaims
	// paces are how fast each pane may be sized by what clients shown it
	// as screens say fits: see fitPace.
	paces map[string]*ratelimit.Limit
}

// paneClaims are the claims to one pane, and the one that set its size.
type paneClaims struct {
	claims []*claim
	// by is the claim whose size the pane has, nil for none, and cols
	// and rows the size it was given.
	by         *claim
	cols, rows int
}

// claim is one session of a client's on a pane, and the size it asks
// for.
type claim struct {
	c    *Client
	pane string
	sess session.Session
	// cols and rows are what it last asked for, and at when it last took
	// the pane. Under sizing.mu.
	cols, rows int
	at         uint64
}

// claimPane records client c in pane with sess, asking for cols by rows,
// and takes the pane for it if it may. The claim is let go with unclaim.
func (s *Server) claimPane(c *Client, pane string, sess session.Session, cols, rows int) *claim {
	z := &s.sizes
	z.mu.Lock()
	defer z.mu.Unlock()
	if z.panes == nil {
		z.panes = map[string]*paneClaims{}
	}
	p := z.panes[pane]
	if p == nil {
		p = &paneClaims{}
		z.panes[pane] = p
	}
	z.seq++
	cl := &claim{c: c, pane: pane, sess: sess, cols: cols, rows: rows, at: z.seq}
	p.claims = append(p.claims, cl)
	s.reconsiderLocked(pane, cl)
	return cl
}

// unclaim lets go of a claim, the pane going to the next or back to this
// window.
func (s *Server) unclaim(cl *claim) {
	if cl == nil {
		return
	}
	z := &s.sizes
	z.mu.Lock()
	defer z.mu.Unlock()
	p := z.panes[cl.pane]
	if p == nil {
		return
	}
	for i, have := range p.claims {
		if have == cl {
			p.claims = append(p.claims[:i], p.claims[i+1:]...)
			break
		}
	}
	s.reconsiderLocked(cl.pane, nil)
	if len(p.claims) == 0 {
		delete(z.panes, cl.pane)
	}
}

// resized says the claim's client asks for its pane at cols by rows.
func (s *Server) resized(cl *claim, cols, rows int) {
	z := &s.sizes
	z.mu.Lock()
	defer z.mu.Unlock()
	cl.cols, cl.rows = cols, rows
	s.reconsiderLocked(cl.pane, nil)
}

// typed says the claim's client typed in its pane, which takes the pane
// for it. Called on every write, so it does nothing more than look when
// the pane is the client's already.
func (s *Server) typed(cl *claim) {
	z := &s.sizes
	z.mu.Lock()
	defer z.mu.Unlock()
	if p := z.panes[cl.pane]; s.cfg.SmallestSize || p != nil && p.by == cl {
		return
	}
	z.seq++
	cl.at = z.seq
	s.reconsiderLocked(cl.pane, nil)
}

// reconsiderClient decides again every pane client c is in, after
// something changed that decides whether its claims count.
func (z *sizing) reconsiderClient(s *Server, c *Client) {
	z.mu.Lock()
	defer z.mu.Unlock()
	for pane, p := range z.panes {
		for _, cl := range p.claims {
			if cl.c == c {
				s.reconsiderLocked(pane, nil)
				break
			}
		}
	}
}

// counts reports whether a claim may set its pane's size now.
func (cl *claim) counts() bool {
	return cl.cols > 0 && cl.rows > 0 && cl.c.SizeBy() == SizeByClient && cl.c.shows(cl.pane)
}

// reconsiderLocked gives pane the size of its newest claim that counts,
// or with SmallestSize the smallest of them each way,
// or back to this window when none does. Under sizes.mu.
//
// fresh is a claim just made, whose session was attached at its size,
// unless its client only watches: without SizePane, that session holds
// the pane at it already, so it is not resized to what it is. One that
// watches was attached at the pane's size, and resizes it here.
func (s *Server) reconsiderLocked(pane string, fresh *claim) {
	p := s.sizes.panes[pane]
	if p == nil {
		return
	}
	var best *claim
	cols, rows := 0, 0
	for _, cl := range p.claims {
		if !cl.counts() {
			continue
		}
		if best == nil {
			cols, rows = cl.cols, cl.rows
		} else if s.cfg.SmallestSize {
			cols, rows = min(cols, cl.cols), min(rows, cl.rows)
		}
		if best == nil || cl.at > best.at {
			best = cl
			if !s.cfg.SmallestSize {
				cols, rows = cl.cols, cl.rows
			}
		}
	}
	if best == nil {
		if p.by != nil {
			p.by, p.cols, p.rows = nil, 0, 0
			if s.cfg.SizePane != nil {
				s.cfg.SizePane(pane, 0, 0)
			}
		}
		return
	}
	if p.by == best && p.cols == cols && p.rows == rows {
		return
	}
	p.by, p.cols, p.rows = best, cols, rows
	if s.cfg.SizePane == nil && best == fresh && fresh.c.mayType() && cols == fresh.cols && rows == fresh.rows {
		return
	}
	if s.cfg.SizePane != nil {
		s.cfg.SizePane(pane, cols, rows)
		return
	}
	if err := best.sess.Resize(cols, rows); err != nil {
		s.onError(fmt.Errorf("serve: size a pane: %w", err))
	}
}

// SizedBy is, by pane, the client whose size each pane has now: those a
// client sets the size of, and none that has the served window's own.
func (s *Server) SizedBy() map[string]*Client {
	z := &s.sizes
	z.mu.Lock()
	defer z.mu.Unlock()
	out := map[string]*Client{}
	for pane, p := range z.panes {
		if p.by != nil {
			out[pane] = p.by.c
		}
	}
	return out
}
