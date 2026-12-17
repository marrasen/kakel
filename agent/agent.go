// Package agent lets a program the user is talking to work in a pane of
// this window.
//
// It is not a second window taking over. An agent is given one pane at a
// time, by the user, and what it can do with it is read the screen, type
// into it, and wait for the screen to settle -- which is what watching
// somebody work looks like from the outside. It cannot reach a pane it
// was not handed, open a connection of this window's, or read a file
// through it.
//
// That is a narrow way in, not a fence around what happens next. What it
// types goes into a live shell, so anything that shell can run it can
// ask for, and it runs as whoever the user set that pane up as. The
// point is that it happens in one pane, in front of the user, who is
// watching and can take it back.
//
// The user picks a pane and gets a code. The code is the whole of what
// lets anything in. It is made fresh, and only a new code or the share
// thrown away makes it useless. The window keeps it in a file only this
// user can read, as share codes are; showing it puts it on the
// clipboard, which on Windows is kept in the clipboard history and may
// be sent to the user's Microsoft account, so a code that has been
// shown has been out of this process.
//
// A share may also be offered to another of the user's kakels, where an
// agent runs: that kakel listens on its own loopback address, and passes
// what the agent asks back to this one, which decides it all. See far.go.
//
// The listener is on the loopback address and nothing else. That is not
// the same as this user: a loopback port on Windows is reachable by
// every session on the machine. What it is worth reaching is bounded by
// the code, and what it costs to reach without one is bounded by
// mostAgents and by hanging up on anything that does not say what it
// is.
package agent

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base32"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/marrasen/kakel/conf"
)

// LongestSecretWait is how long an ask for a secret stays on a pane with
// nobody answering it.
//
// It is long because the user may be fetching the password from
// somewhere, and bounded so that a line nobody is waiting on any more
// does not sit on the pane for good.
const LongestSecretWait = 10 * time.Minute

// LongestCall is the most one agent call waits, for a secret, a command or a list of steps; it stays under the 60
// seconds an agent program commonly allows a tool call.
const LongestCall = 45 * time.Second

// Window is what an agent may do with the panes it has been handed.
//
// Every method is called from a goroutine serving one agent, so an
// implementation that touches the window has to hand the work to
// whatever draws.
//
// Use is the only way in. It takes a code the user gave the agent and
// gives back the share that code names, with the panes in it; a code
// that names nothing, or a share the user has ended, fails. Look and
// Send then work on the names Use gave, and fail for any other.
//
// Shared is the panes of a share as it stands. The user adds panes and
// takes them out while an agent works, so an agent that asks again gets
// what it has now.
//
// Look takes how many lines to give back, ending at the bottom of the
// screen, and zero for the screen. Send types text and then presses the
// named keys; a name it does not know is refused and nothing is typed.
//
// Output is the last command's output on its own, at most most lines of
// it. A window that cannot tell where that command's output began says
// so and gives nothing.
//
// Secret asks the user to type something into the pane and waits for
// them to. It reports whether they did before the time ran out, and
// never what they typed: the characters go to the program in the pane
// and nowhere else. An ask the time ran out on stays on the pane, and
// asking again for the same thing waits on it again.
//
// Restart starts a pane's program again, for a pane whose program has
// finished and whose hand-over allows it. The pane is the same pane, so
// the id goes on naming it.
//
// Open opens another pane where a pane is, handed over as it opens, and
// gives back the new one. It opens no connection: a machine the window
// is not connected to is refused.
type Window interface {
	Use(code string) (Share, error)
	Shared(share uint64) ([]Pane, error)
	Look(id string, lines int) (Look, error)
	Output(id string, most int) (Look, error)
	Send(id, text string, keys []string) error
	Restart(id string) (Pane, error)
	Open(id string) (Pane, error)
	Secret(id, what string, wait time.Duration) (bool, error)
}

// May is what a hand-over allows beyond reading a pane and typing into
// it.
//
// Each one is a box the user ticked when they handed the pane over. The
// window enforces them; an agent is told what they are so it does not
// spend calls finding out.
type May struct {
	// Restart lets the agent start a closed pane's program again.
	Restart bool `json:"restart_a_closed_connection,omitempty"`

	// OpenMore lets it open another pane on the machine this one is on.
	OpenMore bool `json:"open_another_pane_there,omitempty"`

	// ReadOnly refuses its typing, for watching without touching.
	ReadOnly bool `json:"read_only,omitempty"`

	// ReadBack lets it read above the last clear.
	ReadBack bool `json:"read_above_a_clear,omitempty"`
}

// Share is what a code names: a set of panes the user has put in it.
//
// The set changes while an agent works. What does not change is the
// share itself, which is why its id is in every pane's name: a name from
// a share that has ended names nothing, and a connection holding one
// share cannot reach another's panes.
type Share struct {
	// ID names the share, and begins the name of every pane in it.
	ID uint64 `json:"share"`

	// Panes is what was in it at the moment the code was used.
	Panes []Pane `json:"panes"`
}

// ShareOf is the share a pane's name begins with, and whether the name
// is one of these at all.
//
// A name is two numbers with one dot between them and nothing else.
func ShareOf(pane string) (uint64, bool) {
	at, n, ok := strings.Cut(pane, ".")
	if !ok || !counting(at) || !counting(n) {
		return 0, false
	}
	id, err := strconv.ParseUint(at, 10, 64)
	if err != nil {
		return 0, false
	}
	return id, true
}

// counting reports whether s is a number the way these names write one:
// digits, no sign, no space, and no leading zero.
func counting(s string) bool {
	if s == "" || (len(s) > 1 && s[0] == '0') {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

// ErrShareOver says a share has ended, so the panes that were in it are
// nobody's to reach.
var ErrShareOver = errors.New("that share is over")

// ErrNoShare says a code names no share a window offers. Window.Use says
// it, matched with errors.Is, for a code another kakel may know: see
// Config.Far.
var ErrNoShare = errors.New("that code does not name a share this window is offering")

// Pane is one pane of a share.
type Pane struct {
	// ID names the pane for as long as the user leaves it in the share.
	// It begins with the share's own id.
	ID string `json:"id"`

	// Label is what the window calls it, so an agent holding two panes
	// can tell them apart.
	Label string `json:"label"`

	// Cols and Rows are the size of its screen.
	Cols int `json:"cols"`
	Rows int `json:"rows"`

	// Ended says the program in the pane has already finished, so what
	// it printed can be read and nothing can be typed into it.
	Ended bool `json:"ended,omitempty"`

	// May is what the user allowed for this pane beyond reading and
	// typing.
	May May `json:"may"`
}

// MostLines caps how many lines one read may ask for.
//
// A read renders a screenful at a time under the pane's lock, so a long
// one keeps the window from drawing; this is what one read may cost.
const MostLines = 500

// Image is one image on a pane's screen, for a reader that sees
// text and would otherwise see blank cells where the pixels are.
type Image struct {
	// Top is the screen row its first row is on, counted from zero,
	// and Rows and Cols how many cells it covers.
	Top  int `json:"top"`
	Rows int `json:"rows"`
	Cols int `json:"cols"`

	// Width and Height are the pixels it holds.
	Width  int `json:"width"`
	Height int `json:"height"`

	// Wire says it came from another window's screen, as OSC 1338,
	// rather than from a program in this pane as OSC 1337.
	Wire bool `json:"wire,omitempty"`
}

// Look is a pane as it stands.
type Look struct {
	// Screen is what is on it now, as plain text: one line per row,
	// trailing spaces cut, no escape sequences, and more rows than the
	// screen has when lines asked for history. An agent reads it the
	// way the user does.
	Screen string `json:"screen"`

	// Gone says the program in the pane has finished, so waiting for it
	// to say more is waiting for nothing.
	Gone bool `json:"gone"`

	// Changed counts how many times the pane has said anything. Waiting
	// for a screen to settle watches this rather than comparing text,
	// so output that redraws the same image still counts as movement.
	Changed uint64 `json:"changed"`

	// Row and Col are where the cursor is on the screen, counted from
	// zero at the top left. They are the screen's own rows, so they say
	// nothing about lines that have scrolled off.
	Row int `json:"row"`
	Col int `json:"col"`

	// Cols and Rows are the size of the screen this reading came from,
	// so two readings taken at different sizes can be told apart.
	Cols int `json:"cols,omitempty"`
	Rows int `json:"rows,omitempty"`

	// Alt says a full-screen program is drawing, such as vim, top or
	// mc. Nothing has scrolled off while one is, so a read of more than
	// the screen gives the screen.
	Alt bool `json:"alt,omitempty"`

	// All says the read asked for more lines than the pane has kept, so
	// what came back is everything there is to read.
	All bool `json:"all,omitempty"`

	// Trimmed says the blank rows under the last line with anything on
	// it were left out, so a read of fifteen lines from a pane doing
	// nothing much comes back shorter than fifteen.
	Trimmed bool `json:"trimmed,omitempty"`

	// Images are the images on the screen. The cells under one
	// read back as blank, so without this a reader cannot tell a
	// image that arrived from one that never did.
	Images []Image `json:"images,omitempty"`

	// Note is what the window has to say about this answer beyond the
	// screen itself, and is empty when it has nothing.
	Note string `json:"note,omitempty"`

	// Marks says the shell sends the marks that say when a command
	// starts and finishes. Nothing else about the command line means
	// anything without it.
	Marks bool `json:"shell_marks_commands,omitempty"`

	// Running says a command is running, from the shell's own marks.
	Running bool `json:"command_running,omitempty"`

	// Done counts the commands the shell has said finished. It only
	// moves forward, so a reading taken before keys were sent and one
	// taken after tell a real finish from a command that is stuck.
	Done uint64 `json:"commands_finished,omitempty"`

	// Status is what the last command that finished exited with, and
	// HasStatus says the shell gave a status at all.
	Status    int  `json:"exit_status,omitempty"`
	HasStatus bool `json:"shell_gave_a_status,omitempty"`

	// Back says the prompt the last keys were typed at is back at the
	// bottom of the screen, with nothing typed at it yet. It is what a
	// shell that marks nothing has instead of a finish, and it is
	// guesswork: a prompt that carries the time or a branch name never
	// comes back the same.
	Back bool `json:"prompt_is_back,omitempty"`

	// Watching says the window wrote a prompt down when the agent last
	// typed, so Back is a question it can answer. Without it nothing has
	// been typed here yet, or there was no prompt to write down.
	Watching bool `json:"watching_for_the_prompt,omitempty"`

	// Yours says the last command to finish did so after the agent last
	// typed, so the shell is reporting on what the agent sent. Without
	// it the status belongs to whatever ran here before, which may be
	// the user's own work.
	Yours bool `json:"the_last_finish_is_yours,omitempty"`
}

// How a wait ended, in the words the agent is given.
//
// They are constants because the window decides the ending and the tools
// word the answer, and the two must not drift.
const (
	EndedOnMarks  = "the shell said the command had finished"
	EndedOnPrompt = "the prompt you typed at came back, which usually means the command finished"
	EndedOnQuiet  = "the pane stopped changing, which is not the same as a command finishing"
	EndedOnStuck  = "the pane stopped changing while the shell still says a command is running"
	EndedOnText   = "the text you were waiting for is on the screen"
	EndedOnGone   = "the program in the pane finished"
	EndedOnTime   = "the time ran out"
)

// Ending says how a wait ended.
type Ending struct {
	// GaveUp says the time ran out rather than what was waited for
	// happening.
	GaveUp bool

	// Because is one of the reasons above, and empty from a window of an
	// older build that did not say.
	Because string
}

// NewCode makes a code for an agent share.
//
// It is a secret and nothing else: kakel -mcp finds the window by the
// port file (see KeepPort), so the code lasts across restarts of kakel,
// which listens on another port each run. The secret is twenty bytes
// from the system's random source, which is not guessable. The window
// keeps it in a file only this user can read, as share codes are, so the
// share comes back with the same code.
func NewCode() (string, error) {
	secret, err := newSecret()
	if err != nil {
		return "", err
	}
	return codePrefix + "-" + secret, nil
}

// NewPortCode makes a code of the older shape, which carries the port
// to reach the window on. A window found by its port and not by the
// port file, as in a test with two windows, gives these; kakel -mcp
// reads them for one release, from the windows of older builds.
func NewPortCode(port int) (string, error) {
	secret, err := newSecret()
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("%s-%d-%s", portCodePrefix, port, secret), nil
}

// newSecret is twenty random bytes, written in base 32.
func newSecret() (string, error) {
	var b [20]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", fmt.Errorf("agent: no randomness for a code: %w", err)
	}
	return strings.ToLower(base32.StdEncoding.WithPadding(base32.NoPadding).EncodeToString(b[:])), nil
}

// ReadCode is the port to dial for a code: the one in it, for a code of
// the older shape, or the one in the port file in kakel's settings
// directory.
//
// The whole code is what the window is given back, not the secret half.
func ReadCode(code string) (port int, err error) {
	port, _, err = findBy(code)
	return port, err
}

// findBy is the port to dial for a code, and the proof key the window
// on it has to show it knows: nil for a code of the older shape, which
// carries its port and is checked by nothing but itself.
func findBy(code string) (port int, key []byte, err error) {
	parts := strings.Split(strings.TrimSpace(code), "-")
	switch {
	case len(parts) == 2 && parts[0] == codePrefix && parts[1] != "":
		dir, err := conf.Dir()
		if err != nil {
			return 0, nil, err
		}
		return placeIn(dir)
	case len(parts) == 3 && parts[0] == portCodePrefix && parts[2] != "":
		port, err = strconv.Atoi(parts[1])
		if err != nil || port < 1 || port > 65535 {
			return 0, nil, fmt.Errorf("%q does not name a port to reach kakel on", code)
		}
		return port, nil, nil
	}
	return 0, nil, fmt.Errorf("%q is not a kakel session code", code)
}

// codePrefix begins every code, so something pasted by mistake is
// turned away by name rather than tried against the window.
// portCodePrefix begins a code of the older shape, which carries its
// port.
const (
	codePrefix     = "gt2"
	portCodePrefix = "gt1"
)

// PortFile is the file, in kakel's settings directory, that a kakel
// listening for agents keeps its port in, for kakel -mcp to find it by.
//
// The port is not all it holds. A kakel that crashed leaves the file
// behind, and the port in it is then free for any program on the
// machine to listen on, another user's too. kakel -mcp must not hand
// such a program a code: codes last across restarts, so whoever caught
// one could use it on the real kakel later. So the file also holds a
// proof key, new each run, and kakel -mcp gives the code only to a
// window that shows it knows the key (see Prove). The file is readable
// by this user only, so a program of another user cannot.
const PortFile = "agent_port"

// NewProofKey makes the key a kakel keeps in the port file for one run,
// thirty-two bytes from the system's random source.
func NewProofKey() ([]byte, error) {
	key := make([]byte, 32)
	if _, err := rand.Read(key); err != nil {
		return nil, fmt.Errorf("agent: no randomness for a proof key: %w", err)
	}
	return key, nil
}

// Prove is what a window that knows key answers a nonce with:
// HMAC-SHA256 of the nonce, in hex. Someone watching the answer learns
// nothing of the key, and an answer to one nonce is no use for another.
func Prove(key []byte, nonce string) string {
	mac := hmac.New(sha256.New, key)
	mac.Write([]byte(nonce))
	return hex.EncodeToString(mac.Sum(nil))
}

// proves says whether proof is Prove(key, nonce), in time that does
// not depend on how much of it is right.
func proves(key []byte, nonce, proof string) bool {
	got, err := hex.DecodeString(proof)
	if err != nil {
		return false
	}
	want, _ := hex.DecodeString(Prove(key, nonce))
	return hmac.Equal(got, want)
}

// KeepPort writes port and the proof key to the port file in dir,
// readable by this user only.
func KeepPort(dir string, port int, key []byte) error {
	if len(key) < 16 {
		return errors.New("agent: keep the port: the proof key is too short")
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("agent: keep the port: %w", err)
	}
	at := filepath.Join(dir, PortFile)
	tmp, err := os.CreateTemp(dir, PortFile+".*")
	if err != nil {
		return fmt.Errorf("agent: keep the port: %w", err)
	}
	// Mode first, then the key: the key is never in a file another
	// user could read, not even for a moment.
	err = tmp.Chmod(0o600)
	if err == nil {
		_, err = tmp.WriteString(strconv.Itoa(port) + "\n" + hex.EncodeToString(key) + "\n")
	}
	err = errors.Join(err, tmp.Close())
	if err == nil {
		err = os.Rename(tmp.Name(), at)
	}
	if err != nil {
		_ = os.Remove(tmp.Name())
		return fmt.Errorf("agent: keep the port: %w", err)
	}
	return nil
}

// DropPort removes the port file in dir, when it still names port: a
// kakel that has stopped listening, and not one listening since.
func DropPort(dir string, port int) error {
	if have, err := PortIn(dir); err != nil || have != port {
		return nil
	}
	if err := os.Remove(filepath.Join(dir, PortFile)); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("agent: drop the port: %w", err)
	}
	return nil
}

// Taken reports whether a kakel listens where the port file in kakel's
// settings directory says: its own, or that of another kakel that has
// the same settings.
func Taken() bool {
	code, err := NewCode()
	if err != nil {
		return false
	}
	// It proves itself before any code is sent, and none is.
	c, err := Dial(code)
	if err != nil {
		return false
	}
	_ = c.Close()
	return true
}

// PortIn is the port the port file in dir names.
func PortIn(dir string) (int, error) {
	port, _, err := placeIn(dir)
	return port, err
}

// placeIn is the port and the proof key the port file in dir holds.
func placeIn(dir string) (int, []byte, error) {
	at := filepath.Join(dir, PortFile)
	raw, err := os.ReadFile(at)
	if errors.Is(err, fs.ErrNotExist) {
		return 0, nil, fmt.Errorf("agent: kakel is not listening for agents: there is no %s in %s. Start kakel and turn the share on. A portable kakel keeps its settings in another folder", PortFile, dir)
	}
	if err != nil {
		return 0, nil, fmt.Errorf("agent: find kakel: %w", err)
	}
	lines := strings.Fields(string(raw))
	if len(lines) == 0 {
		return 0, nil, fmt.Errorf("agent: %s does not name a port", at)
	}
	port, err := strconv.Atoi(lines[0])
	if err != nil || port < 1 || port > 65535 {
		return 0, nil, fmt.Errorf("agent: %s does not name a port", at)
	}
	var key []byte
	if len(lines) > 1 {
		key, err = hex.DecodeString(lines[1])
	}
	if len(lines) < 2 || err != nil || len(key) < 16 {
		return 0, nil, fmt.Errorf("agent: %s holds no proof key: start kakel again", at)
	}
	return port, key, nil
}

// What the boxes on the hand-over dialog are called.
//
// One string each, here rather than in the window that draws them,
// because the MCP server quotes these names back to an agent when it
// refuses something: "ask the user to tick X" has to name the box the
// user is actually looking at. Two copies of a name drift the first time
// one is reworded, and the agent is then telling the user to look for
// something that is not there.
const (
	BoxRestart  = "Restart the connection"
	BoxOpenMore = "Open more panes"
	BoxReadOnly = "Read only"
	BoxReadBack = "Read cleared scrollback"
)
