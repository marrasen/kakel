package phoneview

import (
	"time"

	"github.com/marrasen/gunim"
	"github.com/marrasen/gunim/geom"
	"github.com/marrasen/gunim/paint"
	"github.com/marrasen/gunim/theme"
	"github.com/marrasen/gunim/widget"

	"github.com/marrasen/kakel/look"
)

// pinScreen asks for the PIN, or has one chosen, twice, as the browser
// pairs: six dots over large keys, which a keyboard types too, what is
// wrong under them, and Forgot the PIN?, which folds out what to do.
type pinScreen struct {
	filling
	bar   *widget.TopBar
	title *widget.Label
	pad   *widget.PinPad
	says  *widget.Label
	// forgot folds out forgotSays under it.
	forgot     *widget.Link
	forgotSays *widget.Label
	forgotFold *widget.Fold
	// forgotLink holds the link, folded away while a PIN is chosen.
	forgotLink *widget.Fold
	// shook is the count of wrong PINs shaken for, and waits the wait
	// shown, zero for none.
	shook int
	until time.Time
	mode  PINMode
	// taken is the PINs taken from the pad as last shown.
	taken int
}

// pinRoom is the room round the pad's parts.
var pinRoom = theme.Length("kakel.phone.pin.room", 20)

func newPINScreen() *pinScreen {
	p := &pinScreen{title: fading(""), says: fading(""), forgot: widget.NewLink(forgotLink), forgotSays: fading("")}
	p.bar = widget.NewTopBar(pageTitle)
	p.bar.OnLead = widget.Sends(PINLeft{})
	p.title.Align = textCenter
	p.says.Align, p.says.Color = textCenter, look.Faint
	p.forgotSays.Color, p.forgotSays.Align = look.Faint, textCenter
	// Six digits: the pad hands them over as the sixth is typed.
	p.pad = widget.NewPinPad(6, "")
	p.pad.OnCommit = func(pin []byte, u *gunim.UI) gunim.Intent {
		// A string of its own: the pad wipes pin as this returns.
		return PINTyped{PIN: string(pin)}
	}
	p.forgotFold = widget.NewFold(p.forgotSays, false)
	p.forgot.OnClick = func(u *gunim.UI) gunim.Intent {
		p.forgotFold.SetOpen(!p.forgotFold.Open(), u)
		return nil
	}
	p.forgotLink = widget.NewFold(p.forgot, true)
	under := widget.Column(p.says, p.forgotLink, p.forgotFold)
	under.Gap, under.Cross = pinRoom, widget.CrossCenter
	under.Align(p.says, widget.CrossStretch)
	under.Align(p.forgotFold, widget.CrossStretch)
	body := &pinBody{title: p.title, pad: p.pad, under: under}
	p.body = screenOf(p.bar, &pinRoomOf{body: body, kid: widget.NewScroll(widget.NewPad(body))})
	return p
}

// pinRoomOf tells body how much room the screen has under its bar, which
// the scroller round body doesn't.
type pinRoomOf struct {
	body *pinBody
	kid  gunim.Node
}

// Children implements [gunim.Composite].
func (r *pinRoomOf) Children() []gunim.Node { return []gunim.Node{r.kid} }

// Layout implements [gunim.Node].
func (r *pinRoomOf) Layout(c gunim.Constraints, f gunim.Frame, kids gunim.Children) geom.Size {
	in := widget.Margin.Get(f.Theme)
	r.body.room = geom.Sz(c.Max.W-in.Left-in.Right, c.Max.H-in.Top-in.Bottom)
	k := kids.At(0)
	s := k.Layout(c)
	k.Place(geom.Point{})
	return s
}

// Paint implements [gunim.Node].
func (r *pinRoomOf) Paint(p *paint.Painter, _ gunim.Frame, _ geom.Size, kids gunim.Children) {
	kids.At(0).Paint(p)
}

// pinBody lays out the PIN's screen. Upright, the title, the pad and what
// is under it go down the middle. Lying down there is no room for that:
// the words go on the left, and the pad on the right, as tall as the
// room.
type pinBody struct {
	title, pad, under gunim.Node
	// room is the room on the screen, which a scroller doesn't say.
	room geom.Size
}

// Children implements [gunim.Composite].
func (b *pinBody) Children() []gunim.Node { return []gunim.Node{b.title, b.pad, b.under} }

// Layout implements [gunim.Node].
func (b *pinBody) Layout(c gunim.Constraints, f gunim.Frame, kids gunim.Children) geom.Size {
	gap := pinRoom.Get(f.Theme)
	title, pad, under := kids.At(0), kids.At(1), kids.At(2)
	w := c.Max.W
	if b.room.W <= b.room.H || b.room.H <= 0 {
		ts := title.Layout(gunim.Loose(geom.Sz(w, c.Max.H)))
		ps := pad.Layout(gunim.Loose(geom.Sz(w, c.Max.H)))
		us := under.Layout(gunim.Constraints{Min: geom.Sz(w, 0), Max: geom.Sz(w, c.Max.H)})
		title.Place(geom.Pt((w-ts.W)/2, 0))
		pad.Place(geom.Pt((w-ps.W)/2, ts.H+gap))
		under.Place(geom.Pt(0, ts.H+gap+ps.H+gap))
		return c.Constrain(geom.Sz(w, ts.H+gap+ps.H+gap+us.H))
	}
	half := (w - gap) / 2
	ts := title.Layout(gunim.Loose(geom.Sz(half, c.Max.H)))
	us := under.Layout(gunim.Constraints{Min: geom.Sz(half, 0), Max: geom.Sz(half, c.Max.H)})
	ps := pad.Layout(gunim.Loose(geom.Sz(half, b.room.H)))
	words := ts.H + gap + us.H
	h := max(b.room.H, words, ps.H)
	top := (h - words) / 2
	title.Place(geom.Pt((half-ts.W)/2, top))
	under.Place(geom.Pt(0, top+ts.H+gap))
	pad.Place(geom.Pt(half+gap+(half-ps.W)/2, (h-ps.H)/2))
	return c.Constrain(geom.Sz(w, h))
}

// Paint implements [gunim.Node].
func (b *pinBody) Paint(p *paint.Painter, _ gunim.Frame, _ geom.Size, kids gunim.Children) {
	for i := range 3 {
		kids.At(i).Paint(p)
	}
}

// shown has the pad take the keyboard, so a keyboard's digits go to it.
func (p *pinScreen) shown(u *gunim.UI) {
	if u != nil {
		u.After(0, func(u *gunim.UI) { u.Focus(p.pad) })
	}
}

func (p *pinScreen) update(st State, u *gunim.UI) {
	if st.Screen != ScreenPIN {
		// Going, or not shown: it keeps what it showed as it goes.
		return
	}
	pin := st.PIN
	setText(p.title, pin.Title, u)
	setText(p.says, pin.Says, u)
	setText(p.forgotSays, pin.Forgot, u)
	if lead := leadOf(pin.Back); p.bar.Lead != lead {
		p.bar.Lead = lead
		u.Invalidate()
	}
	if pin.Mode != p.mode {
		// A new mode that comes of a PIN typed keeps what was typed since:
		// the pad cleared itself as it handed the PIN over.
		if pin.Taken == p.taken {
			p.pad.Clear(u)
		}
		p.mode = pin.Mode
	}
	p.taken = pin.Taken
	// Choosing, a PIN is forgotten by nobody yet: the link folds away.
	p.forgotLink.SetOpen(pin.Mode == PINEnter, u)
	if pin.Mode != PINEnter {
		p.forgotFold.SetOpen(false, u)
	}
	p.pad.Disabled = pin.Locked
	now := time.Now()
	switch {
	case !pin.Until.IsZero() && pin.Until != p.until && pin.Until.After(now):
		p.until = pin.Until
		p.shook = pin.Shake
		p.pad.SetWaiting(pin.Until.Sub(now), u)
	case pin.Shake != p.shook:
		p.shook = pin.Shake
		// A wrong PIN with no wait, or two chosen that differ: the dots
		// shake, and the next digit is taken at once.
		p.pad.Shake(u)
	case pin.Until.IsZero() && !p.until.IsZero():
		p.until = time.Time{}
		p.pad.SetWaiting(0, u)
	}
}

// leadOf is the bar's lead: back to the list where there is one.
func leadOf(back bool) widget.Lead {
	if back {
		return widget.LeadBack
	}
	return widget.LeadNone
}
