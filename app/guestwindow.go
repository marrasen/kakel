package app

import (
	"context"
	"errors"
	"log"
	"net"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/marrasen/gunim"
	"github.com/marrasen/gunim/theme"

	"github.com/marrasen/kakel/conf"
	"github.com/marrasen/kakel/guestconn"
	"github.com/marrasen/kakel/guestview"
	"github.com/marrasen/kakel/internal/build"
	"github.com/marrasen/kakel/look"
	"github.com/marrasen/kakel/relay"
)

// The windows kakel is a guest in: a link to a window another kakel
// shares opens here in a window of its own, with the page guestview
// draws, as a browser opens it. The guest has what the browser's has and
// no more: the host decides all of it. Its terminals act on nothing of
// this machine's, as guestview has them, but for copying and pasting by
// hand, with this machine's clipboard.

// GuestOpener opens a top-level window as o says, for the page of a
// window kakel joins as a guest.
type GuestOpener func(o gunim.WindowOptions) (*gunim.Window, error)

// JoinShare opens the shared window Link is a link to, in a window of its
// own, to join as a guest.
type JoinShare struct {
	Link string
	// Outside says the link came from outside kakel, on the command line,
	// as from a web page: the page names the relay, and its name field
	// takes the keyboard only once clicked, so a stray Enter joins nobody.
	Outside bool
}

// errNotShareLink says what was given to join with is no whole link to a
// shared window. It says nothing of what it was.
var errNotShareLink = errors.New("invalid link to a shared window")

// ShareLinkOf reads s as a link to a shared window with its secret, the
// only kind a guest joins with. The error says nothing of s.
func ShareLinkOf(s string) (relay.ShareLink, guestconn.Secret, error) {
	l, err := relay.ParseShareLink(s)
	if err != nil || l.Secret == "" {
		return relay.ShareLink{}, guestconn.Secret{}, errNotShareLink
	}
	secret, err := guestconn.ParseSecret(l.Secret)
	if err != nil {
		return relay.ShareLink{}, guestconn.Secret{}, errNotShareLink
	}
	return l, secret, nil
}

// IsShareLink reports whether s is a link to a shared window that kakel
// can join as a guest.
func IsShareLink(s string) bool {
	_, _, err := ShareLinkOf(s)
	return err == nil
}

// guestWin is a window kakel is a guest in.
type guestWin struct {
	// link is the share's, without its secret.
	link relay.ShareLink
	c    gunim.Client
	// stop closes the window, as kakel leaves.
	stop context.CancelFunc
}

// guestKey is what the windows kakel is a guest in are told apart by:
// the relay, and the share's ID there.
func guestKey(l relay.ShareLink) string { return l.Host() + "/" + l.ID }

// joinShare opens the shared window link is a link to, in a window of its
// own, or brings the one open on it to the front.
func (a *app) joinShare(in JoinShare) error {
	l, secret, err := ShareLinkOf(in.Link)
	if err != nil {
		return err
	}
	at := guestKey(l)
	if g := a.guests[at]; g != nil {
		g.c.ToFront()
		return nil
	}
	if a.openGuest == nil {
		return errors.New("this kakel cannot open a window for it")
	}
	th := a.ownThemed()
	w, err := a.openGuest(gunim.WindowOptions{
		Title: ProgramName, Size: a.opts.WindowSize(), Theme: guestview.Own(th.Theme, false),
		// Closing it leaves the share, asked first as Leave is.
		AskToClose: guestview.CloseAsked{},
		// Files drag from its Files panes while another window is in
		// front, as from kakel's own windows.
		DragFromBehind: true,
	})
	if err != nil {
		return err
	}
	// Opened in a browser by the button for a host of another version:
	// the link whole, which is used by nobody yet.
	whole := l.String()
	l.Secret = ""
	ctx, stop := context.WithCancel(a.ctx)
	g := &guestWin{link: l, c: w.Client(), stop: stop}
	if a.guests == nil {
		a.guests = map[string]*guestWin{}
	}
	a.guests[at] = g
	cfg := a.guestConfig(l, secret, whole, th, in.Outside)
	if guestConfigured != nil {
		guestConfigured(&cfg)
	}
	// What is logged of a link is its short name and its relay: never the
	// secret, nor the key.
	log.Printf("opening the shared window %s, to join as a guest", l.Shown())
	go func() {
		if err := guestview.Run(ctx, w, cfg); err != nil {
			log.Printf("the shared window %s: %v", l.Shown(), err)
		}
		stop()
		// Closed already, unless kakel is leaving.
		g.c.Leave()
		a.later(func() {
			if a.guests[at] == g {
				delete(a.guests, at)
			}
		})
	}()
	return nil
}

// guestConfigured, when set, sees each guest page's Config before the
// page is made: for a test to follow it.
var guestConfigured func(*guestview.Config)

// guestConfig is what the page of the share l is made with, joined with
// secret: as a browser's, from this machine, in the user's own theme th
// until the host's arrives. outside says the link came from outside kakel.
func (a *app) guestConfig(l relay.ShareLink, secret guestconn.Secret, whole string, th look.Themed, outside bool) guestview.Config {
	k := newGuestKeep(guestKeepDir(), l.Host(), l.ID, secret)
	d := a.relayDialer("", nil)
	return guestview.Config{
		Dial: func(ctx context.Context, key guestconn.Key) (guestview.Session, error) {
			reach := func(ctx context.Context) (net.Conn, error) { return relay.JoinShare(ctx, l, d) }
			s, err := guestconn.Dial(ctx, reach, guestconn.Options{Secret: secret, Key: key, Lasting: k.fromLasting.Load()})
			if err != nil {
				return nil, err
			}
			return guestview.Dialed(s), nil
		},
		Keep:     k,
		Name:     a.guestName(),
		SaveName: a.saveGuestName,
		About:    GuestAbout(),
		// The user's own look, moving as the user has kakel's windows move:
		// the host's look comes at that speed too, since the speed is the
		// whole program's.
		Theme: th, Still: theme.Scale.In(th.Theme) == 0, OwnMotion: true,
		FilesPrefs: guestFilesPrefs(),
		// Where the page connects, which the join page says, and the name
		// field's keyboard waits for a click for a link from outside.
		Relay: l.Host(), KeyboardWaits: outside,
		OpenInBrowser: func() {
			if err := openInBrowser(whole); err != nil {
				// Its error names the link, secret and all.
				log.Printf("couldn't open the shared window %s in the browser", l.Shown())
			}
		},
	}
}

// ownThemed is the theme kakel's windows are drawn in now.
func (a *app) ownThemed() look.Themed {
	for _, t := range a.themes {
		if t.Name == a.st.Theme {
			return t
		}
	}
	if len(a.themes) > 0 {
		return a.themes[0]
	}
	return look.Themed{}
}

// guestName is what the user called itself as it last joined a shared
// window, or else the name it shares its own windows under.
func (a *app) guestName() string {
	if a.settings != nil {
		if n := a.settings.GuestName(); n != "" {
			return n
		}
		if n := a.settings.ShareLink().Name; n != "" {
			return n
		}
	}
	return a.ownName()
}

// saveGuestName keeps what the user calls itself as a guest. It is
// called from the page's goroutine.
func (a *app) saveGuestName(name string) {
	if a.settings == nil {
		return
	}
	if err := a.settings.PutGuestName(oneLine(name)); err != nil {
		log.Printf("couldn't save the name to join shared windows with: %v", err)
	}
}

// GuestAbout is what a host is told of kakel as its guest: kakel, its
// version, and the system, as "kakel v0.12.2 on Windows".
func GuestAbout() string {
	system := map[string]string{"windows": "Windows", "linux": "Linux", "darwin": "macOS", "freebsd": "FreeBSD"}[runtime.GOOS]
	if system == "" {
		system = runtime.GOOS
	}
	return build.Name + " " + build.Version() + " on " + system
}

// guestKeepDir is the folder a guest's keys are kept in, readable by the
// user alone, or "" where there is none.
func guestKeepDir() string {
	dir, err := conf.Private()
	if err != nil {
		return ""
	}
	return dir
}

// guestFilesPrefs is the file the guest windows' Files panes keep their
// settings in: their own, apart from kakel's file manager's.
func guestFilesPrefs() string {
	dir, err := conf.Dir()
	if err != nil {
		return ""
	}
	return filepath.Join(dir, "guest-files.json")
}

// guestWindowsOpen says, for Exit to ask, how many windows kakel is a
// guest in.
func (a *app) guestWindowsOpen() int { return len(a.guests) }

// closeGuests closes every window kakel is a guest in, as kakel leaves:
// the host waits for a guest that is away as for one whose connection
// was lost, and the link opened again comes back in where it may.
func (a *app) closeGuests() {
	for _, g := range a.guests {
		g.stop()
	}
}

// joinArg is the link to join with that -join names, or a bare share
// link on the command line: a share link, or a kakel link with one in
// it, kakel://join?link=…, as the system starts kakel with. Only a share
// link with its secret is taken, and the error says nothing of what was
// given. A kakel link opens the page that asks for a name, as the share
// link in it does: it never joins by itself.
func joinArg(s string) (string, error) {
	s = strings.TrimSpace(s)
	if isKakelLink(s) {
		l, err := relay.ParseKakelLink(s)
		if err != nil {
			return "", errNotShareLink
		}
		s = l.String()
	}
	if _, _, err := ShareLinkOf(s); err != nil {
		return "", err
	}
	return s, nil
}

// isKakelLink reports whether s is written as a kakel link, kakel:….
func isKakelLink(s string) bool {
	n := len(relay.KakelScheme) + 1
	return len(s) >= n && strings.EqualFold(s[:n], relay.KakelScheme+":")
}
