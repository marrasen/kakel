package netmember

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"time"

	"github.com/marrasen/kakel/network"
	"github.com/marrasen/kakel/relay"
)

// What each kakel keeps for a recovery (review/network-from-nothing-plan.md,
// "Everything is lost"): beside the roster, the records and the data keys that
// it holds anyway, the recovery code's vouch, and the versions back to the one
// it is for. Each sync sees to that (keepVouch), with nothing for the user to
// do. The data keys wrapped for the code aren't kept: whoever holds a data key
// wraps it for the code when asked, as the roster names the code's box key. So
// a copy stolen from a disk has nothing more in it than before.

// errNoCopy says this kakel can't give a recovery what it takes yet.
var errNoCopy = errors.New("this computer doesn't hold yet what a recovery needs: it comes with the next sync with the hub")

// vouched is the index in rs, the versions held, of the one the newest's
// recovery code vouched for, and -1 when the vouch isn't held.
func (m *Member) vouched(rs []*network.Roster) (int, network.RecoveryVouch) {
	v, ok, err := m.Store.Vouch()
	if err != nil || !ok || len(rs) == 0 {
		return -1, v
	}
	top := rs[len(rs)-1]
	return slices.IndexFunc(rs, func(r *network.Roster) bool { return r.Version == v.Version && top.IsRecoveryKey(r.RecoveryKey) }), v
}

// CanRecover reports whether this kakel holds all that a recovery takes.
func (m *Member) CanRecover() bool {
	_, rs, err := m.chain()
	if err != nil {
		return false
	}
	at, _ := m.vouched(rs)
	return at >= 0
}

// keepVouch has this kakel hold the vouch of the recovery code that counts
// now, and the versions from the one it is for, when it lacks them: p is what
// the hub just gave. One that joined late, or runs a kakel that didn't keep
// them, is given them by the hub it syncs with.
func (m *Member) keepVouch(ctx context.Context, c *relay.NetworkClient, p relay.RosterPull, full bool) {
	if m.CanRecover() {
		return
	}
	if v := p.Vouch; v != nil && m.Store.PutVouch(v.Version, v.Sig) == nil && m.CanRecover() {
		return
	}
	r, err := m.Roster()
	if err != nil || full || !m.lookAgain("vouch "+string(c.Pin), r.Hash()) {
		return
	}
	if p, err = c.Rosters(ctx, 0); err != nil {
		return
	}
	m.fillEarlier(p)
}

// mostEarlier is how large the versions before the vouched one may be in a
// copy: they say who did what, and the recovery goes without them.
const mostEarlier = 4 << 20

// RecoveryCopy is this kakel's copy of the network, for whoever has the
// recovery code.
func (m *Member) RecoveryCopy() (network.Copy, error) {
	var out network.Copy
	if !m.Joined() || m.Removed() {
		return out, errNoCopy
	}
	held, rs, err := m.chain()
	if err != nil {
		return out, err
	}
	at, v := m.vouched(rs)
	if at < 0 {
		return out, errNoCopy
	}
	for size := 0; at > 0; at-- {
		if size += len(held[at-1].Data); size > mostEarlier {
			break
		}
	}
	out.Rosters, out.Vouch = slices.Clone(held[at:]), v
	out.Heard = map[uint64]int64{}
	for i := max(at, m.joinedAt(rs, sameKakels(rs, held))+1); i < len(rs); i++ {
		if t := m.Store.RosterAt(rs[i].Version); !t.IsZero() {
			out.Heard[rs[i].Version] = t.Unix()
		}
	}
	top := rs[len(rs)-1]
	ring, err := m.Store.Keyring(m.keys().Box)
	if err != nil {
		return out, err
	}
	out.Keys = map[uint64][]byte{}
	for epoch, key := range ring {
		r, ok, err := m.Store.RosterOf(epoch)
		if err != nil || !ok {
			continue
		}
		if out.Keys[epoch], err = network.WrapDataKey(r, key, top.RecoveryBoxKey); err != nil {
			return out, fmt.Errorf("wrap the data keys for the recovery code: %w", err)
		}
	}
	if len(out.Keys) == 0 {
		return out, errNoCopy
	}
	if out.Heads, err = m.Store.Heads(); err != nil {
		return out, err
	}
	if out.Records, err = m.Store.Records(); err != nil {
		return out, err
	}
	// The synced secrets a server or a locked kakel holds wait beside, as it
	// can't open them (secretrecords.go): they are in the copy too, or the
	// recovery loses them with the computers that could.
	beside, err := m.Store.Beside()
	if err != nil {
		return out, err
	}
	for _, id := range slices.Sorted(maps.Keys(beside)) {
		for _, sl := range beside[id] {
			if sl.Kind == network.KindSecret && !slices.ContainsFunc(out.Records, func(h network.Sealed) bool { return sameSealed(h, sl) }) {
				out.Records = append(out.Records, sl)
			}
		}
	}
	return out, nil
}

// copyWithin is how long handing a copy over may take.
const copyWithin = 10 * time.Minute

// errOldSheet says a hub is being recovered with a sheet that a newer one
// replaced.
var errOldSheet = errors.New("somebody recovers the network there with a recovery sheet that was replaced: this kakel hung up, and gave it nothing")

// handCopy hands the hub h, which shows r's recovery key, or one before it,
// this kakel's copy. The TLS handshake proves that it holds that key, so
// whoever runs it has the sheet. One with an old key is only told so.
func (m *Member) handCopy(ctx context.Context, r *network.Roster, h relay.HubShown) error {
	ctx, cancel := context.WithTimeout(ctx, copyWithin)
	defer cancel()
	c := h.Client(m.keys().Device, r.DoorKey)
	defer c.Close()
	if !r.IsRecoveryKey(h.Key) {
		by, err := m.replacing(h.Key)
		if err == nil {
			Aside(ctx, func() { err = c.SayReplaced(ctx, by) })
		}
		return errors.Join(errOldSheet, err)
	}
	whole, err := m.RecoveryCopy()
	if err != nil {
		return err
	}
	Aside(ctx, func() { err = c.HandCopy(ctx, whole) })
	if err != nil {
		return fmt.Errorf("hand the new hub this kakel's copy of the network: %w", err)
	}
	m.hubStarting(&h)
	log.Printf("network: the hub at %s recovers the network with the recovery sheet: this kakel handed it its copy", h.At)
	return nil
}

// replacing is the version in which the recovery code with key, which the
// network had once, replaced itself: the proof of that.
func (m *Member) replacing(key ed25519.PublicKey) (network.SignedRoster, error) {
	held, rs, err := m.chain()
	if err != nil {
		return network.SignedRoster{}, err
	}
	for i := len(rs) - 1; i > 0; i-- {
		if rs[i-1].IsRecoveryKey(key) && !rs[i].IsRecoveryKey(key) {
			return held[i], nil
		}
	}
	return network.SignedRoster{}, errors.New("this kakel doesn't hold the version that replaced it")
}

// spentKey reports whether key is that of a recovery code the network had once.
func (m *Member) spentKey(key []byte) bool {
	_, rs, err := m.chain()
	return err == nil && slices.ContainsFunc(rs, func(r *network.Roster) bool { return r.IsRecoveryKey(key) })
}

// backupFile keeps when this kakel saved a backup last, and for which code.
const backupFile = "backup.json"

// BackupMade is the last backup that this computer saved.
type BackupMade struct {
	At time.Time `json:"at"`
	// Key is the recovery key it opens with.
	Key []byte `json:"key"`
}

// Backup is the backup file: this kakel's copy of the network as it is now,
// which only the recovery code opens.
func (m *Member) Backup() ([]byte, error) {
	whole, err := m.RecoveryCopy()
	if err != nil {
		return nil, err
	}
	r, err := m.Roster()
	if err != nil {
		return nil, err
	}
	return network.Backup{Copy: whole, Name: m.Info.Name, Made: Now()}.Seal(r.RecoveryBoxKey)
}

// BackupSaved notes that the user saved a backup just now.
func (m *Member) BackupSaved() error {
	r, err := m.Roster()
	if err != nil {
		return err
	}
	b, err := json.Marshal(BackupMade{At: Now(), Key: r.RecoveryKey})
	if err != nil {
		return err
	}
	return writeWhole(filepath.Join(m.Dir, backupFile), b)
}

// LastBackup is the last backup this computer saved, and false for none. old
// says that the recovery sheet was replaced since, so only the old one opens
// it.
func (m *Member) LastBackup() (made BackupMade, old, ok bool) {
	b, err := os.ReadFile(filepath.Join(m.Dir, backupFile))
	if err != nil || json.Unmarshal(b, &made) != nil || made.At.IsZero() {
		return BackupMade{}, false, false
	}
	r, err := m.Roster()
	return made, err == nil && !bytes.Equal(r.RecoveryKey, made.Key), true
}

// SheetFacts is what the recovery sheet says now, beside its code.
func (m *Member) SheetFacts() (network.SheetFacts, error) {
	r, err := m.Roster()
	if err != nil {
		return network.SheetFacts{}, err
	}
	return network.FactsOf(r, m.Info.Name), nil
}

// SheetSaved notes, for every laptop and desktop, that the user has the
// recovery sheet with facts on it on paper.
func (m *Member) SheetSaved(facts network.SheetFacts) error {
	r, err := m.Roster()
	if err != nil {
		return err
	}
	rec := network.SheetRecord{SheetFacts: facts, Key: r.RecoveryKey}
	if was, ok := m.sheetRecord(); ok {
		if bytes.Equal(was.Key, rec.Key) && len(was.Differs(facts)) == 0 {
			return nil
		}
		if len(was.Unknown) > 0 {
			// Read with none, it is empty, which doesn't marshal.
			rec.Unknown = was.Unknown
		}
	}
	body, err := json.Marshal(rec)
	if err != nil {
		return err
	}
	return m.WriteShared(network.SheetRecordID(m.Info.Network), network.KindSheet, body)
}

// sheetRecord is what the newest sheet on paper says, as far as known.
func (m *Member) sheetRecord() (network.SheetRecord, bool) {
	recs, _, err := m.Opened(network.KindSheet)
	if err != nil {
		return network.SheetRecord{}, false
	}
	for _, rec := range recs {
		var b network.SheetRecord
		if rec.ID == network.SheetRecordID(m.Info.Network) && json.Unmarshal(rec.Body, &b) == nil {
			return b, true
		}
	}
	return network.SheetRecord{}, false
}

// SheetAge is how the recovery sheet on paper compares with the network.
type SheetAge struct {
	// Unknown says that kakel doesn't know what the sheet says: an older kakel
	// made it, or nobody said yet that they have it on paper.
	Unknown bool
	// Replaced says, with Unknown, that the sheet kakel knows of was replaced,
	// and nobody said yet that the new one is on paper.
	Replaced bool
	// Old are the facts on it that aren't so any more.
	Old []network.SheetFact
}

// Sheet is how the sheet on paper compares with the network now.
func (m *Member) Sheet() SheetAge {
	r, err := m.Roster()
	if err != nil {
		return SheetAge{Unknown: true}
	}
	now, err := m.SheetFacts()
	if err != nil {
		return SheetAge{Unknown: true}
	}
	rec, ok := m.sheetRecord()
	if !ok || !bytes.Equal(rec.Key, r.RecoveryKey) {
		return SheetAge{Unknown: true, Replaced: ok}
	}
	return SheetAge{Old: rec.Differs(now)}
}

// sheetToldFile keeps which old sheet the user was told of here.
const sheetToldFile = "sheettold.json"

// SayOldSheet reports whether its user is to be told that their sheet is old,
// or that kakel doesn't know what it says: once for each time what it should
// say changes.
func (m *Member) SayOldSheet() bool {
	r, err := m.Roster()
	if err != nil {
		return false
	}
	now, err := m.SheetFacts()
	if err != nil {
		return false
	}
	b, err := json.Marshal(network.SheetRecord{SheetFacts: now, Key: r.RecoveryKey})
	if err != nil {
		return false
	}
	path := filepath.Join(m.Dir, sheetToldFile)
	if was, err := os.ReadFile(path); err == nil && bytes.Equal(was, b) {
		return false
	}
	if err := writeWhole(path, b); err != nil {
		log.Printf("network: keep that the user was told of the old recovery sheet: %v", err)
	}
	return true
}
