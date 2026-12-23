package app

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"log"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"golang.org/x/crypto/ssh"

	"github.com/marrasen/kakel/remote"
	"github.com/marrasen/kakel/secrets"
)

// Signing in with the secrets: a password or a key's passphrase the
// secrets keep for it is used without asking, and the question that
// asks offers the saved secrets to answer with, and to keep what is
// typed. What was typed or picked is kept once the connection has
// gone through, so a password the server refused is never saved.

// signIn is one answer to keep: a password for login, user@host, or a
// key file's passphrase. value is what was typed, or picked the ID of
// the saved secret chosen instead.
type signIn struct {
	login, user, file string
	value, picked     string
}

// signIns are a connection's answers to keep, the last for each login
// or key file: one asked again was refused, and is dropped.
type signIns struct{ list []signIn }

// put keeps in, in place of an earlier answer for the same login or
// key file.
func (k *signIns) put(in signIn) {
	k.list = slices.DeleteFunc(k.list, func(o signIn) bool {
		return o.login != "" && o.login == in.login || o.file != "" && o.file == in.file
	})
	k.list = append(k.list, in)
}

// inHand runs f on the program's goroutine and returns what it gives,
// or "" when ctx ends first.
func (q asker) inHand(ctx context.Context, f func() string) string {
	got := make(chan string, 1)
	select {
	case q.a.events <- func() { got <- f() }:
	case <-ctx.Done():
		return ""
	}
	select {
	case s := <-got:
		return s
	case <-ctx.Done():
		return ""
	}
}

// vaultInHand is the secrets when they open without asking: open
// already, or opened by a key already unlocked. Nil otherwise. It never
// asks, as the key being unlocked may be the one the secrets need.
func (a *app) vaultInHand() *secrets.Vault {
	v, err := a.vault()
	if err != nil || !v.Exists() {
		return nil
	}
	if v.Locked() && v.Unlock(a.ring.Signers()) != nil {
		return nil
	}
	return v
}

// offered are the saved secrets a question offers, passwords and
// passphrases, by name.
func (a *app) offered() []secrets.Item {
	v := a.vaultInHand()
	if v == nil {
		return nil
	}
	items, err := v.Items()
	if err != nil {
		return nil
	}
	return slices.DeleteFunc(items, func(it secrets.Item) bool {
		return it.Kind == secrets.Note || it.Kind == secrets.NetworkAdminKey || it.Kind == secrets.PhoneKey
	})
}

// askSecret asks q, a question with one secret field, offering the
// saved secrets to answer with and a box, keep, to keep what is typed.
// The answer is kept as about, once the connection goes through.
func (q asker) askSecret(ctx context.Context, ask Ask, keep string, about signIn) (string, error) {
	var items []secrets.Item
	if q.kept != nil {
		got := make(chan []secrets.Item, 1)
		select {
		case q.a.events <- func() { got <- q.a.offered() }:
		case <-ctx.Done():
			return "", ctx.Err()
		}
		select {
		case items = <-got:
		case <-ctx.Done():
			return "", ctx.Err()
		}
		ask.Also = keep
		for _, it := range items {
			ask.Saved = append(ask.Saved, it.Name)
		}
	}
	for {
		ans, err := q.a.ask(ctx, ask)
		if err != nil {
			return "", err
		}
		typed := ans.Answers[0]
		if q.kept == nil {
			return typed, nil
		}
		rest := ans.Answers[1:]
		ticked := len(rest) > 0 && rest[0] == "yes"
		if len(items) > 0 && len(rest) > 1 {
			if i, err := strconv.Atoi(rest[len(rest)-1]); err == nil && i >= 0 && i < len(items) {
				id := items[i].ID
				var name, from string
				var asks bool
				q.inHand(ctx, func() string { name, from, asks = q.a.firstUseOf(items[i], about.login); return "" })
				if asks && !q.firstUseYes(ctx, id, name, cmp.Or(about.login, about.file), about.login, from) {
					ask.Text = "That saved password wasn't used. Type it, or pick another."
					continue
				}
				value := q.inHand(ctx, func() string { return q.a.secretValue(id) })
				if value == "" {
					// Locked since, or gone: asked again, not answered
					// with what was typed before the pick.
					ask.Text = "That saved secret couldn't be read. Type it, or pick another."
					continue
				}
				about.picked = id
				q.kept.put(about)
				return value, nil
			}
		}
		if ticked && typed != "" {
			about.value = typed
			q.kept.put(about)
		}
		return typed, nil
	}
}

// secretValue is the value of the saved secret id, or "".
func (a *app) secretValue(id string) string {
	v := a.vaultInHand()
	if v == nil {
		return ""
	}
	s, err := v.Secret(id)
	if err != nil {
		return ""
	}
	return s
}

// keepSignIns keeps a connection's answers in the secrets, now that it
// has gone through: a secret picked is linked to the login or key it
// answered, and one typed with its box ticked is saved, in place of the
// one the secrets kept for it before. Secrets that need their own
// passphrase ask for it.
func (a *app) keepSignIns(k *signIns) {
	if k == nil || len(k.list) == 0 {
		return
	}
	list := k.list
	v, err := a.vault()
	if err != nil {
		a.failed("Couldn't keep the sign-in in the secrets", err.Error())
		return
	}
	keep := func() {
		// What the secrets hold now, for the next connection to know.
		defer a.showVault()
		for _, in := range list {
			said, id, typed, err := keepSignIn(v, in)
			if err != nil {
				a.failed("Couldn't keep the sign-in for "+in.what()+" in the secrets", err.Error())
				continue
			}
			if typed {
				// Typed here: this computer's own, wherever it goes.
				a.usedHere(secrets.Item{ID: id})
			}
			if in.login != "" {
				// Typed or picked for this login here: it asks nothing here.
				a.usedAt(id, in.login)
			}
			if said != "" {
				a.worked(said, "Used from now on for "+in.what()+".", "")
			}
		}
	}
	if v.Exists() && !v.Locked() {
		keep()
		return
	}
	if v.Exists() && v.Unlock(a.ring.Signers()) == nil {
		keep()
		return
	}
	if !v.Exists() {
		a.failed("Couldn't keep the sign-in in the secrets", "There are no secrets yet. Open Secrets to start them.")
		return
	}
	go a.unlockVault(v, "Couldn't keep the sign-in in the secrets", keep, nil)
}

// what names what in signs in to, for a notice.
func (in signIn) what() string {
	if in.file != "" {
		return filepath.Base(in.file)
	}
	return in.login
}

// keepSignIn keeps one answer in v, and says what it did, or "" for
// nothing to do. A secret answering for this login or key and nothing
// else is changed; one shared with other logins or a key keeps its
// value, and only stops answering here.
func keepSignIn(v *secrets.Vault, in signIn) (said, id string, typed bool, err error) {
	items, err := v.Items()
	if err != nil {
		return "", "", false, err
	}
	answers := func(it secrets.Item) bool {
		if in.file != "" {
			return it.File == in.file
		}
		return slices.ContainsFunc(it.Logins, func(l string) bool { return secrets.SameLogin(l, in.login) })
	}
	// unlinked is it no longer answering here.
	unlinked := func(it secrets.Item) secrets.Item {
		if in.file != "" {
			it.File = ""
		} else {
			it.Logins = slices.DeleteFunc(slices.Clone(it.Logins), func(l string) bool { return secrets.SameLogin(l, in.login) })
		}
		return it
	}
	was := slices.IndexFunc(items, answers)
	if in.picked != "" {
		at := slices.IndexFunc(items, func(it secrets.Item) bool { return it.ID == in.picked })
		if at < 0 {
			return "", "", false, secrets.ErrNoSuchItem
		}
		it := items[at]
		if answers(it) {
			return "", it.ID, false, nil
		}
		// Refused before anything is written, so nothing is left half
		// done.
		if in.file != "" && it.File != "" {
			return "", "", false, errors.New(it.Name + " already unlocks " + it.File + ", and a secret unlocks one key")
		}
		if was >= 0 {
			if _, err := v.PutDetails(unlinked(items[was])); err != nil {
				return "", "", false, err
			}
		}
		if in.file != "" {
			it.File = in.file
		} else {
			it.Logins = append(slices.Clone(it.Logins), in.login)
		}
		if _, err := v.PutDetails(it); err != nil {
			if was >= 0 {
				err = errors.Join(err, putBack(v, items[was]))
			}
			return "", "", false, err
		}
		return it.Name + " linked", it.ID, false, nil
	}
	if was >= 0 {
		old := items[was]
		alone := old.File == "" && len(old.Logins) == 1
		if in.file != "" {
			alone = len(old.Logins) == 0
		}
		if alone {
			// Typed again, as the one kept was refused: it changes.
			if _, err := v.Put(old, in.value); err != nil {
				return "", "", false, err
			}
			return old.Name + " changed", old.ID, true, nil
		}
		if _, err := v.PutDetails(unlinked(old)); err != nil {
			return "", "", false, err
		}
	}
	it := secrets.Item{Name: in.login, Kind: secrets.Password, User: in.user, Logins: []string{in.login}}
	if was >= 0 {
		// A password typed for a login of one kept on this computer only
		// is kept here too: it never goes to the secrets that sync.
		it.Here = items[was].Here
	}
	if in.file != "" {
		it = secrets.Item{Name: filepath.Base(in.file), Kind: secrets.Passphrase, File: in.file}
	}
	put, err := v.Put(it, in.value)
	if err != nil {
		if was >= 0 {
			err = errors.Join(err, putBack(v, items[was]))
		}
		return "", "", false, err
	}
	return it.Name + " saved in the secrets", put.ID, true, nil
}

// keyHints are the hints a key file may be kept under: its path, and its
// key's fingerprint, where the file says it without its passphrase.
func keyHints(path string) []string {
	hints := []string{hintOf("key", path)}
	if pk := remote.PublicOfKeyFile(path); pk != nil {
		hints = append(hints, hintOf("ssh-key", ssh.FingerprintSHA256(pk)))
	}
	return hints
}

// hintOf is the hash a login or a key file is hinted by: what the
// settings keep of what the secrets keep, naming neither. kind is
// "login", "key" (a key file's path) or "ssh-key" (a key's fingerprint).
func hintOf(kind, what string) string {
	if kind == "login" {
		if user, host, ok := strings.Cut(what, "@"); ok {
			what = user + "@" + strings.ToLower(host)
		}
	}
	sum := sha256.Sum256([]byte("kakel " + kind + " " + what))
	return hex.EncodeToString(sum[:12])
}

// noteSecretHints keeps the hints of the logins and key files items
// sign in with, when they are not the ones kept already.
func (a *app) noteSecretHints(items []secrets.Item) {
	if a.settings == nil {
		return
	}
	var hints []string
	for _, it := range items {
		if it.File != "" {
			hints = append(hints, hintOf("key", it.File))
		}
		// An SSH key by its fingerprint: the key file it opens, here or
		// on the computer it came from by sync, is found by its public
		// key (#516).
		if it.Kind == secrets.SSHKey && it.Public != "" {
			if pk, _, _, _, err := ssh.ParseAuthorizedKey([]byte(it.Public)); err == nil {
				hints = append(hints, hintOf("ssh-key", ssh.FingerprintSHA256(pk)))
			}
		}
		for _, l := range it.Logins {
			hints = append(hints, hintOf("login", l))
		}
	}
	slices.Sort(hints)
	hints = slices.Compact(hints)
	if had, known := a.settings.SecretHints(); known && slices.Equal(hints, had) {
		return
	}
	if err := a.settings.PutSecretHints(hints); err != nil {
		log.Printf("couldn't keep which sign-ins the secrets hold: %v", err)
	}
}

// unlockFor opens the secrets, asking, when they are locked and hold a
// secret for hint, and reports whether they are open now. saved is what
// they are opened for, which the question names. Declined, or nothing held, it reports false and
// the question for the key or the password goes on as before.
func (q asker) unlockFor(ctx context.Context, hints []string, saved AskFact) bool {
	// Opening the secrets asks, on a context of its own: a connection
	// that may ask nothing does without them.
	if q.kept == nil || ctx.Value(noAsking{}) != nil {
		return false
	}
	got := make(chan *secrets.Vault, 1)
	select {
	case q.a.events <- func() { got <- q.a.lockedHolding(hints...) }:
	case <-ctx.Done():
		return false
	}
	var v *secrets.Vault
	select {
	case v = <-got:
	case <-ctx.Done():
		return false
	}
	if v == nil {
		return false
	}
	// The passphrase of the secrets is asked for on a context of its own
	defer putsUp(ctx)()
	if err := q.a.openVault(v, &saved); err != nil {
		if !errors.Is(err, errDeclined) {
			// The passphrase is asked for instead: the log says why.
			log.Printf("Couldn't unlock the secrets: %v", err)
		}
		return false
	}
	q.inHand(ctx, func() string { q.a.showVault(); return "" })
	return true
}

// lockedHolding is the secrets, when they are locked, won't open without
// asking, and hold a secret for hint, or may: before kakel has once seen
// inside them, as after an update, any might. Nil otherwise.
func (a *app) lockedHolding(hints ...string) *secrets.Vault {
	if a.settings == nil {
		return nil
	}
	if kept, known := a.settings.SecretHints(); known && !slices.ContainsFunc(hints, func(h string) bool { return slices.Contains(kept, h) }) {
		return nil
	}
	v, err := a.vault()
	if err != nil || !v.Exists() || !v.Locked() {
		return nil
	}
	if v.Unlock(a.ring.Signers()) == nil {
		return nil
	}
	return v
}

// putBack puts an item's details back as they were, after a change that
// failed, and says how that went.
func putBack(v *secrets.Vault, it secrets.Item) error {
	if _, err := v.PutDetails(it); err != nil {
		return fmt.Errorf("putting %s back as it was: %w", it.Name, err)
	}
	return nil
}
