package netmember

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"path/filepath"
	"slices"
	"sync"

	"github.com/marrasen/kakel/network"
)

// secretsYesFile keeps the versions of the roster whose synced secrets this
// computer's user agreed to (secretstrust.go). It is a file of its own, read each
// time: another kakel on the folder writes all of member.json as it read it once,
// and a yes that was taken back would be there again.
const secretsYesFile = "secretsyes.json"

// secretsYesLock is locked by the process that changes secretsYesFile, as hubsLock
// is for hubsFile, and secretsYesMu guards it in this one.
const secretsYesLock = "secretsyes.lock"

var secretsYesMu sync.RWMutex

// mostYeses is how many are kept. One that never stood is of no use, and is kept
// only as that isn't known as it is signed.
const mostYeses = 32

// secretsYes is a yes to one version of the roster.
type secretsYes struct {
	Version uint64 `json:"version"`
	Roster  []byte `json:"roster"`
}

// yesTo is a yes to r, a version that was signed.
func yesTo(r *network.Roster) secretsYes { return secretsYes{Version: r.Version, Roster: r.Hash()} }

type secretsYeses []secretsYes

// has reports whether one of them is to r.
func (y secretsYeses) has(r *network.Roster) bool {
	return slices.ContainsFunc(y, func(s secretsYes) bool {
		return s.Version == r.Version && len(s.Roster) > 0 && bytes.Equal(s.Roster, r.Hash())
	})
}

// secretsYeses are those kept.
func (m *Member) secretsYeses() (secretsYeses, error) {
	secretsYesMu.RLock()
	defer secretsYesMu.RUnlock()
	return m.readYeses()
}

// readYeses is secretsYeses with secretsYesMu held. A damaged file counts as none:
// then the user is asked.
func (m *Member) readYeses() (secretsYeses, error) {
	b, err := readShared(filepath.Join(m.Dir, secretsYesFile))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", secretsYesFile, err)
	}
	var y secretsYeses
	if err := json.Unmarshal(b, &y); err != nil {
		log.Printf("network: %s is damaged, and starts anew: %v", secretsYesFile, err)
		return nil, nil
	}
	return y, nil
}

// changeYeses puts what f makes of those kept in their place, and returns what was
// there.
func (m *Member) changeYeses(f func(was secretsYeses) secretsYeses) (was secretsYeses, err error) {
	secretsYesMu.Lock()
	defer secretsYesMu.Unlock()
	free, err := m.lockOf(secretsYesLock, secretsYesFile)
	if err != nil {
		return nil, err
	}
	defer free()
	if was, err = m.readYeses(); err != nil {
		return nil, err
	}
	now := f(slices.Clone(was))
	if slices.EqualFunc(was, now, func(a, b secretsYes) bool { return a.Version == b.Version && bytes.Equal(a.Roster, b.Roster) }) {
		return was, nil
	}
	b, err := json.Marshal(now)
	if err != nil {
		return nil, err
	}
	m.sweepOf(secretsYesFile)
	if err := writeWhole(filepath.Join(m.Dir, secretsYesFile), b); err != nil {
		return nil, fmt.Errorf("keep what you agreed to for the synced passwords, notes and SSH keys: %w", err)
	}
	return was, nil
}

// agree keeps that this computer's user agrees to what r, a signed version, says of
// the synced secrets. Call it before anybody is given r, so that a crash loses
// nothing, and only for a version that says what its user was shown.
func (m *Member) agree(r *network.Roster) error {
	y := yesTo(r)
	_, err := m.changeYeses(func(was secretsYeses) secretsYeses {
		if was.has(r) {
			return was
		}
		if was = append(was, y); len(was) <= mostYeses {
			return was
		}
		// One that isn't in the network goes first.
		i := 0
		if _, rs, err := m.chain(); err == nil {
			i = max(0, slices.IndexFunc(was[:len(was)-1], func(s secretsYes) bool {
				return !slices.ContainsFunc(rs, secretsYeses{s}.has)
			}))
		}
		return slices.Delete(was, i, i+1)
	})
	return err
}

// disagree takes back all that this computer's user agreed to, and returns it.
func (m *Member) disagree() (was secretsYeses, err error) {
	return m.changeYeses(func(secretsYeses) secretsYeses { return nil })
}

// agreeAgain puts back was, which disagree took back, as what it was for didn't
// happen.
func (m *Member) agreeAgain(was secretsYeses) error {
	_, err := m.changeYeses(func(now secretsYeses) secretsYeses {
		if len(now) > 0 {
			return now
		}
		return was
	})
	return err
}
