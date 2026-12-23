package view

import (
	"image/color"
	"time"

	"github.com/marrasen/gunim"
	"github.com/marrasen/gunim/geom"
	"github.com/marrasen/gunim/input"
	"github.com/marrasen/gunim/paint"
	"github.com/marrasen/gunim/theme"
	"github.com/marrasen/gunim/widget"

	"github.com/marrasen/kakel/app"
	"github.com/marrasen/kakel/look"
	"github.com/marrasen/kakel/machines"
	"github.com/marrasen/kakel/meter"
)

// A machine's status switch is gunim's StatusSwitch: its words say how
// the connection is, and its switch changes it. On connects, opening
// nothing; off disconnects, asking first while something is open; while
// it connects, off cancels; once lost, on connects again. The machine's
// pane has one with the last seconds of the connection's traffic beside
// its switch.

// connSwitch keeps a status switch saying a machine's state.
type connSwitch struct {
	sw *widget.StatusSwitch
	// node is what goes in the tree: the switch, in a guard that keeps
	// the pointer from it while it is held. themed gives the switch a
	// chip whose fill fades out as it goes bare, and back, and bare says
	// which it wears.
	node   *switchGuard
	themed *widget.Themed
	bare   bool
	w      *Window
	// of is the machine and what its card says of it.
	of func() (machines.ID, *cardInfo)
	// short leaves out how long it has been connected, where room is
	// short; acted is when it last did what a click does, so a second
	// click does not undo it at once.
	short bool
	acted time.Time
	// state is the state it said at the last sync, and syncedOn the
	// machine it said it of, "" before it said any. heldTill is when it
	// takes the pointer again after a change the user did not make, or
	// after the switch moved: a click then was meant for what stood
	// there before. asked is when the user last flipped it, and askedOn
	// whether that asked for the connection on: the change that follows
	// is the user's own.
	state    cardState
	syncedOn machines.ID
	heldTill time.Time
	asked    time.Time
	askedOn  bool
	// graph is the traffic beside the pane's switch, nil on a card's;
	// rate turns rated's totals into speeds.
	graph *widget.LiveGraph
	rate  meter.Rate
	rated *meter.Meter
}

// switchDressed is a switch's theme saying its words, and switchBare
// one gone bare: its chip's fill fades out with its words.
var (
	switchDressed = theme.Make("kakel.switch")
	switchBare    = theme.Make("kakel.switch.bare", theme.Set(widget.StatusSwitchTint, float32(0)))
)

// wear has the switch's chip fade to how it looks bare, or saying its
// words.
func (c *connSwitch) wear(bare bool) {
	if bare == c.bare {
		return
	}
	c.bare = bare
	if bare {
		c.themed.Use(switchBare)
		return
	}
	c.themed.Use(switchDressed)
}

// trafficFloor is the speed, in bytes a second, the traffic graph's
// scale reaches up to at least: the pings an idle connection answers
// draw low, not full height.
const trafficFloor = 4 << 10

func newConnSwitch(w *Window, of func() (machines.ID, *cardInfo), graph bool) *connSwitch {
	c := &connSwitch{sw: widget.NewStatusSwitch(""), w: w, of: of}
	c.themed = widget.NewThemed(c.sw, switchDressed)
	c.node = &switchGuard{c: c}
	c.sw.OnChange = func(_ bool, u *gunim.UI) gunim.Intent { return c.act(u) }
	if graph {
		c.graph = widget.NewLiveGraph(500*time.Millisecond, 30)
		c.graph.Compact, c.graph.Width, c.graph.Floor = true, 34, trafficFloor
		c.graph.Sample = c.sample
		c.sw.Extra = c.graph
	}
	return c
}

// stateInk is the colour of a state.
func stateInk(c cardInfo) theme.Token[color.NRGBA] {
	switch {
	case c.state == cardConnected && c.silent, c.state == cardDialing:
		return widget.ToastWarningInk
	case c.state == cardConnected, c.state == cardLocal:
		return widget.ToastSuccessInk
	case c.state == cardLost:
		return widget.DialogDangerInk
	}
	return look.Faint
}

// sync makes the switch say the machine's state at now; u may be nil,
// as from a layout.
func (c *connSwitch) sync(now time.Time, u *gunim.UI) {
	m, card := c.of()
	if card == nil {
		return
	}
	info := *card
	if info.share != nil {
		c.shareSwitch(info, now, u)
		return
	}
	if m == c.syncedOn && info.state != c.state {
		c.changed(info.state, u)
	}
	// Another machine's, as on a machine's page, is a new switch
	c.state, c.syncedOn = info.state, m
	words, _ := pillFor(info, now, nil)
	if c.short && info.state == cardConnected && !info.silent && info.rtt > 0 {
		words = roundTrip(info.rtt)
	}
	s := c.sw
	s.Label, s.Ink = words, stateInk(info)
	s.SetChecked(info.state == cardConnected || info.state == cardDialing, u)
	s.SetBusy(info.state == cardDialing, u)
	switch info.state {
	case cardOff:
		s.Tooltip = "Not connected. Click to connect."
	case cardDialing:
		s.Tooltip = "Connecting. Click to cancel."
	case cardConnected:
		switch {
		case info.silent:
			s.Tooltip = "Not answering. Click to disconnect."
		case info.rtt > 0 && !info.since.IsZero():
			s.Tooltip = "Connected for " + connectedFor(now.Sub(info.since)) + ", round trip " + roundTrip(info.rtt) + ". Click to disconnect."
		default:
			s.Tooltip = "Connected. Click to disconnect."
		}
	case cardLost:
		s.Tooltip = "Connection lost. Click to connect again."
		if _, _, far := c.machine().Far(); far {
			s.Tooltip = "Connection lost. Click to clear it."
		}
	}
	if c.graph != nil {
		c.graph.Ink = s.Ink
		c.graph.SetRunning(info.state == cardConnected && info.traffic != nil)
		if info.traffic != c.rated {
			// A new connection counts from nothing.
			c.rate, c.rated = meter.Rate{}, info.traffic
		}
	}
}

// machine is the machine the switch is for.
func (c *connSwitch) machine() machines.ID {
	m, _ := c.of()
	return m
}

// actGap is how soon after acting the switch acts again: a double click
// would connect and then cancel.
const actGap = 600 * time.Millisecond

// switchSoon is how long after the switch moved, or its state changed,
// it takes no click: it came there, or to say that, by itself, and a
// click then was meant for what stood there before, as Open Window,
// which the switch may come to stand on as a kakel connects.
const switchSoon = 700 * time.Millisecond

// mineFor is how long after the user flipped the switch the change it
// asked for is taken for theirs: a Disconnect asked about first may be
// answered a while after.
const mineFor = 10 * time.Second

// hold has the switch take no click for switchSoon from now, by the
// clock that runs while the window sleeps.
func (c *connSwitch) hold() {
	c.heldTill = time.Now().Add(switchSoon)
}

// held reports whether the switch takes no click now.
func (c *connSwitch) held() bool { return time.Now().Before(c.heldTill) }

// changed hears that the state went to to: held, but where it is what
// the user asked for. u may be nil, as from a layout.
func (c *connSwitch) changed(to cardState, u *gunim.UI) {
	on := to == cardConnected || to == cardDialing
	if !c.asked.IsZero() && on == c.askedOn && time.Since(c.asked) < mineFor {
		c.asked = time.Time{}
		return
	}
	c.asked = time.Time{}
	c.hold()
	c.letGo(u)
}

// letGo ends a press on the switch that began before its state changed
// by itself: the press was meant for what the switch said then, so its
// release does nothing. The switch hears it let go away from itself,
// which springs its knob back and flips nothing; the real release then
// finds no press. Nothing pressed, it hears nothing it acts on.
func (c *connSwitch) letGo(u *gunim.UI) {
	if u == nil && c.w != nil && c.w.cards != nil {
		u = c.w.cards.ui
	}
	if u == nil {
		return
	}
	away := geom.Pt(-1e6, -1e6)
	c.sw.Handle(input.PointerUp{Pos: away, Button: input.ButtonPrimary, Time: time.Now()}, u)
}

// act does what flipping the switch does in the machine's state.
func (c *connSwitch) act(u *gunim.UI) gunim.Intent {
	m, card := c.of()
	if card == nil || time.Since(c.acted) < actGap {
		return nil
	}
	c.acted = time.Now()
	if card.share != nil {
		return c.shareAct(*card, u)
	}
	mine := func(on bool) { c.asked, c.askedOn = time.Now(), on }
	switch card.state {
	case cardOff:
		mine(true)
		return app.ConnectMachine{Machine: m}
	case cardDialing:
		mine(false)
		return app.Disconnect{Machine: m}
	case cardConnected:
		// Asked first, it is the user's once they say Disconnect.
		c.w.disconnectThen(m, u, func() { mine(false) })
	case cardLost:
		if _, _, far := m.Far(); far {
			mine(false)
			return app.ClearMachine{ID: m}
		}
		mine(true)
		return app.ConnectMachine{Machine: m}
	}
	return nil
}

// sample is the connection's speed now, in bytes a second, for the
// graph.
func (c *connSwitch) sample() float64 {
	if c.rated == nil {
		return 0
	}
	c.rate.Sample(c.rated, time.Now())
	past := c.rate.Past()
	if len(past) == 0 {
		return 0
	}
	return float64(past[len(past)-1])
}

// switchGuard holds a machine's status switch, and keeps the pointer
// from it while it is held: a click then plays no sound, presses
// nothing, moves no focus, and does nothing. The keyboard and a screen reader reach the
// switch, as they aim at it where it is.
type switchGuard struct {
	c *connSwitch
}

// Children implements [gunim.Composite]: the switch, in its theme.
func (g *switchGuard) Children() []gunim.Node { return []gunim.Node{g.c.themed} }

// Layout implements [gunim.Node]: the switch's size.
func (g *switchGuard) Layout(c gunim.Constraints, f gunim.Frame, kids gunim.Children) geom.Size {
	s := kids.At(0).Layout(c)
	kids.At(0).Place(geom.Point{})
	return s
}

// Paint implements [gunim.Node].
func (g *switchGuard) Paint(p *paint.Painter, f gunim.Frame, box geom.Size, kids gunim.Children) {
	kids.At(0).Paint(p)
}

// SizeMoved implements [gunim.SizeMover]: the switch's.
func (g *switchGuard) SizeMoved() geom.Size { return g.c.sw.SizeMoved() }

// ClaimsPointer implements [gunim.PointerClaimer]: all of it, while
// the switch is held.
func (g *switchGuard) ClaimsPointer(geom.Point) bool { return g.c.held() }

// KeepsFocusWhile implements [gunim.FocusKeeperWhile]: a press held
// back leaves the keyboard where it is.
func (g *switchGuard) KeepsFocusWhile(*gunim.UI) bool { return g.c.held() }

// KeepsFocus implements [gunim.FocusKeeper], which KeepsFocusWhile
// narrows.
func (g *switchGuard) KeepsFocus() {}

// Handle implements [gunim.Handler]: the pointer, claimed while the
// switch is held, goes no further.
func (g *switchGuard) Handle(e input.Event, _ *gunim.UI) bool {
	switch e.(type) {
	case input.PointerDown, input.PointerUp, input.PointerMove, input.PointerEnter, input.PointerLeave:
		return g.c.held()
	}
	return false
}
