package app

import (
	"bytes"
	"errors"
	"io/fs"
	"net"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/marrasen/gunim"
	"github.com/marrasen/gunim/driver"
	"github.com/marrasen/gunim/geom"
	"github.com/marrasen/gunim/gunimtest"
	"github.com/marrasen/gunim/single"

	"github.com/marrasen/kakel/guestconn"
	"github.com/marrasen/kakel/internal/testhome"
	"github.com/marrasen/kakel/relay"
	"github.com/marrasen/kakel/screen"
	"github.com/marrasen/kakel/settings"
)

// joinRig is a link rig whose kakel joins its own shares: the share is
// of the first window, and what is joined opens in the second. The host
// is called Anna.
type joinRig struct{ *linkRig }

func newJoinRig(t *testing.T) *joinRig {
	t.Helper()
	r := &joinRig{newLinkRig(t)}
	r.a.shares.name = "Anna"
	t.Cleanup(func() {
		r.a.closeJoined()
		r.drain()
	})
	return r
}

// shareFromP1 shares the first window with the host in p1, and puts the
// second window in front, where the shares joined open.
func (r *joinRig) shareFromP1(canType bool) hostShare {
	r.t.Helper()
	r.do(FocusPane{Pane: "p1"})
	l := r.share(canType)
	r.a.front(r.two)
	r.a.publish()
	return l
}

// asked waits for the question titled title, and returns it.
func (r *joinRig) asked(title string) Ask {
	r.t.Helper()
	var q Ask
	r.until("to be asked "+title, func() bool {
		i := slices.IndexFunc(r.a.st.Asks, func(q Ask) bool { return q.Title == title })
		if i >= 0 {
			q = r.a.st.Asks[i]
		}
		return i >= 0
	})
	return q
}

// joinedOnly is the one share joined there is.
func (r *joinRig) joinedOnly() JoinedShare {
	r.t.Helper()
	all := r.a.joinedState()
	if len(all) != 1 {
		r.t.Fatalf("the shares joined are %+v", all)
	}
	return all[0]
}

// joinIn joins the share l as Bob, from the question on: the host lets
// Bob in, typing or only watching, and the first pane opens here.
func (r *joinRig) joinIn(l hostShare, canType bool) JoinedShare {
	r.t.Helper()
	q := r.asked("Join a share")
	r.do(AskAnswered{ID: q.ID, Yes: true, Answers: []string{"Bob"}})
	if canType != r.mayType(l.ID) {
		r.do(EditShare{ID: l.ID, Edit: func(sh *settings.Share) { sh.May.Type = canType }})
	}
	r.answer(l.ID, true)
	r.until("a pane of the share here", func() bool {
		all := r.a.joinedState()
		return len(all) == 1 && all[0].Stands == JoinedIn && slices.ContainsFunc(all[0].Panes, func(p JoinedPane) bool { return p.Here != "" })
	})
	if r.hereOf("p1") == "" {
		r.t.Fatalf("the first pane shown is not the host's first: %+v", r.joinedOnly())
	}
	return r.joinedOnly()
}

// mayType reports whether share id lets its guests type.
func (r *joinRig) mayType(id string) bool {
	sh, _ := r.a.settings.Share(id)
	return sh.May.Type
}

// hereOf is the pane here that shows the host's pane hostID.
func (r *joinRig) hereOf(hostID string) string {
	r.t.Helper()
	for _, p := range r.joinedOnly().Panes {
		if p.ID == hostID {
			return p.Here
		}
	}
	return ""
}

// A link handed over from outside kakel shows the share in the Machines
// pane, and asks first, Enter alone cancelling: the host is not asked
// until the user says Join. The host is told the guest's kakel, lets it
// in, and the host's terminal opens here as an ordinary pane, named for
// the host, which shows what the host's shows and takes what is typed.
// The link opened again is the share there is.
func TestALinkJoinsInTheMachinesPane(t *testing.T) {
	r := newJoinRig(t)
	l := r.shareFromP1(true)
	r.a.handover(single.Handover{Args: []string{l.Link}})
	q := r.asked("Join a share")
	if !q.Careful || len(q.Values) != 1 || q.Values[0] == "" || len(q.Prompts) != 1 {
		t.Errorf("asked %+v", q)
	}
	if !slices.ContainsFunc(r.a.st.Panes, func(p Pane) bool { return p.Kind == KindServers }) {
		t.Error("the Machines pane is not shown")
	}
	if got := r.joinedOnly(); got.Stands != JoinedAsking || got.Relay != kakelHost(t, l.Link) {
		t.Errorf("the card is %+v", got)
	}
	r.settle()
	if in := r.guests(l.ID); len(in) != 0 {
		t.Fatalf("the host was asked before Join: %+v", in)
	}
	// An empty name asks again.
	r.do(AskAnswered{ID: q.ID, Yes: true, Answers: []string{"  "}})
	again := r.asked("Join a share")
	if again.ID == q.ID || again.Problem == "" {
		t.Errorf("asked again %+v", again)
	}
	got := r.joinIn(l, true)
	if len(r.a.shares.clients) != 1 {
		t.Fatalf("the host has %d guests", len(r.a.shares.clients))
	}
	if _, about := r.a.shares.clients[0].Guest(); about != GuestAbout() || !strings.HasPrefix(about, "kakel ") {
		t.Errorf("the host is told the guest has %q", about)
	}
	// A share's guests set the size of what they show, unless the share
	// says otherwise.
	if got.Host != "Anna" || !got.CanType || got.HostSizes {
		t.Errorf("the share is %+v", got)
	}
	id := r.hereOf("p1")
	p := r.a.paneNamed(id)
	if p.Joined != got.Key || p.From != "Anna" || p.Kind != KindTerminal || r.a.ownerOf(id) != r.two {
		t.Fatalf("the pane here is %+v", p)
	}
	r.progs["p1"].say("hello from the host\r\n")
	r.until("the pane here to show it", func() bool {
		sh := r.a.shells.Get(id)
		return sh != nil && strings.Contains(sh.T.Text(), "hello from the host")
	})
	r.a.terminal(id).Send([]byte("from the guest"))
	r.until("the host's terminal to be typed into", func() bool {
		return strings.Contains(r.progs["p1"].sent(), "from the guest")
	})

	// The same link again: the share there is, asked nothing.
	r.do(JoinShare{Link: l.Link})
	r.a.handover(single.Handover{Args: []string{l.Link}})
	r.drain()
	if n := len(r.a.joinedState()); n != 1 || len(r.a.st.Asks) != 0 {
		t.Fatalf("%d shares joined, asking %+v", n, r.a.st.Asks)
	}
	if open := r.a.whatIsOpen(); !slices.Contains(open, "1 share joined") {
		t.Errorf("Exit says %q", open)
	}
}

// A share joined from inside kakel asks too, with Join picked by Enter.
func TestAJoinFromKakelAsksWithJoinFirst(t *testing.T) {
	r := newJoinRig(t)
	l := r.shareFromP1(true)
	r.do(JoinShare{Link: l.Link})
	if q := r.asked("Join a share"); q.Careful {
		t.Errorf("asked %+v", q)
	}
}

// Leaving closes the share's panes here, the host's stay, and the card
// says it is over; Remove takes the card away.
func TestLeavingAShareClosesItsPanesHere(t *testing.T) {
	r := newJoinRig(t)
	l := r.shareFromP1(true)
	r.do(JoinShare{Link: l.Link})
	j := r.joinIn(l, true)
	id := r.hereOf("p1")
	r.do(LeaveShare{Share: j.Key})
	if r.a.has(id) {
		t.Error("the share's pane stays here")
	}
	if got := r.joinedOnly(); got.Stands != JoinedOver || got.Title == "" {
		t.Errorf("the card is %+v", got)
	}
	r.until("the host to see the guest go", func() bool { return len(r.guests(l.ID)) == 0 })
	if !r.a.has("p1") {
		t.Fatal("the host's pane closed")
	}
	if open := r.a.whatIsOpen(); slices.ContainsFunc(open, func(s string) bool { return strings.Contains(s, "joined") }) {
		t.Errorf("Exit says %q", open)
	}
	r.do(ForgetShare{Share: j.Key})
	if n := len(r.a.joinedState()); n != 0 {
		t.Errorf("%d cards after Remove", n)
	}
}

// Closing a pane of a share closes it here alone: the host keeps it, and
// the card offers it to open in a tab again.
func TestClosingASharesPaneLeavesTheHostsOpen(t *testing.T) {
	r := newJoinRig(t)
	l := r.shareFromP1(true)
	r.do(JoinShare{Link: l.Link})
	j := r.joinIn(l, true)
	id := r.hereOf("p1")
	r.do(ClosePane{Pane: id})
	r.until("the pane to close", func() bool { return !r.a.has(id) })
	if r.hereOf("p1") != "" || r.joinedOnly().Stands != JoinedIn {
		t.Errorf("the card is %+v", r.joinedOnly())
	}
	r.settle()
	if !r.a.has("p1") {
		t.Fatal("the host's pane closed")
	}
	r.do(OpenShared{Share: j.Key, Pane: "p2"})
	r.until("the second pane here", func() bool { return r.hereOf("p2") != "" })
	if p := r.a.paneNamed(r.hereOf("p2")); p.Title != "second" || p.Joined != j.Key {
		t.Errorf("opened %+v", p)
	}
}

// A guest that may not type watches: an agent cannot be given its panes
// to type in, and what is typed does not reach the host.
func TestAWatchOnlyShareIsWatchedByAnAgent(t *testing.T) {
	r := newJoinRig(t)
	l := r.shareFromP1(false)
	r.do(JoinShare{Link: l.Link})
	j := r.joinIn(l, false)
	if j.CanType {
		t.Fatal("the share says the guest may type")
	}
	id := r.hereOf("p1")
	if !r.a.onlyWatched(id) {
		t.Error("an agent may type in a watch-only share's pane")
	}
}

// With Type, an agent may type in a share's pane like in any other.
func TestATypeShareCanBeHandedToAnAgent(t *testing.T) {
	r := newJoinRig(t)
	l := r.shareFromP1(true)
	r.do(JoinShare{Link: l.Link})
	r.joinIn(l, true)
	id := r.hereOf("p1")
	if r.a.onlyWatched(id) {
		t.Error("an agent only watches a share the guest may type in")
	}
}

// Arrange like the host puts the share's panes here as the host has
// them, those not open yet opening as they are reached.
func TestArrangeLikeTheHostOpensEveryPane(t *testing.T) {
	r := newJoinRig(t)
	l := r.shareFromP1(true)
	r.do(JoinShare{Link: l.Link})
	j := r.joinIn(l, true)
	// The host's layout can come a moment after its first pane: until it
	// does, there is nothing to arrange like.
	r.until("the host's layout", func() bool { return len(r.a.joined[j.Key].st.Layout) > 0 })
	r.do(ArrangeLikeHost{Share: j.Key})
	r.until("both of the host's terminals here", func() bool { return r.hereOf("p1") != "" && r.hereOf("p2") != "" })
	one, two := r.a.paneNamed(r.hereOf("p1")), r.a.paneNamed(r.hereOf("p2"))
	if one.Window != two.Window || one.Joined != j.Key || two.Joined != j.Key {
		t.Errorf("arranged %+v and %+v", one, two)
	}
}

// Follow puts the pane the host is in in front here as the host moves.
func TestFollowingTheHost(t *testing.T) {
	r := newJoinRig(t)
	l := r.shareFromP1(true)
	r.do(JoinShare{Link: l.Link})
	j := r.joinIn(l, true)
	r.do(FollowHost{Share: j.Key, On: true})
	if !r.joinedOnly().Follows {
		t.Fatal("Follow is not on")
	}
	// The host moves to its second terminal.
	r.do(FocusPane{Pane: "p2"})
	r.a.front(r.two)
	r.until("the second terminal in front here", func() bool {
		id := r.hereOf("p2")
		return id != "" && r.a.st.Focus == id
	})
}

// The guest's kakel says how big the panes here are, where the host lets
// it: their room here is asked of the host for its terminal.
func TestTheGuestSetsTheSizeWhereLetTo(t *testing.T) {
	r := newJoinRig(t)
	l := r.shareFromP1(true)
	r.do(JoinShare{Link: l.Link})
	j := r.joinIn(l, true)
	if j.HostSizes {
		t.Fatal("the host sets the size")
	}
	sh := r.a.shells.Get(r.hereOf("p1"))
	sh.Resize(61, 17)
	room := sh.T.ScreenRoom()
	r.until("the host's terminal at the size", func() bool {
		size := r.a.terminal("p1").Size()
		return size.Cols == room.Cols && size.Rows == room.Rows
	})
	if room.Cols < 50 || room.Rows < 10 {
		t.Errorf("the room here is %+v", room)
	}
}

// A pane of a share is saved in a layout as the host's pane of that
// share, and the layout opened opens it from the share again.
func TestASharesPaneIsSavedInALayout(t *testing.T) {
	r := newJoinRig(t)
	r.a.openWindow = func(_ *gunim.Window, _ geom.Point, s geom.Size, _ *driver.Placement) (gunim.Client, *gunim.Window, error) {
		w := gunimtest.New(t, s, nil)
		return w.Client(), w, nil
	}
	l := r.shareFromP1(true)
	r.do(JoinShare{Link: l.Link})
	j := r.joinIn(l, true)
	saved, _, _, err := r.a.saveLayout(SaveLayout{Window: r.two.id, Name: "Pairing"})
	if err != nil {
		t.Fatal(err)
	}
	want := settings.SavedPane{Kind: settings.LayoutTerminal, Share: j.Key, SharePane: "p1", ShareHost: "Anna"}
	found := false
	for _, p := range saved.Panes {
		found = found || reflect.DeepEqual(p, want)
	}
	if !found {
		t.Fatalf("the layout keeps %+v", saved.Panes)
	}
	id := r.hereOf("p1")
	r.do(ClosePane{Pane: id})
	r.until("the pane to close", func() bool { return !r.a.has(id) })
	if err := r.a.openLayoutOf(saved); err != nil {
		t.Fatal(err)
	}
	r.a.publish()
	r.until("the host's pane open again from the layout", func() bool {
		again := r.hereOf("p1")
		return again != "" && r.a.paneNamed(again).Kind == KindTerminal
	})
}

// A connection lost is made again by itself: the card says it is lost
// meanwhile, and the pane here stays, showing the host's terminal again
// once back.
func TestALostConnectionComesBack(t *testing.T) {
	r := newJoinRig(t)
	l := r.shareFromP1(true)
	r.do(JoinShare{Link: l.Link})
	j := r.joinIn(l, true)
	id := r.hereOf("p1")
	jj := r.a.joined[j.Key]
	gen := jj.gen
	// The network drops: the connection closes under the guest.
	_ = jj.s.Close()
	r.until("back in", func() bool { return jj.gen > gen && jj.stands == JoinedIn && r.hereOf("p1") == id })
	if !r.a.has(id) {
		t.Fatal("the pane closed")
	}
	r.progs["p1"].say("after the drop\r\n")
	r.until("the pane here to show it", func() bool {
		sh := r.a.shells.Get(id)
		return sh != nil && strings.Contains(sh.T.Text(), "after the drop")
	})
}

// The share's folder opens in a Files pane of the share, sandboxed as
// another person's files are: to look at only while Files says Look,
// and to change once the host says Change. Its files are the host's.
func TestASharesFolderOpensSandboxed(t *testing.T) {
	r := newJoinRig(t)
	files := newFakeFiles(t)
	r.a.files = files
	dir := filepath.Join(testhome.Dir(t), "Reports")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "plan.txt"), []byte("THE CONTENTS"), 0o644); err != nil {
		t.Fatal(err)
	}
	r.do(FocusPane{Pane: "p1"})
	l := r.shareWith(guestconn.FilesLook, dir)
	r.a.front(r.two)
	r.a.publish()
	r.do(JoinShare{Link: l.Link})
	j := r.joinIn(l, true)
	if j.Files != guestconn.FilesLook || j.Folder != "Reports" {
		t.Fatalf("the share is %+v", j)
	}
	r.do(OpenSharedFolder{Share: j.Key})
	if len(files.opened) != 1 {
		t.Fatalf("%d Files panes opened", len(files.opened))
	}
	o := files.opened[0]
	if !o.Sandboxed || !o.ReadOnly || o.TopName != "Reports" || o.Transfer != nil || o.PlaceMenu != nil || o.Visit != nil {
		t.Errorf("the folder opens with %+v", o)
	}
	i := slices.IndexFunc(r.a.st.Panes, func(p Pane) bool { return p.Kind == KindFileManager && p.Joined == j.Key })
	if i < 0 {
		t.Fatal("no Files pane of the share")
	}
	// Read off the program's goroutine: the folder waits for its channel,
	// which the program hands over.
	listed := make(chan []fs.DirEntry, 1)
	go func() {
		// The share's folder, by its name, at the top of what it gives.
		names, err := o.FS.ReadDir(t.Context(), "/Reports")
		if err != nil {
			t.Error(err)
		}
		listed <- names
	}()
	var names []fs.DirEntry
	r.until("the host's folder listed", func() bool {
		select {
		case names = <-listed:
			return true
		default:
			return false
		}
	})
	if !slices.ContainsFunc(names, func(e fs.DirEntry) bool { return e.Name() == "plan.txt" }) {
		t.Errorf("the folder lists %v", names)
	}
	jj := r.a.joined[j.Key]
	if !jj.lookOnly {
		t.Fatal("the folder may be changed")
	}
	r.do(EditShare{ID: l.ID, Edit: func(sh *settings.Share) { sh.May.Files = settings.FilesChange }})
	r.until("the folder to be told it may change", func() bool { return !jj.lookOnly })
	if j := r.joinedOnly(); j.Files != guestconn.FilesChange {
		t.Errorf("the card says %+v", j.Files)
	}
}

// The page's Open in Browser opens the link whole, its secret and all,
// in the browser; what is logged has none of the secret.
func TestOpenInBrowserOpensTheLinkWhole(t *testing.T) {
	r := newJoinRig(t)
	l := r.shareFromP1(true)
	opened := make(chan string, 1)
	was := openInBrowser
	openInBrowser = func(at string) error { opened <- at; return errors.New("could not open " + at) }
	t.Cleanup(func() { openInBrowser = was })
	r.do(JoinShare{Link: l.Link})
	r.asked("Join a share")
	r.do(OpenShareInBrowser{Share: r.joinedOnly().Key})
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
	dir := testhome.Dir(t)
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
// it. A kakel started for one opens a window, not the tray.
func TestTheCommandLineJoinsWithALink(t *testing.T) {
	link, bare := testShareLink(t)
	for _, args := range [][]string{{"-join", link}, {link}, {"-join", " " + link + " "}} {
		o, err := ParseOptions(args)
		if err != nil {
			t.Fatalf("%q: %v", args, err)
		}
		if o.join != link || o.StartsHidden() || o.StartsInTray() || !o.OneOfMany() {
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

// joinStart is a kakel started for link with no tray, its windows the
// test's.
func joinStart(t *testing.T, link string) *app {
	t.Helper()
	o, err := ParseOptions([]string{"-join", link})
	if err != nil {
		t.Fatal(err)
	}
	a := newApp(gunimtest.New(t, geom.Sz(400, 300), nil).Client(), screen.NewShells())
	a.ctx = t.Context()
	a.settings = mustSettings(t)
	a.opts = o
	t.Cleanup(a.closeJoined)
	return a
}

// drainApp does what waits to be done in a, for a while.
func drainApp(a *app, until func() bool) {
	for end := time.Now().Add(5 * time.Second); !until() && time.Now().Before(end); {
		select {
		case f := <-a.events:
			f()
			a.publish()
		case <-time.After(5 * time.Millisecond):
		}
	}
}

// Started for a link, kakel shows its window with the Machines pane, the
// share on its card, and asks before joining.
func TestAStartToJoinShowsTheMachinesPane(t *testing.T) {
	link, _ := testShareLink(t)
	a := joinStart(t, link)
	a.startJoining()
	drainApp(a, func() bool { return len(a.st.Asks) > 0 })
	if len(a.st.Asks) != 1 || a.st.Asks[0].Title != "Join a share" || !a.st.Asks[0].Careful {
		t.Fatalf("asked %+v", a.st.Asks)
	}
	if !slices.ContainsFunc(a.st.Panes, func(p Pane) bool { return p.Kind == KindServers }) {
		t.Error("the Machines pane is not shown")
	}
	if n := len(a.joinedState()); n != 1 {
		t.Errorf("%d cards", n)
	}
	// Cancelled, the card goes, and nothing is joined.
	a.handle(AskAnswered{ID: a.st.Asks[0].ID})
	drainApp(a, func() bool { return len(a.joinedState()) == 0 })
	if n := len(a.joinedState()); n != 0 {
		t.Errorf("%d cards after Cancel", n)
	}
}

// A start for a link that cannot be joined says so in kakel's window.
func TestAStartToJoinThatFailsSaysSo(t *testing.T) {
	link, _ := testShareLink(t)
	a := joinStart(t, link)
	a.opts.join = "https://relay.example.com/k/abc"
	a.startJoining()
	drainApp(a, func() bool { return len(a.st.Notices) > 0 })
	if !slices.ContainsFunc(a.st.Notices, func(n Notice) bool { return n.Title == failedTitle(JoinShare{}) }) {
		t.Fatalf("saying %+v", a.st.Notices)
	}
	if a.nothingLeft() {
		t.Fatal("kakel leaves with the window saying why")
	}
}

// keptKeyPath is where the key of the share at link is kept.
func keptKeyPath(t *testing.T, link string) string {
	t.Helper()
	sl, err := relay.ParseShareLink(link)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(guestKeepDir(), guestKeyName(sl.Host(), sl.ID))
	t.Cleanup(func() { _ = os.Remove(path) })
	return path
}

// restart lets go of the shares joined as quitting does, and forgets
// them as a kakel started again knows none.
func (r *joinRig) restart() {
	r.a.closeJoined()
	for _, key := range slices.Clone(r.a.joinedOrder) {
		r.a.dropJoined(r.a.joined[key])
	}
	r.drain()
}

// Quitting in a share keeps a key kept for a restart, for the link
// opened again to come back in, asking nothing: where the host lets its
// guest come back from elsewhere, as a window link of kakel up to
// v0.12.2-beta.28 may.
func TestQuittingKeepsAGuestsKeptKey(t *testing.T) {
	r := newJoinRig(t)
	// A relay of signed pages alone lets a guest come back.
	r.url = openSigningRelay(t)
	l := r.oldLink(true)
	r.do(JoinShare{Link: l.Link})
	r.joinOld()
	path := keptKeyPath(t, l.Link)
	r.until("the key to be kept", func() bool { _, err := os.Stat(path); return err == nil })
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if secret := l.Link[strings.Index(l.Link, "#")+1:]; strings.Contains(string(raw), secret) {
		t.Fatal("the file keeps the secret")
	}
	r.restart()
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("quitting took the key: %v", err)
	}
	r.do(JoinShare{Link: l.Link})
	r.until("in again", func() bool {
		all := r.a.joinedState()
		return len(all) == 1 && all[0].Stands == JoinedIn
	})
	if len(r.a.st.Asks) != 0 {
		t.Errorf("asked %+v", r.a.st.Asks)
	}
}

// Coming back in after a restart never lets go of the kept key, not even
// for the moment before the host has the one this connection hands it:
// a kakel that quit then would come back to a link used. Once the host
// has it, the file keeps the new one. Only a window link of kakel up to
// v0.12.2-beta.28 lets its guest come back so.
func TestARejoinNeverLetsGoOfTheKeptKey(t *testing.T) {
	r := newJoinRig(t)
	r.url = openSigningRelay(t)
	l := r.oldLink(true)
	r.do(JoinShare{Link: l.Link})
	r.joinOld()
	path := keptKeyPath(t, l.Link)
	r.until("the key to be kept", func() bool { _, err := os.Stat(path); return err == nil })
	for round := range 3 {
		before, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		r.restart()
		stop, missing := make(chan struct{}), make(chan int, 1)
		go func() {
			n := 0
			for {
				select {
				case <-stop:
					missing <- n
					return
				default:
				}
				if _, err := os.Stat(path); err != nil {
					n++
				}
				time.Sleep(100 * time.Microsecond)
			}
		}()
		r.do(JoinShare{Link: l.Link})
		r.until("in again", func() bool {
			all := r.a.joinedState()
			return len(all) == 1 && all[0].Stands == JoinedIn
		})
		r.until("the key this connection handed kept", func() bool {
			raw, err := os.ReadFile(path)
			return err == nil && !bytes.Equal(raw, before)
		})
		close(stop)
		if n := <-missing; n > 0 {
			t.Fatalf("round %d: the kept key was missing on %d looks", round, n)
		}
		if len(r.a.st.Asks) != 0 {
			t.Fatalf("round %d: asked %+v", round, r.a.st.Asks)
		}
	}
}

// A key kept for a share is kept for it on its relay: the same share ID
// and secret behind another relay ask, and dial nothing.
func TestAKeptKeyIsForItsRelayAlone(t *testing.T) {
	r := newJoinRig(t)
	r.url = openSigningRelay(t)
	l := r.oldLink(true)
	r.do(JoinShare{Link: l.Link})
	r.joinOld()
	path := keptKeyPath(t, l.Link)
	r.until("the key to be kept", func() bool { _, err := os.Stat(path); return err == nil })
	r.restart()

	sl, err := relay.ParseShareLink(l.Link)
	if err != nil {
		t.Fatal(err)
	}
	host, port, err := net.SplitHostPort(sl.Host())
	if err != nil || host != "127.0.0.1" {
		t.Fatalf("the relay is %q", sl.Host())
	}
	other := strings.Replace(l.Link, sl.Host(), "localhost:"+port, 1)
	r.a.handover(single.Handover{Args: []string{"-join", kakelLinkTo(t, other)}})
	r.asked("Join a share")
	if got := r.joinedOnly(); got.Stands != JoinedAsking {
		t.Fatalf("behind another relay the link is %+v", got)
	}
}

// Old keys go: a file older than guestKeysKept is removed as a share is
// joined, and a newer one stays.
func TestOldGuestKeysAreRemoved(t *testing.T) {
	dir := testhome.Dir(t)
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
