package guestview

import (
	"math"
	"slices"
	"time"

	"github.com/marrasen/gunim"
	"github.com/marrasen/gunim/anim"
	"github.com/marrasen/gunim/geom"
	"github.com/marrasen/gunim/icon"
	gi "github.com/marrasen/gunim/input"
	"github.com/marrasen/gunim/paint"
	"github.com/marrasen/gunim/theme"
	"github.com/marrasen/gunim/widget"
	"github.com/marrasen/gunim/widget/dock"

	"github.com/marrasen/kakel/guestconn"
	"github.com/marrasen/kakel/guestlook"
	"github.com/marrasen/kakel/input"
	"github.com/marrasen/kakel/look"
	"github.com/marrasen/kakel/termview"
	"github.com/marrasen/kakel/ui"
	"github.com/marrasen/kakel/winkeys"
)

// narrowAt is the width under which the window's panes stand one at a
// time, as the tabs of one group: a phone has room for no more. lowAt is
// the height under which they do for a finger: a phone on its side.
var (
	narrowAt = theme.Length("kakel.page.narrow", 600)
	lowAt    = theme.Length("kakel.page.low", 500)
)

// windowPage is the shared window: a bar of what it is and how it
// stands, the host's panes as they stand there, and, over them while the
// connection is lost, what is being done about that.
//
// The panes follow the host's, until the guest picks one themselves.
// From then each side has its own tabs in front, and the panes come, go
// and move as the host's do, until the guest follows the host again.
//
// On a page with room for the host's panes side by side, the guest
// arranges them as it likes too: drags a tab to another group, or to a
// pane's side to split it, and closes a tab, which closes it for the
// guest alone. From then the panes stand as the guest has them, and a
// pane the host opens joins those it stood beside at the host's, until
// the guest arranges them like the host again.
type windowPage struct {
	p   *page
	bar *bar
	// head folds the bar away in full screen, where only the tabs stand
	// at the top, with unfill at their right end to give the screen back.
	// full says the page fills the screen.
	head   *widget.Fold
	unfill *widget.Fold
	full   bool
	// over is how far down the panes began at the last layout, and risen
	// how far the tabs had risen into the band: what is over them is
	// filled as the bar is, or as far as they have risen, as the tabs are.
	over, risen float32
	dock        *dock.Dock
	// tabs is the dock, in the host's own colours, and picture draws it
	// as the host's window, whole.
	tabs    *widget.Themed
	picture *picture
	keys    *KeyRow
	veil    *veil
	// windows moves between the host's windows where the panes stand one
	// at a time, and win is the one they stand in then, -1 for none.
	// going is a pane of the window picked, to come to as it is laid out.
	windows *switcher
	win     int
	going   string
	// keymap is what the terminals and the page do themselves.
	keymap *ui.Keymap

	st    State
	panes map[string]*paneView
	// host is the layout as the host has it, and themes the count of the
	// theme the panes wear.
	host   dock.Layout
	themes int
	// arranged says the guest has arranged the panes itself, as mine has
	// them, and closed are the panes it closed. The host's panes have
	// them all as they are, still.
	arranged bool
	mine     dock.Layout
	closed   map[string]bool
	// follow says the guest has picked nothing, and hostIn is the pane
	// the host was in last.
	follow bool
	hostIn string
	laid   bool
	// narrow says the panes stand one at a time, and loose that they
	// fill the page rather than stand as the host's window, whole, which
	// is too large to read here.
	narrow bool
	loose  bool
	shown  []string
	// bereft says the pane the guest was in has gone, and no other has been
	// come to since.
	bereft bool
	// wants is a pane to take the keyboard once it is laid out.
	wants string
	// room is the page's, as it was laid out last.
	room geom.Size
	// title is that of the pane the guest is in.
	title string
	// text is the size of the terminals' text, and pinch the terminal a
	// pinch goes on in, what the size was as it began, how far the fingers
	// have spread since, and when they were last heard of.
	text  float32
	pinch struct {
		on          bool
		in          *term
		from, scale float32
		last        time.Time
	}
	// cover is how much of the page a phone's keyboard took at the last
	// layout, and moved when that or the size of the text last changed:
	// no terminal says what it has room for until they have stood a while.
	cover float32
	moved time.Time
}

// The size of the terminals' text: to begin with, the least and most it
// can be, and the step the keys change it by.
const (
	firstText, leastText, mostText float32 = 15, 8, 32
	textStep                       float32 = 1
)

// settleFor is how long the keyboard and the size of the text stand
// before the terminals say what they have room for: a phone's keyboard
// slides in over several frames, and each size said resizes the program.
const settleFor = 250 * time.Millisecond

func newWindowPage(p *page) *windowPage {
	w := &windowPage{p: p, keymap: shortcuts(), panes: map[string]*paneView{}, closed: map[string]bool{}, follow: true, win: -1, text: textIn(p.cfg.TextSize)}
	w.st, w.themes = p.st, p.st.Themes
	w.bar, w.veil = newBar(w), newVeil(w)
	w.keys = NewKeyRow()
	w.keys.Target = func() KeyTarget {
		if v, ok := w.panes[w.dock.Active()]; ok && v.term != nil {
			return v.term
		}
		return nil
	}
	w.keys.OnTextSize = func(step float32, u *gunim.UI) { w.setText(w.text+step, u) }
	w.windows = newSwitcher(w)
	w.head = widget.NewFold(w.bar, true)
	w.unfill = sideFold(iconButton(icon.Minimize, "Exit Full Screen", func(u *gunim.UI) { u.SetFullScreen(false) }), false)
	w.dock = dock.NewDock(guestlook.LayoutWindow)
	// Locked where the panes stand one at a time, as narrows says.
	w.dock.Content = func(id string) gunim.Node { return w.pane(id) }
	w.dock.Face = func(n *dock.Node) dock.Face {
		pn, _ := p.paneOf(n.ID)
		f := dock.Face{Title: pn.Title, Icon: iconOf(pn), Closable: true}
		if n.ID == w.hostIn && w.st.HostName != "" {
			f.Badge, f.BadgeInk = w.st.HostName, &hostInk
		}
		return f
	}
	w.dock.OnChange = func(c dock.Change, u *gunim.UI) gunim.Intent {
		switch c := c.(type) {
		case dock.Show:
			w.picked(c.ID, u)
		case dock.Move, dock.Resize, dock.Close:
			w.rearrange(c, u)
		case dock.Detach:
			// A page has no window to give it: the tab goes back.
			w.dock.SetLayout(w.dock.Arrangement(), u)
		}
		w.retitle(u)
		return nil
	}
	w.tabs = widget.NewThemed(w.dock, w.tabsLook())
	w.picture = newPicture(w)
	return w
}

// tabsLook is what the dock and its tabs are drawn in: with room for a
// finger where the panes stand one at a time, and otherwise as the host
// has them, so that its panes are laid out as large.
func (w *windowPage) tabsLook() theme.Theme {
	if w.p.touch && w.narrow {
		return forFingers(w.st.Theme.Theme)
	}
	return w.st.Theme.Theme
}

// ownPage reports whether the panes fill the page, standing side by
// side as the guest arranged them or as the host has them, rather than
// as the host's window, whole.
func (w *windowPage) ownPage() bool { return w.arranged || w.loose }

// cell is how large the terminals' cells are to be at most: the host's,
// where the panes are the host's window, whole, so all have its one size
// of text, and none where they stand one at a time, each as large as the
// page has room for.
func (w *windowPage) cell() geom.Size {
	if _, said := w.picture.hostRoom(); !said || w.narrow || w.ownPage() {
		return geom.Size{}
	}
	return w.st.Cell
}

// sized has the picture and the terminals' text go to the sizes the host
// and the page say. Where the page sets the sizes, the terminals' text is
// the page's own size, and each program has the room its pane has.
func (w *windowPage) sized(u *gunim.UI) {
	w.picture.set(u)
	cell := w.cell()
	for _, v := range w.panes {
		if t := v.term; t != nil {
			t.SetFitted(w.fitted(v.id), u)
			t.SetSizedHere(!w.fitted(v.id), u)
			t.SetCell(cell, u)
		}
	}
}

// updateKeys shows the row of keys while it is of use: a finger is at the
// page, the guest may type, and a terminal has the keyboard. Where the host
// sets the size, the text fills the pane at the size that fits the host's
// screen, and the keys that size it do nothing.
func (w *windowPage) updateKeys(u *gunim.UI) {
	sizing := TextSizing{AtLeast: w.text <= leastText, AtMost: w.text >= mostText}
	if t, ok := w.keys.Target().(*term); !ok || t.Fitted() {
		sizing.Why = sizedBy(w.st.HostName)
	}
	w.keys.Update(w.p.touch && w.may(), sizing, u)
}

// textIn is size as the size of the terminals' text can be: the first
// one for none.
func textIn(size float32) float32 {
	if !(size > 0) {
		return firstText
	}
	return min(max(size, leastText), mostText)
}

// setText has the terminals' text a size, gliding there, and saves it on
// the device once no pinch is changing it.
func (w *windowPage) setText(size float32, u *gunim.UI) {
	size = textIn(size)
	if size == w.text {
		return
	}
	w.text, w.moved = size, u.Now()
	for _, v := range w.panes {
		if t := v.term; t != nil {
			t.SetTextSize(size, u)
		}
	}
	if !w.pinch.on {
		w.saveText()
	}
	w.updateKeys(u)
}

// saveText saves the size of the terminals' text on the device.
func (w *windowPage) saveText() {
	if save := w.p.cfg.SaveTextSize; save != nil {
		save(w.text)
	}
}

// pinched sizes the terminals' text as two fingers spread or close on t,
// in whole steps.
func (w *windowPage) pinched(t *term, e gi.Pinch, u *gunim.UI) {
	switch e.Phase {
	case gi.PinchStart:
		w.pinch.on, w.pinch.in, w.pinch.from, w.pinch.scale, w.pinch.last = true, t, w.text, 1, u.Now()
	case gi.PinchMove:
		if !(e.Scale > 0) {
			return
		}
		if !w.pinch.on {
			// One ended as unheard of: from here, as a new one.
			w.pinch.on, w.pinch.from, w.pinch.scale = true, w.text, 1
		}
		w.pinch.in, w.pinch.last = t, u.Now()
		w.pinch.scale *= e.Scale
		want := w.pinch.from * w.pinch.scale
		if want < leastText || want > mostText {
			// Past the least or most, the fingers turning back turn the
			// size back at once.
			w.pinch.scale = textIn(want) / w.pinch.from
		}
		w.setText(float32(math.Round(float64(want/textStep)))*textStep, u)
	case gi.PinchEnd:
		w.endPinch()
	}
}

// pinchLost is how long a pinch goes unheard of before it is taken to
// have ended: the rest of one whose terminal left the page goes nowhere.
const pinchLost = 2 * time.Second

// endPinch ends the pinch going on, if one does, and saves the size it
// came to.
func (w *windowPage) endPinch() {
	if w.pinch.on {
		w.pinch.on, w.pinch.in = false, nil
		w.saveText()
	}
}

// settled reports whether the keyboard and the size of the text have
// stood long enough at now for the terminals to say what they have room
// for. A pinch whose terminal has left, or that has not been heard of for
// a while, has ended.
func (w *windowPage) settled(now time.Time) bool {
	if t := w.pinch.in; w.pinch.on && (now.Sub(w.pinch.last) >= pinchLost || !w.showsTerm(t)) {
		w.endPinch()
	}
	return !w.pinch.on && now.Sub(w.moved) >= settleFor
}

// showsTerm reports whether t is the terminal of one of the panes, on the
// page.
func (w *windowPage) showsTerm(t *term) bool {
	v, ok := w.panes[t.v.id]
	return ok && v.term == t && w.p.u != nil && w.p.u.Presence(t) != gunim.Exiting
}

// fitted reports whether pane id's terminal is drawn fitted to the host's
// screen: unless the page sets the size, and the host holds to it there.
func (w *windowPage) fitted(id string) bool {
	pn, _ := w.p.paneOf(id)
	return !w.st.GuestSizes || pn.HostSized
}

// shortcuts are kakel's own, of what there is to do here, and those a Mac
// copies and pastes with.
func shortcuts() *ui.Keymap {
	keys := ui.NewKeymap()
	keys.MustBind(map[ui.Chord]string{
		{Key: input.KeyV, Mods: input.ModCtrl | input.ModShift}:   "edit.paste",
		{Key: input.KeyV, Mods: input.ModSuper}:                   "edit.paste",
		{Key: input.KeyInsert, Mods: input.ModShift}:              "edit.paste",
		{Key: input.KeyC, Mods: input.ModCtrl | input.ModShift}:   "edit.copy",
		{Key: input.KeyC, Mods: input.ModSuper}:                   "edit.copy",
		{Key: input.KeyInsert, Mods: input.ModCtrl}:               "edit.copy",
		{Key: input.KeyPageUp, Mods: input.ModShift}:              "view.scrollUp",
		{Key: input.KeyPageDown, Mods: input.ModShift}:            "view.scrollDown",
		{Key: input.KeyTab, Mods: input.ModCtrl}:                  "pane.next",
		{Key: input.KeyTab, Mods: input.ModCtrl | input.ModShift}: "pane.previous",
		{Key: input.KeyPageDown, Mods: input.ModCtrl}:             "tab.next",
		{Key: input.KeyPageUp, Mods: input.ModCtrl}:               "tab.previous",
	})
	return keys
}

// shortcut does what a key the terminal left is the shortcut for.
func (w *windowPage) shortcut(e gi.Event, u *gunim.UI) bool {
	k, ok := e.(gi.KeyPress)
	if !ok {
		return false
	}
	ev, ok := winkeys.Event(k)
	if !ok {
		return false
	}
	id, _ := w.keymap.Lookup(ui.ChordOf(ev))
	switch id {
	case "pane.next", "pane.previous":
		w.dock.StepPane(id == "pane.next", u)
		w.picked(w.dock.Active(), u)
	case "tab.next", "tab.previous":
		w.dock.StepTab(id == "tab.next", u)
	default:
		return false
	}
	return true
}

// terms are the window's terminals.
func (w *windowPage) terms(yield func(*termview.Term) bool) {
	for _, v := range w.panes {
		if v.term != nil && !yield(v.term.Term) {
			return
		}
	}
}

// pane is the view of pane id, made on first use.
func (w *windowPage) pane(id string) *paneView {
	v, ok := w.panes[id]
	if !ok {
		v = newPaneView(w, id)
		w.panes[id] = v
	}
	return v
}

// may reports whether what is typed reaches the host.
func (w *windowPage) may() bool { return w.st.CanType && !w.st.Lost }

// update shows st.
func (w *windowPage) update(st State, u *gunim.UI) {
	was, in := w.st, w.dock.Active()
	w.st = st
	if st.Themes != w.themes {
		w.tabs.Use(w.tabsLook())
	}
	w.sized(u)
	for id, v := range w.panes {
		if st.Conn != was.Conn && !was.Lost {
			// Another connection already, too soon to be seen: what was
			// typed meanwhile is for nobody.
			v.deaf = u.Now().Add(deafFor)
		}
		_, here := w.p.paneOf(id)
		if !w.may() || st.Conn != was.Conn || !here {
			v.cut(u)
		}
		v.update(u)
		if !here {
			delete(w.panes, id)
		}
	}
	w.themes = st.Themes
	w.host = st.Layout
	if st.Room != was.Room || st.Cell != was.Cell || st.GuestSizes != was.GuestSizes || (len(st.Windows) > 1) != (len(was.Windows) > 1) {
		// The host's window may be too large to read whole now, or no
		// longer.
		w.narrows(u)
	}
	if st.HostIn != w.hostIn || st.HostName != was.HostName {
		if w.follow && st.HostIn != w.hostIn {
			// The host went into a pane the guest closed: following,
			// the guest goes too, and it comes back.
			delete(w.closed, st.HostIn)
		}
		w.hostIn = st.HostIn
		if w.follow && st.HostIn != "" {
			w.dock.SetActive(st.HostIn, u)
		}
		// The host's name moves to its tab.
		w.dock.Refresh(u)
	}
	w.arrange(u)
	if w.follow && st.HostIn != "" && w.dock.Active() == st.HostIn {
		w.take(st.HostIn, u)
	}
	w.mourn(in, u)
	w.bar.update(st, u)
	w.retitle(u)
	w.veil.update(st, u)
	w.updateKeys(u)
	u.Invalidate()
}

// mourn has the pane the guest comes to, where the one it was in has gone,
// take nothing typed right away: that may be the end of a line the other
// had the beginning of.
func (w *windowPage) mourn(in string, u *gunim.UI) {
	if in != "" {
		if _, here := w.p.paneOf(in); !here {
			w.bereft = true
		}
	}
	if now := w.dock.Active(); w.bereft && now != "" {
		if _, here := w.p.paneOf(now); here {
			w.bereft = false
			w.pane(now).deaf = u.Now().Add(deafFor)
		}
	}
}

// arrange has the dock show the host's panes, with the guest's own tabs
// in front once it has picked any, and one at a time on a narrow page.
func (w *windowPage) arrange(u *gunim.UI) {
	was := w.dock.Arrangement()
	active := w.dock.Active()
	l := w.host.Clone()
	if w.arranged {
		w.mine = w.mend(was, active)
		if w.follow && w.mine.Node(w.hostIn) != nil {
			// In front, as the host has it.
			w.mine.Show(w.hostIn)
		}
		l = w.mine.Clone()
	} else if !w.follow {
		keepFronts(&l, was, active)
	}
	win := -1
	if w.narrow && len(l.Items()) > 0 {
		if w.follow && slices.Contains(l.Items(), w.hostIn) {
			// Not shown until it is in front, so not the dock's yet.
			active = w.hostIn
		}
		if w.going != "" && slices.Contains(l.Items(), w.going) {
			active = w.going
		}
		items := l.Items()
		if len(w.st.Windows) > 1 {
			// One window's panes at a time.
			win = w.winOf(active)
			if win < 0 {
				win = w.winOfAny(items)
			}
			items = w.inWindow(items, win)
		}
		if !slices.Contains(items, active) {
			active = ""
			for _, id := range l.Shown(guestlook.LayoutWindow) {
				if slices.Contains(items, id) {
					active = id
					break
				}
			}
		}
		group := ""
		if g := l.GroupOf(active); g != nil {
			group = g.ID
		}
		if win >= 0 {
			// The same row of tabs from one window to the next, which
			// slides the one in as the other goes.
			if at := was.Window(guestlook.LayoutWindow); at != nil && at.Root != nil && at.Root.Kind == dock.Group {
				group = at.Root.ID
			}
			if w.win >= 0 && win != w.win {
				// The last window's panes, as far as they are still here.
				last := slices.DeleteFunc(was.Items(), func(id string) bool { return l.Node(id) == nil })
				both := append(slices.Clone(last), items...)
				if win < w.win {
					both = append(slices.Clone(items), last...)
				}
				w.dock.SetLayout(oneGroup(both, active, group), u)
			}
		}
		l = oneGroup(items, active, group)
	}
	w.going, w.win = "", win
	w.dock.SetLayout(l, u)
	w.windows.update(w.st.Windows, win, u)
	if w.arranged && w.follow && !w.narrow && l.Node(w.hostIn) != nil {
		w.dock.SetActive(w.hostIn, u)
	}
	w.sayShown(u)
}

// mend is the guest's own arrangement with the host's panes as they are
// now: without those the host closed, and with those it opened, each in
// the group of a pane it stands beside at the host's. A pane the guest
// closed stays closed until the host goes into it while the guest
// follows, or the guest follows again. was is what the page shows, and
// active the pane the guest is in.
func (w *windowPage) mend(was dock.Layout, active string) dock.Layout {
	host := w.host.Items()
	for id := range w.closed {
		if !slices.Contains(host, id) {
			delete(w.closed, id)
		}
	}
	l := w.mine.Clone()
	l.Mend(func(id string) bool { return slices.Contains(host, id) && !w.closed[id] })
	for _, id := range host {
		if w.closed[id] || l.Node(id) != nil {
			continue
		}
		to := dock.Target{At: nearGroup(l, w.host, id, active), Win: guestlook.LayoutWindow, Index: -1}
		if win := w.winOf(id); win >= 0 && len(w.inWindow(l.Items(), win)) == 0 {
			// A window new here, or whose panes the guest all closed,
			// stands beside the rest, as the host's windows do.
			to = dock.Target{Win: guestlook.LayoutWindow, Side: dock.Right}
		}
		if !l.Add(id, to) {
			l.Add(id, dock.Target{Win: guestlook.LayoutWindow, Index: -1})
		}
	}
	keepFronts(&l, was, active)
	return l
}

// nearGroup is the group in l a pane new to it goes to: that of a pane
// it stands beside at the host's, of the pane the guest is in, or "" for
// the window's first.
func nearGroup(l, host dock.Layout, id, active string) string {
	if g := host.GroupOf(id); g != nil {
		for _, k := range g.Items() {
			if k == id {
				continue
			}
			if lg := l.GroupOf(k); lg != nil && l.Node(k) != nil {
				return lg.ID
			}
		}
	}
	if g := l.GroupOf(active); g != nil && l.Node(active) != nil {
		return g.ID
	}
	return ""
}

// winOf is the host's window pane id stands in, -1 for none.
func (w *windowPage) winOf(id string) int {
	return slices.IndexFunc(w.st.Windows, func(win Window) bool { return slices.Contains(win.Panes, id) })
}

// winOfAny is the window the first of ids that stands in one stands in,
// the first window for none.
func (w *windowPage) winOfAny(ids []string) int {
	for _, id := range ids {
		if win := w.winOf(id); win >= 0 {
			return win
		}
	}
	return 0
}

// inWindow is those of ids that stand in the host's window win.
func (w *windowPage) inWindow(ids []string, win int) []string {
	if win < 0 || win >= len(w.st.Windows) {
		return nil
	}
	return slices.DeleteFunc(slices.Clone(ids), func(id string) bool { return !slices.Contains(w.st.Windows[win].Panes, id) })
}

// toWindow has the panes of the host's window win stand on the page, one
// at a time, where the guest picked it: the next window slides in as the
// last slides out, the pane in front there, as the host has it, takes
// the keyboard, and the guest follows the host no more.
func (w *windowPage) toWindow(win int, u *gunim.UI) {
	if win < 0 || win >= len(w.st.Windows) || win == w.win {
		return
	}
	panes := w.st.Windows[win].Panes
	for _, id := range panes {
		// Those the guest closed come back, rather than an empty window.
		delete(w.closed, id)
	}
	id := panes[0]
	for _, shown := range w.host.Shown(guestlook.LayoutWindow) {
		if slices.Contains(panes, shown) {
			id = shown
			break
		}
	}
	w.unfollow(u)
	w.going = id
	w.arrange(u)
	w.picked(w.dock.Active(), u)
	w.retitle(u)
	u.Invalidate()
}

// rearrange carries out what the guest did to the panes: moved a tab,
// split a pane, slid a divider, or closed a tab, which closes it for the
// guest alone. From then the panes stand as the guest has them.
func (w *windowPage) rearrange(c dock.Change, u *gunim.UI) {
	if w.narrow {
		return
	}
	l, in := w.dock.Arrangement(), w.dock.Active()
	var gone []string
	if cl, ok := c.(dock.Close); ok {
		if n := l.Node(cl.ID); n != nil {
			gone = n.Items()
		}
	}
	if !l.Apply(c) {
		return
	}
	for _, id := range gone {
		w.closed[id] = true
	}
	first := !w.arranged
	w.arranged, w.mine = true, l
	w.dock.SetLayout(l, u)
	w.sayShown(u)
	if first {
		// The panes leave the host's picture for the page.
		w.sized(u)
		w.bar.arranging(true, u)
	}
	if id := w.dock.Active(); id != "" && slices.Contains(gone, in) {
		// The pane beside the one closed has the keyboard.
		w.take(id, u)
	}
	u.Invalidate()
}

// arrangeLikeHost has the panes stand as the host's again: those the
// guest closed come back, each where the host has it.
func (w *windowPage) arrangeLikeHost(u *gunim.UI) {
	if !w.arranged {
		return
	}
	w.arranged, w.mine = false, dock.Layout{}
	clear(w.closed)
	w.bar.arranging(false, u)
	w.arrange(u)
	w.sized(u)
	w.narrows(u)
	if id := w.dock.Active(); id != "" {
		w.take(id, u)
	}
	w.retitle(u)
	u.Invalidate()
}

// keepFronts puts in front in l the tabs that were in front in was, active
// before the others, where they still stand.
func keepFronts(l *dock.Layout, was dock.Layout, active string) {
	fronts := was.Shown(guestlook.LayoutWindow)
	// The last one shown in a group is in front of it.
	if i := slices.Index(fronts, active); i >= 0 {
		fronts = append(slices.Delete(fronts, i, i+1), active)
	}
	for _, id := range fronts {
		if l.Node(id) != nil {
			l.Show(id)
		}
	}
}

// sayShown tells the program which panes are on the screen, when that is
// new.
func (w *windowPage) sayShown(u *gunim.UI) {
	if shown := w.dock.Shown(); !w.laid || !slices.Equal(shown, w.shown) {
		w.laid = true
		w.shown = shown
		u.Send(w.p, Shown{slices.Clone(shown)})
	}
}

// picked hears that the guest picked pane id: from now on it has tabs of
// its own in front, and goes nowhere with the host.
func (w *windowPage) picked(id string, u *gunim.UI) {
	w.unfollow(u)
	w.sayShown(u)
	w.take(id, u)
}

// unfollow has the guest follow the host no more, from the pane it is in.
func (w *windowPage) unfollow(u *gunim.UI) {
	if !w.follow {
		return
	}
	w.follow = false
	if id := w.dock.Active(); id != "" {
		// Where it is first, for the host to hear that it stays there.
		u.Send(w.p, In{id})
	}
	u.Send(w.p, Follows{false})
	w.bar.following(false, u)
}

// followHost has the guest follow the host again: the host's tabs in
// front, and the pane the host is in.
func (w *windowPage) followHost(u *gunim.UI) {
	if w.follow {
		return
	}
	w.follow = true
	// The pane the host is in comes back if the guest closed it.
	delete(w.closed, w.hostIn)
	u.Send(w.p, Follows{true})
	w.bar.following(true, u)
	w.arrange(u)
	if w.hostIn != "" {
		w.take(w.hostIn, u)
	}
	w.retitle(u)
	u.Invalidate()
}

// retitle names the bar and the browser's tab after the pane the guest is
// in.
func (w *windowPage) retitle(u *gunim.UI) {
	title, id := "", w.dock.Active()
	if pn, ok := w.p.paneOf(id); ok {
		title = pn.Title
	}
	if title == w.title {
		// The same words, maybe now another pane's: its next title
		// takes their place at once.
		w.bar.titleOf = id
		return
	}
	w.title = title
	w.bar.retitle(id, title, u)
	w.p.sayTitle(u)
}

// take gives pane id the keyboard.
func (w *windowPage) take(id string, u *gunim.UI) {
	w.dock.SetActive(id, u)
	w.retitle(u)
	if w.p.dialog != nil || u.HasFocus(w.pane(id)) {
		return
	}
	v := w.pane(id)
	switch {
	case v.term == nil && v.face.says != "":
		// What is typed is for none of the others.
		u.Focus(nil)
		u.Send(w.p, In{id})
	case u.Presence(v) == gunim.Exiting:
		// Not in the tree yet: once it is laid out.
		w.wants = id
	default:
		// It says so itself as it has it.
		u.FocusFirstLaidOut(v)
	}
}

// keyboard gives the keyboard to the pane it is in.
func (w *windowPage) keyboard(u *gunim.UI) {
	if id := w.dock.Active(); id != "" {
		w.take(id, u)
	}
}

// setAway hears that the page lost the keyboard, or has it back.
func (w *windowPage) setAway(away bool, u *gunim.UI) {
	for t := range w.terms {
		t.SetAway(away, u)
	}
}

// ring hears pane id's bell: the pane lights a moment.
func (w *windowPage) ring(id string, u *gunim.UI) {
	if v, ok := w.panes[id]; ok {
		v.ring(u)
	}
}

// hint says the guest may only watch, as it typed in v.
func (w *windowPage) hint(v *paneView, u *gunim.UI) {
	if !w.bar.swing.Active() {
		u.Announce(canWatch)
	}
	w.bar.shake(u)
	v.warn(u)
}

// touched hears that a finger is at the page, or a mouse is again.
func (w *windowPage) touched(u *gunim.UI) {
	w.tabs.Use(w.tabsLook())
	w.updateKeys(u)
	w.narrows(u)
}

// narrows has the panes stand one at a time where there is room for no
// more, and as the host's where there is.
func (w *windowPage) narrows(u *gunim.UI) {
	narrow, loose := w.narrowIn(w.room, u.Theme())
	if w.room == (geom.Size{}) || narrow == w.narrow && loose == w.loose {
		return
	}
	w.narrow, w.loose = narrow, loose
	w.dock.Locked = narrow
	w.bar.narrow(narrow, u)
	w.tabs.Use(w.tabsLook())
	w.sized(u)
	w.arrange(u)
	u.Invalidate()
}

// narrowIn reports whether the panes stand one at a time in room, and
// loose whether they fill it, side by side, as the host's window, whole,
// would be drawn too small to read, or on a page a finger is at, to
// touch. A finger has them one at a time then, unless the guest has
// arranged them; on a desktop they fill the page, where the guest may
// arrange them.
func (w *windowPage) narrowIn(room geom.Size, th *theme.Live) (narrow, loose bool) {
	if room.W < narrowAt.Get(th) || w.p.touch && room.H < lowAt.Get(th) {
		return true, false
	}
	// The picture has the room under the bar.
	if w.picture.readable(geom.Sz(room.W, room.H-barHeight.Get(th)), th) {
		return false, false
	}
	if w.p.touch && !w.arranged {
		return true, false
	}
	return false, true
}

// Children implements [gunim.Composite].
func (w *windowPage) Children() []gunim.Node {
	return []gunim.Node{w.picture, w.keys.Node(), w.head, w.veil, w.unfill, w.windows.fold}
}

// fills follows the page filling the screen, or leaving it: the bar
// folds away, and the way back comes, or the other way round.
func (w *windowPage) fills(full bool, u *gunim.UI) {
	w.head.SetOpen(!full, u)
	w.unfill.SetOpen(full, u)
	w.bar.fill.SetOpen(!full && w.p.cfg.CanFill, u)
	w.windows.update(w.st.Windows, w.win, u)
}

// top is how far down the panes begin, with band at the top for the
// system to draw over, the bar, bar tall, as tall as head shows it, and
// tabs, the height of a bar of tabs. As the bar folds away in full screen
// the tabs rise into the band, keeping what is under them clear of it,
// where the panes fill the page; where they are the host's window, whole,
// a row of the way back takes the bar's place. on is how far they are the
// latter, strip how tall that row is, and risen how far the tabs have
// risen, from none to all the way.
func top(band, head, bar, tabs, on float32) (top, strip, risen float32) {
	folded := 1 - min(max(head/max(bar, 1), 0), 1)
	strip, risen = tabs*folded*on, folded*(1-on)
	return band + head - min(band, tabs)*risen + strip, strip, risen
}

// Layout implements [gunim.Node].
func (w *windowPage) Layout(c gunim.Constraints, f gunim.Frame, kids gunim.Children) geom.Size {
	size := c.Max
	th := f.Theme
	if f.Keyboard != w.cover {
		w.cover, w.moved = f.Keyboard, f.Now
	}
	// A phone's keyboard takes none of the page's own height, and the
	// band along its top all of it.
	if room := geom.Sz(size.W, size.H+f.Keyboard-w.p.band); room != w.room {
		w.room = room
		if w.p.u != nil {
			// Once this layout is done.
			w.p.u.After(0, w.narrows)
		}
	}
	if u := w.p.u; u != nil && u.FullScreen() != w.full {
		w.full = !w.full
		full := w.full
		u.After(0, func(u *gunim.UI) { w.fills(full, u) })
	}
	hk := kids.At(2)
	hs := hk.Layout(gunim.Constraints{Min: geom.Sz(size.W, 0), Max: geom.Sz(size.W, barHeight.Get(th))})
	ks := kids.At(1).Layout(gunim.Constraints{Min: geom.Sz(size.W, 0), Max: size})
	kids.At(1).Place(geom.Pt(0, size.H-ks.H))
	tabs := dock.BarHeight.Get(w.tabs.ThemeScope())
	on := min(max(w.picture.on.Value(), 0), 1)
	y, strip, risen := top(w.p.band, hs.H, barHeight.Get(th), tabs, on)
	// The window switcher stands under the bar, which it is part of.
	sk := kids.At(5)
	ss := sk.Layout(gunim.Constraints{Min: geom.Sz(size.W, 0), Max: geom.Sz(size.W, size.H)})
	sk.Place(geom.Pt(0, y))
	y += ss.H
	// The bar rises with the tabs, so it never lies over them.
	hk.Place(geom.Pt(0, w.p.band-min(w.p.band, tabs)*risen))
	// The way back stands at the right end of the tabs, which leave it
	// room, or of its own row.
	uk := kids.At(4)
	us := uk.Layout(gunim.Constraints{Max: geom.Sz(size.W, tabs)})
	pad := barPad.Get(th)
	uk.Place(geom.Pt(size.W-pad-us.W, y-strip+(tabs-us.H)/2))
	w.dock.Corner = (us.W + pad*min(us.W/24, 1)) * (1 - on)
	rest := geom.Sz(size.W, max(size.H-y-ks.H, 0))
	for _, i := range []int{0, 3} {
		kids.At(i).Layout(gunim.Tight(rest))
		kids.At(i).Place(geom.Pt(0, y))
	}
	w.over, w.risen = y, risen
	if id := w.wants; id != "" && w.p.u != nil {
		w.wants = ""
		w.p.u.After(0, func(u *gunim.UI) {
			if w.dock.Active() == id && u.Presence(w.pane(id)) != gunim.Exiting {
				w.take(id, u)
			}
		})
	}
	return size
}

// Paint implements [gunim.Node]: over the panes, the bar's fill, and as
// the bar folds away where the tabs rise into the band, the tabs' fill.
func (w *windowPage) Paint(p *paint.Painter, f gunim.Frame, box geom.Size, kids gunim.Children) {
	if w.over > 0 {
		r := geom.Rect{Max: geom.Pt(box.W, w.over)}
		p.RRect(r, 0, paint.Solid(widget.MenubarFill.Get(f.Theme)))
		if k := w.risen; k > 0.001 {
			func() {
				defer p.Layer(paint.LayerOpts{Bounds: r, Opacity: k})()
				p.RRect(r, 0, paint.Solid(widget.Background.Get(f.Theme)))
				p.RRect(r, 0, paint.Solid(dock.BarFill.Get(w.tabs.ThemeScope())))
			}()
		}
	}
	for k := range kids.All {
		k.Paint(p)
	}
}

// veil lies over the panes while the connection is lost, and says so. The
// panes show through it as they were.
type veil struct {
	anim.Group
	w  *windowPage
	on *anim.Float
	// way is how far what it says makes way for a dialog.
	way  *anim.Float
	lost bool
	body *widget.Flex
	says *widget.Pages
	said string
}

// veilShade is how much of what is under the veil it hides, veilWide how
// wide what it says is, and veilPad the room round that.
var (
	veilShade  = theme.Number("kakel.page.veil.shade", 0.72)
	veilWide   = theme.Length("kakel.page.veil.wide", 320)
	veilPad    = theme.Length("kakel.page.veil.pad", 22)
	veilRadius = widget.DialogRadius
)

func newVeil(w *windowPage) *veil {
	v := &veil{w: w, on: anim.NewFloat(0), way: anim.NewFloat(0)}
	v.Add(v.on, v.way)
	title := widget.NewLabel(lostTitle)
	title.Face = widget.BoldFont
	v.said = lostSays
	v.says = widget.NewPages(veilLabel(v.said))
	v.says.InTurn = true
	leave := widget.NewButton("Leave")
	leave.OnClick = func(u *gunim.UI) gunim.Intent {
		w.p.askLeave(u)
		return nil
	}
	v.body = widget.Column(title, v.says, busyBar(), leave)
	v.body.Cross = widget.CrossCenter
	return v
}

func veilLabel(s string) *widget.Label {
	l := widget.NewLabel(s)
	l.Color = quietInk
	return l
}

// update shows whether the connection is lost, and what is said of it.
func (v *veil) update(st State, u *gunim.UI) {
	if st.Lost != v.lost {
		v.lost = st.Lost
		v.on.Animate(anim.OnOff(st.Lost), widget.Settle.Get(u.Theme()))
		if st.Lost {
			u.Announce(lostTitle + ". " + lostSays)
		}
	}
	says := lostSays
	if st.Why != "" {
		says = st.Why + " Trying again…"
	}
	if st.Lost && says != v.said {
		v.said = says
		v.says.Show(veilLabel(says), geom.Pt(0, 1), u)
	}
}

// asking has what the veil says make way for a dialog, or come back.
func (v *veil) asking(on bool, u *gunim.UI) {
	v.way.Animate(anim.OnOff(on), widget.Quick.Get(u.Theme()))
	u.Invalidate()
}

// Covers implements [gunim.Shaped]: what is under the veil is not
// clicked.
func (v *veil) Covers(geom.Point) bool { return v.lost }

// Handle implements [gunim.Handler].
func (v *veil) Handle(e gi.Event, _ *gunim.UI) bool {
	switch e.(type) {
	case gi.PointerDown, gi.PointerUp, gi.PointerMove, gi.Scroll:
		return v.lost
	}
	return false
}

// Children implements [gunim.Composite].
func (v *veil) Children() []gunim.Node { return []gunim.Node{v.body} }

// Layout implements [gunim.Node].
func (v *veil) Layout(c gunim.Constraints, f gunim.Frame, kids gunim.Children) geom.Size {
	k := kids.At(0)
	if !v.lost && v.on.Value() < 0.001 {
		// Not there, for the keyboard either.
		k.Layout(gunim.Constraints{})
		return c.Max
	}
	pad := veilPad.Get(f.Theme)
	w := max(min(veilWide.Get(f.Theme), c.Max.W-4*pad), 0)
	s := k.Layout(gunim.Constraints{Min: geom.Sz(w, 0), Max: geom.Sz(w, 0)})
	k.Place(geom.Pt((c.Max.W-s.W)/2, (c.Max.H-s.H)/2))
	return c.Max
}

// Paint implements [gunim.Node].
func (v *veil) Paint(p *paint.Painter, f gunim.Frame, box geom.Size, kids gunim.Children) {
	on := min(max(v.on.Value(), 0), 1)
	if on < 0.001 {
		return
	}
	th := f.Theme
	shade := look.TermBackground.Get(th)
	shade.A = uint8(255 * on * min(max(veilShade.Get(th), 0), 1))
	p.RRect(geom.Rect{Max: box.Point()}, 0, paint.Solid(shade))
	if on *= 1 - min(max(v.way.Value(), 0), 1); on < 0.001 {
		return
	}
	defer p.Layer(paint.LayerOpts{Bounds: geom.Rect{Max: box.Point()}, Opacity: on})()
	defer p.Push(paint.Translate(geom.Pt(0, 12*(1-on))))()
	k := kids.At(0)
	s := k.Size()
	pad := veilPad.Get(th)
	r := geom.Rc((box.W-s.W)/2, (box.H-s.H)/2, s.W, s.H).Inset(geom.Uniform(-pad))
	p.RRectStroke(r, veilRadius.Get(th), paint.Solid(widget.DialogFill.Get(th)), paint.Stroke{Width: 1, Color: widget.DialogBorder.Get(th)})
	k.Paint(p)
}

// iconOf is the picture a pane's tab has.
func iconOf(p guestconn.Pane) *icon.Icon {
	if ic, ok := look.KindIcons[p.Icon]; ok {
		return ic
	}
	return look.KindIcons["terminal"]
}
