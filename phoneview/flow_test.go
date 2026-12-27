package phoneview

import (
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/marrasen/gunim/geom"
	gi "github.com/marrasen/gunim/input"
)

// phoneSize is a small phone, upright.
var phoneSize = geom.Sz(360, 740)

// eachTheme runs do in a light page and a dark one.
func eachTheme(t *testing.T, do func(t *testing.T, dark bool)) {
	for _, dark := range []bool{false, true} {
		name := "light"
		if dark {
			name = "dark"
		}
		t.Run(name, func(t *testing.T) { do(t, dark) })
	}
}

// cardOf is the card of the computer id, as the page shows it.
func cardOf(st State, id string) (Card, bool) {
	for _, c := range st.Cards {
		if c.ID == id {
			return c, true
		}
	}
	return Card{}, false
}

// A terminal is opened from the list, typed in, and left running as the
// page goes back.
func TestATerminalFromTheList(t *testing.T) {
	eachTheme(t, func(t *testing.T, dark bool) {
		h := newHub()
		desk := h.newComputer(t, "desk", "desk", "~/src/kakel", "htop")
		nas := h.newComputer(t, "nas", "nas", "~")
		p := h.open(t, browserKey(t), dark, "", phoneSize)
		p.allow("", desk, nas)
		p.conns.Retry("desk")
		p.conns.Retry("nas")
		p.await("both open", func(st State) bool {
			d, _ := cardOf(st, "desk")
			n, _ := cardOf(st, "nas")
			return d.Open && n.Open && len(d.Terms) == 2
		})
		p.settle()
		p.shot("list")

		p.tap("~/src/kakel")
		p.moving("opening", 24)
		st := p.await("the terminal working", func(st State) bool { return st.Term != nil && st.Term.Working })
		if st.Term.Title != "~/src/kakel" {
			t.Errorf("the terminal is titled %q", st.Term.Title)
		}
		p.settle()
		p.shot("terminal")
		p.typing("ls")
		p.press(gi.KeyEnter)
		prog := desk.prog("p1")
		for end := time.Now().Add(longest); prog.Sent() != "ls\r" && time.Now().Before(end); {
			p.frames(1)
		}
		if got := prog.Sent(); got != "ls\r" {
			t.Errorf("the program was typed %q, the page:\n%s", got, p.dump())
		}
		if cols, rows := prog.Size(); cols < 20 || cols > 60 || rows < 20 {
			t.Errorf("the terminal is %dx%d on a phone", cols, rows)
		}
		p.settle()
		p.shot("typed")

		p.tap("Back")
		p.moving("back", 24)
		p.await("the list", func(st State) bool { return st.Term == nil && st.Screen == ScreenList })
		p.settle()
		p.mu.Lock()
		terms := slices.Clone(p.terms)
		p.mu.Unlock()
		if !slices.Equal(terms, []bool{true, false}) {
			t.Errorf("the browser's history was told %v", terms)
		}
		// It runs on there.
		select {
		case <-prog.Done():
			t.Error("the program ended as the page went back")
		default:
		}
	})
}

// The browser's own Back goes back to the list, and takes no step of
// history more.
func TestTheBrowsersBack(t *testing.T) {
	h := newHub()
	desk := h.newComputer(t, "desk", "desk", "~")
	p := h.open(t, browserKey(t), false, "", phoneSize)
	p.allow("", desk)
	p.conns.Retry("desk")
	p.await("open", func(st State) bool { d, _ := cardOf(st, "desk"); return len(d.Terms) == 1 })
	p.settle()
	p.tap("~")
	p.await("the terminal", func(st State) bool { return st.Term != nil && st.Term.Working })
	p.back <- struct{}{}
	p.await("the list", func(st State) bool { return st.Term == nil })
	p.mu.Lock()
	defer p.mu.Unlock()
	if !slices.Equal(p.terms, []bool{true}) {
		t.Errorf("the browser's history was told %v", p.terms)
	}
}

// New terminal opens one in the phone's own window there, and shows it.
func TestANewTerminal(t *testing.T) {
	eachTheme(t, func(t *testing.T, dark bool) {
		h := newHub()
		desk := h.newComputer(t, "desk", "desk", "~")
		p := h.open(t, browserKey(t), dark, "", phoneSize)
		p.allow("", desk)
		p.conns.Retry("desk")
		p.await("open", func(st State) bool { d, _ := cardOf(st, "desk"); return len(d.Terms) == 1 })
		p.settle()
		p.tap(newTermRow)
		p.moving("new", 24)
		p.await("the new terminal", func(st State) bool { return st.Term != nil && st.Term.Working })
		p.settle()
		p.shot("new-terminal")
		snap := desk.snapshot()
		if len(snap.Open) != 2 || snap.Open[1].Phone != "phone-pixel" {
			t.Errorf("the computer has %+v", snap.Open)
		}
		p.tap("Back")
		st := p.await("the list with both", func(st State) bool {
			d, _ := cardOf(st, "desk")
			return st.Term == nil && len(d.Terms) == 2
		})
		_ = st
	})
}

// The page names what it has, and never what was secret.
func TestNothingSecretIsLogged(t *testing.T) {
	h := newHub()
	desk := h.newComputer(t, "desk", "desk", "~")
	desk.set(func(c *computer) { c.secret, c.choose = "c2VjcmV0LXNlY3JldA", true })
	p := h.open(t, browserKey(t), false, "c2VjcmV0LXNlY3JldA", phoneSize)
	p.await("choose a PIN", func(st State) bool { return st.Screen == ScreenPIN && st.PIN.Mode == PINChoose })
	p.typePIN("135790")
	p.await("again", func(st State) bool { return st.PIN.Mode == PINAgain })
	p.typePIN("135790")
	p.await("the list", func(st State) bool { d, _ := cardOf(st, "desk"); return d.Open })
	p.logged("c2VjcmV0LXNlY3JldA", "135790")
	p.mu.Lock()
	defer p.mu.Unlock()
	for _, l := range p.logs {
		if strings.Contains(l, "1357") {
			t.Errorf("logged %q", l)
		}
	}
}

// A program that copies text (OSC 52) puts it on the phone's clipboard,
// and a browser that won't let it is said so once, in the terminal's line.
func TestAProgramCopies(t *testing.T) {
	h := newHub()
	desk := h.newComputer(t, "desk", "desk", "~")
	p := h.open(t, browserKey(t), false, "", phoneSize)
	p.allow("", desk)
	p.conns.Retry("desk")
	p.await("open", func(st State) bool { d, _ := cardOf(st, "desk"); return len(d.Terms) == 1 })
	p.settle()
	p.tap("~")
	p.await("the terminal", func(st State) bool { return st.Term != nil && st.Term.Working })
	p.settle()
	prog := desk.prog("p1")
	off := p.win.Offscreen()

	prog.Print("\x1b]52;c;aGVsbG8=\x07") // hello
	for end := time.Now().Add(longest); time.Now().Before(end); p.frames(1) {
		if s, _ := off.Clipboard(); s == "hello" {
			break
		}
	}
	if s, _ := off.Clipboard(); s != "hello" {
		t.Fatalf("the clipboard holds %q", s)
	}
	if st := p.state(); st.Term.Note != "" {
		t.Errorf("a copy that worked is noted %q", st.Term.Note)
	}

	off.SetClipboardError(errors.New("not allowed"))
	prog.Print("\x1b]52;c;dGhlcmU=\x07") // there
	st := p.await("the note", func(st State) bool { return st.Term != nil && st.Term.Note != "" })
	if st.Term.Note != notCopiedSays || !st.Term.Working {
		t.Errorf("a copy refused shows %+v", *st.Term)
	}
	p.settle()
	p.shot("not-copied")
	p.await("the note gone", func(st State) bool { return st.Term != nil && st.Term.Note == "" })
	prog.Print("\x1b]52;c;YWdhaW4=\x07") // again
	p.frames(60)
	if st := p.state(); st.Term.Note != "" {
		t.Errorf("a second copy refused is said again: %q", st.Term.Note)
	}
}
