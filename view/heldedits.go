package view

import "github.com/marrasen/gunim"

// edits are the changes the Sharing pane has asked of the app, counted
// as the app counts them in app.Sharing.Edits: one for each change it
// handles, worked or not.
//
// A box moves at the click, before the app has the change. A state the
// app sent before it had the change can still reach the page after the
// click, and it says the box is as it was: set from it, the box would
// tick, untick and tick again. So a control the user changed waits for
// a state that counts its change before it takes the state's word again.
type edits struct {
	// seen is the count in the last state the pane took, and last the
	// count the last change asked for makes at the least.
	seen, last uint64
}

// see takes the count in a state that came.
func (e *edits) see(n uint64) { e.seen = max(e.seen, n) }

// asked notes a change asked of the app, and is the count that has it.
// The app handles changes in the order sent, each counted, so it makes
// at least one more than any change asked before it, or seen done.
func (e *edits) asked() uint64 {
	e.last = max(e.last, e.seen) + 1
	return e.last
}

// waiter is a control on a page that keeps what the user left it at until
// the app has had the change.
type waiter struct {
	e     *edits
	until uint64
}

func (e *edits) hold() *waiter { return &waiter{e: e} }

// asked notes that the control asked for a change.
func (h *waiter) asked() { h.until = h.e.asked() }

// settled says the states coming have the control's last change: it may
// be set from them.
func (h *waiter) settled() bool { return h.e.seen >= h.until }

// heldChange is change, noting each change it asks of the app on h.
func heldChange[T any](h *waiter, change func(T, *gunim.UI) gunim.Intent) func(T, *gunim.UI) gunim.Intent {
	return func(v T, u *gunim.UI) gunim.Intent {
		in := change(v, u)
		if in != nil {
			h.asked()
		}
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
