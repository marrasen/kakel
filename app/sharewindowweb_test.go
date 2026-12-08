package app

import (
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/marrasen/gunim"
	"github.com/marrasen/gunim/driver"
	"github.com/marrasen/gunim/geom"
	"github.com/marrasen/gunim/gunimtest"
	"github.com/marrasen/kakel/input"
	"github.com/marrasen/kakel/internal/clientbuild"
	"github.com/marrasen/kakel/internal/webtest"
	"github.com/marrasen/kakel/relay"
	"github.com/marrasen/kakel/screen"
	"github.com/marrasen/kakel/settings"
	"github.com/marrasen/kakel/webclient/demo"
)

// The pages of the guest's program, by the numbers it has for them.
const (
	webJoin = iota
	webWaiting
	webWindow
	webOver
)

// webRig is a rig with the real web client to share with, and a browser.
type webRig struct {
	*linkRig
	browser *webtest.Browser
	// echoes are the panes' programs that show what is typed, by pane.
	echoes map[string]*demo.Session
}

func newWebRig(t *testing.T) *webRig {
	t.Helper()
	if _, err := webtest.FindChrome(); errors.Is(err, webtest.ErrNoChrome) {
		t.Skipf("a guest in a browser is not tested here: %v", err)
	}
	files, err := clientbuild.Build(clientbuild.Demo)
	if err != nil {
		t.Fatal(err)
	}
	packed, err := clientbuild.Packed(files)
	if err != nil {
		t.Fatal(err)
	}
	zipped, _, err := relay.MakeBundle(packed)
	if err != nil {
		t.Fatal(err)
	}
	r := &webRig{linkRig: newLinkRig(t), echoes: map[string]*demo.Session{}}
	r.a.shares.client = func() ([]byte, []byte, bool) { return zipped, nil, true }
	if r.browser, err = webtest.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(r.browser.Close)
	return r
}

// echo opens a terminal with a program that shows what is typed.
func (r *webRig) echo(id string) {
	prog := demo.New(func() {})
	r.echoes[id] = prog
	r.a.addPane(Pane{ID: id, Title: id}, screen.Open(prog, r.a.palette, r.a.hooks(id)), Placement{})
}

// until is linkRig's, for as long as a browser may take on a machine with
// more to do.
func (r *webRig) until(what string, why func() string) {
	r.t.Helper()
	for end := time.Now().Add(time.Minute); ; {
		last := why()
		if last == "" {
			return
		}
		if time.Now().After(end) {
			r.t.Fatalf("waited for %s: %s", what, last)
		}
		stop := stuckAfter(what, 2*time.Minute)
		select {
		case f := <-r.a.events:
			f()
			r.a.publish()
		case <-time.After(20 * time.Millisecond):
		}
		stop()
	}
}

// open opens the link in a page of its own.
func (r *webRig) open(link string) *webtest.Page {
	r.t.Helper()
	p := r.browser.Open(r.t, link, 640, 400, 1, "")
	r.t.Cleanup(func() {
		if r.t.Failed() {
			r.t.Logf("the page's console: %q", p.Console())
		}
		p.Close()
	})
	return p
}

// page waits until JavaScript js is true in p, with the host going on.
func (r *webRig) page(p *webtest.Page, what, js string) {
	r.t.Helper()
	r.until(what, func() string {
		var ok bool
		if err := p.TryEval("!!("+js+")", &ok); err != nil {
			return err.Error()
		}
		if !ok {
			return fmt.Sprintf("it is not so, and the page's errors are %q", p.Errors())
		}
		return ""
	})
}

// on waits for a page of the guest's program.
func (r *webRig) on(p *webtest.Page, page int) {
	r.t.Helper()
	r.page(p, fmt.Sprintf("the guest's page %d", page), fmt.Sprintf(`window.kakelGuest && kakelGuest.state().page === %d`, page))
}

// shows waits until pane id shows text in the browser.
func (r *webRig) shows(p *webtest.Page, id, text string) {
	r.t.Helper()
	r.page(p, fmt.Sprintf("%q in %s", text, id), fmt.Sprintf(`(kakelGuest.screen(%q) || "").includes(%q)`, id, text))
}

// was waits until a pane's program has been sent want in all.
func (r *webRig) was(id, want string) {
	r.t.Helper()
	r.until("what was typed in "+id, func() string {
		if got := string(r.echoes[id].Sent()); got != want {
			return fmt.Sprintf("it is %q, and not %q", got, want)
		}
		return ""
	})
}

// A window shared from here, and a guest in it with a web browser: the
// Share this window…, and a guest in it with a web browser: the relay,
// the host's half and the client, all of them the real ones. The share
// is a share like any other: its page opens, its link is copied, the
// user is asked about the guest by the name the guest gave, and the
// guest has the window's terminals, and those moved into it, and none
// that leave it. Off puts the guest out, and keeps the share.
func TestShareThisWindowInABrowser(t *testing.T) {
	r := newWebRig(t)
	// A window of its own, with two terminals.
	w := r.a.addWindow(gunimtest.New(t, geom.Sz(400, 300), nil).Client(), nil)
	r.a.front(w)
	r.echo("p6")
	r.echo("p7")
	r.do(FocusPane{Pane: "p6"})
	r.a.openWindow = func(_ *gunim.Window, _ geom.Point, s geom.Size, _ *driver.Placement) (gunim.Client, *gunim.Window, error) {
		return gunimtest.New(t, s, nil).Client(), nil, nil
	}
	l := r.shareOf(w, true)
	// Its page opens in a window of its own, not in the one shared.
	r.until("the Sharing pane in a window of its own", func() string {
		if o := r.a.ownerOf(r.a.paneOf(KindSharing)); o == nil || o == w || o == r.one || o == r.two {
			return "the Sharing pane is in a window shown already"
		}
		return ""
	})
	if p := r.a.paneNamed(r.a.paneOf(KindSharing)); p.Row != SharingRowShare+l.ID {
		t.Errorf("the Sharing pane shows %q", p.Row)
	}
	if f := r.a.focusIn(w); f != "p6" {
		t.Errorf("the window shared has %q in focus, not p6", f)
	}
	sh, _ := r.a.settings.Share(l.ID)
	if !sh.On || !sh.Who.Links || !sh.Who.Ask || !sh.Where.OnRelay || len(sh.What.Items) != 1 || sh.What.Items[0].Kind != settings.ItemWindow {
		t.Fatalf("the share is %+v", sh)
	}
	p := r.open(l.Link)
	r.on(p, webJoin)
	// The name's field has what is typed once the page has come in.
	r.page(p, "the keyboard in the name", `document.activeElement.tagName === "TEXTAREA"`)
	p.Type("Bob\r")
	r.on(p, webWaiting)
	q := r.asking(l.ID)
	if !strings.HasPrefix(q.Title, "Someone calling themselves Bob asks to join") || !strings.Contains(q.Text, "Chrome") {
		t.Fatalf("asked %+v", q)
	}
	r.do(AskAnswered{ID: q.ID, Yes: true})
	r.on(p, webWindow)

	// Both type, and both see it.
	r.shows(p, "p6", "~$")
	r.page(p, "the keyboard in a terminal", `document.activeElement.tagName === "TEXTAREA"`)
	p.Type("from the guest")
	r.was("p6", "from the guest")
	r.shows(p, "p6", "from the guest")
	for _, c := range " and the host" {
		if _, err := r.a.terminal("p6").HandleKey(input.Event{Kind: input.Text, Rune: c, NormalText: true}); err != nil {
			t.Fatal(err)
		}
	}
	r.was("p6", "from the guest and the host")
	r.shows(p, "p6", "from the guest and the host")
	// The window shows a ring round the pane the guest is in, with its
	// name.
	r.until("the pane ringed for Bob", func() string {
		if g := r.a.paneGuests()["p6"]; !g.Sees || !slices.Contains(g.In, "Bob") {
			return fmt.Sprintf("the panes' guests are %+v", r.a.paneGuests())
		}
		return ""
	})
	// And the window's sidebar has a row for Bob: the guest is in it,
	// and in no other window.
	r.until("Bob in the window", func() string {
		for _, sh := range r.a.sharingNotes(r.a.st.Sharing).Shares {
			for _, g := range sh.In {
				if g.Name == "Bob" && slices.Equal(g.Windows, []int{w.id}) {
					return ""
				}
			}
		}
		return fmt.Sprintf("the shares are %+v", r.a.st.Sharing.Shares)
	})

	// What the host does with its panes.
	r.do(MovePane{Pane: "p7", Beside: "p6"})
	r.page(p, "the split", `["p6", "p7"].every(id => kakelGuest.state().shown.includes(id))`)
	r.shows(p, "p7", "~$")
	r.a.moveToWindow("p7", r.two)
	r.a.publish()
	r.echoes["p7"].Print("ELSEWHERE-NOW")
	r.page(p, "the pane that left", `!kakelGuest.state().panes.includes("p7") && kakelGuest.screen("p7") === null`)
	var tells string
	p.Eval(`JSON.stringify(kakelGuest.state())`, &tells)
	if strings.Contains(tells, "p1") || strings.Contains(tells, "p4") || strings.Contains(tells, "p5") {
		t.Errorf("the guest is told of another window: %s", tells)
	}

	// Only to watch, and to type again.
	r.do(EditShare{ID: l.ID, Edit: func(sh *settings.Share) { sh.May.Type = false }})
	r.page(p, "watching", `kakelGuest.state().canType === false`)
	r.do(EditShare{ID: l.ID, Edit: func(sh *settings.Share) { sh.May.Type = true }})
	r.page(p, "typing", `kakelGuest.state().canType === true`)

	// The link is used.
	other := r.open(l.Link)
	r.on(other, webJoin)
	other.Type("Eve\r")
	r.on(other, webOver)
	r.page(p, "the guest to stay", `kakelGuest.state().page === 2 && !kakelGuest.state().lost`)

	// Off puts the guest out, and keeps the share as it was.
	r.do(TurnShare{ID: l.ID, On: false})
	r.page(p, "the guest put out", `kakelGuest.state().page !== 2 || kakelGuest.state().lost`)
	if after, _ := r.a.settings.Share(l.ID); after.On || !reflect.DeepEqual(after.What, sh.What) || !reflect.DeepEqual(after.Who, sh.Who) {
		t.Errorf("off, the share is %+v, not %+v", after, sh)
	}
	for _, page := range []*webtest.Page{p, other} {
		if bad := page.Errors(); len(bad) > 0 {
			t.Errorf("a page's errors: %q", bad)
		}
		if said := page.Console(); slices.ContainsFunc(said, func(s string) bool { return strings.Contains(s, strings.SplitN(l.Link, "#", 2)[1]) }) {
			t.Errorf("the link's secret is on the console: %q", said)
		}
	}
}

// With Come back from another tab ticked, a guest by a link who closes
// the tab opens the link again in a new one and comes straight back in,
// with nothing asked. Unticked, the key leaves the browser, and the link,
// spent, lets the next tab in no more: it takes a new link.
func TestAShareGuestComesBackFromAnotherTab(t *testing.T) {
	r := newWebRig(t)
	w := r.a.addWindow(gunimtest.New(t, geom.Sz(400, 300), nil).Client(), nil)
	r.a.front(w)
	r.echo("p6")
	r.a.openWindow = func(_ *gunim.Window, _ geom.Point, s geom.Size, _ *driver.Placement) (gunim.Client, *gunim.Window, error) {
		return gunimtest.New(t, s, nil).Client(), nil, nil
	}
	l := r.shareOf(w, true)
	r.do(EditShare{ID: l.ID, Edit: func(sh *settings.Share) { sh.Who.Lasting = true }})
	const kept = `Object.keys(localStorage).filter(k => k.startsWith("kakel-share-")).length`

	p := r.open(l.Link)
	r.on(p, webJoin)
	r.page(p, "the keyboard in the name", `document.activeElement.tagName === "TEXTAREA"`)
	p.Type("Bob\r")
	r.on(p, webWaiting)
	r.answer(l.ID, true)
	r.on(p, webWindow)
	r.shows(p, "p6", "~$")
	r.page(p, "the key kept past the tab", kept+` === 1`)
	p.Close()

	again := r.open(l.Link)
	r.on(again, webWindow)
	r.shows(again, "p6", "~$")
	for _, q := range r.a.st.Asks {
		t.Errorf("asked again: %+v", q)
	}
	if g := r.guests(l.ID); len(g) != 1 || g[0].Name != "Bob" {
		t.Errorf("in the share: %+v", g)
	}

	// Unticked: the key leaves the browser, and a new tab is somebody
	// new, whom the spent link lets in no more.
	r.do(EditShare{ID: l.ID, Edit: func(sh *settings.Share) { sh.Who.Lasting = false }})
	r.page(again, "the key kept in the tab alone", kept+` === 0`)
	again.Close()
	third := r.open(l.Link)
	r.on(third, webJoin)
	r.page(third, "the keyboard in the name", `document.activeElement.tagName === "TEXTAREA"`)
	third.Type("Bob\r")
	r.on(third, webOver)
}
