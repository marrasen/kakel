package view

import (
	"image/color"
	"net"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/marrasen/gunim"
	"github.com/marrasen/gunim/anim"
	"github.com/marrasen/gunim/geom"
	"github.com/marrasen/gunim/icon"
	"github.com/marrasen/gunim/paint"
	"github.com/marrasen/gunim/text"
	"github.com/marrasen/gunim/theme"
	"github.com/marrasen/gunim/widget"

	"github.com/marrasen/kakel/app"
	"github.com/marrasen/kakel/look"
	"github.com/marrasen/kakel/machines"
	"github.com/marrasen/kakel/words"
)

// The Machines pane shows the user's other kakels, the kakels of their
// network, under YOUR COMPUTERS, above the folders: each a card with its
// name and badge, a dot on the badge's corner that is green while the
// kakel is online and fades to grey as it goes away, "last seen 3 h
// ago" once it has, or that the hub can't be reached while nobody can say,
// and a chip saying the path to it. Its first button,
// Open Window, opens a window on it, through the network relay, by
// roster: no code and no fingerprint.

// kakelRows adds a heading for each kakel of the network that has none
// yet, so it has a card even with nothing open on it.
func kakelRows(rows []sideItem, kakels []app.NetDevice) []sideItem {
	for _, d := range kakels {
		if d.This || d.Machine == "" {
			continue
		}
		key := "machine:" + string(d.Machine)
		if slices.ContainsFunc(rows, func(r sideItem) bool { return r.key == key }) {
			continue
		}
		rows = append(rows, sideItem{key: key, text: d.Name, heading: true})
	}
	return rows
}

// kakelOf is the kakel of the network whose machine m is, and false for
// any other machine.
func (w *Window) kakelOf(m machines.ID) (app.NetDevice, bool) {
	if _, ok := m.NetDevice(); !ok {
		return app.NetDevice{}, false
	}
	i := slices.IndexFunc(w.kakels, func(d app.NetDevice) bool { return d.Machine == m })
	if i < 0 {
		return app.NetDevice{}, false
	}
	return w.kakels[i], true
}

// kakelCard is what the card of the kakel d shows.
func (w *Window) kakelCard(m machines.ID, d app.NetDevice, now time.Time) cardInfo {
	c := cardInfo{name: d.Name, badge: badgeOf(d.Name), hue: hueOf(d.Name), section: sectionKakels, kakel: &d}
	role := "laptop or desktop"
	if d.Role == "server" {
		role = "server"
	}
	switch {
	case slices.Contains(w.dialing, m):
		c.state = cardDialing
	case slices.Contains(w.dropped, m):
		c.state = cardLost
	case slices.Contains(w.connected, m) || slices.ContainsFunc(w.remoteWindows, func(rw app.RemoteWindow) bool { return rw.Name == m }):
		c.state = cardConnected
	}
	for _, info := range w.machineList {
		if info.ID == m {
			c.since, c.rtt, c.silent, c.traffic = info.Since, info.RTT, info.Silent, info.Traffic
		}
	}
	c.sub = role + " · " + seenWords(d, now)
	if w.netAway != "" && !d.Online {
		// Nobody can tell whether it is online: why, in the place of what
		// kind it is, which its badge shows.
		c.sub = awayWords(w.netAway, d, now)
	}
	return c
}

// awayWords says, of the kakel d, that what the kakels meet at, away,
// can't be reached, and when d was last seen: by the clock, as that moment
// stays while nothing new is heard.
func awayWords(away string, d app.NetDevice, now time.Time) string {
	s := "Can't reach " + away
	if d.Seen.IsZero() {
		return s + ", not seen yet"
	}
	return s + ", last seen " + clockAt(d.Seen, now)
}

// seenWords says whether the kakel d is online, or when it was last
// seen.
func seenWords(d app.NetDevice, now time.Time) string {
	switch {
	case d.Online:
		return "online"
	case d.Seen.IsZero():
		return "not seen yet"
	}
	return "last seen " + words.Ago(now.Sub(d.Seen))
}

// pathWords is what the path chip of the kakel d says, "" for none: how
// it is reached, while it is online or connected, as "direct, 1 ms" or
// "via picard, 15 ms", with the round trip once one is pinged.
func pathWords(d app.NetDevice, relay string) string {
	rtt := ""
	if ms := rttWords(d.RTT); ms != "" {
		rtt = ", " + ms
	}
	if d.Path == "direct" {
		return "direct" + rtt
	}
	via := relayHostOf(d.Via)
	if via == "" {
		via = relay
	}
	if via == "" || (!d.Online && d.Path == "") {
		return ""
	}
	if d.Path == "" {
		rtt = ""
	}
	return "via " + via + rtt
}

// rttWords is a round trip as the path chip says it, "" for none.
func rttWords(d time.Duration) string {
	if d <= 0 {
		return ""
	}
	return strconv.FormatInt(max(d.Milliseconds(), 1), 10) + " ms"
}

// makeKakelTags gives a kakel's card its path chip, once.
func (r *sideRow) makeKakelTags() {
	if r.tags != nil {
		return
	}
	r.tags = []*widget.Badge{widget.NewBadge("")}
	r.presence = anim.NewFloat(0)
	r.Add(r.presence)
}

// syncKakel shows the kakel d on its card: the path chip changes its
// words in place, and grows in or shrinks out as it comes and goes; the
// dot fades between online and away.
func (r *sideRow) syncKakel(d *app.NetDevice, relay string, u *gunim.UI) {
	if d == nil || len(r.tags) == 0 || r.presence == nil {
		return
	}
	path := r.tags[0]
	// Its words and ink fade from the old path to the new.
	path.Ink = look.Faint
	if d.Path == "direct" {
		path.Ink = widget.ToastSuccessInk
	}
	if says := pathWords(*d, relay); says != "" {
		path.Text = says
	}
	path.SetHidden(pathWords(*d, relay) == "", u)
	if u == nil {
		r.presence.Jump(anim.OnOff(d.Online))
		return
	}
	if to := anim.OnOff(d.Online); r.presence.Target() != to {
		r.presence.Animate(to, widget.Settle.Get(u.Theme()))
		u.Invalidate()
	}
}

// badgeIcon is the icon a card's badge shows in place of letters: this
// computer's laptop, and a kakel of the network's laptop or server, as
// People has them.
func (r *sideRow) badgeIcon() (*icon.Icon, bool) {
	switch {
	case r.machine == machines.Local:
		return icon.Laptop, true
	case r.card != nil && r.card.kakel != nil:
		return roleIcon(r.card.kakel.Role), true
	}
	return nil, false
}

// roleIcon is the icon of a kakel of the given role.
func roleIcon(role string) *icon.Icon {
	if role == "server" {
		return icon.Server
	}
	return icon.Laptop
}

// swapSub fades a card's who and where from the words it said to the
// words it says now, as a kakel's "online" turns "last seen just now".
func (r *sideRow) swapSub(said, says string, u *gunim.UI) {
	if said == says || u == nil {
		return
	}
	if r.subSwap == nil {
		r.subSwap = anim.NewFloat(1)
		r.Add(r.subSwap)
	}
	r.subWas = said
	r.subSwap.Jump(0)
	r.subSwap.Animate(1, widget.Settle.Get(u.Theme()))
	u.Invalidate()
}

// paintSubSwap draws a card's who and where at at while it fades from
// subWas to the words now: the parts both say stay as they are, and
// only what changed fades, the words before out as the new ones come
// in, each cut at cut where it runs past the room.
func (r *sideRow) paintSubSwap(p *paint.Painter, th *theme.Live, at geom.Point, cut float32) {
	t := min(max(r.subSwap.Value(), 0), 1)
	ink, size := look.Faint.Get(th), widget.CaptionSize.Get(th)
	keep := keptLead(r.subWas, r.card.sub)
	lead := text.Default().Shape(keep, size)
	lead.PaintFaded(p, at, ink, r.subRoom, cut)
	room := r.subRoom - lead.Advance
	if room <= 0 {
		return
	}
	rest := geom.Pt(at.X+lead.Advance, at.Y)
	was := text.Default().Shape(r.subWas[len(keep):], size)
	was.PaintFaded(p, rest, fade(ink, 1-t), room, cut)
	now := text.Default().Shape(r.card.sub[len(keep):], size)
	now.PaintFaded(p, rest, fade(ink, t), room, cut)
}

// keptLead is the lead a and b share, up to and with the last " · "
// both have there: "laptop or desktop · " of "laptop or desktop ·
// online" and "laptop or desktop · last seen just now".
func keptLead(a, b string) string {
	n := 0
	for n < len(a) && n < len(b) && a[n] == b[n] {
		n++
	}
	i := strings.LastIndex(a[:n], subSep)
	if i < 0 {
		return ""
	}
	return a[:i+len(subSep)]
}

// subSep parts what a card's who and where says.
const subSep = " · "

// paintPresence draws the dot on the badge b's corner: green while the
// kakel is online, grey while it is away, faded between.
func (r *sideRow) paintPresence(p *paint.Painter, f gunim.Frame, b geom.Rect) {
	if r.presence == nil {
		return
	}
	th := f.Theme
	on, away := widget.ToastSuccessInk.Get(th), look.Faint.Get(th)
	c := mixColour(away, on, r.presence.Value())
	dot := geom.Rc(b.Max.X-8, b.Max.Y-8, 12, 12)
	p.RRect(dot, 6, paint.Solid(widget.CardFill.Get(th)))
	p.RRect(dot.Inset(geom.Uniform(2)), 4, paint.Solid(c))
}

// mixColour is t of the way from a to b.
func mixColour(a, b color.NRGBA, t float32) color.NRGBA {
	t = min(max(t, 0), 1)
	mix := func(x, y uint8) uint8 { return uint8(float32(x) + (float32(y)-float32(x))*t + 0.5) }
	return color.NRGBA{R: mix(a.R, b.R), G: mix(a.G, b.G), B: mix(a.B, b.B), A: mix(a.A, b.A)}
}

// kakelOpens reports whether the card is a kakel of the network's, whose
// first button is Open Window: a window on it, through the network relay
// while it is not connected, or the one open on it already.
func (r *sideRow) kakelOpens() bool {
	_, ok := r.machine.NetDevice()
	return ok && r.card != nil
}

// kakelAway reports whether the card is a kakel of the network's that is
// not connected: nothing but Open Window needs it connected.
func (r *sideRow) kakelAway() bool { return r.kakelOpens() && r.card.state != cardConnected }

// openWindowIcon is the icon of Open Window.
var openWindowIcon = icon.AppWindow

// kakelOpenPrefix starts the palette's ID of a kakel of the network's
// line, before its device ID.
const kakelOpenPrefix = "kakel.open."

// kakelNote is what the palette and the launcher say beside a kakel of
// the network's name.
func kakelNote(d app.NetDevice) string {
	if d.Role == "server" {
		return "your server, in your network"
	}
	return "your kakel, in your network"
}

// firstReached is what a kakel's card calls the first relay in the
// roster's order this kakel holds its control socket on, as a kakel not
// connected to yet would be reached through: the first relay when none is
// reached. A hub is called by its public name, never its made-up one
// (app.NetRelay.Called).
func firstReached(n app.NetworkState) string {
	for _, r := range n.Relays {
		if r.Reached {
			return relayCalledOf(r)
		}
	}
	if len(n.Relays) > 0 {
		return relayCalledOf(n.Relays[0])
	}
	return n.Relay
}

// relayCalledOf is what a kakel's card calls the relay rl: its Called,
// or where it is when that is unset.
func relayCalledOf(rl app.NetRelay) string {
	if rl.Called != "" {
		return rl.Called
	}
	return shownWhere(rl)
}

// relayHostOf is the host of a relay's address.
func relayHostOf(addr string) string {
	if h, _, err := net.SplitHostPort(addr); err == nil {
		return h
	}
	return addr
}
