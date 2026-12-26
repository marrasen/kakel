package app

import (
	"slices"
	"strconv"

	"github.com/marrasen/gunim"
	"github.com/marrasen/gunim/driver"
	"github.com/marrasen/gunim/geom"
	"github.com/marrasen/gunim/widget/dock"
	"github.com/marrasen/kakel/serve"
	"github.com/marrasen/kakel/settings"
	"github.com/marrasen/kakel/words"
)

// kakel's own windows on this screen, as against the windows of other
// computers it connects to (see windows.go). Every pane is in one of
// them. The program serves them all: each window shows its own panes,
// with its own pane in front, and the one the user last worked in is
// the window in front, where new panes, questions and notices go.
//
// In the switcher, a pane dragged onto another of the windows moves
// there, and one let go outside every window opens a window of its
// own.

// ownWin is one of kakel's windows.
type ownWin struct {
	id int
	c  gunim.Client
	// gw is the window itself, to open the next window from, and nil in
	// a test.
	gw *gunim.Window
	// focus is the pane with the keyboard here while another window is
	// in front; the window in front keeps its own in the program's
	// state.
	focus string
	// asking says the window asks whether to close, and gone that it is
	// on its way out.
	asking, gone bool
	// pings and bells count what this window sends echoes out for, and
	// the bells rung in its panes.
	pings Pings
	bells uint64
	// stage is where its stage is in it, size its own size and tabsAt
	// where each pane's tab is, from the pane's top left, as it last
	// said; overview says All Panes is open over it.
	stage    geom.Rect
	size     geom.Size
	tabsAt   map[string]geom.Rect
	overview bool
	// dock is how large its panes are laid out, their bars with them, and
	// cell a terminal's cell, as it last said.
	dock, cell geom.Size
	// fresh says it opened while All Panes was over the screen, and
	// has not shown yet.
	fresh bool
	// files says it held file manager panes alone as its last pane
	// closed, so where it was is kept as a file manager window's.
	files bool
	// fromLayout is the ID of the layout it was opened from, or last
	// saved as, and fromRev that layout's Rev then.
	fromLayout, fromRev string
	// filled counts, as app.fills, when a layout last filled it: 0 for
	// never.
	filled int
	// mirror is the window of a kakel of the user's own it shows, nil for none.
	mirror *mirror
	// name is what the user called it, "" for nothing, and called what it is called, set by nameWindows, after
	// calledAs, its layout's name then.
	name, called, calledAs string
	// arrangedBy is what the last kakel to arrange this window called that arrangement.
	arrangedBy string
	// hidden says it opened unseen, for what another kakel opened here while no window of kakel showed, and has
	// not been shown since; hiddenFor names the kakels it was opened for, each said once (see farwindows.go).
	// said are those of hiddenFor its notice has been shown for, and logged those the Window Log has it for.
	hidden    bool
	hiddenFor []string
	said      []string
	logged    map[string]bool
	// phone is the phone this window is the own window of, the zero Phone for none (see phonewindow.go).
	phone serve.Phone
}

// windowIn is an intent from one of the windows, or word that it
// closed.
type windowIn struct {
	w      *ownWin
	env    gunim.Envelope
	closed bool
}

// Intents for the program's own windows.
type (
	// WindowFocused says the window the intent came from has the
	// keyboard, which puts it in front.
	WindowFocused struct{}
	// CloseWindow closes the window it came from, after asking while
	// panes are open there. The last window asks as Exit does.
	CloseWindow struct{}
	// ShowWindow brings kakel's window numbered Window to the front.
	ShowWindow struct{ Window int }
	// PaneToWindow moves a pane into the window the intent came from,
	// on a stage of its own.
	PaneToWindow struct{ Pane string }
	// PaneToNewWindow moves a pane into a window of its own, opened
	// with its top left corner at At, in the space of the window the
	// intent came from, and Size large.
	PaneToNewWindow struct {
		Pane string
		At   geom.Point
		Size geom.Size
	}
)

// PaneDrag is what a pane dragged out of the switcher carries: the
// pane, the window it is in, and where the image of it is held, from
// its top left corner.
type PaneDrag struct {
	Pane   string
	Window int
	Grab   geom.Point
}

// WindowOpener opens another window, placed at at in from's space, size
// large, or with place set, there on the screen; and returns its client
// and the window. It runs on a goroutine of its own.
type WindowOpener func(from *gunim.Window, at geom.Point, size geom.Size, place *driver.Placement) (gunim.Client, *gunim.Window, error)

// addWindow adds a window to the program's, and returns it. What it
// asks for is heard once serveWin starts listening.
func (a *app) addWindow(c gunim.Client, gw *gunim.Window) *ownWin {
	return a.addWindowHow(c, gw, false)
}

// addWindowHow is addWindow, for a window opened unseen where hidden says: it is never put in front.
func (a *app) addWindowHow(c gunim.Client, gw *gunim.Window, hidden bool) *ownWin {
	a.nextWin++
	w := &ownWin{id: a.nextWin, c: c, gw: gw, hidden: hidden}
	a.wins = append(a.wins, w)
	a.keepWindow(w.id)
	if a.cur == nil && !hidden {
		a.cur = w
	}
	if hidden {
		// Nobody here sees it: what waits for a window waits on.
		return w
	}
	// A notice that asks, posted with no window open, has waited for
	// this one.
	for i := range a.st.Notices {
		if n := &a.st.Notices[i]; n.win == 0 && len(n.Buttons) > 0 {
			n.win = w.id
		}
	}
	return w
}

// serveWin hands what w asks for to the program's goroutine, and word
// once it has closed.
func (a *app) serveWin(w *ownWin) {
	c := w.c
	go func() {
		for env := range c.Intents() {
			if a.toFilePane(env) {
				continue
			}
			a.intents <- windowIn{w: w, env: env}
		}
		a.intents <- windowIn{w: w, closed: true}
	}()
}

// winByID returns the window numbered id, or nil.
func (a *app) winByID(id int) *ownWin {
	for _, w := range a.wins {
		if w.id == id {
			return w
		}
	}
	return nil
}

// ownerOf returns the window pane id is in, or nil.
func (a *app) ownerOf(id string) *ownWin {
	if n, ok := a.paneWin(id); ok {
		return a.winByID(n)
	}
	return nil
}

// front puts w in front: the program's focus becomes w's.
func (a *app) front(w *ownWin) {
	// A window that doesn't show here is never in front: what kakel says and asks there, nobody would see
	if w == nil || w == a.cur || w.hidden {
		return
	}
	if a.cur != nil {
		a.cur.focus = a.st.Focus
	}
	a.cur = w
	a.st.Focus = w.focus
}

// focus gives pane id the keyboard, putting its window in front.
func (a *app) focus(id string) {
	a.front(a.ownerOf(id))
	a.st.Focus = id
}

// focusIn returns the pane with the keyboard in w.
func (a *app) focusIn(w *ownWin) string {
	if w == a.cur {
		return a.st.Focus
	}
	return w.focus
}

// setFocusIn gives pane id the keyboard in w, leaving the window in
// front as it is.
func (a *app) setFocusIn(w *ownWin, id string) {
	if w == a.cur {
		a.st.Focus = id
		return
	}
	w.focus = id
}

// panesIn returns the panes in w, in the sidebar's order.
func (a *app) panesIn(w *ownWin) []Pane {
	var out []Pane
	for _, p := range a.st.Panes {
		if n, ok := a.paneWin(p.ID); ok && n == w.id {
			out = append(out, p)
		}
	}
	return out
}

// refocus gives w's keyboard to another of its panes once the pane
// with it, gone, has left: next when that is in w, or the pane before
// the one gone, at i in the list of every pane, or else nothing.
func (a *app) refocus(w *ownWin, gone, next string, i int) {
	if w == nil || a.focusIn(w) != gone {
		return
	}
	if n, ok := a.paneWin(next); ok && next != "" && n == w.id {
		a.setFocusIn(w, next)
		return
	}
	// The nearest pane before it in the sidebar, or else the first.
	before, first := "", ""
	for k, p := range a.st.Panes {
		if n, ok := a.paneWin(p.ID); !ok || n != w.id || p.ID == gone {
			continue
		}
		if first == "" {
			first = p.ID
		}
		if k < i {
			before = p.ID
		}
	}
	if before == "" {
		before = first
	}
	a.setFocusIn(w, before)
}

// moveToWindow moves pane id into w, as a tab of its group with the
// keyboard, with the keyboard there.
func (a *app) moveToWindow(id string, w *ownWin) {
	from := a.ownerOf(id)
	if from == nil || from == w {
		return
	}
	i := slices.IndexFunc(a.st.Panes, func(p Pane) bool { return p.ID == id })
	next := a.take(id)
	a.refocus(from, id, next, i)
	a.putIn(id, w.id)
	a.setFocusIn(w, id)
}

// paneToNewWindow opens a window at in.At and moves in.Pane into it.
func (a *app) paneToNewWindow(in PaneToNewWindow) { a.paneToNewWindowFrom(in, nil) }

// paneToNewWindowFrom is paneToNewWindow, with in.At in from's space,
// or the window in front's for nil.
func (a *app) paneToNewWindowFrom(in PaneToNewWindow, space *gunim.Window) {
	from := a.ownerOf(in.Pane)
	if from == nil {
		return
	}
	if len(a.panesIn(from)) == 1 {
		// Its window's only pane: the window is where it was wanted
		// already.
		return
	}
	a.openWindowFrom(space, in.At, in.Size, nil, func(w *ownWin) bool {
		from := a.ownerOf(in.Pane)
		if from == nil || len(a.panesIn(from)) == 1 {
			return false
		}
		a.moveToWindow(in.Pane, w)
		return true
	})
}

// openWindowFrom opens a window at at, size large, in gw's space, or the
// window in front's for nil, or with place set, there on the screen; and
// once it is open hands it to then, and puts it in front. When then says
// there is nothing for it after all, the window closes again.
func (a *app) openWindowFrom(gw *gunim.Window, at geom.Point, size geom.Size, place *driver.Placement, then func(w *ownWin) bool) {
	a.openWindowOr(gw, at, size, place, then, nil)
}

// openWindowOr is openWindowFrom, calling failed, when set, after saying a window could not open.
func (a *app) openWindowOr(gw *gunim.Window, at geom.Point, size geom.Size, place *driver.Placement, then func(w *ownWin) bool, failed func()) {
	a.openWindowHow(gw, at, size, place, false, then, failed)
}

// openWindowHow is openWindowOr, the window opened unseen where hidden says: it opens from no other window, and
// does not come to the front.
func (a *app) openWindowHow(gw *gunim.Window, at geom.Point, size geom.Size, place *driver.Placement, hidden bool, then func(w *ownWin) bool, failed func()) {
	open := a.openWindow
	if hidden && a.openHidden != nil {
		open = a.openHidden
	}
	if open == nil {
		a.failed("Couldn't open another window", "This kakel can't open windows.")
		if failed != nil {
			failed()
		}
		return
	}
	switch {
	case hidden:
		gw = nil
	case gw == nil && a.cur != nil && !a.cur.gone:
		gw = a.cur.gw
	}
	a.opening++
	go func() {
		c, nw, err := open(gw, at, size, place)
		a.events <- func() {
			a.opening--
			if err != nil {
				a.failed("Couldn't open another window", err.Error())
				if failed != nil {
					failed()
				}
				return
			}
			w := a.addWindowHow(c, nw, hidden)
			a.serveWin(w)
			_ = c.SetTheme(a.st.Theme)
			if !then(w) {
				a.letWindowGo(w)
				return
			}
			if hidden {
				return
			}
			a.front(w)
			// Opened from All Panes, which takes the keyboard back once
			// the window has shown.
			w.fresh = a.over.c != nil
		}
	}()
}

// closeWindow closes w, after asking while it holds more than one
// pane: one is what the user sees closing. The last window asks as Exit
// does.
func (a *app) closeWindow(w *ownWin) {
	// The last shown, a window hidden here or not: nothing would be left to find it by
	if len(a.shownWins()) <= 1 && !w.hidden && !a.inTray() {
		a.askToQuit()
		return
	}
	panes := slices.DeleteFunc(a.panesIn(w), a.nothingToLose)
	var ids []string
	for _, p := range panes {
		ids = append(ids, p.ID)
	}
	ops := a.fileOpsIn(ids)
	guests := a.guestsOfWindow(w)
	closeNow := func() {
		// The window it showed there stays as it is
		w.mirror = nil
		for _, p := range a.panesIn(w) {
			a.remove(p.ID)
		}
		a.letWindowGo(w)
	}
	if len(panes) <= 1 && ops == 0 && guests == 0 {
		closeNow()
		return
	}
	if w.asking {
		return
	}
	w.asking = true
	var open []string
	if ops > 0 {
		open = append(open, words.ManyOf(ops, "copy running", "copies running"))
	}
	if len(panes) > 0 {
		open = append(open, words.ManyOf(len(panes), "pane", "panes"))
	}
	if guests > 0 {
		open = append(open, words.ManyOf(guests, "guest", "guests"))
	}
	a.askThen(a.ctx, Ask{
		Title: "Close this window?", Text: "Still open here: " + listOf(open) + ".",
		Yes: "Close", Danger: true,
	}, func(ans AskAnswered) {
		w.asking = false
		if !ans.Yes || w.gone {
			return
		}
		closeNow()
	})
}

// liveWins returns the windows not on their way out.
func (a *app) liveWins() []*ownWin {
	var out []*ownWin
	for _, w := range a.wins {
		if !w.gone {
			out = append(out, w)
		}
	}
	return out
}

// letWindowGo has w leave, and puts another window in front if it was.
func (a *app) letWindowGo(w *ownWin) {
	if w.gone {
		return
	}
	if live := a.shownWins(); len(live) == 1 && live[0] == w || a.filesWin(w) {
		// The last one, going into the tray, or a file manager's: where
		// it was is kept.
		a.keepPlaceOf(w)
	}
	w.gone = true
	w.c.Leave()
	a.windowLeft(w)
}

// windowLeft puts another window in front of w, gone, and hands it
// w's questions.
func (a *app) windowLeft(w *ownWin) {
	if a.cur != w {
		return
	}
	// Only one shown here, and none where none is: a.cur stays the one gone, as when the last closes in the tray
	for _, o := range a.wins {
		if !o.gone && !o.hidden {
			a.front(o)
			break
		}
	}
	if a.cur == w {
		return
	}
	for i := range a.st.Asks {
		if a.st.Asks[i].win == w.id {
			a.st.Asks[i].win = a.cur.id
		}
	}
}

// windowClosed forgets w, closed, and closes any panes left in it.
func (a *app) windowClosed(w *ownWin) {
	// A share that had it whole has it no more: shown with Remove.
	a.pickClosed(settings.ItemWindow, strconv.Itoa(w.id))
	w.gone = true
	a.windowLeft(w)
	for _, p := range a.panesIn(w) {
		a.remove(p.ID)
	}
	a.wins = slices.DeleteFunc(a.wins, func(o *ownWin) bool { return o == w })
	a.layout.Windows = slices.DeleteFunc(a.layout.Windows, func(o dock.Window) bool { return o.ID == w.id })
	if a.closedWindow != nil && w.gw != nil {
		a.closedWindow(w.gw)
	}
}

// leaveEmpty lets a window with no panes go, while another window
// stays open.
func (a *app) leaveEmpty() {
	for _, w := range a.liveWins() {
		// A window shown stays for another shown, not for a hidden one: nothing would be left on the screen
		others := a.liveWins()
		if !w.hidden {
			others = a.shownWins()
		}
		if len(others) > 1 && len(a.panesIn(w)) == 0 && !(w == a.cur && (len(a.machines.Dialing()) > 0 || a.opening > 0 || a.starting > 0)) {
			a.letWindowGo(w)
		}
	}
}

// stateFor is st, the state of every window, as w shows it: its own
// panes, its own pane in front, and the questions and notices for it,
// less a question asked in a window of its own.
func (a *app) stateFor(w *ownWin, st State) State {
	st.Window, st.Behind = w.id, w != a.cur
	st.MirrorOf = ""
	if w.mirror != nil {
		st.MirrorOf = a.machines.Name(w.mirror.machine)
	}
	st.Pings, st.Bells = w.pings, w.bells
	st.SaveWindow, st.SaveFrom = 0, ""
	if from := a.savesFrom(w); from != nil {
		st.SaveWindow, st.SaveFrom = from.id, from.fromLayout
	}
	st.Panes = a.panesIn(w)
	st.Focus = a.focusIn(w)
	st.Asks = slices.DeleteFunc(slices.Clone(st.Asks), func(q Ask) bool { return q.win != w.id || q.alone })
	st.Notices = slices.DeleteFunc(slices.Clone(st.Notices), func(n Notice) bool { return n.win != w.id })
	st.Views = slices.DeleteFunc(slices.Clone(st.Views), func(v Viewed) bool { return v.win != w.id })
	st.Secrets.Editing = slices.DeleteFunc(slices.Clone(st.Secrets.Editing), func(e SecretEdit) bool { return e.win != w.id })
	st.Secrets.History, st.Secrets.histories = st.Secrets.histories[w.id], nil
	return st
}

// bringHere gives pane id the keyboard in the window in front, moving
// it there from another window first, for a pane asked for again: the
// jobs, a log, the help.
func (a *app) bringHere(id string) {
	if a.isTool(a.cur) {
		// Asked for in a tool window: shown where it is.
		a.focusRaised(id)
		return
	}
	if w := a.ownerOf(id); w != nil && w != a.cur {
		a.moveToWindow(id, a.cur)
	}
	a.st.Focus = id
}

// frontID numbers the window in front, and is 0 before there is one.
func (a *app) frontID() int {
	if a.cur == nil {
		return 0
	}
	return a.cur.id
}
