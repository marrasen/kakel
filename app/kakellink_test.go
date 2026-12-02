package app

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/marrasen/gunim/single"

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
	for _, args := range [][]string{{"-join", at}, {"-join", whole}, {"-join", strings.ToUpper(at[:5]) + at[5:]}} {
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
		{"-join", whole, "-ssh", "x"},
		{"-join", "-e", "calc.exe"},
		{"-join", "kakel:x"},
		{"-join", "kakel://join?link=" + strings.TrimSuffix(whole, whole[strings.Index(whole, "#"):])},
		{"-join"},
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
	r.a.closeGuests()
	r.until("the page to end", func() bool { return len(r.a.guests) == 0 })
}
