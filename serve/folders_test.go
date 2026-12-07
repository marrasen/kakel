package serve

import (
	"io"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/marrasen/kakel/jail"
	"github.com/pkg/sftp"
)

// shared is two folders to share, look and change, and outside, beside
// them, which no client of theirs reaches.
type shared struct{ look, change, outside string }

func newShared(t *testing.T) shared {
	t.Helper()
	top := t.TempDir()
	s := shared{filepath.Join(top, "look"), filepath.Join(top, "change"), filepath.Join(top, "outside")}
	for _, d := range []string{s.look, s.change, s.outside} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(d, "a.txt"), []byte(filepath.Base(d)), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return s
}

func (s shared) folders() []Folder {
	return []Folder{{Name: "Look", Path: s.look, May: jail.Look}, {Name: "Change", Path: s.change, May: jail.Change}}
}

// filesOf is an SFTP client on a file session of w on the machine served.
func filesOf(t *testing.T, w *Window) (*sftp.Client, error) {
	t.Helper()
	fs, err := w.Files()
	if err != nil {
		return nil, err
	}
	c, err := sftp.NewClientPipe(fs, fs)
	if err != nil {
		_ = fs.Close()
		return nil, err
	}
	t.Cleanup(func() { _ = c.Close() })
	return c, nil
}

func readFile(c *sftp.Client, p string) (string, error) {
	f, err := c.Open(p)
	if err != nil {
		return "", err
	}
	defer func() { _ = f.Close() }()
	b, err := io.ReadAll(f)
	return string(b), err
}

func writeFile(c *sftp.Client, p, text string) error {
	f, err := c.OpenFile(p, os.O_WRONLY|os.O_CREATE|os.O_TRUNC)
	if err != nil {
		return err
	}
	if _, err := f.Write([]byte(text)); err != nil {
		_ = f.Close()
		return err
	}
	return f.Close()
}

// A scoped client's files are the folders of its scope, by their names
// at the top, and nothing else of this machine: the window's own Files
// is never asked.
func TestAScopedClientReachesItsFoldersAlone(t *testing.T) {
	s := newShared(t)
	sc := serveScoped(t, &Scope{Panes: []string{"p1"}, Folders: s.folders()})
	c, err := filesOf(t, sc.w)
	if err != nil {
		t.Fatalf("files: %v", err)
	}
	ls, err := c.ReadDir("/")
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, l := range ls {
		names = append(names, l.Name())
	}
	if !slices.Equal(names, []string{"Look", "Change"}) {
		t.Fatalf("the top lists %v", names)
	}
	if text, err := readFile(c, "/Look/a.txt"); err != nil || text != "look" {
		t.Errorf("/Look/a.txt read %q, %v", text, err)
	}
	// Look: nothing written.
	if err := writeFile(c, "/Look/new.txt", "x"); err == nil {
		t.Error("wrote in a folder to look at")
	}
	if err := c.Remove("/Look/a.txt"); err == nil {
		t.Error("removed in a folder to look at")
	}
	// Change: written, inside.
	if err := writeFile(c, "/Change/new.txt", "made"); err != nil {
		t.Errorf("write in a folder to change: %v", err)
	}
	if b, err := os.ReadFile(filepath.Join(s.change, "new.txt")); err != nil || string(b) != "made" {
		t.Errorf("new.txt is %q, %v", b, err)
	}
	// And no further.
	for _, at := range []string{
		"/../outside/a.txt",
		"/Change/../../outside/a.txt",
		filepath.ToSlash(filepath.Join(s.outside, "a.txt")),
	} {
		if text, err := readFile(c, at); err == nil {
			t.Errorf("%s read %q", at, text)
		}
		if err := writeFile(c, at, "x"); err == nil {
			t.Errorf("%s written", at)
		}
	}
	if err := c.Rename("/Change/new.txt", "/Look/new.txt"); err == nil {
		t.Error("renamed from one folder to the other")
	}
	if err := c.Symlink(s.outside, "/Change/out"); err == nil {
		t.Error("made a link")
	}
	if b, _ := os.ReadFile(filepath.Join(s.outside, "a.txt")); string(b) != "outside" {
		t.Fatalf("outside a.txt is %q", b)
	}
	// Another machine's files, by name, are still refused.
	if _, err := sc.w.FilesOn("m1"); err == nil {
		t.Error("a scoped client reached the files of a machine the window reaches")
	}
	time.Sleep(100 * time.Millisecond)
	if got := sc.askedFor(); len(got) != 0 {
		t.Fatalf("the window was asked for %v by a scoped client", got)
	}
}

// A scoped client with no folders reaches no files at all.
func TestAScopedClientWithNoFoldersHasNoFiles(t *testing.T) {
	sc := serveScoped(t, &Scope{Panes: []string{"p1"}, Type: true})
	if c, err := filesOf(t, sc.w); err == nil {
		if _, lerr := c.ReadDir("/"); lerr == nil {
			t.Fatal("a scoped client with no folders listed files")
		}
	}
	// Nor by naming a machine, nor by asking with no payload, which is
	// what a client of an older build sends.
	if _, err := sc.w.FilesOn("m1"); err == nil {
		t.Error("files on a machine let through")
	}
	if _, _, err := sc.w.client.OpenChannel(chanFiles, nil); err == nil {
		t.Error("a file session with no payload let through")
	}
	time.Sleep(100 * time.Millisecond)
	if got := sc.askedFor(); len(got) != 0 {
		t.Fatalf("the window was asked for %v", got)
	}
}

// A scope that loses a folder, or the right to change it, closes what
// was open for more at once, and a scope with none left refuses a new
// file session.
func TestAScopeThatLosesAFolderClosesItsFiles(t *testing.T) {
	s := newShared(t)
	sc := serveScoped(t, &Scope{Panes: []string{"p1"}, Folders: s.folders()})
	c, err := filesOf(t, sc.w)
	if err != nil {
		t.Fatal(err)
	}
	w, err := c.OpenFile("/Change/a.txt", os.O_WRONLY)
	if err != nil {
		t.Fatal(err)
	}
	r, err := c.Open("/Look/a.txt")
	if err != nil {
		t.Fatal(err)
	}
	if !sc.srv.SetScope(sc.client, &Scope{Panes: []string{"p1"}, Folders: []Folder{{Name: "Change", Path: s.change, May: jail.Look}}}) {
		t.Fatal("the scope was not changed")
	}
	if _, err := w.Write([]byte("x")); err == nil {
		t.Error("wrote after the folder was made Look")
	}
	if _, err := r.ReadAt(make([]byte, 1), 0); err == nil {
		t.Error("read in a folder that left the scope")
	}
	if text, err := readFile(c, "/Change/a.txt"); err != nil || text != "change" {
		t.Errorf("/Change/a.txt read %q, %v", text, err)
	}
	sc.srv.SetScope(sc.client, &Scope{Panes: []string{"p1"}})
	if _, err := c.ReadDir("/"); err == nil {
		t.Error("listed with no folders in the scope")
	}
	if c2, err := filesOf(t, sc.w); err == nil {
		if _, lerr := c2.ReadDir("/"); lerr == nil {
			t.Error("a new file session listed with no folders in the scope")
		}
	}
	if got := sc.client.Scope(); len(got.Folders) != 0 {
		t.Fatalf("scope folders %v", got.Folders)
	}
}

// What a scoped client does in its folders is told; what it left open
// as it went is closed, and told so.
func TestWhatAScopedClientDoesIsTold(t *testing.T) {
	s := newShared(t)
	told := make(chan FileEvent, 16)
	scope := &Scope{Panes: []string{"p1"}, Folders: s.folders()}
	srv, w := takenOverServing(t, Config{
		Opens:    func() Snapshot { return Snapshot{Run: "r1", Open: []Open{}} },
		ScopeFor: func(*Client) *Scope { return scope },
		OnFiles:  func(_ *Client, e FileEvent) { told <- e },
	})
	_ = srv
	c, err := filesOf(t, w)
	if err != nil {
		t.Fatal(err)
	}
	if err := writeFile(c, "/Change/up.txt", "up"); err != nil {
		t.Fatal(err)
	}
	want := []jail.Op{jail.Writing, jail.Uploaded}
	for _, op := range want {
		select {
		case e := <-told:
			if e.Op != op || e.Path != "/Change/up.txt" {
				t.Errorf("told %+v, want %v of /Change/up.txt", e, op)
			}
		case <-time.After(5 * time.Second):
			t.Fatalf("never told %v", op)
		}
	}
	f, err := c.Open("/Look/a.txt")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.Read(make([]byte, 2)); err != nil {
		t.Fatal(err)
	}
	_ = w.Close()
	select {
	case e := <-told:
		if e.Op != jail.Downloaded || !e.LeftOpen {
			t.Errorf("told %+v, want a download left open", e)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("what was left open was never told")
	}
}

// A client that reaches everything has the window's own Files, as remote
// access always has.
func TestAnUnscopedClientHasTheWindowsFiles(t *testing.T) {
	sc := serveScoped(t, nil)
	fs, err := sc.w.Files()
	if err != nil {
		t.Fatal(err)
	}
	_, _ = io.Copy(io.Discard, fs)
	_ = fs.Close()
	deadline := time.Now().Add(5 * time.Second)
	for sc.askedFor()["Files"] != 1 {
		if time.Now().After(deadline) {
			t.Fatalf("the window's Files was asked %d times, want once", sc.askedFor()["Files"])
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// A scoped client is told the folders it reaches, by their names at the
// top and what it may do there, and never where they are; told again as
// its scope changes. One with none, or none it may use, is told none.
func TestAScopedClientIsToldItsFolders(t *testing.T) {
	s := newShared(t)
	none := Folder{Name: "None", Path: s.outside, May: jail.None}
	sc := serveScoped(t, &Scope{Panes: []string{"p1"}, Folders: append(s.folders(), none)})
	want := []SharedFolder{{Name: "Look", May: jail.Look}, {Name: "Change", May: jail.Change}}
	waitFor(t, "the folders told", func() bool { return slices.Equal(sc.w.Shared(), want) })
	if sc.w.Whole() {
		t.Error("a scoped client is told it reaches everything")
	}
	if !sc.srv.SetScope(sc.client, &Scope{Panes: []string{"p1"}, Folders: []Folder{{Name: "Change", Path: s.change, May: jail.Look}}}) {
		t.Fatal("the scope was not changed")
	}
	want = []SharedFolder{{Name: "Change", May: jail.Look}}
	waitFor(t, "the change told", func() bool { return slices.Equal(sc.w.Shared(), want) })
	sc.srv.SetScope(sc.client, &Scope{Panes: []string{"p1"}})
	waitFor(t, "no folders told", func() bool { return len(sc.w.Shared()) == 0 })
}
