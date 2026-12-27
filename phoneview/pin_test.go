package phoneview

import (
	"strings"
	"testing"
	"time"
)

// Wrong PINs bring a wait, then the lock, each said in the plan's words,
// and the PIN's screen stays up through the wait as the computer
// reconnects, though another computer is open.
func TestWrongPINsToAWaitAndTheLock(t *testing.T) {
	eachTheme(t, func(t *testing.T, dark bool) {
		h := newHub()
		desk := h.newComputer(t, "desk", "desk", "~/src/kakel")
		nas := h.newComputer(t, "nas", "nas", "~")
		p := h.open(t, browserKey(t), dark, "", phoneSize)
		p.allow("135790", desk)
		p.allow("", nas)
		p.conns.Retry("desk")
		p.conns.Retry("nas")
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
		p.await("a wrong PIN", func(st State) bool { return strings.HasPrefix(st.PIN.Says, "Wrong PIN. 4 tries left") })
		p.settle()
		p.shot("wrong")

		p.typePIN("000000")
		st := p.await("a wait", func(st State) bool { return strings.HasPrefix(st.PIN.Says, "Too many wrong PINs. Wait") })
		if st.PIN.Until.IsZero() {
			t.Error("the wait has no end to count down to")
		}
		p.moving("wait", 24)
		p.shot("waiting")
		// The desk is slow to answer as the wait ends: the PIN typed as it
		// connects again goes to it all the same.
		desk.set(func(c *computer) { c.slow = time.Second })
		p.await("the wait over, desk connecting", func(st State) bool {
			if st.Screen != ScreenPIN {
				p.t.Fatalf("the page left the PIN's screen in the wait: %+v", st)
			}
			d, _ := cardOf(st, "desk")
			return st.PIN.Says == "" && st.PIN.Until.IsZero() && d.Says == "Connecting…"
		})
		p.settle()
		p.shot("waited")

		p.typePIN("000000")
		desk.set(func(c *computer) { c.slow = 0 })
		p.await("a wrong PIN", func(st State) bool { return strings.HasPrefix(st.PIN.Says, "Wrong PIN. 2 tries left") })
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
