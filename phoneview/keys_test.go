package phoneview

import (
	"strings"
	"testing"
	"time"

	"github.com/marrasen/kakel/phoneconn"
	"github.com/marrasen/kakel/serve"
)

// focusedLine is the line of the page's dump that has the keyboard, "" for
// none.
func focusedLine(p *phone) string {
	for _, l := range strings.Split(p.dump(), "\n") {
		if strings.HasSuffix(l, "(focused)") {
			return strings.TrimSpace(l)
		}
	}
	return ""
}

// A terminal that had the keyboard has it again when it is taken over
// again, as after the page was out of sight long enough to hang up: the
// person goes on typing where they were.
func TestTheKeyboardComesBackWithTheTerminal(t *testing.T) {
	h := newHub()
	h.away = 200 * time.Millisecond
	desk := h.newComputer(t, "desk", "desk", "~/src/kakel")
	p := h.open(t, browserKey(t), false, "", phoneSize)
	p.allow("", desk)
	p.conns.Retry("desk")
	p.await("desk open", func(st State) bool { d, _ := cardOf(st, "desk"); return len(d.Terms) == 1 })
	p.settle()
	p.tap("~/src/kakel")
	st := p.await("the terminal working", func(st State) bool { return st.Term != nil && st.Term.Working })
	p.settle()
	if focusedLine(p) == "" {
		t.Fatalf("the terminal opened hasn't the keyboard:\n%s", p.dump())
	}
	first := st.Term.Key

	p.conns.Sight(false)
	for end := time.Now().Add(time.Second); time.Now().Before(end); {
		p.frames(1)
	}
	p.conns.Sight(true)
	p.await("the terminal taken over again", func(st State) bool {
		return st.Term != nil && st.Term.Working && st.Term.Key != first
	})
	p.settle()
	if focusedLine(p) == "" {
		t.Fatalf("the terminal taken over again hasn't the keyboard:\n%s", p.dump())
	}
	p.typing("ls")
	prog := desk.prog("p1")
	for end := time.Now().Add(longest); !strings.HasSuffix(prog.Sent(), "ls") && time.Now().Before(end); {
		p.frames(1)
	}
	if !strings.HasSuffix(prog.Sent(), "ls") {
		t.Errorf("typed after, the program got %q", prog.Sent())
	}
}

// A terminal whose taking over failed as its connection went under it, as
// when the computer hangs up to ask the PIN again, or kakel there stops, is
// taken over again once the computer is reached, by itself: no dead end of
// Couldn't take over the terminal.
func TestATerminalTakenOverAfterItsConnectionWent(t *testing.T) {
	h := newHub()
	h.away = 200 * time.Millisecond
	desk := h.newComputer(t, "desk", "desk", "~/src/kakel")
	p := h.open(t, browserKey(t), false, "", phoneSize)
	p.allow("", desk)
	p.conns.Retry("desk")
	p.await("desk open", func(st State) bool { d, _ := cardOf(st, "desk"); return len(d.Terms) == 1 })
	p.settle()
	p.tap("~/src/kakel")
	p.await("the terminal working", func(st State) bool { return st.Term != nil && st.Term.Working })
	p.settle()

	// Whether the taking over fails, or ends as it is taken, is a race
	// with the connection's end: run it often enough to meet the failing.
	for range 4 {
		// Out of sight long enough to hang up, and back: the terminal is
		// taken over again, and kakel there stops as it is.
		stall := make(chan struct{})
		desk.set(func(c *computer) { c.stall, c.stalled = stall, 0 })
		p.conns.Sight(false)
		for end := time.Now().Add(time.Second); time.Now().Before(end); {
			p.frames(1)
		}
		p.conns.Sight(true)
		for end := time.Now().Add(longest); ; p.frames(1) {
			var n int
			desk.set(func(c *computer) { n = c.stalled })
			if n > 0 {
				break
			}
			if time.Now().After(end) {
				t.Fatalf("the terminal isn't taken over again:\n%s", p.dump())
			}
		}
		desk.stop()
		desk.set(func(c *computer) { c.stall = nil })
		close(stall)
		h.online("desk", false)
		p.await("the computer gone", func(st State) bool { d, _ := cardOf(st, "desk"); return !d.Open })
		p.settle()
		// Reached again, on a new connection, it is taken over by itself.
		desk.start()
		h.online("desk", true)
		p.conns.Retry("desk")
		p.await("the terminal back", func(st State) bool { return st.Term != nil && st.Term.Working })
		p.settle()
	}
}

// The PIN asked again over a terminal, as after 15 minutes out of sight,
// gives the terminal the keyboard back once it is typed: the person goes
// on typing there.
func TestTheKeyboardAfterThePIN(t *testing.T) {
	h := newHub()
	desk := h.newComputer(t, "desk", "desk", "~/src/kakel")
	p := h.open(t, browserKey(t), false, "", phoneSize)
	p.allow("135790", desk)
	p.conns.Retry("desk")
	p.await("the PIN's screen", func(st State) bool { return st.Screen == ScreenPIN })
	p.settle()
	p.typePIN("135790")
	p.await("desk open", func(st State) bool { d, _ := cardOf(st, "desk"); return len(d.Terms) == 1 })
	p.settle()
	p.tap("~/src/kakel")
	p.await("the terminal working", func(st State) bool { return st.Term != nil && st.Term.Working })
	p.settle()

	// The computer asks the PIN again, on its next connection.
	desk.set(func(c *computer) { clear(c.took) })
	desk.stop()
	h.online("desk", false)
	p.await("the terminal lost", func(st State) bool { return st.Term != nil && !st.Term.Working })
	desk.start()
	h.online("desk", true)
	p.conns.Retry("desk")
	st := p.await("the PIN asked", func(st State) bool {
		d, _ := cardOf(st, "desk")
		return st.Screen == ScreenPIN || d.Link == LinkPIN
	})
	p.settle()
	if st.Screen != ScreenPIN {
		t.Logf("the PIN is asked on the terminal's screen: %+v", st.Term)
		p.tap(typePIN)
		p.await("the PIN's screen", func(st State) bool { return st.Screen == ScreenPIN })
	}
	p.typePIN("135790")
	p.await("the terminal back", func(st State) bool {
		return st.Screen != ScreenPIN && st.Term != nil && st.Term.Working
	})
	p.settle()
	if focusedLine(p) == "" {
		t.Fatalf("the terminal back after the PIN hasn't the keyboard:\n%s", p.dump())
	}
}

// kakel restarted on the computer of the terminal on the screen forgets
// the PIN given: the page says the connection was lost, then asks the PIN
// by itself, while another computer is open, and the terminal comes back
// with the keyboard once it is typed.
func TestThePINAfterARestart(t *testing.T) {
	h := newHub()
	desk := h.newComputer(t, "desk", "desk", "~/src/kakel")
	nas := h.newComputer(t, "nas", "nas", "~")
	p := h.open(t, browserKey(t), false, "", phoneSize)
	p.allow("135790", desk)
	p.allow("", nas)
	p.conns.Retry("desk")
	p.conns.Retry("nas")
	p.await("desk asks", func(st State) bool { d, _ := cardOf(st, "desk"); return d.Link == LinkPIN })
	p.settle()
	if p.state().Screen != ScreenPIN {
		p.tap(typePIN)
	}
	p.await("the PIN's screen", func(st State) bool { return st.Screen == ScreenPIN })
	p.settle()
	p.typePIN("135790")
	p.await("both open", func(st State) bool {
		d, _ := cardOf(st, "desk")
		n, _ := cardOf(st, "nas")
		return len(d.Terms) == 1 && n.Open
	})
	p.settle()
	p.tap("~/src/kakel")
	p.await("the terminal working", func(st State) bool { return st.Term != nil && st.Term.Working })
	p.settle()

	desk.set(func(c *computer) { clear(c.took) })
	desk.stop()
	h.online("desk", false)
	p.await("the terminal lost", func(st State) bool { return st.Term != nil && !st.Term.Working })
	p.settle()
	if st := p.state(); !strings.HasPrefix(st.Term.Says, termLost) {
		t.Errorf("with kakel on desk stopped, the terminal says %q", st.Term.Says)
	}
	desk.start()
	h.online("desk", true)
	p.conns.Retry("desk")
	p.await("the PIN asked by itself", func(st State) bool { return st.Screen == ScreenPIN })
	p.settle()
	p.typePIN("135790")
	p.await("the terminal back", func(st State) bool {
		return st.Screen != ScreenPIN && st.Term != nil && st.Term.Working
	})
	p.settle()
	if focusedLine(p) == "" {
		t.Fatalf("the terminal back after the PIN hasn't the keyboard:\n%s", p.dump())
	}
}

// endless is a session that never ends by itself, as one carried through
// a hub that stopped may not for a long while; closed says it was closed.
type endless struct{ closed bool }

func (e *endless) Read([]byte) (int, error)    { select {} }
func (e *endless) Write(p []byte) (int, error) { return len(p), nil }
func (e *endless) Close() error                { e.closed = true; return nil }
func (e *endless) Resize(int, int) error       { return nil }
func (e *endless) Wait() error                 { select {} }

// A terminal whose computer is no longer open says it is lost at once,
// though its session hasn't ended: its keys would go nowhere. The session
// is let go of, so it is taken over again once the computer is reached,
// and its own end, when it comes, changes nothing.
func TestATerminalWhoseComputerWentIsLost(t *testing.T) {
	for _, kind := range []phoneconn.Kind{phoneconn.Lost, phoneconn.Connecting, phoneconn.AsksPIN} {
		sess := &endless{}
		f := &flow{view: phoneconn.View{Computers: []phoneconn.Computer{{ID: "desk", Name: "desk", State: phoneconn.State{Kind: kind}}}}}
		t0 := &liveTerm{comp: "desk", sess: sess, on: &serve.Window{}}
		f.term = t0
		gen := f.gen
		f.tendTerm()
		switch {
		case !sess.closed:
			t.Errorf("%v: the session of a computer gone is kept", kind)
		case t0.sess != nil || f.st.Term.Working || !strings.HasPrefix(f.st.Term.Says, termLost):
			t.Errorf("%v: the terminal is %+v", kind, f.st.Term)
		case f.gen == gen:
			t.Errorf("%v: the session's own end would still count", kind)
		}
	}
}
