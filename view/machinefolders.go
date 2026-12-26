package view

import (
	"math"
	"slices"
	"strconv"
	"strings"

	"github.com/marrasen/gunim"
	"github.com/marrasen/gunim/access"
	"github.com/marrasen/gunim/anim"
	"github.com/marrasen/gunim/geom"
	"github.com/marrasen/gunim/icon"
	"github.com/marrasen/gunim/input"
	"github.com/marrasen/gunim/paint"
	"github.com/marrasen/gunim/text"
	"github.com/marrasen/gunim/theme"
	"github.com/marrasen/gunim/widget"

	"github.com/marrasen/kakel/look"
	"github.com/marrasen/kakel/machines"
	"github.com/marrasen/kakel/remote"
	"github.com/marrasen/kakel/settings"
)

// The Machines pane's folders. The cards stand in groups: a fixed section's, as this computer's, or a folder's,
// which opens and shuts, its folders inside it set in under its own cards. Wide, a rail down the left picks what
// the cards show: every machine, those connected, the jump hosts, or one folder. A saved server that another goes
// through stands small, as a line, in the group it is in, while nothing is open on it.

// What the rail shows, as kept in settings.MachineFolders.Picked: one of these, or railFolder and a folder's ID.
const (
	railAll       = "all"
	railConnected = "connected"
	railJumps     = "jumps"
	railUnfiled   = "unfiled"
	railFolder    = "folder:"
)

// The keys of the groups that are not folders. A folder's group is railFolder and its ID.
const (
	groupHere      = "sec:here"
	groupShared    = "sec:shared"
	groupKakels    = "sec:kakels"
	groupLeft      = "sec:left"
	groupUnfiled   = "sec:unfiled"
	groupQuick     = "sec:quick"
	groupConnected = "sec:connected"
	groupJumps     = "sec:jumps"
)

// gridGroup is one group of cards: a caption or a folder's heading, then its small cards, then its cards.
type gridGroup struct {
	key string
	// folder is the folder's ID, "" for a fixed section, title what its heading says, and depth how far it is set
	// in. open says its cards show: a folder shut shows only its heading.
	folder, title string
	depth         int
	open          bool
	// count is how many saved servers are in a folder, at any depth, and on how many of them are connected.
	count, on int
	// small are the cards drawn as a line, and cards the rest, in order.
	small, cards []machines.ID
}

// outlineIn is what the groups are worked out from.
type outlineIn struct {
	scope   string
	folders settings.MachineFolders
	saved   []remote.Host
	// ms are the machines, in the order their rows came, info what each card shows, and busy those with something
	// open on them.
	ms   []machines.ID
	info map[machines.ID]cardInfo
	busy map[machines.ID]bool
	// found are the machines the search finds, nil while nothing is searched for, and every says to list every
	// folder, shut or not, as the rail does.
	found map[machines.ID]bool
	every bool
}

// pickedFolder is the folder the cards show, "" when they show no one folder.
func (s *serverCards) pickedFolder() string {
	if id, ok := strings.CutPrefix(s.scope(), railFolder); ok {
		return id
	}
	return ""
}

// isOn reports whether a card's machine is connected, being connected to, or held open for others to go through.
func isOn(c cardInfo) bool {
	return c.state == cardConnected || c.state == cardDialing || c.hopOnly
}

// jumpHosts are the saved servers another saved server goes through.
func jumpHosts(saved []remote.Host) map[machines.ID]bool {
	out := map[machines.ID]bool{}
	for _, h := range saved {
		if h.Via != "" {
			out[machines.ID(h.Via)] = true
		}
	}
	return out
}

// outline works out the groups for in.scope, in the order they show, each folder's folders after its cards.
func outline(in outlineIn) []gridGroup {
	saved := map[machines.ID]bool{}
	for _, h := range in.saved {
		saved[machines.ID(h.ID)] = true
	}
	jumps := jumpHosts(in.saved)
	shown := func(m machines.ID) bool { return in.found == nil || in.found[m] }
	folderOf := func(m machines.ID) string {
		id := in.folders.In[string(m)]
		if _, ok := in.folders.Folder(id); !ok {
			return ""
		}
		return id
	}
	// A kakel of the network with a folder, as a saved kakel moved to
	// its card keeps (#360), is filed there like a saved server, and not
	// under YOUR COMPUTERS.
	filedKakel := func(m machines.ID) bool {
		return m.IsNetKakel() && in.info[m].section == sectionKakels && folderOf(m) != ""
	}
	for _, m := range in.ms {
		if filedKakel(m) {
			saved[m] = true
		}
	}
	small := func(m machines.ID) bool {
		if !saved[m] || in.busy[m] {
			return false
		}
		switch in.folders.Size[string(m)] {
		case settings.SizeSmall:
			return true
		case settings.SizeFull:
			return false
		}
		return jumps[m]
	}
	// flat is one group of every machine shown that is, all full size.
	flat := func(key, title string, is func(machines.ID) bool) []gridGroup {
		g := gridGroup{key: key, title: title, open: true}
		for _, m := range in.ms {
			if is(m) && shown(m) {
				g.cards = append(g.cards, m)
			}
		}
		if len(g.cards) == 0 {
			return nil
		}
		return []gridGroup{g}
	}
	fill := func(g *gridGroup, is func(machines.ID) bool) {
		for _, m := range in.ms {
			if !is(m) || !shown(m) {
				continue
			}
			if small(m) {
				g.small = append(g.small, m)
			} else {
				g.cards = append(g.cards, m)
			}
		}
	}
	unfiled := func() []gridGroup {
		title := "SAVED"
		if len(in.folders.Folders) > 0 {
			title = "NOT IN A FOLDER"
		}
		g := gridGroup{key: groupUnfiled, title: title, open: true}
		fill(&g, func(m machines.ID) bool { return saved[m] && folderOf(m) == "" })
		if len(g.small)+len(g.cards) == 0 {
			return nil
		}
		return []gridGroup{g}
	}
	// tree is the folder id's group and those of the folders in it, at depth.
	var tree func(id, title string, depth int) []gridGroup
	tree = func(id, title string, depth int) []gridGroup {
		g := gridGroup{key: railFolder + id, folder: id, title: title, depth: depth}
		g.open = in.found != nil || !slices.Contains(in.folders.Shut, id)
		listed := g.open || in.every
		for _, m := range in.ms {
			if saved[m] && in.folders.Within(folderOf(m), id) && folderOf(m) != "" {
				g.count++
				if isOn(in.info[m]) {
					g.on++
				}
			}
		}
		var inside []gridGroup
		for _, d := range in.folders.Folders {
			if d.Parent == id {
				inside = append(inside, tree(d.ID, d.Name, depth+1)...)
			}
		}
		if g.open {
			fill(&g, func(m machines.ID) bool { return saved[m] && folderOf(m) == id })
		}
		if in.found != nil && len(g.small)+len(g.cards)+len(inside) == 0 {
			// Searching, a folder with nothing found in it goes.
			return nil
		}
		out := []gridGroup{g}
		if listed {
			out = append(out, inside...)
		}
		return out
	}
	switch {
	case in.scope == railConnected:
		return flat(groupConnected, "CONNECTED", func(m machines.ID) bool {
			c := in.info[m]
			return m != machines.Local && (isOn(c) || c.state == cardLost)
		})
	case in.scope == railJumps:
		return flat(groupJumps, "JUMP HOSTS", func(m machines.ID) bool {
			return saved[m] && (jumps[m] || in.folders.Size[string(m)] == settings.SizeSmall)
		})
	case in.scope == railUnfiled:
		return unfiled()
	case strings.HasPrefix(in.scope, railFolder):
		id := strings.TrimPrefix(in.scope, railFolder)
		if _, ok := in.folders.Folder(id); ok {
			return tree(id, folderPath(in.folders, id), 0)
		}
	}
	var out []gridGroup
	out = append(out, flat(groupHere, "THIS COMPUTER", func(m machines.ID) bool { return in.info[m].section == sectionHere })...)
	out = append(out, flat(groupShared, "SHARED WITH YOU", func(m machines.ID) bool { return in.info[m].section == sectionShared })...)
	out = append(out, kakelsFirst(flat(groupKakels, "YOUR COMPUTERS", func(m machines.ID) bool { return in.info[m].section == sectionKakels && !filedKakel(m) }))...)
	out = append(out, flat(groupLeft, "LEFT BY REMOVED KAKELS", func(m machines.ID) bool { return in.info[m].section == sectionLeft })...)
	for _, d := range in.folders.Folders {
		if d.Parent == "" {
			out = append(out, tree(d.ID, d.Name, 0)...)
		}
	}
	out = append(out, unfiled()...)
	out = append(out, flat(groupQuick, "NOT SAVED", func(m machines.ID) bool {
		s := in.info[m].section
		return !saved[m] && s != sectionHere && s != sectionShared && s != sectionKakels && s != sectionLeft
	})...)
	return out
}

// kakelsFirst puts, in the YOUR COMPUTERS group, each machine a kakel shows
// right after that kakel's card, and those of a kakel with no card last.
func kakelsFirst(gs []gridGroup) []gridGroup {
	for i := range gs {
		var order []machines.ID
		placed := map[machines.ID]bool{}
		for _, m := range gs[i].cards {
			if _, _, shown := m.Shown(); shown {
				continue
			}
			order = append(order, m)
			placed[m] = true
			device, ok := m.NetDevice()
			if !ok {
				continue
			}
			for _, o := range gs[i].cards {
				if d, _, shown := o.Shown(); shown && d == device {
					order = append(order, o)
					placed[o] = true
				}
			}
		}
		for _, m := range gs[i].cards {
			if !placed[m] {
				order = append(order, m)
			}
		}
		gs[i].cards = order
	}
	return gs
}

// folderPath is the folder id's name after the names of the folders it is in.
func folderPath(f settings.MachineFolders, id string) string {
	var names []string
	for range len(f.Folders) {
		d, ok := f.Folder(id)
		if !ok {
			break
		}
		names = append([]string{d.Name}, names...)
		id = d.Parent
	}
	return strings.Join(names, " › ")
}

// folderDetail says how many machines a folder holds and how many are on.
func folderDetail(count, on int) string {
	s := strconv.Itoa(count) + " machines"
	if count == 1 {
		s = "1 machine"
	}
	if on > 0 {
		s += " · " + strconv.Itoa(on) + " on"
	}
	return s
}

// Group headings' sizes: a caption's height, a folder's, how far each level of folder sets its group in, and the
// size of a folder's chevron.
const (
	captionHeight = 26
	folderHeight  = 36
	folderIndent  = 20
	folderChevron = 14
)

// groupHead is a group's heading: a caption, as THIS COMPUTER, or a folder's line, with a chevron that turns as it
// opens and shuts, its name, how many machines it holds, and a ⋯ for its menu. A folder's heading takes the
// keyboard: Enter, Space, Right and Left open and shut it.
type groupHead struct {
	anim.Group
	s    *serverCards
	g    gridGroup
	more *widget.IconButton
	keys widget.ActKey
	// turn is how far the chevron has turned open, shown how far the heading has faded in, and hover and ring how
	// lit it is under the pointer and with the keyboard.
	turn, shown, hover, ring *anim.Float
	// drop is how far the group rings, for a drag that would land in it, and away how far the heading dims while it
	// is dragged; drag is a press on it, which a move starts dragging.
	drop, away *anim.Float
	drag       dragFrom
	// at is where it stands, sliding to where the grid puts it, size its size as last laid out, and moreX where
	// its ⋯ starts.
	at    *anim.Point
	size  geom.Size
	moreX float32
	// menu is its menu while it is open, popup the menu's popup, and back what had the keyboard before.
	menu  *widget.Menu
	popup *gunim.Popup
	back  gunim.Node
}

func newGroupHead(s *serverCards, g gridGroup) *groupHead {
	h := &groupHead{s: s, g: g, turn: anim.NewFloat(anim.OnOff(g.open)), shown: anim.NewFloat(0),
		hover: anim.NewFloat(0), ring: anim.NewFloat(0), drop: anim.NewFloat(0), away: anim.NewFloat(0)}
	h.Add(h.turn, h.shown, h.hover, h.ring, h.drop, h.away)
	if g.folder != "" {
		h.more = widget.NewIconButton(icon.Ellipsis, "Folder menu")
		h.more.OnClick = func(u *gunim.UI) gunim.Intent {
			h.s.w.openFolderMenu(h, u)
			return nil
		}
	}
	return h
}

// set shows g, the chevron turning to how open it is now.
func (h *groupHead) set(g gridGroup, th *theme.Live) {
	h.g = g
	if to := anim.OnOff(g.open); h.turn.Target() != to {
		h.turn.Animate(to, widget.Settle.Get(th))
	}
}

// Transition implements [gunim.Transitioner]: a heading fades in as it comes, and out where it stood as it goes.
func (h *groupHead) Transition(p gunim.Presence, f gunim.Frame) bool {
	to := float32(1)
	if p == gunim.Exiting {
		to = 0
	}
	h.shown.Animate(to, widget.Settle.Get(f.Theme))
	return !h.shown.Active()
}

// placeAt moves the heading to pt: at once the first time, sliding after.
func (h *groupHead) placeAt(pt geom.Point, f gunim.Frame) {
	if h.at == nil {
		h.at = anim.NewPoint(pt)
		h.Add(h.at)
		return
	}
	h.at.Animate(pt, widget.Settle.Get(f.Theme))
}

// Children implements [gunim.Composite]: a folder's ⋯.
func (h *groupHead) Children() []gunim.Node {
	if h.more == nil {
		return nil
	}
	return []gunim.Node{h.more}
}

// Focusable implements [gunim.Focusable]: a folder's heading takes the keyboard.
func (h *groupHead) Focusable() bool { return h.g.folder != "" }

// Layout implements [gunim.Node]: as wide as it is let be, and a caption's or a folder's height.
func (h *groupHead) Layout(c gunim.Constraints, _ gunim.Frame, kids gunim.Children) geom.Size {
	height := float32(captionHeight)
	if h.g.folder != "" {
		height = folderHeight
	}
	if h.more != nil {
		k := kids.Of(h.more)
		s := k.Layout(gunim.Constraints{Max: geom.Sz(c.Max.W, height)})
		h.moreX = c.Max.W - s.W - 4
		k.Place(geom.Pt(h.moreX, (height-s.H)/2))
	}
	h.size = geom.Sz(c.Max.W, height)
	return h.size
}

// Paint implements [gunim.Node].
func (h *groupHead) Paint(p *paint.Painter, f gunim.Frame, box geom.Size, kids gunim.Children) {
	th := f.Theme
	r := geom.Rect{Max: box.Point()}
	if t := h.shown.Value() * (1 - 0.6*min(max(h.away.Value(), 0), 1)); t < 1 {
		defer p.Layer(paint.LayerOpts{Bounds: r.Inset(geom.Uniform(-4)), Opacity: max(t, 0)})()
	}
	faint := look.Faint.Get(th)
	if h.g.folder == "" {
		run := text.Default().Shape(h.g.title, widget.CaptionSize.Get(th))
		run.Paint(p, geom.Pt(2, (box.H-run.Height())/2), faint)
		return
	}
	if t := h.hover.Value(); t > 0.01 {
		c := widget.RowHover.Get(th)
		c.A = uint8(float32(c.A) * min(t, 1))
		p.RRect(r, 8, paint.Solid(c))
	}
	mid := box.H / 2
	centre := geom.Pt(8+folderChevron/2, mid)
	func() {
		turn := 1 - min(max(h.turn.Value(), 0), 1)
		defer p.Push(paint.Rotate(-math.Pi/2*turn, centre))()
		widget.PaintIcon(p, th, icon.ChevronDown, geom.Rc(centre.X-folderChevron/2, mid-folderChevron/2, folderChevron, folderChevron), faint)
	}()
	x := float32(8 + folderChevron + 8)
	side := float32(18)
	folder := widget.Accent.Get(th)
	if h.turn.Value() > 0.5 {
		widget.PaintIcon(p, th, icon.FolderOpen, geom.Rc(x, mid-side/2, side, side), folder)
	} else {
		widget.PaintIcon(p, th, icon.Folder, geom.Rc(x, mid-side/2, side, side), folder)
	}
	x += side + 8
	right := box.W - 8
	if h.more != nil {
		right = h.moreX - 8
	}
	detail := text.Default().Shape(folderDetail(h.g.count, h.g.on), widget.CaptionSize.Get(th))
	if detail.Advance < (right-x)/2 {
		right -= detail.Advance
		ink := faint
		if h.g.on > 0 {
			ink = widget.ToastSuccessInk.Get(th)
		}
		detail.Paint(p, geom.Pt(right, (box.H-detail.Height())/2), ink)
		right -= 12
	}
	name := text.GoSans(true, false).Shape(h.g.title, 14)
	name.PaintFaded(p, geom.Pt(x, (box.H-name.Height())/2), widget.Ink.Get(th), max(0, right-x), widget.TextFade.Get(th))
	if t := h.ring.Value(); t > 0.01 {
		c := widget.Accent.Get(th)
		c.A = uint8(float32(c.A) * min(t, 1))
		p.RRectStroke(r.Inset(geom.Uniform(1)), 8, paint.Fill{}, paint.Stroke{Width: 1.5, Color: c})
	}
	if h.more != nil {
		kids.Of(h.more).Paint(p)
	}
}

// Access implements [gunim.Accessible]: a folder reads as a button that opens and shuts, at its depth; a caption
// as a heading.
func (h *groupHead) Access() access.Info {
	if h.g.folder == "" {
		return access.Info{Role: access.RoleHeading, Name: h.g.title}
	}
	st := access.StateExpandable
	if h.g.open {
		st |= access.StateExpanded
	}
	return access.Info{Role: access.RoleButton, Name: h.g.title, Description: folderDetail(h.g.count, h.g.on),
		State: st, Level: h.g.depth + 1, Actions: []string{access.ActionPress}}
}

// AccessAct implements [gunim.AccessActor]: a press opens or shuts a folder.
func (h *groupHead) AccessAct(req access.Request, u *gunim.UI) bool {
	if h.g.folder == "" || req.Action != access.ActionPress {
		return false
	}
	h.toggle(u)
	return true
}

// toggle opens a shut folder, and shuts an open one.
func (h *groupHead) toggle(u *gunim.UI) {
	h.s.w.shutFolder(h.g.folder, h.g.open, u)
}

// Handle implements [gunim.Handler].
func (h *groupHead) Handle(e input.Event, u *gunim.UI) bool {
	if h.g.folder == "" {
		return false
	}
	if _, press := e.(input.KeyPress); !press || h.menu == nil {
		if act, took := actKey(&h.keys, e, input.ModControl|input.ModAlt|input.ModSuper|input.ModShift); took {
			if act && h.menu == nil {
				h.toggle(u)
			}
			return true
		}
	}
	switch e := e.(type) {
	case input.PointerEnter:
		h.hover.Animate(1, widget.Quick.Get(u.Theme()))
	case input.PointerLeave:
		h.hover.Animate(0, widget.Settle.Get(u.Theme()))
	case input.PointerDown:
		if e.Button != input.ButtonPrimary {
			// Another button lets go of a press that might have dragged: its release may go elsewhere.
			h.drag = dragFrom{}
		}
		if e.Button == input.ButtonSecondary {
			u.Focus(h)
			h.s.w.openFolderMenu(h, u)
			return true
		}
		if e.Button != input.ButtonPrimary {
			return false
		}
		h.keys.Drop()
		u.Focus(h)
		h.drag.press(e.Pos)
		return true
	case input.PointerMove:
		if h.drag.starts(e.Pos) {
			h.carry(u)
			return true
		}
		return false
	case input.PointerUp:
		// A press let go without a drag is a click.
		if h.drag.down && !h.drag.on && e.Button == input.ButtonPrimary {
			h.toggle(u)
		}
		h.drag.down = false
		return true
	case input.DragEnd:
		h.drag = dragFrom{}
		h.away.Animate(0, widget.Settle.Get(u.Theme()))
		return true
	case input.FocusGained:
		h.ring.Animate(1, widget.Quick.Get(u.Theme()))
	case input.FocusLost:
		h.ring.Animate(0, widget.Settle.Get(u.Theme()))
	case input.KeyPress:
		if h.menu != nil {
			if e.Key == input.KeyEscape || e.Key == input.KeyTab {
				h.closeMenu(u)
				return true
			}
			return h.menu.Key(e, u)
		}
		return h.key(e, u)
	}
	return false
}

// key is a folder heading's answer to a key: Right opens it and Left shuts it, F2 renames it, N makes a folder in
// it, Delete removes it, M moves it, Alt+Up and Alt+Down move it among the folders beside it, Alt+Left out of the
// folder it is in, and the menu key or Shift+F10 opens its menu. Up and Down go to what is above and below.
func (h *groupHead) key(e input.KeyPress, u *gunim.UI) bool {
	w, id := h.s.w, h.g.folder
	if e.Key == input.KeyMenu || e.Key == input.KeyF10 && e.Mods == input.ModShift {
		w.openFolderMenu(h, u)
		return true
	}
	if e.Mods == input.ModAlt {
		switch e.Key {
		case input.KeyUp:
			w.stepFolder(id, -1, u)
		case input.KeyDown:
			w.stepFolder(id, 1, u)
		case input.KeyLeft:
			w.outOfFolder(id, u)
		default:
			return false
		}
		return true
	}
	if e.Mods != 0 {
		return false
	}
	switch e.Key {
	case input.KeyRight:
		if !h.g.open {
			h.toggle(u)
		}
	case input.KeyLeft:
		if h.g.open {
			h.toggle(u)
		}
	case input.KeyUp, input.KeyDown:
		h.s.move(h, e.Key, u)
	case input.KeyF2:
		w.renameFolderDialog(id, u)
	case input.KeyN:
		w.newFolderDialog(id, nil, u)
	case input.KeyDelete:
		w.removeFolder(id, u)
	case input.KeyM:
		lines, acts := w.folderMoveMenu(id)
		w.showHeadMenu(h, lines, acts, u)
	default:
		return false
	}
	return true
}

// closeMenu closes the heading's menu, and gives the keyboard back.
func (h *groupHead) closeMenu(u *gunim.UI) {
	if h.popup == nil {
		return
	}
	h.popup.Close()
	h.popup, h.menu = nil, nil
	if h.back != nil {
		u.Focus(h.back)
		h.back = nil
	}
}
