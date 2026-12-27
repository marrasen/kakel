// Package netmember is this kakel's place in a network of the user's
// own kakels: its keys, the local copy of the network, and the steps
// that change who is in it. Create makes a network, Invite and Approve
// let another kakel in, Join is the other kakel's side, and Recover
// takes the network back with the recovery code. Sync keeps the local
// copy in step with the relay, Write makes an edit of this kakel's, and
// TakeOver takes a removed kakel's records over. It draws nothing: the
// app asks the questions and keeps the admin key in the secrets vault.
//
// Everything lives under conf.Private()/network/<id>/, never in
// settings.json, and none of it is carried by Make Portable: a portable
// copy joins as a device of its own.
//
//	member.json   the network's name, this kakel's device and its role
//	device_key    this kakel's device, network host and box keys,
//	              sealed with DPAPI or the keyring where there is one
//	              (internal/keyseal)
//	device_key.old
//	              replaced device keys, sealed the same way, kept only
//	              while a relay may not know the new ones (oldkeys.go)
//	store/        the local copy (network.Store)
package netmember

import (
	"context"
	"crypto/ecdh"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/marrasen/kakel/internal/keyseal"
	"github.com/marrasen/kakel/internal/newfile"
	"github.com/marrasen/kakel/internal/unhurried"
	"github.com/marrasen/kakel/network"
	"github.com/marrasen/kakel/relay"
)

// The files in a network's folder.
const (
	memberFile = "member.json"
	keysFile   = "device_key"
	storeDir   = "store"
)

// InviteLasts is how long an invite stays good.
const InviteLasts = 15 * time.Minute

// Errors a person reads, each a whole sentence.
var (
	// ErrInviteGone says the relay no longer lets the invite in.
	ErrInviteGone = errors.New("the hub doesn't know this invite: it was used already or closed, or the hub was started again since. Make a new one")
	// ErrEmptyRelay says a relay holds no roster to recover from.
	ErrEmptyRelay = errors.New("the hub holds no roster yet: start a kakel of yours that has a copy, so it hands the hub its copy, then try again")
	// ErrNoVouch says the relay holds no vouch for the recovery code.
	ErrNoVouch = errors.New("the hub holds nothing the recovery code vouched for, so nothing proves this roster is yours")
	// ErrInNetwork says this kakel is in a network already.
	ErrInNetwork = errors.New("this kakel is in a network already")
	// ErrNotAdmin says only an admin kakel does that.
	ErrNotAdmin = errors.New("only a laptop or desktop in the network adds kakels")
)

// Info is member.json: what this kakel knows of its place in the
// network beside the roster.
type Info struct {
	Network string `json:"network"`
	// Name is what the network is called, as "Home". It is this kakel's
	// own: the roster carries no names.
	Name string `json:"name"`
	// Device is this kakel's device ID, and DeviceName what it is
	// called in the network.
	Device     string       `json:"device"`
	DeviceName string       `json:"deviceName"`
	Role       network.Role `json:"role"`
	// AdminItem is the secrets vault item holding this kakel's admin
	// key, "" when it holds none.
	AdminItem string `json:"adminItem,omitempty"`
	// NextAdminItem is the vault item of the admin key a key
	// replacement made, while it isn't known whether the roster names
	// it; DropAdminItems are vault items of admin keys the roster no
	// longer names, or never will, for the program to remove.
	NextAdminItem  string   `json:"nextAdminItem,omitempty"`
	DropAdminItems []string `json:"dropAdminItems,omitempty"`
	// VaultItem is the secrets vault item holding this kakel's vault key, ""
	// when it has none (secrets.go), and NextVaultItem the one a key replacement
	// made, as NextAdminItem. OldVaultItems are those of keys it had before,
	// kept as they may open earlier secrets keys that the new one doesn't.
	VaultItem     string   `json:"vaultItem,omitempty"`
	NextVaultItem string   `json:"nextVaultItem,omitempty"`
	OldVaultItems []string `json:"oldVaultItems,omitempty"`
	// VaultKeys are the vault keys of the laptops and desktops let in on this
	// kakel, by device ID: what its user compared then covers them.
	VaultKeys map[string][]byte `json:"vaultKeys,omitempty"`
	// SecretsAsk is this kakel's question to be let in to the synced secrets,
	// which its device record carries, nil for none.
	SecretsAsk *VaultAsk `json:"secretsAsk,omitempty"`
	// SecretsRefused says that another computer refused this kakel's question,
	// and that the yes its user gave with it waits for a sync to say whether a
	// computer let it in at the same moment: if none did, it is taken back
	// (AskRefused).
	SecretsRefused bool `json:"secretsRefused,omitempty"`
	// SecretsNo are the questions to be let in to the synced secrets that this
	// kakel's user refused, as RefuseSecrets keeps them: its device record
	// carries them, so the computer that asked can say so.
	SecretsNo []string `json:"secretsNo,omitempty"`
	// OldKeysFor are the relays not yet known to let in the keys a
	// key replacement put in place: the old device key is kept for them
	// (catchUpWithOld) until none is left.
	OldKeysFor []string `json:"oldKeysFor,omitempty"`
	// DeviceRecord is the ID of this kakel's own device record, which
	// carries its name to the other kakels, and DeviceRev its revision.
	DeviceRecord string `json:"deviceRecord,omitempty"`
	DeviceRev    uint64 `json:"deviceRev,omitempty"`
	// DeviceOwed is set while a change to this kakel's device record didn't go
	// out, as the record couldn't be written then (writeDevice), most often
	// for want of the network's data key: the next sync that can writes it
	// (catchUpDevice).
	DeviceOwed bool `json:"deviceOwed,omitzero"`
	// LAN are the addresses on the LAN this kakel listens on for the
	// network's kakels, as host:port, which its device record carries.
	LAN []string `json:"lan,omitempty"`
	// ServeKey, ServeSig and CodeHash are how this kakel was reached
	// before it joined, which its device record carries (DeviceBody).
	ServeKey string `json:"serveKey,omitempty"`
	ServeSig string `json:"serveSig,omitempty"`
	CodeHash string `json:"codeHash,omitempty"`
	// Folder is this copy's own mark, made anew with each folder: two joins of one
	// network are told apart by it (folder.go). One of an older kakel has none.
	Folder string `json:"folder,omitempty"`
	// Joining is set while this kakel waits for the kakel that made the
	// invite to approve it.
	Joining *Joining `json:"joining,omitempty"`
	// Recovering is set while this kakel recovers the network, and isn't in
	// it yet (rescue.go).
	Recovering bool `json:"recovering,omitzero"`
}

// Joining is a join waiting for approval.
type Joining struct {
	// Invite is the invite's own line of text.
	Invite string `json:"invite"`
	// Expires is when the invite runs out, in Unix seconds: nobody can
	// open the enrolment after it.
	Expires int64 `json:"expires"`
	// Words are the four words that the computer asking shows too
	// (network.Invite.JoinWords), "" where that one doesn't know them.
	Words string `json:"words,omitempty"`
	// Sealed is the enrolment. It is sent until a relay has it (Sent), also by a
	// kakel that ended before that, and again to a relay that started anew.
	Sealed []byte `json:"sealed,omitempty"`
	Sent   bool   `json:"sent,omitempty"`
}

// Keys are this kakel's own private keys in one network.
type Keys struct {
	Device ed25519.PrivateKey
	Host   ed25519.PrivateKey
	Box    *ecdh.PrivateKey
}

// keysJSON is how Keys are written, before they are sealed.
type keysJSON struct {
	Device []byte `json:"device"`
	Host   []byte `json:"host"`
	Box    []byte `json:"box"`
}

// NewKeys makes this kakel's keys for a network.
func NewKeys() (Keys, error) {
	_, dev, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return Keys{}, err
	}
	_, host, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return Keys{}, err
	}
	box, err := network.NewBoxKey()
	if err != nil {
		return Keys{}, err
	}
	return Keys{Device: dev, Host: host, Box: box}, nil
}

// NewAdminKey makes an admin key, for the secrets vault.
func NewAdminKey() (ed25519.PrivateKey, error) {
	_, k, err := ed25519.GenerateKey(rand.Reader)
	return k, err
}

// Line is the roster's line for a kakel with these keys and role.
func (k Keys) Line(role network.Role) network.Device {
	pub := k.Device.Public().(ed25519.PublicKey)
	return network.Device{
		ID:        network.DeviceID(pub),
		Role:      role,
		DeviceKey: pub,
		HostKey:   k.Host.Public().(ed25519.PublicKey),
		BoxKey:    k.Box.PublicKey().Bytes(),
	}
}

func (k Keys) encode() ([]byte, error) {
	return json.Marshal(keysJSON{Device: k.Device.Seed(), Host: k.Host.Seed(), Box: k.Box.Bytes()})
}

func decodeKeys(b []byte) (Keys, error) {
	var j keysJSON
	if err := json.Unmarshal(b, &j); err != nil {
		return Keys{}, err
	}
	if len(j.Device) != ed25519.SeedSize || len(j.Host) != ed25519.SeedSize {
		return Keys{}, errors.New("the keys are damaged")
	}
	box, err := ecdh.X25519().NewPrivateKey(j.Box)
	if err != nil {
		return Keys{}, err
	}
	return Keys{Device: ed25519.NewKeyFromSeed(j.Device), Host: ed25519.NewKeyFromSeed(j.Host), Box: box}, nil
}

// Member is this kakel in its network.
type Member struct {
	// Dir is the network's folder.
	Dir  string
	Info Info
	// Keys are this kakel's keys, and KeysHow says how they are kept on
	// disk. A step replaces them (swapKeys) under keysMu, while the app's
	// goroutines read them beside it (keys): a step reads them as they are.
	Keys    Keys
	KeysHow keyseal.How
	keysMu  sync.RWMutex
	Store   *network.Store

	// deviceMu guards deviceTried, the device record that catchUpDevice
	// couldn't write, with the epoch it tried in: it isn't tried again in this
	// run until something about it changed.
	deviceMu    sync.Mutex
	deviceTried string
	// infoMu guards Info: the app's goroutine reads it (Told) while a step
	// beside it writes (Change). Those that write wait for each other in turns,
	// so one of them reads it as it is.
	infoMu sync.RWMutex
	// seen is member.json as this kakel last read or wrote it, guarded by
	// infoMu: what Info holds apart from it, this kakel changed (keepOthers).
	seen *Info
	// waitMu guards waits, the forks the recovery key signed that wait on
	// relays that can't be read, the oldest first; waitsRead says what was
	// kept of them before this start is read.
	waitMu sync.Mutex
	// lookedMu guards looked, what was looked at last and when (lookAgain).
	lookedMu  sync.Mutex
	looked    map[string]lookedAt
	waits     []*forkWait
	waitsRead bool
	// swapped says finishKeys moved this kakel to its new keys, for
	// TakeLeftovers to tell, once, also to two that take them at once.
	swapped atomic.Bool
	// refilled is, by relay address, the revision of each record a
	// refill gave that relay over an older copy of a relay that was
	// away: offering the older copy again after, it is named as holding
	// it back (syncer.take).
	refilled map[string]map[string]uint64
	// aside are, by relay address and record ID, the records that relay
	// won't take (push.go).
	aside map[string]map[string]aside
	// settledOn is, by record ID, the revision of the relay's copy an edit
	// that won a clash goes on, when it went in the outbox as it was (settle).
	settledOn map[string]settledOn
	// beat are the copies held that won a clash with a copy at a higher
	// revision, which their writer has not signed again above it yet (beaten).
	beat map[string]beaten
	// headAt is, by relay address, the Seq of the head of this kakel's that
	// relay holds (heads.go).
	headAt map[string]uint64
	// writers are who wrote each record held, by ID (syncer.writer).
	writers map[string]wrote
	// addingMu guards phonesAddingFile.
	addingMu sync.Mutex
	// starting is the hub that this kakel found gathering or recovering last,
	// nil for none (HubStarted).
	startingMu sync.Mutex
	starting   *relay.HubShown
	// heard is, in a recovery, when the others heard of each roster version, by
	// its hash.
	heardMu sync.Mutex
	heard   map[string]time.Time
	// closedSeen counts the times in a row that the invite of a join was
	// closed (StandOfJoin, which one goroutine calls).
	closedSeen int
	// refusedSeen counts the times in a row that the hubs refused the key of a
	// join that the roster held lets in.
	refusedSeen int
	// removedByCode says that the join ended as JoinRemoved, and that the
	// recovery code signed the version that took this kakel out.
	removedByCode atomic.Bool
	// there says that every relay of the invite answered as it was last asked, and
	// has the enrolment.
	there bool
	// usedMu guards used, the hashes of the versions this kakel signed with
	// the recovery code since it started.
	usedMu sync.Mutex
	used   [][]byte
	// secretsMu has one settling of the synced secrets at a time, and
	// secretsNews is what OnSecretsCame set (secretrecords.go).
	secretsMu   sync.Mutex
	secretsNews atomic.Pointer[func()]
	// secretsList is the list of what removed computers could read as the
	// app last handed it, under secretsMu (secretchange.go).
	secretsList network.SecretChange
	// secretsOut are the items of the vault file that can't be synced, as the
	// last settling found, so that each is logged once.
	secretsOut map[string]SecretOut
}

// Base is where networks are kept under root, which is conf.Private().
func Base(root string) string { return filepath.Join(root, "network") }

// keyID names a network's keys in the keyring.
func keyID(network string) string { return "kakel-network-" + network }

// Find opens the network this kakel is in, under root, and is nil when
// it is in none. An error is not that: there may be one that can't be read
// now. Folders being made (their names start with a dot) are left alone.
func Find(root string) (*Member, error) {
	dir, err := networkDir(root)
	if err != nil || dir == "" {
		return nil, err
	}
	return Open(dir)
}

// Open opens the network kept in dir.
func Open(dir string) (*Member, error) {
	m := &Member{Dir: dir}
	b, err := readShared(filepath.Join(dir, memberFile))
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal(b, &m.Info); err != nil {
		return nil, fmt.Errorf("%s is damaged: %w", filepath.Join(dir, memberFile), err)
	}
	if !strings.HasPrefix(filepath.Base(dir), ".") {
		// In its place, a recovery is over (Member.rescued).
		m.Info.Recovering = false
	}
	m.seen = copyInfo(m.Info)
	if _, err := os.Stat(filepath.Join(dir, keysFile)); errors.Is(err, fs.ErrNotExist) {
		// A key replacement stopped after the old keys went and before
		// the new took their place: the new ones, which the roster names.
		if next, ok := m.readNextKeys(); ok {
			if err := m.swapKeys(next); err != nil {
				return nil, err
			}
		}
	}
	raw, how, err := keyseal.Read(filepath.Join(dir, keysFile), keyID(m.Info.Network))
	if err != nil {
		return nil, err
	}
	if m.Keys, err = decodeKeys(raw); err != nil {
		return nil, fmt.Errorf("%s: %w", filepath.Join(dir, keysFile), err)
	}
	m.KeysHow = how
	if m.Store, err = network.OpenStore(filepath.Join(dir, storeDir)); err != nil {
		return nil, err
	}
	// A key replacement stopped after the roster named the new keys and
	// before they took the old ones' place: they take it now, before
	// anything reads the roster and takes this kakel for removed. When
	// they can't yet (a locked keyring), Removed still knows it is in,
	// and finishKeys tries again.
	if next, ok := m.readNextKeys(); ok && m.namesNext(next) {
		_ = m.moveToNextKeys(next)
	}
	if len(m.Info.OldKeysFor) == 0 {
		// A swap cut short before member.json noted the relays the old
		// keys were kept for: no relay waits for them.
		m.dropOldKeys()
	}
	return m, nil
}

// start makes a network's folder beside where it goes, with its keys,
// store and member.json, for the caller to fill and then put in place
// with settle. A folder half made is never taken for a network.
func start(root string, info Info, keys Keys) (*Member, error) {
	if m, err := Find(root); err != nil || m != nil {
		if err == nil {
			err = ErrInNetwork
		}
		return nil, err
	}
	if !info.Recovering && HowRescue(root) > RescueUnsigned {
		// Its network, and the new recovery sheet, are only here.
		return nil, ErrRescueKept
	}
	if err := os.MkdirAll(Base(root), 0o700); err != nil {
		return nil, err
	}
	dir := filepath.Join(Base(root), "."+info.Network+".new")
	_ = drop(dir, info.Network)
	if err := os.Mkdir(dir, 0o700); err != nil {
		return nil, err
	}
	info.Folder = network.NewID()
	m := &Member{Dir: dir, Info: info, Keys: keys}
	raw, err := keys.encode()
	if err != nil {
		return nil, err
	}
	if m.KeysHow, err = keyseal.Write(filepath.Join(dir, keysFile), keyID(info.Network), raw); err != nil {
		_ = drop(dir, info.Network)
		return nil, err
	}
	if m.Store, err = network.OpenStore(filepath.Join(dir, storeDir)); err != nil {
		_ = drop(dir, info.Network)
		return nil, err
	}
	return m, nil
}

// settle writes member.json and puts the folder start made in its
// place.
func (m *Member) settle() error {
	if err := m.Save(); err != nil {
		return err
	}
	to := filepath.Join(filepath.Dir(m.Dir), m.Info.Network)
	if _, err := os.Stat(filepath.Join(to, memberFile)); errors.Is(err, fs.ErrNotExist) {
		// What is left of a folder this kakel left, as something wrote to it
		// while it went, or kakel stopped: no network, so nothing is lost. Not
		// with drop: the key in the keyring is the new folder's.
		_ = os.RemoveAll(to)
	}
	if err := moveSoon(m.Dir, to); err != nil {
		return err
	}
	st, err := network.OpenStore(filepath.Join(to, storeDir))
	if err != nil {
		// Back, so that another try finds it where it was.
		if back := moveFolder(to, m.Dir); back != nil {
			m.Dir = to
		}
		return err
	}
	m.Dir, m.Store = to, st
	return nil
}

// moveFolder puts a network's folder in its place. A test has it fail, as it
// does on Windows while a program has a file in the folder open.
var moveFolder = os.Rename

// abandon takes away a folder start made, keys and all.
func (m *Member) abandon() { _ = drop(m.Dir, m.Info.Network) }

// Save writes member.json, with what another kakel on the folder changed in
// it meanwhile, where this one changed nothing (keepOthers). Where that one
// moved to new keys, this one takes them, and writes its own change on top.
// Nothing is written where the folder is another's now (ErrNotOurs).
func (m *Member) Save() error { return m.locked(m.saveLocked) }

// saveLocked is Save, for a caller that holds the folder's lock.
func (m *Member) saveLocked() error {
	m.infoMu.Lock()
	defer m.infoMu.Unlock()
	if err := m.keepOthers(); err != nil {
		return err
	}
	b, err := json.MarshalIndent(m.Info, "", "\t")
	if err != nil {
		return err
	}
	if err := writeWhole(filepath.Join(m.Dir, memberFile), b); err != nil {
		return err
	}
	m.seen = copyInfo(m.Info)
	return nil
}

// WriteWhole puts body at path in one step: a crash leaves the old file
// or the new one, and so does a power cut. Each call writes a file of its
// own first, so two kakels on one folder don't mix theirs.
func WriteWhole(path string, body []byte) error { return writeWhole(path, body) }

// rename replaces a file, and readFile reads one, neither holding up the
// other (newfile); tests make them fail.
var (
	rename   = newfile.RenameOnce
	readFile = newfile.ReadOnce
)

// replaceFile puts the file at from in place of the one at to, tried again
// for a second while it can't be: on Windows it can't be replaced while it
// is read (newfile.Again).
func replaceFile(from, to string) error {
	return newfile.Again(func() error { return rename(from, to) })
}

// readShared reads a file that another process may replace meanwhile, tried
// again for a second while it can't be. One that isn't there is said at
// once.
func readShared(path string) (b []byte, err error) {
	err = newfile.Again(func() error {
		var err error
		b, err = readFile(path)
		return err
	})
	return b, err
}

// writeWhole is WriteWhole.
func writeWhole(path string, body []byte) error {
	if err := newfile.Step(path); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), "."+filepath.Base(path)+".*")
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(tmp.Name()) }()
	if _, err := tmp.Write(body); err != nil {
		_ = tmp.Close()
		return err
	}
	// On the disk before it takes the old one's name: after a power cut
	// the name could else stand for an empty file.
	if err := unhurried.Sync(tmp); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := replaceFile(tmp.Name(), path); err != nil {
		return err
	}
	// The new name too, where the system can: Windows can't sync a folder.
	if d, err := os.Open(filepath.Dir(path)); err == nil {
		_ = unhurried.Sync(d)
		_ = d.Close()
	}
	return nil
}

// Roster is the newest roster held.
func (m *Member) Roster() (*network.Roster, error) {
	r, _, err := m.Store.Roster()
	if err == nil && r == nil {
		err = network.ErrNoRoster
	}
	return r, err
}

// Device is this kakel's line in the roster it holds, and false while
// it is not in it (waiting for approval).
func (m *Member) Device() (network.Device, bool) {
	r, err := m.Roster()
	if err != nil {
		return network.Device{}, false
	}
	return r.Device(m.Info.Device)
}

// Fingerprint is this kakel's device key as the approve dialog shows
// it, SHA256:….
func (m *Member) Fingerprint() string { return m.keys().Line(m.Told().Role).Fingerprint() }

// keys is Keys as they are now, while a step beside may replace them.
func (m *Member) keys() Keys {
	m.keysMu.RLock()
	defer m.keysMu.RUnlock()
	return m.Keys
}

// KeysNow is Keys as they are now, while a step beside may replace them.
func (m *Member) KeysNow() Keys { return m.keys() }

// KeysKept is KeysHow as it is now, while a step beside may replace the
// keys.
func (m *Member) KeysKept() keyseal.How {
	m.keysMu.RLock()
	defer m.keysMu.RUnlock()
	return m.KeysHow
}

// Client is a client of the network's first relay, as this kakel.
func (m *Member) Client() (*relay.NetworkClient, error) {
	rls, err := m.Relays()
	if err != nil {
		return nil, err
	}
	return m.clientAs(rls[0], m.keys().Device), nil
}

// Relays are the relays the roster lists, in its order: home first.
// The pin of each comes only from the signed roster.
func (m *Member) Relays() ([]network.Relay, error) {
	r, err := m.Roster()
	if err != nil {
		return nil, err
	}
	if len(r.Relays) == 0 {
		return nil, errors.New("the roster lists no hub")
	}
	return slices.Clone(r.Relays), nil
}

// ClientOf is a client of the relay rl, as this kakel.
func (m *Member) ClientOf(rl network.Relay) *relay.NetworkClient {
	return m.clientAs(rl, m.keys().Device)
}

func clientFor(rl network.Relay, key ed25519.PrivateKey) *relay.NetworkClient {
	return &relay.NetworkClient{Addr: rl.Address, Pin: slices.Clone(rl.Pin), Key: key}
}

// answerWithin is how long a relay is given to answer before the next
// in the roster is tried. A test shortens it.
var answerWithin = 10 * time.Second

// syncWithin is how long a full sync with one relay may take.
const syncWithin = time.Minute

// answering is a client of the first hub, and then relay, in the roster's
// order that answers, with the roster versions it holds after the one held taken
// already: a change made through it goes on the newest roster. When
// none answers, the error says why each didn't.
func (m *Member) answering(ctx context.Context) (*relay.NetworkClient, error) {
	rls, err := m.Relays()
	if err != nil {
		return nil, err
	}
	return m.answeringOf(ctx, rls)
}

// nextRelayAfter is how long a relay may keep this kakel waiting before
// the next in the roster is asked too, so one that stalls holds nothing up
// for longer. It isn't shorter because two laptops that sign at the same
// moment, each through another relay, part the roster in two: one that is
// only slow is still the one both go through. Only asking goes by it: see
// pushNextAfter.
const nextRelayAfter = 2 * time.Second

// pushNextAfter is how long a relay may take over a new roster version
// before the others are given it too. It is longer than nextRelayAfter,
// because a relay that says no late may hold another admin's version at
// that height, and the next one, which doesn't know of it, would take this
// kakel's: the roster would part in two. One that takes longer than this to
// say no can still do that (review/phones-plan.md).
const pushNextAfter = 5 * time.Second

// answeringOf is answering among the relays rls only, the hubs of them
// first. The hubs aren't asked all at once, as two laptops that sign at the
// same moment are to go through the same one (nextRelayAfter). A relay that
// doesn't know this kakel (notHere) may have been away when it joined
// or changed its keys: the next is tried, and the refusal returned only
// when every relay refused. The next is asked too once one hasn't
// answered in nextRelayAfter, and the first answer is taken.
//
// One that holds a version this kakel doesn't take, as it waits for a yes
// or got a no, or another version altogether, takes no change signed here
// either: the next is tried, and it is the answer only when no other is
// left. Otherwise a stolen computer could bar its own removal with one
// version its user said no to.
func (m *Member) answeringOf(ctx context.Context, rls []network.Relay) (*relay.NetworkClient, error) {
	r, err := m.Roster()
	if err != nil {
		return nil, err
	}
	rls = hubsBefore(rls)
	type answer struct {
		i   int
		c   *relay.NetworkClient
		p   relay.RosterPull
		err error
	}
	var aside *relay.NetworkClient
	defer func() {
		if aside != nil {
			aside.Close()
		}
	}()
	asked, cancel := context.WithCancel(ctx)
	defer cancel()
	answers := make(chan answer, len(rls))
	started, over := 0, 0
	defer func() {
		// Those still asked are told to stop, and let go of.
		for range started - over {
			go func() { (<-answers).c.Close() }()
		}
	}()
	errs, failed := make([]error, len(rls)), make([]bool, len(rls))
	wait := time.NewTimer(0)
	defer wait.Stop()
	next := func() {
		if started == len(rls) {
			return
		}
		i, c := started, m.clientAs(rls[started], m.keys().Device)
		started++
		go func() {
			each, cancel := context.WithTimeout(asked, answerWithin)
			defer cancel()
			p, err := c.Rosters(each, r.Version)
			answers <- answer{i, c, p, err}
		}()
		wait.Reset(nextRelayAfter)
	}
	for over < len(rls) {
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-wait.C:
			next()
		case a := <-answers:
			over++
			waits := false
			if a.err == nil {
				_, waits, a.err = m.keepPulled(a.p, a.c.Pin)
			}
			if a.err == nil && waits {
				if aside == nil {
					aside = a.c
				} else {
					a.c.Close()
				}
				next()
				continue
			}
			if a.err == nil {
				return a.c, nil
			}
			a.c.Close()
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			errs[a.i], failed[a.i] = a.err, true
			for i := 0; i < len(rls) && failed[i]; i++ {
				var ref *relay.NetRefusedError
				if !notHere(errs[i]) && errors.As(errs[i], &ref) {
					// It answered, and what it said is the answer.
					return nil, errs[i]
				}
			}
			next()
		}
	}
	if c := aside; c != nil {
		aside = nil
		return c, nil
	}
	var refusal error
	var silent []error
	for _, err := range errs {
		switch {
		case !notHere(err):
			silent = append(silent, err)
		case refusal == nil:
			refusal = err
		}
	}
	if refusal != nil && len(silent) == 0 {
		return nil, refusal
	}
	// One that didn't answer may know this kakel: not refused yet.
	return nil, errors.Join(silent...)
}

// eachRelay runs do with a client of every relay in the roster, in its
// order, each given within, and returns nil when at least one did
// it: the others catch up later. When none did, the error says why each
// didn't. Each is a Part: do starts over when it is run again.
func (m *Member) eachRelay(ctx context.Context, within time.Duration, do func(ctx context.Context, c *relay.NetworkClient) error) error {
	rls, err := m.Relays()
	if err != nil {
		return err
	}
	var errs []error
	did := false
	for _, rl := range rls {
		c := m.clientAs(rl, m.keys().Device)
		err := Part(ctx, within, rl.Address, func(ctx context.Context) error { return do(ctx, c) })
		c.Close()
		if err == nil {
			did = true
			continue
		}
		errs = append(errs, err)
	}
	if did {
		return nil
	}
	return errors.Join(errs...)
}

// Pull fetches the roster versions after the one held, checks each and
// keeps it. It reports whether it took any.
func (m *Member) Pull(ctx context.Context) (bool, error) {
	r, err := m.Roster()
	if err != nil {
		return false, err
	}
	c, err := m.answering(ctx)
	if err != nil {
		return false, err
	}
	c.Close()
	now, err := m.Roster()
	return err == nil && (now.Version != r.Version || !slices.Equal(now.Hash(), r.Hash())), err
}

func (m *Member) pullWith(ctx context.Context, c *relay.NetworkClient) (bool, error) {
	r, err := m.Roster()
	if err != nil {
		return false, err
	}
	p, err := c.Rosters(ctx, r.Version)
	if err != nil {
		return false, err
	}
	took, _, err := m.keepPulled(p, c.Pin)
	return took, err
}

// keepPulled keeps the roster versions a relay gave, each checked along
// the chain held, and reports whether it took any. from is the relay's
// pin. It stops, with no error, at one that waits for a yes or got a no
// (putRun), and waits says so.
func (m *Member) keepPulled(p relay.RosterPull, from []byte) (took, waits bool, err error) {
	return m.kept(m.putRun(p.Rosters, from))
}

// kept is what keepPulled says once n versions were taken, and err stopped it.
func (m *Member) kept(n int, err error) (took, waits bool, _ error) {
	if hubWaits(err) {
		return n > 0, true, nil
	}
	if err != nil {
		return n > 0, false, fmt.Errorf("a roster from the hub doesn't check: %w", err)
	}
	return n > 0, false, nil
}

// dataKey is the data key of the roster's epoch, as unwrapped from the
// store.
func (m *Member) dataKey(r *network.Roster) (network.DataKey, error) {
	ring, err := m.Store.Keyring(m.keys().Box)
	if err != nil {
		return network.DataKey{}, err
	}
	k, ok := ring[r.Epoch]
	if !ok {
		return network.DataKey{}, network.ErrNoKey
	}
	return k, nil
}

// DeviceBody is a device record's body: what a kakel is called, and
// the addresses on its LAN it listens on for the network's kakels, as
// host:port. An address is only a hint where to try: the host key the
// roster pins decides who answers.
//
// Network is the network's name as that kakel knows it. The roster
// carries no names, so this is where a kakel that recovers with the
// code, and knows nothing else, reads the name back (#382).
//
// ServeKey, ServeSig and CodeHash say how that kakel was reached before
// it joined (#360): the host key it serves Everything with, as an
// authorized_keys line, that key's signature proving the kakel holds it
// (ServeProof), and a slow hash of its code on a public relay
// (CodeHash). A kakel that saved it then finds it by them, to move it to
// its card. Never the code itself: the records stay free of anything
// that opens a way in.
type DeviceBody struct {
	Name     string   `json:"name"`
	LAN      []string `json:"lan,omitempty"`
	Network  string   `json:"network,omitempty"`
	ServeKey string   `json:"serveKey,omitempty"`
	ServeSig string   `json:"serveSig,omitempty"`
	CodeHash string   `json:"codeHash,omitempty"`
	// SecretsAsk asks the others to let it in to the synced secrets.
	SecretsAsk *VaultAsk `json:"secretsAsk,omitempty"`
	// SecretsNo are the questions of others that its user refused, each
	// named by VaultAsk.refusal.
	SecretsNo []string `json:"secretsNo,omitempty"`
	// Page is the version of kakel on the phone that kakel's door takes
	// (PageKakel), 0 for a kakel from before it: Add a phone names those.
	Page int `json:"page,omitempty"`
}

// PageKakel is the version of kakel on the phone this kakel's door takes,
// as its device record says it.
const PageKakel = 1

// Write makes an edit of this kakel's: the next revision of the record
// id, of kind, with body, or a delete marker with deleted set. owner is
// the device an own kind belongs to, "" for a shared kind. It is signed
// and sealed, kept as the copy held and put in the outbox, for Sync to
// send. This kakel must be allowed to write it (network.Allowed).
func (m *Member) Write(id, kind, owner string, body json.RawMessage, deleted bool) (network.Sealed, error) {
	r, err := m.Roster()
	if err != nil {
		return network.Sealed{}, err
	}
	rec := network.Record{ID: id, Kind: kind, Revision: 1, Writer: m.Info.Device, Owner: owner,
		Time: time.Now().UnixMilli(), Deleted: deleted, Body: body}
	ring, ringErr := m.Store.Keyring(m.keys().Box)
	return m.Store.Edit(id, func(held network.Sealed, ok bool) (network.Sealed, error) {
		var prev *network.Record
		if ok {
			rec.Revision = held.Revision + 1
			if _, h, err := network.Unseal(r.Network, held, ring); err == nil {
				prev = &h
				// Edit times rise along a record's revisions, whatever
				// this computer's clock says: so a copy made on another
				// is always the later edit (network.LaterEdit), and two
				// copies at different revisions where the lower is the
				// later edit were made apart (see syncer.take).
				rec.Time = max(rec.Time, h.Time+1)
			}
		}
		if err := network.Allowed(r, prev, rec); err != nil {
			return network.Sealed{}, err
		}
		if ringErr != nil {
			return network.Sealed{}, ringErr
		}
		return m.sealWith(r, ring, rec)
	})
}

// sealWith signs rec as this kakel and seals it with the data key of r's
// epoch, from ring.
func (m *Member) sealWith(r *network.Roster, ring network.Keyring, rec network.Record) (network.Sealed, error) {
	key, ok := ring[r.Epoch]
	if !ok {
		return network.Sealed{}, network.ErrNoKey
	}
	sr, err := network.SignRecord(r.Network, rec, m.keys().Device)
	if err != nil {
		return network.Sealed{}, err
	}
	return network.Seal(r, sr, key, m.Info.Device, m.keys().Device)
}

// PushName writes this kakel's device record, with its name, and sends
// it to every relay. An edit the relay can't take now waits in the
// outbox.
func (m *Member) PushName(ctx context.Context) error {
	if err := m.writeDevice(); err != nil {
		return err
	}
	return m.SyncAll(ctx)
}

// writeDevice writes this kakel's device record, with its name, the
// addresses on its LAN and the network's name, into the outbox, and
// saves member.json with the record's revision. Where it can't, as this
// kakel lacks the data key, member.json already holds the change while the
// record doesn't: it says so (DeviceOwed), and the next sync that can
// writes it then (catchUpDevice).
//
// It writes what another kakel on the folder changed in member.json meanwhile,
// where this one changed nothing (keepOthers), so as not to take back the
// other's question to be let in to the synced secrets. With no record ID
// known, as this kakel opened before the first record was written, it takes
// over the latest of its own in the copy (ownDeviceRecord): a new one would be
// a second, and the others would keep whichever they read last.
func (m *Member) writeDevice() error {
	m.readOthers()
	body, err := m.deviceBody()
	if err != nil {
		return err
	}
	id := m.Told().DeviceRecord
	if id == "" {
		if r, err := m.Roster(); err == nil {
			if ring, err := m.Store.Keyring(m.keys().Box); err == nil {
				id, _ = m.ownDeviceRecord(r, ring)
			}
		}
	}
	if id == "" {
		id = network.NewOwnID(m.Info.Device)
	}
	sl, err := m.Write(id, network.KindDevice, m.Info.Device, body, false)
	if err != nil {
		m.Change(func(i *Info) { i.DeviceOwed = true })
		return errors.Join(err, m.Save())
	}
	m.Change(func(i *Info) { i.DeviceRecord, i.DeviceRev, i.DeviceOwed = id, sl.Revision, false })
	return m.Save()
}

// deviceBody is the body of this kakel's device record as member.json has it.
func (m *Member) deviceBody() ([]byte, error) {
	i := m.Told()
	return json.Marshal(DeviceBody{Name: i.DeviceName, LAN: i.LAN, Network: i.Name,
		ServeKey: i.ServeKey, ServeSig: i.ServeSig, CodeHash: i.CodeHash,
		SecretsAsk: i.SecretsAsk, SecretsNo: i.SecretsNo, Page: PageKakel})
}

// catchUpDevice writes this kakel's device record when a change to it didn't
// go out: one saved in member.json while this kakel lacked the network's data
// key (#521), which a later call with the same change sees nothing to do
// about, as member.json has it already. r and ring are the roster and keys of
// the sync it is part of, which then sends the record.
//
// It goes only by what this kakel knows it owes, not by how the record
// differs from member.json: two kakels may run on one folder (kakel -serve
// beside the desktop's), each with member.json as it read it, and each would
// find the other's record behind and write it again on every sync. A record
// is owed when a write failed (DeviceOwed), when there is none yet, or when
// the copy held is sealed with a key this kakel lacks, which every kakel on
// the folder sees alike and is mended by one write. The record written has
// this kakel's values as they are now, so where another kakel on the folder
// wrote it meanwhile, the later write is the one kept, once. What this kakel
// didn't change, as a question the other asked, it takes from member.json
// first (writeDevice).
//
// It does nothing without the data key of r's epoch, and after a write that
// failed it doesn't try the same record again in this run of kakel, so a write
// that can't go through isn't tried on every sync.
func (m *Member) catchUpDevice(r *network.Roster, ring network.Keyring) {
	if !m.Joined() || m.Told().Recovering {
		return
	}
	if _, ok := ring[r.Epoch]; !ok {
		return
	}
	if _, ok := r.Device(m.Info.Device); !ok {
		return
	}
	m.settleDeviceRecords(r, ring)
	if !m.deviceOwed(r, ring) {
		return
	}
	want, err := m.deviceBody()
	if err != nil {
		return
	}
	try := fmt.Sprint(r.Epoch, " ", m.Told().DeviceRecord, " ", string(want))
	m.deviceMu.Lock()
	tried := m.deviceTried == try
	m.deviceMu.Unlock()
	if tried {
		return
	}
	err = m.writeDevice()
	m.deviceMu.Lock()
	m.deviceTried = ""
	if err != nil {
		m.deviceTried = try
	}
	m.deviceMu.Unlock()
	if err != nil {
		log.Printf("network: couldn't write this kakel's device record, with a change that didn't go out before: %v", err)
	}
}

// deviceOwed says whether this kakel's device record has to be written for the
// others to hear what member.json holds (catchUpDevice). With no record ID
// known, a record of its own already in the copy, which another kakel on the
// folder wrote, is taken as its record and is not owed: written again, the
// network would hold two.
func (m *Member) deviceOwed(r *network.Roster, ring network.Keyring) bool {
	i := m.Told()
	if i.DeviceOwed {
		return true
	}
	if i.DeviceRecord == "" {
		id, rev := m.ownDeviceRecord(r, ring)
		if id == "" {
			return true
		}
		m.Change(func(i *Info) {
			if i.DeviceRecord == "" {
				i.DeviceRecord, i.DeviceRev = id, rev
			}
		})
		if err := m.Save(); err != nil {
			log.Printf("network: keep the ID of this kakel's device record: %v", err)
		}
		return false
	}
	sl, ok, err := m.Store.Record(i.DeviceRecord)
	if err != nil {
		return false
	}
	if !ok {
		return true
	}
	_, rec, err := network.Unseal(r.Network, sl, ring)
	if err != nil {
		// Sealed with a key this kakel lacks: written again, it opens.
		return errors.Is(err, network.ErrNoKey)
	}
	if rec.Deleted {
		return true
	}
	// Written by this kakel before it took kakel on the phone, or by an
	// older kakel on the folder: the others take this computer for too old
	// until it says so. Once written it is not owed again.
	var b DeviceBody
	return json.Unmarshal(rec.Body, &b) == nil && b.Page < PageKakel
}

// ownDeviceRecord is the ID and revision of this kakel's own device record in
// the local copy, the latest edit where it holds more than one, and "" for
// none.
func (m *Member) ownDeviceRecord(r *network.Roster, ring network.Keyring) (string, uint64) {
	recs, err := m.Store.RecordsOf(network.KindDevice)
	if err != nil {
		return "", 0
	}
	var id string
	var rev uint64
	var at int64
	for _, sl := range recs {
		_, rec, err := network.Unseal(r.Network, sl, ring)
		if err != nil || rec.Deleted || rec.Owner != m.Info.Device {
			continue
		}
		if id == "" || rec.Time > at {
			id, rev, at = rec.ID, sl.Revision, rec.Time
		}
	}
	return id, rev
}

// LearnName gives this kakel the network's name from the other kakels'
// device records, when it has none: a kakel that recovered with the
// code knew nothing but the code, and the records it reads the name
// from may reach the relay after it recovered, as a kakel with a copy
// hands an emptied relay its records back. Once learnt, the name goes
// in member.json and in this kakel's own device record, which the next
// sync sends. It returns the name this kakel has.
func (m *Member) LearnName() (string, error) {
	if m.Info.Name != "" {
		return m.Info.Name, nil
	}
	name := m.networkName()
	if name == "" {
		return "", nil
	}
	m.Change(func(i *Info) { i.Name = name })
	if !m.Joined() {
		return name, m.Save()
	}
	return name, m.writeDevice()
}

// SyncAll syncs in full with every relay in the roster, in its order,
// and returns nil when one sync went through: the edits a relay that
// didn't answer lacks wait in its outbox.
func (m *Member) SyncAll(ctx context.Context) error {
	return m.eachRelay(ctx, syncWithin, func(ctx context.Context, c *relay.NetworkClient) error {
		_, _, err := m.Sync(ctx, c, 0)
		return err
	})
}

// PullRecords syncs with the network's first relay from the records'
// revision since (see Sync), and returns the revision to ask from next
// time.
func (m *Member) PullRecords(ctx context.Context, since uint64) (uint64, error) {
	c, err := m.Client()
	if err != nil {
		return since, err
	}
	defer c.Close()
	next, _, err := m.Sync(ctx, c, since)
	return next, err
}

// Names are the names of the kakels in the network, by device ID, as
// their device records in the local copy say.
func (m *Member) Names() map[string]string {
	i := m.Told()
	out := map[string]string{i.Device: i.DeviceName}
	for owner, b := range m.devices() {
		if b.Name != "" {
			out[owner] = strings.TrimSpace(b.Name)
		}
	}
	return out
}

// networkName is the network's name as the other kakels' device
// records in the local copy give it: the one most of them give, and of
// those the first in order, so the same copy always gives the same
// name. "" when none gives one.
func (m *Member) networkName() string {
	count := map[string]int{}
	for _, b := range m.devices() {
		if n := strings.TrimSpace(b.Network); n != "" {
			count[n]++
		}
	}
	best := ""
	for n, c := range count {
		if best == "" || c > count[best] || (c == count[best] && n < best) {
			best = n
		}
	}
	return best
}

// PageKakels says of each kakel of the network, by device ID, whether its
// door takes kakel on the phone, as its device record in the local copy says:
// one whose record is from an older kakel, or not here yet, is false. This
// kakel is true.
func (m *Member) PageKakels() map[string]bool {
	out := map[string]bool{m.Told().Device: true}
	for owner, b := range m.devices() {
		out[owner] = b.Page >= PageKakel
	}
	return out
}

// LANs are the addresses on the LAN each other kakel of the network
// listens on, by device ID, as their device records in the local copy
// say.
func (m *Member) LANs() map[string][]string {
	out := map[string][]string{}
	for owner, b := range m.devices() {
		if len(b.LAN) > 0 {
			out[owner] = b.LAN
		}
	}
	return out
}

// SetLAN keeps lan as the addresses on the LAN this kakel listens on,
// and when they changed, writes its device record with them and sends
// it to the relay. An edit the relay can't take now waits in the outbox.
func (m *Member) SetLAN(ctx context.Context, lan []string) error {
	if slices.Equal(lan, m.Info.LAN) {
		return nil
	}
	m.Change(func(i *Info) { i.LAN = slices.Clone(lan) })
	if err := m.Save(); err != nil {
		return err
	}
	return m.PushName(ctx)
}

// devices are the device records of the other kakels in the local copy,
// by device ID.
func (m *Member) devices() map[string]DeviceBody {
	out := map[string]DeviceBody{}
	me := m.Told().Device
	r, err := m.Roster()
	if err != nil {
		return out
	}
	ring, err := m.Store.Keyring(m.keys().Box)
	if err != nil {
		return out
	}
	recs, err := m.Store.RecordsOf(network.KindDevice)
	if err != nil {
		return out
	}
	for _, s := range recs {
		rec, err := network.OpenRecord(r, ring, nil, s)
		if err != nil || rec.Deleted || rec.Owner == me {
			continue
		}
		var b DeviceBody
		if json.Unmarshal(rec.Body, &b) == nil {
			out[rec.Owner] = b
		}
	}
	return out
}
