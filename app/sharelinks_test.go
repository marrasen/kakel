package app

import (
	"crypto/ed25519"
	"crypto/rand"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/marrasen/gunim/single"
	"golang.org/x/crypto/ssh"

	"github.com/marrasen/kakel/guestconn"
	"github.com/marrasen/kakel/internal/testhome"
	"github.com/marrasen/kakel/relay"
	"github.com/marrasen/kakel/settings"
)

// savedShare makes a saved share through the rig's relay of the panes
// picked, which asks about each guest, lets in by one-time links and
// lets them type, and turns it on. It returns the share's id once its
// links' place is on the relay.
func savedShare(t *testing.T, r *linkRig, panes ...string) string {
	t.Helper()
	dir := testhome.Dir(t)
	r.a.serving.hostKey, r.a.serving.allowed = filepath.Join(dir, "host_key"), filepath.Join(dir, "authorized_keys")
	r.a.shares.people = filepath.Join(dir, PeopleFile)
	t.Cleanup(r.a.stopSharesServer)
	r.do(AddRelay{URL: r.url})
	relays := r.a.settings.Relays()
	if len(relays) == 0 {
		t.Fatalf("the relay was not kept: %+v", r.a.st.Notices)
	}
	return linkShare(t, r, "Pairing", relays[len(relays)-1].ID, panes...)
}

// linkShare adds a share named name through the relay with id, of the
// panes picked, as savedShare does, and turns it on. It returns the
// share's id once its links' place is on the relay.
func linkShare(t *testing.T, r *linkRig, name, relayID string, panes ...string) string {
	t.Helper()
	r.do(AddShare{Name: name})
	shares := r.a.settings.Shares()
	id := shares[len(shares)-1].ID
	items := []settings.ShareItem{}
	for _, p := range panes {
		items = append(items, settings.ShareItem{Kind: settings.ItemPane, ID: p})
	}
	r.do(EditShare{ID: id, Edit: func(sh *settings.Share) {
		sh.Where = settings.ShareWhere{OnRelay: true, Relay: relayID}
		sh.Who = settings.ShareWho{Links: true, Ask: true}
		sh.What = settings.ShareWhat{Items: items}
		sh.May.Type = true
	}})
	r.do(TurnShare{ID: id, On: true})
	r.until("the share's links on the relay", func() bool {
		run := r.a.shares.runs[id]
		return run != nil && run.links.reached
	})
	return id
}

// newLinkTo makes a one-time link to the share id, and is what was
// copied.
func newLinkTo(t *testing.T, r *linkRig, id string) string {
	t.Helper()
	r.do(NewShareLink{ID: id})
	for i := len(r.a.st.Notices) - 1; i >= 0; i-- {
		if n := r.a.st.Notices[i]; n.Title == "Link copied" && n.Clipboard != "" {
			if _, err := relay.ParseShareLink(n.Clipboard); err != nil {
				t.Fatalf("the link %q is not a link at relay/s/: %v", n.Clipboard, err)
			}
			return n.Clipboard
		}
	}
	t.Fatalf("no link was copied: %+v", r.a.st.Notices)
	return ""
}

// askedToJoin waits for the user to be asked about a guest of a saved
// share, and lets it in.
func askedToJoin(t *testing.T, r *linkRig, who string) {
	t.Helper()
	var q Ask
	r.until("the user to be asked about "+who, func() bool {
		i := slices.IndexFunc(r.a.st.Asks, func(q Ask) bool { return q.Title == "Someone calling themselves "+who+" asks to join Pairing" })
		if i >= 0 {
			q = r.a.st.Asks[i]
		}
		return i >= 0
	})
	if !strings.Contains(q.Text, "a one-time link") {
		t.Errorf("asked %+v", q)
	}
	r.do(AskAnswered{ID: q.ID, Yes: true})
}

// A saved share's one-time link opens in a web browser: the guest says
// who it is, the user is asked by that name, and after Allow the guest
// has the share's panes, and types in them as the share lets it. The
// pane the share does not give is not there.
func TestASavedShareLinkOpensInABrowser(t *testing.T) {
	r := newWebRig(t)
	r.echo("p6")
	r.echo("p7")
	r.do(FocusPane{Pane: "p6"})
	id := savedShare(t, r.linkRig, "p6", "p7")
	link := newLinkTo(t, r.linkRig, id)
	p := r.open(link)
	r.on(p, webJoin)
	r.page(p, "the keyboard in the name", `document.activeElement.tagName === "TEXTAREA"`)
	p.Type("Bob\r")
	r.on(p, webWaiting)
	askedToJoin(t, r.linkRig, "Bob")
	r.on(p, webWindow)
	r.page(p, "the share's panes", `["p6", "p7"].every(id => kakelGuest.state().panes.includes(id))`)
	r.shows(p, "p6", "~$")
	r.page(p, "the keyboard in a terminal", `document.activeElement.tagName === "TEXTAREA"`)
	p.Type("from the guest")
	r.was("p6", "from the guest")
	r.shows(p, "p6", "from the guest")
	var state string
	p.Eval(`JSON.stringify(kakelGuest.state())`, &state)
	for _, other := range []string{"p1", "p2", "p3", "p4", "p5"} {
		if strings.Contains(state, `"`+other+`"`) {
			t.Errorf("the guest is told of %s, which the share does not give: %s", other, state)
		}
	}
	r.until("Bob in the share", func() string {
		r.a.showServing()
		for _, sh := range r.a.st.Sharing.Shares {
			if sh.ID == id && len(sh.In) == 1 && sh.In[0].Name == "Bob" && !sh.In[0].Waiting {
				return ""
			}
		}
		return fmt.Sprintf("the shares read %+v", r.a.st.Sharing.Shares)
	})
}

// The same kind of link opened in kakel, as the page's Open in kakel
// hands it over: the share lands in Machines › Shared with you, and its
// terminal opens here as an ordinary pane that shows what the host's
// does and takes what is typed.
func TestASavedShareLinkJoinsFromKakel(t *testing.T) {
	r := newJoinRig(t)
	id := savedShare(t, r.linkRig, "p1")
	r.a.front(r.two)
	r.a.publish()
	link := newLinkTo(t, r.linkRig, id)
	r.a.handover(single.Handover{Args: []string{link}})
	q := r.asked("Join a share")
	r.do(AskAnswered{ID: q.ID, Yes: true, Answers: []string{"Bob"}})
	askedToJoin(t, r.linkRig, "Bob")
	r.until("a pane of the share here", func() bool {
		all := r.a.joinedState()
		return len(all) == 1 && all[0].Stands == JoinedIn && slices.ContainsFunc(all[0].Panes, func(p JoinedPane) bool { return p.Here != "" })
	})
	got := r.joinedOnly()
	if !got.CanType || got.Machine != "" {
		t.Errorf("the share joined is %+v", got)
	}
	here := r.hereOf("p1")
	if pane := r.a.paneNamed(here); pane.Joined != got.Key || pane.Kind != KindTerminal {
		t.Fatalf("the pane here is %+v", pane)
	}
	r.progs["p1"].say("hello from the host\r\n")
	r.until("the pane here to show it", func() bool {
		sh := r.a.shells.Get(here)
		return sh != nil && strings.Contains(sh.T.Text(), "hello from the host")
	})
	r.a.terminal(here).Send([]byte("from the guest"))
	r.until("the host's terminal to be typed into", func() bool {
		return strings.Contains(r.progs["p1"].sent(), "from the guest")
	})
}

// Connect to Another kakel still reads a link of the form kakel made
// before links opened at relay/s/: the relay, the code, the share and
// the secret after the #.
func TestTheOldShareLinkStillJoins(t *testing.T) {
	r := newLinkRig(t)
	id := savedShare(t, r, "p1")
	run := r.a.shares.runs[id]
	r.until("the share's code on the relay", func() bool { return run.reached })
	secret, err := r.a.shares.server.NewLink(id, 0)
	if err != nil {
		t.Fatal(err)
	}
	old := shareKeyLink(run.rl.Link(), id, secret)
	if _, sh, _, ok := parseShareKeyLink(old); !ok || sh != id {
		t.Fatalf("%q does not read back", old)
	}
	r.do(ConnectWindow{Addr: old, Only: true})
	askedToJoin(t, r, r.a.guestName())
	r.until("the kakel let in by the old link", func() bool {
		r.a.showServing()
		for _, sh := range r.a.st.Sharing.Shares {
			if sh.ID == id && len(sh.In) == 1 && !sh.In[0].Waiting {
				return true
			}
		}
		return false
	})
}

// A share's links' place on the relay lasts as the share does: off and
// on again, it is the same place, so a page that lost its connection
// comes back to it; removed, the relay forgets it.
func TestTheLinksPlaceLastsTheShare(t *testing.T) {
	r := newLinkRig(t)
	id := savedShare(t, r, "p1")
	place := r.a.shareCodeOf(id).Place
	if got := r.a.shares.runs[id].links.ln.ID(); place == "" || got != place {
		t.Fatalf("the place is %q, and kept as %q", got, place)
	}
	link := newLinkTo(t, r, id)
	r.do(TurnShare{ID: id, On: false})
	if r.a.shares.runs[id] != nil {
		t.Fatal("the share still runs, off")
	}
	r.do(TurnShare{ID: id, On: true})
	r.until("the share's links on the relay again", func() bool {
		run := r.a.shares.runs[id]
		return run != nil && run.links.reached
	})
	if got := r.a.shares.runs[id].links.ln.ID(); got != place {
		t.Errorf("on again, the place is %q, not %q", got, place)
	}
	page := link[:strings.Index(link, "#")]
	if code := httpStatus(t, page); code != http.StatusOK {
		t.Errorf("the share's page is %d", code)
	}
	r.do(RemoveShare{ID: id})
	if got := r.a.shareCodeOf(id); got.Place != "" {
		t.Errorf("the removed share's place is kept: %+v", got)
	}
	r.until("the relay to forget the place", func() bool { return httpStatus(t, page) == http.StatusNotFound })
}

// httpStatus is the status a GET of url gets.
func httpStatus(t *testing.T, url string) int {
	t.Helper()
	resp, err := http.Get(url)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	return resp.StatusCode
}

// shownLink is the link share id's page shows as made and waiting.
func shownLink(r *linkRig, id string) string {
	r.a.showSharing()
	for _, sh := range r.a.st.Sharing.Shares {
		if sh.ID == id {
			return sh.Link
		}
	}
	return ""
}

// A link made before the share was turned off lets nobody in once it
// is on again: off lets its links go. The share's page stops showing it.
func TestALinkFromBeforeOffIsRefused(t *testing.T) {
	r := newLinkRig(t)
	id := savedShare(t, r, "p1")
	link := newLinkTo(t, r, id)
	if got := shownLink(r, id); got != link {
		t.Fatalf("the page shows the link %q, not %q", got, link)
	}
	r.do(TurnShare{ID: id, On: false})
	r.do(TurnShare{ID: id, On: true})
	r.until("the share's links on the relay again", func() bool {
		run := r.a.shares.runs[id]
		return run != nil && run.links.reached
	})
	if got := shownLink(r, id); got != "" {
		t.Errorf("on again, the page still shows the link %q", got)
	}
	if err := r.visitErr(link); err == nil {
		t.Error("a link made before off let a guest in")
	}
}

// New Link on a share that is off turns it on and makes the link: the
// share is on, as its switch says, and the link copied lets a guest in.
func TestNewLinkTurnsAShareOn(t *testing.T) {
	r := newLinkRig(t)
	id := savedShare(t, r, "p1")
	r.do(TurnShare{ID: id, On: false})
	if sh, _ := r.a.settings.Share(id); sh.On {
		t.Fatal("the share did not turn off")
	}
	r.do(NewShareLink{ID: id})
	if sh, _ := r.a.settings.Share(id); !sh.On {
		t.Fatal("New Link left the share off")
	}
	// The link is made once the relay has the share's place, so it
	// opens on the share at once.
	var link string
	r.until("the link copied", func() bool {
		for _, n := range r.a.st.Notices {
			if n.Title == "Link copied" && n.Clipboard != "" {
				link = n.Clipboard
			}
		}
		return link != ""
	})
	if run := r.a.shares.runs[id]; run == nil || !run.links.reached {
		t.Fatal("the link was made before the relay had the share's place")
	}
	i := slices.IndexFunc(r.a.st.Sharing.Shares, func(s ShareState) bool { return s.ID == id })
	if i < 0 || !r.a.st.Sharing.Shares[i].On || !r.a.st.Sharing.Shares[i].Live {
		t.Fatalf("the share's page has it as %+v", r.a.st.Sharing.Shares)
	}
	if got := shownLink(r, id); got != link {
		t.Fatalf("the page shows the link %q, not %q", got, link)
	}
	v := r.visit(link)
	go func() { _ = v.s.Join(t.Context(), "Bob", "Firefox on Linux") }()
	askedToJoin(t, r, "Bob")
}

// New Link waits for the relay to have the share's place a while, and
// no longer: it says the relay has not answered, and the relay coming
// back later makes no link, unasked, over what the clipboard has then.
func TestNewLinkGivesUpOnASilentRelay(t *testing.T) {
	r := newLinkRig(t)
	id := savedShare(t, r, "p1")
	r.until("the relay to have the share", func() bool {
		run := r.a.shares.runs[id]
		return run != nil && run.links.reached
	})
	run := r.a.shares.runs[id]
	// The relay has yet to answer, as for a share just turned on.
	run.links.reached = false
	r.a.shares.linkWait = 100 * time.Millisecond
	r.do(NewShareLink{ID: id})
	making := func() bool {
		r.a.showSharing()
		i := slices.IndexFunc(r.a.st.Sharing.Shares, func(s ShareState) bool { return s.ID == id })
		return i >= 0 && r.a.st.Sharing.Shares[i].MakingLink
	}
	if !making() {
		t.Fatal("waiting for the relay, the share's page does not say a link is on its way")
	}
	r.until("New Link to give up", func() bool {
		return slices.ContainsFunc(r.a.st.Notices, func(n Notice) bool {
			return n.Title == "Couldn't make a link" && n.Body == "The relay hasn't answered." && n.Kind == NoticeFailed
		})
	})
	if !strings.Contains(r.loggedNow(), "Couldn't make a link: The relay hasn't answered.") {
		t.Error("the Window Log does not say New Link gave up")
	}
	if making() {
		t.Fatal("given up, the share's page still says a link is on its way")
	}
	// The relay answers at last: no link is made.
	r.a.sharePlaceState(id, run.links.ln, nil)
	r.a.publish()
	if run.links.link != "" || slices.ContainsFunc(r.a.st.Notices, func(n Notice) bool { return n.Title == "Link copied" }) {
		t.Fatal("the relay answering late made a link nobody waits for")
	}
}

// A link lets one guest in: a second who opens it is refused, and the
// share's page stops showing it as soon as the first says who it is,
// which spends it.
func TestAShareLinkWorksOnce(t *testing.T) {
	r := newLinkRig(t)
	id := savedShare(t, r, "p1")
	link := newLinkTo(t, r, id)
	v := r.visit(link)
	go func() { _ = v.s.Join(t.Context(), "Bob", "Firefox on Linux") }()
	askedToJoin(t, r, "Bob")
	r.until("the page to stop showing the link", func() bool { return shownLink(r, id) == "" })
	if err := r.visitErr(link); err == nil {
		t.Error("a link let a second guest in")
	}
}

// A link opens only at its own share's place: the same secret at
// another share's place on the relay is refused, and it still works
// where it belongs.
func TestALinkOpensOnlyAtItsSharesPlace(t *testing.T) {
	r := newLinkRig(t)
	first := savedShare(t, r, "p1")
	relays := r.a.settings.Relays()
	second := linkShare(t, r, "Other", relays[len(relays)-1].ID, "p2")
	link := newLinkTo(t, r, first)
	l, err := relay.ParseShareLink(link)
	if err != nil {
		t.Fatal(err)
	}
	ln := r.a.shares.runs[second].links.ln
	elsewhere, err := relay.NewShareLink(ln.Relay(), ln.ID(), l.Secret)
	if err != nil {
		t.Fatal(err)
	}
	if err := r.visitErr(elsewhere.String()); err == nil {
		t.Fatal("a link to one share let a guest in at another's place")
	}
	if shownLink(r, first) != link {
		t.Error("a link opened at the wrong place is no longer waiting")
	}
	r.visit(link)
}

// The Everything share makes links too, through remote access's relay.
// The link's toast warns what it gives. A guest by it is asked about
// like any other, and once let in has every pane, in every window.
func TestAnEverythingLinkOpensInABrowser(t *testing.T) {
	r := newWebRig(t)
	r.echo("p6")
	r.do(FocusPane{Pane: "p6"})
	everythingLinks(t, r.linkRig)
	if sh := r.a.settings.Everything(); !sh.Who.Ask {
		t.Error("links ticked on, remote access does not ask about who comes by one")
	}
	link := newLinkTo(t, r.linkRig, settings.EverythingID)
	if n := r.a.st.Notices[len(r.a.st.Notices)-1]; !strings.Contains(n.Body, EverythingLinkWarning) {
		t.Errorf("the link's toast says %q", n.Body)
	}
	p := r.open(link)
	r.on(p, webJoin)
	r.page(p, "the keyboard in the name", `document.activeElement.tagName === "TEXTAREA"`)
	p.Type("Bob\r")
	r.on(p, webWaiting)
	var q Ask
	r.until("the user to be asked about Bob", func() string {
		i := slices.IndexFunc(r.a.st.Asks, func(q Ask) bool {
			return q.Title == "Someone calling themselves Bob asks to join "+settings.EverythingName
		})
		if i < 0 {
			return fmt.Sprintf("asked %+v", r.a.st.Asks)
		}
		q = r.a.st.Asks[i]
		return ""
	})
	if q.Also != "" || !strings.Contains(q.Text, "use this whole computer as you") {
		t.Errorf("asked %+v", q)
	}
	r.do(AskAnswered{ID: q.ID, Yes: true})
	r.on(p, webWindow)
	r.page(p, "every pane, the other window's too", `["p1", "p2", "p4", "p6"].every(id => kakelGuest.state().panes.includes(id))`)
	r.shows(p, "p6", "~$")
	r.page(p, "the keyboard in a terminal", `document.activeElement.tagName === "TEXTAREA"`)
	p.Type("from the guest")
	r.was("p6", "from the guest")

	// Links off: the guest goes.
	r.do(EditShare{ID: settings.EverythingID, Edit: func(sh *settings.Share) { sh.Who.Links = false }})
	r.until("the guest gone", func() string {
		if n := len(r.a.serving.clients); n != 0 {
			return fmt.Sprintf("%d still in", n)
		}
		return ""
	})
}

// everythingLinks turns remote access on through the rig's relay, with
// one-time links ticked, and waits for their place on the relay.
func everythingLinks(t *testing.T, r *linkRig) {
	t.Helper()
	dir := testhome.Dir(t)
	r.a.serving.hostKey, r.a.serving.allowed = filepath.Join(dir, "host_key"), filepath.Join(dir, "authorized_keys")
	r.a.shares.people = filepath.Join(dir, PeopleFile)
	_, priv, _ := ed25519.GenerateKey(rand.Reader)
	signer, err := ssh.NewSignerFromKey(priv)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(r.a.serving.allowed, []byte(authorizedLine(signer.PublicKey(), "laptop")+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = r.a.stopServing() })
	r.do(AddRelay{URL: r.url})
	relays := r.a.settings.Relays()
	r.do(EditShare{ID: settings.EverythingID, Edit: func(sh *settings.Share) { sh.Who.Links = true }})
	r.do(StartServing{NoPort: true, Relay: true, Pick: RelayPick{ID: relays[len(relays)-1].ID}})
	r.until("remote access's links on the relay", func() bool { return r.a.serving.links.reached })
}

// With Ask me each time off, an Everything link lets its guest in as
// soon as it says who it is, with nobody asked: the user is told, and
// the Window Log keeps it. The page shows the link until it is used.
func TestAnEverythingLinkWithoutAsking(t *testing.T) {
	r := newLinkRig(t)
	everythingLinks(t, r)
	r.do(EditShare{ID: settings.EverythingID, Edit: func(sh *settings.Share) { sh.Who.Ask = false }})
	if sh := r.a.settings.Everything(); sh.Who.Ask || !sh.Who.Links {
		t.Fatalf("remote access's who is %+v", sh.Who)
	}
	link := newLinkTo(t, r, settings.EverythingID)
	if got := shownLink(r, settings.EverythingID); got != link {
		t.Errorf("the page shows the link %q, not %q", got, link)
	}
	v := r.visit(link)
	if err := v.s.Join(t.Context(), "Bob", "Firefox on Linux"); err != nil {
		t.Fatal(err)
	}
	r.until("Bob let in, and the user told", func() bool {
		return slices.ContainsFunc(r.a.st.Notices, func(n Notice) bool { return n.Title == "Bob is in, by a one-time link" })
	})
	if len(r.a.st.Asks) != 0 {
		t.Errorf("the user was asked %+v", r.a.st.Asks)
	}
	if !strings.Contains(r.loggedNow(), "Bob is in, by a one-time link") {
		t.Error("the Window Log does not say Bob came in")
	}
	r.until("Bob in remote access", func() bool {
		return len(r.a.serving.clients) == 1 && !r.a.serving.clients[0].Waiting()
	})
	if got := shownLink(r, settings.EverythingID); got != "" {
		t.Errorf("used, the page still shows the link %q", got)
	}
	st := v.state("every pane", func(st guestconn.State) bool { return len(st.Panes) >= 4 })
	for _, id := range []string{"p1", "p2", "p4"} {
		if !slices.Contains(paneIDs(st), id) {
			t.Errorf("the guest is shown %v, not %s", paneIDs(st), id)
		}
	}
}
