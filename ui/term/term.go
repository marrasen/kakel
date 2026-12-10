// Package term puts a shell on a widget.
//
// It owns the emulator, the session and the goroutines that move bytes
// between them, so a program embedding a terminal deals only with the
// widget. It is the only part of the toolkit that knows what a terminal
// is: nothing in ui imports it.
package term

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/marrasen/kakel/grid"
	"github.com/marrasen/kakel/input"
	"github.com/marrasen/kakel/session"
	"github.com/marrasen/kakel/shellsetup"
	"github.com/marrasen/kakel/ui"
	"github.com/marrasen/kakel/vt"
)

// readChunk is how much session output is taken per read. Large enough
// that a flood of output does not become a syscall per line.
const readChunk = 64 * 1024

// outQueue is how many pending writes are held before input is dropped.
// Deep enough for a large paste, shallow enough that a program which has
// stopped reading cannot make the terminal hold an unbounded amount of
// typing on its behalf.
const outQueue = 256

// wheelLines is how far one wheel notch scrolls.
const wheelLines = 3

// Config describes a terminal. Session is required; the rest have
// workable defaults.
type Config struct {
	// Session is the shell, local or remote. The widget takes it over
	// and closes it, and Restart puts another one in its place.
	Session session.Session

	// Size is how big the terminal starts. Output can arrive before the
	// first Layout, and a shell banner parsed one column wide is
	// destroyed rather than reflowed.
	Size ui.Size

	// Scrollback is how many lines of history to keep: the usual for 0,
	// and none for less.
	Scrollback int
	// Images, when set, is how many bytes the images the pane holds may
	// take: see vt.Terminal.LimitImages. Less than 0 is none.
	Images int
	// Links, when set, is how many bytes the hyperlinks the pane remembers
	// may take: see vt.Terminal.LimitLinks. Less than 0 is none.
	Links int

	// Program is what the terminal calls itself when a program asks with
	// XTVERSION, as a name and a version. Empty answers nothing.
	Program string

	// Palette sets the default colours.
	Palette *vt.Palette

	// OnTitle is called when the program sets the window title, and
	// OnBell on BEL. Both arrive from the goroutine reading the session,
	// once it has let go of the emulator lock. One that blocks holds up
	// the reading, and nothing else: whoever it waits on can read the
	// screen meanwhile.
	OnTitle func(string)
	OnBell  func()

	// OnCommandDone is called when the shell says a command finished,
	// with its exit status, whether the shell gave one, and how long it
	// ran. It needs a shell that marks its commands, with OSC 133 or
	// OSC 633, and arrives as OnBell does.
	OnCommandDone func(status int, ok bool, took time.Duration)

	// OnExit is called when the shell goes, from the goroutine that
	// noticed, and again once the session has said how the program ended.
	// Ending carries the status from that second call on: a program whose
	// input broke goes on running, and the host is told the pane has
	// stopped rather than waiting for it.
	OnExit func()

	// OnError reports a session failure. There is nowhere to return one
	// from the goroutines moving bytes, and a terminal whose pipe has
	// broken will not recover, so the host is told and decides. A nil
	// one drops the error, which is the caller's choice to make.
	OnError func(error)

	// OnLink is called with the address of a hyperlink the user asked
	// to follow. A nil one leaves the link unfollowable: opening one
	// is the window's business, not this package's.
	OnLink func(string)

	// FindPath asks whether text under the pointer names something on
	// the machine this pane is on, with dir the directory the shell
	// last said it was in. It answers the path as it would be opened
	// and whether it is a directory.
	//
	// The window's, because only the window can reach a filesystem.
	// It is what makes finding a path safe where finding an address
	// is a guess: a run of characters that names nothing is not a
	// link, and the disk is what says so.
	FindPath func(text, dir string) (at string, isDir, ok bool)

	// OnPath is called to open what FindPath found: a directory in
	// the file browser and a file in the viewer, at the line the
	// output named when it named one.
	OnPath func(at string, isDir bool, line int)

	// ReadClipboard and WriteClipboard back the paste and copy
	// shortcuts. A nil one disables that half.
	ReadClipboard  func() string
	WriteClipboard func(string)

	// OnOutput is told each time the screen has taken something the
	// program wrote, for a window that draws when there is something
	// new rather than every frame. It is called from the goroutine
	// reading the program, after the screen has changed.
	OnOutput func()

	// OnClipboard is given what a program puts on the clipboard with
	// OSC 52. Nil ignores it. It arrives as OnBell does.
	OnClipboard func(string)

	// Now is the clock the cursor's hide is measured against. Nil means
	// time.Now.
	Now func() time.Time
}

// Terminal is a shell drawn as a widget.
//
// It is safe to build and use from the drawing goroutine only, apart
// from the callbacks in Config, which arrive from the goroutine reading
// the session.
type Terminal struct {
	cfg Config

	// mu guards term. The goroutine reading the session and the drawing
	// goroutine both reach it, and vt.Terminal is not safe for
	// concurrent use.
	mu   sync.Mutex
	term *vt.Terminal

	// g is the widget's own grid, the size of its area. The emulator
	// renders into it and Draw copies it into whatever view the layout
	// gives, so several terminals can share one layer.
	g *grid.Grid

	// out carries bytes destined for the session. Writing to a pty
	// blocks once the program stops reading its input, and both the
	// reader goroutine and the drawing goroutine produce input, so a
	// dedicated goroutine absorbs the block.
	out chan []byte

	// lanes are who types here from elsewhere, laneReady has word that one
	// holds something, and laneTurn, writeLoop's own, is whose turn it is.
	laneMu    sync.Mutex
	lanes     []*lane
	laneReady chan struct{}
	// laneHold is laneHeld, but in a test that cannot count on 10 ms.
	laneHold time.Duration
	laneTurn int

	// recoloured counts the palettes set.
	recoloured atomic.Uint64

	// pending is set by the reader when new output has been parsed, so a
	// frame with nothing to show can skip re-rendering.
	pending atomic.Bool

	// said counts how many times the program has said anything, for
	// something watching from outside that needs to know the screen
	// moved without comparing it.
	said atomic.Uint64

	// exited is set once the shell is gone.
	exited atomic.Bool

	// commandFrom is when the running command started. Only the reader
	// goroutine touches it, from the emulator's callbacks.
	commandFrom time.Time

	// toTell is what the host is to be told of what the reader parsed:
	// titles, bells, finished commands and clipboards, in order. Filled
	// under mu and run by the reader once it lets go, because the host
	// hands them to a goroutine that may be waiting for mu itself.
	toTell []func()

	// start types the start lines, and hears what it needs to from the
	// moment the terminal starts.
	start *starter

	// secret is the ask the pane is waiting on, and is nil when nobody is
	// waiting. Its own lock, because the goroutine waiting is not the one
	// that draws.
	secretMu sync.Mutex
	secret   *SecretAsk

	// answered is an ask the user answered while no caller was waiting on it, kept until one collects it.
	answered *SecretAsk

	// end is what the session reported when the program stopped, and nil
	// until it has. Written by whichever goroutine noticed the program
	// go and read by the one that draws.
	end atomic.Pointer[ending]

	// closed guards against a second Close. The queue itself is never
	// closed: a device report can be sent from the reader at any moment,
	// and closing under it would panic.
	closed atomic.Bool

	// runMu guards run, which Restart swaps while the drawing goroutine
	// may be closing or resizing.
	runMu sync.Mutex
	run   *run

	// title is what the program last called the window, kept out here so
	// the drawing goroutine can read it without waiting on the reader,
	// which holds the lock for as long as it takes to parse a flood.
	title atomic.Pointer[string]

	// size is the last size Layout gave, and haveSize tells a genuine
	// zero size from never having been laid out.
	size     ui.Size
	haveSize bool
	// mirror says the session mirrors another terminal, which answers
	// what the program asks; see session.Mirrors.
	mirror atomic.Bool
	// cells is how many cells the screen has, for the reader, which
	// holds a synchronized update to a frame of that many.
	cells atomic.Int64

	// box is the room the layout gave this terminal, which is the same
	// as size unless somebody watching has been given the size. Then
	// the screen is drawn into the top-left of the box: bigger, and what
	// does not fit is not shown here; smaller, and the rest of the box
	// is left blank.
	box ui.Size

	// held says the size is somebody else's. The layout stops setting
	// it while it is, or this window would take it straight back.
	held bool

	// sized says the session hands over whole screens, which set the
	// size. screens counts those taken, under mu, and drawnScreens how
	// many had been at the last draw.
	sized                 bool
	screens, drawnScreens uint64

	// owed says, under mu, that a screen was sent which left out the
	// sequence the program was part way through.
	owed bool

	// elsewhere says the host paints the screen somewhere other than the
	// room the layout gave it, so Draw leaves that room blank.
	elsewhere bool

	// pal is the colours the terminal draws in, kept so the window can
	// draw over the screen in them.
	pal vt.Palette

	// caption is the line above the screen, and empty for a pane without
	// one.
	caption string

	// ask is the question drawn on the pane's last row, and nil when
	// there is none. The drawing goroutine owns it.
	ask *asked

	focused bool
	encBuf  []byte

	// shownCursor is the cursor the pane last drew visible, and hidAt
	// when the program hid it. Together they hold a cursor on screen
	// across the hide and show a repaint makes.
	shownCursor grid.Cursor
	hidAt       time.Time

	// selecting is true between a press and its release, so motion is
	// only a drag when a drag started here.
	selecting bool
	// sel is the selection with its rows named by line number, as
	// vt.Screen.LineNumber names them, so it stays on its text as the
	// view scrolls through history and as output moves the text up. The
	// grid holds it in the view's rows, put there at each draw. selAt
	// is the cell of the view the pointer was last on while selecting,
	// for the wheel to carry the selection along as it scrolls.
	sel   grid.Selection
	selAt grid.Point
	// unit is what the press selects by, cells, words or lines, and
	// unitFrom and unitTo the word or line it was on, which a drag by
	// words or lines keeps whole whichever way it goes.
	unit             selUnit
	unitFrom, unitTo grid.Point
	// growing says a word or line a click picked is still growing out
	// to its ends, grown of the way from growFrom, which is what was
	// shown before: the cell clicked, or the word a triple click's
	// second picked.
	growing   bool
	grown     float32
	growFrom  grid.Selection
	growStart uint64
	// lastUnit is what the press before this one selected by, so a
	// triple click grows its line from the word the double picked.
	lastUnit selUnit
	// drawnTop is the line at the top row of the view as last drawn,
	// which is what the pointer points at: output arriving moves the
	// view's top on before the next draw shows it.
	drawnTop int
	// drawnKept is the row of the view as last drawn that a shorter
	// screen keeps: see KeptRow.
	drawnKept int

	// hoverLink is the address the pointer is over while ctrl is held,
	// and hoverRow with hoverFrom and hoverTo are the stretch of the
	// screen it runs across, so it can be underlined. All of it is the
	// drawing goroutine's.
	// drawn is what the last draw into the screen's own view drew from,
	// and over the rows it wrote over the screen with, which the next
	// draw copies again.
	drawn              drawKey
	over               []int
	hoverLink          string
	hoverRow           int
	hoverFrom, hoverTo int

	// reported is a bit per button the program was told went down, so a
	// drag or a release from a gesture it never saw the press for is
	// held back.
	reported uint8

	// watchMu guards watchers, who are told what the program says from
	// the goroutine reading it and are added and removed from whichever
	// goroutine is carrying the connection they are on.
	watchMu  sync.Mutex
	watchers []Watcher
	// followers are told the same way, and stay when the program goes.
	followers []Follower

	// ended records that the program has gone, so a watcher arriving
	// afterwards is told at once rather than waiting for output from a
	// shell that has exited.
	ended bool
}

// run is a session and the two goroutines moving bytes to and from it.
//
// A restart makes a new one rather than pointing the old goroutines at
// another session, so a loop that is about to read cannot pick up a
// session that was swapped under it.
type run struct {
	sess session.Session
	// screens is sess, when it hands over whole screens, and nil for one
	// that does not.
	screens session.ScreenReader

	// stop ends writeLoop. Close and Restart both end a run, and either
	// may follow the other, so it is closed once and no more.
	stop     chan struct{}
	stopOnce sync.Once

	// wg falls to zero once both loops have returned.
	wg sync.WaitGroup

	// letGo says the host closed this session itself and kept the pane, so
	// Close and Restart leave it alone rather than handing back the first
	// close's error a second time. The drawing goroutine owns it.
	letGo bool

	// over says the terminal has moved on to another run, so a status
	// landing late belongs to a program the pane no longer shows. It is
	// guarded by the terminal's runMu.
	over bool
}

// halt tells writeLoop to stop, however many times it is called.
func (r *run) halt() { r.stopOnce.Do(func() { close(r.stop) }) }

// New starts a terminal on the given session.
func New(cfg Config) (*Terminal, error) {
	if cfg.Session == nil {
		return nil, errors.New("terminal has no session")
	}
	pal := vt.DefaultPalette()
	if cfg.Palette != nil {
		pal = *cfg.Palette
	}
	switch {
	case cfg.Scrollback == 0:
		cfg.Scrollback = vt.DefaultScrollback
	case cfg.Scrollback < 0:
		cfg.Scrollback = 0
	}

	t := &Terminal{
		cfg: cfg,
		pal: pal,
		out: make(chan []byte, outQueue),

		laneReady: make(chan struct{}, 1),
		laneHold:  laneHeld,
	}
	t.start = newStarter(t.send, t.cursorLine, t.hasText)
	r := t.adopt(cfg.Session)
	// At least one cell: an emulator with no columns has nowhere to put
	// the cursor.
	cols, rows := max(cfg.Size.Cols, 1), max(cfg.Size.Rows, 1)
	// The size the screen really is, before any layout, so a terminal
	// that ends before it is laid out still reports the screen it has.
	t.size = ui.Size{Cols: cols, Rows: rows}
	t.g = grid.New(cols, rows, pal.FG, pal.BG)
	t.g.SelectionBG = pal.Selection
	t.term = vt.New(cols, rows, pal, cfg.Scrollback, vt.Callbacks{
		Title: func(title string) {
			kept := title
			t.title.Store(&kept)
			if cfg.OnTitle != nil {
				t.later(func() { cfg.OnTitle(title) })
			}
		},
		Bell: func() {
			if cfg.OnBell != nil {
				t.later(cfg.OnBell)
			}
		},
		// Device reports are produced while the reader holds the lock, so
		// they must not touch the session directly: a program that has
		// stopped reading would block the write and deadlock the reader
		// against every other user of the lock.
		// A pane mirroring another window's terminal answers nothing:
		// that terminal has answered, and a second answer would reach
		// the program late, as typing.
		Reply: func(b []byte) {
			if !t.mirror.Load() {
				t.send(b)
			}
		},
		ClipboardSet: func(text string) {
			if cfg.OnClipboard != nil {
				t.later(func() { cfg.OnClipboard(text) })
			}
		},
		CommandStart: func() {
			t.commandFrom = time.Now()
			t.later(t.start.started)
		},
		Prompt: func(sign vt.PromptSign, options []string) {
			own := slices.Contains(options, shellsetup.OwnPrompt)
			t.later(func() { t.start.prompt(sign, own) })
		},
		CommandDone: func(status int, ok bool) {
			if cfg.OnCommandDone != nil && !t.commandFrom.IsZero() {
				took := time.Since(t.commandFrom)
				t.later(func() { cfg.OnCommandDone(status, ok, took) })
			}
		},
	})
	t.term.SetProgram(cfg.Program)
	if cfg.Images != 0 {
		t.term.LimitImages(cfg.Images)
	}
	if cfg.Links != 0 {
		t.term.LimitLinks(cfg.Links)
	}

	t.begin(r)
	return t, nil
}

// adopt takes a session over and makes it the one this terminal is on.
// The goroutines are begun separately, so a restart can size the session
// before anything reads it.
func (t *Terminal) adopt(sess session.Session) *run {
	r := &run{sess: sess, stop: make(chan struct{})}
	r.screens, _ = sess.(session.ScreenReader)
	t.sized = r.screens != nil
	t.held = t.held && !t.sized
	t.mirror.Store(session.Mirrors(sess))
	// A resize that fails does so after the drag that asked for it, so
	// the session hands it here rather than to a caller that has gone.
	if late, ok := sess.(lateFailures); ok {
		late.ReportLate(func(err error) {
			// And not at all from a session this terminal has let go of,
			// whose resize failed on a pane that now has a program in it.
			if t.current() == r {
				t.fail(lateResize(err))
			}
		})
	}
	t.runMu.Lock()
	t.run = r
	t.runMu.Unlock()
	return r
}

// begin sets a run's goroutines going.
func (t *Terminal) begin(r *run) {
	r.wg.Add(2)
	go t.writeLoop(r)
	go t.readLoop(r)
}

// current is the run the terminal is on now.
func (t *Terminal) current() *run {
	t.runMu.Lock()
	defer t.runMu.Unlock()
	return t.run
}

// Close stops the terminal and hands back the session's error. It has to
// be called: nothing else ends the goroutines moving bytes.
func (t *Terminal) Close() error {
	if t.closed.Swap(true) {
		return nil
	}
	t.start.end()
	r := t.current()
	r.halt()
	if r.letGo {
		// The host closed this session itself and has already been told
		// how that went.
		return nil
	}
	return r.sess.Close()
}

// LetGo stops the goroutine feeding the session, for a host that is
// closing the session itself and keeping the pane.
//
// Nothing is queued for a pane whose program has gone, so that goroutine
// would otherwise sit on its select for the life of the window, holding
// the session and everything behind it.
func (t *Terminal) LetGo() {
	r := t.current()
	r.letGo = true
	r.halt()
}

// retire marks a run as one the terminal has finished with, so a status
// that lands late is not put on the program that took its place.
func (t *Terminal) retire(r *run) {
	t.runMu.Lock()
	r.over = true
	t.runMu.Unlock()
}

// Restart puts a new session under the terminal, keeping what is on the
// screen and in the scrollback, and gives both the room the pane has
// now, which re-wraps the scrollback at that width.
//
// It refuses a terminal whose program is still running, and hands back
// the old session's hangup error rather than starting a second program
// on top of one that would not go. A session the host let go of is left
// alone: the host closed it and has the error already.
func (t *Terminal) Restart(sess session.Session) error {
	if sess == nil {
		return errors.New("restart: no session to put in the pane")
	}
	if t.closed.Load() {
		return errors.New("restart: that pane is closed")
	}
	if !t.exited.Load() {
		return errors.New("restart: the program in that pane is still running")
	}

	// The old session first and all the way: its reader may still be
	// blocked on it, and two readers would take the bytes in turns.
	old := t.current()
	old.halt()
	t.retire(old)
	var err error
	if !old.letGo {
		err = old.sess.Close()
	}
	old.wg.Wait()
	if err != nil {
		return fmt.Errorf("restart: close the session that ended: %w", err)
	}
	// Input typed at the program that has gone. A new shell would run
	// half a line of it at its own prompt.
	t.drain()

	// Lines handed over for the program that ended are not for this one,
	// which starts with nothing heard from it.
	t.start.renew()
	t.exited.Store(false)
	t.end.Store(nil)
	t.revive()
	// A pane that is alive again has nothing to answer.
	t.ask = nil

	r := t.adopt(sess)
	// The pane may have been given other room while it was dead, which
	// the emulator did not take because there was nothing to take it for.
	t.setSize(t.restartSize())
	t.begin(r)
	return nil
}

// restartSize is the size a restarted terminal takes: the room the
// layout has for it, unless somebody watching holds the size.
func (t *Terminal) restartSize() ui.Size {
	if t.Held() || !t.haveSize {
		return t.size
	}
	return t.screenBox(t.box)
}

// drain throws away input queued for a session that has gone.
func (t *Terminal) drain() {
	for {
		select {
		case <-t.out:
		default:
			t.dropLanes()
			return
		}
	}
}

// Exited reports whether the shell has gone.
func (t *Terminal) Exited() bool { return t.exited.Load() }

// Dirty reports whether there is new output to draw.
func (t *Terminal) Dirty() bool { return t.pending.Load() }

// Say writes a line of the host's own onto the screen, as though the
// program had printed it, so it lands in the transcript the user then
// scrolls back through.
//
// It is for what the host has to tell the user about the pane itself.
// Nobody watching is told: a watcher reads the program, not this
// window's remarks about it. A follower is, as it is shown the screen,
// and the program's next words land under the line.
func (t *Terminal) Say(line string) {
	t.mu.Lock()
	_, _ = t.term.Write([]byte("\r\n" + line + "\r\n"))
	t.staleFollowers()
	// Counted like anything else that moved the screen, so a reader
	// holding the last one knows to take it again.
	t.said.Add(1)
	t.mu.Unlock()
	t.pending.Store(true)
	if t.cfg.OnOutput != nil {
		t.cfg.OnOutput()
	}
}

// WaitForSecret says the user has been asked to type something into this
// pane, what in asked, and gives back the ask, which ends when they have
// or when within has passed.
//
// The characters are the program's. Nothing here reads them, keeps them
// or passes them on: all this reports is that a line was typed, which is
// what lets something else stop waiting. Nothing is written on the screen
// either: the window shows the ask over the pane while it stands, from
// [Terminal.SecretAsked], and the program's screen, its cursor and the
// lines scrolled back through are the program's alone.
//
// A pane already asking for the same thing gives back that ask, so a
// caller can wait on it again, and so does one the user answered with
// nobody waiting. Something else ends that ask and starts this one.
func (t *Terminal) WaitForSecret(asked string, within time.Duration) *SecretAsk {
	t.secretMu.Lock()
	if old := t.answered; old != nil {
		t.answered = nil
		if old.asked == asked && time.Now().Before(old.until) {
			t.secretMu.Unlock()
			return old
		}
	}
	was := t.secret
	if was != nil && was.asked == asked {
		t.secretMu.Unlock()
		return was
	}
	if was != nil {
		was.finish(false)
	}
	ask := &SecretAsk{asked: asked, done: make(chan struct{}), until: time.Now().Add(within)}
	t.secret = ask
	ask.giveUp = time.AfterFunc(within, func() { t.EndSecret(ask) })
	t.secretMu.Unlock()
	return ask
}

// SecretAsk is one ask for a secret, which any number of callers may wait on.
type SecretAsk struct {
	asked  string
	done   chan struct{}
	giveUp *time.Timer
	until  time.Time

	// waiting counts the callers in AwaitSecret now.
	waiting int

	// answered is written before done is closed.
	answered bool

	// typed says the user has typed something other than the return
	// itself. A bare return answers nothing: the user pressing Enter on
	// an empty line has told nobody anything.
	typed bool
}

// AwaitSecret waits up to d, or until stop is closed, for an ask to end, and reports whether it ended and whether
// the user answered it.
func (t *Terminal) AwaitSecret(ask *SecretAsk, d time.Duration, stop <-chan struct{}) (ended, answered bool) {
	t.secretMu.Lock()
	ask.waiting++
	t.secretMu.Unlock()
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ask.done:
		ended = true
	case <-timer.C:
	case <-stop:
	}
	t.secretMu.Lock()
	defer t.secretMu.Unlock()
	ask.waiting--
	if !ended {
		select {
		case <-ask.done:
			ended = true
		default:
		}
	}
	if ended && t.answered == ask {
		t.answered = nil
	}
	return ended, ended && ask.answered
}

// SecretWaiters is how many callers wait on the pane's ask now, 0 while
// it asks nothing, for a test.
func (t *Terminal) SecretWaiters() int {
	t.secretMu.Lock()
	defer t.secretMu.Unlock()
	if t.secret == nil {
		return 0
	}
	return t.secret.waiting
}

// Done is closed once the ask has ended, answered or not.
func (a *SecretAsk) Done() <-chan struct{} { return a.done }

// finish ends the ask, with the terminal's secretMu held and the ask already taken off it.
func (a *SecretAsk) finish(answered bool) {
	a.giveUp.Stop()
	a.answered = answered
	close(a.done)
}

// answer ends the ask as answered, keeping it for the next caller when nobody is waiting, with secretMu held.
func (t *Terminal) answer(ask *SecretAsk) {
	t.secret = nil
	ask.finish(true)
	if ask.waiting == 0 {
		t.answered = ask
	}
}

// watchForSecret follows what the user types while the pane is waiting
// for a secret: the characters are the program's, and the return at the
// end of them is what says they have finished.
func (t *Terminal) watchForSecret(ev input.Event) {
	t.secretMu.Lock()
	defer t.secretMu.Unlock()
	ask := t.secret
	if ask == nil {
		return
	}
	if ev.Kind == input.KeyPress && ev.Key == input.KeyEnter {
		if !ask.typed {
			// A return with nothing before it. The ask stands.
			return
		}
		t.answer(ask)
		return
	}
	// Anything that puts characters in front of the cursor counts as the
	// user typing, whatever they are: nothing here reads them.
	if ev.Kind == input.Text || typing(ev) {
		ask.typed = true
	}
}

// typing reports whether a key press puts a character in, as against
// moving the cursor or running a shortcut.
func typing(ev input.Event) bool {
	switch ev.Key {
	case input.KeySpace, input.KeyTab:
		return true
	}
	return false
}

// Pasted says the user pasted into the pane, which answers an ask as
// typing does: a password out of a password manager arrives this way.
func (t *Terminal) pastedSecret(text string) {
	if text == "" {
		return
	}
	t.secretMu.Lock()
	defer t.secretMu.Unlock()
	ask := t.secret
	if ask == nil {
		return
	}
	ask.typed = true
	// A paste that carries a return is the whole answer, the way typing
	// one is.
	if !strings.ContainsAny(text, "\r\n") {
		return
	}
	t.answer(ask)
}

// laneSecret follows what a guest types on lane l while the pane is
// waiting for a secret, as watchForSecret does keys typed here: any
// character puts something in, and a return after one answers. A key
// that moves the cursor comes as an escape sequence, and the marks round
// a paste do too, and neither is typing. A sequence may be cut between
// two chunks, so where l is in one is kept from each to the next.
func (t *Terminal) laneSecret(l *lane, p []byte) {
	t.secretMu.Lock()
	defer t.secretMu.Unlock()
	ask := t.secret
	for _, b := range p {
		if !l.esc.typing(b) {
			continue
		}
		switch {
		case ask == nil:
		case b == '\r' || b == '\n':
			if ask.typed {
				t.answer(ask)
				ask = nil
			}
		case b >= 0x20 && b != 0x7f, b == '\t':
			ask.typed = true
		}
	}
}

// laneEsc is how far into an escape sequence what a lane is typed has
// come, as the chunks it comes in end. The terminal's secretMu guards it.
type laneEsc struct {
	// in is where in a sequence: none, just after ESC, inside a CSI, or
	// after an SS3's ESC O. csi counts the bytes of a CSI so far, and raw
	// the bytes still to come of an old mouse report, ESC [ M and three.
	in  uint8
	csi int
	raw int
}

const (
	escNone = iota
	escStart
	escCSI
	escSS3
)

// typing takes the next byte, and reports whether it is one typed rather
// than a part of an escape sequence.
func (e *laneEsc) typing(b byte) bool {
	if e.raw > 0 {
		e.raw--
		return false
	}
	switch e.in {
	case escStart:
		switch b {
		case '[':
			e.in, e.csi = escCSI, 0
		case 'O':
			e.in = escSS3
		default:
			e.in = escNone
		}
		return false
	case escCSI:
		if b >= 0x40 && b <= 0x7e {
			if b == 'M' && e.csi == 0 {
				e.raw = 3
			}
			e.in = escNone
		} else {
			e.csi++
		}
		return false
	case escSS3:
		e.in = escNone
		return false
	}
	if b == 0x1b {
		e.in = escStart
		return false
	}
	return true
}

// EndSecret ends an ask that nobody answered and forgets an answer nobody collected.
//
// A later ask is left alone: this ends the one it was given.
func (t *Terminal) EndSecret(which *SecretAsk) {
	t.secretMu.Lock()
	if which == nil || t.answered == which {
		t.answered = nil
	}
	if which != nil && t.secret != which {
		t.secretMu.Unlock()
		return
	}
	ask := t.secret
	t.secret = nil
	if ask != nil {
		ask.finish(false)
	}
	t.secretMu.Unlock()
}

// AskedForASecret reports whether the pane is waiting for one to be
// typed.
func (t *Terminal) AskedForASecret() bool {
	t.secretMu.Lock()
	defer t.secretMu.Unlock()
	return t.secret != nil
}

// SecretAsked is what the pane is waiting for the user to type, as it was
// asked for, and "" while it waits for nothing.
func (t *Terminal) SecretAsked() string {
	t.secretMu.Lock()
	defer t.secretMu.Unlock()
	if t.secret == nil {
		return ""
	}
	return t.secret.asked
}

// Layout resizes the emulator and the session to match the area, unless
// somebody else has the size or the program has gone.
func (t *Terminal) Layout(size ui.Size) {
	t.box = size
	size = t.screenBox(size)
	if t.Held() {
		// The size belongs to somebody watching. The screen keeps the
		// size they asked for and is drawn in whatever room this window
		// has for it, which is what lets their screen be the right shape
		// while this one still shows it.
		return
	}
	t.resize(size)
}

// resize gives the terminal a size, whoever decided it.
func (t *Terminal) resize(size ui.Size) {
	if t.haveSize && t.size == size {
		return
	}
	t.setSize(size)
}

// setSize resizes the emulator and the session whether the size has
// changed or not, which is how a restart tells a new session a size the
// pane has had all along.
func (t *Terminal) setSize(size ui.Size) {
	cols, rows := max(size.Cols, 1), max(size.Rows, 1)
	t.size, t.haveSize = size, true
	t.cells.Store(int64(cols) * int64(rows))

	t.mu.Lock()
	t.g.Resize(cols, rows)
	scr := t.term.Screen()
	alt, top := scr.OnAltBuffer(), scr.ViewTop()
	moved := t.term.Resize(cols, rows)
	if alt {
		// The alternate screen is not re-wrapped, so a selection on it stays on its rows.
		by := int64(scr.ViewTop() - top)
		moved = func(line uint64, col int) (uint64, int) { return uint64(max(int64(line)+by, 0)), col }
	}
	t.moveSelection(moved)
	t.staleFollowers()
	t.mu.Unlock()
	t.pending.Store(true)

	// A session that has already gone cannot be resized, and saying so
	// on every window drag would be noise.
	if err := t.current().sess.Resize(cols, rows); err != nil && !t.exited.Load() {
		t.fail(lateResize(err))
	}
}

// moveSelection keeps the selection on the text it covered when a resize re-wraps the screen.
func (t *Terminal) moveSelection(moved vt.Moved) {
	at := func(p grid.Point) grid.Point {
		if p.Y < 0 {
			return p
		}
		line, col := moved(uint64(p.Y), p.X)
		return grid.Point{X: col, Y: int(line)}
	}
	t.sel.Anchor, t.sel.Cursor = at(t.sel.Anchor), at(t.sel.Cursor)
	t.growFrom.Anchor, t.growFrom.Cursor = at(t.growFrom.Anchor), at(t.growFrom.Cursor)
	t.unitFrom, t.unitTo = at(t.unitFrom), at(t.unitTo)
}

// lateResize words a resize failure as the late news it is: a remote
// session sends the size on a goroutine, so what comes back here failed
// on an earlier drag.
func lateResize(err error) error {
	return fmt.Errorf("an earlier resize of this pane failed: %w", err)
}

// lateFailures is a session that reports a failure landing after the
// call that caused it has returned. A remote session's window-change is
// one: it is sent on a goroutine so the drag is not held up.
type lateFailures interface {
	ReportLate(func(error))
}

// Draw paints the terminal, or blanks its room when the host is drawing
// the screen elsewhere.
func (t *Terminal) Draw(v grid.View) {
	if t.elsewhere {
		// Blank rather than nothing: the screen drawn elsewhere need not
		// cover the whole of this room, and what is left of it would keep
		// whatever was painted there before.
		v.Clear()
		return
	}
	if n := t.capRows(); n > 0 {
		cols, rows := v.Size()
		t.paintCaption(v.Sub(0, 0, cols, n))
		t.draw(v.Sub(0, n, cols, rows-n), true)
		return
	}
	t.draw(v, true)
}

// Caption is the line above the screen naming the pane, and empty for a
// pane with no line above it. The program gets one row fewer while there
// is one.
func (t *Terminal) Caption() string { return t.caption }

// SetCaption puts a line above the screen, or takes it away.
func (t *Terminal) SetCaption(text string) {
	if text == t.caption {
		return
	}
	t.caption = text
	if t.Held() {
		// The size belongs to somebody watching, the same reason Layout
		// leaves it alone.
		return
	}
	t.resize(t.screenBox(t.box))
}

// capRows is how many rows the line above the screen takes.
//
// None while the host paints the screen itself, and none unless the
// screen has left a row for it: a size a watcher holds is not the
// layout's to take a row from, and a line over such a screen would cut
// its bottom row off.
func (t *Terminal) capRows() int {
	if t.caption == "" || t.elsewhere || t.box.Rows < 2 {
		return 0
	}
	if t.size.Rows > t.box.Rows-1 {
		return 0
	}
	return 1
}

// screenBox is the room left for the program once the line above it has
// its row.
//
// From the room rather than from capRows, which asks whether the screen
// has already left a row: this is what leaves it.
func (t *Terminal) screenBox(box ui.Size) ui.Size {
	if t.caption != "" && box.Rows >= 2 {
		box.Rows--
	}
	return box
}

// paintCaption draws the line above the screen.
func (t *Terminal) paintCaption(v grid.View) {
	cols, rows := v.Size()
	if cols <= 0 || rows <= 0 {
		return
	}
	bg := askBG(t.pal)
	v.Fill(grid.Cell{Rune: ' ', FG: t.pal.FG, BG: bg, Width: 1})
	v.SetString(0, 0, grid.TrimTail(t.caption, cols), t.pal.FG, bg, 0)
}

// underlined reports whether a cell is part of the link under the
// pointer.
//
// The run is counted along the joined line, so a link that the
// terminal wrapped is underlined across both rows.
func (t *Terminal) underlined(x, y, cols int) bool {
	if t.hoverLink == "" || cols <= 0 || y < t.hoverRow {
		return false
	}
	at := (y-t.hoverRow)*cols + x
	return at >= t.hoverFrom && at < t.hoverTo
}

// paintLinkTarget writes the address under the pointer along a row of
// the screen, the way a browser writes it along the bottom.
//
// A program can put any address under any words, so "click here" can
// go anywhere. Nothing else in the pane says where a link leads, and
// the user is about to click it.
//
// Along the bottom, unless the link itself is down there, in which
// case along the top: covering the thing being pointed at would be
// worse than moving.
//
// It answers the row it wrote on, or -1, so the cursor can keep off
// it.
func (t *Terminal) paintLinkTarget(v grid.View) int {
	if t.hoverLink == "" {
		return -1
	}
	cols, rows := v.Size()
	if cols <= 0 || rows <= 0 {
		return -1
	}
	y := rows - 1
	if cols > 0 && t.hoverRow+(t.hoverTo-1)/cols >= y {
		// The link reaches the bottom row, which it can across a wrap.
		y = 0
	}
	// Trimmed from the front, so the machine it goes to stays readable
	// when the path is long: that is the half that says where it goes.
	shown := t.hoverLink
	if grid.StringWidth(shown) > cols {
		shown = grid.Trim(shown, cols)
	}
	bg := askBG(t.pal)
	line := v.Sub(0, y, cols, 1)
	line.Fill(grid.Cell{Rune: ' ', FG: t.pal.FG, BG: bg, Width: 1})
	line.SetString(0, 0, shown, t.pal.FG, bg, grid.AttrUnderline)
	return y
}

// DrawScreen paints the whole screen onto a view of its own, for a host
// drawing this terminal somewhere other than where the layout put it.
func (t *Terminal) DrawScreen(v grid.View) { t.draw(v, false) }

// SetElsewhere says the host paints this terminal's screen itself, so
// the room the layout gave it is left blank.
func (t *Terminal) SetElsewhere(on bool) { t.elsewhere = on }

// Elsewhere reports whether the host is painting the screen rather than
// the layout.
func (t *Terminal) Elsewhere() bool { return t.elsewhere }

// draw copies the emulator's cells into a view, bounded by its size:
// all of them when whole is set, and otherwise only the rows that
// changed since the last draw into the same view.
//
// While the program's output is being parsed, the screen stays as it
// was drawn last, rather than the window waiting for the parse: the
// reader says the screen has something new once it is done, which
// draws it again. Dirty still reports the screen waiting.
func (t *Terminal) draw(v grid.View, whole bool) {
	if t.pending.Load() && t.mu.TryLock() {
		t.pending.Store(false)
		if readsDebug {
			log.Printf("kakel reads: the window copies the screen")
		}
		t.term.Render(t.g)
		t.drawnTop = t.term.Screen().ViewTop()
		t.drawnKept = t.term.Screen().KeptRow()
		adopted := t.screens != t.drawnScreens
		t.drawnScreens = t.screens
		t.mu.Unlock()
		if adopted {
			t.showScreens()
		}
		t.showSelection(t.drawnTop)
	}
	// Copying cell by cell rather than handing the emulator the view
	// keeps the grid's damage tracking: an unchanged cell is not written,
	// so an unchanged row stays clean.
	//
	// Reverse video and the selection highlight are resolved here rather
	// than carried over. Both live on the grid that holds them, and the
	// grid being drawn into belongs to the layout, which knows nothing
	// about either.
	//
	// Only the rows the emulator wrote since the last draw are copied,
	// and the rows written over last time, unless the view or the link
	// under the pointer changed, which can change any row.
	cols, rows := v.Size()
	key := drawKey{cols: cols, rows: rows, link: t.hoverLink, row: t.hoverRow, from: t.hoverFrom, to: t.hoverTo}
	all := whole || key != t.drawn
	for y := range rows {
		if !all && !t.g.RowDirty(y) && !slices.Contains(t.over, y) {
			continue
		}
		for x := range cols {
			c := t.g.At(x, y)
			c.FG, c.BG = t.g.FGOf(x, y), t.g.BGOf(x, y)
			c.Attr &^= grid.AttrReverse
			// The link under the pointer is underlined, so the user
			// can see what a click would follow. Only while ctrl is
			// held, which is the only time a click would follow it.
			if t.underlined(x, y, cols) {
				c.Attr |= grid.AttrUnderline
			}
			v.Set(x, y, c)
		}
	}
	// A whole draw is into some other view, and leaves what the screen's
	// own has yet to copy for it.
	var over *[]int
	if !whole {
		t.mu.Lock()
		t.g.ClearDirty()
		t.mu.Unlock()
		t.drawn = key
		t.over = t.over[:0]
		over = &t.over
	}
	named := t.paintLinkTarget(v)
	if named >= 0 && over != nil {
		*over = append(*over, named)
	}
	// Only the focused terminal touches the cursor. A grid has one and no
	// idea who owns it, so an unfocused widget writing even a hidden
	// cursor would take it from whoever has it. Clearing it once a frame
	// is the container's job.
	//
	// And none at all once the program has gone, or a pane that swallows
	// every keystroke would look like a shell sitting at a prompt.
	if t.focused && !t.exited.Load() {
		cur := t.acrossARepaint(t.g.Cursor())
		if cur.Y == named {
			// The address is written over the row the cursor is on, so
			// the cursor would sit in the middle of it.
			cur.Visible = false
		}
		v.SetCursor(cur)
	}
	// Last, over the screen: the question is the window talking, not a
	// line the program printed.
	if t.paintAsk(v) && over != nil {
		*over = append(*over, rows-1)
	}
}

// drawKey is what a draw into the screen's own view drew from besides
// the screen's rows: a change to it changes any row.
type drawKey struct {
	cols, rows    int
	link          string
	row, from, to int
}

// CursorHideGrace is how long a cursor stays on screen after the
// program hides it.
//
// Long enough to cover a repaint, short enough that a program which
// means it looks immediate.
const CursorHideGrace = 150 * time.Millisecond

// acrossARepaint holds the cursor on screen through the hide and show a
// program makes when it repaints.
//
// A program hides the cursor, paints, and shows it again. Off a pty the
// whole repaint is one read, so the frame never sees the hidden half.
// Off a connection the reads split wherever the network put them, and
// the cursor winks out for the frames in between: it flickers while
// somebody types, and each spell hidden restarts the blink as well,
// which is what makes the rhythm ragged.
//
// So a hide waits, and a show is immediate. A program that means it
// still gets its cursor hidden, a repaint's hide never reaches the
// screen, and nothing has to know which kind of pane this is.
func (t *Terminal) acrossARepaint(cur grid.Cursor) grid.Cursor {
	if cur.Visible {
		t.shownCursor, t.hidAt = cur, time.Time{}
		return cur
	}
	if !t.shownCursor.Visible {
		return cur
	}
	now := time.Now
	if t.cfg.Now != nil {
		now = t.cfg.Now
	}
	if t.hidAt.IsZero() {
		t.hidAt = now()
	}
	if now().Sub(t.hidAt) < CursorHideGrace {
		return t.shownCursor
	}
	// It stayed hidden, so the program meant it.
	t.shownCursor = grid.Cursor{}
	return cur
}

// Hold gives the size to somebody watching from another machine.
//
// A terminal's size normally comes from the layout around it, and while
// it is held it does not: the watcher's screen is the right shape, and
// this window draws what fits in the room it has. Release gives it
// back.
//
// It is the difference between looking over somebody's shoulder and
// taking a machine over. The first must not resize a screen somebody
// may be sitting in front of; the second is the case where nobody is.
//
// A terminal whose session hands over whole screens has the size they
// have, and no other.
func (t *Terminal) Hold(cols, rows int) {
	if t.sized {
		return
	}
	t.held = true
	t.resize(ui.Size{Cols: max(cols, 1), Rows: max(rows, 1)})
}

// Release gives the size back to the layout.
func (t *Terminal) Release() {
	if !t.held {
		return
	}
	t.held = false
	t.resize(t.screenBox(t.box))
}

// Held reports whether somebody else has this terminal's size: one
// watching from elsewhere, or the session itself, see
// session.ScreenReader.
func (t *Terminal) Held() bool { return t.held || t.sized }

// KeptRow is the row of the screen as last drawn that the program keeps
// when it is made shorter, rows going from the top: the cursor's, and
// under ConPTY its last row of text too. See vt.Screen.KeptRow.
func (t *Terminal) KeptRow() int { return t.drawnKept + t.capRows() }

// ScreenRoom is the room the program's screen is drawn in: the pane's
// own room, less the line above it when there is one.
func (t *Terminal) ScreenRoom() ui.Size { return t.screenBox(t.Box()) }

// Box is the room the layout has for this terminal, which differs from
// its size only while the size is held.
func (t *Terminal) Box() ui.Size {
	if !t.haveSize {
		return t.size
	}
	return t.box
}

// SetFocus takes the cursor with it: an unfocused terminal shows none.
func (t *Terminal) SetFocus(on bool) {
	t.focused = on
	t.pending.Store(true)
}

// Title returns the title the program last set, or "" if it set none.
func (t *Terminal) Title() string {
	if s := t.title.Load(); s != nil {
		return *s
	}
	return ""
}

// Focused reports whether this terminal is the one receiving keys.
func (t *Terminal) Focused() bool { return t.focused }

// Size returns the terminal's size in cells.
func (t *Terminal) Size() ui.Size { return t.size }

// EncodeKey is the bytes a key press puts into the program running
// here, encoded for the modes it has asked for.
//
// It is how something outside this window presses a key without
// touching the view: HandleKey jumps back to the live screen and drops
// the selection, which is right for somebody typing here and wrong for
// an agent working in the pane.
func (t *Terminal) EncodeKey(ev input.Event) []byte {
	return input.EncodeMode(ev, t.mode(), nil)
}

// HandleKey encodes a key for the program and sends it, or answers the
// question on the pane's last row while one is up.
func (t *Terminal) HandleKey(ev input.Event) (bool, error) {
	if t.ask != nil {
		return t.askKey(ev)
	}
	// Something is waiting to hear that the user has typed a secret
	// here. The keys go to the program as they always do; what this
	// watches for is the return at the end of them.
	if ev.Kind == input.KeyPress || ev.Kind == input.Text {
		t.watchForSecret(ev)
	}
	t.encBuf = input.EncodeMode(ev, t.mode(), t.encBuf[:0])
	if len(t.encBuf) == 0 {
		return false, nil
	}

	// Typing jumps back to the live screen, as every terminal does.
	t.mu.Lock()
	scrolled := t.term.Screen().ViewOffset() != 0
	if scrolled {
		t.term.Screen().ResetView()
	}
	t.mu.Unlock()
	if scrolled {
		t.pending.Store(true)
	}

	// Typing replaces a selection, as it does everywhere else.
	t.ClearSelection()
	t.start.took(t.encBuf)
	t.send(t.encBuf)
	return true, nil
}

// HandleMouse either reports to the program or drives the selection.
//
// A program with mouse reporting on owns the mouse, except while Shift
// is held. That is how xterm lets you select text inside a program that
// has taken the mouse over, and every terminal since has copied it.
func (t *Terminal) HandleMouse(ev input.MouseEvent) (bool, error) {
	// Before the program, which may have taken the mouse over: the
	// question is about the program and has to be answerable. It is
	// asked in the pane's own rows, so it comes before the line above
	// the screen is taken off them.
	if took, err := t.askMouse(ev); took {
		return true, err
	}
	if n := t.capRows(); n > 0 {
		if ev.Row < n {
			if ev.Kind == input.MousePress {
				// The line above the screen takes the press.
				return true, nil
			}
			// A drag or a release that wandered onto the line belongs to
			// the row under it: swallowing a release leaves the button
			// down in the program and the selection following the
			// pointer with nothing held.
			ev.Row = n
		}
		ev.Row -= n
	}
	mode, onAlt := t.mouseMode()
	if mode.Enabled() && !ev.Mods.Has(input.ModShift) {
		if ev.Kind == input.MouseRelease && ev.Button == input.MouseLeft {
			// A selection begun with Shift ends here, Shift let go
			// first: the program has the release, and nothing selects
			// on after it.
			t.selecting = false
		}
		if t.reportable(ev) {
			t.send(input.EncodeMouse(ev, mode, nil))
		}
		return true, nil
	}

	switch ev.Button {
	case input.MouseWheelUp, input.MouseWheelDown:
		if ev.Kind != input.MousePress {
			return true, nil
		}
		n := wheelLines
		if ev.Button == input.MouseWheelDown {
			n = -n
		}
		if onAlt {
			// The alternate screen has no scrollback to move through, so
			// the wheel becomes arrow keys, which is what lets less and
			// man scroll with it.
			t.sendArrows(n)
			return true, nil
		}
		t.ScrollView(n)
		if t.selecting {
			// The pointer is still on its row of the view, which shows
			// another line now: the selection follows it there.
			t.selectTo(t.selAt, t.viewTop())
		}
		return true, nil

	case input.MouseMiddle:
		// The X11 convention. Harmless elsewhere.
		if ev.Kind == input.MousePress {
			t.Paste(t.readClipboard())
		}
		return true, nil
	}

	if ev.Button != input.MouseLeft && ev.Kind != input.MouseMove {
		return false, nil
	}
	switch ev.Kind {
	case input.MousePress:
		// Ctrl and a press follows a link rather than starting a
		// selection, which is what every other terminal does.
		if ev.Mods.Has(input.ModCtrl) && t.followLink(ev.Col, ev.Row) {
			return true, nil
		}
		t.selecting = true
		at := grid.Point{X: ev.Col, Y: t.drawnTop + ev.Row}
		t.selAt = grid.Point{X: ev.Col, Y: ev.Row}
		block := ev.Mods.Has(input.ModAlt)
		t.lastUnit, t.unit = t.unit, unitOf(ev.Clicks)
		if block {
			t.unit = byCell
		}
		if t.unit == byCell {
			t.sel, t.growing = grid.Selection{Anchor: at, Cursor: at, Active: true, Block: block}, false
		} else {
			// A double click picks the word, a triple the line. Either
			// grows out to its ends: from the cell clicked, or a
			// triple from the word the double picked, as far as it
			// has grown. A selection left from before, as one the
			// click into the pane kept, is not grown from.
			if t.unit != byLine || t.lastUnit != byWord {
				t.sel, t.growing = grid.Selection{Anchor: at, Cursor: at, Active: true}, false
			}
			t.unitFrom, t.unitTo = t.unitSpan(at, t.unit)
			t.growTo(grid.Selection{Anchor: t.unitFrom, Cursor: t.unitTo, Active: true})
		}
		t.showSelection(t.drawnTop)
	case input.MouseMove:
		if !t.selecting {
			return false, nil
		}
		t.selectTo(grid.Point{X: ev.Col, Y: ev.Row}, t.drawnTop)
	case input.MouseRelease:
		t.selecting = false
		// A click that never moved is a click, not an empty selection
		// left highlighting one cell. A word one letter long, picked
		// by a double click, is a selection.
		if t.unit == byCell && t.sel.Anchor == t.sel.Cursor {
			t.ClearSelection()
		}
	}
	t.pending.Store(true)
	return true, nil
}

// LinkAt is the address of the hyperlink under a cell of the screen,
// and empty where there is none.
//
// The row is the screen's own, counted from the top of the program's
// output rather than from the top of the pane.
func (t *Terminal) LinkAt(col, row int) string {
	at, _, _ := t.linkSpanAt(col, row)
	return at
}

// linkSpanAt is the hyperlink under a cell and the columns it runs
// between, the second one past the end.
//
// A program that means a link says so with OSC 8, and that is looked
// at first. Failing that the row is read for something that looks
// like an address, which is a guess and is treated as one: only a
// written-out scheme counts.
func (t *Terminal) linkSpanAt(col, row int) (at string, from, to int) {
	cols, rows := t.g.Size()
	if col < 0 || row < 0 || col >= cols || row >= rows {
		return "", 0, 0
	}
	if id := t.g.At(col, row).Link; id != 0 {
		t.mu.Lock()
		said := t.term.LinkURL(id)
		t.mu.Unlock()
		if said != "" {
			a, b := t.runOfLink(id, col, row)
			return said, a, b
		}
	}
	// Rows the terminal wrapped are one line, so an address split
	// across two is looked at whole. The answer comes back in
	// positions along the joined line, counted from the first row.
	joined, first := t.joinedRow(row)
	pos := (row-first)*cols + col
	if found, a, b, ok := findLink(joined, pos); ok {
		return found, a, b
	}
	// Then something on the disk. After an address, because an
	// address is also a run of characters with no spaces in it.
	if found, _, a, b, ok := t.pathUnder(joined, pos); ok {
		return found, a, b
	}
	return "", 0, 0
}

// pathUnder is the file or directory named under a position along a
// joined line, as the window would open it.
func (t *Terminal) pathUnder(joined []rune, at int) (open string, line, from, to int, ok bool) {
	if t.cfg.FindPath == nil {
		return "", 0, 0, 0, false
	}
	t.mu.Lock()
	dir, _ := t.term.Dir()
	t.mu.Unlock()
	// A path in quotes, which may hold a space, and then the run of
	// characters under the pointer.
	tries := findQuotedPaths(joined, at)
	if text, line, from, to, found := findPathText(joined, at); found {
		tries = append(tries, quotedPath{text: text, line: line, from: from, to: to})
	}
	for i, p := range tries {
		// The same text twice is asked once: on a server, each is a
		// question over the connection.
		if slices.ContainsFunc(tries[:i], func(q quotedPath) bool { return q.text == p.text }) {
			continue
		}
		if open, _, real := t.cfg.FindPath(p.text, dir); real {
			return open, p.line, p.from, p.to, true
		}
	}
	return "", 0, 0, 0, false
}

// joinedRow is the whole logical line a row belongs to, one rune per
// column, and the screen row it starts on.
//
// A row the terminal wrapped is exactly as wide as the screen, so a
// position along the joined line divides by the width into a row and
// a column with nothing left over.
func (t *Terminal) joinedRow(row int) (joined []rune, first int) {
	cols, rows := t.g.Size()
	if cols <= 0 {
		return nil, row
	}
	first = row
	for first > 0 && t.g.At(cols-1, first-1).Wrapped {
		first--
	}
	last := row
	for last < rows-1 && t.g.At(cols-1, last).Wrapped {
		last++
	}
	joined = make([]rune, 0, (last-first+1)*cols)
	for y := first; y <= last; y++ {
		joined = append(joined, t.rowRunes(y)...)
	}
	return joined, first
}

// runOfLink is the stretch of one row carrying the same link number,
// which is the text the program put the address under.
func (t *Terminal) runOfLink(id uint32, col, row int) (from, to int) {
	cols, _ := t.g.Size()
	from, to = col, col+1
	for from > 0 && t.g.At(from-1, row).Link == id {
		from--
	}
	for to < cols && t.g.At(to, row).Link == id {
		to++
	}
	return from, to
}

// rowRunes is one row of the screen, one rune per column, so a column
// and an index into it are the same thing.
//
// The second half of a double-width character has no rune of its own
// and comes back as a space, which no address holds: a link is not
// found across one, which is right.
func (t *Terminal) rowRunes(row int) []rune {
	cols, _ := t.g.Size()
	out := make([]rune, cols)
	for x := range cols {
		c := t.g.At(x, row)
		if c.Rune == 0 || c.Width == 0 {
			out[x] = ' '
			continue
		}
		out[x] = c.Rune
	}
	return out
}

// SetHover says where the pointer is over the screen and what is
// held with it, so a link under it can be marked and named.
//
// The row is the screen's own. A row below zero is the pointer being
// somewhere else, which takes the marking off.
func (t *Terminal) SetHover(col, row int, mods input.Mods) {
	at, from, to := "", 0, 0
	if row >= 0 && mods&input.ModCtrl != 0 && (t.cfg.OnLink != nil || t.cfg.OnPath != nil) {
		at, from, to = t.linkSpanAt(col, row)
	}
	// The row the run is counted from is the first of the wrapped line
	// it is on, which is where linkSpanAt counted it from too.
	on := row
	if at != "" {
		_, on = t.joinedRow(row)
	}
	if at == t.hoverLink && on == t.hoverRow && from == t.hoverFrom && to == t.hoverTo {
		return
	}
	t.hoverLink, t.hoverRow, t.hoverFrom, t.hoverTo = at, on, from, to
	t.pending.Store(true)
}

// HoveredLink is the address the pointer is over, and empty when it
// is over none. It is what a window shows so the user can see where
// a link goes before following it.
func (t *Terminal) HoveredLink() string { return t.hoverLink }

// CursorAt is the pointer to draw over a cell: the hand where holding
// ctrl and clicking would follow a link, and the ordinary one
// otherwise.
//
// It is also where the pane learns where the pointer is, because the
// window asks this once a frame: a link under it is marked and named
// from what this records.
//
// Ctrl, because a plain press picks text out and a link the user
// cannot select around would be worse than one they have to hold a
// key for. The same rule VS Code and Windows Terminal use.
func (t *Terminal) CursorAt(col, row int, mods input.Mods) (ui.Cursor, bool) {
	if n := t.capRows(); n > 0 {
		if row < n {
			t.SetHover(col, -1, mods)
			return ui.CursorDefault, false
		}
		row -= n
	}
	t.SetHover(col, row, mods)
	if t.hoverLink == "" {
		return ui.CursorDefault, false
	}
	return ui.CursorPointing, true
}

// followLink opens the link under a cell, and reports whether there
// was one. The press is taken either way: a ctrl press over a pane is
// not the start of a selection.
func (t *Terminal) followLink(col, row int) bool {
	cols, rows := t.g.Size()
	if col < 0 || row < 0 || col >= cols || row >= rows {
		return false
	}
	joined, first := t.joinedRow(row)
	pos := (row-first)*cols + col
	if t.cfg.OnLink != nil {
		if found, _, _, ok := findLinkOrDeclared(t, joined, pos, col, row); ok {
			t.cfg.OnLink(found)
			return true
		}
	}
	if t.cfg.OnPath == nil {
		return false
	}
	open, line, _, _, ok := t.pathUnder(joined, pos)
	if !ok {
		return false
	}
	_, isDir, _ := t.cfg.FindPath(open, "")
	t.cfg.OnPath(open, isDir, line)
	return true
}

// findLinkOrDeclared is the address under a position: the one the
// program declared with OSC 8, or failing that one written out in the
// text.
func findLinkOrDeclared(t *Terminal, joined []rune, at, col, row int) (string, int, int, bool) {
	if id := t.g.At(col, row).Link; id != 0 {
		t.mu.Lock()
		said := t.term.LinkURL(id)
		t.mu.Unlock()
		if said != "" {
			from, to := t.runOfLink(id, col, row)
			return said, from, to, true
		}
	}
	found, a, b, ok := findLink(joined, at)
	return found, a, b, ok
}

// reportable reports whether ev belongs to a gesture the program was
// told about, remembering a press and forgetting its release. It is what
// holds back the drag and the release that follow a press a container
// kept to move the keys here.
//
// Motion with no button held belongs to no gesture, so it is always
// reported.
func (t *Terminal) reportable(ev input.MouseEvent) bool {
	if ev.Button == input.MouseNone || ev.Button.IsWheel() {
		return true
	}
	bit := uint8(1) << ev.Button
	switch ev.Kind {
	case input.MousePress:
		t.reported |= bit
		return true
	case input.MouseRelease:
		was := t.reported&bit != 0
		t.reported &^= bit
		return was
	}
	return t.reported&bit != 0
}

// FocusesFirst says a press that moves the keys to this pane does
// nothing else, so the press that starts a selection is the next one.
func (t *Terminal) FocusesFirst() bool { return true }

// CancelGesture lets go of a drag whose release will never arrive,
// because a dialog opened over the terminal or its pane left the screen.
// Left alone, the next time the pointer crossed the terminal with no
// button down it would carry on extending the selection.
func (t *Terminal) CancelGesture() { t.selecting, t.reported = false, 0 }

// SelectionText returns the text currently selected, or "" when nothing
// is.
func (t *Terminal) SelectionText() string {
	if !t.sel.Active {
		return ""
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	s := t.term.Screen()
	cols, _ := t.g.Size()
	return t.sel.Text(cols, s.LineAt)
}

// SelectAll selects every line there is, from the oldest history keeps
// to the screen's last row.
func (t *Terminal) SelectAll() {
	t.mu.Lock()
	s := t.term.Screen()
	cols, rows := s.Size()
	from, top, last := s.OldestLine(), s.ViewTop(), int(s.LineNumber(rows-1))
	t.mu.Unlock()
	t.selecting, t.growing = false, false
	t.sel = grid.Selection{Anchor: grid.Point{Y: from}, Cursor: grid.Point{X: max(cols-1, 0), Y: last}, Active: true}
	t.showSelection(top)
	t.pending.Store(true)
}

// HoldSelection goes on selecting from the selection, where cell col,row
// of the pane is in it, and reports whether it is. A move takes in more,
// by whole words, until a release, and none leaves it as it is: as a
// finger held on a selection, and dragged on from it.
func (t *Terminal) HoldSelection(col, row int) bool {
	at := grid.Point{X: col, Y: t.drawnTop + row - t.capRows()}
	if !t.sel.Contains(at.X, at.Y) {
		return false
	}
	if !t.sel.Block {
		t.selecting, t.unit = true, byWord
		t.unitFrom, t.unitTo = t.sel.Ordered()
		t.selAt = grid.Point{X: col, Y: at.Y - t.drawnTop}
	}
	return true
}

// Selecting reports whether a press is selecting, until its release.
func (t *Terminal) Selecting() bool { return t.selecting }

// DragScroll moves the view n lines back into history, as ScrollView
// does, carrying a selection being dragged along with the pointer. It
// reports whether the view moved: at the oldest line or the live screen
// it can't.
func (t *Terminal) DragScroll(n int) bool {
	was := t.viewTop()
	t.ScrollView(n)
	top := t.viewTop()
	if t.selecting {
		t.selectTo(t.selAt, top)
	}
	return top != was
}

// ClearSelection takes the selection away.
func (t *Terminal) ClearSelection() {
	t.sel, t.growing = grid.Selection{}, false
	t.g.ClearSelection()
}

// viewTop is the number of the line at the view's top row.
func (t *Terminal) viewTop() int {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.term.Screen().ViewTop()
}

// selectTo moves the selection's moving end to cell at of a view whose
// top row is line top.
//
// A drag begun by a double or triple click goes by whole words or
// lines: the one pressed on stays whole, and the one the pointer is on
// is taken whole too.
func (t *Terminal) selectTo(at grid.Point, top int) {
	t.selAt = at
	to := grid.Point{X: at.X, Y: top + at.Y}
	if t.unit == byCell {
		t.sel.Cursor = to
		t.showSelection(top)
		return
	}
	from, end := t.unitSpan(to, t.unit)
	if end.Before(t.unitTo) {
		// In a selection held, which is no one word.
		end = t.unitTo
	}
	next := grid.Selection{Anchor: t.unitFrom, Cursor: end, Active: true}
	if from.Before(t.unitFrom) {
		next.Anchor, next.Cursor = t.unitTo, from
	}
	if next != t.sel {
		// A whole word or line more, or less: it grows or shrinks
		// there rather than jumping.
		t.growTo(next)
	}
	t.showSelection(top)
}

// showSelection puts the selection on the grid, in the rows of a view
// whose top row is line top.
func (t *Terminal) showSelection(top int) {
	s := t.shown()
	if s.Active {
		s.Anchor.Y -= top
		s.Cursor.Y -= top
	}
	t.g.SetSelection(s)
}

// Copy puts the selection on the clipboard. It reports whether there was
// anything to copy.
func (t *Terminal) Copy() bool {
	text := t.SelectionText()
	if text == "" || t.cfg.WriteClipboard == nil {
		return false
	}
	t.cfg.WriteClipboard(text)
	return true
}

// Paste sends text to the program, bracketed if it asked for that.
func (t *Terminal) Paste(text string) {
	if text == "" {
		return
	}
	t.mu.Lock()
	bracketed := t.term.Screen().Bracketed()
	t.mu.Unlock()
	pasted := input.EncodePaste(text, bracketed, nil)
	t.start.took(pasted)
	t.send(pasted)
	// A password out of a password manager arrives this way, and answers
	// an ask as typing one does.
	t.pastedSecret(text)
}

// Bracketed reports whether the program asked for pastes to be marked
// as pasted, so a line break in one is not taken as Enter.
func (t *Terminal) Bracketed() bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.term.Screen().Bracketed()
}

// PasteClipboard sends whatever is on the clipboard.
func (t *Terminal) PasteClipboard() { t.Paste(t.readClipboard()) }

// ScrollView moves through the scrollback, positive for backwards.
func (t *Terminal) ScrollView(n int) {
	t.mu.Lock()
	t.term.Screen().ScrollView(n)
	t.mu.Unlock()
	t.pending.Store(true)
}

// ScrollPages moves n screenfuls through the scrollback.
func (t *Terminal) ScrollPages(n int) {
	rows := max(t.size.Rows/2, 1)
	t.ScrollView(n * rows)
}

func (t *Terminal) readClipboard() string {
	if t.cfg.ReadClipboard == nil {
		return ""
	}
	return t.cfg.ReadClipboard()
}

// mode reads the terminal state the key encoder needs.
func (t *Terminal) mode() input.Mode {
	t.mu.Lock()
	defer t.mu.Unlock()
	return input.Mode{AppCursor: t.term.Screen().AppCursor()}
}

// MouseTaken reports whether the program has the mouse for a pointer
// event with mods: it asked for mouse reports, and Shift, which keeps
// the mouse for selecting, is up. A host that scrolls smoothly asks
// this before scrolling the view itself.
func (t *Terminal) MouseTaken(mods input.Mods) bool {
	mode, _ := t.mouseMode()
	return mode.Enabled() && !mods.Has(input.ModShift)
}

// TakesWheel reports whether the program is sent the wheel, with mods, as
// reports or as arrows, where it otherwise scrolls the view.
func (t *Terminal) TakesWheel(mods input.Mods) bool {
	mode, alt := t.mouseMode()
	return (mode.Enabled() && !mods.Has(input.ModShift)) || alt
}

// mouseMode reads the mouse state and which buffer is in use, in one
// pass under the lock rather than two.
func (t *Terminal) mouseMode() (input.MouseMode, bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	scr := t.term.Screen()
	click, drag, motion, sgr := scr.MouseModes()
	return input.MouseMode{Click: click, Drag: drag, Motion: motion, SGR: sgr},
		scr.OnAltBuffer()
}

// RunningAProgram reports whether a program the shell started is what
// reads the next keystroke, rather than the shell's own line editor.
//
// It is what the shell said, through the OSC 133 marks shell setup puts
// there: a C mark means a command is running, and the next prompt ends
// it. The alternate screen counts too, and on its own: marks are not
// read there, so a full-screen program is known by the screen it asked
// for rather than by anything it said.
//
// A shell that was never taught to send marks says nothing, and the
// answer is then false. So this is "a program is reading, and the shell
// says so", never a guess -- which is what a caller weighing whether a
// keystroke is safe to send needs it to be.
func (t *Terminal) RunningAProgram() bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.term.Screen().OnAltBuffer() {
		return true
	}
	cmd := t.term.Command()
	return cmd.Integrated && cmd.Running
}

// sendArrows sends n arrow keys, up for positive.
func (t *Terminal) sendArrows(n int) {
	key := input.KeyUp
	if n < 0 {
		key, n = input.KeyDown, -n
	}
	mode := t.mode()

	var buf []byte
	for i := 0; i < n; i++ {
		buf = input.EncodeMode(
			input.Event{Kind: input.KeyPress, Key: key}, mode, buf)
	}
	t.send(buf)
}

// send queues bytes for the session. It never blocks: a program that has
// stopped reading its input cannot be helped by queueing more, and
// blocking here would freeze the window.
func (t *Terminal) send(b []byte) {
	if len(b) == 0 {
		return
	}
	// The caller reuses its buffer and the write happens later.
	cp := append([]byte(nil), b...)
	select {
	case t.out <- cp:
	default:
	}
}

// writeLoop moves queued bytes into this run's session until the run
// ends, which abandons whatever is still queued. Whatever ends a run
// hangs its session up in the same breath, so those bytes had nowhere to
// go.
func (t *Terminal) writeLoop(r *run) {
	defer r.wg.Done()
	for {
		b := t.nextInput(r)
		if b == nil {
			return
		}
		if readsDebug {
			log.Printf("kakel writes: %d bytes %q", len(b), b[:min(len(b), 64)])
		}
		if _, err := r.sess.Write(b); err != nil {
			t.fail(fmt.Errorf("write session: %w", err))
			t.finish(r)
			return
		}
	}
}

// nextInput waits for something to write to the session: what is queued,
// and only when nothing is, what a lane holds. It is nil once the run
// ends.
func (t *Terminal) nextInput(r *run) []byte {
	for {
		select {
		case <-r.stop:
			return nil
		case b := <-t.out:
			return b
		default:
		}
		if b := t.nextTyped(); b != nil {
			return b
		}
		select {
		case <-r.stop:
			return nil
		case b := <-t.out:
			return b
		case <-t.laneReady:
		}
	}
}

// later keeps f to run once the reader lets go of the emulator lock.
// The emulator calls back with the lock held.
func (t *Terminal) later(f func()) { t.toTell = append(t.toTell, f) }

// readLoop copies this run's session output into the emulator until it
// ends.
func (t *Terminal) readLoop(r *run) {
	defer r.wg.Done()
	buf := make([]byte, readChunk)
	// A synchronized update reaches the emulator whole; see syncer.
	updates := &syncer{write: func(b []byte) {
		t.mu.Lock()
		_, _ = t.term.Write(b)
		// And to anyone watching from another machine, who is shown
		// the same bytes rather than a second rendering of them: what
		// they see is then what is on this screen. Still under the
		// lock, so a chunk cannot be handed on after a screen that was
		// taken once it was parsed.
		t.tell(b)
		t.payOwed()
		// Counted under the lock, so a reader that takes the lock sees
		// the screen and the count from the same moment.
		t.said.Add(1)
		told := t.toTell
		t.toTell = nil
		t.mu.Unlock()
		for _, f := range told {
			f()
		}
	}, cells: func() int { return int(t.cells.Load()) }}
	var lastRead time.Time
	for {
		n, scr, err := r.read(buf)
		if scr != nil {
			t.takeScreen(updates, scr)
		}
		if readsDebug && n > 0 {
			logRead(buf[:n], &lastRead)
		}
		if n > 0 {
			wrote, began := updates.feed(buf[:n])
			if began != 0 {
				time.AfterFunc(syncLimit, func() {
					if updates.expire(began) {
						t.outputArrived()
					}
				})
			}
			if wrote {
				t.outputArrived()
			}
		}
		if err != nil {
			if updates.flush() {
				t.outputArrived()
			}
			if !errors.Is(err, io.EOF) {
				t.fail(fmt.Errorf("read session: %w", err))
			}
			t.finish(r)
			return
		}
	}
}

// readsDebug is set by KAKEL_DEBUG_READS=1, which logs each read of a
// session's output, as logRead says, each time the window copies a
// screen, and each write of input to the session: for finding where an
// animation's frames are cut, and what a key sent.
var readsDebug = os.Getenv("KAKEL_DEBUG_READS") == "1"

// logRead logs one read of output: how long after the read before it,
// how big, and the markers in it that may start or end a frame.
func logRead(b []byte, last *time.Time) {
	now := time.Now()
	gap := time.Duration(0)
	if !last.IsZero() {
		gap = now.Sub(*last)
	}
	*last = now
	var marks []string
	for _, m := range [...]struct{ name, seq string }{
		{"sync-begin", "\x1b[?2026h"}, {"sync-end", "\x1b[?2026l"}, {"hide-cursor", "\x1b[?25l"},
		{"show-cursor", "\x1b[?25h"}, {"home", "\x1b[H"}, {"row1", "\x1b[1;1H"}, {"clear", "\x1b[2J"},
	} {
		if n := bytes.Count(b, []byte(m.seq)); n > 0 {
			marks = append(marks, fmt.Sprintf("%s×%d", m.name, n))
		}
	}
	head := b[:min(len(b), 24)]
	log.Printf("kakel reads: +%.2f ms, %d bytes %v, starting %q", float64(gap.Microseconds())/1000, len(b), marks, head)
}

// outputArrived says the screen has taken something new to draw.
func (t *Terminal) outputArrived() {
	// Told before the screen says it has something new, which a caller
	// may wait on to know the output was taken.
	t.start.wrote()
	t.pending.Store(true)
	if t.cfg.OnOutput != nil {
		t.cfg.OnOutput()
	}
}

// ending is what a session reported when its program stopped. A nil
// error is a program that ended with nothing to report.
type ending struct{ err error }

// Ending is what the session said when the program stopped, and whether
// it has stopped at all.
//
// It is the exit status, for a host that has to say how the program
// ended: an error the caller can unwrap for a status, or nil for a
// program that ended with nothing to report.
func (t *Terminal) Ending() (error, bool) {
	e := t.end.Load()
	if e == nil {
		return nil, false
	}
	return e.err, true
}

// finish records that the shell has gone and tells the host, first that
// it went and then what it ended with.
func (t *Terminal) finish(r *run) {
	if t.exited.Swap(true) {
		return
	}
	// Start lines have no program left to type into, and the one started
	// in its place next is not the one they were for.
	t.start.end()
	// Whoever is watching from elsewhere, before the window is told:
	// their pane is drawing this program and has no other way to learn
	// it has gone.
	t.endWatchers()
	// And anything waiting for the user to type into that program:
	// typing into a pane whose program has gone tells nobody anything.
	t.EndSecret(nil)
	t.tellHost()
	go t.collect(r)
}

// collect waits for the program's status and tells the host again once
// there is one.
//
// On a goroutine of its own, because Wait blocks for as long as the
// program runs and a run ends here on a broken input as well as a broken
// output.
func (t *Terminal) collect(r *run) {
	if !t.keepEnding(r, r.sess.Wait()) {
		return
	}
	t.tellHost()
}

// keepEnding records what a run's program ended with and reports whether
// it was kept. A status landing after the pane took another program is
// dropped: it is not that program's.
func (t *Terminal) keepEnding(r *run, err error) bool {
	t.runMu.Lock()
	defer t.runMu.Unlock()
	if r.over || t.run != r {
		return false
	}
	t.end.Store(&ending{err: err})
	return true
}

// tellHost says the program has gone, if the host asked to be told.
func (t *Terminal) tellHost() {
	if t.cfg.OnExit != nil {
		t.cfg.OnExit()
	}
}

// fail reports a session error to the host. There is nowhere to return
// one from a goroutine, and a terminal whose pipe has broken is not
// going to recover, so the host is told and decides.
func (t *Terminal) fail(err error) {
	if t.cfg.OnError != nil {
		t.cfg.OnError(err)
	}
}

// SetPalette gives the terminal the colours it draws in, and moves what
// the program has already printed into the new theme.
func (t *Terminal) SetPalette(pal vt.Palette) {
	t.mu.Lock()
	t.term.Screen().SetPalette(pal)
	t.pal = pal
	t.g.DefaultFG, t.g.DefaultBG = pal.FG, pal.BG
	t.g.SelectionBG = pal.Selection
	t.g.MarkAllDirty()
	t.sendScreen()
	t.staleFollowers()
	t.mu.Unlock()
	t.recoloured.Add(1)
	t.pending.Store(true)
}

// Recoloured counts the times the terminal was given other colours to
// draw in.
func (t *Terminal) Recoloured() uint64 { return t.recoloured.Load() }

// PressPaste sends the key a program reads as paste, which is Ctrl+V.
//
// It is for an image that has been put on the machine's clipboard from
// somewhere else: the program reads that clipboard itself, so what it
// needs is the keystroke rather than any text.
func (t *Terminal) PressPaste() {
	b := input.EncodeMode(input.Event{Kind: input.KeyPress, Key: input.KeyV, Mods: input.ModCtrl}, t.mode(), nil)
	t.start.took(b)
	t.send(b)
}
