package netmember

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/marrasen/kakel/internal/filelock"
	"github.com/marrasen/kakel/internal/keyseal"
	"github.com/marrasen/kakel/internal/newfile"
	"github.com/marrasen/kakel/network"
	"github.com/marrasen/kakel/relay"
)

// A network's folder has the network's ID for its name. So a kakel that still runs may
// find another join, or another membership, where its own was: kakel -serve -install
// waits on without its SSH connection, and is run again with a new invite. Each folder
// has a mark of its own (Info.Folder), and what a kakel takes away or writes over is
// its own folder only, looked at with the folder locked.

// ErrNotOurs says that the folder a network was kept in is gone, or is another's now.
var ErrNotOurs = errors.New("another kakel on this computer gave this up, or put a newer one in its place")

const (
	// folderLock is the file in a network's folder that is locked while it is
	// looked at and changed, or taken away.
	folderLock = "folder.lock"
	// folderWait is how long that lock is waited for. It is held for moments.
	folderWait = 5 * time.Second
	// goneSuffix ends the name of a folder that is being removed.
	goneSuffix = ".gone"
)

// Here reports whether the folder of this network is still the one m was opened in. A
// folder that can't be read now counts as still there.
func (m *Member) Here() bool { return !errors.Is(m.isOurs(), ErrNotOurs) }

// isOurs is nil while m's folder holds what m was opened from, and ErrNotOurs when it
// doesn't. Any other error says that this can't be told. A member.json with no folder
// mark is an older kakel's write (v0.12.2-beta.32 and before know none), of this
// folder where it names this kakel's device ID: a join of its own would have new keys,
// and so another ID.
func (m *Member) isOurs() error {
	b, err := readShared(filepath.Join(m.Dir, memberFile))
	if errors.Is(err, fs.ErrNotExist) {
		return ErrNotOurs
	}
	if err != nil {
		return err
	}
	var now Info
	if err := json.Unmarshal(b, &now); err != nil {
		return err
	}
	if told := m.Told(); now.Folder != told.Folder && !(now.Folder == "" && now.Device == told.Device) {
		return ErrNotOurs
	}
	return nil
}

// ours runs do while m's folder is locked and its own: no other kakel takes it away or
// puts another in its place meanwhile. With ErrNotOurs do isn't run.
func (m *Member) ours(do func() error) error {
	return m.locked(func() error {
		if err := m.isOurs(); err != nil {
			return err
		}
		return do()
	})
}

// locked runs do while m's folder is locked: no other kakel on the folder changes
// member.json, takes the folder away or puts another in its place meanwhile. With
// the folder gone it is ErrNotOurs, and do isn't run.
func (m *Member) locked(do func() error) error {
	path := filepath.Join(m.Dir, folderLock)
	for end := time.Now().Add(folderWait); ; time.Sleep(5 * time.Millisecond) {
		f, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE, 0o600)
		if errors.Is(err, fs.ErrNotExist) {
			return ErrNotOurs
		}
		if err != nil {
			return fmt.Errorf("lock the network's folder: %w", err)
		}
		ok, err := filelock.Try(f)
		if err == nil && ok {
			// The folder may have gone while the lock was waited for, and this one
			// with it.
			mine, merr := f.Stat()
			now, nerr := os.Stat(path)
			if merr != nil || nerr != nil || !os.SameFile(mine, now) {
				_ = filelock.Unlock(f)
				_ = f.Close()
				continue
			}
		}
		if ok || errors.Is(err, filelock.ErrUnsupported) {
			defer func() { _ = filelock.Unlock(f); _ = f.Close() }()
			return do()
		}
		_ = f.Close()
		if err != nil {
			return fmt.Errorf("lock the network's folder: %w", err)
		}
		if time.Now().After(end) {
			return errors.New("another kakel on this computer keeps the network's folder busy")
		}
	}
}

// Leave takes this kakel's copy of the network away, its keys with it. It does not
// take the kakel out of the roster: an admin kakel does. A newer join or membership
// that has its place is left alone (ErrNotOurs). What this computer noted of the
// items of its vault file kept on this computer only stays beside the folder
// (keptFile), so that joining again doesn't send one.
func (m *Member) Leave() error {
	gone, told := m.Dir, m.Told()
	err := m.ours(func() error {
		dropKeys(m.Dir, m.Info.Network)
		gone = goneFolder(m.Dir)
		return nil
	})
	switch {
	case errors.Is(err, ErrNotOurs):
		// Taken away already. What something wrote there since, as it went, goes.
		return removeAside(m.Dir, nil, false)
	case err != nil && there(filepath.Join(m.Dir, memberFile)):
		return err
	}
	if gone == m.Dir {
		// It didn't move while it was locked: on Windows the lock file open in it
		// holds it in its place. It moves now, unlocked, and a newer one that took
		// its place meanwhile goes back.
		return removeAside(m.Dir, &told, true)
	}
	return removeFolder(gone)
}

// removeAside removes the folder dir, which is told's, or with told nil, the place
// of a folder that was taken away, where something wrote as it went. Never by its
// name: a newer join or membership may settle there at any moment (settle), and
// would go with it. It is moved out of the place in one step first, and put back
// where it turns out to be such a one (ErrNotOurs). One that can't be moved, as
// while another program has a file in it open, is removed by its name with byName,
// and else stays, for settle to take away.
func removeAside(dir string, told *Info, byName bool) error {
	if !leftBy(dir, told) {
		return ErrNotOurs
	}
	if _, err := os.Stat(dir); errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	gone := goneFolderSoon(dir)
	if gone == dir {
		if !byName {
			return nil
		}
		return removeFolder(dir)
	}
	if !leftBy(gone, told) {
		if err := os.Rename(gone, dir); err != nil {
			// DropHalfJoined puts it back at the next start.
			return fmt.Errorf("a newer copy of the network took the place of the one that went, and couldn't be put back from %s: %w", gone, err)
		}
		return ErrNotOurs
	}
	return removeFolder(gone)
}

// leftBy reports whether the folder at dir may go with told's: member.json there is
// told's, or there is none. With told nil only none is.
func leftBy(dir string, told *Info) bool {
	b, err := readShared(filepath.Join(dir, memberFile))
	if errors.Is(err, fs.ErrNotExist) {
		return true
	}
	if err != nil || told == nil {
		return false
	}
	var i Info
	if json.Unmarshal(b, &i) != nil {
		return true
	}
	return i.Network == told.Network && (i.Folder == told.Folder || i.Folder == "" && i.Device == told.Device)
}

// renameFolder is os.Rename for a network's folder; a test has it fail, as it does
// on Windows while a file in the folder is open.
var renameFolder = os.Rename

// goneFolder moves the folder dir out of its place, so that it goes as one, and returns
// where it is now: dir still where it can't be moved, as on Windows while a file in it
// is open.
func goneFolder(dir string) string {
	to := filepath.Join(filepath.Dir(dir), "."+strings.TrimPrefix(filepath.Base(dir), ".")+"."+network.NewID()+goneSuffix)
	if err := renameFolder(dir, to); err != nil {
		return dir
	}
	return to
}

// goneFolderSoon is goneFolder, tried again for a second while the folder can't be
// moved, as on Windows while another program has a file in it open for a moment.
func goneFolderSoon(dir string) string {
	gone := dir
	_ = newfile.Again(func() error {
		if gone = goneFolder(dir); gone == dir {
			return errors.New("not moved")
		}
		return nil
	})
	return gone
}

// putBack puts gone, a folder moved out of its place in Base(root) to look at it,
// back where it was, where it holds a member.json and its keys and nothing has
// taken its place: kakel stopped before it put back a newer join or membership
// (removeAside). One that went as this kakel left has no keys any more (Leave), and
// is not put back. It reports whether it did.
func putBack(root, gone string) (bool, error) {
	name, ok := strings.CutSuffix(strings.TrimPrefix(filepath.Base(gone), "."), goneSuffix)
	id, mark, two := strings.Cut(name, ".")
	if !ok || !two || !network.ValidID(id) || !network.ValidID(mark) {
		return false, nil
	}
	if !there(filepath.Join(gone, memberFile)) || !there(filepath.Join(gone, keysFile)) {
		return false, nil
	}
	to := filepath.Join(Base(root), id)
	if there(filepath.Join(to, memberFile)) {
		return false, nil
	}
	// What is left there, with no member.json, is nothing (as settle takes it).
	if err := os.RemoveAll(to); err != nil {
		return false, err
	}
	return true, os.Rename(gone, to)
}

// dropKeys removes what the keyring holds of the network kept in dir.
func dropKeys(dir, network string) {
	_ = keyseal.Remove(filepath.Join(dir, keysFile), keyID(network))
	_ = keyseal.Remove(filepath.Join(dir, nextKeysFile), nextKeyID(network))
	_ = keyseal.Remove(filepath.Join(dir, oldKeysFile), oldKeyID(network))
	_ = keyseal.Remove(filepath.Join(dir, rotationFile), rotationID(network))
	_ = keyseal.Remove(filepath.Join(dir, codeFile), codeID(network))
}

// removeFolder removes dir. A sync on its way may write a file as the folder goes.
func removeFolder(dir string) error {
	err := os.RemoveAll(dir)
	for try := 0; err != nil && try < 3; try++ {
		time.Sleep(20 * time.Millisecond)
		err = os.RemoveAll(dir)
	}
	return err
}

// drop removes a network's folder that is being made and its key in the keyring.
func drop(dir, network string) error {
	if _, err := os.Stat(dir); errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	dropKeys(dir, network)
	return removeFolder(dir)
}

// withdrawFor is how long KeepWithdrawing tries, and withdrawAgain how long it waits
// between two tries. Tests change them.
var (
	withdrawFor   = 20 * time.Second
	withdrawAgain = 500 * time.Millisecond
)

// WithdrawFor sets how long KeepWithdrawing tries, for a test, and returns what it was.
func WithdrawFor(d time.Duration) time.Duration {
	was := withdrawFor
	withdrawFor = d
	return was
}

// KeepWithdrawing is Withdraw, tried again for a while: the hub may be starting again
// just now, and it knows of open invites only once the kakel that made this one has
// told it. It needs nothing of the join's folder, so that can be gone already.
func (m *Member) KeepWithdrawing(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, withdrawFor)
	defer cancel()
	for {
		err := m.Withdraw(ctx)
		if err == nil || errors.Is(err, ErrInNetwork) || relay.AnsweredStatus(err) == http.StatusGone {
			return err
		}
		if !sleepCtx(ctx, withdrawAgain) {
			return err
		}
		log.Printf("network: cancel the join: %v; trying again", err)
	}
}
