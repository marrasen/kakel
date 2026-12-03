package app

import (
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/pkg/sftp"

	"github.com/marrasen/gunim/driver"
	"github.com/marrasen/gunim/geom"
	"github.com/marrasen/gunim/gunimtest"

	"github.com/marrasen/kakel/guestconn"
)

// shareWith shares window one as the dialog does, with files and a
// folder, and returns the share once its link can be opened.
func (r *linkRig) shareWith(files guestconn.FilesMay, folder string) WindowLink {
	r.t.Helper()
	r.do(ShareWindow{Window: r.one.id, Name: "Anna", CanType: true, Relay: RelayPick{URL: r.url}, Files: files, Folder: folder})
	r.until("the link", func() bool {
		all := r.a.windowLinks()
		return len(all) > 0 && all[len(all)-1].Stands == LinkWaiting
	})
	all := r.a.windowLinks()
	return all[len(all)-1]
}

// files opens the share's folder as the guest.
func (v *visitor) files() *sftp.Client {
	v.r.t.Helper()
	c, err := v.s.Files(v.r.t.Context())
	if err != nil {
		v.r.t.Fatal(err)
	}
	v.r.t.Cleanup(func() { _ = c.Close() })
	return c
}

// upload writes a file as the guest.
func upload(c *sftp.Client, name, text string) error {
	w, err := c.Create(name)
	if err != nil {
		return err
	}
	if _, err := w.Write([]byte(text)); err != nil {
		_ = w.Close()
		return err
	}
	return w.Close()
}

// showFolder has the Files pane p3 show dir, as its file manager says.
func (r *linkRig) showFolder(dir string) {
	r.a.fmTitleMu.Lock()
	defer r.a.fmTitleMu.Unlock()
	r.a.fmFolders = map[string][2]string{"p3": {"", dir}}
}

// The folder a Files pane shows is offered for the next share of its
// window, and what the guest is let do there it can do, and no more, as
// that changes.
func TestAGuestReachesTheSharedFolder(t *testing.T) {
	r := newLinkRig(t)
	top := t.TempDir()
	dir := filepath.Join(top, "Reports")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "plan.txt"), []byte("THE CONTENTS"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := r.a.linkSetup().Folders; got[r.one.id] != "" {
		t.Fatalf("with no folder shown, the next share starts with %v", got)
	}
	r.showFolder(dir)
	if got := r.a.linkSetup().Folders; got[r.one.id] != dir || got[r.two.id] != "" {
		t.Fatalf("the next shares start with %v", got)
	}

	l := r.shareWith(guestconn.FilesLook, dir)
	if l.Files != guestconn.FilesLook || l.Folder != dir {
		t.Errorf("the share reads %+v", l)
	}
	v := r.visit(l.Link)
	v.in(l.ID, true)
	v.state("the folder", func(st guestconn.State) bool { return st.Files == guestconn.FilesLook && st.Folder == "Reports" })
	if strings.Contains(v.everything(), top) {
		t.Error("the guest was told the folder's path")
	}
	c := v.files()
	f, err := c.Open("/plan.txt")
	if err != nil {
		t.Fatal(err)
	}
	if b, err := io.ReadAll(f); err != nil || string(b) != "THE CONTENTS" {
		t.Errorf("read %q, %v", b, err)
	}
	_ = f.Close()
	if err := upload(c, "/new.txt", "NEW CONTENTS"); !errors.Is(err, fs.ErrPermission) {
		t.Errorf("uploaded with Look: %v", err)
	}

	r.do(SetLinkFiles{ID: l.ID, Files: guestconn.FilesChange})
	v.state("change", func(st guestconn.State) bool { return st.Files == guestconn.FilesChange })
	for i := range 3 {
		if err := upload(c, "/up"+itoa(i)+".txt", "NEW CONTENTS"); err != nil {
			t.Fatal(err)
		}
	}
	if err := c.Mkdir("/made"); err != nil {
		t.Fatal(err)
	}
	if got := r.only(); got.Files != guestconn.FilesChange {
		t.Errorf("the share reads %+v", got)
	}

	// The Files pane is the guest's file manager, in the folder the
	// host's shows, told from the share's top.
	r.showFolder(filepath.Join(dir, "made"))
	r.do(SetLinkFiles{ID: l.ID, Files: guestconn.FilesLook})
	v.state("the Files pane's folder", func(st guestconn.State) bool {
		i := slices.IndexFunc(st.Panes, func(p guestconn.Pane) bool { return p.ID == "p3" })
		return i >= 0 && st.Panes[i].Kind == guestconn.KindFiles && st.Panes[i].Folder == "/made"
	})
	if strings.Contains(v.everything(), top) {
		t.Error("the guest was told the folder's path")
	}

	r.do(SetLinkFiles{ID: l.ID, Files: guestconn.FilesNone})
	v.state("none", func(st guestconn.State) bool { return st.Files == guestconn.FilesNone && st.Folder == "" })
	if _, err := c.ReadDir("/"); !errors.Is(err, fs.ErrPermission) {
		t.Errorf("listed with None: %v", err)
	}

	r.a.linkByID(l.ID).filesLog.flush()
	logged := r.logged.String()
	for _, want := range []string{`read "Reports/plan.txt"`, `uploaded 3 files (36 B) to "Reports"`, `created the folder "Reports/made"`, "may change the files", "may use no files"} {
		if !strings.Contains(logged, want) {
			t.Errorf("the Window Log has no %q", want)
		}
	}
	if strings.Contains(logged, "CONTENTS") {
		t.Error("the Window Log has what is in a file")
	}
}

// With no folder, files can't be turned on, and the folder chosen is
// shared from then on.
func TestFilesWaitForAFolder(t *testing.T) {
	r := newLinkRig(t)
	gw := gunimtest.New(t, geom.Sz(400, 300), nil)
	r.one.c = gw.Client()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "a.txt"), []byte("a"), 0o644); err != nil {
		t.Fatal(err)
	}
	asked := make(chan driver.ChooseOptions, 4)
	gw.Offscreen().SetChooser(func(o driver.ChooseOptions) ([]string, error) {
		asked <- o
		return []string{dir}, nil
	})

	l := r.shareWith(guestconn.FilesLook, "")
	if l.Files != guestconn.FilesNone || l.Folder != "" {
		t.Fatalf("with no folder, the share reads %+v", l)
	}
	v := r.visit(l.Link)
	v.in(l.ID, true)
	if _, err := v.s.Files(t.Context()); !errors.Is(err, guestconn.ErrNoFiles) {
		t.Errorf("with no folder, the guest opened files: %v", err)
	}
	notices := len(r.a.st.Notices)
	r.do(SetLinkFiles{ID: l.ID, Files: guestconn.FilesLook})
	if got := r.only(); got.Files != guestconn.FilesNone || len(r.a.st.Notices) == notices {
		t.Errorf("with no folder, files were turned on: %+v", got)
	}

	r.do(ChooseLinkFolder{Window: r.one.id, ID: l.ID})
	r.until("the folder", func() bool { return r.only().Folder == dir })
	if o := <-asked; !o.Folders {
		t.Errorf("the dialog asked %+v", o)
	}
	r.do(SetLinkFiles{ID: l.ID, Files: guestconn.FilesLook})
	v.state("the folder", func(st guestconn.State) bool {
		return st.Files == guestconn.FilesLook && st.Folder == filepath.Base(dir)
	})
	c := v.files()
	if infos, err := c.ReadDir("/"); err != nil || len(infos) != 1 {
		t.Errorf("listed %v, %v", infos, err)
	}

	// Another folder: what was open in the one before is closed, and the
	// guest sees the new one.
	other := t.TempDir()
	if err := os.WriteFile(filepath.Join(other, "b.txt"), []byte("b"), 0o644); err != nil {
		t.Fatal(err)
	}
	open, err := c.Open("/a.txt")
	if err != nil {
		t.Fatal(err)
	}
	gw.Offscreen().SetChooser(func(driver.ChooseOptions) ([]string, error) { return []string{other}, nil })
	r.do(ChooseLinkFolder{Window: r.one.id, ID: l.ID})
	r.until("the other folder", func() bool { return r.only().Folder == other })
	if _, err := io.ReadAll(open); err == nil {
		t.Error("a file in the folder before was read")
	}
	infos, err := c.ReadDir("/")
	if err != nil || len(infos) != 1 || infos[0].Name() != "b.txt" {
		t.Errorf("in the other folder, listed %v, %v", infos, err)
	}

	// For the next share, the folder chosen is offered.
	r.do(ChooseLinkFolder{Window: r.one.id})
	r.until("the next share's folder", func() bool { return r.a.linkSetup().Folders[r.one.id] == other })
}

// A folder that can't be shared shares no files, and says so.
func TestAFolderThatCantBeShared(t *testing.T) {
	r := newLinkRig(t)
	gone := filepath.Join(t.TempDir(), "gone")
	l := r.shareWith(guestconn.FilesChange, gone)
	if got := r.only(); got.Files != guestconn.FilesNone {
		t.Errorf("the share reads %+v", got)
	}
	if !slices.ContainsFunc(r.a.st.Notices, func(n Notice) bool { return n.Title == couldntShareFolder }) {
		t.Errorf("nothing was said: %+v", r.a.st.Notices)
	}
	_ = l
}

// What a guest does in the folder is run together in the Window Log, a
// line for each run of the same in one folder.
func TestTheFilesLogRunsThingsTogether(t *testing.T) {
	var lines []string
	f := &filesLog{write: func(s string) { lines = append(lines, s) }}
	f.setWho("Bob")
	f.setFolder("Reports")
	for _, e := range []guestconn.FileEvent{
		{Op: guestconn.FileWriting, Path: "/a.txt"},
		{Op: guestconn.FileUploaded, Path: "/a.txt", Wrote: 5},
		{Op: guestconn.FileWriting, Path: "/b.txt"},
		{Op: guestconn.FileUploaded, Path: "/b.txt", Wrote: 5},
		{Op: guestconn.FileUploaded, Path: "/sub/c.txt", Wrote: 5},
		{Op: guestconn.FileRenamed, Path: "/sub/c.txt", To: "/sub/d.txt"},
		{Op: guestconn.FileRemoved, Path: "/a.txt"},
		{Op: guestconn.FileRemoved, Path: "/b.txt"},
		{Op: guestconn.FileDownloaded, Path: "/x\n\x1b[31m.txt", Read: 1},
		{Op: guestconn.FileChanged, Path: "/notes.txt", Wrote: 1, Read: 2048},
	} {
		f.add(e)
	}
	f.flush()
	want := []string{
		`the guest "Bob" uploaded 2 files (10 B) to "Reports" in a shared window, among them "a.txt", "b.txt"`,
		`the guest "Bob" uploaded "Reports/sub/c.txt" (5 B) to a shared window`,
		`the guest "Bob" renamed "Reports/sub/c.txt" to "Reports/sub/d.txt" in a shared window`,
		`the guest "Bob" removed 2 items from "Reports" in a shared window, among them "a.txt", "b.txt"`,
		`the guest "Bob" read "Reports/x\n\x1b[31m.txt" (1 B) in a shared window`,
		`the guest "Bob" wrote into "Reports/notes.txt" (1 B written, 2.0 KB read) in a shared window`,
	}
	if !slices.Equal(lines, want) {
		t.Errorf("the lines are\n%s\nwant\n%s", strings.Join(lines, "\n"), strings.Join(want, "\n"))
	}
	// Quiet for a moment, a run is written by itself.
	lines = nil
	f.add(guestconn.FileEvent{Op: guestconn.FolderCreated, Path: "/new"})
	time.Sleep(filesQuiet + 500*time.Millisecond)
	f.mu.Lock()
	n := len(lines)
	f.mu.Unlock()
	if n != 1 {
		t.Errorf("after a quiet moment, %d lines", n)
	}
}

// A guest that does much in a minute has its lines cut off there, and
// what was not written counted in one line, so the Window Log keeps what
// came before.
func TestTheFilesLogIsBounded(t *testing.T) {
	var lines []string
	now := time.Unix(1e9, 0)
	f := &filesLog{write: func(s string) { lines = append(lines, s) }, now: func() time.Time { return now }}
	f.setWho("Bob")
	f.setFolder("Reports")
	// Each in another folder, so none runs together.
	for i := range 500 {
		f.add(guestconn.FileEvent{Op: guestconn.FolderCreated, Path: "/d" + itoa(i) + "/x"})
	}
	f.flush()
	if len(lines) != filesLines {
		t.Fatalf("%d lines in a minute", len(lines))
	}
	now = now.Add(filesEvery)
	f.add(guestconn.FileEvent{Op: guestconn.FileRemoved, Path: "/gone"})
	f.end()
	want := `the guest "Bob" did 480 more things in a shared window: created 480 folders, among them "Reports/d20/x", "Reports/d21/x", "Reports/d22/x"`
	if len(lines) != filesLines+2 || lines[filesLines] != want || !strings.Contains(lines[filesLines+1], "removed") {
		t.Errorf("after the minute: %q", lines[filesLines:])
	}
}

// A Files pane's folder is told as a path inside the share's folder, and
// one elsewhere not at all.
func TestAFilesPanesFolderIsToldInsideTheShare(t *testing.T) {
	top := filepath.Join(t.TempDir(), "Reports")
	for dir, want := range map[string]string{
		filepath.Join(top, "2026", "May"): "/2026/May", top: "", filepath.Dir(top): "", filepath.Join(filepath.Dir(top), "Reports2"): "", "": "",
	} {
		if got := sharedFolder(top, dir); got != want {
			t.Errorf("%s is told as %q, want %q", dir, got, want)
		}
	}
	if got := sharedFolder("", top); got != "" {
		t.Errorf("with no share, %q", got)
	}
}

// A Files pane of a server's, or of another kakel's, is not the shared
// folder: the guest is told it is not shared.
func TestAServersFilesPaneIsNotShared(t *testing.T) {
	r := newLinkRig(t)
	dir := t.TempDir()
	r.a.addPane(Pane{ID: "far", Title: "Files", Kind: KindFileManager, Machine: "box"}, nil, Placement{})
	r.a.addPane(Pane{ID: "on", Title: "Files", Kind: KindFileManager, On: "other"}, nil, Placement{})
	l := r.shareWith(guestconn.FilesLook, dir)
	v := r.visit(l.Link)
	v.in(l.ID, true)
	st := v.state("the panes", func(st guestconn.State) bool {
		return slices.ContainsFunc(st.Panes, func(p guestconn.Pane) bool { return p.ID == "on" })
	})
	for _, p := range st.Panes {
		want := guestconn.KindOther
		switch p.ID {
		case "p1", "p2":
			want = guestconn.KindTerminal
		case "p3":
			want = guestconn.KindFiles
		}
		if p.Kind != want {
			t.Errorf("%s is %q, want %q", p.ID, p.Kind, want)
		}
	}
}

// A file opened to be written and closed soon after is one line in the
// Window Log; one still open a moment later is a line as it is, and
// another as it is closed, or as the share ends with it open.
func TestTheFilesLogSaysAFileStillOpen(t *testing.T) {
	var lines []string
	now := time.Unix(1e9, 0)
	f := &filesLog{write: func(s string) { lines = append(lines, s) }, now: func() time.Time { return now }}
	f.setWho("Bob")
	f.setFolder("Reports")
	f.add(guestconn.FileEvent{Op: guestconn.FileWriting, Path: "/quick.txt"})
	f.add(guestconn.FileEvent{Op: guestconn.FileUploaded, Path: "/quick.txt", Wrote: 5})
	now = now.Add(filesQuiet)
	f.flush()
	if len(lines) != 1 {
		t.Fatalf("a file closed at once is %d lines: %q", len(lines), lines)
	}

	lines = nil
	f.add(guestconn.FileEvent{Op: guestconn.FileWriting, Path: "/big.bin"})
	f.flush()
	if len(lines) != 0 {
		t.Errorf("a file just opened is said at once: %q", lines)
	}
	now = now.Add(filesQuiet)
	f.flush()
	if len(lines) != 1 || !strings.Contains(lines[0], "big.bin") {
		t.Fatalf("a file still open is said as %q", lines)
	}
	f.add(guestconn.FileEvent{Op: guestconn.FileUploaded, Path: "/big.bin", Wrote: 20 << 20, LeftOpen: true})
	f.end()
	if len(lines) != 2 || !strings.Contains(lines[1], "big.bin") || lines[1] == lines[0] {
		t.Errorf("a file left open is said as %q", lines)
	}
	if f.end(); len(lines) != 2 {
		t.Errorf("said again: %q", lines)
	}
}

// Past what a minute may have, what was done is still said: how many of
// each, with the first few names.
func TestTheFilesLogNeverLosesAChange(t *testing.T) {
	var lines []string
	now := time.Unix(1e9, 0)
	f := &filesLog{write: func(s string) { lines = append(lines, s) }, now: func() time.Time { return now }}
	f.setFolder("Reports")
	for i := range filesLines {
		f.add(guestconn.FileEvent{Op: guestconn.FolderCreated, Path: "/d" + itoa(i) + "/x"})
	}
	f.add(guestconn.FileEvent{Op: guestconn.FileUploaded, Path: "/run.exe"})
	f.add(guestconn.FileEvent{Op: guestconn.FileRemoved, Path: "/thesis.docx"})
	f.add(guestconn.FileEvent{Op: guestconn.FileRemoved, Path: "/notes.txt"})
	f.end()
	if len(lines) != filesLines+1 {
		t.Fatalf("%d lines", len(lines))
	}
	last := lines[filesLines]
	for _, want := range []string{"run.exe", "thesis.docx", "notes.txt", "3 more", filesDid(filesKind{op: guestconn.FileUploaded}, 1), filesDid(filesKind{op: guestconn.FileRemoved}, 2)} {
		if !strings.Contains(last, want) {
			t.Errorf("%q does not say %q", last, want)
		}
	}
}

// Past what a minute may have, the names said are those of what changed
// the host's files first, however many files were read before, and a
// line is never longer than a few names may make it.
func TestTheFilesLogNamesChangesBeforeReads(t *testing.T) {
	var lines []string
	now := time.Unix(1e9, 0)
	f := &filesLog{write: func(s string) { lines = append(lines, s) }, now: func() time.Time { return now }}
	f.setFolder("Reports")
	for i := range filesLines {
		f.add(guestconn.FileEvent{Op: guestconn.FolderCreated, Path: "/d" + itoa(i) + "/x"})
	}
	long := "/" + strings.Repeat("deep/", 2000) + "decoy.txt"
	for i := range 10 {
		f.add(guestconn.FileEvent{Op: guestconn.FileDownloaded, Path: long + itoa(i), Read: 1})
		f.add(guestconn.FileEvent{Op: guestconn.FileTimed, Path: "/t" + itoa(i)})
	}
	f.add(guestconn.FileEvent{Op: guestconn.FileRemoved, Path: "/thesis.docx"})
	f.add(guestconn.FileEvent{Op: guestconn.FileRenamed, Path: "/plan.txt", To: "/old/plan.txt"})
	f.add(guestconn.FileEvent{Op: guestconn.FileChanged, Path: "/notes.txt", Wrote: 1})
	f.end()
	last := lines[len(lines)-1]
	for _, want := range []string{"thesis.docx", "plan.txt", "notes.txt"} {
		if !strings.Contains(last, want) {
			t.Errorf("%q does not name %q", last, want)
		}
	}
	if strings.Contains(last, "decoy") {
		t.Errorf("%q names a file read before one changed", last)
	}
	for _, line := range lines {
		if len(line) > 1000 {
			t.Errorf("a line of %d bytes", len(line))
		}
	}
}

// An upload through a part file is one line, by the name it was renamed
// to, and one in place of a file there says it replaced it, before what
// only made new files; one stopped and removed is none; one never renamed
// is an unfinished upload in its folder. A file read again right after,
// as one looked at and then saved, is read once, its bytes once.
func TestTheFilesLogSaysAnUploadByItsName(t *testing.T) {
	var lines []string
	now := time.Unix(1e9, 0)
	f := &filesLog{write: func(s string) { lines = append(lines, s) }, now: func() time.Time { return now }}
	f.setWho("Bob")
	f.setFolder("Reports")
	// A slow upload: renamed long after it was closed, it is still one
	// line, by its own name.
	f.add(guestconn.FileEvent{Op: guestconn.FileUploaded, Path: "/.files-1.part", Wrote: 7})
	now = now.Add(3 * filesQuiet)
	f.flush()
	for _, e := range []guestconn.FileEvent{
		{Op: guestconn.FileTimed, Path: "/.files-1.part"},
		{Op: guestconn.FileRenamed, Path: "/.files-1.part", To: "/report.pdf"},
		{Op: guestconn.FileTimed, Path: "/report.pdf"},
		{Op: guestconn.FileUploaded, Path: "/.files-2.part", Wrote: 9},
		{Op: guestconn.FileRemoved, Path: "/.files-2.part"},
		{Op: guestconn.FileDownloaded, Path: "/plan.txt", Read: 8},
		{Op: guestconn.FileDownloaded, Path: "/plan.txt", Read: 8},
		{Op: guestconn.FileUploaded, Path: "/.files-4.part", Wrote: 5},
		{Op: guestconn.FileRenamed, Path: "/.files-4.part", To: "/plan.txt", Over: true},
		{Op: guestconn.FileUploaded, Path: "/sub/.files-3.part", Wrote: 3},
	} {
		f.add(e)
	}
	f.end()
	want := []string{
		`the guest "Bob" uploaded "Reports/report.pdf" (7 B) to a shared window`,
		`the guest "Bob" read "Reports/plan.txt" (8 B) in a shared window`,
		`the guest "Bob" replaced "Reports/plan.txt" with an upload (5 B) in a shared window`,
		`the guest "Bob" left an unfinished upload (3 B) in "Reports/sub" in a shared window`,
	}
	if !slices.Equal(lines, want) {
		t.Errorf("the lines are\n%s\nwant\n%s", strings.Join(lines, "\n"), strings.Join(want, "\n"))
	}

	// Past what a minute may have, a file replaced is named before one
	// uploaded new.
	lines = nil
	f = &filesLog{write: func(s string) { lines = append(lines, s) }, now: func() time.Time { return now }}
	f.setFolder("Reports")
	for i := range filesLines {
		f.add(guestconn.FileEvent{Op: guestconn.FolderCreated, Path: "/d" + itoa(i) + "/x"})
	}
	for i := range 5 {
		f.add(guestconn.FileEvent{Op: guestconn.FileUploaded, Path: "/new" + itoa(i), Wrote: 1})
	}
	f.add(guestconn.FileEvent{Op: guestconn.FileUploaded, Path: "/.files-9.part", Wrote: 1})
	f.add(guestconn.FileEvent{Op: guestconn.FileRenamed, Path: "/.files-9.part", To: "/thesis.docx", Over: true})
	f.end()
	if last := lines[len(lines)-1]; !strings.Contains(last, "replaced a file with an upload") || !strings.Contains(last, `among them "Reports/thesis.docx"`) {
		t.Errorf("the last line is %q", last)
	}
}

// A copy that sets the time of the file it wrote is one line, not two.
func TestTheFilesLogSaysACopysTimeWithIt(t *testing.T) {
	var lines []string
	f := &filesLog{write: func(s string) { lines = append(lines, s) }}
	f.setFolder("Reports")
	for i := range 3 {
		f.add(guestconn.FileEvent{Op: guestconn.FileUploaded, Path: "/up" + itoa(i), Wrote: 1})
		f.add(guestconn.FileEvent{Op: guestconn.FileTimed, Path: "/up" + itoa(i)})
	}
	f.add(guestconn.FileEvent{Op: guestconn.FileTimed, Path: "/a.txt"})
	f.end()
	if len(lines) != 2 || !strings.Contains(lines[1], "a.txt") {
		t.Errorf("the lines are %q", lines)
	}
}
