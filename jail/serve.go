package jail

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/marrasen/kakel/internal/ratelimit"
	"github.com/pkg/sftp"
)

// What one party may have of a jail, so a client can keep this machine
// no busier than somebody copying files would.
const (
	// MostHandles is how many files and folders a party may have open at
	// once, of all its channels.
	MostHandles = 64

	// mostAsked is how many requests on a channel may wait for their
	// answer. Each is at most sftpMost, so what the host holds of a
	// channel is a few megabytes, whatever the client sends.
	mostAsked = 32
	sftpMost  = 256 << 10

	// Requests, and bytes of them, read from a party: a request reads at
	// most 32 KB, so this is some 16 MB a second down and 8 MB up. Past it
	// the client is read slower.
	asksBurst, asksRate   = 512, 512
	bytesBurst, bytesRate = 8 << 20, 8 << 20
)

// Party is one who reaches a jail, on as many channels as it is let open:
// what it may have open and how fast it is read are counted for all of
// them together.
type Party struct {
	// live reports whether it may use the jail now.
	live        func() bool
	asks, bytes *ratelimit.Limit
	handles     int // under the jail's mu
}

// NewParty is a party that may use the jail while live says so, nil for
// always. live is asked with nothing of the jail's held, and may take
// locks of the caller's own.
func NewParty(live func() bool) *Party {
	if live == nil {
		live = func() bool { return true }
	}
	return &Party{live: live, asks: ratelimit.New(asksBurst, asksRate), bytes: ratelimit.New(bytesBurst, bytesRate)}
}

// Serve answers SFTP on ch for p, until ch or ctx ends. What the channel
// has open is closed with it, and told of as left open. ch is not closed.
//
// The end of ctx is not held up by a request that waits, as on a network
// drive that does not answer: what it has open is closed under it, and it
// returns when it can.
func (j *Jail) Serve(ctx context.Context, ch io.ReadWriteCloser, p *Party) {
	s := &server{j: j, p: p}
	m := &metered{rw: ch, ctx: ctx, asks: p.asks, bytes: p.bytes, slots: make(chan struct{}, mostAsked), ended: &s.ended}
	srv := sftp.NewRequestServer(m, sftp.Handlers{FileGet: s, FilePut: s, FileCmd: s, FileList: s})
	served := make(chan struct{})
	go func() {
		defer close(served)
		_ = srv.Serve()
	}()
	select {
	case <-served:
	case <-ctx.Done():
	}
	_ = srv.Close()
	j.mu.Lock()
	// A request still running may get as far as noting a file open after
	// this: gone turns it away, so nothing outlives the channel.
	s.gone = true
	cut := j.cutLocked(func(h *handle) bool { return h.s == s })
	j.mu.Unlock()
	for _, h := range cut {
		h.finish(true)
	}
}

// server answers one channel's requests, as pkg/sftp's request server
// asks: its Handlers, all four.
type server struct {
	j *Jail
	p *Party
	// ended says the channel has ended: what the client has open is
	// closed with it, and not by the client.
	ended atomic.Bool
	// gone says what the channel had open has been cut: nothing more is
	// opened for it. Under j.mu.
	gone bool
}

var (
	_ sftp.FileReader           = (*server)(nil)
	_ sftp.OpenFileWriter       = (*server)(nil)
	_ sftp.PosixRenameFileCmder = (*server)(nil)
	_ sftp.LstatFileLister      = (*server)(nil)
	_ sftp.ReadlinkFileLister   = (*server)(nil)
)

// at is where the client's path p leads, as shared now, for a request
// that needs need: the folder and the name in it. A nil folder is the top
// above every folder, which may only be looked at.
func (s *server) at(p string, need May) (*folder, string, error) {
	if !s.p.live() {
		return nil, "", errDenied
	}
	j := s.j
	j.mu.Lock()
	defer j.mu.Unlock()
	if len(j.folders) == 0 {
		return nil, "", errDenied
	}
	single := len(j.folders) == 1 && j.folders[0].name == ""
	name, rel, err := split(p, single, onWindows)
	if err != nil {
		return nil, "", err
	}
	if !single && rel == "" {
		if need > Look {
			return nil, "", errDenied
		}
		return nil, "", nil
	}
	// The name as it was given, and no other: on a system that takes
	// names in any case, its folders are still told apart by exactly
	// what they are called.
	i := slices.IndexFunc(j.folders, func(f *folder) bool { return f.name == name })
	if i < 0 {
		return nil, "", sftp.ErrSSHFxNoSuchFile
	}
	f := j.folders[i]
	if f.may < need {
		return nil, "", errDenied
	}
	return f, rel, nil
}

// inside is at, for a request that cannot be made of the top.
func (s *server) inside(p string, need May) (*folder, string, error) {
	f, rel, err := s.at(p, need)
	if err == nil && f == nil {
		err = errDenied
	}
	return f, rel, err
}

// still reports, as an error, whether h may be used now: it is closed
// once it may not.
func (s *server) still(h *handle) error {
	if !s.p.live() {
		return errDenied
	}
	s.j.mu.Lock()
	defer s.j.mu.Unlock()
	if _, ok := s.j.open[h]; !ok {
		return errDenied
	}
	return nil
}

// newName is the name a client gives as inside is, where it may give it.
func (s *server) newName(p string) (*folder, string, error) {
	f, rel, err := s.inside(p, Change)
	if err != nil {
		return nil, "", err
	}
	if !goodName(path.Base(path.Clean("/" + p))) {
		return nil, "", errBadName
	}
	return f, rel, nil
}

// open notes h opened, and reports whether there is room for it.
func (s *server) open(h *handle) bool {
	if !s.p.live() {
		return false
	}
	j := s.j
	j.mu.Lock()
	defer j.mu.Unlock()
	if s.gone || s.p.handles >= MostHandles || !slices.Contains(j.folders, h.dir) || h.dir.may < h.need {
		return false
	}
	s.p.handles++
	if j.open == nil {
		j.open = map[*handle]struct{}{}
	}
	j.open[h] = struct{}{}
	return true
}

// part notes the part file is the client made at rel, in f.
func (s *server) part(f *folder, rel string, is fs.FileInfo) {
	s.j.mu.Lock()
	defer s.j.mu.Unlock()
	if slices.Contains(s.j.folders, f) {
		if f.parts == nil {
			f.parts = map[string]fs.FileInfo{}
		}
		f.parts[rel] = is
	}
}

// unpart notes that what was at from in f went to to, or with to "" that
// it was removed. A part file the client made goes with it while it is
// still called one, and whatever was at to before is not a part file of
// the client's any more: a file of the host's may be there now.
func (s *server) unpart(f *folder, from, to string) {
	s.j.mu.Lock()
	defer s.j.mu.Unlock()
	is, was := f.parts[from]
	delete(f.parts, from)
	if to == "" {
		return
	}
	delete(f.parts, to)
	if was && IsPart(to) && f.parts != nil {
		f.parts[to] = is
	}
}

// closed notes that h was closed by the client, or with its channel.
func (s *server) closed(h *handle) {
	s.j.mu.Lock()
	defer s.j.mu.Unlock()
	if _, ok := s.j.open[h]; ok {
		delete(s.j.open, h)
		s.p.handles--
	}
}

// tell tells the host of what the client did.
func (s *server) tell(e Event) {
	if s.j.cfg.OnEvent != nil {
		s.j.cfg.OnEvent(e)
	}
}

// report tells the host of what went wrong.
func (s *server) report(err error) {
	if s.j.cfg.Report != nil {
		s.j.cfg.Report(err)
	}
}

// hold opens rel in f with flag for need, as a handle.
//
// Only a file, or a folder for dir, is opened: a pipe, a socket or a
// device could wait for ever as it is opened or read, or do something as
// it is. What is there is asked first, the name opened without waiting,
// and what was opened asked again, in case it was swapped meanwhile.
func (s *server) hold(f *folder, p, rel string, flag int, need May, dir bool) (*handle, error) {
	was, err := f.root.Stat(rel)
	made := errors.Is(err, fs.ErrNotExist) && flag&os.O_CREATE != 0
	switch {
	case made:
	case err != nil:
		return nil, bare(err)
	case !plainKind(was, dir):
		return nil, sftp.ErrSSHFxFailure
	}
	// Cut to nothing only once the file is known to be this one, and its
	// only name: a hard link in the folder may name a file outside it.
	trunc := flag&os.O_TRUNC != 0
	file, err := f.root.OpenFile(rel, flag&^os.O_TRUNC|openNow, 0o666)
	if err != nil {
		return nil, bare(err)
	}
	is, err := file.Stat()
	if err != nil || !plainKind(is, dir) || !made && !os.SameFile(was, is) {
		_ = file.Close()
		return nil, sftp.ErrSSHFxFailure
	}
	if flag&(os.O_WRONLY|os.O_RDWR) != 0 && !dir && links(file, is) > 1 {
		_ = file.Close()
		return nil, errDenied
	}
	if trunc {
		if err := file.Truncate(0); err != nil {
			_ = file.Close()
			return nil, bare(err)
		}
	}
	h := &handle{s: s, f: file, dir: f, path: shown(p), need: need, made: made, trunc: flag&os.O_TRUNC != 0}
	if !s.open(h) {
		_ = file.Close()
		return nil, sftp.ErrSSHFxFailure
	}
	if made && IsPart(rel) {
		s.part(f, rel, is)
	}
	return h, nil
}

// plainKind reports whether info is a file, or a folder for dir.
func plainKind(info fs.FileInfo, dir bool) bool {
	if dir {
		return info.IsDir()
	}
	return info.Mode().IsRegular()
}

// Fileread opens a file to read.
func (s *server) Fileread(r *sftp.Request) (io.ReaderAt, error) {
	f, rel, err := s.inside(r.Filepath, Look)
	if err != nil {
		return nil, err
	}
	h, err := s.hold(f, r.Filepath, rel, os.O_RDONLY, Look, false)
	if err != nil {
		return nil, err
	}
	h.reads = true
	return h, nil
}

// Filewrite opens a file to write.
func (s *server) Filewrite(r *sftp.Request) (io.WriterAt, error) {
	return s.write(r, os.O_WRONLY)
}

// OpenFile opens a file to read and write.
func (s *server) OpenFile(r *sftp.Request) (sftp.WriterAtReaderAt, error) {
	return s.write(r, os.O_RDWR)
}

func (s *server) write(r *sftp.Request, flag int) (*handle, error) {
	// Append is left out: each write says where it goes.
	how := r.Pflags()
	// What may make a file has a name it may make, there already or not.
	name := func(p string) (*folder, string, error) { return s.inside(p, Change) }
	if how.Creat {
		name = s.newName
	}
	f, rel, err := name(r.Filepath)
	if err != nil {
		return nil, err
	}
	if rel == "." {
		return nil, errDenied
	}
	if how.Creat {
		flag |= os.O_CREATE
	}
	if how.Trunc {
		flag |= os.O_TRUNC
	}
	if how.Excl {
		flag |= os.O_EXCL
	}
	h, err := s.hold(f, r.Filepath, rel, flag, Change, false)
	if err != nil {
		return nil, err
	}
	h.reads, h.writes = flag&os.O_RDWR != 0, true
	if h.made || h.trunc {
		h.mark()
	}
	if !IsPart(rel) {
		s.tell(Event{Op: Writing, Path: h.path})
	}
	return h, nil
}

// Filecmd does what changes a name.
func (s *server) Filecmd(r *sftp.Request) error {
	switch r.Method {
	case "Setstat":
		return s.setstat(r)
	case "Rename":
		return s.rename(r, false)
	case "Remove", "Rmdir":
		return s.remove(r, r.Method == "Rmdir")
	case "Mkdir":
		return s.mkdir(r)
	}
	// Links, of either kind, and whatever else there may be.
	return sftp.ErrSSHFxOpUnsupported
}

// PosixRename renames, over a file that has the name already.
func (s *server) PosixRename(r *sftp.Request) error { return s.rename(r, true) }

// setstat sets a file's times, and nothing else: no permissions, which
// could make a file the client wrote one to run, or the folder open to
// every user of the machine; no owner; and no size, which a file has by
// what is written.
func (s *server) setstat(r *sftp.Request) error {
	f, rel, err := s.inside(r.Filepath, Change)
	if err != nil {
		return err
	}
	if rel == "." {
		// A folder shared is the host's: only what is in it changes.
		return errDenied
	}
	what := r.AttrFlags()
	if what.Size || what.UidGid || what.Permissions {
		return sftp.ErrSSHFxOpUnsupported
	}
	if !what.Acmodtime {
		return nil
	}
	at := r.Attributes()
	if err := f.root.Chtimes(rel, time.Unix(int64(at.Atime), 0), time.Unix(int64(at.Mtime), 0)); err != nil {
		return bare(err)
	}
	s.tell(Event{Op: Timed, Path: shown(r.Filepath)})
	return nil
}

// rename renames, and only over nothing unless over says it may. Both
// names are in one folder: nothing is moved from one to another, nor to
// the top or out of it.
func (s *server) rename(r *sftp.Request, over bool) error {
	f, from, err := s.inside(r.Filepath, Change)
	if err != nil {
		return err
	}
	g, to, err := s.newName(r.Target)
	if err != nil {
		return err
	}
	if f != g || from == "." || to == "." {
		return errDenied
	}
	_, err = f.root.Lstat(to)
	there := !errors.Is(err, fs.ErrNotExist)
	if there && !over {
		return sftp.ErrSSHFxFailure
	}
	if err := f.root.Rename(from, to); err != nil {
		return bare(err)
	}
	s.unpart(f, from, to)
	s.tell(Event{Op: Renamed, Path: shown(r.Filepath), To: shown(r.Target), Over: there})
	return nil
}

// remove removes a file, or an empty folder for dir. A link is removed
// itself, and not what it leads to.
func (s *server) remove(r *sftp.Request, dir bool) error {
	f, rel, err := s.inside(r.Filepath, Change)
	if err != nil {
		return err
	}
	if rel == "." {
		return errDenied
	}
	info, err := f.root.Lstat(rel)
	if err != nil {
		return bare(err)
	}
	if info.IsDir() != dir {
		return sftp.ErrSSHFxFailure
	}
	if err := f.root.Remove(rel); err != nil {
		return bare(err)
	}
	s.unpart(f, rel, "")
	s.tell(Event{Op: Removed, Path: shown(r.Filepath), Folder: dir})
	return nil
}

// mkdir creates a folder, with the permissions the machine gives one.
func (s *server) mkdir(r *sftp.Request) error {
	f, rel, err := s.newName(r.Filepath)
	if err != nil {
		return err
	}
	if rel == "." {
		return errDenied
	}
	if err := f.root.Mkdir(rel, 0o777); err != nil {
		return bare(err)
	}
	s.tell(Event{Op: FolderCreated, Path: shown(r.Filepath)})
	return nil
}

// Filelist lists a folder, or says what one name is.
func (s *server) Filelist(r *sftp.Request) (sftp.ListerAt, error) {
	f, rel, err := s.at(r.Filepath, Look)
	if err != nil {
		return nil, err
	}
	switch r.Method {
	case "Stat":
		if f == nil {
			return oneInfo{topInfo{}}, nil
		}
		info, err := f.root.Stat(rel)
		if err != nil {
			return nil, bare(err)
		}
		return oneInfo{s.named(f, rel, info)}, nil
	case "List":
		if f == nil {
			return s.top(), nil
		}
		h, err := s.hold(f, r.Filepath, rel, os.O_RDONLY, Look, true)
		if err != nil {
			return nil, err
		}
		return &dirLister{handle: h, rel: rel}, nil
	}
	return nil, sftp.ErrSSHFxOpUnsupported
}

// named is info of rel in f as the client is told it: a folder at the top
// by the name it has there, not on this machine.
func (s *server) named(f *folder, rel string, info fs.FileInfo) fs.FileInfo {
	if rel == "." && f.name != "" {
		return namedInfo{bareInfo{info}, f.name}
	}
	return bareInfo{info}
}

// top lists the folders at the top, as they are shared now.
func (s *server) top() sftp.ListerAt {
	s.j.mu.Lock()
	folders := slices.Clone(s.j.folders)
	s.j.mu.Unlock()
	var ls listed
	for _, f := range folders {
		if info, err := f.root.Stat("."); err == nil {
			ls = append(ls, namedInfo{bareInfo{info}, f.name})
		}
	}
	return ls
}

// Lstat says what one name is, a link as itself.
func (s *server) Lstat(r *sftp.Request) (sftp.ListerAt, error) {
	f, rel, err := s.at(r.Filepath, Look)
	if err != nil {
		return nil, err
	}
	if f == nil {
		return oneInfo{topInfo{}}, nil
	}
	info, err := f.root.Lstat(rel)
	if err != nil {
		return nil, bare(err)
	}
	return oneInfo{s.named(f, rel, info)}, nil
}

// Readlink says where a link leads, where that is a place in the folder
// the link names from where it stands. Any other is the host's own, and
// may name its folders, its user or its drives: such a link reads as not
// there.
func (s *server) Readlink(p string) (string, error) {
	f, rel, err := s.inside(p, Look)
	if err != nil {
		return "", err
	}
	to, err := f.root.Readlink(rel)
	if err != nil {
		return "", bare(err)
	}
	if !leadsDown(to) {
		return "", sftp.ErrSSHFxNoSuchFile
	}
	return filepath.ToSlash(to), nil
}

// leadsDown reports whether a link's target goes down from where the
// link stands, and nowhere else: not absolute, not on a drive, and with
// no ".." anywhere. Where the link stands may be other than the client's
// path to it says, through a folder that is a link itself, so up from it
// may be anywhere.
func leadsDown(to string) bool {
	slashed := strings.ReplaceAll(to, `\`, "/")
	if to == "" || filepath.IsAbs(to) || filepath.VolumeName(to) != "" || path.IsAbs(slashed) ||
		strings.Contains(to, ":") {
		return false
	}
	for part := range strings.SplitSeq(slashed, "/") {
		if part == ".." {
			return false
		}
	}
	return true
}

// bare is err as the client is told it: its kind, and none of the host's
// own words, which may name its paths.
func bare(err error) error {
	switch {
	case err == nil:
		return nil
	case errors.Is(err, io.EOF):
		return io.EOF
	case errors.Is(err, fs.ErrNotExist):
		return sftp.ErrSSHFxNoSuchFile
	case errors.Is(err, fs.ErrPermission):
		return errDenied
	case errors.Is(err, sftp.ErrSSHFxOpUnsupported):
		return sftp.ErrSSHFxOpUnsupported
	}
	return sftp.ErrSSHFxFailure
}

// bareInfo is what the client is told of a file: no more than its name,
// size, kind, permissions and time, and not the owner's numbers on the
// host. A link has no size: its own is the length of where it leads.
type bareInfo struct{ fs.FileInfo }

func (bareInfo) Sys() any { return nil }

func (b bareInfo) Size() int64 {
	if b.Mode()&fs.ModeSymlink != 0 {
		return 0
	}
	return b.FileInfo.Size()
}

// namedInfo is a folder at the top, by the name it has there.
type namedInfo struct {
	bareInfo
	name string
}

func (n namedInfo) Name() string { return n.name }

// topInfo is the top above every folder: a folder nobody may change.
type topInfo struct{}

func (topInfo) Name() string       { return "/" }
func (topInfo) Size() int64        { return 0 }
func (topInfo) Mode() fs.FileMode  { return fs.ModeDir | 0o555 }
func (topInfo) ModTime() time.Time { return time.Time{} }
func (topInfo) IsDir() bool        { return true }
func (topInfo) Sys() any           { return nil }

// oneInfo lists one name.
type oneInfo struct{ info fs.FileInfo }

func (o oneInfo) ListAt(ls []os.FileInfo, at int64) (int, error) {
	if at > 0 || len(ls) == 0 {
		return 0, io.EOF
	}
	ls[0] = o.info
	return 1, io.EOF
}

// listed lists names held already.
type listed []fs.FileInfo

func (l listed) ListAt(ls []os.FileInfo, at int64) (int, error) {
	if at >= int64(len(l)) {
		return 0, io.EOF
	}
	n := copy(ls, l[at:])
	if at+int64(n) >= int64(len(l)) {
		return n, io.EOF
	}
	return n, nil
}

// handle is a file or a folder the client has open.
type handle struct {
	s *server
	f *os.File
	// dir is the folder it is in, path the client's name for it, and
	// need what it was opened for.
	dir  *folder
	path string
	need May
	// made says it was created, trunc that it was emptied, and reads and
	// writes what it was opened to do.
	made, trunc, reads, writes bool
	read, wrote                atomic.Int64

	marking, closing sync.Once

	// listing guards a folder's file while a list of it is read: an
	// os.File read as a folder may not be closed in the middle of it, so
	// a close that comes then is left to the list to do as it finishes.
	listing          sync.Mutex
	busy, shut, late bool
}

// shutFile closes the file, or, while a list of its folder is read, has
// the list close it as it finishes.
func (h *handle) shutFile() {
	h.listing.Lock()
	defer h.listing.Unlock()
	if h.shut {
		return
	}
	if h.busy {
		h.late = true
		return
	}
	h.shut = true
	_ = h.f.Close()
}

// mark marks a file the client wrote as come from the internet, where the
// system has such a mark: see markFromWeb.
func (h *handle) mark() {
	h.marking.Do(func() {
		if err := markFromWeb(h.f); err != nil {
			h.s.report(fmt.Errorf("a file written from afar, %q, could not be marked as from the internet: %w", h.path, err))
		}
	})
}

// ReadAt reads, while the file may be read.
func (h *handle) ReadAt(p []byte, off int64) (int, error) {
	if !h.reads {
		return 0, errDenied
	}
	if err := h.s.still(h); err != nil {
		return 0, err
	}
	n, err := h.f.ReadAt(p, off)
	h.read.Add(int64(n))
	return n, bare(err)
}

// WriteAt writes, while the file may be written.
func (h *handle) WriteAt(p []byte, off int64) (int, error) {
	if !h.writes {
		return 0, errDenied
	}
	if err := h.s.still(h); err != nil {
		return 0, err
	}
	h.mark()
	n, err := h.f.WriteAt(p, off)
	h.wrote.Add(int64(n))
	return n, bare(err)
}

// cut closes the file under the client, which is told so as it uses it.
// Only what is in a call already goes on.
func (h *handle) cut() { h.shutFile() }

// Close closes it, as the client asks or its channel ends, and tells the
// host what was done with it.
func (h *handle) Close() error {
	h.finish(h.s.ended.Load())
	return nil
}

// finish closes it, and tells the host what was done with it, and with
// left that the client never closed it: its channel or the jail ended.
func (h *handle) finish(left bool) {
	h.closing.Do(func() {
		h.s.closed(h)
		h.shutFile()
		e := Event{Path: h.path, Read: h.read.Load(), Wrote: h.wrote.Load(), LeftOpen: left}
		switch {
		case h.writes && (h.made || h.trunc):
			e.Op = Uploaded
		case h.writes && e.Wrote > 0:
			e.Op = Changed
		case e.Read > 0:
			e.Op = Downloaded
		default:
			return
		}
		h.s.tell(e)
	})
}

// dirLister lists a folder it has open, as it is read: a folder of any
// size is held a hundred names at a time.
type dirLister struct {
	*handle
	rel string
	at  int64
}

// ListAt lists the next names, which is all a client is given: the
// request server asks for them in turn.
func (d *dirLister) ListAt(ls []os.FileInfo, at int64) (int, error) {
	if err := d.s.still(d.handle); err != nil {
		return 0, err
	}
	if at != d.at {
		return 0, sftp.ErrSSHFxFailure
	}
	names, err := d.readNames(len(ls))
	n := 0
	for _, name := range names {
		// Through the root, and not by the folder's own path, which may be
		// a link to elsewhere by now.
		info, err := d.dir.root.Lstat(filepath.Join(d.rel, name))
		if err != nil {
			continue
		}
		ls[n] = bareInfo{info}
		n++
	}
	d.at += int64(n)
	if err != nil {
		return n, bare(err)
	}
	return n, nil
}

// readNames reads the next n names of the folder, unless it has been
// closed: one closed meanwhile is closed as the read finishes.
func (d *dirLister) readNames(n int) ([]string, error) {
	h := d.handle
	h.listing.Lock()
	if h.shut || h.late {
		h.listing.Unlock()
		return nil, errDenied
	}
	h.busy = true
	h.listing.Unlock()
	names, err := h.f.Readdirnames(n)
	h.listing.Lock()
	h.busy = false
	if h.late {
		h.late, h.shut = false, true
		_ = h.f.Close()
	}
	h.listing.Unlock()
	return names, err
}

// metered is a channel, read no faster than its limits, with no more than
// mostAsked requests unanswered: SFTP answers each request once, so one is
// free again as each answer is written. Both ways it counts by the length
// each packet begins with.
type metered struct {
	rw    io.ReadWriteCloser
	ctx   context.Context
	asks  *ratelimit.Limit
	bytes *ratelimit.Limit
	slots chan struct{}
	// ended is set once nothing more is read.
	ended *atomic.Bool

	// in and out are where each way is in its packets.
	in, out packetAt
}

// packetAt is how far one way is through a packet: its length read so far,
// and then what is left of its body.
type packetAt struct {
	head [4]byte
	got  int
	left uint32
}

// starts reports whether a packet begins here.
func (p *packetAt) starts() bool { return p.got == 0 && p.left == 0 }

// step takes b, which goes past, and reports how many packets ended in it.
// It returns how much of b belongs to what it was at, the rest for the
// next call.
func (p *packetAt) step(b []byte) (used int, ended bool) {
	if p.got < len(p.head) {
		used = copy(p.head[p.got:], b)
		p.got += used
		if p.got == len(p.head) {
			p.left = uint32(p.head[0])<<24 | uint32(p.head[1])<<16 | uint32(p.head[2])<<8 | uint32(p.head[3])
			if p.left == 0 {
				p.got = 0
				return used, true
			}
		}
		return used, false
	}
	n := min(uint32(len(b)), p.left)
	p.left -= n
	if p.left == 0 {
		p.got = 0
		return int(n), true
	}
	return int(n), false
}

func (m *metered) Read(b []byte) (int, error) {
	if m.in.starts() {
		select {
		case m.slots <- struct{}{}:
		case <-m.ctx.Done():
			m.ended.Store(true)
			return 0, io.EOF
		}
		m.asks.Wait(m.ctx, 1)
	}
	// No further than this packet's end, so the next is waited for.
	if m.in.got < len(m.in.head) {
		b = b[:min(len(b), len(m.in.head)-m.in.got)]
	} else {
		b = b[:min(uint32(len(b)), m.in.left)]
	}
	n, err := m.rw.Read(b)
	if err != nil {
		m.ended.Store(true)
	}
	for rest := b[:n]; len(rest) > 0; {
		used, _ := m.in.step(rest)
		rest = rest[used:]
	}
	m.bytes.Wait(m.ctx, float64(n))
	return n, err
}

func (m *metered) Write(b []byte) (int, error) {
	n, err := m.rw.Write(b)
	for rest := b[:n]; len(rest) > 0; {
		used, ended := m.out.step(rest)
		rest = rest[used:]
		if ended {
			select {
			case <-m.slots:
			default:
			}
		}
	}
	return n, err
}

func (m *metered) Close() error { return m.rw.Close() }
