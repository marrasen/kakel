package view

import (
	"slices"
	"strings"
	"time"

	"github.com/marrasen/gunim"
	"github.com/marrasen/gunim/geom"
	"github.com/marrasen/gunim/icon"
	"github.com/marrasen/gunim/input"
	"github.com/marrasen/gunim/widget"

	"github.com/marrasen/kakel/app"
	"github.com/marrasen/kakel/settings"
)

// The Machines pane's rail changes the folders it lists: a right click has a menu, a double click renames one in its
// row, and a folder drags into another, or between two. A new folder is a row with its name to type first, and is made
// once it has one.

// freshFolder is a folder being made on the rail: its row stands in parent, "" for the top, with its name to type.
type freshFolder struct {
	id, parent string
	// name is what was typed, once the folder was asked for: the row stays until the program has answered.
	name string
	// from is the row the cursor was on as it was asked for.
	from widget.Key
}

func (f *freshFolder) key() widget.Key { return widget.Key(railFolder + f.id) }

// freshWait is how long a folder asked for keeps its row with no answer from the program.
const freshWait = 5 * time.Second

// foldersToo has the rail's tree change the folders.
func (r *machineRail) foldersToo() {
	w, t := r.w, r.tree
	r.menu = widget.NewContextMenu(t, nil)
	// Only as the tree asks: it knows the row.
	r.menu.Prepare = func(geom.Point, *gunim.UI) bool { return r.asked }
	r.menu.OnPick = func(i int, u *gunim.UI) gunim.Intent {
		if i >= 0 && i < len(r.acts) && r.acts[i] != nil {
			r.acts[i](u)
		}
		return nil
	}
	t.OnMenu = func(k widget.Key, at geom.Point, u *gunim.UI) gunim.Intent {
		r.openMenu(k, at, u)
		return nil
	}
	t.CheckName = func(k widget.Key, name string) string {
		if r.fresh != nil && k == r.fresh.key() {
			return w.folderNameProblem(r.fresh.id, r.fresh.parent, name)
		}
		id, _ := railTarget(k)
		d, ok := w.folders.Folder(id)
		if !ok {
			return ""
		}
		return w.folderNameProblem(id, d.Parent, name)
	}
	t.OnRename = func(k widget.Key, name string, u *gunim.UI) gunim.Intent {
		if f := r.fresh; f != nil && k == f.key() {
			f.name = name
			w.cards.again(u)
			u.After(freshWait, func(u *gunim.UI) { r.dropFresh(f, u) })
			return app.NewMachineFolder{ID: f.id, Name: name, Parent: f.parent}
		}
		id, _ := railTarget(k)
		d, ok := w.folders.Folder(id)
		if !ok || d.Name == name {
			return nil
		}
		// Called so here at once, for the row not to show the old name again meanwhile.
		f := w.folders.Clone()
		for i := range f.Folders {
			if f.Folders[i].ID == id {
				f.Folders[i].Name = name
			}
		}
		w.folders = f
		w.cards.again(u)
		return app.RenameMachineFolder{ID: id, Name: name}
	}
	t.OnRenameCancel = func(k widget.Key, u *gunim.UI) gunim.Intent {
		if f := r.fresh; f != nil && k == f.key() {
			r.dropFresh(f, u)
		}
		return nil
	}
	t.DragRow = func(k widget.Key, _ geom.Point) (any, gunim.Node, geom.Point) {
		id, _ := railTarget(k)
		d, ok := w.folders.Folder(id)
		if !ok {
			return nil, nil, geom.Point{}
		}
		return folderDrag{id: id}, dragPicture(icon.Folder, d.Name), dragGrab
	}
	t.AcceptDropAt = func(k widget.Key, spot widget.TreeSpot, data any) bool {
		_, in, _ := w.dropOnRail(data, k, spot)
		return in != nil
	}
	t.HintDropAt = func(k widget.Key, spot widget.TreeSpot, e input.DragOver) any {
		hint, _, mine := w.dropOnRail(e.Data, k, spot)
		if !mine {
			return nil
		}
		return hint
	}
	t.OnDropAt = func(k widget.Key, spot widget.TreeSpot, d input.Drop, u *gunim.UI) gunim.Intent {
		_, in, _ := w.dropOnRail(d.Data, k, spot)
		if mv, ok := in.(app.MoveMachineFolder); ok {
			w.moveFolder(mv, u)
			// The rows glide to their new places at once.
			w.cards.again(u)
			return nil
		}
		return in
	}
}

// addFresh puts the row of the folder being made after the last there is in its parent, and lets it go once the
// program has the folder, or would not make it.
func (r *machineRail) addFresh() {
	f := r.fresh
	if f == nil {
		return
	}
	if _, made := r.w.folders.Folder(f.id); made || r.w.folderRefused == f.id {
		r.fresh = nil
		return
	}
	depth, at := 1, len(r.keys)
	if f.parent != "" {
		i := slices.Index(r.keys, widget.Key(railFolder+f.parent))
		if i < 0 {
			// Its parent has gone, and it stands at the top.
			f.parent = ""
		} else {
			depth = r.items[r.keys[i]].Depth + 1
			for at = i + 1; at < len(r.keys) && r.items[r.keys[at]].Depth >= depth; at++ {
			}
		}
	}
	r.keys = slices.Insert(r.keys, at, f.key())
	r.items[f.key()] = widget.TreeItem{Text: f.name, Depth: depth, Icon: icon.Folder, Renames: f.name == ""}
}

// newFolder adds a row for a new folder in parent, "" for the top, with its name to type.
func (r *machineRail) newFolder(parent string, u *gunim.UI) {
	if r.fresh != nil {
		// The one before is made, or let go where it has no name.
		r.tree.Rename(r.fresh.key(), u)
		if r.fresh != nil {
			return
		}
	}
	from, _ := r.tree.Cursor()
	r.fresh = &freshFolder{id: app.NewMachineFolderID(), parent: parent, from: from}
	r.asking = r.fresh
	r.w.cards.again(u)
	r.tree.Rename(r.fresh.key(), u)
}

// dropFresh takes away the row of f, where it is still the folder being made.
func (r *machineRail) dropFresh(f *freshFolder, u *gunim.UI) {
	if r.fresh != f {
		return
	}
	r.fresh = nil
	r.w.cards.again(u)
}

// openMenu opens the menu of the row key at at, in the tree's space: a folder's, or what can be done on the others and
// in the room under them, which is to make a folder.
func (r *machineRail) openMenu(key widget.Key, at geom.Point, u *gunim.UI) {
	if r.fresh != nil && key == r.fresh.key() {
		return
	}
	id, _ := railTarget(key)
	if _, ok := r.w.folders.Folder(id); !ok {
		r.show([]widget.MenuItem{{Label: "New Folder", Icon: icon.FolderPlus, Hint: "N"}},
			[]func(*gunim.UI){func(u *gunim.UI) { r.newFolder("", u) }}, at, u)
		return
	}
	lines, acts := r.w.folderMenu(id, folderActs{
		inside: func(u *gunim.UI) { r.newFolder(id, u) },
		rename: func(u *gunim.UI) { r.tree.Rename(key, u) },
		move: func(u *gunim.UI) {
			lines, acts := r.w.folderMoveMenu(id)
			r.show(lines, acts, at, u)
		},
	})
	r.show(lines, acts, at, u)
}

// show opens lines as a menu at at, in the tree's space, each doing its act when picked.
func (r *machineRail) show(lines []widget.MenuItem, acts []func(*gunim.UI), at geom.Point, u *gunim.UI) {
	r.acts = acts
	r.menu.SetItems(lines)
	r.asked = true
	r.menu.Open(at, u)
	r.asked = false
}

// keyFirst is the rail's answer to a key before its tree has it: N makes a folder in the one the cursor is on. Taken
// first, the letter it types does not go to the name's field, nor do those it types held down.
func (r *machineRail) keyFirst(e input.KeyPress, u *gunim.UI) bool {
	if r.held = r.held && e.Key == input.KeyN && e.Repeat; r.held {
		return true
	}
	if e.Mods != 0 || e.Key != input.KeyN || u.Focused() != gunim.Node(r.tree) || r.menu.Focusable() {
		return false
	}
	if !e.Repeat {
		r.held = true
		r.newFolder(r.cursorFolder().ID, u)
	}
	return true
}

// cursorFolder is the folder the cursor is on, the zero one for none.
func (r *machineRail) cursorFolder() settings.MachineFolder {
	cur, on := r.tree.Cursor()
	if !on {
		return settings.MachineFolder{}
	}
	id, _ := railTarget(cur)
	d, _ := r.w.folders.Folder(id)
	return d
}

// key is the rail's answer to a key its tree leaves, for the folder the cursor is on: Delete removes it, M moves it,
// Alt+Up and Alt+Down move it among the folders beside it, and Alt+Left out of the folder it is in.
func (r *machineRail) key(e input.KeyPress, u *gunim.UI) bool {
	id := r.cursorFolder().ID
	if r.tree.Renaming() != "" || r.menu.Focusable() || id == "" {
		return false
	}
	switch {
	case e.Mods == input.ModAlt && e.Key == input.KeyUp:
		r.w.stepFolder(id, -1, u)
	case e.Mods == input.ModAlt && e.Key == input.KeyDown:
		r.w.stepFolder(id, 1, u)
	case e.Mods == input.ModAlt && e.Key == input.KeyLeft:
		r.w.outOfFolder(id, u)
	case e.Mods == 0 && e.Key == input.KeyDelete:
		// Held down, it removes the one.
		if !e.Repeat {
			r.w.removeFolder(id, u)
		}
		return true
	case e.Mods == 0 && e.Key == input.KeyM:
		lines, acts := r.w.folderMoveMenu(id)
		r.show(lines, acts, r.tree.MenuSpot(u), u)
		return true
	default:
		return false
	}
	r.w.cards.again(u)
	return true
}

// dropOnRail says what a drop of data at spot about the rail's row key does, "" for the room under the rows: the hint
// its picture shows, and the intent to send, nil where the drop is refused. mine is false for data or a place that has
// nothing to say. A machine goes into a folder; a folder goes into one, or stands before or after one.
func (w *Window) dropOnRail(data any, key widget.Key, spot widget.TreeSpot) (hint widget.DropHint, in gunim.Intent, mine bool) {
	to, ok := railTarget(key)
	if spot == widget.TreeInto && ok {
		return w.dropInto(data, to)
	}
	d, folder := data.(folderDrag)
	if !folder {
		return widget.DropHint{}, nil, false
	}
	at, isFolder := w.folders.Folder(to)
	switch {
	case key == "", key == railUnfiled:
		// Under the folders, or by the row after them: last at the top.
		return w.dropBeside(d, "", "")
	case !isFolder:
		return widget.DropHint{}, nil, false
	case spot == widget.TreeBefore:
		return w.dropBeside(d, at.Parent, at.ID)
	}
	sib := w.siblings(at.Parent)
	before := ""
	if i := slices.IndexFunc(sib, func(o settings.MachineFolder) bool { return o.ID == at.ID }); i+1 < len(sib) {
		before = sib[i+1].ID
	}
	return w.dropBeside(d, at.Parent, before)
}

// dropBeside is what a drop of the folder d among the folders in parent does, before the folder before, or after the
// rest for "".
func (w *Window) dropBeside(d folderDrag, parent, before string) (hint widget.DropHint, in gunim.Intent, mine bool) {
	d0, ok := w.folders.Folder(d.id)
	if !ok {
		return widget.DropHint{}, nil, false
	}
	if why := w.folderUnfit(d0, parent); why != "" {
		return widget.DropHint{Text: why, Effect: widget.DropRefused}, nil, true
	}
	sib := w.siblings(parent)
	if d0.Parent == parent {
		i := slices.IndexFunc(sib, func(o settings.MachineFolder) bool { return o.ID == d.id })
		if next := i + 1; before == d.id || next < len(sib) && before == sib[next].ID || next == len(sib) && before == "" {
			return widget.DropHint{Text: "Here already", Effect: widget.DropRefused}, nil, true
		}
	}
	text := "Move to the end of " + folderPath(w.folders, parent)
	if parent == "" {
		text = "Move to the end"
	}
	if f, ok := w.folders.Folder(before); ok {
		text = "Move before " + f.Name
	}
	return widget.DropHint{Text: text, Effect: widget.DropMove}, app.MoveMachineFolder{ID: d.id, Parent: parent, Before: before}, true
}

// folderUnfit says why the folder d cannot be in the folder to, "" for the top, or "" where it can: to is inside it,
// or has another of its name.
func (w *Window) folderUnfit(d settings.MachineFolder, to string) string {
	if to != "" && w.folders.Within(to, d.ID) {
		return "A folder cannot contain itself"
	}
	for _, o := range w.siblings(to) {
		if o.ID != d.ID && strings.EqualFold(strings.TrimSpace(o.Name), strings.TrimSpace(d.Name)) {
			if to == "" {
				return "A folder called " + o.Name + " is at the top level already"
			}
			return folderPath(w.folders, to) + " has a folder called " + o.Name + " already"
		}
	}
	return ""
}
