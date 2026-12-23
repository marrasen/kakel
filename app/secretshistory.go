package app

import (
	"errors"
	"fmt"
	"log"
	"maps"
	"slices"
	"time"

	"github.com/marrasen/kakel/secrets"
)

// History (#517, review/secret-history.md): each item's earlier values, the
// newest first, with Show, Copy and Put Back, and Forget History. Each window
// has a History page of its own: what one shows, another doesn't, and it goes
// as the window, or its Secrets tab, closes, or the secrets lock. The window
// is sent the earlier values without their values, and a value only while the
// user shows it, as the list is. Each is read and written off the program's
// goroutine, which never waits for the files.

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
	// Name, User and Kind are the item's, as they were, and Changed the
	// fields the change that replaced it changed.
	Name, User string
	Kind       secrets.Kind
	Changed    []secrets.Field
	// Shown says the user asked to see it, and Value is it then: for an SSH
	// key, the passphrase. Notes and Logins are the item's as they were,
	// sent only while it is shown, and only where the change changed them.
	// Empty says there was no value.
	Shown  bool
	Value  string
	Notes  string
	Logins []string
	Empty  bool
	// NoPutBack says it can't be put back on the item as it is now: one is
	// an SSH key and the other isn't.
	NoPutBack bool
}

// Intents for History.
type (
	// ShowSecretHistory opens the History page on the item ID, its values
	// hidden; CloseSecretHistory says the page went, and what it showed is
	// forgotten.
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
	// and on the other computers. The window asked first, about Seen: where
	// another came meanwhile, it asks again.
	ForgetSecretHistory struct {
		ID   string
		Seen []string
	}
)

// secretHistory is a window's History page: the item it shows, the earlier
// values shown, and the read of them that runs.
type secretHistory struct {
	id, name string
	// fingerprint is its SSH key's, "" for another kind: a key that goes
	// as it is joined with another the same goes on in that one.
	fingerprint    string
	shown          map[string]bool
	reading, again bool
	read           bool
	earlier        []SecretEarlier
	values         map[string]secrets.Earlier
}

func (a *app) secretsHistoryIntent(in any) bool {
	win := a.frontID()
	switch in := in.(type) {
	case ShowSecretHistory:
		a.showSecretHistory(win, in.ID)
	case CloseSecretHistory:
		a.closeHistory(win)
	case ShowEarlierValue:
		a.showEarlierValue(win, in.ID, in.Earlier, !in.Hide)
	case CopyEarlierValue:
		a.copyEarlierValue(in.ID, in.Earlier)
	case PutEarlierBack:
		a.putEarlierBack(in.ID, in.Earlier)
	case ForgetSecretHistory:
		a.forgetSecretHistory(win, in.ID, in.Seen)
	default:
		return false
	}
	return true
}

// closeHistory forgets the History page of the window win, and all it showed.
func (a *app) closeHistory(win int) {
	if h := a.history[win]; h != nil {
		clear(h.values)
		delete(a.history, win)
	}
	a.publishHistory()
}

// historyFollows shows, on each History page open on the item from, the item
// to: the same item under a new ID, as kept on this computer only, or the key
// a copy was joined with. What was shown is hidden.
func (a *app) historyFollows(from, to string) {
	v := a.secrets
	for win, h := range a.history {
		if h.id != from {
			continue
		}
		h.id, h.read = to, false
		if slices.ContainsFunc(a.st.Secrets.Items, func(it SecretItem) bool { return it.ID == to }) {
			h.name = a.secretName(to)
		}
		clear(h.shown)
		clear(h.values)
		if v != nil {
			a.readHistory(v, win)
		}
	}
	a.publishHistory()
}

// historiesGone forgets the History pages of windows with no Secrets tab
// left: the tab, or the window, closed.
func (a *app) historiesGone() {
	for win := range a.history {
		if !slices.ContainsFunc(a.liveWins(), func(w *ownWin) bool {
			return w.id == win && slices.ContainsFunc(a.panesIn(w), func(p Pane) bool { return p.Kind == KindSecrets })
		}) {
			a.closeHistory(win)
		}
	}
}

// showSecretHistory opens the History page of the window win on the item id,
// every value hidden.
func (a *app) showSecretHistory(win int, id string) {
	a.withSecrets("Couldn't show the history", func(v *secrets.Vault) error {
		a.closeHistory(win)
		if a.history == nil {
			a.history = map[int]*secretHistory{}
		}
		a.history[win] = &secretHistory{id: id, name: a.secretName(id), shown: map[string]bool{}}
		for _, it := range a.st.Secrets.Items {
			if it.ID == id {
				a.history[win].fingerprint = it.Fingerprint
			}
		}
		a.publishHistory()
		a.readHistory(v, win)
		return nil
	})
}

// readHistory reads the history the window win shows again, off the
// program's goroutine, and publishes it: one read at a time.
func (a *app) readHistory(v *secrets.Vault, win int) {
	h := a.history[win]
	if h == nil {
		return
	}
	if h.reading {
		h.again = true
		return
	}
	h.reading = true
	id, fingerprint := h.id, h.fingerprint
	go func() {
		got, err := v.History(id)
		joined := ""
		if errors.Is(err, secrets.ErrNoSuchItem) && fingerprint != "" {
			// Joined with another copy of its key (JoinSameKeys): the
			// one that stays has its earlier values.
			items, _ := v.ItemsRead()
			for _, it := range items {
				if it.ID != id && secretItem(it).Fingerprint == fingerprint && (joined == "" || it.ID < joined) {
					joined = it.ID
				}
			}
		}
		a.toLoop(func() {
			h.reading = false
			if a.history[win] != h || a.secrets != v || v.Locked() {
				return
			}
			switch {
			case joined != "":
				log.Printf("secrets: an item whose History was open was joined with another copy of its key: History shows that one")
				a.historyFollows(id, joined)
				return
			case errors.Is(err, secrets.ErrNoSuchItem) && a.keepingHere[id]:
				// On its way to this computer's own file: History
				// follows it there.
				return
			}
			if errors.Is(err, secrets.ErrNoSuchItem) {
				// Removed meanwhile, maybe on another computer: the page
				// goes, and says why.
				a.secretNotice(NoticePlain, h.name+" was removed", "Maybe on another computer. Its History is closed.",
					"secrets: an item whose History was open was removed")
				a.closeHistory(win)
				return
			}
			if err != nil {
				log.Printf("secrets: couldn't read an item's history: %v", err)
				a.closeHistory(win)
				return
			}
			h.read = true
			h.earlier = h.earlier[:0]
			clear(h.values)
			values := map[string]secrets.Earlier{}
			kind := a.secretKind(id)
			for _, e := range got {
				h.earlier = append(h.earlier, SecretEarlier{ID: e.ID, At: e.At, From: e.From, Name: e.Name, User: e.User,
					Kind: e.Kind, Changed: e.Changed, Empty: e.Value == "",
					NoPutBack: (e.Kind == secrets.SSHKey) != (kind == secrets.SSHKey) || e.Kind == secrets.VaultKey})
				if h.shown[e.ID] {
					values[e.ID] = e
				}
			}
			h.values = values
			a.publishHistory()
			if h.again {
				h.again = false
				a.readHistory(v, win)
			}
		})
	}()
}

// secretKind is the kind of the item id, as the list has it.
func (a *app) secretKind(id string) secrets.Kind {
	for _, it := range a.st.Secrets.Items {
		if it.ID == id {
			return it.Kind
		}
	}
	return ""
}

// publishHistory puts each window's History page in the state, with the
// values it shows.
func (a *app) publishHistory() {
	a.st.Secrets.histories = nil
	for win, h := range a.history {
		out := &SecretHistory{ID: h.id, Read: h.read, Stays: a.sync.historyHere[h.id]}
		for _, it := range a.st.Secrets.Items {
			if it.ID == h.id {
				out.Name, out.Kind, out.Here = it.Name, it.Kind, it.Here
			}
		}
		for _, e := range h.earlier {
			if v, ok := h.values[e.ID]; ok && h.shown[e.ID] {
				e.Shown, e.Value = true, v.Value
				// Where what changed isn't known, both go: the
				// page shows those it had.
				unknown := len(e.Changed) == 0
				if unknown || slices.Contains(e.Changed, secrets.FieldNotes) {
					e.Notes = v.Notes
				}
				if unknown || slices.Contains(e.Changed, secrets.FieldLogins) {
					e.Logins = slices.Clone(v.Logins)
				}
			}
			out.Earlier = append(out.Earlier, e)
		}
		if a.st.Secrets.histories == nil {
			a.st.Secrets.histories = map[int]*SecretHistory{}
		}
		a.st.Secrets.histories[win] = out
	}
}

// sameHistory reports whether two History pages show the same.
func sameHistory(x, y *SecretHistory) bool {
	if x == nil || y == nil {
		return x == y
	}
	return x.ID == y.ID && x.Name == y.Name && x.Kind == y.Kind && x.Here == y.Here && x.Read == y.Read && x.Stays == y.Stays &&
		slices.EqualFunc(x.Earlier, y.Earlier, func(a, b SecretEarlier) bool {
			return a.ID == b.ID && a.At.Equal(b.At) && a.From == b.From && a.Name == b.Name && a.User == b.User && a.Kind == b.Kind &&
				slices.Equal(a.Changed, b.Changed) && a.Shown == b.Shown && a.Value == b.Value && a.Notes == b.Notes &&
				slices.Equal(a.Logins, b.Logins) && a.Empty == b.Empty && a.NoPutBack == b.NoPutBack
		})
}

// sameHistories reports whether two sets of History pages show the same.
func sameHistories(x, y map[int]*SecretHistory) bool {
	return maps.EqualFunc(x, y, sameHistory)
}

// historyAgain reads the history each window shows again, as the vault
// changed.
func (a *app) historyAgain() {
	if v := a.secrets; v != nil && !v.Locked() {
		for win := range a.history {
			a.readHistory(v, win)
		}
	}
}

// showEarlierValue shows, or hides, an earlier value in its row.
func (a *app) showEarlierValue(win int, id, earlier string, show bool) {
	h := a.history[win]
	if h == nil || h.id != id {
		return
	}
	if !show {
		delete(h.shown, earlier)
		delete(h.values, earlier)
		a.publishHistory()
		return
	}
	a.withSecrets("Couldn't show the earlier value", func(v *secrets.Vault) error {
		if a.history[win] != h {
			return nil
		}
		h.shown[earlier] = true
		a.readHistory(v, win)
		return nil
	})
}

// earlierOff runs do on the earlier value earlier of the item id, read off
// the program's goroutine, and then on it: not where the secrets locked
// meanwhile.
func (a *app) earlierOff(what, id, earlier string, do func(e secrets.Earlier)) {
	a.withSecrets(what, func(v *secrets.Vault) error {
		go func() {
			h, err := v.History(id)
			at := slices.IndexFunc(h, func(e secrets.Earlier) bool { return e.ID == earlier })
			if err == nil && at < 0 {
				err = secrets.ErrNoSuchEarlier
			}
			a.toLoop(func() {
				if a.secrets != v || v.Locked() {
					// Locked as it was read: nothing of it is used.
					return
				}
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
				a.secretNotice(NoticePlain, "That earlier "+e.Name+" had no passphrase", "There is nothing to copy.",
					"secrets: an earlier SSH key with no passphrase: nothing to copy")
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
// goroutine: those the window asked about, seen, nil for all. Where another
// came meanwhile, nothing is forgotten, and the user is told to look again.
func (a *app) forgetSecretHistory(win int, id string, seen []string) {
	const what = "Couldn't forget the history"
	a.withSecrets(what, func(v *secrets.Vault) error {
		name := a.secretName(id)
		go func() {
			err := v.ForgetHistorySeen(id, seen)
			a.toLoop(func() {
				if errors.Is(err, secrets.ErrHistoryChanged) {
					a.secretNotice(NoticePlain, "Nothing was forgotten", "Another earlier value came meanwhile. Look at History again, then forget it if you still want to.",
						"secrets: an item's history wasn't forgotten: another earlier value came meanwhile")
					a.historyAgain()
					return
				}
				if err != nil {
					a.historyFailed(what, err)
					return
				}
				if h := a.history[win]; h != nil && h.id == id {
					clear(h.shown)
					clear(h.values)
				}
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
