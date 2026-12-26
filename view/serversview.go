package view

import (
	"slices"
	"strconv"
	"strings"

	"github.com/marrasen/kakel/app"
	"github.com/marrasen/kakel/look"
	"github.com/marrasen/kakel/machines"

	"github.com/marrasen/gunim"
	"github.com/marrasen/gunim/anim"
	"github.com/marrasen/gunim/geom"
	"github.com/marrasen/gunim/icon"
	gi "github.com/marrasen/gunim/input"
	"github.com/marrasen/gunim/paint"
	"github.com/marrasen/gunim/widget"
)

// The Machines pane: every machine kakel knows, with how its connection
// is doing, and under each what is open on it in every window, with
// Quick Connect, Add Server and Connect to Another kakel along the top. It is
// what the sidebar was, in a tab of its own. A pane's row in another
// window says so, and a click there brings that window to the front.

// serversPane holds the machines' cards, which are the window's: their
// rows are the ones the keys and menus of the list work on. Along the
// top are its title, a field that finds a machine as it is typed and
// connects to one typed as user@host, and Add, whose menu adds a
// server, connects to one, or to a window, or reads the SSH config.
type serversPane struct {
	anim.Group
	w      *Window
	head   *widget.Label
	search *widget.TextField
	add    *widget.MenuButton
	// gear opens the Settings pane.
	gear *widget.IconButton
	// headShown says the title has room beside the field.
	headShown bool
	body      *widget.Scroll
	// rail picks what the cards show, while the pane is wide, and railIn is how far it has slid in, 0 to 1.
	rail   *machineRail
	railIn *anim.Float
	slot   *railSlot
	// foot says how the network's sync stands, while in one.
	foot *syncStrip
}

// railSlot holds the Machines pane's rail while it shows, so that slid out it is out of reach of Tab and a screen
// reader. It stands before the cards, for Tab to reach the rail first.
type railSlot struct{ p *serversPane }

// Layout implements [gunim.Node]: the rail, built as it starts to show and dropped once it has slid out.
func (s *railSlot) Layout(c gunim.Constraints, _ gunim.Frame, kids gunim.Children) geom.Size {
	menu := s.p.rail.menu
	rail := kids.Of(menu)
	shows := s.p.w.cards.wide || s.p.railIn.Value() > 0.01
	switch {
	case shows && rail.Node() == nil:
		rail = kids.Build(menu)
	case !shows && rail.Node() != nil:
		kids.Drop(menu)
		return c.Max
	}
	if rail.Node() != nil {
		rail.Layout(gunim.Tight(c.Max))
		rail.Place(geom.Point{})
	}
	return c.Max
}

// Handle implements [gunim.Handler]: the keys that change the folders, which the rail's tree leaves.
func (s *railSlot) Handle(e gi.Event, u *gunim.UI) bool {
	k, ok := e.(gi.KeyPress)
	return ok && s.p.rail.key(k, u)
}

// KeyFirst implements [gunim.KeyFirst].
func (s *railSlot) KeyFirst(e gi.KeyPress, u *gunim.UI) bool { return s.p.rail.keyFirst(e, u) }

// Paint implements [gunim.Node].
func (s *railSlot) Paint(pt *paint.Painter, _ gunim.Frame, _ geom.Size, kids gunim.Children) {
	for k := range kids.All {
		k.Paint(pt)
	}
}

// addItems are the Add menu's lines, and addCommands what each runs.
var (
	addItems = []widget.MenuItem{
		{Label: "Add Server…", Icon: icon.Server},
		{Label: "Quick Connect…", Icon: icon.Zap},
		{Label: "Connect to Another kakel…", Icon: icon.Plug},
		{Label: "Import from SSH Config", Icon: icon.FileInput},
		{Label: "New Folder…", Icon: icon.FolderPlus, Break: true},
	}
	addCommands = []string{"server.add", "server.connect", "serve.attach", "server.import", "machines.newFolder"}
)

func newServersPane(w *Window) *serversPane {
	p := &serversPane{
		w:      w,
		head:   widget.NewLabel("Machines"),
		search: widget.NewTextField(),
		add:    widget.NewMenuButton("Add", addItems),
		gear:   widget.NewIconButton(icon.Settings, "Settings (Ctrl+,)"),
	}
	p.gear.OnClick = func(u *gunim.UI) gunim.Intent { w.run("app.settings", u); return nil }
	p.head.Size = widget.DialogTitleSize
	p.search.Icon = icon.Search
	p.search.Placeholder = "Find a machine, or user@host  ( / )"
	p.search.OnChange = func(text string, u *gunim.UI) gunim.Intent { w.cards.find(text, u); return nil }
	p.add.Icon = icon.Plus
	p.add.OnPick = func(i int, u *gunim.UI) gunim.Intent {
		if addCommands[i] == "machines.newFolder" {
			w.newFolderDialog(w.cards.pickedFolder(), nil, u)
			return nil
		}
		w.run(addCommands[i], u)
		return nil
	}
	p.body = widget.NewScroll(w.cards.grid)
	p.rail = newMachineRail(w)
	p.railIn = anim.NewFloat(0)
	p.Add(p.railIn)
	p.slot = &railSlot{p: p}
	p.foot = newSyncStrip()
	return p
}

// Handle implements [gunim.Handler]: the keyboard coming into the pane
// makes it the one in front, and a press on its empty room gives it the
// keyboard, on the row it would have, as a press in a terminal does.
func (p *serversPane) Handle(e gi.Event, u *gunim.UI) bool {
	inSearch := u.Focused() == gunim.Node(p.search)
	switch e := e.(type) {
	case gi.FocusEntered:
		p.w.entered(p.w.paneOfKind(app.KindServers), u)
	case gi.PointerDown:
		if e.Button != gi.ButtonPrimary {
			return false
		}
		// On a card's room, that card; on the pane's, the row the pane
		// would give the keyboard to.
		pane, _ := u.Bounds(p)
		if head := p.w.cards.at(e.Pos.Add(pane.Min), u); head != nil {
			u.Focus(head)
			return true
		}
		if row := p.w.serversRow(u); row != nil {
			u.Focus(row)
			return true
		}
	case gi.TextInput:
		// / finds, from anywhere in the pane.
		if e.Text == "/" && !inSearch {
			u.Focus(p.search)
			return true
		}
	case gi.KeyPress:
		switch {
		case inSearch && (e.Key == gi.KeyDown || e.Key == gi.KeyEnter || e.Key == gi.KeyKPEnter):
			// To the first machine found; Enter with none found connects
			// to what was typed, when it reads as an address.
			if n := p.w.cards.first(); n != nil {
				u.Focus(n)
				return true
			}
			if text := strings.TrimSpace(p.search.Text()); e.Key != gi.KeyDown && looksLikeHost(text) {
				u.Send(p.w, app.ConnectTo{Target: text})
				return true
			}
		case inSearch && e.Key == gi.KeyEscape && p.search.Text() != "":
			p.search.SetText("", nil)
			p.w.cards.find("", u)
			return true
		}
	}
	return false
}

// Children implements [gunim.Composite].
func (p *serversPane) Children() []gunim.Node {
	return []gunim.Node{p.head, p.search, p.add, p.gear, p.slot, p.body, p.foot}
}

// Layout implements [gunim.Node]: the title, the field and Add along
// the top, the cards under them, and the sync strip at the foot, sliding
// up as it comes in.
func (p *serversPane) Layout(c gunim.Constraints, f gunim.Frame, kids gunim.Children) geom.Size {
	const pad, top, gap = 16, 60, 10
	head, search, add, gear, slot, body, foot := kids.At(0), kids.At(1), kids.At(2), kids.At(3), kids.At(4), kids.At(5), kids.At(6)
	gs := gear.Layout(gunim.Constraints{Max: geom.Sz(c.Max.W, top)})
	gx := c.Max.W - pad - gs.W
	gear.Place(geom.Pt(gx, (top-gs.H)/2))
	as := add.Layout(gunim.Constraints{Max: geom.Sz(c.Max.W, top)})
	x := gx - gap/2 - as.W
	add.Place(geom.Pt(x, (top-as.H)/2))
	hs := head.Layout(gunim.Constraints{Max: geom.Sz(c.Max.W, top)})
	// The field takes what is left, up to a comfortable width; the
	// title shows where it still fits beside it.
	p.headShown = c.Max.W >= compactBelow && x-gap-pad-hs.W-gap >= 160
	left := float32(pad)
	if p.headShown {
		left += hs.W + 2*gap
	}
	fw := min(x-gap-left, 420)
	if p.headShown {
		// Kept against Add, the title at the start.
		left = x - gap - fw
	}
	ss := search.Layout(gunim.Constraints{Min: geom.Sz(max(0, fw), 0), Max: geom.Sz(max(0, fw), top)})
	search.Place(geom.Pt(left, (top-ss.H)/2))
	head.Place(geom.Pt(pad, (top-hs.H)/2))
	// Wide, the rail slides in down the left and the cards make room; narrow, it slides out.
	cards := p.w.cards
	if wide := c.Max.W >= railBelow; wide != cards.wide {
		cards.wide = wide
		if u := cards.ui; u != nil {
			u.After(0, func(u *gunim.UI) { cards.sync(cards.rows, u) })
		}
		p.railIn.Animate(anim.OnOff(wide), widget.Settle.Get(f.Theme))
		f.RedrawAt(f.Now)
	}
	rx := railWidth * p.railIn.Value()
	// The cards go compact by the width they will have once the rail
	// has slid where it goes, not for the frames it is on its way.
	cards.coming = rx - railWidth*p.railIn.Target()
	footH := p.foot.height(f.Theme)
	foot.Layout(gunim.Tight(geom.Sz(c.Max.W, syncStripHeight.Get(f.Theme))))
	foot.Place(geom.Pt(0, c.Max.H-footH))
	h := max(0, c.Max.H-top-footH)
	slot.Layout(gunim.Tight(geom.Sz(railWidth-8, max(0, h-8))))
	slot.Place(geom.Pt(rx-railWidth+4, top+4))
	body.Layout(gunim.Tight(geom.Sz(max(0, c.Max.W-rx), h)))
	body.Place(geom.Pt(rx, top))
	return c.Max
}

// Paint implements [gunim.Node].
func (p *serversPane) Paint(pt *paint.Painter, f gunim.Frame, box geom.Size, kids gunim.Children) {
	pt.RRect(geom.Rect{Max: box.Point()}, 0, paint.Solid(look.TermBackground.Get(f.Theme)))
	defer pt.Layer(paint.LayerOpts{Bounds: geom.Rect{Max: box.Point()}, Opacity: 1, Clip: true})()
	for k := range kids.All {
		if k.Node() == p.head && !p.headShown {
			continue
		}
		if k.Node() == p.slot {
			if p.railIn.Value() <= 0.01 {
				continue
			}
			// The line between the rail and the cards, faded as the rail is.
			line := widget.DialogBorder.Get(f.Theme)
			line.A = uint8(float32(line.A) * min(p.railIn.Value(), 1))
			pt.RRect(geom.Rc(railWidth*p.railIn.Value()-1, 60, 1, box.H-60-p.foot.height(f.Theme)), 0, paint.Solid(line))
		}
		k.Paint(pt)
	}
}

// showServers brings the list up to date, while the Machines pane is
// in this window: out of the tree, nothing can be added to it, and it
// catches up as it comes back.
func (w *Window) showServers(st app.State, u *gunim.UI) {
	if w.serversView == nil {
		return
	}
	w.serversView.foot.set(st.Network.Sync, st.Network.SyncTone, u)
	if !w.listShown {
		return
	}
	rows := w.rows
	w.cards.sync(rows, u)
	for _, r := range rows {
		if row, ok := w.cards.row(widget.Key(r.key)); ok && !r.heading {
			row.setActive(r.pane != "" && r.pane == w.lastWorked, u)
		}
	}
	w.quietNotes(u)
	if w.lastWorked != w.revealed {
		// The list follows the panes: the row of the pane last worked
		// in scrolls into view.
		w.revealed = w.lastWorked
		if row, ok := w.cards.row(widget.Key(w.lastWorked)); ok {
			u.Reveal(row)
		}
	}
}

// windowNotes says, on the rows of panes in another of kakel's windows
// than own, that they are there: a click on one brings it to the front.
func windowNotes(rows []sideItem, all []app.Pane, own int) []sideItem {
	in := map[string]int{}
	for _, p := range all {
		in[p.ID] = p.Window
	}
	for i, r := range rows {
		n, ok := in[r.pane]
		if !ok || n == own || r.heading || r.key != r.pane || strings.HasPrefix(r.under, "here:") {
			// A row under the window here it is in says so already.
			continue
		}
		where := "another window"
		if r.note != "" {
			where += ", " + r.note
		}
		rows[i].note = where
	}
	return rows
}

// windowGroups puts the rows on each card under the window their tabs are in: a window a kakel of the user's own
// keeps, or one of kakel's windows here while there is more than one. Rows in no window, as a tunnel's, follow.
func windowGroups(rows []sideItem, st app.State, called func(machines.ID) string) []sideItem {
	all := st.AllPanes
	if all == nil {
		all = st.Panes
	}
	winOf := map[string]int{}
	first, several := -1, false
	for _, p := range all {
		if p.Kind == app.KindServers {
			// Not listed itself, so a window holding only it has no rows
			continue
		}
		winOf[p.ID] = p.Window
		if first < 0 {
			first = p.Window
		}
		several = several || p.Window != first
	}
	// The window kept there each row's tab is in, by the row's key.
	type kept struct {
		m  machines.ID
		sw app.ServerWindow
	}
	keptIn := map[string]kept{}
	var keptOrder []string
	for _, rw := range st.Windows {
		for _, sw := range rw.Windows {
			k := kept{rw.Name, sw}
			for _, id := range sw.Tabs {
				keptIn["window:"+string(rw.Name)+":"+id] = k
			}
			for _, id := range sw.Panes {
				keptIn[id] = k
			}
			keptOrder = append(keptOrder, keptKey(rw.Name, sw.Window))
		}
	}
	groupOf := func(r sideItem) string {
		if k, ok := keptIn[r.key]; ok {
			return keptKey(k.m, k.sw.Window)
		}
		if n, ok := winOf[r.pane]; ok && several && r.key == r.pane {
			return "here:" + strconv.Itoa(n)
		}
		return ""
	}
	// rank puts the windows kept there first, as they are listed, then this window, then the others here.
	rank := func(g string) int {
		if i := slices.Index(keptOrder, g); i >= 0 {
			return i
		}
		n, _ := strconv.Atoi(strings.TrimPrefix(g, "here:"))
		if n == st.Window {
			return len(keptOrder)
		}
		return len(keptOrder) + 1 + n
	}
	head := func(card, g string, from sideItem) sideItem {
		it := sideItem{key: "group:" + card + ":" + g, group: true, kind: "window"}
		if k, ok := keptIn[from.key]; ok {
			it.text, it.kind, it.note = k.sw.Title, "keptwindow", "kept on "+called(k.m)
			it.click = app.OpenServerWindow{Machine: k.m, Window: k.sw.Window}
			if k.sw.Renames {
				it.rename = func(w *Window, u *gunim.UI) { w.renameServerWindow(k.m, k.sw.Window, u) }
			}
			return it
		}
		n := winOf[from.pane]
		it.text, it.click = windowLabel(st.WindowNames, n, st.Window), app.ShowWindow{Window: n}
		it.rename = func(w *Window, u *gunim.UI) { w.renameOwnWindow(n, u) }
		return it
	}
	out := make([]sideItem, 0, len(rows))
	for i := 0; i < len(rows); {
		if rows[i].heading {
			out = append(out, rows[i])
			i++
			continue
		}
		card := ""
		if len(out) > 0 {
			card = out[len(out)-1].key
		}
		end := i
		for end < len(rows) && !rows[end].heading {
			end++
		}
		items := rows[i:end]
		i = end
		var groups []string
		firstIn := map[string]sideItem{}
		for _, r := range items {
			if g := groupOf(r); g != "" && !slices.Contains(groups, g) {
				groups = append(groups, g)
				firstIn[g] = r
			}
		}
		slices.SortStableFunc(groups, func(a, b string) int { return rank(a) - rank(b) })
		for _, g := range groups {
			out = append(out, head(card, g, firstIn[g]))
			for _, r := range items {
				if groupOf(r) == g {
					r.depth++
					r.under = g
					out = append(out, r)
				}
			}
		}
		for _, r := range items {
			if groupOf(r) == "" {
				out = append(out, r)
			}
		}
	}
	return out
}

// keptKey names the group of window window, kept by the kakel m.
func keptKey(m machines.ID, window int) string {
	return "kept:" + string(m) + ":" + strconv.Itoa(window)
}

// serversRow returns the row the keyboard goes to in the Machines pane:
// the one of the pane last worked in, or else the first that is not a
// heading, or else the first; never one on its way out.
func (w *Window) serversRow(u *gunim.UI) gunim.Node {
	staying := func(k widget.Key) (*sideRow, bool) {
		row, ok := w.cards.row(k)
		if !ok || u.Presence(row) == gunim.Exiting {
			return nil, false
		}
		return row, true
	}
	if row, ok := staying(widget.Key(w.lastWorked)); ok {
		return row
	}
	var first gunim.Node
	for _, k := range w.cards.keys() {
		row, ok := staying(k)
		if !ok {
			continue
		}
		if row.takesKeys() {
			return row
		}
		if first == nil {
			first = row
		}
	}
	return first
}
