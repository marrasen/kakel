package app

import (
	"log"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/marrasen/kakel/machines"

	"github.com/marrasen/kakel/notify"
	"github.com/marrasen/kakel/vt"
)

// What a program in a pane says about itself: how far along it is, from
// OSC 9;4, and a message, from OSC 9. Both go on the pane's sidebar row.
// A new message also goes to the window log, and to a pop-up outside the
// window where the system has one, at most one every toastGap.

// toastGap is the least time between two pop-ups, so a program that
// says something on every line does not bury the screen.
const toastGap = 2 * time.Second

// toaster shows pop-ups outside the window: on Windows, in its
// notification area, and elsewhere nowhere. It is made
// at the first pop-up, since on Windows it puts an icon there.
var toaster = sync.OnceValue(func() notify.Toaster { return notify.New(ProgramName) })

// toasted says whether toaster was made, for closing it.
var toasted atomic.Bool

// openedForNote is what the row of a pane opened for another window says.
const openedForNote = "opened from another kakel"

// notePanes puts on each terminal's row what its program says, and who
// else is watching it, and passes a new message on.
func (a *app) notePanes() {
	for i := range a.st.Panes {
		p := &a.st.Panes[i]
		t := a.terminal(p.ID)
		if t == nil {
			continue
		}
		p.Asking = t.SecretAsked()
		var say []string
		switch {
		case a.phoneOfPane(p.ID) != "":
			// A phone's, by the phone's name
			say = append(say, "opened from "+a.openerOf(p.ID))
		case a.openedFor[p.ID]:
			// Said for as long as the pane is open, whatever its
			// program calls it.
			say = append(say, openedForNote)
		}
		if note := progressNote(t.Progress()); note != "" {
			say = append(say, note)
		}
		text, num := t.Notice()
		if num != 0 && a.noticed[p.ID] != num {
			a.noticed[p.ID] = num
			// What a program in a window not shown here says isn't put on this screen
			if w := a.ownerOf(p.ID); text != "" && (w == nil || !w.hidden) && a.toPhone[p.ID] == "" {
				from := "This computer"
				switch {
				case p.On != "":
					// Beyond a window: the machine it runs on there.
					from = a.machines.Name(machines.FarID(p.Machine, p.On))
				case p.Machine != machines.Local:
					from = a.machines.Name(p.Machine)
				}
				from += ": " + p.Title
				a.toast(from, text)
			}
		}
		if text != "" {
			say = append(say, text)
		}
		if n := t.Watched(); n > 0 {
			watched := "watched by " + strconv.Itoa(n)
			if size := t.Size(); t.Held() && size != t.ScreenRoom() {
				// Somebody watching set the size, and the screen is drawn
				// in whatever room there is: the size explains it.
				watched = "at " + strconv.Itoa(size.Cols) + "x" + strconv.Itoa(size.Rows) + ", " + watched
			}
			say = append(say, watched)
		}
		p.Note = strings.Join(say, ", ")
	}
}

// progressNote says how far along a program is, as its row puts it.
func progressNote(p vt.Progress) string {
	switch p.State {
	case vt.Working:
		return strconv.Itoa(p.Percent) + "%"
	case vt.Indeterminate:
		return "working"
	case vt.ProgressFailed:
		if p.Percent == 0 {
			return "failed"
		}
		return "failed at " + strconv.Itoa(p.Percent) + "%"
	case vt.ProgressWarning:
		if p.Percent == 0 {
			return "warning"
		}
		return strconv.Itoa(p.Percent) + "%, warning"
	}
	return ""
}

// toast pops a message up outside the window, unless one went up less
// than toastGap ago, and writes it in the Window Log either way.
func (a *app) toast(title, body string) {
	if body != "" {
		log.Printf("%s: %s", title, body)
	} else {
		log.Print(title)
	}
	a.popUp(title, body)
}

// popUp is toast without the log, for a message the log has already. It reports false where it showed nothing, as
// less than toastGap after the last.
func (a *app) popUp(title, body string) bool {
	now := time.Now()
	if now.Sub(a.lastToast) < toastGap {
		return false
	}
	a.lastToast = now
	// From kakel's own icon in the tray, where it has one: a pop-up of
	// its own adds a second icon there, with nothing behind it.
	if a.inTray() && a.traySet.Notify != nil {
		if err := a.traySet.Notify(title, body); err == nil {
			return true
		}
	}
	toasted.Store(true)
	if err := toaster().Show(title, body); err != nil {
		log.Printf("showing a pop-up: %v", err)
	}
	return true
}

// closeToaster takes away what the pop-ups hold, such as the icon in
// Windows' notification area, once the window has closed.
func closeToaster() {
	if toasted.Load() {
		_ = toaster().Close()
	}
}

// tell says something worth knowing while the window is out of sight:
// a notice in the window, a line in the log, and a pop-up outside it.
func (a *app) tell(title, body string) {
	a.popUp(title, body)
	a.notify(title, body, "")
}
