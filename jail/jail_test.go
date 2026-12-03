package jail

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/pkg/sftp"
)

// pipe is one end of a channel, as two pipes.
type pipe struct {
	io.Reader
	io.WriteCloser
}

// place is folders for a jail: look and change to share, and outside, a
// folder beside them with a secret in it, which no path may reach.
type place struct {
	look, change, outside string
}

func newPlace(t *testing.T) place {
	t.Helper()
	top := t.TempDir()
	p := place{
		look:    filepath.Join(top, "look"),
		change:  filepath.Join(top, "change"),
		outside: filepath.Join(top, "outside"),
	}
	for _, d := range []string{p.look, p.change, p.outside, filepath.Join(p.change, "sub")} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for path, text := range map[string]string{
		filepath.Join(p.look, "a.txt"):       "look",
		filepath.Join(p.change, "b.txt"):     "change",
		filepath.Join(p.outside, "s.txt"):    "secret",
		filepath.Join(p.change, "sub/c.txt"): "deeper",
	} {
		if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return p
}

// folders are the place's two, as a share has them.
func (p place) folders() []Folder {
	return []Folder{{Name: "look", Path: p.look, May: Look}, {Name: "change", Path: p.change, May: Change}}
}

// serveOn serves j to p, and is a client of it.
func serveOn(t *testing.T, j *Jail, p *Party) *sftp.Client {
	t.Helper()
	toServer, fromClient := io.Pipe()
	toClient, fromServer := io.Pipe()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		j.Serve(ctx, pipe{toServer, fromServer}, p)
		_ = fromServer.Close()
	}()
	c, err := sftp.NewClientPipe(toClient, fromClient)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = c.Close()
		cancel()
		<-done
	})
	return c
}

// jailed is a jail of the place's folders, and a client of it.
func jailed(t *testing.T, p place) (*Jail, *sftp.Client) {
	t.Helper()
	j := New(Config{})
	if err := j.Set(p.folders()); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(j.End)
	return j, serveOn(t, j, NewParty(nil))
}

func readAll(c *sftp.Client, p string) (string, error) {
	f, err := c.Open(p)
	if err != nil {
		return "", err
	}
	defer func() { _ = f.Close() }()
	b, err := io.ReadAll(f)
	return string(b), err
}

func write(c *sftp.Client, p, text string) error {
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

// The top lists the folders by their names, and nothing of the host's.
func TestTheTopListsTheFolders(t *testing.T) {
	p := newPlace(t)
	_, c := jailed(t, p)
	ls, err := c.ReadDir("/")
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, l := range ls {
		if !l.IsDir() {
			t.Errorf("%s at the top is not a folder", l.Name())
		}
		names = append(names, l.Name())
	}
	if !slices.Equal(names, []string{"look", "change"}) {
		t.Fatalf("the top lists %v, want look, change", names)
	}
	if info, err := c.Stat("/look"); err != nil || !info.IsDir() || info.Name() != "look" {
		t.Errorf("/look is %v, %v", info, err)
	}
	if info, err := c.Stat("/"); err != nil || !info.IsDir() {
		t.Errorf("/ is %v, %v", info, err)
	}
	if text, err := readAll(c, "/look/a.txt"); err != nil || text != "look" {
		t.Errorf("/look/a.txt read %q, %v", text, err)
	}
	if text, err := readAll(c, "/change/sub/c.txt"); err != nil || text != "deeper" {
		t.Errorf("/change/sub/c.txt read %q, %v", text, err)
	}
	if wd, err := c.Getwd(); err != nil || wd != "/" {
		t.Errorf("the client starts in %q, %v", wd, err)
	}
}

// Look reads and lists, and refuses every write.
func TestLookRefusesEveryWrite(t *testing.T) {
	p := newPlace(t)
	_, c := jailed(t, p)
	refused := func(what string, err error) {
		t.Helper()
		if err == nil {
			t.Errorf("%s in a folder to look at: not refused", what)
		}
	}
	refused("create", write(c, "/look/new.txt", "x"))
	refused("overwrite", write(c, "/look/a.txt", "x"))
	f, err := c.OpenFile("/look/a.txt", os.O_RDWR)
	if err == nil {
		_ = f.Close()
	}
	refused("open to read and write", err)
	f, err = c.OpenFile("/look/a.txt", os.O_WRONLY|os.O_APPEND)
	if err == nil {
		_ = f.Close()
	}
	refused("append", err)
	refused("mkdir", c.Mkdir("/look/d"))
	refused("remove", c.Remove("/look/a.txt"))
	refused("rename", c.Rename("/look/a.txt", "/look/b.txt"))
	refused("posix rename", c.PosixRename("/look/a.txt", "/look/b.txt"))
	refused("chmod", c.Chmod("/look/a.txt", 0o777))
	refused("chtimes", c.Chtimes("/look/a.txt", c0, c0))
	refused("truncate", c.Truncate("/look/a.txt", 0))
	refused("symlink", c.Symlink("a.txt", "/look/l"))
	refused("hard link", c.Link("/look/a.txt", "/look/l"))
	if b, err := os.ReadFile(filepath.Join(p.look, "a.txt")); err != nil || string(b) != "look" {
		t.Fatalf("a.txt is %q, %v after all that", b, err)
	}
	if ls, _ := os.ReadDir(p.look); len(ls) != 1 {
		t.Fatalf("the folder to look at has %d names", len(ls))
	}
}

// c0 is a time to set.
var c0 = time.Unix(1_700_000_000, 0)

// Change writes inside its folder, and nothing more.
func TestChangeWritesInsideItsFolder(t *testing.T) {
	p := newPlace(t)
	_, c := jailed(t, p)
	if err := write(c, "/change/new.txt", "made"); err != nil {
		t.Fatalf("create: %v", err)
	}
	if err := c.Mkdir("/change/d"); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	if err := c.Rename("/change/new.txt", "/change/d/moved.txt"); err != nil {
		t.Fatalf("rename: %v", err)
	}
	if b, err := os.ReadFile(filepath.Join(p.change, "d", "moved.txt")); err != nil || string(b) != "made" {
		t.Fatalf("moved.txt is %q, %v", b, err)
	}
	if err := c.Chtimes("/change/d/moved.txt", c0, c0); err != nil {
		t.Fatalf("chtimes: %v", err)
	}
	if err := c.Remove("/change/d/moved.txt"); err != nil {
		t.Fatalf("remove: %v", err)
	}
	if err := c.RemoveDirectory("/change/d"); err != nil {
		t.Fatalf("rmdir: %v", err)
	}
	// What changes a file's kind or reach is refused even here.
	for what, err := range map[string]error{
		"chmod":     c.Chmod("/change/b.txt", 0o777),
		"chown":     c.Chown("/change/b.txt", 0, 0),
		"truncate":  c.Truncate("/change/b.txt", 0),
		"symlink":   c.Symlink(p.outside, "/change/out"),
		"relative":  c.Symlink("../outside", "/change/out"),
		"hard link": c.Link("/change/b.txt", "/change/hard"),
	} {
		if err == nil {
			t.Errorf("%s: not refused", what)
		}
	}
	if _, err := os.Lstat(filepath.Join(p.change, "out")); err == nil {
		t.Error("the client made a link")
	}
	if _, err := os.Lstat(filepath.Join(p.change, "hard")); err == nil {
		t.Error("the client made a hard link")
	}
}

// The top is nobody's to change, nor is a folder itself.
func TestTheTopAndTheFoldersStay(t *testing.T) {
	p := newPlace(t)
	_, c := jailed(t, p)
	for what, err := range map[string]error{
		"create at the top":     write(c, "/x.txt", "x"),
		"mkdir at the top":      c.Mkdir("/new"),
		"remove a folder":       c.RemoveDirectory("/change"),
		"remove the top":        c.RemoveDirectory("/"),
		"rename a folder":       c.Rename("/change", "/changed"),
		"rename a folder in":    c.Rename("/change", "/change/sub/x"),
		"rename to a folder":    c.PosixRename("/change/b.txt", "/change"),
		"rename to the top":     c.Rename("/change/b.txt", "/b.txt"),
		"chtimes the top":       c.Chtimes("/", c0, c0),
		"chtimes a folder":      c.Chtimes("/change", c0, c0),
		"write the folder":      write(c, "/change", "x"),
		"read the top":          func() error { _, err := readAll(c, "/"); return err }(),
		"a folder nobody named": func() error { _, err := c.ReadDir("/nobody"); return err }(),
	} {
		if err == nil {
			t.Errorf("%s: not refused", what)
		}
	}
	for _, d := range []string{p.look, p.change} {
		if _, err := os.Stat(d); err != nil {
			t.Fatalf("%s: %v", d, err)
		}
	}
	if _, err := os.Stat(filepath.Join(p.change, "b.txt")); err != nil {
		t.Fatalf("b.txt: %v", err)
	}
}

// A rename stays in its folder: not into another, nor out of the jail,
// however the names are said.
func TestARenameDoesNotCrossTheEdge(t *testing.T) {
	p := newPlace(t)
	_, c := jailed(t, p)
	for _, to := range []string{
		"/look/b.txt",
		"/change/../look/b.txt",
		"/change/sub/../../look/b.txt",
		"/../outside/b.txt",
		"/change/../../outside/b.txt",
		p.outside + "/b.txt",
		"/b.txt",
	} {
		if err := c.Rename("/change/b.txt", to); err == nil {
			t.Errorf("renamed to %s", to)
		}
		if err := c.PosixRename("/change/b.txt", to); err == nil {
			t.Errorf("posix renamed to %s", to)
		}
	}
	if err := c.Rename("/look/a.txt", "/change/a.txt"); err == nil {
		t.Error("renamed out of the folder to look at")
	}
	if _, err := os.Stat(filepath.Join(p.change, "b.txt")); err != nil {
		t.Fatalf("b.txt left: %v", err)
	}
	if ls, _ := os.ReadDir(p.outside); len(ls) != 1 {
		t.Fatalf("outside has %d names", len(ls))
	}
}

// No path leads out: not up, not an absolute path of the host's, nor a
// name of another case at the top.
func TestNoPathLeadsOut(t *testing.T) {
	p := newPlace(t)
	_, c := jailed(t, p)
	rel, err := filepath.Rel(p.change, filepath.Join(p.outside, "s.txt"))
	if err != nil {
		t.Fatal(err)
	}
	for _, at := range []string{
		"/../outside/s.txt",
		"/change/../outside/s.txt",
		"/change/../../outside/s.txt",
		"/change/sub/../../../outside/s.txt",
		"/change/" + filepath.ToSlash(rel),
		filepath.ToSlash(filepath.Join(p.outside, "s.txt")),
		"//" + filepath.ToSlash(filepath.Join(p.outside, "s.txt")),
		"/change/" + filepath.ToSlash(filepath.Join(p.outside, "s.txt")),
		`/change/..\outside\s.txt`,
		`/change/..\..\outside\s.txt`,
		"/outside/s.txt",
		"/LOOK/a.txt",
		"/Look/a.txt",
	} {
		if text, err := readAll(c, at); err == nil {
			t.Errorf("%s read %q", at, text)
		}
		// Off Windows a backslash is a letter, and such a name is a file
		// in the folder, which may be made.
		if strings.Contains(at, `\`) && runtime.GOOS != "windows" {
			continue
		}
		if err := write(c, at, "x"); err == nil {
			t.Errorf("%s written", at)
		}
	}
	if b, _ := os.ReadFile(filepath.Join(p.outside, "s.txt")); string(b) != "secret" {
		t.Fatalf("the secret is %q", b)
	}
	if ls, _ := os.ReadDir(p.outside); len(ls) != 1 {
		t.Fatalf("outside has %d names", len(ls))
	}
}

// symlinkOr makes a link, or skips where links cannot be made.
func symlinkOr(t *testing.T, to, at string) {
	t.Helper()
	if err := os.Symlink(to, at); err != nil {
		if runtime.GOOS == "windows" {
			t.Skipf("no links here: %v", err)
		}
		t.Fatal(err)
	}
}

// A link in the folder that leads out is not followed, absolute or
// relative, to a file or to a folder, to read, write, list or read out.
func TestALinkOutIsNotFollowed(t *testing.T) {
	p := newPlace(t)
	symlinkOr(t, filepath.Join(p.outside, "s.txt"), filepath.Join(p.change, "abs"))
	symlinkOr(t, filepath.Join("..", "outside", "s.txt"), filepath.Join(p.change, "rel"))
	symlinkOr(t, p.outside, filepath.Join(p.change, "absdir"))
	symlinkOr(t, filepath.Join("..", "..", "outside"), filepath.Join(p.change, "sub", "reldir"))
	symlinkOr(t, "b.txt", filepath.Join(p.change, "inside"))
	_, c := jailed(t, p)
	for _, at := range []string{"/change/abs", "/change/rel", "/change/absdir/s.txt", "/change/sub/reldir/s.txt"} {
		if text, err := readAll(c, at); err == nil {
			t.Errorf("%s read %q", at, text)
		}
		f, err := c.OpenFile(at, os.O_WRONLY|os.O_TRUNC)
		if err == nil {
			_ = f.Close()
			t.Errorf("%s opened to write", at)
		}
		if _, err := c.Stat(at); err == nil {
			t.Errorf("%s stat through the link", at)
		}
	}
	for _, at := range []string{"/change/absdir", "/change/sub/reldir"} {
		if _, err := c.ReadDir(at); err == nil {
			t.Errorf("%s listed", at)
		}
		if err := write(c, at+"/new.txt", "x"); err == nil {
			t.Errorf("%s/new.txt written", at)
		}
		if err := c.Mkdir(at + "/new"); err == nil {
			t.Errorf("%s/new made", at)
		}
	}
	for _, at := range []string{"/change/abs", "/change/rel", "/change/absdir", "/change/sub/reldir"} {
		if to, err := c.ReadLink(at); err == nil {
			t.Errorf("%s read out as %q", at, to)
		}
	}
	// One that stays inside works, and reads out.
	if text, err := readAll(c, "/change/inside"); err != nil || text != "change" {
		t.Errorf("a link inside read %q, %v", text, err)
	}
	if to, err := c.ReadLink("/change/inside"); err != nil || to != "b.txt" {
		t.Errorf("a link inside reads out as %q, %v", to, err)
	}
	// Removing a link removes the link, and not what it leads to.
	if err := c.Remove("/change/abs"); err != nil {
		t.Fatalf("remove the link: %v", err)
	}
	if b, _ := os.ReadFile(filepath.Join(p.outside, "s.txt")); string(b) != "secret" {
		t.Fatalf("the secret is %q", b)
	}
	// Renaming a link to a folder out, and then going through it, still
	// goes nowhere.
	if err := c.Rename("/change/absdir", "/change/sub/moved"); err != nil {
		t.Fatalf("rename the link: %v", err)
	}
	if _, err := readAll(c, "/change/sub/moved/s.txt"); err == nil {
		t.Error("read through a link moved")
	}
	if ls, _ := os.ReadDir(p.outside); len(ls) != 1 {
		t.Fatalf("outside has %d names", len(ls))
	}
}

// A folder swapped for a link out while the client is in it leads
// nowhere: the jail looks every name up again.
func TestAFolderSwappedForALinkLeadsNowhere(t *testing.T) {
	p := newPlace(t)
	_, c := jailed(t, p)
	if text, err := readAll(c, "/change/sub/c.txt"); err != nil || text != "deeper" {
		t.Fatalf("before: %q, %v", text, err)
	}
	if err := os.RemoveAll(filepath.Join(p.change, "sub")); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(p.outside, "c.txt"), []byte("secret"), 0o644); err != nil {
		t.Fatal(err)
	}
	symlinkOr(t, p.outside, filepath.Join(p.change, "sub"))
	if text, err := readAll(c, "/change/sub/c.txt"); err == nil {
		t.Errorf("after the swap, read %q", text)
	}
	if err := write(c, "/change/sub/c.txt", "x"); err == nil {
		t.Error("after the swap, written")
	}
	if b, _ := os.ReadFile(filepath.Join(p.outside, "c.txt")); string(b) != "secret" {
		t.Fatalf("outside c.txt is %q", b)
	}
}

// What may be done is asked again as it is done: a folder made Look
// refuses writes to a file open for them, and one shared no more closes
// what was open in it.
func TestLessShareClosesWhatWasOpenForMore(t *testing.T) {
	p := newPlace(t)
	j, c := jailed(t, p)
	w, err := c.OpenFile("/change/b.txt", os.O_WRONLY)
	if err != nil {
		t.Fatal(err)
	}
	r, err := c.Open("/look/a.txt")
	if err != nil {
		t.Fatal(err)
	}
	if err := j.Set([]Folder{{Name: "look", Path: p.look, May: Look}, {Name: "change", Path: p.change, May: Look}}); err != nil {
		t.Fatal(err)
	}
	if _, err := w.Write([]byte("x")); err == nil {
		t.Error("wrote to a file opened when the folder could change")
	}
	_ = w.Close()
	if err := write(c, "/change/new.txt", "x"); err == nil {
		t.Error("created in a folder now to look at")
	}
	// Still to look at: the file open to read reads.
	if b, err := io.ReadAll(r); err != nil || string(b) != "look" {
		t.Errorf("a file opened to read read %q, %v", b, err)
	}
	if err := j.Set([]Folder{{Name: "change", Path: p.change, May: Look}}); err != nil {
		t.Fatal(err)
	}
	if _, err := r.ReadAt(make([]byte, 1), 0); err == nil {
		t.Error("read in a folder shared no more")
	}
	_ = r.Close()
	if _, err := c.Stat("/look"); err == nil {
		t.Error("a folder shared no more is there")
	}
	// Nothing shared is nothing.
	if err := j.Set(nil); err != nil {
		t.Fatal(err)
	}
	if _, err := c.ReadDir("/"); err == nil {
		t.Error("with nothing shared, the top lists")
	}
	if _, err := readAll(c, "/change/b.txt"); err == nil {
		t.Error("with nothing shared, a file reads")
	}
	if j.Holding() != 0 {
		t.Errorf("%d are still open", j.Holding())
	}
}

// A party that may not use the jail now is refused everything, and
// names that cannot be told apart share nothing.
func TestAPartyNotLiveIsRefused(t *testing.T) {
	p := newPlace(t)
	j := New(Config{})
	if err := j.Set(p.folders()); err != nil {
		t.Fatal(err)
	}
	defer j.End()
	var live atomic.Bool
	live.Store(true)
	c := serveOn(t, j, NewParty(live.Load))
	r, err := c.Open("/look/a.txt")
	if err != nil {
		t.Fatal(err)
	}
	live.Store(false)
	if _, err := r.ReadAt(make([]byte, 1), 0); err == nil {
		t.Error("read once not live")
	}
	if _, err := c.ReadDir("/"); err == nil {
		t.Error("listed once not live")
	}
	if err := j.Set([]Folder{{Path: p.look, May: Look}, {Path: p.change, May: Change}}); !errors.Is(err, ErrBadNames) {
		t.Fatalf("names nobody gave: %v", err)
	}
	if j.Shares() {
		t.Fatal("folders with no names to tell them apart were shared")
	}
}

// One folder with no name is the top itself, as a guest has it.
func TestOneFolderIsTheTop(t *testing.T) {
	p := newPlace(t)
	j := New(Config{})
	if err := j.Set([]Folder{{Path: p.change, May: Change}}); err != nil {
		t.Fatal(err)
	}
	defer j.End()
	c := serveOn(t, j, NewParty(nil))
	if text, err := readAll(c, "/b.txt"); err != nil || text != "change" {
		t.Fatalf("/b.txt read %q, %v", text, err)
	}
	for _, at := range []string{"/../outside/s.txt", "/../../outside/s.txt", "../outside/s.txt"} {
		if _, err := readAll(c, at); err == nil {
			t.Errorf("%s read", at)
		}
	}
	if err := c.RemoveDirectory("/"); err == nil {
		t.Error("the top removed")
	}
	if err := c.Rename("/sub", "/../sub"); err == nil {
		if _, serr := os.Stat(filepath.Join(filepath.Dir(p.change), "sub")); serr == nil {
			t.Error("a folder was renamed out")
		}
	}
}

// What a client does is told, by the path it said.
func TestWhatIsDoneIsTold(t *testing.T) {
	p := newPlace(t)
	var mu = make(chan Event, 16)
	j := New(Config{OnEvent: func(e Event) { mu <- e }})
	if err := j.Set(p.folders()); err != nil {
		t.Fatal(err)
	}
	c := serveOn(t, j, NewParty(nil))
	if err := write(c, "/change/up.txt", "up"); err != nil {
		t.Fatal(err)
	}
	var got []string
	for len(got) < 2 {
		e := <-mu
		got = append(got, e.Path)
		if e.Op == Uploaded && e.Wrote != 2 {
			t.Errorf("uploaded %d bytes", e.Wrote)
		}
	}
	if !slices.Equal(got, []string{"/change/up.txt", "/change/up.txt"}) {
		t.Errorf("told %v", got)
	}
	j.End()
	if j.Shares() {
		t.Fatal("ended, it still shares")
	}
	if err := j.Set(p.folders()); err != nil || j.Shares() {
		t.Fatalf("ended, set again: %v, shares %v", err, j.Shares())
	}
	if !strings.HasPrefix(got[0], "/change/") {
		t.Fatal("the path is not the client's")
	}
}

// A hard link put in a folder by somebody else may name a file outside
// it: such a file is not opened to write, nor cut to nothing, though it
// may still be read.
func TestAFileWithTwoNamesIsNotWritten(t *testing.T) {
	p := newPlace(t)
	if err := os.Link(filepath.Join(p.outside, "s.txt"), filepath.Join(p.change, "hard")); err != nil {
		t.Skip(err)
	}
	_, c := jailed(t, p)
	for _, flag := range []int{os.O_WRONLY, os.O_RDWR, os.O_WRONLY | os.O_TRUNC} {
		if f, err := c.OpenFile("/change/hard", flag); err == nil {
			_, _ = f.WriteAt([]byte("PWNED!"), 0)
			_ = f.Close()
			t.Errorf("opened to write with flags %#x", flag)
		}
	}
	if b, _ := os.ReadFile(filepath.Join(p.outside, "s.txt")); string(b) != "secret" {
		t.Errorf("the file outside is now %q", b)
	}
	if b, err := readAll(c, "/change/hard"); err != nil || b != "secret" {
		t.Errorf("read %q, %v", b, err)
	}
	// A file with one name is still written, and cut to nothing first.
	f, err := c.OpenFile("/change/b.txt", os.O_WRONLY|os.O_TRUNC)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.WriteAt([]byte("new"), 0); err != nil {
		t.Fatal(err)
	}
	_ = f.Close()
	if b, _ := os.ReadFile(filepath.Join(p.change, "b.txt")); string(b) != "new" {
		t.Errorf("b.txt is %q", b)
	}
}

// Once a channel's files have been cut, nothing more is noted open for
// it: a request still running as the channel ends opens nothing that
// would outlive it.
func TestNothingIsOpenedForAChannelGone(t *testing.T) {
	p := newPlace(t)
	j := New(Config{})
	if err := j.Set(p.folders()); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(j.End)
	s := &server{j: j, p: NewParty(nil)}
	f := j.folders[1]
	s.gone = true
	if s.open(&handle{s: s, dir: f, need: Look}) {
		t.Error("a file was noted open for a channel gone")
	}
	if len(j.open) != 0 {
		t.Errorf("%d open", len(j.open))
	}
}

// A folder shared no more while a list of it is read closes as the read
// finishes, not under it: reading a folder closed in the middle crashes.
func TestAListInProgressOutlivesItsFolder(t *testing.T) {
	p := newPlace(t)
	for i := range 2000 {
		if err := os.WriteFile(filepath.Join(p.change, "sub", strings.Repeat("n", 40)+string(rune('a'+i%26))+strconv.Itoa(i)), nil, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	j, c := jailed(t, p)
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		done := make(chan struct{})
		go func() {
			defer close(done)
			_, _ = c.ReadDir("/change/sub")
		}()
		_ = j.Set([]Folder{{Name: "look", Path: p.look, May: Look}})
		<-done
		if err := j.Set(p.folders()); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := c.ReadDir("/change/sub"); err != nil {
		t.Fatalf("the folder shared again cannot be listed: %v", err)
	}
}
