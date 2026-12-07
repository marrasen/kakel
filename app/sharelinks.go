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

// sharePlace is a share's place at relay/s/, as served.
type sharePlace struct {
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
}

// madeLink is the link made at place pl that still waits to be opened,
// and when it runs out; "" once it is used, let go or out of time.
func (a *app) madeLink(pl *sharePlace) (string, time.Time) {
	if pl.link == "" || a.shares.server == nil || !a.shares.server.LinkWaiting(pl.linkSecret) {
		pl.link, pl.linkSecret, pl.linkUntil = "", serve.LinkSecret{}, time.Time{}
	}
	return pl.link, pl.linkUntil
}

// runSharePlace starts share sh's place for its links, or ends it, or
// starts it again on another relay, as sh now says.
func (a *app) runSharePlace(sh settings.Share, run *shareRun) error {
	w, was, pl := sh.Where, run.where, &run.links
	want := w.OnRelay && sh.Who.Links
	switch {
	case !want:
		// Links off, or the relay: whoever came in by a link goes.
		endWays(pl.way, pl.older)
		*pl = sharePlace{}
		return nil
	case pl.way != nil && (w.Relay != was.Relay || w.RelayVia != was.RelayVia):
		pl.older = stopWay(pl.way, pl.older)
		pl.way, pl.ln, pl.reached, pl.trouble, pl.troubled = nil, nil, false, "", false
	}
	if pl.way != nil {
		return nil
	}
	zipped, sig, ok := a.links.bundle()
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
	way, err := a.shares.server.Serve(serve.LinkDoor(ln, sh.ID))
	if err != nil {
		_ = ln.Close()
		return err
	}
	pl.way, pl.ln = way, ln
	return nil
}

// sharePlaceState hears how a share's place for its links is going.
func (a *app) sharePlaceState(id string, ln *relay.ShareListener, err error) {
	run := a.shares.runs[id]
	if run == nil || run.links.ln != ln {
		return
	}
	pl, name := &run.links, a.shareName(id)
	if err == nil {
		if !pl.reached {
			log.Printf("the links to %q open at %s", name, ln.Addr())
		}
		pl.reached, pl.trouble, pl.troubled = true, "", false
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
func (a *app) newShareLink(id string) error {
	sh, ok := a.settings.Share(id)
	switch {
	case !ok:
		return fmt.Errorf("there is no share %q", id)
	case !sh.Who.Links:
		return errors.New("turn on One-time links first")
	case !sh.On:
		return errors.New("turn the share on first: a link reaches it only while it is on")
	}
	run := a.shares.runs[id]
	switch {
	case run == nil || run.rl == nil || a.shares.server == nil:
		return errors.New("links go through a relay, and the share is not on one")
	case run.links.ln == nil && !a.links.hasClient():
		return errNoClient
	case run.links.ln == nil:
		return errors.New("links go through a relay, and the share is not on one")
	}
	secret, err := a.shares.server.NewLink(id, 0)
	if err != nil {
		return err
	}
	link, err := relay.NewShareLink(run.links.ln.Relay(), run.links.ln.ID(), secret.String())
	if err != nil {
		return err
	}
	run.links.link, run.links.linkSecret, run.links.linkUntil = link.String(), secret, time.Now().Add(serve.LinkFor)
	log.Printf("made a one-time link to %s", sh.Name)
	a.worked("Link copied", "Send it to one person. It lets them in once, within "+strconv.Itoa(int(serve.LinkFor/time.Minute))+
		" minutes. It opens in a web browser, or in kakel.", link.String())
	a.showSharing()
	return nil
}

// tellShareViews tells each share on the shares' server what it shows
// of itself, where that changed: as a web page or a kakel that joined by
// a link draws it. serve cuts it down to each client's own panes.
func (a *app) tellShareViews(focus string) {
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
// guest who is away, and where the host is. focus is the pane the host
// is in.
func (a *app) shareView(sh settings.Share, focus string) serve.ShareView {
	v := serve.ShareView{Host: a.ownName(), AwayFor: awayOf(sh.AwayMinutes)}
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
