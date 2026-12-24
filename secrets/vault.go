package secrets

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"golang.org/x/crypto/ssh"
)

// Kind says what an item is, which is what the list shows and what a
// copy means.
type Kind string

const (
	// Password is a secret to put on the clipboard or type into a pane.
	Password Kind = "password"
	// Note is text the user keeps: a recovery code, a licence, an
	// answer to a security question.
	Note Kind = "note"
	// Passphrase is what opens a private key file, kept so the window
	// unlocks that key without asking. File says which key it is.
	Passphrase Kind = "passphrase"
	// NetworkAdminKey is the admin key of a network of the user's own
	// kakels: it signs who is in the network. kakel keeps it here so a
	// locked vault keeps a thief from changing the network. It is never
	// offered to sign in with or to type.
	NetworkAdminKey Kind = "network-admin-key"
	// CarriedKey is a private SSH key another of the user's kakels
	// carried here, sealed in the vault this kakel's own device key
	// opens, to sign in with while every laptop is closed (#357). Public
	// is its public key. It is never shown, typed or copied.
	CarriedKey Kind = "carried-ssh-key"
	// PhoneKey is the private WireGuard key of a phone on the user's
	// network, in base64, made here to show as the phone's codes. Phone
	// is the phone's ID. It is never typed, edited, copied or offered to
	// sign in with.
	PhoneKey Kind = "phone-key"
	// VaultKey is the private half of this computer's key to the synced
	// secrets (network.VaultKey). It is in no list, and is never shown, typed,
	// copied, exported, imported or synced: only PutVaultKey and
	// VaultKeySecret reach it, and Items, Secret, Put and Everything act as if
	// it weren't there.
	VaultKey Kind = "network-vault-key"
)

// Item is one thing in the vault, without the secret in it.
//
// The list is drawn from these, so the window can show what is in the
// vault without holding any of it. Secret fetches the value for the one
// item a user asked for.
type Item struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Kind Kind   `json:"kind"`
	User string `json:"user,omitempty"`

	// File is the private key file the secret opens: a Passphrase's
	// always, and any other secret the user chose to unlock a key with.
	// It is what PassphraseFor matches on, so renaming the item leaves
	// the key still unlocking. A file has one secret at most.
	File string `json:"file,omitempty"`

	// Logins are where the secret signs in, each user@host as the
	// sign-in question names it. They are what PasswordFor matches on;
	// one password may sign in to several machines.
	Logins []string `json:"logins,omitempty"`

	// URL is where the secret is used, and Notes is whatever was
	// written beside it. Both are empty for most.
	//
	// Nothing in the window asks for either. They are here so that a
	// secret imported from a manager that had them keeps them, and
	// carries them back out again: a way out that quietly drops a
	// column is a way out that loses the user's work.
	//
	// Notes is not what a Note holds. A note's own text is its value,
	// the way a password's is; this is what somebody wrote beside a
	// login, which every manager has a field for and which used to go
	// nowhere. A real export found that: an entry with a password and
	// three recovery codes in its notes came in as the password alone.
	URL   string `json:"url,omitempty"`
	Notes string `json:"notes,omitempty"`

	// Public is a CarriedKey's public key, as authorized_keys writes
	// one, so the key is listed without the vault's secret being read.
	Public string `json:"public,omitempty"`

	// Phone is the ID of the phone a PhoneKey is for, as the network's
	// roster has it.
	Phone string `json:"phone,omitempty"`
	// Network is the ID of that phone's network: a key of another
	// network's phone is never taken for one left over here.
	Network string `json:"network,omitempty"`
	// Device is the ID of the kakel that made it. Two kakels may share
	// these secrets, and only the one that made a key knows that its
	// phone was never added.
	Device string `json:"device,omitempty"`

	// Here says that the item is kept on this computer only (here.go):
	// it is in this computer's own file, never in the vault file, and is
	// never synced. It is never written: where the item is says it.
	Here bool `json:"-"`

	// Earlier counts its earlier values (history.go), as the list shows it.
	// It is never written: the history says it.
	Earlier int `json:"-"`

	Made    time.Time `json:"made"`
	Changed time.Time `json:"changed"`
}

// entry is an item with its secret, which is what the sealed half
// holds.
type entry struct {
	Item
	Value string `json:"value"`
	// Key is an SSH key's private key file, as it was on disk, locked with
	// Value (sshkey.go). In the sealed half, never in the list.
	Key []byte `json:"key,omitempty"`
	// History is its earlier values, the oldest first, and Forgot the IDs of
	// those forgotten here (history.go).
	History []Earlier `json:"history,omitempty"`
	Forgot  []string  `json:"forgot,omitempty"`
}

// contents is everything under the data key.
type contents struct {
	// Saves counts the times this vault has been written, and goes up
	// by one each time.
	//
	// Inside the sealed half, so it cannot be edited without the key.
	// Every copy of this file that was ever written is validly sealed,
	// so opening one proves somebody had the key and not that this is
	// the newest one. The count is the only thing in the file that says
	// which write it is.
	//
	// refresh compares it against the count this vault last wrote, to
	// notice that another window has saved since and take that window's
	// items in before this one's change goes on top. That comparison
	// needs nothing kept outside the file: both numbers are the vault's
	// own.
	//
	// It is not a guard against an older copy of the file being put
	// back, and is not meant as one. Such a copy would restore a key
	// slot revoked since, and that is all it costs: the secrets in it
	// were already readable by the key it restores, so what the
	// rollback buys is the ones added afterwards. Anybody who can write
	// this file is running as the user, and somebody running as the user
	// can read the passphrase as it is typed, have the SSH agent sign
	// for them, or replace kakel itself. Guarding this file against
	// them while all of that is open is guarding the smallest door in
	// the house.
	//
	// Catching a rollback would need the highest count ever seen kept
	// somewhere else, and whatever kept it would come back along with
	// this file in the one case worth catching: a home directory
	// restored from a backup, where the vault has quietly gone back
	// three weeks. So that check would miss the accident it was most
	// useful for and catch only a narrow attack.
	Saves uint64 `json:"saves,omitempty"`

	// LockAfter is how long the vault may go unused before the window
	// locks it, in whole seconds: 0 for never.
	//
	// Inside the sealed half, like Saves, so changing it takes the key.
	// In a settings file anybody could have turned it off, and the point
	// of it is a vault that closes itself while the user is away.
	LockAfter int64 `json:"lockAfter,omitempty"`

	Entries []entry `json:"entries"`

	// Synced is what this vault keeps of syncing its passwords, notes and SSH keys
	// with the user's other computers (sync.go).
	Synced []SyncState `json:"synced,omitempty"`

	// Here notes, for each computer that keeps items on itself only, how
	// many: no name, and no value (here.go, hereNote).
	Here []hereNote `json:"here,omitempty"`

	// Joined are the joins of copies of one SSH key made in the last 30
	// days, by item ID (JoinedInto): so another kakel on the same file
	// follows a join it didn't make.
	Joined []joinNote `json:"joined,omitempty"`
}

// ErrLocked says the vault has not been opened yet.
var ErrLocked = errors.New("secrets: locked")

// ErrNoSuchItem says nothing in the vault has that id.
var ErrNoSuchItem = errors.New("secrets: there is no such item")

// errVaultKey says that only PutVaultKey puts one in.
var errVaultKey = errors.New("secrets: a vault key is kept by kakel alone")

// Vault is a file of secrets and, once unlocked, what is in it.
//
// A Vault is safe to use from several goroutines. It is locked until a
// key opens it, and Lock puts it back: the window locks it when it
// locks the SSH keys, so the two go together.
type Vault struct {
	path string

	mu   sync.Mutex
	file *file
	// holding counts the holds on key files a settling may not adopt yet
	// (HoldAdoption).
	holding map[string]int
	// joined are the items that went as they were joined into another, by
	// the ID of that one (JoinedInto), and joins those the file notes.
	joined map[string]string
	joins  []joinNote
	// unread says the last look at the files didn't read them, as another
	// process held them: what was read before stands (Unread).
	unread bool
	// data is the key the contents are sealed with, and nil while the
	// vault is locked. Its presence is what "unlocked" means.
	data  []byte
	items []entry
	// synced is the file's Synced.
	synced []SyncState

	// herePath is the file of the items kept on this computer only, ""
	// for none (here.go). here and hereGone are what it holds, and
	// hereSaves its count of saves. hereErr says why it doesn't read, and
	// hereAside where one these secrets didn't open was set aside.
	herePath  string
	here      []hereEntry
	hereGone  []HereGone
	hereSaves uint64
	hereErr   error
	hereAside string
	// hereLost is when the file was found deleted while open, and written
	// again.
	hereLost time.Time
	// hereNonce is the seal's nonce of the file as it was last read or
	// written, and hereDisk the highest count of saves seen in it.
	hereNonce []byte
	hereDisk  uint64
	// hereMissing is how many items the vault file notes that this
	// computer keeps on itself only, where their file was not found at
	// unlock: 0 for none, or once dismissed. notes are the vault file's
	// notes (hereNote).
	hereMissing int
	notes       []hereNote

	// saves is the count in the file as it was opened, and what the next
	// write puts one above. seen is the highest count seen in the file.
	saves, seen uint64

	// lockAfter is the file's LockAfter, and used when something last
	// reached into the vault: see Unused.
	lockAfter time.Duration
	used      time.Time

	// now is the clock, for a test that wants times it chose.
	now func() time.Time

	// refuse says why a key can't be an SSH key item here (RefuseKeys).
	refuse func(ssh.PublicKey) error

	// computer is what this computer is called, as its earlier values say
	// (SetComputer).
	computer atomic.Pointer[string]
}

// Open reads the vault at path. It comes back locked.
//
// A path with no file there is not an error: the answer is a vault that
// says it does not exist yet, which is what the window offers to
// create.
func Open(path string) (*Vault, error) {
	v := &Vault{path: path, now: time.Now}
	f, err := readFile(path)
	switch {
	case errors.Is(err, os.ErrNotExist):
		return v, nil
	case err != nil:
		return nil, err
	}
	v.file = f
	return v, nil
}

// Exists reports whether there is a vault to open.
//
// Off the disk when this one has never seen a file there, because
// another window may have created it since. A window that had looked
// at the secrets before they existed answered "no" for the rest of its
// life, and offered to create a vault that then refused the name.
func (v *Vault) Exists() bool {
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.file == nil {
		if f, err := readFile(v.path); err == nil {
			v.file = f
		}
	}
	return v.file != nil
}

// Locked reports whether the vault still needs a key.
func (v *Vault) Locked() bool {
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.data == nil
}

// Path is where the vault is kept.
func (v *Vault) Path() string { return v.path }

// Create makes a vault at path that signer opens, and leaves it
// unlocked.
//
// It refuses to write over one that is already there: the file holds
// the only copy of what is in it.
func Create(path string, signer ssh.Signer, keyFile string) (*Vault, error) {
	if err := usable(signer.PublicKey()); err != nil {
		return nil, err
	}
	// The name is taken before anything else, and by the one call that
	// cannot say yes to two callers. Looking first and writing after
	// left a gap: the write goes through a rename, which replaces
	// whatever is there, so a second window creating a vault in that gap
	// wrote over the first one's -- and the file holds the only copy of
	// what is in it.
	//
	// The file left here is empty. It is replaced by the real one below,
	// and taken away again if that never happens: an empty file reads as
	// a vault that cannot be opened, which is worse than no vault.
	took, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		if errors.Is(err, os.ErrExist) {
			return nil, fmt.Errorf("secrets: %s is already there", path)
		}
		return nil, fmt.Errorf("secrets: create %s: %w", path, err)
	}
	if err := took.Close(); err != nil {
		return nil, fmt.Errorf("secrets: create %s: %w",
			path, errors.Join(err, os.Remove(path)))
	}
	give := func(err error) (*Vault, error) {
		return nil, errors.Join(err, os.Remove(path))
	}

	data, err := newDataKey()
	if err != nil {
		return give(err)
	}
	s, err := wrapFor(signer, data, keyFile)
	if err != nil {
		wipe(data)
		return give(err)
	}
	v := &Vault{path: path, now: time.Now, data: data, file: &file{
		Version: fileVersion,
		Slots:   []slot{s},
	}}
	done, err := v.lockFiles()
	if err != nil {
		wipe(data)
		return give(err)
	}
	defer done()
	if err := v.save(); err != nil {
		wipe(data)
		return give(err)
	}
	v.touch()
	return v, nil
}

// wrapFor builds a slot that signer opens, holding the data key.
func wrapFor(signer ssh.Signer, data []byte, keyFile string) (slot, error) {
	challenge := make([]byte, 32)
	if _, err := rand.Read(challenge); err != nil {
		return slot{}, fmt.Errorf("secrets: create a challenge: %w", err)
	}
	salt := make([]byte, 16)
	if _, err := rand.Read(salt); err != nil {
		return slot{}, fmt.Errorf("secrets: create a salt: %w", err)
	}
	key, err := slotKeyFrom(signer, challenge, salt)
	if err != nil {
		return slot{}, err
	}
	defer wipe(key)
	nonce, box, err := seal(key, data, nil)
	if err != nil {
		return slot{}, err
	}
	return slot{
		Kind:        slotKindSSH,
		Fingerprint: Fingerprint(signer.PublicKey()),
		KeyFile:     keyFile,
		Challenge:   challenge,
		Salt:        salt,
		Nonce:       nonce,
		Wrapped:     box,
	}, nil
}

// Wants reports the fingerprints of the keys that open this vault, so
// the window can pick one it already has unlocked rather than asking
// for a passphrase it does not need.
func (v *Vault) Wants() []string {
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.file == nil {
		return nil
	}
	out := make([]string, 0, len(v.file.Slots))
	for _, s := range v.file.Slots {
		if s.Kind != slotKindSSH {
			// A passphrase slot has no key to offer and nothing to
			// match: what it wants is asked for, not held.
			continue
		}
		out = append(out, s.Fingerprint)
	}
	return out
}

// Unlock opens the vault with the first of these signers that fits.
//
// Handed every key the window has unlocked, so opening a vault costs
// nothing once a server has been reached. A key that opens no slot is
// passed over rather than reported: the caller offered what it had.
func (v *Vault) Unlock(signers []ssh.Signer) error {
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.data != nil {
		return nil
	}
	// Off the disk again rather than out of memory. This vault may have
	// been locked for hours, and another window may have added a key or
	// a secret since: the file is the vault, and what was read when it
	// was opened is a copy of how it looked then.
	if err := v.reopen(); err != nil {
		return err
	}
	// A slot that does not open is remembered and the next key is still
	// tried. The whole point of more than one slot is that losing one
	// does not lose the vault, and giving up on the first bad slot took
	// that away: a damaged slot for the key offered first shut out a key
	// offered second whose own slot was untouched.
	var trouble error
	keep := func(err error) {
		if trouble == nil {
			trouble = err
		}
	}
	for _, signer := range signers {
		if usable(signer.PublicKey()) != nil {
			continue
		}
		want := Fingerprint(signer.PublicKey())
		for _, s := range v.file.Slots {
			if s.Kind != slotKindSSH || s.Fingerprint != want {
				continue
			}
			key, err := slotKeyFrom(signer, s.Challenge, s.Salt)
			if err != nil {
				keep(err)
				continue
			}
			data, err := unseal(key, s.Nonce, s.Wrapped, nil)
			wipe(key)
			if err != nil {
				// The slot names this key and the key did not open it,
				// so the file has been tampered with or the key has
				// been replaced under the same name. Worth reporting if
				// nothing else opens it, and not worth stopping for.
				keep(fmt.Errorf("secrets: the key %s is named by a slot it does not open: %w",
					want, err))
				continue
			}
			// The contents are one sealed blob every slot shares, so
			// another will not read them either: this is the answer.
			return v.openWith(data)
		}
	}
	if trouble != nil {
		return trouble
	}
	return ErrWrongKey
}

// reopen reads the file again, for a way in that is about to try to
// open it.
//
// Every way in does this. The copy in memory is of how the vault
// looked when it was opened, which may be hours ago and may be before
// another window wrote it, and opening the copy and then saving would
// put that copy over the disk.
//
// A file that has gone answers the way a window that never had one is
// answered, rather than with an open() error after a dialog that
// should never have gone up. A file that is there and will not be read
// is refused outright: handing over secrets out of a file nobody can
// say is still the same one is the one thing this must not do.
//
// The caller holds the lock.
func (v *Vault) reopen() error {
	switch f, err := readFile(v.path); {
	case err == nil:
		v.file = f
		return nil
	case errors.Is(err, os.ErrNotExist):
		v.file = nil
		return fmt.Errorf("secrets: there is nothing at %s yet", v.path)
	default:
		return err
	}
}

// readContents unseals the items with the data key.
func (v *Vault) readContents(data []byte) error {
	c, err := v.contentsOf(v.file, data)
	if err != nil {
		return err
	}
	v.items = c.Entries
	v.synced = c.Synced
	v.notes = c.Here
	v.saves = c.Saves
	v.takeJoins(c.Joined)
	v.seen = max(v.seen, c.Saves)
	v.lockAfter = time.Duration(c.LockAfter) * time.Second
	v.touch()
	return nil
}

// contentsOf unseals one file's items with the data key, without
// putting them on the vault.
//
// Its own step because refresh has to read a file and decide whether to
// adopt it, and deciding after it has already been adopted is too late.
func (v *Vault) contentsOf(f *file, data []byte) (contents, error) {
	if len(f.Sealed) == 0 {
		return contents{}, nil
	}
	plain, err := unseal(data, f.Nonce, f.Sealed, nil)
	if err != nil {
		return contents{}, fmt.Errorf("secrets: open %s: %w", v.path, err)
	}
	var c contents
	if err := json.Unmarshal(plain, &c); err != nil {
		wipe(plain)
		return contents{}, fmt.Errorf("secrets: read what is in %s: %w", v.path, err)
	}
	wipe(plain)
	for i, e := range c.Entries {
		if e.isVaultKey() {
			c.Entries[i].Kind = VaultKey
		}
	}
	return c, nil
}

// vaultKeyStart begins the value of each vault key, and of no phone's key.
const vaultKeyStart = "x25519:"

// isVaultKey reports whether an item read from the file is a vault key. It is
// written there as a phone's key with no phone. An older kakel doesn't know the
// vault key's own kind, so it would offer it as a password to sign in with, and
// take it in again from a file. A phone's key it leaves alone.
func (e entry) isVaultKey() bool {
	return e.Kind == PhoneKey && e.Phone == "" && strings.HasPrefix(e.Value, vaultKeyStart)
}

// refresh takes in whatever another window has written, so this
// window's change goes on top of it rather than over it.
//
// Both windows read the file once when they opened it and each save
// writes the whole of it back, so without this the one that saved
// second wrote the other's secrets away and said nothing at all. The
// file holds the only copy of what is in it.
//
// Only a file that says it has been written more times than this vault
// has. Everything else is left alone, because what is in memory is then
// the better answer: a read that failed, a file this key does not open,
// a count no higher than ours.
//
// This narrows the gap rather than closing it. Two windows that both
// read and then both write inside the same moment still lose one of the
// two, and catching that needs a lock on the file or a rename that
// refuses to replace what it did not read. What it does fix is the case
// anybody actually meets: two windows open, minutes apart.
func (v *Vault) refresh() {
	// The items kept on this computer only too, after the vault file: a
	// move between the two that a stop cut is settled by what the vault
	// file says (settleMoves).
	defer v.refreshHere()
	f, err := readFile(v.path)
	// Unread where the disk didn't give it, as another process had it open
	// past the tries again: not where it isn't there, nor where what it
	// holds can't be read, which another look doesn't mend.
	var pe *fs.PathError
	v.unread = errors.As(err, &pe) && !errors.Is(err, os.ErrNotExist)
	if err != nil {
		return
	}
	c, err := v.contentsOf(f, v.data)
	if err != nil {
		return
	}
	v.seen = max(v.seen, c.Saves)
	// Another write is one with a higher count, or the same count and
	// another seal: two kakels that each wrote the next count, where there
	// were no locks on the files (lock.go).
	if c.Saves < v.saves || c.Saves == v.saves && bytes.Equal(f.Nonce, v.file.Nonce) {
		return
	}
	v.file = f
	v.items = c.Entries
	v.synced = c.Synced
	v.notes = c.Here
	v.saves = c.Saves
	v.takeJoins(c.Joined)
	v.lockAfter = time.Duration(c.LockAfter) * time.Second
}

// Saves is how many times this vault has been written, as the file this
// one last read says.
//
// refresh is what the count is for: see the note on contents.Saves.
// This reports it so a test can watch a save land.
func (v *Vault) Saves() uint64 {
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.saves
}

// touch says the vault has just been used. The caller holds the lock.
//
// On the wall clock, with the monotonic reading stripped: on some
// systems that stops while the computer sleeps, and a laptop closed for
// an hour has to come back to a vault that locks.
func (v *Vault) touch() { v.used = v.now().Round(0) }

// Unused is how long it has been since anything reached into the
// vault: opened it, read a secret out, or changed what is in it.
// Listing the names does not count, as an open secrets pane does that
// every second whether anybody is looking or not.
func (v *Vault) Unused() time.Duration {
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.data == nil {
		return 0
	}
	return v.now().Round(0).Sub(v.used)
}

// LockAfter is how long the vault may go unused before it is locked,
// or 0 for never. A locked vault does not know: the time is sealed in
// with the secrets.
func (v *Vault) LockAfter() time.Duration {
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.data == nil {
		return 0
	}
	// Not off the disk: this is asked every few seconds. A change made
	// in another window comes in with the next look at the file, which
	// listing the secrets is.
	return v.lockAfter
}

// SetLockAfter changes how long the vault may go unused before it is
// locked, and saves. 0 is never. It is kept to the second.
func (v *Vault) SetLockAfter(d time.Duration) error {
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.data == nil {
		return ErrLocked
	}
	if d < 0 {
		return errors.New("secrets: a time to lock after cannot be negative")
	}
	// On top of what is on the disk now, not over it.
	done, err := v.lockFiles()
	if err != nil {
		return err
	}
	defer done()
	v.refresh()
	v.touch()
	was := v.lockAfter
	v.lockAfter = d.Truncate(time.Second)
	if err := v.save(); err != nil {
		v.lockAfter = was
		return err
	}
	return nil
}

// Lock drops the key and everything it opened. What is on disk stays.
func (v *Vault) Lock() {
	v.mu.Lock()
	defer v.mu.Unlock()
	wipe(v.data)
	v.data = nil
	for i := range v.items {
		v.items[i].Value = ""
	}
	v.items = nil
	v.synced = nil
	v.joins = nil
	for i := range v.here {
		v.here[i].Value = ""
	}
	v.here, v.hereGone, v.hereSaves, v.hereErr, v.hereNonce = nil, nil, 0, nil, nil
	// What was said of the file is said again at the next unlock, where
	// it still is so.
	v.hereAside, v.hereLost, v.hereMissing, v.notes = "", time.Time{}, 0, nil
}

// Items is what is in the vault, by name, without any of the secrets.
func (v *Vault) Items() ([]Item, error) {
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.data == nil {
		return nil, ErrLocked
	}
	// The list is what the user picks from, so it is worth a look at
	// the file first: a secret another window added is one this one
	// would otherwise not offer until it wrote something itself. Where
	// another kakel holds the files too long, the list is what was read
	// last, and nothing is read or written (lockFiles logs it): the pane
	// asks every second, and an empty list would say there are none.
	if done, err := v.lockFiles(); err == nil {
		defer done()
		v.refresh()
	} else if errors.Is(err, ErrLocked) {
		return nil, err
	} else {
		v.unread = true
	}
	return v.sortedItems(), nil
}

// Unread says the list Items gave last is what was read before, as the files
// couldn't be read then: another kakel held them too long, or another
// process had the vault file open. It is read again with the next look at
// the files that reads them.
func (v *Vault) Unread() bool {
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.unread
}

// ItemsAt are the items, as Items reads them, with the count of saves of the
// file they were read from, for PutAt and PutDetailsAt.
func (v *Vault) ItemsAt() ([]Item, uint64, error) {
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.data == nil {
		return nil, 0, ErrLocked
	}
	done, err := v.lockFiles()
	if err != nil {
		return nil, 0, err
	}
	defer done()
	v.refresh()
	return v.sortedItems(), v.saves, nil
}

// ItemsRead are the items as Items read them last, sorted as it sorts them,
// with no look at the files: it never waits for another kakel, which Items
// may, so it is what a list on the program's own goroutine shows (#557).
func (v *Vault) ItemsRead() ([]Item, error) {
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.data == nil {
		return nil, ErrLocked
	}
	return v.sortedItems(), nil
}

// sortedItems are the items held, by name and then ID. The caller holds v.mu.
func (v *Vault) sortedItems() []Item {
	out := make([]Item, 0, len(v.items)+len(v.here))
	for _, e := range v.all() {
		it := e.Item
		it.Earlier = shownEarlier(e.History)
		out = append(out, it)
	}
	slices.SortFunc(out, func(a, b Item) int {
		if n := strings.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name)); n != 0 {
			return n
		}
		return strings.Compare(a.ID, b.ID)
	})
	return out
}

// Secret is one item's value, which is the only way to reach one.
//
// Asked for by id and one at a time, so the window holds a secret only
// while it is putting it somewhere.
func (v *Vault) Secret(id string) (string, error) {
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.data != nil {
		v.touch()
	}
	return v.secret(id)
}

// SecretUnasked is Secret for what kakel does by itself: it doesn't
// count as the user using the secrets, which would put off their lock.
func (v *Vault) SecretUnasked(id string) (string, error) {
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.secret(id)
}

// Peek is the value of item id, as Secret gives it, without counting as a
// use: what kakel reads by itself, as the keys a sync of the secrets takes,
// doesn't keep them from locking when they go unused.
func (v *Vault) Peek(id string) (string, error) {
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.secret(id)
}

func (v *Vault) secret(id string) (string, error) {
	if v.data == nil {
		return "", ErrLocked
	}
	for _, e := range v.all() {
		if e.ID == id {
			return e.Value, nil
		}
	}
	return "", ErrNoSuchItem
}

// all is every item, but for the vault key: those kept on this computer
// only first, so that an ID the vault file has too is the kept one. The
// caller holds the lock.
func (v *Vault) all() []entry {
	out := v.hereItems()
	for _, e := range v.items {
		if e.Kind != VaultKey {
			out = append(out, e)
		}
	}
	return out
}

// PutVaultKey keeps value, the private half of this computer's vault key, which
// begins with "x25519:", and returns its item's ID, which nothing but
// VaultKeySecret and Remove take. The item says not which network it is for: an
// older kakel that shares this store would take it away as it leaves that.
func (v *Vault) PutVaultKey(value string) (string, error) {
	if !strings.HasPrefix(value, vaultKeyStart) {
		return "", errVaultKey
	}
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.data == nil {
		return "", ErrLocked
	}
	done, err := v.lockFiles()
	if err != nil {
		return "", err
	}
	defer done()
	v.refresh()
	id, err := newID()
	if err != nil {
		return "", err
	}
	now := v.now()
	was := slices.Clone(v.items)
	// The name is for an older kakel, which lists it.
	v.items = append(v.items, entry{Item: Item{ID: id, Name: "Network vault key (leave this here)", Kind: VaultKey,
		Made: now, Changed: now}, Value: value})
	if err := v.save(); err != nil {
		v.items = was
		return "", err
	}
	return id, nil
}

// VaultKeySecret is the vault key that PutVaultKey kept as id. Reading it
// doesn't put off the secrets' lock: kakel does it by itself.
func (v *Vault) VaultKeySecret(id string) (string, error) {
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.data == nil {
		return "", ErrLocked
	}
	done, err := v.lockFiles()
	if err != nil {
		return "", err
	}
	defer done()
	v.refresh()
	for _, e := range v.items {
		if e.ID == id && e.Kind == VaultKey {
			return e.Value, nil
		}
	}
	return "", ErrNoSuchItem
}

// PassphraseFor is the saved passphrase of a private key file.
//
// Matched on the file rather than on the item's name, so a passphrase
// the user has renamed goes on opening the key it was saved for.
// ErrNoSuchItem means the vault holds none for that file, which is the
// ordinary answer for every key the user never saved one for. It reads
// nothing of the key file: PassphraseForKey finds an SSH key by its public
// key, worked out beforehand.
func (v *Vault) PassphraseFor(keyFile string) (string, error) {
	return v.PassphraseForKey(keyFile, nil)
}

// PassphraseForKey is PassphraseFor, or where no passphrase is saved for the
// file, the passphrase of the SSH key whose public key is pub: one a passphrase
// saved for it was made by the settling, or one added, here or on the computer
// it came from. pub is the file's (KeyPublicOf), read by the caller off the
// window's goroutine: nothing here reads the file. nil looks by the file alone.
func (v *Vault) PassphraseForKey(keyFile string, pub ssh.PublicKey) (string, error) {
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.data == nil {
		return "", ErrLocked
	}
	if keyFile == "" && pub == nil {
		return "", ErrNoSuchItem
	}
	// A look at the vault file first, because the key this asks about may
	// have been made in another window a moment ago: without it that
	// window's passphrase is not here, and this one asks the user for one
	// they were never shown.
	done, err := v.lockFiles()
	if err != nil {
		return "", err
	}
	defer done()
	v.refresh()
	v.touch()
	if keyFile != "" {
		for _, e := range v.all() {
			if e.File == keyFile {
				return e.Value, nil
			}
		}
	}
	if pub != nil {
		for _, e := range v.all() {
			if e.Kind != SSHKey || e.Public == "" {
				continue
			}
			if pk, _, _, _, err := ssh.ParseAuthorizedKey([]byte(e.Public)); err == nil && bytes.Equal(pk.Marshal(), pub.Marshal()) {
				return e.Value, nil
			}
		}
	}
	return "", ErrNoSuchItem
}

// KeyPublicOf is the public key of the key file at path, for PassphraseForKey:
// read without its passphrase, both it and its .pub regular files read within
// a time limit, so never on the window's goroutine. nil where none says.
func KeyPublicOf(path string) ssh.PublicKey { return publicOfKeyFile(path) }

// PasswordFor is the secret that signs in at login, user@host, as the
// item's Logins name it. ErrNoSuchItem means none does.
func (v *Vault) PasswordFor(login string) (string, error) {
	_, value, err := v.LoginFor(login)
	return value, err
}

// LoginFor is the item that signs in at login, user@host, as its Logins
// name it, with its secret: the one PasswordFor gives. ErrNoSuchItem means
// none does.
func (v *Vault) LoginFor(login string) (Item, string, error) {
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.data == nil {
		return Item{}, "", ErrLocked
	}
	if login == "" {
		return Item{}, "", ErrNoSuchItem
	}
	// Another window may have saved it a moment ago.
	done, err := v.lockFiles()
	if err != nil {
		return Item{}, "", err
	}
	defer done()
	v.refresh()
	v.touch()
	for _, e := range v.all() {
		if slices.ContainsFunc(e.Logins, func(l string) bool { return SameLogin(l, login) }) {
			return e.Item, e.Value, nil
		}
	}
	return Item{}, "", ErrNoSuchItem
}

// SameLogin reports whether two logins, user@host or user@host:port,
// name one account: the user exactly, as accounts differing in case are
// two on most systems, and the host whatever its case.
func SameLogin(a, b string) bool {
	au, ah, aok := strings.Cut(a, "@")
	bu, bh, bok := strings.Cut(b, "@")
	if !aok || !bok {
		return a == b
	}
	return au == bu && strings.EqualFold(ah, bh)
}

// Put adds an item or replaces the one with the same id, and saves.
//
// An item with no id is new and is given one. A new one with Here set is
// kept on this computer only (here.go), or not put in at all.
func (v *Vault) Put(it Item, value string) (Item, error) { return v.put(it, value, nil) }

// PutAt is Put while the file is as it was at saves, as ItemsAt read it:
// else it fails with ErrVaultChanged, and writes nothing. What was decided
// on what was read then is decided again on what is there now.
func (v *Vault) PutAt(saves uint64, it Item, value string) (Item, error) {
	return v.put(it, value, &saves)
}

// put is Put, and PutAt where want is set.
func (v *Vault) put(it Item, value string, want *uint64) (Item, error) {
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.data == nil {
		return Item{}, ErrLocked
	}
	// On top of what is on the disk now, not over it.
	done, err := v.lockFiles()
	if err != nil {
		return Item{}, err
	}
	defer done()
	v.refresh()
	if want != nil && v.saves != *want {
		return Item{}, ErrVaultChanged
	}
	v.touch()
	if strings.TrimSpace(it.Name) == "" {
		return Item{}, errors.New("secrets: an item needs a name")
	}
	if it.Kind == "" {
		it.Kind = Password
	}
	if it.Kind == VaultKey {
		return Item{}, errVaultKey
	}
	if it.Kind == SSHKey || v.isSSHKey(it.ID) {
		return Item{}, errKeyAsValue
	}
	if err := v.onlyPassphraseFor(it); err != nil {
		return Item{}, err
	}
	now := v.now()
	it.Changed = now
	if h := v.hereAt(it.ID); it.ID != "" && h >= 0 {
		// Kept on this computer only: changed in its own file.
		was := cloneHere(v.here)
		it.Made, it.Here = v.here[h].Made, false
		next, err := v.changed(v.here[h].entry, entry{Item: it, Value: value})
		if err != nil {
			return Item{}, err
		}
		v.here[h].entry = next
		if err := v.saveHere(); err != nil {
			v.here = was
			return Item{}, err
		}
		it.Here = true
		return it, nil
	}
	if it.ID == "" && it.Here {
		return v.putHere(it, value, now)
	}
	at := -1
	if it.ID == "" {
		id, err := newID()
		if err != nil {
			return Item{}, err
		}
		it.ID, it.Made, it.Here = id, now, false
	} else {
		at = slices.IndexFunc(v.items, func(e entry) bool { return e.ID == it.ID && e.Kind != VaultKey })
		if at < 0 {
			return Item{}, ErrNoSuchItem
		}
		it.Made = v.items[at].Made
	}

	was := slices.Clone(v.items)
	if at < 0 {
		v.items = append(v.items, entry{Item: it, Value: value})
	} else {
		next, err := v.changed(v.items[at], entry{Item: it, Value: value})
		if err != nil {
			return Item{}, err
		}
		v.items[at] = next
	}
	if err := v.save(); err != nil {
		// The file is what the vault is. A change that did not reach it
		// is not a change, so it is taken back rather than left to look
		// saved until the window closes.
		v.items = was
		return Item{}, err
	}
	return it, nil
}

// putHere adds it, new, with value, to the items kept on this computer
// only: never to the vault file. Only a password or a note is kept here.
// The caller holds v.mu and the lock on the files.
func (v *Vault) putHere(it Item, value string, now time.Time) (Item, error) {
	return v.putHereEntry(entry{Item: it, Value: value}, now)
}

// isSSHKey reports whether the item id is an SSH key. The caller holds v.mu.
func (v *Vault) isSSHKey(id string) bool {
	return id != "" && slices.ContainsFunc(v.all(), func(e entry) bool { return e.ID == id && e.Kind == SSHKey })
}

// keepKey is it, changed by PutDetails, with what of an SSH key only its key
// says, as of: its kind and public key. A kind is never changed to or from an
// SSH key. The caller holds v.mu.
func keepKey(it Item, of entry) (Item, error) {
	if (it.Kind == SSHKey) != (of.Kind == SSHKey) {
		return Item{}, errKeyAsValue
	}
	if of.Kind == SSHKey {
		it.Public, it.File, it.User, it.URL, it.Logins = of.Public, "", "", "", nil
	}
	return it, nil
}

// PutDetails changes what an item is called and who it is for, and
// leaves the secret alone.
//
// The value is never read, so putting a better name on something does
// not bring it out of the vault at all.
func (v *Vault) PutDetails(it Item) (Item, error) { return v.putDetails(it, nil) }

// PutDetailsAt is PutDetails while the file is as it was at saves, as
// ItemsAt read it: else it fails with ErrVaultChanged, and writes nothing.
func (v *Vault) PutDetailsAt(saves uint64, it Item) (Item, error) { return v.putDetails(it, &saves) }

// putDetails is PutDetails, and PutDetailsAt where want is set.
func (v *Vault) putDetails(it Item, want *uint64) (Item, error) {
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.data == nil {
		return Item{}, ErrLocked
	}
	// On top of what is on the disk now, not over it.
	done, err := v.lockFiles()
	if err != nil {
		return Item{}, err
	}
	defer done()
	v.refresh()
	if want != nil && v.saves != *want {
		return Item{}, ErrVaultChanged
	}
	v.touch()
	if strings.TrimSpace(it.Name) == "" {
		return Item{}, errors.New("secrets: an item needs a name")
	}
	if h := v.hereAt(it.ID); h >= 0 {
		// Kept on this computer only: changed in its own file.
		if it.Kind == "" {
			it.Kind = v.here[h].Kind
		}
		if it.Kind == VaultKey {
			return Item{}, errVaultKey
		}
		if it, err = keepKey(it, v.here[h].entry); err != nil {
			return Item{}, err
		}
		if err := v.onlyPassphraseFor(it); err != nil {
			return Item{}, err
		}
		it.Made, it.Changed, it.Here = v.here[h].Made, v.now(), false
		was := cloneHere(v.here)
		next := v.here[h].entry
		next.Item = it
		if next, err = v.changed(v.here[h].entry, next); err != nil {
			return Item{}, err
		}
		v.here[h].entry = next
		if err := v.saveHere(); err != nil {
			v.here = was
			return Item{}, err
		}
		it.Here = true
		return it, nil
	}
	at := slices.IndexFunc(v.items, func(e entry) bool { return e.ID == it.ID && e.Kind != VaultKey })
	if at < 0 {
		return Item{}, ErrNoSuchItem
	}
	if it.Kind == "" {
		it.Kind = v.items[at].Kind
	}
	if it.Kind == VaultKey {
		return Item{}, errVaultKey
	}
	if it, err = keepKey(it, v.items[at]); err != nil {
		return Item{}, err
	}
	if err := v.onlyPassphraseFor(it); err != nil {
		return Item{}, err
	}
	it.Made = v.items[at].Made
	it.Changed = v.now()

	was := slices.Clone(v.items)
	next := v.items[at]
	next.Item = it
	if next, err = v.changed(v.items[at], next); err != nil {
		return Item{}, err
	}
	v.items[at] = next
	if err := v.save(); err != nil {
		v.items = was
		return Item{}, err
	}
	return it, nil
}

// onlyPassphraseFor refuses a second passphrase for a key file the
// vault already has one for. The caller holds the lock.
//
// PassphraseFor answers with the first it finds, so a second one would
// sit in the vault unused and the user would have no way to tell which
// of the two the key is actually locked with.
func (v *Vault) onlyPassphraseFor(it Item) error {
	if it.File == "" {
		return nil
	}
	for _, e := range v.all() {
		if e.File == it.File && e.ID != it.ID {
			return fmt.Errorf("secrets: %s is already the passphrase for %s",
				e.Name, it.File)
		}
	}
	return nil
}

// Remove takes an item out and saves.
func (v *Vault) Remove(id string) error {
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.data == nil {
		return ErrLocked
	}
	// On top of what is on the disk now, not over it.
	done, err := v.lockFiles()
	if err != nil {
		return err
	}
	defer done()
	v.refresh()
	v.touch()
	if v.hereAt(id) >= 0 {
		return v.removeHere([]string{id})
	}
	at := slices.IndexFunc(v.items, func(e entry) bool { return e.ID == id })
	if at < 0 {
		return ErrNoSuchItem
	}
	was := slices.Clone(v.items)
	v.items = slices.Delete(v.items, at, at+1)
	if err := v.save(); err != nil {
		v.items = was
		return err
	}
	return nil
}

// AddKey lets another key open the vault, for a second machine.
//
// The vault has to be open already: what is added is another wrapping
// of the data key, and the data key comes from having opened it.
func (v *Vault) AddKey(signer ssh.Signer, keyFile string) error {
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.data == nil {
		return ErrLocked
	}
	// On top of what is on the disk now, not over it.
	done, err := v.lockFiles()
	if err != nil {
		return err
	}
	defer done()
	v.refresh()
	v.touch()
	if err := usable(signer.PublicKey()); err != nil {
		return err
	}
	want := Fingerprint(signer.PublicKey())
	if slices.ContainsFunc(v.file.Slots, func(s slot) bool { return s.Fingerprint == want }) {
		return fmt.Errorf("secrets: %s already unlocks the secrets", want)
	}
	if _, ok := v.syncedKeyOf(signer.PublicKey()); ok {
		return ErrKeySynced
	}
	s, err := wrapFor(signer, v.data, keyFile)
	if err != nil {
		return err
	}
	was := slices.Clone(v.file.Slots)
	v.file.Slots = append(v.file.Slots, s)
	if err := v.save(); err != nil {
		v.file.Slots = was
		return err
	}
	return nil
}

// RemoveKey stops a key opening the vault. The last one cannot go, or
// nothing would open it again.
func (v *Vault) RemoveKey(fingerprint string) error {
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.data == nil {
		return ErrLocked
	}
	// On top of what is on the disk now, not over it.
	done, err := v.lockFiles()
	if err != nil {
		return err
	}
	defer done()
	v.refresh()
	v.touch()
	at := slices.IndexFunc(v.file.Slots, func(s slot) bool { return s.Fingerprint == fingerprint })
	if at < 0 {
		return fmt.Errorf("secrets: %s does not open the secrets", fingerprint)
	}
	if len(v.file.Slots) == 1 {
		return errors.New("secrets: that is the only key that unlocks the secrets")
	}
	was := slices.Clone(v.file.Slots)
	v.file.Slots = slices.Delete(v.file.Slots, at, at+1)
	if err := v.save(); err != nil {
		v.file.Slots = was
		return err
	}
	return nil
}

// Keys is the keys that open the vault, for a dialog that lists them.
func (v *Vault) Keys() []KeySlot {
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.file == nil {
		return nil
	}
	out := make([]KeySlot, 0, len(v.file.Slots))
	for _, s := range v.file.Slots {
		out = append(out, KeySlot{
			Kind: s.Kind, Fingerprint: s.Fingerprint, KeyFile: s.KeyFile,
		})
	}
	return out
}

// KeySlot is one way into the vault, as a dialog shows it.
type KeySlot struct {
	// Kind is what opens it: an SSH key, or a passphrase.
	Kind        string
	Fingerprint string
	KeyFile     string
}

// ByPassphrase reports whether this slot is opened by one.
func (s KeySlot) ByPassphrase() bool { return s.Kind == slotKindPassphrase }

// save seals the items and writes the file. The caller holds the lock.
func (v *Vault) save() error {
	// Up by one before it is sealed, so the file on disk always says a
	// higher number than the one it replaced: one above the highest seen,
	// so no two writes say the same.
	was := v.saves
	v.saves = max(v.saves, v.seen) + 1
	notes := v.notesNow()
	items := slices.Clone(v.items)
	for i, e := range items {
		if e.Kind == VaultKey {
			items[i].Kind = PhoneKey // isVaultKey
		}
	}
	v.joins = slices.DeleteFunc(slices.Clone(v.joins), func(j joinNote) bool { return time.Since(time.UnixMilli(j.At)) > joinsKept })
	raw, err := json.Marshal(contents{Saves: v.saves, LockAfter: int64(v.lockAfter / time.Second), Entries: items, Synced: v.synced, Here: notes, Joined: v.joins})
	if err != nil {
		v.saves = was
		return fmt.Errorf("secrets: write %s: %w", v.path, err)
	}
	nonce, box, err := seal(v.data, raw, nil)
	wipe(raw)
	if err != nil {
		v.saves = was
		return err
	}
	// Into a copy, so a write that fails leaves the vault holding the
	// file it last wrote rather than the one it tried to.
	//
	// The callers take v.items back themselves, and that was not enough:
	// what Lock and Unlock read is this sealed blob, not v.items. A
	// removal that failed at the rename left the blob without the item,
	// so the next unlock in the same window read it back missing, and
	// the save after that wrote it out that way. The user was told the
	// removal failed and lost the item anyway.
	wrote := *v.file
	wrote.Version = fileVersion
	if len(v.synced) > 0 || slices.ContainsFunc(v.items, func(e entry) bool { return e.Kind == SSHKey || len(e.History) > 0 }) {
		// An older kakel refuses it, and drops nothing: not the marks,
		// nor an SSH key's file, nor the earlier values, which it doesn't
		// know. The IDs of those forgotten alone don't count where the
		// file holds no sync: they matter only for pages a first settling
		// sent before it stopped short of writing the file.
		wrote.Version = syncedVersion
	}
	wrote.Nonce, wrote.Sealed = nonce, box
	if err := writeFile(v.path, &wrote); err != nil {
		// Nothing reached the disk, so the count this vault would write
		// next has not been spent.
		v.saves = was
		return err
	}
	*v.file = wrote
	v.seen, v.notes = v.saves, notes
	return nil
}

// newID is an item's identifier, which only has to be unlike the
// others.
func newID() (string, error) {
	b := make([]byte, 8)
	if _, err := rand.Read(b); err != nil {
		return "", fmt.Errorf("secrets: name a new item: %w", err)
	}
	return hex.EncodeToString(b), nil
}

// openWith opens the vault with data, the data key a slot gave: the file is
// read again with the lock on the two files held (lock.go), as the key may
// have taken a while, a touch of a hardware key or a passphrase, and the
// items kept on this computer only are read with it. The caller holds v.mu.
func (v *Vault) openWith(data []byte) error {
	done, err := v.lockFiles()
	if err != nil {
		wipe(data)
		return err
	}
	defer done()
	if err := v.reopen(); err != nil {
		wipe(data)
		return err
	}
	if err := v.readContents(data); err != nil {
		wipe(data)
		return err
	}
	v.data = data
	v.loadHere()
	return nil
}
