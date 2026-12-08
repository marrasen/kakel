package app

import (
	"errors"
	"log"
	"os"
	"os/user"
	"runtime"
	"slices"
	"strconv"
	"strings"

	"github.com/marrasen/kakel/guestlook"
	"github.com/marrasen/kakel/look"
	"github.com/marrasen/kakel/settings"
	"github.com/marrasen/kakel/webbundle"
	"github.com/marrasen/kakel/words"
)

// Sharing a window with a link is a share like any other: Share this
// window… makes one, or opens the one there is. It gives this window,
// whatever is moved into it later too, lets in whoever opens a one-time
// link, asks each time, and goes through the default relay. Its link is
// made and copied at once, and its page opens in the Sharing pane, as
// any share's. Off is a pause, as for any share; Remove Share… throws it
// away.
//
// kakel up to v0.12.2-beta.28 had window links as a feature of their own.
// They were never saved, so there is nothing to move over: one open as
// kakel updates goes on in the kakel that made it until it ends, and the
// guest's side, a web page or kakel, joins a link from that kakel as it
// joins any share's.

// Intents for sharing a window.
type (
	// ShareThisWindow makes a share of window Window with links on, or
	// turns on the one there is, makes a link to it and shows its page.
	ShareThisWindow struct{ Window int }
	// StopSharingWindow turns off the shares that give window Window.
	StopSharingWindow struct{ Window int }
)

// errNoClient says why a share makes no link: the build has no web
// client for the relay to serve.
var errNoClient = errors.New("this build of kakel has no web client")

// windowShare is the share of window win made by Share this window…
// and still as it made it (madeForAWindow), or "" for none. A share
// of the window set up by hand is never turned on by Share this
// window…: its code, or the people it lets in without asking, were
// the user's choice for that share, not for a link.
func (a *app) windowShare(win int) string {
	if a.settings == nil {
		return ""
	}
	id := strconv.Itoa(win)
	for _, sh := range a.settings.Shares() {
		if !madeForAWindow(sh) {
			continue
		}
		if it := sh.What.Items[0]; it.Live() && it.ID == id {
			return sh.ID
		}
	}
	return ""
}

// madeForAWindow reports whether share sh is one Share this window…
// made and nobody changed since by hand (settings.Share.ForWindow):
// one window, with links on, other than Everything and the agent
// shares. Only such a share is turned off when its window closes for
// good, and taken again for another window. A share set up by hand is
// never: its code, or the people it lets in, would reach a window
// they were never given.
func madeForAWindow(sh settings.Share) bool {
	return sh.ForWindow && sh.ID != settings.EverythingID && !sh.ForAgent() && sh.Who.Links &&
		len(sh.What.Items) == 1 && sh.What.Items[0].Kind == settings.ItemWindow
}

// changedByHand reports whether a change from was to now changes who
// share lets in, or what it gives: a share Share this window… made is
// the user's own from then on.
func changedByHand(was, now settings.Share) bool {
	if was.What.Everything != now.What.Everything || len(was.What.Items) != len(now.What.Items) {
		return true
	}
	for i, it := range was.What.Items {
		n := now.What.Items[i]
		if it.Kind != n.Kind || it.ID != n.ID || it.Path != n.Path || it.Machine != n.Machine {
			return true
		}
	}
	w, n := was.Who, now.Who
	return w.AllPeople != n.AllPeople || w.Links != n.Links || w.Code != n.Code || w.Ask != n.Ask ||
		!slices.Equal(w.People, n.People)
}

// keepMarkUnlessChanged leaves share sh marked as made by Share this
// window… only while the change from was leaves who and what as they
// were.
func keepMarkUnlessChanged(was settings.Share, sh *settings.Share) {
	if sh.ForWindow && changedByHand(was, *sh) {
		sh.ForWindow = false
		log.Printf("share %q is the user's own now: who it lets in or what it gives changed", sh.Name)
	}
}

// givesNothingEver reports whether share sh gives nothing now and never
// can again: each of its things is a window or pane that closed, or one
// of an earlier run of kakel, and none can be found again by a layout.
func givesNothingEver(sh settings.Share) bool {
	if sh.What.Everything || len(sh.What.Items) == 0 || sh.ID == settings.EverythingID || sh.ForAgent() {
		return false
	}
	return !slices.ContainsFunc(sh.What.Items, func(it settings.ShareItem) bool {
		return !it.Picked() || !it.Gone || it.Lasts()
	})
}

// deadWindowShare is a share Share this window… made for a window that
// is gone and cannot come back, to be taken for another window, or ""
// for none. The one that was on last comes first. One that anybody is
// in, or waiting at, is never taken: they would find themselves in a
// window nobody gave them.
func (a *app) deadWindowShare() string {
	if a.settings == nil {
		return ""
	}
	found := ""
	for _, sh := range a.settings.Shares() {
		if !madeForAWindow(sh) || !givesNothingEver(sh) || a.someoneAt(sh.ID) {
			continue
		}
		if sh.On {
			return sh.ID
		}
		if found == "" {
			found = sh.ID
		}
	}
	return found
}

// takeWindowShare points share id, made for a window gone for good, at
// window win, keeping all else it has: who may come in and what they
// may do. Nobody is in it, so a made-up name frozen for the old window
// follows the new one again; a typed name stays.
func (a *app) takeWindowShare(id string, win int) error {
	if err := a.changeShare(id, false, func(sh *settings.Share) {
		sh.What.Items[0] = settings.ShareItem{Kind: settings.ItemWindow, ID: strconv.Itoa(win),
			Grows: sh.What.Items[0].Grows, May: sh.What.Items[0].May}
	}); err != nil {
		return err
	}
	if !a.someoneLetIn(id) {
		a.keep("the share's name", a.settings.UnfreezeShareName(id))
	}
	a.nameShares(a.st.Sharing.People)
	log.Printf("share %q taken again, for window %d: its window had closed", a.shareName(id), win)
	return nil
}

// shareThisWindow makes a share of window win, or takes the one there
// is, turns it on, makes a link to it and shows its page. A share that
// cannot be on yet, with no relay on the list, is made and shown, its
// page saying what it needs.
func (a *app) shareThisWindow(win int) error {
	if a.settings == nil {
		return errNoSettings
	}
	w := a.winByID(win)
	if w == nil || w.gone || a.gone {
		return errors.New("the window is closed")
	}
	id := a.windowShare(win)
	if id == "" {
		// A share made for a window that closed for good is taken again,
		// rather than leave one more behind that gives nothing.
		if id = a.deadWindowShare(); id != "" {
			if err := a.takeWindowShare(id, win); err != nil {
				return err
			}
		}
	}
	if id == "" {
		relayID := ""
		if r, ok := a.settings.DefaultRelay(); ok {
			relayID = r.ID
		}
		sh, err := a.settings.AddShare("", relayID)
		if err != nil {
			return err
		}
		id = sh.ID
		if err := a.settings.EditShare(id, func(sh *settings.Share) {
			sh.What = settings.ShareWhat{Items: []settings.ShareItem{{Kind: settings.ItemWindow, ID: strconv.Itoa(win), Grows: true}}}
			sh.May = settings.ShareMay{Type: true}
			sh.ForWindow = true
			a.stampPicks(sh.What.Items)
		}); err != nil {
			return err
		}
		a.nameShares(a.st.Sharing.People)
		log.Printf("share %q added, of a window", a.shareName(id))
	}
	row := SharingRowShare + id
	if a.paneOf(KindSharing) == "" && a.cur == w && a.openWindow != nil {
		// Opened in the window shared, the Sharing pane would be the
		// guests' too, and take the window's keyboard: it opens in a
		// window of its own.
		a.newWindow(func() { a.showSharingPane(row) })
	} else {
		a.showSharingPane(row)
	}
	sh, _ := a.settings.Share(id)
	if shareCannot(sh) != "" {
		// Its page says what it needs.
		return nil
	}
	if !sh.On {
		if err := a.turnShare(id, true); err != nil {
			return err
		}
	}
	return a.newShareLink(id)
}

// stopSharingWindow turns off every share that gives window win: off is
// a pause, so each keeps all it has, to be turned on again.
func (a *app) stopSharingWindow(win int) {
	var names []string
	var errs []error
	for _, sh := range a.liveShares() {
		if !givesWindow(sh, win) {
			continue
		}
		names = append(names, sh.Name)
		errs = append(errs, a.turnShare(sh.ID, false))
	}
	if err := errors.Join(errs...); err != nil {
		a.failed("Couldn't stop sharing the window", reason(err))
		return
	}
	if len(names) == 0 {
		a.worked("This window is not shared", "", "")
		return
	}
	said := " is off. Turn it on again in Sharing."
	if len(names) > 1 {
		said = " are off. Turn them on again in Sharing."
	}
	a.worked("Sharing stopped", words.UpperFirst(listOf(quoteAll(names)))+said, "")
}

// quoteAll is names, each in quotes, as written: a name with quotes in
// it keeps them, with no backslash.
func quoteAll(names []string) []string {
	out := make([]string, len(names))
	for i, n := range names {
		out[i] = `"` + n + `"`
	}
	return out
}

// givesWindow reports whether share sh gives window win whole.
func givesWindow(sh settings.Share, win int) bool {
	id := strconv.Itoa(win)
	return slices.ContainsFunc(sh.What.Items, func(it settings.ShareItem) bool {
		return it.Kind == settings.ItemWindow && it.Live() && it.ID == id
	})
}

// guestsOfWindow counts the people in, or asking to come in to, the
// shares that reach a pane of window w: closing it ends what they see.
func (a *app) guestsOfWindow(w *ownWin) int {
	in := map[string]bool{}
	for _, p := range a.panesIn(w) {
		in[p.ID] = true
	}
	n := 0
	for _, c := range a.shares.clients {
		sc := c.Scope()
		if sc == nil || slices.ContainsFunc(sc.Panes, func(id string) bool { return in[id] }) {
			n++
		}
	}
	return n
}

// PaneGuests is what a pane shows of the guests of the shares: a ring
// round it while one sees it, the names of those in it, and of those
// whose screens set its size.
type PaneGuests struct {
	Sees  bool
	In    []string
	Sized []string
}

// paneGuests is, by pane, what each pane shows of the guests of the
// shares: those let in, and not those of remote access, who use the
// whole computer.
func (a *app) paneGuests() map[string]PaneGuests {
	srv := a.shares.server
	if srv == nil || len(a.shares.clients) == 0 {
		return nil
	}
	out := map[string]PaneGuests{}
	for _, c := range a.shares.clients {
		if c.Waiting() {
			continue
		}
		name := visitorName(c)
		shown, known := c.Shown()
		if !known {
			if sc := c.Scope(); sc != nil {
				shown = sc.Panes
			}
		}
		for _, id := range shown {
			g := out[id]
			g.Sees = true
			out[id] = g
		}
		in, follows := c.In()
		if follows {
			in = a.st.Focus
		}
		if in != "" && (c.Scope() == nil || slices.Contains(c.Scope().Panes, in)) {
			g := out[in]
			g.Sees, g.In = true, append(g.In, name)
			out[in] = g
		}
	}
	for id, by := range srv.SizedBy() {
		if t := a.terminal(id); t == nil || t.Watched() > 0 {
			continue
		}
		if i := slices.Index(a.shares.clients, by); i >= 0 {
			g := out[id]
			g.Sized = append(g.Sized, visitorName(by))
			out[id] = g
		}
	}
	return out
}

// bundle is the web client the relay serves at a share's place, and its
// signature: this build's, or a test's.
func (s *shareRuns) bundle() (zipped, sig []byte, ok bool) {
	if s.client != nil {
		return s.client()
	}
	return webbundle.Bundle()
}

// hasClient reports whether there is a web client to serve.
func (s *shareRuns) hasClient() bool {
	_, _, ok := s.bundle()
	return ok
}

// sharedTitle is what a guest is told a terminal is called. A command's
// is its command line, which may hold a password, and so may be the title
// of a pane on another kakel, unless that says it is a shell's. A name
// the user gave is told.
func sharedTitle(p Pane) string {
	switch {
	case p.Named:
	case p.Command:
		return "Command"
	case p.MaybeCommand:
		return "Terminal"
	}
	return oneLine(p.Title)
}

// sharedPicture names a pane's image: a terminal in another kakel shows
// that kakel's, as its tab does.
func (a *app) sharedPicture(p Pane) string {
	if p.Kind == KindTerminal && p.Machine != "" && a.machines.IsWindow(p.Machine) {
		return "window"
	}
	return p.Picture()
}

// kindWord is what a guest is told of a pane that is not a terminal.
func kindWord(kind string) string {
	switch kind {
	case KindFileManager:
		return "Files"
	case KindReader:
		return "Reader"
	case KindLog:
		return "Log"
	case KindTunnel:
		return "Tunnel"
	case KindSecrets:
		return "Secrets"
	case KindSettings, KindMachine:
		return "Settings"
	case KindSharing:
		return "Sharing"
	case KindThemeEditor:
		return "Theme"
	case KindJobs:
		return "Jobs"
	case KindCopies:
		return "Copies"
	case KindLayouts:
		return "Layouts"
	case KindServers:
		return "Machines"
	case KindChooser:
		return "Split"
	}
	return "Pane"
}

// sharedTheme is the theme on now as it is sent, nil for none.
func (a *app) sharedTheme() []byte {
	i := slices.IndexFunc(a.themes, func(t look.Themed) bool { return t.Name == a.st.Theme })
	if i < 0 {
		return nil
	}
	raw, err := guestlook.Theme{Look: a.themes[i], FontSize: a.st.FontSize, Font: a.st.Font.Name}.Bytes()
	if err != nil {
		log.Printf("a share's theme: %v", err)
	}
	return raw
}

// ownName is what a guest is told the host is called: the user's name,
// or else this machine's.
func (a *app) ownName() string {
	if a.shares.name == "" {
		a.shares.name = findOwnName()
	}
	return a.shares.name
}

func findOwnName() string {
	if runtime.GOOS == "windows" {
		// Its full name is asked of the domain, which takes its time.
		if name := oneLine(os.Getenv("USERNAME")); name != "" {
			return name
		}
	} else if u, err := user.Current(); err == nil {
		full, _, _ := strings.Cut(u.Name, ",")
		for _, name := range []string{full, u.Username} {
			if name = oneLine(name); name != "" {
				return name
			}
		}
	}
	if host, err := os.Hostname(); err == nil && host != "" {
		return host
	}
	return "Somebody"
}
