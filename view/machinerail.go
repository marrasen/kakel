package view

import (
	"image/color"
	"slices"
	"strconv"
	"strings"

	"github.com/marrasen/gunim"
	"github.com/marrasen/gunim/icon"
	"github.com/marrasen/gunim/theme"
	"github.com/marrasen/gunim/widget"

	"github.com/marrasen/kakel/app"
	"github.com/marrasen/kakel/machines"
)

// railWidth is how wide the Machines pane's rail is, and railBelow how wide the pane is when the rail goes.
const (
	railWidth = 210
	railBelow = 760
)

// railInk colours the rail's Connected row's icon.
var railInk = theme.Color("kakel.rail.connected", color.NRGBA{R: 0x4c, G: 0xc3, B: 0x8a, A: 0xff})

// machineRail is the rail down the left of a wide Machines pane: Connected, Jump hosts, and All machines with
// every folder under it, each with how many machines it holds. Picking one shows its machines. Folders are made,
// renamed, moved and removed there: railfolders.go.
type machineRail struct {
	w    *Window
	tree *widget.Tree
	// menu is the menu of a row, round the tree, asked while it is being opened, and acts what its lines do.
	menu  *widget.ContextMenu
	asked bool
	acts  []func(*gunim.UI)
	// fresh is a folder being made, nil for none.
	fresh *freshFolder
	// asking is the last folder there was a row to name for, and held says the N that asked for it is still down.
	asking *freshFolder
	held   bool
	items  map[widget.Key]widget.TreeItem
	keys   []widget.Key
	// shown is the pick the cursor was last put on.
	shown string
}

func newMachineRail(w *Window) *machineRail {
	r := &machineRail{w: w, tree: widget.NewTree(), items: map[widget.Key]widget.TreeItem{}}
	r.tree.Item = func(k widget.Key) widget.TreeItem { return r.items[k] }
	r.tree.OnActivate = func(k widget.Key, u *gunim.UI) gunim.Intent {
		if r.fresh == nil || k != r.fresh.key() {
			w.pickRail(string(k), u)
		}
		return nil
	}
	r.foldersToo()
	return r
}

// pickRail shows what the rail's row key stands for, at once here, and keeps it.
func (w *Window) pickRail(key string, u *gunim.UI) {
	if w.cards.picked == key {
		return
	}
	w.cards.picked = key
	if id, ok := strings.CutPrefix(key, railFolder); ok && slices.Contains(w.folders.Shut, id) {
		// A folder picked shows what is in it.
		w.shutFolder(id, false, u)
	}
	w.cards.sync(w.cards.rows, u)
	u.Invalidate()
	u.Send(w, app.PickMachinesView{Picked: key})
}

// count says n, or nothing for none.
func count(n int) string {
	if n == 0 {
		return ""
	}
	return strconv.Itoa(n)
}

// sync shows the rail's rows as the cards stand: the counts of every machine, not only those the search finds.
func (r *machineRail) sync(s *serverCards, u *gunim.UI) {
	f := r.w.folders
	jumps := jumpHosts(r.w.saved)
	connected, jumpN, all := 0, 0, 0
	for _, m := range s.all {
		c := s.infos[m]
		all++
		if m != machines.Local && (isOn(c) || c.state == cardLost) {
			connected++
		}
		if jumps[m] || f.Size[string(m)] == "small" {
			jumpN++
		}
	}
	was := r.keys
	// Rows leaving keep their items, to draw as they shrink out.
	r.keys = nil
	add := func(key string, it widget.TreeItem) {
		r.keys = append(r.keys, widget.Key(key))
		r.items[widget.Key(key)] = it
	}
	add(railConnected, widget.TreeItem{Text: "Connected", Icon: icon.Activity, IconInk: &railInk, Detail: count(connected)})
	add(railJumps, widget.TreeItem{Text: "Jump hosts", Icon: icon.Waypoints, Detail: count(jumpN)})
	add(railAll, widget.TreeItem{Text: "All machines", Icon: icon.Server, Detail: count(all)})
	for _, g := range outline(outlineIn{scope: railAll, folders: f, saved: r.w.saved, ms: s.all, info: s.infos,
		busy: map[machines.ID]bool{}, found: nil, every: true}) {
		if g.folder == "" {
			continue
		}
		add(railFolder+g.folder, widget.TreeItem{Text: g.title, Depth: g.depth + 1, Icon: icon.Folder, Detail: count(g.count), Renames: true})
	}
	r.addFresh()
	if len(f.Folders) > 0 {
		unfiled := 0
		for _, h := range r.w.saved {
			if _, ok := f.Folder(f.In[h.ID]); !ok {
				unfiled++
			}
		}
		add(railUnfiled, widget.TreeItem{Text: "Not in a folder", Depth: 1, Icon: icon.FolderX, Faint: true, Detail: count(unfiled)})
	}
	r.tree.SetKeys(r.keys, u)
	picked := s.picked
	if !slices.Contains(r.keys, widget.Key(picked)) {
		picked = railAll
	}
	// The cursor stays where the arrow keys left it until the pick changes, or its row goes.
	// Gone, it goes to the row that took its place.
	if cur, _ := r.tree.Cursor(); picked != r.shown {
		r.shown = picked
		r.tree.SetCursor(widget.Key(picked), u)
	} else if !slices.Contains(r.keys, cur) {
		to := widget.Key(picked)
		if f := r.asking; f != nil && cur == f.key() && slices.Contains(r.keys, f.from) {
			// Not made after all: back to where it was asked for.
			to = f.from
		} else if i := slices.Index(was, cur); i >= 0 {
			to = r.keys[min(i, len(r.keys)-1)]
		}
		r.tree.SetCursor(to, u)
	}
	u.Invalidate()
}
