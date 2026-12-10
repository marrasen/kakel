package view

import (
	"image"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/marrasen/kakel/app"
	"github.com/marrasen/kakel/machines"
	"github.com/marrasen/kakel/termview"

	"github.com/marrasen/kakel/internal/sessiontest"
	"github.com/marrasen/kakel/screen"

	"github.com/marrasen/gunim"
	"github.com/marrasen/gunim/geom"
	"github.com/marrasen/gunim/gunimtest"
	gi "github.com/marrasen/gunim/input"
	"github.com/marrasen/gunim/paint"
	"github.com/marrasen/gunim/widget"
	"github.com/marrasen/gunim/widget/dock"

	"github.com/marrasen/kakel/logs"
	"github.com/marrasen/kakel/remote"
	"github.com/marrasen/kakel/settings"
	"github.com/marrasen/kakel/ui/files"
	"github.com/marrasen/kakel/vt"
)

// lastWindow is the offscreen window windowStage made last, for a test
// that asks what the window's frame was told.
var lastWindow *gunim.Window

// lastUI is the window's UI as its last update had it, for a test that
// opens a dialog between frames.
var lastUI *gunim.UI

// windowStage mounts the window in an offscreen gunim window, and
// returns it with a way to publish a state and draw a few frames.
func windowStage(t *testing.T) (win *Window, sh *screen.Shells, publish func(app.State)) {
	t.Helper()
	return windowStageOf(t, geom.Sz(900, 600))
}

// windowStageOf is windowStage in a window of a given size.
func windowStageOf(t *testing.T, size geom.Size) (win *Window, sh *screen.Shells, publish func(app.State)) {
	t.Helper()
	w := gunimtest.New(t, size, nil)
	// Painted each frame, as gunimtest's windows were: these tests ask
	// where a node stands with UI.Bounds, which a window that paints
	// only when looked at answers from the frame it last painted.
	w.PaintWhenLooked(false)
	lastWindow = w
	sh = screen.NewShells()
	gunim.RegisterView(w, "window", func(app.State) *Window {
		win = NewWindow(sh, Shortcuts(), nil)
		return win
	}, func(win *Window, st app.State, u *gunim.UI) {
		lastUI = u
		win.Update(st, u)
	})
	c := w.Client()
	if err := c.Mount(gunim.Root, "window", "window", app.State{}, app.WindowTopic); err != nil {
		t.Fatal(err)
	}
	publish = func(st app.State) {
		t.Helper()
		st.Layout = withAllPanes(inWin(st.Layout, st.Window), st)
		if err := c.Publish(app.WindowTopic, st); err != nil {
			t.Fatal(err)
		}
		for range 3 {
			w.Frame(time.Second / 60)
		}
	}
	publish(app.State{})
	return win, sh, publish
}

func TestAJobArrivingOffStageShowsWhenTheJobsPaneComesBack(t *testing.T) {
	win, _, publish := windowStage(t)
	publish(twoPanes("p1", nil))
	publish(twoPanes("p2", nil))
	job := app.Job{ID: "j1", Title: "Copying 1 item to x", Detail: "Counting…", Share: -1}
	publish(twoPanes("p2", []app.Job{job}))
	publish(twoPanes("p1", []app.Job{job}))
	if _, ok := widget.RowOf[*jobCard](win.jobs.list, "j1"); !ok {
		t.Fatal("back on stage, the jobs pane lacks the job that arrived while it was away")
	}
}

// A machine's pane off stage is left alone, as a tunnel's ticking
// would otherwise add rows to a list out of the tree, and catches up as
// it comes back.
func TestAMachinePaneOffStageCatchesUpWhenItComesBack(t *testing.T) {
	win, _, publish := windowStage(t)
	tun := settings.SavedTunnel{Host: "prod", HostID: "s1", Kind: "local", Listen: "localhost:5432", Target: "db:5432"}
	st := func(focus string, kept []settings.SavedTunnel) app.State {
		return app.State{
			Saved:        []remote.Host{{ID: "s1", Name: "prod", Address: "prod.example"}},
			Panes:        []app.Pane{{ID: "mp", Title: "prod", Machine: "s1", Kind: app.KindMachine}, {ID: "p2", Title: "gthome", Kind: app.KindFileManager}},
			Layout:       boxLayout(&app.Box{Pane: focus}),
			Focus:        focus,
			SavedTunnels: kept,
		}
	}
	publish(st("mp", nil))
	publish(st("p2", nil))
	// Long enough for the pane to have gone out of the tree.
	for range 300 {
		lastWindow.Frame(time.Second / 60)
	}
	publish(st("p2", []settings.SavedTunnel{tun}))
	publish(st("mp", []settings.SavedTunnel{tun}))
	if got := titlesOf(win.machinePanes["mp"]); !slices.Contains(got, "localhost:5432 → db:5432") {
		t.Fatalf("back on stage, the rows are %q, without the tunnel kept while it was away", got)
	}
}

func TestATunnelChangingOffStageShowsWhenItsPaneComesBack(t *testing.T) {
	win, sh, publish := windowStage(t)
	// The tunnel's account, as the program gives the pane.
	account := logs.New(10, nil).Open()
	t.Cleanup(func() { _ = account.Close() })
	quiet := screen.Hooks{Output: func() {}, Title: func(string) {}, Exit: func() {}, Clipboard: func(string) {}}
	sh.Set("p1", screen.Open(account, vt.DefaultPalette(), quiet))
	st := func(focus string, live bool) app.State {
		return app.State{
			Panes:   []app.Pane{{ID: "p1", Title: "Tunnel", Machine: "srv", Kind: app.KindTunnel, Tunnel: "t1"}, {ID: "p2", Title: "gthome", Kind: app.KindFileManager}},
			Layout:  boxLayout(&app.Box{Pane: focus}),
			Focus:   focus,
			Tunnels: []app.Tunnel{{ID: "t1", Machine: "srv", Label: ":80 → x:80", Note: "idle", Live: live, Pane: "p1"}},
		}
	}
	publish(st("p1", true))
	publish(st("p2", true))
	publish(st("p2", false))
	publish(st("p1", false))
	bar := win.tunnelPanes["p1"].bar
	if len(bar.bar.shown) != 1 || bar.bar.shown[0] != bar.close || bar.close.Label != "Clear" {
		t.Fatalf("back on stage, the stopped tunnel's bar offers %d buttons, the last saying %q", len(bar.bar.shown), bar.close.Label)
	}
}

func TestABellAsksForAttentionOnlyWithoutTheKeyboard(t *testing.T) {
	_, _, publish := windowStage(t)
	st := twoPanes("p1", nil)
	st.Bells = 1
	st.Panes[0].Rang = true
	publish(st)
	// With the keyboard, Windows would only flicker the window's frame.
	if got := lastWindow.Offscreen().Attention(); got != 0 {
		t.Fatalf("a bell in the window with the keyboard asked for attention %d times", got)
	}
	lastWindow.Input(gi.WindowFocusLost{})
	st.Bells = 2
	publish(st)
	if got := lastWindow.Offscreen().Attention(); got != 1 {
		t.Fatalf("a bell in a window without the keyboard asked for attention %d times", got)
	}
}

// seenSent is the panes of the AsksSeen the window sent since last asked.
func seenSent() []string {
	var out []string
	for _, in := range sentIntents() {
		if s, ok := in.(app.AsksSeen); ok {
			out = append(out, s.Panes...)
		}
	}
	return out
}

// An agent asking in a pane out of sight rings as a bell does; the pane's
// tab says so until the ask ends, and its row in the sidebar too. The
// window asks for attention in the taskbar only without the keyboard,
// for an ask in the pane in front too. An ask is seen, and told of once,
// when its pane is on stage in the window with the keyboard: not while
// its tab is behind.
func TestAnAgentsAskIsSaidOnItsTab(t *testing.T) {
	win, _, publish := windowStage(t)
	// Before the view has its first state, as a window can be given the
	// keyboard as it opens: that counts too.
	lastWindow.Input(gi.WindowFocusGained{})
	st := twoPanes("p1", nil)
	st.Layout = tabsLayout("p1", "p1", "p2")
	publish(st)
	sentIntents()
	st.Panes[1].Asking = "the sudo password"
	st.Pings.Asks = 1
	publish(st)
	if got := win.tabFace("p2").Badge; got != askingBadge {
		t.Errorf("the asking pane's tab says %q", got)
	}
	if got := win.tabFace("p1").Badge; got != "" {
		t.Errorf("the other tab says %q", got)
	}
	if it := paneItem(st.Panes[1], ""); it.note != "agent asks" {
		t.Errorf("the asking pane's row says %q", it.note)
	}
	if got := lastWindow.Offscreen().Attention(); got != 0 {
		t.Fatalf("an ask in the window with the keyboard asked for attention %d times", got)
	}
	if got := seenSent(); len(got) != 0 {
		t.Fatalf("with its tab behind, the ask was told seen in %v", got)
	}
	st.Layout, st.Focus = tabsLayout("p2", "p1", "p2"), "p2"
	publish(st)
	if got := seenSent(); !slices.Equal(got, []string{"p2"}) {
		t.Fatalf("with its tab in front, the asks seen are %v", got)
	}
	publish(st)
	if got := seenSent(); len(got) != 0 {
		t.Fatalf("told again of %v", got)
	}

	lastWindow.Input(gi.WindowFocusLost{})
	st.Layout, st.Focus = tabsLayout("p1", "p1", "p2"), "p1"
	st.Panes[0].Asking, st.Pings.FrontAsks = "the key's passphrase", 1
	publish(st)
	if got := lastWindow.Offscreen().Attention(); got != 1 {
		t.Fatalf("an ask in the pane in front of a window without the keyboard asked for attention %d times", got)
	}
	// Out of sight, it rings again now and then, asking nothing more of
	// the taskbar; given the keyboard, the window says it was seen.
	st.Pings.AskAgain = 1
	publish(st)
	if got := lastWindow.Offscreen().Attention(); got != 1 {
		t.Fatalf("ringing again asked for attention, %d times in all", got)
	}
	if got := seenSent(); len(got) != 0 {
		t.Fatalf("without the keyboard, the window told %v seen", got)
	}
	lastWindow.Input(gi.WindowFocusGained{})
	if got := seenSent(); !slices.Equal(got, []string{"p1"}) {
		t.Fatalf("given the keyboard, the asks seen are %v", got)
	}
	st.Panes[0].Asking, st.Panes[1].Asking = "", ""
	publish(st)
	if a, b := win.tabFace("p1").Badge, win.tabFace("p2").Badge; a != "" || b != "" {
		t.Errorf("the ask over, the tabs say %q and %q", a, b)
	}
}

// A window no focus event has given the keyboard, as one opened behind
// others at start, counts as without it: an ask in its pane in front
// asks for attention, and is not seen.
func TestAnAskInAWindowNeverFocusedIsNotSeen(t *testing.T) {
	_, _, publish := windowStage(t)
	st := twoPanes("p1", nil)
	st.Panes[0].Asking, st.Pings.FrontAsks = "the sudo password", 1
	publish(st)
	if got := lastWindow.Offscreen().Attention(); got != 1 {
		t.Fatalf("the ask asked for attention %d times", got)
	}
	if got := seenSent(); len(got) != 0 {
		t.Fatalf("the window told %v seen", got)
	}
}

// A pane sliding in, and the pane it slides in beside, keep shells of
// a usable size, and each shell is resized once, not on every frame.
func TestAPaneSlidingInKeepsItsShellAUsableSize(t *testing.T) {
	win, sh, publish := windowStage(t)
	_ = win
	quiet := screen.Hooks{Output: func() {}, Title: func(string) {}, Exit: func() {}, Clipboard: func(string) {}}
	var got []*sizes
	for _, id := range []string{"p1", "p2"} {
		s := &sizes{Typed: sessiontest.New()}
		got = append(got, s)
		sh.Set(id, screen.Open(s, vt.DefaultPalette(), quiet))
		t.Cleanup(func() { _ = sh.Get(id).T.Close() })
	}
	panes := []app.Pane{{ID: "p1", Title: "Terminal 1"}, {ID: "p2", Title: "Terminal 2"}}
	publish(app.State{Panes: panes, Layout: boxLayout(&app.Box{Pane: "p1"}), Focus: "p1"})
	// The second slides in beside the first, frame by frame.
	publish(app.State{Panes: panes, Focus: "p2", Layout: boxLayout(&app.Box{ID: "s1", Share: 0.5, A: &app.Box{Pane: "p1"}, B: &app.Box{Pane: "p2"}})})
	for range 60 {
		lastWindow.Frame(time.Second / 60)
	}
	for i, s := range got {
		s.mu.Lock()
		for _, size := range s.seen {
			if size[0] < termview.LeastCols || size[1] < termview.LeastRows {
				t.Errorf("shell %d was given %dx%d on the way", i+1, size[0], size[1])
			}
		}
		s.mu.Unlock()
	}
	// The panes keep their widths on the way: the new shell is given the
	// width it comes to rest at, and the first keeps its own until the
	// slide is over. Neither is wrapped to the widths in between. (The
	// first loses a row at once, to the line naming it in the split.)
	for i, s := range got {
		s.mu.Lock()
		var cols []int
		for _, size := range s.seen {
			cols = append(cols, size[0])
		}
		s.mu.Unlock()
		if cols = slices.Compact(cols); len(cols) > 2 {
			t.Errorf("shell %d was given widths %v as the pane slid in, want its own and the one it ends at", i+1, cols)
		}
	}
	s := got[1]
	s.mu.Lock()
	defer s.mu.Unlock()
	if n := len(s.seen); n == 0 || s.seen[n-1][0] >= got[0].seen[0][0] {
		t.Fatalf("the new shell was given %v, want it narrower than the whole stage", s.seen)
	}
}

// nextIntent is the next intent the window sends, or fails.
// nextIntentPast returns the window's next intent other than the
// keyboard coming into the Machines pane, which a click in it sends
// first.
func nextIntentPast(t *testing.T) gunim.Intent {
	t.Helper()
	for {
		in := nextIntent(t)
		if in != (app.FocusPane{Pane: "ps"}) {
			return in
		}
	}
}

// nextIntent is the next intent the window sends, past where it says
// its stage and its tabs are, which it says as they move.
func nextIntent(t *testing.T) gunim.Intent {
	t.Helper()
	for {
		select {
		case env := <-lastWindow.Client().Intents():
			if isStageSized(env.Intent) {
				continue
			}
			return env.Intent
		case <-time.After(time.Second):
			t.Fatal("the window sent nothing")
			return nil
		}
	}
}

func TestTheSidebarWorksFromTheKeyboard(t *testing.T) {
	win, _, publish := windowStage(t)
	st := withServers(twoPanes("p2", nil))
	publish(st)
	// Drained: focusing a pane says so.
	for len(lastWindow.Client().Intents()) > 0 {
		<-lastWindow.Client().Intents()
	}
	press := func(k gi.Key) {
		lastWindow.Input(gi.KeyPress{Key: k})
		lastWindow.Frame(time.Second / 60)
	}
	lastWindow.Input(gi.KeyPress{Key: gi.KeyL, Mods: gi.ModControl | gi.ModShift})
	lastWindow.Frame(time.Second / 60)
	if in := nextIntent(t); in != (app.ShowServers{}) {
		t.Fatalf("Go to Machines sent %#v", in)
	}
	// The program puts the Machines pane in front, and the keyboard goes
	// to the row of the pane last worked in.
	st.Focus = "ps"
	publish(st)
	focused := func() string {
		for _, k := range win.cards.keys() {
			if row, ok := win.cards.row(k); ok && row.ring.Target() == 1 {
				return string(k)
			}
		}
		return ""
	}
	if got := focused(); got != "p2" {
		t.Fatalf("going to the Machines pane lit %q, want the row of the pane last worked in", got)
	}
	press(gi.KeyUp)
	if got := focused(); got != "p1" {
		t.Fatalf("up went to %q", got)
	}
	keys := win.cards.keys()
	last := string(keys[len(keys)-1])
	press(gi.KeyEnd)
	if got := focused(); got != last {
		t.Fatalf("End went to %q, want the last row, %q", got, last)
	}
	// Home goes to the first card's header, and Down from it to what is
	// open on it.
	press(gi.KeyHome)
	if got := focused(); got != "machine:" {
		t.Fatalf("Home went to %q", got)
	}
	press(gi.KeyDown)
	if got := focused(); got != "p1" {
		t.Fatalf("Down from the header went to %q", got)
	}
	press(gi.KeyPageDown)
	if got := focused(); got != last {
		t.Fatalf("PageDown went to %q, want the last row, %q", got, last)
	}
	press(gi.KeyPageUp)
	press(gi.KeyDown)
	press(gi.KeyEnter)
	if in := nextIntentPast(t); in != (app.FocusPane{Pane: "p1"}) {
		t.Fatalf("Enter sent %#v", in)
	}
	press(gi.KeyDelete)
	if in, ok := nextIntentPast(t).(app.ClosePane); !ok || in.Pane != "p1" {
		t.Fatalf("Delete sent %#v", in)
	}
}

func TestAMachinesPlusOpensWhatCanBeOpenedThere(t *testing.T) {
	win, _, publish := windowStage(t)
	st := withDefaults(withServers(twoPanes("p2", nil)))
	publish(st)
	for len(lastWindow.Client().Intents()) > 0 {
		<-lastWindow.Client().Intents()
	}
	row, ok := win.cards.row("machine:")
	if !ok {
		t.Fatal("this computer has no heading")
	}
	// The rows settle in first.
	for range 60 {
		lastWindow.Frame(time.Second / 60)
	}
	// Its card's ⋯ opens the menu.
	box, _ := lastUI.Bounds(row)
	at := row.menuAnchor(box.Size(), lastUI.Theme()).Center().Add(box.Min)
	lastWindow.Input(gi.PointerDown{Pos: at, Button: gi.ButtonPrimary, Clicks: 1})
	lastWindow.Input(gi.PointerUp{Pos: at, Button: gi.ButtonPrimary})
	lastWindow.Frame(time.Second / 60)
	// The program answers the keyboard coming into the Machines pane,
	// which leaves the keyboard in the menu.
	st.Focus = "ps"
	publish(st)
	// Its lines are grouped under headings.
	if m := row.menu; m == nil || !m.Items()[0].Caption || m.Items()[0].Label != "Shells" ||
		!slices.ContainsFunc(m.Items(), func(it widget.MenuItem) bool { return it.Label == "Files" }) {
		t.Fatalf("this computer's menu is %+v", row.menu)
	}
	for _, k := range []gi.Key{gi.KeyDown, gi.KeyEnter} {
		lastWindow.Input(gi.KeyPress{Key: k})
		lastWindow.Frame(time.Second / 60)
	}
	if in := nextIntentPast(t); in != (app.OpenOn{}) {
		t.Fatalf("the first line of this computer's menu sent %#v", in)
	}
}

func TestTheReaderShowsWhatArrivesAndWhatFollows(t *testing.T) {
	win, _, publish := windowStage(t)
	lines := []string{
		`{"level":"info","msg":"started","time":"2026-09-26T10:00:00Z"}`,
		`{"level":"warn","msg":"slow","time":"2026-09-26T10:00:01Z"}`,
		`{"level":"info","msg":"served","time":"2026-09-26T10:00:02Z"}`,
		`{"level":"info","msg":"served","time":"2026-09-26T10:00:03Z"}`,
		`{"level":"info","msg":"served","time":"2026-09-26T10:00:04Z"}`,
	}
	st := app.State{Panes: []app.Pane{{ID: "p1", Title: "app.log", Kind: app.KindReader}}, Layout: boxLayout(&app.Box{Pane: "p1"}), Focus: "p1"}
	st.Readers = map[string]app.Reader{"p1": {Path: "/var/log/app.log", Name: "app.log", Lines: lines, Seq: 1}}
	publish(st)
	rd := win.readers["p1"]
	if rd == nil || rd.r == nil || rd.r.Lines() == 0 {
		t.Fatal("the reader shows nothing")
	}
	if !rd.r.IsLog() {
		t.Fatal("a JSON log reads as plain text")
	}
	// Read again longer, the reader takes the new read.
	st.Readers = map[string]app.Reader{"p1": {Path: "/var/log/app.log", Name: "app.log", Lines: append(lines, `{"level":"error","msg":"down","time":"2026-09-26T10:00:02Z"}`), Seq: 2}}
	publish(st)
	if got := rd.r.Lines(); got < 6 {
		t.Fatalf("read again, the reader holds %d lines", got)
	}
	for range 5 {
		lastWindow.Frame(time.Second / 60)
	}
}

func TestTheReaderShowsAnImage(t *testing.T) {
	win, _, publish := windowStage(t)
	img := image.NewRGBA(image.Rect(0, 0, 40, 20))
	st := app.State{Panes: []app.Pane{{ID: "p1", Title: "dot.png", Kind: app.KindReader}}, Layout: boxLayout(&app.Box{Pane: "p1"}), Focus: "p1"}
	st.Readers = map[string]app.Reader{"p1": {Path: "/x/dot.png", Name: "dot.png", Pic: &files.Pic{Img: img, Kind: "PNG", Was: image.Pt(40, 20)}, Seq: 1}}
	publish(st)
	rd := win.readers["p1"]
	if rd == nil || rd.r == nil || !rd.r.ShowsAnImage() || rd.r.Image() == nil {
		t.Fatal("the image is not shown")
	}
	for range 5 {
		lastWindow.Frame(time.Second / 60)
	}
	drawn := false
	for _, op := range lastWindow.Offscreen().Ops() {
		if im, ok := op.(*paint.ImageOp); ok && im.Image == rd.pic {
			drawn = true
		}
	}
	if !drawn {
		t.Fatal("the image was never painted")
	}
}

func TestTheReaderCopiesAndSaves(t *testing.T) {
	win, _, publish := windowStage(t)
	st := app.State{Panes: []app.Pane{{ID: "p1", Title: "notes.txt", Kind: app.KindReader}}, Layout: boxLayout(&app.Box{Pane: "p1"}), Focus: "p1"}
	st.Readers = map[string]app.Reader{"p1": {Path: "/x/notes.txt", Name: "notes.txt", Lines: []string{"first", "second", "third"}, Seq: 1}}
	publish(st)
	for len(lastWindow.Client().Intents()) > 0 {
		<-lastWindow.Client().Intents()
	}
	rd := win.readers["p1"]
	press := func(k gi.Key, mods gi.Mods) {
		lastWindow.Input(gi.KeyPress{Key: k, Mods: mods})
		lastWindow.Frame(time.Second / 60)
	}
	press(gi.KeyA, gi.ModControl)
	press(gi.KeyC, gi.ModControl)
	if got, _ := lastWindow.Offscreen().Clipboard(); got != "first\nsecond\nthird" {
		t.Fatalf("Ctrl+A and Ctrl+C copied %q", got)
	}

	press(gi.KeyS, gi.ModControl)
	press(gi.KeyEnter, 0)
	in, ok := nextIntent(t).(app.SaveLines)
	if !ok || in.Pane != "p1" || in.Path != filepath.Join("~", "notes.txt") || len(in.Lines) != 3 {
		t.Fatalf("Ctrl+S and Enter sent %#v", in)
	}
	_, rows := rd.g.Size()
	if got := gridRow(rd, rows-1); !strings.Contains(got, "saving") {
		t.Fatalf("while the save is out, the reader says %q", got)
	}
	// The program says how it went, and the reader says so.
	r := st.Readers["p1"]
	r.Saves, r.SaveErr = 1, "the disk is full"
	st.Readers = map[string]app.Reader{"p1": r}
	publish(st)
	if got := gridRow(rd, rows-1); !strings.Contains(got, "the disk is full") {
		t.Fatalf("the save failed, and the reader says %q", got)
	}
}

// F11 fills the screen with the stage alone: the menu bar and the
// status line slide away, and come back with F11 again.
func TestFullScreenShowsTheStageAlone(t *testing.T) {
	win, _, publish := windowStage(t)
	st := twoPanes("p2", nil)
	st.Status = "Connecting…"
	publish(st)
	settle := func() {
		for range 90 {
			lastWindow.Frame(time.Second / 60)
		}
	}
	settle()
	before, ok := lastUI.Bounds(win.stage)
	if !ok || before.Min.Y < 20 || before.Max.Y > 590 {
		t.Fatalf("before F11 the stage is at %v, want it under the menu bar and over the status line", before)
	}

	win.run("view.fullScreen", lastUI)
	settle()
	if !lastWindow.Offscreen().FullScreen() {
		t.Fatal("F11 left the window out of full screen")
	}
	all, _ := lastUI.Bounds(win.stage)
	if d := all.Min; d.X > 0.5 || d.Y > 0.5 || all.Max.X < 899.5 || all.Max.Y < 599.5 {
		t.Fatalf("in full screen the stage is at %v, want the whole window", all)
	}

	win.run("view.fullScreen", lastUI)
	settle()
	if lastWindow.Offscreen().FullScreen() {
		t.Fatal("F11 again kept the window full screen")
	}
	if back, _ := lastUI.Bounds(win.stage); back != before {
		t.Fatalf("after F11 again the stage is at %v, want %v as before", back, before)
	}
}

// Two panes on stages of their own, jobs and a file manager, with
// focus on one of them.
func twoPanes(focus string, jobs []app.Job) app.State {
	return app.State{
		Panes:  []app.Pane{{ID: "p1", Title: "Jobs", Kind: app.KindJobs}, {ID: "p2", Title: "gthome", Kind: app.KindFileManager}},
		Layout: boxLayout(&app.Box{Pane: focus}),
		Focus:  focus,
		Jobs:   jobs,
	}
}

// withServers puts the Machines pane, "ps", on stage in st, at the left
// of what is there, where the sidebar was.
func withServers(st app.State) app.State {
	st.Panes = append(slices.Clone(st.Panes), app.Pane{ID: "ps", Title: "Machines", Kind: app.KindServers})
	ps := &dock.Node{ID: "#gps", Kind: dock.Group, Front: "ps", Kids: []*dock.Node{{ID: "ps", Kind: dock.Item}}}
	if len(st.Layout.Windows) == 0 || st.Layout.Windows[0].Root == nil {
		st.Layout = boxLayout(&app.Box{Pane: "ps"})
		return st
	}
	st.Layout = st.Layout.Clone()
	w := &st.Layout.Windows[0]
	w.Root = &dock.Node{ID: "#sidebar", Kind: dock.Row, Share: 0.3, Kids: []*dock.Node{ps, w.Root}}
	return st
}

// sizes records the sizes a shell is given.
type sizes struct {
	*sessiontest.Typed
	mu   sync.Mutex
	seen [][2]int
}

func (s *sizes) Resize(cols, rows int) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.seen = append(s.seen, [2]int{cols, rows})
	return nil
}

// gridRow is a row of the reader's cells, as text.
func gridRow(rd *reader, y int) string {
	cols, _ := rd.g.Size()
	var b strings.Builder
	for x := range cols {
		if r := rd.g.At(x, y).Rune; r != 0 {
			b.WriteRune(r)
		}
	}
	return b.String()
}

// withDefaults gives st what the program publishes of what opens on each
// machine by default: here the shells listed, the one st says first;
// on each server its own shell, called bash; and Home for files.
func withDefaults(st app.State) app.State {
	st.Defaults = map[machines.ID]app.MachineDefaults{}
	local := app.MachineDefaults{Files: "Home", FilesKey: app.FilesFound + app.FoundHome}
	for _, s := range st.Shells {
		def := s.ID == st.DefaultShell
		local.Shells = append(local.Shells, app.ShellEntry{Action: "shell:" + s.ID, Name: s.Title, Default: def})
		if def {
			local.Shell = s.Title
		}
	}
	if len(local.Shells) == 0 {
		local.Shell, local.Shells = "bash", []app.ShellEntry{{Action: "terminal", Name: "bash", Default: true}}
	}
	st.Defaults[machines.Local] = local
	server := app.MachineDefaults{Shell: "bash", Files: "Home", FilesKey: app.FilesFound + app.FoundHome,
		Shells: []app.ShellEntry{{Action: "terminal", Name: "bash", Default: true}}}
	for _, h := range st.Saved {
		st.Defaults[machines.ID(h.ID)] = server
	}
	for _, m := range st.Machines {
		if _, ok := st.Defaults[m.ID]; !ok {
			st.Defaults[m.ID] = server
		}
	}
	return st
}

// Space works a sidebar row as gunim's buttons go: as it comes back up,
// once however long it is held.
func TestSpaceWorksASidebarRowOnceAsItComesUp(t *testing.T) {
	_, _, publish := windowStage(t)
	st := withServers(twoPanes("p2", nil))
	publish(st)
	lastWindow.Input(gi.KeyPress{Key: gi.KeyL, Mods: gi.ModControl | gi.ModShift})
	lastWindow.Frame(time.Second / 60)
	st.Focus = "ps"
	publish(st)
	for len(lastWindow.Client().Intents()) > 0 {
		<-lastWindow.Client().Intents()
	}
	lastWindow.Input(gi.KeyPress{Key: gi.KeySpace})
	for range 3 {
		lastWindow.Input(gi.KeyPress{Key: gi.KeySpace, Repeat: true})
	}
	lastWindow.Frame(time.Second / 60)
	for len(lastWindow.Client().Intents()) > 0 {
		if in := (<-lastWindow.Client().Intents()).Intent; in != (app.FocusPane{Pane: "ps"}) && !isStageSized(in) {
			t.Fatalf("Space held down sent %#v", in)
		}
	}
	lastWindow.Input(gi.KeyRelease{Key: gi.KeySpace})
	lastWindow.Frame(time.Second / 60)
	if in := nextIntentPast(t); in != (app.FocusPane{Pane: "p2"}) {
		t.Fatalf("Space let go sent %#v", in)
	}
}
