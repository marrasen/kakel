package app

import (
	"context"
	"errors"
	"fmt"
	"log"
	"reflect"
	"slices"
	"strconv"
	"time"

	"github.com/marrasen/kakel/guestconn"
	"github.com/marrasen/kakel/jail"
	"github.com/marrasen/kakel/machines"
	"github.com/marrasen/kakel/relay"
	"github.com/marrasen/kakel/serve"
	"github.com/marrasen/kakel/settings"
)

// A share's one-time links, at relay/s/.
//
// A share with One-time links on and a relay ticked has a place of its
// own on that relay, relay/s/<id>/, beside its code's. The relay serves
// the web client there, so a link opens in any web browser, and the page
// offers Open in kakel to a computer that has kakel. The secret goes
// after the #, which the browser never sends to the relay, and the page
// checks the host's key by it.
//
// There is one place per share, not per link: a guest's page that lost
// its connection comes back to the same place, so it lasts as long as
// the share is on. Its id is kept in ShareCodesFile, so it is the same
// after a restart or a pause. Turning the share off closes the place and
// the relay keeps the id for it a while; only Remove Share… has the
// relay forget it.
//
// Its streams reach the shares' server through a serve.LinkDoor: a
// caller there reaches that one share, by a link of its own, or comes
// back to a seat it has. The share is Named, so a guest by a link says
// who it is before the user is asked about it.
//
// The Everything share may have links too, through remote access's own
// relay: a share of serve's on remote access's server, by EverythingID,
// that reaches everything and always asks. Its page warns beside New
// Link that the link lets whoever opens it use this whole computer.

// sharePlace is a share's place at relay/s/, as served.
type sharePlace struct {
	// where is where the share was as the place was last seen to.
	where settings.ShareWhere
	// way and ln are the place now, nil for none, and older those it had
	// before its relay changed, stopped: who came in by them stays.
	way   *serve.Way
	older []*serve.Way
	ln    *relay.ShareListener
	// reached says the relay has the place, trouble why not, and
	// troubled that a failure has been shown since it last had it.
	reached  bool
	trouble  string
	troubled bool
	// link is the last one-time link made to the share, its secret and
	// when it runs out: shown on the share's page until it is opened,
	// let go or runs out.
	link       string
	linkSecret serve.LinkSecret
	linkUntil  time.Time
	// linkAsked says New Link was pressed before the relay had the
	// place: the link is made as it does, since one made sooner would
	// open on nothing. It waits linkWaitFor at most; linkAsks counts the
	// presses, so a clock started by an earlier one leaves a later alone.
	linkAsked bool
	linkAsks  int
}

// linkWaitFor is how long New Link waits for the relay to have a share's
// place before it gives up: a link made much later, unasked, would
// overwrite whatever is on the clipboard by then.
const linkWaitFor = 15 * time.Second

// madeLink is the link made at place pl, served by srv, that still
// waits to be opened, and when it runs out; "" once it is used, let go
// or out of time.
func madeLink(srv *serve.Server, pl *sharePlace) (string, time.Time) {
	if pl.link == "" || srv == nil || !srv.LinkWaiting(pl.linkSecret) {
		pl.link, pl.linkSecret, pl.linkUntil = "", serve.LinkSecret{}, time.Time{}
	}
	return pl.link, pl.linkUntil
}

// runSharePlace starts share sh's place pl for its links, served by
// srv, or ends it, or starts it again on another relay, as sh now says.
func (a *app) runSharePlace(srv *serve.Server, sh settings.Share, pl *sharePlace) error {
	w, was := sh.Where, pl.where
	pl.where = w
	want := w.OnRelay && sh.Who.Links
	switch {
	case !want:
		// Links off, or the relay: whoever came in by a link goes.
		endWays(pl.way, pl.older)
		*pl = sharePlace{where: w}
		return nil
	case pl.way != nil && (w.Relay != was.Relay || w.RelayVia != was.RelayVia):
		pl.older = stopWay(pl.way, pl.older)
		pl.way, pl.ln, pl.reached, pl.trouble, pl.troubled = nil, nil, false, "", false
	}
	if pl.way != nil {
		return nil
	}
	zipped, sig, ok := a.shares.bundle()
	if !ok {
		// A build with no web client: the share runs, and New Link
		// says why it makes none.
		return nil
	}
	r, ok := a.settings.RelayByID(w.Relay)
	if !ok {
		return errors.New("its relay is no longer on the list")
	}
	u, err := relay.ParseURL(r.URL)
	if err != nil {
		return err
	}
	code, err := a.keptSharePlace(sh.ID)
	if err != nil {
		return err
	}
	client := relay.Client{Relay: u, Dialer: a.relayDialer(machines.ID(w.RelayVia), &throughRefused{})}
	id := sh.ID
	var ln *relay.ShareListener
	ln, err = relay.ListenShare(relay.ShareConfig{
		Relay: u, ID: code.Place, Token: code.PlaceToken, Bundle: relay.BundleHash(zipped), Serve: true, Dialer: client.Dialer,
		Upload:  func(ctx context.Context) error { return client.PutBundle(ctx, zipped, string(sig)) },
		OnState: func(err error) { post(a, func() { a.sharePlaceState(id, ln, err) }) },
	})
	if err != nil {
		return err
	}
	way, err := srv.Serve(serve.LinkDoor(ln, sh.ID))
	if err != nil {
		_ = ln.Close()
		return err
	}
	pl.way, pl.ln = way, ln
	return nil
}

// sharePlaceState hears how a share's place for its links is going.
func (a *app) sharePlaceState(id string, ln *relay.ShareListener, err error) {
	pl := a.linksPlace(id)
	if pl == nil || pl.ln != ln {
		return
	}
	name := a.shareName(id)
	if err == nil {
		if !pl.reached {
			log.Printf("the links to %q open at %s", name, ln.Addr())
		}
		pl.reached, pl.trouble, pl.troubled = true, "", false
		if pl.linkAsked {
			pl.linkAsked = false
			if err := a.newShareLink(id); err != nil {
				a.failed("Couldn't make a link", err.Error())
			}
		}
		a.showServing()
		return
	}
	why := err.Error()
	if errors.Is(err, relay.ErrUpdateRelay) {
		why = "the relay is too old for links to shares: it has to be updated"
	}
	if why != pl.trouble {
		log.Printf("couldn't put the links to %q on the relay: %s; trying again", name, why)
	}
	if !pl.troubled {
		pl.troubled = true
		a.failed("Couldn't put the links to "+name+" on the relay", why+"\n\nkakel keeps trying.")
		a.problem()
	}
	pl.reached, pl.trouble = false, why
	a.showServing()
}

// linksPlace is the place for the links of the share with id, nil for a
// share that is not served now.
func (a *app) linksPlace(id string) *sharePlace {
	if id == settings.EverythingID {
		return &a.serving.links
	}
	if run := a.shares.runs[id]; run != nil {
		return &run.links
	}
	return nil
}

// everythingShare is the Everything share as remote access's server
// takes it, for those who come by its links: they reach everything, say
// who they are first, and are asked about as its Ask me each time says.
// With it off, a link lets its guest in unasked, to reach this computer
// from a browser with nobody at it to press Allow; the user is told.
func everythingShare(sh settings.Share) serve.Share {
	return serve.Share{ID: settings.EverythingID, Ask: sh.Who.Ask, Named: true, AwayFor: awayOf(sh.AwayMinutes)}
}

// applyEverythingLinks has remote access take the Everything share's
// one-time links while it is on through a relay with links ticked, and
// no longer otherwise: whoever came in by one goes.
func (a *app) applyEverythingLinks() error {
	srv := a.serving.server
	if srv == nil || a.settings == nil {
		// Its server closed its place with everything else.
		a.serving.links, a.serving.view = sharePlace{}, nil
		return nil
	}
	sh := a.settings.Everything()
	sh.Who.Links = sh.Who.Links && sh.Where.OnRelay && a.serving.relay != nil
	if sh.Who.Links {
		srv.SetShares([]serve.Share{everythingShare(sh)})
	}
	err := a.runSharePlace(srv, sh, &a.serving.links)
	if !sh.Who.Links || err != nil {
		srv.SetShares(nil)
		a.serving.view = nil
	}
	return err
}

// keptSharePlace is share id's code as kept, with an id and a token for
// its links' place, made and kept the first time.
func (a *app) keptSharePlace(id string) (shareCode, error) {
	c := a.shareCodeOf(id)
	if c.Place != "" && c.PlaceToken != "" {
		return c, nil
	}
	c.Place, c.PlaceToken = relay.NewShareID(), relay.NewToken()
	return c, a.keepShareCode(id, c)
}

// endSharePlace has the relay of share sh forget the place its links
// had, as code kept it: the share was removed. It goes on a goroutine of
// its own, and a relay that cannot be reached is only logged: it lets go
// of the place by itself in a day.
func (a *app) endSharePlace(sh settings.Share, code shareCode) {
	if code.Place == "" || a.settings == nil {
		return
	}
	r, ok := a.settings.RelayByID(sh.Where.Relay)
	if !ok {
		return
	}
	u, err := relay.ParseURL(r.URL)
	if err != nil {
		return
	}
	client := relay.Client{Relay: u, Dialer: a.relayDialer(machines.ID(sh.Where.RelayVia), &throughRefused{})}
	ctx := a.ctx
	if ctx == nil {
		ctx = context.Background()
	}
	go func() {
		if err := client.EndShare(ctx, code.Place, code.PlaceToken); err != nil {
			log.Printf("couldn't tell the relay the links to %q are over: %v", sh.Name, err)
		}
	}()
}

// newShareLink makes a one-time link to a share and copies it: one that
// opens at the share's place on its relay, in a web browser or in kakel.
// A share that is off is turned on first: a link is for letting someone
// in now. Remote access's Everything share is not: it is turned on by
// its own switch alone.
func (a *app) newShareLink(id string) error {
	sh, ok := a.settings.Share(id)
	if ok && id != settings.EverythingID && !sh.On && sh.Who.Links && sh.Where.OnRelay {
		if err := a.turnShare(id, true); err != nil {
			return err
		}
		sh, ok = a.settings.Share(id)
	}
	srv, pl := a.shares.server, a.linksPlace(id)
	if id == settings.EverythingID {
		srv, sh.On = a.serving.server, a.serving.server != nil
	}
	switch {
	case !ok:
		return fmt.Errorf("there is no share %q", id)
	case !sh.Who.Links:
		return errors.New("turn on One-time links first")
	case !sh.On:
		return errors.New("turn the share on first: a link reaches it only while it is on")
	case srv == nil || pl == nil || pl.ln == nil && a.shares.hasClient():
		return errors.New("links go through a relay, and the share is not on one")
	case pl.ln == nil:
		return errNoClient
	case !pl.reached && id != settings.EverythingID:
		// Made once the relay has the place, which a share just turned
		// on is still reaching.
		a.waitForLinkPlace(id, pl)
		return nil
	}
	secret, err := srv.NewLink(id, 0)
	if err != nil {
		return err
	}
	link, err := relay.NewShareLink(pl.ln.Relay(), pl.ln.ID(), secret.String())
	if err != nil {
		return err
	}
	pl.link, pl.linkSecret, pl.linkUntil = link.String(), secret, time.Now().Add(serve.LinkFor)
	log.Printf("made a one-time link to %s", sh.Name)
	body := "Send it to one person. It lets them in once, within " + strconv.Itoa(int(serve.LinkFor/time.Minute)) +
		" minutes. It opens in a web browser, or in kakel."
	if id == settings.EverythingID {
		body += " " + EverythingLinkWarning
	}
	a.worked("Link copied", body, link.String())
	a.showSharing()
	return nil
}

// waitForLinkPlace has New Link wait for the relay to have pl, share
// id's place, and gives up after linkWaitFor, saying so.
func (a *app) waitForLinkPlace(id string, pl *sharePlace) {
	if pl.linkAsked {
		return
	}
	pl.linkAsked = true
	pl.linkAsks++
	ask := pl.linkAsks
	wait := a.shares.linkWait
	if wait == 0 {
		wait = linkWaitFor
	}
	time.AfterFunc(wait, func() {
		post(a, func() {
			if !pl.linkAsked || pl.linkAsks != ask {
				return
			}
			pl.linkAsked = false
			if a.linksPlace(id) != pl {
				// The share went off meanwhile, or started again: the
				// press is over with it.
				return
			}
			a.failed("Couldn't make a link", "The relay hasn't answered.")
			a.showSharing()
		})
	})
	a.showSharing()
}

// EverythingLinkWarning is what the Everything share says of its links.
const EverythingLinkWarning = "This link lets whoever opens it use this whole computer as you."

// tellShareViews tells each share on the shares' server what it shows
// of itself, where that changed: as a web page or a kakel that joined by
// a link draws it. serve cuts it down to each client's own panes.
func (a *app) tellShareViews(focus string) {
	if srv := a.serving.server; srv != nil && a.serving.links.way != nil && a.settings != nil {
		v := a.shareView(a.settings.Everything(), focus)
		if a.serving.view == nil || !reflect.DeepEqual(*a.serving.view, v) {
			a.serving.view = &v
			srv.SetShareView(settings.EverythingID, v)
		}
	}
	srv := a.shares.server
	if srv == nil {
		return
	}
	if a.shares.views == nil {
		a.shares.views = map[string]serve.ShareView{}
	}
	for _, sh := range a.liveShares() {
		v := a.shareView(sh, focus)
		if was, ok := a.shares.views[sh.ID]; ok && reflect.DeepEqual(was, v) {
			continue
		}
		a.shares.views[sh.ID] = v
		srv.SetShareView(sh.ID, v)
	}
}

// shareView is what share sh shows of itself: who shares it, its panes
// with their titles, kinds and sizes, its folder, how long it keeps a
// guest who is away, whether one by a link may come back from another
// tab, and where the host is. focus is the pane the host is in.
func (a *app) shareView(sh settings.Share, focus string) serve.ShareView {
	v := serve.ShareView{Host: a.ownName(), AwayFor: awayOf(sh.AwayMinutes), Lasting: sh.Who.Links && sh.Who.Lasting}
	sc, scoped := shareScopeOf(sh)
	var panes []string
	if scoped {
		panes = a.servedScope(sc).Panes
		if n := len(sc.Folders); n > 0 {
			// The page has one folder: the share's, or the top of its
			// folders, each named there. The view has one right for
			// them all, so it is the narrowest: a read-only folder never
			// shows buttons to change it. Each folder's own rights are
			// still what its jail lets be done.
			v.Files, v.Folder, v.Folders = narrowestMay(sc.Folders), sc.Folders[0].Name, uint32(n)
			if n > 1 {
				v.Folder = "Folders"
			}
		}
	}
	for _, p := range a.st.Panes {
		if servedKind(p.Kind) == "" || scoped && !slices.Contains(panes, p.ID) {
			continue
		}
		pv := serve.PaneView{ID: p.ID, Title: kindWord(p.Kind), Kind: string(guestconn.KindOther), Icon: a.sharedPicture(p)}
		if p.Kind == KindFileManager && p.Machine == machines.Local && p.On == "" && v.Files != jail.None {
			pv.Kind = string(guestconn.KindFiles)
		}
		if t := a.terminal(p.ID); t != nil {
			size := t.Size()
			pv.Kind, pv.Title, pv.Ended = string(guestconn.KindTerminal), sharedTitle(p), p.Ended
			pv.Asking, pv.Cols, pv.Rows = t.SecretAsked(), size.Cols, size.Rows
		}
		if p.ID == focus {
			v.Focus = p.ID
		}
		v.Panes = append(v.Panes, pv)
	}
	if v.Focus == "" && scoped {
		// The host is in a pane the share does not give: where they
		// are in a window it does is where its guests follow them.
		for _, n := range sc.Windows {
			if w := a.winByID(n); w != nil && !w.gone {
				if f := a.focusIn(w); slices.ContainsFunc(v.Panes, func(p serve.PaneView) bool { return p.ID == f }) {
					v.Focus = f
					break
				}
			}
		}
	}
	return v
}

// narrowestMay is the least any of folders lets be done.
func narrowestMay(folders []serve.Folder) jail.May {
	least := folders[0].May
	for _, f := range folders[1:] {
		least = min(least, f.May)
	}
	return least
}

// screensFor is pane id as client c is shown it as screens: a terminal,
// as a web page or a kakel that joined by a link draws one. It is called
// from a goroutine of the server's. A client held to a share is shown
// only its own panes.
func (a *app) screensFor(c *serve.Client, id string) (serve.PaneSource, error) {
	return onApp(a, func() (serve.PaneSource, error) {
		if sc := c.Scope(); sc != nil && !slices.Contains(sc.Panes, id) {
			return nil, serve.ErrNotShared
		}
		t := a.terminal(id)
		if t == nil {
			return nil, serve.ErrNotShared
		}
		return t, nil
	})
}
