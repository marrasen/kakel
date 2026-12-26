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
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/pkg/sftp"
)

// kakel v0.12.2-beta.31 to beta.33 wrote the keys of the user's network into
// authorized_keys on each shared machine, between two marker lines. kakel writes
// none now, and must not: the machine may be a friend's, a customer's or a
// borrowed account. What is here takes those lines off again (RemoveAuthKeys),
// for the user who asks for it. Only tests write a block with lines.

// authBlock is kakel's block in a machine's authorized_keys. Every line outside
// it is the user's, and left exactly as it is.
type authBlock struct {
	// Network is the network's ID, so two networks each keep their own
	// block, and Name what it is called, for the marker to say.
	network, name string
	// Lines are the authorized_keys lines. None takes the block away.
	lines []string
}

// begin and end are the block's marker lines.
func (b authBlock) begin() string {
	return "# >>> kakel network " + b.network + ": your computers' keys for " + oneLineName(b.name) + ". kakel rewrites this block; add your own lines outside it."
}
func (b authBlock) end() string { return "# <<< kakel network " + b.network }

func oneLineName(s string) string { return strings.Join(strings.Fields(s), " ") }

// withBlock is old, an authorized_keys file, with b in place of the
// block it had: where it was, or at the end. Its own lines keep their
// line endings; the block's take the file's. A marker line with spaces
// around it is still the marker. Lines between kakel's block and a
// stray end line after it, as a write cut short leaves, are kakel's,
// and go, as does a second block; so do blank lines after the block at
// the end of the file.
//
// A start marker with no end marker after it is an error, and nothing
// is made: where the block ends can't be told, and guessing would drop
// the user's lines after it.
func (b authBlock) withBlock(old []byte) ([]byte, error) {
	nl := "\n"
	if bytes.Contains(old, []byte("\r\n")) {
		nl = "\r\n"
	}
	var block bytes.Buffer
	if len(b.lines) > 0 {
		block.WriteString(b.begin() + nl)
		for _, l := range b.lines {
			block.WriteString(oneLineName(l) + nl)
		}
		block.WriteString(b.end() + nl)
	}
	beginMark, endMark := []byte("# >>> kakel network "+b.network+":"), []byte(b.end())
	lines := bytes.SplitAfter(old, []byte("\n"))
	// pending are the lines since kakel's last block ended, held back
	// until it is known whose they are: an end line after them, with no
	// start line, makes them kakel's.
	var out, pending bytes.Buffer
	placed, inside, after := false, false, false
	for _, l := range lines {
		bare := bytes.TrimSpace(l)
		switch {
		case inside:
			if bytes.Equal(bare, endMark) {
				inside, after = false, true
			}
			continue
		case bytes.HasPrefix(bare, beginMark):
			out.Write(pending.Bytes())
			pending.Reset()
			inside, after = true, false
			if !placed {
				out.Write(block.Bytes())
				placed = true
			}
			continue
		case bytes.Equal(bare, endMark):
			// An end line with no start line of its own: the end of an
			// older block, left by a write cut short. What came since
			// kakel's block ended was between its marker lines, and is
			// kakel's too.
			pending.Reset()
			continue
		}
		if after {
			pending.Write(l)
		} else {
			out.Write(l)
		}
	}
	// Blank lines after kakel's block at the end are what a write cut
	// short padded it with: dropped.
	if len(bytes.TrimSpace(pending.Bytes())) > 0 {
		out.Write(pending.Bytes())
	}
	if inside {
		return nil, fmt.Errorf("%w: kakel's start line for network %s is there, but its end line %q is not after it, so where kakel's block ends can't be told. "+
			"kakel leaves the file as it is rather than lose your lines: put the end line back after kakel's lines, or delete kakel's lines and its start line",
			ErrNoBlockEnd, b.network, b.end())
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

// AuthNetwork is another kakel network with lines in authorized_keys: its ID,
// its name, and the computers whose keys they are.
type AuthNetwork struct {
	ID, Name  string
	Computers []string
}

// AuthKeysGone is what RemoveAuthKeys did.
type AuthKeysGone struct {
	// Files are the files it took kakel's lines out of, none where there
	// were none.
	Files []string
	// Others are the other kakel networks with lines there, which stay: they
	// may be somebody else's.
	Others []AuthNetwork
	// Note says what couldn't be looked at, "" for nothing.
	Note string
}

// RemoveAuthKeys takes the lines kakel wrote for network, and for each of also,
// out of authorized_keys on the machine c is connected to, for the user signed in, and
// on Windows out of the administrators' file. Every other line stays as it is,
// and where there are none it writes nothing at all.
func RemoveAuthKeys(c *sftp.Client, network string, also ...string) (AuthKeysGone, error) {
	var out AuthKeysGone
	home, err := c.Getwd()
	if err != nil {
		return out, fmt.Errorf("find the home folder: %w", err)
	}
	networks := append([]string{network}, also...)
	m := windowsHome.FindStringSubmatch(home)
	remove := func(name string) error {
		old, _, err := readAuthKeys(c, name)
		if err != nil {
			return err
		}
		out.Others = otherNetworks(out.Others, old, networks)
		for _, n := range networks {
			if !bytes.Contains(old, []byte("kakel network "+n)) {
				continue
			}
			did, err := writeBlock(c, name, authBlock{network: n}, m != nil)
			if err != nil {
				return err
			}
			if did && !slices.Contains(out.Files, name) {
				out.Files = append(out.Files, name)
			}
		}
		return nil
	}
	if err := remove(path.Join(home, ".ssh", "authorized_keys")); err != nil {
		return out, err
	}
	if m != nil {
		if err := remove(adminsAuthKeys(m[1])); err != nil {
			out.Note = "administrators_authorized_keys couldn't be changed (" + err.Error() + "): if this account is an administrator, delete kakel's lines there by hand"
		}
	}
	return out, nil
}

// blockStart is a block's start line: the network's ID and its name. beta.31 to
// beta.33, the ones that wrote blocks, say kakels.
var blockStart = regexp.MustCompile(`^# >>> kakel network ([^:]+): your (?:computers|kakels)' keys for (.*)\. kakel rewrites this block`)

// otherNetworks adds to have the networks with a block in file, other than
// those in not, each with its computers, as the comments of its keys name them.
func otherNetworks(have []AuthNetwork, file []byte, not []string) []AuthNetwork {
	at := -1
	for _, l := range bytes.Split(file, []byte("\n")) {
		l = bytes.TrimSpace(l)
		if of := blockStart.FindSubmatch(l); of != nil {
			at = -1
			id := string(of[1])
			if slices.Contains(not, id) {
				continue
			}
			if at = slices.IndexFunc(have, func(n AuthNetwork) bool { return n.ID == id }); at < 0 {
				at = len(have)
				have = append(have, AuthNetwork{ID: id, Name: string(of[2])})
			}
			continue
		}
		if bytes.HasPrefix(l, []byte("# <<< kakel network ")) {
			at = -1
		}
		if at < 0 {
			continue
		}
		if _, name, ok := bytes.Cut(l, []byte(" kakel:")); ok && !slices.Contains(have[at].Computers, string(name)) {
			have[at].Computers = append(have[at].Computers, string(name))
		}
	}
	return have
}

// writeBlock puts b into the file at name, and reports whether it
// changed it. A link is followed, and the file it names written. With
// inPlace the file is truncated and written where it is; otherwise it
// is written beside it under a name no other writer uses, and moved
// over it. Just before that move the file is read again: when another
// writer changed it meanwhile, b goes into what that one wrote instead,
// so neither loses the other's lines.
func writeBlock(c *sftp.Client, name string, b authBlock, inPlace bool) (bool, error) {
	name, err := followLinks(c, name)
	if err != nil {
		return false, err
	}
	lock, err := lockAuthKeys(c, name)
	if err != nil {
		return false, err
	}
	defer lock.unlock()
	for range 3 {
		old, mode, err := readAuthKeys(c, name)
		if err != nil {
			return false, err
		}
		next, err := b.withBlock(old)
		if err != nil {
			return false, fmt.Errorf("%s: %w", name, err)
		}
		if bytes.Equal(next, old) {
			return false, nil
		}
		if inPlace {
			if beforeAuthWrite != nil {
				beforeAuthWrite(name)
			}
			if err := lock.held(); err != nil {
				return false, fmt.Errorf("write %s: %w", name, err)
			}
			return true, writeInPlace(c, name, next, len(old))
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
		if beforeAuthWrite != nil {
			beforeAuthWrite(name)
		}
		if err := lock.held(); err != nil {
			_ = c.Remove(tmp)
			return false, fmt.Errorf("write %s: %w", name, err)
		}
		if err := replaceWith(c, tmp, name); err != nil {
			return false, err
		}
		return true, nil
	}
	return false, fmt.Errorf("%s kept changing while kakel wrote it: tried 3 times", name)
}

// beforeAuthWrite, when set, is called just before a write looks
// whether it still holds the lock and writes: tests stall a writer
// there.
var beforeAuthWrite func(name string)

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
// lines. Where data is shorter than the file, oldLen bytes long, it
// goes padded with blank lines to that length: a write cut short before
// the file is cut leaves blank lines after kakel's block, never the end
// of the old one, with a key taken out of it. A server that can't cut
// an open file has it emptied and written instead.
func writeInPlace(c *sftp.Client, name string, data []byte, oldLen int) error {
	f, err := c.OpenFile(name, os.O_WRONLY|os.O_CREATE)
	if err != nil {
		return fmt.Errorf("write %s: %w", name, err)
	}
	if fi, err := f.Stat(); err == nil {
		oldLen = max(oldLen, int(fi.Size()))
	}
	padded := data
	if len(data) < oldLen {
		padded = append(slices.Clip(data), bytes.Repeat([]byte("\n"), oldLen-len(data))...)
	}
	_, werr := f.WriteAt(padded, 0)
	if werr == nil {
		if terr := cutInPlace(f, int64(len(data))); terr != nil {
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

// cutInPlace cuts f to n bytes; tests have it fail.
var cutInPlace = func(f *sftp.File, n int64) error { return f.Truncate(n) }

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
// up; lockStale is how long, by this kakel's own clock, a lock must be
// seen unchanged before the kakel that made it is taken to have gone
// without removing it, and it is taken over. lockSettle is how long a
// kakel taking a lock over waits before it looks whether it is its own,
// so of two taking it over at once, the one that wrote last holds it,
// and the other sees that. lockBound is how long a takeover's look and
// write may take: one slower is given up, as its write may have landed
// after the other kakel looked. lockSettle is longer than lockBound, so
// a write that overlaps another's takeover lands before that kakel
// looks again.
var (
	lockWait   = 10 * time.Second
	lockStale  = 60 * time.Second
	lockSettle = 2 * time.Second
	lockBound  = time.Second
)

// lockNow is this kakel's clock, which tests fake. A lock's age is
// never told by its time on the server, whose clock may be behind or
// ahead.
var lockNow = time.Now

// lockSeen is when this kakel first saw each lock it found held, by the
// lock's path, the token in it and its time on the server: a lock that
// changes in any of those is a new one, seen afresh.
var lockSeen struct {
	sync.Mutex
	first, last map[string]time.Time
}

// lockUnchangedFor is how long, by this kakel's clock, it has seen the
// lock at lock holding token, at its time on the server mtime.
func lockUnchangedFor(lock, token string, mtime time.Time) time.Duration {
	lockSeen.Lock()
	defer lockSeen.Unlock()
	now := lockNow()
	if lockSeen.first == nil {
		lockSeen.first, lockSeen.last = map[string]time.Time{}, map[string]time.Time{}
	}
	for k, last := range lockSeen.last {
		if now.Sub(last) > 10*lockStale || last.Sub(now) > 10*lockStale {
			delete(lockSeen.first, k)
			delete(lockSeen.last, k)
		}
	}
	key := lock + "\x00" + token + "\x00" + strconv.FormatInt(mtime.UnixNano(), 10)
	first, ok := lockSeen.first[key]
	if !ok {
		first = now
		lockSeen.first[key] = now
	}
	lockSeen.last[key] = now
	return now.Sub(first)
}

// errLockLost is what a write fails with when the lock it held was
// taken over by another kakel meanwhile: nothing is written then.
var errLockLost = errors.New("kakel no longer held its lock on the file, so it wrote nothing; try again")

// authLock is the lock a kakel holds beside an authorized_keys: the
// file at path, holding token, which no other kakel's lock holds.
type authLock struct {
	c           *sftp.Client
	path, token string
	// since is when it was taken, by this kakel's clock; none says the
	// file is written without a lock, as none could be made.
	since time.Time
	none  bool
}

// held is nil while l is still this kakel's: its file is there and holds
// its token, and it was taken less than half of lockStale ago, so no
// other kakel can have seen it long enough to take it over before the
// write that follows is done.
func (l *authLock) held() error {
	if l.none {
		return nil
	}
	if age := lockNow().Sub(l.since); age > lockStale/2 {
		log.Printf("remote: kakel has held the lock %s for %v, so another kakel may take it over: it writes nothing", l.path, age.Round(time.Second))
		return fmt.Errorf("%w: it held %s for %v", errLockLost, l.path, age.Round(time.Second))
	}
	token, _, err := readLock(l.c, l.path)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		log.Printf("remote: the lock %s is gone while kakel held it: it writes nothing", l.path)
		return fmt.Errorf("%w: %s is gone", errLockLost, l.path)
	case err != nil:
		return fmt.Errorf("look at the lock %s: %w", l.path, err)
	case token != l.token:
		log.Printf("remote: another kakel took the lock %s over while kakel held it: it writes nothing", l.path)
		return fmt.Errorf("%w: %s", errLockLost, l.path)
	}
	return nil
}

// unlock removes l, unless another kakel holds it now: then it is that
// kakel's to remove.
func (l *authLock) unlock() {
	if l.none {
		return
	}
	token, _, err := readLock(l.c, l.path)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		log.Printf("remote: the lock %s was gone before kakel let go of it", l.path)
		return
	case err != nil:
		log.Printf("remote: look at the lock %s before removing it: %v; left as it is", l.path, err)
		return
	case token != l.token:
		log.Printf("remote: the lock %s is another kakel's now: left to it", l.path)
		return
	}
	// On Windows a file can't be removed while another kakel has it
	// open to read its token, which takes a moment: tried a few times.
	var err2 error
	for range 10 {
		if err2 = l.c.Remove(l.path); err2 == nil || errors.Is(err2, fs.ErrNotExist) {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	log.Printf("remote: remove the lock %s: %v", l.path, err2)
}

// lockAuthKeys takes the lock beside the file at name, made over SFTP
// so only one kakel makes it, holding a token of this kakel's own. A
// lock another kakel holds is waited for, up to lockWait, and taken
// over once this kakel has seen it unchanged for lockStale.
//
// Where the server refuses to make the lock and nobody holds one, as in
// a folder this account may write the file in but not make files in,
// the file is written without, and that logged; a file this account
// can't write either fails at once.
func lockAuthKeys(c *sftp.Client, name string) (*authLock, error) {
	lock := name + lockSuffix
	token, err := newToken()
	if err != nil {
		return nil, fmt.Errorf("make a lock for %s: %w", name, err)
	}
	l := &authLock{c: c, path: lock, token: token}
	deadline := time.Now().Add(lockWait)
	pause := 20 * time.Millisecond
	for {
		err := makeLock(c, lock, token)
		if err == nil {
			l.since = lockNow()
			return l, nil
		}
		// SFTP doesn't say a file is there already in a way of its
		// own, so the lock is looked at.
		held, mtime, rerr := readLock(c, lock)
		switch {
		case errors.Is(rerr, fs.ErrNotExist) && errors.Is(err, fs.ErrPermission):
			f, werr := c.OpenFile(name, os.O_WRONLY|os.O_CREATE)
			if werr != nil {
				return nil, fmt.Errorf("write %s: %w", name, werr)
			}
			_ = f.Close()
			log.Printf("remote: no lock for %s, as %s can't be made (%v): writing it without", name, lock, err)
			return &authLock{none: true}, nil
		case errors.Is(rerr, fs.ErrNotExist):
			if _, derr := c.Stat(path.Dir(lock)); derr != nil {
				return nil, fmt.Errorf("write %s: %w", name, err)
			}
			if time.Now().After(deadline) {
				return nil, fmt.Errorf("make the lock %s for %s: %w", lock, name, err)
			}
			// Let go of just now: tried again.
			time.Sleep(pause)
			continue
		case rerr != nil:
			// Read as it was being removed or made, on a server that
			// won't open it then: tried again.
			if time.Now().After(deadline) {
				return nil, fmt.Errorf("look at the lock %s: %w", lock, rerr)
			}
			time.Sleep(pause)
			continue
		}
		if age := lockUnchangedFor(lock, held, mtime); age >= lockStale {
			log.Printf("remote: the lock %s has stayed as it is for %v: the kakel that made it is taken to have gone, and it is taken over", lock, age.Round(time.Second))
			if takeOverLock(c, lock, held, token) {
				l.since = lockNow()
				return l, nil
			}
			continue
		}
		if time.Now().After(deadline) {
			return nil, fmt.Errorf("another kakel is writing %s, and has held its lock %s for over %v. "+
				"If no kakel is writing it, delete %s", name, lock, lockWait, lock)
		}
		time.Sleep(pause)
		pause = min(2*pause, 250*time.Millisecond)
	}
}

// newToken is a token no other kakel's lock holds.
func newToken() (string, error) {
	var tok [16]byte
	if _, err := rand.Read(tok[:]); err != nil {
		return "", err
	}
	return hex.EncodeToString(tok[:]), nil
}

// makeLock makes the lock at lock, holding token, where there is none.
func makeLock(c *sftp.Client, lock, token string) error {
	f, err := c.OpenFile(lock, os.O_WRONLY|os.O_CREATE|os.O_EXCL)
	if err != nil {
		return err
	}
	_, werr := f.Write([]byte(token + "\n"))
	if err := errors.Join(werr, f.Close()); err != nil {
		// It is this kakel's, made just now: removed again.
		_ = c.Remove(lock)
		return err
	}
	return nil
}

// readLock is the token in the lock at lock, "" for none, and its time
// on the server.
func readLock(c *sftp.Client, lock string) (string, time.Time, error) {
	f, err := c.Open(lock)
	if err != nil {
		return "", time.Time{}, err
	}
	defer func() { _ = f.Close() }()
	fi, err := f.Stat()
	if err != nil {
		return "", time.Time{}, err
	}
	raw, err := io.ReadAll(io.LimitReader(f, 256))
	if err != nil {
		return "", time.Time{}, err
	}
	return strings.TrimSpace(string(raw)), fi.ModTime(), nil
}

// takeOverLock takes over the stale lock at lock, holding stale, for
// token, and reports whether this kakel holds it now. It is written over
// only if it still holds stale, and held only if, a moment later, it
// holds token: of two kakels taking it over at once, the one that wrote
// last holds it, and the other sees that.
func takeOverLock(c *sftp.Client, lock, stale, token string) bool {
	start := time.Now()
	if now, _, err := readLock(c, lock); err != nil || now != stale {
		return false
	}
	f, err := c.OpenFile(lock, os.O_WRONLY|os.O_TRUNC)
	if err != nil {
		log.Printf("remote: take over the lock %s: %v", lock, err)
		return false
	}
	_, werr := f.Write([]byte(token + "\n"))
	if err := errors.Join(werr, f.Close()); err != nil {
		log.Printf("remote: take over the lock %s: %v", lock, err)
		return false
	}
	if took := time.Since(start); took > lockBound {
		// Another kakel may have looked before this write landed: given
		// up, and the token taken out again if it is still there.
		log.Printf("remote: taking over the lock %s took %v, over %v: given up, and tried again", lock, took.Round(time.Millisecond), lockBound)
		(&authLock{c: c, path: lock, token: token}).unlock()
		return false
	}
	time.Sleep(lockSettle)
	now, _, err := readLock(c, lock)
	return err == nil && now == token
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
