package phoneview

import (
	"github.com/marrasen/gunim"
	"github.com/marrasen/gunim/geom"
	gi "github.com/marrasen/gunim/input"
	"github.com/marrasen/gunim/widget"

	"github.com/marrasen/kakel/guestview"
	"github.com/marrasen/kakel/input"
	"github.com/marrasen/kakel/look"
	"github.com/marrasen/kakel/termview"
	"github.com/marrasen/kakel/ui"
)

// termScreen is the terminal open, filling the page: its title in a bar
// with ← back to the list, what is wrong with it under that while
// something is, the terminal, and the row of keys a phone's keyboard
// hasn't, as a guest's page has it.
type termScreen struct {
	filling
	v    *pageView
	bar  *widget.TopBar
	says *widget.Label
	// saysFold holds says; holds shows the terminal, a new one fading in
	// over the one before as it is taken over again.
	saysFold *widget.Fold
	holds    *widget.Pages
	keys     *guestview.KeyRow
	keymap   *ui.Keymap
	t        *phoneTerm
	key      string
	size     float32
	// focus says the terminal is to take the keyboard as it comes: the
	// first time, and when one taken over again replaces one that had it.
	focus bool
}

func newTermScreen(v *pageView) *termScreen {
	s := &termScreen{v: v, says: fading(""), keymap: termKeys(), keys: guestview.NewKeyRow(), focus: true}
	s.says.Color = look.Faint
	s.bar = widget.NewTopBar("")
	s.bar.Lead = widget.LeadBack
	s.bar.OnLead = widget.Sends(Back{})
	s.saysFold = widget.NewFold(widget.NewPad(s.says), false)
	s.holds = widget.NewPages(widget.NewLabel(""))
	s.keys.Target = func() guestview.KeyTarget {
		if s.t == nil {
			return nil
		}
		return s.t
	}
	s.keys.OnTextSize = func(step float32, u *gunim.UI) { u.Send(s, TextSized{Step: step}) }
	// The text a little in from the screen's edges, as in kakel's other
	// terminals: the room is left out of the terminal's size.
	held := &termview.Pad{Term: s.holds}
	col := widget.Column(s.bar, s.saysFold, held, s.keys.Node())
	col.Cross = widget.CrossStretch
	col.Grow(held, 1)
	s.body = col
	return s
}

// termKeys are the keys that copy and paste, and scroll, in a terminal.
func termKeys() *ui.Keymap {
	keys := ui.NewKeymap()
	keys.MustBind(map[ui.Chord]string{
		{Key: input.KeyV, Mods: input.ModCtrl | input.ModShift}: "edit.paste",
		{Key: input.KeyV, Mods: input.ModSuper}:                 "edit.paste",
		{Key: input.KeyInsert, Mods: input.ModShift}:            "edit.paste",
		{Key: input.KeyC, Mods: input.ModCtrl | input.ModShift}: "edit.copy",
		{Key: input.KeyC, Mods: input.ModSuper}:                 "edit.copy",
		{Key: input.KeyInsert, Mods: input.ModCtrl}:             "edit.copy",
		{Key: input.KeyPageUp, Mods: input.ModShift}:            "view.scrollUp",
		{Key: input.KeyPageDown, Mods: input.ModShift}:          "view.scrollDown",
	})
	return keys
}

func (s *termScreen) update(st State, u *gunim.UI) {
	t := st.Term
	if t == nil {
		return
	}
	if s.bar.Title != t.Title {
		s.bar.Title = t.Title
		u.Invalidate()
	}
	if t.Says != "" {
		setText(s.says, t.Says, u)
	} else if t.Note != "" {
		setText(s.says, t.Note, u)
	}
	s.saysFold.SetOpen(t.Says != "" || t.Note != "", u)
	if t.Key != s.key {
		s.key = t.Key
		if sh := s.v.shells.Get(t.Key); sh != nil {
			// Asked before the new one is shown: showing it takes the
			// one before away, and the keyboard with it.
			if was := s.t; was != nil && u != nil && u.HasFocus(was) {
				s.focus = true
			}
			s.t = &phoneTerm{Term: termview.New(sh, s.keymap), s: s}
			s.t.TextInput = true
			s.t.SetTextSize(st.TextSize, nil)
			s.t.SetSizedHere(true, u)
			s.holds.Show(s.t, geom.Point{}, u)
		}
	}
	if s.t != nil && st.TextSize != s.size {
		s.size = st.TextSize
		s.t.SetTextSize(st.TextSize, u)
	}
	s.keys.Update(s.v.cfg.Touch && t.Working, guestview.TextSizing{
		AtLeast: st.TextSize <= leastText, AtMost: st.TextSize >= mostText,
	}, u)
	s.takeKeys(u)
}

// takeKeys gives the terminal the keyboard, where it is to take it, once it
// is laid out: after the stack has put the keyboard in the screen pushed.
func (s *termScreen) takeKeys(u *gunim.UI) {
	if !s.focus || s.t == nil || u == nil {
		return
	}
	s.focus = false
	t := s.t
	u.After(0, func(u *gunim.UI) {
		if s.t == t {
			u.FocusFirstLaidOut(t)
		}
	})
}

// leave is the terminal going back off the page.
func (s *termScreen) leave(u *gunim.UI) {
	s.keys.Update(false, guestview.TextSizing{}, u)
}

// phoneTerm is the terminal's own view, with what the row of keys holds,
// Ctrl and Alt, going with what is typed.
type phoneTerm struct {
	*termview.Term
	s *termScreen
}

// TypeKey implements [guestview.KeyTarget].
func (t *phoneTerm) TypeKey(k gi.KeyPress, u *gunim.UI) { t.Term.Handle(k, u) }

// Handle implements [gunim.Handler]: what is typed as the row of keys has
// it, and the rest as the terminal does.
func (t *phoneTerm) Handle(e gi.Event, u *gunim.UI) bool {
	keys := t.s.keys
	switch e := e.(type) {
	case gi.Composing:
		k, ate, rest, done := keys.Eat(e, u)
		if ate {
			t.Term.Handle(k, u)
		}
		if done {
			return true
		}
		return t.Term.Handle(rest, u)
	case gi.TextInput:
		if e.Text = keys.Uneaten(e.Text); e.Text == "" {
			return true
		}
		for _, ev := range keys.WithHeld(e, u) {
			t.Term.Handle(ev, u)
		}
		return true
	}
	return t.Term.Handle(e, u)
}
