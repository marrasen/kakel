package app

import (
	"log"
	"slices"
	"strconv"
	"strings"

	"github.com/marrasen/gunim/geom"
)

// A window another kakel opens here, through the network or with the user's key, stays off this computer's screen
// while no window of kakel shows here, as when kakel is only in the tray (#577): whoever sits here sees nothing of
// what is typed in it. A notice from the tray says which kakel opened it, and nothing of what is in it, and so does
// the Window Log. With a window of kakel open here, it opens there, as any other pane does.
//
// The hidden window is one of kakel's windows like any other, not shown: its panes are listed in the Machines pane,
// grouped under its name, and counted when kakel asks before it quits. The tray's menu shows it, and so does a click
// on its name in Machines, or on one of its panes in All Panes. It never stays hidden in a kakel with no tray to find
// it in: with the tray gone and no window shown, it shows. What it holds ends as it does in a window shown, when the
// kakel that opened it closes it there; a kakel that goes away leaves it open, to come back to.

// hidesFar reports whether this kakel keeps what another kakel opens off its screen while none of its windows shows
// there: not under kakel -serve, which has no screen.
func (a *app) hidesFar() bool { return !a.opts.serve.on }

// shownWins returns the windows not on their way out that show on this screen.
func (a *app) shownWins() []*ownWin {
	var out []*ownWin
	for _, w := range a.liveWins() {
		if !w.hidden {
			out = append(out, w)
		}
	}
	return out
}

// hiddenWins returns the windows not on their way out that do not show on this screen.
func (a *app) hiddenWins() []*ownWin {
	var out []*ownWin
	for _, w := range a.liveWins() {
		if w.hidden {
			out = append(out, w)
		}
	}
	return out
}

// hidesPane reports whether pane id, in no window now, goes into a hidden window: opened for another kakel while
// no window of kakel shows here.
func (a *app) hidesPane(id string) bool {
	return a.hidesFar() && a.openedFor[id] && len(a.shownWins()) == 0
}

// openerOf is what to call the kakel pane id was opened for, as its notice names it.
func (a *app) openerOf(id string) string {
	if d, ok := a.netDeviceOfKey(a.openedFrom[id]); ok {
		if name := a.newsName(d.ID); name != "" {
			return name
		}
	}
	return "Another kakel of yours"
}

// hideFar puts ids, panes opened for another kakel and in no window, into the hidden window, opened unseen first
// when there is none.
func (a *app) hideFar(ids []string) {
	hidden := a.hiddenWins()
	if len(hidden) == 0 {
		if a.hiding {
			return
		}
		a.hiding = true
		a.openWindowHow(nil, geom.Pt(40, 40), a.opts.WindowSize(), nil, true, func(w *ownWin) bool {
			a.hiding = false
			a.rehome()
			// Its panes gone on the way, it has nothing to hold
			return len(a.panesIn(w)) > 0
		}, func() { a.hiding = false })
		return
	}
	w := hidden[0]
	for _, id := range ids {
		a.layout.Remove(id)
		a.putIn(id, w.id)
	}
	if a.ownerOf(a.focusIn(w)) != w {
		a.setFocusIn(w, ids[0])
	}
	for _, id := range ids {
		a.sayHidden(w, a.openerOf(id))
	}
}

// sayHidden says, once for each kakel, that kakel name opened a window here that does not show: in a notice from the
// tray, and in the Window Log. It names nothing in it.
func (a *app) sayHidden(w *ownWin, name string) {
	if slices.Contains(w.hiddenFor, name) {
		return
	}
	w.hiddenFor = append(w.hiddenFor, name)
	a.toast(name+" opened a window here", "It doesn't show on this screen. kakel's icon in the tray shows it.")
}

// hiddenName is what the Machines pane and the tray call hidden window w.
func hiddenName(w *ownWin) string {
	if len(w.hiddenFor) == 0 {
		return "Hidden window"
	}
	return "Hidden window from " + strings.Join(w.hiddenFor, ", ")
}

// unhide shows hidden window w on this screen, fading in, from then on a window as any other.
func (a *app) unhide(w *ownWin) {
	if w == nil || !w.hidden || w.gone {
		return
	}
	w.hidden = false
	if err := w.c.Show(); err != nil {
		// Where it can't be hidden, it never was: it shows anyway
		log.Printf("window %d, opened for another kakel, shows here: %v", w.id, err)
	} else {
		log.Printf("window %d, opened for another kakel, shows here", w.id)
	}
}

// raise brings w to the front on this screen, shown first if it was hidden, with the keyboard.
func (a *app) raise(w *ownWin) {
	a.unhide(w)
	w.c.ToFront()
}

// showHidden shows hidden window w, asked for here, and puts it in front.
func (a *app) showHidden(w *ownWin) {
	if w == nil || w.gone {
		return
	}
	a.front(w)
	a.raise(w)
}

// hiddenAlone shows the hidden windows of a kakel that has no tray to find them in and no window shown, so a program
// never runs on in one nobody can get at.
func (a *app) hiddenAlone() {
	if a.gone || a.inTray() || a.opening > 0 || len(a.shownWins()) > 0 {
		return
	}
	hidden := a.hiddenWins()
	for _, w := range hidden {
		a.unhide(w)
	}
	if len(hidden) > 0 {
		a.front(hidden[0])
		hidden[0].c.ToFront()
	}
}

// hiddenSig is what the tray's menu shows of the hidden windows, to make it again when that changes.
func (a *app) hiddenSig() string {
	var sig strings.Builder
	for _, w := range a.hiddenWins() {
		sig.WriteString(strconv.Itoa(w.id) + "\x00" + hiddenName(w) + "\x00")
	}
	return sig.String()
}
