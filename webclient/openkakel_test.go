//go:build !js

package main_test

import (
	"fmt"
	"testing"

	"github.com/marrasen/kakel/guest"
	"github.com/marrasen/kakel/relay"
)

// The browsers the page is told it runs in: what navigator.userAgent and
// navigator.platform say.
var (
	onLinux = [2]string{"Mozilla/5.0 (X11; Linux x86_64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36", "Linux x86_64"}
	onMac   = [2]string{"Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36", "MacIntel"}
)

// kakelPage runs in the guest's page before its own code: the browser
// says it runs where on says, and a kakel link clicked on the page is
// kept in window.handed, and not opened, so nothing on this machine is
// started for it.
func kakelPage(on [2]string) string {
	return watchedGuest + fmt.Sprintf(`
Object.defineProperty(Navigator.prototype, "userAgent", {get: () => %q});
Object.defineProperty(Navigator.prototype, "platform", {get: () => %q});
window.handed = [];
document.addEventListener("click", e => {
	const a = e.target;
	if (a instanceof HTMLAnchorElement && a.protocol === "kakel:") { handed.push(a.href); e.preventDefault(); }
}, true);`, on[0], on[1])
}

// On a desktop of Linux the join page has Open in kakel, which hands the
// whole link, secret and all, to kakel as a kakel link, and says so once
// the page loses the keyboard. Where nothing takes the link, it says
// kakel may not be installed. Join Here joins with the link after all,
// unused all the while. On a Mac the page has no Open in kakel.
func TestOpenInKakelFromThePage(t *testing.T) {
	h := newHost(t, "p1")
	p := h.openWith(800, 600, 1, kakelPage(onMac))
	on(p, "the join page on a Mac", 0)
	steady()
	var n int
	p.Eval(`kakelGuest.count("Open in kakel")`, &n)
	if n != 0 {
		t.Fatal("a Mac's page offers Open in kakel")
	}
	p.Close()

	p = h.openWith(1000, 700, 1, kakelPage(onLinux))
	on(p, "the join page on Linux", 0)
	steady()
	keep(t, p, "guest-kakel-join")
	press(t, p, "Open in kakel")
	p.Await("the link handed to kakel", `handed.length === 1`, longest)
	var handed []string
	p.Eval(`handed`, &handed)
	if want := relay.KakelLink(h.link); len(handed) != 1 || handed[0] != want {
		t.Fatalf("the page handed kakel %q, want %q", handed, want)
	}
	if l, err := relay.ParseKakelLink(handed[0]); err != nil || l.String() != h.link.String() {
		t.Fatalf("the kakel link holds %q: %v", l.String(), err)
	}
	p.Await("the page to wait for kakel", `kakelGuest.state().kakel === 1`, longest)
	// The browser asks whether to open it, or kakel opens: either takes
	// the keyboard from the page.
	p.Eval(`dispatchEvent(new Event("blur"))`, nil)
	p.Await("Opened in kakel", `kakelGuest.state().kakel === 2`, longest)
	steady()
	keep(t, p, "guest-kakel-opened")
	if st := h.status(); st.Phase != guest.PhaseJoin || st.Guest.Name != "" {
		t.Fatalf("the host heard of the guest: %+v", st)
	}

	press(t, p, "Join Here")
	p.Await("the join page again", `kakelGuest.state().kakel === 0`, longest)
	steady()
	press(t, p, "Open in kakel")
	p.Await("the link handed again", `handed.length === 2`, longest)
	p.Await("kakel may not be installed", `kakelGuest.state().kakel === 3`, longest)
	steady()
	keep(t, p, "guest-kakel-missing")
	if st := h.status(); st.Phase != guest.PhaseJoin || st.Guest.Name != "" {
		t.Fatalf("the host heard of the guest: %+v", st)
	}

	// The link is unused: the page joins with it.
	press(t, p, "Join Here")
	p.Await("the join page again", `kakelGuest.state().kakel === 0`, longest)
	steady()
	p.Type("Bo\r")
	if r := h.allow(true); r.Name != "Bo" {
		t.Errorf("%q asked", r.Name)
	}
	on(p, "the window", 2)
	h.sound(p, false)
}
