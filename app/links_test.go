package app

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/marrasen/kakel/grid"
	"github.com/marrasen/kakel/input"
	"github.com/marrasen/kakel/internal/testhome"
	"github.com/marrasen/kakel/machines"
)

// ctrlClick clicks with Ctrl down on where text is on pane id's
// screen, once it is drawn there.
func ctrlClick(t *testing.T, a *app, id, text string) {
	t.Helper()
	term := a.terminal(id)
	row, col := -1, 2
	// Links are found in the drawn screen, which keeps its last draw while output is being read.
	waitFor(t, a, text+" on the drawn screen", func() bool {
		a.shells.Get(id).Drawn(func(g *grid.Grid) { row = rowStarting(g, text) })
		return row >= 0
	})
	_, _ = term.HandleMouse(input.MouseEvent{Kind: input.MousePress, Button: input.MouseLeft, Col: col, Row: row, Mods: input.ModCtrl})
	_, _ = term.HandleMouse(input.MouseEvent{Kind: input.MouseRelease, Button: input.MouseLeft, Col: col, Row: row, Mods: input.ModCtrl})
}

// rowStarting is the first row of g that starts with text, or -1. The
// command line echoes text too, but after the prompt.
func rowStarting(g *grid.Grid, text string) int {
	cols, rows := g.Size()
	want := []rune(text)
	if len(want) > cols {
		return -1
	}
	for y := range rows {
		x := 0
		for x < len(want) && g.At(x, y).Rune == want[x] {
			x++
		}
		if x == len(want) {
			return y
		}
	}
	return -1
}

func TestCtrlClickOpensAnAddressInTheBrowser(t *testing.T) {
	a, _ := agentApp(t)
	opened := make(chan string, 1)
	was := openInBrowser
	openInBrowser = func(at string) error { opened <- at; return nil }
	t.Cleanup(func() { openInBrowser = was })
	id := a.st.Panes[0].ID
	a.terminal(id).Paste(clearAndEcho("https://example.com/docs") + "\r")
	ctrlClick(t, a, id, "https://example.com/docs")
	var got string
	waitFor(t, a, "the browser", func() bool {
		select {
		case got = <-opened:
			return true
		default:
			return false
		}
	})
	if got != "https://example.com/docs" {
		t.Fatalf("the browser was given %q", got)
	}
}

func TestCtrlClickOpensAFileInTheViewer(t *testing.T) {
	a, _ := agentApp(t)
	file := filepath.Join(testhome.Dir(t), "notes.txt")
	if err := os.WriteFile(file, []byte("one\ntwo\nthree\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	id := a.st.Panes[0].ID
	widen(a, id)
	a.terminal(id).Paste(clearAndEcho(file) + "\r")
	ctrlClick(t, a, id, file)
	waitFor(t, a, "the viewer", func() bool {
		for _, v := range a.st.Views {
			if v.Path == file && string(v.Data) == "one\ntwo\nthree\n" {
				return true
			}
		}
		return false
	})
}

func TestAServersLocalAddressOpensThroughATunnel(t *testing.T) {
	a, _, echo := tunnelApp(t)
	opened := make(chan string, 2)
	was := openInBrowser
	openInBrowser = func(at string) error { opened <- at; return nil }
	t.Cleanup(func() { openInBrowser = was })
	_, port, _ := strings.Cut(echo, ":")
	if err := a.openLink("srv", "http://localhost:"+port+"/app?x=1"); err != nil {
		t.Fatal(err)
	}
	got := <-opened
	if len(a.st.Tunnels) != 1 || !strings.HasSuffix(got, "/app?x=1") || strings.Contains(got, ":"+port+"/") {
		t.Fatalf("opened %q over tunnels %+v", got, a.st.Tunnels)
	}
	// A second click goes through the same tunnel.
	if err := a.openLink("srv", "http://127.0.0.1:"+port+"/other"); err != nil {
		t.Fatal(err)
	}
	<-opened
	if len(a.st.Tunnels) != 1 {
		t.Fatalf("the second click opened another tunnel: %+v", a.st.Tunnels)
	}
	// This machine's own localhost is the browser's to reach.
	if err := a.openLink(machines.Local, "http://localhost:"+port+"/here"); err != nil {
		t.Fatal(err)
	}
	if got := <-opened; got != "http://localhost:"+port+"/here" || len(a.st.Tunnels) != 1 {
		t.Fatalf("this machine's localhost opened as %q, over tunnels %+v", got, a.st.Tunnels)
	}
}

func TestTheScrollbackOpensInAReaderToSearch(t *testing.T) {
	a, _ := agentApp(t)
	id := a.st.Panes[0].ID
	// Typed at the prompt, so the numbers start a line of their own.
	waitFor(t, a, "the prompt", func() bool { return strings.Contains(a.terminal(id).Text(), promptEnd()) })
	a.terminal(id).Paste(countTo("300") + "\r")
	waitFor(t, a, "the numbers", func() bool { return strings.Contains(a.terminal(id).AllText(), "\n300\n") })
	a.handle(ShowScrollback{Pane: id})
	if len(a.st.Panes) != 2 || a.st.Panes[1].Kind != KindReader {
		t.Fatalf("the panes are %+v", a.st.Panes)
	}
	r := a.st.Readers[a.st.Panes[1].ID]
	text := strings.Join(r.Lines, "\n")
	// The last number may end the text, the prompt after it not come yet.
	if !r.Find || !strings.Contains(text, "\n1\n2\n3\n") || !strings.Contains(text+"\n", "\n300\n") {
		t.Fatalf("the reader holds %d lines, find %v, starting %q", len(r.Lines), r.Find, r.Lines[:5])
	}
	if strings.ContainsAny(filepath.Base(r.SaveAs), `/:`) || !strings.HasSuffix(r.SaveAs, " scrollback.txt") {
		t.Fatalf("a save is offered at %q", r.SaveAs)
	}
	// Asked again, the same viewer comes forward with its find open
	// again, and reading it again reads what the pane has said since.
	reader := a.st.Panes[1].ID
	a.st.Focus = id
	// At the prompt again first: typed sooner, the line is echoed among
	// the numbers and its output lands after the prompt, not on a line
	// of its own.
	waitFor(t, a, "the prompt after the numbers", func() bool {
		all := a.terminal(id).AllText()
		_, after, _ := strings.Cut(all, "\n300\n")
		return strings.Contains(after, promptEnd())
	})
	a.terminal(id).Paste("echo later-line\r")
	waitFor(t, a, "the echo", func() bool { return strings.Contains(a.terminal(id).AllText(), "\nlater-line\n") })
	a.handle(ShowScrollback{Pane: id})
	if r := a.st.Readers[reader]; len(a.st.Panes) != 2 || a.st.Focus != reader || r.FindAgain != 1 {
		t.Fatalf("asked again, the panes are %+v, the focus on %s, the reader %+v", a.st.Panes, a.st.Focus, r.FindAgain)
	}
	a.handle(ReadAgain{Pane: reader})
	if r := a.st.Readers[reader]; !slices.Contains(r.Lines, "later-line") {
		t.Fatalf("read again, the reader ends %q", r.Lines[len(r.Lines)-3:])
	}
}

// A path in a pane on a server is found and opened with nothing open
// on its files: the server's files are opened for it.
func TestAPathOnAServerOpensWithItsFilesNotOpen(t *testing.T) {
	a, answering := dialApp(t)
	a.handle(OpenOn{Machine: "srv"})
	waitFor(t, a, "a shell on the server", func() bool { answering(); return oneShell(a) })
	if a.fsFor("srv") != nil {
		t.Fatal("the server's files were open before anything asked for them")
	}
	file := filepath.Join(testhome.Dir(t), "notes.txt")
	if err := os.WriteFile(file, []byte("one\ntwo\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	// Asked again each frame, as the pointer rests on the path.
	var at string
	var found bool
	waitFor(t, a, "the path to be found", func() bool {
		at, _, found = a.findFar("srv", file, "")
		return found
	})
	if at != file {
		t.Fatalf("found %q, want %q", at, file)
	}
	if err := a.openPath("srv", at, false, 0); err != nil {
		t.Fatal(err)
	}
	waitFor(t, a, "the viewer", func() bool {
		for _, v := range a.st.Views {
			if v.Path == onServer(file) && string(v.Data) == "one\ntwo\n" {
				return true
			}
		}
		return false
	})
	if len(a.st.Notices) != 0 {
		t.Fatalf("it said %+v", a.st.Notices)
	}
	// The connection gone, what the server said is forgotten.
	_ = a.machines.Get("srv").Conn.Close()
	waitFor(t, a, "the connection to go", func() bool { return a.machines.Get("srv").Conn == nil && a.fsFor("srv") == nil })
	a.far.mu.Lock()
	defer a.far.mu.Unlock()
	if len(a.far.known) != 0 {
		t.Fatalf("after the connection went, it still knew %v", a.far.known)
	}
}

// A path in a pane on a server that is not connected is not looked
// for, and connecting is left to the user.
func TestAPathOnAServerNotConnectedIsNotLookedFor(t *testing.T) {
	a, _ := dialApp(t)
	for range 3 {
		if _, _, found := a.findFar("srv", "/etc/hostname", ""); found {
			t.Fatal("found a path on a server not connected")
		}
		waitFor(t, a, "the ask to finish", func() bool {
			a.far.mu.Lock()
			defer a.far.mu.Unlock()
			return len(a.far.asking) == 0
		})
	}
	if len(a.machines.Dialing()) != 0 || len(a.machines.Connected()) != 0 || len(a.st.Asks) != 0 {
		t.Fatalf("looking for a path connected: dialing %v, connections %v, asks %v", a.machines.Dialing(), a.machines.Connected(), a.st.Asks)
	}
	a.far.mu.Lock()
	defer a.far.mu.Unlock()
	if len(a.far.known) != 0 {
		t.Fatalf("not knowing was remembered: %v", a.far.known)
	}
}

// A path in a server's pane is joined to its folder as the folder is
// written, and a whole one is left as it is.
func TestAPathOnAServerIsJoinedAsItsFolderIsWritten(t *testing.T) {
	for _, c := range []struct{ dir, text, want string }{
		{"/home/me", "notes.txt", "/home/me/notes.txt"},
		{`C:\Users\me`, "notes.txt", `C:\Users\me\notes.txt`},
		{`C:\Users\me\`, `src\main.go`, `C:\Users\me\src\main.go`},
		{"/home/me", `\\nas\share\x`, `\\nas\share\x`},
		{"/home/me", `D:\x`, `D:\x`},
		{"", "notes.txt", ""},
	} {
		if got, _ := farJoin(c.dir, c.text); got != c.want {
			t.Errorf("%q in %q is %q, want %q", c.text, c.dir, got, c.want)
		}
	}
}

// A path not there on a server is looked for again a while later: a
// file may be made there since.
func TestAPathNotThereOnAServerIsLookedForAgain(t *testing.T) {
	a, answering := dialApp(t)
	a.handle(OpenOn{Machine: "srv"})
	waitFor(t, a, "a shell on the server", func() bool { answering(); return oneShell(a) })
	file := filepath.Join(testhome.Dir(t), "later.txt")
	waitFor(t, a, "the path found missing", func() bool {
		a.findFar("srv", file, "")
		a.far.mu.Lock()
		defer a.far.mu.Unlock()
		_, known := a.far.known["srv\x00"+file]
		return known
	})
	if err := os.WriteFile(file, []byte("made"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, _, found := a.findFar("srv", file, ""); found {
		t.Fatal("found at once, it was not remembered as missing")
	}
	// As though the time had passed.
	a.far.mu.Lock()
	miss := a.far.known["srv\x00"+file]
	miss.asked = miss.asked.Add(-farMissKept)
	a.far.known["srv\x00"+file] = miss
	a.far.mu.Unlock()
	waitFor(t, a, "the path found", func() bool { _, _, found := a.findFar("srv", file, ""); return found })
}
