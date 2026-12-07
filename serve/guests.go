package serve

import (
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"slices"
	"strings"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/marrasen/kakel/jail"
)

// What a guest of a window shared by a link needs of a share, besides
// what every client has: to say who it is before it is asked about, to
// leave for good, to be told what it waits for, and to be told what the
// share shows of itself that a kakel draws for itself (the host's name,
// each pane's title and icon, what an agent asks, the shared folder).

// namedProtocol is the first protocol that says who it is, to a Named
// share, and is told what it waits for and the share's view.
const namedProtocol = 3

// What a client waits for, as reqWait says.
const (
	// WaitName: for the caller to say who it is, with Window.Join.
	WaitName = "name"
	// WaitHost: for the user to let it in.
	WaitHost = "host"
)

// More reasons a client is sent away, as Window.Going says them.
const (
	// GoingUpdate says the caller's kakel is too old for the share: it
	// cannot say who it is, which the share wants. It is for the caller
	// to update.
	GoingUpdate = "update"
	// GoingLeft says the caller said it goes for good.
	GoingLeft = "left"
)

// ShareView is what a share shows of itself to its clients, as the page
// of a window shared by a link draws it. The served window sets it with
// SetShareView. serve reads none of it but the panes' IDs, which it
// holds each client to its scope by.
type ShareView struct {
	// Host is who shares it.
	Host string `json:"host,omitempty"`
	// Panes are the panes, every kind, a client is shown of the window,
	// as it may see them.
	Panes []PaneView `json:"panes,omitempty"`
	// Files is what a client may do with the share's folder, Folder what
	// the folder is called, and Folders a count of the folders shared,
	// to tell one from another of the same name.
	Files   jail.May `json:"files,omitempty"`
	Folder  string   `json:"folder,omitempty"`
	Folders uint32   `json:"folders,omitempty"`
	// AwayFor is how long the share keeps a seat for a client whose
	// connection was lost: 0 for serve's own AwayFor, below 0 until the
	// share ends.
	AwayFor time.Duration `json:"awayFor,omitempty"`
	// Lasting says a client may keep the key it comes back with past a
	// browser's tab.
	Lasting bool `json:"lasting,omitempty"`
	// Focus is the pane the share's host is in, "" for none: of the
	// window the share is of, where several shares are each of their own
	// window on one server. A share with a view says it to its clients
	// in place of what SetFocus says. It goes as the focus does, not in
	// the view.
	Focus string `json:"-"`
}

// PaneView is one pane of a ShareView.
type PaneView struct {
	ID    string `json:"id"`
	Title string `json:"title,omitempty"`
	// Kind is "terminal" for one a client is shown, "files" for a Files
	// pane, and "other" for one that stands in the layout and is not
	// shared.
	Kind string `json:"kind"`
	// Icon names the picture it has in the served window.
	Icon string `json:"icon,omitempty"`
	// Cols and Rows are a terminal's size.
	Cols int `json:"cols,omitempty"`
	Rows int `json:"rows,omitempty"`
	// Ended says its program has ended.
	Ended bool `json:"ended,omitempty"`
	// Asking is what the served window's agent waits to have typed in
	// it, while it waits.
	Asking string `json:"asking,omitempty"`
	// HostSized says no client sets its size: something else does.
	HostSized bool `json:"hostSized,omitempty"`
	// Folder is where a Files pane is inside the share's folder, as
	// "/Reports", "" for elsewhere.
	Folder string `json:"folder,omitempty"`
}

// SetShareView says what the share named id shows of itself, to each of
// its clients that is in: to each only the panes in its scope.
func (s *Server) SetShareView(id string, v ShareView) {
	s.publishing.Lock()
	defer s.publishing.Unlock()
	if s.view.shares == nil {
		s.view.shares = map[string]ShareView{}
	}
	s.view.shares[id] = v
	for _, w := range s.watchers() {
		if w.client.Share() == id {
			s.sayView(w, reqShareView)
			s.sayView(w, reqFocus)
		}
	}
}

// shareViewPayload is the share view client c is told, held to sc, nil
// for none. Under s.publishing.
func (s *Server) shareViewPayload(c *Client, sc *Scope) []byte {
	v, ok := s.view.shares[c.Share()]
	if !ok {
		return nil
	}
	if sc != nil {
		v.Panes = slices.DeleteFunc(slices.Clone(v.Panes), func(p PaneView) bool { return !sc.has(p.ID) })
	}
	raw, err := json.Marshal(v)
	if err != nil || len(raw) > mostShareView {
		s.onError(fmt.Errorf("serve: say what the share shows: it is too large, or %v", err))
		return nil
	}
	return ssh.Marshal(shareViewSaid{JSON: string(raw)})
}

// waitPayload is what client c is told it waits for, nil for a client of
// an older build, which is never told, or one that is not a share's.
func (s *Server) waitPayload(c *Client, waiting bool) []byte {
	if c.other.Protocol < namedProtocol || c.seat == nil {
		return nil
	}
	what := ""
	if waiting {
		what = WaitHost
		c.held.mu.Lock()
		if c.held.unnamed {
			what = WaitName
		}
		c.held.mu.Unlock()
	}
	return ssh.Marshal(waitSaid{For: what})
}

// sayWait tells c's control channels what it waits for now.
func (s *Server) sayWait(c *Client) {
	s.publishing.Lock()
	defer s.publishing.Unlock()
	for _, w := range s.watchers() {
		if w.client == c {
			s.sayView(w, reqWait)
		}
	}
}

// Guest is who the client said it is, with Window.Join, as a caller to a
// Named share: "" for one that has not said.
func (c *Client) Guest() (name, about string) {
	if c == nil {
		return "", ""
	}
	c.said.mu.Lock()
	defer c.said.mu.Unlock()
	return c.said.guest, c.said.about
}

// errNamed is what a caller that may not say who it is is told.
var errNamed = errors.New("nothing here waits for who you are")

// named takes who client c says it is: its seat is asked about, or let
// in, as its share says. Saying again once said changes nothing.
func (s *Server) named(c *Client, payload []byte) error {
	var n nameSaid
	if err := ssh.Unmarshal(payload, &n); err != nil {
		return errors.New("that could not be read")
	}
	name, about := jail.Plain(n.Name, mostGuestName), jail.Plain(n.About, mostGuestAbout)
	if name == "" {
		return errors.New("a name is needed")
	}
	s.mu.Lock()
	st := c.seat
	switch {
	case st == nil || st.over || st.client != c:
		s.mu.Unlock()
		return errNamed
	case st.named:
		s.mu.Unlock()
		return nil
	}
	if st.link != "" {
		// Spent now, and not before: a caller that opened the link and
		// went has not used it.
		if why := s.spendLinkLocked(st.link); why != "" {
			// Its reason noted under the lock, as everywhere a seat ends,
			// so a Close at the same moment tells it this.
			g := s.sendingAwayLocked(s.endSeatLocked(st, why), why)
			s.mu.Unlock()
			s.sendAway(g.c, g.why)
			return errors.New("that link has been used, or has run out")
		}
		st.link = ""
	}
	st.named, st.guest, st.about = true, name, about
	c.held.mu.Lock()
	c.held.unnamed = false
	c.held.mu.Unlock()
	c.said.mu.Lock()
	c.said.guest, c.said.about = name, about
	c.said.mu.Unlock()
	sh := s.shareLocked(st.share)
	ask := sh != nil && sh.Ask
	if ask {
		// The time to answer runs from now.
		s.askEndLocked(st, s.askFor())
		s.beginAskLocked(st, c)
	} else {
		st.allowed = true
		s.stopAskingLocked(st)
	}
	s.mu.Unlock()
	if ask {
		s.sayWait(c)
		return nil
	}
	s.letIn(c, false)
	return nil
}

// left ends client c's seat for good, as it says it goes.
func (s *Server) left(c *Client) error {
	s.mu.Lock()
	st := c.seat
	if st == nil || st.client != c {
		s.mu.Unlock()
		return errNamed
	}
	s.endSeatLocked(st, GoingLeft)
	s.mu.Unlock()
	return nil
}

// tooOldToSay reports whether c signed in to a share that waits for it
// to say who it is, which its kakel is too old to.
func (s *Server) tooOldToSay(c *Client) bool {
	if c.other.Protocol >= namedProtocol {
		return false
	}
	c.held.mu.Lock()
	defer c.held.mu.Unlock()
	return c.held.unnamed
}

// answerGuest answers what a share's guest asks of the connection as a
// whole, reporting whether it was one of those.
func (s *Server) answerGuest(c *Client, req *ssh.Request) bool {
	var err error
	switch req.Type {
	case reqName:
		err = s.named(c, req.Payload)
	case reqLeave:
		err = s.left(c)
	default:
		return false
	}
	if req.WantReply {
		if err != nil {
			_ = req.Reply(false, []byte(err.Error()))
		} else {
			_ = req.Reply(true, nil)
		}
	}
	if req.Type == reqLeave && err == nil {
		s.sendAway(c, GoingLeft)
	}
	return true
}

// The client's side.

// WaitingFor is what this window waits for before it is let in: WaitName
// for it to say who it is, WaitHost for the other window's user, or ""
// for nothing, or for a window of an older build, which never says.
func (w *Window) WaitingFor() string {
	w.mu.Lock()
	defer w.mu.Unlock()
	if !w.waiting {
		return ""
	}
	return w.waitFor
}

// ShareView is what the share this window signed in to shows of itself,
// and whether it has said.
func (w *Window) ShareView() (ShareView, bool) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.shareView == nil {
		return ShareView{}, false
	}
	v := *w.shareView
	v.Panes = slices.Clone(v.Panes)
	return v, true
}

// ErrCannotJoin is Join or Leave asked of a kakel too old to know them.
var ErrCannotJoin = errors.New("serve: that kakel is too old to be told who you are")

// Join says who this window is, to a share that waits for it to: name as
// the user gave it, about the program and the system it runs on.
func (w *Window) Join(name, about string) error {
	return w.askGuest(reqName, ssh.Marshal(nameSaid{Name: name, About: about}))
}

// Leave says this window goes for good: its seat ends, and the
// connection with it.
func (w *Window) Leave() error {
	return w.askGuest(reqLeave, nil)
}

// askGuest asks one of a guest's requests, and is what came of it.
func (w *Window) askGuest(kind string, payload []byte) error {
	if w.other.Protocol < namedProtocol {
		return ErrCannotJoin
	}
	ok, said, err := w.client.SendRequest(kind, true, payload)
	switch {
	case err != nil:
		return fmt.Errorf("serve: %s: %w", kind, err)
	case !ok && len(said) > 0:
		return fmt.Errorf("serve: %s", Plain(string(said)))
	case !ok:
		return ErrCannotJoin
	}
	return nil
}

// heardGuest takes what the other window says to a share's guest,
// reporting whether it was one of those, and ok whether it could be
// read.
func (w *Window) heardGuest(req *ssh.Request) (known, ok bool) {
	switch req.Type {
	case reqWait:
		var wait waitSaid
		if ssh.Unmarshal(req.Payload, &wait) != nil || len(wait.For) > mostID {
			return true, false
		}
		w.mu.Lock()
		w.waitFor = wait.For
		w.mu.Unlock()
	case reqShareView:
		var said shareViewSaid
		var v ShareView
		if ssh.Unmarshal(req.Payload, &said) != nil || len(said.JSON) > mostShareView ||
			json.Unmarshal([]byte(said.JSON), &v) != nil {
			return true, false
		}
		w.mu.Lock()
		w.shareView = &v
		w.mu.Unlock()
	default:
		return false, false
	}
	return true, true
}

// A kakel from before serve carried links, opening a link, speaks the
// protocol of package guest, which is gone: it says "SSH-2.0-kakel_1".
// Only a LinkDoor's callers are listened for so: only a link reaches
// one of those.
// It checks the host's number only once it has signed in, and calls any
// sign-in refused a link that is not valid. So it is let sign in, to
// nothing, and told a number newer than its own: it tells its user the
// host runs a newer kakel, and offers the link in a browser, which runs
// this one's page.

// oldGuestStart is how such a kakel begins to call itself, and
// oldGuestNewer the number it is told, newer than any it speaks.
const (
	oldGuestStart = "SSH-2.0-kakel_"
	oldGuestNewer = "SSH-2.0-kakel_2"
)

// oldGuestExt marks such a sign-in: it reaches nothing.
const oldGuestExt = "kakel-old-guest"

// oldGuestFor is how long such a connection is kept, for it to read the
// number and hang up itself.
const oldGuestFor = 10 * time.Second

// mostVersionLine is the longest version line SSH allows.
const mostVersionLine = 255

// peekedConn is a connection whose version line is read on a goroutine
// of its own, and given back to whoever reads it first. No deadline is
// set on the connection for it: on a relay's stream, a read deadline
// that passes ends the stream for good.
type peekedConn struct {
	net.Conn
	// done is closed once the line has been read, or the reading of it
	// failed with err. first is what is left of it to give back.
	done  chan struct{}
	first []byte
	err   error
}

// readLine reads the version line, a byte at a time so as to read
// nothing past it.
func (p *peekedConn) readLine() {
	defer close(p.done)
	b := make([]byte, 1)
	for len(p.first) < mostVersionLine {
		n, err := p.Conn.Read(b)
		if err != nil {
			p.err = err
			return
		}
		if n == 0 {
			continue
		}
		p.first = append(p.first, b[0])
		if b[0] == '\n' {
			return
		}
	}
}

func (p *peekedConn) Read(b []byte) (int, error) {
	<-p.done
	if len(p.first) > 0 {
		n := copy(b, p.first)
		p.first = p.first[n:]
		return n, nil
	}
	if p.err != nil {
		return 0, p.err
	}
	return p.Conn.Read(b)
}

// peekFor is how long a caller is given to say its version line before
// this end says its own: a kakel says it at once, and SSH lets a client
// wait for the server's first.
const peekFor = 300 * time.Millisecond

// peekVersion reads the version line the caller begins with, and gives a
// connection that reads it again. A caller that says none within peekFor
// is taken for no kakel of package guest's, which says it at once: the
// line is still read, and given back, whenever it comes.
func peekVersion(nc net.Conn) (net.Conn, string) {
	p := &peekedConn{Conn: nc, done: make(chan struct{})}
	go p.readLine()
	t := time.NewTimer(peekFor)
	defer t.Stop()
	select {
	case <-p.done:
		return p, strings.TrimRight(string(p.first), "\r\n")
	case <-t.C:
		return p, ""
	}
}

// isOldGuest reports whether a version line is a kakel speaking package
// guest's protocol.
func isOldGuest(line string) bool {
	return strings.HasPrefix(line, oldGuestStart)
}

// holdOldGuest keeps a connection of such a kakel, refusing everything,
// until it hangs up or oldGuestFor has gone.
func holdOldGuest(conn *ssh.ServerConn, chans <-chan ssh.NewChannel, reqs <-chan *ssh.Request) {
	go ssh.DiscardRequests(reqs)
	go func() {
		for nch := range chans {
			_ = nch.Reject(ssh.Prohibited, "update kakel, or open the link in a browser")
		}
	}()
	t := time.AfterFunc(oldGuestFor, func() { _ = conn.Close() })
	_ = conn.Wait()
	t.Stop()
}

// More reasons a caller is told, as it signs in to nothing.
const (
	// GoingUsed says the link has been used.
	GoingUsed = "used"
	// GoingExpired says the link ran out before it was used.
	GoingExpired = "expired"
	// GoingAway says the caller was away longer than its seat was kept.
	GoingAway = "away"
)

// A caller that signs in with a link that is spent, or comes back to a
// seat that has ended, is refused and told why, once it has proved the
// key: a refusal alone says only that the key is not known, and the
// guest's page says which it was. The why goes in an SSH banner, which
// Dial reads into a *GoneError.

// goneError is a sign-in to something gone, and why.
type goneError struct{ why string }

func (e *goneError) Error() string { return "serve: gone: " + e.why }

// goneExt marks such a sign-in, with why, until the key is proved.
const goneExt = "kakel-gone"

// goneBanner begins the banner that says why.
const goneBanner = "kakel-gone: "

// GoneError is a sign-in refused because what it is for is gone: Why is
// GoingUsed or GoingExpired for a link, or why the seat a caller came
// back to ended, as a Going says it.
type GoneError struct{ Why string }

func (e *GoneError) Error() string { return "serve: that place is gone: " + e.Why }

// mostEndedKeys is how many keys of ended seats are kept, to say why.
const mostEndedKeys = 1024

// endedKeysLocked notes why st ends, for each key that brought it back.
func (s *Server) endedKeysLocked(st *seat, why string) {
	if why == "" {
		why = GoingStopped
	}
	if s.cfg.OnSeatEnd != nil {
		go s.cfg.OnSeatEnd(st.share, why)
	}
	if s.endedWhy == nil {
		s.endedWhy = map[string]string{}
	}
	for _, k := range append(append([]string{st.signed}, st.keys...), st.lasting...) {
		if k == "" {
			continue
		}
		if len(s.endedWhy) >= mostEndedKeys {
			// Any one: the oldest are no more worth keeping than the rest.
			for old := range s.endedWhy {
				delete(s.endedWhy, old)
				break
			}
		}
		s.endedWhy[k] = why
	}
}

// EndShare ends every seat in the share named id, those away too, and
// sends their clients away told why. The share stays, for SetShares to
// take away: a link to it lets a caller in again.
func (s *Server) EndShare(id, why string) {
	s.mu.Lock()
	var gone []*Client
	for st := range s.seats {
		if st.share == id {
			if c := s.endSeatLocked(st, why); c != nil {
				gone = append(gone, c)
			}
		}
	}
	s.mu.Unlock()
	for _, c := range gone {
		s.sendAway(c, why)
	}
}
