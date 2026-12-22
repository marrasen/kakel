package netmember

import (
	"bytes"
	"cmp"
	"encoding/json"
	"log"
	"path/filepath"
	"slices"
	"strings"

	"github.com/marrasen/kakel/network"
)

// Two kakels may run on one folder, as kakel -serve beside the desktop's, each
// with member.json as it read it. Each writes the whole of it, so one would
// erase what the other changed meanwhile: a question to be let in to the
// synced secrets the other asked (#536), a vault item it noted, the network's
// name it learnt. So member.json is read again before each write, and what this
// kakel didn't change since it last read or wrote it is taken from there.
//
// Not the addresses on the LAN: each kakel says those it listens on, and the
// later write is the one kept. Nor the ID and revision of the device record,
// which each finds in the copy (ownDeviceRecord), nor what a key replacement
// or a recovery moves along, which only one kakel does at a time.

// sharedFields are the fields of Info another kakel on the folder may change,
// each group kept or taken whole.
var sharedFields = []struct {
	get  func(*Info) any
	take func(to, from *Info)
}{
	{func(i *Info) any { return i.SecretsAsk }, func(to, from *Info) { to.SecretsAsk = from.SecretsAsk }},
	{func(i *Info) any { return i.Name }, func(to, from *Info) { to.Name = from.Name }},
	{func(i *Info) any { return i.DeviceName }, func(to, from *Info) { to.DeviceName = from.DeviceName }},
	{func(i *Info) any { return []string{i.ServeKey, i.ServeSig, i.CodeHash} }, func(to, from *Info) {
		to.ServeKey, to.ServeSig, to.CodeHash = from.ServeKey, from.ServeSig, from.CodeHash
	}},
	{func(i *Info) any { return []any{i.VaultItem, i.OldVaultItems} }, func(to, from *Info) {
		to.VaultItem, to.OldVaultItems = from.VaultItem, slices.Clone(from.OldVaultItems)
	}},
	{func(i *Info) any { return i.VaultKeys }, func(to, from *Info) { to.VaultKeys = from.VaultKeys }},
}

// sameField says whether a and b hold the same, as member.json would write it.
func sameField(a, b any) bool {
	ja, errA := json.Marshal(a)
	jb, errB := json.Marshal(b)
	return errA == nil && errB == nil && bytes.Equal(ja, jb)
}

// copyInfo is a copy of i that shares nothing with it.
func copyInfo(i Info) *Info {
	var out Info
	if b, err := json.Marshal(i); err == nil && json.Unmarshal(b, &out) == nil {
		return &out
	}
	return &i
}

// keepOthers takes into Info what another kakel on the folder changed in
// member.json, where this one changed nothing since it last read or wrote it
// (seen). The caller holds infoMu to write.
func (m *Member) keepOthers() {
	if m.seen == nil {
		return
	}
	b, err := readShared(filepath.Join(m.Dir, memberFile))
	if err != nil {
		return
	}
	var disk Info
	if json.Unmarshal(b, &disk) != nil || disk.Network != m.Info.Network || disk.Device != m.Info.Device {
		return
	}
	for _, f := range sharedFields {
		if sameField(f.get(&m.Info), f.get(m.seen)) && !sameField(f.get(&m.Info), f.get(&disk)) {
			f.take(&m.Info, &disk)
			f.take(m.seen, &disk)
		}
	}
	m.seen = copyInfo(*m.seen)
}

// readOthers takes into Info what another kakel on the folder changed in
// member.json (keepOthers), before something is made of it.
func (m *Member) readOthers() {
	m.infoMu.Lock()
	defer m.infoMu.Unlock()
	m.keepOthers()
}

// settleDeviceRecords leaves one device record of this kakel where the copy
// holds more, as two kakels on one folder could write before (#536): the
// latest edit is kept and the others deleted, so the other kakels can't keep
// one that is behind. A kakel pointing at a deleted one moves to the one left.
// It reports whether it wrote.
func (m *Member) settleDeviceRecords(r *network.Roster, ring network.Keyring) bool {
	recs, err := m.Store.RecordsOf(network.KindDevice)
	if err != nil {
		return false
	}
	type own struct {
		id  string
		rev uint64
		at  int64
	}
	var all []own
	for _, sl := range recs {
		_, rec, err := network.Unseal(r.Network, sl, ring)
		if err != nil || rec.Deleted || rec.Owner != m.Info.Device {
			continue
		}
		all = append(all, own{rec.ID, sl.Revision, rec.Time})
	}
	// One live record is enough to settle on: a kakel still pointing at one
	// the other kakel on the folder deleted moves to it, rather than write the
	// deleted one again and start the two deleting each other's for good.
	if len(all) == 0 {
		return false
	}
	keep := slices.MaxFunc(all, func(a, b own) int {
		return cmp.Or(cmp.Compare(a.at, b.at), strings.Compare(a.id, b.id))
	})
	wrote := false
	for _, o := range all {
		if o.id == keep.id {
			continue
		}
		wrote = true
		if _, err := m.Write(o.id, network.KindDevice, m.Info.Device, nil, true); err != nil {
			log.Printf("network: delete a second device record of this kakel: %v", err)
		}
	}
	if m.Told().DeviceRecord != keep.id {
		wrote = true
		m.Change(func(i *Info) { i.DeviceRecord, i.DeviceRev = keep.id, keep.rev })
		if err := m.Save(); err != nil {
			log.Printf("network: keep the ID of this kakel's device record: %v", err)
		}
	}
	return wrote
}
