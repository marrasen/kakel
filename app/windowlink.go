package app

import (
	"context"
	"errors"
	"fmt"
	"log"
	"maps"
	"os"
	"os/user"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/marrasen/gunim/widget/dock"

	"github.com/marrasen/kakel/guestconn"
	"github.com/marrasen/kakel/guestlook"
	"github.com/marrasen/kakel/linkhost"
	"github.com/marrasen/kakel/look"
	"github.com/marrasen/kakel/machines"
	"github.com/marrasen/kakel/relay"
	"github.com/marrasen/kakel/serve"
	"github.com/marrasen/kakel/settings"
	"github.com/marrasen/kakel/termview"
	"github.com/marrasen/kakel/ui"
	uiterm "github.com/marrasen/kakel/ui/term"
	"github.com/marrasen/kakel/vt"
	"github.com/marrasen/kakel/webbundle"
	"github.com/marrasen/kakel/words"
)

// Sharing a window with a link: somebody with a web browser and no kakel
// opens the link, asks to come in, and works in the terminals of that
// one window. The link goes through a relay, which serves the web page,
// and package guest is what the two ends say to each other.
//
// What a guest is shown follows the layout, which says what window a
// pane stands in. tellLinks tells the shares of it each time the program
// publishes its state, before any window shows it, and as a theme is
// picked, before the terminals have its colours. Only terminals are
// shown. Of any other pane the guest is told its kind, and not its
// title, which may be a path, a server or a secret's name.

// WindowLink is one share of a window, as the windows show it.
type WindowLink struct {
	ID string
	// Window is the window shared.
	Window int
	// Link is what the guest opens, while nobody has and the relay has
	// been reached.
	Link string
	// CanType says the guest may type, or may as it is let in.
	CanType bool
	// ForGuest says the guest's page sets the size of the terminals it
	// shows, and Sizes are the panes whose programs have that size now.
	ForGuest bool
	Sizes    []string
	Stands   LinkStands
	// Trouble is why the relay is not reached, while it is not.
	Trouble string
	// Over is how the share ended, in a few words.
	Over string
	// Until is when what it stands at ends by itself, if it does: the
	// link's expiry, the end of asking, or of waiting for a guest away.
	Until time.Time
	// Guest is what the guest calls itself, From the address it came
	// from and About the browser it says it has.
	Guest, From, About string
	// Since is when the guest was let in.
	Since time.Time
	// In is the pane the guest is in, TypedIn the one it last typed in,
	// and TypedAt when. Follows says the guest follows the host, so In is
	// the host's own pane, where that is shared.
	In, TypedIn string
	TypedAt     time.Time
	Follows     bool
	// Relay is the relay's machine.
	Relay string
	// Files is what the guest may do with Folder, the folder shared, ""
	// for none.
	Files  guestconn.FilesMay
	Folder string
	// AwayFor is how long the share is kept for a guest whose connection
	// is lost, guestconn.AwayForever until it is stopped, and AwaySince when
	// the guest's was, while it is away.
	AwayFor   time.Duration
	AwaySince time.Time
	// Lasting says the guest may come back from another tab of the same
	// browser, as the link is opened again there. Unsigned says the relay
	// takes pages kakel did not sign, and so it may not.
	Lasting, Unsigned bool
}

// Live reports whether the share goes on.
func (l WindowLink) Live() bool { return l.Stands != LinkEnded }

// GuestIn reports whether a guest has been let in, here or away.
func (l WindowLink) GuestIn() bool { return l.Stands == LinkIn || l.Stands == LinkAway }

// LinkStands is how far a share has come.
type LinkStands uint8

// How far a share has come.
const (
	// LinkReaching is a relay being asked what it can do.
	LinkReaching LinkStands = iota
	// LinkSending is the web client on its way to the relay.
	LinkSending
	// LinkWaiting is a link nobody has opened.
	LinkWaiting
	// LinkAsking is a guest the host is asked about.
	LinkAsking
	// LinkIn is a guest who is in the window, and LinkAway one who was,
	// and may come back.
	LinkIn
	LinkAway
	// LinkEnded is the end of it.
	LinkEnded
)

// LinkSetup is what a window is shared with, as the dialog offers it.
type LinkSetup struct {
	// Name is what the guest is told the host is called.
	Name string
	// Watch says the guest only watches, and ForGuest that its page sets
	// the size of the terminals.
	Watch, ForGuest bool
	// AwayFor is how long a share is kept for a guest who is away, one of
	// LinkAwayFors, and Lasting that the guest may come back from another
	// tab.
	AwayFor time.Duration
	Lasting bool
	// RelayID is the relay it goes through, by its id on the relay list,
	// and RelayVia the saved server that is reached through for links,
	// empty for this machine.
	RelayID  string
	RelayVia machines.ID
	// NoClient says this build has no web client to share with.
	NoClient bool
	// Tries counts the times a window was asked to be shared, which
	// worked or did not, for the dialog that asked to hear how it went.
	Tries uint64
	// Folders are the folders the next share of each window starts with,
	// by window, and Chosen those of them the user chose with Choose….
	Folders, Chosen map[int]string
}

// Intents for sharing a window with a link.
type (
	// ShareWindow makes a link to Window, and keeps what it was made
	// with for the next.
	ShareWindow struct {
		Window            int
		Name              string
		CanType, ForGuest bool
		Relay             RelayPick
		// Files is what the guest may do with Folder.
		Files  guestconn.FilesMay
		Folder string
		// AwayFor is how long the share is kept for a guest who is away,
		// and Lasting says it may come back from another tab.
		AwayFor time.Duration
		Lasting bool
	}
	// StopLink ends one share, and StopLinks every share of a window, or
	// of every window for 0.
	StopLink  struct{ ID string }
	StopLinks struct{ Window int }
	// CopyLink copies a link nobody has opened yet.
	CopyLink struct{ ID string }
	// SetLinkMay sets whether a guest may type.
	SetLinkMay struct {
		ID      string
		CanType bool
	}
	// SetLinkSize sets whether the guest's page sets the size of the
	// terminals it shows, or this window does.
	SetLinkSize struct {
		ID       string
		ForGuest bool
	}
	// SetLinkAway sets how long a share is kept for a guest whose
	// connection is lost: one of LinkAwayFors.
	SetLinkAway struct {
		ID      string
		AwayFor time.Duration
	}
	// SetLinkLasting sets whether a share's guest may come back from
	// another tab of the same browser.
	SetLinkLasting struct {
		ID string
		On bool
	}
	// AnswerGuest lets a guest who asks in, or refuses it.
	AnswerGuest struct {
		ID             string
		Allow, CanType bool
	}
	// GuestUnseen says a guest asks where no kakel window has the
	// keyboard, for the user to be told outside them.
	GuestUnseen struct{ ID string }
	// ClearLinks takes away the shares of a window that have ended.
	ClearLinks struct{ Window int }
	// SetLinkSetup sets what windows are shared with from now on.
	SetLinkSetup struct {
		Name            string
		Watch, ForGuest bool
		AwayFor         time.Duration
		Lasting         bool
		// Relay is the relay picked, or none when both its ID and URL are
		// empty.
		Relay RelayPick
	}
)

// LinkAwayFors are how long a share may be kept for a guest whose
// connection is lost: the time a guest is kept by default, a working day,
// and until the share is stopped.
var LinkAwayFors = []time.Duration{guestconn.AwayFor, 8 * time.Hour, guestconn.AwayForever}

// linkAwayFor is one of LinkAwayFors: the one asked for, or the first.
func linkAwayFor(d time.Duration) time.Duration {
	if d < 0 {
		return guestconn.AwayForever
	}
	if slices.Contains(LinkAwayFors, d) {
		return d
	}
	return LinkAwayFors[0]
}

// couldntShare heads what is said when a window could not be shared.
const couldntShare = "Couldn't share the window"

// Why a window is not shared.
var (
	errNoClient = errors.New("this build of kakel has no web client")
	errOldRelay = errors.New("this relay needs a newer kakel to share windows")
)

// mostEnded is how many shares that have ended are listed for a window.
const mostEnded = 4

// linkShares are the program's shares of its windows.
type linkShares struct {
	all   []*windowLink
	next  int
	tries uint64
	// ending are the shares being ended, for kakel to wait for a moment
	// as it exits.
	ending sync.WaitGroup
	// byHand is the pane the user is moving now, of which nothing needs
	// to be said as it joins a shared window.
	byHand string
	// name is the user's name, once found.
	name string
	// client, when set, stands in for the web client of this build, and
	// times for how long a share waits, for a test.
	client func() (zipped, sig []byte, ok bool)
	times  linkhost.Times
	// serving is the server the links are served on.
	serving linkhost.Server
	// picked are the folders chosen for the next share of a window, by
	// window.
	picked map[int]string
	// fitted are the terminals a guest's page sets the size of, by pane,
	// at that size, and the shares whose guests set it.
	fitted map[string]fitted
}

// fitted is a terminal at the size of a guest's page.
type fitted struct {
	guestconn.Cells
	by []string
}

// bundle is the web client to share with, and its signature.
func (l *linkShares) bundle() (zipped, sig []byte, ok bool) {
	if l.client != nil {
		return l.client()
	}
	return webbundle.Bundle()
}

// hasClient reports whether there is a web client to share with.
func (l *linkShares) hasClient() bool {
	if l.client != nil {
		_, _, ok := l.client()
		return ok
	}
	return webbundle.Built()
}

// windowLink is one share of a window. All but panes is the program's
// goroutine's.
type windowLink struct {
	id       string
	win      int
	hostName string
	canType  bool
	forGuest bool
	// awayFor is how long the share is kept for a guest who is away, and
	// lasting says the guest may come back from another tab.
	awayFor time.Duration
	lasting bool
	// unsigned says the relay takes pages kakel did not sign: any page it
	// serves could read a key kept past the guest's tab, so none is.
	unsigned bool
	client   relay.Client
	// ctx ends with the share.
	ctx  context.Context
	stop context.CancelFunc
	// host and ln are the share and its place on the relay, once the
	// relay has the web client, and link what the guest opens.
	host *linkhost.Host
	ln   *relay.ShareListener
	link relay.ShareLink
	// reached says the relay has the share now, and was that it has had
	// it; troubled that a failure to reach it has been shown since.
	reached, was, troubled bool
	trouble                string
	stands                 LinkStands
	over                   string
	status                 linkhost.Status
	since                  time.Time
	// answer takes the answer about a guest who asks, nil with none.
	answer chan bool
	// told is the state last published, and unsaid the failure to last
	// shown.
	told   guestconn.State
	tells  int
	unsaid string
	// seen are the terminals in told, by pane, as of the last time those
	// that joined were said.
	seen map[string]bool
	// files is what the guest may do with folder, and filesLog writes
	// what it does there.
	files    guestconn.FilesMay
	folder   string
	filesLog *filesLog
	// folders counts the folders shared, and counted is the last.
	folders uint32
	counted string

	// mu guards panes, the terminals the guest may be shown, by pane,
	// which the share's goroutines read.
	mu    sync.Mutex
	panes map[string]serve.PaneSource
}

// open is the pane a guest asks to be shown. It runs on a goroutine of
// the share's.
func (l *windowLink) open(id string) (serve.PaneSource, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if p := l.panes[id]; p != nil {
		return p, nil
	}
	return nil, guestconn.ErrNotShared
}

// setPanes says which terminals the guest may be shown from now on.
func (l *windowLink) setPanes(panes map[string]serve.PaneSource) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.panes = panes
}

// linkByID is the share with id, or nil.
func (a *app) linkByID(id string) *windowLink {
	for _, l := range a.links.all {
		if l.id == id {
			return l
		}
	}
	return nil
}

// shareWindow makes a link to a window. The relay is reached, and given
// the web client if it needs it, on a goroutine of its own.
func (a *app) shareWindow(in ShareWindow) error {
	a.links.tries++
	w := a.winByID(in.Window)
	if w == nil || w.gone || a.gone {
		return errors.New("the window is closed")
	}
	if !a.links.hasClient() {
		return errNoClient
	}
	r, url, err := a.pickedRelay(in.Relay)
	if err != nil {
		return err
	}
	via := in.Relay.Via
	name := oneLine(in.Name)
	if name == "" {
		name = a.ownName()
	}
	if a.settings != nil {
		a.keep("what windows are shared with", a.settings.PutShareLink(settings.ShareLink{
			Name: name, Watch: !in.CanType, ForGuest: in.ForGuest, AwayMinutes: awayMinutes(in.AwayFor), Lasting: in.Lasting,
			RelayID: r.ID, RelayVia: string(via)}))
	}
	a.links.next++
	l := &windowLink{
		id: "l" + itoa(a.links.next), win: w.id, hostName: name, canType: in.CanType, forGuest: in.ForGuest,
		awayFor: linkAwayFor(in.AwayFor), lasting: in.Lasting,
		files: filesWith(in.Files, in.Folder), folder: in.Folder, filesLog: newFilesLog(),
		client: relay.Client{Relay: url, Dialer: a.relayDialer(via, &throughRefused{again: "share the window again"})},
	}
	l.ctx, l.stop = context.WithCancel(a.ctx)
	a.links.all = append(a.links.all, l)
	log.Printf("sharing a window with a link through the relay %s", url.Host())
	go a.prepareLink(l)
	return nil
}

// prepareLink finds out whether the relay can share windows, and gives it
// the web client when it does not have it. It runs on a goroutine of its
// own.
func (a *app) prepareLink(l *windowLink) {
	zipped, sig, ok := a.links.bundle()
	if !ok {
		post(a, func() { a.linkFailed(l, errNoClient) })
		return
	}
	hash := relay.BundleHash(zipped)
	err := func() error {
		about, err := l.client.About(l.ctx)
		if err != nil {
			return err
		}
		if about.Unsigned {
			post(a, func() { a.relayUnsigned(l) })
		}
		has, err := l.client.HasBundle(l.ctx, hash)
		if err != nil || has {
			return err
		}
		post(a, func() {
			if l.stands == LinkReaching {
				l.stands = LinkSending
			}
		})
		return l.client.PutBundle(l.ctx, zipped, string(sig))
	}()
	post(a, func() {
		if err != nil {
			a.linkFailed(l, err)
			return
		}
		a.raiseLink(l, hash)
	})
}

// relayUnsigned has a share whose relay takes pages kakel did not sign
// let no guest come back from another tab.
func (a *app) relayUnsigned(l *windowLink) {
	l.unsigned = true
	if l.lasting {
		l.lasting = false
		a.tellLink(l)
		log.Printf("the relay %s takes pages kakel did not sign, so the guest can't come back from another tab", l.client.Relay.Host())
	}
}

// errUnsigned refuses a guest coming back from another tab, through a
// relay that takes pages kakel did not sign.
var errUnsigned = errors.New("this relay takes pages kakel did not sign")

// raiseLink begins the share, and registers it with the relay.
func (a *app) raiseLink(l *windowLink, hash string) {
	if l.stands == LinkEnded {
		return
	}
	cfg := linkhost.Config{Times: a.links.times, Window: l.win}
	cfg.Ask = func(ctx context.Context, r linkhost.Request) bool { return a.askAbout(ctx, l, r) }
	cfg.Open = l.open
	cfg.OnChange = func(st linkhost.Status) { post(a, func() { a.linkStatus(l, st) }) }
	cfg.OnFiles = l.filesLog.add
	host, err := a.links.serving.New(cfg)
	if err != nil {
		a.linkFailed(l, err)
		return
	}
	l.host, l.status = host, host.Status()
	a.shareFiles(l)
	id := relay.NewShareID()
	l.link, err = relay.NewShareLink(l.client.Relay, id, host.Secret().String())
	if err == nil {
		l.ln, err = relay.ListenShare(relay.ShareConfig{
			Relay: l.client.Relay, ID: id, Token: relay.NewToken(), Bundle: hash, Dialer: l.client.Dialer,
			Upload: func(ctx context.Context) error {
				zipped, sig, ok := a.links.bundle()
				if !ok {
					return errNoClient
				}
				return l.client.PutBundle(ctx, zipped, string(sig))
			},
			OnState: func(err error) { post(a, func() { a.linkReached(l, err) }) },
		})
	}
	if err != nil {
		a.linkFailed(l, err)
		return
	}
	l.stands = LinkReaching
	a.tellLink(l)
	ln := l.ln
	go func() {
		if err := host.Serve(ln); err != nil {
			log.Printf("a shared window: %v", err)
		}
	}()
}

// linkReached hears how the share's place on the relay is going.
func (a *app) linkReached(l *windowLink, err error) {
	if l.stands == LinkEnded {
		return
	}
	if err == nil {
		if l.troubled {
			// In place of what was said of it, which is so no more.
			a.postIn(l.win, Notice{Title: "Connected to the relay again", Kind: NoticeWorked, Key: "relay:" + l.id})
		}
		l.reached, l.trouble, l.troubled = true, "", false
		if l.stands == LinkReaching {
			l.stands = LinkWaiting
		}
		if !l.was {
			l.was = true
			log.Printf("the shared window is on the relay, as %s", l.link.Shown())
			a.giveLink(l, "The link is copied", "Send it to one person: it works once.")
		}
		return
	}
	why := l.reason(err)
	if why != l.trouble {
		log.Printf("couldn't reach the relay for the shared window: %s; trying again", why)
	}
	if !l.troubled {
		l.troubled = true
		a.postIn(l.win, Notice{Title: "Couldn't reach the relay", Body: reason(errors.New(why)) + "\n\nkakel keeps trying.",
			Kind: NoticeFailed, Key: "relay:" + l.id})
		a.problem()
	}
	l.reached, l.trouble = false, why
}

// reason is why a share does not go, for the user, who is told
// beside it that it is about the relay.
func (l *windowLink) reason(err error) string {
	if errors.Is(err, relay.ErrOldRelay) {
		return errOldRelay.Error()
	}
	return strings.TrimPrefix(err.Error(), "relay "+l.client.Relay.Host()+": ")
}

// linkFailed ends a share that could not begin.
func (a *app) linkFailed(l *windowLink, err error) {
	if l.stands == LinkEnded {
		return
	}
	why := reason(errors.New(l.reason(err)))
	l.trouble = why
	a.failed(couldntShare, why)
	a.problem()
	a.linkEnded(l, "could not be shared")
	a.letLinkGo(l, guestconn.ReasonStopped)
}

// giveLink puts the link on the clipboard, and says so in its window.
func (a *app) giveLink(l *windowLink, title, body string) {
	a.postIn(l.win, Notice{Title: title, Body: body, Kind: NoticeWorked, Clipboard: l.link.String()})
}

// copyLink copies a link nobody has opened.
func (a *app) copyLink(id string) error {
	l := a.linkByID(id)
	if l == nil || l.stands != LinkWaiting {
		return errors.New("the link has been opened or has ended, and works no more")
	}
	a.giveLink(l, "Link copied", "It works once.")
	return nil
}

// askAbout asks the user about a guest. It runs on a goroutine of the
// share's, and waits for the answer.
func (a *app) askAbout(ctx context.Context, l *windowLink, r linkhost.Request) bool {
	answer := make(chan bool, 1)
	post(a, func() {
		if l.stands == LinkEnded || ctx.Err() != nil {
			return
		}
		l.answer, l.stands, l.status.Guest = answer, LinkAsking, r
		log.Printf("%s asks to join the shared window", guestForLog(r))
		w := a.winByID(l.win)
		a.pingsIn(w).Calls++
		if w != nil && w != a.cur {
			// Asked in the window shared: said where the user is.
			a.post(Notice{Title: guestFirst(r.Name) + " asks to join a shared window", Kind: NoticePlain, Icon: "user-round",
				Action: "Show", On: FocusPane{Pane: a.focusIn(w)}})
		}
	})
	select {
	case allow := <-answer:
		return allow
	case <-ctx.Done():
		return false
	}
}

// guestUnseen tells the user outside kakel's windows of a guest who asks.
func (a *app) guestUnseen(id string) {
	if l := a.linkByID(id); l != nil && l.stands == LinkAsking {
		a.popUp(guestFirst(l.status.Guest.Name)+" asks to join a shared window", "kakel waits for you to allow or refuse it.")
	}
}

// answerGuest lets a guest who asks in, or refuses it. One that has gone
// meanwhile has had its answer.
func (a *app) answerGuest(in AnswerGuest) {
	l := a.linkByID(in.ID)
	if l == nil || l.answer == nil {
		return
	}
	answer := l.answer
	l.answer = nil
	what := "refused"
	if in.Allow {
		what = "let in, to watch"
		if in.CanType {
			what = "let in, to type"
		}
		l.canType = in.CanType
		// Said before it is in, so what it may do is never more than this.
		a.tellLink(l)
	}
	log.Printf("%s was %s", guestForLog(l.status.Guest), what)
	answer <- in.Allow
}

// setLinkMay sets whether a guest may type.
func (a *app) setLinkMay(in SetLinkMay) {
	l := a.linkByID(in.ID)
	if l == nil || l.stands == LinkEnded || l.canType == in.CanType {
		return
	}
	l.canType = in.CanType
	a.tellLink(l)
	if l.status.Phase == guestconn.PhaseIn {
		what := "may only watch"
		if in.CanType {
			what = "may type"
		}
		log.Printf("%s %s now", guestForLog(l.status.Guest), what)
	}
}

// setLinkSize sets whether the guest's page sets the size of what it is
// shown. Back to this window's, the terminals have its sizes again at
// once.
func (a *app) setLinkSize(in SetLinkSize) {
	l := a.linkByID(in.ID)
	if l == nil || l.stands == LinkEnded || l.forGuest == in.ForGuest {
		return
	}
	l.forGuest = in.ForGuest
	if !in.ForGuest {
		// The host's word that they are gone may come after a change back:
		// what the guest said before is not held to again.
		l.status.Sizes = nil
	}
	a.tellLink(l)
	a.fitGuests()
	if l.status.Phase == guestconn.PhaseIn {
		what := "this window"
		if in.ForGuest {
			what = "the guest's page"
		}
		log.Printf("the terminals of %s are sized for %s now", guestForLog(l.status.Guest), what)
	}
}

// setLinkAway sets how long a share is kept for a guest whose connection
// is lost. A guest away has it counted from when it went.
func (a *app) setLinkAway(in SetLinkAway) {
	l := a.linkByID(in.ID)
	d := linkAwayFor(in.AwayFor)
	if l == nil || l.stands == LinkEnded || l.awayFor == d {
		return
	}
	l.awayFor = d
	a.tellLink(l)
	log.Printf("the share is kept %s now, if %s loses the connection", awayWords(d), a.linkGuest(l))
}

// setLinkLasting sets whether a share's guest may come back from another
// tab of the same browser. Through a relay that takes pages kakel did not
// sign it may not.
func (a *app) setLinkLasting(in SetLinkLasting) error {
	l := a.linkByID(in.ID)
	if l == nil || l.stands == LinkEnded || l.lasting == in.On {
		return nil
	}
	if in.On && l.unsigned {
		return errUnsigned
	}
	l.lasting = in.On
	a.tellLink(l)
	what := "may no longer come back from another tab of its browser"
	if in.On {
		what = "may come back from another tab of its browser"
	}
	log.Printf("%s %s now", a.linkGuest(l), what)
	return nil
}

// linkGuest is a share's guest for the Window Log.
func (a *app) linkGuest(l *windowLink) string {
	if l.status.Phase == guestconn.PhaseIn {
		return guestForLog(l.status.Guest)
	}
	return "the guest of a shared window"
}

// awayWords says how long a share is kept for a guest away, for the
// Window Log.
func awayWords(d time.Duration) string {
	if d < 0 {
		return "until sharing is stopped"
	}
	return "for " + words.Duration(d)
}

// awayMinutes is how long a share is kept for a guest away as it is
// saved: in minutes, -1 until it is stopped.
func awayMinutes(d time.Duration) int {
	d = linkAwayFor(d)
	if d < 0 {
		return -1
	}
	return int(d / time.Minute)
}

// fitGuests sizes each terminal a guest's page sets the size of to what
// fits it there, and gives the others back the sizes of their windows.
//
// Two guests who both set the size of one terminal have it the smaller
// of the two, each way, as tmux does: each of them then sees all of the
// program, and the larger page has room to spare, where the other way the
// smaller page would have part of it cut off.
//
// A terminal watched by another kakel has the size that kakel gives it,
// as it did before: the guest's comes back as it stops watching.
func (a *app) fitGuests() {
	want := map[string]fitted{}
	for _, l := range a.links.all {
		if !l.forGuest || l.stands == LinkEnded || l.status.Phase != guestconn.PhaseIn {
			continue
		}
		l.mu.Lock()
		panes := l.panes
		l.mu.Unlock()
		for id, c := range l.status.Sizes {
			if panes[id] == nil {
				continue
			}
			// No smaller than the window would give it: a screen of a
			// cell rewraps all its history. And no larger than this
			// window can show.
			c = guestconn.Cells{Cols: max(c.Cols, termview.LeastCols), Rows: max(c.Rows, termview.LeastRows)}
			if t := a.terminal(id); t != nil {
				most := guestMost(t.ScreenRoom())
				c = guestconn.Cells{Cols: min(c.Cols, most.Cols), Rows: min(c.Rows, most.Rows)}
			}
			f, ok := want[id]
			if ok {
				c = guestconn.Cells{Cols: min(c.Cols, f.Cols), Rows: min(c.Rows, f.Rows)}
			}
			want[id] = fitted{c, append(f.by, l.id)}
		}
	}
	a.guestMemory(want)
	for id := range a.links.fitted {
		if _, still := want[id]; still {
			continue
		}
		delete(a.links.fitted, id)
		if t := a.terminal(id); t != nil && t.Watched() == 0 {
			t.Release()
		}
	}
	for id, f := range want {
		t := a.terminal(id)
		if t == nil || t.Watched() > 0 {
			delete(want, id)
			continue
		}
		if size := t.Size(); !t.Held() || size.Cols != f.Cols || size.Rows != f.Rows {
			t.Hold(f.Cols, f.Rows)
		}
		if size := t.Size(); size.Cols != f.Cols || size.Rows != f.Rows {
			// One whose screens come from elsewhere has their size.
			delete(want, id)
		}
	}
	a.links.fitted = want
}

// guestTimes is how many times its room in this window, each way, a
// guest's page may make a terminal, and guestLeast the size it may make
// any. This window draws the program in the room it has, so a terminal
// three times its room has text a third of its size here: past that,
// somebody sharing would not read what the guest runs. A history is
// kept at a terminal's width, so it holds memory to some times what the
// window's own terminals take. A small pane still lets a laptop's page
// have its fill.
const (
	guestTimes                     = 3
	guestLeastCols, guestLeastRows = 160, 50
)

// guestKept is how many lines of history a terminal keeps, each at the
// terminal's width, and guestMemoryTimes how many times what its
// terminals' widths take in this window the guests' pages may have them
// take, all of them together: a terminal of 400 columns and 3 rows holds
// as much as one of 400 by 5,000. At least what one pane of a laptop's
// page takes is allowed.
const (
	guestKept        = vt.DefaultScrollback
	guestMemoryTimes = 2
)

// guestMemory makes the terminals guests' pages set narrower, all by the
// same part, where between them they would hold more than
// guestMemoryTimes what they hold at this window's sizes.
func (a *app) guestMemory(want map[string]fitted) {
	own := 0
	for id := range want {
		if t := a.terminal(id); t != nil {
			room := t.ScreenRoom()
			own += room.Cols * (room.Rows + guestKept)
		}
	}
	most := max(guestMemoryTimes*own, guestLeastCols*(guestLeastRows+guestKept))
	// Those at the narrowest stay so, and the rest give up the more: a
	// few rounds, as each may take more to the narrowest.
	for range 4 {
		asked, least := 0, 0
		for _, f := range want {
			cost := f.Cols * (f.Rows + guestKept)
			asked += cost
			if f.Cols <= termview.LeastCols {
				least += cost
			}
		}
		if asked <= most || asked == least {
			return
		}
		part := float64(max(most-least, 0)) / float64(asked-least)
		for id, f := range want {
			if f.Cols > termview.LeastCols {
				f.Cols = max(termview.LeastCols, int(float64(f.Cols)*part))
				want[id] = f
			}
		}
	}
}

// guestMost is the largest a guest's page may make a terminal that has
// room in this window.
func guestMost(room ui.Size) guestconn.Cells {
	return guestconn.Cells{Cols: max(guestTimes*room.Cols, guestLeastCols), Rows: max(guestTimes*room.Rows, guestLeastRows)}
}

// refitGuests sizes again the terminals guests' pages set, as the panes
// are laid out anew: what they may be follows the room they have here.
func (a *app) refitGuests() {
	if len(a.links.fitted) > 0 {
		a.fitGuests()
	}
}

// hostSized reports whether terminal t, pane id, has a size no guest's
// page can set: another kakel watching it gives it its own, or its
// screens come from elsewhere with theirs.
func (a *app) hostSized(id string, t *uiterm.Terminal) bool {
	_, ours := a.links.fitted[id]
	return t.Watched() > 0 || t.Held() && !ours
}

// guestName is what a guest is called in a sentence, which says that it is
// one: what it calls itself could be words of kakel's.
func guestName(name string) string {
	if name == "" {
		return "a guest"
	}
	return "guest " + name
}

// guestFirst is guestName at the start of a sentence.
func guestFirst(name string) string { return words.UpperFirst(guestName(name)) }

// guestForLog is a guest for the Window Log: what it calls itself, where
// it came from, and the browser it says it has. Its own words are quoted,
// so none of them reads as the log's.
func guestForLog(r linkhost.Request) string {
	s := fmt.Sprintf("the guest %q, from %s", r.Name, guestAddr(r.From))
	if r.About != "" {
		s += fmt.Sprintf(" (%q)", r.About)
	}
	return s
}

// guestAddr is the address a guest came from, off what the relay says of
// the connection, which begins with it.
func guestAddr(from string) string {
	addr, _, _ := strings.Cut(from, " ")
	return addr
}

// linkStatus hears how a share stands.
func (a *app) linkStatus(l *windowLink, st linkhost.Status) {
	if l.stands == LinkEnded {
		return
	}
	was := l.status
	l.status = st
	if !maps.Equal(st.Sizes, was.Sizes) {
		a.fitGuests()
	}
	l.filesLog.setWho(st.Guest.Name)
	name := guestFirst(st.Guest.Name)
	switch st.Phase {
	case guestconn.PhaseJoin, guestconn.PhaseWaiting:
		// Asked about as askAbout hears of it.
	case guestconn.PhaseIn:
		l.stands = LinkIn
		if !st.Here {
			l.stands = LinkAway
		}
		switch {
		case was.Phase != guestconn.PhaseIn:
			l.since = time.Now()
			body := "Every terminal in the window is shown, and those opened there later."
			if !l.canType {
				body = "Only to watch. " + body
			}
			a.postIn(l.win, Notice{Title: name + " joined the window", Body: body, Kind: NoticeWorked, Icon: "user-round"})
			a.done()
		case was.Here && !st.Here:
			log.Printf("%s lost its connection", guestForLog(st.Guest))
		case !was.Here && st.Here:
			log.Printf("%s is back, from %s", guestForLog(st.Guest), guestAddr(st.Guest.From))
		}
	case guestconn.PhaseOver:
		l.answer = nil
		title, body, over := linkOver(st.Reason, name, was.Phase)
		a.linkEnded(l, over)
		a.letLinkGo(l, st.Reason)
		if title != "" {
			a.postIn(l.win, Notice{Title: title, Body: body, Icon: "user-round"})
		}
	}
}

// linkOver is what is said of a share that ended by itself, and the few
// words its card keeps. before is how far it had come.
func linkOver(why guestconn.Reason, name string, before guestconn.Phase) (title, body, over string) {
	switch why {
	case guestconn.ReasonExpired:
		return "The link expired", "Nobody opened it in time.", "expired"
	case guestconn.ReasonUnanswered:
		return name + " was not let in", "The question was not answered in time.", "not answered"
	case guestconn.ReasonRefused:
		return name + " was refused", "The link works no more.", "refused"
	case guestconn.ReasonLeft:
		return name + " left the window", "", "left"
	case guestconn.ReasonAway:
		if before == guestconn.PhaseWaiting {
			return name + " left before being let in", "The link works no more.", "left"
		}
		return name + " was disconnected", "The connection was lost for too long.", "connection lost"
	case guestconn.ReasonWindowClosed:
		return "", "", "window closed"
	}
	return "Sharing stopped", "", "stopped"
}

// linkEnded marks a share as over, and what it kept of the link gone.
func (a *app) linkEnded(l *windowLink, over string) {
	l.stands, l.over, l.reached, l.answer = LinkEnded, over, false, nil
	l.setPanes(nil)
	a.fitGuests()
	log.Printf("the shared window's link is over: %s", over)
	// The latest few, of each window.
	n := 0
	for i := len(a.links.all) - 1; i >= 0; i-- {
		if o := a.links.all[i]; o.win == l.win && o.stands == LinkEnded {
			if n++; n > mostEnded {
				a.links.all = slices.Delete(a.links.all, i, i+1)
			}
		}
	}
}

// letLinkGo tells the guest and the relay that a share is over, on a
// goroutine of its own.
func (a *app) letLinkGo(l *windowLink, why guestconn.Reason) {
	host, ln, files := l.host, l.ln, l.filesLog
	a.links.ending.Go(func() {
		if host != nil {
			host.End(why)
		}
		files.end()
		// On the way out as a signal asks, a relay reached through a
		// saved server is not told: nothing new is dialled through one by
		// then. The guest has heard, the link is for a host that is no
		// more, and the relay lets go of the share by itself.
		if ln != nil {
			ctx, cancel := context.WithTimeout(context.Background(), hangUpWait)
			defer cancel()
			if err := ln.End(ctx); err != nil {
				log.Printf("the relay was not told that a shared window's link is over: %v", err)
			}
		}
		l.stop()
	})
}

// endLink ends one share for why, as the user or kakel itself ends it.
func (a *app) endLink(l *windowLink, why guestconn.Reason) {
	if l.stands == LinkEnded {
		return
	}
	over := "stopped"
	switch why {
	case guestconn.ReasonWindowClosed:
		over = "window closed"
	case guestconn.ReasonQuitting:
		over = "kakel closed"
	}
	a.linkEnded(l, over)
	a.letLinkGo(l, why)
}

// endLinks ends every share, and endLinksOf those of one window, closed.
func (a *app) endLinks(why guestconn.Reason) {
	for _, l := range slices.Clone(a.links.all) {
		a.endLink(l, why)
	}
}

func (a *app) endLinksOf(w *ownWin) {
	for _, l := range slices.Clone(a.links.all) {
		if l.win != w.id {
			continue
		}
		name, body := guestFirst(l.status.Guest.Name), "The shared window closed."
		switch l.stands {
		case LinkIn, LinkAway:
			a.notify(name+" was disconnected", body, "")
		case LinkAsking:
			a.notify(name+" was not let in", body, "")
		case LinkReaching, LinkSending, LinkWaiting:
			a.notify("The link ended", body, "")
		case LinkEnded:
		}
		a.endLink(l, guestconn.ReasonWindowClosed)
	}
	a.links.all = slices.DeleteFunc(a.links.all, func(l *windowLink) bool { return l.win == w.id })
}

// linksWait is the longest kakel waits, on its way out, for its guests to
// hear that it exits.
const linksWait = time.Second

// waitForLinks waits a moment for the shares ended to be let go.
func (a *app) waitForLinks() {
	done := make(chan struct{})
	go func() {
		a.links.ending.Wait()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(linksWait):
	}
}

// stopLink ends a share, as the user asked.
func (a *app) stopLink(id string) {
	if l := a.linkByID(id); l != nil {
		a.stopped([]*windowLink{l})
	}
}

// stopLinks ends every share of a window, or of every window for 0.
func (a *app) stopLinks(win int) {
	var stop []*windowLink
	for _, l := range a.links.all {
		if win == 0 || l.win == win {
			stop = append(stop, l)
		}
	}
	a.stopped(stop)
}

// stopped ends shares, and says so.
func (a *app) stopped(stop []*windowLink) {
	var names []string
	n := 0
	for _, l := range stop {
		if l.stands == LinkEnded {
			continue
		}
		n++
		if l.stands == LinkIn || l.stands == LinkAway {
			names = append(names, guestName(l.status.Guest.Name))
		}
		a.endLink(l, guestconn.ReasonStopped)
	}
	if n == 0 {
		return
	}
	body := ""
	if len(names) > 0 {
		body = words.UpperFirst(listOf(names)) + " can no longer see the window."
	}
	a.worked("Sharing stopped", body, "")
}

// clearLinks takes away a window's shares that have ended.
func (a *app) clearLinks(win int) {
	a.links.all = slices.DeleteFunc(a.links.all, func(l *windowLink) bool { return l.win == win && l.stands == LinkEnded })
}

// sharedWindows counts the windows with a share going on.
func (a *app) sharedWindows() int {
	seen := map[int]bool{}
	for _, l := range a.links.all {
		if l.stands != LinkEnded {
			seen[l.win] = true
		}
	}
	return len(seen)
}

// guestsIn counts the guests let into w, and those who ask to be, and
// the links to it that nobody has joined with.
func (a *app) guestsIn(w *ownWin) (guests, waiting int) {
	for _, l := range a.links.all {
		switch {
		case l.win != w.id || l.stands == LinkEnded:
		case l.stands == LinkIn || l.stands == LinkAway || l.stands == LinkAsking:
			guests++
		default:
			waiting++
		}
	}
	return guests, waiting
}

// tellLinks tells every share how its window stands, where that has
// changed. What is taken away from a guest is gone as it returns.
func (a *app) tellLinks() {
	for _, l := range a.links.all {
		a.tellLink(l)
	}
	if len(a.links.fitted) > 0 || slices.ContainsFunc(a.links.all, func(l *windowLink) bool { return l.forGuest }) {
		// A terminal that left the window has its own size again, and the
		// guests are told which they size.
		a.fitGuests()
		for _, l := range a.links.all {
			if l.forGuest {
				a.tellLink(l)
			}
		}
	}
	a.sayJoined()
	a.links.byHand = ""
}

// sayJoined says which terminals have joined a window with a guest in it:
// the guest sees them from now on. One the user moved there themselves is
// not said.
func (a *app) sayJoined() {
	byWin := map[int][]*windowLink{}
	for _, l := range a.links.all {
		if l.stands == LinkIn || l.stands == LinkAway {
			byWin[l.win] = append(byWin[l.win], l)
		}
	}
	said := map[int]bool{}
	for _, l := range a.links.all {
		in := byWin[l.win]
		if len(in) == 0 || said[l.win] || in[0] != l {
			continue
		}
		said[l.win] = true
		var titles, names []string
		for _, p := range l.told.Panes {
			if p.Kind == guestconn.KindTerminal && !l.seen[p.ID] && p.ID != a.links.byHand {
				titles = append(titles, p.Title)
			}
		}
		for _, o := range in {
			names = append(names, guestName(o.status.Guest.Name))
		}
		if len(titles) == 0 {
			continue
		}
		what := titles[0] + " is"
		if len(titles) > 1 {
			what = words.ManyOf(len(titles), "terminal is", "terminals are")
		}
		a.postIn(l.win, Notice{Title: what + " now shared with " + listOf(names), Icon: "user-round", Key: "joined:" + itoa(l.win)})
	}
	for _, l := range a.links.all {
		l.seen = map[string]bool{}
		for _, p := range l.told.Panes {
			l.seen[p.ID] = p.Kind == guestconn.KindTerminal
		}
	}
}

// tellLinksOf tells the shares of window win how it stands.
func (a *app) tellLinksOf(win int) {
	for _, l := range a.links.all {
		if l.win == win {
			a.tellLink(l)
		}
	}
}

// tellLink tells one share how its window stands.
func (a *app) tellLink(l *windowLink) {
	if l.host == nil || l.stands == LinkEnded {
		return
	}
	st, panes := a.sharedState(l)
	// Opened from now on, and then published: a pane gone from the one
	// is not opened before it is gone from the other.
	l.setPanes(panes)
	if l.tells > 0 && reflect.DeepEqual(st, l.told) {
		return
	}
	l.told = st
	l.tells++
	err := l.host.Publish(st)
	switch {
	case err == nil:
		l.unsaid = ""
	case err.Error() != l.unsaid:
		l.unsaid = err.Error()
		a.failed("Couldn't show the guest the whole window", reason(err))
	}
}

// sharedState is a window as its guest is told of it, and its terminals.
func (a *app) sharedState(l *windowLink) (guestconn.State, map[string]serve.PaneSource) {
	st := guestconn.State{HostName: l.hostName, CanType: l.canType, GuestSizes: l.forGuest, Folders: l.folders,
		AwayFor: l.awayFor, Lasting: l.lasting}
	if l.files != guestconn.FilesNone {
		st.Files, st.Folder = l.files, folderName(l.folder)
	}
	panes := map[string]serve.PaneSource{}
	w, win := a.winByID(l.win), a.layout.Window(l.win)
	if w == nil || w.gone || win == nil {
		return st, panes
	}
	byID := map[string]Pane{}
	for _, p := range a.panesIn(w) {
		byID[p.ID] = p
	}
	focus := a.focusIn(w)
	// In the layout's order, which the window's tabs have.
	for _, id := range win.Root.Items() {
		p, ok := byID[id]
		if !ok {
			continue
		}
		shown := guestconn.Pane{ID: p.ID, Title: kindWord(p.Kind), Kind: guestconn.KindOther, Icon: a.sharedPicture(p)}
		if p.Kind == KindFileManager && p.Machine == machines.Local && p.On == "" {
			// A Files pane of this computer's is the shared folder on the
			// guest's page. One of a server, or of another kakel, is not
			// shared.
			shown.Kind = guestconn.KindFiles
			if l.files != guestconn.FilesNone {
				shown.Folder = sharedFolder(l.folder, a.filesFolder(p.ID, machines.Local))
			}
		}
		if t := a.terminal(p.ID); t != nil {
			shown.Kind, shown.Title, shown.Ended = guestconn.KindTerminal, sharedTitle(p), p.Ended
			// From the terminal, as the window is told it in the same
			// publish, after this.
			shown.Asking = t.SecretAsked()
			size := t.Size()
			shown.Cols, shown.Rows = size.Cols, size.Rows
			shown.HostSized = l.forGuest && a.hostSized(p.ID, t)
			panes[p.ID] = t
		}
		if id == focus {
			st.HostIn = id
		}
		st.Panes = append(st.Panes, shown)
	}
	st.Layout = a.sharedLayout(win.Root, byID)
	st.Theme = a.sharedTheme()
	st.Room, st.Cell = guestconn.Size{W: w.dock.W, H: w.dock.H}, guestconn.Size{W: w.cell.W, H: w.cell.H}
	return st, panes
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

// sharedLayout is a window's tree as it is sent.
func (a *app) sharedLayout(root *dock.Node, panes map[string]Pane) []byte {
	raw, err := guestlook.Layout(root, func(id string) bool { _, ok := panes[id]; return ok })
	if err != nil {
		log.Printf("a shared window: %v", err)
	}
	return raw
}

// sharedTheme is the theme on now as it is sent, nil for none.
func (a *app) sharedTheme() []byte {
	i := slices.IndexFunc(a.themes, func(t look.Themed) bool { return t.Name == a.st.Theme })
	if i < 0 {
		return nil
	}
	raw, err := guestlook.Theme{Look: a.themes[i], FontSize: a.st.FontSize, Font: a.st.Font.Name}.Bytes()
	if err != nil {
		log.Printf("a shared window: %v", err)
	}
	return raw
}

// windowLinks are the shares as the windows show them.
func (a *app) windowLinks() []WindowLink {
	var out []WindowLink
	for _, l := range a.links.all {
		st := l.status
		s := WindowLink{
			ID: l.id, Window: l.win, CanType: l.canType, ForGuest: l.forGuest, Stands: l.stands, Over: l.over, Relay: l.client.Relay.Host(),
			Guest: st.Guest.Name, From: guestAddr(st.Guest.From), About: st.Guest.About,
			Since: l.since, In: st.Focus, TypedIn: st.TypedIn, TypedAt: st.TypedAt, Until: st.Until, Follows: st.Follows,
			Trouble: l.trouble, Files: l.files, Folder: l.folder, AwayFor: l.awayFor, AwaySince: st.AwaySince, Lasting: l.lasting, Unsigned: l.unsigned,
		}
		for id, f := range a.links.fitted {
			// Another kakel that watches it now has it at its size.
			if t := a.terminal(id); t != nil && t.Watched() == 0 && slices.Contains(f.by, l.id) {
				s.Sizes = append(s.Sizes, id)
			}
		}
		slices.Sort(s.Sizes)
		switch l.stands {
		case LinkWaiting:
			s.Link = l.link.String()
		case LinkReaching, LinkSending, LinkEnded:
			s.Until = time.Time{}
		case LinkAsking, LinkIn, LinkAway:
		}
		out = append(out, s)
	}
	return out
}

// linkSetup is what the next window is shared with: as last set, and
// before that through the relay remote access goes through, the one
// last connected through, or the default relay, each with the Through
// it was used with there, as an older kakel offered remote access's.
func (a *app) linkSetup() LinkSetup {
	s := LinkSetup{NoClient: !a.links.hasClient(), Tries: a.links.tries, Folders: a.linkFolders(),
		Chosen: maps.Clone(a.links.picked)}
	if a.settings != nil {
		kept := a.settings.ShareLink()
		s.Name, s.Watch, s.ForGuest = kept.Name, kept.Watch, kept.ForGuest
		s.AwayFor, s.Lasting = awayFromMinutes(kept.AwayMinutes), kept.Lasting
		for _, use := range []func() (string, string){
			func() (string, string) { return kept.RelayID, kept.RelayVia },
			func() (string, string) { w := a.settings.Everything().Where; return w.Relay, w.RelayVia },
			func() (string, string) { r, _ := a.settings.ConnectRelay(); return r.ID, a.settings.ConnectVia() },
			func() (string, string) { r, _ := a.settings.DefaultRelay(); return r.ID, r.Via },
		} {
			id, via := use()
			if r, ok := a.settings.RelayByID(id); ok {
				s.RelayID, s.RelayVia = r.ID, machines.ID(via)
				break
			}
		}
	}
	if s.Name == "" {
		s.Name = a.ownName()
	}
	s.AwayFor = linkAwayFor(s.AwayFor)
	return s
}

// awayFromMinutes is how long a share is kept for a guest away, as it was
// saved.
func awayFromMinutes(m int) time.Duration {
	if m < 0 {
		return guestconn.AwayForever
	}
	return linkAwayFor(time.Duration(m) * time.Minute)
}

// setLinkSetup keeps what windows are shared with.
func (a *app) setLinkSetup(in SetLinkSetup) error {
	if a.settings == nil {
		return errNoSettings
	}
	id, via := "", ""
	if in.Relay.ID != "" || strings.TrimSpace(in.Relay.URL) != "" {
		r, _, err := a.pickedRelay(in.Relay)
		if err != nil {
			return err
		}
		id, via = r.ID, string(in.Relay.Via)
	}
	return a.settings.PutShareLink(settings.ShareLink{Name: oneLine(in.Name), Watch: in.Watch, ForGuest: in.ForGuest,
		AwayMinutes: awayMinutes(in.AwayFor), Lasting: in.Lasting, RelayID: id, RelayVia: via})
}

// ownName is what a guest is told the host is called, before the user
// says: the user's name, or else this machine's.
func (a *app) ownName() string {
	if a.links.name == "" {
		a.links.name = findOwnName()
	}
	return a.links.name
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

var _ serve.PaneSource = (*uiterm.Terminal)(nil)
