// Package oldlinkhost is the host's end of a window shared by a link,
// as kakel up to v0.12.2-beta.28 served one. kakel no longer does: a
// window shared by a link is a share like any other now (app/shares.go,
// app/sharelinks.go). It is kept only for the guest side's tests, so
// they show that a link from an older kakel still opens.
//
// It was the host's end of a window shared by a link: a
// share of serve's, a Named one that asks, on a server of its own that
// nothing else is served on. Each link is its own share there, held to
// its window's panes. What the window publishes goes to serve as the
// share's scope and view, and what serve hears of the guest comes back
// as how the link stands. The guest's end is package guestconn.
//
//	h, err := servers.New(oldlinkhost.Config{Ask: ask, Open: open, OnChange: changed})
//	link := base + "#" + h.Secret().String()
//	err = h.Serve(listener)
//	err = h.Publish(guestconn.State{HostName: "anna", CanType: true, Panes: panes})
//	...
//	h.End(guestconn.ReasonStopped)
package oldlinkhost

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"log"
	"maps"
	"net"
	"os"
	"slices"
	"strconv"
	"sync"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/marrasen/kakel/guestconn"
	"github.com/marrasen/kakel/jail"
	"github.com/marrasen/kakel/serve"
	uiterm "github.com/marrasen/kakel/ui/term"
)

// Request is a guest who asks to come in: what it called itself,
// and About the browser and system it says it has. From is the address
// it came from, as the connection says.
type Request struct {
	Name, About string
	From        string
}

// Times are how long a link waits: to be opened, for the user to
// answer, for a guest away while asked about, and for one away once in.
// Zero is serve's own.
type Times struct {
	LinkFor, AskFor, AskAwayFor, AwayFor time.Duration
}

// Status is how a link's share stands, for its window link.
type Status struct {
	Phase guestconn.Phase
	// Reason is why, once the phase is PhaseOver.
	Reason guestconn.Reason

	// Guest is who joined, from PhaseWaiting on, and Here says it is
	// connected now.
	Guest Request
	Here  bool
	// Focus is the pane the guest is in, and Follows says it follows the
	// host: Focus is then where the host is.
	Focus   string
	Follows bool
	// TypedIn is the terminal the guest last typed in, and TypedAt
	// when: zero before it has.
	TypedIn string
	TypedAt time.Time

	// Sizes are the sizes the guest's page sets terminals to, by pane.
	Sizes map[string]guestconn.Cells

	// Until is when the phase ends by itself, zero for never, and
	// AwaySince when the guest's connection was lost, while it is away.
	Until     time.Time
	AwaySince time.Time
}

// Config is what a link's share does for its window link.
type Config struct {
	Times
	// Ask asks the user about a guest, and waits for the answer.
	Ask func(ctx context.Context, r Request) bool
	// Window is the number of the window the link shares.
	Window int
	// Open is the terminal the guest asks to be shown.
	Open func(id string) (serve.PaneSource, error)
	// OnChange hears how the share stands each time that changes, on a
	// goroutine of its own, the latest only.
	OnChange func(Status)
	// OnFiles hears what the guest did in the shared folder.
	OnFiles func(serve.FileEvent)
}

// Server is the server the program's window links are served on,
// and the share of each.
type Server struct {
	mu    sync.Mutex
	srv   *serve.Server
	idle  *idleListener
	hosts map[string]*Host
	next  int
	// sizes are the sizes serve last gave panes, by pane.
	sizes map[string]guestconn.Cells
	// layouts are the windows' layouts, by the window a host shares:
	// one each, or more where its state says several windows.
	layouts map[int][]serve.WindowLayout
}

// Host is one link's share.
type Host struct {
	ls     *Server
	srv    *serve.Server
	id     string
	cfg    Config
	secret serve.LinkSecret
	made   time.Time

	// mu guards what is under it.
	mu     sync.Mutex
	status Status
	state  guestconn.State
	folder string
	may    jail.May
	// picked is the pane the guest last said it is in, for when it
	// does not follow.
	picked  string
	client  *serve.Client
	ways    []*serve.Way
	ended   bool
	expire  *time.Timer
	changed chan struct{}
}

// New begins a link's share, starting the server for it if it is not
// running.
func (ls *Server) New(cfg Config) (*Host, error) {
	ls.mu.Lock()
	defer ls.mu.Unlock()
	ls.next++
	h := &Host{ls: ls, id: "link-" + strconv.Itoa(ls.next), cfg: cfg, made: time.Now(), changed: make(chan struct{}, 1)}
	if ls.hosts == nil {
		ls.hosts = map[string]*Host{}
	}
	ls.hosts[h.id] = h
	// serve starts only with something to serve: this link's share.
	if ls.srv == nil {
		if err := ls.startLocked(cfg.Times); err != nil {
			delete(ls.hosts, h.id)
			return nil, err
		}
	} else {
		ls.srv.SetShares(ls.sharesLocked())
	}
	h.srv = ls.srv
	linkFor := cfg.LinkFor
	if linkFor <= 0 {
		linkFor = serve.LinkFor
	}
	secret, err := ls.srv.NewLink(h.id, linkFor)
	if err != nil {
		delete(ls.hosts, h.id)
		ls.srv.SetShares(ls.sharesLocked())
		return nil, err
	}
	h.secret = secret
	h.status.Until = h.made.Add(linkFor)
	// A link nobody opened in time is over.
	h.expire = time.AfterFunc(linkFor, func() {
		h.mu.Lock()
		open := h.status.Phase == guestconn.PhaseJoin && h.client == nil
		h.mu.Unlock()
		if open {
			h.over(guestconn.ReasonExpired)
		}
	})
	if cfg.OnChange != nil {
		go h.tell()
	}
	return h, nil
}

// startLocked starts the links server, with a host key of its own for
// this run: a link's secret checks it, and nothing else knows it.
func (ls *Server) startLocked(times Times) error {
	_, private, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return fmt.Errorf("make the links' key: %w", err)
	}
	hostKey, err := ssh.NewSignerFromKey(private)
	if err != nil {
		return fmt.Errorf("make the links' key: %w", err)
	}
	ls.idle = &idleListener{done: make(chan struct{})}
	cfg := serve.Config{
		Listeners: []net.Listener{ls.idle}, HostKey: hostKey, Allowed: &serve.Allowed{},
		Shares: ls.sharesLocked(),
		AskFor: times.AskFor, AskAwayFor: times.AskAwayFor,
		ScopeFor:  ls.scopeFor,
		Ask:       ls.ask,
		Screens:   ls.screens,
		SizeByFor: ls.sizeByFor,
		SizePane:  ls.sizePane,
		// Two links' guests in one terminal: it fits both, as it did.
		SmallestSize: true,
		OnJoin:       ls.joined,
		OnGone:       ls.gone,
		OnSaid:       ls.said,
		OnSeatEnd:    ls.seatEnded,
		OnFiles: func(c *serve.Client, e serve.FileEvent) {
			if h := ls.host(c.Share()); h != nil && h.cfg.OnFiles != nil {
				h.cfg.OnFiles(e)
			}
		},
		OnError: func(err error) { log.Printf("a shared window: %v", err) },
	}
	srv, err := serve.Listen(cfg)
	if err != nil {
		return err
	}
	ls.srv = srv
	return nil
}

// sharesLocked are the links' shares, as serve takes them.
func (ls *Server) sharesLocked() []serve.Share {
	out := make([]serve.Share, 0, len(ls.hosts))
	for _, id := range slices.Sorted(maps.Keys(ls.hosts)) {
		h := ls.hosts[id]
		h.mu.Lock()
		away, lasting := h.state.AwayFor, h.state.Lasting
		h.mu.Unlock()
		if away == 0 {
			away = h.cfg.AwayFor
		}
		// One guest: a link lets one in, and nobody else comes.
		out = append(out, serve.Share{ID: id, Ask: true, Named: true, AwayFor: away, MostSeats: 1, Lasting: lasting})
	}
	return out
}

// host is the link whose share is id, nil for none.
func (ls *Server) host(id string) *Host {
	ls.mu.Lock()
	defer ls.mu.Unlock()
	return ls.hosts[id]
}

// scopeFor is what a link's guest reaches: the window's panes, typing as
// the link lets it, and its folder.
func (ls *Server) scopeFor(c *serve.Client) *serve.Scope {
	h := ls.host(c.Share())
	if h == nil {
		return &serve.Scope{Panes: []string{}}
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.scopeLocked()
}

// scopeLocked is what the link's guest reaches.
func (h *Host) scopeLocked() *serve.Scope {
	sc := &serve.Scope{Panes: []string{}, Type: h.state.CanType}
	for _, p := range h.state.Panes {
		sc.Panes = append(sc.Panes, p.ID)
	}
	if h.folder != "" && h.may != jail.None {
		sc.Folders = []serve.Folder{{Path: h.folder, May: h.may}}
	}
	return sc
}

// ask asks the user about a guest of a link.
func (ls *Server) ask(ctx context.Context, c *serve.Client) bool {
	h := ls.host(c.Share())
	if h == nil || h.cfg.Ask == nil {
		return false
	}
	name, about := c.Guest()
	r := Request{Name: name, About: about, From: c.Addr}
	h.mu.Lock()
	h.client = c
	h.status.Phase, h.status.Guest, h.status.Here = guestconn.PhaseWaiting, r, true
	askFor := h.cfg.AskFor
	if askFor <= 0 {
		askFor = serve.AskFor
	}
	h.status.Until = time.Now().Add(askFor)
	h.mu.Unlock()
	h.nudge()
	allow := h.cfg.Ask(ctx, r)
	if allow {
		h.mu.Lock()
		if !h.ended {
			h.status.Phase, h.status.Until = guestconn.PhaseIn, time.Time{}
			if !h.status.Here {
				h.awayLocked()
			}
		}
		h.mu.Unlock()
		h.nudge()
	}
	return allow
}

// screens is a terminal a link's guest asks to be shown.
func (ls *Server) screens(c *serve.Client, id string) (serve.PaneSource, error) {
	h := ls.host(c.Share())
	if h == nil || h.cfg.Open == nil {
		return nil, guestconn.ErrNotShared
	}
	src, err := h.cfg.Open(id)
	if err != nil {
		return nil, err
	}
	return typedSource{PaneSource: src, h: h, id: id}, nil
}

// typedAgain is how long after a guest typed in a pane the host is told
// that it types there still.
const typedAgain = time.Second

// inLocked is the pane the guest is in: the one it picked, or the host's
// while it follows, and "" where that is no terminal of the window's.
func (h *Host) inLocked() string {
	id := h.picked
	if h.status.Follows {
		id = h.state.HostIn
	}
	for _, p := range h.state.Panes {
		if p.ID == id && p.Kind == guestconn.KindTerminal {
			return id
		}
	}
	return ""
}

// typedSource is a terminal shown to a link's guest, whose lane notes
// where and when the guest typed.
type typedSource struct {
	serve.PaneSource
	h  *Host
	id string
}

func (t typedSource) Lane() uiterm.Lane {
	return typedLane{Lane: t.PaneSource.Lane(), h: t.h, id: t.id}
}

// typedLane is a lane that tells the host each time the guest types.
type typedLane struct {
	uiterm.Lane
	h  *Host
	id string
}

func (l typedLane) Type(p []byte) int {
	n := l.Lane.Type(p)
	if n > 0 {
		now := time.Now()
		l.h.mu.Lock()
		again := l.h.status.TypedIn == l.id && now.Sub(l.h.status.TypedAt) < typedAgain
		if !again {
			l.h.status.TypedIn, l.h.status.TypedAt = l.id, now
		}
		l.h.mu.Unlock()
		if !again {
			l.h.nudge()
		}
	}
	return n
}

// sizeByFor is who sets the size of a link guest's terminals.
func (ls *Server) sizeByFor(c *serve.Client) serve.SizeBy {
	h := ls.host(c.Share())
	if h == nil {
		return serve.SizeByHost
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.state.GuestSizes {
		return serve.SizeByClient
	}
	return serve.SizeByHost
}

// sizePane takes the size serve gives a pane, for each link whose window
// holds it.
func (ls *Server) sizePane(pane string, cols, rows int) {
	ls.mu.Lock()
	if ls.sizes == nil {
		ls.sizes = map[string]guestconn.Cells{}
	}
	if cols == 0 && rows == 0 {
		delete(ls.sizes, pane)
	} else {
		ls.sizes[pane] = guestconn.Cells{Cols: cols, Rows: rows}
	}
	hosts := slices.Collect(maps.Values(ls.hosts))
	ls.mu.Unlock()
	for _, h := range hosts {
		sizes := ls.sizesNow()
		h.mu.Lock()
		holds := slices.ContainsFunc(h.state.Panes, func(p guestconn.Pane) bool { return p.ID == pane })
		if holds {
			h.sizesLocked(sizes)
		}
		h.mu.Unlock()
		if holds {
			h.nudge()
		}
	}
}

// sizesNow are the sizes serve last gave panes.
func (ls *Server) sizesNow() map[string]guestconn.Cells {
	ls.mu.Lock()
	defer ls.mu.Unlock()
	return maps.Clone(ls.sizes)
}

// sizesLocked sets the status's sizes to sizes, of the link's panes.
func (h *Host) sizesLocked(sizes map[string]guestconn.Cells) {
	h.status.Sizes = nil
	if !h.state.GuestSizes {
		return
	}
	for _, p := range h.state.Panes {
		if c, ok := sizes[p.ID]; ok {
			if h.status.Sizes == nil {
				h.status.Sizes = map[string]guestconn.Cells{}
			}
			h.status.Sizes[p.ID] = c
		}
	}
}

// joined is a guest's connection, new or back.
func (ls *Server) joined(c *serve.Client) {
	h := ls.host(c.Share())
	if h == nil {
		return
	}
	h.mu.Lock()
	h.client = c
	h.status.Here, h.status.AwaySince = true, time.Time{}
	if h.status.Phase == guestconn.PhaseIn {
		h.status.Until = time.Time{}
	}
	h.status.Guest.From = c.Addr
	if name, about := c.Guest(); name != "" {
		h.status.Guest.Name, h.status.Guest.About = name, about
	}
	h.mu.Unlock()
	h.nudge()
}

// gone is a guest's connection lost, or ended.
func (ls *Server) gone(c *serve.Client, _ error) {
	h := ls.host(c.Share())
	if h == nil {
		return
	}
	h.mu.Lock()
	ran := false
	if h.client == c {
		h.client = nil
		h.status.Here = false
		if h.status.Phase == guestconn.PhaseIn || h.status.Phase == guestconn.PhaseWaiting {
			h.status.AwaySince = time.Now()
			if h.status.Phase == guestconn.PhaseIn {
				h.awayLocked()
			}
		}
		// Opened and never joined, the link is good still: unless it
		// ran out while the guest had it open.
		ran = h.status.Phase == guestconn.PhaseJoin && !h.status.Until.IsZero() && time.Now().After(h.status.Until)
	}
	h.mu.Unlock()
	if ran {
		h.over(guestconn.ReasonExpired)
		return
	}
	h.nudge()
}

// awayLocked sets until when a guest away is kept.
func (h *Host) awayLocked() {
	h.status.Until = time.Time{}
	away := h.state.AwayFor
	if away == 0 {
		away = h.cfg.AwayFor
	}
	if away == 0 {
		away = serve.AwayFor
	}
	if away > 0 && !h.status.AwaySince.IsZero() {
		h.status.Until = h.status.AwaySince.Add(away)
	}
}

// said is a guest saying where it is.
func (ls *Server) said(c *serve.Client) {
	h := ls.host(c.Share())
	if h == nil {
		return
	}
	pane, follows := c.In()
	h.mu.Lock()
	h.picked, h.status.Follows = pane, follows
	h.status.Focus = h.inLocked()
	h.mu.Unlock()
	h.nudge()
}

// seatEnded is a link's guest gone for good.
func (ls *Server) seatEnded(share, why string) {
	if h := ls.host(share); h != nil {
		h.over(guestconn.Reason(why))
	}
}

// over ends the share by itself, for why, unless it has ended already.
func (h *Host) over(why guestconn.Reason) {
	h.mu.Lock()
	if h.ended {
		h.mu.Unlock()
		return
	}
	if why == serve.GoingKicked {
		why = guestconn.ReasonStopped
	}
	h.status.Phase, h.status.Reason = guestconn.PhaseOver, why
	h.status.Until = time.Time{}
	h.mu.Unlock()
	h.nudge()
}

// nudge says the status changed.
func (h *Host) nudge() {
	select {
	case h.changed <- struct{}{}:
	default:
	}
}

// tell tells OnChange each time the status changes, and ends with it.
func (h *Host) tell() {
	for range h.changed {
		st := h.Status()
		h.cfg.OnChange(st)
		if st.Phase == guestconn.PhaseOver {
			return
		}
	}
}

// Secret is what the link carries.
func (h *Host) Secret() serve.LinkSecret { return h.secret }

// Status is how the share stands now.
func (h *Host) Status() Status {
	h.mu.Lock()
	defer h.mu.Unlock()
	st := h.status
	st.Sizes = maps.Clone(st.Sizes)
	return st
}

// Serve takes the guest's connections from ln: through serve's door for
// this share alone.
func (h *Host) Serve(ln net.Listener) error {
	way, err := h.srv.Serve(serve.LinkDoor(ln, h.id))
	if err != nil {
		return err
	}
	h.mu.Lock()
	h.ways = append(h.ways, way)
	h.mu.Unlock()
	return nil
}

// SetFiles shares dir, as may allows, "" for none.
func (h *Host) SetFiles(dir string, may jail.May) error {
	if dir != "" && may != jail.None {
		if info, err := os.Stat(dir); err != nil {
			return err
		} else if !info.IsDir() {
			return fmt.Errorf("%s is not a folder", dir)
		}
	}
	h.mu.Lock()
	was := h.folder
	narrower := dir != was || may < h.may
	h.folder, h.may = dir, may
	c := h.client
	sc := h.scopeLocked()
	st := h.state
	h.mu.Unlock()
	if narrower && st.Files != guestconn.FilesNone {
		// The guest is told the folder is gone before its way there is
		// cut, as the host's next Publish would: so it shows the folder
		// gone, not lost.
		st.Files = may
		if may == guestconn.FilesNone || dir != was {
			st.Files, st.Folder = guestconn.FilesNone, ""
		}
		h.srv.SetShareView(h.id, viewOf(st))
	}
	if c != nil && !c.Waiting() {
		h.srv.SetScope(c, sc)
	}
	return nil
}

// viewOf is what a link's share shows of itself, as the window stands.
func viewOf(st guestconn.State) serve.ShareView {
	view := serve.ShareView{Host: st.HostName, Files: st.Files, Folder: st.Folder, Folders: st.Folders,
		AwayFor: st.AwayFor, Lasting: st.Lasting, Focus: st.HostIn}
	for _, p := range st.Panes {
		view.Panes = append(view.Panes, serve.PaneView{ID: p.ID, Title: p.Title, Kind: string(p.Kind), Icon: p.Icon,
			Cols: p.Cols, Rows: p.Rows, Ended: p.Ended, Asking: p.Asking, HostSized: p.HostSized, Folder: p.Folder})
	}
	return view
}

// Publish says how the window stands: to serve, its scope, its view, and
// the layout and theme of the windows the links share.
func (h *Host) Publish(st guestconn.State) error {
	sizes := h.ls.sizesNow()
	h.mu.Lock()
	if h.ended {
		h.mu.Unlock()
		return nil
	}
	awayWas, lastingWas := h.state.AwayFor, h.state.Lasting
	h.state = st
	c := h.client
	sc := h.scopeLocked()
	h.sizesLocked(sizes)
	h.status.Focus = h.inLocked()
	if !h.status.Here && h.status.Phase == guestconn.PhaseIn {
		h.awayLocked()
	}
	h.mu.Unlock()
	srv := h.srv
	view := viewOf(st)
	if c != nil && !c.Waiting() {
		srv.SetScope(c, sc)
	}
	if awayWas != st.AwayFor || lastingWas != st.Lasting {
		// Before the view says so: a guest told the share is Lasting
		// hands over a key for it at once.
		h.ls.mu.Lock()
		if h.ls.srv == srv {
			srv.SetShares(h.ls.sharesLocked())
		}
		h.ls.mu.Unlock()
	}
	srv.SetShareView(h.id, view)
	if c != nil {
		by := serve.SizeByHost
		if st.GuestSizes {
			by = serve.SizeByClient
		}
		srv.SetSizeBy(c, by)
	}
	h.nudge()
	return h.ls.view(h, st)
}

// view says the layout of the window h shares, with the others', and
// the theme. Where the host is goes in each share's view: the windows'
// are each their own.
func (ls *Server) view(h *Host, st guestconn.State) error {
	wins := st.Windows
	if len(wins) == 0 {
		wins = []guestconn.Window{{Layout: st.Layout, Room: st.Room, Cell: st.Cell}}
	}
	win := h.cfg.Window
	mine := make([]serve.WindowLayout, 0, len(wins))
	for _, w := range wins {
		var root *serve.Node
		if len(w.Layout) > 0 {
			if err := json.Unmarshal(w.Layout, &root); err != nil {
				return fmt.Errorf("the window's layout: %w", err)
			}
		}
		mine = append(mine, serve.WindowLayout{Window: win, Root: root, Room: serve.Size{W: w.Room.W, H: w.Room.H},
			Cell: serve.Size{W: w.Cell.W, H: w.Cell.H}, Title: w.Title, GuestTitle: w.Title})
	}
	ls.mu.Lock()
	if ls.layouts == nil {
		ls.layouts = map[int][]serve.WindowLayout{}
	}
	ls.layouts[win] = mine
	var layout []serve.WindowLayout
	for _, w := range slices.Sorted(maps.Keys(ls.layouts)) {
		layout = append(layout, ls.layouts[w]...)
	}
	ls.mu.Unlock()
	srv := h.srv
	// The theme first, so a guest shown the window knows what to draw it
	// in.
	if len(st.Theme) > 0 {
		srv.SetTheme(st.Theme)
	}
	srv.SetLayout(layout)
	return nil
}

// End ends the share, telling a guest in it why.
func (h *Host) End(why guestconn.Reason) {
	h.mu.Lock()
	if h.ended {
		h.mu.Unlock()
		return
	}
	h.ended = true
	if h.status.Phase != guestconn.PhaseOver {
		h.status.Phase, h.status.Reason = guestconn.PhaseOver, why
	}
	ways := h.ways
	h.mu.Unlock()
	if h.expire != nil {
		h.expire.Stop()
	}
	ls := h.ls
	h.srv.EndShare(h.id, string(why))
	for _, w := range ways {
		_ = w.Stop()
	}
	ls.mu.Lock()
	delete(ls.hosts, h.id)
	if !slices.ContainsFunc(slices.Collect(maps.Values(ls.hosts)), func(o *Host) bool { return o.cfg.Window == h.cfg.Window }) {
		delete(ls.layouts, h.cfg.Window)
	}
	if ls.srv != h.srv {
		ls.mu.Unlock()
	} else if len(ls.hosts) == 0 {
		// Nothing left to serve: the server goes, and comes again with
		// the next link.
		ls.srv, ls.layouts, ls.sizes = nil, nil, nil
		ls.mu.Unlock()
		_ = h.srv.Close()
		ls.idle.stop()
	} else {
		ls.srv.SetShares(ls.sharesLocked())
		ls.mu.Unlock()
	}
	h.nudge()
}

// idleListener is a listener that brings nobody, for a server whose ways
// in are each its own.
type idleListener struct {
	once sync.Once
	done chan struct{}
}

func (l *idleListener) Accept() (net.Conn, error) {
	<-l.done
	return nil, net.ErrClosed
}

func (l *idleListener) Close() error {
	l.stop()
	return nil
}

func (l *idleListener) stop() { l.once.Do(func() { close(l.done) }) }

func (l *idleListener) Addr() net.Addr { return idleAddr{} }

type idleAddr struct{}

func (idleAddr) Network() string { return "none" }
func (idleAddr) String() string  { return "nowhere" }
