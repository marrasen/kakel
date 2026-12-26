package app

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"os"
	"path/filepath"
	"slices"

	"github.com/marrasen/gunim/geom"
	"github.com/marrasen/gunim/widget/dock"

	"github.com/marrasen/kakel/hold"
	"github.com/marrasen/kakel/serve"
	"github.com/marrasen/kakel/session"
)

// serverTabs is kakel -serve's windows as kept between runs, so they come back around the shells the holder kept.
type serverTabs struct {
	Windows []tabsWindow `json:"windows"`
}

// tabsWindow is one window: its tree, its tabs named by their shells' IDs at the holder, and the names the user gave
// its tabs, by the same IDs. Name is what the user called the window, "" for nothing, and Called what it was called.
// Phone and PhoneName are the ID and name of the phone it is the own window of, "" for none.
type tabsWindow struct {
	Name      string            `json:"name,omitempty"`
	Called    string            `json:"called,omitempty"`
	Root      *dock.Node        `json:"root"`
	Names     map[string]string `json:"names,omitempty"`
	Phone     string            `json:"phone,omitempty"`
	PhoneName string            `json:"phoneName,omitempty"`
}

// tabsKeeper is what keeps the windows: the file as last written, and whether they may be written.
type tabsKeeper struct {
	// written is the file as last written or read.
	written []byte
	// read says the windows kept were read, and pending are those of them still opening, kept as they were read.
	read    bool
	pending []*tabsWindow
	// stopped says no more is written: kakel lets its shells go, or a write failed.
	stopped bool
}

// tabsFile is where the windows are kept: beside the holder, whose shells they name.
func (a *app) tabsFile() string { return filepath.Join(a.hold.Dir, "tabs.json") }

// noteHeld notes that pane id runs sess, when sess is a shell the holder keeps.
func (a *app) noteHeld(id string, sess session.Session) {
	p, ok := sess.(*hold.Pane)
	if !ok {
		delete(a.heldIn, id)
		return
	}
	if a.heldIn == nil {
		a.heldIn = map[string]string{}
	}
	a.heldIn[id] = p.ID()
}

// serverTabsNow is the windows as they are now, holding only their panes the holder keeps.
func (a *app) serverTabsNow() serverTabs {
	var out serverTabs
	for _, w := range a.wins {
		win := a.layout.Window(w.id)
		if w.gone || win == nil {
			continue
		}
		names := map[string]string{}
		root := retree(win.Root, func(id string) (string, bool) {
			sid, ok := a.heldIn[id]
			if i := slices.IndexFunc(a.st.Panes, func(p Pane) bool { return p.ID == id }); ok && i >= 0 && a.st.Panes[i].Named {
				names[sid] = a.st.Panes[i].Title
			}
			return sid, ok
		})
		next := 0
		if root = mended(root, &next); root == nil {
			continue
		}
		if len(names) == 0 {
			names = nil
		}
		out.Windows = append(out.Windows, tabsWindow{Name: w.name, Called: w.called, Root: root, Names: names, Phone: w.phone.ID, PhoneName: w.phone.Name})
	}
	for _, w := range a.tabs.pending {
		out.Windows = append(out.Windows, *w)
	}
	return out
}

// keepServerTabs writes the windows down where they changed since last written. A write that fails ends kakel -serve.
func (a *app) keepServerTabs() {
	k := &a.tabs
	if a.hold == nil || !k.read || k.stopped {
		return
	}
	raw, err := json.MarshalIndent(a.serverTabsNow(), "", "\t")
	if err == nil && bytes.Equal(raw, k.written) {
		return
	}
	if err == nil {
		err = writeReplacing(a.tabsFile(), raw)
	}
	if err != nil {
		k.stopped = true
		a.keep("the server's tabs", err)
		return
	}
	k.written = raw
}

// readServerTabs reads the windows kept, none where none were.
func (a *app) readServerTabs() (serverTabs, error) {
	var out serverTabs
	raw, err := os.ReadFile(a.tabsFile())
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return out, nil
	case err != nil:
		return out, fmt.Errorf("read the server's tabs: %w", err)
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		return out, fmt.Errorf("read the server's tabs from %s: %w", a.tabsFile(), err)
	}
	a.tabs.written = raw
	return out, nil
}

// writeReplacing puts body at path, whole or not at all, in place of what was there.
func writeReplacing(path string, body []byte) error {
	tmp, err := os.CreateTemp(filepath.Dir(path), filepath.Base(path)+".*")
	if err != nil {
		return fmt.Errorf("write %s: %w", path, err)
	}
	name := tmp.Name()
	_, err = tmp.Write(body)
	if err == nil {
		err = tmp.Sync()
	}
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = renameOver(name, path)
	}
	if err != nil {
		return fmt.Errorf("write %s: %w", path, errors.Join(err, os.Remove(name)))
	}
	return nil
}

// retree is the tree n with each item named as to names it, an item it does not name left out, and each group's tab in
// front with them. Splits and groups are left unnamed, for mended to name.
func retree(n *dock.Node, to func(id string) (string, bool)) *dock.Node {
	if n == nil {
		return nil
	}
	if n.Kind == dock.Item {
		id, ok := to(n.ID)
		if !ok {
			return nil
		}
		return &dock.Node{ID: id, Kind: dock.Item}
	}
	out := &dock.Node{Kind: n.Kind, Share: n.Share}
	for _, k := range n.Kids {
		kid := retree(k, to)
		if kid == nil {
			continue
		}
		if k.ID == n.Front {
			out.Front = kid.ID
		}
		out.Kids = append(out.Kids, kid)
	}
	return out
}

// mended is root as the dock mends a window: its splits and groups named from *next on, a split with one part given
// way to it, and every group with a tab in front. It is nil for a tree with no items.
func mended(root *dock.Node, next *int) *dock.Node {
	if root == nil {
		return nil
	}
	one := dock.Layout{Grouped: true, Next: *next, Windows: []dock.Window{{Root: root, Keep: true}}}
	one.Mend(nil)
	*next = one.Next
	root = one.Windows[0].Root
	if root == nil || len(root.Items()) == 0 {
		return nil
	}
	return root
}

// openServerTabs opens the windows kept, each around the shells of it the holder still keeps, and returns the shells
// it placed, and whether it opened any. A tab whose shell is no longer kept is left out, and said in the Window Log.
func (a *app) openServerTabs(byID map[string]hold.Shell) (placed map[string]bool, opened bool, err error) {
	kept, err := a.readServerTabs()
	if err != nil {
		return nil, false, err
	}
	used := map[string]bool{}
	var wins []tabsWindow
	for _, w := range kept.Windows {
		root := retree(w.Root, func(id string) (string, bool) {
			if _, ok := byID[id]; !ok {
				log.Printf("a tab of the server's is left out: the holder no longer keeps its shell %s", id)
				return "", false
			}
			if used[id] {
				return "", false
			}
			used[id] = true
			return id, true
		})
		if root != nil {
			w.Root = root
			wins = append(wins, w)
		}
	}
	// The window open already takes the first that is no phone's: a phone's own window opens hidden, as it did
	first := slices.IndexFunc(wins, func(w tabsWindow) bool { return w.Phone == "" })
	for i, w := range wins {
		if i == first && a.cur != nil && !a.cur.gone {
			opened = a.fillHeld(a.cur, w, byID) || opened
			continue
		}
		// Kept as read until its window opens
		opened = true
		p := &w
		a.tabs.pending = append(a.tabs.pending, p)
		unpend := func() {
			a.tabs.pending = slices.DeleteFunc(a.tabs.pending, func(q *tabsWindow) bool { return q == p })
		}
		if w.Phone != "" {
			a.openHeldPhoneWin(p, byID, unpend)
			continue
		}
		a.newWindowOr(nil, func() {
			if unpend(); !a.gone {
				a.fillHeld(a.cur, *p, byID)
			}
		}, func() {
			if unpend(); !a.gone {
				a.heldAsTabs(*p, byID)
			}
		})
	}
	return used, opened, nil
}

// openHeldPhoneWin opens a phone's own window kept, hidden, around the shells of it the holder still keeps, and calls
// unpend once it has opened or could not. One that could not has its shells as tabs in the window in front.
func (a *app) openHeldPhoneWin(kept *tabsWindow, byID map[string]hold.Shell, unpend func()) {
	phone := serve.Phone{ID: kept.Phone, Name: kept.PhoneName}
	a.openWindowHow(nil, geom.Pt(40, 40), a.opts.WindowSize(), nil, true, func(w *ownWin) bool {
		if unpend(); a.gone {
			return false
		}
		w.phone = phone
		if !a.fillHeld(w, *kept, byID) {
			return false
		}
		if a.phones == nil {
			a.phones = map[string]serve.Phone{}
		}
		a.phones[phone.ID] = phone
		log.Printf("window %d, for what the phone %s opens here, is back, hidden", w.id, oneLine(w.called))
		return true
	}, func() {
		if unpend(); !a.gone {
			a.heldAsTabs(*kept, byID)
		}
	})
}

// heldAsTabs opens the shells of window kept as tabs in the window in front, as its own window could not open.
func (a *app) heldAsTabs(kept tabsWindow, byID map[string]hold.Shell) {
	for _, sid := range kept.Root.Items() {
		if p, ok := a.attachHeld(byID[sid], kept.Names[sid]); ok {
			a.addPane(p.pane, p.sh, a.asked(Placement{}))
			log.Printf("brought back %q, which kakel's shell holder kept", p.pane.Title)
		}
	}
}

// fillHeld puts window kept in window w, empty, each tab attached to its shell at the holder. A shell it cannot attach
// to is said, and its tab left out. It reports whether it placed any.
func (a *app) fillHeld(w *ownWin, kept tabsWindow, byID map[string]hold.Shell) bool {
	root := retree(kept.Root, func(sid string) (string, bool) {
		p, ok := a.attachHeld(byID[sid], kept.Names[sid])
		if !ok {
			return "", false
		}
		a.putHeld(p)
		return p.pane.ID, true
	})
	if root = mended(root, &a.layout.Next); root == nil {
		return false
	}
	a.keepWindow(w.id)
	a.layout.Window(w.id).Root = root
	w.name, w.called, w.calledAs = CleanWindowName(kept.Name), CleanWindowName(kept.Called), ""
	if w.name == "" && !numberedName(w.called) {
		// Its layout's name, which it keeps as its own: the layout it was opened from is not kept.
		w.name = w.called
	}
	if w.name != "" && a.windowCalled(w, w.name) {
		w.name = a.freeWindowName(w, w.name)
		w.called = w.name
	}
	if a.windowCalled(w, w.called) {
		w.called = ""
	}
	a.stayEmpty = false
	a.setFocusIn(w, frontOf(root))
	return true
}
