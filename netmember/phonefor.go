package netmember

import (
	"context"
	"crypto/ed25519"
	json "encoding/json/v2"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"os"
	"path/filepath"
	"slices"
	"time"

	"github.com/marrasen/kakel/network"
)

// With nothing set up for phones yet, Add a phone offers a port and gives
// addresses for the phone before the phone is added. When it isn't added,
// they go again. So this kakel notes them in a file before it makes them,
// and takes the note out once the phone is added. What is still noted goes
// (PhoneForOff), at once or at a later sync, after a restart too.

// phoneForFile holds the note, in the network's folder.
const phoneForFile = "phone-for.json"

// PhoneForNote is what Add a phone made for a phone that isn't added yet.
type PhoneForNote struct {
	// Offer is the port it offered, nil for none.
	Offer *Port `json:"offer,omitempty"`
	// Addrs are the addresses it gave, each whole, as it was made.
	Addrs []network.PhoneAddr `json:"addrs,omitempty"`
	// Phones are the IDs of the phones the network had then. With any
	// other phone in it, somebody uses the addresses, and they stay.
	Phones []string `json:"phones,omitempty"`
	// Made is when the note was first written, and tells it from another
	// one that a second kakel on this computer wrote.
	Made time.Time `json:"made,omitzero"`
}

// ErrPhoneForDamaged says the note can't be read, and is set aside.
var ErrPhoneForDamaged = errors.New("the note is damaged")

// ErrPhoneForLocked says that addresses are to go, and the admin key that
// signs that wasn't given.
var ErrPhoneForLocked = errors.New("your secrets are locked, and the network's admin key is in them")

// KeepPhoneFor makes n the note, on the disk when it returns, nil for none.
func (m *Member) KeepPhoneFor(n *PhoneForNote) error {
	path := filepath.Join(m.Dir, phoneForFile)
	if n == nil {
		if _, err := os.Lstat(path); errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		// Written empty, not removed, as changeAdding does.
		n = &PhoneForNote{}
	}
	b, err := json.Marshal(n)
	if err != nil {
		return err
	}
	return writeWhole(path, b)
}

// PhoneFor is the note, nil for none. A damaged one is moved aside, for a
// look, and is ErrPhoneForDamaged this once.
func (m *Member) PhoneFor() (*PhoneForNote, error) {
	path := filepath.Join(m.Dir, phoneForFile)
	b, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var n PhoneForNote
	if err := json.Unmarshal(b, &n); err != nil {
		log.Printf("network: %s can't be read (%v): it is moved to %s.damaged, and kakel goes on without it", phoneForFile, err, phoneForFile)
		return nil, errors.Join(ErrPhoneForDamaged, os.Rename(path, path+".damaged"))
	}
	if n.Offer == nil && len(n.Addrs) == 0 {
		return nil, nil
	}
	return &n, nil
}

// PhoneForFound is what has become of the things in a note.
type PhoneForFound struct {
	// InUse says the network has a phone it didn't have then: every
	// address stays.
	InUse bool
	// Stay are all the addresses the network has, but those that are to go.
	Stay []network.PhoneAddr
	// There are the note's addresses still in the network as they were
	// made, and Changed those somebody changed since, which stay.
	There, Changed []network.PhoneAddr
}

// KeepsPort reports whether the port called name of the kakel device is
// used: an address that stays leads to it, whoever gave it. A port with no
// address is no use to any phone.
func (f PhoneForFound) KeepsPort(device, name string) bool {
	return slices.ContainsFunc(f.Stay, func(a network.PhoneAddr) bool { return a.Device == device && a.Port == name })
}

// FindPhoneFor says what the roster r has of n. A phone whose adding was
// started here and not finished is not yet one that uses anything.
func (m *Member) FindPhoneFor(r *network.Roster, n PhoneForNote) (PhoneForFound, error) {
	var f PhoneForFound
	adding, err := m.PhonesAdding()
	if err != nil {
		return f, err
	}
	named := m.Phones()
	f.InUse = slices.ContainsFunc(r.Phones, func(p network.Phone) bool {
		if slices.Contains(n.Phones, p.ID) {
			return false
		}
		b, has := named[p.ID]
		mine := !has || b.KeptBy == m.Info.Device
		return !mine || !slices.ContainsFunc(adding, func(a AddingPhone) bool { return a.is(p) })
	})
	for _, a := range n.Addrs {
		switch {
		case slices.ContainsFunc(r.PhoneAddrs, func(b network.PhoneAddr) bool { return samePhoneAddr(a, b) }):
			f.There = append(f.There, a)
		case slices.ContainsFunc(r.PhoneAddrs, func(b network.PhoneAddr) bool {
			return a.Addr == b.Addr || a.Device == b.Device && a.Port == b.Port
		}):
			f.Changed = append(f.Changed, a)
		}
	}
	for _, b := range r.PhoneAddrs {
		if f.InUse || !slices.ContainsFunc(f.There, func(a network.PhoneAddr) bool { return samePhoneAddr(a, b) }) {
			f.Stay = append(f.Stay, b)
		}
	}
	return f, nil
}

// PhoneForOff takes the addresses of n out of the network, signed with
// admin, unless somebody uses or changed them since. It returns nil once
// the note is done with: somebody uses them, or every relay of the roster
// has answered, all hold the same version, and none of the addresses that
// were to go is in it. With an error, what it found is what this kakel knows.
func (m *Member) PhoneForOff(ctx context.Context, admin ed25519.PrivateKey, n PhoneForNote) (PhoneForFound, error) {
	look := func() (PhoneForFound, error) {
		var off error
		if len(n.Addrs) > 0 {
			_, off = m.agreed(ctx)
		}
		r, err := m.Roster()
		if err != nil {
			return PhoneForFound{}, errors.Join(off, err)
		}
		f, err := m.FindPhoneFor(r, n)
		if err == nil && f.InUse {
			// Nothing a relay away holds makes that phone go.
			return f, nil
		}
		return f, errors.Join(off, err)
	}
	f, err := look()
	if err != nil || f.InUse || len(f.There) == 0 {
		return f, err
	}
	if admin == nil {
		return f, ErrPhoneForLocked
	}
	if err := m.phonesAdmin(); err != nil {
		return f, err
	}
	if _, err := m.changeRoster(ctx, admin, nil, func(next *network.Roster) (bool, error) {
		// Looked at anew: another kakel may have added a phone meanwhile.
		now, err := m.FindPhoneFor(next, n)
		if err != nil || now.InUse || len(now.There) == 0 {
			return false, err
		}
		var keep []network.PhoneAddr
		for _, a := range next.PhoneAddrs {
			if !slices.ContainsFunc(now.There, func(b network.PhoneAddr) bool { return samePhoneAddr(a, b) }) {
				keep = append(keep, a)
			}
		}
		next.PhoneAddrs = keep
		return true, nil
	}); err != nil {
		return f, err
	}
	f, err = look()
	if err == nil && !f.InUse && len(f.There) > 0 {
		err = errors.New("the addresses are still in the network")
	}
	return f, err
}

// PhoneForPortOff stops offering the port of n, and reports whether this
// kakel offered it. shut is as for OfferPorts. The ports it offers then
// come back too.
func (m *Member) PhoneForPortOff(n PhoneForNote, shut bool) ([]Port, bool, error) {
	own, err := m.OwnPorts()
	if err != nil || n.Offer == nil {
		return own, false, err
	}
	i := slices.Index(own, *n.Offer)
	if i < 0 {
		return own, false, nil
	}
	own = slices.Delete(slices.Clone(own), i, i+1)
	if _, err := m.OfferPorts(own, shut); err != nil {
		return own, false, fmt.Errorf("stop offering %s: %w", n.Offer.Name, err)
	}
	return own, true, nil
}
