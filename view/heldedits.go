package view

import (
	"github.com/marrasen/gunim"

	"github.com/marrasen/kakel/app"
)

// edits are the changes the Sharing pane has asked of the app, counted
// as the app counts them in app.Sharing.Edits: one for each change it
// handles, worked or not, those [app.CountsAsSharingEdit] names.
//
// A box moves at the click, before the app has the change. A state the
// app sent before it had the change can still reach the page after the
// click, and it says the box is as it was: set from it, the box would
// tick, untick and tick again. So a control the user changed waits for
// a state that counts its change before it takes the state's word again.
//
// Every intent the pane sends goes through [edits.sent], in the order it
// is sent: through [sharingPane.send], or returned from a callback
// wrapped in [counted], [countedDo] or [heldChange]. Each counted one
// gets the count the app makes as it handles it, no fewer (a control
// would flicker) and no more (a control would wait for a state that
// never comes).
type edits struct {
	// seen is the count in the last state the pane took, and last the
	// count the last change sent makes at the least.
	seen, last uint64
}

// see takes the count in a state that came.
func (e *edits) see(n uint64) { e.seen = max(e.seen, n) }

// sent notes in, sent to the app, and is the count that has it: 0 for
// one the app does not count. The app handles intents in the order sent,
// each counted, so it makes at least one more than any change sent
// before it, or seen done.
func (e *edits) sent(in gunim.Intent) uint64 {
	if in == nil || !app.CountsAsSharingEdit(in) {
		return 0
	}
	e.last = max(e.last, e.seen) + 1
	return e.last
}

// counted is f, the intent it returns noted as sent.
func counted[T any](e *edits, f func(T, *gunim.UI) gunim.Intent) func(T, *gunim.UI) gunim.Intent {
	return func(v T, u *gunim.UI) gunim.Intent {
		in := f(v, u)
		e.sent(in)
		return in
	}
}

// countedDo is f, the intent it returns noted as sent.
func countedDo(e *edits, f func(*gunim.UI) gunim.Intent) func(*gunim.UI) gunim.Intent {
	return func(u *gunim.UI) gunim.Intent {
		in := f(u)
		e.sent(in)
		return in
	}
}

// waiter is a control on a page that keeps what the user left it at until
// the app has had the change.
type waiter struct {
	e     *edits
	until uint64
}

func (e *edits) hold() *waiter { return &waiter{e: e} }

// wait waits for the change counted n: none for 0.
func (h *waiter) wait(n uint64) {
	if n > 0 {
		h.until = n
	}
}

// settled says the states coming have the control's last change: it may
// be set from them.
func (h *waiter) settled() bool { return h.e.seen >= h.until }

// heldChange is change, the intent it returns noted as sent, and h
// waiting for it.
func heldChange[T any](h *waiter, change func(T, *gunim.UI) gunim.Intent) func(T, *gunim.UI) gunim.Intent {
	return func(v T, u *gunim.UI) gunim.Intent {
		in := change(v, u)
		h.wait(h.e.sent(in))
		return in
	}
}

// setHeld sets t to on as setOn does, unless h waits for its change. It
// is what t shows.
func setHeld(t interface {
	Checked() bool
	SetChecked(bool, *gunim.UI)
}, h *waiter, on bool, u *gunim.UI) bool {
	if h.settled() {
		setOn(t, on, u)
	}
	return t.Checked()
}
