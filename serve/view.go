package serve

import (
	"bytes"
	"encoding/json"
	"fmt"
	"slices"
	"sync"

	"golang.org/x/crypto/ssh"
)

// The two-way part of the control channel: what the served window says
// of how it stands besides what it has open (where its user is, its
// layout and theme, who sets the size), and what a client says of
// itself (the pane it is in, or that it follows, and the panes it
// shows). See the requests in wire.go.

// SizeBy is who sets the size of the panes a client is in.
type SizeBy int

const (
	// SizeByClient: the clients in a pane set its size, whichever of them
	// last took it: by attaching to it, or by typing in it. A client that
	// only watches never does. It is the default, as whoever shares wants
	// the other to see what is shared.
	SizeByClient SizeBy = iota
	// SizeByHost: the pane keeps the size the served window's layout
	// gives it, and the clients see it at that size.
	SizeByHost
)

// wire is by as sizeBySaid says it.
func (by SizeBy) wire() string {
	if by == SizeByHost {
		return sizeByHost
	}
	return sizeByClient
}

// said is what a client said of itself down the control channel.
type said struct {
	mu sync.Mutex
	// in is the pane it is in, "" for none said, and follow says it
	// follows the served window's user instead.
	in     string
	follow bool
	// shown are the panes it has on screen, once known says it has said.
	shown []string
	known bool
	// guest and about are who it said it is, with Window.Join, as a
	// caller to a Named share.
	guest, about string
}

// Other is the version the client's kakel says it is: Protocol 0 for one
// from before there were numbers.
func (c *Client) Other() Version {
	if c == nil {
		return Version{}
	}
	return c.other
}

// In is the pane the client last said it is in, and whether it follows
// the served window's user instead. A pane outside the client's scope
// is never said.
func (c *Client) In() (pane string, follows bool) {
	if c == nil {
		return "", false
	}
	c.said.mu.Lock()
	pane, follows = c.said.in, c.said.follow
	c.said.mu.Unlock()
	if sc := c.scopeOf(); sc != nil && !sc.has(pane) {
		pane = ""
	}
	return pane, follows
}

// Shown are the panes the client last said it has on screen, of those
// in its scope, and whether it has said. A client of an older build
// never says.
func (c *Client) Shown() ([]string, bool) {
	if c == nil {
		return nil, false
	}
	c.said.mu.Lock()
	shown, known := slices.Clone(c.said.shown), c.said.known
	c.said.mu.Unlock()
	if sc := c.scopeOf(); sc != nil {
		shown = slices.DeleteFunc(shown, func(id string) bool { return !sc.has(id) })
	}
	return shown, known
}

// shows reports whether the client has pane on screen, as far as it has
// said: one that never said shows every pane it is in.
func (c *Client) shows(pane string) bool {
	c.said.mu.Lock()
	defer c.said.mu.Unlock()
	return !c.said.known || slices.Contains(c.said.shown, pane)
}

// SizeBy is who sets the size of the panes the client is in.
func (c *Client) SizeBy() SizeBy {
	if c == nil {
		return SizeByClient
	}
	c.held.mu.Lock()
	defer c.held.mu.Unlock()
	return c.held.sizeBy
}

// SetSizeBy changes who sets the size of the panes client c is in, at
// once: a pane it sets the size of goes to another client or back to
// this window, or comes to it, and it is told.
func (s *Server) SetSizeBy(c *Client, by SizeBy) {
	if c == nil {
		return
	}
	c.held.mu.Lock()
	same := c.held.sizeBy == by
	c.held.sizeBy = by
	c.held.mu.Unlock()
	if same {
		return
	}
	s.sizes.reconsiderClient(s, c)
	s.publishing.Lock()
	defer s.publishing.Unlock()
	for _, w := range s.watchers() {
		if w.client == c {
			s.sayView(w, reqSizeBy)
		}
	}
}

// view is what the served window last said of how it stands, besides
// what it has open. Under Server.publishing.
type view struct {
	// shares are the share views set, by share.
	shares    map[string]ShareView
	focus     string
	layout    []WindowLayout
	hasLayout bool
	theme     string
}

// SetFocus says which pane this window's user is in, "" for none, to
// every client: to a scoped client only while it is one of its own, and
// to a client of a share with a ShareView, its view's Focus instead.
func (s *Server) SetFocus(pane string) {
	s.publishing.Lock()
	defer s.publishing.Unlock()
	if s.view.focus == pane {
		return
	}
	s.view.focus = pane
	s.sayViewAll(reqFocus)
}

// SetLayout says how this window's panes stand, to every client: to a
// scoped client only its own panes, in the windows that hold them.
func (s *Server) SetLayout(layout []WindowLayout) {
	s.publishing.Lock()
	defer s.publishing.Unlock()
	if s.view.hasLayout && sameLayout(s.view.layout, layout) {
		return
	}
	s.view.layout, s.view.hasLayout = cloneLayout(layout), true
	s.sayViewAll(reqLayout)
}

// ForgetLayout drops what SetLayout said last, as it is no longer kept
// up with: a client that arrives is told how the panes stand once it is
// said again, and not how they stood when the last one left.
func (s *Server) ForgetLayout() {
	s.publishing.Lock()
	defer s.publishing.Unlock()
	s.view.layout, s.view.hasLayout = nil, false
}

// SetTheme says this window's theme, as it writes it, to every client.
// serve does not read it. One larger than mostTheme is not sent.
func (s *Server) SetTheme(theme []byte) {
	if len(theme) > mostTheme {
		s.onError(fmt.Errorf("serve: the theme is %d bytes, over the %d it may be", len(theme), mostTheme))
		return
	}
	s.publishing.Lock()
	defer s.publishing.Unlock()
	if s.view.theme == string(theme) {
		return
	}
	s.view.theme = string(theme)
	s.sayViewAll(reqTheme)
}

// sayViewAll says one part of the view to every client. Under
// s.publishing.
func (s *Server) sayViewAll(kind string) {
	for _, w := range s.watchers() {
		s.sayView(w, kind)
	}
}

// sayView leaves one part of the view for watcher w to say, as its
// client may see it: nothing to a client that waits to be let in.
// Under s.publishing.
func (s *Server) sayView(w *watcher, kind string) {
	w.client.held.mu.Lock()
	sc, waiting, by := w.client.held.scope, w.client.held.waiting, w.client.held.sizeBy
	w.client.held.mu.Unlock()
	var payload []byte
	if kind == reqWait {
		// The one thing said to a client that waits: what for.
		payload = s.waitPayload(w.client, waiting)
		if payload == nil {
			return
		}
	} else if waiting {
		return
	}
	switch kind {
	case reqWait:
	case reqShareView:
		if payload = s.shareViewPayload(w.client, sc); payload == nil {
			return
		}
	case reqFocus:
		focus := s.view.focus
		if v, ok := s.view.shares[w.client.Share()]; ok {
			// Its own window's, of a share that says it.
			focus = v.Focus
		}
		if sc != nil && !sc.has(focus) {
			focus = ""
		}
		payload = ssh.Marshal(focusSaid{Pane: focus})
	case reqLayout:
		if !s.view.hasLayout {
			return
		}
		raw, err := json.Marshal(layoutFor(sc, sc == nil && w.client.Share() == "", s.view.layout))
		if err != nil || len(raw) > mostLayout {
			s.onError(fmt.Errorf("serve: say how the panes stand: the layout is too large, or %v", err))
			return
		}
		payload = ssh.Marshal(layoutSaid{JSON: string(raw)})
	case reqTheme:
		if s.view.theme == "" {
			return
		}
		payload = ssh.Marshal(themeSaid{Theme: s.view.theme})
	case reqSizeBy:
		payload = ssh.Marshal(sizeBySaid{By: by.wire()})
	default:
		return
	}
	if old, ok := w.said[kind]; ok && bytes.Equal(old, payload) {
		return
	}
	if w.said == nil {
		w.said = map[string][]byte{}
	}
	w.said[kind] = payload
	w.putReq(kind, payload)
}

// sayViewFirst says the whole view to a watcher, as it arrives or is let
// in or its scope changes. Under s.publishing.
func (s *Server) sayViewFirst(w *watcher) {
	for _, kind := range viewOrder {
		s.sayView(w, kind)
	}
}

// viewOrder is the order the parts of the view are written in: who sets
// the size, and the theme to draw them in, before how the panes stand,
// and that before where the user is in them. A client shown the panes
// knows already what to draw them in.
var viewOrder = []string{reqWait, reqSizeBy, reqTheme, reqShareView, reqLayout, reqFocus}

// hear reads what client c says down its control channel until it
// stops. What it does not know is refused, if it asks for an answer.
func (s *Server) hear(c *Client, reqs <-chan *ssh.Request) {
	for req := range reqs {
		ok := s.mayAsk(c) && s.heard(c, req)
		if req.WantReply {
			_ = req.Reply(ok, nil)
		}
	}
}

// arranged carries out reqArrange from client c, reporting whether it was arranged.
func (s *Server) arranged(c *Client, req *ssh.Request) bool {
	if s.cfg.Arrange == nil || !c.ownsAll() {
		return false
	}
	var said arrangeSaid
	if ssh.Unmarshal(req.Payload, &said) != nil {
		return false
	}
	wins, err := readLayout("[" + said.JSON + "]")
	if err != nil || len(wins) != 1 || len(said.JSON)+len(said.Known) > mostLayout || len(said.By) > mostID {
		return false
	}
	var known []string
	if json.Unmarshal([]byte(said.Known), &known) != nil {
		return false
	}
	if err := s.cfg.Arrange(wins[0].Window, wins[0].Root, known, said.By); err != nil {
		s.onError(fmt.Errorf("serve: arrange window %d as a client asked: %w", wins[0].Window, err))
		return false
	}
	return true
}

// ended carries out reqEnd from client c, reporting whether the pane was closed.
func (s *Server) ended(c *Client, req *ssh.Request) bool {
	if s.cfg.EndPane == nil || !c.ownsAll() {
		return false
	}
	var said endSaid
	if ssh.Unmarshal(req.Payload, &said) != nil || said.Pane == "" || len(said.Pane) > mostID {
		return false
	}
	if err := s.cfg.EndPane(said.Pane); err != nil {
		s.onError(fmt.Errorf("serve: close pane %s as a client asked: %w", said.Pane, err))
		return false
	}
	return true
}

// renamed carries out reqRename from client c, reporting whether the window was renamed.
func (s *Server) renamed(c *Client, req *ssh.Request) bool {
	if s.cfg.RenameWindow == nil || !c.ownsAll() {
		return false
	}
	var said renameSaid
	if ssh.Unmarshal(req.Payload, &said) != nil || len(said.Name) > mostWindowName {
		return false
	}
	if err := s.cfg.RenameWindow(int(said.Window), said.Name); err != nil {
		s.onError(fmt.Errorf("serve: rename window %d as a client asked: %w", said.Window, err))
		return false
	}
	return true
}

// heard takes one thing client c said, reporting whether it was one
// this kakel knows and could read.
func (s *Server) heard(c *Client, req *ssh.Request) bool {
	switch req.Type {
	case reqArrange:
		return s.arranged(c, req)
	case reqEnd:
		return s.ended(c, req)
	case reqRename:
		return s.renamed(c, req)
	case reqIn:
		var in inSaid
		if ssh.Unmarshal(req.Payload, &in) != nil || len(in.Pane) > mostID {
			return false
		}
		if sc := c.scopeOf(); sc != nil && !sc.has(in.Pane) {
			// Not one of its own: kept as none, so a pane that comes into
			// its scope later is not said to be where it was.
			in.Pane = ""
		}
		c.said.mu.Lock()
		c.said.in, c.said.follow = in.Pane, in.Follow
		c.said.mu.Unlock()
	case reqShown:
		var sh shownSaid
		var shown []string
		if ssh.Unmarshal(req.Payload, &sh) != nil || json.Unmarshal([]byte(sh.JSON), &shown) != nil {
			return false
		}
		if len(shown) > mostShown || slices.ContainsFunc(shown, func(id string) bool { return len(id) > mostID }) {
			return false
		}
		c.said.mu.Lock()
		c.said.shown, c.said.known = shown, true
		c.said.mu.Unlock()
		// A pane put away gives up its size, and one brought back may
		// take it.
		s.sizes.reconsiderClient(s, c)
	default:
		return false
	}
	if s.cfg.OnSaid != nil {
		s.cfg.OnSaid(c)
	}
	return true
}

// sameLayout reports whether two layouts say the same.
func sameLayout(a, b []WindowLayout) bool {
	return slices.EqualFunc(a, b, func(x, y WindowLayout) bool {
		return x.Window == y.Window && x.Room == y.Room && x.Cell == y.Cell && x.Title == y.Title && x.GuestTitle == y.GuestTitle && x.Name == y.Name && x.Mirror == y.Mirror && x.By == y.By && sameNode(x.Root, y.Root)
	})
}

func sameNode(a, b *Node) bool {
	if a == nil || b == nil {
		return a == b
	}
	return a.ID == b.ID && a.Kind == b.Kind && a.Share == b.Share && a.Front == b.Front &&
		slices.EqualFunc(a.Kids, b.Kids, sameNode)
}

// cloneLayout copies a layout whole, so the caller may change its own.
func cloneLayout(layout []WindowLayout) []WindowLayout {
	if layout == nil {
		return nil
	}
	out := make([]WindowLayout, len(layout))
	for i, w := range layout {
		w.Root = w.Root.clone()
		out[i] = w
	}
	return out
}

func (n *Node) clone() *Node {
	if n == nil {
		return nil
	}
	out := *n
	out.Kids = make([]*Node, len(n.Kids))
	for i, k := range n.Kids {
		out.Kids[i] = k.clone()
	}
	if len(out.Kids) == 0 {
		out.Kids = nil
	}
	return &out
}
