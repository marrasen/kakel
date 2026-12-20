package netmember

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"path/filepath"

	"github.com/marrasen/kakel/network"
)

// newsToldFile keeps the last version of the network whose news the user was
// told here, in the network's folder: what came after it is told as kakel
// starts again, should it have ended before it could.
const newsToldFile = "newstold.json"

// newsTold is what newsToldFile holds: that version, whole, as another may
// have taken its place since, and what the kakels and phones were called
// then, by ID, for the news of one that is gone.
type newsTold struct {
	Roster network.SignedRoster `json:"roster"`
	Names  map[string]string    `json:"names"`
}

// KeepNewsTold notes that the user was told of every change up to r. names is
// what the kakels and phones are called, by ID. An r that is no longer among
// the versions held is left: the one that took its place is noted once it was
// told of.
func (m *Member) KeepNewsTold(r *network.Roster, names map[string]string) error {
	held, rs, err := m.chain()
	if err != nil {
		return err
	}
	for i := len(rs) - 1; i >= 0; i-- {
		if !bytes.Equal(rs[i].Hash(), r.Hash()) {
			continue
		}
		b, err := json.Marshal(newsTold{Roster: held[i], Names: names})
		if err != nil {
			return err
		}
		return writeWhole(filepath.Join(m.Dir, newsToldFile), b)
	}
	return nil
}

// NewsTold is the version that KeepNewsTold noted last, with the names, nil
// when it noted none.
func (m *Member) NewsTold() (*network.Roster, map[string]string, error) {
	b, err := readShared(filepath.Join(m.Dir, newsToldFile))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil, nil
	}
	if err != nil {
		return nil, nil, err
	}
	var t newsTold
	if err := json.Unmarshal(b, &t); err != nil {
		return nil, nil, fmt.Errorf("%s: %w", newsToldFile, err)
	}
	r, err := t.Roster.Open()
	if err != nil {
		return nil, nil, fmt.Errorf("%s: %w", newsToldFile, err)
	}
	return r, t.Names, nil
}
