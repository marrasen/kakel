package phoneview

import (
	"time"

	"github.com/marrasen/gunim"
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
}

// pinWaits is how long the pad holds after a wrong PIN that has no wait:
// as long as the dots shake.
const pinWaits = 700 * time.Millisecond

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
	col := widget.Column(p.title, p.pad, p.says, p.forgotLink, p.forgotFold)
	col.Gap, col.Cross = pinRoom, widget.CrossCenter
	col.Align(p.says, widget.CrossStretch)
	col.Align(p.forgotFold, widget.CrossStretch)
	col.Align(p.forgotLink, widget.CrossStretch)
	p.body = screenOf(p.bar, widget.NewScroll(widget.NewPad(col)))
	return p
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
		p.mode = pin.Mode
		p.pad.Clear(u)
	}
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
		p.pad.SetWaiting(pinWaits, u)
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
