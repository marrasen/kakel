package phoneview

import (
	"fmt"
	"strings"
	"time"

	"github.com/marrasen/kakel/network"
	"github.com/marrasen/kakel/phoneconn"
	"github.com/marrasen/kakel/serve"
)

// What the page says, as review/phone-kakel-plan.md's table of what went
// wrong has it, and WORDING.md lists. Each says the computer's name, and
// the phone's: the phone's comes from the computers (serve.Window.Phone),
// and is "this phone" until one says it.

// The page's titles.
const (
	listTitle  = "Your computers"
	pageTitle  = "kakel"
	newTermRow = "New terminal"
)

// phoneOr is the phone's name, or "this phone" while no computer said it.
func phoneOr(phone string) string {
	if phone == "" {
		return "this phone"
	}
	return phone
}

// unlockAt is where a laptop or desktop unlocks the phone.
func unlockAt(phone string) string {
	return "Phones › " + phoneOr(phone) + " › ⋯ › Unlock"
}

// codesAt is where a laptop or desktop shows the phone's codes again.
func codesAt(phone string) string {
	return "On one of your laptops or desktops, open Settings › Network, find " + phoneOr(phone) +
		" under Phones, and choose Show the codes again… from its ⋯ menu"
}

// notCopiedSays is a terminal whose program copied something the browser
// kept off the clipboard, as one on plain http does.
const notCopiedSays = "Not copied: this browser doesn't let the page use the clipboard."

// The PIN's screen.
func pinTitle(phone string) string { return "PIN for " + phoneOr(phone) }

const (
	chooseTitle = "Choose a PIN"
	againTitle  = "The same PIN again"
	chooseSays  = "Six digits. Each time kakel opens on this phone, it asks for them."
	differSays  = "The PINs differ. Choose one again."
	checking    = "Checking the PIN…"
	forgotLink  = "Forgot the PIN?"
)

// forgotSays is what Forgot the PIN? says.
func forgotSays(phone string) string {
	return codesAt(phone) + ". You choose a new PIN with the second code."
}

// triesFrom is the most tries left before the lock that are said: from
// there on, every word of the PIN says how many are left.
const triesFrom = 5

// triesLeft says the tries left before the phone is locked, from five, and
// is "" before.
func triesLeft(tries int) string {
	switch {
	case tries == 1:
		return "1 try left before the phone is locked."
	case tries > 1 && tries <= triesFrom:
		return fmt.Sprintf("%d tries left before the phone is locked.", tries)
	}
	return ""
}

// wrongPIN is a wrong PIN, with the tries left before the lock from five.
func wrongPIN(tries int) string {
	if left := triesLeft(tries); left != "" {
		return "Wrong PIN. " + left
	}
	return "Wrong PIN. Try again."
}

// waitSays is a moment's wait after a wrong PIN, left long: wrong says it
// came with a PIN typed. On the PIN's screen the pad counts it down itself.
func waitSays(wrong bool, left time.Duration) string {
	says := "Try again in " + howLong(left) + "."
	if wrong {
		says = "Wrong PIN. " + says
	}
	return says
}

// lockedSays is a phone locked after wrong PINs.
func lockedSays(phone string) string {
	return "Too many wrong PINs. Unlock it on a laptop or desktop: " + unlockAt(phone) + "."
}

// othersTake is what the PIN's screen says while some computers have
// locked the phone, and others, which haven't heard of it yet, still take
// the PIN. No name starts a sentence, as a name keeps the letters it has.
func othersTake(locked, asking []string) string {
	return "Locked on " + andList(locked) + " after too many wrong PINs. " + ended("The PIN still goes to "+andList(asking))
}

// ended is s with a full stop, unless it ends with a name's ellipsis
// already, as a computer whose name isn't known yet has.
func ended(s string) string {
	if strings.HasSuffix(s, "…") {
		return s
	}
	return s + "."
}

// andList is names joined as a list in a sentence.
func andList(names []string) string {
	if len(names) < 2 {
		return strings.Join(names, "")
	}
	return strings.Join(names[:len(names)-1], ", ") + " and " + names[len(names)-1]
}

// howLong is a wait as the page says it: in whole minutes, rounded up,
// under an hour, and seconds under a minute.
func howLong(d time.Duration) string {
	switch s := int((d + time.Second - 1) / time.Second); {
	case s <= 1:
		return "1 second"
	case s < 60:
		return fmt.Sprintf("%d seconds", s)
	case s <= 60:
		return "1 minute"
	default:
		return fmt.Sprintf("%d minutes", (s+59)/60)
	}
}

// What the page says in place of the list.
const (
	unpairedTitle = "This browser isn't paired"
	usedTitle     = "This code was used, or has expired"
	lookingTitle  = "Looking for your computers…"
	noneTitle     = "No computers for this phone"
	hubTitle      = "The hub doesn't answer"
	hubNotTitle   = "This hub doesn't show kakel to this phone now"
)

// unpairedSays is what a browser that lost its data, or never paired, is
// told.
func unpairedSays(phone string) string {
	return "This browser isn't paired with your computers. " + codesAt(phone) + " and scan the second code with this phone's camera."
}

// usedSays is what a code used up, or whose step has closed, is told.
func usedSays(phone string) string {
	return codesAt(phone) + " and scan the second code with this phone's camera. A code works only while its step is open."
}

// noneSays is what a phone that may use no computer is told.
func noneSays(phone string) string {
	return "On a laptop or desktop, choose which computers " + phoneOr(phone) +
		" may use: Settings › Network › Phones › " + phoneOr(phone) + " › ⋯ › What it can use…"
}

// hubSays is a hub that stopped answering the page. The tunnel is named
// after the hub, whose name the page doesn't know.
const hubSays = "kakel opens on the phone only while WireGuard and the hub are on. Open the WireGuard app and turn on the tunnel to your hub. Trying again…"

// hubNotSays is a hub that refuses the page.
const hubNotSays = "On a laptop or desktop, tick it under Settings › Network › Phones reach kakel through."

// The storage a browser refused.
const keptNothing = "This browser keeps nothing for this page, so it pairs again each time kakel opens. Allow it to keep data for this page, or leave private browsing."

// nameOf is what a computer is called on the page: its own name, or, while
// it never said one, words that tell it from the others.
func nameOf(c phoneconn.Computer) string {
	if c.Name != "" {
		return c.Name
	}
	id := strings.TrimSuffix(network.IDPrefix(c.ID), "…")
	if len(id) > 6 {
		id = id[:6]
	}
	return "Computer " + id + "…"
}

// says is what the list says of computer c, named name, at now, "" for
// nothing: it is open.
func says(c phoneconn.Computer, name, phone string, now time.Time) string {
	s := c.State
	// A computer with no name of its own is "it": the card's head names
	// it already, and once is enough.
	who, whom, at := name, name, "on "+name
	if c.Name == "" {
		who, whom, at = "It", "it", "there"
	}
	switch s.Kind {
	case phoneconn.Open:
		return ""
	case phoneconn.Connecting:
		return "Connecting…"
	case phoneconn.Offline:
		if s.Seen.IsZero() {
			return "Not reached since the hub started. Is it on, with kakel running?"
		}
		return "Not reached since " + seenAt(s.Seen, now) + ". Is it on, with kakel running?"
	case phoneconn.Old, phoneconn.OtherVersion:
		return "Update kakel " + at + " to use it from here."
	case phoneconn.NotAllowed:
		return who + " doesn't let " + phoneOr(phone) + " in now. On a laptop or desktop, check that " + phoneOr(phone) +
			" may use it, under Settings › Network › Phones › " + phoneOr(phone) + " › ⋯ › What it can use…, and that this hub is ticked under Phones reach kakel through."
	case phoneconn.Behind:
		return who + " hasn't heard of " + phoneOr(phone) + " yet. It will once it has been online for a minute."
	case phoneconn.EverythingOff:
		if c.Name == "" {
			return "Everything is off there. Turn it on in its Settings › Network to use it from here."
		}
		return "Everything is off on " + name + ". Turn it on there, in Settings › Network, to use it from here."
	case phoneconn.Busy:
		return who + " is busy with other phones' connections. Trying again…"
	case phoneconn.AsksPIN:
		if s.Wrong {
			return wrongPIN(s.Tries)
		}
		return who + " asks for the PIN."
	case phoneconn.Wait:
		return waitSays(s.Wrong, s.Until.Sub(now))
	case phoneconn.Locked:
		return lockedSays(phone)
	case phoneconn.Unpaired:
		switch {
		case s.Soon:
			return who + " hasn't heard of this browser yet. It will in a minute."
		case s.Wrong:
			return who + " refused this code: it was used, or has expired."
		}
		return "This browser isn't paired with " + whom + "."
	case phoneconn.ChoosePIN:
		return who + " asks for a PIN to be chosen."
	case phoneconn.Failed:
		return who + " couldn't save the pairing. Try again."
	case phoneconn.Lost:
		return "Connection lost. Trying again…"
	case phoneconn.Resting:
		return "Not connected, as this phone has as many open as it may."
	}
	return ""
}

// seenAt is when a computer was last on the hub: its time today, and its
// day before that.
func seenAt(t, now time.Time) string {
	t, now = t.Local(), now.Local()
	if y, m, d := t.Date(); y == now.Year() && m == now.Month() && d == now.Day() {
		return t.Format("15:04")
	}
	return t.Format("2 Jan 15:04")
}

// termEnd is what a terminal's row says at its right: that it has ended,
// or the machine it is on where that is another than the computer.
func termEnd(o serve.Open) string {
	switch {
	case o.Ended:
		return "ended"
	case o.Host != "" && o.Host != "Local":
		return o.Host
	}
	return ""
}

// termTitle is a terminal's title, as its row and its bar show it.
func termTitle(o serve.Open) string {
	if t := strings.TrimSpace(o.Label); t != "" {
		return t
	}
	return "Terminal"
}

// What a terminal says while it isn't working.
const (
	termLost     = "Connection lost. Reconnecting…"
	termGone     = "This terminal is no longer open on the computer."
	termEnded    = "Its program has ended."
	termOpening  = "Opening…"
	termNotOpen  = "Couldn't open a terminal"
	termNotTaken = "Couldn't take over the terminal"
)

// The links on a computer's card.
const (
	typePIN  = "Type the PIN"
	retryNow = "Retry"
	connect  = "Connect"
)
