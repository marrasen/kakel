package serve

import (
	"encoding/json"
	"errors"
	"io"
	"slices"
	"sync"

	"github.com/marrasen/kakel/jail"
	"golang.org/x/crypto/ssh"
)

// Scope is what a client held to one may reach: the panes it names, by
// the IDs the Opens give them, the folders it names, and nothing else.
// It is refused new shells, tunnels, the files of this machine and the
// machines it reaches, logs, the clipboard, starting a program again
// and letting go of a machine, and it is not told the machines and
// folders this window reaches. Anything added later is refused to it
// too, until it is opened on purpose.
//
// Type says it may type into those panes and set their size. Without
// it the client only watches: what it types and the sizes it asks for
// are dropped, and it is told so in what it is sent.
//
// Folders are what it reaches of this machine's files, each by its
// name at the top of a file session and no further: see package jail.
// With none, a file session is refused it.
//
// A client with no scope reaches everything, as every client did before
// scopes.
type Scope struct {
	Panes   []string
	Type    bool
	Folders []Folder
}

// Folder is one folder a scoped client reaches, by the name it has at
// the top of the client's file session, and what it may do there.
type Folder = jail.Folder

// clone is a copy of sc that shares nothing with it, nil for nil.
func (sc *Scope) clone() *Scope {
	if sc == nil {
		return nil
	}
	return &Scope{Panes: slices.Clone(sc.Panes), Type: sc.Type, Folders: slices.Clone(sc.Folders)}
}

// has reports whether sc names pane id.
func (sc *Scope) has(id string) bool {
	return sc != nil && id != "" && slices.Contains(sc.Panes, id)
}

// equal reports whether two scopes say the same.
func (sc *Scope) equal(other *Scope) bool {
	if sc == nil || other == nil {
		return sc == other
	}
	return sc.Type == other.Type && slices.Equal(sc.Panes, other.Panes) && slices.Equal(sc.Folders, other.Folders)
}

// errNotShared is why a pane cut off from a client went: it left the
// client's scope.
var errNotShared = errors.New("this pane is no longer shared with you")

// notShared is what a scoped client is told when it asks for what it
// may not have.
const notShared = "not shared with you"

// held is a client's scope and the panes it has attached to, which a
// change of scope may cut off.
type held struct {
	mu sync.Mutex
	// scope is what the client may reach, nil for everything. It is
	// replaced whole, never changed in place, so a copy read under mu
	// can be used after.
	scope *Scope
	// attached are the panes the client is in, each with how to cut it
	// off.
	attached map[*attachment]struct{}
	// waiting says the client of a share waits to be let in, held to
	// nothing meanwhile.
	waiting bool
	// unnamed says it waits to say who it is, as a Named share wants.
	unnamed bool

	// typeMu is held to read while what the client types is handed to a
	// pane's lane, and to write while its scope changes, so nothing it
	// typed is handed over once it may only watch.
	typeMu sync.RWMutex
	// kept is the last key the client handed over with Keep.
	kept ssh.PublicKey
	// sizeBy is who sets the size of the panes the client is in.
	sizeBy SizeBy

	// filesMu orders what the client's jail is set to, and holds it.
	filesMu sync.Mutex
	// files are the folders of its scope, as its file sessions reach
	// them: made as it opens its first, and kept to its scope from then
	// on. party is what all of them have of it. ended says the client
	// has gone, and no jail is made again.
	files *jail.Jail
	party *jail.Party
	ended bool
}

// attachment is one channel a client has open on a pane.
type attachment struct {
	pane string
	cut  func()
	// drop throws away what the client typed that the pane has not
	// taken yet, once it may only watch. nil where nothing is held.
	drop func()
}

// ownsAll reports whether c reaches the whole of this kakel by a key let in to it, rather than through a share.
func (c *Client) ownsAll() bool {
	return c != nil && c.Share() == "" && c.scopeOf() == nil
}

// scopeOf is the scope a client is held to, nil for one that may reach
// everything.
func (c *Client) scopeOf() *Scope {
	if c == nil {
		return nil
	}
	c.held.mu.Lock()
	defer c.held.mu.Unlock()
	return c.held.scope
}

// Scope is the scope the client is held to, nil for none.
func (c *Client) Scope() *Scope {
	return c.scopeOf().clone()
}

// mayType reports whether what the client types and the sizes it asks
// for reach the program: always, unless its scope says it only watches.
// Asked on every write, so a scope changed to Watch stops the keys at
// once.
func (c *Client) mayType() bool {
	sc := c.scopeOf()
	return sc == nil || sc.Type
}

// attach records that the client is in pane, to be cut off with cut if
// the pane leaves its scope. It reports false, recording nothing, when
// the pane is not in the scope now: the scope may have changed since the
// channel was let through. The returned func forgets it again. A client
// with no scope is always in, and nothing is recorded for it.
func (c *Client) attach(pane string, cut func()) (bool, func()) {
	return c.attachTyping(pane, cut, nil)
}

// attachTyping is attach for a channel that holds what the client typed
// before it reaches the program: drop throws that away when the client's
// scope stops it typing.
func (c *Client) attachTyping(pane string, cut, drop func()) (bool, func()) {
	if c == nil || pane == "" {
		return true, func() {}
	}
	c.held.mu.Lock()
	defer c.held.mu.Unlock()
	sc := c.held.scope
	if sc == nil {
		// Nothing can cut off a client that reaches everything.
		return true, func() {}
	}
	if !sc.has(pane) {
		return false, func() {}
	}
	a := &attachment{pane: pane, cut: cut, drop: drop}
	if c.held.attached == nil {
		c.held.attached = map[*attachment]struct{}{}
	}
	c.held.attached[a] = struct{}{}
	return true, func() {
		c.held.mu.Lock()
		delete(c.held.attached, a)
		c.held.mu.Unlock()
	}
}

// SetScope holds client c to sc from now on, nil for everything.
//
// It takes effect at once: c's list of what is open is sent again with
// only what sc names, and a pane c is in that sc no longer names is cut
// off. A client that came in with no scope cannot be given one, nor one
// with a scope have it taken away: what it was told on the way in it
// already knows, so such a change is ignored and false returned. Nor is
// a client of a share that waits to be let in held to more: the user's
// answer does that.
func (s *Server) SetScope(c *Client, sc *Scope) bool {
	if c == nil {
		return false
	}
	sc = sc.clone()
	// Nothing is typed while it changes: see typeMu.
	c.held.typeMu.Lock()
	c.held.mu.Lock()
	if c.held.waiting {
		// Let in by the user's answer, and not before.
		c.held.mu.Unlock()
		c.held.typeMu.Unlock()
		return false
	}
	if (c.held.scope == nil) != (sc == nil) {
		c.held.mu.Unlock()
		c.held.typeMu.Unlock()
		return false
	}
	if c.held.scope.equal(sc) {
		c.held.mu.Unlock()
		c.held.typeMu.Unlock()
		return true
	}
	c.held.scope = sc
	var cut, drop []func()
	for a := range c.held.attached {
		switch {
		case !sc.has(a.pane):
			cut = append(cut, a.cut)
			delete(c.held.attached, a)
		case !sc.Type && a.drop != nil:
			drop = append(drop, a.drop)
		}
	}
	c.held.mu.Unlock()
	for _, f := range cut {
		f()
	}
	for _, f := range drop {
		f()
	}
	c.held.typeMu.Unlock()
	s.keepFolders(c)
	// The panes it is in, and so those it sizes, may have changed.
	s.sizes.reconsiderClient(s, c)
	s.sayAgain(c)
	return true
}

// filtered is snap as a client held to sc may see it: only the panes in
// its scope, none of the window's machines or folders, and whether it
// only watches.
func (sc *Scope) filtered(snap Snapshot) Snapshot {
	// What the window calls itself is the network's business: a guest
	// is told the share's name.
	out := Snapshot{Run: snap.Run, Going: snap.Going, Watch: !sc.Type}
	for _, o := range snap.Open {
		if sc.has(o.ID) {
			// What this window knows the machine by is its own business:
			// the client has no machines to name it back with. Whose
			// window it stands in is too.
			o.HostID, o.Phone = "", ""
			out.Open = append(out.Open, o)
		}
	}
	if out.Open == nil {
		// Said as an empty list rather than none, as a window with
		// nothing open says it.
		out.Open = []Open{}
	}
	// Its folders by the names it reaches them by, and no further: where
	// they are on this machine is this window's own business.
	for _, f := range sc.Folders {
		if f.May != jail.None {
			out.Shared = append(out.Shared, SharedFolder{Name: f.Name, May: f.May})
		}
	}
	return out
}

// lineFor is the control line watcher w is sent for snap, whose line for
// an unscoped client is full.
func lineFor(w *watcher, snap Snapshot, full []byte) ([]byte, error) {
	w.client.held.mu.Lock()
	sc, waiting := w.client.held.scope, w.client.held.waiting
	w.client.held.mu.Unlock()
	if sc == nil && w.client.Phone.Name == "" {
		return full, nil
	}
	if sc == nil {
		// A phone's browser is told the phone's name, and nobody else is.
		snap.Phone = w.client.Phone.Name
		line, err := json.Marshal(snap)
		if err != nil {
			return nil, err
		}
		return append(line, '\n'), nil
	}
	out := sc.filtered(snap)
	if waiting {
		// Nothing of the window, not even its name, until it is let in.
		out = Snapshot{Run: snap.Run, Open: []Open{}, Watch: true, Waiting: true}
	}
	line, err := json.Marshal(out)
	if err != nil {
		return nil, err
	}
	return append(line, '\n'), nil
}

// scopeLets reports whether a client held to sc may open nch: the
// control channel, an attach to a pane in its scope or screens of one,
// and a file session
// on this machine when it has folders, which reaches those folders
// alone. Nothing else.
func scopeLets(sc *Scope, nch ssh.NewChannel) bool {
	switch nch.ChannelType() {
	case chanControl:
		return true
	case chanFiles:
		if len(sc.Folders) == 0 {
			return false
		}
		// The machine served, and no other it reaches: no payload, or
		// one that names none.
		var want openFiles
		if len(nch.ExtraData()) == 0 {
			return true
		}
		return ssh.Unmarshal(nch.ExtraData(), &want) == nil && want.Host == ""
	case chanScreens:
		var want openScreens
		return ssh.Unmarshal(nch.ExtraData(), &want) == nil && sc.has(want.ID)
	case SessionChannel, AttachInChannel:
		var want openSession
		if ssh.Unmarshal(nch.ExtraData(), &want) != nil || want.Attach == "" {
			return false // a new shell
		}
		return sc.has(want.Attach)
	}
	return false
}

// watchSize is the size a client that only watches attaches to pane id
// at: the size the pane is now, as the Opens say, so watching does not
// resize it. It is the size asked for when the Opens give none.
func (s *Server) watchSize(id string, cols, rows uint32) (uint32, uint32) {
	if s.cfg.Opens == nil {
		return cols, rows
	}
	for _, o := range s.cfg.Opens().Open {
		if o.ID == id && o.HasScreen() {
			return uint32(o.Cols), uint32(o.Rows)
		}
	}
	return cols, rows
}

// typed is where what a client types goes: into the program while it
// may type, and nowhere while it only watches. Typing in a pane it is
// attached to takes the pane's size for it, claim, when it sets sizes.
type typed struct {
	c     *Client
	into  io.Writer
	s     *Server
	claim *claim
}

func (t typed) Write(p []byte) (int, error) {
	if !t.c.mayType() {
		return len(p), nil
	}
	// A guest's typing is read at its limits' pace, as in screens.
	t.c.typedFrame(len(p))
	if t.claim != nil && len(p) > 0 {
		t.s.typed(t.claim)
	}
	return t.into.Write(p)
}
