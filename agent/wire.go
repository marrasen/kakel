package agent

// What an agent says to a window, and what it hears back.
//
// One JSON object per line, each way. A line is a whole request or a
// whole answer, so neither end has to frame anything: this carries a few
// short messages about a screen, not a stream of a program's output.
//
// A kakel between an agent and the kakel with its panes reads each and
// writes it again (far.go), so a field only the two at the ends know is
// lost on the way: nothing may depend on one getting through.
type ask struct {
	// Do is what is wanted: "hello", "use", "panes", "read", "output",
	// "send", "wait", "restart" or "open".
	Do string `json:"do"`

	// Protocol is what the first message carries, and nothing else
	// does. See hello.
	Protocol string `json:"protocol,omitempty"`

	// Nonce is what the first message carries, with Protocol, when the
	// agent wants the window to prove it knows the proof key in the
	// port file before it is given a code. See PortFile.
	Nonce string `json:"nonce,omitempty"`

	// Code is the session code the user gave the agent. Only "use"
	// carries one.
	Code string `json:"code,omitempty"`

	// Pane is which of the panes handed over this is about.
	Pane string `json:"pane,omitempty"`

	// Text is what to type, for "send", and what is being asked for, for
	// "secret".
	Text string `json:"text,omitempty"`

	// WaitMS is how long to wait for the user to type a secret, for
	// "secret". Zero is the window's own idea of long enough.
	WaitMS int `json:"wait_ms,omitempty"`

	// Keys are the keys to press after the text, by name, for "send".
	// See KeyNames.
	Keys []string `json:"keys,omitempty"`

	// Lines is how many lines of the pane to send back, ending at the
	// bottom of the screen and reaching into what has scrolled off, for
	// "read" and "wait". Zero is the screen. For "output" it is the most
	// lines to give back of what the last command printed.
	Lines int `json:"lines,omitempty"`

	// Until is what "wait" is waiting for.
	Until wait `json:"until"`
}

// wait says what a "wait" is waiting for.
//
// Whichever happens first. A wait with nothing set waits for the screen
// to go quiet, which is what waiting for a command to finish looks like
// when the program cannot be asked.
type wait struct {
	// Contains ends the wait as soon as the screen holds this text.
	Contains string `json:"contains,omitempty"`

	// SinceKeys waits for Contains to arrive rather than matching what
	// the pane already held. See Until.
	SinceKeys bool `json:"since_keys,omitempty"`

	// QuietMS ends it once the pane has said nothing for this long.
	// Zero means the default.
	QuietMS int `json:"quiet_ms,omitempty"`

	// TimeoutMS gives up after this long and says what is on the screen
	// anyway. Zero means the default.
	TimeoutMS int `json:"timeout_ms,omitempty"`
}

// hello is what an agent has to say before anything else, and is the
// first thing on the connection.
//
// It is not a version check, though it is that too. A browser can be
// made to send a chosen body to a port on this machine -- it cannot
// read the answer, but it does not need to, and typing into somebody's
// shell blind is enough. What it cannot do is choose the first bytes:
// an HTTP request begins with a request line, and this window hangs up
// on a first line that is not exactly this.
//
// It says 4 because a window of the third version answers "use" with one
// pane rather than with a share, and an agent talking to one would hold
// the first pane of a share and never learn about the rest.
const hello = "gridterm-agent-4"

// said is what the window answers.
//
// Error and the rest are exclusive: a request that failed says why and
// carries nothing else.
type said struct {
	// Error says what went wrong, and is empty when nothing did.
	Error string `json:"error,omitempty"`

	// Pane is the pane a "restart" or an "open" gave back.
	Pane *Pane `json:"pane,omitempty"`

	// Share is what a "use" opened: the share and the panes in it.
	Share *Share `json:"share,omitempty"`

	// Panes is what this agent has been handed, for "panes".
	Panes []Pane `json:"panes,omitempty"`

	// Look is the screen, for "read" and "wait".
	Look *Look `json:"look,omitempty"`

	// Waited says a "wait" gave up on time rather than because what it
	// was waiting for happened. The screen still comes with it: what is
	// on a screen that never settled is worth reading.
	Waited bool `json:"waited,omitempty"`

	// Because is how a "wait" ended, as one of the reasons in agent.go.
	Because string `json:"because,omitempty"`

	// Proof answers a hello's Nonce: Prove(key, nonce), from a window
	// that keeps a proof key. See PortFile.
	Proof string `json:"proof,omitempty"`

	// OK says a request that has nothing to give back succeeded.
	OK bool `json:"ok,omitempty"`

	// Typed says the user typed the secret that was asked for, for
	// "secret". False is the time running out, and never what they
	// typed.
	Typed bool `json:"typed,omitempty"`
}
