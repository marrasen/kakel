package app

import (
	"context"
	"errors"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	gi "github.com/marrasen/gunim/input"
	"github.com/marrasen/gunim/single"

	"github.com/marrasen/kakel/guestconn"
	"github.com/marrasen/kakel/guestview"
	"github.com/marrasen/kakel/relay"
)

// kakelLinkTo is the kakel link to the share link whole.
func kakelLinkTo(t *testing.T, whole string) string {
	t.Helper()
	l, err := relay.ParseShareLink(whole)
	if err != nil {
		t.Fatal(err)
	}
	return relay.KakelLink(l)
}

// kakel registers kakel:// links, started with -join and the link.
func TestKakelRegistersItsLinks(t *testing.T) {
	s := Installer().Schemes
	if len(s) != 1 || s[0].Name != "kakel" || len(s[0].Args) != 1 || s[0].Args[0] != "-join" {
		t.Fatalf("kakel registers %+v", s)
	}
}

// Started by the system for a kakel link, kakel takes the share link in
// it to join, and nothing else; as a plain start, it reads its other
// settings as they are by default. A share link after -join, as typed by
// hand, is taken too.
func TestAKakelLinkOnTheCommandLine(t *testing.T) {
	whole, _ := testShareLink(t)
	at := kakelLinkTo(t, whole)
	for _, args := range [][]string{{"-join", at}, {"-join", strings.ToUpper(at[:5]) + at[5:]}} {
		if !StartedForLink(args) {
			t.Errorf("%q is no start for a link", args)
		}
		o, err := ReadCommandLine(args)
		if err != nil {
			t.Fatalf("%q: %v", args, err)
		}
		plain, _ := ParseOptions(nil)
		plain.join = whole
		if o != plain {
			t.Errorf("%q reads as %+v", args, o)
		}
	}
}

// A start for a link that came split, as a link with a quote in it does
// on Windows, the rest as options, or with anything else after -join, is
// refused whole: no option is read, and the error says nothing of what
// was given.
func TestASplitKakelLinkIsRefusedWhole(t *testing.T) {
	whole, _ := testShareLink(t)
	at := kakelLinkTo(t, whole)
	for _, args := range [][]string{
		{"-join", "kakel:x", "-e", "calc.exe"},
		{"-join", "kakel://join?link=a", "-e", "calc.exe"},
		{"-join", at, "-e", "calc.exe"},
		{"-join", at[:20], at[20:]},
		{"-join", at[:20] + `"` + at[20:]},
		{"-join", "kakel:x"},
		{"-join", "kakel://join?link=" + strings.TrimSuffix(whole, whole[strings.Index(whole, "#"):])},
	} {
		if !StartedForLink(args) {
			t.Errorf("%q is no start for a link", args)
		}
		o, err := ReadCommandLine(args)
		if !errors.Is(err, errLinkRefused) {
			t.Errorf("%q: %v", args, err)
			continue
		}
		if o.command != "" || o.ssh != "" || o.join != "" {
			t.Errorf("%q was read as options: %+v", args, o)
		}
		if secret := whole[strings.Index(whole, "#")+1:]; strings.Contains(err.Error(), secret) || strings.Contains(err.Error(), "calc") {
			t.Errorf("%q: the error says what was given: %v", args, err)
		}
	}
	// Other command lines are the options', as always.
	for _, args := range [][]string{{"-e", "top"}, {"-files", "."}, {whole}} {
		if StartedForLink(args) {
			t.Errorf("%q is a start for a link", args)
		}
		if _, err := ReadCommandLine(args); err != nil {
			t.Errorf("%q: %v", args, err)
		}
	}
}

// kakel started for a kakel link opens the guest's window, which asks
// for a name: it never joins by itself.
func TestAStartForAKakelLinkOpensTheJoinPage(t *testing.T) {
	whole, _ := testShareLink(t)
	o, err := ReadCommandLine([]string{"-join", kakelLinkTo(t, whole)})
	if err != nil {
		t.Fatal(err)
	}
	a, open := joinStart(t, whole, false)
	a.opts = o
	a.startJoining()
	if *open != 1 || len(a.guests) != 1 {
		t.Fatalf("%d guest windows, %d kept", *open, len(a.guests))
	}
	a.closeGuests()
	drainApp(a, func() bool { return len(a.guests) == 0 })
}

// A kakel link handed to the kakel running opens the join page in a
// window of its own, which waits for the guest's name and Join: the host
// is not asked until then. The window does not offer Open in kakel. A
// link handed over split opens nothing.
func TestAKakelLinkIsHandedToTheKakelRunning(t *testing.T) {
	r := newGuestRig(t)
	l := r.share(true)
	r.a.handover(single.Handover{Args: []string{"-join", "kakel:x", "-e", "calc.exe"}})
	r.a.handover(single.Handover{Args: []string{"-join", kakelLinkTo(t, l.Link) + `"`, "-e", "calc.exe"}})
	if len(r.a.guests) != 0 || r.win() != nil {
		t.Fatalf("a split link opened %d guest windows", len(r.a.guests))
	}
	r.a.handover(single.Handover{Args: []string{"-join", kakelLinkTo(t, l.Link)}})
	r.guestUntil("the page to ask for a name", func() bool { return r.page().Page == guestview.PageJoin })
	r.frames(30)
	time.Sleep(100 * time.Millisecond)
	r.drain()
	if got := r.a.linkByID(l.ID); got == nil || got.stands != LinkWaiting {
		t.Fatalf("the host was asked before Join: %+v", got)
	}
	if r.page().Page != guestview.PageJoin {
		t.Fatalf("the page went on to %v by itself", r.page().Page)
	}
	r.mu.Lock()
	cfg := r.cfgs[len(r.cfgs)-1]
	r.mu.Unlock()
	if cfg.OpenInKakel != nil {
		t.Error("kakel's own window offers Open in kakel")
	}
	if host := kakelHost(t, l.Link); cfg.Relay != host || !cfg.KeyboardWaits {
		t.Errorf("the page names the relay %q, not %q, and waits for a click: %v", cfg.Relay, host, cfg.KeyboardWaits)
	}
	r.a.closeGuests()
	r.until("the page to end", func() bool { return len(r.a.guests) == 0 })
}

// kakelHost is the relay a share link is on.
func kakelHost(t *testing.T, whole string) string {
	t.Helper()
	l, err := relay.ParseShareLink(whole)
	if err != nil {
		t.Fatal(err)
	}
	return l.Host()
}

// -join typed by hand, with anything but a kakel link after it, is an
// option like the others: what is wrong with it is said as for any
// option, and a share link after it joins.
func TestJoinTypedByHand(t *testing.T) {
	whole, _ := testShareLink(t)
	if o, err := ReadCommandLine([]string{"-join", whole}); err != nil || o.join != whole {
		t.Fatalf("-join and a share link: %v", err)
	}
	for _, args := range [][]string{{"-join"}, {"-join", whole, "-tray"}, {"-join", "-h"}, {"-join", whole, "-ssh", "x"}, {"-join", "-e", "calc.exe"}} {
		if StartedForLink(args) {
			t.Errorf("%q is a start for a link", args)
		}
		_, err := ReadCommandLine(args)
		_, want := ParseOptions(args)
		if err == nil || want == nil || errors.Is(err, errLinkRefused) || err.Error() != want.Error() {
			t.Errorf("%q: %v, where the options say %v", args, err, want)
		}
	}
}

// A key kept for a share is kept for it on its relay: the same share ID
// and secret behind another relay open the join page, and dial nothing.
// Behind its own relay, the link comes back in with the key.
func TestAKeptKeyIsForItsRelayAlone(t *testing.T) {
	r := newGuestRig(t)
	r.url = openSigningRelay(t)
	r.do(FocusPane{Pane: "p1"})
	l := r.share(true)
	r.do(SetLinkLasting{ID: l.ID, On: true})
	r.do(JoinShare{Link: l.Link})
	r.guestUntil("the page", func() bool { return r.page().Page == guestview.PageJoin })
	r.frames(10)
	r.win().Input(gi.KeyPress{Key: gi.KeyEnter, Time: time.Now()})
	r.guestUntil("the host to be asked", func() bool {
		got := r.a.linkByID(l.ID)
		return got != nil && got.stands == LinkAsking
	})
	r.do(AnswerGuest{ID: l.ID, Allow: true, CanType: true})
	r.guestUntil("the window", func() bool { return r.page().Page == guestview.PageWindow })
	sl, err := relay.ParseShareLink(l.Link)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(guestKeepDir(), guestKeyName(sl.Host(), sl.ID))
	t.Cleanup(func() { _ = os.Remove(path) })
	r.guestUntil("the key to be kept", func() bool { _, err := os.Stat(path); return err == nil })
	r.a.closeGuests()
	r.until("the window to close", func() bool { return len(r.a.guests) == 0 })

	var dials atomic.Int32
	was := guestConfigured
	guestConfigured = func(c *guestview.Config) {
		was(c)
		dial := c.Dial
		c.Dial = func(ctx context.Context, key guestconn.Key) (guestview.Session, error) {
			dials.Add(1)
			return dial(ctx, key)
		}
	}
	t.Cleanup(func() { guestConfigured = was })

	// The same share behind another relay: here, the relay by another name.
	host, port, err := net.SplitHostPort(sl.Host())
	if err != nil || host != "127.0.0.1" {
		t.Fatalf("the relay is %q", sl.Host())
	}
	other := strings.Replace(l.Link, sl.Host(), "localhost:"+port, 1)
	r.a.handover(single.Handover{Args: []string{"-join", kakelLinkTo(t, other)}})
	r.guestUntil("the join page", func() bool { return len(r.a.guests) == 1 && r.page().Page == guestview.PageJoin })
	r.frames(10)
	time.Sleep(100 * time.Millisecond)
	if n := dials.Load(); n != 0 || r.page().Page != guestview.PageJoin {
		t.Fatalf("behind another relay the link dialled %d times, on page %v", n, r.page().Page)
	}
	r.a.closeGuests()
	r.until("the window to close", func() bool { return len(r.a.guests) == 0 })

	// Behind its own, it comes back in with the key.
	r.a.handover(single.Handover{Args: []string{"-join", kakelLinkTo(t, l.Link)}})
	r.guestUntil("the window again", func() bool { return r.page().Page == guestview.PageWindow })
	if dials.Load() == 0 {
		t.Fatal("it came back without dialling")
	}
	r.a.closeGuests()
	r.until("the window to close", func() bool { return len(r.a.guests) == 0 })
}

// From end to end: the link Share Window with Link gives, made a kakel
// link as the guest page's Open in kakel makes it, is the command line
// the system starts kakel with. The kakel running is handed it, and
// opens the join page in a window of its own. The guest joins, the host
// lets it in, and the guest sees the host's terminal and types into it.
func TestAKakelLinkJoinsAndTypesFromEndToEnd(t *testing.T) {
	r := newGuestRig(t)
	r.do(FocusPane{Pane: "p1"})
	l := r.share(true)
	args := []string{"-join", kakelLinkTo(t, l.Link)}
	if !StartedForLink(args) {
		t.Fatalf("%q is no start for a link", args)
	}
	if o, err := ReadCommandLine(args); err != nil || o.join != l.Link {
		t.Fatalf("the command line reads as %q: %v", o.join, err)
	}
	r.a.handover(single.Handover{Args: args})
	r.guestUntil("the page to ask for a name", func() bool { return r.page().Page == guestview.PageJoin })
	r.frames(30)
	// The name field waits to be clicked; Tab and Enter join.
	r.win().Input(gi.KeyPress{Key: gi.KeyTab, Time: time.Now()})
	r.frames(2)
	r.win().Input(gi.KeyPress{Key: gi.KeyEnter, Time: time.Now()})
	r.guestUntil("the host to be asked", func() bool {
		got := r.a.linkByID(l.ID)
		return got != nil && got.stands == LinkAsking
	})
	if got := r.only(); got.About != GuestAbout() {
		t.Errorf("the host is told the guest has %q", got.About)
	}
	r.do(AnswerGuest{ID: l.ID, Allow: true, CanType: true})
	r.guestUntil("the window", func() bool { return r.page().Page == guestview.PageWindow })
	r.progs["p1"].say("hello from the host\r\n")
	r.guestUntil("the guest's terminal to show it", func() bool {
		sh := r.shells.Get("p1")
		return sh != nil && strings.Contains(sh.T.Text(), "hello from the host")
	})
	r.frames(30)
	r.win().Input(gi.TextInput{Text: "from the guest", Time: time.Now()})
	r.guestUntil("the host's terminal to be typed into", func() bool {
		return strings.Contains(r.progs["p1"].sent(), "from the guest")
	})
	r.a.closeGuests()
	r.until("the window to close", func() bool { return len(r.a.guests) == 0 })
}
