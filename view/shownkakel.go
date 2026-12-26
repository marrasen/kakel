package view

import (
	"slices"

	"github.com/marrasen/gunim"
	"github.com/marrasen/gunim/anim"
	"github.com/marrasen/gunim/icon"
	"github.com/marrasen/gunim/widget"

	"github.com/marrasen/kakel/app"
	"github.com/marrasen/kakel/machines"
)

// Machines of one kakel (#354) in the Machines pane. A machine another
// kakel shows stands under YOUR COMPUTERS, right after that kakel's card,
// saying it is reached through it; its card greys out while the kakel
// is away, and comes back as it returns. Machines a removed kakel left
// stand grey under LEFT BY REMOVED KAKELS, each with Delete and Take
// over in its menu, for a laptop or desktop.

// shownRows adds a heading for each machine the other kakels show, and
// each one removed kakels left, that has none yet, so each has a card.
func shownRows(rows []sideItem, shown []app.NetShown, left []app.NetLeft) []sideItem {
	add := func(m machines.ID, name string) {
		key := "machine:" + string(m)
		if !slices.ContainsFunc(rows, func(r sideItem) bool { return r.key == key }) {
			rows = append(rows, sideItem{key: key, text: name, heading: true})
		}
	}
	for _, sh := range shown {
		add(sh.ID, sh.Name)
	}
	for _, l := range left {
		add(l.ID, l.Name)
	}
	return rows
}

// shownOf is the machine another kakel shows whose ID m is.
func (w *Window) shownOf(m machines.ID) (app.NetShown, bool) {
	if _, _, ok := m.Shown(); !ok {
		return app.NetShown{}, false
	}
	i := slices.IndexFunc(w.netShown, func(sh app.NetShown) bool { return sh.ID == m })
	if i < 0 {
		return app.NetShown{}, false
	}
	return w.netShown[i], true
}

// leftOf is the machine a removed kakel left whose grey card's ID m is.
func (w *Window) leftOf(m machines.ID) (app.NetLeft, bool) {
	_, left := app.IsLeft(m)
	_, lost := app.IsLost(m)
	if !left && !lost {
		return app.NetLeft{}, false
	}
	i := slices.IndexFunc(w.netLeft, func(l app.NetLeft) bool { return l.ID == m })
	if i < 0 {
		return app.NetLeft{}, false
	}
	return w.netLeft[i], true
}

// shownCard makes c the card of the machine sh another kakel shows: it
// stands under YOUR COMPUTERS, says which kakel it is reached through, and
// greys out while that kakel is away and the machine is not connected.
func (w *Window) shownCard(c *cardInfo, sh app.NetShown) {
	c.section = sectionKakels
	online := false
	if d, ok := w.kakelOf(machines.NetID(sh.Kakel)); ok {
		online = d.Online
	}
	where := "through " + sh.KakelName
	switch {
	case !online && w.netAway != "":
		where += ", can't reach " + w.netAway
	case !online:
		where = sh.KakelName + " is away"
	}
	c.sub = where + " · " + sh.Address
	c.faint = !online && !isOn(*c)
}

// leftCard is the grey card of what a removed kakel left.
func leftCard(l app.NetLeft) cardInfo {
	c := cardInfo{name: l.Name, badge: badgeOf(l.Name), hue: hueOf(l.Name), section: sectionLeft, faint: true}
	c.sub = "from " + l.From + ", removed"
	if l.Address != "" {
		c.sub += " · " + l.Address
	}
	if l.Lost {
		c.badge, c.sub = "?", l.Note
	}
	return c
}

// isLeftCard reports whether m is the grey card of what a removed kakel
// left: no connection, only its menu.
func isLeftCard(m machines.ID) bool {
	_, left := app.IsLeft(m)
	_, lost := app.IsLost(m)
	return left || lost
}

// syncFaint greys the card out, or brings it back, as its machine's
// state says: at once for a card just made, and fading otherwise.
func (c *serverCard) syncFaint(fresh bool, u *gunim.UI) {
	to := anim.OnOff(c.info.faint)
	if fresh || u == nil {
		c.faint.Jump(to)
		return
	}
	if c.faint.Target() != to {
		c.faint.Animate(to, widget.Settle.Get(u.Theme()))
		u.Invalidate()
	}
}

// addLeftItems adds, to the menu of what a removed kakel left, what may
// be done with it: Delete and Take over on a laptop or desktop, Dismiss
// for the records no copy here holds.
func (w *Window) addLeftItems(m machines.ID, add func(*icon.Icon, string, func(*gunim.UI))) {
	send := func(in gunim.Intent) func(*gunim.UI) { return func(u *gunim.UI) { u.Send(w, in) } }
	if from, ok := app.IsLost(m); ok {
		add(icon.X, "Dismiss", send(app.DismissLost{From: from}))
		return
	}
	rec, ok := app.IsLeft(m)
	if !ok {
		return
	}
	if !w.netShares {
		add(nil, "A laptop or desktop deletes or takes it over", nil)
		return
	}
	add(nil, "Left by a removed kakel", nil)
	add(icon.Share2, "Take Over", send(app.TakeOverLeft{Rec: rec}))
	add(icon.Trash2, "Delete", send(app.DeleteLeft{Rec: rec}))
}

// showing reports whether this kakel shows its machine m to its other
// kakels.
func (w *Window) showing(m machines.ID) bool { return slices.Contains(w.netShowing, m) }
