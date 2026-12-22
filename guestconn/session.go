package guestconn

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/pkg/sftp"
	"golang.org/x/crypto/ssh"

	"github.com/marrasen/kakel/serve"
)

// Options is what a guest dials with.
type Options struct {
	// Secret is the link's.
	Secret Secret
	// Key is the guest's own: it comes back to the seat it has, if it
	// has one, and is handed to the host to come back with if not.
	Key Key
	// Lasting says Key was found where the browser keeps it past a tab,
	// as Key.Lasting made it: the host lets it back only while the share
	// is Lasting. The session then makes the tab a key of its own, which
	// Session.Key says.
	Lasting bool
	// Yield is called as a pane is read, each 64 KB, and waited for: in a
	// browser, it gives the page's one thread back to draw.
	Yield func()
}

// dialWindow is how long a guest waits for the host in all of a dial.
const dialWindow = 30 * time.Second

// Session is a guest's connection to the window shared with it.
type Session struct {
	w   *serve.Window
	key Key

	// changed has a value once something has changed; over is closed at
	// the end.
	changed chan struct{}
	over    chan struct{}
	// moved is closed, and made anew, each time something has changed:
	// for this package's own waits, which leave changed to the page.
	moved chan struct{}

	// out says where the guest is and what it shows, the latest of
	// each, on a goroutine of its own.
	out *latest

	mu   sync.Mutex
	err  error
	left bool
	// lasting says the host has been handed the key kept past the page,
	// as the share is Lasting, and kept that the host has taken it. A
	// hand-over is answered for the handed one alone: handed counts them.
	lasting, kept bool
	handed        uint64
}

// Dial reaches the host with reach, and signs in. reach is asked for a
// connection once. The error is a *VersionError for a host of another
// version, ErrWrongHost for another kakel than the link's, an
// EndedError for a link used or run out or a place that has ended,
// ErrDenied for a link no kakel gave, and otherwise ErrLost, worth
// another try.
func Dial(ctx context.Context, reach func(ctx context.Context) (net.Conn, error), o Options) (*Session, error) {
	if o.Key == (Key{}) {
		return nil, errors.New("a guest needs a key of its own")
	}
	own, err := ssh.NewSignerFromKey(o.Key.private())
	if err != nil {
		return nil, fmt.Errorf("the guest's key: %w", err)
	}
	link, err := o.Secret.Key()
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, dialWindow)
	defer cancel()
	var (
		wrong bool
		seen  *versionSeen
	)
	check := o.Secret.HostKeyCallback()
	user := serve.BackUser
	if o.Lasting {
		user = serve.KeptUser
	}
	w, err := serve.Dial(ctx, serve.DialConfig{
		Addr: "kakel", Shown: "the host",
		Reach: func(ctx context.Context) (net.Conn, error) {
			nc, err := reach(ctx)
			if err != nil {
				return nil, err
			}
			seen = &versionSeen{Conn: nc}
			return seen, nil
		},
		User: user,
		Keys: []ssh.Signer{own, link},
		HostKey: func(host string, addr net.Addr, key ssh.PublicKey) error {
			err := check(host, addr, key)
			wrong = err != nil
			return err
		},
		Yield: o.Yield,
	})
	var gone *serve.GoneError
	switch {
	case err == nil:
	case ctx.Err() != nil:
		return nil, ctx.Err()
	case seen != nil && seen.oldGuest() > 0:
		// A host of package guest's kind, which speaks no serve: its
		// version line comes before anything that could fail.
		return nil, &VersionError{Host: seen.oldGuest(), Guest: serve.Protocol}
	case wrong:
		return nil, ErrWrongHost
	case errors.As(err, &gone):
		return nil, &EndedError{reasonOf(gone.Why)}
	case strings.Contains(err.Error(), "unable to authenticate"):
		return nil, ErrDenied
	default:
		return nil, fmt.Errorf("%w: %w", ErrLost, err)
	}
	if host := w.Other().Protocol; host < serve.Protocol {
		_ = w.Close()
		return nil, &VersionError{Host: host, Guest: serve.Protocol}
	}
	key := o.Key
	if o.Lasting {
		// In by the key kept past a tab, which comes back only while the
		// host lets anyone back from elsewhere: this tab has one of its
		// own from now.
		if key, err = NewKey(); err != nil {
			_ = w.Close()
			return nil, err
		}
		if own, err = ssh.NewSignerFromKey(key.private()); err != nil {
			_ = w.Close()
			return nil, fmt.Errorf("the guest's key: %w", err)
		}
	}
	// Handed over at once, which a seat it came back to knows already:
	// from now a reload comes back.
	if err := w.Keep(own); err != nil {
		_ = w.Close()
		return nil, fmt.Errorf("%w: %w", ErrLost, err)
	}
	s := &Session{w: w, key: key, changed: make(chan struct{}, 1), over: make(chan struct{}), moved: make(chan struct{})}
	s.out = newLatest()
	if err := s.first(ctx); err != nil {
		_ = w.Close()
		return nil, err
	}
	go s.watch()
	go s.out.run(w)
	return s, nil
}

// first waits until the host has said how far the guest has come: the
// list of what it reaches, and for one that waits, what for.
func (s *Session) first(ctx context.Context) error {
	ended := make(chan struct{})
	go func() {
		_ = s.w.Wait()
		close(ended)
	}()
	for {
		select {
		case <-s.w.Listed():
			if !s.w.Heard() {
				// It went before it said anything: lost, not in
				select {
				case <-ended:
					return s.endOf()
				case <-ctx.Done():
					return fmt.Errorf("%w: %w", ErrLost, ctx.Err())
				}
			}
			if !s.w.Waiting() || s.w.WaitingFor() != "" {
				return nil
			}
		case <-ended:
			return s.endOf()
		case <-ctx.Done():
			return fmt.Errorf("%w: %w", ErrLost, ctx.Err())
		}
		select {
		case <-s.w.Changed():
			// Read again, and nudged on for watch.
			s.nudge()
		case <-ended:
			return s.endOf()
		case <-ctx.Done():
			return fmt.Errorf("%w: %w", ErrLost, ctx.Err())
		}
	}
}

// watch follows what the host says, until it ends.
func (s *Session) watch() {
	ended := make(chan struct{})
	go func() {
		_ = s.w.Wait()
		close(ended)
	}()
	s.keepLasting()
	for {
		select {
		case <-s.w.Changed():
			s.keepLasting()
			s.nudge()
		case <-ended:
			s.finish(s.endOf())
			return
		}
	}
}

// keepLasting hands the host the key kept past the page, as the share
// becomes Lasting: the one key a tab keeps there. One the host does not
// take is tried again at the next change.
func (s *Session) keepLasting() {
	v, ok := s.w.ShareView()
	on := ok && v.Lasting && !s.w.Waiting()
	s.mu.Lock()
	was := s.lasting
	s.lasting = on
	if !on {
		// Off, the host forgets it of itself, and an answer still to
		// come is to a hand-over that no longer counts.
		s.kept = false
		s.handed++
	}
	if !on || was {
		s.mu.Unlock()
		return
	}
	s.handed++
	handed := s.handed
	s.mu.Unlock()
	signer, err := ssh.NewSignerFromKey(s.key.Lasting().private())
	if err != nil {
		return
	}
	go func() {
		err := s.w.KeepLasting(signer)
		s.mu.Lock()
		if s.handed != handed {
			// Lasting went off, and maybe on again, since: this answer
			// is not to the hand-over that counts now.
			s.mu.Unlock()
			return
		}
		if err != nil {
			s.lasting = false
		} else {
			s.kept = true
		}
		s.mu.Unlock()
		if err == nil {
			// The page is told it may keep the key now.
			s.nudge()
		}
	}()
}

// Key is the key the page keeps for itself: the one it dialed with, or
// one the session made, for a page that came in by a key kept past it.
func (s *Session) Key() Key { return s.key }

// endOf is the error the connection ended with, as the host said it.
func (s *Session) endOf() error {
	going := s.w.Going()
	switch going {
	case "":
		return ErrLost
	case serve.GoingUpdate:
		return &VersionError{Host: s.w.Other().Protocol, Guest: serve.Protocol}
	}
	return &EndedError{reasonOf(going)}
}

// nudge says something has changed.
func (s *Session) nudge() {
	s.mu.Lock()
	close(s.moved)
	s.moved = make(chan struct{})
	s.mu.Unlock()
	select {
	case s.changed <- struct{}{}:
	default:
	}
}

// finish ends the session with err, unless it has ended already.
func (s *Session) finish(err error) {
	s.mu.Lock()
	if s.err != nil {
		s.mu.Unlock()
		return
	}
	if s.left {
		err = &EndedError{ReasonLeft}
	}
	s.err = err
	close(s.over)
	s.mu.Unlock()
	s.out.stop()
	s.nudge()
	_ = s.w.Close()
}

// View is how far the guest has come, and the window once it is in.
func (s *Session) View() View {
	s.mu.Lock()
	over := s.err != nil
	s.mu.Unlock()
	switch {
	case over:
		return View{Phase: PhaseOver}
	case s.w.Waiting() && s.w.WaitingFor() == serve.WaitName:
		return View{Phase: PhaseJoin}
	case s.w.Waiting():
		return View{Phase: PhaseWaiting}
	}
	return View{Phase: PhaseIn, State: s.state()}
}

// state is the window as the host has said it.
func (s *Session) state() State {
	w := s.w
	st := State{CanType: !w.WatchOnly(), HostIn: w.HostIn(), Theme: w.Theme()}
	if len(st.HostIn) > serveMostID {
		st.HostIn = ""
	}
	// A guest that only watches sizes too, where the host lets it.
	st.GuestSizes = w.SizeBy() == serve.SizeByClient
	st.fromLayout(w.Layout())
	v, viewed := w.ShareView()
	st.fromView(v)
	// A page keeps the key only once the host has it: one that kept it
	// sooner, and closed before the host took it, would keep a key that
	// brings nobody back, and come back to a link used.
	s.mu.Lock()
	switch {
	case !viewed:
	case !st.Lasting:
		st.KeepPast = KeepOff
	case s.kept:
		st.KeepPast = KeepOn
	}
	s.mu.Unlock()
	return st
}

// fromLayout takes the host's windows, as many as a page should hold.
// Layout, Room and Cell are the first's.
func (st *State) fromLayout(layout []serve.WindowLayout) {
	for _, l := range layout {
		if len(st.Windows) == mostWindows {
			break
		}
		win := Window{Title: plain(l.Title, mostTitle), Room: Size{l.Room.W, l.Room.H}.within(mostRoom),
			Cell: Size{l.Cell.W, l.Cell.H}.within(mostCell)}
		if l.Root != nil {
			if raw, err := json.Marshal(l.Root); err == nil {
				win.Layout = raw
			}
		}
		st.Windows = append(st.Windows, win)
	}
	if len(st.Windows) > 0 {
		first := st.Windows[0]
		st.Layout, st.Room, st.Cell = first.Layout, first.Room, first.Cell
	}
}

// fromView takes what the share says of itself, as far as a page should
// show it.
func (st *State) fromView(v serve.ShareView) {
	st.HostName = plain(v.Host, mostTitle)
	st.Folder = plain(v.Folder, mostTitle)
	st.Files = v.Files
	if st.Folder == "" || st.Files > FilesChange {
		st.Files = FilesNone
	}
	st.Folders = v.Folders
	st.AwayFor, st.Lasting = v.AwayFor, v.Lasting
	if st.AwayFor < 0 {
		st.AwayFor = AwayForever
	}
	for _, p := range v.Panes {
		if len(st.Panes) == mostPanes {
			break
		}
		if p.ID == "" || len(p.ID) > serveMostID {
			continue
		}
		pane := Pane{ID: p.ID, Title: plain(p.Title, mostTitle), Kind: Kind(p.Kind), Icon: plain(p.Icon, mostName),
			Cols: p.Cols, Rows: p.Rows, Ended: p.Ended, HostSized: p.HostSized, Asking: plain(p.Asking, mostTitle)}
		if pane.Kind != KindTerminal && pane.Kind != KindFiles {
			pane.Kind = KindOther
		}
		if pane.Kind != KindTerminal {
			pane.Asking = ""
		}
		if pane.Kind == KindFiles && st.Files != FilesNone {
			pane.Folder = FolderPath(p.Folder)
		}
		if !goodSize(pane.Cols, pane.Rows) {
			pane.Cols, pane.Rows = 0, 0
		}
		st.Panes = append(st.Panes, pane)
	}
}

// serveMostID is the longest ID serve says.
const serveMostID = 128

// Changed has a value each time the view may have changed.
func (s *Session) Changed() <-chan struct{} { return s.changed }

// Done is closed once the session has ended.
func (s *Session) Done() <-chan struct{} { return s.over }

// Err is why the session ended, nil while it has not.
func (s *Session) Err() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.err
}

// Join says who the guest is, name as it gave it and about its browser
// and system, and waits until the host has it: the guest waits for the
// host's answer from then.
func (s *Session) Join(ctx context.Context, name, about string) error {
	if strings.TrimSpace(name) == "" {
		return errors.New("a guest needs a name")
	}
	done := make(chan error, 1)
	go func() { done <- s.w.Join(name, about) }()
	select {
	case err := <-done:
		if err != nil {
			select {
			case <-s.over:
				return s.Err()
			case <-time.After(sayEndedIn):
			}
			return fmt.Errorf("%w: %w", ErrLost, err)
		}
	case <-s.over:
		return s.Err()
	case <-ctx.Done():
		return ctx.Err()
	}
	// Until the host says the guest waits for it, or lets it in. Each
	// wait blocks: a page's Go has no other thread, and a loop that never
	// waits would keep the host's answer from ever arriving.
	for {
		s.mu.Lock()
		moved := s.moved
		s.mu.Unlock()
		if !s.w.Waiting() || s.w.WaitingFor() != serve.WaitName {
			break
		}
		select {
		case <-moved:
		case <-s.over:
			return s.Err()
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	return s.Err()
}

// sayEndedIn bounds how long the host's last word is waited for.
const sayEndedIn = 500 * time.Millisecond

// Pane opens a terminal of the window, by its ID, as screens.
func (s *Session) Pane(ctx context.Context, id string) (*serve.ScreenPane, error) {
	p, err := s.w.Screens(ctx, id)
	switch {
	case err == nil:
		return p, nil
	case ctx.Err() != nil:
		return nil, ctx.Err()
	case errors.Is(err, serve.ErrNotShared):
		return nil, ErrNotShared
	case errors.Is(err, serve.ErrCannotScreens):
		return nil, &VersionError{Host: s.w.Other().Protocol, Guest: serve.Protocol}
	}
	return nil, fmt.Errorf("%w: %w", ErrLost, err)
}

// Files opens the share's folder, as an SFTP client: its top is the
// folder's, and nothing above it is there. The error is ErrNoFiles where
// the host shares none, or ErrLost. The caller closes the client, which
// leaves the session open.
func (s *Session) Files(ctx context.Context) (*sftp.Client, error) { return FilesOf(ctx, s.w) }

// FilesOf opens the folders w's scope reaches, as an SFTP client, as
// Session.Files does for a share's. The error is ErrNoFiles where w
// reaches none, ctx's, or ErrLost.
func FilesOf(ctx context.Context, w *serve.Window) (*sftp.Client, error) {
	type opened struct {
		f   *serve.FileSession
		err error
	}
	got := make(chan opened, 1)
	go func() {
		f, err := w.Files()
		got <- opened{f, err}
	}()
	var o opened
	select {
	case o = <-got:
	case <-ctx.Done():
		go func() {
			if o := <-got; o.err == nil {
				_ = o.f.Close()
			}
		}()
		return nil, ctx.Err()
	}
	var no *ssh.OpenChannelError
	switch {
	case errors.As(o.err, &no):
		return nil, ErrNoFiles
	case o.err != nil:
		return nil, fmt.Errorf("%w: %w", ErrLost, o.err)
	}
	stop := context.AfterFunc(ctx, func() { _ = o.f.Close() })
	defer stop()
	c, err := sftp.NewClientPipe(o.f, o.f)
	if err != nil {
		_ = o.f.Close()
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, fmt.Errorf("%w: %w", ErrLost, err)
	}
	return c, nil
}

// Follow says the guest follows the host: it is in whichever pane the
// host is in.
func (s *Session) Follow() { s.out.in("", true) }

// Focus says the guest is in pane id, one it picked.
func (s *Session) Focus(id string) {
	if len(id) <= serveMostID {
		s.out.in(id, false)
	}
}

// Shown says which panes are on the guest's page.
func (s *Session) Shown(ids []string) {
	var keep []string
	for _, id := range ids {
		if id != "" && len(id) <= serveMostID && len(keep) < mostPanes {
			keep = append(keep, id)
		}
	}
	s.out.shown(keep)
}

// Leave ends the share for the guest, for good.
func (s *Session) Leave() {
	s.mu.Lock()
	s.left = true
	s.mu.Unlock()
	s.out.stop()
	done := make(chan struct{})
	go func() {
		_ = s.w.Leave()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(sayEndedIn):
	}
	s.finish(&EndedError{ReasonLeft})
}

// Close lets go of the connection, as one lost: the host keeps the
// guest's place for as long as it keeps one for a guest away.
func (s *Session) Close() error {
	s.finish(ErrLost)
	return nil
}

// latest says where the guest is and what it shows, the latest of each,
// on a goroutine of its own: what the page calls as it draws never waits
// for the network.
type latest struct {
	mu      sync.Mutex
	inSet   bool
	inPane  string
	follow  bool
	shownOK bool
	shownIs []string
	stopped bool
	wake    chan struct{}
}

func newLatest() *latest { return &latest{wake: make(chan struct{}, 1)} }

func (l *latest) in(pane string, follow bool) {
	l.mu.Lock()
	l.inSet, l.inPane, l.follow = true, pane, follow
	l.mu.Unlock()
	l.poke()
}

func (l *latest) shown(ids []string) {
	l.mu.Lock()
	l.shownOK, l.shownIs = true, ids
	l.mu.Unlock()
	l.poke()
}

func (l *latest) stop() {
	l.mu.Lock()
	l.stopped = true
	l.mu.Unlock()
	l.poke()
}

func (l *latest) poke() {
	select {
	case l.wake <- struct{}{}:
	default:
	}
}

// run says what there is to say to w, until stopped.
func (l *latest) run(w *serve.Window) {
	for range l.wake {
		l.mu.Lock()
		stopped := l.stopped
		inSet, pane, follow := l.inSet, l.inPane, l.follow
		shownOK, shown := l.shownOK, l.shownIs
		l.inSet, l.shownOK = false, false
		l.mu.Unlock()
		if stopped {
			return
		}
		if inSet {
			if follow {
				_ = w.Follow()
			} else {
				_ = w.In(pane)
			}
		}
		if shownOK {
			if shown == nil {
				shown = []string{}
			}
			_ = w.Shown(shown)
		}
	}
}

// versionSeen is a connection that notes the version line the host
// begins with, for telling a host of package guest's kind from one that
// is no kakel.
type versionSeen struct {
	net.Conn
	mu   sync.Mutex
	line []byte
	done bool
}

func (v *versionSeen) Read(p []byte) (int, error) {
	n, err := v.Conn.Read(p)
	v.mu.Lock()
	if !v.done && n > 0 {
		v.line = append(v.line, p[:n]...)
		if i := bytes.IndexByte(v.line, '\n'); i >= 0 || len(v.line) > 255 {
			if i >= 0 {
				v.line = v.line[:i]
			}
			v.done = true
		}
	}
	v.mu.Unlock()
	return n, err
}

// oldGuest is the protocol of a host of package guest's kind, as its
// version line says it, 0 for any other.
func (v *versionSeen) oldGuest() int {
	v.mu.Lock()
	line := strings.TrimRight(string(v.line), "\r")
	v.mu.Unlock()
	rest, ok := strings.CutPrefix(line, "SSH-2.0-kakel_")
	if !ok {
		return 0
	}
	rest, _, _ = strings.Cut(rest, " ")
	n, err := strconv.Atoi(rest)
	if err != nil || n < 1 {
		return 0
	}
	return n
}
