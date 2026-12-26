package app

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/marrasen/kakel/clip"
	"github.com/marrasen/kakel/conf"
	"github.com/marrasen/kakel/machines"
	"github.com/marrasen/kakel/remote"
	"github.com/marrasen/kakel/secrets"
	"github.com/marrasen/kakel/vaultkeys"
	"github.com/marrasen/kakel/words"
)

// The secrets, on the program's side: kakel's vault, in the same
// file gridterm keeps it in. The vault opens with a key the window has
// already unlocked to reach a server, or asks to unlock one, or asks
// for the vault's own passphrase when no key of its is here.
//
// The window is sent the names and details of what is in it, and a
// secret itself only when the user copies, types or shows it.

// Secrets is the vault as the window shows it.
type Secrets struct {
	// Exists is set once there is a vault, and Open while it is
	// unlocked.
	Exists, Open bool
	Items        []SecretItem
	Keys         []SecretKey
	// Passphrase says a passphrase opens the vault as well as its keys.
	Passphrase bool
	// Waiting names the terminal used last when an agent has asked for a
	// secret there, which Type answers, return and all.
	Waiting string
	// TypeInto is the terminal Type types into, the one used last, and
	// TypeIntoTitle what it is called, with the machine it is on: ""
	// for none.
	TypeInto, TypeIntoTitle string
	// Editing is a secret to change, with its value, for the window
	// that asked to show it in a form once.
	Editing []SecretEdit
	// LockAfter is how long the secrets may go unused before they lock
	// themselves, 0 for never. Known only while they are open.
	LockAfter time.Duration
	// HereTrouble says why the secrets kept on this computer only can't
	// be read, or what became of their file: "" for nothing to say.
	// HereDismiss says that the user may dismiss it
	// (DismissSecretsNotice).
	HereTrouble string
	HereDismiss bool
	// KeyTrouble says over the list what the user must do of an SSH key, as
	// one that unlocks these secrets came from another computer: a line of
	// its own, beside HereTrouble.
	KeyTrouble string
	// KeyForm answers the last SSH key form a window sent.
	KeyForm KeyForm
	// Sync is how syncing them with the other laptops and desktops stands.
	Sync SecretsSync
	// History is the History page's item and its earlier values, while it
	// is open in the window the state is for: nil for none (#517).
	// histories are every window's, by window, of which stateFor gives each
	// its own.
	History   *SecretHistory
	histories map[int]*SecretHistory
}

// SecretEdit is a secret to change, with what is saved in it, sent to
// the window that asked for it.
type SecretEdit struct {
	Seq   uint64
	Item  SecretItem
	Value string
	// Again, where it is set, says why the form is open again with what was
	// typed in it, Value, which couldn't be saved; Was is the value the form
	// first opened with, as PutSecret has it.
	Again, Was string
	win        int
}

// SecretItem is one secret, without the secret.
type SecretItem struct {
	ID, Name, User, File string
	Kind                 secrets.Kind
	// Logins are where it signs in, user@host, for a picker to put it
	// first for a pane on one of those machines.
	Logins []string
	// Here says it is kept on this computer only, out of the vault file
	// and never synced.
	Here bool
	// Synced says it syncs with the other laptops and desktops, and Stays
	// that it is of a kind that would, and stays here as it can't, as a
	// note too large.
	Synced, Stays bool
	// Fingerprint and KeyType are an SSH key's, and Sum tells its file and
	// passphrase from another pair (ChangeSSHKey.Was). Trouble says why
	// kakel doesn't sign with an SSH key, or why a passphrase of a key file
	// isn't one, "" for nothing to say.
	Fingerprint, KeyType, Sum, Trouble string
	// Earlier is how many earlier values it has, under History (#517).
	Earlier int
	// Made is when it was made, on whichever computer.
	Made time.Time
}

// SecretKey is something that opens the vault: a key, or the vault's
// passphrase.
type SecretKey struct {
	Name, Note, Fingerprint string
	Passphrase              bool
	// Removing says what is left once it goes.
	Removing string
}

// Intents for the secrets.
type (
	// ShowSecrets opens the secrets pane, unlocking the vault, or
	// offering to start one.
	ShowSecrets struct{}
	// UnlockSecrets unlocks the vault, asking whatever it takes.
	UnlockSecrets struct{}
	// LockSecrets locks the vault.
	LockSecrets struct{}
	// DismissSecretsNotice takes away the line about the secrets kept on
	// this computer only, where it may be dismissed: of those missing, it
	// is never said again.
	DismissSecretsNotice struct{}
	// PutSecret keeps a secret: a new one when ID is empty. An empty
	// Value on a change keeps the value saved.
	//
	// Value "" keeps the value as it is. Was is the value an edit's form
	// opened with: a Value equal to it is kept as it is too, and where the
	// saved value is no longer Was, as another computer changed it
	// meanwhile, the one typed is kept beside it, never over it.
	PutSecret struct {
		ID, Name, User string
		Kind           secrets.Kind
		Value, Was     string
	}
	// RemoveSecret takes a secret out of the vault, and RemoveSecrets
	// several at once.
	RemoveSecret  struct{ ID string }
	RemoveSecrets struct{ IDs []string }
	// CopySecret puts a secret on the clipboard, for half a minute.
	CopySecret struct{ ID string }
	// TypeSecret types a secret into terminal pane Into, or the
	// terminal used last when Into is "".
	TypeSecret struct{ ID, Into string }
	// EditSecret opens the form changing a secret, with its value in.
	EditSecret struct{ ID string }
	// SecretEditShown says the window has the form open, and the value
	// sent for it can go.
	SecretEditShown struct{ Seq uint64 }
	// RevealSecret shows a secret in a dialog.
	RevealSecret struct{ ID string }
	// SetSecretsLockAfter changes how long the secrets may go unused
	// before they lock themselves: 0 for never.
	SetSecretsLockAfter struct{ After time.Duration }
)

// KindSecrets is the secrets pane.
const KindSecrets = "secrets"

// ClipboardHolds is how long a copied secret stays on the clipboard.
const ClipboardHolds = 30

// vault is the vault, read off disk the first time anything asks. It
// is locked until a key that fits is offered.
func (a *app) vault() (*secrets.Vault, error) {
	if a.secrets != nil {
		return a.secrets, nil
	}
	path := a.secretsAt
	if path == "" {
		dir, err := conf.Dir()
		if err != nil {
			return nil, fmt.Errorf("find somewhere for the secrets: %w", err)
		}
		path = filepath.Join(dir, secrets.Name)
	}
	v, err := secrets.Open(path)
	if err != nil {
		return nil, err
	}
	if err := a.keepHere(v); err != nil {
		return nil, err
	}
	// The network's own keys are never SSH keys in the secrets.
	v.RefuseKeys(a.refuseKey)
	a.secrets = v
	go a.lockWhenUnused(a.ctx)
	return v, nil
}

// keepHere tells the vault v where the secrets kept on this computer only
// are: in kakel's private folder (conf.Private), the local profile and not
// the roaming one a domain account copies to other computers; beside the
// vault when a test says where the vault is.
func (a *app) keepHere(v *secrets.Vault) error {
	dir := filepath.Dir(a.secretsAt)
	if a.secretsAt == "" {
		d, err := conf.Private()
		if err != nil {
			return fmt.Errorf("find somewhere for the secrets kept on this computer only: %w", err)
		}
		dir = d
	}
	v.KeepHereAt(filepath.Join(dir, secrets.HereName))
	return nil
}

// withSecrets runs then on the open vault: at once when a key in hand
// opens it, or once the user has unlocked it. With no vault yet, it
// offers to start one. Failures are told, as then may run later.
func (a *app) withSecrets(what string, then func(*secrets.Vault) error) {
	a.withSecretsOr(what, then, nil)
}

// withSecretsOr is withSecrets, with not run on the program's goroutine
// when then won't be: the user said no to unlocking, or it failed. With
// not given, no new vault is offered: what is asked for is in the one
// there was.
func (a *app) withSecretsOr(what string, then func(*secrets.Vault) error, not func()) {
	v, err := a.vault()
	if err == nil && not != nil && !v.Exists() {
		err = errors.New("this kakel has no secrets any more, and the network's admin key was in them")
	}
	if err != nil {
		a.failed(what, err.Error())
		if not != nil {
			not()
		}
		return
	}
	run := func() {
		// Creating the secrets puts a new vault in their place, unlocked,
		// so look again rather than hand on the one asked about.
		if now, err := a.vault(); err == nil {
			v = now
		}
		// An earlier value says on which computer it was replaced: this
		// one's name in the network, where it has one (#517).
		if name := a.net.info.DeviceName; name != "" {
			v.SetComputer(name)
		}
		switch err := then(v); {
		case errors.Is(err, secrets.ErrNoSuchItem):
			a.failed(what, "That secret has been removed from somewhere else.")
		case err != nil:
			a.failed(what, secretsWhy(err))
		}
		a.showVault()
	}
	switch {
	case !v.Exists():
		go a.offerAVault(run)
	case !v.Locked() || v.Unlock(a.ring.Signers()) == nil:
		run()
	default:
		go a.unlockVault(v, what, run, not)
	}
}

// offerAVault asks whether to start the secrets, on which key when
// there are several, and starts them. It runs on a goroutine of its
// own, as asking waits.
func (a *app) offerAVault(then func()) {
	keys := a.knownKeys()
	if len(keys) == 0 {
		a.vaultOnANewKey(then)
		return
	}
	q := Ask{Title: "No secrets yet", Text: keys[0] + " will open them.", Yes: "Create"}
	if len(keys) > 1 {
		q = Ask{Title: "No secrets yet", Text: "Choose the key that unlocks them. It is the only one until you add another."}
		q.Choose = keyChoices(nil, keys)
	}
	ans, err := a.ask(a.ctx, q)
	if err != nil || !ans.Yes {
		return
	}
	keyFile := keys[0]
	if len(keys) > 1 {
		i := slices.Index(q.Choose, ans.Answers[len(ans.Answers)-1])
		// q.Choose names each key once, so the pick is the one chosen.
		if i < 0 {
			return
		}
		keyFile = keys[i]
	}
	if warn := vaultkeys.Warnings(a.ring, nil, keyFile); warn != "" {
		ans, err := a.ask(a.ctx, Ask{Title: "Create the secrets on " + keyFile + "?", Text: warn, Yes: "Create", Danger: true})
		if err != nil || !ans.Yes {
			return
		}
	}
	signer, err := a.ring.Unlock(a.ctx, keyFile, newAsker(a, ""))
	a.events <- func() {
		if err == nil {
			err = a.makeVault(signer, keyFile)
		}
		if err != nil {
			if !errors.Is(err, errDeclined) && !errors.Is(err, context.Canceled) {
				a.failed("Couldn't create the secrets", err.Error())
			}
			return
		}
		a.worked("Secrets created", keyFile+" unlocks them.", "")
		then()
	}
}

// vaultKeyName is the key file kakel makes in ~/.ssh to lock the
// secrets with, when the computer has no ed25519 key of its own.
const vaultKeyName = "id_ed25519_kakel_secrets"

// vaultKeyAt is the i-th place in dir for such a key: vaultKeyName, and then _2,
// _3 and on.
func vaultKeyAt(dir string, i int) string {
	name := vaultKeyName
	if i > 1 {
		name += "_" + strconv.Itoa(i)
	}
	return filepath.Join(dir, name)
}

// newVaultKeyPath is where a key made for the secrets goes: the first
// of vaultKeyName and vaultKeyName_2 to _9 with nothing at it, private
// half or public, so no key that is there is ever written over.
func newVaultKeyPath() (string, error) {
	mine, err := remote.DefaultKeyPath()
	if err != nil {
		return "", err
	}
	dir := filepath.Dir(mine)
	for i := 1; i <= 9; i++ {
		at := vaultKeyAt(dir, i)
		if remote.KeyPathProblem(at) == nil {
			return at, nil
		}
	}
	return "", fmt.Errorf("there are files at %s and _2 to _9 already, and none is an ed25519 key with its .pub beside it", filepath.Join(dir, vaultKeyName))
}

// vaultOnANewKey starts the secrets on a key kakel makes, for a
// computer with no ed25519 key, as a fresh one often has. Recovering a
// network there is the last way back in, and it keeps the new admin key
// in the secrets, so it must not stop for want of an SSH key.
//
// The key gets a passphrase the user chooses, as one made with New SSH
// Key… does: a key with none would leave the secrets open to anybody
// who can read the file. Where it went is said, and so logged. It runs
// on a goroutine of its own, as asking waits.
func (a *app) vaultOnANewKey(then func()) {
	at, err := newVaultKeyPath()
	if err != nil {
		a.events <- func() { a.failed("Couldn't create the secrets", err.Error()) }
		return
	}
	q := Ask{
		Title: "No secrets yet", Icon: "lock",
		Text:    "There is no SSH key here to lock them with, so kakel will make one at " + at + ". Choose its passphrase. You type it to open the secrets.",
		Prompts: []string{"Passphrase", "Passphrase again"}, Secret: []bool{true, true},
		Yes: "Create",
	}
	var pass string
	for pass == "" {
		ans, err := a.ask(a.ctx, q)
		if err != nil || !ans.Yes || len(ans.Answers) < 2 {
			return
		}
		switch {
		case ans.Answers[0] == "":
			q.Problem = "The key needs a passphrase: without one, anybody who can read the file opens the secrets."
		case ans.Answers[0] != ans.Answers[1]:
			q.Problem = "The two passphrases are not the same. Type them again."
		default:
			pass = ans.Answers[0]
		}
	}
	key, signer, err := a.vaultKey(at, pass)
	a.events <- func() {
		if err == nil {
			err = a.vaultKeyed(key, signer, false)
		}
		if err != nil {
			a.failed("Couldn't create the secrets", err.Error())
			return
		}
		then()
	}
}

// madeKey is a key for the secrets: had says that it was there already, made for
// secrets that then failed.
type madeKey struct {
	remote.NewKey
	had bool
}

// vaultKey makes the key at at for the secrets, which pass unlocks, or finds the
// one made for them before. It runs off the program's goroutine.
func (a *app) vaultKey(at, pass string) (madeKey, ssh.Signer, error) {
	key, had := vaultKeyHad(filepath.Dir(at), pass)
	if !had {
		var err error
		if key, err = remote.MakeKey(at, "kakel secrets", pass); err != nil {
			return madeKey{}, nil, err
		}
	}
	signer, err := a.ring.Unlock(a.ctx, key.Path, knownPassphrase{pass: pass})
	return madeKey{NewKey: key, had: had}, signer, err
}

// vaultKeyHad is a key kakel made in dir for the secrets before, that pass
// unlocks: the secrets then failed, and the next try takes it rather than make
// another. Its public half must be beside it, and a key with no passphrase is none.
func vaultKeyHad(dir, pass string) (remote.NewKey, bool) {
	for i := 1; i <= 9; i++ {
		at := vaultKeyAt(dir, i)
		b, err := os.ReadFile(at)
		if err != nil {
			continue
		}
		if _, err := ssh.ParsePrivateKey(b); err == nil {
			continue
		} else if _, locked := errors.AsType[*ssh.PassphraseMissingError](err); !locked {
			continue
		}
		signer, err := ssh.ParsePrivateKeyWithPassphrase(b, []byte(pass))
		if err != nil || signer.PublicKey().Type() != ssh.KeyAlgoED25519 {
			continue
		}
		line, err := os.ReadFile(at + ".pub")
		if err != nil {
			continue
		}
		if pub, _, _, _, err := ssh.ParseAuthorizedKey(line); err == nil && bytes.Equal(pub.Marshal(), signer.PublicKey().Marshal()) {
			return remote.NewKey{Path: at, Pub: at + ".pub", Line: strings.TrimSpace(string(line))}, true
		}
	}
	return remote.NewKey{}, false
}

// vaultKeyed starts the secrets on the key made for them, on the program's
// goroutine. quiet says so in the Window Log alone, as when a network is
// created or joined: there is nothing to do about the key then, and its
// path is no news to somebody who never asked for one.
func (a *app) vaultKeyed(key madeKey, signer ssh.Signer, quiet bool) error {
	if a.settings != nil {
		if err := a.settings.KeepKey(key.Path, mostKeptKeys); err != nil {
			a.failed("Key created, but not added to the list", err.Error())
		}
		a.st.KeyFiles = a.settings.Keys()
	}
	switch {
	case key.had:
		log.Printf("secrets: the key made for them before is used, %s", key.Path)
	case quiet:
		log.Printf("secrets: created the SSH key that locks them, %s, with its public half %s", key.Path, key.Pub)
	default:
		a.worked("SSH key created for your secrets", "Private key: "+key.Path+"\nPublic key: "+key.Pub, "")
	}
	if err := a.makeVault(signer, key.Path); err != nil {
		return err
	}
	if quiet {
		log.Printf("secrets: created, and %s unlocks them", key.Path)
		return nil
	}
	a.worked("Secrets created", key.Path+" unlocks them.", "")
	return nil
}

// secretsFor says what the secrets are opened for: what is the title when it
// fails, stayed what is said when they stay locked, and made runs once they are
// made here.
type secretsFor struct {
	what, stayed string
	made         func()
}

// createSecrets runs then on the open secrets, for a network about to be made or
// joined.
// Where there are none yet they are made with the passphrase pass, and nothing
// is asked; with no pass, they are offered as anywhere else. failed takes why
// then won't run.
func (a *app) createSecrets(of secretsFor, pass string, failed func(error), then func(*secrets.Vault) error) {
	v, err := a.vault()
	if err != nil {
		failed(err)
		return
	}
	if !v.Exists() && pass == "" {
		a.withSecrets(of.what, then)
		return
	}
	open := func() {
		if a.secrets.Locked() {
			a.net.busy = "Waiting for you to unlock your secrets…"
		}
		a.withSecretsOr(of.what, then, func() {
			failed(errors.New(of.stayed))
		})
	}
	if v.Exists() {
		open()
		return
	}
	a.net.busy = "Creating your secrets…"
	go func() {
		at, err := newVaultKeyPath()
		var key madeKey
		var signer ssh.Signer
		if err == nil {
			key, signer, err = a.vaultKey(at, pass)
		}
		a.toLoop(func() {
			if err == nil {
				err = a.vaultKeyed(key, signer, true)
			}
			if err != nil {
				failed(fmt.Errorf("couldn't create your secrets: %w", err))
			} else {
				of.made()
				open()
			}
			a.showNetwork()
		})
	}()
}

// knownPassphrase answers a key's passphrase with the one it was just
// made with. It is asked nothing else.
type knownPassphrase struct {
	remote.Ask
	pass string
}

// Passphrase implements [remote.Ask].
func (k knownPassphrase) Passphrase(_ context.Context, key remote.LockedKey) (string, error) {
	if key.Wrong > 0 {
		// Asked again: the key on disk is not the one just made.
		return "", fmt.Errorf("%s doesn't open with the passphrase it was made with", key.Path)
	}
	return k.pass, nil
}

// makeVault writes a new vault, opened by signer.
func (a *app) makeVault(signer ssh.Signer, keyFile string) error {
	old, err := a.vault()
	if err != nil {
		return err
	}
	v, err := secrets.Create(old.Path(), signer, keyFile)
	if err != nil {
		return err
	}
	if err := a.keepHere(v); err != nil {
		return err
	}
	a.secrets = v
	return nil
}

// unlockVault unlocks the vault with the key it remembers here, asking
// for that key's passphrase, and asks for the vault's own passphrase
// when no key of its is here or the one here is refused. It runs on a
// goroutine of its own. not, unless nil, runs in place of then when the
// vault stays locked.
func (a *app) unlockVault(v *secrets.Vault, what string, then, not func()) {
	err := a.openVault(v, nil)
	a.events <- func() {
		switch {
		case err == nil:
			then()
			return
		case errors.Is(err, errDeclined), errors.Is(err, context.Canceled):
		default:
			a.failed(what, secretsWhy(err))
		}
		if not != nil {
			not()
		}
	}
}

// SecretsBusy is what is said where another kakel holds the secrets' files
// for longer than one waits (secrets.ErrBusy): their file may be in a folder
// that other computers share too, so it names no computer.
const SecretsBusy = "Your secrets are busy in another kakel. Try again in a moment."

// secretsWhy is err as the user is told it: the secrets being busy in words,
// and else as it is.
func secretsWhy(err error) string {
	if errors.Is(err, secrets.ErrBusy) {
		return SecretsBusy
	}
	return err.Error()
}

// openVault unlocks v as unlockVault does, and says how it went. saved,
// when it is not nil, is what the secrets are opened for, which each
// question names. It asks, so it runs off the program's goroutine.
func (a *app) openVault(v *secrets.Vault, saved *AskFact) error {
	keyFile, err := vaultkeys.ToUnlock(v)
	if err == nil {
		var signer ssh.Signer
		signer, err = a.ring.Unlock(a.ctx, keyFile, newAsker(a, "").opening(saved))
		if err == nil {
			err = v.Unlock([]ssh.Signer{signer})
		}
		if err == nil || errors.Is(err, errDeclined) || !v.TakesAPassphrase() {
			return err
		}
	} else if !v.TakesAPassphrase() {
		return err
	}
	problem, typed := "", ""
	for {
		q := Ask{Title: "Unlock your secrets", Icon: "lock", Prompts: []string{"Passphrase"}, Secret: []bool{true}, Yes: "Unlock", Problem: problem}
		if saved != nil {
			q.Facts = []AskFact{*saved}
		}
		if typed != "" {
			// Kept, where it was right and the secrets were busy.
			q.Values = []string{typed}
		}
		ans, err := a.ask(a.ctx, q)
		if err != nil || !ans.Yes {
			return errDeclined
		}
		switch err := v.UnlockWith(ans.Answers[0]); {
		case errors.Is(err, secrets.ErrWrongPassphrase):
			problem, typed = "That passphrase didn't open the secrets. Try again.", ""
		case errors.Is(err, secrets.ErrBusy):
			problem, typed = SecretsBusy, ans.Answers[0]
			log.Printf("secrets: unlocking with the passphrase: %v", err)
		default:
			return err
		}
	}
}

// knownKeys are the key files a vault could be kept on, the ones this
// window made or was told of first.
func (a *app) knownKeys() []string {
	if a.settings == nil {
		return vaultkeys.Candidates(nil)
	}
	return vaultkeys.Candidates(a.settings.Keys)
}

// showVault publishes what the vault holds, the names alone. watchVault
// reads the vault again each second while the secrets pane is open: much
// of what changes it happens in another window, or another program
// altogether.
func (a *app) watchVault() {
	if a.watchingVault {
		return
	}
	a.watchingVault = true
	go func() {
		for {
			select {
			case <-a.ctx.Done():
				return
			case <-time.After(vaultSettles):
			}
			done := make(chan bool, 1)
			a.events <- func() {
				open := slices.ContainsFunc(a.st.Panes, func(p Pane) bool { return p.Kind == KindSecrets })
				if !open {
					a.watchingVault = false
					done <- true
					return
				}
				was := a.st.Secrets
				a.showVault()
				if secretsSame(was, a.st.Secrets) {
					a.quiet = true
				}
				done <- false
			}
			if <-done {
				return
			}
		}
	}()
}

// vaultSettles is how often an open secrets pane reads the vault again.
const vaultSettles = time.Second

// secretsSame reports whether two readings of the vault show the same.
func secretsSame(x, y Secrets) bool {
	return x.Exists == y.Exists && x.Open == y.Open && x.Passphrase == y.Passphrase && x.LockAfter == y.LockAfter &&
		x.HereTrouble == y.HereTrouble && x.HereDismiss == y.HereDismiss && x.KeyTrouble == y.KeyTrouble &&
		slices.EqualFunc(x.Items, y.Items, func(a, b SecretItem) bool {
			return a.ID == b.ID && a.Name == b.Name && a.User == b.User && a.File == b.File && a.Kind == b.Kind &&
				a.Here == b.Here && slices.Equal(a.Logins, b.Logins) && a.Fingerprint == b.Fingerprint && a.Sum == b.Sum &&
				a.Trouble == b.Trouble && a.Earlier == b.Earlier
		}) && slices.Equal(x.Keys, y.Keys) && sameHistories(x.histories, y.histories)
}

func (a *app) showVault() {
	a.publishVault()
	if v := a.secrets; v != nil && a.st.Secrets.Open {
		a.readVault(v)
	}
}

// publishVault publishes what the vault holds as it was read last: it never
// waits for the files, which another kakel, or a disk that hangs, may hold
// (#557). readVault reads them again.
func (a *app) publishVault() {
	v := a.secrets
	if v == nil {
		a.st.Secrets = Secrets{}
		return
	}
	s := Secrets{Exists: v.Exists(), Open: !v.Locked(), Passphrase: v.TakesAPassphrase()}
	if s.Open {
		items, _ := v.ItemsRead()
		a.noteSecretHints(items)
		sums := map[string]string{}
		if keys, err := v.SSHKeys(); err == nil {
			for _, k := range keys {
				sums[k.ID] = secrets.KeySum(k.Key, k.Pass)
			}
		}
		for _, it := range items {
			si := secretItem(it)
			si.Sum = sums[it.ID]
			si.Trouble = cmp.Or(a.heldKeys.why[it.ID], a.heldKeys.stays[it.ID])
			s.Items = append(s.Items, si)
		}
		// Logged where it is found (secrets.loadHere), and shown here.
		s.HereTrouble, s.HereDismiss = v.HereNotice()
		// A key that unlocks these secrets, come from another computer, is
		// said over the list too, until it is out of the slots (#516).
		unlocks := keyTrouble(secrets.ErrKeyUnlocksSecrets)
		if slices.ContainsFunc(s.Items, func(it SecretItem) bool { return it.Trouble == unlocks }) {
			s.KeyTrouble = unlocks
		}
		for _, k := range v.Keys() {
			key := secretKey(k)
			key.Removing = vaultkeys.RemovingCosts(v, k)
			s.Keys = append(s.Keys, key)
		}
		s.LockAfter = v.LockAfter()
	}
	opened := s.Open && !a.st.Secrets.Open
	// Whoever publishes a change reads History again: a read of the files
	// that comes back later finds the list as it was, and wouldn't.
	s.histories = a.st.Secrets.histories
	changed := !secretsSame(a.st.Secrets, s)
	a.st.Secrets = s
	if !s.Open {
		// Locked, what History showed is forgotten, with the page.
		for win := range a.history {
			a.closeHistory(win)
		}
	}
	a.publishHistory()
	if changed && s.Open {
		a.historyAgain()
	}
	a.sshKeysShown(v, s.Open)
	if s.Open && v.Unread() {
		// What was read before, as the files were busy: read again once
		// they are free, whether the pane shows or not, as sign-ins, the
		// palette and the launcher list it too.
		a.readVaultSoon(v)
	}
	a.secretsPrune(s.Items)
	a.secretsSyncShown()
	if opened {
		// What waited for the secrets to open.
		a.phoneSweep()
		a.secretsOpened()
	}
}

// vaultReading is a read of the secrets' files off the program's goroutine:
// one at a time, and again once it is done where another was asked for
// meanwhile. soon is a read asked for in a moment (readVaultSoon).
type vaultReading struct {
	running, again, soon bool
}

// vaultReadAgain is how long a list read from memory, as the files were
// busy, waits before the files are read again.
var vaultReadAgain = time.Second

// readVaultSoon reads v's files again in a moment, once: what was published
// is what was read before, as another kakel or process held them.
func (a *app) readVaultSoon(v *secrets.Vault) {
	if a.vaultRead.soon {
		return
	}
	a.vaultRead.soon = true
	time.AfterFunc(vaultReadAgain, func() {
		a.toLoop(func() {
			a.vaultRead.soon = false
			if a.secrets == v && a.st.Secrets.Open {
				a.readVault(v)
			}
		})
	})
}

// readVault reads v's files again on a goroutine of its own, and then
// publishes what they hold. While another kakel holds them the list stays as
// it was read last.
func (a *app) readVault(v *secrets.Vault) {
	if a.vaultRead.running {
		a.vaultRead.again = true
		return
	}
	a.vaultRead.running = true
	go func() {
		_, _ = v.Items()
		a.toLoop(func() {
			a.vaultRead.running = false
			if a.secrets != v {
				return
			}
			was := a.st.Secrets
			a.publishVault()
			if secretsSame(was, a.st.Secrets) {
				a.quiet = true
			}
			if a.vaultRead.again {
				a.vaultRead.again = false
				if a.st.Secrets.Open {
					a.readVault(v)
				}
			}
		})
	}()
}

// secretItem is an item as the window is sent it, without its value.
func secretItem(it secrets.Item) SecretItem {
	out := SecretItem{ID: it.ID, Name: it.Name, User: it.User, File: it.File, Kind: it.Kind, Logins: it.Logins, Here: it.Here,
		Earlier: it.Earlier, Made: it.Made}
	if it.Kind == secrets.SSHKey {
		if pk, _, _, _, err := ssh.ParseAuthorizedKey([]byte(it.Public)); err == nil {
			out.Fingerprint, out.KeyType = ssh.FingerprintSHA256(pk), keyTypeName(pk.Type())
		}
	}
	return out
}

// keyTypeName is an SSH key's type as people say it.
func keyTypeName(t string) string {
	switch {
	case t == ssh.KeyAlgoED25519:
		return "ED25519"
	case t == ssh.KeyAlgoRSA:
		return "RSA"
	case strings.HasPrefix(t, "ecdsa-"):
		return "ECDSA"
	case t == "ssh-dss":
		return "DSA"
	}
	return t
}

// secretKey is a slot as the pane lists it.
func secretKey(k secrets.KeySlot) SecretKey {
	if k.ByPassphrase() {
		return SecretKey{Name: "Passphrase", Note: "a way in without a key", Fingerprint: k.Fingerprint, Passphrase: true}
	}
	name, note := k.KeyFile, ""
	if name == "" {
		// Named by nothing but its fingerprint, which has a column of
		// its own, wide enough for all of it.
		name = "A key with no file named"
	}
	if vaultkeys.Here(k) {
		note = "on this computer"
	}
	return SecretKey{Name: name, Note: note, Fingerprint: k.Fingerprint}
}

// showSecretsPane opens the secrets pane, or goes to it, once the
// vault is open.
func (a *app) showSecretsPane(then func(id string)) {
	a.withSecrets("Couldn't open the secrets", func(*secrets.Vault) error {
		// A tool pane, shown where it is: in a window of its own, that
		// window comes to the front.
		for _, p := range a.st.Panes {
			if p.Kind == KindSecrets {
				a.focusRaised(p.ID)
				then(p.ID)
				return nil
			}
		}
		a.next++
		id := "p" + itoa(a.next)
		a.addPane(Pane{ID: id, Title: "Secrets", Kind: KindSecrets}, nil, Placement{})
		a.watchVault()
		then(id)
		return nil
	})
}

// putSecret keeps a new secret, or changes one. Nothing typed is lost: a
// change to one removed somewhere else meanwhile is saved as a new one, and
// a value changed somewhere else since the form opened is kept beside what
// was typed. The vault is written off the program's goroutine, which never
// waits for its files.
func (a *app) putSecret(in PutSecret) {
	here := cmp.Or(a.net.info.DeviceName, "this computer")
	a.withSecrets("Couldn't save the secret", func(v *secrets.Vault) error {
		a.sync.putting++
		go func() {
			then, err := putSecretOff(v, in, here, a.usedHere)
			a.toLoop(func() {
				a.sync.putting--
				switch {
				case errors.Is(err, secrets.ErrNoSuchItem):
					a.failed("Couldn't save the secret", "That secret has been removed from somewhere else.")
				case errors.Is(err, secrets.ErrVaultChanged):
					// Changed under every try: what was typed comes back in
					// the form, not lost.
					log.Printf("secrets: couldn't save a secret: the secrets changed under every try; the form is open again with what was typed")
					a.secretEdits++
					a.secretEditing = []SecretEdit{{Seq: a.secretEdits, win: a.frontID(), Value: in.Value, Was: in.Was,
						Again: "Not saved yet: your secrets were changed somewhere else each time this was saved. What you typed is still here: save again.",
						Item:  SecretItem{ID: in.ID, Name: in.Name, User: in.User, Kind: in.Kind, Logins: a.secretLogins(in.ID)}}}
				case err != nil:
					a.failed("Couldn't save the secret", secretsWhy(err))
				case then != nil:
					then(a)
				}
				a.showVault()
			})
		}()
		return nil
	})
}

// putSecretOff is putSecret's work on the vault v, off the program's
// goroutine, with what is then said and done there; here is this computer's
// name, after which a value typed beside another is named.
func putSecretOff(v *secrets.Vault, in PutSecret, here string, used func(...secrets.Item)) (func(a *app), error) {
	for try := 0; ; try++ {
		then, err := putSecretTry(v, in, here, used)
		if try < 4 && errors.Is(err, secrets.ErrVaultChanged) {
			// A settling, or another window, wrote between the read and
			// the write: decided again on what is there now.
			continue
		}
		return then, err
	}
}

// putSecretTry is one try of putSecretOff, putSecretAt but where a test puts
// its own.
var putSecretTry func(v *secrets.Vault, in PutSecret, here string, used func(...secrets.Item)) (func(a *app), error)

func init() { putSecretTry = putSecretAt }

// secretLogins are the logins of the item id, as listed.
func (a *app) secretLogins(id string) []string {
	if i := slices.IndexFunc(a.st.Secrets.Items, func(it SecretItem) bool { return it.ID == id }); i >= 0 {
		return a.st.Secrets.Items[i].Logins
	}
	return nil
}

// putSecretAt is one try of putSecretOff: what it reads and what it writes
// are of one version of the file, or it fails with secrets.ErrVaultChanged
// and writes nothing.
func putSecretAt(v *secrets.Vault, in PutSecret, here string, used func(...secrets.Item)) (func(a *app), error) {
	it := secrets.Item{Name: in.Name, User: in.User, Kind: in.Kind}
	value := in.Value
	items, saves, err := v.ItemsAt()
	if err != nil {
		return nil, err
	}
	if in.ID != "" {
		i := slices.IndexFunc(items, func(it secrets.Item) bool { return it.ID == in.ID })
		if i < 0 {
			if value == "" {
				return nil, secrets.ErrNoSuchItem
			}
			put, err := v.PutAt(saves, it, value)
			if err != nil {
				return nil, err
			}
			used(put)
			return func(a *app) {
				if _, ok := a.syncing(); ok {
					a.secretNotice(NoticePlain, in.Name+" was removed on another computer", "What you typed is saved as a new "+in.Name+". The one removed is under Recently deleted for 30 days.",
						"secrets: a secret edited here was removed on another computer: what was typed is saved as a new one")
				} else {
					// Nothing syncs, and nothing is kept under Recently
					// deleted: another kakel on the same secrets removed it.
					a.secretNotice(NoticePlain, in.Name+" was removed somewhere else", "What you typed is saved as a new "+in.Name+".",
						"secrets: a secret edited here was removed somewhere else: what was typed is saved as a new one")
				}
				a.secretUsedHere(put.ID)
				a.secretsEdited()
			}, nil
		}
		it = items[i]
		now, err := v.Peek(it.ID)
		if err != nil {
			return nil, err
		}
		if value == in.Was || value == now {
			value = ""
		}
		if value != "" && in.Was != "" && now != in.Was {
			// Changed on another computer since the form opened: what was
			// typed is kept beside it, named after this computer, as two
			// changes made apart are kept (row 6 of
			// review/secrets-versions.md).
			beside := secrets.Item{Name: in.Name + " (" + here + ")", User: in.User, Kind: in.Kind}
			put, err := v.PutAt(saves, beside, in.Value)
			if err != nil {
				return nil, err
			}
			used(put)
			return func(a *app) {
				a.secretNotice(NoticePlain, it.Name+" was changed on another computer", "Both are kept. What you typed is "+beside.Name+".",
					"secrets: a secret edited here was changed on another computer meanwhile: both are kept")
				a.secretUsedHere(put.ID)
				a.secretsEdited()
			}, nil
		}
		if value == "" && it.Name == in.Name && it.User == in.User {
			// Nothing changed, and nothing is said.
			return nil, nil
		}
		it.Name, it.User = in.Name, in.User
		if value == "" {
			if _, err := v.PutDetailsAt(saves, it); err != nil {
				return nil, err
			}
			used(it)
			return func(a *app) {
				a.secretNotice(NoticeWorked, it.Name+" changed", "", "secrets: a secret changed")
				a.secretUsedHere(it.ID)
				a.secretsEdited()
			}, nil
		}
	}
	put, err := v.PutAt(saves, it, value)
	if err != nil {
		return nil, err
	}
	used(put)
	return func(a *app) {
		if in.ID != "" {
			a.secretNotice(NoticeWorked, it.Name+" changed", "", "secrets: a secret changed")
			// Changed here, as the list after a removal asks.
			a.secretsChanged(in.ID)
		} else {
			a.secretNotice(NoticeWorked, it.Name+" saved", "", "secrets: a secret saved")
		}
		a.secretUsedHere(put.ID, in.ID)
		a.secretsEdited()
	}, nil
}

// removeSecrets takes secrets out of the vault, and says what went. One
// already gone, removed from somewhere else, is as good as removed: the
// rest go all the same.
func (a *app) removeSecrets(what string, ids []string) {
	a.withSecrets(what, func(v *secrets.Vault) error {
		if a.removeSynced(v, ids, func(gone []string, err error) {
			if err != nil {
				a.failed(what, secretsWhy(err))
			}
			a.saidRemoved(gone)
		}) {
			return nil
		}
		items, err := v.Items()
		if err != nil {
			return err
		}
		var gone []string
		for _, id := range ids {
			name := ""
			if i := slices.IndexFunc(items, func(it secrets.Item) bool { return it.ID == id }); i >= 0 {
				name = items[i].Name
			}
			if err := v.Remove(id); err != nil && !errors.Is(err, secrets.ErrNoSuchItem) {
				return err
			}
			gone = append(gone, name)
		}
		a.saidRemoved(gone)
		return nil
	})
}

// saidRemoved says that the secrets gone were removed, by name: "" for one
// that was removed from somewhere else already.
func (a *app) saidRemoved(gone []string) {
	switch {
	case len(gone) == 1 && gone[0] == "":
		a.notify("That secret was removed from somewhere else already", "", "")
	case len(gone) == 1:
		a.secretNotice(NoticeWorked, gone[0]+" removed", "", "secrets: a secret removed")
	case len(gone) > 1:
		a.worked(strconv.Itoa(len(gone))+" secrets removed", "", "")
	}
}

// onSecret runs do on a secret's item and value, in an open vault.
func (a *app) onSecret(id, what string, do func(it secrets.Item, value string)) {
	a.withSecrets(what, func(v *secrets.Vault) error {
		items, err := v.Items()
		if err != nil {
			return err
		}
		i := slices.IndexFunc(items, func(it secrets.Item) bool { return it.ID == id })
		if i < 0 {
			return secrets.ErrNoSuchItem
		}
		value, err := v.Secret(id)
		if err != nil {
			return err
		}
		do(items[i], value)
		return nil
	})
}

// copySecret puts a secret on the clipboard, which the window clears
// in half a minute unless something else has been copied since.
func (a *app) copySecret(id string) {
	a.onSecret(id, "Couldn't copy the secret", func(it secrets.Item, value string) {
		if it.Kind == secrets.PhoneKey {
			a.notify("A phone's key isn't copied", phoneKeyKept, "")
			return
		}
		title := it.Name + " copied"
		if it.Kind == secrets.SSHKey {
			// An SSH key's passphrase is what is copied: said so, and where
			// it has none, nothing is.
			if value == "" {
				a.secretNotice(NoticePlain, it.Name+" has no passphrase", sshKeyNoPassphrase+" There is nothing to copy.",
					"secrets: an SSH key with no passphrase: nothing to copy")
				return
			}
			title = "Passphrase of " + it.Name + " copied"
		}
		a.post(Notice{Title: title,
			Body: fmt.Sprintf("The clipboard clears in %d seconds.", ClipboardHolds), Clipboard: value, Forget: true,
			logged: "secrets: a secret copied"})
		a.copied, a.copiedAt = value, time.Now()
	})
}

// takeSecretBack clears the clipboard as the window closes, when it
// still holds a secret copied less than clipboardHolds ago: the
// window's own clearing would never come.
func (a *app) takeSecretBack() {
	if a.copied == "" || time.Since(a.copiedAt) > ClipboardHolds*time.Second {
		return
	}
	if now, err := readClipboard(); err == nil && now == a.copied {
		if err := writeClipboard(""); err != nil {
			log.Printf("taking the secret off the clipboard: %v", err)
		}
	}
	a.copied = ""
}

// readClipboard and writeClipboard reach the system's clipboard from
// the program's side. A test puts its own in their place.
var (
	readClipboard  = clip.Text
	writeClipboard = clip.SetText
)

// typeSecret types a secret into the terminal used last, as if pasted.
func (a *app) typeSecret(id, into string) {
	if into == "" {
		into = a.lastTerminal
	}
	if name, from, asks := a.firstUse(id, ""); asks {
		// Typed into a terminal, it goes to where that terminal is: asked
		// first, as any first use of a synced password here.
		where := a.titleOf(into)
		if _, title := a.typeTarget(); title != "" && into == a.lastTerminal {
			where = title
		}
		go func() {
			ans, err := a.ask(a.ctx, firstUseAsk(name, where, from))
			if err != nil || !ans.Yes {
				return
			}
			a.usedAt(id)
			a.toLoop(func() {
				a.secretUsedAt(id, "", false)
				a.typeSecret(id, into)
			})
		}()
		return
	}
	a.onSecret(id, "Couldn't type the secret", func(it secrets.Item, value string) {
		if it.Kind == secrets.NetworkAdminKey {
			a.notify("The network admin key isn't typed", adminKeyKept, "")
			return
		}
		if it.Kind == secrets.PhoneKey {
			a.notify("A phone's key isn't typed", phoneKeyKept, "")
			return
		}
		if it.Kind == secrets.SSHKey && value == "" {
			a.secretNotice(NoticePlain, it.Name+" has no passphrase", sshKeyNoPassphrase+" There is nothing to type.",
				"secrets: an SSH key with no passphrase: nothing to type")
			return
		}
		sh := a.shells.Get(into)
		if sh == nil || a.kindOfPane(into) != KindTerminal {
			a.notify("No terminal to type into", "Click into a terminal first, then type the secret from here.", "")
			return
		}
		// A pane an agent asked for a secret on is waiting for the
		// whole answer, return and all.
		if sh.T.AskedForASecret() {
			value += "\r"
		}
		sh.T.Paste(value)
		a.focusRaised(into)
	})
}

// sshKeyNoPassphrase says of an SSH key with no passphrase what that means.
const sshKeyNoPassphrase = "This key has no passphrase: anybody who has its file can use it."

// adminKeyKept says why a network admin key is neither typed nor
// edited: kakel made it, and the roster names it.
const adminKeyKept = "kakel made it, and uses it to add kakels to your network. Changed, it would no longer match the key your computers know."

// phoneKeyKept says why a phone's key is neither shown, copied,
// typed nor edited.
const phoneKeyKept = "kakel made it for a phone on your network, and it goes only to that phone, in its codes."

// editSecret sends the window asking a secret's value, for the form
// changing it to show what is saved rather than nothing.
func (a *app) editSecret(id string) {
	win := a.frontID()
	a.onSecret(id, "Couldn't open the secret", func(it secrets.Item, value string) {
		if it.Kind == secrets.NetworkAdminKey {
			a.notify("The network admin key can't be edited", adminKeyKept, "")
			return
		}
		if it.Kind == secrets.PhoneKey {
			a.notify("A phone's key can't be edited", phoneKeyKept, "")
			return
		}
		a.secretEdits++
		si := secretItem(it)
		if it.Kind == secrets.SSHKey {
			// The form changes the key and passphrase it saw, by their sum,
			// and never shows the passphrase: it isn't sent.
			value = ""
			if at := slices.IndexFunc(a.st.Secrets.Items, func(x SecretItem) bool { return x.ID == it.ID }); at >= 0 {
				si.Sum, si.Trouble = a.st.Secrets.Items[at].Sum, a.st.Secrets.Items[at].Trouble
			}
		}
		// One at a time: an older one not shown yet is not wanted.
		a.secretEditing = []SecretEdit{{Seq: a.secretEdits, Value: value, win: win,
			Item: si}}
	})
}

// secretEditShown lets go of the value sent for a form, once it is open.
func (a *app) secretEditShown(seq uint64) {
	a.secretEditing = slices.DeleteFunc(a.secretEditing, func(e SecretEdit) bool { return e.Seq == seq })
}

// typeTarget is the terminal Type types into, and what it is called,
// with the machine it is on when that is not this computer.
func (a *app) typeTarget() (id, title string) {
	if a.shells.Get(a.lastTerminal) == nil || a.kindOfPane(a.lastTerminal) != KindTerminal {
		return "", ""
	}
	if _, gone := a.removedFrom[a.lastTerminal]; gone {
		// On a kakel removed from the network: nothing gets there (#475).
		return "", ""
	}
	for _, p := range a.st.Panes {
		if p.ID != a.lastTerminal {
			continue
		}
		title = p.Title
		on := p.Machine
		if p.On != "" {
			on = machines.FarID(p.Machine, p.On)
		}
		if on != machines.Local {
			if name := a.machines.Name(on); !strings.Contains(title, name) {
				title += " on " + name
			}
		}
	}
	return a.lastTerminal, title
}

// revealSecret shows a secret in a dialog, for reading off.
func (a *app) revealSecret(id string) {
	a.onSecret(id, "Couldn't show the secret", func(it secrets.Item, value string) {
		if it.Kind == secrets.PhoneKey {
			a.notify("A phone's key isn't shown", phoneKeyKept, "")
			return
		}
		title := it.Name
		switch {
		case it.Kind == secrets.SSHKey && value == "":
			value = sshKeyNoPassphrase
		case it.Kind == secrets.SSHKey:
			title = "Passphrase of " + it.Name
		case value == "":
			value = "Nothing is saved under this name."
		}
		// As it was written: a recovery code in columns is read wrong
		// when rewrapped to fit.
		go func() {
			_, _ = a.ask(a.ctx, Ask{Title: title, Text: value, Yes: "Done", Plain: true, Preformatted: true})
		}()
	})
}

// kindOfPane returns the kind of pane id.
func (a *app) kindOfPane(id string) string {
	for _, p := range a.st.Panes {
		if p.ID == id {
			return p.Kind
		}
	}
	return ""
}

// lockWhenUnused locks the secrets once they have gone unused for as
// long as they say they may. It runs for as long as the program does,
// and looks every few seconds: the vault does the counting.
//
// The look is made on the program's own goroutine, as a.secrets is
// replaced when a vault is created.
func (a *app) lockWhenUnused(ctx context.Context) {
	tick := time.NewTicker(lockLooks)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
		select {
		case <-ctx.Done():
			return
		case a.events <- a.lockIfUnused:
		}
	}
}

// lockIfUnused locks the secrets when they have gone unused too long.
func (a *app) lockIfUnused() {
	v := a.secrets
	after := v.LockAfter()
	if after == 0 || v.Unused() < after {
		// Nothing has changed, so there is nothing to show.
		a.quiet = true
		return
	}
	if a.lockSecretsQuietly() {
		log.Printf("Secrets locked: unused for %s. A key the SSH agent holds opens them again without a passphrase.", words.Duration(after))
	} else {
		log.Printf("Secrets locked: unused for %s", words.Duration(after))
	}
}

// lockLooks is how often lockWhenUnused looks, and so how late it may
// lock.
var lockLooks = 5 * time.Second

// setSecretsLockAfter changes how long the secrets may go unused.
func (a *app) setSecretsLockAfter(after time.Duration) {
	a.withSecrets("Couldn't change when the secrets lock", func(v *secrets.Vault) error {
		return v.SetLockAfter(after)
	})
}

// dismissSecretsNotice takes away the line about the secrets kept on this
// computer only.
func (a *app) dismissSecretsNotice() {
	a.withSecrets("Couldn't dismiss the notice", func(v *secrets.Vault) error {
		defer a.showVault()
		return v.DismissHereNotice()
	})
}

// lockSecrets locks the vault. What is on disk stays.
func (a *app) lockSecrets() {
	if a.lockSecretsQuietly() {
		a.notice(NoticePlain, "Secrets locked", "The SSH agent holds a key that opens them, so they open again without a passphrase while it does.", "")
	}
}

// lockSecretsQuietly locks the vault as lockSecrets does, and says
// whether a key the SSH agent holds still opens it, for the caller to
// tell or not.
func (a *app) lockSecretsQuietly() (agentOpens bool) {
	v := a.secrets
	if v == nil {
		a.showVault()
		return false
	}
	v.Lock()
	// The SSH keys of the secrets go with them, at once: unlocked in
	// memory only while the secrets are open.
	a.ring.ForgetHeld()
	// The keys that open them go too, unlocked as they are: kept, they
	// would open the secrets again at the next look, with no question.
	for _, k := range v.Keys() {
		if k.KeyFile != "" {
			a.ring.Forget(k.KeyFile)
		}
	}
	if v.Unlock(a.ring.Signers()) == nil {
		// Still opened by a key the SSH agent holds, which kakel cannot
		// make ask again: said, and locked all the same.
		v.Lock()
		agentOpens = true
	}
	a.showVault()
	return agentOpens
}

// Intents for what opens the secrets.
type (
	// AddSecretsKey lets another key open the secrets, asking which.
	AddSecretsKey struct{}
	// RemoveSecretsKey stops a key, or the passphrase, opening the
	// secrets.
	RemoveSecretsKey struct{ Fingerprint string }
	// AddSecretsPassphrase lets a passphrase open the secrets too.
	AddSecretsPassphrase struct{ Passphrase string }
)

// addSecretsKey asks which key to add, of those in ~/.ssh that do not
// open the secrets yet, and adds it once unlocked.
func (a *app) addSecretsKey() {
	a.withSecrets("Couldn't add the key", func(v *secrets.Vault) error {
		have := map[string]bool{}
		for _, s := range v.Keys() {
			have[s.KeyFile] = true
		}
		var spare []string
		opening := 0
		for _, k := range a.knownKeys() {
			if !have[k] {
				spare = append(spare, k)
			} else {
				opening++
			}
		}
		if len(spare) == 0 {
			if opening == 0 {
				a.notify("No key to add", "There is no other ed25519 key on this computer. Create one with New SSH Key….", "")
			} else {
				a.notify("No key to add", "Every ed25519 key on this computer already unlocks the secrets. Copy a key from another computer here first.", "")
			}
			return nil
		}
		go a.chooseKeyToAdd(v, spare)
		return nil
	})
}

// chooseKeyToAdd asks which of spare to add, warns about it when
// there is reason to, and adds it. It runs on a goroutine of its own.
func (a *app) chooseKeyToAdd(v *secrets.Vault, spare []string) {
	// A key that is an SSH key of the secrets that syncs is on the other
	// computers: it isn't offered, and the question says so (#516).
	text := "Choose the key that opens the secrets too, such as another machine's."
	var synced []string
	spare = slices.DeleteFunc(slices.Clone(spare), func(k string) bool {
		pk := remote.PublicOfKeyFile(k)
		if pk == nil {
			return false
		}
		name, ok := v.SyncedKeyOf(pk)
		if ok {
			synced = append(synced, name)
		}
		return ok
	})
	if len(synced) > 0 {
		text += " Not offered: " + wordsAnd(synced) + ", an SSH key in your secrets that goes to your other computers. It would let each of them open these secrets."
		if len(synced) > 1 {
			text = "Choose the key that opens the secrets too, such as another machine's. Not offered: " + wordsAnd(synced) +
				", SSH keys in your secrets that go to your other computers. They would let each of them open these secrets."
		}
	}
	if len(spare) == 0 {
		a.notify("No key to add", text, "")
		return
	}
	q := Ask{Title: "Add Secrets Key", Text: text, Choose: keyChoices(v, spare)}
	ans, err := a.ask(a.ctx, q)
	if err != nil || !ans.Yes {
		return
	}
	i := slices.Index(q.Choose, ans.Answers[len(ans.Answers)-1])
	if i < 0 {
		return
	}
	keyFile := spare[i]
	if warn := vaultkeys.Warnings(a.ring, v, keyFile); warn != "" {
		ans, err := a.ask(a.ctx, Ask{Title: "Add " + keyFile + "?", Text: warn, Yes: "Add", Danger: true})
		if err != nil || !ans.Yes {
			return
		}
	}
	signer, err := a.ring.Unlock(a.ctx, keyFile, newAsker(a, ""))
	a.events <- func() {
		if err == nil {
			err = v.AddKey(signer, keyFile)
		}
		switch {
		case errors.Is(err, errDeclined), errors.Is(err, context.Canceled):
		case err != nil:
			a.failed("Couldn't add the key", err.Error())
		default:
			a.worked("Key added", fmt.Sprintf("%s unlocks the secrets. %s unlock them now.", keyFile, words.Count(len(v.Keys()), "key")), "")
		}
		a.showVault()
	}
}

// keyChoices names key files to choose between, each once: by its file's
// name, or its whole path where two share a name, and noting a key
// whose passphrase the secrets keep, when v says so.
func keyChoices(v *secrets.Vault, keys []string) []string {
	names := map[string]int{}
	for _, k := range keys {
		names[filepath.Base(k)]++
	}
	var out []string
	for _, k := range keys {
		label := filepath.Base(k)
		if names[label] > 1 {
			label = k
		}
		if v != nil {
			// Off the window's goroutine, as keyChoices always is.
			if _, err := v.PassphraseForKey(k, remote.PublicOfKeyFile(k)); err == nil {
				label += " (its passphrase is in the secrets)"
			}
		}
		out = append(out, label)
	}
	return out
}

// removeSecretsKey stops a key opening the secrets. The last way in
// stays: without it, nothing would open them.
func (a *app) removeSecretsKey(fingerprint string) {
	a.withSecrets("Couldn't remove the key", func(v *secrets.Vault) error {
		if len(v.Keys()) < 2 {
			a.notify(OnlyOneKey[0], OnlyOneKey[1], "")
			return nil
		}
		return v.RemoveKey(fingerprint)
	})
}

// addSecretsPassphrase lets a passphrase open the secrets. Working the
// passphrase into a key takes a moment on purpose, so it runs on a
// goroutine of its own.
func (a *app) addSecretsPassphrase(pass string) {
	a.withSecrets("Couldn't add the passphrase", func(v *secrets.Vault) error {
		if v.TakesAPassphrase() {
			a.notify(HasPassphrase[0], HasPassphrase[1], "")
			return nil
		}
		go func() {
			err := v.AddPassphrase(pass)
			a.events <- func() {
				if err != nil {
					a.failed("Couldn't add the passphrase", err.Error())
				} else {
					a.worked("Passphrase added", "It unlocks your secrets on a computer without your SSH keys.", "")
				}
				a.showVault()
			}
		}()
		return nil
	})
}

// passphraseInHand is the passphrase the secrets keep for a key file,
// when a key already unlocked opens them, or "". It never asks: the
// key being unlocked may be the one the secrets need. pub is the file's public
// key, read off this goroutine by the caller (remote.PublicOfKeyFile), or nil:
// nothing here reads the key file, which may be on a disk that hangs.
func (a *app) passphraseInHand(keyFile string, pub ssh.PublicKey) string {
	v, err := a.vault()
	if err != nil || !v.Exists() {
		return ""
	}
	if v.Locked() && v.Unlock(a.ring.Signers()) != nil {
		return ""
	}
	pass, err := v.PassphraseForKey(keyFile, pub)
	if err != nil {
		return ""
	}
	return pass
}

// waitingForSecret names the terminal used last when an agent has
// asked for a secret there, or is "".
func (a *app) waitingForSecret() string {
	if t := a.terminal(a.lastTerminal); t != nil && t.AskedForASecret() {
		return a.titleOf(a.lastTerminal)
	}
	return ""
}

// What is said when a key or a passphrase can't be removed or added,
// as a title and a body: here, and in the window, which says it before
// opening a dialog that could only fail.
var (
	OnlyOneKey    = [2]string{"Only one key unlocks the secrets", "Add another key before removing this one."}
	HasPassphrase = [2]string{"The secrets already have a passphrase", "Remove it to add another."}
)
