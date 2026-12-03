package guestview

import (
	"context"

	"github.com/pkg/sftp"

	"github.com/marrasen/kakel/guestconn"
	"github.com/marrasen/kakel/look"
	"github.com/marrasen/kakel/screen"
	"github.com/marrasen/kakel/session"
)

// Session is a guest's end of a connection to its host, as
// guestconn.Session is.
type Session interface {
	View() guestconn.View
	Changed() <-chan struct{}
	Done() <-chan struct{}
	Err() error
	Join(ctx context.Context, name, about string) error
	// Pane opens a pane the window shows, by its ID.
	Pane(ctx context.Context, id string) (session.ScreenReader, error)
	// Files opens the share's folder, as guestconn.Session.Files does.
	Files(ctx context.Context) (*sftp.Client, error)
	// Follow and Focus say where the guest is: following the host, or in
	// a pane it picked.
	Follow()
	Focus(id string)
	// Shown says which panes are on the page.
	Shown(ids []string)
	Leave()
	Close() error
}

// Dialed is s as a Session.
func Dialed(s *guestconn.Session) Session { return dialed{s} }

type dialed struct{ *guestconn.Session }

func (d dialed) Pane(ctx context.Context, id string) (session.ScreenReader, error) {
	p, err := d.Session.Pane(ctx, id)
	if err != nil {
		// Not a nil pane in an interface that is not nil.
		return nil, err
	}
	return p, nil
}

// Keep is what a tab keeps of its share, so that a reload comes back as
// the same guest.
type Keep interface {
	// Load is the key the tab has joined with, if it kept one.
	Load() (guestconn.Key, bool)
	// Save keeps the key. Where it cannot, a reload does not come back.
	Save(key guestconn.Key)
	// Joined says the link is used up, so a tab that kept the key needs
	// nothing more of its address. It may be said more than once.
	Joined()
	// Clear forgets the key, in the tab and past it.
	Clear()
	// Lasting keeps the key past the tab, for the link opened again in
	// another tab of the browser to come back in with, or no longer.
	Lasting(on bool)
}

// Config is what the page is made with.
type Config struct {
	// Broken says the link is not whole, so there is nothing to join, and
	// Ended that it is not as this tab has been to its end.
	Broken, Ended bool

	// Dial reaches the host, as the guest with key. Its error is a
	// relay.Refused or what guestconn.Dial says, as errors.As and errors.Is
	// find them, and any other one is worth another try.
	Dial func(ctx context.Context, key guestconn.Key) (Session, error)

	// Keep is what the tab keeps of the share.
	Keep Keep

	// Name is what the guest called itself last, and SaveName keeps what
	// it calls itself now. About is the browser and the system.
	Name     string
	SaveName func(name string)
	About    string

	// TextSize is the size of the terminals' text the guest chose last, 0
	// for none, and SaveTextSize keeps the size chosen now, on the device.
	TextSize     float32
	SaveTextSize func(size float32)

	// Wake has word when a connection that was lost may be back, as when
	// the machine wakes or the network returns.
	Wake <-chan struct{}

	// Theme is what the page is drawn in until the host's is known, and
	// the window is opened in. Still has the host's animate nothing, as
	// the guest asked of the system.
	Theme look.Themed
	Still bool
	// OwnMotion has the host's themes move as Theme does, at its
	// theme.Scale: for a program whose other windows share the one speed
	// of animation that a theme sets, as kakel's do.
	OwnMotion bool

	// CanFill says the page can fill the screen, Mac that its keys are a
	// Mac's, and Touch that a finger is what it is mostly worked with.
	CanFill, Mac, Touch bool

	// Shells, when set, is where the window's terminals are held, for a
	// test to read.
	Shells *screen.Shells

	// FilesPrefs is the file the Files panes keep their settings in: none
	// in a browser, where they last as long as the page, and a file of
	// its own in a test.
	FilesPrefs string

	// OpenInBrowser opens the link in the system's browser, where the
	// page at the end offers it: in kakel's own window, for a host whose
	// kakel speaks another protocol. Nil in a browser, which never
	// offers it.
	OpenInBrowser func()

	// OpenInKakel hands the link, secret and all, to kakel installed on
	// this machine, as the join page's Open in kakel asks, and calls
	// heard once with what came of it: HandedOpened where the page went
	// out of sight, as it does when kakel takes the link, HandedUnsure
	// where it lost the keyboard and got it back, as to a browser's
	// question, and HandedMissing where nothing happened. It is set in a
	// browser on a desktop that kakel runs on. Elsewhere it is nil, as in
	// kakel's own window, and the page never offers it.
	OpenInKakel func(heard func(Handed))

	// Relay is the relay the page connects through, which the join page
	// names: in kakel's own window, which has no address bar to show it.
	// KeyboardWaits has the join page's name field take the keyboard
	// only once it is clicked, for a link that came from outside, so that
	// an Enter meant for something else joins nobody.
	Relay         string
	KeyboardWaits bool

	// Drawn is called as the first frame is drawn, and OnState with each
	// state the page is to show. OnShown is called in the window once it
	// shows one.
	Drawn   func()
	OnState func(State)
	OnShown func(State)
}

// inKakel reports whether the page is in kakel's own window, and not in a
// browser: only there can it open the link in one.
func (c Config) inKakel() bool { return c.OpenInBrowser != nil }
