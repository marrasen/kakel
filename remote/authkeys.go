package remote

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log"
	"os"
	"path"
	"regexp"
	"strings"
	"time"

	"github.com/pkg/sftp"
)

// AuthBlock is kakel's block in a machine's authorized_keys (#356): the
// keys of the user's network, kept by kakel between two marker lines.
// Every line outside it is the user's, and left exactly as it is.
type AuthBlock struct {
	// Network is the network's ID, so two networks each keep their own
	// block, and Name what it is called, for the marker to say.
	Network, Name string
	// Lines are the authorized_keys lines. None takes the block away.
	Lines []string
}

// begin and end are the block's marker lines.
func (b AuthBlock) begin() string {
	return "# >>> kakel network " + b.Network + ": your kakels' keys for " + oneLineName(b.Name) + ". kakel rewrites this block; add your own lines outside it."
}
func (b AuthBlock) end() string { return "# <<< kakel network " + b.Network }

func oneLineName(s string) string { return strings.Join(strings.Fields(s), " ") }

// WithBlock is old, an authorized_keys file, with b in place of the
// block it had: where it was, or at the end. Its own lines keep their
// line endings; the block's take the file's. A marker line with spaces
// around it is still the marker.
//
// A start marker with no end marker after it is an error, and nothing
// is made: where the block ends can't be told, and guessing would drop
// the user's lines after it.
func (b AuthBlock) WithBlock(old []byte) ([]byte, error) {
	nl := "\n"
	if bytes.Contains(old, []byte("\r\n")) {
		nl = "\r\n"
	}
	var block bytes.Buffer
	if len(b.Lines) > 0 {
		block.WriteString(b.begin() + nl)
		for _, l := range b.Lines {
			block.WriteString(oneLineName(l) + nl)
		}
		block.WriteString(b.end() + nl)
	}
	beginMark, endMark := []byte("# >>> kakel network "+b.Network+":"), []byte(b.end())
	lines := bytes.SplitAfter(old, []byte("\n"))
	var out bytes.Buffer
	placed, inside := false, false
	for _, l := range lines {
		bare := bytes.TrimSpace(l)
		switch {
		case inside:
			if bytes.Equal(bare, endMark) {
				inside = false
			}
			continue
		case bytes.HasPrefix(bare, beginMark):
			inside = true
			if !placed {
				out.Write(block.Bytes())
				placed = true
			}
			continue
		}
		out.Write(l)
	}
	if inside {
		return nil, fmt.Errorf("%w: kakel's start line for network %s is there, but its end line %q is not after it, so where kakel's block ends can't be told. "+
			"kakel leaves the file as it is rather than lose your lines: put the end line back after kakel's lines, or delete kakel's lines and its start line",
			ErrNoBlockEnd, b.Network, b.end())
	}
	if !placed && block.Len() > 0 {
		if out.Len() > 0 && !bytes.HasSuffix(out.Bytes(), []byte("\n")) {
			out.WriteString(nl)
		}
		out.Write(block.Bytes())
	}
	return out.Bytes(), nil
}

// ErrNoBlockEnd says kakel's block in authorized_keys has a start line
// and no end line.
var ErrNoBlockEnd = errors.New("kakel's block has no end line")

// mostAuthKeys is the largest authorized_keys kakel reads and writes
// back. A larger one is left alone rather than written back cut short.
const mostAuthKeys = 1 << 20

// windowsHome is a home folder as Windows OpenSSH's SFTP says it,
// /C:/Users/marcus, with the drive.
var windowsHome = regexp.MustCompile(`^/?([A-Za-z]):`)

// adminsAuthKeys is where Windows OpenSSH keeps the keys of the
// administrators on the machine whose system drive is drive, as its
// SFTP names it. Tests point it at a file of their own.
var adminsAuthKeys = func(drive string) string {
	return "/" + drive + ":/ProgramData/ssh/administrators_authorized_keys"
}

// WriteAuthorizedKeys writes b into ~/.ssh/authorized_keys on the
// machine c is connected to. On a Unix machine the file is written
// beside it, under a name of its own, and moved over it, so a reader
// never sees half of it. On Windows it is written in place, so the
// file keeps its permissions: Windows OpenSSH refuses a file whose
// permissions changed. There it writes administrators_authorized_keys
// too, which Windows OpenSSH reads in place of the user's own file for
// an administrator; where that can't be written, the note says so. It
// returns the files it changed: none when each held b already.
func WriteAuthorizedKeys(c *sftp.Client, b AuthBlock) (changed []string, note string, err error) {
	home, err := c.Getwd()
	if err != nil {
		return nil, "", fmt.Errorf("find the home folder: %w", err)
	}
	m := windowsHome.FindStringSubmatch(home)
	inPlace := m != nil
	dir := path.Join(home, ".ssh")
	if _, err := c.Stat(dir); errors.Is(err, fs.ErrNotExist) {
		if err := c.Mkdir(dir); err != nil {
			return nil, "", fmt.Errorf("make %s: %w", dir, err)
		}
		if !inPlace {
			if err := c.Chmod(dir, 0o700); err != nil {
				log.Printf("remote: keep %s private: %v", dir, err)
			}
		}
	}
	file := path.Join(dir, "authorized_keys")
	did, err := writeBlock(c, file, b, inPlace)
	if err != nil {
		return nil, "", err
	}
	if did {
		changed = append(changed, file)
	}
	if m != nil {
		admins := adminsAuthKeys(m[1])
		did, err := writeBlock(c, admins, b, true)
		switch {
		case err != nil:
			note = "administrators_authorized_keys couldn't be written (" + err.Error() + "): if this account is an administrator, Windows reads only that file, so add the keys there by hand"
		case did:
			changed = append(changed, admins)
		}
	}
	return changed, note, nil
}

// writeBlock puts b into the file at name, and reports whether it
// changed it. A link is followed, and the file it names written. With
// inPlace the file is truncated and written where it is; otherwise it
// is written beside it under a name no other writer uses, and moved
// over it. Just before that move the file is read again: when another
// writer changed it meanwhile, b goes into what that one wrote instead,
// so neither loses the other's lines.
func writeBlock(c *sftp.Client, name string, b AuthBlock, inPlace bool) (bool, error) {
	name, err := followLinks(c, name)
	if err != nil {
		return false, err
	}
	unlock, err := lockAuthKeys(c, name)
	if err != nil {
		return false, err
	}
	defer unlock()
	for range 3 {
		old, mode, err := readAuthKeys(c, name)
		if err != nil {
			return false, err
		}
		next, err := b.WithBlock(old)
		if err != nil {
			return false, fmt.Errorf("%s: %w", name, err)
		}
		if bytes.Equal(next, old) {
			return false, nil
		}
		if inPlace {
			return true, writeInPlace(c, name, next)
		}
		tmp, err := writeBeside(c, name, next, mode)
		if err != nil {
			return false, err
		}
		if now, _, err := readAuthKeys(c, name); err != nil || !bytes.Equal(now, old) {
			// Another writer got there first: its file is merged
			// into, as it is now.
			_ = c.Remove(tmp)
			if err != nil {
				return false, err
			}
			continue
		}
		if err := replaceWith(c, tmp, name); err != nil {
			return false, err
		}
		return true, nil
	}
	return false, fmt.Errorf("%s kept changing while kakel wrote it: tried 3 times", name)
}

// followLinks is name, or the file it links to, followed to the end.
func followLinks(c *sftp.Client, name string) (string, error) {
	for range 8 {
		fi, err := c.Lstat(name)
		if errors.Is(err, fs.ErrNotExist) {
			return name, nil
		}
		if err != nil {
			return "", fmt.Errorf("look at %s: %w", name, err)
		}
		if fi.Mode()&fs.ModeSymlink == 0 {
			return name, nil
		}
		to, err := c.ReadLink(name)
		if err != nil {
			return "", fmt.Errorf("read the link %s: %w", name, err)
		}
		if !path.IsAbs(to) {
			to = path.Join(path.Dir(name), to)
		}
		name = to
	}
	return "", fmt.Errorf("%s links on through too many links", name)
}

// readAuthKeys reads the file at name, nothing when it isn't there, and
// its permissions, 0600 for none. A file larger than mostAuthKeys is an
// error.
func readAuthKeys(c *sftp.Client, name string) ([]byte, os.FileMode, error) {
	mode := os.FileMode(0o600)
	f, err := c.Open(name)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, mode, nil
	}
	if err != nil {
		return nil, mode, fmt.Errorf("read %s: %w", name, err)
	}
	defer func() { _ = f.Close() }()
	if fi, err := f.Stat(); err == nil {
		mode = fi.Mode().Perm()
	}
	old, err := io.ReadAll(io.LimitReader(f, mostAuthKeys+1))
	if err != nil {
		return nil, mode, fmt.Errorf("read %s: %w", name, err)
	}
	if len(old) > mostAuthKeys {
		return nil, mode, fmt.Errorf("%s is larger than %d bytes: kakel leaves it as it is rather than write it back cut short", name, mostAuthKeys)
	}
	return old, mode, nil
}

// writeInPlace writes data over the file at name where it is, so it
// keeps its permissions. The file is never empty on the way: data goes
// over what is there from the start, and only then is the file cut to
// its length, so sshd reading it meanwhile still finds the user's
// lines. A server that can't cut an open file has it emptied and
// written instead.
func writeInPlace(c *sftp.Client, name string, data []byte) error {
	f, err := c.OpenFile(name, os.O_WRONLY|os.O_CREATE)
	if err != nil {
		return fmt.Errorf("write %s: %w", name, err)
	}
	_, werr := f.WriteAt(data, 0)
	if werr == nil {
		if terr := f.Truncate(int64(len(data))); terr != nil {
			log.Printf("remote: cut %s to its length in place: %v; emptying it and writing it instead", name, terr)
			_ = f.Close()
			return writeTruncated(c, name, data)
		}
	}
	if err := errors.Join(werr, f.Close()); err != nil {
		return fmt.Errorf("write %s: %w", name, err)
	}
	return nil
}

// writeTruncated empties the file at name and writes data into it.
func writeTruncated(c *sftp.Client, name string, data []byte) error {
	f, err := c.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_TRUNC)
	if err != nil {
		return fmt.Errorf("write %s: %w", name, err)
	}
	_, werr := f.Write(data)
	if err := errors.Join(werr, f.Close()); err != nil {
		return fmt.Errorf("write %s: %w", name, err)
	}
	return nil
}

// lockSuffix names the lock file beside an authorized_keys a kakel
// writes: every kakel holds it around reading, changing and writing the
// file, so two writing at once take turns, and neither writes back
// what it read of a file the other was halfway through.
const lockSuffix = ".kakel-lock"

// lockWait is how long a kakel waits for another's lock before it gives
// up; lockStale is how old a lock is when the kakel that made it is
// taken to have gone without removing it, and it is taken over.
var (
	lockWait  = 10 * time.Second
	lockStale = 60 * time.Second
)

// lockAuthKeys takes the lock beside the file at name, made over SFTP
// so only one kakel makes it, and returns what removes it again. A
// lock that can't be made where nobody holds one, as in a folder this
// account may write the file in but not make files in, is gone without,
// and logged: the file is written as it was before there were locks.
func lockAuthKeys(c *sftp.Client, name string) (unlock func(), err error) {
	lock := name + lockSuffix
	deadline := time.Now().Add(lockWait)
	pause, missing := 20*time.Millisecond, 0
	for {
		f, err := c.OpenFile(lock, os.O_WRONLY|os.O_CREATE|os.O_EXCL)
		if err == nil {
			_ = f.Close()
			return func() {
				if err := c.Remove(lock); err != nil && !errors.Is(err, fs.ErrNotExist) {
					log.Printf("remote: remove the lock %s: %v", lock, err)
				}
			}, nil
		}
		// SFTP doesn't say a file is there already in a way of its
		// own, so the lock is looked at.
		fi, serr := c.Stat(lock)
		if errors.Is(serr, fs.ErrNotExist) {
			if _, derr := c.Stat(path.Dir(lock)); derr != nil {
				return nil, fmt.Errorf("write %s: %w", name, err)
			}
			// Let go of just now, or it can't be made: a few more
			// tries tell which.
			if missing++; missing >= 3 {
				log.Printf("remote: no lock for %s, as %s can't be made (%v): writing it without", name, lock, err)
				return func() {}, nil
			}
			time.Sleep(pause)
			continue
		}
		if serr != nil {
			return nil, fmt.Errorf("look at the lock %s: %w", lock, serr)
		}
		if age := time.Since(fi.ModTime()); age > lockStale {
			log.Printf("remote: the lock %s is %v old: the kakel that made it is taken to have gone, and it is taken over", lock, age.Round(time.Second))
			takeOverLock(c, lock, fi.ModTime())
			continue
		}
		if time.Now().After(deadline) {
			return nil, fmt.Errorf("another kakel is writing %s, and has held its lock %s for over %v: kakel tries again at the next change. "+
				"If no kakel is writing it, delete %s", name, lock, lockWait, lock)
		}
		time.Sleep(pause)
		pause = min(2*pause, 250*time.Millisecond)
	}
}

// takeOverLock takes the stale lock at lock away: moved to a name of its
// own first, so of two kakels taking it over at once only one does, and
// then removed, unless what was moved is a newer lock another kakel
// took meanwhile, which is put back.
func takeOverLock(c *sftp.Client, lock string, stale time.Time) {
	var tag [6]byte
	_, _ = rand.Read(tag[:])
	gone := lock + "-stale-" + hex.EncodeToString(tag[:])
	if err := c.Rename(lock, gone); err != nil {
		return
	}
	if fi, err := c.Stat(gone); err == nil && !fi.ModTime().Equal(stale) {
		if err := c.Rename(gone, lock); err == nil {
			return
		}
	}
	if err := c.Remove(gone); err != nil && !errors.Is(err, fs.ErrNotExist) {
		log.Printf("remote: remove the stale lock %s: %v", gone, err)
	}
}

// writeBeside writes data to a file of its own beside name, with mode,
// and returns its name.
func writeBeside(c *sftp.Client, name string, data []byte, mode os.FileMode) (string, error) {
	var tag [6]byte
	if _, err := rand.Read(tag[:]); err != nil {
		return "", fmt.Errorf("name the file written beside %s: %w", name, err)
	}
	tmp := name + ".kakel-" + hex.EncodeToString(tag[:])
	f, err := c.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL)
	if err != nil {
		return "", fmt.Errorf("write %s: %w", tmp, err)
	}
	_, werr := f.Write(data)
	if err := errors.Join(werr, f.Close()); err != nil {
		_ = c.Remove(tmp)
		return "", fmt.Errorf("write %s: %w", tmp, err)
	}
	if err := c.Chmod(tmp, mode); err != nil {
		log.Printf("remote: give %s the permissions %v of %s: %v", tmp, mode, name, err)
	}
	return tmp, nil
}

// posixRename is the SFTP extension that moves a file over another.
const posixRename = "posix-rename@openssh.com"

// replaceWith moves tmp over name. Only a server without posix-rename
// has the old file deleted first, as its plain rename refuses to
// replace, and only once tmp is known to be there to take its place.
func replaceWith(c *sftp.Client, tmp, name string) error {
	err := c.PosixRename(tmp, name)
	if err == nil {
		return nil
	}
	if _, ok := c.HasExtension(posixRename); ok {
		_ = c.Remove(tmp)
		return fmt.Errorf("replace %s: %w", name, err)
	}
	if rerr := c.Rename(tmp, name); rerr == nil {
		return nil
	}
	if _, serr := c.Stat(tmp); serr != nil {
		return fmt.Errorf("replace %s: what kakel wrote beside it is gone: %w", name, serr)
	}
	if derr := c.Remove(name); derr != nil && !errors.Is(derr, fs.ErrNotExist) {
		_ = c.Remove(tmp)
		return fmt.Errorf("replace %s: %w", name, errors.Join(err, derr))
	}
	if rerr := c.Rename(tmp, name); rerr != nil {
		return fmt.Errorf("replace %s: the old file is deleted, and the new one couldn't be moved in its place: "+
			"it is left at %s, so move it to %s by hand: %w", name, tmp, name, rerr)
	}
	return nil
}
