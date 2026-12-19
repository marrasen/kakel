package network

import (
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"math/rand/v2"
	"os"
	"path/filepath"
	"slices"
	"time"

	"github.com/marrasen/kakel/internal/filelock"
)

// Two processes may have one store open: the window and kakel -serve, or a
// second kakel told to run alone. So what checks the store and then writes
// it does both with the store's lock held, on the file lockFile. The system
// lets go of it when a process ends, however it ends.
//
// The file also says when each folder was last changed, with a number that
// is another after every change (marks). What a store remembers of a folder
// counts only while that number stands. The folder's own time of change
// can't tell as much: some disks never change it, or keep it to two seconds.
// It is looked at too, for a kakel from before there was a lock.
const (
	lockFile = "lock"
	// turnFile is locked by the one who is next: else a process that writes
	// all the time would take the lock again before another saw it free.
	turnFile = "lock.next"
)

const (
	// writeWait is how long a write waits for the lock. No write holds it
	// for longer than about putsFor, so a longer wait means that a process
	// was stopped while it held it.
	writeWait = 5 * time.Second
	// readWait is how long a read does. It then goes on without.
	readWait = 300 * time.Millisecond
	// putsFor is how long PutRecords holds the lock before others get it.
	putsFor = 200 * time.Millisecond
)

var (
	// ErrBusy says another process held the store for too long.
	ErrBusy = errors.New("network: another kakel on this computer keeps the network's copy busy")
	// ErrChanged says the copy held is no longer the one that was decided on.
	ErrChanged = errors.New("network: the copy held was changed meanwhile")
)

// markedDirs are the folders a mark is kept for, by their place in marks.
// New ones go last.
var markedDirs = []string{dirRecords, dirHeads, dirKeys, dirOutbox, dirVouch, dirOutSent}

// marks is what lockFile holds: the highest number used in a file's name,
// so that none is used twice, and a mark for each of markedDirs.
type marks struct {
	seq  uint64
	dirs [6]uint64
}

// holding is the store's lock, held.
type holding struct {
	f     *os.File
	marks marks
	// listed are the folders looked at since the lock was taken: nobody else
	// changes them now.
	listed map[string]bool
}

// readMarks reads marks from f, zero when there are none yet.
func readMarks(f io.ReaderAt) marks {
	var m marks
	// It is as long as the last mark written reaches.
	b := make([]byte, 8*(1+len(m.dirs)))
	_, _ = f.ReadAt(b, 0)
	m.seq = binary.LittleEndian.Uint64(b)
	for i := range m.dirs {
		m.dirs[i] = binary.LittleEndian.Uint64(b[8*(i+1):])
	}
	return m
}

// marksNow are the marks as they are now, without the lock.
func (s *Store) marksNow() marks {
	if s.hold != nil {
		return s.hold.marks
	}
	f, err := os.Open(filepath.Join(s.dir, lockFile))
	if err != nil {
		return marks{}
	}
	defer func() { _ = f.Close() }()
	return readMarks(f)
}

// lock takes the store's lock, waiting as long as wait for it. It fails with
// ErrBusy after that.
func (s *Store) lock(wait time.Duration) (*holding, error) {
	by := time.Now().Add(wait)
	take := func(name string) (*os.File, error) {
		f, err := os.OpenFile(filepath.Join(s.dir, name), os.O_RDWR|os.O_CREATE, 0o600)
		if err != nil {
			return nil, fmt.Errorf("network: lock the store: %w", err)
		}
		for pause := 200 * time.Microsecond; ; pause = min(2*pause, 5*time.Millisecond) {
			ok, err := filelock.Try(f)
			if ok || errors.Is(err, filelock.ErrUnsupported) {
				// Without locks, the marks and the folders' times are what
				// there is to go by.
				return f, nil
			}
			if err != nil {
				_ = f.Close()
				return nil, fmt.Errorf("network: lock the store: %w", err)
			}
			if !time.Now().Before(by) {
				_ = f.Close()
				return nil, ErrBusy
			}
			time.Sleep(pause)
		}
	}
	next, err := take(turnFile)
	if err != nil {
		return nil, err
	}
	f, err := take(lockFile)
	letGo(next)
	if err != nil {
		return nil, err
	}
	return &holding{f: f, marks: readMarks(f), listed: map[string]bool{}}, nil
}

// letGo lets go of the lock on f, and closes it.
func letGo(f *os.File) {
	_ = filelock.Unlock(f)
	_ = f.Close()
}

// held runs do with the store's lock held: no other process changes the
// store until it is over. s.mu is held when it is called, and while do
// runs, but not while the lock is waited for: another process may hold it
// for seconds, and this one's reads go on meanwhile. do reads what it
// goes by anew.
func (s *Store) held(do func() error) error {
	if s.hold != nil {
		return do()
	}
	s.mu.Unlock()
	h, err := s.lock(writeWait)
	s.mu.Lock()
	if err != nil {
		return err
	}
	s.seq = max(s.seq, h.marks.seq)
	s.hold = h
	defer func() {
		s.hold = nil
		if h.marks.seq < s.seq {
			h.marks.seq = s.seq
			_ = h.write(0, s.seq)
		}
		for d := range h.listed {
			if f := s.folders[d]; f != nil && f.ours {
				// So the folder's time is not what this store goes by next.
				f.look(s.dir, d)
			}
		}
		letGo(h.f)
	}()
	return do()
}

// write writes the number at place i of the marks.
func (h *holding) write(i int, v uint64) error {
	_, err := h.f.WriteAt(binary.LittleEndian.AppendUint64(nil, v), int64(8*i))
	return err
}

// touch says that d is about to be changed, so every other process lists it
// again. Nothing is changed when it can't be said.
func (s *Store) touch(d string) error {
	i := slices.Index(markedDirs, d)
	if i < 0 {
		return nil
	}
	mark := rand.Uint64() | 1
	if err := s.hold.write(i+1, mark); err != nil {
		return fmt.Errorf("network: mark the store: %w", err)
	}
	s.hold.marks.dirs[i] = mark
	if f := s.folders[d]; f != nil {
		f.mark, f.ours = mark, true
	}
	return nil
}

// markOf is d's mark in m.
func (m marks) markOf(d string) uint64 {
	if i := slices.Index(markedDirs, d); i >= 0 {
		return m.dirs[i]
	}
	return 0
}

// reading runs read, which reads what the store's folders hold. Another
// process may take a file away after its name was read: then read starts
// over from new lists, and at last with the lock held.
func (s *Store) reading(read func() error) error {
	err := read()
	for try := 0; (errors.Is(err, fs.ErrNotExist) || errors.Is(err, errUnsound)) && s.hold == nil && try < 2; try++ {
		for _, f := range s.folders {
			f.gone = true
		}
		if try == 0 {
			err = read()
		} else if lerr := s.held(func() error { err = read(); return nil }); lerr != nil {
			return lerr
		}
	}
	return err
}

// entries are the names in d, as they were at one moment. all says that
// nobody can have changed d meanwhile.
func (s *Store) entries(d string) (es []entry, m marks, all bool, err error) {
	if s.hold != nil {
		es, err = s.list(d)
		return es, s.hold.marks, true, err
	}
	wait := readWait
	if s.stuck {
		// It held up the last read for nothing already.
		wait = 0
	}
	h, err := s.lock(wait)
	if s.stuck = err != nil; err == nil {
		s.seq = max(s.seq, h.marks.seq)
		defer letGo(h.f)
		es, err = s.list(d)
		return es, h.marks, true, err
	}
	// Without the lock. A list read while files come and go may lack a
	// record that has one all along, so two in a row must be the same.
	es, err = s.list(d)
	for range 10 {
		if err != nil {
			break
		}
		was := es
		es, err = s.list(d)
		if slices.EqualFunc(was, es, func(a, b entry) bool { return a.name == b.name }) {
			break
		}
	}
	return es, marks{}, false, err
}
