// Package screen keeps the programs running in panes, each with its
// screen: the program side starts them, and the window draws them.
package screen

import (
	"log"
	"sync"
	"sync/atomic"
	"time"

	"github.com/marrasen/kakel/grid"
	"github.com/marrasen/kakel/internal/build"
	"github.com/marrasen/kakel/meter"
	"github.com/marrasen/kakel/session"
	"github.com/marrasen/kakel/ui"
	uiterm "github.com/marrasen/kakel/ui/term"
	"github.com/marrasen/kakel/vt"
)

// Shell is a running program and its screen, on kakel's own terminal:
// the emulator, the selection, the mouse, the history and what an agent
// reads. The window draws the screen into view, a grid of its own, and
// copies the rows that changed into the pane.
type Shell struct {
	T *uiterm.Terminal
	// mu guards view, which the window's goroutine draws into and
	// reads from, and the terminal's own grid while it is drawn from.
	mu   sync.Mutex
	view *grid.Grid
	// wrote is when the program last wrote, in nanoseconds, for the
	// sidebar's mark to breathe while output comes.
	wrote *atomic.Int64
	// traffic counts what the program wrote and was sent, for the
	// sidebar's graph.
	traffic *meter.Meter
	// Room, when set, hears the room the pane has for its screen, in
	// cells, each time the window lays it out anew: for a terminal whose
	// size is another's to set, as a pane of a share joined, where this
	// kakel may ask for that size. It is called on the window's
	// goroutine, and must not wait.
	Room func(cols, rows int)
}

// Hooks are what a shell tells the program: that it wrote, that
// it named itself, that it exited, and what it put on the clipboard.
// They run on the shell's reader goroutine.
type Hooks struct {
	// Program is the name the terminal answers XTVERSION with, before
	// kakel's version: "" for kakel's own name.
	Program   string
	Output    func()
	Title     func(string)
	Exit      func()
	Clipboard func(string)
	Bell      func()
	// CommandDone says a command finished, as a shell that marks its
	// commands says so: its exit status, whether the shell gave one, and
	// how long it ran.
	CommandDone func(status int, ok bool, took time.Duration)
	// Link, FindPath and OpenPath follow the links in the pane; nil
	// follows none.
	Link     func(string)
	FindPath func(text, dir string) (at string, isDir, ok bool)
	OpenPath func(at string, isDir bool, line int)
	// Scrollback is how many lines of history the pane keeps, the usual
	// for 0 and none for less, and Images and Links how many bytes the
	// images and the hyperlinks in it may take, as many as there are for 0
	// and none for less.
	Scrollback, Images, Links int
}

// Cols and Rows are a new shell's size, until its pane lays
// out and tells it its own.
const Cols, Rows = 80, 24

// ScrollbackLines is how many lines of history a pane keeps, which
// -scrollback sets.
var ScrollbackLines = vt.DefaultScrollback

// Open puts a screen on a running session, local or remote,
// drawing with pal.
func Open(sess session.Session, pal vt.Palette, hooks Hooks) *Shell {
	wrote := new(atomic.Int64)
	traffic := meter.New()
	sess = counted(sess, traffic)
	program := hooks.Program
	if program == "" {
		program = build.Name
	}
	scrollback := hooks.Scrollback
	if scrollback == 0 {
		scrollback = ScrollbackLines
	}
	t, err := uiterm.New(uiterm.Config{
		Session:       sess,
		Size:          ui.Size{Cols: Cols, Rows: Rows},
		Scrollback:    scrollback,
		Images:        hooks.Images,
		Links:         hooks.Links,
		Program:       program + " " + build.Version(),
		Palette:       &pal,
		OnTitle:       hooks.Title,
		OnExit:        hooks.Exit,
		OnOutput:      func() { wrote.Store(time.Now().UnixNano()); hooks.Output() },
		OnClipboard:   hooks.Clipboard,
		OnBell:        hooks.Bell,
		OnCommandDone: hooks.CommandDone,
		OnLink:        hooks.Link,
		FindPath:      hooks.FindPath,
		OnPath:        hooks.OpenPath,
		// A session's failures have nowhere else to go; the window log
		// keeps them.
		OnError: func(err error) { log.Printf("a pane's session: %v", err) },
	})
	if err != nil {
		// Only a missing session fails, and every caller has one.
		panic(err)
	}
	// Always focused, as far as the terminal knows, so it draws the
	// cursor into the view; the pane draws it hollow when it lacks the
	// keyboard.
	t.SetFocus(true)
	return &Shell{T: t, view: grid.New(Cols, Rows, pal.FG, pal.BG), wrote: wrote, traffic: traffic}
}

// Traffic counts what the program wrote and was sent.
func (sh *Shell) Traffic() *meter.Meter { return sh.traffic }

// Counted is sess, counted in the shell's traffic: a session started
// again in the pane is counted as the first was.
func (sh *Shell) Counted(sess session.Session) session.Session { return counted(sess, sh.traffic) }

// countedSession counts the bytes that cross a session.
type countedSession struct {
	session.Session
	m *meter.Meter
}

func counted(sess session.Session, m *meter.Meter) session.Session {
	c := countedSession{Session: sess, m: m}
	if r, ok := sess.(session.ScreenReader); ok {
		return countedScreens{countedSession: c, screens: r}
	}
	return c
}

// countedScreens is countedSession for a session that hands over whole
// screens, which count as what they took to draw.
type countedScreens struct {
	countedSession
	screens session.ScreenReader
}

func (c countedScreens) ReadScreen(b []byte) (int, *session.Screen, error) {
	n, scr, err := c.screens.ReadScreen(b)
	moved := n
	if scr != nil {
		moved += len(scr.Draw)
	}
	if moved > 0 {
		c.m.Moved(moved, 0, time.Now())
	}
	return n, scr, err
}

// Mirrors passes on whether the session it counts mirrors another
// terminal; see session.Mirrors.
func (c countedSession) Mirrors() bool { return session.Mirrors(c.Session) }

func (c countedSession) Read(b []byte) (int, error) {
	n, err := c.Session.Read(b)
	if n > 0 {
		c.m.Moved(n, 0, time.Now())
	}
	return n, err
}

// ReportLate passes on to the session a failure no caller can be given,
// such as a resize that failed after the drag that asked for it, when
// the session reports any.
func (c countedSession) ReportLate(report func(error)) {
	if late, ok := c.Session.(interface{ ReportLate(func(error)) }); ok {
		late.ReportLate(report)
	}
}

func (c countedSession) Write(b []byte) (int, error) {
	n, err := c.Session.Write(b)
	if n > 0 {
		c.m.Moved(0, n, time.Now())
	}
	return n, err
}

// Drawn draws the screen into its grid, at the size the screen is, and
// runs f on the grid while no other goroutine draws into it.
func (sh *Shell) Drawn(f func(*grid.Grid)) {
	sh.mu.Lock()
	defer sh.mu.Unlock()
	// Twice when the drawing itself finds the screen has another size, as
	// one whose session sets it does.
	for range 2 {
		size := sh.T.Size()
		if cols, rows := sh.view.Size(); cols != size.Cols || rows != size.Rows {
			sh.view.Resize(size.Cols, size.Rows)
		}
		sh.T.DrawScreen(sh.view.View())
		if sh.T.Size() == size {
			break
		}
	}
	f(sh.view)
}

// Snapshot copies the live screen into g, for another window to draw,
// and reports whether it did: not while output is being read into it.
// It never waits on the window the shell is in, which may not be
// drawing, and leaves that window's drawing as it is.
func (sh *Shell) Snapshot(g *grid.Grid) bool { return sh.T.Snapshot(g) }

// Resize gives the shell a new size in cells. It reports whether the
// size changed.
func (sh *Shell) Resize(cols, rows int) bool {
	if s := sh.T.Size(); s.Cols == cols && s.Rows == rows {
		return false
	}
	sh.T.Layout(ui.Size{Cols: cols, Rows: rows})
	if sh.Room != nil {
		room := sh.T.ScreenRoom()
		sh.Room(room.Cols, room.Rows)
	}
	return true
}

// Close ends the program and its screen.
func (sh *Shell) Close() { _ = sh.T.Close() }

// SetPalette draws the screen in pal from now on, what is on it
// included. It waits for a draw going on, which reads the colours and
// the rows to copy unlocked, as the window's goroutine alone writes
// them otherwise.
func (sh *Shell) SetPalette(pal vt.Palette) {
	sh.mu.Lock()
	defer sh.mu.Unlock()
	sh.T.SetPalette(pal)
}

// Shells holds the running shells by pane, for the window to draw.
type Shells struct {
	mu sync.Mutex
	m  map[string]*Shell
}

// NewShells holds no shells yet.
func NewShells() *Shells { return &Shells{m: map[string]*Shell{}} }

// Get is the shell of pane id, or nil.
func (s *Shells) Get(id string) *Shell {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.m[id]
}

// All returns the running shells.
func (s *Shells) All() []*Shell {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]*Shell, 0, len(s.m))
	for _, sh := range s.m {
		out = append(out, sh)
	}
	return out
}

// Set keeps sh as the shell of pane id, or forgets it for nil.
func (s *Shells) Set(id string, sh *Shell) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if sh == nil {
		delete(s.m, id)
		return
	}
	s.m[id] = sh
}

// Wrote is when the program last wrote, the zero time before it has.
func (sh *Shell) Wrote() time.Time {
	if n := sh.wrote.Load(); n != 0 {
		return time.Unix(0, n)
	}
	return time.Time{}
}
