package netmember

import (
	"bytes"
	"cmp"
	"encoding/json"
	"errors"
	"io/fs"
	"log"
	"path/filepath"
	"slices"
	"strings"

	"github.com/marrasen/kakel/internal/keyseal"
	"github.com/marrasen/kakel/network"
)

// Two kakels may run on one folder, as kakel -serve beside the desktop's, each
// with member.json as it read it. Each writes the whole of it, so one would
// erase what the other changed meanwhile: a question to be let in to the
// synced secrets the other asked (#536), a vault item it noted, the network's
// name it learnt, what a key replacement left for later (#540). So member.json
// is read again before each write, with the folder locked, so that no write of
// the other's comes in between, and what this kakel didn't change since it
// last read or wrote it is taken from there.
//
// Not the addresses on the LAN: each kakel says those it listens on, and the
// later write is the one kept. Nor the ID and revision of the device record,
// which each finds in the copy (ownDeviceRecord).
//
// Nor the device ID, which a key replacement changes with the keys file: with
// another ID in member.json than this kakel last read, and the keys of that ID
// in the keys file, the other replaced the keys. This one takes them and
// member.json on, with what it changed itself on top (takeKeys), and goes on
// with them: written as it was, its member.json would name the old ID beside
// the new keys. Where no keys of that ID are here, it is an older kakel's
// member.json from before a key replacement of this one's (v0.12.2-beta.32 and
// before write the whole of what they read), and this one writes its own over
// it. With another network or folder mark in member.json the folder is
// another's (folder.go), and nothing is written. An older kakel's write has no
// folder mark, and is this one's folder still.

// sharedFields are the fields of Info another kakel on the folder may change,
// each group kept or taken whole, but for those taken by key or by item: a
// change of the one kakel's and a change of the other's beside it both stay.
var sharedFields = []func(mine, seen, disk *Info){
	whole(func(i *Info) any { return []any{i.SecretsAsk, i.SecretsRefused} }, func(to, from *Info) {
		to.SecretsAsk, to.SecretsRefused = from.SecretsAsk, from.SecretsRefused
	}),
	whole(func(i *Info) any { return i.Name }, func(to, from *Info) { to.Name = from.Name }),
	whole(func(i *Info) any { return i.DeviceName }, func(to, from *Info) { to.DeviceName = from.DeviceName }),
	whole(func(i *Info) any { return []string{i.ServeKey, i.ServeSig, i.CodeHash} }, func(to, from *Info) {
		to.ServeKey, to.ServeSig, to.CodeHash = from.ServeKey, from.ServeSig, from.CodeHash
	}),
	whole(func(i *Info) any { return []string{i.AdminItem, i.NextAdminItem} }, func(to, from *Info) {
		to.AdminItem, to.NextAdminItem = from.AdminItem, from.NextAdminItem
	}),
	whole(func(i *Info) any { return []any{i.VaultItem, i.NextVaultItem, i.OldVaultItems} }, func(to, from *Info) {
		to.VaultItem, to.NextVaultItem, to.OldVaultItems = from.VaultItem, from.NextVaultItem, slices.Clone(from.OldVaultItems)
	}),
	whole(func(i *Info) any { return i.OldKeysFor }, func(to, from *Info) { to.OldKeysFor = slices.Clone(from.OldKeysFor) }),
	func(mine, seen, disk *Info) {
		mine.VaultKeys, seen.VaultKeys = byKey(mine.VaultKeys, seen.VaultKeys, disk.VaultKeys)
	},
	func(mine, seen, disk *Info) {
		mine.DropAdminItems, seen.DropAdminItems = byItem(mine.DropAdminItems, seen.DropAdminItems, disk.DropAdminItems)
	},
	func(mine, seen, disk *Info) {
		mine.SecretsNo, seen.SecretsNo = byItem(mine.SecretsNo, seen.SecretsNo, disk.SecretsNo)
		if len(mine.SecretsNo) > mostRefused {
			mine.SecretsNo = mine.SecretsNo[len(mine.SecretsNo)-mostRefused:]
		}
	},
}

// whole takes a group of fields from disk, where this kakel changed none of it
// since seen: what get gives of it, take puts.
func whole(get func(*Info) any, take func(to, from *Info)) func(mine, seen, disk *Info) {
	return func(mine, seen, disk *Info) {
		if sameField(get(mine), get(seen)) && !sameField(get(mine), get(disk)) {
			take(mine, disk)
			take(seen, disk)
		}
	}
}

// byKey is mine with what disk holds where this kakel changed nothing since seen,
// key by key, and what this kakel has seen of it now.
func byKey[V any](mine, seen, disk map[string]V) (out, outSeen map[string]V) {
	out, outSeen = map[string]V{}, map[string]V{}
	keys := map[string]bool{}
	for _, m := range []map[string]V{mine, seen, disk} {
		for k := range m {
			keys[k] = true
		}
	}
	for k := range keys {
		m, inMine := mine[k]
		s, inSeen := seen[k]
		from, fromSeen := mine, seen
		if inMine == inSeen && (!inMine || sameField(m, s)) {
			from, fromSeen = disk, disk
		}
		if v, ok := from[k]; ok {
			out[k] = v
		}
		if v, ok := fromSeen[k]; ok {
			outSeen[k] = v
		}
	}
	if len(out) == 0 {
		out = nil
	}
	if len(outSeen) == 0 {
		outSeen = nil
	}
	return out, outSeen
}

// byItem is byKey for lists of items that each are there or not, in the order
// of disk, then of mine.
func byItem(mine, seen, disk []string) (out, outSeen []string) {
	set := func(l []string) map[string]bool {
		m := map[string]bool{}
		for _, s := range l {
			m[s] = true
		}
		return m
	}
	in, inSeen := byKey(set(mine), set(seen), set(disk))
	list := func(in map[string]bool) []string {
		var l []string
		for _, s := range slices.Concat(disk, mine, seen) {
			if in[s] && !slices.Contains(l, s) {
				l = append(l, s)
			}
		}
		return l
	}
	return list(in), list(inSeen)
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
// (seen). With ErrNotOurs nothing may be written: the folder is another's. The
// caller holds infoMu to write, and to write member.json after, the folder's
// lock too.
func (m *Member) keepOthers() error {
	if m.seen == nil {
		return nil
	}
	b, err := readShared(filepath.Join(m.Dir, memberFile))
	if errors.Is(err, fs.ErrNotExist) {
		// Taken away by another kakel, as it left the network.
		return ErrNotOurs
	}
	if err != nil {
		return err
	}
	var disk Info
	if json.Unmarshal(b, &disk) != nil {
		// Damaged: written whole again.
		return nil
	}
	if disk.Network != m.Info.Network || disk.Folder != "" && disk.Folder != m.Info.Folder {
		return ErrNotOurs
	}
	if disk.Device != m.seen.Device && disk.Device != m.Info.Device {
		if k, how, ok := m.keysOf(disk); ok {
			m.takeKeys(disk, k, how)
		}
		// Else an older kakel's member.json from before this one replaced its
		// keys: this one's goes over it, whole.
		return nil
	}
	for _, merge := range sharedFields {
		merge(&m.Info, m.seen, &disk)
	}
	m.seen = copyInfo(*m.seen)
	return nil
}

// keysOf are the keys of the device ID disk names, as the keys file has them, or
// the next keys beside it while a key replacement puts them in its place
// (swapKeys); false where neither does.
func (m *Member) keysOf(disk Info) (Keys, keyseal.How, bool) {
	for _, at := range []struct{ file, id string }{
		{keysFile, keyID(disk.Network)},
		{nextKeysFile, nextKeyID(disk.Network)},
	} {
		raw, how, err := keyseal.Read(filepath.Join(m.Dir, at.file), at.id)
		if err != nil {
			continue
		}
		if k, err := decodeKeys(raw); err == nil && k.Line(disk.Role).ID == disk.Device {
			return k, how, true
		}
	}
	return Keys{}, "", false
}

// takeKeys has this kakel go on with k, the keys another kakel on the folder
// moved to, and member.json as that one wrote it, disk: what this one changed
// of the shared fields since it last read member.json, and its addresses on the
// LAN, go on top, to be written at the next Save. The program is told
// (TakeLeftovers), to serve and reach with them. The caller holds infoMu.
func (m *Member) takeKeys(disk Info, k Keys, how keyseal.How) {
	mine := copyInfo(m.Info)
	for _, merge := range sharedFields {
		merge(mine, m.seen, &disk)
	}
	ownDevice(mine, &disk)
	m.Info, m.seen = *mine, copyInfo(disk)
	m.keysMu.Lock()
	m.Keys, m.KeysHow = k, how
	m.keysMu.Unlock()
	m.swapped.Store(true)
	log.Printf("network: another kakel on this computer moved to new keys; this one goes on with them")
}

// ownDevice takes the fields of Info that belong to one device ID of the folder,
// and to the folder itself, from from: all that sharedFields and LAN leave.
func ownDevice(to, from *Info) {
	to.Network, to.Device, to.Role, to.Folder = from.Network, from.Device, from.Role, from.Folder
	to.DeviceRecord, to.DeviceRev, to.DeviceOwed = from.DeviceRecord, from.DeviceRev, from.DeviceOwed
	to.Joining, to.Recovering = from.Joining, from.Recovering
}

// readOthers takes into Info what another kakel on the folder changed in
// member.json (keepOthers), before something is made of it.
func (m *Member) readOthers() {
	m.infoMu.Lock()
	defer m.infoMu.Unlock()
	_ = m.keepOthers()
}

// settleDeviceRecords leaves one device record of this kakel where the copy
// holds more, as two kakels on one folder could write before (#536): the
// latest edit is kept and the others deleted, so the other kakels can't keep
// one that is behind. A kakel pointing at a deleted one moves to the one left.
// It reports whether it wrote.
func (m *Member) settleDeviceRecords(r *network.Roster, ring network.Keyring) bool {
	type own struct {
		id  string
		rev uint64
		at  int64
	}
	// mine are this kakel's live device records that ring opens, and lacks says
	// whether one this device sealed is sealed with a key ring lacks: a record of
	// its own, which the other kakel on the folder may have written. Those of
	// others it can't open, as from before it joined, don't hold it up.
	mine := func(r *network.Roster, ring network.Keyring) (all []own, lacks bool, err error) {
		recs, err := m.Store.RecordsOf(network.KindDevice)
		if err != nil {
			return nil, false, err
		}
		for _, sl := range recs {
			_, rec, err := network.Unseal(r.Network, sl, ring)
			lacks = lacks || errors.Is(err, network.ErrNoKey) && sl.Sealer == m.Info.Device
			if err != nil || rec.Deleted || rec.Owner != m.Info.Device {
				continue
			}
			all = append(all, own{rec.ID, sl.Revision, rec.Time})
		}
		return all, lacks, nil
	}
	all, lacks, err := mine(r, ring)
	if err != nil {
		return false
	}
	if lacks {
		// The other kakel on the folder may have taken a newer key into the copy
		// since ring was read. Where the copy's keys open it neither, it may be
		// the latest record: none is deleted until it opens.
		now, err := m.Roster()
		if err != nil {
			return false
		}
		more, err := m.Store.Keyring(m.keys().Box)
		if err != nil {
			return false
		}
		if all, lacks, err = mine(now, more); err != nil || lacks {
			return false
		}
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
