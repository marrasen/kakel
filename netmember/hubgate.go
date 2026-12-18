package netmember

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"path/filepath"
	"slices"
	"sync"
	"time"

	"github.com/marrasen/kakel/network"
)

// Who may name a new hub (review/network-from-nothing-plan.md). Every
// roster version this kakel takes from somebody else goes through
// putRoster, which knows the certificate of the relay it came from, or
// that it came from none. One that changes the network's hubs is kept only
// when network.SettledHubs says so: the hub it takes off or the recovery code
// said yes, or, for a smaller change, it came from a hub this kakel knows.
// Otherwise it waits for the user: a yes in Settings › Network, or on a
// server with kakel -network-accept-hub. A no is kept too, so the same
// version doesn't ask again, and the roster stays as it is.
//
// What waits is kept in hubs.json in the network's folder, and read from
// there each time: the command on a server is another process.

// hubsFile keeps the versions that wait for a yes, those that got a no,
// and the old hubs told that another took their place.
const hubsFile = "hubs.json"

// mostHubAsks is how many versions wait for a yes at once, and mostHubNos
// how many noes are remembered.
const (
	mostHubAsks = 4
	mostHubNos  = 64
)

// hubAskAfter is how long a version that only adds a hub, or changes how
// one is reached, waits for a known hub to bring it before the user is
// asked. One that replaces the hub asks at once.
const hubAskAfter = 2 * time.Minute

// hubsKept is hubsFile.
type hubsKept struct {
	Asks []hubAsking `json:"asks,omitempty"`
	// No is the version last said no to, for a change of mind, and Nos the
	// hashes of them all.
	No  *hubAsking `json:"no,omitempty"`
	Nos [][]byte   `json:"nos,omitempty"`
	// Told are the pins of old hubs that said they stand down.
	Told [][]byte `json:"told,omitempty"`
	// Split is another kakel's side of a roster that went two ways, nil
	// for none seen (split.go).
	Split *splitKept `json:"split,omitempty"`
	// Waits are the recoveries that wait for relays that can't be read, the
	// oldest first, so the hour of each goes on after a restart (sync.go).
	Waits []waitKept `json:"waits,omitempty"`
}

// hubAsking is a version that waits for a yes, since when.
type hubAsking struct {
	Roster   network.SignedRoster `json:"roster"`
	Since    time.Time            `json:"since"`
	Replaces bool                 `json:"replaces,omitzero"`
}

// hubsMu guards hubsFile in this process: on Windows a file can't be
// replaced while somebody reads it, and the file is read every few seconds.
// kakel -network-accept-hub is another process: it and this one each try
// again for a moment when the other has the file open (readShared,
// writeWhole). A write is whole, and at worst asks once more.
var hubsMu sync.RWMutex

func (m *Member) readHubs() hubsKept {
	hubsMu.RLock()
	defer hubsMu.RUnlock()
	k, err := m.readHubsLocked()
	if err != nil {
		log.Printf("network: %v", err)
	}
	return k
}

// readHubsLocked is readHubs with hubsMu held. A file that can't be read is
// an error, as what is written over it would be lost; a damaged one starts
// anew.
func (m *Member) readHubsLocked() (hubsKept, error) {
	var k hubsKept
	b, err := readShared(filepath.Join(m.Dir, hubsFile))
	if errors.Is(err, fs.ErrNotExist) {
		return k, nil
	}
	if err != nil {
		return k, fmt.Errorf("read %s: %w", hubsFile, err)
	}
	if err := json.Unmarshal(b, &k); err != nil {
		log.Printf("network: %s is damaged, and starts anew: %v", hubsFile, err)
		return hubsKept{}, nil
	}
	return k, nil
}

// changeHubs changes hubsFile with f, which reports whether it did.
func (m *Member) changeHubs(f func(k *hubsKept) bool) error {
	hubsMu.Lock()
	defer hubsMu.Unlock()
	k, err := m.readHubsLocked()
	if err != nil {
		return err
	}
	if !f(&k) {
		return nil
	}
	b, err := json.Marshal(k)
	if err != nil {
		return err
	}
	return writeWhole(filepath.Join(m.Dir, hubsFile), b)
}

// hubAsksError says a roster version isn't taken yet: it names a hub, and
// nobody this kakel trusts for that said yes.
type hubAsksError struct{ replaces, said bool }

func (e *hubAsksError) Error() string {
	switch {
	case e.said:
		return "a roster that names another hub was turned down on this kakel, and stays out"
	case e.replaces:
		return "a roster takes a hub of this network off, and neither that hub nor the recovery code said yes: it waits for a yes on this kakel"
	}
	return "a roster changes the network's hubs, and didn't come from a hub this kakel knows: it waits for one to bring it, or for a yes on this kakel"
}

// hubWaits reports whether err says a version waits for a yes, or got a no.
func hubWaits(err error) bool {
	var h *hubAsksError
	return errors.As(err, &h)
}

// putRoster keeps a roster version from somebody else, checked along the
// chain held, and for who may name a hub. from is the pin of the relay it
// came from, nil when another kakel handed it over, or a hub this kakel
// doesn't know. Versions this kakel signed itself need no such check.
func (m *Member) putRoster(sr network.SignedRoster, from []byte) error {
	return m.Store.PutRosterIf(sr, func(cur, next *network.Roster, sr network.SignedRoster) error {
		if network.SettledHubs(cur, next, sr, from) {
			return nil
		}
		e := &hubAsksError{replaces: network.HubChangeOf(cur, next) == network.HubReplaced}
		if err := m.changeHubs(func(k *hubsKept) bool {
			if slices.ContainsFunc(k.Nos, func(h []byte) bool { return bytes.Equal(h, next.Hash()) }) {
				e.said = true
				return false
			}
			if slices.ContainsFunc(k.Asks, func(a hubAsking) bool { return bytes.Equal(a.Roster.Data, sr.Data) }) {
				return false
			}
			k.Asks = append(k.Asks, hubAsking{Roster: sr, Since: Now(), Replaces: e.replaces})
			if len(k.Asks) > mostHubAsks {
				k.Asks = k.Asks[len(k.Asks)-mostHubAsks:]
			}
			return true
		}); err != nil {
			log.Printf("network: keep that a roster waits for a yes: %v", err)
		}
		return e
	})
}

// knownPin is the certificate of a relay the roster names, for versions
// that came from one of them, whichever it was.
func (m *Member) knownPin() []byte {
	if r, err := m.Roster(); err == nil && len(r.Relays) > 0 {
		return r.Relays[0].Pin
	}
	return nil
}

// HubAsk is a roster version that names another hub, and waits for a yes.
type HubAsk struct {
	// Device is the kakel that says it is the hub, "" when the roster
	// names none, and Name what it is called.
	Device, Name string
	// Where is where the hub is, for a person.
	Where string
	// By is the kakel whose admin key signed the version, "" when the
	// roster ties the key to none.
	By string
	// Replaces says it takes the hub's place; otherwise it adds one. Drops
	// says it takes the hub at Where off with none in its place, and Moves
	// that the same hub is reached another way, at Where from now on.
	Replaces, Drops, Moves bool
	// Hash names the version for AnswerHub.
	Hash  []byte
	Since time.Time
}

// openSigned opens a version on its own signature: for reading what it
// says, not for trusting it.
func openSigned(sr network.SignedRoster) (*network.Roster, error) {
	sum := sha256.Sum256(sr.Data)
	return network.Trust(sr, sum[:])
}

// hubAsk is a as a question, and false when it no longer follows cur, or
// an admin of cur didn't sign it.
func (m *Member) hubAsk(cur *network.Roster, a hubAsking) (HubAsk, bool) {
	next, err := network.Verify(cur, a.Roster)
	if err != nil {
		return HubAsk{}, false
	}
	out := HubAsk{Hash: next.Hash(), Since: a.Since}
	// The biggest change is what is asked about, and one to a hub before one
	// to a plain relay.
	edits := network.HubEdits(cur, next)
	slices.SortStableFunc(edits, func(x, y network.HubEdit) int {
		if x.Change != y.Change {
			return int(y.Change) - int(x.Change)
		}
		switch {
		case x.Hub() == y.Hub():
			return 0
		case x.Hub():
			return -1
		}
		return 1
	})
	names := m.Names()
	if len(edits) > 0 {
		e := edits[0]
		rl := e.New
		switch {
		case e.Kind == network.HubDropped:
			rl, out.Drops = e.Old, true
		case e.Kind == network.HubElsewhere:
			out.Moves = true
		default:
			out.Replaces = e.Change == network.HubReplaced
		}
		out.Where = rl.Where()
		if rl.Hub != nil {
			out.Device = rl.Hub.Device
			out.Name = names[out.Device]
		}
	}
	for _, d := range cur.Devices {
		if len(d.Admin) > 0 && bytes.Equal(d.Admin, a.Roster.Signer) {
			out.By = names[d.ID]
		}
	}
	return out, true
}

// HubAsks is the version that names another hub and waits for a yes on
// this kakel, the oldest first; false when none does.
func (m *Member) HubAsks() (HubAsk, bool) {
	k := m.readHubs()
	if len(k.Asks) == 0 {
		return HubAsk{}, false
	}
	cur, err := m.Roster()
	if err != nil {
		return HubAsk{}, false
	}
	for _, a := range k.Asks {
		if !a.Replaces && Now().Sub(a.Since) < hubAskAfter {
			continue
		}
		if q, ok := m.hubAsk(cur, a); ok {
			return q, true
		}
	}
	return HubAsk{}, false
}

// HubTurnedDown is the version last said no to, while it still could be
// taken: for a change of mind.
func (m *Member) HubTurnedDown() (HubAsk, bool) {
	k := m.readHubs()
	if k.No == nil {
		return HubAsk{}, false
	}
	cur, err := m.Roster()
	if err != nil {
		return HubAsk{}, false
	}
	return m.hubAsk(cur, *k.No)
}

// ErrNoHubAsk says the question answered isn't waiting any more.
var ErrNoHubAsk = errors.New("that question isn't waiting any more: the network changed meanwhile")

// AnswerHub answers HubAsks' question about the version with hash: yes
// takes it, as an admin of the network signed it, and no keeps the roster
// as it is. Yes also takes one turned down before.
func (m *Member) AnswerHub(hash []byte, yes bool) error {
	k := m.readHubs()
	is := func(a hubAsking) bool {
		sum := sha256.Sum256(a.Roster.Data)
		return bytes.Equal(sum[:], hash)
	}
	var ask *hubAsking
	if i := slices.IndexFunc(k.Asks, is); i >= 0 {
		ask = &k.Asks[i]
	} else if k.No != nil && is(*k.No) {
		ask = k.No
	}
	if ask == nil {
		return ErrNoHubAsk
	}
	if yes {
		// The user is who says yes here: the signatures are checked as
		// always.
		if err := m.Store.PutRoster(ask.Roster); err != nil && !errors.Is(err, network.ErrOlder) {
			if errors.Is(err, network.ErrRosterFork) {
				return ErrNoHubAsk
			}
			return err
		}
	}
	said := *ask
	return m.changeHubs(func(k *hubsKept) bool {
		k.Asks = slices.DeleteFunc(k.Asks, is)
		if yes {
			k.No = nil
			k.Nos = slices.DeleteFunc(k.Nos, func(h []byte) bool { return bytes.Equal(h, hash) })
			return true
		}
		k.No = &said
		if !slices.ContainsFunc(k.Nos, func(h []byte) bool { return bytes.Equal(h, hash) }) {
			k.Nos = append(k.Nos, slices.Clone(hash))
		}
		if len(k.Nos) > mostHubNos {
			k.Nos = k.Nos[len(k.Nos)-mostHubNos:]
		}
		return true
	})
}

// Question is q in words: "robin-laptop says it is Home's new hub. Did
// you do this?"
func (q HubAsk) Question(network string) string {
	first := network + " has"
	if network == "" {
		network, first = "the network", "The network has"
	}
	who := q.Name
	if who == "" && q.Device != "" {
		who = "kakel " + shortID(q.Device)
	}
	switch {
	case q.Drops && who != "":
		return fmt.Sprintf("%s is to be no hub of %s any more. Did you do this?", who, network)
	case q.Drops:
		return fmt.Sprintf("The hub at %s is to be no hub of %s any more. Did you do this?", q.Where, network)
	case q.Replaces && who != "":
		return fmt.Sprintf("%s says it is %s's new hub. Did you do this?", who, network)
	case q.Replaces:
		return fmt.Sprintf("The relay at %s says it is %s's new hub. Did you do this?", q.Where, network)
	case q.Moves && who != "":
		return fmt.Sprintf("%s is to be reached at %s as a hub of %s. Did you do this?", who, q.Where, network)
	case q.Moves:
		return fmt.Sprintf("A hub or relay of %s is to be reached at %s. Did you do this?", network, q.Where)
	case who != "":
		return fmt.Sprintf("%s says it is a hub of %s, at %s. Did you do this?", who, network, q.Where)
	}
	// The network's name stays as the user wrote it, also first.
	return fmt.Sprintf("%s another hub or relay now, at %s. Did you do this?", first, q.Where)
}

// takeHanded takes roster versions another kakel, or a hub nothing
// vouches for yet, handed over, in order, and stops at the first that
// waits or doesn't check. Those held already are passed over.
func (m *Member) takeHanded(ctx context.Context, rs []network.SignedRoster) error {
	held, err := m.Store.Rosters(0)
	if err != nil {
		return err
	}
	have := map[string]bool{}
	for _, sr := range held {
		have[string(sr.Data)] = true
	}
	for _, sr := range rs {
		if have[string(sr.Data)] {
			continue
		}
		if err := m.takeRoster(ctx, sr, nil, false); err != nil {
			m.sawOther(rs, err)
			return err
		}
	}
	return nil
}
