//go:build !js

package relay

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/marrasen/kakel/internal/clientbuild"
	"github.com/marrasen/kakel/internal/webtest"
)

// kakel's page on a phone, worked as a person works it, in Chrome at a
// phone's size with touch, through a real hub to two computers: pairing
// with a PIN chosen twice, a terminal opened, typed in and left by the
// browser's own Back, a new terminal, a computer going away and coming
// back, wrong PINs to a wait and the lock, a browser that keeps nothing,
// and the page in dark. With KAKEL_SHOTS set it keeps a picture of each
// screen, and frames of each change.
func TestKakelsPageWorkedInChrome(t *testing.T) {
	if _, err := webtest.FindChrome(); err != nil {
		t.Skipf("the page is not tried in a browser here: %v", err)
	}
	files, err := clientbuild.Build(clientbuild.Demo)
	if err != nil {
		t.Fatal(err)
	}
	packed, err := clientbuild.Packed(files)
	if err != nil {
		t.Fatal(err)
	}
	n := newKakelNet(t)
	n.zipped = n.signedBundle(t, packed)
	// The desktop shows the pairing code, and asks for a PIN to be chosen.
	desk := newPageComputer(t, "desktop")
	desk.mu.Lock()
	desk.echo = true
	desk.addLocked("~/src/kakel", "")
	desk.mu.Unlock()
	const secret, again, forgot = "c2VjcmV0LXNlY3JldC0xMg", "YW5vdGhlci1zZWNyZXQtMQ", "Zm9yZ290LXRoZS1waW4tMQ"
	desk.gate.mu.Lock()
	desk.gate.secret, desk.gate.choose, desk.gate.counted, desk.gate.left = secret, true, true, 10
	desk.gate.mu.Unlock()
	n.desk.mu.Lock()
	n.desk.answer = desk.answer
	n.desk.mu.Unlock()
	server := newPageComputer(t, "server")
	server.mu.Lock()
	server.echo = true
	server.addLocked("~", "")
	server.mu.Unlock()
	serverKakel := n.kakelSaying(n.server, true, "", "&page=1")
	serverKakel.mu.Lock()
	serverKakel.answer = server.answer
	serverKakel.mu.Unlock()
	ids := map[string]string{"desktop": n.desktop.dev.ID, "server": n.server.dev.ID}

	b, _ := browser(t, n.ph)
	p := phoneAt(t, b, pageURL("/#"+secret), false, "")

	// Pairing: a PIN chosen, then the same again.
	p.Await("the PIN to choose", `window.kakelPhone && kakelPhone.view().screen === "pin" && kakelPhone.view().pinMode === 1`, longPage)
	workShot(t, p, "pin-choose")
	tapDigits(t, p, "135790")
	p.Await("the same PIN again", `kakelPhone.view().pinMode === 2`, longPage)
	workShot(t, p, "pin-again")
	tapDigits(t, p, "135791")
	p.Await("the two said to differ", `kakelPhone.view().pinMode === 1 && kakelPhone.view().pinSays !== ""`, longPage)
	workShot(t, p, "pin-differ")
	shaken()
	tapDigits(t, p, "135790")
	p.Await("the same PIN again", `kakelPhone.view().pinMode === 2`, longPage)
	tapDigits(t, p, "135790")
	p.Await("the desktop open", phoneIs(ids["desktop"], "open", "desktop"), longPage)
	// The server hears of the browser by the roster, with the PIN chosen.
	var key string
	p.Eval("kakelPhone.key()", &key)
	server.allow(key)
	server.gate.mu.Lock()
	server.gate.pin = "135790"
	server.gate.mu.Unlock()
	p.Await("the server open", phoneIs(ids["server"], "open", "server"), longPage)
	p.Await("the list", `kakelPhone.view().screen === "list"`, longPage)
	pageFrames(t, p, "work-list", 6)
	workShot(t, p, "list")

	// A terminal, typed in, and left by the browser's own Back.
	tapNamed(t, p, "~/src/kakel")
	pageFrames(t, p, "work-opening", 6)
	p.Await("the terminal working", `kakelPhone.view().term.working === true`, longPage)
	termKeys(t, p)
	p.Type("ls")
	p.Press(webtest.Key{Name: "Enter", Code: "Enter", Number: 13, Text: "\r"})
	typed := desk.prog("p1")
	for end := time.Now().Add(10 * time.Second); typed.Sent() != "ls\r" && time.Now().Before(end); {
		time.Sleep(50 * time.Millisecond)
	}
	if got := typed.Sent(); got != "ls\r" {
		t.Errorf("the desktop's terminal was typed %q", got)
	}
	time.Sleep(300 * time.Millisecond)
	workShot(t, p, "terminal")
	p.Eval("history.back(), true", nil)
	pageFrames(t, p, "work-back", 6)
	p.Await("the list again", `kakelPhone.view().screen === "list" && kakelPhone.view().term.title === undefined`, longPage)
	select {
	case <-typed.Done():
		t.Error("the terminal ended as the page went back")
	default:
	}

	// A new terminal, in the phone's own window there.
	tapNamed(t, p, "New terminal")
	p.Await("the new terminal working", `kakelPhone.view().term.working === true`, longPage)
	time.Sleep(300 * time.Millisecond)
	workShot(t, p, "new-terminal")
	if snap := desk.snapshot(); len(snap.Open) != 2 || snap.Open[1].Phone != "pixel-id" {
		t.Errorf("the desktop has %+v", snap.Open)
	}
	tapNamed(t, p, "Back")
	p.Await("the list with both", `kakelPhone.view().screen === "list" && kakelPhone.view().term.title === undefined`, longPage)

	// The server goes away, and comes back.
	server.stop()
	serverKakel.stop()
	p.Await("the server gone", phoneIs(ids["server"], "offline", "server")+" || "+phoneIs(ids["server"], "lost", "server"), longPage)
	pageFrames(t, p, "work-away", 6)
	workShot(t, p, "away")
	server.start()
	serverKakel = n.kakelSaying(n.server, true, "", "&page=1")
	serverKakel.mu.Lock()
	serverKakel.answer = server.answer
	serverKakel.mu.Unlock()
	sight(p, false)
	sight(p, true)
	p.Await("the server back", phoneIs(ids["server"], "open", "server"), longPage)
	pageFrames(t, p, "work-back-again", 6)

	// The desktop starts again with another PIN: the one the page holds is
	// wrong, and the person's are too: from five tries left each brings a
	// wait of a moment, and the last the lock.
	desk.gate.mu.Lock()
	desk.gate.took, desk.gate.pin = map[string]bool{}, "246800"
	desk.gate.mu.Unlock()
	desk.stop()
	desk.start()
	p.Await("the desktop asking", phoneIs(ids["desktop"], "asks for the PIN", "desktop"), longPage)
	workShot(t, p, "asks")
	tapNamed(t, p, "Type the PIN")
	p.Await("the PIN's screen", `kakelPhone.view().screen === "pin"`, longPage)
	pageFrames(t, p, "work-pin", 6)
	workShot(t, p, "wrong")
	// Whatever the page's own PIN brought is over: six tries left.
	p.Await("no wait", `kakelPhone.view().computers.every(c => c.kind !== "waits after wrong PINs")`, longPage)
	desk.gate.mu.Lock()
	desk.gate.left = 6
	desk.gate.mu.Unlock()
	tapDigits(t, p, "000000")
	p.Await("a wait", `kakelPhone.view().pinSays === "5 tries left before the phone is locked."`, longPage)
	pageFrames(t, p, "work-wait", 6)
	p.Await("the wait over", `kakelPhone.view().pinSays === "Wrong PIN. 5 tries left before the phone is locked."`, longPage)
	shaken()
	desk.gate.mu.Lock()
	desk.gate.left = 1
	desk.gate.mu.Unlock()
	tapDigits(t, p, "000000")
	p.Await("the lock", `kakelPhone.view().pinSays.startsWith("Too many wrong PINs. Unlock")`, longPage)
	workShot(t, p, "locked")

	// Forgot the PIN? says where the codes are. The second code, scanned
	// and opened in the same tab, has a new PIN chosen, twice.
	tapNamed(t, p, "Forgot the PIN?")
	workShot(t, p, "forgot")
	desk.gate.mu.Lock()
	desk.gate.secret, desk.gate.choose = forgot, true
	desk.gate.mu.Unlock()
	p.Eval(`location.hash = "#`+forgot+`"`, nil)
	p.Await("a new PIN to choose", `kakelPhone.view().screen === "pin" && kakelPhone.view().pinMode === 1`, longPage)
	pageFrames(t, p, "work-forgot-choose", 6)
	tapDigits(t, p, "975310")
	p.Await("the new PIN again", `kakelPhone.view().pinMode === 2`, longPage)
	tapDigits(t, p, "975310")
	p.Await("the desktop open with the new PIN", phoneIs(ids["desktop"], "open", "desktop"), longPage)
	workShot(t, p, "forgot-paired")
	desk.gate.mu.Lock()
	newPIN := desk.gate.pin
	desk.gate.mu.Unlock()
	if newPIN != "975310" {
		t.Errorf("the desktop has the PIN %q, not the one chosen", newPIN)
	}

	// A browser that keeps nothing pairs with a code of its own, and says
	// so.
	desk.gate.mu.Lock()
	desk.gate.secret, desk.gate.choose, desk.gate.left = again, false, 10
	desk.gate.mu.Unlock()
	q := phoneAt(t, b, pageURL("/#"+again), false, refuseStorage)
	q.Await("the desktop open, keeping nothing", phoneIs(ids["desktop"], "open", "desktop")+" && !kakelPhone.view().kept", longPage)
	workShot(t, q, "keeps-nothing")

	// The page in dark: the list, and a terminal.
	r := phoneAt(t, b, pageURL("/"), true, "")
	r.Await("the server open", phoneIs(ids["server"], "open", "server"), longPage)
	time.Sleep(500 * time.Millisecond)
	workShot(t, r, "dark-list")
	tapNamed(t, r, "~")
	r.Await("the terminal working", `kakelPhone.view().term.working === true`, longPage)
	// Taken over again, it shows the screen as it stands, not an empty one.
	r.Await("the terminal's text", `(kakelGuest.screen(kakelPhone.view().term.key) || "").includes("this is ~ on ")`, longPage)
	workShot(t, r, "dark-terminal")

	for _, page := range []*webtest.Page{p, q, r} {
		scriptErrors(t, page)
	}
}

// phoneAt opens url in a page the size of a small phone, with touch, light
// or dark, with first run before the page's own scripts.
func phoneAt(t *testing.T, b *webtest.Browser, url string, dark bool, first string) *webtest.Page {
	t.Helper()
	p := b.Open(t, "about:blank", 360, 740, 2, pointersSeen+first)
	p.Call("Emulation.setTouchEmulationEnabled", map[string]any{"enabled": true, "maxTouchPoints": 5}, nil)
	scheme := "light"
	if dark {
		scheme = "dark"
	}
	p.Call("Emulation.setEmulatedMedia", map[string]any{"features": []map[string]string{
		{"name": "prefers-color-scheme", "value": scheme},
	}}, nil)
	p.Call("Page.navigate", map[string]any{"url": url}, nil)
	return p
}

// pointersSeen keeps the last of the pointer events the browser gave the
// page, for a tap lost to say what the browser did with it: each with its
// own time and the time the page heard it, and a buzz, which a long press
// gives.
const pointersSeen = `window.kakelPointers = [];
const kakelSaw = s => { kakelPointers.push(s); if (kakelPointers.length > 16) kakelPointers.shift(); };
for (const type of ["pointerdown", "pointerup", "pointercancel"]) {
	addEventListener(type, e => kakelSaw(type + " " + e.pointerType + " " + Math.round(e.clientX) + "," + Math.round(e.clientY) +
		" on " + (e.target.tagName || "?") + " at " + Math.round(e.timeStamp) + ", heard at " + Math.round(performance.now())), true);
}
Object.defineProperty(navigator, "vibrate", {configurable: true, value: ms => { kakelSaw("buzz " + ms + " at " + Math.round(performance.now())); return true; }});
`

// tapNamed taps with a finger what a screen reader calls name, once it
// stands still.
func tapNamed(t *testing.T, p *webtest.Page, name string) {
	t.Helper()
	var at, was []float64
	for end := time.Now().Add(longPage); time.Now().Before(end); time.Sleep(50 * time.Millisecond) {
		at = nil
		read := fmt.Sprintf(`new Promise(r => requestAnimationFrame(() => requestAnimationFrame(r))).then(() => kakelGuest.at(%q))`, name)
		if err := p.TryEval(read, &at); err != nil || len(at) != 2 {
			continue
		}
		if len(was) == 2 && at[0] == was[0] && at[1] == was[1] {
			p.Tap(at[0], at[1], 80*time.Millisecond)
			return
		}
		was = at
	}
	var view any
	_ = p.TryEval(`kakelPhone.view()`, &view)
	workShot(t, p, "missing")
	t.Fatalf("nothing called %q on the page, which shows %v", name, view)
}

// termKeys waits for the terminal to have the keyboard, as a person sees
// its cursor before typing.
func termKeys(t *testing.T, p *webtest.Page) {
	t.Helper()
	// The terminal is a group most of the page tall.
	var got []any
	for end := time.Now().Add(longPage); time.Now().Before(end); time.Sleep(50 * time.Millisecond) {
		got = nil
		if err := p.TryEval(`kakelGuest.focused()`, &got); err == nil && len(got) == 2 {
			if h, _ := got[1].(float64); got[0] == "group" && h > 400 {
				return
			}
		}
	}
	t.Fatalf("the terminal never had the keyboard: %v has it", got)
}

// shaken waits out the dots' shake, as a person sees it before typing
// again. kakelPhone.view() is ahead of what is drawn, and the shake wipes
// what was typed before it was drawn: a digit tapped as soon as the page
// said the PIN was wrong could be lost, on a slow machine.
func shaken() { time.Sleep(time.Second) }

// tapDigits taps a PIN on the PIN's keys.
func tapDigits(t *testing.T, p *webtest.Page, pin string) {
	t.Helper()
	for i, d := range pin {
		tapNamed(t, p, string(d))
		// Each tap lands: a dot more, or none once the last hands the PIN
		// over. A tap lost fails here, saying so.
		want := fmt.Sprintf("%d/%d", (i+1)%len(pin), len(pin))
		var got string
		for end := time.Now().Add(10 * time.Second); got != want && time.Now().Before(end); time.Sleep(20 * time.Millisecond) {
			got = ""
			_ = p.TryEval(`kakelGuest.value("PIN")`, &got)
		}
		if got != want {
			var view, seen any
			_ = p.TryEval(`kakelPhone.view()`, &view)
			_ = p.TryEval(`kakelPointers`, &seen)
			workShot(t, p, "tap-lost")
			t.Fatalf("tapping %q, digit %d of %q, the pad holds %q, not %q; the page shows %v; the browser gave it %v", d, i+1, pin, got, want, view, seen)
		}
	}
}

// workShot keeps a picture of the page in the folder KAKEL_SHOTS names.
func workShot(t *testing.T, p *webtest.Page, name string) {
	t.Helper()
	if dir := os.Getenv("KAKEL_SHOTS"); dir != "" {
		// A still is of the page at rest, once what changed has moved.
		time.Sleep(1500 * time.Millisecond)
		if err := os.WriteFile(filepath.Join(dir, "work-"+name+".png"), p.PNG(), 0o600); err != nil {
			t.Fatal(err)
		}
	}
}
