package secrets

import (
	"errors"
	"fmt"
	"log"
	"math/rand/v2"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/marrasen/kakel/internal/filelock"
)

// The lock across processes on the vault file and the file of the items kept
// on this computer only.
//
// Two kakels on one computer may have the same secrets open: the desktop app
// and kakel -serve, or two windows started apart. Each read of the two files
// that may lead to a write, and each write, is done with a lock that the
// other kakels see, so none reads one file before another kakel's write and
// the other after it. A move between the two files (ApplySync) is three
// writes, and another kakel that read between them took a move cut by a stop
// for one in the middle, and settled it the wrong way: the moved item was lost
// (settleMoves).
//
// The lock is a file of its own beside the vault file, so it is the same for
// every kakel that opens these secrets, and so no file that is written by a
// rename is the one locked. The system lets go of it when the process ends,
// however it ends (internal/filelock). A lock that isn't had in time is an
// error, said and logged, and nothing is read or written without it. Where the
// disk has no such locks, or the folder can't be written, which no write could
// then either, kakel goes on without it, and logs that once.

// LockWait is how long a read or a change waits for another kakel's. None
// holds the lock for longer than its writes take. A test shortens it.
var LockWait = 10 * time.Second

// ErrBusy says that another kakel on this computer held the secrets for
// longer than LockWait.
var ErrBusy = errors.New("secrets: another kakel on this computer is busy with the secrets")

// lockName is the lock file of the vault file at path.
func lockName(path string) string {
	return filepath.Join(filepath.Dir(path), "."+filepath.Base(path)+".lock")
}

// noLocksSaid says that going on without a lock was logged, for each
// folder: once.
var noLocksSaid sync.Map

// lockFiles takes the lock on the vault's two files; the func it returns
// lets go of it. The caller holds v.mu, and calls it before anything is read
// that a write may follow.
//
// While it waits for another kakel's lock it lets go of v.mu, so what reads
// the vault as it is held, as Locked and ItemsRead, never waits behind a
// disk or a process that is stuck: a goroutine that waits here holds nothing
// up but itself (#557). The vault may change meanwhile, as another window
// locks it: once open, and locked by the time the lock is had, it is
// ErrLocked.
func (v *Vault) lockFiles() (func(), error) {
	path := lockName(v.path)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return v.withoutLock(path, err)
	}
	f, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE, 0o600)
	if err != nil {
		return v.withoutLock(path, err)
	}
	by := time.Now().Add(LockWait)
	open, waited := v.data != nil, false
	for pause := time.Millisecond; ; pause = min(2*pause, 20*time.Millisecond) {
		ok, err := filelock.Try(f)
		switch {
		case ok && waited && open && v.data == nil:
			_ = filelock.Unlock(f)
			_ = f.Close()
			return nil, ErrLocked
		case ok:
			return func() {
				_ = filelock.Unlock(f)
				_ = f.Close()
			}, nil
		case errors.Is(err, filelock.ErrUnsupported):
			_ = f.Close()
			return v.withoutLock(path, err)
		case err != nil:
			_ = f.Close()
			log.Printf("secrets: lock %s: %v", path, err)
			return nil, fmt.Errorf("secrets: lock the secrets: %w", err)
		case !time.Now().Before(by):
			_ = f.Close()
			log.Printf("secrets: %s was held by another process for over %v: nothing is read or written", path, LockWait)
			return nil, ErrBusy
		}
		// Not all at one moment, so none waits for ever. A vault that is
		// open is let go of meanwhile; one being opened, as Unlock does, is
		// kept, as it is in between.
		if open {
			waited = true
			v.mu.Unlock()
		}
		time.Sleep(pause/2 + rand.N(pause))
		if open {
			v.mu.Lock()
		}
	}
}

// withoutLock goes on without the lock at path, which why says can't be had
// on this disk, and logs that once.
func (v *Vault) withoutLock(path string, why error) (func(), error) {
	if _, said := noLocksSaid.LoadOrStore(filepath.Dir(path), true); !said {
		log.Printf("secrets: there is no lock on the secrets in %s, and two kakels that change them at one moment may lose a change: %v", filepath.Dir(path), why)
	}
	return func() {}, nil
}
