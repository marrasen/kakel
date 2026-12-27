package guestview

import (
	"strings"

	"github.com/marrasen/gunim"
	"github.com/marrasen/gunim/geom"
	"github.com/marrasen/gunim/icon"
	gi "github.com/marrasen/gunim/input"
	"github.com/marrasen/gunim/paint"
	"github.com/marrasen/gunim/theme"
	"github.com/marrasen/gunim/widget"
)

// KeyRow is a row of keys a phone's keyboard hasn't, shown while a finger
// works in a terminal that can be typed in, and under it the rest, which its
// More Keys folds out, with the size of the terminals' text. Ctrl and Alt go
// with the next key, typed on the row or on the phone's own keyboard: the
// terminal hands what it is typed through Mods, WithHeld, Eat and Uneaten.
//
// A guest's page has one under its window, and kakel's page on a phone one
// under the terminal it shows. It folds open and shut as Update says.
type KeyRow struct {
	// Target is the terminal the keys go to now, nil for none. Ctrl and Alt
	// held let go as it changes.
	Target func() KeyTarget
	// OnTextSize makes the terminals' text step larger, or smaller for a
	// step below 0.
	OnTextSize func(step float32, u *gunim.UI)

	fold, more *widget.Fold
	// keys are the keys that type, as rowKeys and moreKeys have them, and
	// ctrl and alt those that go with the next one. smaller and larger
	// size the terminals' text.
	keys            []*widget.Button
	ctrl, alt, rest *widget.Button
	smaller, larger *widget.Button
	// ctrlOn and altOn say the next key typed is with them, for the
	// terminal to, which they were held for.
	ctrlOn, altOn bool
	to            KeyTarget
	// eaten is what an input method is composing and has been typed
	// already.
	eaten string
}

// KeyTarget is a terminal a KeyRow types into.
type KeyTarget interface {
	// TypeKey types k there, as though it was pressed on a keyboard.
	TypeKey(k gi.KeyPress, u *gunim.UI)
}

// rowKey is a key of the row.
type rowKey struct {
	name string
	icon *icon.Icon
	key  gi.Key
}

// rowKeys are the row's keys that type, before More Keys, enter after it,
// and moreKeys those under them.
var (
	rowKeys = []rowKey{
		{"Esc", nil, gi.KeyEscape}, {"Tab", nil, gi.KeyTab},
		{"Left", icon.ArrowLeft, gi.KeyLeft}, {"Down", icon.ArrowDown, gi.KeyDown}, {"Up", icon.ArrowUp, gi.KeyUp}, {"Right", icon.ArrowRight, gi.KeyRight},
	}
	enterKey = rowKey{"Enter", icon.CornerDownLeft, gi.KeyEnter}
	moreKeys = []rowKey{
		{"Home", nil, gi.KeyHome}, {"End", nil, gi.KeyEnd}, {"PgUp", nil, gi.KeyPageUp}, {"PgDn", nil, gi.KeyPageDown},
	}
)

// The measures of the row: the room between its keys, and round them.
var (
	keyGap  = theme.Length("kakel.page.keys.gap", 2)
	keyRoom = theme.Insets("kakel.page.keys.room", geom.Uniform(4))
)

// keySide is the room at the sides of a key's word, and enterWide how
// many keys wide Enter is, the key pressed most.
const (
	keySide   = 2
	enterWide = 2
)

// NewKeyRow makes a row of keys, folded shut until Update shows it.
func NewKeyRow() *KeyRow {
	r := &KeyRow{}
	// held is a key that goes with the next.
	held := func(name string, on *bool) *widget.Button {
		b := widget.NewButton(name)
		b.KeepFocus = true
		b.OnClick = func(u *gunim.UI) gunim.Intent {
			if r.target() != nil {
				*on = !*on
				r.lit(u)
			}
			return nil
		}
		return b
	}
	r.ctrl = held("Ctrl", &r.ctrlOn)
	r.alt = held("Alt", &r.altOn)
	r.rest = widget.NewButton("")
	r.rest.Icon, r.rest.Tooltip, r.rest.KeepFocus = icon.Ellipsis, "More Keys", true
	r.rest.OnClick = func(u *gunim.UI) gunim.Intent {
		r.more.SetOpen(!r.more.Open(), u)
		r.lit(u)
		return nil
	}
	// sizer is a key that makes the text a step larger, or smaller.
	sizer := func(ic *icon.Icon, name string, step float32) *widget.Button {
		b := widget.NewButton("")
		b.Icon, b.Tooltip, b.KeepFocus = ic, name, true
		b.OnClick = func(u *gunim.UI) gunim.Intent {
			if r.OnTextSize != nil {
				r.OnTextSize(step, u)
			}
			return nil
		}
		return b
	}
	r.smaller = sizer(icon.AArrowDown, "Smaller Font", -textStep)
	r.larger = sizer(icon.AArrowUp, "Larger Font", textStep)
	var first []gunim.Node
	for _, k := range rowKeys {
		first = append(first, r.key(k))
	}
	enter := r.key(enterKey)
	first = append(first, r.rest, enter)
	under := []gunim.Node{r.ctrl, r.alt}
	for _, k := range moreKeys {
		under = append(under, r.key(k))
	}
	under = append(under, r.smaller, r.larger)
	r.more = widget.NewFold(keysIn(under), false)
	top := keysIn(first)
	top.Grow(enter, enterWide)
	all := widget.Column(top, r.more)
	all.Gap, all.Cross = keyGap, widget.CrossStretch
	pad := widget.NewPad(&unscaled{keys: widget.NewThemed(all, keysTheme(0, 0))})
	pad.Padding = keyRoom
	r.fold = widget.NewFold(pad, false)
	return r
}

// unscaled keeps the keys' words the size the page was made with: the
// keys share the page's width, so their words can't grow with the text
// size the person asks for, as a phone's own keyboard's don't. Larger,
// Esc and Tab would be cut to an ellipsis.
type unscaled struct {
	keys *widget.Themed
	// size and height are the text's size and a key's height the keys
	// wear now.
	size, height float32
}

// keysTheme is the keys' theme, with text size and key height, or
// those around them where 0.
func keysTheme(size, height float32) theme.Theme {
	sets := []theme.Entry{theme.Set(widget.ButtonPadding, keySide)}
	if size > 0 {
		sets = append(sets, theme.Set(theme.TextScale, 1), theme.Set(widget.TextSize, size), theme.Set(widget.ButtonHeight, height))
	}
	return theme.Make("keys", sets...)
}

// Children implements [gunim.Composite].
func (k *unscaled) Children() []gunim.Node { return []gunim.Node{k.keys} }

// Layout implements [gunim.Node].
func (k *unscaled) Layout(c gunim.Constraints, f gunim.Frame, kids gunim.Children) geom.Size {
	scale := theme.TextScale.Get(f.Theme)
	size, height := widget.TextSize.Get(f.Theme), widget.ButtonHeight.Get(f.Theme)
	if scale > 1 {
		size, height = size/scale, height/scale
	} else {
		size, height = 0, 0
	}
	if size != k.size || height != k.height {
		k.size, k.height = size, height
		k.keys.Use(keysTheme(size, height))
	}
	kid := kids.At(0)
	s := kid.Layout(c)
	kid.Place(geom.Point{})
	return s
}

// Paint implements [gunim.Node].
func (k *unscaled) Paint(p *paint.Painter, _ gunim.Frame, _ geom.Size, kids gunim.Children) {
	kids.At(0).Paint(p)
}

// Node is the row, to put under the terminal.
func (r *KeyRow) Node() gunim.Node { return r.fold }

// keysIn is a row of keys of one width, the width of the page together.
func keysIn(keys []gunim.Node) *widget.Flex {
	row := widget.Row(keys...)
	row.Gap = keyGap
	for _, k := range keys {
		row.Grow(k, 1)
	}
	return row
}

// key is a key that types.
func (r *KeyRow) key(k rowKey) *widget.Button {
	b := widget.NewButton(k.name)
	if k.icon != nil {
		b.Label, b.Icon, b.Tooltip = "", k.icon, k.name
	}
	b.KeepFocus = true
	b.OnClick = func(u *gunim.UI) gunim.Intent {
		if t := r.target(); t != nil {
			t.TypeKey(gi.KeyPress{Key: k.key, Mods: r.Mods(u), Time: u.Now()}, u)
		}
		return nil
	}
	r.keys = append(r.keys, b)
	return b
}

// target is the terminal the keys go to, which Ctrl and Alt were held for:
// they let go as it changes.
func (r *KeyRow) target() KeyTarget {
	var t KeyTarget
	if r.Target != nil {
		t = r.Target()
	}
	if t != r.to {
		r.to, r.ctrlOn, r.altOn = t, false, false
	}
	return t
}

// TextSizing is how the size of the terminals' text may change from the
// row: Why says why it may not, and AtLeast and AtMost that it is as small,
// or as large, as it may be.
type TextSizing struct {
	Why             string
	AtLeast, AtMost bool
}

// Update shows the row where show says, and lights what it holds. sizing
// says what its keys that size the text may do.
func (r *KeyRow) Update(show bool, sizing TextSizing, u *gunim.UI) {
	r.target()
	held := sizing.Why != ""
	r.smaller.Disabled, r.smaller.Why = held || sizing.AtLeast, sizing.Why
	r.larger.Disabled, r.larger.Why = held || sizing.AtMost, sizing.Why
	r.fold.SetOpen(show && r.to != nil, u)
	r.lit(u)
}

// lit lights Ctrl and Alt while they are held, and More Keys while they
// show.
func (r *KeyRow) lit(u *gunim.UI) {
	r.ctrl.Active, r.alt.Active = r.ctrlOn, r.altOn
	r.rest.Active = r.more.Open()
	u.Invalidate()
}

// Mods are the modifiers of the row that go with the next key, which they
// are let go with.
func (r *KeyRow) Mods(u *gunim.UI) (m gi.Mods) {
	if r.ctrlOn {
		m |= gi.ModControl
	}
	if r.altOn {
		m |= gi.ModAlt
	}
	if m != 0 {
		r.ctrlOn, r.altOn = false, false
		r.lit(u)
	}
	return m
}

// WithHeld is what text typed is, as the row has it, with its modifiers:
// with Ctrl or Alt, a key for a letter, and with Alt, as a terminal sends
// it, Escape before other text.
func (r *KeyRow) WithHeld(e gi.TextInput, u *gunim.UI) []gi.Event {
	if !r.ctrlOn && !r.altOn {
		return []gi.Event{e}
	}
	mods := r.Mods(u)
	if k, ok := letter(e.Text); ok {
		return []gi.Event{gi.KeyPress{Key: k, Mods: mods, Time: e.Time}}
	}
	if mods.Has(gi.ModAlt) {
		return []gi.Event{gi.KeyPress{Key: gi.KeyEscape, Time: e.Time}, e}
	}
	return []gi.Event{e}
}

// Eat has the letter an input method began to compose typed as a key, where
// the row holds Ctrl or Alt for it: that is no beginning of a word. It
// returns that key, false for none, what is left to compose, and whether
// that is nothing.
func (r *KeyRow) Eat(e gi.Composing, u *gunim.UI) (key gi.KeyPress, typed bool, rest gi.Composing, done bool) {
	if k, ok := letter(e.Text); ok && (r.ctrlOn || r.altOn) {
		r.eaten = e.Text
		return gi.KeyPress{Key: k, Mods: r.Mods(u), Time: u.Now()}, true, e, true
	}
	if r.eaten == "" || e.Text == "" {
		return gi.KeyPress{}, false, e, false
	}
	left, ok := strings.CutPrefix(strings.ToLower(e.Text), strings.ToLower(r.eaten))
	if !ok {
		r.eaten = ""
		return gi.KeyPress{}, false, e, false
	}
	n := len(e.Text) - len(left)
	e.Text = e.Text[n:]
	e.Selected = [2]int{max(e.Selected[0]-n, 0), max(e.Selected[1]-n, 0)}
	return gi.KeyPress{}, false, e, false
}

// Uneaten is the text an input method composed, without what was typed as
// it began.
func (r *KeyRow) Uneaten(s string) string {
	if n := len(r.eaten); n > 0 && len(s) >= n && strings.EqualFold(s[:n], r.eaten) {
		s = s[n:]
	}
	r.eaten = ""
	return s
}

// letter is the key of a letter typed alone.
func letter(s string) (gi.Key, bool) {
	if len(s) != 1 {
		return 0, false
	}
	c := s[0] | 0x20
	if c < 'a' || c > 'z' {
		return 0, false
	}
	return gi.KeyA + gi.Key(c-'a'), true
}
