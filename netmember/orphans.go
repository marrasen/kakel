package netmember

import (
	"encoding/json"
	"errors"
	"slices"
	"strings"

	"github.com/marrasen/kakel/network"
)

// Records a removed kakel left. An admin that removes a kakel takes over
// every record it wrote last (TakeOver): a shared machine it edited
// becomes the admin's, and its own records, its machines among them,
// keep it as their owner. A kakel removed by a server with the recovery
// code keeps its records as it wrote them, since only an admin takes
// records over: they open only with a roster version that still lists
// it. Either way the records are listed here, for an admin to delete or
// take over, one at a time.

// Orphan is a record a removed kakel left.
type Orphan struct {
	Record network.Record
	// From is the removed kakel: the owner of an own kind, else the
	// writer.
	From string
	// Taken says an admin signed it again as its own when it removed
	// From, so it opens under the roster now. One not taken still names
	// From as its writer.
	Taken bool
}

// ErrNotLeft says a record was not left by a removed kakel.
var ErrNotLeft = errors.New("that record was not left by a removed kakel")

// Orphans are the records of the kinds given in the local copy that a
// removed kakel left, deleted ones left out, by ID. names are what the
// removed kakels were called, from their device records, by device ID.
func (m *Member) Orphans(kinds ...string) (out []Orphan, names map[string]string, err error) {
	r, err := m.Roster()
	if err != nil {
		return nil, nil, err
	}
	ring, err := m.Store.Keyring(m.keys().Box)
	if err != nil {
		return nil, nil, err
	}
	hist, err := m.Store.History()
	if err != nil {
		return nil, nil, err
	}
	all, err := m.Store.Records()
	if err != nil {
		return nil, nil, err
	}
	names = map[string]string{}
	for _, s := range all {
		want := slices.Contains(kinds, s.Kind)
		if !want && s.Kind != network.KindDevice {
			continue
		}
		rec, taken, ok := openLeft(r, hist, ring, s)
		if !ok || rec.Deleted {
			continue
		}
		from := rec.Owner
		if from == "" {
			from = rec.Writer
		}
		if _, in := r.Device(from); in {
			continue
		}
		if s.Kind == network.KindDevice {
			var b DeviceBody
			if json.Unmarshal(rec.Body, &b) == nil && strings.TrimSpace(b.Name) != "" {
				names[from] = strings.TrimSpace(b.Name)
			}
			if !want {
				continue
			}
		}
		out = append(out, Orphan{Record: rec, From: from, Taken: taken})
	}
	slices.SortFunc(out, func(a, b Orphan) int { return strings.Compare(a.Record.ID, b.Record.ID) })
	return out, names, nil
}

// openLeft opens s under r, or, when its sealer or writer has left r,
// under the newest version in hist that still lists them. now says it
// opened under r.
func openLeft(r *network.Roster, hist []*network.Roster, ring network.Keyring, s network.Sealed) (rec network.Record, now, ok bool) {
	rec, err := network.OpenRecord(r, ring, nil, s)
	if err == nil {
		return rec, true, true
	}
	if !errors.Is(err, network.ErrUnknownWriter) {
		return network.Record{}, false, false
	}
	if old, ok := listing(r, hist, s); ok {
		if rec, err := network.OpenRecord(old, ring, nil, s); err == nil {
			return rec, false, true
		}
	}
	return network.Record{}, false, false
}

// listing is the newest version in hist, of r's network, whose CheckSealed
// takes s: one that still lists the device that sealed it.
func listing(r *network.Roster, hist []*network.Roster, s network.Sealed) (*network.Roster, bool) {
	for i := len(hist) - 1; i >= 0; i-- {
		if hist[i].Network == r.Network && network.CheckSealed(hist[i], s) == nil {
			return hist[i], true
		}
	}
	return nil, false
}

// TakeOverRecord takes over the one record id a removed kakel wrote
// last, as this admin kakel: it is signed again one revision up as this
// kakel's, kept as the copy held and put in the outbox, for Sync to
// send. It is how a record no admin took over at the removal is taken
// over after: one a server left when it removed a kakel with the
// recovery code.
func (m *Member) TakeOverRecord(id string) error {
	after, err := m.Roster()
	if err != nil {
		return err
	}
	sl, ok, err := m.Store.Record(id)
	if err != nil {
		return err
	}
	if !ok {
		return errors.New("that record is not held here any more")
	}
	ring, err := m.Store.Keyring(m.keys().Box)
	if err != nil {
		return err
	}
	_, rec, err := network.Unseal(after.Network, sl, ring)
	if err != nil {
		return err
	}
	if _, in := after.Device(rec.Writer); in {
		return ErrNotLeft
	}
	hist, err := m.Store.History()
	if err != nil {
		return err
	}
	before, ok := listing(after, hist, sl)
	if !ok {
		return errors.New("no roster held here lists the kakel that wrote that record")
	}
	key, err := m.dataKey(after)
	if err != nil {
		return err
	}
	_, err = m.takeOverOnly(before, after, rec.Writer, ring, key, m.Info.Device, m.keys().Device, id)
	return err
}
