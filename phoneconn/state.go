package phoneconn

import (
	"time"

	"github.com/marrasen/kakel/serve"
)

// Kind is where the page's connection to one computer stands, as the page
// draws it. Each comes with what State says beside it.
type Kind int

const (
	// Connecting: a connection is being opened.
	Connecting Kind = iota
	// Open: the computer is reached, and its Window is there.
	Open
	// Offline: the hub doesn't have the computer's kakel now. State.Seen
	// is when it had it last.
	Offline
	// Old: the computer's kakel is too old for kakel's page.
	Old
	// NotAllowed: the computer doesn't let phones in now, or not this one.
	NotAllowed
	// Behind: the computer hasn't heard of this phone, or of the hub, yet.
	// It is tried again, as it hears once it has been online for a while.
	Behind
	// EverythingOff: the computer's kakel has Everything off.
	EverythingOff
	// Busy: the computer, or the hub, carries as many of the pages'
	// connections as it may. It is tried again.
	Busy
	// AsksPIN: the computer asks for the PIN. State.Tries and State.Wrong
	// say more.
	AsksPIN
	// Wait: a moment after a wrong PIN, from the fifth there. A PIN may be
	// tried again at State.Until, when it asks for the PIN again by itself.
	// State.Tries and State.Wrong say more.
	Wait
	// Locked: too many wrong PINs, until a laptop or desktop unlocks the
	// phone.
	Locked
	// Unpaired: the computer doesn't know this browser's key: it pairs
	// again. State.Wrong says it refused the pairing secret the page gave,
	// as a code used up, or one whose step has closed. State.Soon says the
	// browser paired at another computer a moment ago: this one is tried
	// again until it hears of it, at State.Next.
	Unpaired
	// ChoosePIN: the computer took the pairing secret, and asks for a PIN
	// to be chosen with it. Conns.ChoosePIN gives it.
	ChoosePIN
	// OtherVersion: the computer answered in another version of the
	// protocol than this page speaks. State.Theirs is its.
	OtherVersion
	// Lost: the connection failed, or ended. It is tried again at
	// State.Next.
	Lost
	// Resting: the computer is online, and not connected, as the phone
	// holds as many connections at the hub as it may. Conns.Want opens
	// it.
	Resting
	// Failed: the computer took the pairing secret, and couldn't save the
	// pairing. Nothing was counted: Conns.Retry pairs again.
	Failed
)

// String names k, for the log.
func (k Kind) String() string {
	switch k {
	case Connecting:
		return "connecting"
	case Open:
		return "open"
	case Offline:
		return "offline"
	case Old:
		return "too old"
	case NotAllowed:
		return "doesn't let this phone in"
	case Behind:
		return "behind"
	case EverythingOff:
		return "everything off"
	case Busy:
		return "busy"
	case AsksPIN:
		return "asks for the PIN"
	case Wait:
		return "waits after wrong PINs"
	case Locked:
		return "locked"
	case Unpaired:
		return "unpaired"
	case ChoosePIN:
		return "asks for a PIN to be chosen"
	case OtherVersion:
		return "another version"
	case Lost:
		return "lost"
	case Resting:
		return "resting"
	case Failed:
		return "couldn't save the pairing"
	}
	return "unknown"
}

// State is a computer's Kind and what goes with it.
type State struct {
	Kind Kind
	// Seen is when the hub last had the computer, zero for never since it
	// started: for Offline, and kept for every other Kind.
	Seen time.Time
	// Tries is, for AsksPIN and Wait, how many wrong PINs may be tried
	// before the phone is locked, and -1 where the computer didn't say, as
	// it first asks.
	Tries int
	// Wrong says, for AsksPIN and Wait, that the last PIN given was wrong,
	// and for Unpaired that the pairing secret given was refused.
	Wrong bool
	// Soon says, for Unpaired, that the browser paired at another computer
	// a moment ago, and this one is tried again until it hears of it.
	Soon bool
	// Until is, for Wait, when a PIN may be tried again.
	Until time.Time
	// Theirs is, for OtherVersion, the version the computer said.
	Theirs serve.Version
	// Next is, for Lost, Busy, Behind, EverythingOff and Unpaired with
	// Soon, when it is tried
	// again by itself, zero for not by itself: only once the page comes
	// into sight, the browser is online again, or Retry.
	Next time.Time
}

// Seconds is how many whole seconds are left of a Wait at now, rounded up,
// and 0 for any other Kind.
func (s State) Seconds(now time.Time) int {
	if s.Kind != Wait || !s.Until.After(now) {
		return 0
	}
	return int((s.Until.Sub(now) + time.Second - 1) / time.Second)
}

// tried says whether the Kind is a refusal the computer is tried again
// after by itself, with a wait between. Offline is, where the hub closed the
// stream as offline while its list still says online.
func (k Kind) tried() bool {
	switch k {
	case Lost, Busy, Behind, EverythingOff, Offline:
		return true
	}
	return false
}
