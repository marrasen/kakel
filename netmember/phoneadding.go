package netmember

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"os"
	"path/filepath"
	"slices"

	"github.com/marrasen/kakel/network"
)

// A phone is added in several steps: its key is kept, a roster version
// with it is signed, and every relay takes that version. Cut short
// anywhere among them, the phone may be on one relay and not on another,
// or on one that is away, so nobody knows yet whether it is in the
// network. Its key is not deleted until that is known: a phone in the
// network whose key is gone stays there with no name and no way to show
// its codes.
//
// So this kakel notes each phone it starts to add in a file, and takes
// the note out once the phone's first code shows. A phone still noted is
// taken off again (PhoneOff), at once or at a later sync, after a
// restart too.

// phonesAddingFile holds the phones being added, in the network's
// folder. It says their IDs, names and public keys, never a private one.
const phonesAddingFile = "phones-adding.json"

// AddingPhone is a phone whose adding was started here, and not finished.
type AddingPhone struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	// Key is the public WireGuard key it was started with, in base64. A
	// phone that has another by now was finished by somebody else.
	Key string `json:"key"`
}

// is reports whether p is the phone of the note.
func (a AddingPhone) is(p network.Phone) bool {
	return p.ID == a.ID && base64.StdEncoding.EncodeToString(p.WireGuard) == a.Key
}

// ErrPhoneTaken says a phone whose adding was started here has another
// key by now, or another kakel keeps its key: it is in use.
var ErrPhoneTaken = errors.New("the phone was given a new key since")

// ErrPhoneKnown says a relay, or another kakel, still knows a phone.
var ErrPhoneKnown = errors.New("the phone is still in the network")

// PhonesAdding are the phones whose adding was started and not finished.
func (m *Member) PhonesAdding() ([]AddingPhone, error) {
	m.addingMu.Lock()
	defer m.addingMu.Unlock()
	return m.readAdding()
}

func (m *Member) readAdding() ([]AddingPhone, error) {
	path := filepath.Join(m.Dir, phonesAddingFile)
	b, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var out []AddingPhone
	if err := json.Unmarshal(b, &out); err != nil {
		// Kept for a look, and out of the way: it would stop every phone
		// from being added.
		log.Printf("network: %s can't be read (%v): it is moved to %s.damaged, and kakel goes on without it", phonesAddingFile, err, phonesAddingFile)
		return nil, os.Rename(path, path+".damaged")
	}
	return out, nil
}

// PhoneStarted notes that the phone p is being added, before its key is
// kept or anything is signed.
func (m *Member) PhoneStarted(p AddingPhone) error {
	return m.changeAdding(func(ps []AddingPhone) []AddingPhone { return append(ps, p) })
}

// PhoneSettled takes the note of the phone id out: it is added, or it is
// in the network no more and its key is gone. One not noted is no error.
func (m *Member) PhoneSettled(id string) error {
	return m.changeAdding(func(ps []AddingPhone) []AddingPhone {
		return slices.DeleteFunc(ps, func(p AddingPhone) bool { return p.ID == id })
	})
}

func (m *Member) changeAdding(edit func([]AddingPhone) []AddingPhone) error {
	m.addingMu.Lock()
	defer m.addingMu.Unlock()
	was, err := m.readAdding()
	if err != nil {
		return err
	}
	now := edit(slices.Clone(was))
	if slices.Equal(was, now) {
		return nil
	}
	path := filepath.Join(m.Dir, phonesAddingFile)
	// An empty list is written, not the file removed: writeWhole is on the
	// disk when it returns. A note come back after a power cut would take
	// off a phone that is in use.
	b, err := json.Marshal(now)
	if err != nil {
		return err
	}
	return writeWhole(path, b)
}

// PhoneOff makes sure the phone p is in the network no more, and
// returns nil only once every relay of the roster has answered, all hold
// the same version, and neither it nor any record names the phone. Only
// then may the phone's key be deleted. With take set it takes a phone
// still there off, signed with admin, unless it is no longer the one
// noted (ErrPhoneTaken); without, it returns ErrPhoneKnown for one.
func (m *Member) PhoneOff(ctx context.Context, admin ed25519.PrivateKey, p AddingPhone, take bool) error {
	known := func() (bool, error) {
		r, err := m.agreed(ctx)
		if err != nil {
			return false, err
		}
		ph, in := r.Phone(p.ID)
		b, named := m.Phones()[p.ID]
		if take && (in && !p.is(ph) || named && b.KeptBy != m.Info.Device) {
			return true, ErrPhoneTaken
		}
		return in || named, nil
	}
	there, err := known()
	if err != nil || !there {
		return err
	}
	if !take {
		return ErrPhoneKnown
	}
	if err := m.removePhone(ctx, admin, p.ID, p.is); err != nil {
		return err
	}
	if there, err = known(); err == nil && there {
		err = ErrPhoneKnown
	}
	return err
}

// PhoneKeyUnused makes sure that no phone in the network has the public
// WireGuard key key, and returns nil only once every relay of the roster
// has answered and all hold the same version. Only then may the private
// half of a key that was replaced be deleted.
func (m *Member) PhoneKeyUnused(ctx context.Context, key []byte) error {
	r, err := m.agreed(ctx)
	if err != nil {
		return err
	}
	if slices.ContainsFunc(r.Phones, func(p network.Phone) bool { return bytes.Equal(p.WireGuard, key) }) {
		return ErrPhoneKnown
	}
	return nil
}

// PhoneGone makes sure that the phone id, taken off the network, is in it
// no more, and deletes its record, which a removal whose answer was lost
// leaves. It returns nil only once every relay of the roster has answered
// and all hold the same version: then its key may be deleted. A phone
// still there is ErrPhoneKnown, and is left.
func (m *Member) PhoneGone(ctx context.Context, id string) error {
	r, err := m.agreed(ctx)
	if err != nil {
		return err
	}
	if _, in := r.Phone(id); in {
		return ErrPhoneKnown
	}
	if _, named := m.Phones()[id]; !named {
		return nil
	}
	return m.DeleteShared(id, network.KindPhone)
}

// agreedTries is how many times agreed goes over the relays, as one may
// bring a version the others lack.
const agreedTries = 3

// agreed syncs with every relay in the roster, and returns the roster
// once all of them hold the same newest version as this kakel. A relay
// that doesn't answer is an error naming it.
func (m *Member) agreed(ctx context.Context) (*network.Roster, error) {
	for range agreedTries {
		before, err := m.Roster()
		if err != nil {
			return nil, err
		}
		names, same := before.RelayNames(), true
		for i, rl := range before.Relays {
			err := func() error {
				c := clientFor(rl, m.Keys.Device)
				defer c.Close()
				each, cancel := context.WithTimeout(ctx, answerWithin)
				defer cancel()
				if _, _, err := m.Sync(each, c, 0); err != nil {
					return err
				}
				r, err := m.Roster()
				if err != nil {
					return err
				}
				p, err := c.Rosters(each, r.Version-1)
				if err != nil {
					return err
				}
				if len(p.Rosters) == 0 {
					same = false
					return nil
				}
				h := sha256.Sum256(p.Rosters[len(p.Rosters)-1].Data)
				same = same && bytes.Equal(h[:], before.Hash())
				return nil
			}()
			if err != nil {
				return nil, fmt.Errorf("%s, the relay at %s, can't be asked: %w", names[i], rl.Address, err)
			}
		}
		if same {
			return before, nil
		}
	}
	return nil, errors.New("the relays don't hold the same version of the network yet")
}
