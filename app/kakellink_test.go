package app

import (
	"errors"
	"strings"
	"testing"

	"github.com/marrasen/gunim/single"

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

// From end to end: the link Share Window with Link gives, made a kakel
// link as the guest page's Open in kakel makes it, is the command line
// the system starts kakel with. The kakel running is handed it, and asks
// to join on the Machines pane; the host is not asked until Join. The
// guest joins, the host lets it in, and the guest sees the host's
// terminal and types into it. A link handed over split opens nothing.
func TestAKakelLinkJoinsAndTypesFromEndToEnd(t *testing.T) {
	r := newJoinRig(t)
	l := r.shareFromP1(true)
	r.a.handover(single.Handover{Args: []string{"-join", "kakel:x", "-e", "calc.exe"}})
	r.a.handover(single.Handover{Args: []string{"-join", kakelLinkTo(t, l.Link) + `"`, "-e", "calc.exe"}})
	if n := len(r.a.joinedState()); n != 0 || len(r.a.st.Asks) != 0 {
		t.Fatalf("a split link made %d cards", n)
	}
	args := []string{"-join", kakelLinkTo(t, l.Link)}
	if !StartedForLink(args) {
		t.Fatalf("%q is no start for a link", args)
	}
	if o, err := ReadCommandLine(args); err != nil || o.join != l.Link {
		t.Fatalf("the command line reads as %q: %v", o.join, err)
	}
	r.a.handover(single.Handover{Args: args})
	if q := r.asked("Join a shared window"); !q.Careful || len(q.Facts) != 1 || q.Facts[0].Name != kakelHost(t, l.Link) {
		t.Errorf("asked %+v", q)
	}
	r.settle()
	if got := r.a.linkByID(l.ID); got == nil || got.stands != LinkWaiting {
		t.Fatalf("the host was asked before Join: %+v", got)
	}
	r.joinIn(l, true)
	id := r.hereOf("p1")
	r.progs["p1"].say("hello from the host\r\n")
	r.until("the guest's terminal to show it", func() bool {
		sh := r.a.shells.Get(id)
		return sh != nil && strings.Contains(sh.T.Text(), "hello from the host")
	})
	r.a.terminal(id).Send([]byte("from the guest"))
	r.until("the host's terminal to be typed into", func() bool {
		return strings.Contains(r.progs["p1"].sent(), "from the guest")
	})
}
