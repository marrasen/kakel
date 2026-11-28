package guest

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"github.com/pkg/sftp"
	"golang.org/x/crypto/ssh"
	"golang.org/x/text/unicode/norm"
)

// The share's folder, as its guest reaches it: SFTP, on a channel of its
// own, to a server of the share's that knows nothing but that one folder.
//
// Every name is looked up through an os.Root on the folder, so no path,
// "..", absolute path or link leads above it, however the folder changes
// as it is looked up. What a guest may do is asked again for every
// request: the folder and FilesMay as they are then, not as they were when
// a file was opened. A file opened for more than is allowed now, or in a
// folder shared no more, is closed under the guest, which is told it
// failed.
//
// What is not here is refused: links of either kind, owners, permissions,
// sizes set but by writing, and every extension but posix-rename, which
// the file manager renames with.

// FilesMay is what a guest may do with the share's folder.
type FilesMay uint8

const (
	// FilesNone shares no files. The channel is refused, and on one opened
	// before, every request.
	FilesNone FilesMay = iota
	// FilesLook lists folders and reads files.
	FilesLook
	// FilesChange also creates, writes, renames and removes, and sets the
	// times a file has.
	FilesChange
)

// What one connection may have of the folder, so a guest can keep this
// machine no busier than somebody copying files would.
const (
	// filesAtOnce is how many files channels may be open at once.
	filesAtOnce = 2

	// mostHandles is how many files and folders may be open at once, of
	// all its channels.
	mostHandles = 64

	// mostAsked is how many requests on a channel may wait for their
	// answer. Each is at most sftpMost, so what the host holds of a
	// channel is a few megabytes, whatever the guest sends.
	mostAsked = 32
	sftpMost  = 256 << 10

	// Requests, and bytes of them, read from the guest: a request reads
	// at most 32 KB, so this is some 16 MB a second down and 8 MB up. Past
	// it the guest is read slower.
	fileAsksBurst, fileAsksRate   = 512, 512
	fileBytesBurst, fileBytesRate = 8 << 20, 8 << 20
)

// ErrNoFiles is a host that shares no files, or none now.
var ErrNoFiles = errors.New("no files are shared")

// FileOp is what a guest did in the share's folder.
type FileOp uint8

const (
	// FileDownloaded is a file read, which the guest may have saved or only
	// looked at: the host can't tell. FileUploaded is one made or emptied and
	// written, FileChanged one written that was there, FileRenamed one
	// moved, FileRemoved one removed, and FolderCreated a folder made.
	FileDownloaded FileOp = iota + 1
	FileUploaded
	FileRenamed
	FileRemoved
	FolderCreated
	FileChanged
	// FileTimed is a file or a folder whose times were set.
	FileTimed
	// FileWriting is a file opened to be written, told as it is opened:
	// what it is is told once it is closed, and a file never closed is
	// written to all the same. A part file is not told of as it is
	// opened: its upload is told as it is renamed to its own name.
	FileWriting
)

// FileEvent is one thing a guest did in the share's folder, for the
// Window Log. The paths are the guest's own, from the top of the folder,
// with slashes, and To is where a file was renamed to. They are names as
// the guest wrote them, to be made plain where they are shown.
//
// A file is told as it is closed, by what was done with it: written to,
// it is FileUploaded or FileChanged, whatever was read of it as well, and
// read only, FileDownloaded.
type FileEvent struct {
	Op       FileOp
	Path, To string
	// Folder says what was removed is a folder, and Over that a file
	// renamed took the place of one that was there.
	Folder, Over bool
	// Read and Wrote are how much of a file was read and written.
	Read, Wrote int64
	// LeftOpen says the guest never closed the file: it was closed as its
	// channel, or the share, ended.
	LeftOpen bool
}

// filesState is the folder shared and what may be done in it, of h.mu.
type filesState struct {
	dir  string
	root *os.Root
	// is is the folder root was opened on, to know it from another put
	// in its place under the same name.
	is  fs.FileInfo
	may FilesMay
	// gen counts the roots opened, so a file knows its folder is shared no
	// more.
	gen uint64
	// open are the files and folders open, of every connection.
	open map[*fileHandle]struct{}
	// parts are the part files the guest made in the folder and has not
	// renamed or removed, by their names in it, each with the file it
	// made: what a copy that stopped short leaves, which goes as the
	// folder is shared no more.
	parts map[string]fs.FileInfo
}

// isPart reports whether rel names a part file, as gunim's file manager
// writes a copy through one: .files-<number>.part.
func isPart(rel string) bool {
	name := filepath.Base(rel)
	return strings.HasPrefix(name, ".files-") && strings.HasSuffix(name, ".part")
}

// IsPartFile reports whether a guest's path names a part file, which
// gunim's file manager writes an upload through before it renames it to
// its own name.
func IsPartFile(p string) bool { return isPart(p) }

// sweepParts removes from root the part files of parts the guest left,
// as the folder is shared no more: each only where it is the very file
// the guest made, and not one the host put there since, or renamed there.
// One the host wrote into in place, the same file still, goes all the
// same: a part file is the guest's copy, which the host has no use for.
func sweepParts(root *os.Root, parts map[string]fs.FileInfo) {
	for rel, made := range parts {
		if info, err := root.Lstat(rel); err == nil && info.Mode().IsRegular() && isPart(rel) && os.SameFile(made, info) {
			_ = root.Remove(rel)
		}
	}
}

// SetFiles sets the folder a guest reaches, and what it may do there. An
// empty dir, or FilesNone, shares no files. Once it has returned, no
// request is begun that may does not allow, and nothing is begun in the
// folder before: every file that was open for more, or in another folder,
// is closed, and the guest is told so as it uses it. The error is a folder
// that could not be opened, and no files are shared then.
//
// It does not wait for the guest: a request already under way finishes,
// and nothing else does.
func (h *Host) SetFiles(dir string, may FilesMay) error {
	if dir == "" {
		may = FilesNone
	}
	h.filesMu.Lock()
	defer h.filesMu.Unlock()
	h.mu.Lock()
	open := may != FilesNone && (h.files.root == nil || dir != h.files.dir)
	is := h.files.is
	h.mu.Unlock()
	if !open && may != FilesNone {
		// The same name, and maybe another folder by now.
		now, err := os.Stat(dir)
		open = err != nil || is == nil || !os.SameFile(is, now)
	}
	var root *os.Root
	var err error
	if open {
		if root, err = os.OpenRoot(dir); err == nil {
			if is, err = root.Stat("."); err != nil {
				_ = root.Close()
				root = nil
			}
		}
		if err != nil {
			dir, may = "", FilesNone
		}
	}

	h.mu.Lock()
	if h.phase == PhaseOver {
		h.mu.Unlock()
		if root != nil {
			_ = root.Close()
		}
		return err
	}
	var shut *os.Root
	var parts map[string]fs.FileInfo
	switch {
	case root != nil:
		shut, h.files.root, h.files.is = h.files.root, root, is
		parts, h.files.parts = h.files.parts, nil
		h.files.gen++
	case may == FilesNone && h.files.root != nil:
		shut, h.files.root, h.files.is = h.files.root, nil, nil
		parts, h.files.parts = h.files.parts, nil
		h.files.gen++
	}
	h.files.dir, h.files.may = dir, may
	cut := h.cutLocked(func(f *fileHandle) bool { return f.gen != h.files.gen || f.need > may })
	h.mu.Unlock()
	for _, f := range cut {
		f.cut()
	}
	if shut != nil {
		sweepParts(shut, parts)
		_ = shut.Close()
	}
	return err
}

// cutLocked takes the files which says off those open, for the caller to
// close once it has let go of h.mu.
func (h *Host) cutLocked(which func(*fileHandle) bool) []*fileHandle {
	var cut []*fileHandle
	for f := range h.files.open {
		if which(f) {
			delete(h.files.open, f)
			cut = append(cut, f)
		}
	}
	return cut
}

// endFiles shares no more files, as the share ends.
func (h *Host) endFiles() {
	h.mu.Lock()
	root, parts := h.files.root, h.files.parts
	h.files = filesState{}
	cut := h.cutLocked(func(*fileHandle) bool { return true })
	h.mu.Unlock()
	for _, f := range cut {
		f.finish(true)
	}
	if root != nil {
		sweepParts(root, parts)
		_ = root.Close()
	}
}

// filesServer answers one channel's requests, as pkg/sftp's request
// server asks: its Handlers, all four.
type filesServer struct {
	c *hostConn
	// ended says the channel has ended: what the guest has open is closed
	// with it, and not by the guest.
	ended atomic.Bool
}

var (
	_ sftp.FileReader           = (*filesServer)(nil)
	_ sftp.OpenFileWriter       = (*filesServer)(nil)
	_ sftp.PosixRenameFileCmder = (*filesServer)(nil)
	_ sftp.LstatFileLister      = (*filesServer)(nil)
	_ sftp.ReadlinkFileLister   = (*filesServer)(nil)
)

// errDenied is a request that what the guest may do does not allow, or a
// name it may not have.
var errDenied = sftp.ErrSSHFxPermissionDenied

// now is the folder, as it is shared now, for a request that needs need.
func (s *filesServer) now(need FilesMay) (*os.Root, uint64, error) {
	h := s.c.h
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.phase != PhaseIn || h.cur != s.c || h.files.root == nil || h.files.may < need {
		return nil, 0, errDenied
	}
	return h.files.root, h.files.gen, nil
}

// still reports, as an error, whether f may be used now: it is closed
// once it may not.
func (s *filesServer) still(f *fileHandle) error {
	h := s.c.h
	h.mu.Lock()
	defer h.mu.Unlock()
	if _, ok := h.files.open[f]; !ok || h.phase != PhaseIn || h.cur != s.c {
		return errDenied
	}
	return nil
}

// errBadName refuses a name a guest gives that could hide what it is.
var errBadName = errors.New("name not allowed")

// goodName reports whether name may be given to a file or a folder the
// guest makes: none that could show the host something else than it is,
// as invoice<right-to-left>fdp.exe reads as invoicexe.pdf. It is a name
// plain leaves as it is: no control characters, which a terminal or a
// log takes as orders; nothing that is not seen, or turns text round; no
// more than two marks on a letter; no space but the plain one, and that
// neither first, last, nor two together, so no run of them pushes the
// end of a name out of sight. Nor does it end in a dot, which Windows
// takes off, and it is written in Unicode's one composed way (NFC), so
// no two names that look the same are two files.
func goodName(name string) bool {
	return utf8.ValidString(name) && name == plain(name, utf8.RuneCountInString(name)) &&
		!strings.HasSuffix(name, ".") && norm.NFC.IsNormalString(name)
}

// newName is the name a guest gives as local is, where it may give it.
func newName(p string) (string, error) {
	rel, err := local(p)
	if err != nil {
		return "", err
	}
	if !goodName(path.Base(path.Clean("/" + p))) {
		return "", errBadName
	}
	return rel, nil
}

// local is a guest's path as a name inside the folder: "." for the top.
// The request server has made it whole and clean, so no ".." is left that
// leads above the top, and os.Root refuses whatever else would.
func local(p string) (string, error) {
	rel := strings.TrimPrefix(path.Clean("/"+p), "/")
	if rel == "" {
		return ".", nil
	}
	// A drive, or a separator the guest's slashes are not.
	if runtime.GOOS == "windows" && strings.ContainsAny(rel, `\:`) {
		return "", errDenied
	}
	return filepath.FromSlash(rel), nil
}

// shown is a guest's path as it is told of: whole, from the top.
func shown(p string) string { return path.Clean("/" + p) }

// open notes a file or folder opened for need, and reports whether there is
// room for it.
func (s *filesServer) open(f *fileHandle) bool {
	h := s.c.h
	h.mu.Lock()
	defer h.mu.Unlock()
	if s.c.handles >= mostHandles || h.files.gen != f.gen || h.files.root == nil || h.files.may < f.need ||
		h.phase != PhaseIn || h.cur != s.c {
		return false
	}
	s.c.handles++
	if h.files.open == nil {
		h.files.open = map[*fileHandle]struct{}{}
	}
	h.files.open[f] = struct{}{}
	return true
}

// part notes the part file is the guest made at rel, in the folder of
// gen.
func (s *filesServer) part(rel string, gen uint64, is fs.FileInfo) {
	h := s.c.h
	h.mu.Lock()
	defer h.mu.Unlock()
	if gen == h.files.gen {
		if h.files.parts == nil {
			h.files.parts = map[string]fs.FileInfo{}
		}
		h.files.parts[rel] = is
	}
}

// unpart notes that what was at from went to to, or with to "" that it
// was removed. A part file the guest made goes with it while it is still
// called one, and whatever was at to before is not a part file of the
// guest's any more: a file of the host's may be there now.
func (s *filesServer) unpart(from, to string) {
	h := s.c.h
	h.mu.Lock()
	defer h.mu.Unlock()
	is, was := h.files.parts[from]
	delete(h.files.parts, from)
	if to == "" {
		return
	}
	delete(h.files.parts, to)
	if was && isPart(to) {
		h.files.parts[to] = is
	}
}

// closed notes that f was closed by the guest, or with its channel.
func (s *filesServer) closed(f *fileHandle) {
	h := s.c.h
	h.mu.Lock()
	defer h.mu.Unlock()
	s.c.handles--
	delete(h.files.open, f)
}

// tell tells the host of what the guest did.
func (s *filesServer) tell(e FileEvent) {
	if s.c.h.cfg.OnFiles != nil {
		s.c.h.cfg.OnFiles(e)
	}
}

// hold opens the file of rel in root with flag for need, as a handle.
//
// Only a file, or a folder for dir, is opened: a pipe, a socket or a
// device could wait for ever as it is opened or read, or do something as
// it is. What is there is asked first, the name opened without waiting,
// and what was opened asked again, in case it was swapped meanwhile.
func (s *filesServer) hold(root *os.Root, gen uint64, p, rel string, flag int, need FilesMay, dir bool) (*fileHandle, error) {
	was, err := root.Stat(rel)
	made := errors.Is(err, fs.ErrNotExist) && flag&os.O_CREATE != 0
	switch {
	case made:
	case err != nil:
		return nil, bare(err)
	case !plainKind(was, dir):
		return nil, sftp.ErrSSHFxFailure
	}
	file, err := root.OpenFile(rel, flag|openNow, 0o666)
	if err != nil {
		return nil, bare(err)
	}
	is, err := file.Stat()
	if err != nil || !plainKind(is, dir) || !made && !os.SameFile(was, is) {
		_ = file.Close()
		return nil, sftp.ErrSSHFxFailure
	}
	f := &fileHandle{s: s, f: file, path: shown(p), need: need, gen: gen, made: made, trunc: flag&os.O_TRUNC != 0}
	if !s.open(f) {
		_ = file.Close()
		return nil, sftp.ErrSSHFxFailure
	}
	if made && isPart(rel) {
		s.part(rel, gen, is)
	}
	return f, nil
}

// plainKind reports whether info is a file, or a folder for dir.
func plainKind(info fs.FileInfo, dir bool) bool {
	if dir {
		return info.IsDir()
	}
	return info.Mode().IsRegular()
}

// Fileread opens a file to read.
func (s *filesServer) Fileread(r *sftp.Request) (io.ReaderAt, error) {
	root, gen, err := s.now(FilesLook)
	if err != nil {
		return nil, err
	}
	rel, err := local(r.Filepath)
	if err != nil {
		return nil, err
	}
	f, err := s.hold(root, gen, r.Filepath, rel, os.O_RDONLY, FilesLook, false)
	if err != nil {
		return nil, err
	}
	f.reads = true
	return f, nil
}

// Filewrite opens a file to write.
func (s *filesServer) Filewrite(r *sftp.Request) (io.WriterAt, error) {
	return s.write(r, os.O_WRONLY)
}

// OpenFile opens a file to read and write.
func (s *filesServer) OpenFile(r *sftp.Request) (sftp.WriterAtReaderAt, error) {
	return s.write(r, os.O_RDWR)
}

func (s *filesServer) write(r *sftp.Request, flag int) (*fileHandle, error) {
	root, gen, err := s.now(FilesChange)
	if err != nil {
		return nil, err
	}
	// Append is left out: each write says where it goes.
	how := r.Pflags()
	// What may make a file has a name it may make, there already or not.
	name := local
	if how.Creat {
		name = newName
	}
	rel, err := name(r.Filepath)
	if err != nil {
		return nil, err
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
	f, err := s.hold(root, gen, r.Filepath, rel, flag, FilesChange, false)
	if err != nil {
		return nil, err
	}
	f.reads, f.writes = flag&os.O_RDWR != 0, true
	if f.made || f.trunc {
		f.mark()
	}
	if !isPart(rel) {
		s.tell(FileEvent{Op: FileWriting, Path: f.path})
	}
	return f, nil
}

// Filecmd does what changes a name.
func (s *filesServer) Filecmd(r *sftp.Request) error {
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
func (s *filesServer) PosixRename(r *sftp.Request) error { return s.rename(r, true) }

// setstat sets a file's times, and nothing else: no permissions, which
// could make a file the guest wrote one to run, or the folder open to
// every user of the machine; no owner; and no size, which a file has by
// what is written.
func (s *filesServer) setstat(r *sftp.Request) error {
	root, _, err := s.now(FilesChange)
	if err != nil {
		return err
	}
	rel, err := local(r.Filepath)
	if err != nil {
		return err
	}
	what := r.AttrFlags()
	if what.Size || what.UidGid || what.Permissions {
		return sftp.ErrSSHFxOpUnsupported
	}
	if !what.Acmodtime {
		return nil
	}
	at := r.Attributes()
	if err := root.Chtimes(rel, time.Unix(int64(at.Atime), 0), time.Unix(int64(at.Mtime), 0)); err != nil {
		return bare(err)
	}
	s.tell(FileEvent{Op: FileTimed, Path: shown(r.Filepath)})
	return nil
}

// rename renames, and only over nothing unless over says it may.
func (s *filesServer) rename(r *sftp.Request, over bool) error {
	root, _, err := s.now(FilesChange)
	if err != nil {
		return err
	}
	from, err := local(r.Filepath)
	if err != nil {
		return err
	}
	to, err := newName(r.Target)
	if err != nil {
		return err
	}
	if from == "." || to == "." {
		return errDenied
	}
	_, err = root.Lstat(to)
	there := !errors.Is(err, fs.ErrNotExist)
	if there && !over {
		return sftp.ErrSSHFxFailure
	}
	if err := root.Rename(from, to); err != nil {
		return bare(err)
	}
	s.unpart(from, to)
	s.tell(FileEvent{Op: FileRenamed, Path: shown(r.Filepath), To: shown(r.Target), Over: there})
	return nil
}

// remove removes a file, or an empty folder for dir. A link is removed
// itself, and not what it leads to.
func (s *filesServer) remove(r *sftp.Request, dir bool) error {
	root, _, err := s.now(FilesChange)
	if err != nil {
		return err
	}
	rel, err := local(r.Filepath)
	if err != nil {
		return err
	}
	if rel == "." {
		return errDenied
	}
	info, err := root.Lstat(rel)
	if err != nil {
		return bare(err)
	}
	if info.IsDir() != dir {
		return sftp.ErrSSHFxFailure
	}
	if err := root.Remove(rel); err != nil {
		return bare(err)
	}
	s.unpart(rel, "")
	s.tell(FileEvent{Op: FileRemoved, Path: shown(r.Filepath), Folder: dir})
	return nil
}

// mkdir creates a folder, with the permissions the machine gives one.
func (s *filesServer) mkdir(r *sftp.Request) error {
	root, _, err := s.now(FilesChange)
	if err != nil {
		return err
	}
	rel, err := newName(r.Filepath)
	if err != nil {
		return err
	}
	if err := root.Mkdir(rel, 0o777); err != nil {
		return bare(err)
	}
	s.tell(FileEvent{Op: FolderCreated, Path: shown(r.Filepath)})
	return nil
}

// Filelist lists a folder, or says what one name is.
func (s *filesServer) Filelist(r *sftp.Request) (sftp.ListerAt, error) {
	root, gen, err := s.now(FilesLook)
	if err != nil {
		return nil, err
	}
	rel, err := local(r.Filepath)
	if err != nil {
		return nil, err
	}
	switch r.Method {
	case "Stat":
		info, err := root.Stat(rel)
		if err != nil {
			return nil, bare(err)
		}
		return oneInfo{bareInfo{info}}, nil
	case "List":
		f, err := s.hold(root, gen, r.Filepath, rel, os.O_RDONLY, FilesLook, true)
		if err != nil {
			return nil, err
		}
		return &dirLister{fileHandle: f, root: root, rel: rel}, nil
	}
	return nil, sftp.ErrSSHFxOpUnsupported
}

// Lstat says what one name is, a link as itself.
func (s *filesServer) Lstat(r *sftp.Request) (sftp.ListerAt, error) {
	root, _, err := s.now(FilesLook)
	if err != nil {
		return nil, err
	}
	rel, err := local(r.Filepath)
	if err != nil {
		return nil, err
	}
	info, err := root.Lstat(rel)
	if err != nil {
		return nil, bare(err)
	}
	return oneInfo{bareInfo{info}}, nil
}

// Readlink says where a link leads, where that is a place in the folder
// the link names from where it stands. Any other is the host's own, and
// may name its folders, its user or its drives: such a link reads as not
// there.
func (s *filesServer) Readlink(p string) (string, error) {
	root, _, err := s.now(FilesLook)
	if err != nil {
		return "", err
	}
	rel, err := local(p)
	if err != nil {
		return "", err
	}
	to, err := root.Readlink(rel)
	if err != nil {
		return "", bare(err)
	}
	to = filepath.ToSlash(to)
	if filepath.IsAbs(to) || filepath.VolumeName(to) != "" || path.IsAbs(to) || climbs(to) {
		return "", sftp.ErrSSHFxNoSuchFile
	}
	return to, nil
}

// climbs reports whether a link's words go up a folder anywhere. Where
// the link stands may be other than the guest's path to it says, through
// a folder that is a link itself, so up from it may be anywhere: only a
// target that goes down from it is surely inside.
func climbs(to string) bool {
	for part := range strings.SplitSeq(to, "/") {
		if part == ".." {
			return true
		}
	}
	return false
}

// bare is err as the guest is told it: its kind, and none of the host's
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

// bareInfo is what the guest is told of a file: no more than its name,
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

// oneInfo lists one name.
type oneInfo struct{ info fs.FileInfo }

func (o oneInfo) ListAt(ls []os.FileInfo, at int64) (int, error) {
	if at > 0 || len(ls) == 0 {
		return 0, io.EOF
	}
	ls[0] = o.info
	return 1, io.EOF
}

// fileHandle is a file or a folder the guest has open.
type fileHandle struct {
	s *filesServer
	f *os.File
	// path is the guest's name for it, need what it was opened for, and
	// gen the folder's.
	path string
	need FilesMay
	gen  uint64
	// made says it was created, trunc that it was emptied, and reads and
	// writes what it was opened to do.
	made, trunc, reads, writes bool
	read, wrote                atomic.Int64

	marking, closing sync.Once
}

// mark marks a file the guest wrote as come from the internet, where the
// system has such a mark: see markFromWeb.
func (f *fileHandle) mark() {
	f.marking.Do(func() {
		if err := markFromWeb(f.f); err != nil {
			f.s.c.h.report(fmt.Errorf("a file the guest wrote, %s, could not be marked as from the internet: %w", fmt.Sprintf("%q", f.path), err))
		}
	})
}

// ReadAt reads, while the file may be read.
func (f *fileHandle) ReadAt(p []byte, off int64) (int, error) {
	if !f.reads {
		return 0, errDenied
	}
	if err := f.s.still(f); err != nil {
		return 0, err
	}
	n, err := f.f.ReadAt(p, off)
	f.read.Add(int64(n))
	return n, bare(err)
}

// WriteAt writes, while the file may be written.
func (f *fileHandle) WriteAt(p []byte, off int64) (int, error) {
	if !f.writes {
		return 0, errDenied
	}
	if err := f.s.still(f); err != nil {
		return 0, err
	}
	f.mark()
	n, err := f.f.WriteAt(p, off)
	f.wrote.Add(int64(n))
	return n, bare(err)
}

// cut closes the file under the guest, which is told so as it uses it.
// Only what is in a call already goes on.
func (f *fileHandle) cut() { _ = f.f.Close() }

// Close closes it, as the guest asks or its channel ends, and tells the
// host what was done with it.
func (f *fileHandle) Close() error {
	f.finish(f.s.ended.Load())
	return nil
}

// finish closes it, and tells the host what was done with it, and with
// left that the guest never closed it: its channel or the share ended.
func (f *fileHandle) finish(left bool) {
	f.closing.Do(func() {
		f.s.closed(f)
		_ = f.f.Close()
		e := FileEvent{Path: f.path, Read: f.read.Load(), Wrote: f.wrote.Load(), LeftOpen: left}
		switch {
		case f.writes && (f.made || f.trunc):
			e.Op = FileUploaded
		case f.writes && e.Wrote > 0:
			e.Op = FileChanged
		case e.Read > 0:
			e.Op = FileDownloaded
		default:
			return
		}
		f.s.tell(e)
	})
}

// dirLister lists a folder it has open, as it is read: a folder of any
// size is held a hundred names at a time.
type dirLister struct {
	*fileHandle
	root *os.Root
	rel  string
	at   int64
}

// ListAt lists the next names, which is all a guest is given: the request
// server asks for them in turn.
func (d *dirLister) ListAt(ls []os.FileInfo, at int64) (int, error) {
	if err := d.s.still(d.fileHandle); err != nil {
		return 0, err
	}
	if at != d.at {
		return 0, sftp.ErrSSHFxFailure
	}
	names, err := d.f.Readdirnames(len(ls))
	n := 0
	for _, name := range names {
		// Through the root, and not by the folder's own path, which may be
		// a link to elsewhere by now.
		info, err := d.root.Lstat(filepath.Join(d.rel, name))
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

// files serves one channel to the folder, until it ends.
func (c *hostConn) files(ch ssh.Channel) {
	defer c.releaseFiles()
	s := &filesServer{c: c}
	m := &metered{rw: ch, ctx: c.ctx, asks: c.fileAsks, bytes: c.fileBytes, slots: make(chan struct{}, mostAsked), ended: &s.ended}
	srv := sftp.NewRequestServer(m, sftp.Handlers{FileGet: s, FilePut: s, FileCmd: s, FileList: s})
	served := make(chan struct{})
	go func() {
		defer close(served)
		_ = srv.Serve()
	}()
	// The connection's end is not held up by a request that waits, as on
	// a network drive that does not answer: what it has open is closed
	// under it, and it ends when it can.
	select {
	case <-served:
	case <-c.ctx.Done():
	}
	_ = srv.Close()
	c.h.mu.Lock()
	cut := c.h.cutLocked(func(f *fileHandle) bool { return f.s.c == c })
	c.h.mu.Unlock()
	for _, f := range cut {
		f.finish(true)
	}
}

// reserveFiles makes room for a channel to the folder.
func (c *hostConn) reserveFiles() error {
	h := c.h
	h.mu.Lock()
	defer h.mu.Unlock()
	switch {
	case h.phase != PhaseIn || h.cur != c || h.files.root == nil || h.files.may == FilesNone:
		return ErrNoFiles
	case c.filing >= filesAtOnce:
		return errors.New("too many files channels are open")
	}
	c.filing++
	return nil
}

func (c *hostConn) releaseFiles() {
	c.h.mu.Lock()
	defer c.h.mu.Unlock()
	c.filing--
}

// metered is a files channel, read no faster than its limits, with no
// more than mostAsked requests unanswered: SFTP answers each request once,
// so one is free again as each answer is written. Both ways it counts by
// the length each packet begins with.
type metered struct {
	rw    io.ReadWriteCloser
	ctx   context.Context
	asks  *limit
	bytes *limit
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
		m.asks.wait(m.ctx, 1)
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
	m.bytes.wait(m.ctx, float64(n))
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

// Files opens the share's folder, as an SFTP client: its top is the
// folder's, and nothing above it is there. What it may do is what the host
// allows as each request comes, and anything else fails, as does a file
// the host closed under it. The error is ErrNoFiles where the host shares
// none, or ErrLost.
//
// The caller closes the client, which leaves the session open.
func (s *Session) Files(ctx context.Context) (*sftp.Client, error) {
	ch, reqs, err := openChannel(ctx, s.conn, s.gone, chanFiles, nil)
	var no *ssh.OpenChannelError
	switch {
	case ctx.Err() != nil && err != nil:
		return nil, ctx.Err()
	case errors.As(err, &no):
		return nil, ErrNoFiles
	case err != nil:
		return nil, fmt.Errorf("%w: %w", ErrLost, err)
	}
	go ssh.DiscardRequests(reqs)
	// The host answers at once, or the channel ends.
	stop := context.AfterFunc(ctx, func() { _ = ch.Close() })
	defer stop()
	c, err := sftp.NewClientPipe(ch, ch)
	if err != nil {
		_ = ch.Close()
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, fmt.Errorf("%w: %w", ErrLost, err)
	}
	return c, nil
}
