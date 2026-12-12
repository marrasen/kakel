package netmember

import (
	"encoding/json"

	"github.com/marrasen/kakel/network"
)

// Opened are the records of kind in the local copy that open and check
// (network.OpenRecord), the deleted ones left out. A record that does
// not open is left out too, and counted in skipped: one sealed under a
// key this kakel doesn't hold yet, or one a relay damaged.
func (m *Member) Opened(kind string) (recs []network.Record, skipped int, err error) {
	r, err := m.Roster()
	if err != nil {
		return nil, 0, err
	}
	ring, err := m.Store.Keyring(m.Keys.Box)
	if err != nil {
		return nil, 0, err
	}
	all, err := m.Store.Records()
	if err != nil {
		return nil, 0, err
	}
	for _, s := range all {
		if s.Kind != kind {
			continue
		}
		rec, err := network.OpenRecord(r, ring, nil, s)
		if err != nil {
			skipped++
			continue
		}
		if !rec.Deleted {
			recs = append(recs, rec)
		}
	}
	return recs, skipped, nil
}

// WriteShared writes the next revision of the shared record id, of kind,
// with body: an edit of a machine, folder or host key shared with every
// kakel. Only an admin kakel may.
func (m *Member) WriteShared(id, kind string, body json.RawMessage) error {
	_, err := m.Write(id, kind, "", body, false)
	return err
}

// DeleteShared leaves a delete marker for the shared record id, of kind,
// so a kakel that was away can't bring it back with an older edit.
func (m *Member) DeleteShared(id, kind string) error {
	_, err := m.Write(id, kind, "", nil, true)
	return err
}
