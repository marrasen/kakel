package phoneview

import (
	"strings"
	"testing"
	"time"
)

// Wrong PINs, each said in the plan's words: the first ones say to try
// again; from five tries left before the lock each says how many, and brings
// a wait of a moment, which the pad counts down while its keys rest. A PIN
// typed in it isn't taken. As it ends the keys come back by themselves, with
// nothing to press and nothing seen reconnecting, and the PIN's screen
// stays up all along, though another computer is open. The tenth locks.
func TestWrongPINsToAWaitAndTheLock(t *testing.T) {
	eachTheme(t, func(t *testing.T, dark bool) {
		h := newHub()
		desk := h.newComputer(t, "desk", "desk", "~/src/kakel")
		nas := h.newComputer(t, "nas", "nas", "~")
		// nas in first, with desk off the hub: the list is up as desk asks.
		// Asked first, the PIN's screen would come up, and stay.
		h.online("desk", false)
		p := h.open(t, browserKey(t), dark, "", phoneSize)
		p.allow("135790", desk)
		p.allow("", nas)
		// Three wrong PINs typed at desk already.
		desk.set(func(c *computer) { c.left = 7 })
		p.conns.Retry("nas")
		p.await("nas open", func(st State) bool { n, _ := cardOf(st, "nas"); return n.Open })
		h.online("desk", true)
		p.conns.Retry("desk")
		p.await("desk asking, nas open", func(st State) bool {
			d, _ := cardOf(st, "desk")
			n, _ := cardOf(st, "nas")
			return n.Open && d.Link == LinkPIN && st.Screen == ScreenList
		})
		p.settle()
		p.shot("asks")

		p.tap("Type the PIN")
		p.moving("pin", 24)
		p.await("the PIN's screen", func(st State) bool { return st.Screen == ScreenPIN })
		p.typePIN("000000")
		p.await("a wrong PIN", func(st State) bool { return st.PIN.Says == "Wrong PIN. Try again." })
		p.settle()
		p.shot("wrong")

		p.typePIN("000000")
		st := p.await("a wait", func(st State) bool { return !st.PIN.Until.IsZero() })
		if want := "5 tries left before the phone is locked."; st.PIN.Says != want {
			t.Errorf("in the wait, the page says %q, not %q", st.PIN.Says, want)
		}
		if left := time.Until(st.PIN.Until); left <= 0 || left > 3*time.Second {
			t.Errorf("the wait has %v left", left)
		}
		p.moving("wait", 24)
		p.shot("waiting")
		// Typed in the wait: the keys rest, and nothing goes.
		p.typePIN("000000")
		var left int
		desk.set(func(c *computer) { left = c.left })
		if left != 5 {
			t.Errorf("typed in the wait, desk counted a PIN: %d left", left)
		}
		p.await("the wait over", func(st State) bool {
			if st.Screen != ScreenPIN {
				p.t.Fatalf("the page left the PIN's screen in the wait: %+v", st)
			}
			if d, _ := cardOf(st, "desk"); d.Says == "Connecting…" {
				p.t.Fatalf("desk is seen reconnecting as the wait ends: %+v", st)
			}
			return st.PIN.Until.IsZero()
		})
		st = p.await("the keys back", func(st State) bool { return st.PIN.Says == "Wrong PIN. 5 tries left before the phone is locked." })
		p.settle()
		p.shot("waited")

		// On to the last try, and the lock.
		desk.set(func(c *computer) { c.left, c.waitFor = 2, time.Second })
		p.typePIN("000000")
		p.await("the last try", func(st State) bool { return st.PIN.Says == "1 try left before the phone is locked." })
		p.await("the wait over", func(st State) bool { return st.PIN.Until.IsZero() })
		p.typePIN("000000")
		st = p.await("the lock", func(st State) bool { return strings.HasPrefix(st.PIN.Says, "Too many wrong PINs. Unlock it") })
		if !st.PIN.Locked || st.Screen != ScreenPIN {
			t.Errorf("locked, the page shows %+v", st)
		}
		p.moving("locking", 24)
		p.shot("locked")
		p.logged("135790", "000000")
	})
}

// A code another browser used is told so, with what to do, and the
// secret is dropped from the address.
func TestAUsedCode(t *testing.T) {
	const secret = "c2VjcmV0LXNlY3JldC0xMg"
	eachTheme(t, func(t *testing.T, dark bool) {
		h := newHub()
		desk := h.newComputer(t, "desk", "desk", "~/src/kakel")
		desk.set(func(c *computer) { c.secret = secret })
		first := h.open(t, browserKey(t), dark, secret, phoneSize)
		first.conns.Retry("desk")
		first.await("the first browser paired", func(st State) bool {
			d, _ := cardOf(st, "desk")
			return d.Open
		})

		p := h.open(t, browserKey(t), dark, secret, phoneSize)
		p.conns.Retry("desk")
		p.moving("telling", 24)
		st := p.await("the code told used", func(st State) bool { return st.Screen == ScreenUnpaired && st.Unpaired == usedTitle })
		if !strings.Contains(st.UnpairedSays, "scan the second code") {
			t.Errorf("a used code is told %q", st.UnpairedSays)
		}
		p.settle()
		p.shot("used")
		p.mu.Lock()
		dropped := p.dropped
		p.mu.Unlock()
		if !dropped {
			t.Error("the used secret stayed in the address")
		}
		p.logged(secret)
		first.logged(secret)
	})
}

// A computer that goes away is said to, in the plan's words, and comes
// back by itself.
func TestAComputerGoesAwayAndBack(t *testing.T) {
	eachTheme(t, func(t *testing.T, dark bool) {
		h := newHub()
		desk := h.newComputer(t, "desk", "desk", "~/src/kakel")
		p := h.open(t, browserKey(t), dark, "", phoneSize)
		p.allow("", desk)
		p.conns.Retry("desk")
		p.await("desk open", func(st State) bool {
			d, _ := cardOf(st, "desk")
			return d.Open
		})
		p.settle()

		desk.stop()
		h.online("desk", false)
		p.moving("going", 24)
		st := p.await("desk away", func(st State) bool {
			d, _ := cardOf(st, "desk")
			return !d.Open && d.Dot == DotOff && d.Says != ""
		})
		if d, _ := cardOf(st, "desk"); !strings.HasPrefix(d.Says, "Not reached since") {
			t.Errorf("away, desk says %q", d.Says)
		}
		p.settle()
		p.shot("away")

		desk.start()
		h.online("desk", true)
		p.moving("coming", 24)
		p.await("desk back", func(st State) bool {
			d, _ := cardOf(st, "desk")
			return d.Open && len(d.Terms) == 1
		})
		p.settle()
		p.shot("back")
	})
}

// The code scanned again while the page is open, as after Forgot the PIN?,
// has a browser paired already choose a new PIN, twice, where it was in.
func TestANewCodeWhileThePageIsOpen(t *testing.T) {
	const secret = "YW5vdGhlci1zZWNyZXQtMQ"
	eachTheme(t, func(t *testing.T, dark bool) {
		h := newHub()
		desk := h.newComputer(t, "desk", "desk", "~/src/kakel")
		p := h.open(t, browserKey(t), dark, "", phoneSize)
		p.allow("135790", desk)
		desk.set(func(c *computer) { c.took[string(p.key.PublicKey().Marshal())] = true })
		p.conns.Retry("desk")
		p.await("desk open", func(st State) bool {
			d, _ := cardOf(st, "desk")
			return d.Open
		})
		p.settle()
		p.tap("~/src/kakel")
		p.await("the terminal", func(st State) bool { return st.Term != nil && st.Term.Working })
		p.settle()

		desk.set(func(c *computer) { c.secret, c.choose = secret, true })
		p.secrets <- secret
		p.moving("asked", 24)
		p.await("a PIN to choose", func(st State) bool {
			return st.Screen == ScreenPIN && st.PIN.Mode == PINChoose && st.Term == nil
		})
		p.settle()
		p.shot("choose")
		p.typePIN("246800")
		p.await("the PIN again", func(st State) bool { return st.PIN.Mode == PINAgain })
		p.typePIN("246800")
		p.moving("paired", 24)
		p.await("desk open again", func(st State) bool {
			d, _ := cardOf(st, "desk")
			return d.Open && st.Screen == ScreenList
		})
		var pin string
		desk.set(func(c *computer) { pin = c.pin })
		if pin != "246800" {
			t.Errorf("desk has the PIN %q", pin)
		}
		p.logged(secret, "246800", "135790")
	})
}

// A right code the computer couldn't save is said so, by the computer's
// name, and Retry pairs again.
func TestAPairingNotSaved(t *testing.T) {
	const secret = "c2VjcmV0LXNlY3JldC0xMg"
	eachTheme(t, func(t *testing.T, dark bool) {
		h := newHub()
		desk := h.newComputer(t, "desk", "desk", "~/src/kakel")
		desk.set(func(c *computer) { c.secret, c.fail = secret, true })
		p := h.open(t, browserKey(t), dark, secret, phoneSize)
		st := p.await("the pairing not saved", func(st State) bool {
			d, _ := cardOf(st, "desk")
			return d.Link == LinkRetry && strings.Contains(d.Says, "couldn't save the pairing")
		})
		if st.Screen != ScreenList {
			t.Errorf("not saved, the page shows screen %v", st.Screen)
		}
		p.settle()
		p.shot("not-saved")
		p.tap("Retry")
		p.moving("retried", 24)
		p.await("desk paired", func(st State) bool {
			d, _ := cardOf(st, "desk")
			return d.Open
		})
		p.logged(secret)
	})
}

// A wrong PIN brings a wait on one computer while another still takes the
// PIN: each counts the wrong PINs tried at it, and a PIN is tried at one
// first. The screen says only what became of the PIN typed, naming no
// computer for a moment's wait, and the keys don't rest, as the next PIN
// goes to the other: it counts it.
func TestAWaitOnOneComputerAndTheOtherAsks(t *testing.T) {
	eachTheme(t, func(t *testing.T, dark bool) {
		h := newHub()
		desk := h.newComputer(t, "desk", "desk", "~/src/kakel")
		nas := h.newComputer(t, "nas", "nas", "~")
		p := h.open(t, browserKey(t), dark, "", phoneSize)
		p.allow("135790", desk, nas)
		// Four wrong PINs typed at desk already, and a long wait for the
		// test to see it.
		desk.set(func(c *computer) { c.left, c.waitFor = 6, time.Minute })
		p.conns.Retry("desk")
		p.conns.Retry("nas")
		st := p.await("the PIN's screen", func(st State) bool {
			d, _ := cardOf(st, "desk")
			n, _ := cardOf(st, "nas")
			return st.Screen == ScreenPIN && d.Link == LinkPIN && n.Link == LinkPIN
		})
		d, _ := cardOf(st, "desk")
		n, _ := cardOf(st, "nas")
		p.settle()
		p.typePIN("000000")
		st = p.await("desk waits, nas asks", func(st State) bool {
			c, _ := cardOf(st, "desk")
			return st.PIN.Says == "Wrong PIN. Try again." && strings.HasPrefix(c.Says, "Wrong PIN. Try again in")
		})
		if strings.Contains(st.PIN.Says, d.Name) || strings.Contains(st.PIN.Says, n.Name) {
			t.Errorf("for a moment's wait, the page names a computer: %q", st.PIN.Says)
		}
		if !st.PIN.Until.IsZero() {
			t.Errorf("the keys wait until %v, though nas takes the PIN now", st.PIN.Until)
		}
		p.settle()
		p.shot("one-waits")

		p.typePIN("000000")
		p.await("nas's own wrong PIN", func(st State) bool {
			var left int
			nas.set(func(c *computer) { left = c.left })
			return left == 9 && st.PIN.Says == "Wrong PIN. Try again."
		})
		var left int
		desk.set(func(c *computer) { left = c.left })
		if left != 5 {
			t.Errorf("desk counted %d wrong PINs, not the 1 typed before it waited", 6-left)
		}
	})
}

// The PIN's screen, up as the one computer reached asks for the PIN, stays
// up as another comes in: it doesn't go from under a PIN being typed. Back
// goes to the list.
func TestThePINsScreenStaysAsAnotherComesIn(t *testing.T) {
	eachTheme(t, func(t *testing.T, dark bool) {
		h := newHub()
		desk := h.newComputer(t, "desk", "desk", "~/src/kakel")
		nas := h.newComputer(t, "nas", "nas", "~")
		h.online("nas", false)
		p := h.open(t, browserKey(t), dark, "", phoneSize)
		p.allow("135790", desk)
		p.allow("", nas)
		p.conns.Retry("desk")
		p.await("the PIN's screen", func(st State) bool { return st.Screen == ScreenPIN })
		p.settle()
		h.online("nas", true)
		p.conns.Retry("nas")
		p.await("nas open", func(st State) bool {
			if st.Screen != ScreenPIN {
				p.t.Fatalf("the PIN's screen went as nas came in: %+v", st)
			}
			n, _ := cardOf(st, "nas")
			return n.Open
		})
		p.settle()
		if st := p.state(); st.Screen != ScreenPIN || !st.PIN.Back {
			t.Fatalf("with nas in, the PIN's screen is %v, Back %v", st.Screen, st.PIN.Back)
		}
		p.shot("stays")
		p.tap("Back")
		p.moving("back", 24)
		p.await("the list", func(st State) bool { return st.Screen == ScreenList })
		p.settle()
		p.shot("list")
	})
}
