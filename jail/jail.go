// Package jail serves folders over SFTP to someone who may reach those
// folders and nothing else: a guest of a shared window, or a client of a
// share held to what the share gives.
//
// Every name is looked up through an os.Root on its folder, so no path,
// "..", absolute path, drive, or link leads above it, however the folder
// changes as it is looked up. What may be done is asked again for every
// request: the folders and what each allows as they are then, not as they
// were when a file was opened. A file opened for more than is allowed now,
// or in a folder shared no more, is closed under the client, which is told
// it failed.
//
// A file with more than one name is not opened to write: a hard link put
// in a folder by somebody else may name a file outside it.
//
// What is not here is refused: links of either kind, owners, permissions,
// sizes set but by writing, and every extension but posix-rename, which
// the file manager renames with.
//
// One folder with no name is the top itself, as a guest has it. Several,
// each named, are the names at the top: "/Photos/a.jpg" is a.jpg in the
// folder named Photos. The top is nobody's to change.
package jail

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"slices"
	"strings"
	"sync"
)

// May is what may be done with a folder.
type May uint8

const (
	// None shares nothing: the folder is not there.
	None May = iota
	// Look lists folders and reads files.
	Look
	// Change also creates, writes, renames and removes, and sets the
	// times a file has.
	Change
)

// Folder is one folder shared, and what may be done with it.
type Folder struct {
	// Name is what it is called at the top. Empty makes it the top
	// itself, and then it must be the only one.
	Name string
	// Path is where it is on this machine.
	Path string
	// May is what may be done in it. None leaves it out.
	May May
}

// Op is what a client did in a folder.
type Op uint8

const (
	// Downloaded is a file read, which the client may have saved or only
	// looked at: the host can't tell. Uploaded is one made or emptied and
	// written, Changed one written that was there, Renamed one moved,
	// Removed one removed, and FolderCreated a folder made.
	Downloaded Op = iota + 1
	Uploaded
	Renamed
	Removed
	FolderCreated
	Changed
	// Timed is a file or a folder whose times were set.
	Timed
	// Writing is a file opened to be written, told as it is opened: what
	// it is is told once it is closed, and a file never closed is written
	// to all the same. A part file is not told of as it is opened: its
	// upload is told as it is renamed to its own name.
	Writing
)

// Event is one thing a client did, for the Window Log. The paths are the
// client's own, from the top, with slashes, and To is where a file was
// renamed to. They are names as the client wrote them, to be made plain
// where they are shown.
//
// A file is told as it is closed, by what was done with it: written to,
// it is Uploaded or Changed, whatever was read of it as well, and read
// only, Downloaded.
type Event struct {
	Op       Op
	Path, To string
	// Folder says what was removed is a folder, and Over that a file
	// renamed took the place of one that was there.
	Folder, Over bool
	// Read and Wrote are how much of a file was read and written.
	Read, Wrote int64
	// LeftOpen says the client never closed the file: it was closed as
	// its channel, or the jail, ended.
	LeftOpen bool
}

// Config is what a Jail tells, and how.
type Config struct {
	// OnEvent is told what a client did. It is called from the jail's
	// goroutines, and must not call back into the jail.
	OnEvent func(Event)
	// Report is told what went wrong that the client is not told of.
	Report func(error)
}

// Jail is the folders one party reaches, and what it has open of them.
type Jail struct {
	cfg Config

	// setMu orders Set and End.
	setMu sync.Mutex

	mu sync.Mutex
	// ended says End was called: nothing is shared again.
	ended bool
	// folders are those shared now, in the order given. A folder is
	// replaced whole as it changes but for its may, so a handle knows
	// its folder is shared no more by its pointer.
	folders []*folder
	// open are the files and folders open, of every channel.
	open map[*handle]struct{}
}

// folder is one folder as it is shared.
type folder struct {
	name, path string
	root       *os.Root
	// is is the folder root was opened on, to know it from another put
	// in its place under the same name.
	is fs.FileInfo
	// may is what may be done, under the jail's mu.
	may May
	// parts are the part files a client made in the folder and has not
	// renamed or removed, by their names in it, each with the file it
	// made: what a copy that stopped short leaves, which goes as the
	// folder is shared no more. Under the jail's mu.
	parts map[string]fs.FileInfo
}

// New is a jail with nothing shared.
func New(cfg Config) *Jail { return &Jail{cfg: cfg} }

// ErrBadNames is a set of folders whose names do not tell them apart.
var ErrBadNames = errors.New("each folder shared needs a name of its own")

// checkNames reports whether the names of want can be told apart: one
// folder with none, or each with a good one of its own.
func checkNames(want []Folder) error {
	if len(want) == 1 && want[0].Name == "" {
		return nil
	}
	seen := map[string]bool{}
	for _, f := range want {
		if !topName(f.Name) || seen[f.Name] {
			return fmt.Errorf("%w: %q", ErrBadNames, f.Name)
		}
		seen[f.Name] = true
	}
	return nil
}

// Set shares want from now on: each folder that is not None, and nothing
// else. Once it has returned, no request is begun that what is shared
// does not allow, and nothing is begun in a folder before: every file
// that was open for more, or in a folder shared no more, is closed, and
// the client is told so as it uses it. A folder still shared, the same
// folder by the same name, keeps what is open in it.
//
// The error is a folder that could not be opened, which is left out, or
// names that cannot be told apart, and then nothing is shared.
//
// It does not wait for the client: a request already under way finishes,
// and nothing else does.
func (j *Jail) Set(want []Folder) error {
	want = slices.DeleteFunc(slices.Clone(want), func(f Folder) bool { return f.May == None || f.Path == "" })
	bad := checkNames(want)
	if bad != nil {
		want = nil
	}
	j.setMu.Lock()
	defer j.setMu.Unlock()
	j.mu.Lock()
	if j.ended {
		j.mu.Unlock()
		return bad
	}
	had := slices.Clone(j.folders)
	j.mu.Unlock()

	errs := []error{bad}
	var next []*folder
	var mays []May
	for _, w := range want {
		i := slices.IndexFunc(had, func(f *folder) bool { return f.name == w.Name && f.path == w.Path })
		if i >= 0 {
			if now, err := os.Stat(w.Path); err == nil && os.SameFile(had[i].is, now) {
				next, mays = append(next, had[i]), append(mays, w.May)
				had = slices.Delete(had, i, i+1)
				continue
			}
		}
		root, err := os.OpenRoot(w.Path)
		if err != nil {
			errs = append(errs, err)
			continue
		}
		is, err := root.Stat(".")
		if err != nil {
			_ = root.Close()
			errs = append(errs, err)
			continue
		}
		next, mays = append(next, &folder{name: w.Name, path: w.Path, root: root, is: is}), append(mays, w.May)
	}

	j.mu.Lock()
	if j.ended {
		j.mu.Unlock()
		for _, f := range next {
			if !slices.Contains(j.folders, f) {
				_ = f.root.Close()
			}
		}
		return errors.Join(errs...)
	}
	shut := slices.DeleteFunc(slices.Clone(j.folders), func(f *folder) bool { return slices.Contains(next, f) })
	for i, f := range next {
		f.may = mays[i]
	}
	j.folders = next
	cut := j.cutLocked(func(h *handle) bool { return !slices.Contains(next, h.dir) || h.need > h.dir.may })
	parts := make([]map[string]fs.FileInfo, len(shut))
	for i, f := range shut {
		parts[i], f.parts = f.parts, nil
	}
	j.mu.Unlock()
	for _, h := range cut {
		h.cut()
	}
	for i, f := range shut {
		sweepParts(f.root, parts[i])
		_ = f.root.Close()
	}
	return errors.Join(errs...)
}

// End shares nothing, now or later: what is open is closed and told of as
// left open, and the part files the client left go.
func (j *Jail) End() {
	j.setMu.Lock()
	defer j.setMu.Unlock()
	j.mu.Lock()
	shut := j.folders
	j.folders, j.ended = nil, true
	cut := j.cutLocked(func(*handle) bool { return true })
	parts := make([]map[string]fs.FileInfo, len(shut))
	for i, f := range shut {
		parts[i], f.parts = f.parts, nil
	}
	j.mu.Unlock()
	for _, h := range cut {
		h.finish(true)
	}
	for i, f := range shut {
		sweepParts(f.root, parts[i])
		_ = f.root.Close()
	}
}

// Shares reports whether any folder is shared now.
func (j *Jail) Shares() bool {
	j.mu.Lock()
	defer j.mu.Unlock()
	return len(j.folders) > 0
}

// Holding is how many files and folders are open now, of every channel.
func (j *Jail) Holding() int {
	j.mu.Lock()
	defer j.mu.Unlock()
	return len(j.open)
}

// cutLocked takes the files which says off those open, for the caller to
// close once it has let go of mu.
func (j *Jail) cutLocked(which func(*handle) bool) []*handle {
	var cut []*handle
	for h := range j.open {
		if which(h) {
			delete(j.open, h)
			h.s.p.handles--
			cut = append(cut, h)
		}
	}
	return cut
}

// IsPart reports whether a client's path names a part file, as gunim's
// file manager writes a copy through one: .files-<number>.part.
func IsPart(p string) bool {
	name := p[strings.LastIndexAny(p, `/\`)+1:]
	return strings.HasPrefix(name, ".files-") && strings.HasSuffix(name, ".part")
}

// sweepParts removes from root the part files of parts the client left,
// as the folder is shared no more: each only where it is the very file
// the client made, and not one the host put there since, or renamed
// there. One the host wrote into in place, the same file still, goes all
// the same: a part file is the client's copy, which the host has no use
// for.
func sweepParts(root *os.Root, parts map[string]fs.FileInfo) {
	for rel, made := range parts {
		if info, err := root.Lstat(rel); err == nil && info.Mode().IsRegular() && IsPart(rel) && os.SameFile(made, info) {
			_ = root.Remove(rel)
		}
	}
}
