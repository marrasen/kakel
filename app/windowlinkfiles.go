package app

import (
	"context"
	"errors"
	"fmt"
	"log"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/marrasen/gunim/driver"

	"github.com/marrasen/kakel/guestconn"
	"github.com/marrasen/kakel/machines"
	"github.com/marrasen/kakel/words"
)

// A shared window's files: one folder of this computer, which the guest
// reaches with everything under it and nothing above it, to look at or
// to change as the share's Files says. Files starts at None, and can be
// changed at any time, as can the folder. What the guest does there goes
// into the Window Log.

// Intents for a shared window's files.
type (
	// SetLinkFiles sets what a share's guest may do with its folder.
	SetLinkFiles struct {
		ID    string
		Files guestconn.FilesMay
	}
	// ChooseLinkFolder asks the user for the folder of a share, or, with
	// no ID, for the next share of Window.
	ChooseLinkFolder struct {
		Window int
		ID     string
	}
)

// couldntShareFolder heads what is said when a folder could not be
// shared.
const couldntShareFolder = "Couldn't share the folder"

// errNoFolder refuses files with no folder to share.
var errNoFolder = errors.New("choose a folder first")

// linkFolder is the folder the next share of window win starts with: the
// one chosen for it, or else the one a Files pane in it shows on this
// computer, the one with the keyboard first.
func (a *app) linkFolder(win int) string {
	if dir := a.links.picked[win]; dir != "" {
		return dir
	}
	w := a.winByID(win)
	if w == nil || w.gone {
		return ""
	}
	panes := a.panesIn(w)
	focus := a.focusIn(w)
	best := ""
	for _, p := range panes {
		if p.Kind != KindFileManager || p.Machine != machines.Local || p.On != "" {
			continue
		}
		dir := a.filesFolder(p.ID, machines.Local)
		if dir == "" {
			continue
		}
		if p.ID == focus {
			return dir
		}
		if best == "" {
			best = dir
		}
	}
	return best
}

// linkFolders are the folders the next share of each window starts with.
func (a *app) linkFolders() map[int]string {
	out := map[int]string{}
	for _, w := range a.wins {
		if dir := a.linkFolder(w.id); dir != "" {
			out[w.id] = dir
		}
	}
	return out
}

// sharedFolder is dir as a guest of a share of top is told of it: its path
// inside top, with slashes, as "/Reports/2026", and "" for top itself or
// a folder elsewhere. It is where the guest's file manager starts, and
// the guest reaches only what is inside top, whatever it is told.
func sharedFolder(top, dir string) string {
	if top == "" || dir == "" {
		return ""
	}
	rel, err := filepath.Rel(top, dir)
	if err != nil || rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || filepath.IsAbs(rel) {
		return ""
	}
	return guestconn.FolderPath("/" + filepath.ToSlash(rel))
}

// filesWith is what a guest may do with folder: nothing with none.
func filesWith(may guestconn.FilesMay, folder string) guestconn.FilesMay {
	if folder == "" {
		return guestconn.FilesNone
	}
	return may
}

// shareFiles has the host share what l says of its folder, and says so
// where it could not.
func (a *app) shareFiles(l *windowLink) {
	l.files = filesWith(l.files, l.folder)
	if l.folder != l.counted {
		l.folders++
		l.counted = l.folder
	}
	if l.host == nil {
		return
	}
	l.filesLog.setFolder(folderName(l.folder))
	if err := l.host.SetFiles(l.folder, l.files); err != nil {
		l.files = guestconn.FilesNone
		log.Printf("couldn't share the folder %s with a shared window: %v", l.folder, err)
		a.failed(couldntShareFolder, reason(err))
		a.problem()
	}
}

// setLinkFiles sets what a share's guest may do with its folder.
func (a *app) setLinkFiles(in SetLinkFiles) error {
	l := a.linkByID(in.ID)
	if l == nil || l.stands == LinkEnded || l.files == in.Files {
		return nil
	}
	if in.Files != guestconn.FilesNone && l.folder == "" {
		return errNoFolder
	}
	l.files = in.Files
	a.shareFiles(l)
	a.tellLink(l)
	a.sayFiles(l)
	return nil
}

// sayFiles writes in the Window Log what a share's guest may do with its
// folder now.
func (a *app) sayFiles(l *windowLink) {
	who := "the guest of a shared window"
	if l.status.Phase == guestconn.PhaseIn {
		who = guestForLog(l.status.Guest)
	}
	switch l.files {
	case guestconn.FilesNone:
		log.Printf("%s may use no files now", who)
	case guestconn.FilesLook:
		log.Printf("%s may look at the files in %s now", who, l.folder)
	case guestconn.FilesChange:
		log.Printf("%s may change the files in %s now", who, l.folder)
	}
}

// chooseLinkFolder asks the user for a folder, in the system's dialog, on
// a goroutine of its own, and shares it once it is chosen.
func (a *app) chooseLinkFolder(in ChooseLinkFolder) error {
	w := a.winByID(in.Window)
	if w == nil || w.gone {
		return errors.New("the window is closed")
	}
	start := a.linkFolder(in.Window)
	if l := a.linkByID(in.ID); l != nil {
		start = l.folder
	}
	c := w.c
	go func() {
		chosen, err := c.ChooseFiles(a.ctx, driver.ChooseOptions{Title: "Choose a Folder to Share", Folders: true, Folder: start})
		post(a, func() {
			switch {
			case errors.Is(err, driver.ErrNoChooser):
				a.failed("Couldn't choose a folder", "This system has no folder dialog.")
			case err != nil && !errors.Is(err, context.Canceled):
				log.Printf("couldn't choose a folder to share: %v", err)
				a.failed("Couldn't choose a folder", reason(err))
			case len(chosen) > 0:
				a.setLinkFolder(in, chosen[0])
			}
		})
	}()
	return nil
}

// setLinkFolder makes dir the folder of a share, or of the next share of
// a window.
func (a *app) setLinkFolder(in ChooseLinkFolder, dir string) {
	if in.ID == "" {
		if a.links.picked == nil {
			a.links.picked = map[int]string{}
		}
		a.links.picked[in.Window] = dir
		return
	}
	l := a.linkByID(in.ID)
	if l == nil || l.stands == LinkEnded || l.folder == dir {
		return
	}
	l.folder = dir
	a.shareFiles(l)
	a.tellLink(l)
	log.Printf("the folder of a shared window is %s now", dir)
}

// filesQuiet is how long nothing more is done before what a guest did is
// written, and filesMost how long a run of it is at most.
const (
	filesQuiet = 2 * time.Second
	filesMost  = 30 * time.Second

	// filesLines is how many lines a share writes in filesEvery, so a
	// guest that does much cannot push what came before it out of the
	// Window Log, which keeps its latest lines. What is past it is counted,
	// and said in a line once filesEvery is over.
	filesLines = 20
	filesEvery = time.Minute

	// filesNamed is how many names a line of many things done gives.
	filesNamed = 3

	// filesParts is how many uploads to part files wait for their
	// renames at most: past it, the oldest is written as it is.
	filesParts = 64
)

// filesLog writes what a guest does in a share's folder in the Window
// Log, a line for each run of the same thing in the same folder: "uploaded
// 12 files to Reports". Never anything that is in a file. The share's
// goroutines tell it, and it writes from its own.
//
// A file opened to be written is said as it is opened, unless it is
// closed within filesQuiet: then the line said as it is closed says it
// all. A guest can write to a file it never closes.
//
// gunim's file manager uploads a file to a part file and renames it to its
// own name once it is whole: the upload is said once, by that name, and
// as replacing a file where one had the name. A part file removed, an
// upload stopped that left nothing, is not said, and one never renamed is
// said as an unfinished upload in its folder, as the share or the folder
// ends.
//
// A file read is said as read, never as downloaded: the file manager
// reads a file to preview it as it reads one the guest saves, and the
// host sees no difference. A file read again right after is one read, of
// the bytes it has.
type filesLog struct {
	mu sync.Mutex
	// who is the guest, and folder what the folder is called.
	who, folder string
	run         *filesRun
	quiet       *time.Timer
	// opening are the files opened to be written and not closed or said,
	// the oldest first.
	opening []opened
	// parts are the uploads to part files that wait for their renames,
	// the oldest first.
	parts []guestconn.FileEvent
	// wrote is the file last written: a copy sets its time once it is,
	// which is part of the copy and said with it.
	wrote string
	// write writes a line, log.Printf but in a test, and now is the time.
	write func(string)
	now   func() time.Time
	// lines are those written since since, and held the things done since
	// then that are not, which roll says once it is time.
	lines int
	since time.Time
	held  heldFiles
	roll  *time.Timer
}

// opened is a file opened to be written, at when.
type opened struct {
	path string
	at   time.Time
}

// heldFiles are the things done that were not written: how many of each,
// in the order they came, and a few names, those that changed what the
// host had first.
type heldFiles struct {
	n     int
	ops   []filesKind
	count map[filesKind]int
	names []heldName
}

// heldName is a name held, and how much it matters: less first.
type heldName struct {
	rank int
	name string
}

// filesRank is how much what kind of thing done matters to the host, less
// first: what took away or changed a file of the host's before what made
// new ones, and that before what only read. A guest cannot have the names
// said be those of files it read, and so hide one it removed.
func filesRank(k filesKind) int {
	if k.over {
		return 0
	}
	switch k.op {
	case guestconn.FileRemoved, guestconn.FileRenamed, guestconn.FileChanged:
		return 0
	case guestconn.FileUploaded, guestconn.FileWriting, guestconn.FolderCreated, guestconn.FileTimed, fileUnfinished:
		return 1
	}
	return 2
}

// fileUnfinished is the log's own kind of thing done: an upload to a part
// file that was never renamed to its own name.
const fileUnfinished guestconn.FileOp = 255

// filesKind is what a line says was done: what, whether the file was left
// open, and whether it took the place of a file there.
type filesKind struct {
	op         guestconn.FileOp
	left, over bool
}

// filesRun is the same thing done, one after the other, in one folder.
type filesRun struct {
	kind  filesKind
	dir   string
	n     int
	first guestconn.FileEvent
	names []string
	// last is the file last added, and lastRead what was read of it.
	last     string
	lastRead int64
	since    time.Time
	// read and wrote are the bytes of all of them.
	read, wrote int64
}

func newFilesLog() *filesLog {
	return &filesLog{write: func(s string) { log.Print(s) }, now: time.Now}
}

// setWho says who the guest is, and setFolder what the folder is called.
// What was done before is written first, as it was.
func (f *filesLog) setWho(who string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if who != f.who {
		f.unfinishedLocked()
		f.flushLocked()
		f.openingLocked(true)
		f.who = who
	}
}

func (f *filesLog) setFolder(name string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if name != f.folder {
		f.unfinishedLocked()
		f.flushLocked()
		f.openingLocked(true)
		f.folder = name
	}
}

// add notes one thing done.
func (f *filesLog) add(e guestconn.FileEvent) {
	f.mu.Lock()
	defer f.mu.Unlock()
	now := f.clock()
	switch e.Op {
	case guestconn.FileTimed:
		if e.Path == f.wrote {
			return
		}
	case guestconn.FileUploaded, guestconn.FileChanged:
		f.wrote = e.Path
	}
	if e.Op == guestconn.FileWriting {
		f.opening = append(f.opening, opened{e.Path, now})
	} else {
		if e.Op == guestconn.FileUploaded || e.Op == guestconn.FileChanged || e.Op == guestconn.FileDownloaded {
			// Closed: what is said now says it was opened.
			if i := slices.IndexFunc(f.opening, func(o opened) bool { return o.path == e.Path }); i >= 0 {
				f.opening = slices.Delete(f.opening, i, i+1)
			}
		}
		if f.partLocked(&e, now) {
			f.addLocked(e, now)
		}
	}
	f.openingLocked(false)
	if f.quiet != nil {
		f.quiet.Stop()
	}
	f.quiet = time.AfterFunc(filesQuiet, f.flush)
}

// partLocked folds an upload to a part file into its rename, and reports
// whether e, as it is now, is to be said: an upload to a part file waits
// for its rename, which is then said as the upload, by the name it was
// renamed to; and a part file removed, with nothing left of the upload, is
// said not at all. One left open is unfinished.
func (f *filesLog) partLocked(e *guestconn.FileEvent, now time.Time) bool {
	if e.Op == guestconn.FileUploaded && guestconn.IsPartFile(e.Path) {
		if e.LeftOpen {
			e.Op = fileUnfinished
			return true
		}
		if len(f.parts) == filesParts {
			old := f.parts[0]
			old.Op = fileUnfinished
			f.addLocked(old, now)
			f.parts = f.parts[1:]
		}
		f.parts = append(f.parts, *e)
		return false
	}
	if e.Op != guestconn.FileRenamed && e.Op != guestconn.FileRemoved {
		return true
	}
	i := slices.IndexFunc(f.parts, func(p guestconn.FileEvent) bool { return p.Path == e.Path })
	if i < 0 {
		return true
	}
	up := f.parts[i]
	f.parts = slices.Delete(f.parts, i, i+1)
	if e.Op == guestconn.FileRemoved {
		return false
	}
	up.Path, up.Over = e.To, e.Over
	*e = up
	f.wrote = e.Path
	return true
}

// unfinishedLocked writes the uploads to part files never renamed, as the
// share or its folder ends.
func (f *filesLog) unfinishedLocked() {
	now := f.clock()
	for _, e := range f.parts {
		e.Op = fileUnfinished
		f.addLocked(e, now)
	}
	f.parts = nil
}

// addLocked adds e to the run, or begins another.
func (f *filesLog) addLocked(e guestconn.FileEvent, now time.Time) {
	dir := path.Dir(e.Path)
	kind := filesKind{op: e.Op, left: e.LeftOpen, over: e.Over && (e.Op == guestconn.FileUploaded || e.Op == guestconn.FileRenamed)}
	if r := f.run; r != nil && (r.kind != kind || r.dir != dir || now.Sub(r.since) > filesMost) {
		f.flushLocked()
	}
	if f.run == nil {
		f.run = &filesRun{kind: kind, dir: dir, first: e, since: now}
	}
	r := f.run
	if kind.op == guestconn.FileDownloaded && r.n > 0 && r.last == e.Path {
		// Read again, as a file looked at and then saved is: its bytes
		// once.
		r.read += max(e.Read-r.lastRead, 0)
		r.lastRead = max(r.lastRead, e.Read)
		return
	}
	r.read += e.Read
	r.wrote += e.Wrote
	r.n++
	r.last, r.lastRead = e.Path, e.Read
	if len(r.names) < filesNamed && kind.op != fileUnfinished {
		// A part file's name says nothing.
		r.names = append(r.names, path.Base(e.Path))
	}
}

// openingLocked writes the files opened to be written that were not
// closed within filesQuiet, or all of them.
func (f *filesLog) openingLocked(all bool) {
	now := f.clock()
	n := 0
	for n < len(f.opening) && (all || now.Sub(f.opening[n].at) >= filesQuiet) {
		n++
	}
	if n == 0 {
		return
	}
	due := f.opening[:n]
	f.opening = slices.Clone(f.opening[n:])
	// After what was done before them, a line for each folder in turn.
	f.flushLocked()
	for _, o := range due {
		f.addLocked(guestconn.FileEvent{Op: guestconn.FileWriting, Path: o.path}, now)
	}
	f.flushLocked()
}

// flush writes what was done, and not yet written.
func (f *filesLog) flush() {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.flushLocked()
	f.openingLocked(false)
}

func (f *filesLog) flushLocked() {
	if f.quiet != nil {
		f.quiet.Stop()
		f.quiet = nil
	}
	r := f.run
	if r == nil {
		return
	}
	f.run = nil
	f.writeLocked(f.line(r), r)
	if len(f.opening) > 0 {
		// The files still open are said once they are due.
		f.quiet = time.AfterFunc(filesQuiet, f.flush)
	}
}

// writeLocked writes line, of the run r, unless filesLines have been
// written in this filesEvery: then r is counted, by what was done, with
// its first few names.
func (f *filesLog) writeLocked(line string, r *filesRun) {
	now := f.clock()
	if now.Sub(f.since) >= filesEvery {
		f.sayHeldLocked()
		f.since = now
	}
	if f.lines < filesLines {
		f.lines++
		f.write(line)
		return
	}
	h := &f.held
	if h.count == nil {
		h.count = map[filesKind]int{}
	}
	if h.count[r.kind] == 0 {
		h.ops = append(h.ops, r.kind)
	}
	h.count[r.kind] += r.n
	h.n += r.n
	rank := filesRank(r.kind)
	for _, name := range r.names {
		// After those that matter as much, and before the rest.
		at := len(h.names)
		for at > 0 && h.names[at-1].rank > rank {
			at--
		}
		if at < filesNamed {
			h.names = slices.Insert(h.names, at, heldName{rank, f.quoted(path.Join(r.dir, name))})
			h.names = h.names[:min(len(h.names), filesNamed)]
		}
	}
	if f.roll == nil {
		f.roll = time.AfterFunc(f.since.Add(filesEvery).Sub(now), f.rollOver)
	}
}

// sayHeldLocked writes what was done and not written, if anything was,
// as the first line of the next filesEvery.
func (f *filesLog) sayHeldLocked() {
	if f.roll != nil {
		f.roll.Stop()
		f.roll = nil
	}
	f.lines = 0
	h := f.held
	if h.n == 0 {
		return
	}
	var did []string
	for _, k := range h.ops {
		did = append(did, filesDid(k, h.count[k]))
	}
	line := fmt.Sprintf("%s did %d more things in a shared window: %s", f.whoLocked(), h.n, strings.Join(did, ", "))
	if len(h.names) > 0 {
		names := make([]string, len(h.names))
		for i, n := range h.names {
			names[i] = n.name
		}
		line += ", among them " + strings.Join(names, ", ")
	}
	f.write(line)
	f.held, f.lines = heldFiles{}, 1
}

// filesDid is n things of kind k done, as the line of those held says it.
func filesDid(k filesKind, n int) string {
	s := ""
	switch k.op {
	case guestconn.FileDownloaded:
		s = "read " + words.Count(n, "file")
	case guestconn.FileUploaded:
		s = "uploaded " + words.Count(n, "file")
		if k.over {
			s = "replaced " + words.Count(n, "file") + " with uploads"
			if n == 1 {
				s = "replaced a file with an upload"
			}
		}
	case fileUnfinished:
		s = "left " + words.Count(n, "unfinished upload")
	case guestconn.FileChanged:
		s = "wrote into " + words.Count(n, "file")
	case guestconn.FileWriting:
		s = "began writing " + words.Count(n, "file")
	case guestconn.FileRenamed:
		s = "renamed " + words.Count(n, "item")
		if k.over {
			s += " over files there"
		}
	case guestconn.FileRemoved:
		s = "removed " + words.Count(n, "item")
	case guestconn.FolderCreated:
		s = "created " + words.Count(n, "folder")
	case guestconn.FileTimed:
		s = "set the time of " + words.Count(n, "item")
	default:
		s = "did " + words.Count(n, "other thing")
	}
	if k.left {
		s += " left open"
	}
	return s
}

// rollOver says what was held, once its filesEvery is over.
func (f *filesLog) rollOver() {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.held.n > 0 {
		f.sayHeldLocked()
		f.since = f.clock()
	}
}

// end writes all there is to write, as the share ends.
func (f *filesLog) end() {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.unfinishedLocked()
	f.flushLocked()
	f.openingLocked(true)
	f.sayHeldLocked()
}

func (f *filesLog) clock() time.Time {
	if f.now == nil {
		return time.Now()
	}
	return f.now()
}

// whoLocked is the guest, in a line.
func (f *filesLog) whoLocked() string {
	if f.who == "" {
		return "the guest"
	}
	return fmt.Sprintf("the guest %q", f.who)
}

// line is a run of things done, as the Window Log says it.
func (f *filesLog) line(r *filesRun) string {
	who := f.whoLocked()
	left := ""
	if r.kind.left {
		left = ", and never closed it"
		if r.n > 1 {
			left = ", and never closed them"
		}
	}
	if r.n == 1 {
		e := r.first
		at := f.quoted(e.Path)
		switch e.Op {
		case guestconn.FileDownloaded:
			return fmt.Sprintf("%s read %s (%s) in a shared window%s", who, at, words.Size(r.read), left)
		case guestconn.FileUploaded:
			if r.kind.over {
				return fmt.Sprintf("%s replaced %s with an upload (%s) in a shared window%s", who, at, filesBytes(r.wrote, r.read), left)
			}
			return fmt.Sprintf("%s uploaded %s (%s) to a shared window%s", who, at, filesBytes(r.wrote, r.read), left)
		case fileUnfinished:
			return fmt.Sprintf("%s left an unfinished upload (%s) in %s in a shared window%s", who, filesBytes(r.wrote, r.read), f.quoted(r.dir), left)
		case guestconn.FileChanged:
			return fmt.Sprintf("%s wrote into %s (%s) in a shared window%s", who, at, filesBytes(r.wrote, r.read), left)
		case guestconn.FileWriting:
			return fmt.Sprintf("%s began writing %s in a shared window", who, at)
		case guestconn.FileRenamed:
			if r.kind.over {
				return fmt.Sprintf("%s renamed %s to %s, in place of the file there, in a shared window", who, at, f.quoted(e.To))
			}
			return fmt.Sprintf("%s renamed %s to %s in a shared window", who, at, f.quoted(e.To))
		case guestconn.FileRemoved:
			return fmt.Sprintf("%s removed %s from a shared window", who, at)
		case guestconn.FolderCreated:
			return fmt.Sprintf("%s created the folder %s in a shared window", who, at)
		case guestconn.FileTimed:
			return fmt.Sprintf("%s set the time of %s in a shared window", who, at)
		}
	}
	in := f.quoted(r.dir)
	var s string
	switch r.kind.op {
	case guestconn.FileDownloaded:
		s = fmt.Sprintf("%s read %d files (%s) in %s in a shared window", who, r.n, words.Size(r.read), in)
	case guestconn.FileUploaded:
		s = fmt.Sprintf("%s uploaded %d files (%s) to %s in a shared window", who, r.n, filesBytes(r.wrote, r.read), in)
		if r.kind.over {
			s = fmt.Sprintf("%s replaced %d files with uploads (%s) in %s in a shared window", who, r.n, filesBytes(r.wrote, r.read), in)
		}
	case fileUnfinished:
		return fmt.Sprintf("%s left %d unfinished uploads (%s) in %s in a shared window%s", who, r.n, filesBytes(r.wrote, r.read), in, left)
	case guestconn.FileChanged:
		s = fmt.Sprintf("%s wrote into %d files (%s) in %s in a shared window", who, r.n, filesBytes(r.wrote, r.read), in)
	case guestconn.FileWriting:
		s = fmt.Sprintf("%s began writing %d files in %s in a shared window", who, r.n, in)
	case guestconn.FileRenamed:
		s = fmt.Sprintf("%s renamed %d items in %s in a shared window", who, r.n, in)
		if r.kind.over {
			s = fmt.Sprintf("%s renamed %d items in %s, each in place of a file there, in a shared window", who, r.n, in)
		}
	case guestconn.FileRemoved:
		s = fmt.Sprintf("%s removed %d items from %s in a shared window", who, r.n, in)
	case guestconn.FolderCreated:
		s = fmt.Sprintf("%s created %d folders in %s in a shared window", who, r.n, in)
	case guestconn.FileTimed:
		s = fmt.Sprintf("%s set the time of %d items in %s in a shared window", who, r.n, in)
	default:
		s = fmt.Sprintf("%s did %d things in %s in a shared window", who, r.n, in)
	}
	quoted := make([]string, len(r.names))
	for i, name := range r.names {
		quoted[i] = fmt.Sprintf("%q", shortName(name))
	}
	return s + left + ", among them " + strings.Join(quoted, ", ")
}

// filesBytes is what was written to files, and what was read of them
// where anything was.
func filesBytes(wrote, read int64) string {
	if read == 0 {
		return words.Size(wrote)
	}
	return fmt.Sprintf("%s written, %s read", words.Size(wrote), words.Size(read))
}

// quoted is a guest's path as a line says it: its place, no longer than
// filesNameMost, quoted.
func (f *filesLog) quoted(p string) string {
	return fmt.Sprintf("%q", shortName(f.place(p)))
}

// filesNameMost is how many characters of a name a line says, so a line
// has a most however long the names: a path may be thousands.
const filesNameMost = 120

// shortName is s, or its beginning and its end where it is longer than
// filesNameMost: the end of a path is the file's own name.
func shortName(s string) string {
	r := []rune(s)
	if len(r) <= filesNameMost {
		return s
	}
	head := filesNameMost / 4
	return string(r[:head]) + "…" + string(r[len(r)-(filesNameMost-head-1):])
}

// place is a guest's path inside the folder, from the folder's name.
func (f *filesLog) place(p string) string {
	return strings.TrimSuffix(f.folder+"/"+strings.TrimPrefix(path.Clean("/"+p), "/"), "/")
}
