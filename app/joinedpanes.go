package app

import (
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"path/filepath"
	"slices"
	"strconv"
	"time"

	"github.com/marrasen/gunim/filemanager"
	"github.com/marrasen/gunim/widget/dock"

	"github.com/marrasen/kakel/conf"
	"github.com/marrasen/kakel/guestconn"
	"github.com/marrasen/kakel/guestlook"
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

// isJoined reports whether pane id shows a pane of a share joined. Its
// program runs on the host's computer: nothing it says about folders
// names one here, and nothing of this computer's is handed to it.
func (a *app) isJoined(id string) bool {
	j, _ := a.joinedOf(id)
	return j != nil || a.isMachineSharePane(id)
}

// errJoinedFiles refuses files and images for a share's pane.
var errJoinedFiles = errors.New("this pane runs on the computer of the person who shared it, and kakel can't hand it files from this one. Use the share's folder or Files, where its card has one")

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
	if ms := a.machineShareOf(key); ms != nil {
		return a.openMachineShared(ms, hostID, at)
	}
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
	return a.openJoinedPane(j, hostID, a.asked(at), openFocused, nil)
}

// joinedOpening is what a pane of a share opened here does with the
// keyboard.
type joinedOpening uint8

const (
	// openFocused takes the keyboard, as a pane the user opened does.
	openFocused joinedOpening = iota
	// openQuiet leaves the keyboard, and the window in front, as they
	// are: a pane opened as a layout reaches it.
	openQuiet
	// openFollowing is openQuiet, but for a window whose keyboard is in
	// a pane of the same share: the keyboard moves to the new pane there,
	// as it follows the host.
	openFollowing
)

// openJoinedPane opens j's terminal hostID in a new pane here, where at
// says, with the keyboard as how says. Where it cannot be had, failed is
// told, and with none a toast says so.
func (a *app) openJoinedPane(j *joinedShare, hostID string, at Placement, how joinedOpening, failed func(title string, err error)) error {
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
			jp := &joinedPane{host: hostID, gen: gen}
			jp.sp.Store(sp)
			j.panes[id] = jp
			sh := screen.Open(sp, a.palette, a.joinedHooks(id))
			sh.Room = a.roomFor(j, jp)
			pane := Pane{ID: id, Title: p.Title, Joined: j.key, From: j.st.HostName, MaybeCommand: true}
			if how == openFocused {
				a.addPane(pane, sh, at)
			} else {
				a.addPaneQuietly(pane, sh, at)
				if w := a.ownerOf(id); how == openFollowing && w != nil {
					if _, ours := j.panes[a.focusIn(w)]; ours {
						a.setFocusIn(w, id)
					}
				}
			}
			a.tellJoinedShown(j)
		})
	}()
	return nil
}

// addPaneQuietly adds pane p where at says, leaving the window in front
// and the keyboard in each window as they are: but for the waiting pane
// at.Instead, whose keyboard p takes. The new pane comes to the front of
// its tabs.
func (a *app) addPaneQuietly(p Pane, sh *screen.Shell, at Placement) {
	cur := a.cur
	had := map[*ownWin]string{}
	for _, w := range a.liveWins() {
		had[w] = a.focusIn(w)
	}
	a.addPane(p, sh, at)
	if cur != nil && !cur.gone {
		a.front(cur)
	}
	for w, id := range had {
		switch {
		case id == at.Instead && at.Instead != "":
			if a.ownerOf(p.ID) == w {
				a.setFocusIn(w, p.ID)
			}
		case a.has(id):
			a.setFocusIn(w, id)
		}
	}
	if g := a.layout.GroupOf(p.ID); g != nil && g.Front != p.ID {
		a.layout.Show(p.ID)
	}
}

// joinedHooks are what a pane of a share joined tells the program.
// Nothing of the host's terminal acts on this machine, as the guest's
// page had it: a program there cannot put anything on the clipboard here
// (OSC 52), set the pane's title, which the host's share gives, or ring
// a notice when a command finishes, and the pane follows no links or
// paths, which are the host's machine's. Its output, its bell and its
// end are told as a local pane's are. What it holds is held to the
// page's most for a pane: its history, its images and its links.
func (a *app) joinedHooks(id string) screen.Hooks {
	h := a.hooks(id)
	h.Title, h.Clipboard, h.CommandDone = nil, nil, nil
	lines, images, links := guestview.PaneMost()
	h.Scrollback = min(screen.ScrollbackLines, lines)
	h.Images, h.Links = images, links
	return h
}

// roomFor is what pane jp of j does with the room it has here: it asks
// the host for that size, while this kakel sets the size. It is called
// on the window's goroutine.
func (a *app) roomFor(j *joinedShare, jp *joinedPane) func(cols, rows int) {
	return func(cols, rows int) {
		if cols <= 0 || rows <= 0 {
			return
		}
		jp.room.Store(uint64(cols)<<32 | uint64(rows))
		if sp := jp.sp.Load(); sp != nil && j.guestSizes.Load() {
			sp.Fit(cols, rows)
		}
	}
}

// fitJoined asks the host for the size each of j's panes here has room
// for, as this kakel comes to set their size.
func fitJoined(j *joinedShare) {
	if !j.guestSizes.Load() {
		return
	}
	for _, jp := range j.panes {
		if room, sp := jp.room.Load(), jp.sp.Load(); room != 0 && sp != nil {
			sp.Fit(int(room>>32), int(room&0xffffffff))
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
			if err := a.openJoinedPane(j, first, a.asked(Placement{}), openFocused, nil); err != nil {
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
	if len(j.st.Panes) == 0 {
		// The host's panes may come a moment after it lets this kakel
		// back in: it waits for them.
		return
	}
	if _, ok := sharedTerminal(j, jp.host); !ok {
		// Not shared any more: it says so.
		jp.gen = j.gen
		a.joinedPaneEnded(id)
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
		old := jp.sp.Load()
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
	jp.next = nil
	jp.sp.Store(sp)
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
		if sp := jp.sp.Load(); sp != nil {
			_ = sp.Close()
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
	if sp := jp.sp.Load(); sp != nil {
		_ = sp.Close()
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

// setFollowHost has the share key's panes follow the host, or no
// longer.
func (a *app) setFollowHost(key string, on bool) error {
	if ms := a.machineShareOf(key); ms != nil {
		return a.followMachine(ms, on)
	}
	j := a.joined[key]
	if j == nil {
		return errors.New("that share is no longer joined")
	}
	j.follows, j.told = on, ""
	if fj, jp := a.joinedOf(a.st.Focus); on && fj == j {
		// Turning it on is no pick of another pane: the pane with the
		// keyboard is where it was.
		j.told = jp.host
	}
	if on {
		a.followHost(j)
		if j.s != nil {
			j.s.Follow()
		}
	}
	return nil
}

// followHost brings the pane the host is in to the front of its tabs,
// opened here beside the share's other panes where it is not open. It
// takes the keyboard only in a window whose keyboard is in a pane of the
// same share, and never brings a window to the front: the user working
// in a pane of their own goes on working there.
func (a *app) followHost(j *joinedShare) {
	in := j.st.HostIn
	if _, ok := sharedTerminal(j, in); !ok || j.stands != JoinedIn {
		return
	}
	if id := j.bound[in]; id != "" {
		w := a.ownerOf(id)
		if w == nil {
			return
		}
		if mine := a.focusIn(w); mine != id {
			if _, ours := j.panes[mine]; ours {
				a.setFocusIn(w, id)
				if w == a.cur {
					j.told = in
				}
			}
		}
		if g := a.layout.GroupOf(id); g != nil && g.Front != id {
			a.layout.Show(id)
		}
		return
	}
	at := Placement{}
	if here := a.joinedHere(j); len(here) > 0 {
		if g := a.layout.GroupOf(here[0]); g != nil {
			at.Group = g.ID
		}
	}
	if err := a.openJoinedPane(j, in, a.asked(at), openFollowing, nil); err != nil {
		log.Printf("couldn't follow the host of the share %s: %v", j.link.Shown(), err)
	}
}

// arrangeLikeHost arranges the share key's panes in the window asked in
// as the host has them: those open here move there, and those not open
// open there, each in its place in the host's splits and tabs.
func (a *app) arrangeLikeHost(key string) error {
	if ms := a.machineShareOf(key); ms != nil {
		return a.arrangeLikeMachine(ms)
	}
	j := a.joined[key]
	if j == nil {
		return errors.New("that share is no longer joined")
	}
	host := hostOr(j.st.HostName)
	if j.stands != JoinedIn {
		return fmt.Errorf("not connected to %s's share now", host)
	}
	root := joinedTree(j.st)
	if root == nil {
		return fmt.Errorf("%s's share does not say how its panes stand", host)
	}
	// The host's tree, its terminals named by the panes here: open, or
	// waiting to open in their places, as a layout's panes do.
	var waiting []string
	err := a.arrangeAs(root, host, func(hostID string) string {
		p, ok := sharedTerminal(j, hostID)
		if !ok {
			return ""
		}
		id := j.bound[hostID]
		if id == "" || !a.has(id) {
			a.next++
			id = "p" + strconv.Itoa(a.next)
			r := settings.SavedPane{Kind: settings.LayoutTerminal, Share: j.key, SharePane: hostID, ShareHost: j.st.HostName}
			pane := Pane{ID: id, Kind: KindWaiting, Title: p.Title, Becomes: r.Kind, Joined: j.key, From: j.st.HostName}
			pane.shell = p.Title
			a.st.Panes = append(a.st.Panes, pane)
			a.slots[id] = &slot{recipe: r}
			a.setWait(id, Waiting{Doing: a.doingOf(r, machines.Local)})
			waiting = append(waiting, id)
		} else {
			a.layout.Remove(id)
		}
		return id
	})
	if err != nil {
		return err
	}
	log.Printf("arranged the panes of the share %s as the host has them", j.link.Shown())
	a.startSlots(waiting)
	return nil
}

// joinedTree is the host's windows as one tree, each window its own
// branch, side by side: nil where the share does not say how its panes
// stand.
func joinedTree(st guestconn.State) *dock.Node {
	wins := st.Windows
	if len(wins) == 0 && len(st.Layout) > 0 {
		wins = []guestconn.Window{{Layout: st.Layout}}
	}
	var roots []*dock.Node
	for _, w := range wins {
		var root *dock.Node
		if len(w.Layout) > 0 && json.Unmarshal(w.Layout, &root) == nil && root != nil {
			roots = append(roots, root)
		}
	}
	return guestlook.JoinWindows(roots...)
}

// arrangeAs puts the host's tree root in the window asked in, beside what
// else the window holds. item names the pane here that stands for each of
// the host's panes, taken out of where it stood, or "" for one that
// stands for none, which leaves its place out.
func (a *app) arrangeAs(root *dock.Node, host string, item func(hostID string) string) error {
	win := a.landsIn(Placement{Win: a.askedIn()})
	if win == nil {
		win = a.cur
	}
	if win == nil {
		return errors.New("there is no window to arrange the panes in")
	}
	var walk func(n *dock.Node) *dock.Node
	walk = func(n *dock.Node) *dock.Node {
		if n == nil {
			return nil
		}
		if n.Kind == dock.Item {
			id := item(n.ID)
			if id == "" {
				return nil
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
	tree := walk(root)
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
	if f := frontOf(tree); f != "" {
		a.front(win)
		a.st.Focus = f
	}
	return nil
}

// joinedWait is how long a layout's pane of a share waits for the share
// to be in, while it is on its way in or its connection is made again:
// as long as a connection to a machine is given (remote's dialTimeout).
var joinedWait = 20 * time.Second

// startJoinedSlot opens in waiting pane id the pane of a share joined
// that r keeps, while this kakel is in the share: a terminal of the
// host's, or the share's folder. One on its way in, or whose connection
// is made again, is waited for, for joinedWait.
func (a *app) startJoinedSlot(id string, r settings.SavedPane, still func() bool, fail failure) {
	a.startJoinedSlotOnce(id, r, still, fail, false)
}

func (a *app) startJoinedSlotOnce(id string, r settings.SavedPane, still func() bool, fail failure, waited bool) {
	if isMachineShareKey(r.Share) {
		a.startMachineSlot(id, r, still, fail, waited)
		return
	}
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
	case j.stands != JoinedIn && !waited:
		a.whenJoinedIn(j, func() {
			if still() {
				a.startJoinedSlotOnce(id, r, still, fail, true)
			}
		})
		return
	case j.stands != JoinedIn:
		fail(title, fmt.Errorf("not connected to %s's share now", host), false)
		return
	}
	if r.Kind == settings.LayoutFiles {
		if err := a.openSharedFolderAt(r.Share, Placement{Instead: id}); err != nil {
			fail(title, err, false)
		}
		return
	}
	if other := j.bound[r.SharePane]; other != "" && a.has(other) {
		fail(title, errors.New("it is open in another pane here"), false)
		return
	}
	failed := func(title string, err error) { fail(title, err, false) }
	if err := a.openJoinedPane(j, r.SharePane, Placement{Instead: id}, openQuiet, failed); err != nil {
		fail(title, err, false)
	}
}

// whenJoinedIn runs then once j is in, or is over, or joinedWait has
// passed, whichever comes first, on the program's goroutine.
func (a *app) whenJoinedIn(j *joinedShare, then func()) {
	done := false
	var run func()
	run = func() {
		if !done {
			done = true
			// Run by the clock, it waits for j no more.
			j.waits = slices.DeleteFunc(j.waits, func(f *func()) bool { return f == &run })
			then()
		}
	}
	j.waits = append(j.waits, &run)
	time.AfterFunc(joinedWait, func() { post(a, run) })
}

// runJoinedWaits runs what waits for j to be in or over.
func (a *app) runJoinedWaits(j *joinedShare) {
	waits := j.waits
	j.waits = nil
	for _, f := range waits {
		(*f)()
	}
}

// openSharedFolder opens the share key's folder in a Files pane here.
func (a *app) openSharedFolder(key string) error {
	return a.openSharedFolderAt(key, a.asked(Placement{}))
}

// openSharedFolderAt opens the share key's folder in a Files pane, where
// at says.
func (a *app) openSharedFolderAt(key string, at Placement) error {
	if ms := a.machineShareOf(key); ms != nil {
		return a.openMachineFolderAt(ms, at)
	}
	j := a.joined[key]
	if j == nil {
		return errors.New("that share is no longer joined")
	}
	host := hostOr(j.st.HostName)
	if j.st.Files == guestconn.FilesNone || j.st.Folder == "" {
		return fmt.Errorf("%s shares no folder", host)
	}
	if j.folder == nil {
		j.folder = guestview.NewSharedFolder(sharedFolderFS+j.key, j.st.Folder)
	}
	a.reachJoinedFolder(j)
	id, err := a.filePaneWith(machines.Local, a.sharedFolderOptions(j), at)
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
// other file systems, and with Files: look nothing is changed. Its
// settings are kept apart from the user's own file manager's.
func (a *app) sharedFolderOptions(j *joinedShare) filemanager.Options {
	j.lookOnly = j.st.Files != guestconn.FilesChange
	return filemanager.Options{
		FS: j.folder.FS(), Dir: "/", Top: "/", TopName: j.st.Folder, ReadOnly: j.lookOnly,
		Name: ProgramName, PrefsPath: guestFilesPrefs(), SystemFrame: a.st.SystemTitleBar,
		Sandboxed: true,
		Log:       func(line string) { log.Print(line) },
	}
}

// guestFilesPrefs is the file the Files panes of the shares joined keep
// their settings in: their own, apart from kakel's file manager's.
func guestFilesPrefs() string {
	dir, err := conf.Dir()
	if err != nil {
		return ""
	}
	return filepath.Join(dir, "guest-files.json")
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
	if ms := a.machineShareOf(r.Share); ms != nil {
		return a.machineShareHost(ms)
	}
	if j := a.joined[r.Share]; j != nil && j.st.HostName != "" {
		return j.st.HostName
	}
	return hostOr(r.ShareHost)
}

// joinedRecipe is how pane p, of a share joined, is opened again by a
// layout: from the share, while this kakel is in it. A terminal is the
// host's pane, and a Files pane the share's folder.
func (a *app) joinedRecipe(p Pane) (settings.SavedPane, bool) {
	j := a.joined[p.Joined]
	if j == nil {
		return settings.SavedPane{}, false
	}
	switch p.Kind {
	case KindFileManager:
		return settings.SavedPane{Kind: settings.LayoutFiles, Share: j.key, ShareHost: j.st.HostName}, true
	case KindTerminal:
	default:
		return settings.SavedPane{}, false
	}
	jp := j.panes[p.ID]
	if jp == nil {
		return settings.SavedPane{}, false
	}
	r := settings.SavedPane{Kind: settings.LayoutTerminal, Share: j.key, SharePane: jp.host, ShareHost: j.st.HostName}
	if p.Named {
		r.Title = p.Title
	}
	return r, true
}
