package app

import (
	"io"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/marrasen/gunim/geom"
	"github.com/marrasen/gunim/gunimtest"

	"github.com/marrasen/kakel/internal/testhome"
	"github.com/marrasen/kakel/jail"
	"github.com/marrasen/kakel/serve"
	"github.com/marrasen/kakel/settings"
)

// A window's scope is its panes now: one moved into it is in, one moved
// out is out, and single panes are in wherever they are.
func TestAShareOfAWindowTakesInWhatMovesThere(t *testing.T) {
	a, one, two := twoWindowApp(t)
	scope := func(sc shareScope) []string { return a.servedScope(sc).Panes }

	if got := scope(shareScope{Windows: []int{two.id}}); !slices.Equal(got, []string{"p3"}) {
		t.Fatalf("the second window's scope is %v, want p3", got)
	}
	if got := scope(shareScope{Windows: []int{one.id}}); !slices.Equal(got, []string{"p1", "p2"}) {
		t.Fatalf("the first window's scope is %v, want p1, p2", got)
	}
	// p2 moves to the second window, which is in front.
	a.handle(PaneToWindow{Pane: "p2"})
	if got := scope(shareScope{Windows: []int{two.id}}); !slices.Equal(got, []string{"p2", "p3"}) {
		t.Fatalf("moved in, the second window's scope is %v, want p2, p3", got)
	}
	if got := scope(shareScope{Windows: []int{one.id}}); !slices.Equal(got, []string{"p1"}) {
		t.Fatalf("moved out, the first window's scope is %v, want p1", got)
	}
	// A single pane, wherever it is, and one that has closed.
	if got := scope(shareScope{Windows: []int{two.id}, Panes: []string{"p1", "gone"}}); !slices.Equal(got, []string{"p1", "p2", "p3"}) {
		t.Fatalf("with p1 too, the scope is %v, want p1, p2, p3", got)
	}
	// A pane not offered to another kakel at all stays out.
	a.addPane(Pane{ID: "s1", Title: "settings", Kind: KindSettings}, nil, Placement{})
	if n, _ := a.paneWin("s1"); n != two.id {
		t.Fatalf("settings opened in window %d, want %d", n, two.id)
	}
	if got := scope(shareScope{Windows: []int{two.id}, Panes: []string{"s1"}}); !slices.Equal(got, []string{"p2", "p3"}) {
		t.Fatalf("with settings in the window, the scope is %v, want p2, p3", got)
	}
	if sc := a.servedScope(shareScope{Type: true}); !sc.Type || sc.Panes == nil || len(sc.Panes) != 0 {
		t.Fatalf("an empty scope that types is %+v", sc)
	}
}

// A client held to a window sees its panes, and whatever is moved into
// it, at once; one moved out goes from its list and its attach is cut
// off. It is told it may only watch.
func TestAClientHeldToAWindowFollowsItsPanes(t *testing.T) {
	var one int
	a, win := servedAppWith(t, func(a *app) {
		one = a.cur.id
		a.serving.shareFor = func(*serve.Client) (shareScope, bool) {
			return shareScope{Windows: []int{one}}, true
		}
	})
	first := a.st.Panes[0].ID
	if n, _ := a.paneWin(first); n != one {
		t.Fatalf("the first pane is in window %d, want %d", n, one)
	}
	if got := a.st.Notices; len(got) == 0 || !strings.Contains(got[len(got)-1].Body, "watch the panes shared") {
		t.Fatalf("joined, the notices say %+v", got)
	}
	listed := func() string {
		var ids []string
		for _, o := range win.Opens() {
			ids = append(ids, o.ID)
		}
		return strings.Join(ids, ",")
	}
	waitFor(t, a, "the first pane listed", func() bool { return listed() == first })
	if !win.WatchOnly() {
		t.Fatal("a client held to Watch was not told it may only watch")
	}
	if len(win.Machines()) != 0 || len(win.Folders()) != 0 {
		t.Fatalf("a scoped client saw machines %v, folders %v", win.Machines(), win.Folders())
	}

	// A second window with a terminal of its own, not shared.
	two := a.addWindow(gunimtest.New(t, geom.Sz(400, 300), nil).Client(), nil)
	a.front(two)
	if err := a.open("", Placement{}); err != nil {
		t.Fatal(err)
	}
	second := a.st.Panes[len(a.st.Panes)-1].ID
	if n, _ := a.paneWin(second); n != two.id {
		t.Fatalf("the second pane opened in window %d, want %d", n, two.id)
	}
	a.publish()
	waitFor(t, a, "the list to settle", func() bool { return len(a.serving.snap.Open) == 2 })
	if got := listed(); got != first {
		t.Fatalf("a pane in another window was listed: %q", got)
	}

	// Moved into the shared window: in at once.
	a.front(a.winByID(one))
	a.handle(PaneToWindow{Pane: second})
	// a.handle skips the event loop, which publishes after every
	// intent, so the test publishes as the loop would.
	a.publish()
	waitFor(t, a, "the moved pane listed", func() bool { return listed() == first+","+second })

	o, _ := win.OpenNamed(second)
	var sess io.ReadWriteCloser
	var err error
	asAgent(t, a, func() { sess, err = win.Attach(o, 70, 20) })
	if err != nil {
		t.Fatalf("attach to the moved pane: %v", err)
	}
	said := readAll(sess)
	// The share leaves the size to its clients, the default, so even one
	// that only watches sizes the pane it is in.
	waitFor(t, a, "the watching client to size the pane", func() bool { return a.terminal(second).Held() })

	// Moved out again: out of the list, and cut off.
	a.front(two)
	a.handle(PaneToWindow{Pane: second})
	a.publish()
	waitFor(t, a, "the pane moved out to leave the list", func() bool { return listed() == first })
	waitFor(t, a, "the attach to be cut off", func() bool { return said.has("no longer shared with you") })
	asAgent(t, a, func() { _, err = win.Attach(o, 70, 20) })
	if err == nil {
		t.Fatal("attached to a pane moved out of the shared window")
	}
}

// Remote access as it is today holds nobody to a scope.
func TestRemoteAccessHoldsNobody(t *testing.T) {
	a, win := servedApp(t)
	if len(a.serving.scoped) != 0 {
		t.Fatalf("scoped %v", a.serving.scoped)
	}
	if win.WatchOnly() {
		t.Fatal("a remote access client was told it may only watch")
	}
	if got := a.st.Notices; len(got) == 0 || !strings.Contains(got[len(got)-1].Body, "open shells") {
		t.Fatalf("joined, the notices say %+v", got)
	}
}

// A saved share's folders on this computer reach the scope, each with
// what its item may do or else the share's, named apart; folders
// elsewhere, with nothing to do, or with a path that is not whole stay
// out. The Everything share holds nobody.
func TestASavedSharesFoldersReachItsScope(t *testing.T) {
	top := testhome.Dir(t)
	photos, work, other := filepath.Join(top, "a", "Photos"), filepath.Join(top, "b", "Photos"), filepath.Join(top, "Work")
	change := &settings.ShareMay{Files: settings.FilesChange}
	none := &settings.ShareMay{Type: true}
	sh := settings.Share{
		ID: "s1", Name: "Anna",
		May: settings.ShareMay{Files: settings.FilesLook},
		What: settings.ShareWhat{Items: []settings.ShareItem{
			{Kind: settings.ItemWindow, ID: "2"},
			{Kind: settings.ItemPane, ID: "p7"},
			{Kind: settings.ItemFolder, Path: photos},
			{Kind: settings.ItemFolder, Path: work + string(filepath.Separator), May: change},
			{Kind: settings.ItemFolder, Path: other, May: none},
			{Kind: settings.ItemFolder, Path: other, Machine: "srv"},
			{Kind: settings.ItemFolder, Path: "relative/path"},
		}},
	}
	sc, ok := shareScopeOf(sh)
	if !ok {
		t.Fatal("a share of items holds nobody")
	}
	want := []serve.Folder{{Name: "Photos", Path: photos, May: jail.Look}, {Name: "Photos (2)", Path: work, May: jail.Change}}
	if !slices.Equal(sc.Folders, want) {
		t.Fatalf("folders %+v, want %+v", sc.Folders, want)
	}
	if !slices.Equal(sc.Windows, []int{2}) || !slices.Equal(sc.Panes, []string{"p7"}) || sc.Type {
		t.Fatalf("scope %+v", sc)
	}
	a, _, _ := twoWindowApp(t)
	if got := a.servedScope(sc).Folders; !slices.Equal(got, want) {
		t.Fatalf("served folders %+v, want %+v", got, want)
	}

	if _, ok := shareScopeOf(settings.Share{ID: settings.EverythingID, What: settings.ShareWhat{Everything: true}}); ok {
		t.Fatal("the Everything share holds its clients")
	}
	if sc, ok := shareScopeOf(settings.Share{ID: "s2"}); !ok || len(sc.Folders) != 0 || len(sc.Panes) != 0 {
		t.Fatalf("an empty share is %+v, %v", sc, ok)
	}
}
