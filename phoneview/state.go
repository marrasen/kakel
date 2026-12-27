// Package phoneview draws kakel's page on the phone: the PIN, the list of
// the person's computers with their terminals, and a terminal. It takes
// what phoneconn knows of the computers, and draws it with gunim's
// widgets, each change moving to its new state.
package phoneview

import "time"

// Screen is what fills the page.
type Screen uint8

const (
	// ScreenList is the user's computers, and over them the terminal
	// opened, while one is.
	ScreenList Screen = iota
	// ScreenPIN asks for the PIN, or has one chosen as the browser pairs.
	ScreenPIN
	// ScreenUnpaired says the browser isn't paired with the computers, or
	// that the code it came with was used.
	ScreenUnpaired
)

// State is all the page shows. The program's half makes it from the
// page's connections, and the view shows it.
type State struct {
	Screen Screen
	// Cards are the computers, in the hub's order, and Empty what the list
	// says while it has none: its title and words.
	Cards        []Card
	Empty, Under string
	// Hub and HubSays are what the page says of a hub that doesn't
	// answer, or refuses: "" while it answers.
	Hub, HubSays string
	// Note is said quietly under the list, as a browser that keeps
	// nothing for the page.
	Note string
	PIN  PIN
	// Unpaired and UnpairedSays are the title and the words of
	// ScreenUnpaired.
	Unpaired, UnpairedSays string
	// Term is the terminal open, nil for none.
	Term *Term
	// TextSize is the size of the terminal's text.
	TextSize float32
}

// Dot is how a computer's dot stands.
type Dot uint8

const (
	// DotOff: not reached, as offline or refusing.
	DotOff Dot = iota
	// DotOn: reached.
	DotOn
	// DotBusy: being reached, or waiting to be reached again.
	DotBusy
	// DotAsks: it asks for something of the person, as the PIN.
	DotAsks
)

// Card is one computer.
type Card struct {
	ID, Name string
	Dot      Dot
	// Says is what it says under its name, "" while it is open.
	Says string
	// Link is what its link does, "" for none, with its words.
	Link      Link
	LinkWords string
	// Open says it is reached: its terminals show, and New terminal.
	Open  bool
	Terms []Row
}

// Link is what a computer's link does.
type Link uint8

const (
	LinkNone Link = iota
	// LinkPIN shows the PIN's screen.
	LinkPIN
	// LinkRetry tries the computer again now.
	LinkRetry
	// LinkConnect connects to a computer that rests.
	LinkConnect
)

// Row is one terminal of a computer.
type Row struct {
	ID, Title, End string
}

// PINMode is what the PIN's screen asks for.
type PINMode uint8

const (
	// PINEnter asks for the PIN.
	PINEnter PINMode = iota
	// PINChoose has a PIN chosen, and PINAgain the same again.
	PINChoose
	PINAgain
)

// PIN is the PIN's screen.
type PIN struct {
	Mode  PINMode
	Title string
	// Says is what it says under the keys: a wrong PIN, a wait, a lock.
	Says string
	// Until is when a PIN may be typed again, zero for now. Shake counts
	// the PINs found wrong, and each new one shakes the dots.
	Until time.Time
	Shake int
	// Locked takes no PIN, until a laptop or desktop unlocks the phone.
	Locked bool
	// Back says there is a list to go back to: a computer is open.
	Back   bool
	Forgot string
	// Taken counts the PINs the page has taken from the pad. The pad
	// clears itself as it hands one over, so a change of Mode that
	// comes with one leaves the digits typed since, as a quick finger
	// types the PIN again.
	Taken int
}

// Term is the terminal open.
type Term struct {
	// Key names its shell, and changes as it is taken over again after a
	// lost connection.
	Key  string
	Comp string
	// Title is its title, and Says what is wrong, "" while it works.
	// Note is said in its place, while nothing is wrong, as a copy the
	// browser refused.
	Title, Says, Note string
	// Working says what is typed goes to it.
	Working bool
}
