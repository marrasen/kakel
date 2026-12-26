package view

import (
	"hash/fnv"
	"image/color"
	"maps"
	"math"
	"os"
	"os/user"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/marrasen/kakel/app"
	"github.com/marrasen/kakel/look"
	"github.com/marrasen/kakel/machines"
	"github.com/marrasen/kakel/meter"
	"github.com/marrasen/kakel/remote"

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
)

// The Machines pane shows each machine as a card: a badge in its own
// colour, its name, how its connection is doing, who and where it is,
// buttons for what is opened there most, and under them what is open
// on it in every window. The cards stand side by side as the pane is
// wide, under three headings: this computer, the machines connected,
// and the servers saved.
//
// A card's header is the machine's heading row, drawn as a card's: its
// ⋯ opens the machine's menu, as the heading's plus did.

// cardState is how a card's machine is doing, for its pill.
type cardState int

const (
	cardOff cardState = iota
	cardLocal
	cardConnected
	cardDialing
	cardLost
)

// The sections the cards stand in, in order.
const (
	sectionHere = iota
	sectionShared
	sectionKakels
	sectionLeft
	sectionConnected
	sectionSaved
	sections
)

// cardInfo is what a card's header shows of its machine.
type cardInfo struct {
	name, sub string
	state     cardState
	// since is when it connected, and rtt the round trip its last ping
	// took, said on its pill.
	since time.Time
	rtt   time.Duration
	// silent says its last ping went unanswered, and traffic counts
	// what goes over its connection.
	silent  bool
	traffic *meter.Meter
	badge   string
	hue     color.NRGBA
	section int
	// share is the share joined the card is of, nil for a machine's.
	share *app.JoinedShare
	// kakel is the kakel of the network the card is of, nil for any
	// other machine's.
	kakel *app.NetDevice
	// faint says the card greys out: a shown machine whose kakel is
	// away, or one a removed kakel left.
	faint bool
	// small says the card stands as a line, as a jump host's does, hopOnly that its machine is connected only for
	// others to go through, and carries how many connections go through it.
	small   bool
	hopOnly bool
	carries int
}

// cardHues are the badges' colours, a machine's picked by its name, so
// it keeps its colour from one run to the next.
var cardHues = []color.NRGBA{
	{R: 0x5e, G: 0x9c, B: 0xff, A: 0xff},
	{R: 0x4c, G: 0xc3, B: 0x8a, A: 0xff},
	{R: 0xe8, G: 0xb3, B: 0x4a, A: 0xff},
	{R: 0xd9, G: 0x6c, B: 0xc8, A: 0xff},
	{R: 0x9b, G: 0x7b, B: 0xff, A: 0xff},
	{R: 0x3f, G: 0xc1, B: 0xc9, A: 0xff},
	{R: 0xe5, G: 0x7a, B: 0x5a, A: 0xff},
	{R: 0x8f, G: 0xb5, B: 0x4a, A: 0xff},
}

// hueOf is name's badge colour.
func hueOf(name string) color.NRGBA {
	h := fnv.New32a()
	_, _ = h.Write([]byte(strings.ToLower(name)))
	return cardHues[h.Sum32()%uint32(len(cardHues))]
}

// badgeOf is the two letters on name's badge: the first letters of its
// first two words, or its first two letters.
func badgeOf(name string) string {
	words := strings.FieldsFunc(name, func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) })
	var b []rune
	switch {
	case len(words) >= 2:
		b = []rune{[]rune(words[0])[0], []rune(words[1])[0]}
	case len(words) == 1:
		b = []rune(words[0])
		if len(b) > 2 {
			b = b[:2]
		}
	default:
		b = []rune("?")
	}
	return strings.ToUpper(string(b))
}

// localWho is this computer's user@host, as a card says it; a variable so a
// picture can show another's.
var localWho = readLocalWho

func readLocalWho() string {
	host, _ := os.Hostname()
	name := ""
	if u, err := user.Current(); err == nil {
		name = u.Username
		if i := strings.LastIndexAny(name, `\`); i >= 0 {
			name = name[i+1:]
		}
	}
	switch {
	case name != "" && host != "":
		return name + "@" + host
	case host != "":
		return host
	}
	return name
}

// cardFor is what m's card shows.
func (w *Window) cardFor(m machines.ID, name string) cardInfo {
	if key, ok := shareKeyOf(m); ok {
		return w.shareCard(key)
	}
	if d, ok := w.kakelOf(m); ok {
		return w.kakelCard(m, d, time.Now())
	}
	if l, ok := w.leftOf(m); ok {
		return leftCard(l)
	}
	c := cardInfo{name: name, badge: badgeOf(name), hue: hueOf(name)}
	if m == machines.Local {
		c.name, c.state, c.section = "This computer", cardLocal, sectionHere
		c.badge = "⌂"
		c.sub = localWho()
		for _, sh := range w.shellChoices {
			if sh.ID == w.chosenShell && w.chosenShell != "" {
				c.sub += " · " + sh.Title
			}
		}
		return c
	}
	c.section = sectionConnected
	switch {
	case slices.Contains(w.dialing, m):
		c.state = cardDialing
	case slices.Contains(w.dropped, m):
		c.state = cardLost
	case slices.Contains(w.connected, m) || slices.ContainsFunc(w.remoteWindows, func(rw app.RemoteWindow) bool { return rw.Name == m }):
		c.state = cardConnected
	default:
		if win, _, far := m.Far(); far && w.isConnected(win) {
			// Reached by another window, which says it is connected.
			c.state = cardConnected
		} else {
			c.section = sectionSaved
		}
	}
	if win, _, far := m.Far(); far {
		c.sub = "through " + w.nameOf(win)
	}
	for _, info := range w.machineList {
		if info.ID != m {
			continue
		}
		if info.Quick {
			c.sub = info.Target + " · not saved"
		}
		c.since, c.rtt, c.silent, c.traffic = info.Since, info.RTT, info.Silent, info.Traffic
		c.hopOnly, c.carries = info.HopOnly, info.Carries
	}
	for _, h := range w.saved {
		if machines.ID(h.ID) != m {
			continue
		}
		c.sub = hostWho(h)
		if h.Window {
			c.sub = "another kakel · " + h.Target()
		}
		if h.Via != "" {
			c.sub += " · via " + w.nameOf(machines.ID(h.Via))
		}
		if profiles := w.profilesOn(m); len(profiles) > 0 && profiles[0].ID == w.serverShells[h.ID] {
			c.sub += " · " + profiles[0].Name
		}
		if w.showing(m) {
			c.sub += " · shown to your computers"
		}
	}
	switch {
	case c.hopOnly && c.carries == 1:
		c.sub = "open for 1 connection · " + c.sub
	case c.hopOnly:
		c.sub = "open for " + strconv.Itoa(c.carries) + " connections · " + c.sub
	case c.carries > 0:
		c.sub = "carrying " + strconv.Itoa(c.carries) + " · " + c.sub
	}
	if sh, ok := w.shownOf(m); ok {
		w.shownCard(&c, sh)
	}
	return c
}

// hostWho is a saved server's user@address, with its port when it has
// one.
func hostWho(h remote.Host) string {
	s := h.Address
	if h.User != "" {
		s = h.User + "@" + s
	}
	if h.Port != 0 && h.Port != 22 {
		s += ":" + strconv.Itoa(h.Port)
	}
	return s
}

// serverCards holds the cards, by machine, in the order the rows gave.
type serverCards struct {
	w     *Window
	cards map[machines.ID]*serverCard
	order []machines.ID
	grid  *cardGrid
	// rows are the rows last shown, and filter what the search field
	// holds: only the machines it is found in show.
	rows   []sideItem
	filter string
	// compact says the pane is too narrow for cards side by side: each
	// card is a line, its buttons icons at its end. coming is how much
	// wider the grid gets as the rail slides on to where it goes, which
	// compact is decided by.
	compact bool
	coming  float32
	// groups are the groups the cards stand in, in order, and heads their headings, by group key.
	groups []gridGroup
	heads  map[string]*groupHead
	// all are every machine with a card to show, found or not, and infos what each card shows, for the rail's
	// counts.
	all   []machines.ID
	infos map[machines.ID]cardInfo
	// busy are the machines with something open on them.
	busy map[machines.ID]bool
	// picked is what the rail shows, wide says the pane is wide enough for the rail, and ui the UI the cards were
	// last synced on, to sync them again as the pane crosses that width.
	picked string
	wide   bool
	ui     *gunim.UI
}

// scope is what the cards show: what the rail picked, while it shows, and every machine otherwise.
func (s *serverCards) scope() string {
	if !s.wide || s.picked == "" {
		return railAll
	}
	return s.picked
}

func newServerCards(w *Window) *serverCards {
	s := &serverCards{w: w, cards: map[machines.ID]*serverCard{}, heads: map[string]*groupHead{}}
	s.grid = &cardGrid{s: s, hint: widget.NewLabel("")}
	s.grid.hint.Color = look.Faint
	return s
}

// serverCard is one machine's card: its header row, and a list of
// what is open on it.
type serverCard struct {
	anim.Group
	id    machines.ID
	head  *sideRow
	items []*sideRow
	// rows are items and the rows still shrinking out, in the order
	// they stand, and rects where each was laid out, cut to how far it
	// has grown.
	rows  []*sideRow
	rects map[*sideRow]geom.Rect
	// places are where each row's place on the card was at the last layout, before its slide; synced says the
	// rows may have changed places since, for the next layout to slide each from where it stood.
	places map[*sideRow]float32
	synced bool
	info   cardInfo
	// at is where the card stands, sliding to where the grid puts it;
	// shown how far it has faded in, 0 to 1, as it comes and goes; size
	// its size, as last laid out, which it keeps as it goes.
	at    *anim.Point
	shown *anim.Float
	size  geom.Size
	// away is how far the card dims while it is dragged to a folder, and
	// faint how far it greys out while what it needs is away: the kakel a
	// shown machine is reached through, or a removed kakel's machine.
	away  *anim.Float
	faint *anim.Float
}

// newServerCard is m's card, faded out until it comes in.
func newServerCard(m machines.ID) *serverCard {
	c := &serverCard{id: m, shown: anim.NewFloat(0), away: anim.NewFloat(0), faint: anim.NewFloat(0)}
	c.Add(c.shown, c.away, c.faint)
	return c
}

// Transition implements [gunim.Transitioner]: a card fades in as it
// comes, and out where it stood as it goes.
func (c *serverCard) Transition(p gunim.Presence, f gunim.Frame) bool {
	to := float32(1)
	if p == gunim.Exiting {
		to = 0
	}
	c.shown.Animate(to, widget.Settle.Get(f.Theme))
	return !c.shown.Active()
}

// placeAt moves the card to pt: at once the first time, sliding after.
func (c *serverCard) placeAt(pt geom.Point, f gunim.Frame) {
	if c.at == nil {
		c.at = anim.NewPoint(pt)
		c.Add(c.at)
		return
	}
	c.at.Animate(pt, widget.Settle.Get(f.Theme))
}

// Children implements [gunim.Composite]: the header, then the rows.
func (c *serverCard) Children() []gunim.Node {
	out := []gunim.Node{c.head}
	for _, r := range c.items {
		out = append(out, r)
	}
	return out
}

// cardPad is the room inside a card's edges, and cardGap the room
// between cards.
const (
	cardPad   = 10
	cardGap   = 12
	cardWidth = 330
)

// keepLeaving is the rows a card shows: items, the rows it has now, in
// their order, and among them each of the rows before that is going,
// in gone, or still shrinking out, near where it stood.
func keepLeaving(before, items []*sideRow, gone map[string]*sideRow) []*sideRow {
	out := slices.Clone(items)
	for i, r := range before {
		if slices.Contains(items, r) || r.grow == nil {
			continue
		}
		if gone[r.key] != r && r.grow.Target() != 0 {
			continue
		}
		out = slices.Insert(out, min(i, len(out)), r)
	}
	return out
}

// Layout implements [gunim.Node]: the header, then the rows, each as
// tall as it has grown.
func (c *serverCard) Layout(cs gunim.Constraints, f gunim.Frame, kids gunim.Children) geom.Size {
	w := cs.Max.W
	at := childrenByNode(kids)
	head := at[c.head]
	hs := head.Layout(gunim.Constraints{Max: geom.Sz(w, cs.Max.H)})
	head.Place(geom.Pt(0, 0))
	delete(at, c.head)
	// Rows gone for good are let go.
	c.rows = slices.DeleteFunc(c.rows, func(r *sideRow) bool {
		_, ok := at[r]
		return !ok
	})
	// Nothing open on it, the header is the whole card, its ring round
	// all of it. The room round the rows comes and goes with them.
	open := float32(0)
	for _, r := range c.rows {
		open = max(open, r.grown())
	}
	y := hs.H + 4*open
	if c.rects == nil {
		c.rects, c.places = map[*sideRow]geom.Rect{}, map[*sideRow]float32{}
	}
	was := c.rects
	if c.synced {
		was = maps.Clone(c.rects)
	}
	clear(c.rects)
	for _, r := range c.rows {
		k := at[r]
		delete(at, r)
		rs := k.Layout(gunim.Constraints{Max: geom.Sz(w-2*cardPad+12, 1e6)})
		if place, ok := c.places[r]; ok && c.synced && place != y {
			// Moved to another place on the card: it slides there from where it stood.
			r.slide.Jump(was[r].Min.Y - y)
			r.slide.Animate(0, widget.Settle.Get(f.Theme))
		}
		c.places[r] = y
		at := y + r.slide.Value()
		k.Place(geom.Pt(cardPad-6, at))
		h := rs.H * r.grown()
		c.rects[r] = geom.Rc(cardPad-6, at, rs.W, h)
		y += h
	}
	maps.DeleteFunc(c.places, func(r *sideRow, _ float32) bool { _, ok := c.rects[r]; return !ok })
	c.synced = false
	for _, k := range at {
		k.Layout(gunim.Constraints{})
	}
	y += (cardPad - 4) * open
	return geom.Sz(w, y)
}

// Paint implements [gunim.Node].
func (c *serverCard) Paint(p *paint.Painter, f gunim.Frame, box geom.Size, kids gunim.Children) {
	r := geom.Rect{Max: box.Point()}
	if t := c.shown.Value() * (1 - 0.6*min(max(c.away.Value(), 0), 1)) * (1 - 0.5*min(max(c.faint.Value(), 0), 1)); t < 1 {
		defer p.Layer(paint.LayerOpts{Bounds: r, Opacity: max(t, 0)})()
	}
	radius := float32(10)
	p.RRect(r, radius, paint.Solid(widget.CardFill.Get(f.Theme)))
	p.RRectStroke(r, radius, paint.Fill{}, paint.Stroke{Width: 1, Color: widget.DialogBorder.Get(f.Theme)})
	at := childrenByNode(kids)
	head := at[c.head]
	head.Paint(p)
	if len(c.rows) > 0 {
		// A line between the header and what is open.
		line := widget.DialogBorder.Get(f.Theme)
		y := head.Size().H - 1
		p.RRect(geom.Rc(cardPad, y, box.W-2*cardPad, 1), 0, paint.Solid(line))
		for _, r := range c.rows {
			k, ok := at[r]
			if !ok {
				continue
			}
			// A row growing in or shrinking out shows as much as it has
			// grown, fading with it.
			if g := r.grown(); g < 1 {
				if g <= 0 {
					continue
				}
				end := p.Layer(paint.LayerOpts{Bounds: c.rects[r], Clip: true, Opacity: g})
				k.Paint(p)
				end()
				continue
			}
			k.Paint(p)
		}
	}
}

// cardGrid lays the cards out by their groups: each group's heading, then its small cards side by side, then its
// cards in as many columns as fit, a folder's folders set in under it.
type cardGrid struct {
	anim.Group
	s *serverCards
	// hint says what to do where there is nothing to show: no machine
	// found, or no server saved yet.
	hint *widget.Label
	// spans are where each group stands, its heading and its cards, by its key, for a drag to land in.
	spans map[string]geom.Rect
}

// smallWidth is how wide a small card is, where the pane has the room.
const smallWidth = 360

// Children implements [gunim.Composite]: the hint, then each group's heading and its cards, in the order they show.
func (g *cardGrid) Children() []gunim.Node {
	out := make([]gunim.Node, 0, 1+len(g.s.groups)+len(g.s.order))
	out = append(out, g.hint)
	for _, gr := range g.s.groups {
		if h := g.s.heads[gr.key]; h != nil {
			out = append(out, h)
		}
		for _, m := range slices.Concat(gr.small, gr.cards) {
			if c := g.s.cards[m]; c != nil {
				out = append(out, c)
			}
		}
	}
	return out
}

// Layout implements [gunim.Node]: each group's heading, set in by its depth, then its small cards and its cards,
// each row of them as tall as its tallest.
func (g *cardGrid) Layout(c gunim.Constraints, f gunim.Frame, kids gunim.Children) geom.Size {
	const pad = 16
	width := max(c.Max.W, 1)
	g.s.compact = width+g.s.coming < compactBelow
	at := childrenByNode(kids)
	placed := map[gunim.Node]bool{}
	y := float32(4)
	// live is where the group laid out last stands on the screen now, its heading and cards mid-glide included.
	var live geom.Rect
	grow := func(at geom.Point, s geom.Size) {
		r := geom.Rect{Min: at, Max: at.Add(s.Point())}
		if live.Empty() {
			live = r
		} else {
			live = live.Union(r)
		}
	}
	if g.spans == nil {
		g.spans = map[string]geom.Rect{}
	}
	clear(g.spans)
	// rows lays ms out from x in columns of cw, cols to a row, and moves y past them. wider is how much wider each
	// card gets once the rail has slid where it goes, for its header to judge its words by.
	rows := func(ms []machines.ID, x, cw, wider float32, cols int) {
		for row := 0; row < len(ms); row += cols {
			tallest := float32(0)
			for col := 0; col < cols && row+col < len(ms); col++ {
				card := g.s.cards[ms[row+col]]
				k, ok := at[card]
				if !ok {
					continue
				}
				placed[card] = true
				if card.head != nil {
					card.head.coming = wider
				}
				s := k.Layout(gunim.Constraints{Max: geom.Sz(cw, 1e6)})
				card.size = s
				card.placeAt(geom.Pt(x+float32(col)*(cw+cardGap), y), f)
				k.Place(card.at.Value())
				grow(card.at.Value(), s)
				tallest = max(tallest, s.H)
			}
			y += tallest + cardGap
		}
	}
	for _, gr := range g.s.groups {
		x := float32(pad + gr.depth*folderIndent)
		room := max(width-x-pad, 1)
		live = geom.Rect{}
		// span is the group's room for a drop, round where it stands now, so its ring follows its glide.
		span := func() {
			if !live.Empty() {
				g.spans[gr.key] = geom.Rect{Min: live.Min.Sub(geom.Pt(6, 2)), Max: geom.Pt(width-pad+6, live.Max.Y+6)}
			}
		}
		if h := g.s.heads[gr.key]; h != nil {
			if k, ok := at[h]; ok {
				placed[h] = true
				hs := k.Layout(gunim.Constraints{Max: geom.Sz(room, 60)})
				h.placeAt(geom.Pt(x, y), f)
				k.Place(h.at.Value())
				grow(h.at.Value(), hs)
				y += hs.H + 6
			}
		}
		if !gr.open {
			y += 2
			span()
			continue
		}
		// to is the group's room once the rail has slid where it goes.
		to := max(width+g.s.coming-x-pad, 1)
		if len(gr.small) > 0 {
			sw := min(room, smallWidth)
			rows(gr.small, x, sw, min(to, smallWidth)-sw, max(1, int((room+cardGap)/(sw+cardGap))))
		}
		if len(gr.cards) > 0 {
			// columns is how many columns fit in room, and how wide each is.
			columns := func(room float32) (cols int, cw float32) {
				cols = max(1, int((room+cardGap)/(cardWidth+cardGap)))
				return cols, (room - float32(cols-1)*cardGap) / float32(cols)
			}
			cols, cw := columns(room)
			colsTo, cwTo := columns(to)
			wider := cwTo - cw
			if colsTo != cols {
				// More columns to come make each card narrower only if the window stays this wide: dragged on, it
				// may never have them. The words wait until the cards stand in them.
				wider = max(wider, 0)
			}
			rows(gr.cards, x, cw, wider, cols)
		}
		y += 8
		span()
	}
	placed[g.hint] = true
	if hint := at[g.hint]; g.hint.Text != "" {
		hs := hint.Layout(gunim.Constraints{Max: geom.Sz(width-2*pad, 200)})
		hint.Place(geom.Pt(pad+2, y))
		y += hs.H + 16
	} else {
		hint.Layout(gunim.Constraints{})
	}
	// Cards and headings on their way out take no room, and fade where they stood.
	for n, k := range at {
		if placed[n] {
			continue
		}
		switch n := n.(type) {
		case *serverCard:
			if n.at != nil {
				k.Layout(gunim.Tight(n.size))
				k.Place(n.at.Value())
				continue
			}
		case *groupHead:
			if n.at != nil {
				k.Layout(gunim.Tight(n.size))
				k.Place(n.at.Value())
				continue
			}
		}
		k.Layout(gunim.Constraints{})
	}
	return geom.Sz(width, y+8)
}

// childrenByNode maps each of kids to its node, as the engine's order
// of them need not be the one shown.
func childrenByNode(kids gunim.Children) map[gunim.Node]gunim.Child {
	at := make(map[gunim.Node]gunim.Child, kids.Len())
	for k := range kids.All {
		at[k.Node()] = k
	}
	return at
}

// Paint implements [gunim.Node]: the headings, then the cards going, under the ones staying.
func (g *cardGrid) Paint(p *paint.Painter, f gunim.Frame, _ geom.Size, kids gunim.Children) {
	g.paintDrops(p, f)
	at := childrenByNode(kids)
	if g.hint.Text != "" {
		at[g.hint].Paint(p)
	}
	// Cards fading out go under the headings and cards sliding over where they stood.
	for n, k := range at {
		if card, ok := n.(*serverCard); ok && g.s.cards[card.id] != card {
			k.Paint(p)
		}
	}
	for n, k := range at {
		if _, ok := n.(*groupHead); ok {
			k.Paint(p)
		}
	}
	for _, m := range g.s.order {
		if k, ok := at[g.s.cards[m]]; ok {
			k.Paint(p)
		}
	}
}

// sync brings the cards up to date with rows, the machines' headings
// each followed by what is open on it, and stands them in their groups.
func (s *serverCards) sync(rows []sideItem, u *gunim.UI) {
	type group struct {
		head  sideItem
		items []sideItem
	}
	s.rows, s.ui = rows, u
	if s.picked == "" {
		s.picked = s.w.folders.Picked
	}
	// One group a machine: a machine a window reaches, which a tunnel
	// through it also names at the top, comes together on one card.
	var groups []group
	at := map[string]int{}
	cur := -1
	for _, r := range rows {
		if r.heading {
			i, ok := at[r.key]
			if !ok {
				i = len(groups)
				at[r.key] = i
				groups = append(groups, group{head: r})
			}
			cur = i
			continue
		}
		if cur >= 0 {
			groups[cur].items = append(groups[cur].items, r)
		}
	}
	// Every machine's card as it would show, found or not, then the groups they stand in.
	byMachine := map[machines.ID]group{}
	in := outlineIn{scope: s.scope(), folders: s.w.folders, saved: s.w.saved,
		info: map[machines.ID]cardInfo{}, busy: map[machines.ID]bool{}}
	if strings.TrimSpace(s.filter) != "" {
		in.found = map[machines.ID]bool{}
	}
	for _, g := range groups {
		m := machines.ID(strings.TrimPrefix(g.head.key, "machine:"))
		if _, twice := byMachine[m]; twice {
			continue
		}
		byMachine[m] = g
		info := s.w.cardFor(m, strings.TrimSuffix(g.head.text, " (quick)"))
		in.ms = append(in.ms, m)
		in.info[m] = info
		in.busy[m] = len(g.items) > 0
		if in.found != nil && s.found(info, g.items) {
			in.found[m] = true
		}
	}
	s.all, s.infos, s.busy = in.ms, in.info, in.busy
	was := s.groups
	s.groups = outline(in)
	small := map[machines.ID]bool{}
	s.order = s.order[:0]
	for _, gr := range s.groups {
		for _, m := range gr.small {
			small[m] = true
		}
		s.order = append(s.order, gr.small...)
		s.order = append(s.order, gr.cards...)
	}
	seen := map[machines.ID]bool{}
	for _, m := range s.order {
		g := byMachine[m]
		seen[m] = true
		info := in.info[m]
		info.small = small[m]
		c := s.cards[m]
		held := false
		if c != nil && c.info.small != info.small {
			// From a card to a line, or back: the one there fades out where it stood as the new one fades in.
			held = u.HasFocus(c)
			c.head.closeMenu(u)
			u.Remove(c)
			c = nil
		}
		fresh := c == nil
		if fresh {
			c = newServerCard(m)
			c.head = s.w.newSideRow(g.head)
			c.head.card = &c.info
			c.head.makeButtons()
			s.cards[m] = c
		} else {
			c.head.set(g.head)
		}
		said := c.info.sub
		c.info = info
		c.head.card = &c.info
		if !fresh {
			c.head.swapSub(said, info.sub, u)
		}
		c.head.title.Text, c.head.title.Fades = c.info.name, true
		c.head.title.Size, c.head.title.Color = cardTitleSize, widget.Ink
		c.head.note.Size, c.head.note.Color = widget.CaptionSize, look.Faint
		c.head.said = ""
		c.head.note.Text = c.info.sub
		c.head.syncTags(c.info.share, u)
		c.head.syncKakel(c.info.kakel, s.w.netRelay, u)
		c.syncFaint(fresh, u)
		// The rows it had, kept by key, so a row keeps its state.
		had := map[string]*sideRow{}
		for _, r := range c.items {
			had[r.key] = r
		}
		// Cleared before it is filled again: a row gone, left past the
		// end, would keep its pane's terminal, history and all.
		clear(c.items)
		c.items = c.items[:0]
		for _, it := range g.items {
			r := had[it.key]
			if r == nil {
				r = s.w.newSideRow(it)
				if !fresh {
					// Into a card shown already: it grows in.
					r.growFrom(0)
					u.Insert(c, r)
				}
			} else {
				r.set(it)
				delete(had, it.key)
			}
			c.items = append(c.items, r)
		}
		for _, r := range had {
			// It shrinks out where it stood.
			r.growFrom(1)
			u.Remove(r)
		}
		c.rows = keepLeaving(c.rows, c.items, had)
		c.synced = true
		if fresh {
			// Inserted whole: its header and rows come with it.
			u.Insert(s.grid, c)
			if held {
				u.Focus(c.head)
			}
		}
	}
	for m, c := range s.cards {
		if !seen[m] {
			c.head.closeMenu(u)
			u.Remove(c)
			delete(s.cards, m)
		}
	}
	s.syncHeads(was, u)
	s.orderKids(u)
	hint := ""
	switch {
	case s.filter != "" && len(s.order) == 0 && looksLikeHost(s.filter):
		hint = "No machine is called that. Press Enter to connect to " + strings.TrimSpace(s.filter) + "."
	case s.filter != "" && len(s.order) == 0:
		hint = "No machine is called that."
	case s.filter == "" && len(s.w.saved) == 0:
		hint = "No servers saved yet. Add one, or import the ones your SSH config knows, from Add."
	case s.filter == "" && len(s.order) == 0 && len(s.groups) == 0:
		hint = "Nothing here."
	}
	s.grid.hint.Text = hint
	if s.w.serversView != nil {
		s.w.serversView.rail.sync(s, u)
	}
}

// syncHeads gives each group its heading, a heading coming fading in, and one going fading out. The keyboard on
// a heading going moves to the heading before it in was, the groups as they stood.
func (s *serverCards) syncHeads(was []gridGroup, u *gunim.UI) {
	seen := map[string]bool{}
	for _, gr := range s.groups {
		seen[gr.key] = true
		if h := s.heads[gr.key]; h != nil {
			h.set(gr, u.Theme())
			continue
		}
		h := newGroupHead(s, gr)
		s.heads[gr.key] = h
		u.Insert(s.grid, h)
	}
	for i, gr := range was {
		if h := s.heads[gr.key]; h != nil && !seen[gr.key] && u.HasFocus(h) {
			s.focusHeadBefore(was[:i], u)
		}
	}
	for k, h := range s.heads {
		if !seen[k] {
			h.closeMenu(u)
			u.Remove(h)
			delete(s.heads, k)
		}
	}
}

// focusHeadBefore gives the keyboard to the last heading in was still shown that takes it, or else the first
// heading shown that does.
func (s *serverCards) focusHeadBefore(was []gridGroup, u *gunim.UI) {
	for i := len(was) - 1; i >= 0; i-- {
		if h := s.heads[was[i].key]; h != nil && h.Focusable() && slices.ContainsFunc(s.groups, func(g gridGroup) bool { return g.key == was[i].key }) {
			u.Focus(h)
			return
		}
	}
	for _, gr := range s.groups {
		if h := s.heads[gr.key]; h != nil && h.Focusable() {
			u.Focus(h)
			return
		}
	}
}

// orderKids puts the grid's headings and cards in the order they stand, for Tab to follow.
func (s *serverCards) orderKids(u *gunim.UI) {
	i := 1 // After the hint.
	for _, gr := range s.groups {
		if h := s.heads[gr.key]; h != nil {
			u.InsertAt(s.grid, i, h)
			i++
		}
		for _, m := range slices.Concat(gr.small, gr.cards) {
			if c := s.cards[m]; c != nil {
				u.InsertAt(s.grid, i, c)
				i++
			}
		}
	}
}

// found reports whether the search field's text is in a card: its
// name, who and where, or what is open on it.
func (s *serverCards) found(info cardInfo, items []sideItem) bool {
	q := strings.ToLower(strings.TrimSpace(s.filter))
	if q == "" {
		return true
	}
	if strings.Contains(strings.ToLower(info.name), q) || strings.Contains(strings.ToLower(info.sub), q) {
		return true
	}
	return slices.ContainsFunc(items, func(it sideItem) bool { return !it.group && strings.Contains(strings.ToLower(it.text), q) })
}

// again shows the cards and the rail as they are kept now, once the pane shows: off stage nothing can be added to it,
// and it catches up as it comes back.
func (s *serverCards) again(u *gunim.UI) {
	if s.w.listShown {
		s.sync(s.rows, u)
		u.Invalidate()
	}
}

// find shows only the machines text is found in.
func (s *serverCards) find(text string, u *gunim.UI) {
	s.filter = text
	s.again(u)
}

// looksLikeHost reports whether text could be an address to connect
// to: user@host, or a host name with a dot or a port.
func looksLikeHost(text string) bool {
	text = strings.TrimSpace(text)
	return text != "" && !strings.ContainsAny(text, " \t") && strings.ContainsAny(text, "@.:")
}

// keys are every row's key, headers and what is open under them, in the
// order the cards show them.
func (s *serverCards) keys() []widget.Key {
	var out []widget.Key
	for _, m := range s.order {
		c := s.cards[m]
		out = append(out, widget.Key(c.head.key))
		for _, r := range c.items {
			out = append(out, widget.Key(r.key))
		}
	}
	return out
}

// row is the row with key, a header or one under it.
func (s *serverCards) row(key widget.Key) (*sideRow, bool) {
	for _, m := range s.order {
		c := s.cards[m]
		if widget.Key(c.head.key) == key {
			return c.head, true
		}
		for _, r := range c.items {
			if widget.Key(r.key) == key {
				return r, true
			}
		}
	}
	return nil, false
}

// cardTitleSize is a card's name's size.
var cardTitleSize = theme.Length("kakel.card.title", 15)

// cardHeadHeight is a card's header's height: the name, who and where,
// and the buttons; compactHeadHeight a compact card's, a line.
const (
	cardHeadHeight    = 98
	compactHeadHeight = 50
	// cardShortHeight is the height of a card with no bottom row: the
	// badge and the room around it.
	cardShortHeight = cardBadge + 2*cardPad
)

// compactBelow is how narrow the pane is when its cards go compact.
const compactBelow = 420

// The header's buttons: their height, the room between them, and the
// badge's size.
const (
	cardChipHeight = 32
	cardChipGap    = 6
	cardBadge      = 36
)

// The header's buttons, in r.chips, in the order the keyboard reaches
// them: the gear and ⋯ at the top right, Terminal and Files along the
// bottom. The status chip comes after them.
const (
	chipGear = iota
	chipMore
	chipTerminal
	chipFiles
)

// Access implements [gunim.Accessible]: a card's header is a group
// named for its machine, with its line under the name, so a screen
// reader reads the card's buttons with the machine they work on. A
// group, not a button: a screen reader may hide what is in a button.
// Other rows say nothing of their own: their words do.
func (r *sideRow) Access() access.Info {
	if r.card == nil || !r.heading {
		return access.Info{Role: access.RoleNone}
	}
	return access.Info{Role: access.RoleGroup, Name: r.card.name, Description: r.card.sub}
}

// makeButtons gives a header its buttons, once: Terminal and Files,
// which connect first where they have to; the gear, the machine's
// settings; ⋯, the machine's menu; and the status chip, which connects
// and disconnects. They press on release, show the keyboard's ring, and
// say what they do as the pointer rests on them.
func (r *sideRow) makeButtons() {
	if r.chips != nil {
		return
	}
	term := iconButton(icon.SquareTerminal, "Terminal")
	files := iconButton(icon.Folder, "Files")
	// The gear, named for its machine as it is laid out.
	r.gear = widget.NewIconButton(icon.Settings, "Settings")
	gear := &r.gear.Button
	more := iconButton(icon.Ellipsis, "")
	more.Ghost, more.Tooltip = true, "Everything that opens here"
	term.OnClick = func(u *gunim.UI) gunim.Intent { u.Send(r, app.OpenOn{Machine: r.target()}); return nil }
	files.OnClick = func(u *gunim.UI) gunim.Intent { u.Send(r, app.OpenFilesOn{Machine: r.target()}); return nil }
	gear.OnClick = func(u *gunim.UI) gunim.Intent {
		if device, _, ok := r.machine.Shown(); ok {
			// A machine another kakel shows is edited there: the gear
			// opens a window on that kakel.
			u.Send(r, app.OpenKakel{Device: device})
			return nil
		}
		if r.w.offersSharing(r.machine) {
			r.w.openGearMenu(r, u)
			return nil
		}
		u.Send(r, app.ShowMachine{Machine: r.machine})
		return nil
	}
	more.OnClick = func(u *gunim.UI) gunim.Intent { r.w.openMachineMenu(r, u); return nil }
	r.chips = []*widget.Button{gear, more, term, files}
	if device, ok := r.machine.NetDevice(); ok {
		// A kakel of the network's: its first button opens a window on
		// it while it is not connected, and a chip says the path.
		term.OnClick = func(u *gunim.UI) gunim.Intent {
			u.Send(r, app.OpenKakel{Device: device})
			return nil
		}
		r.makeKakelTags()
	}
	if _, ok := shareKeyOf(r.machine); ok {
		// A share's: ⋯ is its menu, and the tags say what it lets this
		// kakel do.
		more.Tooltip = "The share's menu"
		r.makeShareTags()
	}
	if r.machine != machines.Local && !isLeftCard(r.machine) {
		// This computer has no connection to make, nor has what a
		// removed kakel left.
		r.conn = newConnSwitch(r.w, func() (machines.ID, *cardInfo) { return r.machine, r.card }, false)
	}
}

// buttonsShown says which of the header's buttons its machine has: a
// saved kakel window not connected has nothing more than Files and its
// settings.
func (r *sideRow) buttonsShown() [4]bool {
	var shown [4]bool
	shown[chipTerminal], shown[chipFiles], shown[chipMore], shown[chipGear] = true, true, true, true
	m := r.machine
	if m == machines.Local {
		return shown
	}
	if isLeftCard(m) {
		// What a removed kakel left: only its menu, to delete or take it
		// over.
		return [4]bool{chipMore: true}
	}
	if _, _, ok := m.Shown(); ok {
		// A machine another kakel shows: that kakel edits it, so its
		// gear says "Edit on" that kakel and opens a window on it.
		return shown
	}
	if key, ok := shareKeyOf(m); ok {
		// A share's has its menu, and its panes and folder are its rows.
		// One that gives everything of the machine it is joined as has
		// Terminal and Files too, as that machine's card had.
		j, _ := r.w.joinedOf(key)
		whole := j.Machine != "" && j.Whole && j.Stands == app.JoinedIn
		return [4]bool{chipMore: true, chipTerminal: whole, chipFiles: whole}
	}
	if r.kakelAway() {
		// A kakel of the network not connected: Open Window, and ⋯ for
		// what the network does with it; nothing else needs it connected.
		return [4]bool{chipTerminal: true, chipMore: true}
	}
	for _, h := range r.w.saved {
		if machines.ID(h.ID) != m {
			continue
		}
		if h.Window && !slices.ContainsFunc(r.w.remoteWindows, func(rw app.RemoteWindow) bool { return rw.Name == m }) {
			shown[chipTerminal], shown[chipMore] = false, false
		}
	}
	return shown
}

// target is the machine the header's Terminal and Files open on: its
// own, or for a share's card, the machine the share is joined as.
func (r *sideRow) target() machines.ID {
	if key, ok := shareKeyOf(r.machine); ok {
		if j, ok := r.w.joinedOf(key); ok && j.Machine != "" {
			return j.Machine
		}
	}
	return r.machine
}

// chipWords are the bottom buttons' words, by button, which a narrow
// card says as the pointer rests on them instead: the names of the
// machine's default shell and default folder.
func (r *sideRow) chipWords() map[int]string {
	d := r.w.defaults[r.target()]
	shell, files := d.Shell, d.Files
	if shell == "" {
		shell = "Shell"
	}
	if files == "" {
		files = "Files"
	}
	if r.kakelOpens() {
		shell = "Open Window"
	}
	return map[int]string{chipTerminal: shell, chipFiles: files}
}

// layoutCard lays a header out. On a card: the badge and the name, with
// the gear and ⋯ at the top right; who and where under the name; along
// the bottom Terminal and Files, and the status chip at the end. As
// room runs short, the chip leaves out how long it has been connected,
// then Terminal and Files leave out their words. Compact, all on one
// line, the buttons icons at its end.
func (r *sideRow) layoutCard(c gunim.Constraints, f gunim.Frame, kids gunim.Children) geom.Size {
	compact := r.w.cards.compact || r.card.small
	shown := r.buttonsShown()
	for i, b := range r.chips {
		b.Disabled = !shown[i]
	}
	if r.gear != nil {
		r.gear.Tooltip = "Settings for " + r.card.name
		if sh, ok := r.w.shownOf(r.machine); ok {
			r.gear.Tooltip = "Edit on " + sh.KakelName + ": it shares " + r.card.name
		}
	}
	if r.kakelOpens() && len(r.chips) > chipTerminal {
		r.chips[chipTerminal].Icon = openWindowIcon
	}
	// A card laid for the first time, or turning into a line or back, is
	// laid anew at once.
	laid := r.headH != nil
	flipped := laid && r.headCompact != compact
	if len(r.chipFades) != len(r.chips) {
		r.chipFades = make([]*anim.Float, len(r.chips))
		r.rooms = make([]*anim.Float, len(r.chips))
		for i := range r.chips {
			r.chipFades[i] = anim.NewFloat(anim.OnOff(shown[i]))
			r.rooms[i] = anim.NewFloat(anim.OnOff(shown[i]))
			r.Add(r.chipFades[i], r.rooms[i])
		}
	}
	// A button that comes grows into its room as it fades in, the others
	// moving aside, and one that goes shrinks out of it as it fades out,
	// so none lies on another. in says a button is laid where it is
	// drawn and takes clicks, open how much of its room it takes, and
	// place that it takes any.
	settle := widget.Settle.Get(f.Theme)
	place := shown
	in := make([]bool, len(r.chips))
	open := make([]float32, len(r.chips))
	for i := range r.chips {
		fade, room, to := r.chipFades[i], r.rooms[i], anim.OnOff(shown[i])
		switch {
		case !laid || flipped:
			fade.Jump(to)
			room.Jump(to)
		case room.Target() != to:
			fade.Animate(to, settle)
			room.Animate(to, settle)
			f.RedrawAt(f.Now)
		}
		open[i] = min(max(room.Value(), 0), 1)
		in[i] = open[i] > 0.001 && fade.Value() > 0.01
		place[i] = open[i] > 0.001
	}
	// The name and who and where are drawn by the card, fading where
	// they are cut.
	kids.At(0).Layout(gunim.Constraints{})
	kids.At(1).Layout(gunim.Constraints{})
	// The status switch, when the machine has one: laid out with what
	// it says now, as short as room asks.
	var conn gunim.Child
	// connAt is where the switch goes, and connW how wide it is laid
	var connAt geom.Point
	var connW float32
	if r.conn != nil {
		conn = kids.At(2 + len(r.chips))
		r.conn.short, r.conn.sw.Bare = false, compact
		r.conn.sync(f.Now, nil)
	}
	// This computer has no connection to make: no switch.
	local := r.conn == nil
	if len(r.chipRects) != len(r.chips) {
		r.chipRects = make([]geom.Rect, len(r.chips))
	}
	clear(r.chipRects)
	// layout lays button i out as wide as the room it takes, all of its
	// width once its room is open, and no wider than most; it returns
	// that. One faded out is laid with no size, to take no click.
	layout := func(i int, most float32) geom.Size {
		if !place[i] {
			kids.At(2 + i).Layout(gunim.Constraints{})
			return geom.Size{}
		}
		k := kids.At(2 + i)
		s := k.Layout(gunim.Constraints{Max: geom.Sz(max(most, 0), cardChipHeight)})
		w := s.W * open[i]
		switch {
		case !in[i]:
			k.Layout(gunim.Constraints{})
		case open[i] < 1:
			s = k.Layout(gunim.Constraints{Min: geom.Sz(w, s.H), Max: geom.Sz(w, s.H)})
		}
		return geom.Sz(w, s.H)
	}
	// natural is how wide button i is once its words are out, or folded
	// away, as it will stand once it has moved there.
	natural := func(i int, folded bool) float32 {
		if !shown[i] {
			return 0
		}
		if r.twin == nil {
			r.twin = widget.NewButton("")
		}
		b := r.chips[i]
		r.twin.Icon, r.twin.Label, r.twin.Small = b.Icon, b.Label, b.Small
		r.twin.SetLabelFolded(folded, nil)
		return r.twin.Layout(gunim.Constraints{Max: geom.Sz(c.Max.W, cardChipHeight)}, f, gunim.Children{}).W
	}
	// words has the bottom buttons say their words, or fold them away,
	// which a narrow card says as the pointer rests on them instead. A
	// button growing into its room or shrinking out of it says none: its
	// words come only once it is all there, as they fit, and go first.
	words := func(on func(i int) bool) {
		for i, word := range r.chipWords() {
			say := on(i) && open[i] > 0.99 && r.rooms[i].Target() == 1
			r.chips[i].Label, r.chips[i].Tooltip = word, ""
			if !say {
				r.chips[i].Tooltip = word
			}
			// Folded or unfolded over frames where it shows; at once where
			// it doesn't, as before it grows in.
			u := r.w.cards.ui
			if !laid || flipped || !in[i] {
				u = nil
			}
			r.chips[i].SetLabelFolded(!say, u)
		}
	}
	for i, word := range r.chipWords() {
		// Measured by the words they will say
		r.chips[i].Label = word
	}
	h := r.cardHeight(f, compact, place, local)
	badge := float32(cardBadge)
	if compact {
		badge = 30
		words(func(int) bool { return false })
		// From the end: ⋯, the gear, the chip, Files, Terminal.
		x := c.Max.W - cardPad
		for _, i := range []int{chipMore, chipGear, -1, chipFiles, chipTerminal} {
			var s geom.Size
			if i < 0 {
				if local {
					continue
				}
				s = r.connLay(conn, true, !laid || flipped, c.Max.W, f)
				x -= s.W
				connAt, connW = geom.Pt(x, (h-s.H)/2), s.W
				x -= cardChipGap
				continue
			}
			if s = layout(i, c.Max.W); s.W == 0 {
				continue
			}
			x -= s.W
			if in[i] {
				r.chipRects[i] = geom.Rc(x, (h-s.H)/2, s.W, s.H)
			}
			x -= 2 * open[i]
		}
		r.textX = cardPad + badge + 10
		r.nameRoom, r.subRoom = max(0, x-4-r.textX), max(0, x-4-r.textX)
	} else {
		// The gear and ⋯ at the top right, close to the edge, as their
		// fill shows only under the pointer.
		x := c.Max.W - cardPad + 4
		for _, i := range []int{chipMore, chipGear} {
			s := layout(i, c.Max.W)
			if s.W == 0 {
				continue
			}
			x -= s.W
			if in[i] {
				r.chipRects[i] = geom.Rc(x, cardPad-4, s.W, s.H)
			}
		}
		r.textX = cardPad + badge + 10
		r.nameRoom = max(0, x-6-r.textX)
		r.subRoom = r.nameRoom
		// Along the bottom: as much as fits of the buttons' words and
		// the chip's.
		y := h - cardPad - cardChipHeight
		room := c.Max.W - 2*cardPad
		// judge is the room the card will have once the Machines pane's
		// rail has slid where it goes, which the words are judged by, so
		// they stay as they will be while the card widens or narrows with
		// the rail.
		judge := room + r.coming
		// The tags take their room too: the chip says less, and the
		// buttons lose their words, before a tag gives way.
		var tw float32
		tagW := make([]float32, len(r.tags))
		for i := range r.tags {
			if s := kids.At(2 + len(r.chips) + 1 + i).Layout(gunim.Constraints{Max: geom.Sz(room, cardChipHeight)}); s.W > 0 {
				tw += s.W + cardChipGap
				tagW[i] = s.W
			}
		}
		// fit says whether the buttons fit, saying their words or not, as
		// they stand once moved there.
		var cs geom.Size
		fit := func(on bool) bool {
			if local {
				cs = geom.Size{}
			} else {
				cs = conn.Layout(gunim.Constraints{Max: geom.Sz(judge, cardChipHeight)})
			}
			return natural(chipTerminal, !on)+natural(chipFiles, !on)+2*cardChipGap+cs.W+tw <= judge
		}
		// Short of room, the chip says less first: how long it has
		// been connected, then its words, leaving the switch in the
		// state's colour. Then the buttons lose theirs.
		fits := fit(true)
		if !fits && !local {
			r.conn.short = true
			r.conn.sync(f.Now, nil)
			fits = fit(true)
		}
		if !fits && !local {
			r.conn.sw.Bare = true
			fits = fit(true)
		}
		if !fits {
			fit(false)
		}
		// to is the switch as it stands once there, which the tags make
		// room for, and bare how narrow it goes, which the buttons leave
		// it.
		to := cs
		var bare float32
		if !local {
			sw := r.conn.sw
			was := sw.Bare
			sw.Bare = true
			bare = conn.Layout(gunim.Constraints{Max: geom.Sz(room, cardChipHeight)}).W + cardChipGap
			sw.Bare = was
			cs = r.connLay(conn, sw.Bare, !laid || flipped, room, f)
		}
		// The buttons say their words as they will once there: the switch
		// going bare takes only what they leave it, and a button growing
		// in says its words once it is all there.
		words(func(int) bool { return fits })
		x = cardPad
		for _, i := range []int{chipTerminal, chipFiles} {
			// Narrower than it will be, the card cuts a button's words
			// short rather than lay it on the switch, Terminal leaving
			// Files its icon.
			most := c.Max.W - cardPad - bare - x
			if i == chipTerminal {
				most -= (natural(chipFiles, true) + cardChipGap) * open[chipFiles]
			}
			s := layout(i, max(most, 0.01))
			if s.W == 0 {
				continue
			}
			if in[i] {
				r.chipRects[i] = geom.Rc(x, y, s.W, s.H)
			}
			x += s.W + cardChipGap*open[i]
		}
		r.tagsAt = x
		r.tagEnd = c.Max.W - cardPad
		if !local {
			r.tagEnd -= to.W + cardChipGap
		}
		// Nor does the switch, its words coming back, widen onto buttons
		// still folding theirs away, or onto the tags that stay: it takes
		// what they leave it.
		end := x
		for _, w := range tagW {
			if w > 0 && end+w <= r.tagEnd+0.5 {
				end += w + cardChipGap
			}
		}
		if most := c.Max.W - cardPad - end; !local && cs.W > most {
			sw := r.conn.sw
			bare := sw.Bare
			sw.Bare = true
			bw := conn.Layout(gunim.Constraints{Max: geom.Sz(room, cardChipHeight)}).W
			sw.Bare = bare
			if w := max(most, bw); w < cs.W {
				sw.Bare = false
				cs = conn.Layout(gunim.Constraints{Min: geom.Sz(w, 0), Max: geom.Sz(w, cardChipHeight)})
			} else {
				conn.Layout(gunim.Constraints{Min: geom.Sz(cs.W, 0), Max: geom.Sz(cs.W, cardChipHeight)})
			}
		}
		if !local {
			connAt, connW = geom.Pt(c.Max.W-cardPad-cs.W, y+(cardChipHeight-cs.H)/2), cs.W
		}
	}
	for i := range r.chips {
		kids.At(2 + i).Place(r.chipRects[i].Min)
	}
	if !local {
		// Moved by a button that comes or goes, it takes no click for a
		// moment: one meant for what stood there before would end the
		// connection. Its end, where its switch is: its words widen it
		// by themselves, and move nothing under the pointer.
		end := connAt.X + connW
		if r.connLaid && math.Abs(float64(end-r.connEnd)) > 0.01 {
			r.conn.hold()
		}
		r.connEnd, r.connLaid = end, true
		conn.Place(connAt)
	}
	// A share's tags, along the bottom after its buttons, where it has
	// any; none on a compact card.
	base := 2 + len(r.chips) + 1
	x := r.tagsAt
	fits, past := make([]bool, len(r.tags)), compact
	// cut is where the switch stands now, wider than it will be as its
	// words go: a tag fading out is narrowed to before it.
	cut := r.tagEnd
	if !local {
		cut = min(cut, connAt.X-cardChipGap)
	}
	r.tagCut = cut
	for i := range r.tags {
		k := kids.At(base + i)
		if compact {
			k.Layout(gunim.Constraints{})
			continue
		}
		s := k.Layout(gunim.Constraints{Max: geom.Sz(c.Max.W, cardChipHeight)})
		// No room left before the chip, judged by the room the card will
		// have once the rail has slid away: this tag and those after it
		// fade out where they stand. A tag is narrowed to before the chip
		// as it stands, so the chip widening never lies on one.
		past = past || x+s.W > r.tagEnd+r.coming+0.5
		if past || x+s.W > cut {
			s = k.Layout(gunim.Constraints{Max: geom.Sz(max(cut-x, 0.01), cardChipHeight)})
		}
		k.Place(geom.Pt(x, h-cardPad-cardChipHeight+(cardChipHeight-s.H)/2))
		fits[i] = !past
		if s.W > 0 {
			x += s.W + cardChipGap
		}
	}
	for i := len(r.tagFades); i < len(r.tags); i++ {
		fade := anim.NewFloat(anim.OnOff(fits[i]))
		r.tagFades = append(r.tagFades, fade)
		r.Add(fade)
	}
	for i := range r.tags {
		if to := anim.OnOff(fits[i]); r.tagFades[i].Target() != to {
			if compact {
				// The card turns into a line: its tags go with the rest of
				// its bottom row.
				r.tagFades[i].Jump(to)
				continue
			}
			r.tagFades[i].Animate(to, widget.Settle.Get(f.Theme))
			f.RedrawAt(f.Now)
		}
	}
	return geom.Sz(c.Max.W, h)
}

// connLay lays the card's switch out bare, or saying its words: going
// bare it narrows over frames, its words fading where they are cut and
// its chip's fill with them, and widens so again as they come back. jump
// takes it there at once, as on a card laid anew.
func (r *sideRow) connLay(conn gunim.Child, bare, jump bool, maxW float32, f gunim.Frame) geom.Size {
	to := anim.OnOff(!bare)
	if r.connWords == nil {
		r.connWords = anim.NewFloat(to)
		r.Add(r.connWords)
	}
	switch {
	case jump:
		r.connWords.Jump(to)
	case r.connWords.Target() != to:
		r.connWords.Animate(to, widget.Settle.Get(f.Theme))
		f.RedrawAt(f.Now)
	}
	r.conn.wear(bare)
	sw, v := r.conn.sw, min(max(r.connWords.Value(), 0), 1)
	limit := gunim.Constraints{Max: geom.Sz(maxW, cardChipHeight)}
	if v < 0.001 || v > 0.999 {
		sw.Bare = v < 0.5
		return conn.Layout(limit)
	}
	// On its way: laid saying its words, as wide as how far it is.
	sw.Bare = true
	bw := conn.Layout(limit).W
	sw.Bare = false
	fw := conn.Layout(limit).W
	w := bw + (fw-bw)*v
	return conn.Layout(gunim.Constraints{Min: geom.Sz(w, 0), Max: geom.Sz(w, cardChipHeight)})
}

// cardHeight is a card's header's height: a line when compact, else
// tall enough for its bottom row of buttons, or only for the badge when
// it has none, as what a removed kakel left. A change of the bottom row
// grows or shrinks it; one to or from compact, where the whole card
// changes, is taken at once.
func (r *sideRow) cardHeight(f gunim.Frame, compact bool, place [4]bool, local bool) float32 {
	to := float32(compactHeadHeight)
	if !compact {
		to = cardHeadHeight
		if !place[chipTerminal] && !place[chipFiles] && local && len(r.tags) == 0 {
			to = cardShortHeight
		}
	}
	if r.headH == nil {
		r.headH = anim.NewFloat(to)
		r.headCompact = compact
		r.Add(r.headH)
	}
	if r.headH.Target() != to {
		if compact != r.headCompact {
			r.headH.Jump(to)
		} else {
			r.headH.Animate(to, widget.Settle.Get(f.Theme))
			f.RedrawAt(f.Now)
		}
	}
	r.headCompact = compact
	return r.headH.Value()
}

// paintCard draws a header: the badge, the name and who and where,
// faded where they are cut, and the buttons.
func (r *sideRow) paintCard(p *paint.Painter, f gunim.Frame, box geom.Size, kids gunim.Children) {
	th := f.Theme
	info := r.card
	compact := r.w.cards.compact || info.small
	badge := float32(cardBadge)
	b := geom.Rc(cardPad, cardPad, badge, badge)
	if compact {
		badge = 30
		b = geom.Rc(cardPad, (box.H-badge)/2, badge, badge)
	}
	// The badge: the machine's letters on its colour, this computer's
	// laptop, or a kakel of the network's laptop or server, as People
	// shows it.
	fill := info.hue
	fill.A = 0x38
	p.RRect(b, 9, paint.Solid(fill))
	if ic, ok := r.badgeIcon(); ok {
		drawIcon(p, ic, b.Inset(geom.Uniform(badge/4)), info.hue, 1.8)
	} else {
		run := text.GoSans(true, false).Shape(info.badge, 14)
		run.Paint(p, geom.Pt(b.Center().X-run.Advance/2, b.Center().Y-run.Height()/2), info.hue)
	}
	// A kakel of the network: whether it is online, on the badge.
	defer r.paintPresence(p, f, b)
	name := text.Default().Shape(info.name, cardTitleSize.Get(th))
	sub := text.Default().Shape(info.sub, widget.CaptionSize.Get(th))
	top := float32(cardPad + 1)
	if compact {
		top = (box.H - name.Height() - sub.Height() - 2) / 2
	}
	cut := widget.TextFade.Get(th)
	at := geom.Pt(r.textX, top)
	name.PaintFaded(p, at, widget.Ink.Get(th), r.nameRoom, cut)
	r.nameAt = geom.Rc(at.X, at.Y, min(name.Advance, r.nameRoom), name.Height())
	r.nameCut = name.Advance > r.nameRoom
	at = geom.Pt(r.textX, top+name.Height()+2)
	if r.subSwap != nil && r.subSwap.Value() < 0.999 {
		r.paintSubSwap(p, th, at, cut)
	} else {
		sub.PaintFaded(p, at, look.Faint.Get(th), r.subRoom, cut)
	}
	r.subAt = geom.Rc(at.X, at.Y, min(sub.Advance, r.subRoom), sub.Height())
	r.subCut = sub.Advance > r.subRoom
	tags := 2 + len(r.chips) + 1
	for i := 2; i < kids.Len(); i++ {
		if c := i - 2; c < len(r.chips) && c < len(r.chipFades) {
			// A button coming or going, faded.
			t := r.chipFades[c].Value()
			if t <= 0.01 {
				continue
			}
			// One growing into its room, or shrinking out of it, draws
			// inside it, its icon too.
			growing := c < len(r.rooms) && r.rooms[c].Value() < 0.999
			if t < 0.99 || growing {
				box := r.chipRects[c].Inset(geom.Uniform(-8))
				if growing {
					box = r.chipRects[c]
				}
				end := p.Layer(paint.LayerOpts{Opacity: t, Bounds: box, Clip: growing})
				kids.At(i).Paint(p)
				end()
				continue
			}
		}
		if t := i - tags; len(r.tags) > 0 && t >= 0 && t < len(r.tagFades) {
			// A compact card has no room for a share's tags, and a card
			// fades out those past the room before its chip.
			v := r.tagFades[t].Value()
			if compact || v <= 0.01 {
				continue
			}
			if v < 0.99 {
				// The bottom row, where the tags stand, up to the chip: a
				// tag going for want of room never draws over it.
				row := geom.Rc(0, box.H-cardPad-cardChipHeight-8, max(r.tagCut, 0), cardChipHeight+16)
				end := p.Layer(paint.LayerOpts{Opacity: v, Bounds: row, Clip: true})
				kids.At(i).Paint(p)
				end()
				continue
			}
		}
		kids.At(i).Paint(p)
	}
	if compact && r.presence == nil {
		// The state as a dot on the badge's corner.
		state := info.state
		if info.hopOnly {
			state = cardConnected
		}
		_, c := pillOf(state, th)
		dot := geom.Rc(b.Max.X-8, b.Max.Y-8, 11, 11)
		p.RRect(dot, 5.5, paint.Solid(widget.CardFill.Get(th)))
		p.RRect(dot.Inset(geom.Uniform(2)), 3.5, paint.Solid(c))
	}
	if t := r.ring.Value(); t > 0.01 {
		c := widget.Accent.Get(th)
		c.A = uint8(float32(c.A) * min(t, 1))
		p.RRectStroke(geom.Rect{Max: box.Point()}.Inset(geom.Uniform(1)), 9, paint.Fill{}, paint.Stroke{Width: 1.5, Color: c})
	}
}

// cutWords is the whole of the name or of who and where under the
// pointer at pos, where it is cut, for its tooltip; "" elsewhere.
func (r *sideRow) cutWords(pos geom.Point) string {
	switch {
	case r.nameCut && r.nameAt.Contains(pos):
		return r.card.name
	case r.subCut && r.subAt.Contains(pos):
		return r.card.sub
	}
	return ""
}

// pillOf is a state's words and colour.
func pillOf(s cardState, th *theme.Live) (string, color.NRGBA) {
	return pillFor(cardInfo{state: s}, time.Time{}, th)
}

// pillFor is a card's pill's words and colour at now: a connected
// machine's round trip and how long it has been connected, once pinged.
func pillFor(c cardInfo, now time.Time, th *theme.Live) (string, color.NRGBA) {
	switch c.state {
	case cardLocal:
		return "local", widget.ToastSuccessInk.Get(th)
	case cardConnected:
		if c.silent {
			return "not answering", widget.ToastWarningInk.Get(th)
		}
		if c.rtt > 0 && !c.since.IsZero() {
			return roundTrip(c.rtt) + " · " + connectedFor(now.Sub(c.since)), widget.ToastSuccessInk.Get(th)
		}
		return "connected", widget.ToastSuccessInk.Get(th)
	case cardDialing:
		return "connecting", widget.ToastWarningInk.Get(th)
	case cardLost:
		return "connection lost", widget.DialogDangerInk.Get(th)
	}
	return "not connected", look.Faint.Get(th)
}

// roundTrip says a ping's round trip: in milliseconds, or seconds once
// it takes one.
func roundTrip(d time.Duration) string {
	switch {
	case d < time.Millisecond:
		return "<1 ms"
	case d < time.Second:
		return strconv.Itoa(int(d.Milliseconds())) + " ms"
	}
	return strconv.FormatFloat(d.Seconds(), 'f', 1, 64) + " s"
}

// connectedFor says how long a connection has stood, to the minute.
func connectedFor(d time.Duration) string {
	m := int(d.Minutes())
	switch {
	case m < 1:
		return "just now"
	case m < 60:
		return strconv.Itoa(m) + " min"
	case m < 24*60:
		s := strconv.Itoa(m/60) + " h"
		if m%60 != 0 {
			s += " " + strconv.Itoa(m%60) + " min"
		}
		return s
	}
	s := strconv.Itoa(m/(24*60)) + " d"
	if h := m % (24 * 60) / 60; h != 0 {
		s += " " + strconv.Itoa(h) + " h"
	}
	return s
}

// handleCard is a header's answer to the pointer and the keys: a press
// on its room gives it the keyboard; its buttons answer for themselves.
func (r *sideRow) handleCard(e input.Event, u *gunim.UI) bool {
	// Every event goes by the header's keys, so they hear the keyboard
	// leave, the window's own going included; a key pressed while the
	// menu is open is the menu's.
	if _, press := e.(input.KeyPress); !press || r.menu == nil {
		if act, took := actKey(&r.keys, e, anyMods); took {
			if act && r.menu == nil {
				r.w.openMachineMenu(r, u)
			}
			return true
		}
	}
	switch e := e.(type) {
	case input.PointerMove:
		if r.drag.starts(e.Pos) {
			r.cutTip.Handle(input.PointerLeave{}, u, r, "")
			r.carryCard(u)
			return true
		}
		r.cutTip.Handle(e, u, r, r.cutWords(e.Pos))
		return false
	case input.PointerLeave:
		r.cutTip.Handle(e, u, r, "")
		return false
	case input.PointerDown:
		if e.Button != input.ButtonPrimary {
			// Another button lets go of a press that might have dragged: its release may go elsewhere.
			r.drag = dragFrom{}
			return false
		}
		r.keys.Drop()
		u.Focus(r)
		if r.w.isSaved(r.machine) {
			r.drag.press(e.Pos)
		}
		return true
	case input.PointerUp:
		r.drag.down = false
		return false
	case input.DragEnd:
		r.drag = dragFrom{}
		if c := r.w.cards.cards[r.machine]; c != nil {
			c.away.Animate(0, widget.Settle.Get(u.Theme()))
		}
		return true
	case input.FocusGained:
		r.ring.Animate(1, widget.Quick.Get(u.Theme()))
		return false
	case input.FocusLost:
		r.ring.Animate(0, widget.Settle.Get(u.Theme()))
		return false
	case input.KeyPress:
		if r.menu != nil {
			if e.Key == input.KeyEscape || e.Key == input.KeyTab {
				r.closeMenu(u)
				return true
			}
			return r.menu.Key(e, u)
		}
		return r.cardKey(e, u)
	}
	return false
}

// cardKey is a header's answer to a key. The arrows go to what is above,
// below or beside it on the screen; Enter opens the menu of what opens
// on the machine, its first line a terminal; F opens the files, E edits
// the machine, Delete removes it, the menu key or Shift+F10 opens the
// menu too. With Ctrl or Alt held a key is the window's, as Ctrl+PageDown
// to the next tab.
func (r *sideRow) cardKey(e input.KeyPress, u *gunim.UI) bool {
	w, m := r.w, r.machine
	if e.Key == input.KeyMenu || e.Key == input.KeyF10 && e.Mods == input.ModShift {
		w.openMachineMenu(r, u)
		return true
	}
	if e.Mods != 0 {
		return false
	}
	switch e.Key {
	case input.KeyUp, input.KeyDown, input.KeyLeft, input.KeyRight:
		w.cards.move(r, e.Key, u)
	case input.KeyHome:
		w.focusRow("", 1, u)
	case input.KeyEnd:
		w.focusRowsAway(r.key, len(w.cards.keys()), u)
	case input.KeyPageUp, input.KeyPageDown:
		step := sidebarPage
		if e.Key == input.KeyPageUp {
			step = -step
		}
		w.focusRowsAway(r.key, step, u)
	case input.KeyF:
		if key, ok := shareKeyOf(m); ok {
			u.Send(w, app.OpenSharedFolder{Share: key})
			break
		}
		u.Send(w, app.OpenFilesOn{Machine: m})
	case input.KeyE:
		if _, ok := shareKeyOf(m); ok {
			return false
		}
		u.Send(w, app.ShowMachine{Machine: m})
	case input.KeyM:
		if !w.isSaved(m) {
			return false
		}
		w.openMachineMoveMenu(r, u)
	case input.KeyJ:
		if !w.isSaved(m) {
			return false
		}
		w.toggleCardSize(m, u)
	case input.KeyDelete:
		if key, ok := shareKeyOf(m); ok {
			// A share once it ended: removed from the pane.
			if j, ok := w.joinedOf(key); ok && j.Stands == app.JoinedOver {
				u.Send(w, app.ForgetShare{Share: key})
			}
			break
		}
		if m != machines.Local && slices.ContainsFunc(w.saved, func(h remote.Host) bool { return machines.ID(h.ID) == m }) {
			w.confirmRemove(m, u)
		}
	case input.KeyEscape:
		// Back to the pane last worked in, wherever it is.
		if id := w.lastWorked; id != "" && id != w.focused {
			u.Send(r, app.FocusPane{Pane: id})
		} else if n := w.focusNode(w.focused, u); n != nil {
			u.Focus(n)
		}
	default:
		return false
	}
	return true
}

// move gives the keyboard to what is next to from on the screen, the
// way key points: the nearest header or row past from's edge, the one
// most in line with it first. Down from a header is the first row under
// it; down from a card's last row, the card below.
func (s *serverCards) move(from gunim.Node, key input.Key, u *gunim.UI) {
	cur, ok := u.Bounds(from)
	if !ok {
		return
	}
	var best gunim.Node
	bestScore := float32(-1)
	var nodes []gunim.Node
	for _, k := range s.keys() {
		if row, ok := s.row(k); ok && row.takesKeys() {
			nodes = append(nodes, row)
		}
	}
	for _, h := range s.heads {
		if h.Focusable() && u.Presence(h) != gunim.Exiting {
			nodes = append(nodes, h)
		}
	}
	for _, row := range nodes {
		if row == from {
			continue
		}
		b, ok := u.Bounds(row)
		if !ok {
			continue
		}
		var along, across float32
		switch key {
		case input.KeyDown:
			along, across = b.Min.Y-cur.Max.Y, b.Center().X-cur.Center().X
		case input.KeyUp:
			along, across = cur.Min.Y-b.Max.Y, b.Center().X-cur.Center().X
		case input.KeyRight:
			along, across = b.Min.X-cur.Max.X, b.Center().Y-cur.Center().Y
		case input.KeyLeft:
			along, across = cur.Min.X-b.Max.X, b.Center().Y-cur.Center().Y
		}
		if key == input.KeyDown || key == input.KeyUp {
			_, fromHead := from.(*groupHead)
			if _, toHead := row.(*groupHead); toHead && cur.Center().X >= b.Min.X && cur.Center().X <= b.Max.X {
				// A heading spans its group: every card under it is in line with it.
				across = 0
			} else if fromHead {
				// From a heading, the first card in its row.
				across = b.Min.X - cur.Min.X
			}
		}
		if along < -1 {
			continue
		}
		score := max(along, 0) + 3*abs32(across)
		if best == nil || score < bestScore {
			best, bestScore = row, score
		}
	}
	if best != nil {
		u.Focus(best)
		u.Reveal(best)
	}
}

// abs32 is x without its sign.
func abs32(x float32) float32 {
	if x < 0 {
		return -x
	}
	return x
}

// at is the header of the card at p, in the window's space, or nil.
func (s *serverCards) at(p geom.Point, u *gunim.UI) gunim.Node {
	for _, m := range s.order {
		c := s.cards[m]
		if box, ok := u.Bounds(c); ok && box.Contains(p) {
			return c.head
		}
	}
	return nil
}

// first is the first card's header, for the keyboard to come to, or nil
// with no card.
func (s *serverCards) first() gunim.Node {
	if len(s.order) == 0 {
		return nil
	}
	return s.cards[s.order[0]].head
}

// menuAnchor is where a heading's menu opens from: its ⋯ on a card, its
// plus otherwise.
func (r *sideRow) menuAnchor(box geom.Size, _ *theme.Live) geom.Rect {
	if r.menuAt != nil {
		return geom.Rect{Min: *r.menuAt, Max: *r.menuAt}
	}
	if r.card != nil && len(r.chipRects) == len(r.chips) {
		// Its ⋯, or the last button shown where it has none.
		if !r.chipRects[chipMore].Empty() {
			return r.chipRects[chipMore]
		}
		for i := len(r.chipRects) - 1; i >= 0; i-- {
			if !r.chipRects[i].Empty() {
				return r.chipRects[i]
			}
		}
	}
	return geom.Rect{Min: geom.Pt(box.W-plusWidth-6, 0), Max: box.Point()}
}
