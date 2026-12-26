package vfs

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/marrasen/kakel/internal/winattrs"
	"github.com/pkg/sftp"
)

// Spread is how many calls a copy keeps going at once to a machine over SFTP, as each waits on a round trip.
const Spread = 32

// SFTP is the filesystem of a machine on the far end of a connection.
//
// Paths are POSIX whatever this machine runs, because they are read over
// there. A Windows pane and one of these sit side by side and neither
// may assume the other's separator.
//
// A Windows path it is handed, "C:\dir", is read as "/C:/dir": see
// Spelled.
type SFTP struct {
	// mu guards name. Renamed is called on the goroutine that draws,
	// and every listing and every job reads the name from its own.
	mu   sync.Mutex
	name string

	// place is the machine this reads, as the window knows it. Two
	// sessions to one machine carry the same place and are one place.
	place any

	client *sftp.Client

	// close is what lets go of the session, which is the connection's
	// business rather than this one's.
	close func() error
}

// NewSFTP wraps an SFTP session as a filesystem. name is what the panel
// calls the machine, place says which machine it is, and close ends the
// session.
func NewSFTP(name string, place any, client *sftp.Client, close func() error) *SFTP {
	s := &SFTP{name: name, place: place, client: client, close: close}
	if place == nil {
		// Nothing said which machine this reads, so it is only itself
		// and no other filesystem is the same place.
		s.place = s
	}
	return s
}

// Wait waits for the session to end: with Close, with the connection it runs
// over, or by itself, as when the server's end of it is killed.
func (s *SFTP) Wait() error { return s.client.Wait() }

// Name is what the panel calls the machine.
func (s *SFTP) Name() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.name
}

// Renamed says the machine is called something else now.
//
// The name is what the window matches a pane against to find which
// machine it is on, so one that kept the old name would be left behind
// when its connection closed.
func (s *SFTP) Renamed(name string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.name = name
}

// Place is the machine this session reads.
func (s *SFTP) Place() any { return s.place }

// Roots is the one place a POSIX path can start.
//
// SFTP paths are POSIX whatever the far machine runs, so a Windows
// machine reached this way puts its drives under the root rather than
// beside it.
func (s *SFTP) Roots() []string { return []string{"/"} }

// Sep is the separator between the parts of a path over there, which
// SFTP defines as a slash whatever the machine runs.
func (s *SFTP) Sep() byte { return '/' }

// Home is the directory the session starts in, which is the user's own.
func (s *SFTP) Home() (string, error) {
	home, err := s.client.Getwd()
	if err != nil {
		return "", wrap(s, "find the home directory on", s.Name(), err)
	}
	return home, nil
}

// ReadDir lists a directory.
//
// A name that cannot be read is the whole listing's failure, the same as
// on this machine: a listing with something quietly missing from it is
// worse than one that says it could not be read.
func (s *SFTP) ReadDir(path string) ([]Entry, error) {
	path = Spelled(s, path)
	infos, err := s.client.ReadDir(path)
	if err != nil && path == "/" {
		// A Windows machine lists its drives at the top, and the SFTP
		// server kakel runs there gives up on the whole list when one
		// drive cannot be read: an empty card reader answers "the device
		// is not ready" and every other drive goes with it. The drives
		// are asked about one at a time instead, and the ones that answer
		// are the listing.
		if drives := s.drivesAnswering(); len(drives) > 0 {
			infos, err = drives, nil
		}
	}
	if err != nil {
		return nil, wrap(s, "read the directory", path, err)
	}
	out := make([]Entry, 0, len(infos))
	for _, info := range infos {
		at := Join(s, path, info.Name())
		link := ""
		if info.Mode()&fs.ModeSymlink != 0 {
			// Where it points is part of what the listing says. A link
			// whose target cannot be read is not a link to nowhere: a
			// dangling one reads back perfectly well, so a failure here
			// means something else -- often the session going away part
			// way through -- and a blank shown as an answer would be a
			// partial listing passed off as a whole one.
			var err error
			if link, err = s.client.ReadLink(at); err != nil {
				if errors.Is(err, fs.ErrNotExist) {
					// It went between the directory being read and this
					// name being asked about.
					continue
				}
				return nil, wrap(s, "read the link", at, err)
			}
		}
		e := entryOf(info.Name(), info, link)
		e.Attrs = WinAttrs(info)
		out = append(out, e)
	}
	return out, nil
}

// Stat reads one name, without following a symbolic link.
func (s *SFTP) Stat(path string) (Entry, error) {
	path = Spelled(s, path)
	info, err := s.client.Lstat(path)
	if err != nil {
		return Entry{}, wrap(s, "read", path, err)
	}
	link := ""
	if info.Mode()&fs.ModeSymlink != 0 {
		if link, err = s.client.ReadLink(path); err != nil {
			return Entry{}, wrap(s, "read the link", path, err)
		}
	}
	e := entryOf(Base(s, path), info, link)
	e.Attrs = WinAttrs(info)
	return e, nil
}

// WinAttrs are the Windows attributes a kakel window sent with info,
// read over SFTP, and zero where it sent none.
func WinAttrs(info fs.FileInfo) uint32 {
	st, ok := info.Sys().(*sftp.FileStat)
	if !ok {
		return 0
	}
	for _, x := range st.Extended {
		if x.ExtType == winattrs.Name {
			if v, ok := winattrs.Parse(x.ExtData); ok {
				return v
			}
		}
	}
	return 0
}

// Open reads a file.
//
// A directory is refused here rather than at the first read. A copy that
// opened one would already have emptied the file it was copying to
// before finding out.
func (s *SFTP) Open(path string) (io.ReadCloser, error) {
	path = Spelled(s, path)
	f, err := s.client.Open(path)
	if err != nil {
		return nil, wrap(s, "open", path, err)
	}
	info, err := f.Stat()
	if err != nil {
		return nil, wrap(s, "read", path, errors.Join(err, f.Close()))
	}
	if info.IsDir() {
		return nil, wrap(s, "open", path, errors.Join(errIsDir, f.Close()))
	}
	return f, nil
}

// Create makes a file, replacing one that is there.
//
// The mode is set after it is made: SFTP's own create does not carry
// one, and a file left with whatever the far end's umask gave it is not
// the file that was asked for. One that is already there keeps the mode
// it has, which is what happens on this machine too.
func (s *SFTP) Create(path string, mode fs.FileMode) (io.WriteCloser, error) {
	path = Spelled(s, path)
	// Only "it is not there" makes the file new. Any other failure
	// leaves it unknown whether the file has a mode of its own to keep,
	// and guessing it has none overwrites the permissions on it.
	_, err := s.client.Lstat(path)
	there := err == nil
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, wrap(s, "read", path, err)
	}
	f, err := s.client.Create(path)
	if err != nil {
		return nil, wrap(s, "create", path, err)
	}
	if there {
		return writing{f}, nil
	}
	if err := s.client.Chmod(path, mode.Perm()); err != nil {
		if Refused(err) {
			// A server that doesn't store permissions: the file is
			// made, and the bytes can still go in.
			return keptMode{writing{f}, wrap(s, "set the permissions on", path, err)}, nil
		}
		// The file is half made: it has been emptied and nothing has
		// been written to it. Taking it away is better than leaving one
		// that nobody asked for with a mode nobody chose.
		return nil, wrap(s, "set the permissions on", path,
			errors.Join(err, f.Close(), s.client.Remove(path)))
	}
	return writing{f}, nil
}

// CreateNew makes a file at path that is not there yet, failing with an
// error that matches fs.ErrExist when something is, whatever comes there
// meanwhile: the server makes it only if it isn't there. It is given
// mode before anything is written to it.
func (s *SFTP) CreateNew(path string, mode fs.FileMode) (io.WriteCloser, error) {
	path = Spelled(s, path)
	f, err := s.client.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL)
	if err != nil {
		if !errors.Is(err, fs.ErrExist) {
			// Some servers answer a plain failure to a name taken.
			if _, lerr := s.client.Lstat(path); lerr == nil {
				err = fmt.Errorf("%w: %w", fs.ErrExist, err)
			}
		}
		return nil, wrap(s, "create", path, err)
	}
	if err := f.Chmod(mode.Perm()); err != nil {
		// A server may set permissions by path alone.
		if perr := s.client.Chmod(path, mode.Perm()); perr != nil {
			if Refused(perr) {
				// A server that doesn't store permissions: the file is
				// made, and the bytes can still go in.
				return keptMode{writing{f}, wrap(s, "set the permissions on", path, perr)}, nil
			}
			return nil, wrap(s, "set the permissions on", path,
				errors.Join(err, f.Close(), s.client.Remove(path)))
		}
	}
	return writing{f}, nil
}

// writing is a file Create or CreateNew made, whose ReadFrom keeps many writes on their way at once, as pkg/sftp's
// own does only when its client is told to for every file.
type writing struct{ *sftp.File }

// ReadFrom implements [io.ReaderFrom].
func (w writing) ReadFrom(r io.Reader) (int64, error) { return w.ReadFromWithConcurrency(r, 0) }

// keptMode is a file made with the mode the server gave it, as the
// server refused the one asked for. It is still pkg/sftp's file, so a
// copy into it still sends many writes at once.
type keptMode struct {
	writing
	refused error
}

// ModeRefused implements [ModeKeeper].
func (k keptMode) ModeRefused() error { return k.refused }

// Failed reports whether err is SFTP's plain failure, which says nothing
// of why: a rename across volumes fails so, as does a statvfs a server
// can't answer.
func Failed(err error) bool {
	var se *sftp.StatusError
	return errors.As(err, &se) && se.FxCode() == sftp.ErrSSHFxFailure
}

// Refused reports whether err is a server declining to set an item's
// permissions, owner or time, rather than failing to: one that doesn't
// store them answers "operation unsupported", and some answer
// "permission denied". The item itself is fine. A copy carries on, and
// says what it could not set.
func Refused(err error) bool {
	if errors.Is(err, fs.ErrPermission) {
		return true
	}
	var se *sftp.StatusError
	return errors.As(err, &se) && se.FxCode() == sftp.ErrSSHFxOpUnsupported
}

// Mkdir makes one directory, with the mode it was asked for rather than
// whatever the far end's umask allows.
func (s *SFTP) Mkdir(path string, mode fs.FileMode) error {
	path = Spelled(s, path)
	if err := s.client.Mkdir(path); err != nil {
		// SFTP version 3 has no status for "it is already there": every
		// refusal arrives as the same failure. Asking says which it was,
		// so a caller can tell a name already taken from a directory it
		// may not write in.
		if _, there := s.client.Lstat(path); there == nil {
			err = errors.Join(err, fs.ErrExist)
		}
		return wrap(s, "make the directory", path, err)
	}
	// The request carries no mode, so what it got is read back and set
	// only when it is not what was asked for. Usually it is, and then
	// there is nothing to send and nothing that can fail.
	info, err := s.client.Stat(path)
	if err != nil {
		return wrap(s, "read", path, errors.Join(err, s.client.Remove(path)))
	}
	if info.Mode().Perm() == mode.Perm() {
		return nil
	}
	if err := s.client.Chmod(path, mode.Perm()); err != nil {
		if Refused(err) {
			// A server that doesn't store permissions: the directory
			// is there, and what goes in it can still go in.
			return nil
		}
		// Made but not as asked. It goes, so that trying again is not
		// refused for being there already.
		return wrap(s, "set the permissions on", path,
			errors.Join(err, s.client.Remove(path)))
	}
	return nil
}

// Symlink makes a symbolic link pointing at target.
func (s *SFTP) Symlink(target, path string) error {
	path = Spelled(s, path)
	if err := s.client.Symlink(target, path); err != nil {
		return wrap(s, "link", path+" to "+target, err)
	}
	return nil
}

// Remove takes away one file or one empty directory.
func (s *SFTP) Remove(path string) error {
	path = Spelled(s, path)
	return wrap(s, "remove", path, s.client.Remove(path))
}

// Rename moves a name to another, replacing what is there.
//
// SFTP's own rename refuses a name that is already taken, while renaming
// on this machine replaces it. OpenSSH's posix-rename extension is what
// makes the two agree, so it is used wherever the far end has it.
func (s *SFTP) Rename(from, to string) error {
	from, to = Spelled(s, from), Spelled(s, to)
	var err error
	if _, ok := s.client.HasExtension("posix-rename@openssh.com"); ok {
		err = s.client.PosixRename(from, to)
	} else {
		// A machine without it cannot replace a name in one step. Doing
		// it in two -- remove, then rename -- would lose the file that
		// was there if the rename then failed, so the refusal stands and
		// the caller is told.
		err = s.client.Rename(from, to)
	}
	if err != nil {
		return wrap(s, "rename", from+" to "+to, err)
	}
	return nil
}

// Chmod sets the permissions.
func (s *SFTP) Chmod(path string, mode fs.FileMode) error {
	path = Spelled(s, path)
	return wrap(s, "set the permissions on", path, s.client.Chmod(path, mode.Perm()))
}

// Close ends the session.
func (s *SFTP) Close() error {
	if s.close == nil {
		return nil
	}
	return s.close()
}

// drivesAnswering asks about every drive letter at once and answers the
// drives that are there and can be read, named the way the machine's
// own listing names them. None on a machine that is not Windows, or on
// a session that has stopped answering.
func (s *SFTP) drivesAnswering() []os.FileInfo {
	var (
		wg    sync.WaitGroup
		found [26]os.FileInfo
	)
	for i := range found {
		wg.Add(1)
		go func() {
			defer wg.Done()
			name := string(rune('a'+i)) + ":"
			if info, err := s.client.Stat("/" + name); err == nil && info.IsDir() {
				found[i] = drive{FileInfo: info, name: name}
			}
		}()
	}
	wg.Wait()
	var out []os.FileInfo
	for _, info := range found {
		if info != nil {
			out = append(out, info)
		}
	}
	return out
}

// drive is a drive's details under the drive's own name: asked about
// directly, the top of a drive calls itself by its path.
type drive struct {
	os.FileInfo
	name string
}

func (d drive) Name() string { return d.name }

// Follow says what is at path, following a link at the end of it, as
// Stat does not.
func (s *SFTP) Follow(path string) (fs.FileInfo, error) {
	path = Spelled(s, path)
	stat := s.client.Stat
	if path == "/" {
		// The top is no link, and a Windows machine's SFTP server, Go's,
		// answers a stat that follows links there with an error: its
		// list of drives, which it makes up at /, is known only to the
		// stat that doesn't.
		stat = s.client.Lstat
	}
	info, err := stat(path)
	if err != nil {
		return nil, wrap(s, "read", path, err)
	}
	return info, nil
}

// Readlink says where the link at path points.
func (s *SFTP) Readlink(path string) (string, error) {
	path = Spelled(s, path)
	to, err := s.client.ReadLink(path)
	return to, wrap(s, "read the link", path, err)
}

// RealPath is path with the links along it followed, as the server
// resolves it.
func (s *SFTP) RealPath(path string) (string, error) {
	path = Spelled(s, path)
	to, err := s.client.RealPath(path)
	return to, wrap(s, "resolve", path, err)
}

// Chtimes sets when the item at path was last changed, and last read.
func (s *SFTP) Chtimes(path string, mod time.Time) error {
	path = Spelled(s, path)
	return wrap(s, "set the time on", path, s.client.Chtimes(path, mod, mod))
}

// CanKeepOnDevice reports whether the machine tells its cloud provider
// which items to keep on its device, as a kakel window on Windows does
// for OneDrive: its server names winattrs.KeepName among its extensions.
func (s *SFTP) CanKeepOnDevice() bool {
	_, ok := s.client.HasExtension(winattrs.KeepName)
	return ok
}

// KeepOnDevice has the machine's cloud provider keep the item at path,
// and all a folder holds, on its device with keep, or free their space
// without, as Explorer's Always keep on this device and Free up space
// do. A machine that cannot fails with an error that matches
// errors.ErrUnsupported. Once asked, the machine carries on to the end:
// SFTP has no way to call a request off.
func (s *SFTP) KeepOnDevice(path string, keep bool) error {
	if !s.CanKeepOnDevice() {
		return errors.ErrUnsupported
	}
	path = Spelled(s, path)
	v := "0"
	if keep {
		v = "1"
	}
	err := s.client.SetExtendedData(path, []sftp.StatExtended{{ExtType: winattrs.KeepName, ExtData: v}})
	var se *sftp.StatusError
	if errors.As(err, &se) {
		// The serving kakel's own words, not SFTP's wrapping of them.
		if se.FxCode() == sftp.ErrSSHFxOpUnsupported {
			return errors.ErrUnsupported
		}
		msg := se.Error()
		if i, j := strings.IndexByte(msg, '"'), strings.LastIndexByte(msg, '"'); i >= 0 && j > i {
			if words, uerr := strconv.Unquote(msg[i : j+1]); uerr == nil && words != "" {
				return fmt.Errorf("%s: %s", s.Name(), words)
			}
		}
	}
	return wrap(s, "tell the cloud provider about", path, err)
}

// Space is how many bytes are free and in all on the volume that holds
// path, as OpenSSH's statvfs extension says. A server without it fails
// with an error that matches errors.ErrUnsupported, and so does one that
// has it and can't answer, as Go's SFTP server, kakel's own, can't on
// Windows.
func (s *SFTP) Space(path string) (free, total uint64, err error) {
	path = Spelled(s, path)
	if _, ok := s.client.HasExtension("statvfs@openssh.com"); !ok {
		return 0, 0, errors.ErrUnsupported
	}
	st, err := s.client.StatVFS(path)
	var se *sftp.StatusError
	if Failed(err) || errors.As(err, &se) && se.FxCode() == sftp.ErrSSHFxOpUnsupported {
		return 0, 0, fmt.Errorf("%w: %w", errors.ErrUnsupported, err)
	}
	if err != nil {
		return 0, 0, wrap(s, "read the space on", path, err)
	}
	return st.FreeSpace(), st.TotalSpace(), nil
}
