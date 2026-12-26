package app

import (
	"errors"
	"fmt"
	"log"
	"strconv"
	"strings"

	"github.com/marrasen/kakel/machines"
	"github.com/marrasen/kakel/serve"
)

// What kakel's windows are called: the name the user gave one, or its layout's, or "Window" and a number. No two
// windows are called the same, so a kakel of the user's own finds a window here by its name, which holds where a
// number does not: windows are numbered afresh as kakel starts.

// RenameWindow calls window Window here Name, or what it is called by itself for "". A window showing a window of a
// kakel of the user's own has that window renamed there.
type RenameWindow struct {
	Window int
	Name   string
}

// RenameServerWindow calls window Window of the kakel Machine Name there, or what it is called by itself for "".
type RenameServerWindow struct {
	Machine machines.ID
	Window  int
	Name    string
}

// WindowName is what one of kakel's windows is called.
type WindowName struct {
	// Name is that kakel's and the window's there, as "home: Build", for a window showing a window of a kakel of the
	// user's own.
	Name string
	// Own says the user or a layout named it, and it is not just "Window" and a number.
	Own bool
	// Mirror says it shows a window of a kakel of the user's own: window Window of Machine.
	Mirror  bool
	Machine machines.ID
	Window  int
}

// mostWindowName is how many letters a window's name has at most.
const mostWindowName = 60

// CleanWindowName is name fit for a window: one line, and none too long.
func CleanWindowName(name string) string {
	name = strings.Join(strings.Fields(serve.Plain(name)), " ")
	if r := []rune(name); len(r) > mostWindowName {
		name = strings.TrimSpace(string(r[:mostWindowName]))
	}
	return name
}

// nameWindows sees that each window is called something, and no two the same. A window keeps what it is called until
// the user or its layout calls it something else.
func (a *app) nameWindows() {
	for _, w := range a.wins {
		if w.gone || w.mirror != nil {
			continue
		}
		base := CleanWindowName(a.layoutName(w.fromLayout))
		switch {
		case w.name != "":
			w.called, w.calledAs = w.name, base
		case w.called != "" && w.calledAs == base:
		case base != "":
			w.called, w.calledAs = a.freeWindowName(w, base), base
		default:
			w.called, w.calledAs = a.freeWindowName(w, ""), ""
		}
	}
}

// freeWindowName is what to call w after base, its layout's name or "" for none, that no other window is called.
func (a *app) freeWindowName(w *ownWin, base string) string {
	name := base
	n := 1
	numbered := func() string {
		no := " " + strconv.Itoa(n)
		r := []rune(base)
		return strings.TrimSpace(string(r[:min(len(r), mostWindowName-len(no))])) + no
	}
	if base == "" {
		base, n = "Window", w.id
		name = numbered()
		if a.windowCalled(w, name) {
			// Its own number is taken, by a window brought back: the first free.
			n = 0
		}
	}
	for a.windowCalled(w, name) {
		n++
		name = numbered()
	}
	return name
}

// numberedName reports whether name is "Window" and a number, as a window nobody named is called.
func numberedName(name string) bool {
	n, ok := strings.CutPrefix(name, "Window ")
	_, err := strconv.Atoi(n)
	return ok && err == nil
}

// windowCalled reports whether a window here other than w is called name, or one still to be brought back is.
func (a *app) windowCalled(w *ownWin, name string) bool {
	for _, o := range a.wins {
		if o != w && !o.gone && o.mirror == nil && strings.EqualFold(o.called, name) {
			return true
		}
	}
	for _, p := range a.tabs.pending {
		if strings.EqualFold(p.Called, name) {
			return true
		}
	}
	return false
}

// renameWindow calls window win name, or what it is called by itself for "".
func (a *app) renameWindow(win int, name string) error {
	w := a.winByID(win)
	if w == nil || w.gone {
		return errors.New("that window has closed")
	}
	if w.mirror != nil {
		return errors.New("that window shows a window of another kakel, which has its name")
	}
	if a.keptWaitIn(w) != nil {
		return errors.New("that window waits to show a window of another kakel, which has its name")
	}
	name = CleanWindowName(name)
	if name != "" && a.windowCalled(w, name) {
		return fmt.Errorf("another window is called %s", name)
	}
	w.name = name
	if name == "" {
		w.called, w.calledAs = "", ""
	}
	a.nameWindows()
	log.Printf("window %d is called %q", w.id, w.called)
	return nil
}

// renameWindowFor renames a window here, for a kakel that reaches the whole of this one.
func (a *app) renameWindowFor(window int, name string) error {
	_, err := onApp(a, func() (struct{}, error) { return struct{}{}, a.renameWindow(window, name) })
	return err
}

// renameOwnWindow carries out RenameWindow.
func (a *app) renameOwnWindow(in RenameWindow) error {
	if w := a.winByID(in.Window); w != nil && w.mirror != nil {
		if err := a.mirrorFound(w.mirror); err != nil {
			return err
		}
		return a.renameServerWindow(RenameServerWindow{Machine: w.mirror.machine, Window: w.mirror.window, Name: in.Name})
	}
	return a.renameWindow(in.Window, in.Name)
}

// renameServerWindow asks the kakel in.Machine to rename its window in.Window.
func (a *app) renameServerWindow(in RenameServerWindow) error {
	called := a.machines.Name(in.Machine)
	w := a.machines.Get(in.Machine).Window
	switch {
	case w == nil:
		return fmt.Errorf("kakel is not connected to %s", called)
	case !w.Serve.Heard():
		return fmt.Errorf("%s hasn't said what windows it has yet", called)
	case !a.ownWindow(in.Machine, w):
		return fmt.Errorf("%s is not a kakel of your own: only its own key renames its windows", called)
	}
	l, ok := layoutOf(w, in.Window)
	name := CleanWindowName(in.Name)
	switch {
	case !ok:
		return fmt.Errorf("%s has no such window now", called)
	case l.Mirror:
		return fmt.Errorf("it shows a window of another kakel, which has its name")
	case l.Name == "":
		return fmt.Errorf("kakel on %s is too old to rename its windows. Update it there", called)
	}
	for _, o := range w.Serve.Layout() {
		if o.Window != in.Window && name != "" && strings.EqualFold(o.Name, name) {
			return fmt.Errorf("another window on %s is called %s", called, o.Name)
		}
	}
	go func() {
		err := w.Serve.RenameWindow(in.Window, name)
		if err == nil {
			return
		}
		select {
		case a.events <- func() {
			why := err.Error()
			if errors.Is(err, serve.ErrNotRenamed) {
				why = called + " did not rename it. It may have closed there, or another window just took that name."
			}
			a.failed("Couldn't rename the window", why)
		}:
		case <-a.ctx.Done():
		}
	}()
	return nil
}

// windowNames is what each of kakel's windows is called, by its number.
func (a *app) windowNames() map[int]WindowName {
	out := map[int]WindowName{}
	for _, w := range a.liveWins() {
		if w.mirror != nil {
			name := a.machines.Name(w.mirror.machine)
			if w.mirror.name != "" {
				name += ": " + w.mirror.name
			}
			window := w.mirror.window
			if a.mirrorFound(w.mirror) != nil {
				// Its number is of no window of it now
				window = -1
			}
			out[w.id] = WindowName{Name: name, Own: true, Mirror: true, Machine: w.mirror.machine, Window: window}
			continue
		}
		if w.hidden {
			out[w.id] = WindowName{Name: a.hiddenName(w), Own: true}
			continue
		}
		if k := a.keptWaitIn(w); k != nil {
			out[w.id] = WindowName{Name: a.machines.Name(k.machine) + ": " + k.name, Own: true}
			continue
		}
		out[w.id] = WindowName{Name: w.called, Own: w.name != "" || w.calledAs != ""}
	}
	return out
}
