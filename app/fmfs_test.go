package app

import (
	"archive/zip"
	"context"
	"errors"
	"io"
	"io/fs"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/marrasen/gunim"
	"github.com/marrasen/kakel/internal/testhome"
	"github.com/marrasen/kakel/internal/winattrs"
	"github.com/marrasen/kakel/jobs"
	"github.com/marrasen/kakel/machines"
	"github.com/marrasen/kakel/remote"
	"github.com/marrasen/kakel/vfs"
	"github.com/pkg/sftp"

	"github.com/marrasen/gunim/driver"
	"github.com/marrasen/gunim/filemanager"
	"github.com/marrasen/gunim/geom"
	"github.com/marrasen/gunim/gunimtest"
)

// sftpHere is this machine's files over SFTP, as a server's are read.
func sftpHere(t *testing.T) vfs.FS {
	t.Helper()
	here, there := net.Pipe()
	server, err := sftp.NewServer(there)
	if err != nil {
		t.Fatal(err)
	}
	go func() { _ = server.Serve() }()
	t.Cleanup(func() { _ = server.Close() })
	client, err := sftp.NewClientPipe(here, here)
	if err != nil {
		t.Fatal(err)
	}
	f := vfs.NewSFTP("web", nil, client, client.Close)
	t.Cleanup(func() { _ = f.Close() })
	return f
}

// A server's files read in the file manager as its own do: a file new
// where one is refused, a link followed by Stat and not by Lstat, and
// once the connection ends, every call says so.
func TestAServersFilesInTheFileManager(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the SFTP server's paths are this machine's, which on Windows are not slash paths")
	}
	dir := testhome.Dir(t)
	f := sftpHere(t)
	m := newFMFS(serverFS+"s1", f)
	var _ filemanager.Linker = m
	var _ filemanager.Stamper = m
	var _ filemanager.SpaceReporter = m
	var _ filemanager.VolumeNamer = m

	w, err := m.Create(dir + "/a.txt")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := io.WriteString(w, "hello"); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	if info, err := os.Stat(filepath.Join(dir, "a.txt")); err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("the new file is %v, %v", info, err)
	}
	if _, err := m.Create(dir + "/a.txt"); !errors.Is(err, fs.ErrExist) {
		t.Fatalf("a second create made %v", err)
	}
	if err := m.Mkdir(dir+"/sub", 0o755); err != nil {
		t.Fatal(err)
	}
	if err := m.Mkdir(dir+"/sub", 0o755); !errors.Is(err, fs.ErrExist) {
		t.Fatalf("a second mkdir made %v", err)
	}
	if err := m.Symlink("a.txt", dir+"/link"); err != nil {
		t.Fatal(err)
	}
	if info, err := m.Stat(dir + "/link"); err != nil || info.Mode().Type() != 0 || info.Size() != 5 {
		t.Fatalf("Stat of the link is %v, %v", info, err)
	}
	if info, err := m.Lstat(dir + "/link"); err != nil || info.Mode().Type() != fs.ModeSymlink {
		t.Fatalf("Lstat of the link is %v, %v", info, err)
	}
	if to, err := m.Readlink(dir + "/link"); err != nil || to != "a.txt" {
		t.Fatalf("the link goes to %q, %v", to, err)
	}
	entries, err := m.ReadDir(context.Background(), dir)
	if err != nil || len(entries) != 3 {
		t.Fatalf("the folder reads %v, %v", entries, err)
	}
	r, err := m.Open(dir + "/a.txt")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := r.Seek(1, io.SeekStart); err != nil {
		t.Fatal(err)
	}
	if b, _ := io.ReadAll(r); string(b) != "ello" {
		t.Fatalf("read %q from the second byte", b)
	}
	_ = r.Close()
	if free, total, err := m.Space(dir); err != nil || total == 0 || free > total {
		t.Fatalf("the space is %d free of %d", free, total)
	}
	if home, err := m.Home(); err != nil || m.homeDir() != home {
		t.Fatalf("home is %q, kept %q, %v", home, m.homeDir(), err)
	}

	if err := m.Rename(dir+"/link", dir+"/a.txt"); err != nil {
		t.Fatal(err)
	}
	if info, err := m.Lstat(dir + "/a.txt"); err != nil || info.Mode().Type() != fs.ModeSymlink {
		t.Fatalf("renamed over, a.txt is %v, %v", info, err)
	}

	m.set(nil)
	if _, err := m.ReadDir(context.Background(), dir); err == nil || !strings.Contains(err.Error(), "connection to web ended. Press F5") {
		t.Fatalf("with the connection gone, a read made %v", err)
	}
	m.set(f)
	if _, err := m.ReadDir(context.Background(), dir); err != nil {
		t.Fatalf("with the files back, a read made %v", err)
	}
}

// A server without posix-rename still has a file replaced by a rename,
// and loses nothing when the rename can't be done; a new file is refused
// where one is.
func TestRenameReplacesWithoutPosixRename(t *testing.T) {
	here, there := net.Pipe()
	handlers := sftp.InMemHandler()
	handlers.FileCmd = noReplace{handlers.FileCmd, handlers.FileList, "/locked"}
	server := sftp.NewRequestServer(there, handlers)
	go func() { _ = server.Serve() }()
	t.Cleanup(func() { _ = server.Close() })
	client, err := sftp.NewClientPipe(here, here)
	if err != nil {
		t.Fatal(err)
	}
	m := newFMFS(serverFS+"s1", vfs.NewSFTP("mem", nil, client, client.Close))
	put := func(path, body string) {
		t.Helper()
		w, err := m.Create(path)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = io.WriteString(w, body)
		if err := w.Close(); err != nil {
			t.Fatal(err)
		}
	}
	put("/a", "new")
	put("/b", "old")
	if _, err := m.Create("/b"); !errors.Is(err, fs.ErrExist) {
		t.Fatalf("a second create made %v", err)
	}
	if err := m.Rename("/a", "/b"); err != nil {
		t.Fatal(err)
	}
	r, err := m.Open("/b")
	if err != nil {
		t.Fatal(err)
	}
	b, _ := io.ReadAll(r)
	_ = r.Close()
	entries, _ := m.ReadDir(context.Background(), "/")
	if string(b) != "new" || len(entries) != 1 {
		t.Fatalf("/b reads %q, and / holds %d", b, len(entries))
	}
	if err := m.Rename("/missing", "/b"); err == nil {
		t.Fatal("renaming nothing worked")
	}
	put("/locked", "locked")
	if err := m.Rename("/locked", "/b"); err == nil {
		t.Fatal("renaming a file the server won't move worked")
	}
	r, err = m.Open("/b")
	if err != nil {
		t.Fatal(err)
	}
	b, _ = io.ReadAll(r)
	_ = r.Close()
	entries, _ = m.ReadDir(context.Background(), "/")
	if string(b) != "new" || len(entries) != 2 {
		t.Fatalf("after a failed rename, /b reads %q, and / holds %d", b, len(entries))
	}
}

// noReplace is a server's renames as one without posix-rename does
// them: a name that is taken is refused. The file at locked won't move.
type noReplace struct {
	sftp.FileCmder
	list   sftp.FileLister
	locked string
}

func (n noReplace) Filecmd(r *sftp.Request) error {
	if r.Method == "Rename" || r.Method == "PosixRename" {
		if r.Filepath == n.locked {
			return errors.New("locked")
		}
		l, err := n.list.Filelist(&sftp.Request{Method: "Stat", Filepath: r.Target})
		if err == nil {
			if got, _ := l.ListAt(make([]os.FileInfo, 1), 0); got > 0 {
				return errors.New("taken")
			}
		}
	}
	return n.FileCmder.Filecmd(r)
}

// A Windows machine's drives are volumes of their own, so a drag between
// them copies.
func TestAWindowsServersDrivesAreVolumes(t *testing.T) {
	m := newFMFS(serverFS+"s1", nil)
	for path, want := range map[string]string{"/C:/Users": "/C:", "/c:": "/C:", "/d:/x": "/D:", "/home/me": "/", "/C:x": "/"} {
		if got, _ := m.Volume(path); got != want {
			t.Errorf("%s is on %q, not %q", path, got, want)
		}
	}
}

// New File Manager Window on a server opens a kakel window of its own, holding
// a file manager pane on the server's files, and the server's place
// shows where its home is. Once the connection ends, the place is
// elsewhere to the pane, so a click on it connects again.
func TestAServersFileManagerOpensInAWindowOfItsOwn(t *testing.T) {
	a, _ := agentApp(t)
	a.settings = mustSettings(t)
	files := newFakeFiles(t)
	a.files = files
	a.st.Saved = []remote.Host{{ID: "s1", Name: "web", Address: "web.example"}}
	a.st.Connected = []machines.ID{"s1"}
	a.machines.At("s1").Files = sftpHere(t)
	// Counted on the goroutine a window opens on.
	var windows atomic.Int32
	a.openWindow = func(_ *gunim.Window, _ geom.Point, s geom.Size, _ *driver.Placement) (gunim.Client, *gunim.Window, error) {
		windows.Add(1)
		w := gunimtest.New(t, s, nil)
		return w.Client(), w, nil
	}

	a.handle(OpenFileManager{Machine: "s1"})
	waitFor(t, a, "a window holding the files", func() bool { return windows.Load() == 1 && len(files.opened) == 1 })
	if p := a.st.Panes[len(a.st.Panes)-1]; p.Kind != KindFileManager || p.Machine != "s1" || a.ownerOf(p.ID) != a.cur || len(a.panesIn(a.cur)) != 1 {
		t.Fatalf("the files opened as %+v, in a window of %d panes", p, len(a.panesIn(a.cur)))
	}
	fm, ok := files.opened[0].FS.(*fmFS)
	if !ok || fm.ID() != serverFS+"s1" {
		t.Fatalf("the file manager opened on %#v", files.opened[0].FS)
	}
	home, err := a.fsFor("s1").Home()
	if err != nil {
		t.Fatal(err)
	}
	// The home is read by itself, and the places told.
	waitFor(t, a, "the server's home", func() bool { return fm.homeDir() != "" })
	a.notePlaces()
	place := func() filemanager.Place {
		places, _ := files.opened[0].PlacesOn("")
		for _, p := range places {
			if p.Group == "Machines" {
				return p
			}
		}
		t.Fatal("no server among the places")
		return filemanager.Place{}
	}
	if p := place(); p.FS != serverFS+"s1" || p.Path != home {
		t.Fatalf("the server's place is %+v", p)
	}
	a.fmGone("s1")
	a.notePlaces()
	if p := place(); p.FS != serverFS+"s1"+gone {
		t.Fatalf("with its files gone, the server's place is %+v", p)
	}
}

// transferNow runs a transfer as a file manager window does, kakel's
// own goroutine answering it, until it ends.
func transferNow(t *testing.T, a *app, tr filemanager.Transfer) error {
	t.Helper()
	done := make(chan error, 1)
	go func() { done <- a.transferFiles(t.Context(), nil, tr, nil) }()
	tick := time.NewTicker(SampleEvery)
	defer tick.Stop()
	deadline := time.After(10 * time.Second)
	for {
		select {
		case err := <-done:
			return err
		case f := <-a.events:
			f()
		case <-tick.C:
			a.showJobs()
		case <-deadline:
			t.Fatal("the transfer never ended")
		}
	}
}

// Items a file manager window pastes as a zip on another machine go
// into one zip file there.
func TestAZipBetweenMachinesIsMadeThere(t *testing.T) {
	a, _ := agentApp(t)
	a.st.Saved = []remote.Host{{ID: "s1", Name: "web", Address: "web.example"}}
	a.st.Connected = []machines.ID{"s1"}
	a.machines.At("s1").Files = sftpHere(t)
	here, there := testhome.Dir(t), testhome.Dir(t)
	if err := os.MkdirAll(filepath.Join(here, "sub"), 0o700); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"a.txt", "sub/b.txt"} {
		if err := os.WriteFile(filepath.Join(here, filepath.FromSlash(name)), []byte(name), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	paths := []string{filepath.Join(here, "a.txt"), filepath.Join(here, "sub")}
	if err := transferNow(t, a, filemanager.Transfer{FromFS: "", Paths: paths, ToFS: serverFS + "s1", Into: onServer(there), Zip: "both.zip"}); err != nil {
		t.Fatal(err)
	}
	zr, err := zip.OpenReader(filepath.Join(there, "both.zip"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = zr.Close() }()
	var names []string
	for _, f := range zr.File {
		names = append(names, f.Name)
	}
	slices.Sort(names)
	if want := []string{"a.txt", "sub/", "sub/b.txt"}; !slices.Equal(names, want) {
		t.Fatalf("the zip holds %v, want %v", names, want)
	}
}

// Items a file manager window sends between machines go as kakel's copy
// jobs, listed quietly, which end before the transfer returns: copied,
// or moved, into the folder asked for.
func TestATransferBetweenMachinesRunsAsAJob(t *testing.T) {
	a, _ := agentApp(t)
	a.st.Saved = []remote.Host{{ID: "s1", Name: "web", Address: "web.example"}}
	a.st.Connected = []machines.ID{"s1"}
	a.machines.At("s1").Files = sftpHere(t)
	here, there := testhome.Dir(t), testhome.Dir(t)
	for _, name := range []string{"a.txt", "b.txt"} {
		if err := os.WriteFile(filepath.Join(here, name), []byte(name), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	into := onServer(there)
	notices := len(a.st.Notices)
	if err := transferNow(t, a, filemanager.Transfer{FromFS: "", Paths: []string{filepath.Join(here, "a.txt")}, ToFS: serverFS + "s1", Into: into}); err != nil {
		t.Fatal(err)
	}
	if err := transferNow(t, a, filemanager.Transfer{FromFS: "", Paths: []string{filepath.Join(here, "b.txt")}, ToFS: serverFS + "s1", Into: into, Move: true}); err != nil {
		t.Fatal(err)
	}
	if len(a.running) != 2 || a.running[0].from != machines.Local || a.running[0].to != "s1" || !a.running[0].quiet {
		t.Fatalf("the jobs are %+v", a.running)
	}
	for _, name := range []string{"a.txt", "b.txt"} {
		if _, err := os.Stat(filepath.Join(there, name)); err != nil {
			t.Fatalf("%s is not there: %v", name, err)
		}
	}
	if _, err := os.Stat(filepath.Join(here, "a.txt")); err != nil {
		t.Fatalf("the copy took the original away: %v", err)
	}
	if _, err := os.Stat(filepath.Join(here, "b.txt")); !os.IsNotExist(err) {
		t.Fatalf("the move left the original: %v", err)
	}
	a.showJobs()
	if len(a.st.Notices) != notices {
		t.Fatalf("kakel's windows said %+v", a.st.Notices[notices:])
	}

	// Back from the server, from two folders at once: a job for each.
	sub := filepath.Join(there, "sub")
	if err := os.Mkdir(sub, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(sub, "c.txt"), []byte("c"), 0o600); err != nil {
		t.Fatal(err)
	}
	back := testhome.Dir(t)
	if err := transferNow(t, a, filemanager.Transfer{FromFS: serverFS + "s1", Paths: []string{into + "/a.txt", onServer(sub) + "/c.txt"}, ToFS: "", Into: back}); err != nil {
		t.Fatal(err)
	}
	if len(a.running) != 4 || a.running[2].from != "s1" || a.running[3].to != machines.Local {
		t.Fatalf("the jobs back are %+v", a.running[2:])
	}
	for _, name := range []string{"a.txt", "c.txt"} {
		if _, err := os.Stat(filepath.Join(back, name)); err != nil {
			t.Fatalf("%s is not back: %v", name, err)
		}
	}

	// A name taken, and no window to ask: the copy stops, and says so.
	if err := transferNow(t, a, filemanager.Transfer{FromFS: "", Paths: []string{filepath.Join(here, "a.txt")}, ToFS: serverFS + "s1", Into: into}); err == nil {
		t.Fatal("a copy over a file nobody was asked about went ahead")
	}
}

// A transfer to a machine kakel can't reach fails, and starts nothing.
func TestATransferToNowhereFails(t *testing.T) {
	a, _ := agentApp(t)
	here := testhome.Dir(t)
	err := transferNow(t, a, filemanager.Transfer{FromFS: "", Paths: []string{filepath.Join(here, "a.txt")}, ToFS: serverFS + "nowhere", Into: "/tmp"})
	if err == nil || len(a.running) != 0 {
		t.Fatalf("it ended with %v, the jobs %+v", err, a.running)
	}
}

// A name that is taken gets a name of its own beside it.
func TestAFreeNameBesideATakenOne(t *testing.T) {
	dir := testhome.Dir(t)
	for _, n := range []string{"a.txt", "a (2).txt"} {
		if err := os.WriteFile(filepath.Join(dir, n), nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if got := nameBeside(vfs.NewLocal(), filepath.Join(dir, "a.txt"), false); got != "a (3).txt" {
		t.Fatalf("the free name is %q", got)
	}
}

// A file a kakel window on Windows says is kept online only reads as
// such in the file manager; a folder, or a pinned file, does not.
func TestOnlineOnlyFilesFromAWindowOnWindows(t *testing.T) {
	m := newFMFS(serverFS+"w", nil)
	cases := []struct {
		e    vfs.Entry
		want bool
	}{
		{vfs.Entry{Name: "a", Attrs: winattrs.RecallOnDataAccess}, true},
		{vfs.Entry{Name: "b", Attrs: winattrs.Offline}, true},
		{vfs.Entry{Name: "c", Attrs: winattrs.Pinned}, false},
		{vfs.Entry{Name: "d"}, false},
		{vfs.Entry{Name: "e", Mode: fs.ModeDir, Attrs: winattrs.RecallOnOpen}, false},
	}
	for _, c := range cases {
		if got := m.OnlineOnly(fmInfo{c.e}); got != c.want {
			t.Errorf("%s with %#x reads online only: %v", c.e.Name, c.e.Attrs, got)
		}
	}
	var _ filemanager.OnlineReporter = m

	// Every state, with the window's word that the item lies in a cloud
	// provider's folder.
	for _, c := range []struct {
		e    vfs.Entry
		want filemanager.CloudState
	}{
		{vfs.Entry{Name: "a", Attrs: winattrs.RecallOnDataAccess | winattrs.InCloud}, filemanager.CloudOnline},
		{vfs.Entry{Name: "b", Attrs: winattrs.InCloud}, filemanager.CloudLocal},
		{vfs.Entry{Name: "c", Attrs: winattrs.Pinned | winattrs.InCloud}, filemanager.CloudPinned},
		{vfs.Entry{Name: "d", Mode: fs.ModeDir, Attrs: winattrs.InCloud}, filemanager.CloudFolder},
		{vfs.Entry{Name: "e"}, filemanager.CloudNone},
	} {
		if got := m.Cloud("/", fmInfo{c.e}); got != c.want {
			t.Errorf("%s with %#x is kept %v, want %v", c.e.Name, c.e.Attrs, got, c.want)
		}
	}
}

// An answer for all goes for the names after it, but a Replace for all
// never puts a folder where a file is, or a file where a folder is: that
// is asked again, and with no window to ask, the job stops.
func TestAnAnswerForAllInAFileManagerWindow(t *testing.T) {
	dir := testhome.Dir(t)
	to := vfs.NewLocal()
	file, folder := vfs.Entry{Name: "a"}, vfs.Entry{Name: "a", Mode: fs.ModeDir}
	ask := &fmAsker{}
	replace, keep := filemanager.ChoiceReplace, filemanager.ChoiceKeepBoth

	ask.all = &replace
	if c, err := ask.Overwrite(t.Context(), jobs.Conflict{To: to, Path: filepath.Join(dir, "a"), Have: file, Want: file}); err != nil || c.What != jobs.Replace {
		t.Fatalf("a file over a file, for all, is %+v, %v", c, err)
	}
	if c, err := ask.Overwrite(t.Context(), jobs.Conflict{To: to, Path: filepath.Join(dir, "a"), Have: file, Want: folder}); err != nil || c.What != jobs.Stop {
		t.Fatalf("a folder over a file, for all, is %+v, %v", c, err)
	}
	ask.all = &keep
	c, err := ask.Overwrite(t.Context(), jobs.Conflict{To: to, Path: filepath.Join(dir, "v1.2"), Have: folder, Want: folder})
	if err != nil || c.What != jobs.Rename || c.Name != "v1.2 (2)" {
		t.Fatalf("a folder kept beside, for all, is %+v, %v", c, err)
	}
}

// A server connected to says so among the file manager's places, as the
// machines are, not as the windows were last told.
func TestAServerConnectedSaysSoAmongThePlaces(t *testing.T) {
	a, answering := dialApp(t)
	a.files = &fakeFiles{}
	a.handle(OpenOn{Machine: "srv"})
	waitFor(t, a, "a shell on the server", func() bool { answering(); return oneShell(a) })
	a.notePlaces()
	places := *a.serverPlaces.Load()
	i := slices.IndexFunc(places, func(p filemanager.Place) bool { return p.FS == serverFS+"srv" })
	if i < 0 || places[i].Note != "Connected" || !places[i].Lit {
		t.Fatalf("the places are %+v", places)
	}
	// Its menu offers to disconnect, which asks first: a shell is open
	// on it.
	if items := placeMenu(places[i]); len(items) != 1 || items[0].ID != "disconnect" {
		t.Fatalf("its menu offers %+v", items)
	}
	if err := a.disconnectAsking("srv"); err != nil {
		t.Fatal(err)
	}
	if len(a.st.Asks) != 1 || a.st.Asks[0].Title != "Disconnect srv?" {
		t.Fatalf("disconnecting with a shell open asked %+v", a.st.Asks)
	}
	a.handle(AskAnswered{ID: a.st.Asks[0].ID})
	if !slices.Contains(a.machines.Connected(), "srv") {
		t.Fatal("answered no, the connection closed anyway")
	}
	// With nothing on it, it closes at once.
	for _, p := range slices.Clone(a.st.Panes) {
		a.remove(p.ID)
	}
	if err := a.disconnectAsking("srv"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, a, "the connection to close", func() bool { return !slices.Contains(a.machines.Connected(), "srv") })
	if len(a.st.Asks) != 0 {
		t.Fatalf("disconnecting with nothing open asked %+v", a.st.Asks)
	}
	a.notePlaces()
	places = *a.serverPlaces.Load()
	if items := placeMenu(places[i]); places[i].Lit || len(items) != 1 || items[0].ID != "connect" {
		t.Fatalf("disconnected, the place is %+v, its menu %+v", places[i], items)
	}
}

// Files asked for on a saved kakel window not connected connect to it
// quietly, with no terminal and no pane of its log, and open in a file
// manager pane on its files, in a window of its own.
func TestFilesOnASavedWindowConnectToIt(t *testing.T) {
	a, _ := agentApp(t)
	dir := testhome.Dir(t)
	a.serving.hostKey, a.serving.allowed = filepath.Join(dir, "host_key"), filepath.Join(dir, "authorized_keys")
	b, keyFile := clientOf(t, a)
	host, port, err := net.SplitHostPort(a.st.Serving.Addr)
	if err != nil {
		t.Fatal(err)
	}
	book, err := remote.LoadBook(filepath.Join(testhome.Dir(t), "servers.json"))
	if err != nil {
		t.Fatal(err)
	}
	n, _ := strconv.Atoi(port)
	if err := book.Put(remote.Host{Name: "desk", Address: host, Port: n, Window: true, Identities: []string{keyFile}}, ""); err != nil {
		t.Fatal(err)
	}
	b.book = book
	b.st.Saved = book.Hosts()
	desk := machines.ID(b.st.Saved[0].ID)
	files := newFakeFiles(t)
	b.files = files
	b.openWindow = func(_ *gunim.Window, _ geom.Point, s geom.Size, _ *driver.Placement) (gunim.Client, *gunim.Window, error) {
		w := gunimtest.New(t, s, nil)
		return w.Client(), w, nil
	}
	panes := len(b.st.Panes)

	if err := b.openFileManager(desk, ""); err != nil {
		t.Fatal(err)
	}
	pumpBoth(t, a, b, "the question about the host key", func() bool { return len(b.st.Asks) > 0 })
	b.handle(AskAnswered{ID: b.st.Asks[0].ID, Yes: true})
	pumpBoth(t, a, b, "the file manager pane", func() bool { return len(files.opened) == 1 })
	if b.machines.Get(desk).Window == nil {
		t.Fatal("the window isn't connected")
	}
	if got, want := files.opened[0].FS.ID(), serverFS+string(desk); got != want {
		t.Fatalf("the file manager opened on %q, want %q", got, want)
	}
	if len(b.st.Panes) != panes+1 || b.st.Panes[panes].Kind != KindFileManager {
		t.Fatalf("panes opened: %+v", b.st.Panes)
	}
}

// A path typed in another case takes each name as the machine spells it;
// one not there stays as typed, and so does the rest after it.
func TestATypedPathTakesTheMachinesCase(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the SFTP server's paths are this machine's, which on Windows are not slash paths")
	}
	dir := testhome.Dir(t)
	if err := os.MkdirAll(filepath.Join(dir, "Workspace", "Kakel"), 0o700); err != nil {
		t.Fatal(err)
	}
	m := newFMFS(serverFS+"s1", sftpHere(t))
	var _ filemanager.TrueCaser = m
	if got, err := m.TrueCase(dir + "/workspace/kakel"); err != nil || got != dir+"/Workspace/Kakel" {
		t.Fatalf("true-cased, the path is %q, %v", got, err)
	}
	if got, err := m.TrueCase(dir + "/workspace/nothing/here"); err != nil || got != dir+"/Workspace/nothing/here" {
		t.Fatalf("with a name not there, the path is %q, %v", got, err)
	}
	if !onADrive("/c:/Users") || !onADrive("/C:") || onADrive("/home/me") || onADrive("/c:x") {
		t.Fatal("drives are told wrong")
	}
}
