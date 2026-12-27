package guestview

import (
	"math"

	"github.com/marrasen/gunim"
	"github.com/marrasen/gunim/anim"
	"github.com/marrasen/gunim/geom"
	"github.com/marrasen/gunim/icon"
	"github.com/marrasen/gunim/paint"
	"github.com/marrasen/gunim/theme"
	"github.com/marrasen/gunim/widget"
)

// The measures of the bar over the window: how tall it is, the room at
// its ends and between its parts, its icon, how far the state swings as
// it shakes, the least room for the title and who shares it, and the size
// of the latter.
var (
	barHeight = theme.TextRow("kakel.page.bar.height", 40)
	barPad    = theme.Length("kakel.page.bar.pad", 10)
	barGap    = theme.Length("kakel.page.bar.gap", 8)
	barIcon   = theme.Length("kakel.page.bar.icon", 20)
	barShake  = theme.Length("kakel.page.bar.shake", 12)
	barBy     = theme.Length("kakel.page.bar.by", 110)
	barSmall  = theme.FontSize("kakel.page.bar.small", 12)
)

// bar is over the window: the pane the guest is in, and under that who
// shares it, which no title takes the room of, whether the guest may type,
// the way back to following the host while it does not, the way back to
// the host's arrangement while the guest has its own, and the way out.
// While the connection is lost, none of the ways is there: the veil says
// how it stands, and has a way out of its own.
type bar struct {
	anim.Group
	w *windowPage
	// title fades from one pane's title to the next, and titleOf is the
	// pane whose title it shows.
	title   *widget.Pages
	titleOf string
	by      *widget.Label
	// watch and types say whether the guest may type: one shows at a
	// time, and swing is how far they are shaken to the side.
	types, watch *widget.Badge
	swing        *anim.Float
	// fill fills the screen, and leave and leaveIcon leave, the one with
	// room for the word and the other not. In full screen the bar folds
	// away, and the window has the way back.
	fill, leave, leaveIcon *widget.Fold
	short, lost            bool
	// follow and followIcon follow the host again, the one with room for
	// the word and the other not, and own says the guest does not follow.
	follow, followIcon *widget.Fold
	followButton       *widget.Button
	followIconButton   *widget.IconButton
	own                bool
	// arrange and arrangeIcon arrange the panes like the host's again, as
	// follow and followIcon do, and arranged says the guest has its own.
	arrange, arrangeIcon *widget.Fold
	arrangeButton        *widget.Button
	arrangeIconButton    *widget.IconButton
	arranged             bool
}

func newBar(w *windowPage) *bar {
	b := &bar{w: w, title: widget.NewPages(barTitle("")), by: widget.NewLabel(""), types: widget.NewBadge(canType), watch: widget.NewBadge(canWatch),
		swing: anim.NewFloat(0)}
	b.Add(b.swing)
	b.title.InTurn = true
	b.by.MaxLines, b.by.Color, b.by.Size = 1, quietInk, barSmall
	b.types.Ink, b.watch.Ink = mayInk, watchInk
	b.types.SetHidden(!w.st.CanType || w.st.Lost, nil)
	b.watch.SetHidden(w.st.CanType || w.st.Lost, nil)
	b.lost = w.st.Lost
	b.fill = sideFold(iconButton(icon.Maximize, "Full Screen", func(u *gunim.UI) { u.SetFullScreen(true) }), w.p.cfg.CanFill)
	leave := widget.NewButton("Leave")
	// The keyboard stays in the terminal.
	leave.Icon, leave.Ghost, leave.KeepFocus = icon.LogOut, true, true
	leave.OnClick = func(u *gunim.UI) gunim.Intent {
		w.p.askLeave(u)
		return nil
	}
	b.leave = sideFold(leave, true)
	b.leaveIcon = sideFold(iconButton(icon.LogOut, "Leave", w.p.askLeave), false)
	b.followButton = widget.NewButton(followWord(w.st.HostName))
	b.followButton.Icon, b.followButton.Ghost, b.followButton.KeepFocus = icon.LocateFixed, true, true
	b.followButton.OnClick = func(u *gunim.UI) gunim.Intent {
		w.followHost(u)
		return nil
	}
	b.follow = sideFold(b.followButton, false)
	b.followIconButton = iconButton(icon.LocateFixed, followWord(w.st.HostName), w.followHost)
	b.followIcon = sideFold(b.followIconButton, false)
	b.arrangeButton = widget.NewButton(arrangeWord(w.st.HostName))
	b.arrangeButton.Icon, b.arrangeButton.Ghost, b.arrangeButton.KeepFocus = icon.LayoutDashboard, true, true
	b.arrangeButton.OnClick = func(u *gunim.UI) gunim.Intent {
		w.arrangeLikeHost(u)
		return nil
	}
	b.arrange = sideFold(b.arrangeButton, false)
	b.arrangeIconButton = iconButton(icon.LayoutDashboard, arrangeWord(w.st.HostName), w.arrangeLikeHost)
	b.arrangeIcon = sideFold(b.arrangeIconButton, false)
	return b
}

// barTitle is the title of the pane the guest is in, as the bar shows it.
func barTitle(s string) *widget.Label {
	l := widget.NewLabel(s)
	l.MaxLines, l.Face = 1, widget.BoldFont
	return l
}

// retitle shows title, the title of pane id, the pane the guest is in.
// A new pane's title fades in. The same pane's new title takes the old
// one's place at once, as its tab's does: a program that names its
// terminal many times a second would have the bar blink.
func (b *bar) retitle(id, title string, u *gunim.UI) {
	if l, ok := b.title.Page().(*widget.Label); ok && id == b.titleOf {
		l.Text = title
		u.Invalidate()
		return
	}
	b.titleOf = id
	at := u
	if u.Presence(b) == gunim.Exiting {
		// Not on the screen yet: as it is when it comes.
		at = nil
	}
	b.title.Show(barTitle(title), geom.Point{}, at)
}

// iconButton is a button of an icon, named for what it does.
func iconButton(ic *icon.Icon, name string, do func(u *gunim.UI)) *widget.IconButton {
	b := widget.NewIconButton(ic, name)
	b.KeepFocus = true
	b.OnClick = func(u *gunim.UI) gunim.Intent {
		do(u)
		return nil
	}
	return b
}

// sideFold folds a node to the side.
func sideFold(n gunim.Node, open bool) *widget.Fold {
	f := widget.NewFold(n, open)
	f.Axis = widget.Horizontal
	return f
}

// update shows st.
func (b *bar) update(st State, u *gunim.UI) {
	b.by.Text = "Shared by " + hostOr(st.HostName)
	b.followButton.Label = followWord(st.HostName)
	b.followIconButton.Tooltip = followWord(st.HostName)
	b.arrangeButton.Label = arrangeWord(st.HostName)
	b.arrangeIconButton.Tooltip = arrangeWord(st.HostName)
	types, watch := st.CanType && !st.Lost, !st.CanType && !st.Lost
	switch {
	case types && b.types.Hidden():
		u.Announce(canType)
	case watch && b.watch.Hidden():
		u.Announce(canWatch)
	}
	b.types.SetHidden(!types, u)
	b.watch.SetHidden(!watch, u)
	if st.Lost != b.lost {
		b.lost = st.Lost
		b.leaves(u)
	}
}

// following hears whether the guest follows the host.
func (b *bar) following(on bool, u *gunim.UI) {
	b.own = !on
	b.leaves(u)
}

// arranging hears whether the guest has its own arrangement.
func (b *bar) arranging(on bool, u *gunim.UI) {
	b.arranged = on
	b.leaves(u)
}

// narrow has the bar do with less room, or not.
func (b *bar) narrow(on bool, u *gunim.UI) {
	b.short = on
	b.leaves(u)
}

// leaves has the ways back and out that there is room for show.
func (b *bar) leaves(u *gunim.UI) {
	b.leave.SetOpen(!b.short && !b.lost, u)
	b.leaveIcon.SetOpen(b.short && !b.lost, u)
	b.follow.SetOpen(!b.short && !b.lost && b.own, u)
	b.followIcon.SetOpen(b.short && !b.lost && b.own, u)
	b.arrange.SetOpen(!b.short && !b.lost && b.arranged, u)
	b.arrangeIcon.SetOpen(b.short && !b.lost && b.arranged, u)
}

// shake swings what says the guest may only watch.
func (b *bar) shake(u *gunim.UI) {
	if b.swing.Active() {
		return
	}
	const swings = 0.2
	anim.Kick(b.swing, 2*math.Pi/swings, anim.Spring{Response: swings, Damping: 0.16})
	u.Invalidate()
}

// Children implements [gunim.Composite].
func (b *bar) Children() []gunim.Node {
	return []gunim.Node{b.title, b.by, b.types, b.watch, b.fill, b.leaveIcon, b.leave, b.followIcon, b.follow, b.arrangeIcon, b.arrange}
}

// Layout implements [gunim.Node]: from its right end in, and the title
// over who shares it in what is left. It is as tall as it is, whatever
// the fold it is in has room for.
func (b *bar) Layout(c gunim.Constraints, f gunim.Frame, kids gunim.Children) geom.Size {
	th := f.Theme
	size := geom.Sz(c.Max.W, barHeight.Get(th))
	gap := barGap.Get(th)
	x := size.W - barPad.Get(th)
	left := barPad.Get(th) + barIcon.Get(th) + gap
	// right places a part at the right end of what is left.
	right := func(i int, space float32) {
		s := kids.At(i).Layout(gunim.Constraints{Max: geom.Sz(0, size.H)})
		x -= s.W
		kids.At(i).Place(geom.Pt(x, (size.H-s.H)/2))
		x -= space * min(s.W/24, 1)
	}
	right(6, gap)
	right(5, gap)
	right(4, gap)
	// The ways back to following and to the host's arrangement, and what
	// says whether the guest may type, leave the title room for who shares
	// it: a long name is cut.
	for _, i := range []int{8, 7, 10, 9} {
		s := kids.At(i).Layout(gunim.Constraints{Max: geom.Sz(max(x-left-barBy.Get(th), 1), size.H)})
		x -= s.W
		kids.At(i).Place(geom.Pt(x, (size.H-s.H)/2))
		x -= gap * min(s.W/24, 1)
	}
	swing := barShake.Get(th) * b.swing.Value()
	for _, i := range []int{3, 2} {
		s := kids.At(i).Layout(gunim.Constraints{Max: geom.Sz(max(x-left-barBy.Get(th), 1), size.H)})
		x -= s.W
		kids.At(i).Place(geom.Pt(x+swing, (size.H-s.H)/2))
	}
	x -= gap
	room := geom.Sz(max(x-left, 1), size.H)
	ts := kids.At(0).Layout(gunim.Constraints{Max: room})
	bs := kids.At(1).Layout(gunim.Constraints{Max: room})
	y := (size.H - ts.H - bs.H) / 2
	kids.At(0).Place(geom.Pt(left, y))
	kids.At(1).Place(geom.Pt(left, y+ts.H))
	return size
}

// Paint implements [gunim.Node].
func (b *bar) Paint(p *paint.Painter, f gunim.Frame, box geom.Size, kids gunim.Children) {
	th := f.Theme
	p.RRect(geom.Rect{Max: box.Point()}, 0, paint.Solid(widget.MenubarFill.Get(th)))
	s := barIcon.Get(th)
	p.Image(appIcon(), geom.Rc(barPad.Get(th), (box.H-s)/2, s, s), paint.ImageOpts{Opacity: 1})
	for k := range kids.All {
		k.Paint(p)
	}
}
