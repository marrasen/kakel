package app

import (
	"errors"
	"fmt"
	"log"
	"slices"
	"time"

	"github.com/marrasen/kakel/secrets"
)

// History (#517, review/secret-history.md): each item's earlier values, the
// newest first, with Show, Copy and Put Back, and Forget History. The window
// is sent them without their values, and a value only while the user shows
// it, as the list is. Each is read and written off the program's goroutine,
// which never waits for the files.

// SecretHistory is the History page: the earlier values of one item.
type SecretHistory struct {
	// ID and Name are the item's, and Kind its kind. Here says it is kept
	// on this computer only, as its earlier values are.
	ID, Name string
	Kind     secrets.Kind
	Here     bool
	// Read says the history was read: until then the page says it is
	// looking. Stays says some of it stays on this computer only, past the
	// limits of the network's history.
	Read, Stays bool
	Earlier     []SecretEarlier
}

// SecretEarlier is an earlier value, without the value unless it is shown.
type SecretEarlier struct {
	ID string
	// At is when it was replaced, and From on which computer: "" where
	// that isn't known.
	At   time.Time
	From string
	// Name, User and Kind are the item's, as they were.
	Name, User string
	Kind       secrets.Kind
	// Shown says the user asked to see it, and Value is it then. For an SSH
	// key, it is the passphrase; Empty says there was none, or no value.
	Shown bool
	Value string
	Empty bool
}

// Intents for History.
type (
	// ShowSecretHistory reads the earlier values of the item ID, for the
	// History page; CloseSecretHistory says the page went, and what it
	// showed is forgotten.
	ShowSecretHistory  struct{ ID string }
	CloseSecretHistory struct{}
	// ShowEarlierValue shows the earlier value Earlier of the item ID in
	// its row, or, with Hide, hides it again.
	ShowEarlierValue struct {
		ID, Earlier string
		Hide        bool
	}
	// CopyEarlierValue puts an earlier value on the clipboard, for half a
	// minute, as CopySecret does.
	CopyEarlierValue struct{ ID, Earlier string }
	// PutEarlierBack makes the item ID as its earlier value was. What it
	// replaces becomes an earlier value.
	PutEarlierBack struct{ ID, Earlier string }
	// ForgetSecretHistory forgets the earlier values of the item ID, here
	// and on the other computers. The window asked first.
	ForgetSecretHistory struct{ ID string }
)

// secretHistory is the History page's state: the item it shows, the earlier
// values shown, and the read of them that runs.
type secretHistory struct {
	id             string
	shown          map[string]bool
	reading, again bool
	read           bool
	earlier        []SecretEarlier
	values         map[string]string
}

func (a *app) secretsHistoryIntent(in any) bool {
	switch in := in.(type) {
	case ShowSecretHistory:
		a.showSecretHistory(in.ID)
	case CloseSecretHistory:
		a.history = secretHistory{}
		a.st.Secrets.History = nil
	case ShowEarlierValue:
		a.showEarlierValue(in.ID, in.Earlier, !in.Hide)
	case CopyEarlierValue:
		a.copyEarlierValue(in.ID, in.Earlier)
	case PutEarlierBack:
		a.putEarlierBack(in.ID, in.Earlier)
	case ForgetSecretHistory:
		a.forgetSecretHistory(in.ID)
	default:
		return false
	}
	return true
}

// showSecretHistory opens the History page on the item id.
func (a *app) showSecretHistory(id string) {
	a.withSecrets("Couldn't show the history", func(v *secrets.Vault) error {
		if a.history.id != id {
			a.history = secretHistory{id: id, shown: map[string]bool{}}
		}
		a.publishHistory()
		a.readHistory(v)
		return nil
	})
}

// readHistory reads the history shown again, off the program's goroutine, and
// publishes it: one read at a time.
func (a *app) readHistory(v *secrets.Vault) {
	if a.history.id == "" {
		return
	}
	if a.history.reading {
		a.history.again = true
		return
	}
	a.history.reading = true
	id := a.history.id
	go func() {
		h, err := v.History(id)
		a.toLoop(func() {
			a.history.reading = false
			if a.history.id != id || a.secrets != v {
				return
			}
			if err != nil {
				// Removed meanwhile, or locked: the page goes.
				log.Printf("secrets: couldn't read an item's history: %v", err)
				a.history = secretHistory{}
				a.st.Secrets.History = nil
				return
			}
			a.history.read = true
			a.history.earlier = a.history.earlier[:0]
			values := map[string]string{}
			for _, e := range h {
				a.history.earlier = append(a.history.earlier, SecretEarlier{ID: e.ID, At: e.At, From: e.From,
					Name: e.Name, User: e.User, Kind: e.Kind, Empty: e.Value == ""})
				if a.history.shown[e.ID] {
					values[e.ID] = e.Value
				}
			}
			a.history.values = values
			a.publishHistory()
			if a.history.again {
				a.history.again = false
				a.readHistory(v)
			}
		})
	}()
}

// publishHistory puts the History page in the state, with the values shown.
func (a *app) publishHistory() {
	h := a.history
	if h.id == "" {
		a.st.Secrets.History = nil
		return
	}
	out := &SecretHistory{ID: h.id, Read: h.read, Stays: a.sync.historyHere[h.id]}
	for _, it := range a.st.Secrets.Items {
		if it.ID == h.id {
			out.Name, out.Kind, out.Here = it.Name, it.Kind, it.Here
		}
	}
	for _, e := range h.earlier {
		if h.shown[e.ID] {
			if v, ok := h.values[e.ID]; ok {
				e.Shown, e.Value = true, v
			}
		}
		out.Earlier = append(out.Earlier, e)
	}
	a.st.Secrets.History = out
}

// sameHistory reports whether two History pages show the same.
func sameHistory(x, y *SecretHistory) bool {
	if x == nil || y == nil {
		return x == y
	}
	return x.ID == y.ID && x.Name == y.Name && x.Kind == y.Kind && x.Here == y.Here && x.Read == y.Read && x.Stays == y.Stays &&
		slices.Equal(x.Earlier, y.Earlier)
}

// historyAgain reads the history shown again, as the vault changed.
func (a *app) historyAgain() {
	if v := a.secrets; v != nil && a.history.id != "" && !v.Locked() {
		a.readHistory(v)
	}
}

// showEarlierValue shows, or hides, an earlier value in its row.
func (a *app) showEarlierValue(id, earlier string, show bool) {
	if a.history.id != id {
		return
	}
	if !show {
		delete(a.history.shown, earlier)
		delete(a.history.values, earlier)
		a.publishHistory()
		return
	}
	a.withSecrets("Couldn't show the earlier value", func(v *secrets.Vault) error {
		if a.history.id != id {
			return nil
		}
		a.history.shown[earlier] = true
		a.readHistory(v)
		return nil
	})
}

// earlierOff runs do on the earlier value earlier of the item id, read off
// the program's goroutine, and then on it.
func (a *app) earlierOff(what, id, earlier string, do func(e secrets.Earlier)) {
	a.withSecrets(what, func(v *secrets.Vault) error {
		go func() {
			h, err := v.History(id)
			at := slices.IndexFunc(h, func(e secrets.Earlier) bool { return e.ID == earlier })
			if err == nil && at < 0 {
				err = secrets.ErrNoSuchEarlier
			}
			a.toLoop(func() {
				if err != nil {
					a.historyFailed(what, err)
					return
				}
				do(h[at])
			})
		}()
		return nil
	})
}

// historyFailed says what failed, and logs it, without the item's name.
func (a *app) historyFailed(what string, err error) {
	why := secretsWhy(err)
	switch {
	case errors.Is(err, secrets.ErrNoSuchItem):
		why = "That secret has been removed from somewhere else."
	case errors.Is(err, secrets.ErrNoSuchEarlier):
		why = "That earlier value isn't there any more: its history was forgotten, maybe on another computer."
	case errors.Is(err, secrets.ErrPutBackKind):
		why = "An SSH key and a password can't take each other's place."
	}
	a.secretNotice(NoticeFailed, what, why, "secrets: "+what+": "+why)
	a.historyAgain()
}

// copyEarlierValue puts an earlier value on the clipboard, which the window
// clears in half a minute, as copySecret does.
func (a *app) copyEarlierValue(id, earlier string) {
	a.earlierOff("Couldn't copy the earlier value", id, earlier, func(e secrets.Earlier) {
		title := "Earlier value of " + e.Name + " copied"
		if e.Kind == secrets.SSHKey {
			if e.Value == "" {
				a.notify("That earlier "+e.Name+" had no passphrase", "There is nothing to copy.", "")
				return
			}
			title = "Earlier passphrase of " + e.Name + " copied"
		}
		a.post(Notice{Title: title,
			Body: fmt.Sprintf("The clipboard clears in %d seconds.", ClipboardHolds), Clipboard: e.Value, Forget: true,
			logged: "secrets: an earlier value copied"})
		a.copied, a.copiedAt = e.Value, time.Now()
	})
}

// putEarlierBack puts an earlier value back, off the program's goroutine.
func (a *app) putEarlierBack(id, earlier string) {
	const what = "Couldn't put the earlier value back"
	a.withSecrets(what, func(v *secrets.Vault) error {
		go func() {
			it, err := v.PutBack(id, earlier)
			a.toLoop(func() {
				if err != nil {
					a.historyFailed(what, err)
					return
				}
				a.secretNotice(NoticeWorked, it.Name+" is as it was", "What it was until now is under History.",
					"secrets: an earlier value put back")
				a.secretsEdited()
				a.showVault()
				a.historyAgain()
			})
		}()
		return nil
	})
}

// forgetSecretHistory forgets an item's earlier values, off the program's
// goroutine.
func (a *app) forgetSecretHistory(id string) {
	const what = "Couldn't forget the history"
	a.withSecrets(what, func(v *secrets.Vault) error {
		name := a.secretName(id)
		go func() {
			err := v.ForgetHistory(id)
			a.toLoop(func() {
				if err != nil {
					a.historyFailed(what, err)
					return
				}
				clear(a.history.shown)
				a.secretNotice(NoticeWorked, "The history of "+name+" is forgotten", "", "secrets: an item's history forgotten")
				a.secretsEdited()
				a.showVault()
				a.historyAgain()
			})
		}()
		return nil
	})
}

// historyStays notes the items whose earlier values stay on this computer
// only, as a look found them, and logs each new one by its ID.
func (a *app) historyStays(ids []string) {
	now := map[string]bool{}
	for _, id := range ids {
		now[id] = true
		if !a.sync.historyHere[id] {
			log.Printf("secrets: earlier values of the item %s stay on this computer only: the network's history is full, or one is too large for it", id)
		}
	}
	a.sync.historyHere = now
	a.publishHistory()
}
