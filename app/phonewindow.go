package app

import (
	"log"
	"slices"

	"github.com/marrasen/gunim/geom"

	"github.com/marrasen/kakel/serve"
)

// What a phone opens here goes in a window of its own, named after the phone: one window for each phone, which
// holds every terminal it opens. The window opens hidden, and stays hidden until somebody here shows it, whether or
// not a window of kakel shows: from the tray's menu, or by its name in Machines, as other hidden windows are. It never
// comes to the front, takes no keyboard, rings nothing and shows no notice: the Window Log says it opened. Shown, it is
// a window as any other, and what the phone opens later goes in it as a tab, with the keyboard left where it is.
//
// It lives while the phone sleeps, and ends as any window does: closed here, its terminals end with it. Under
// kakel -serve, where the holder keeps the shells, it comes back as kakel starts again, the same phone's, called the
// same (servetabs.go). A phone removed from the network opens nothing more, and its window stays as it is.

// phonePlace is where what phone opens goes: in its own window. It is the zero Placement for no phone. On the
// program's goroutine.
func (a *app) phonePlace(phone serve.Phone) Placement {
	if phone.ID == "" {
		return Placement{}
	}
	if a.phones == nil {
		a.phones = map[string]serve.Phone{}
	}
	if phone.Name != "" || a.phones[phone.ID].Name == "" {
		a.phones[phone.ID] = phone
	}
	// What fails to open, the phone says: nothing here rings or shows
	return Placement{phone: phone.ID, unsaid: true}
}

// phoneWin is the own window of the phone with ID phone, nil while it has none.
func (a *app) phoneWin(phone string) *ownWin {
	for _, w := range a.liveWins() {
		if w.phone.ID == phone {
			return w
		}
	}
	return nil
}

// addPhonePane adds pane p, opened for the phone with ID phone, in that phone's own window, which opens first, hidden,
// where there is none. The window in front and the keyboard stay as they are.
func (a *app) addPhonePane(p Pane, phone string) {
	if p.Kind == KindTerminal && !p.Command {
		p.ShellKind = a.shellKindOf(p)
	}
	a.st.Panes = append(a.st.Panes, p)
	a.stayEmpty = false
	w := a.phoneWin(phone)
	if w == nil {
		if a.toPhone == nil {
			a.toPhone = map[string]string{}
		}
		a.toPhone[p.ID] = phone
		log.Printf("opened %s", a.paneForLog(p))
		a.openPhoneWin(phone)
		return
	}
	a.putPhonePanes(w, []string{p.ID})
	log.Printf("opened %s", a.paneForLog(p))
}

// putPhonePanes puts ids in w, their phone's own window, each as a tab. The keyboard there stays where it is, unless
// nobody sees the window or it has none.
func (a *app) putPhonePanes(w *ownWin, ids []string) {
	for _, id := range ids {
		delete(a.toPhone, id)
		a.putIn(id, w.id)
		if w.hidden || a.focusIn(w) == "" {
			a.setFocusIn(w, id)
		}
	}
}

// openPhoneWin opens the own window of the phone with ID phone, hidden, and puts in it what waits for it. Where it
// can't open, what waits for it goes where a window opened from afar goes.
func (a *app) openPhoneWin(phone string) {
	if a.phoneOpening[phone] {
		return
	}
	if a.phoneOpening == nil {
		a.phoneOpening = map[string]bool{}
	}
	a.phoneOpening[phone] = true
	a.openWindowHow(nil, geom.Pt(40, 40), a.opts.WindowSize(), nil, true, func(w *ownWin) bool {
		delete(a.phoneOpening, phone)
		a.makePhoneWin(w, a.phones[phone])
		log.Printf("window %d opened hidden, for what the phone %s opens here", w.id, oneLine(w.called))
		a.rehome()
		// Its panes gone on the way, it has nothing to hold
		return len(a.panesIn(w)) > 0
	}, func() {
		delete(a.phoneOpening, phone)
		for id, to := range a.toPhone {
			if to == phone {
				delete(a.toPhone, id)
			}
		}
	})
}

// makePhoneWin makes w the own window of phone, called after it.
func (a *app) makePhoneWin(w *ownWin, phone serve.Phone) {
	w.phone = phone
	name := CleanWindowName(phone.Name)
	if name == "" {
		name = "Phone"
	}
	w.name = a.freeWindowName(w, name)
	a.nameWindows()
}

// rehomePhones puts the panes waiting for their phone's own window in it, and opens it where it is not open. byPhone
// is those panes, by their phone's ID.
func (a *app) rehomePhones(byPhone map[string][]string) {
	phones := make([]string, 0, len(byPhone))
	for phone := range byPhone {
		phones = append(phones, phone)
	}
	slices.Sort(phones)
	for _, phone := range phones {
		if w := a.phoneWin(phone); w != nil {
			a.putPhonePanes(w, byPhone[phone])
			continue
		}
		a.openPhoneWin(phone)
	}
}

// phoneOfPane is the ID of the phone whose own window pane id is in, or waits for, "" for none.
func (a *app) phoneOfPane(id string) string {
	if phone := a.toPhone[id]; phone != "" {
		return phone
	}
	if w := a.ownerOf(id); w != nil && !w.gone {
		return w.phone.ID
	}
	return ""
}
