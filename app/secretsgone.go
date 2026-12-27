package app

import (
	"encoding/json"
	"errors"
	"io/fs"
	"log"
	"os"
	"path/filepath"
	"slices"

	"github.com/marrasen/kakel/internal/newfile"
	"github.com/marrasen/kakel/netmember"
	"github.com/marrasen/kakel/network"
)

// A change that may drop computers out of the network, as a hub taken over, a
// split settled or a recovery, keeps on disk before it signs who could open the
// synced secrets, and who was in the network. The list of what those that went
// could read is made from it once the change stands, and at the next start
// where kakel ended in between (#475).

// goneWatchName is the file's name, beside what syncing keeps here.
const goneWatchName = "secrets-gone.json"

// goneWatch is what the file holds: of the network Network, at roster version
// Version, the computers Before, and those of them that could open the synced
// secrets, Readers. Wait says the secrets come to this computer after the
// change, as to one that recovered the network.
type goneWatch struct {
	Network string   `json:"network"`
	Version uint64   `json:"version"`
	Before  []string `json:"before"`
	Readers []string `json:"readers,omitempty"`
	Wait    bool     `json:"wait,omitempty"`
}

// goneWatchOf is what r says of who is in, and who of them could open the
// synced secrets: those of had too, as the program's goroutine knew them,
// where r lets this computer, me, open them.
func goneWatchOf(r *network.Roster, me string, had []string) goneWatch {
	w := goneWatch{Network: r.Network, Version: r.Version, Readers: slices.Clone(had)}
	for _, d := range r.Devices {
		w.Before = append(w.Before, d.ID)
	}
	var now []string
	for _, rd := range r.SecretsReaders() {
		now = append(now, rd.Device)
	}
	if slices.Contains(now, me) {
		w.Readers = append(w.Readers, readersBut(now, me)...)
	}
	w.Readers = slices.Compact(slices.Sorted(slices.Values(w.Readers)))
	return w
}

// goneIn are the computers of w that r no longer names: those the change
// dropped, and nobody removed before it.
func (w goneWatch) goneIn(r *network.Roster) []string {
	if r == nil || r.Network != w.Network || r.Version <= w.Version {
		return nil
	}
	return slices.DeleteFunc(slices.Clone(w.Before), func(id string) bool { _, in := r.Device(id); return in })
}

// goneWatchPath is where the file is.
func (a *app) goneWatchPath() (string, error) {
	p, err := a.secretsLocalPath()
	if err != nil {
		return "", err
	}
	return filepath.Join(filepath.Dir(p), goneWatchName), nil
}

// watchGone keeps w, off the program's goroutine, before the change signs. A
// failure is logged, and the change goes on: the list is made all the same
// unless kakel ends before the change stands.
func (a *app) watchGone(w goneWatch) {
	path, err := a.goneWatchPath()
	var b []byte
	if err == nil {
		b, err = json.Marshal(w)
	}
	if err == nil {
		err = os.MkdirAll(filepath.Dir(path), 0o700)
	}
	if err == nil {
		a.goneWatches.Add(1)
		err = newfile.Replace(path, b, 0o600)
	}
	if err != nil {
		log.Printf("network: keep who could open the synced secrets before the change: %v", err)
	}
}

// watchGoneOf is watchGone of what m's roster says, off the program's
// goroutine, and what it kept.
func (a *app) watchGoneOf(m *netmember.Member, me string, had []string) goneWatch {
	r, err := m.Roster()
	if err != nil {
		log.Printf("network: read who could open the synced secrets before the change: %v", err)
		return goneWatch{Readers: had}
	}
	w := goneWatchOf(r, me, had)
	a.watchGone(w)
	return w
}

// unwatchGone takes the file away, once the change didn't stand or its list is
// made: off the program's goroutine, and only once the list is on the disk, so
// that no stop between loses it, nor makes it twice (#577).
func (a *app) unwatchGone() {
	path, err := a.goneWatchPath()
	if err != nil {
		return
	}
	gen := a.goneWatches.Load()
	a.secretsLocalSaveThen(func() {
		if a.goneWatches.Load() != gen {
			// Another change kept the file anew since: it is that one's.
			return
		}
		if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
			log.Printf("network: take away who could open the synced secrets before the change: %v", err)
		}
	})
}

// goneListed puts those of gone that were among w's readers on the list of
// what they could read, and takes the file away.
func (a *app) goneListed(w goneWatch, gone []string) {
	a.secretsGoneCouldRead(w.Readers, gone)
	a.unwatchGone()
}

// goneAfterStart makes the list for a change that kakel ended in, once m, its
// network, is open: of those it dropped, the ones the list doesn't have yet, by
// their IDs (#577). The file is read here, as the network opens.
func (a *app) goneAfterStart(m *netmember.Member) {
	path, err := a.goneWatchPath()
	if err != nil {
		return
	}
	b, err := newfile.ReadShared(path)
	if errors.Is(err, fs.ErrNotExist) {
		return
	}
	var w goneWatch
	if err == nil {
		err = json.Unmarshal(b, &w)
	}
	r, rerr := m.Roster()
	switch {
	case err != nil:
		log.Printf("network: read who could open the synced secrets before a change: %v", err)
	case rerr != nil || r.Network != w.Network:
		// Another network's, or none yet: left for its own.
		return
	default:
		gone := slices.DeleteFunc(w.goneIn(r), a.changeHas)
		a.secretsGoneCouldRead(w.Readers, gone)
	}
	a.unwatchGone()
}
