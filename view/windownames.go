package view

import (
	"slices"
	"strconv"
	"strings"

	"github.com/marrasen/gunim"
	"github.com/marrasen/gunim/geom"
	"github.com/marrasen/gunim/icon"
	"github.com/marrasen/gunim/input"
	"github.com/marrasen/gunim/widget"

	"github.com/marrasen/kakel/app"
	"github.com/marrasen/kakel/look"
	"github.com/marrasen/kakel/machines"
)

// What windows are called, and calling them something else: kakel's own, and those of the user's other kakels.

// windowLabel is what window id here is called in a list of them, "This window" for the one at here where nobody
// named it.
func windowLabel(names map[int]app.WindowName, id, here int) string {
	n := names[id]
	switch {
	case id == here && !n.Own:
		return "This window"
	case n.Name == "":
		return "Window " + strconv.Itoa(id)
	}
	return n.Name
}

// serverWindow is window window of the kakel m, as it last said.
func (w *Window) serverWindow(m machines.ID, window int) (app.ServerWindow, bool) {
	for _, rw := range w.remoteWindows {
		if rw.Name != m {
			continue
		}
		for _, sw := range rw.Windows {
			if sw.Window == window {
				return sw, true
			}
		}
	}
	return app.ServerWindow{}, false
}

// renameWindowDialog asks for another name for a window called name now, named by somebody or not, where those in
// taken are the names of the others beside it. where is the kakel that has it, "" for this one.
func (w *Window) renameWindowDialog(name string, named bool, taken []string, where string, rename func(name string) gunim.Intent, u *gunim.UI) {
	field := widget.NewTextField()
	if named {
		field.SetText(name, nil)
		field.Select(0, len([]rune(name)))
		field.Placeholder = "Window"
	} else {
		field.Placeholder = name
	}
	d := widget.NewDialog("Rename Window")
	if where != "" {
		d.Title = "Rename Window on " + where
	}
	d.Body = widget.NewForm().Add("Name", field)
	d.SetButtons("Rename", "Cancel")
	d.Check = func() string {
		typed := app.CleanWindowName(field.Text())
		if typed != "" && slices.ContainsFunc(taken, func(t string) bool { return strings.EqualFold(t, typed) }) {
			return "Name already used"
		}
		return ""
	}
	d.OnAccept = func(*gunim.UI) gunim.Intent { return rename(app.CleanWindowName(field.Text())) }
	d.OnDismiss = widget.Sends(app.DialogClosed{})
	w.openDialog(d, u)
}

// renameServerWindow asks for another name for window window of the kakel m.
func (w *Window) renameServerWindow(m machines.ID, window int, u *gunim.UI) {
	sw, ok := w.serverWindow(m, window)
	if !ok {
		w.failed("Couldn't rename the window", w.nameOf(m)+" is not connected, or has no such window now.", u)
		return
	}
	if !sw.Renames {
		w.failed("Couldn't rename the window", "kakel on "+w.nameOf(m)+" is too old to rename it, or it shows a window of another kakel.", u)
		return
	}
	var taken []string
	for _, rw := range w.remoteWindows {
		for _, o := range rw.Windows {
			if rw.Name == m && o.Window != window {
				taken = append(taken, o.Title)
			}
		}
	}
	w.renameWindowDialog(sw.Title, sw.Named, taken, w.nameOf(m), func(name string) gunim.Intent {
		return app.RenameServerWindow{Machine: m, Window: window, Name: name}
	}, u)
}

// renameOwnWindow asks for another name for window id here, or, where it shows a window of another kakel of the user's
// own, for that one.
func (w *Window) renameOwnWindow(id int, u *gunim.UI) {
	if n := w.windowNames[id]; n.Mirror {
		w.renameServerWindow(n.Machine, n.Window, u)
		return
	}
	var taken []string
	for o, n := range w.windowNames {
		if o != id && n.Name != "" {
			taken = append(taken, n.Name)
		}
	}
	n := w.windowNames[id]
	w.renameWindowDialog(n.Name, n.Own, taken, "", func(name string) gunim.Intent {
		return app.RenameWindow{Window: id, Name: name}
	}, u)
}

// openGroupMenu opens the menu of the window row r heads, at at.
func (w *Window) openGroupMenu(r *sideRow, at geom.Point, u *gunim.UI) {
	if r.rename == nil {
		return
	}
	lines := []widget.MenuItem{{Label: "Open Window", Icon: icon.AppWindow}, {Label: "Rename Window…", Icon: icon.Pencil, Hint: "F2"}}
	r.menuAt = &at
	w.showRowMenu(r, lines, []func(*gunim.UI){r.activate, func(u *gunim.UI) { r.rename(w, u) }}, u)
}

// groupKey is a window's row's answer to a key: those of its menu while that is open, F2 to rename the window, and the
// menu key.
func (r *sideRow) groupKey(e input.KeyPress, u *gunim.UI) bool {
	switch {
	case r.menu != nil && (e.Key == input.KeyEscape || e.Key == input.KeyTab):
		r.closeMenu(u)
	case r.menu != nil:
		return r.menu.Key(e, u)
	case r.rename == nil:
		return false
	case e.Key == input.KeyF2 && e.Mods == 0:
		r.rename(r.w, u)
	case e.Key == input.KeyMenu, e.Key == input.KeyF10 && e.Mods == input.ModShift:
		r.w.openGroupMenu(r, geom.Pt(look.SidebarPad.Get(u.Theme())+r.marks.indent, look.SidebarRow.Get(u.Theme())), u)
	default:
		return false
	}
	return true
}
