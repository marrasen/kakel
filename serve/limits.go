package serve

import (
	"context"
	"fmt"
	"sync"
	"time"

	"github.com/marrasen/kakel/internal/ratelimit"
)

// What the seat of a caller by a link or a code may do, so that a guest
// who is let in, and one who is not, can keep this machine no busier
// than somebody working would. The limits are the seat's, not its
// connection's: a guest who comes back to its seat finds them as it
// left them, rather than all of them again. A person of a share, and
// remote access, are held to none of it: their keys are known.
const (
	// Channels opened: all of a window's panes at once, and then a few
	// a second. One past it is hung up on.
	guestOpensBurst, guestOpensRate = 160, 8

	// Requests on the connection and its control channel: what a page
	// says as the guest moves about, and then a few a second. One past
	// it is hung up on.
	guestRequestsBurst, guestRequestsRate = 64, 4

	// Frames, and bytes of them, typed into panes: a paste of a
	// megabyte goes straight through. Past it the guest is read slower.
	guestFramesBurst, guestFramesRate = 400, 200
	guestBytesBurst, guestBytesRate   = 4 << 20, 1 << 20
)

// seatLimits is what a guest's seat may still do, whichever connection
// it is on.
type seatLimits struct {
	opens, requests, frames, bytes *ratelimit.Limit
}

func newSeatLimits() *seatLimits {
	return &seatLimits{
		opens:    ratelimit.New(guestOpensBurst, guestOpensRate),
		requests: ratelimit.New(guestRequestsBurst, guestRequestsRate),
		frames:   ratelimit.New(guestFramesBurst, guestFramesRate),
		bytes:    ratelimit.New(guestBytesBurst, guestBytesRate),
	}
}

// guestLimits is what one caller's connection may still do: its seat's
// limits.
type guestLimits struct {
	// ctx ends with the connection, for a wait to end with it.
	ctx context.Context
	*seatLimits
}

// limited says whether a client who signed in by via is held to
// guestLimits.
func limited(via Via) bool { return via == ViaLink || via == ViaCode }

// mayOpen takes one channel opened by c, reporting whether it may: one
// past its limit ends c's connection.
func (s *Server) mayOpen(c *Client) bool {
	if c.limits == nil || c.limits.opens.Try(1) {
		return true
	}
	s.tooMuch(c, "opened channels without end")
	return false
}

// mayAsk takes one request made by c, reporting whether it may: one past
// its limit ends c's connection.
func (s *Server) mayAsk(c *Client) bool {
	if c.limits == nil || c.limits.requests.Try(1) {
		return true
	}
	s.tooMuch(c, "made requests without end")
	return false
}

// typedFrame waits until c may have a frame of n bytes read, past its
// limit: it is read slower, and not hung up on.
func (c *Client) typedFrame(n int) {
	if c.limits == nil {
		return
	}
	c.limits.frames.Wait(c.limits.ctx, 1)
	c.limits.bytes.Wait(c.limits.ctx, float64(n))
}

// tooMuch ends the connection of c, which did more than it may, saying
// why to the log: the host is not troubled with it, and the caller, who
// is no page of this kakel's, is told nothing.
func (s *Server) tooMuch(c *Client, what string) {
	who := c.Name
	if who == "" {
		who = "a guest"
	}
	s.onError(fmt.Errorf("serve: %s at %s was disconnected: it %s", who, c.Addr, what))
	_ = c.Close()
}

// pacedFit takes the sizes a guest asks of a pane it is in at the pace
// [Server.fitPace] keeps for the pane: the last size asked, once the pace
// lets it, and the ones between dropped.
type pacedFit struct {
	srv *Server
	id  string
	cl  *claim

	mu         sync.Mutex
	cols, rows int
	due, done  bool
}

// ask notes the size the guest asks, to be taken now or once the pace
// lets it.
func (p *pacedFit) ask(cols, rows int) {
	p.mu.Lock()
	p.cols, p.rows = cols, rows
	due := p.due
	p.due = true
	p.mu.Unlock()
	if !due {
		p.now()
	}
}

// now takes the last size asked, when the pace lets it, or later.
func (p *pacedFit) now() {
	p.mu.Lock()
	done := p.done
	p.mu.Unlock()
	if done {
		return
	}
	if wait := p.srv.fitPace(p.id); wait > 0 {
		time.AfterFunc(wait, p.now)
		return
	}
	p.mu.Lock()
	cols, rows, done := p.cols, p.rows, p.done
	p.due = false
	p.mu.Unlock()
	if !done {
		p.srv.resized(p.cl, cols, rows)
	}
}

// stop drops a size still waiting, for a session that has ended.
func (p *pacedFit) stop() {
	p.mu.Lock()
	p.done = true
	p.mu.Unlock()
}
