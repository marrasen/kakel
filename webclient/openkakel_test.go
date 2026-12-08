//go:build !js

package main_test

import (
	"fmt"
	"testing"

	"github.com/marrasen/kakel/guestconn"
	"github.com/marrasen/kakel/internal/webtest"
	"github.com/marrasen/kakel/relay"
)

// The browsers the page is told it runs in: what navigator.userAgent and
// navigator.platform say.
var (
	onLinux = [2]string{"Mozilla/5.0 (X11; Linux x86_64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36", "Linux x86_64"}
	onMac   = [2]string{"Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36", "MacIntel"}
)

// kakelPage runs in the guest's page before its own code: the browser
// says it runs where on says, with a finger where touch says. A frame
// given a kakel link is not given it: the link is kept in window.handed,
// so nothing on this machine is started for it, and window.afterHand,
// where it is set, is called just after, once. window.hide() has the
// page go out of sight for a moment, as kakel's window coming over it
// does.
func kakelPage(on [2]string, touch bool) string {
	return watchedGuest + fmt.Sprintf(`
Object.defineProperty(Navigator.prototype, "userAgent", {get: () => %q});
Object.defineProperty(Navigator.prototype, "platform", {get: () => %q});
if (%t) { const was = window.matchMedia; window.matchMedia = q => q === "(pointer: coarse)" ? {matches: true, media: q, addEventListener() {}, removeEventListener() {}} : was.call(window, q); }
window.handed = [];
{
	const src = Object.getOwnPropertyDescriptor(HTMLIFrameElement.prototype, "src");
	Object.defineProperty(HTMLIFrameElement.prototype, "src", {
		get() { return src.get.call(this) },
		set(v) { if (String(v).startsWith("kakel:")) { handed.push(String(v)); const f = window.afterHand; window.afterHand = null; if (f) setTimeout(f, 0); return } src.set.call(this, v) },
	});
}
window.hidden = false;
Object.defineProperty(Document.prototype, "visibilityState", {get: () => hidden ? "hidden" : "visible"});
window.hide = () => { hidden = true; document.dispatchEvent(new Event("visibilitychange")); setTimeout(() => { hidden = false; document.dispatchEvent(new Event("visibilitychange")) }, 300) };`, on[0], on[1], touch)
}

// opensKakel has the page hand its link to kakel, checks it handed the
// link whole, and waits until the page has heard it handed. then, where
// it is not "", is run in the page as the link is handed: the page waits
// kakelWait to hear of kakel, and a step of the test's own, a round trip
// to the browser and back, can take longer than that on a busy machine.
func opensKakel(t *testing.T, h *host, p *webtest.Page, n int, then string) {
	t.Helper()
	if then != "" {
		p.Eval(`window.afterHand = () => { `+then+` }`, nil)
	}
	press(t, p, "Open in kakel")
	p.Await("the link handed to kakel", fmt.Sprintf(`handed.length === %d`, n), longest)
	var handed []string
	p.Eval(`handed`, &handed)
	if want := relay.KakelLink(h.link); handed[n-1] != want {
		t.Fatalf("the page handed kakel %q, want %q", handed[n-1], want)
	}
	if l, err := relay.ParseKakelLink(handed[n-1]); err != nil || l.String() != h.link.String() {
		t.Fatalf("the kakel link holds %q: %v", l.String(), err)
	}
	// Waiting, or past it already: with nothing done, the page stops
	// waiting after kakelWait, which can be before this looks.
	p.Await("the page to hear the link handed", `kakelGuest.state().kakel !== 0`, longest)
}

// joinHere has the join page back.
func joinHere(t *testing.T, p *webtest.Page) {
	t.Helper()
	press(t, p, "Join Here")
	p.Await("the join page again", `kakelGuest.state().kakel === 0`, longest)
	steady()
}

// unheard checks the host has heard nothing of the guest.
func unheard(t *testing.T, h *host) {
	t.Helper()
	if st := h.status(); st.Phase != guestconn.PhaseJoin || st.Guest.Name != "" {
		t.Fatalf("the host heard of the guest: %+v", st)
	}
}

// On a desktop of Linux the join page has Open in kakel, which hands the
// whole link, secret and all, to kakel as a kakel link in a frame. The
// page says it opened once the page goes out of sight, or is left; where
// it lost the keyboard and got it back, as to the browser's question, it
// cannot tell; where nothing happens, kakel may not be installed. Join
// Here joins with the link after all, unused all the while. On a Mac, or
// with a finger, the page has no Open in kakel.
func TestOpenInKakelFromThePage(t *testing.T) {
	h := newHost(t, "p1")
	for name, first := range map[string]string{"a Mac": kakelPage(onMac, false), "a finger": kakelPage(onLinux, true)} {
		p := h.openWith(800, 600, 1, first)
		on(p, "the join page on "+name, 0)
		steady()
		var n int
		p.Eval(`kakelGuest.count("Open in kakel")`, &n)
		if n != 0 {
			t.Fatalf("on %s the page offers Open in kakel", name)
		}
		p.Close()
	}

	p := h.openWith(1000, 700, 1, kakelPage(onLinux, false))
	on(p, "the join page on Linux", 0)
	steady()
	keep(t, p, "guest-kakel-join")

	// Out of sight: kakel's window came over the page.
	opensKakel(t, h, p, 1, `hide()`)
	p.Await("Opened in kakel", `kakelGuest.state().kakel === 2`, longest)
	steady()
	keep(t, p, "guest-kakel-opened")
	unheard(t, h)
	joinHere(t, p)

	// Left: the page is on its way out.
	opensKakel(t, h, p, 2, `dispatchEvent(new Event("pagehide"))`)
	p.Await("Opened in kakel", `kakelGuest.state().kakel === 2`, longest)
	joinHere(t, p)

	// The browser asked, and the page has the keyboard back.
	opensKakel(t, h, p, 3, `dispatchEvent(new Event("blur"))`)
	steady()
	steady()
	steady()
	var st int
	p.Eval(`kakelGuest.state().kakel`, &st)
	if st != 1 {
		t.Fatalf("away with the browser's question, the page shows %d", st)
	}
	p.Eval(`dispatchEvent(new Event("focus"))`, nil)
	p.Await("unsure whether kakel opened", `kakelGuest.state().kakel === 4`, longest)
	steady()
	keep(t, p, "guest-kakel-unsure")
	joinHere(t, p)

	// Nothing happened.
	opensKakel(t, h, p, 4, "")
	p.Await("kakel may not be installed", `kakelGuest.state().kakel === 3`, longest)
	steady()
	keep(t, p, "guest-kakel-missing")
	unheard(t, h)

	// The link is unused: the page joins with it.
	joinHere(t, p)
	p.Type("Bo\r")
	if r := h.allow(true); r.Name != "Bo" {
		t.Errorf("%q asked", r.Name)
	}
	on(p, "the window", 2)
	h.sound(p, false)
}
