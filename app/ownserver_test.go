package app

import (
	"net"
	"path/filepath"
	"slices"
	"strconv"
	"testing"

	"github.com/marrasen/kakel/internal/testhome"
	"github.com/marrasen/kakel/machines"
	"github.com/marrasen/kakel/remote"
	"github.com/marrasen/kakel/serve"
)

// ownApps is a served window, a, and a second, b, with a server list and settings, ready to connect to a by its key.
func ownApps(t *testing.T) (a, b *app, keyFile string) {
	t.Helper()
	a, _ = agentApp(t)
	dir := testhome.Dir(t)
	a.serving.hostKey, a.serving.allowed = filepath.Join(dir, "host_key"), filepath.Join(dir, "authorized_keys")
	b, keyFile = clientOf(t, a)
	book, err := remote.LoadBook(filepath.Join(testhome.Dir(t), "servers.json"))
	if err != nil {
		t.Fatal(err)
	}
	b.book = book
	b.settings = mustSettings(t)
	return a, b, keyFile
}

// connectOwn connects b to a by its address and key, trusting its host key, until b shows panes of a's.
func connectOwn(t *testing.T, a, b *app, keyFile string, panes int) {
	t.Helper()
	b.handle(ConnectWindow{Addr: a.st.Serving.Addr, KeyFile: keyFile})
	pumpBoth(t, a, b, "the question about the host key", func() bool { return len(b.st.Asks) > 0 })
	b.handle(AskAnswered{ID: b.st.Asks[0].ID, Yes: true})
	pumpBoth(t, a, b, "the panes there shown here", func() bool {
		return len(b.st.Panes) == panes && !slices.ContainsFunc(b.st.Panes, func(p Pane) bool { return p.Kind == KindLog })
	})
}

// Joined for the first time, a kakel of the user's own is saved in Machines, once, and connected to under that name.
func TestJoiningAnOwnKakelSavesIt(t *testing.T) {
	a, b, keyFile := ownApps(t)
	connectOwn(t, a, b, keyFile, 1)
	hosts := b.book.Hosts()
	if len(hosts) != 1 {
		t.Fatalf("joined, the server list is %+v", hosts)
	}
	h := hosts[0]
	host, port, _ := net.SplitHostPort(a.st.Serving.Addr)
	if p, _ := strconv.Atoi(port); !h.Window || h.Address != host || h.Port != p || h.KeyFile() != keyFile {
		t.Fatalf("saved as %+v, want the kakel at %s with key %s", h, a.st.Serving.Addr, keyFile)
	}
	id := machines.ID(h.ID)
	if b.machines.Get(id).Window == nil || b.st.Panes[0].Machine != id {
		t.Fatalf("saved, the connection is not under it: pane %+v", b.st.Panes[0])
	}
	if err := b.disconnectWindow(id); err != nil {
		t.Fatal(err)
	}
	pumpBoth(t, a, b, "the connection to go", func() bool { return b.machines.Get(id).Window == nil })
	b.handle(ConnectWindow{Addr: a.st.Serving.Addr, KeyFile: keyFile})
	pumpBoth(t, a, b, "it connected again", func() bool { return b.machines.Get(id).Window != nil })
	if n := len(b.book.Hosts()); n != 1 {
		t.Fatalf("joined again, the server list holds %d", n)
	}
}

// Connecting to a kakel of the user's own opens its tabs, in its order, and no new shell there.
func TestConnectingOpensTheTabsThereInOrder(t *testing.T) {
	a, b, keyFile := ownApps(t)
	if err := a.open("", Placement{}); err != nil {
		t.Fatal(err)
	}
	first, second := a.st.Panes[0].ID, a.st.Panes[1].ID
	a.publish()
	connectOwn(t, a, b, keyFile, 2)
	pumpBoth(t, a, b, "both bound", func() bool { return len(b.machines.Get(b.st.Panes[0].Machine).Window.Bound) == 2 })
	if len(a.st.Panes) != 2 {
		t.Fatalf("connected, there are %d panes there", len(a.st.Panes))
	}
	bound := b.machines.Get(b.st.Panes[0].Machine).Window.Bound
	if bound[first] != b.st.Panes[0].ID || bound[second] != b.st.Panes[1].ID {
		t.Fatalf("the tabs here show %v, want %s then %s", bound, first, second)
	}
}

// Connecting to a kakel of the user's own with no tabs open opens a new shell there.
func TestConnectingToAKakelWithNoTabsOpensAShell(t *testing.T) {
	a, b, keyFile := ownApps(t)
	a.dropAgents()
	a.remove(a.st.Panes[0].ID)
	a.publish()
	connectOwn(t, a, b, keyFile, 1)
	pumpBoth(t, a, b, "the shell there", func() bool { return len(a.st.Panes) == 1 })
}

// A kakel of the user's own connected as kakel ends is connected to again as it starts, opening its tabs.
func TestOwnKakelsAreConnectedToAgainAtStart(t *testing.T) {
	a, b, keyFile := ownApps(t)
	connectOwn(t, a, b, keyFile, 1)
	id := b.st.Panes[0].Machine
	// A run that did not connect again at start, as a launcher's, keeps no list
	if err := b.keepReconnect(); err != nil {
		t.Fatal(err)
	}
	if got := b.settings.Reconnect(); len(got) != 0 {
		t.Fatalf("a run that did not read the list kept %v", got)
	}
	b.reconnectAtStart()
	if err := b.keepReconnect(); err != nil {
		t.Fatal(err)
	}
	if got := b.settings.Reconnect(); len(got) != 1 || got[0] != string(id) {
		t.Fatalf("kept %v, want %s", got, id)
	}
	if err := b.disconnectWindow(id); err != nil {
		t.Fatal(err)
	}
	pumpBoth(t, a, b, "the connection to go", func() bool { return b.machines.Get(id).Window == nil })
	b.remove(b.st.Panes[0].ID)
	b.reconnectAtStart()
	pumpBoth(t, a, b, "its tab open again", func() bool { return len(b.st.Panes) == 1 && b.machines.Get(id).Window != nil })
	if len(a.st.Panes) != 1 {
		t.Fatalf("connected again, there are %d panes there", len(a.st.Panes))
	}
}

// A kakel of the user's own that can't be reached as kakel starts is still connected to as it next starts, until the
// user disconnects it.
func TestAnOwnKakelNotReachedAtStartIsKept(t *testing.T) {
	a, b, keyFile := ownApps(t)
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := l.Addr().(*net.TCPAddr).Port
	_ = l.Close()
	if err := b.book.Put(remote.Host{Name: "gone", Address: "127.0.0.1", Port: port, Window: true, Identities: []string{keyFile}}, ""); err != nil {
		t.Fatal(err)
	}
	b.st.Saved = b.book.Hosts()
	h, _ := b.book.Lookup("gone")
	id := machines.ID(h.ID)
	if err := b.settings.PutReconnect([]string{h.ID}); err != nil {
		t.Fatal(err)
	}
	b.reconnectAtStart()
	pumpBoth(t, a, b, "the dial to fail", func() bool { return b.machines.Get(id).Window == nil && len(b.st.Notices) > 0 })
	if err := b.keepReconnect(); err != nil {
		t.Fatal(err)
	}
	if got := b.settings.Reconnect(); len(got) != 1 || got[0] != h.ID {
		t.Fatalf("not reached, kept %v, want %s", got, h.ID)
	}
	_ = b.disconnect(id)
	if err := b.keepReconnect(); err != nil {
		t.Fatal(err)
	}
	if got := b.settings.Reconnect(); len(got) != 0 {
		t.Fatalf("disconnected, kept %v", got)
	}
}

// The tabs are the kakel's own terminals with a screen, in its layout's order and then the rest.
func TestOwnTabsKeepTheLayoutsOrder(t *testing.T) {
	term := func(id string) serve.Open { return serve.Open{ID: id, Kind: "Terminal", Cols: 80, Rows: 24} }
	opens := []serve.Open{term("p1"), term("p2"), term("p3"), {ID: "p4", Kind: "Files"},
		{ID: "p5", Kind: "Terminal", Host: "srv", Cols: 80, Rows: 24}, {ID: "p6", Kind: "Terminal", Cols: 80, Rows: 24, Ended: true}}
	layout := []serve.WindowLayout{{Root: &serve.Node{Kind: serve.NodeGroup, Kids: []*serve.Node{
		{ID: "p2", Kind: serve.NodeItem}, {ID: "p1", Kind: serve.NodeItem}}}}}
	got := ownTabs(opens, layout)
	if len(got) != 3 || got[0] != "p2" || got[1] != "p1" || got[2] != "p3" {
		t.Fatalf("the tabs are %v, want p2 p1 p3", got)
	}
}
