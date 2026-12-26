package netmember

import (
	"bytes"
	json "encoding/json/v2"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"time"

	"github.com/marrasen/kakel/network"
)

// Wrong PINs (review/phone-kakel-plan.md, "The PIN"). Each computer counts
// the wrong PINs tried for each phone, over all its browsers, connections and
// hubs. After five it waits 1 minute, then 5, then 30; after ten it locks the
// phone (LockPhone), until a laptop or desktop unlocks it or a new PIN is
// chosen.
//
// The count is raised, and on the disk with the wait it brings, before the
// slow hash runs, and only one hash runs at once for a phone. So tries side by side wait their turn,
// and each finds the count the one before it left. The counts are kept in the
// network's folder: kakel restarted, or killed while it hashed, goes on from
// where it was, and its waits with it. A file that can't be read refuses every
// try; one that is damaged is set aside and the counts start again, as only
// somebody who can write this computer's files can damage it.

// phonePINsFile holds the counts, in the network's folder.
const phonePINsFile = "phone-pins.json"

// How many wrong PINs a phone may have.
const (
	// PINTriesBeforeWait are the wrong PINs before the first wait.
	PINTriesBeforeWait = 5
	// PINTriesBeforeLock are the wrong PINs that lock the phone.
	PINTriesBeforeLock = 10
)

// PINWaitAfter is how long a phone waits after wrong wrong PINs in a row,
// 0 for none: a minute after five, five after six, and half an hour after
// more.
func PINWaitAfter(wrong int) time.Duration {
	switch {
	case wrong < PINTriesBeforeWait:
		return 0
	case wrong == PINTriesBeforeWait:
		return time.Minute
	case wrong == PINTriesBeforeWait+1:
		return 5 * time.Minute
	}
	return 30 * time.Minute
}

// PINTry is where a phone's PIN stands on this computer, and what a try of
// it found.
type PINTry struct {
	// Right says the PIN tried was the one: the count starts again.
	Right bool
	// Left is how many wrong PINs may still be tried before a wait.
	Left int
	// Wait is how long until another PIN may be tried, 0 for none.
	Wait time.Duration
	// Tried says the PIN was hashed: it was right, or one more wrong one.
	Tried bool
	// Locked says the phone is locked: no PIN is tried until a laptop or
	// desktop unlocks it, or gives it a new PIN.
	Locked bool
}

// pinCount is one phone's count on this computer.
type pinCount struct {
	// Salt is the salt of the PIN counted against: a new PIN starts again.
	Salt []byte `json:"salt"`
	// Wrong are the wrong PINs since the last right one.
	Wrong int `json:"wrong"`
	// Until is when the wait ends, in Unix milliseconds, 0 for none.
	Until int64 `json:"until,omitzero"`
	// Lock is the lock this computer wrote as the count reached ten, ""
	// while none is written: once a laptop or desktop clears it, the count
	// starts again.
	Lock string `json:"lock,omitzero"`
}

// pinTurnWait is how long a try waits for the one before it on the same
// phone. Past it, it is told to wait a moment.
const pinTurnWait = 10 * time.Second

// pinTurns hold one place for each phone of each network's folder: a try
// takes it for as long as it runs.
var pinTurns sync.Map

// pinCounted is called as a try is counted, before its hash, for a test to
// stop it there as a kakel killed then is: false stops it with
// errPINStopped. Nil goes on.
var pinCounted func() bool

// errPINStopped is a try stopped by pinCounted.
var errPINStopped = errors.New("the try was stopped before its hash")

// pinNow is the time, for a test to move on.
var pinNow = time.Now

// pinTurn is the place of the phone id in m's folder.
func (m *Member) pinTurn(id string) chan struct{} {
	v, _ := pinTurns.LoadOrStore(m.Dir+"\x00"+id, make(chan struct{}, 1))
	return v.(chan struct{})
}

// readPINs reads the counts. A file that isn't there is none.
func (m *Member) readPINs() (map[string]pinCount, error) {
	path := filepath.Join(m.Dir, phonePINsFile)
	b, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return map[string]pinCount{}, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read the count of wrong PINs: %w", err)
	}
	out := map[string]pinCount{}
	if err := json.Unmarshal(b, &out); err != nil {
		log.Printf("network: %s can't be read (%v): it is moved to %s.damaged, and the count of wrong PINs starts again", phonePINsFile, err, phonePINsFile)
		if err := os.Rename(path, path+".damaged"); err != nil {
			return nil, fmt.Errorf("set aside the damaged count of wrong PINs: %w", err)
		}
		return map[string]pinCount{}, nil
	}
	return out, nil
}

// writePINs keeps the counts, of the phones of the roster r alone.
func (m *Member) writePINs(r *network.Roster, counts map[string]pinCount) error {
	for id := range counts {
		if !slices.ContainsFunc(r.Phones, func(p network.Phone) bool { return p.ID == id }) {
			delete(counts, id)
		}
	}
	b, err := json.Marshal(counts)
	if err != nil {
		return err
	}
	if err := writeWhole(filepath.Join(m.Dir, phonePINsFile), b); err != nil {
		return fmt.Errorf("keep the count of wrong PINs: %w", err)
	}
	return nil
}

// pinState is where the phone id's PIN stands: the roster's PIN, whether a
// computer of the network locked the phone, and the count as it counts now.
type pinState struct {
	r      *network.Roster
	pin    network.PhonePIN
	locked bool
	count  pinCount
	// capped says the count's wait was longer than the longest, as after
	// the wall clock went back, and was cut to it: to be written.
	capped bool
}

// pinState reads where the phone id's PIN stands, with counts as read. A new
// PIN, or a lock of this computer's that was cleared, starts the count again.
func (m *Member) pinState(id string, counts map[string]pinCount) (pinState, error) {
	r, err := m.Roster()
	if err != nil {
		return pinState{}, err
	}
	k, ok := r.PhoneKakelOf(id)
	if !ok || k.PIN == nil {
		return pinState{}, errNoPIN
	}
	locked, err := m.PhoneLocked(id)
	if err != nil {
		return pinState{}, err
	}
	cleared, err := m.phoneUnlocked(id)
	if err != nil {
		return pinState{}, err
	}
	c := counts[id]
	if !bytes.Equal(c.Salt, k.PIN.Salt) || c.Lock != "" && slices.Contains(cleared, c.Lock) {
		c = pinCount{Salt: k.PIN.Salt}
	}
	// The end of a wait is the wall clock's: one set back never makes it
	// longer than the longest there is.
	capped := false
	if most := pinNow().Add(PINWaitAfter(PINTriesBeforeLock)).UnixMilli(); c.Until > most {
		c.Until, capped = most, true
	}
	return pinState{r: r, pin: *k.PIN, locked: locked, count: c, capped: capped}, nil
}

// answer is what st says to a try, before it is hashed: locked, a wait, or
// the tries left.
func (st pinState) answer(now time.Time) PINTry {
	switch {
	case st.locked || st.count.Wrong >= PINTriesBeforeLock:
		return PINTry{Locked: true}
	case st.count.Until > now.UnixMilli():
		// Rounded up, so a wait is never said as none.
		secs := (st.count.Until - now.UnixMilli() + 999) / 1000
		return PINTry{Wait: time.Duration(secs) * time.Second}
	}
	return PINTry{Left: max(0, PINTriesBeforeWait-st.count.Wrong)}
}

// PhonePIN is where the phone id's PIN stands on this computer, without
// trying one. With no PIN, or what it needs unread, it is an error.
func (m *Member) PhonePIN(id string) (PINTry, error) {
	counts, err := m.readPINs()
	if err != nil {
		return PINTry{}, err
	}
	st, err := m.pinState(id, counts)
	if err != nil {
		return PINTry{}, err
	}
	if st.capped {
		// Written cut, so it ends.
		err := m.locked(func() error {
			counts, err := m.readPINs()
			if err != nil {
				return err
			}
			if st, err = m.pinState(id, counts); err != nil || !st.capped {
				return err
			}
			counts[id] = st.count
			return m.writePINs(st.r, counts)
		})
		if err != nil {
			return PINTry{}, err
		}
	}
	return st.answer(pinNow()), nil
}

// TryPhonePIN tries pin as the phone id's PIN. It is counted before it is
// hashed, and only one try runs at once for a phone; a phone locked, or that
// waits, has nothing hashed. The tenth wrong PIN in a row locks it
// (LockPhone). A PIN that isn't six digits is wrong, and an empty one is no
// try. An error says the try couldn't be counted, or what it needs read, and
// the PIN wasn't tried.
func (m *Member) TryPhonePIN(id, pin string) (PINTry, error) {
	turn := m.pinTurn(id)
	select {
	case turn <- struct{}{}:
		defer func() { <-turn }()
	case <-time.After(pinTurnWait):
		return PINTry{Wait: time.Second}, nil
	}
	if pin == "" {
		return m.PhonePIN(id)
	}
	// Checked and raised under the folder's lock, before the hash, with the
	// wait it brings if it is wrong: a kakel stopped while it hashed has
	// counted the try, and waits.
	var st pinState
	var early *PINTry
	err := m.locked(func() error {
		counts, err := m.readPINs()
		if err != nil {
			return err
		}
		if st, err = m.pinState(id, counts); err != nil {
			return err
		}
		if a := st.answer(pinNow()); a.Locked || a.Wait > 0 {
			early = &a
			if st.capped {
				counts[id] = st.count
				return m.writePINs(st.r, counts)
			}
			return nil
		}
		st.count.Wrong++
		if w := PINWaitAfter(st.count.Wrong); w > 0 && st.count.Wrong < PINTriesBeforeLock {
			st.count.Until = pinNow().Add(w).UnixMilli()
		}
		counts[id] = st.count
		return m.writePINs(st.r, counts)
	})
	if err != nil {
		return PINTry{}, err
	}
	if early != nil {
		if early.Locked && !st.locked {
			// Ten wrong, and no lock in the records: written now.
			return m.pinLock(id), nil
		}
		return *early, nil
	}
	if pinCounted != nil && !pinCounted() {
		return PINTry{}, errPINStopped
	}
	right := CheckPIN(pin) == nil && st.pin.Matches(id, pin)
	var count pinCount
	none := false
	err = m.locked(func() error {
		counts, err := m.readPINs()
		if err != nil {
			return err
		}
		now, err := m.pinState(id, counts)
		if err != nil {
			return err
		}
		if !bytes.Equal(now.pin.Salt, st.pin.Salt) {
			// A new PIN came while this one was hashed: it starts again,
			// and this try is none, whatever it found.
			count, right, none = now.count, false, true
			return nil
		}
		count = now.count
		if !right {
			// Counted, and its wait written, before the hash.
			return nil
		}
		count = pinCount{Salt: st.pin.Salt}
		delete(counts, id)
		return m.writePINs(now.r, counts)
	})
	if err != nil {
		// The count was raised: a right PIN not noted as right is tried
		// again, a wrong one counts.
		return PINTry{}, err
	}
	switch {
	case right:
		return PINTry{Right: true, Tried: true}, nil
	case count.Wrong >= PINTriesBeforeLock:
		got := m.pinLock(id)
		got.Tried = true
		return got, nil
	}
	got := pinState{pin: st.pin, count: count}.answer(pinNow())
	got.Tried = !none
	return got, nil
}

// pinLock locks the phone id after ten wrong PINs, and notes the lock with the
// count. One that can't be written is logged, and the phone is locked all the
// same: the next try writes it again.
func (m *Member) pinLock(id string) PINTry {
	lock, err := m.lockPhone(id)
	if err != nil {
		log.Printf("network: lock %s after %d wrong PINs: %v; no PIN is tried until it is", m.phoneCalled(id), PINTriesBeforeLock, err)
		return PINTry{Locked: true}
	}
	err = m.locked(func() error {
		counts, err := m.readPINs()
		if err != nil {
			return err
		}
		st, err := m.pinState(id, counts)
		if err != nil {
			return err
		}
		if st.count.Wrong < PINTriesBeforeLock {
			return nil
		}
		st.count.Lock = lock
		counts[id] = st.count
		return m.writePINs(st.r, counts)
	})
	if err != nil {
		log.Printf("network: note the lock of %s: %v", m.phoneCalled(id), err)
	}
	return PINTry{Locked: true}
}
