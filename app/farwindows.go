package app

import (
	"log"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/marrasen/gunim/geom"
	"golang.org/x/crypto/ssh"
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

// openerKey is who pane id was opened for, as hiddenFor keeps it: the key the other kakel signed in with, "" for
// none known.
func (a *app) openerKey(id string) string {
	if k := a.openedFrom[id]; k != nil {
		return string(k.Marshal())
	}
	return ""
}

// openerOf is what to call the kakel pane id was opened for, as its notice names it: for a phone's own window, what the
// window is called, after the phone.
func (a *app) openerOf(id string) string {
	if phone := a.phoneOfPane(id); phone != "" {
		if w := a.phoneWin(phone); w != nil && w.called != "" {
			return w.called
		}
		if name := a.phones[phone].Name; name != "" {
			return name
		}
		return "Your phone"
	}
	return a.openerName(a.openerKey(id))
}

// openerName is what to call the kakel that signed in with key: by its name in the network now, so a kakel renamed
// is called its new name, or else the name its connection gave, kept from when it opened something here.
func (a *app) openerName(key string) string {
	if key != "" {
		if pk, err := ssh.ParsePublicKey([]byte(key)); err == nil {
			if d, ok := a.netDeviceOfKey(pk); ok {
				if name := a.newsName(d.ID); name != "" {
					return name
				}
			}
		}
		if name := a.openedNames[key]; name != "" {
			return name
		}
	}
	return "Another kakel of yours"
}

// keepOpenerName keeps the name the connection of the kakel that signed in with from gives it, for openerName once
// it has gone. On the program's goroutine.
func (a *app) keepOpenerName(from ssh.PublicKey) {
	if from == nil {
		return
	}
	key := string(from.Marshal())
	for _, c := range a.serving.clients {
		if k := c.Key(); k != nil && string(k.Marshal()) == key && c.Name != "" {
			if a.openedNames == nil {
				a.openedNames = map[string]string{}
			}
			a.openedNames[key] = c.Name
		}
	}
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
		a.sayHidden(w, a.openerKey(id))
	}
}

// sayHidden says, once for each kakel, that the kakel that signed in with key opened a window here that does not
// show: in a notice from the tray, and in the Window Log. It names nothing in it. A notice the tray can't show yet,
// as one just shown, is shown once it can.
func (a *app) sayHidden(w *ownWin, key string) {
	if !slices.Contains(w.hiddenFor, key) {
		w.hiddenFor = append(w.hiddenFor, key)
	}
	if slices.Contains(w.said, key) || w.gone || !w.hidden {
		return
	}
	title, body := a.openerName(key)+" opened a window here", "It doesn't show on this screen. kakel's icon in the tray shows it."
	if !a.inTray() {
		// No icon to show it by: it shows by itself, once the tray has had its time to come back (hiddenAlone)
		body = "It shows on this screen in a moment, as kakel has no icon in the tray here."
	}
	if !w.logged[key] {
		if w.logged == nil {
			w.logged = map[string]bool{}
		}
		w.logged[key] = true
		log.Printf("%s: %s", title, body)
	}
	if !a.popUp(title, body) {
		time.AfterFunc(toastGap, func() {
			select {
			case a.events <- func() { a.sayHidden(w, key) }:
			case <-a.ctx.Done():
			}
		})
		return
	}
	w.said = append(w.said, key)
}

// hiddenName is what the Machines pane and the tray call hidden window w: after the kakels it was opened for, as
// they are called now, and numbered when there are more.
func (a *app) hiddenName(w *ownWin) string {
	if w.phone.ID != "" {
		// A phone's own window, by the phone's name, as it is called shown
		return w.called
	}
	var names []string
	for _, key := range w.hiddenFor {
		if name := a.openerName(key); !slices.Contains(names, name) {
			names = append(names, name)
		}
	}
	called := "Hidden window"
	if hidden := a.hiddenWins(); len(hidden) > 1 {
		called += " " + strconv.Itoa(slices.Index(hidden, w)+1)
	}
	if len(names) == 0 {
		return called
	}
	return called + " from " + strings.Join(names, ", ")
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
	a.raise(w)
	a.front(w)
}

// hiddenAlone shows the hidden windows of a kakel that has had no tray to find them in for trayGrace, and no window
// shown, so a program never runs on in one nobody can get at. A tray gone for a moment, as while the panel starts
// again, shows nothing.
func (a *app) hiddenAlone() {
	// A phone's own window stays hidden: the phone reaches what runs in it
	hidden := slices.DeleteFunc(a.hiddenWins(), func(w *ownWin) bool { return w.phone.ID != "" })
	if a.gone || a.inTray() || a.opening > 0 || len(a.shownWins()) > 0 || len(hidden) == 0 {
		a.noTraySince = time.Time{}
		return
	}
	now := time.Now()
	if a.noTraySince.IsZero() {
		a.noTraySince = now
		time.AfterFunc(trayGrace, func() {
			// Looked at again then: any event settles
			select {
			case a.events <- func() {}:
			case <-a.ctx.Done():
			}
		})
		log.Printf("the tray has gone with a window opened from afar hidden: it shows in %v unless the tray comes back", trayGrace)
		return
	}
	if now.Sub(a.noTraySince) < trayGrace {
		return
	}
	a.noTraySince = time.Time{}
	for _, w := range hidden {
		a.unhide(w)
	}
	a.front(hidden[0])
	hidden[0].c.ToFront()
}

// trayGrace is how long a tray that went is waited for to come back before a hidden window shows.
var trayGrace = 20 * time.Second

// hiddenSig is what the tray's menu shows of the hidden windows, to make it again when that changes.
func (a *app) hiddenSig() string {
	var sig strings.Builder
	for _, w := range a.hiddenWins() {
		sig.WriteString(strconv.Itoa(w.id) + "\x00" + a.hiddenName(w) + "\x00")
	}
	return sig.String()
}

// paneHidden reports whether pane id is in a window that doesn't show here.
func (a *app) paneHidden(id string) bool {
	if a.toPhone[id] != "" {
		// On its way to its phone's own window, hidden
		return true
	}
	w := a.ownerOf(id)
	return w != nil && !w.gone && w.hidden
}

// hiddenPane is p as the windows shown here list it: in its window, with nothing of what is in it, opened for
// opener.
func hiddenPane(p Pane, opener string) Pane {
	return Pane{ID: p.ID, Kind: p.Kind, Window: p.Window, Title: "Hidden pane", Note: "opened from " + opener}
}
