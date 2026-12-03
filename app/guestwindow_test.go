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

	"github.com/marrasen/kakel/guestconn"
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
	// From the command line, the name field waits to be picked: Enter
	// alone joins nobody.
	r.win().Input(gi.KeyPress{Key: gi.KeyEnter, Time: time.Now()})
	r.frames(10)
	if got := r.a.linkByID(l.ID); got == nil || got.stands != LinkWaiting {
		t.Fatal("a stray Enter asked the host")
	}
	r.win().Input(gi.KeyPress{Key: gi.KeyTab, Time: time.Now()})
	r.frames(2)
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
	key, err := guestconn.NewKey()
	if err != nil {
		t.Fatal(err)
	}
	other, err := guestconn.NewKey()
	if err != nil {
		t.Fatal(err)
	}
	secret, err := guestconn.ParseSecret(key.String())
	if err != nil {
		t.Fatal(err)
	}
	id := relay.NewShareID()
	k := newGuestKeep(dir, "relay.example.com", id, secret)
	k.Save(key)
	path := filepath.Join(dir, guestKeyName("relay.example.com", id))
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
	again := newGuestKeep(dir, "relay.example.com", id, secret)
	// The key kept past the window, made from the window's: the window's
	// own is the window's alone.
	if got, ok := again.Load(); !ok || got != key.Lasting() || !again.fromLasting.Load() {
		t.Fatal("the link opened again has no key, or the window's own")
	}
	again.Joined()
	if again.fromLasting.Load() {
		t.Error("in, the key is still said to be from the file")
	}
	otherSecret, err := guestconn.ParseSecret(other.String())
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := newGuestKeep(dir, "relay.example.com", id, otherSecret).Load(); ok {
		t.Error("a key for another host was loaded")
	}
	for _, relayed := range []string{"other.example.com", "relay.example.com:8443"} {
		if _, ok := newGuestKeep(dir, relayed, id, secret).Load(); ok {
			t.Errorf("the key was loaded for the same share behind %s", relayed)
		}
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
	key, err := guestconn.NewKey()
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
		{link, link}, {"-join", link, link},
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

// joinStart is a kakel started for link with no tray, its first window
// opened hidden, and guest windows the test's: open counts them, and
// failing has them fail.
func joinStart(t *testing.T, link string, failing bool) (a *app, open *int) {
	t.Helper()
	o, err := ParseOptions([]string{"-join", link})
	if err != nil {
		t.Fatal(err)
	}
	a = newApp(gunimtest.New(t, geom.Sz(400, 300), nil).Client(), screen.NewShells())
	a.ctx = t.Context()
	a.settings = mustSettings(t)
	a.opts = o
	n := 0
	a.openGuest = func(o gunim.WindowOptions) (*gunim.Window, error) {
		if failing {
			return nil, errors.New("no display")
		}
		n++
		if !o.DragFromBehind {
			t.Error("files drag from the guest's window only in front")
		}
		return gunimtest.NewWith(t, o), nil
	}
	a.openWindow = func(_ *gunim.Window, _ geom.Point, s geom.Size, _ *driver.Placement) (gunim.Client, *gunim.Window, error) {
		w := gunimtest.New(t, s, nil)
		return w.Client(), w, nil
	}
	return a, &n
}

// drainApp does what waits to be done in a, for a while.
func drainApp(a *app, until func() bool) {
	for end := time.Now().Add(5 * time.Second); !until() && time.Now().Before(end); {
		select {
		case f := <-a.events:
			f()
		case <-time.After(5 * time.Millisecond):
		}
	}
}

// Started for a link with no tray, kakel shows the guest's window alone,
// stays while it is open, and leaves once it closes.
func TestAStartToJoinLeavesWithTheWindow(t *testing.T) {
	link, _ := testShareLink(t)
	a, open := joinStart(t, link, false)
	first := a.cur
	a.startJoining()
	if *open != 1 || len(a.guests) != 1 || !first.gone {
		t.Fatalf("%d guest windows, %d kept, the first let go: %v", *open, len(a.guests), first.gone)
	}
	a.windowClosed(first)
	a.leaveIfEmpty()
	if a.gone || a.nothingLeft() {
		t.Fatal("kakel leaves with the guest's window open")
	}
	// The window closed: its page ends, as a closed window's does.
	a.closeGuests()
	drainApp(a, func() bool { return len(a.guests) == 0 })
	a.leaveIfEmpty()
	if !a.gone || !a.nothingLeft() {
		t.Fatalf("kakel stays with nothing open: gone %v", a.gone)
	}
}

// A join that cannot open its window says so, in a window of kakel's own.
func TestAStartToJoinThatFailsSaysSo(t *testing.T) {
	link, _ := testShareLink(t)
	a, _ := joinStart(t, link, true)
	a.startJoining()
	drainApp(a, func() bool { return len(a.liveWins()) == 1 && len(a.st.Notices) > 0 })
	if len(a.liveWins()) != 1 || !slices.ContainsFunc(a.st.Notices, func(n Notice) bool { return n.Title == "Couldn't join the shared window" }) {
		t.Fatalf("%d windows, saying %+v", len(a.liveWins()), a.st.Notices)
	}
	if a.nothingLeft() {
		t.Fatal("kakel leaves with the window saying why")
	}
}

// Quitting with a guest window open closes it, and a key kept for a
// restart stays kept, for the link opened again to come back in.
func TestQuittingKeepsAGuestsKeptKey(t *testing.T) {
	r := newGuestRig(t)
	// A relay of signed pages alone lets a guest come back.
	r.url = openSigningRelay(t)
	r.do(FocusPane{Pane: "p1"})
	l := r.share(true)
	r.do(SetLinkLasting{ID: l.ID, On: true})
	if !r.only().Lasting {
		t.Fatal("the share does not let its guest come back")
	}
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
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if secret := l.Link[strings.Index(l.Link, "#")+1:]; strings.Contains(string(raw), secret) {
		t.Fatal("the file keeps the secret")
	}
	r.a.leave()
	r.until("the guest's window to close", func() bool { return len(r.a.guests) == 0 })
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("quitting took the key: %v", err)
	}
}

// Old keys go: a file older than guestKeysKept is removed as a guest
// window opens, and a newer one stays.
func TestOldGuestKeysAreRemoved(t *testing.T) {
	dir := t.TempDir()
	old, fresh := filepath.Join(dir, "guest-old.json"), filepath.Join(dir, "guest-fresh.json")
	for _, p := range []string{old, fresh} {
		if err := os.WriteFile(p, []byte("{}"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	long := time.Now().Add(-guestKeysKept - time.Hour)
	if err := os.Chtimes(old, long, long); err != nil {
		t.Fatal(err)
	}
	newGuestKeep(dir, "relay.example.com", relay.NewShareID(), guestconn.Secret{})
	if _, err := os.Stat(old); err == nil {
		t.Error("the old key stays")
	}
	if _, err := os.Stat(fresh); err != nil {
		t.Error("the new key went")
	}
}

// A link whose path has what a program it is handed to could read as
// more, as & or a comma, is no link to join.
func TestALinkWithOddCharactersIsRefused(t *testing.T) {
	link, _ := testShareLink(t)
	at := strings.Index(link, "/s/")
	for _, odd := range []string{"/a&mshta,https:", "/a,b", "/a&b", "/a%26b"} {
		bad := link[:at] + odd + link[at:]
		if IsShareLink(bad) {
			t.Errorf("%q is taken", odd)
		}
		if _, err := ParseOptions([]string{"-join", bad}); err == nil {
			t.Errorf("-join takes %q", odd)
		}
	}
}

// Words that are no web address after the options are let be, as they
// always were; a web address is a link to join, and then nothing else
// may be given.
func TestOtherWordsOnTheCommandLineAreLetBe(t *testing.T) {
	link, _ := testShareLink(t)
	for _, args := range [][]string{{"."}, {"somefolder"}, {"-font-size", "14", "x"}} {
		o, err := ParseOptions(args)
		if err != nil || o.join != "" {
			t.Errorf("%q: %+v, %v", args, o.join != "", err)
		}
	}
	for _, args := range [][]string{{"-join", link, "-ssh", "x"}, {"-e", "top", "-join", link}, {"-ssh", "x", link}, {"-join", link, "."}} {
		if _, err := ParseOptions(args); err == nil {
			t.Errorf("%q is taken", args)
		}
	}
}
