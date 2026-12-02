package app

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/marrasen/gunim"
	"github.com/marrasen/gunim/driver"
	"github.com/marrasen/gunim/geom"
	"github.com/marrasen/gunim/gunimtest"
	gi "github.com/marrasen/gunim/input"
	"github.com/marrasen/gunim/single"

	"github.com/marrasen/kakel/guest"
	"github.com/marrasen/kakel/guestview"
	"github.com/marrasen/kakel/relay"
	"github.com/marrasen/kakel/screen"
)

// guestRig is a link rig whose kakel joins its own shares as a guest, in
// windows of the test's.
type guestRig struct {
	*linkRig
	shells *screen.Shells

	mu   sync.Mutex
	wins []*gunim.Window
	cfgs []guestview.Config
	st   guestview.State
}

func newGuestRig(t *testing.T) *guestRig {
	t.Helper()
	r := &guestRig{linkRig: newLinkRig(t), shells: screen.NewShells()}
	r.a.openGuest = func(o gunim.WindowOptions) (*gunim.Window, error) {
		if o.AskToClose != (guestview.CloseAsked{}) || o.Title != ProgramName {
			t.Errorf("the guest's window opens with %+v", o)
		}
		o.Size = geom.Sz(900, 600)
		w := gunimtest.NewWith(t, o)
		// UI.Bounds answers from the frame last painted.
		w.PaintWhenLooked(false)
		r.mu.Lock()
		r.wins = append(r.wins, w)
		r.mu.Unlock()
		return w, nil
	}
	was := guestConfigured
	guestConfigured = func(c *guestview.Config) {
		c.Shells = r.shells
		c.OnState = func(st guestview.State) {
			r.mu.Lock()
			defer r.mu.Unlock()
			r.st = st
		}
		r.mu.Lock()
		r.cfgs = append(r.cfgs, *c)
		r.mu.Unlock()
	}
	t.Cleanup(func() { guestConfigured = was })
	return r
}

// win is the guest's window opened last.
func (r *guestRig) win() *gunim.Window {
	r.mu.Lock()
	defer r.mu.Unlock()
	if len(r.wins) == 0 {
		return nil
	}
	return r.wins[len(r.wins)-1]
}

// page is the state the guest's page showed last.
func (r *guestRig) page() guestview.State {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.st
}

// guestUntil runs the program, and draws the guest's window, until ok.
func (r *guestRig) guestUntil(what string, ok func() bool) {
	r.t.Helper()
	r.until(what, func() bool {
		if w := r.win(); w != nil {
			w.Frame(time.Second / 60)
		}
		return ok()
	})
}

// frames draws the guest's window n times.
func (r *guestRig) frames(n int) {
	for range n {
		r.win().Frame(time.Second / 60)
		r.drain()
	}
}

// shot writes what the guest's window shows to the folder KAKEL_SHOTS
// names.
func (r *guestRig) shot(name string) {
	if dir := os.Getenv("KAKEL_SHOTS"); dir != "" {
		gunimtest.WritePNG(r.t, filepath.Join(dir, name+".png"), gunimtest.Pixels(r.t, r.win()))
	}
}

// A link handed over from the command line opens in a window of kakel's
// own, which joins the share as a guest: the host is asked about kakel,
// lets it in, and the window shows the terminal. The link opened again
// brings the window to the front. Closing it asks first, and leaving
// closes it.
func TestALinkJoinsInAWindowOfKakelsOwn(t *testing.T) {
	r := newGuestRig(t)
	// The host in the first terminal, which the guest follows it into.
	r.do(FocusPane{Pane: "p1"})
	l := r.share(true)
	r.a.handover(single.Handover{Args: []string{l.Link}})
	r.guestUntil("the page to ask for a name", func() bool { return r.page().Page == guestview.PageJoin })
	r.frames(40)
	r.shot("native-guest-join")
	if r.page().Name == "" {
		t.Error("the guest has no name to join with")
	}
	r.win().Input(gi.KeyPress{Key: gi.KeyEnter, Time: time.Now()})
	r.guestUntil("the host to be asked", func() bool {
		got := r.a.linkByID(l.ID)
		return got != nil && got.stands == LinkAsking
	})
	if got := r.only(); got.About != GuestAbout() || !strings.HasPrefix(got.About, "kakel ") {
		t.Errorf("the host is told the guest has %q", got.About)
	}
	r.frames(20)
	r.shot("native-guest-waiting")
	r.do(AnswerGuest{ID: l.ID, Allow: true, CanType: true})
	r.guestUntil("the window", func() bool { return r.page().Page == guestview.PageWindow })
	for i := range 6 {
		r.frames(3)
		r.shot("native-guest-in-" + string(rune('0'+i)))
	}
	r.progs["p1"].say("hello from the host\r\n")
	r.guestUntil("the guest's terminal to show it", func() bool {
		sh := r.shells.Get("p1")
		return sh != nil && strings.Contains(sh.T.Text(), "hello from the host")
	})
	r.frames(30)
	r.shot("native-guest-window")

	// The same link again: the window there is, and no other.
	r.do(JoinShare{Link: l.Link})
	r.handleLaunch(JoinShare{Link: l.Link})
	if n := len(r.wins); n != 1 || len(r.a.guests) != 1 {
		t.Fatalf("%d windows opened, %d open", n, len(r.a.guests))
	}

	// Closing asks first: Escape keeps the guest in.
	r.win().Input(driver.CloseAsked{})
	r.frames(30)
	r.shot("native-guest-close")
	r.win().Input(gi.KeyPress{Key: gi.KeyEscape, Time: time.Now()})
	r.frames(30)
	if got := r.a.linkByID(l.ID); got == nil || got.stands != LinkIn || len(r.a.guests) != 1 {
		t.Fatal("closing left without asking")
	}
	r.win().Input(driver.CloseAsked{})
	r.frames(30)
	r.win().Input(gi.KeyPress{Key: gi.KeyTab, Mods: gi.ModShift, Time: time.Now()})
	r.win().Input(gi.KeyPress{Key: gi.KeyEnter, Time: time.Now()})
	r.until("the guest to have left", func() bool {
		got := r.a.linkByID(l.ID)
		return got == nil || got.stands != LinkIn
	})
	// A test's window has no loop to close its intents, which ends the
	// page as a closed window does; a closed window takes no input.
	gone, cancel := context.WithCancel(t.Context())
	cancel()
	r.guestUntil("the window to close", func() bool {
		return errors.Is(r.win().Client().Input(gone, gi.KeyPress{Key: gi.KeyF13}), gunim.ErrWindowClosed)
	})
	// kakel leaving lets the page go.
	r.a.closeGuests()
	r.until("the page to end", func() bool { return len(r.a.guests) == 0 })
}

// handleLaunch has the program take in from the launcher.
func (r *guestRig) handleLaunch(in JoinShare) {
	r.a.handleLaunch(in)
	r.a.publish()
}

// The page's Open in Browser opens the link whole, its secret and all,
// in the browser; what is logged has none of the secret.
func TestOpenInBrowserOpensTheLinkWhole(t *testing.T) {
	r := newGuestRig(t)
	l := r.share(true)
	opened := make(chan string, 1)
	was := openInBrowser
	openInBrowser = func(at string) error { opened <- at; return errors.New("could not open " + at) }
	t.Cleanup(func() { openInBrowser = was })
	r.do(JoinShare{Link: l.Link})
	r.guestUntil("the page", func() bool { return r.page().Page == guestview.PageJoin })
	r.mu.Lock()
	cfg := r.cfgs[0]
	r.mu.Unlock()
	if cfg.OpenInBrowser == nil || cfg.Touch || cfg.CanFill || cfg.Mac != false || !cfg.OwnMotion {
		t.Fatalf("the page is made with %+v", cfg)
	}
	cfg.OpenInBrowser()
	if got := <-opened; got != l.Link {
		t.Fatalf("the browser opened %q", got)
	}
	secret := l.Link[strings.Index(l.Link, "#")+1:]
	if strings.Contains(r.logged.String(), secret) {
		t.Fatal("the secret is in the log")
	}
}

// The key of a share is kept in a file the user alone reads only while
// the host lets its guest come back from elsewhere, and only for the
// share's own secret; Clear removes it.
func TestAGuestKeyIsKeptForARestart(t *testing.T) {
	dir := t.TempDir()
	key, err := guest.NewKey()
	if err != nil {
		t.Fatal(err)
	}
	other, err := guest.NewKey()
	if err != nil {
		t.Fatal(err)
	}
	secret, err := guest.ParseSecret(key.String())
	if err != nil {
		t.Fatal(err)
	}
	id := relay.NewShareID()
	k := newGuestKeep(dir, id, secret)
	k.Save(key)
	path := filepath.Join(dir, "guest-"+id+".json")
	if _, err := os.Stat(path); err == nil {
		t.Fatal("the key is kept with the host keeping none")
	}
	if got, ok := k.Load(); !ok || got != key {
		t.Fatal("the window lost its key")
	}
	k.Lasting(true)
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "windows" && info.Mode().Perm() != 0o600 {
		t.Errorf("the file is %v", info.Mode().Perm())
	}
	again := newGuestKeep(dir, id, secret)
	if got, ok := again.Load(); !ok || got != key || !again.fromLasting.Load() {
		t.Fatal("the link opened again has no key")
	}
	again.Joined()
	if again.fromLasting.Load() {
		t.Error("in, the key is still said to be from the file")
	}
	otherSecret, err := guest.ParseSecret(other.String())
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := newGuestKeep(dir, id, otherSecret).Load(); ok {
		t.Error("a key for another host was loaded")
	}
	k.Lasting(false)
	if _, err := os.Stat(path); err == nil {
		t.Error("the key stays kept with the host keeping none")
	}
	k.Lasting(true)
	k.Clear()
	if _, err := os.Stat(path); err == nil {
		t.Error("Clear left the file")
	}
	if _, ok := k.Load(); ok {
		t.Error("Clear left the key")
	}
}

// testShareLink is a whole link to a share on a relay, and the link
// without its secret.
func testShareLink(t *testing.T) (whole, bare string) {
	t.Helper()
	key, err := guest.NewKey()
	if err != nil {
		t.Fatal(err)
	}
	bare = "https://relay.example.com/s/" + relay.NewShareID() + "/"
	return bare + "#" + key.String(), bare
}

// -join takes a share link with its secret, and so does a link alone on
// the command line; anything else is refused, in words that hold none of
// it. A kakel started for one shows only the window it joins in.
func TestTheCommandLineJoinsWithALink(t *testing.T) {
	link, bare := testShareLink(t)
	for _, args := range [][]string{{"-join", link}, {link}, {"-join", " " + link + " "}} {
		o, err := ParseOptions(args)
		if err != nil {
			t.Fatalf("%q: %v", args, err)
		}
		if o.join != link || !o.StartsHidden() || o.StartsInTray() || !o.OneOfMany() {
			t.Errorf("%q reads as %+v", args, o)
		}
	}
	for _, args := range [][]string{
		{"-join", bare}, {bare}, {"-join", "https://relay.example.com/k/abc"}, {"-join", "kakel" + "://join?link=x"},
		{"hello"}, {link, link}, {"-join", link, link},
	} {
		_, err := ParseOptions(args)
		if err == nil {
			t.Errorf("%q is taken", args)
			continue
		}
		if secret := link[strings.Index(link, "#")+1:]; strings.Contains(err.Error(), secret) || strings.Contains(err.Error(), "relay.example.com") {
			t.Errorf("%q: the error says what was given: %v", args, err)
		}
	}
}

// A kakel started while one runs hands it the link, which it joins in a
// window of its own; Exit says the window is open.
func TestALinkIsHandedToTheKakelRunning(t *testing.T) {
	r := newGuestRig(t)
	l := r.share(true)
	r.a.handover(single.Handover{Args: []string{"-join", l.Link}})
	r.guestUntil("the page", func() bool { return r.page().Page == guestview.PageJoin })
	if len(r.a.guests) != 1 {
		t.Fatalf("%d guest windows", len(r.a.guests))
	}
	if open := r.a.whatIsOpen(); !slices.Contains(open, "1 window joined as a guest") {
		t.Errorf("Exit says %q", open)
	}
}
