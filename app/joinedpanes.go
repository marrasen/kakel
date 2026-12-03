package app

import (
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"slices"
	"strconv"
	"time"

	"github.com/marrasen/gunim/filemanager"
	"github.com/marrasen/gunim/widget/dock"

	"github.com/marrasen/kakel/guestconn"
	"github.com/marrasen/kakel/guestview"
	"github.com/marrasen/kakel/machines"
	"github.com/marrasen/kakel/screen"
	"github.com/marrasen/kakel/settings"
	uiterm "github.com/marrasen/kakel/ui/term"
)

// The panes of a share joined: each of the host's terminals opened here
// is an ordinary terminal pane, on the host's screens, which the host
// sizes or lets this kakel size. Closing one here leaves the host's as
// it is. A lost connection ends them, saying nothing, and the
// connection made again shows them again where they are.

// joinedOf is the share pane id shows a pane of, nil for none.
func (a *app) joinedOf(id string) (*joinedShare, *joinedPane) {
	for _, j := range a.joined {
		if p := j.panes[id]; p != nil {
			return j, p
		}
	}
	return nil, nil
}

// joinedHere is every pane here showing one of j's, in the order they
// stand in the panes.
func (a *app) joinedHere(j *joinedShare) []string {
	var out []string
	for _, p := range a.st.Panes {
		if j.panes[p.ID] != nil {
			out = append(out, p.ID)
		}
	}
	return out
}

// sharedTerminal is j's terminal hostID, as the host said it last.
func sharedTerminal(j *joinedShare, hostID string) (guestconn.Pane, bool) {
	for _, p := range j.st.Panes {
		if p.ID == hostID && p.Kind == guestconn.KindTerminal {
			return p, true
		}
	}
	return guestconn.Pane{}, false
}

// openShared opens the host's pane hostID of the share key here, where
// at says, or goes to the pane showing it.
func (a *app) openShared(key, hostID string, at Placement) error {
	j := a.joined[key]
	if j == nil {
		return errors.New("that share is no longer joined")
	}
	if id := j.bound[hostID]; id != "" {
		if a.has(id) {
			a.focusRaised(id)
		}
		// One on its way is shown as it comes.
		return nil
	}
	return a.openJoinedPane(j, hostID, a.asked(at), true, nil)
}

// openJoinedPane opens j's terminal hostID in a new pane here, where at
// says, with the keyboard where focus. Where it cannot be had, failed is
// told, and with none a toast says so.
func (a *app) openJoinedPane(j *joinedShare, hostID string, at Placement, focus bool, failed func(title string, err error)) error {
	host := hostOr(j.st.HostName)
	if j.s == nil || j.stands != JoinedIn {
		return fmt.Errorf("not connected to %s's share now", host)
	}
	p, ok := sharedTerminal(j, hostID)
	if !ok {
		return fmt.Errorf("%s no longer shares that pane", host)
	}
	a.next++
	id := "p" + strconv.Itoa(a.next)
	// Claimed at once: asked for twice, it opens once.
	j.bound[hostID] = id
	s, gen, ctx := j.s, j.gen, j.ctx
	go func() {
		sp, err := s.Pane(ctx, hostID)
		post(a, func() {
			if a.joined[j.key] != j || j.bound[hostID] != id || j.gen != gen || j.s != s {
				if err == nil {
					_ = sp.Close()
				}
				if j.bound[hostID] == id {
					delete(j.bound, hostID)
				}
				return
			}
			if err != nil {
				delete(j.bound, hostID)
				title := fmt.Sprintf("Couldn't open %q from %s's share", oneLine(p.Title), host)
				if failed != nil {
					failed(title, err)
					return
				}
				a.failed(title, err.Error())
				return
			}
			jp := &joinedPane{host: hostID, sp: sp, gen: gen}
			j.panes[id] = jp
			sh := screen.Open(sp, a.palette, a.joinedHooks(id))
			sh.Room = a.roomFor(j, jp)
			pane := Pane{ID: id, Title: p.Title, Joined: j.key, From: j.st.HostName, MaybeCommand: true}
			focused := a.st.Focus
			a.addPane(pane, sh, at)
			if !focus && focused != at.Instead && a.has(focused) {
				// Opened as the host moved, or in a place that waited for
				// it: the user stays where they are working.
				a.focus(focused)
			}
			a.tellJoinedShown(j)
		})
	}()
	return nil
}

// joinedHooks are what a pane of a share joined tells the program: what
// a local pane's are, but its title, which is the host's to give, and
// its links and paths, which are the host's machine's.
func (a *app) joinedHooks(id string) screen.Hooks {
	h := a.hooks(id)
	h.Title = nil
	return h
}

// roomFor is what pane jp of j does with the room it has here: it asks
// the host for that size, while this kakel sets the size.
func (a *app) roomFor(j *joinedShare, jp *joinedPane) func(cols, rows int) {
	return func(cols, rows int) {
		if cols <= 0 || rows <= 0 {
			return
		}
		jp.room.Store(uint64(cols)<<32 | uint64(rows))
		if j.guestSizes.Load() {
			jp.sp.Fit(cols, rows)
		}
	}
}

// fitJoined asks the host for the size each of j's panes here has room
// for, as this kakel comes to set their size.
func fitJoined(j *joinedShare) {
	for _, jp := range j.panes {
		if room := jp.room.Load(); room != 0 && jp.sp != nil {
			jp.sp.Fit(int(room>>32), int(room&0xffffffff))
		}
	}
}

// tendJoinedPanes brings j's panes here up to date with what the host
// says: their titles, the panes shown as j is first in, those the
// connection made again shows again, and the pane the host is in, where
// they follow the host.
func (a *app) tendJoinedPanes(j *joinedShare) {
	for id, jp := range j.panes {
		if p, ok := sharedTerminal(j, jp.host); ok {
			a.setPane(id, func(pane *Pane) {
				if !pane.Named {
					pane.Title = p.Title
				}
				pane.From = j.st.HostName
			})
		}
		if jp.gen != j.gen {
			a.reopenJoined(j, id, jp)
		}
	}
	if !j.first {
		// In: the pane the host is in opens here, beside what the user
		// works in, as the window the link opened showed it. The host's
		// panes may come a moment after it lets this kakel in.
		if first := firstShown(j.st); first != "" {
			j.first = true
			if err := a.openJoinedPane(j, first, a.asked(Placement{}), true, nil); err != nil {
				a.failed("Couldn't open the shared pane", err.Error())
			}
		}
	}
	if j.follows {
		a.followHost(j)
	}
	a.tellFolderMay(j)
	a.tellJoinedShown(j)
	fitJoined(j)
}

// tellFolderMay tells the Files panes of j's folder what the host lets
// this kakel do there now: look only, or change too.
func (a *app) tellFolderMay(j *joinedShare) {
	lookOnly := j.st.Files != guestconn.FilesChange
	if lookOnly == j.lookOnly {
		return
	}
	j.lookOnly = lookOnly
	for _, p := range a.st.Panes {
		if fp := a.fmPanes[p.ID]; fp != nil && p.Joined == j.key {
			fp.w.SetReadOnly(lookOnly)
		}
	}
}

// firstShown is the pane of st to show first: the one the host is in,
// or else its first terminal, "" for none.
func firstShown(st guestconn.State) string {
	first := ""
	for _, p := range st.Panes {
		if p.Kind != guestconn.KindTerminal {
			continue
		}
		if p.ID == st.HostIn {
			return p.ID
		}
		if first == "" {
			first = p.ID
		}
	}
	return first
}

// reopenJoined shows pane id of j again, over the connection made again:
// the terminal keeps its screen and history, and takes the host's
// screens from there.
func (a *app) reopenJoined(j *joinedShare, id string, jp *joinedPane) {
	t := a.terminal(id)
	if t == nil {
		return
	}
	if _, ok := sharedTerminal(j, jp.host); !ok {
		// Not shared any more: it says so as it ends.
		jp.gen = j.gen
		return
	}
	s, gen, ctx := j.s, j.gen, j.ctx
	jp.gen = gen
	go func() {
		sp, err := s.Pane(ctx, jp.host)
		post(a, func() {
			if a.joined[j.key] != j || j.gen != gen || j.s != s || j.panes[id] != jp {
				if err == nil {
					_ = sp.Close()
				}
				return
			}
			if err != nil {
				a.failed("Couldn't show "+a.titleOf(id)+" again", err.Error())
				return
			}
			if jp.next != nil {
				_ = jp.next.Close()
			}
			jp.next = sp
			a.showAgain(j, id, jp)
		})
	}()
}

// showAgain puts the host's terminal over the connection made again,
// jp.next, under pane id. The terminal keeps its screen and history. One
// that has not yet seen the connection before end is ended first, and
// takes the new one as it ends.
func (a *app) showAgain(j *joinedShare, id string, jp *joinedPane) {
	t, sp := a.terminal(id), jp.next
	if t == nil || sp == nil {
		return
	}
	if !t.Exited() {
		// The one before is ended, and the pane takes the new one once it
		// has seen it end. The end may come by joinedPaneEnded first.
		old := jp.sp
		go func() {
			if old != nil && old != sp {
				_ = old.Close()
			}
			for end := time.Now().Add(5 * time.Second); !t.Exited() && time.Now().Before(end); {
				time.Sleep(10 * time.Millisecond)
			}
			post(a, func() {
				if jp.next == sp && t.Exited() {
					a.showAgain(j, id, jp)
				}
			})
		}()
		return
	}
	jp.next, jp.sp = nil, sp
	a.restarting[id] = true
	sess := a.shells.Get(id).Counted(sp)
	if err := t.Restart(sess); err != nil {
		delete(a.restarting, id)
		_ = sp.Close()
		a.failed("Couldn't show "+a.titleOf(id)+" again", err.Error())
		return
	}
	delete(a.restarting, id)
	a.setPane(id, func(p *Pane) { p.Ended = false })
	fitJoined(j)
}

// joinedPaneEnded hears that the program in pane id, of a share joined,
// ended here: its screens were cut off. While the connection is made
// again it waits, and says nothing; otherwise it says why, and offers to
// close.
func (a *app) joinedPaneEnded(id string) {
	j, jp := a.joinedOf(id)
	t := a.terminal(id)
	if j == nil || t == nil || !t.Exited() || a.restarting[id] {
		return
	}
	if jp.next != nil && j.stands == JoinedIn {
		// The connection before ended here after the one made again came:
		// the pane takes the new one now.
		a.showAgain(j, id, jp)
		return
	}
	host := hostOr(j.st.HostName)
	var question string
	switch {
	case j.stands == JoinedOver:
		question = j.over.Title + "."
	case j.stands != JoinedIn || jp.gen != j.gen:
		// Lost, and shown again once the connection is back.
		a.setPane(id, func(p *Pane) { p.Ended = true })
		t.Ask("Connection lost. Reconnecting…")
		return
	default:
		if p, ok := sharedTerminal(j, jp.host); !ok {
			question = host + " stopped sharing this pane."
		} else if p.Ended {
			question = "It ended on " + host + "'s computer."
		} else {
			question = host + " closed this pane."
		}
	}
	a.setPane(id, func(p *Pane) { p.Ended = true })
	if t.Asking() == question {
		return
	}
	log.Printf("%s: %s", a.paneForLog(a.paneNamed(id)), question)
	post := func(f func()) { go func() { a.events <- f }() }
	t.Ask(question, uiterm.Choice{Label: "Close", Default: true, Do: func() error {
		post(func() { a.closePane(id) })
		return nil
	}})
}

// paneNamed is pane id as it stands, or a pane of that ID alone.
func (a *app) paneNamed(id string) Pane {
	if i := slices.IndexFunc(a.st.Panes, func(p Pane) bool { return p.ID == id }); i >= 0 {
		return a.st.Panes[i]
	}
	return Pane{ID: id}
}

// endJoinedPanes has j's panes here say that it ended, each as its
// screens end.
func (a *app) endJoinedPanes(j *joinedShare) {
	for id, jp := range j.panes {
		if jp.sp != nil {
			_ = jp.sp.Close()
		}
		if jp.next != nil {
			_ = jp.next.Close()
			jp.next = nil
		}
		a.joinedPaneEnded(id)
	}
}

// joinedPaneGone hears that pane id closed here: the host keeps its own.
func (a *app) joinedPaneGone(id string) {
	j, jp := a.joinedOf(id)
	if j == nil {
		return
	}
	delete(j.panes, id)
	if j.bound[jp.host] == id {
		delete(j.bound, jp.host)
	}
	if jp.sp != nil {
		_ = jp.sp.Close()
	}
	if jp.next != nil {
		_ = jp.next.Close()
	}
	a.tellJoinedShown(j)
}

// tellJoinedShown tells j's host which of its panes are open here.
func (a *app) tellJoinedShown(j *joinedShare) {
	if j.s == nil {
		return
	}
	ids := []string{}
	for _, id := range a.joinedHere(j) {
		ids = append(ids, j.panes[id].host)
	}
	j.s.Shown(ids)
}

// tellJoinedFocus tells the host of the share the pane with the keyboard
// is of where this kakel is: in the host's pane it shows, following the
// host there while it follows. Picking another pane stops following.
func (a *app) tellJoinedFocus() {
	j, jp := a.joinedOf(a.st.Focus)
	if j == nil || j.s == nil || j.told == jp.host {
		return
	}
	j.told = jp.host
	if j.follows && jp.host == j.st.HostIn {
		j.s.Follow()
		return
	}
	if j.follows {
		j.follows = false
		log.Printf("stopped following the host of the share %s", j.link.Shown())
	}
	j.s.Focus(jp.host)
}

// followHost has j's panes follow the host, or no longer.
func (a *app) setFollowHost(key string, on bool) error {
	j := a.joined[key]
	if j == nil {
		return errors.New("that share is no longer joined")
	}
	j.follows, j.told = on, ""
	if on {
		a.followHost(j)
		if j.s != nil {
			j.s.Follow()
		}
	}
	return nil
}

// followHost brings the pane the host is in to the front, opened here
// beside the share's other panes where it is not open.
func (a *app) followHost(j *joinedShare) {
	in := j.st.HostIn
	if _, ok := sharedTerminal(j, in); !ok || j.stands != JoinedIn {
		return
	}
	if id := j.bound[in]; id != "" {
		if a.has(id) && a.st.Focus != id {
			j.told = in
			a.focus(id)
		}
		return
	}
	at := Placement{}
	if here := a.joinedHere(j); len(here) > 0 {
		if g := a.layout.GroupOf(here[0]); g != nil {
			at.Group = g.ID
		}
	}
	j.told = in
	if err := a.openJoinedPane(j, in, a.asked(at), true, nil); err != nil {
		log.Printf("couldn't follow the host of the share %s: %v", j.link.Shown(), err)
	}
}

// arrangeLikeHost arranges the share key's panes in the window asked in
// as the host has them: those open here move there, and those not open
// open there, each in its place in the host's splits and tabs.
func (a *app) arrangeLikeHost(key string) error {
	j := a.joined[key]
	if j == nil {
		return errors.New("that share is no longer joined")
	}
	host := hostOr(j.st.HostName)
	if j.stands != JoinedIn {
		return fmt.Errorf("not connected to %s's share now", host)
	}
	var root dock.Node
	if len(j.st.Layout) == 0 || json.Unmarshal(j.st.Layout, &root) != nil {
		return fmt.Errorf("%s's share does not say how its panes stand", host)
	}
	win := a.landsIn(Placement{Win: a.askedIn()})
	if win == nil {
		win = a.cur
	}
	if win == nil {
		return errors.New("there is no window to arrange the panes in")
	}
	// The host's tree, its terminals named by the panes here: open, or
	// waiting to open in their places, as a layout's panes do.
	var waiting []string
	var walk func(n *dock.Node) *dock.Node
	walk = func(n *dock.Node) *dock.Node {
		if n == nil {
			return nil
		}
		if n.Kind == dock.Item {
			p, ok := sharedTerminal(j, n.ID)
			if !ok {
				return nil
			}
			id := j.bound[n.ID]
			if id == "" || !a.has(id) {
				a.next++
				id = "p" + strconv.Itoa(a.next)
				r := settings.SavedPane{Kind: settings.LayoutTerminal, Share: j.key, SharePane: n.ID, ShareHost: j.st.HostName}
				pane := Pane{ID: id, Kind: KindWaiting, Title: p.Title, Becomes: r.Kind, Joined: j.key, From: j.st.HostName}
				pane.shell = p.Title
				a.st.Panes = append(a.st.Panes, pane)
				a.slots[id] = &slot{recipe: r}
				a.setWait(id, Waiting{Doing: a.doingOf(r, machines.Local)})
				waiting = append(waiting, id)
			} else {
				a.layout.Remove(id)
			}
			return &dock.Node{ID: id, Kind: dock.Item}
		}
		out := &dock.Node{Kind: n.Kind, Share: n.Share}
		for _, k := range n.Kids {
			if kid := walk(k); kid != nil {
				out.Kids = append(out.Kids, kid)
				if k.ID == n.Front {
					out.Front = kid.ID
				}
			}
		}
		switch {
		case len(out.Kids) == 0:
			return nil
		case len(out.Kids) == 1 && out.Kind != dock.Group:
			return out.Kids[0]
		}
		return out
	}
	// Kept open while its panes leave it for their places.
	a.keepWindow(win.id)
	tree := walk(&root)
	if tree == nil {
		return fmt.Errorf("%s shares no terminal to arrange", host)
	}
	// Beside what else the window holds, which keeps its place.
	w := a.layout.Window(win.id)
	switch {
	case w == nil:
		return errors.New("there is no window to arrange the panes in")
	case w.Root == nil:
		w.Root = tree
	default:
		w.Root = &dock.Node{Kind: dock.Row, Share: 0.5, Kids: []*dock.Node{w.Root, tree}}
	}
	a.layout.Mend(nil)
	log.Printf("arranged the panes of the share %s as the host has them", j.link.Shown())
	if f := frontOf(tree); f != "" {
		a.front(win)
		a.st.Focus = f
	}
	a.startSlots(waiting)
	return nil
}

// startJoinedSlot opens in waiting pane id the pane of a share joined
// that r keeps, while this kakel is in the share.
func (a *app) startJoinedSlot(id string, r settings.SavedPane, fail failure) {
	host := hostOr(r.ShareHost)
	j := a.joined[r.Share]
	if j != nil && j.st.HostName != "" {
		host = j.st.HostName
	}
	title := "Couldn't open it from " + host + "'s share"
	switch {
	case j == nil || j.stands == JoinedOver:
		fail(title, fmt.Errorf("join %s's share, then try again", host), false)
		return
	case j.stands != JoinedIn:
		fail(title, fmt.Errorf("not connected to %s's share now", host), false)
		return
	}
	if other := j.bound[r.SharePane]; other != "" && a.has(other) {
		fail(title, errors.New("it is open in another pane here"), false)
		return
	}
	failed := func(title string, err error) { fail(title, err, false) }
	if err := a.openJoinedPane(j, r.SharePane, Placement{Instead: id}, false, failed); err != nil {
		fail(title, err, false)
	}
}

// openSharedFolder opens the share key's folder in a Files pane here.
func (a *app) openSharedFolder(key string) error {
	j := a.joined[key]
	if j == nil {
		return errors.New("that share is no longer joined")
	}
	host := hostOr(j.st.HostName)
	if j.st.Files == guestconn.FilesNone || j.st.Folder == "" {
		return fmt.Errorf("%s shares no folder", host)
	}
	if j.folder == nil {
		j.folder = guestview.NewSharedFolder("kakel-share:"+j.key, j.st.Folder)
	}
	a.reachJoinedFolder(j)
	id, err := a.filePaneWith(machines.Local, a.sharedFolderOptions(j), a.asked(Placement{}))
	if err != nil {
		return err
	}
	a.setPane(id, func(p *Pane) { p.Joined, p.From = j.key, j.st.HostName })
	return nil
}

// sharedFolderOptions are what j's folder opens with: another person's
// files, so sandboxed as the page's are. They open in the file manager's
// own viewer, and leave only by Download, through the system's dialog.
// Nothing hands a file on to this computer's programs, its places or
// other file systems, and with Files: look nothing is changed.
func (a *app) sharedFolderOptions(j *joinedShare) filemanager.Options {
	j.lookOnly = j.st.Files != guestconn.FilesChange
	return filemanager.Options{
		FS: j.folder.FS(), Dir: "/", Top: "/", TopName: j.st.Folder, ReadOnly: j.lookOnly,
		Name: ProgramName, PrefsPath: fileManagerPrefs(), SystemFrame: a.st.SystemTitleBar,
		Sandboxed: true,
		Log:       func(line string) { log.Print(line) },
	}
}

// reachJoinedFolder asks the host for j's folder's channel, over the
// connection there is, where the folder has none over it.
func (a *app) reachJoinedFolder(j *joinedShare) {
	if j.folder == nil || j.s == nil || j.folderAt == j.gen {
		return
	}
	j.folderAt = j.gen
	j.folder.Asking()
	s, gen, ctx, f := j.s, j.gen, j.ctx, j.folder
	go func() {
		c, err := s.Files(ctx)
		post(a, func() {
			switch {
			case a.joined[j.key] != j || j.gen != gen || j.folder != f:
				if err == nil {
					_ = c.Close()
				}
			case err != nil:
				j.folderAt = 0
				f.Fail(err)
				log.Printf("couldn't reach the folder of the share %s: %v", j.link.Shown(), err)
			default:
				f.Set(c)
			}
		})
	}()
}

// shareHostOf is who shares the pane r keeps: as the share says now, or
// as it was saved.
func (a *app) shareHostOf(r settings.SavedPane) string {
	if j := a.joined[r.Share]; j != nil && j.st.HostName != "" {
		return j.st.HostName
	}
	return hostOr(r.ShareHost)
}

// joinedRecipe is how pane p, of a share joined, is opened again by a
// layout: from the share, while this kakel is in it. Its folder is the
// host's, which a layout does not keep.
func (a *app) joinedRecipe(p Pane) (settings.SavedPane, bool) {
	j, jp := a.joinedOf(p.ID)
	if j == nil || p.Kind != KindTerminal {
		return settings.SavedPane{}, false
	}
	r := settings.SavedPane{Kind: settings.LayoutTerminal, Share: j.key, SharePane: jp.host, ShareHost: j.st.HostName}
	if p.Named {
		r.Title = p.Title
	}
	return r, true
}
