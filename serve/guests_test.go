package serve

import (
	"errors"
	"net"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"
)

// A caller to a Named share by a link waits to say who it is, is asked
// about only once it has, and the user hears who it said.
func TestANamedShareWaitsForTheName(t *testing.T) {
	r := serveShares(t, []Share{{ID: "s1", Ask: true, Named: true}}, Config{})
	w, _ := r.link(t, "s1")
	waitFor(t, "the caller to be told to say who it is", func() bool { return w.WaitingFor() == WaitName })
	select {
	case a := <-r.asks:
		t.Fatalf("the user was asked about %v before it said who it is", a.c.Name)
	case <-time.After(200 * time.Millisecond):
	}
	if _, err := w.Attach(Open{ID: "p1"}, 80, 24); err == nil {
		t.Fatal("a caller that has not said who it is attached to a pane")
	}
	if err := w.Join("  Anna\x1b[31m  ", "Firefox on Linux"); err != nil {
		t.Fatalf("join: %v", err)
	}
	a := r.question(t)
	if name, about := a.c.Guest(); name != "Anna[31m" && name != "Anna" {
		t.Errorf("the user was told the caller is %q", name)
	} else if about != "Firefox on Linux" {
		t.Errorf("the user was told the caller is on %q", about)
	}
	waitFor(t, "the caller to be told it waits for the host", func() bool { return w.WaitingFor() == WaitHost })
	// Saying again changes nothing, and asks nothing more.
	if err := w.Join("Bertil", ""); err != nil {
		t.Errorf("join again: %v", err)
	}
	if name, _ := a.c.Guest(); name == "Bertil" {
		t.Error("saying again changed who the caller is")
	}
	a.answer <- true
	reaches(t, w, "p1")
	waitFor(t, "the caller to be told it waits no more", func() bool { return w.WaitingFor() == "" && !w.Waiting() })
}

// A Named share that does not ask lets the caller in once it has said
// who it is.
func TestANamedShareThatDoesNotAskLetsInOnceNamed(t *testing.T) {
	r := serveShares(t, []Share{{ID: "s1", Named: true}}, Config{})
	w, _ := r.link(t, "s1")
	waitFor(t, "the caller to be told to say who it is", func() bool { return w.WaitingFor() == WaitName })
	if got := w.Opens(); len(got) != 0 {
		t.Fatalf("a caller yet to say who it is was told of %v", ids(got))
	}
	if err := w.Join("Anna", ""); err != nil {
		t.Fatalf("join: %v", err)
	}
	reaches(t, w, "p1")
	select {
	case a := <-r.asks:
		t.Fatalf("the user was asked about %v", a.c.Name)
	default:
	}
}

// A caller that never says who it is is hung up on in the time the user
// has to answer, told nothing: the link is not spent, and opens again.
func TestACallerThatNeverSaysWhoItIsGoes(t *testing.T) {
	r := serveShares(t, []Share{{ID: "s1", Ask: true, Named: true}}, Config{AskFor: 300 * time.Millisecond})
	w, secret := r.link(t, "s1")
	if why := ended(t, w); why != "" {
		t.Errorf("the caller was told %q", why)
	}
	again, err := r.dialLink(t, secret)
	if err != nil {
		t.Fatalf("the link was spent by a caller that never said who it is: %v", err)
	}
	waitFor(t, "the caller to wait to say who it is", func() bool { return again.WaitingFor() == WaitName })
}

// A link to a Named share is spent as its caller says who it is, not as
// it signs in: of two that open it, the first to join has it.
func TestANamedShareSpendsItsLinkAtJoin(t *testing.T) {
	r := serveShares(t, []Share{{ID: "s1", Ask: true, Named: true}}, Config{})
	first, secret := r.link(t, "s1")
	// Told why it goes down its control channel, which must be open:
	// as a caller's is by the time it is asked who it is.
	waitFor(t, "the first caller to wait to say who it is", func() bool { return first.WaitingFor() == WaitName })
	second, err := r.dialLink(t, secret)
	if err != nil {
		t.Fatalf("a link opened once and not joined was spent: %v", err)
	}
	if err := second.Join("Bo", ""); err != nil {
		t.Fatalf("join: %v", err)
	}
	r.question(t)
	if err := first.Join("Anna", ""); err == nil {
		t.Error("a second caller joined by a link used already")
	}
	if why := ended(t, first); why != GoingUsed {
		t.Errorf("the second to join was told %q", why)
	}
	if _, err := r.dialLink(t, secret); goneWhy(err) != GoingUsed {
		t.Errorf("a link joined by is still good: %v", err)
	}
}

// A caller coming back to a seat before it said who it is still waits
// to say; one that said is not asked again to.
func TestComingBackBeforeSayingWhoYouAre(t *testing.T) {
	r := serveShares(t, []Share{{ID: "s1", Ask: true, Named: true}}, Config{})
	w, secret := r.link(t, "s1")
	mine, _ := aKey(t, "tab")
	if err := w.Keep(mine); err != nil {
		t.Fatalf("keep: %v", err)
	}
	_ = w.Close()
	waitFor(t, "the first to go", func() bool { return len(r.srv.Clients()) == 0 })
	back, err := r.dial(t, r.srv.Addr(), BackUser, secret.HostKeyCallback(), mine)
	if err != nil {
		t.Fatalf("come back: %v", err)
	}
	waitFor(t, "the caller back to be told to say who it is", func() bool { return back.WaitingFor() == WaitName })
	if err := back.Join("Anna", ""); err != nil {
		t.Fatalf("join: %v", err)
	}
	a := r.question(t)
	_ = back.Close()
	waitFor(t, "the second to go", func() bool { return len(r.srv.Clients()) == 0 })
	again, err := r.dial(t, r.srv.Addr(), BackUser, nil, mine)
	if err != nil {
		t.Fatalf("come back again: %v", err)
	}
	waitFor(t, "the caller back to wait for the host", func() bool { return again.WaitingFor() == WaitHost })
	c := r.client(t, "the one back", func(c *Client) bool { return c.Back() })
	if name, _ := c.Guest(); name != "Anna" {
		t.Errorf("the caller back is %q", name)
	}
	a.answer <- true
	reaches(t, again, "p1")
}

// A share that is not Named asks at once, as before, and tells a caller
// only that it waits for the host.
func TestAShareNotNamedAsksAtOnce(t *testing.T) {
	r := serveShares(t, []Share{{ID: "s1", Ask: true}}, Config{})
	w, _ := r.link(t, "s1")
	r.question(t)
	waitFor(t, "the caller to be told it waits for the host", func() bool { return w.WaitingFor() == WaitHost })
}

// Leaving ends the seat for good: the kept key brings nothing back.
func TestLeavingIsForGood(t *testing.T) {
	r := serveShares(t, []Share{{ID: "s1", Named: true}}, Config{})
	w, secret := r.link(t, "s1")
	mine, _ := aKey(t, "tab")
	if err := w.Keep(mine); err != nil {
		t.Fatalf("keep: %v", err)
	}
	if err := w.Join("Anna", ""); err != nil {
		t.Fatalf("join: %v", err)
	}
	reaches(t, w, "p1")
	if err := w.Leave(); err != nil {
		t.Fatalf("leave: %v", err)
	}
	if why := ended(t, w); why != GoingLeft {
		t.Errorf("the caller leaving was told %q", why)
	}
	if n := r.seatCount(); n != 0 {
		t.Errorf("%d seats are left", n)
	}
	if _, err := r.dial(t, r.srv.Addr(), BackUser, secret.HostKeyCallback(), mine); err == nil {
		t.Error("the key of a caller that left brought it back")
	}
}

// The share's view reaches its clients that are in, each with only the
// panes of its scope, and never one that waits.
func TestTheShareViewReachesItsClients(t *testing.T) {
	r := serveShares(t, []Share{{ID: "s1", Named: true}, {ID: "s2"}}, Config{})
	r.srv.SetShareView("s1", ShareView{Host: "Marcus", Lasting: true, AwayFor: -1, Folder: "Photos", Files: 1, Panes: []PaneView{
		{ID: "p1", Title: "one", Kind: "terminal", Icon: "bash", Cols: 80, Rows: 24, Asking: "a password"},
		{ID: "p3", Title: "secret", Kind: "terminal"},
	}})
	w, _ := r.link(t, "s1")
	waitFor(t, "the caller to wait", func() bool { return w.WaitingFor() == WaitName })
	if _, ok := w.ShareView(); ok {
		t.Fatal("a caller that waits was told the share's view")
	}
	if err := w.Join("Anna", ""); err != nil {
		t.Fatalf("join: %v", err)
	}
	var v ShareView
	waitFor(t, "the share's view", func() bool {
		var ok bool
		v, ok = w.ShareView()
		return ok
	})
	if v.Host != "Marcus" || !v.Lasting || v.AwayFor != -1 || v.Folder != "Photos" || v.Files != 1 {
		t.Errorf("the view is %+v", v)
	}
	if len(v.Panes) != 1 || v.Panes[0].ID != "p1" || v.Panes[0].Asking != "a password" || v.Panes[0].Icon != "bash" {
		t.Errorf("the panes are %+v, want p1 alone", v.Panes)
	}
	// A change reaches it.
	r.srv.SetShareView("s1", ShareView{Host: "Marcus", Panes: []PaneView{{ID: "p1", Title: "two", Kind: "terminal"}}})
	waitFor(t, "the changed view", func() bool {
		v, _ := w.ShareView()
		return len(v.Panes) == 1 && v.Panes[0].Title == "two" && v.Panes[0].Asking == ""
	})
	// Another share's client hears none of it.
	other, _ := r.link(t, "s2")
	reaches(t, other, "p2")
	if _, ok := other.ShareView(); ok {
		t.Error("another share's client was told the view")
	}
}

// A client of an older build that signs in to a Named share is sent away
// told to update, and never waits for ever.
func TestAnOlderClientIsToldToUpdate(t *testing.T) {
	r := serveShares(t, []Share{{ID: "s1", Named: true}}, Config{})
	secret, err := r.srv.NewLink("s1", 0)
	if err != nil {
		t.Fatalf("link: %v", err)
	}
	key, err := secret.Key()
	if err != nil {
		t.Fatalf("key: %v", err)
	}
	conn, err := ssh.Dial("tcp", r.srv.Addr(), &ssh.ClientConfig{
		User: WindowUser, Auth: []ssh.AuthMethod{ssh.PublicKeys(key)}, ClientVersion: "SSH-2.0-kakelserve_2 old",
		HostKeyCallback: secret.HostKeyCallback(), Timeout: 5 * time.Second,
	})
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	done := make(chan error, 1)
	go func() { done <- conn.Wait() }()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("an older client was left waiting")
	}
	if n := r.seatCount(); n != 0 {
		t.Errorf("%d seats are left of the older client", n)
	}
}

// A kakel speaking package guest's protocol, from before serve carried
// links, is let in to nothing and told a newer number, so it says the
// host runs a newer kakel rather than that the link is not valid. The
// link is not spent.
func TestAnOldGuestIsToldTheHostIsNewer(t *testing.T) {
	r := serveShares(t, []Share{{ID: "s1", Named: true}}, Config{})
	secret, err := r.srv.NewLink("s1", 0)
	if err != nil {
		t.Fatalf("link: %v", err)
	}
	link, err := secret.Key()
	if err != nil {
		t.Fatalf("key: %v", err)
	}
	own, _ := aKey(t, "guest")
	addr := r.linkDoor(t, "s1")
	conn, err := ssh.Dial("tcp", addr, &ssh.ClientConfig{
		User: "guest", Auth: []ssh.AuthMethod{ssh.PublicKeys(own, link)}, ClientVersion: "SSH-2.0-kakel_1",
		HostKeyCallback: secret.HostKeyCallback(), Timeout: 5 * time.Second,
	})
	if err != nil {
		t.Fatalf("an old guest could not sign in to be told: %v", err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	if got := string(conn.ServerVersion()); got != "SSH-2.0-kakel_2" {
		t.Errorf("the old guest was told %q", got)
	}
	if _, _, err := conn.OpenChannel("control@kakel", nil); err == nil {
		t.Error("an old guest opened a channel")
	}
	if len(r.srv.Clients()) != 0 || r.seatCount() != 0 {
		t.Error("an old guest is a client")
	}
	_ = conn.Close()
	// The link is still good for this kakel's page.
	w, err := r.dialLink(t, secret)
	if err != nil {
		t.Fatalf("the link was spent by the old guest: %v", err)
	}
	waitFor(t, "the caller to wait to say who it is", func() bool { return w.WaitingFor() == WaitName })
}

// linkDoor serves r's server through a LinkDoor to share, as linkhost
// does, and is its address.
func (r *shareRig) linkDoor(t *testing.T, share string) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := r.srv.Serve(LinkDoor(ln, share)); err != nil {
		t.Fatal(err)
	}
	return ln.Addr().String()
}

// Anywhere but a LinkDoor, a caller calling itself an old guest is
// nothing special: it is let in by its key or not at all, and its key
// is checked as anybody's.
func TestAnOldGuestOnlyAtALinkDoor(t *testing.T) {
	r := serveShares(t, []Share{{ID: "s1", Named: true}}, Config{})
	stranger, _ := aKey(t, "stranger")
	share := func() string {
		ln, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		if _, err := r.srv.Serve(ShareDoor(ln, "s1")); err != nil {
			t.Fatal(err)
		}
		return ln.Addr().String()
	}()
	for _, addr := range []string{r.srv.Addr(), share} {
		conn, err := ssh.Dial("tcp", addr, &ssh.ClientConfig{
			User: "guest", Auth: []ssh.AuthMethod{ssh.PublicKeys(stranger)}, ClientVersion: "SSH-2.0-kakel_1",
			HostKeyCallback: ssh.FixedHostKey(r.host.PublicKey()), Timeout: 5 * time.Second,
		})
		if err == nil {
			_ = conn.Close()
			t.Errorf("at %s, a stranger calling itself an old guest signed in", addr)
		}
	}
}

// goneWhy is why a sign-in was refused as gone, "" for another error.
func goneWhy(err error) string {
	var gone *GoneError
	if errors.As(err, &gone) {
		return gone.Why
	}
	return ""
}

// A link used, or run out, says so as it is refused.
func TestASpentLinkSaysWhy(t *testing.T) {
	r := serveShares(t, []Share{{ID: "s1"}}, Config{})
	_, secret := r.link(t, "s1")
	_, err := r.dialLink(t, secret)
	if why := goneWhy(err); why != GoingUsed {
		t.Errorf("a used link was refused with %v", err)
	}
	late, err := r.srv.NewLink("s1", time.Millisecond)
	if err != nil {
		t.Fatal(err)
	}
	time.Sleep(10 * time.Millisecond)
	_, err = r.dialLink(t, late)
	if why := goneWhy(err); why != GoingExpired {
		t.Errorf("a link that ran out was refused with %v", err)
	}
}

// Coming back to a seat that has ended says why it ended.
func TestComingBackToAnEndedSeatSaysWhy(t *testing.T) {
	for _, tc := range []struct {
		why string
		end func(r *shareRig, w *Window, c *Client)
	}{
		{GoingAway, func(r *shareRig, w *Window, c *Client) { _ = w.Close() }},
		{GoingKicked, func(r *shareRig, w *Window, c *Client) { _ = r.srv.Kick(c) }},
		{GoingLeft, func(r *shareRig, w *Window, c *Client) { _ = w.Leave() }},
	} {
		t.Run(tc.why, func(t *testing.T) {
			r := serveShares(t, []Share{{ID: "s1", AwayFor: 50 * time.Millisecond}}, Config{})
			w, secret := r.link(t, "s1")
			mine, _ := aKey(t, "tab")
			if err := w.Keep(mine); err != nil {
				t.Fatal(err)
			}
			reaches(t, w, "p1")
			c := r.client(t, "the guest", func(c *Client) bool { return c.Share() == "s1" })
			tc.end(r, w, c)
			waitFor(t, "the seat to end", func() bool { return r.seatCount() == 0 })
			_, err := r.dial(t, r.srv.Addr(), BackUser, secret.HostKeyCallback(), mine)
			if why := goneWhy(err); why != tc.why {
				t.Errorf("coming back was refused with %v, want %q", err, tc.why)
			}
		})
	}
	// A key nobody knew is refused as ever, with no why.
	r := serveShares(t, []Share{{ID: "s1"}}, Config{})
	stranger, _ := aKey(t, "stranger")
	if _, err := r.dial(t, r.srv.Addr(), BackUser, nil, stranger); err == nil || goneWhy(err) != "" {
		t.Errorf("a stranger coming back was refused with %v", err)
	}
}

// A guest signs in once with its own key and the link's, as BackUser:
// the first time the link lets it in, and after that its own key brings
// it back. Its seat ended, it is told why, not that the link was used.
func TestAGuestOffersItsOwnKeyThenTheLinks(t *testing.T) {
	r := serveShares(t, []Share{{ID: "s1", AwayFor: 100 * time.Millisecond}}, Config{})
	secret, err := r.srv.NewLink("s1", 0)
	if err != nil {
		t.Fatal(err)
	}
	link, _ := secret.Key()
	mine, _ := aKey(t, "tab")
	w, err := r.dial(t, r.srv.Addr(), BackUser, secret.HostKeyCallback(), mine, link)
	if err != nil {
		t.Fatalf("first sign-in: %v", err)
	}
	if err := w.Keep(mine); err != nil {
		t.Fatal(err)
	}
	reaches(t, w, "p1")
	_ = w.Close()
	waitFor(t, "the first to go", func() bool { return len(r.srv.Clients()) == 0 })
	back, err := r.dial(t, r.srv.Addr(), BackUser, secret.HostKeyCallback(), mine, link)
	if err != nil {
		t.Fatalf("coming back: %v", err)
	}
	reaches(t, back, "p1")
	if c := r.client(t, "the one back", func(c *Client) bool { return c.Share() == "s1" }); !c.Back() {
		t.Error("it came back as a new seat")
	}
	_ = back.Close()
	waitFor(t, "the seat to end", func() bool { return r.seatCount() == 0 })
	_, err = r.dial(t, r.srv.Addr(), BackUser, secret.HostKeyCallback(), mine, link)
	if why := goneWhy(err); why != GoingAway {
		t.Errorf("coming back too late was refused with %v", err)
	}
}

// Ending a share ends its seats, those away too, tells its clients why,
// and is heard; another share's seats stay.
func TestEndingAShare(t *testing.T) {
	ends := make(chan string, 8)
	r := serveShares(t, []Share{{ID: "s1"}, {ID: "s2"}}, Config{OnSeatEnd: func(share, why string) { ends <- share + " " + why }})
	w, _ := r.link(t, "s1")
	reaches(t, w, "p1")
	away, _ := r.link(t, "s1")
	mine, _ := aKey(t, "tab")
	if err := away.Keep(mine); err != nil {
		t.Fatal(err)
	}
	_ = away.Close()
	other, _ := r.link(t, "s2")
	reaches(t, other, "p2")
	waitFor(t, "three seats", func() bool { return r.seatCount() == 3 })
	r.srv.EndShare("s1", "window-closed")
	if why := ended(t, w); why != "window-closed" {
		t.Errorf("the client was told %q", why)
	}
	waitFor(t, "one seat", func() bool { return r.seatCount() == 1 })
	for range 2 {
		select {
		case e := <-ends:
			if e != "s1 window-closed" {
				t.Errorf("heard %q", e)
			}
		case <-time.After(5 * time.Second):
			t.Fatal("a seat's end was not heard")
		}
	}
}

// A key kept past its page comes back as KeptUser only to a share that
// is Lasting; the seat it would take stays as it was.
func TestAKeyKeptPastItsPageComesBackOnlyWhereLasting(t *testing.T) {
	r := serveShares(t, []Share{{ID: "s1", AwayFor: time.Minute}}, Config{})
	secret, err := r.srv.NewLink("s1", 0)
	if err != nil {
		t.Fatal(err)
	}
	link, _ := secret.Key()
	mine, _ := aKey(t, "tab")
	w, err := r.dial(t, r.srv.Addr(), BackUser, secret.HostKeyCallback(), mine, link)
	if err != nil {
		t.Fatal(err)
	}
	if err := w.Keep(mine); err != nil {
		t.Fatal(err)
	}
	reaches(t, w, "p1")
	if _, err := r.dial(t, r.srv.Addr(), KeptUser, secret.HostKeyCallback(), mine); err == nil {
		t.Fatal("a kept key came back to a share that is not Lasting")
	}
	time.Sleep(100 * time.Millisecond)
	if len(r.srv.Clients()) != 1 {
		t.Fatal("a kept key turned away took the seat on its way")
	}
	reaches(t, w, "p1")
	r.srv.SetShares([]Share{{ID: "s1", AwayFor: time.Minute, Lasting: true}})
	back, err := r.dial(t, r.srv.Addr(), KeptUser, secret.HostKeyCallback(), mine)
	if err != nil {
		t.Fatalf("a kept key did not come back to a Lasting share: %v", err)
	}
	reaches(t, back, "p1")
}

// An old kakel held to read the number it is told counts among the
// callers connecting: any key gets that far, so a loop of them must not
// get past handshakesAtOnce.
func TestHeldOldGuestsCountAsConnecting(t *testing.T) {
	r := serveShares(t, []Share{{ID: "s1", Named: true}}, Config{})
	addr := r.linkDoor(t, "s1")
	secret, err := r.srv.NewLink("s1", 0)
	if err != nil {
		t.Fatal(err)
	}
	for i := range handshakesAtOnce {
		stranger, _ := aKey(t, "stranger")
		conn, err := ssh.Dial("tcp", addr, &ssh.ClientConfig{
			User: "guest", Auth: []ssh.AuthMethod{ssh.PublicKeys(stranger)}, ClientVersion: "SSH-2.0-kakel_1",
			HostKeyCallback: secret.HostKeyCallback(), Timeout: 5 * time.Second,
		})
		if err != nil {
			t.Fatalf("old guest %d: %v", i, err)
		}
		t.Cleanup(func() { _ = conn.Close() })
	}
	key, err := secret.Key()
	if err != nil {
		t.Fatal(err)
	}
	if w, err := r.dial(t, addr, "", secret.HostKeyCallback(), key); err == nil {
		_ = w.Close()
		t.Error("a caller got in past as many old guests held as may connect at once")
	}
}

// A key kept past its page with KeepLasting comes back only while the
// share is Lasting, whatever user name it signs in as: the seat knows it
// for one, and the caller need not say. Once the share is not Lasting it
// brings back nothing, and the page's own key still does.
func TestALastingKeyIsCheckedWhateverItSignsInAs(t *testing.T) {
	r := serveShares(t, []Share{{ID: "s1", AwayFor: time.Minute, Lasting: true}}, Config{})
	secret, err := r.srv.NewLink("s1", 0)
	if err != nil {
		t.Fatal(err)
	}
	link, _ := secret.Key()
	tab, _ := aKey(t, "tab")
	kept, _ := aKey(t, "kept")
	w, err := r.dial(t, r.srv.Addr(), BackUser, secret.HostKeyCallback(), tab, link)
	if err != nil {
		t.Fatal(err)
	}
	if err := w.Keep(tab); err != nil {
		t.Fatal(err)
	}
	if err := w.KeepLasting(kept); err != nil {
		t.Fatalf("keep a key past the page: %v", err)
	}
	if err := w.KeepLasting(tab); err == nil {
		t.Error("the page's own key was kept past it too")
	}
	reaches(t, w, "p1")
	_ = w.Close()
	waitFor(t, "the tab to go", func() bool { return len(r.srv.Clients()) == 0 })
	back, err := r.dial(t, r.srv.Addr(), BackUser, secret.HostKeyCallback(), kept)
	if err != nil {
		t.Fatalf("a lasting key did not come back while the share is Lasting: %v", err)
	}
	reaches(t, back, "p1")
	_ = back.Close()
	waitFor(t, "the other tab to go", func() bool { return len(r.srv.Clients()) == 0 })

	r.srv.SetShares([]Share{{ID: "s1", AwayFor: time.Minute}})
	for _, user := range []string{BackUser, BackTo("s1"), KeptUser, ""} {
		if w, err := r.dial(t, r.srv.Addr(), user, secret.HostKeyCallback(), kept); err == nil {
			_ = w.Close()
			t.Errorf("as %q, a key kept past its page came back to a share no longer Lasting", user)
		}
	}
	// Lasting again: what was kept stays forgotten.
	r.srv.SetShares([]Share{{ID: "s1", AwayFor: time.Minute, Lasting: true}})
	if w, err := r.dial(t, r.srv.Addr(), BackUser, secret.HostKeyCallback(), kept); err == nil {
		_ = w.Close()
		t.Error("a key kept past its page came back after the share stopped being Lasting and began again")
	}
	r.srv.SetShares([]Share{{ID: "s1", AwayFor: time.Minute}})
	again, err := r.dial(t, r.srv.Addr(), BackUser, secret.HostKeyCallback(), tab)
	if err != nil {
		t.Fatalf("the page's own key did not come back: %v", err)
	}
	reaches(t, again, "p1")
	if err := again.KeepLasting(kept); err == nil {
		t.Error("a key was kept past its page by a share that is not Lasting")
	}
}

// A Named share waits for the name of a caller by a link only. A caller
// by the code, as Connect to Another kakel is, and one of its people by
// their own key are asked about at once: neither says a name, and would
// wait for ever.
func TestANamedShareWaitsForLinksOnly(t *testing.T) {
	anna, line := aKey(t, "anna@home")
	people, _ := ParseAllowed([]byte(line), "the test")
	r := serveShares(t, []Share{{ID: "s1", People: people, Code: true, Ask: true, Named: true}}, Config{})
	someone, _ := aKey(t, "someone")
	for _, try := range []struct {
		what, addr string
		key        ssh.Signer
		via        Via
	}{
		{"anna", r.srv.Addr(), anna, ViaPerson},
		{"the code", r.code, someone, ViaCode},
	} {
		w, err := r.dial(t, try.addr, "", nil, try.key)
		if err != nil {
			t.Fatalf("%s could not sign in: %v", try.what, err)
		}
		a := r.question(t)
		if a.c.Via() != try.via {
			t.Errorf("%s came in via %q", try.what, a.c.Via())
		}
		if got := w.WaitingFor(); got == WaitName {
			t.Errorf("%s is told to say who it is", try.what)
		}
		a.answer <- true
		reaches(t, w, "p1")
	}
	w, _ := r.link(t, "s1")
	waitFor(t, "the caller by a link to be told to say who it is", func() bool { return w.WaitingFor() == WaitName })
}
