package serve

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"net"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/marrasen/kakel/session"
	"golang.org/x/crypto/ssh"
)

// viewPanes is what the windows in these tests have open: p1 and p2 in
// one window, p3 in another.
var viewPanes = Snapshot{Window: "kakel", Run: "r1", Open: []Open{
	{ID: "p1", Host: "Local", Kind: "terminal", Label: "one", Shell: true, Cols: 80, Rows: 24},
	{ID: "p2", Host: "Local", Kind: "terminal", Label: "two", Shell: true, Cols: 80, Rows: 24},
	{ID: "p3", Host: "Local", Kind: "terminal", Label: "secret", Shell: true, Cols: 80, Rows: 24},
}}

// viewLayout is how they stand: p1 beside a group of p3 and p2, with
// p3 in front, and p3 again alone in a window of its own.
func viewLayout() []WindowLayout {
	return []WindowLayout{
		{Window: 0, Room: Size{W: 800, H: 600}, Root: &Node{ID: "#7", Kind: NodeRow, Share: 0.3, Kids: []*Node{
			{ID: "p1", Kind: NodeItem},
			{ID: "#8", Kind: NodeGroup, Front: "p3", Kids: []*Node{{ID: "p3", Kind: NodeItem}, {ID: "p2", Kind: NodeItem}}},
		}}},
		{Window: 4, Root: &Node{ID: "#9", Kind: NodeGroup, Front: "p3", Kids: []*Node{{ID: "p4", Kind: NodeItem}}}},
	}
}

// sizesSet records what SizePane was asked, in order.
type sizesSet struct {
	mu  sync.Mutex
	got []string
}

func (z *sizesSet) set(pane string, cols, rows int) {
	z.mu.Lock()
	defer z.mu.Unlock()
	z.got = append(z.got, fmt.Sprintf("%s %dx%d", pane, cols, rows))
}

func (z *sizesSet) said() []string {
	z.mu.Lock()
	defer z.mu.Unlock()
	return slices.Clone(z.got)
}

// waitSized waits for the last size set to be want.
func (z *sizesSet) waitSized(t *testing.T, want string) {
	t.Helper()
	waitFor(t, "the size "+want, func() bool {
		got := z.said()
		return len(got) > 0 && got[len(got)-1] == want
	})
}

// viewed is a window serving viewPanes and the clients connected to it.
type viewed struct {
	srv     *Server
	sizes   *sizesSet
	wins    []*Window
	clients []*Client
	host    ssh.Signer
	keys    []ssh.Signer
}

// serveViewed serves viewPanes with every pane attachable and sized by
// SizePane, to n clients, held to the scope scope gives each.
func serveViewed(t *testing.T, n int, scope func(i int) *Scope, before func(*Server)) *viewed {
	t.Helper()
	v := &viewed{sizes: &sizesSet{}}
	var lines []string
	for i := range n {
		k, line := aKey(t, fmt.Sprintf("client%d@test", i))
		v.keys = append(v.keys, k)
		lines = append(lines, line)
	}
	host, err := HostKey(filepath.Join(t.TempDir(), "host_key"))
	if err != nil {
		t.Fatalf("host key: %v", err)
	}
	v.host = host
	allowed, err := ParseAllowed([]byte(strings.Join(lines, "\n")), "the test")
	if err != nil {
		t.Fatalf("allowed: %v", err)
	}
	joined := make(chan *Client, n)
	attach := func(want Attached, cols, rows int) (session.Session, error) {
		return newEchoSession(cols, rows), nil
	}
	v.srv, err = Listen(Config{
		Addr: "127.0.0.1:0", HostKey: host, Allowed: allowed, OnError: func(error) {},
		Opens: func() Snapshot { return viewPanes }, Attach: attach, Watch: attach,
		SizePane: v.sizes.set,
		ScopeFor: func(c *Client) *Scope {
			for i, k := range v.keys {
				if string(k.PublicKey().Marshal()) == c.key && scope != nil {
					return scope(i)
				}
			}
			return nil
		},
		OnJoin: func(c *Client) { joined <- c },
	})
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	t.Cleanup(func() { _ = v.srv.Close() })
	if before != nil {
		before(v.srv)
	}
	for i := range n {
		w, err := Dial(context.Background(), DialConfig{Addr: v.srv.Addr(), Keys: []ssh.Signer{v.keys[i]},
			HostKey: ssh.FixedHostKey(host.PublicKey())})
		if err != nil {
			t.Fatalf("dial: %v", err)
		}
		t.Cleanup(func() { _ = w.Close() })
		select {
		case c := <-joined:
			v.clients = append(v.clients, c)
		case <-time.After(5 * time.Second):
			t.Fatal("the client never joined")
		}
		<-w.Listed()
		v.wins = append(v.wins, w)
	}
	return v
}

// attached attaches window w to pane id at cols by rows.
func attached(t *testing.T, w *Window, id string, cols, rows int) session.Session {
	t.Helper()
	open, ok := w.OpenNamed(id)
	if !ok {
		t.Fatalf("%s is not listed", id)
	}
	sess, err := w.Attach(open, cols, rows)
	if err != nil {
		t.Fatalf("attach to %s: %v", id, err)
	}
	t.Cleanup(func() { _ = sess.Close() })
	read(t, sess, "started")
	return sess
}

func TestTheVersionLineSaysTheProtocolAndTheBuild(t *testing.T) {
	v := Version{Protocol: 3, Build: "v0.12.2-beta.27"}
	if got := v.line(); got != "SSH-2.0-kakelserve_3 v0.12.2-beta.27" {
		t.Fatalf("the line is %q", got)
	}
	if got := versionOf([]byte(v.line())); got != v {
		t.Fatalf("read back as %+v", got)
	}
	for _, line := range []string{"SSH-2.0-Go", "SSH-2.0-kakel_1", "SSH-2.0-kakelserve_x", "SSH-2.0-kakelserve_01", "SSH-2.0-OpenSSH_9.6"} {
		if got := versionOf([]byte(line)); got.Protocol != 0 {
			t.Errorf("%q read as protocol %d", line, got.Protocol)
		}
	}
	if got := (Version{Protocol: 1, Build: "a b\x01c"}).line(); got != "SSH-2.0-kakelserve_1 abc" {
		t.Errorf("a build with spaces in made %q", got)
	}
	mine := Version{Protocol: 2}
	for other, want := range map[int]Who{0: Them, 1: Them, 2: Neither, 3: Me} {
		if got := Update(mine, Version{Protocol: other}); got != want {
			t.Errorf("protocol %d against 2: %v, want %v", other, got, want)
		}
	}
}

func TestBothEndsKnowTheOthersVersion(t *testing.T) {
	v := serveViewed(t, 1, nil, nil)
	if got := v.wins[0].Other(); got.Protocol != Protocol {
		t.Errorf("the client was told protocol %d", got.Protocol)
	}
	if got := v.clients[0].Other(); got.Protocol != Protocol {
		t.Errorf("the host was told protocol %d", got.Protocol)
	}
	if Update(This(), v.wins[0].Other()) != Neither {
		t.Error("two kakels of one build say one should update")
	}
}

// waitView waits for the client to have been told what has.
func waitView(t *testing.T, what string, has func() bool) {
	t.Helper()
	waitFor(t, what, has)
}

func TestTheHostsFocusLayoutAndThemeReachAClient(t *testing.T) {
	// Said before the client came, so it is told them as it arrives.
	v := serveViewed(t, 1, nil, func(s *Server) {
		s.SetFocus("p3")
		s.SetLayout(viewLayout())
		s.SetTheme([]byte(`{"name":"dusk"}`))
	})
	w := v.wins[0]
	waitView(t, "the focus", func() bool { return w.HostIn() == "p3" })
	waitView(t, "the theme", func() bool { return string(w.Theme()) == `{"name":"dusk"}` })
	waitView(t, "the layout", func() bool { return sameLayout(w.Layout(), viewLayout()) })
	if !w.LaidOut() {
		t.Error("with its layout said, the window is not laid out")
	}
	if w.SizeBy() != SizeByClient {
		t.Error("a client was told it does not set sizes")
	}

	// And as they change.
	v.srv.SetFocus("p1")
	waitView(t, "the focus moving", func() bool { return w.HostIn() == "p1" })
	two := viewLayout()[:1]
	v.srv.SetLayout(two)
	waitView(t, "the layout changing", func() bool { return sameLayout(w.Layout(), two) })
	v.srv.SetTheme([]byte(`{"name":"day"}`))
	waitView(t, "the theme changing", func() bool { return string(w.Theme()) == `{"name":"day"}` })
	select {
	case <-w.Changed():
	default:
		t.Error("nothing said the window changed")
	}
}

func TestAScopedClientLearnsNothingOutsideItsScope(t *testing.T) {
	v := serveViewed(t, 1, func(int) *Scope { return &Scope{Panes: []string{"p1", "p2"}, Type: true} }, func(s *Server) {
		s.SetLayout(viewLayout())
		s.SetFocus("p3")
		s.SetTheme([]byte(`{}`))
	})
	w, c := v.wins[0], v.clients[0]
	waitView(t, "the layout", func() bool { return w.Layout() != nil })
	waitView(t, "the theme", func() bool { return w.Theme() != nil })

	// Only the window with its panes in, numbered afresh, with p2 in
	// front of the group p3 has gone from.
	want := []WindowLayout{{Window: 0, Room: Size{W: 800, H: 600}, Root: &Node{ID: "#2", Kind: NodeRow, Share: 0.3, Kids: []*Node{
		{ID: "p1", Kind: NodeItem},
		{ID: "#1", Kind: NodeGroup, Front: "p2", Kids: []*Node{{ID: "p2", Kind: NodeItem}}},
	}}}}
	if got := w.Layout(); !sameLayout(got, want) {
		raw, _ := json.Marshal(got)
		t.Fatalf("the layout is %s", raw)
	}
	if w.HostIn() != "" {
		t.Fatalf("told the host is in %q", w.HostIn())
	}
	v.srv.SetFocus("p2")
	waitView(t, "the focus in its scope", func() bool { return w.HostIn() == "p2" })
	v.srv.SetFocus("p4")
	waitView(t, "the focus leaving its scope", func() bool { return w.HostIn() == "" })
	raw, _ := json.Marshal(w.Layout())
	for _, hidden := range []string{"p3", "p4", "#7", "#8", "#9"} {
		if strings.Contains(string(raw), hidden) {
			t.Errorf("the layout names %s: %s", hidden, raw)
		}
	}

	// What it says of panes outside its scope is not taken.
	if err := w.In("p3"); err != nil {
		t.Fatal(err)
	}
	if err := w.Shown([]string{"p1", "p3"}); err != nil {
		t.Fatal(err)
	}
	waitView(t, "the panes shown", func() bool { _, known := c.Shown(); return known })
	if pane, _ := c.In(); pane != "" {
		t.Errorf("the client was taken to be in %q", pane)
	}
	if shown, _ := c.Shown(); !slices.Equal(shown, []string{"p1"}) {
		t.Errorf("the client was taken to show %v", shown)
	}

	// A wider scope is told the wider layout, and where the host is.
	v.srv.SetScope(c, &Scope{Panes: []string{"p1", "p2", "p3", "p4"}, Type: true})
	waitView(t, "the wider layout", func() bool { return len(w.Layout()) == 2 })
	waitView(t, "the focus", func() bool { return w.HostIn() == "p4" })
}

func TestAClientWaitingToBeLetInIsToldNothingOfTheWindow(t *testing.T) {
	r := serveShares(t, []Share{{ID: "s1", Ask: true}}, Config{})
	r.srv.SetLayout(viewLayout())
	r.srv.SetFocus("p1")
	r.srv.SetTheme([]byte(`{}`))
	w, _ := r.link(t, "s1")
	a := r.question(t)
	waitFor(t, "the caller to be told it waits", w.Waiting)
	time.Sleep(100 * time.Millisecond)
	if w.Layout() != nil || w.HostIn() != "" || w.Theme() != nil {
		t.Fatalf("a waiting client was told layout %v, focus %q, theme %q", w.Layout(), w.HostIn(), w.Theme())
	}
	// Let in, it is told, of its own pane only.
	a.answer <- true
	waitView(t, "the layout", func() bool { return len(w.Layout()) == 1 })
	waitView(t, "the focus", func() bool { return w.HostIn() == "p1" })
	raw, _ := json.Marshal(w.Layout())
	if strings.Contains(string(raw), "p2") || strings.Contains(string(raw), "p3") {
		t.Errorf("the layout names panes outside the scope: %s", raw)
	}
}

func TestTheClientSaysWhereItIsAndWhatItShows(t *testing.T) {
	v := serveViewed(t, 1, nil, nil)
	w, c := v.wins[0], v.clients[0]
	if _, known := c.Shown(); known {
		t.Fatal("a client that said nothing was taken to have said what it shows")
	}
	if err := w.In("p2"); err != nil {
		t.Fatal(err)
	}
	waitView(t, "the pane it is in", func() bool { pane, _ := c.In(); return pane == "p2" })
	if err := w.Follow(); err != nil {
		t.Fatal(err)
	}
	waitView(t, "that it follows", func() bool { _, follows := c.In(); return follows })
	if !w.Follows() {
		t.Error("the window does not know it follows")
	}
	if err := w.Shown([]string{"p3", "p1"}); err != nil {
		t.Fatal(err)
	}
	waitView(t, "the panes shown", func() bool { shown, _ := c.Shown(); return slices.Equal(shown, []string{"p3", "p1"}) })
}

func TestTheLastToTypeSetsTheSize(t *testing.T) {
	v := serveViewed(t, 2, nil, nil)
	one := attached(t, v.wins[0], "p1", 100, 30)
	v.sizes.waitSized(t, "p1 100x30")
	// The one joining takes the pane.
	two := attached(t, v.wins[1], "p1", 120, 40)
	v.sizes.waitSized(t, "p1 120x40")

	// The first types, and takes it back.
	if _, err := one.Write([]byte("x")); err != nil {
		t.Fatal(err)
	}
	v.sizes.waitSized(t, "p1 100x30")

	// The second resizing while the first has it changes nothing, until
	// it types.
	if err := two.Resize(90, 20); err != nil {
		t.Fatal(err)
	}
	if err := one.Resize(101, 31); err != nil {
		t.Fatal(err)
	}
	v.sizes.waitSized(t, "p1 101x31")
	if slices.Contains(v.sizes.said(), "p1 90x20") {
		t.Fatalf("a client that had not typed set the size: %v", v.sizes.said())
	}
	if _, err := two.Write([]byte("y")); err != nil {
		t.Fatal(err)
	}
	v.sizes.waitSized(t, "p1 90x20")

	// The one with it going gives it to the other, and the last going
	// gives it back to the window.
	_ = two.Close()
	v.sizes.waitSized(t, "p1 101x31")
	_ = one.Close()
	v.sizes.waitSized(t, "p1 0x0")
}

func TestTheHostCanTakeTheSizeBack(t *testing.T) {
	v := serveViewed(t, 1, nil, nil)
	w, c := v.wins[0], v.clients[0]
	sess := attached(t, w, "p1", 100, 30)
	v.sizes.waitSized(t, "p1 100x30")

	v.srv.SetSizeBy(c, SizeByHost)
	v.sizes.waitSized(t, "p1 0x0")
	waitView(t, "who sets the size", func() bool { return w.SizeBy() == SizeByHost })
	if c.SizeBy() != SizeByHost {
		t.Fatal("the client is not taken to leave sizes to the host")
	}
	if err := sess.Resize(70, 20); err != nil {
		t.Fatal(err)
	}
	if _, err := sess.Write([]byte("x")); err != nil {
		t.Fatal(err)
	}
	read(t, sess, "x")
	if got := v.sizes.said(); got[len(got)-1] != "p1 0x0" {
		t.Fatalf("the client set the size while the host had it: %v", got)
	}

	// And gives it back.
	v.srv.SetSizeBy(c, SizeByClient)
	v.sizes.waitSized(t, "p1 70x20")
	waitView(t, "who sets the size", func() bool { return w.SizeBy() == SizeByClient })
}

func TestAClientThatLeavesSizesToTheHostAttachesWithoutSizing(t *testing.T) {
	v := serveViewed(t, 1, nil, func(s *Server) {})
	v.srv.SetSizeBy(v.clients[0], SizeByHost)
	attached(t, v.wins[0], "p1", 100, 30)
	time.Sleep(100 * time.Millisecond)
	if got := v.sizes.said(); len(got) != 0 {
		t.Fatalf("sized %v", got)
	}
}

func TestAPanePutAwayGivesUpItsSize(t *testing.T) {
	v := serveViewed(t, 1, nil, nil)
	w := v.wins[0]
	attached(t, w, "p1", 100, 30)
	v.sizes.waitSized(t, "p1 100x30")
	if err := w.Shown([]string{"p2"}); err != nil {
		t.Fatal(err)
	}
	v.sizes.waitSized(t, "p1 0x0")
	if err := w.Shown([]string{"p1", "p2"}); err != nil {
		t.Fatal(err)
	}
	v.sizes.waitSized(t, "p1 100x30")
}

// A watcher sets the size where clients do: the client's size wins. Its
// claim stays as its scope changes, and counts no more once the host
// sets the size.
func TestAWatcherSetsTheSizeWhereClientsDo(t *testing.T) {
	v := serveViewed(t, 1, func(int) *Scope { return &Scope{Panes: []string{"p1"}} }, nil)
	sess := attached(t, v.wins[0], "p1", 100, 30)
	v.sizes.waitSized(t, "p1 100x30")
	_ = sess.Resize(50, 10)
	v.sizes.waitSized(t, "p1 50x10")
	v.srv.SetScope(v.clients[0], &Scope{Panes: []string{"p1"}, Type: true})
	v.srv.SetScope(v.clients[0], &Scope{Panes: []string{"p1"}})
	time.Sleep(100 * time.Millisecond)
	v.sizes.waitSized(t, "p1 50x10")
	v.srv.SetSizeBy(v.clients[0], SizeByHost)
	v.sizes.waitSized(t, "p1 0x0")
}

// olderClient is a kakel from before Protocol 1 taking a window over: it
// says no version, drops every request on the control channel, and reads
// each line as a Snapshot.
type olderClient struct {
	mu   sync.Mutex
	snap Snapshot
	bad  int
}

func (o *olderClient) last() (Snapshot, int) {
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.snap, o.bad
}

func TestAnOlderClientIsNotThrownByTheNewRequests(t *testing.T) {
	v := serveViewed(t, 1, nil, func(s *Server) {
		s.SetLayout(viewLayout())
		s.SetFocus("p1")
		s.SetTheme([]byte(`{}`))
	})
	conn, err := ssh.Dial("tcp", v.srv.Addr(), &ssh.ClientConfig{
		User: WindowUser, Auth: []ssh.AuthMethod{ssh.PublicKeys(v.keys[0])},
		HostKeyCallback: ssh.FixedHostKey(v.host.PublicKey()), Timeout: 5 * time.Second,
	})
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	ch, reqs, err := conn.OpenChannel(chanControl, nil)
	if err != nil {
		t.Fatalf("open the control channel: %v", err)
	}
	go ssh.DiscardRequests(reqs)
	old := &olderClient{}
	go func() {
		lines := bufio.NewScanner(ch)
		lines.Buffer(make([]byte, 0, 64<<10), 4<<20)
		for lines.Scan() {
			var snap Snapshot
			old.mu.Lock()
			if json.Unmarshal(lines.Bytes(), &snap) != nil {
				old.bad++
			} else {
				old.snap = snap
			}
			old.mu.Unlock()
		}
	}()
	waitFor(t, "the list", func() bool { snap, _ := old.last(); return len(snap.Open) == 3 })
	v.srv.SetFocus("p2")
	v.srv.SetLayout(viewLayout()[:1])
	time.Sleep(100 * time.Millisecond)
	if snap, bad := old.last(); len(snap.Open) != 3 || bad != 0 {
		t.Fatalf("the older client has %d open and %d lines it could not read", len(snap.Open), bad)
	}

	// It is known to be older, and its claims to a size count as ever.
	var c *Client
	for _, have := range v.srv.Clients() {
		if have.conn.ClientVersion() != nil && versionOf(have.conn.ClientVersion()).Protocol == 0 {
			c = have
		}
	}
	if c == nil {
		t.Fatal("the older client is not known as one")
	}
	if Update(This(), c.Other()) != Them {
		t.Error("the older client is not the one to update")
	}
	if !c.shows("p1") {
		t.Error("a client that never says what it shows is taken not to show a pane")
	}
}

// olderHost serves as a kakel from before Protocol 1 would: no version,
// one list down the control channel, and every request on it dropped.
func olderHost(t *testing.T, key ssh.Signer) string {
	t.Helper()
	cfg := &ssh.ServerConfig{NoClientAuth: true}
	cfg.AddHostKey(key)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	go func() {
		for {
			nc, err := ln.Accept()
			if err != nil {
				return
			}
			go func() {
				_, chans, reqs, err := ssh.NewServerConn(nc, cfg)
				if err != nil {
					return
				}
				go ssh.DiscardRequests(reqs)
				for nch := range chans {
					if nch.ChannelType() != chanControl {
						_ = nch.Reject(ssh.UnknownChannelType, "no")
						continue
					}
					ch, creqs, err := nch.Accept()
					if err != nil {
						continue
					}
					go ssh.DiscardRequests(creqs)
					line, _ := json.Marshal(Snapshot{Window: "old", Open: []Open{{ID: "p1", Kind: "Terminal", Cols: 80, Rows: 24}}})
					_, _ = ch.Write(append(line, '\n'))
				}
			}()
		}
	}()
	return ln.Addr().String()
}

func TestANewClientMeetsAnOlderHost(t *testing.T) {
	host, err := HostKey(filepath.Join(t.TempDir(), "host_key"))
	if err != nil {
		t.Fatal(err)
	}
	mine, _ := aKey(t, "")
	w, err := Dial(context.Background(), DialConfig{Addr: olderHost(t, host), Keys: []ssh.Signer{mine},
		HostKey: ssh.FixedHostKey(host.PublicKey())})
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	t.Cleanup(func() { _ = w.Close() })
	<-w.Listed()
	if listedIDs(w) != "p1" || !w.Heard() {
		t.Fatalf("listed %q, heard %v", listedIDs(w), w.Heard())
	}
	if got := w.Other(); got.Protocol != 0 || Update(This(), got) != Them {
		t.Errorf("the older host is %+v", got)
	}
	// What it does not know it drops, and nothing breaks.
	for _, err := range []error{w.In("p1"), w.Follow(), w.Shown([]string{"p1"})} {
		if err != nil {
			t.Errorf("saying something to an older host: %v", err)
		}
	}
	if w.HostIn() != "" || w.Layout() != nil || w.Theme() != nil || w.SizeBy() != SizeByClient {
		t.Error("an older host was taken to have said how it stands")
	}
	if listedIDs(w) != "p1" {
		t.Fatalf("listed %q after", listedIDs(w))
	}
}

// silentHost takes the control channel and ends it before it says
// anything, as a connection that drops a moment after it is made does.
func silentHost(t *testing.T, key ssh.Signer) string {
	t.Helper()
	cfg := &ssh.ServerConfig{NoClientAuth: true}
	cfg.AddHostKey(key)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	go func() {
		for {
			nc, err := ln.Accept()
			if err != nil {
				return
			}
			go func() {
				_, chans, reqs, err := ssh.NewServerConn(nc, cfg)
				if err != nil {
					return
				}
				go ssh.DiscardRequests(reqs)
				for nch := range chans {
					if nch.ChannelType() != chanControl {
						_ = nch.Reject(ssh.UnknownChannelType, "no")
						continue
					}
					if ch, creqs, err := nch.Accept(); err == nil {
						go ssh.DiscardRequests(creqs)
						_ = ch.Close()
					}
				}
			}()
		}
	}()
	return ln.Addr().String()
}

// A window whose control channel ends before its first list is listed, so
// nothing waits on, but not heard: it has not said it reaches nothing.
func TestAControlChannelThatEndsFirstIsNotHeard(t *testing.T) {
	host, err := HostKey(filepath.Join(t.TempDir(), "host_key"))
	if err != nil {
		t.Fatal(err)
	}
	mine, _ := aKey(t, "")
	w, err := Dial(context.Background(), DialConfig{Addr: silentHost(t, host), Keys: []ssh.Signer{mine},
		HostKey: ssh.FixedHostKey(host.PublicKey())})
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	t.Cleanup(func() { _ = w.Close() })
	select {
	case <-w.Listed():
	case <-time.After(10 * time.Second):
		t.Fatal("not listed after the control channel ended")
	}
	if w.Heard() || w.Whole() || w.Run() != "" {
		t.Fatalf("heard %v, whole %v, run %q", w.Heard(), w.Whole(), w.Run())
	}
}

func TestALayoutTooLargeOrDeepIsNotTaken(t *testing.T) {
	deep := &Node{ID: "p", Kind: NodeItem}
	for i := range mostDepth + 2 {
		deep = &Node{ID: fmt.Sprintf("#%d", i), Kind: NodeGroup, Kids: []*Node{deep}}
	}
	raw, _ := json.Marshal([]WindowLayout{{Root: deep}})
	if _, err := readLayout(string(raw)); err == nil {
		t.Error("a layout too deep was taken")
	}
	if _, err := readLayout(strings.Repeat(" ", mostLayout+1)); err == nil {
		t.Error("a layout too large was taken")
	}
	if _, err := readLayout("[{]"); err == nil {
		t.Error("a broken layout was taken")
	}
}

// quiet drains what w has been told until it is told nothing more.
func quiet(w *Window) {
	for {
		select {
		case <-w.Changed():
		case <-time.After(200 * time.Millisecond):
			return
		}
	}
}

// toldAnything reports whether w is told something soon.
func toldAnything(w *Window) bool {
	select {
	case <-w.Changed():
		return true
	case <-time.After(500 * time.Millisecond):
		return false
	}
}

// A scoped client is told nothing when the host moves between panes
// outside its scope, or changes the layout only outside it: being told
// the same again would say that something it cannot see is going on.
// It is still told when what it may see changes.
func TestAScopedClientIsNotToldOfChangesOutsideItsScope(t *testing.T) {
	v := serveViewed(t, 1, func(int) *Scope { return &Scope{Panes: []string{"p1"}, Type: true} }, func(s *Server) {
		s.SetLayout(viewLayout())
		s.SetFocus("p3")
	})
	w := v.wins[0]
	waitView(t, "the layout", func() bool { return w.Layout() != nil })
	quiet(w)
	for i := range 4 {
		v.srv.SetFocus([]string{"p4", "p3"}[i%2])
		if toldAnything(w) {
			t.Errorf("focus move %d outside the scope was told", i+1)
		}
	}
	l := viewLayout()
	for i := range 4 {
		l[1].Root.Kids = append(l[1].Root.Kids, &Node{ID: "px" + strings.Repeat("x", i), Kind: NodeItem})
		v.srv.SetLayout(l)
		if toldAnything(w) {
			t.Errorf("layout change %d outside the scope was told", i+1)
		}
	}
	v.srv.SetFocus("p1")
	if !toldAnything(w) {
		t.Fatal("the host coming into the client's pane was not told")
	}
	waitView(t, "the host in p1", func() bool { return w.HostIn() == "p1" })
}

// The host turns away what a client says over its limits, or cannot
// read, and stays up: the next good one lands.
func TestTheHostRefusesWhatIsOverItsLimits(t *testing.T) {
	v := serveViewed(t, 1, nil, nil)
	w, c := v.wins[0], v.clients[0]
	ids := make([]string, mostShown+1)
	for i := range ids {
		ids[i] = "p"
	}
	raw, _ := json.Marshal(ids)
	long, _ := json.Marshal([]string{strings.Repeat("a", mostID+1)})
	for _, say := range []struct {
		kind    string
		payload []byte
	}{
		{reqShown, ssh.Marshal(shownSaid{JSON: string(raw)})},
		{reqShown, ssh.Marshal(shownSaid{JSON: string(long)})},
		{reqShown, ssh.Marshal(shownSaid{JSON: strings.Repeat("[", 100000) + strings.Repeat("]", 100000)})},
		{reqIn, ssh.Marshal(inSaid{Pane: strings.Repeat("a", mostID+1)})},
		{reqShown, []byte{1, 2, 3}},
	} {
		if err := w.say(say.kind, say.payload); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Shown([]string{"p2"}); err != nil {
		t.Fatal(err)
	}
	waitView(t, "the good shown", func() bool { s, ok := c.Shown(); return ok && len(s) == 1 && s[0] == "p2" })
	if p, _ := c.In(); p != "" {
		t.Errorf("took an over-long pane %q", p)
	}
}

// A client let in is told the theme before the panes and how they stand,
// so it never draws a window in a theme that is not the host's.
func TestTheThemeIsSaidBeforeThePanes(t *testing.T) {
	theme := slices.Index(viewOrder, reqTheme)
	for _, before := range []string{reqShareView, reqLayout, reqFocus} {
		if at := slices.Index(viewOrder, before); theme < 0 || at < theme {
			t.Errorf("%s is said before the theme: %v", before, viewOrder)
		}
	}
}
