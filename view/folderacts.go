package view

import (
	"slices"
	"strings"
	"time"

	"github.com/marrasen/gunim"
	"github.com/marrasen/gunim/geom"
	"github.com/marrasen/gunim/icon"
	"github.com/marrasen/gunim/widget"

	"github.com/marrasen/kakel/app"
	"github.com/marrasen/kakel/machines"
	"github.com/marrasen/kakel/settings"
)

// What is done to the Machines pane's folders, from their menus, their keys and the cards'.

// folderUndo is a folder removed, kept to offer Undo once it is gone, until asked when it stops being worth
// waiting for.
type folderUndo struct {
	put   app.RestoreMachineFolder
	asked time.Time
}

// shutFolder shuts the folder id, or opens it when shut is false.
func (w *Window) shutFolder(id string, shut bool, u *gunim.UI) {
	u.Send(w, app.ShutMachineFolder{ID: id, Shut: shut})
}

// siblings are the folders in the folder parent, in order.
func (w *Window) siblings(parent string) []settings.MachineFolder {
	var out []settings.MachineFolder
	for _, d := range w.folders.Folders {
		if d.Parent == parent {
			out = append(out, d)
		}
	}
	return out
}

// stepFolder moves the folder id by step places among the folders beside it.
func (w *Window) stepFolder(id string, step int, u *gunim.UI) {
	d, ok := w.folders.Folder(id)
	if !ok {
		return
	}
	sib := w.siblings(d.Parent)
	i := slices.IndexFunc(sib, func(o settings.MachineFolder) bool { return o.ID == id })
	to := i + step
	if to < 0 || to >= len(sib) {
		return
	}
	// Before the folder that will follow it.
	before := ""
	if step < 0 {
		before = sib[to].ID
	} else if to+1 < len(sib) {
		before = sib[to+1].ID
	}
	w.moveFolder(app.MoveMachineFolder{ID: id, Parent: d.Parent, Before: before}, u)
}

// moveFolder asks for mv, and makes it here at once, for the next key pressed to move the folder on from there.
func (w *Window) moveFolder(mv app.MoveMachineFolder, u *gunim.UI) {
	f := w.folders.Clone()
	if mv.Apply(&f) == nil {
		w.folders = f
	}
	u.Send(w, mv)
}

// outOfFolder moves the folder id out of the folder it is in, to just after it.
func (w *Window) outOfFolder(id string, u *gunim.UI) {
	d, ok := w.folders.Folder(id)
	if !ok || d.Parent == "" {
		return
	}
	p, _ := w.folders.Folder(d.Parent)
	sib := w.siblings(p.Parent)
	before := ""
	if i := slices.IndexFunc(sib, func(o settings.MachineFolder) bool { return o.ID == p.ID }); i >= 0 && i+1 < len(sib) {
		before = sib[i+1].ID
	}
	w.moveFolder(app.MoveMachineFolder{ID: id, Parent: p.Parent, Before: before}, u)
}

// folderNameField is a field holding name, and a check that it names no other folder than id in parent.
func (w *Window) folderNameField(id, parent, name string) (*widget.TextField, func() string) {
	field := widget.NewTextField()
	field.SetText(name, nil)
	return field, func() string { return w.folderNameProblem(id, parent, field.Text()) }
}

// folderNameProblem says what is wrong with name for the folder id in parent, "" for nothing: it is empty, or another
// folder there has it.
func (w *Window) folderNameProblem(id, parent, name string) string {
	typed := strings.TrimSpace(name)
	if typed == "" {
		return "Enter a name"
	}
	for _, d := range w.siblings(parent) {
		if d.ID != id && strings.EqualFold(d.Name, typed) {
			return "Name already used"
		}
	}
	return ""
}

// newFolderDialog asks for the name of a new folder in the folder parent, "" for the top, and makes it with ms in
// it.
func (w *Window) newFolderDialog(parent string, ms []machines.ID, u *gunim.UI) {
	id := app.NewMachineFolderID()
	name, check := w.folderNameField(id, parent, "")
	d := widget.NewDialog("New Folder")
	if parent != "" {
		d.Title = "New Folder in " + folderPath(w.folders, parent)
	}
	d.Body = widget.NewForm().Add("Name", name)
	d.SetButtons("Create", "Cancel")
	d.Check = check
	d.OnAccept = func(*gunim.UI) gunim.Intent {
		return app.NewMachineFolder{ID: id, Name: strings.TrimSpace(name.Text()), Parent: parent, Machines: ms}
	}
	d.OnDismiss = widget.Sends(app.DialogClosed{})
	w.openDialog(d, u)
}

// renameFolderDialog asks for another name for the folder id.
func (w *Window) renameFolderDialog(id string, u *gunim.UI) {
	f, ok := w.folders.Folder(id)
	if !ok {
		return
	}
	name, check := w.folderNameField(id, f.Parent, f.Name)
	d := widget.NewDialog("Rename Folder")
	d.Body = widget.NewForm().Add("Name", name)
	d.SetButtons("Save", "Cancel")
	d.Check = check
	d.OnAccept = func(*gunim.UI) gunim.Intent {
		return app.RenameMachineFolder{ID: id, Name: strings.TrimSpace(name.Text())}
	}
	d.OnDismiss = widget.Sends(app.DialogClosed{})
	w.openDialog(d, u)
}

// removeFolder removes the folder id, and once it is gone offers to put it back.
func (w *Window) removeFolder(id string, u *gunim.UI) {
	d, ok := w.folders.Folder(id)
	if !ok {
		return
	}
	put := app.RestoreMachineFolder{Folder: d, Shut: slices.Contains(w.folders.Shut, id)}
	after := false
	for _, o := range w.folders.Folders {
		switch {
		case o.ID == id:
			after = true
		case o.Parent == id:
			put.Folders = append(put.Folders, o.ID)
		case after && o.Parent == d.Parent && put.Before == "":
			put.Before = o.ID
		}
	}
	for server, in := range w.folders.In {
		if in == id {
			put.Machines = append(put.Machines, machines.ID(server))
		}
	}
	if put.Before == "" && len(put.Folders) > 0 {
		// The folders in it take its place: it goes back before the first.
		put.Before = put.Folders[0]
	}
	if w.folderUndos == nil {
		w.folderUndos = map[string]folderUndo{}
	}
	w.folderUndos[id] = folderUndo{put: put, asked: time.Now()}
	u.Send(w, app.RemoveMachineFolder{ID: id})
}

// offerFolderUndos offers Undo for each folder removed that is gone now, and forgets those asked for long enough
// ago that the removal failed.
func (w *Window) offerFolderUndos(u *gunim.UI) {
	for id, undo := range w.folderUndos {
		if _, still := w.folders.Folder(id); still {
			if time.Since(undo.asked) > 5*time.Second {
				delete(w.folderUndos, id)
			}
			continue
		}
		delete(w.folderUndos, id)
		put := undo.put
		w.toast(widget.Toast{
			Title: "Removed " + put.Folder.Name, Body: "What was in it moved up a level.", Action: "Undo",
			OnClick: func(*gunim.UI) gunim.Intent { return put },
		}, u)
	}
}

// folderLines are the folders as a menu lists them, each by its path, with "Not in a Folder" first: every folder
// but skip and those inside it, the one cur checked.
func (w *Window) folderLines(cur, skip string) ([]widget.MenuItem, []string) {
	lines := []widget.MenuItem{{Label: "Not in a Folder", Icon: icon.FolderX, Checked: cur == ""}}
	ids := []string{""}
	for _, d := range w.folders.Folders {
		if skip != "" && w.folders.Within(d.ID, skip) {
			continue
		}
		lines = append(lines, widget.MenuItem{Label: folderPath(w.folders, d.ID), Icon: icon.Folder, Checked: d.ID == cur})
		ids = append(ids, d.ID)
	}
	return lines, ids
}

// openMachineMoveMenu opens the menu of folders the machine on r's card can go in.
func (w *Window) openMachineMoveMenu(r *sideRow, u *gunim.UI) {
	m := r.machine
	if !w.isSaved(m) {
		w.toast(widget.Toast{Title: "Save the server first"}, u)
		return
	}
	lines, ids := w.folderLines(w.folders.In[string(m)], "")
	acts := make([]func(*gunim.UI), 0, len(ids)+1)
	for _, id := range ids {
		acts = append(acts, func(u *gunim.UI) { u.Send(w, app.FileMachines{Machines: []machines.ID{m}, Folder: id}) })
	}
	lines = append(lines, widget.MenuItem{Label: "New Folder…", Icon: icon.FolderPlus, Break: true})
	acts = append(acts, func(u *gunim.UI) { w.newFolderDialog("", []machines.ID{m}, u) })
	w.showRowMenu(r, lines, acts, u)
}

// cardShownSmall reports whether m's card stands small now.
func (w *Window) cardShownSmall(m machines.ID) bool {
	c := w.cards.cards[m]
	return c != nil && c.info.small
}

// toggleCardSize draws m's card small if it is full now, and full if it is small.
func (w *Window) toggleCardSize(m machines.ID, u *gunim.UI) {
	if !w.isSaved(m) {
		return
	}
	size := settings.SizeSmall
	if w.cardShownSmall(m) {
		size = settings.SizeFull
	} else if w.cards.busy[m] {
		// A card with something open on it stays full size.
		return
	}
	u.Send(w, app.SetMachineSize{Machine: m, Size: size})
}

// addFolderItems adds to a saved server's menu what files it and sizes its card.
func (w *Window) addFolderItems(m machines.ID, r *sideRow, add func(*icon.Icon, string, func(*gunim.UI))) {
	if !w.isSaved(m) {
		return
	}
	add(nil, "Folder", nil)
	where := "Move to Folder…"
	if _, ok := w.folders.Folder(w.folders.In[string(m)]); ok {
		where = "Move to Another Folder…"
	}
	add(icon.FolderInput, where, func(u *gunim.UI) { w.openMachineMoveMenu(r, u) })
	if w.cardShownSmall(m) {
		add(icon.Maximize2, "Show Full Size", func(u *gunim.UI) { w.toggleCardSize(m, u) })
	} else if !w.cards.busy[m] {
		add(icon.Minimize2, "Show Small", func(u *gunim.UI) { w.toggleCardSize(m, u) })
	}
	if w.folders.Size[string(m)] != "" {
		add(icon.RotateCcw, "Size Automatically", func(u *gunim.UI) {
			u.Send(w, app.SetMachineSize{Machine: m})
		})
	}
}

// folderActs are what a folder's menu does in a way of the place it is opened from.
type folderActs struct{ inside, rename, move func(*gunim.UI) }

// folderMenu is the menu of the folder id, and what each line does.
func (w *Window) folderMenu(id string, how folderActs) ([]widget.MenuItem, []func(*gunim.UI)) {
	d, _ := w.folders.Folder(id)
	sib := w.siblings(d.Parent)
	i := slices.IndexFunc(sib, func(o settings.MachineFolder) bool { return o.ID == id })
	return []widget.MenuItem{
		{Label: "New Folder Inside", Icon: icon.FolderPlus, Hint: "N"},
		{Label: "Rename", Icon: icon.Pencil, Hint: "F2"},
		{Label: "Move to…", Icon: icon.FolderInput, Hint: "M"},
		{Label: "Move Up", Icon: icon.ArrowUp, Hint: "Alt+Up", Disabled: i <= 0},
		{Label: "Move Down", Icon: icon.ArrowDown, Hint: "Alt+Down", Disabled: i < 0 || i >= len(sib)-1},
		{Label: "Remove Folder", Icon: icon.Trash2, Hint: "Delete", Danger: true, Break: true},
	}, []func(*gunim.UI){
		how.inside, how.rename, how.move,
		func(u *gunim.UI) { w.stepFolder(id, -1, u) },
		func(u *gunim.UI) { w.stepFolder(id, 1, u) },
		func(u *gunim.UI) { w.removeFolder(id, u) },
	}
}

// openFolderMenu opens a folder heading's menu.
func (w *Window) openFolderMenu(h *groupHead, u *gunim.UI) {
	id := h.g.folder
	if _, ok := w.folders.Folder(id); !ok {
		return
	}
	open := "Collapse"
	if !h.g.open {
		open = "Expand"
	}
	lines, acts := w.folderMenu(id, folderActs{
		inside: func(u *gunim.UI) { w.newFolderDialog(id, nil, u) },
		rename: func(u *gunim.UI) { w.renameFolderDialog(id, u) },
		move: func(u *gunim.UI) {
			lines, acts := w.folderMoveMenu(id)
			w.showHeadMenu(h, lines, acts, u)
		},
	})
	// These ask in a dialog.
	lines[0].Label += "…"
	lines[1].Label += "…"
	w.showHeadMenu(h, append([]widget.MenuItem{{Label: open, Icon: icon.FolderOpen}}, lines...),
		append([]func(*gunim.UI){h.toggle}, acts...), u)
}

// folderMoveMenu is the menu of folders the folder id can go in, and what each line does.
func (w *Window) folderMoveMenu(id string) ([]widget.MenuItem, []func(*gunim.UI)) {
	d, _ := w.folders.Folder(id)
	lines, ids := w.folderLines(d.Parent, id)
	lines[0].Label = "Top Level"
	acts := make([]func(*gunim.UI), len(ids))
	for i, to := range ids {
		acts[i] = func(u *gunim.UI) {
			if to != d.Parent {
				u.Send(w, app.MoveMachineFolder{ID: id, Parent: to})
			}
		}
	}
	return lines, acts
}

// showHeadMenu opens lines as a folder heading's menu, at its ⋯, each doing its act when picked.
func (w *Window) showHeadMenu(h *groupHead, lines []widget.MenuItem, acts []func(*gunim.UI), u *gunim.UI) {
	h.closeMenu(u)
	menu := widget.NewMenu(lines)
	menu.OnPick = func(i int, u *gunim.UI) gunim.Intent {
		h.closeMenu(u)
		if i >= 0 && i < len(acts) && acts[i] != nil {
			acts[i](u)
		}
		return nil
	}
	anchor := geom.Rect{Min: geom.Pt(h.moreX, 0), Max: h.size.Point()}
	h.menu = menu
	h.back = u.Focused()
	h.popup = u.OpenPopup(h, menu, gunim.PopupOptions{Anchor: anchor, Max: geom.Sz(360, 480), Dismiss: h.closeMenu})
	// The heading holds the keyboard while its menu is open, and passes keys to it.
	u.Focus(h)
}
