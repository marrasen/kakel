package app

import (
	"context"
	"errors"
	"log"
	"slices"

	"github.com/marrasen/kakel/network"
	"github.com/marrasen/kakel/secrets"
)

// The first use of a synced password on this computer (#474). A login such as
// admin@10.0.0.30 can be another machine on another network: the address
// that was home where the password was saved may be somebody else's computer
// where this one is now. So a password that came from another computer is
// sent nowhere from this one before its user said yes, in a question that
// says where it goes. A sign-in that uses it by itself asks (Quick Connect,
// a saved server, a restored session, an agent's or a tunnel's connection,
// all of which sign in through the asker), and so does a pick of it from the
// saved secrets, and Type.
//
// It fails closed: only a note on this computer's own disk lets a password go
// (secretsused.go). A value of this computer's own (made, typed, changed or
// imported here, or here when syncing was first turned on) asks nowhere,
// but at a login another computer added to it; a value another computer
// changed asks again; a yes, or a use here, at a place holds there. Whether
// syncing is on comes from that file, which every settling marks, or from
// the network's own state on disk, never from a look; where neither can be
// read, it asks.

// firstUseAsk is the question before the password name is used here for the
// first time: it goes to where, and was saved on from, "" where that isn't
// known.
func firstUseAsk(name, where, from string) Ask {
	q := Ask{Title: "Use the password " + name + " on this computer?", Yes: "Connect", Careful: true, Wide: true, Icon: "log-in",
		Text:  "It is the first time here. It goes to the computer that answers at this address now.",
		Facts: []AskFact{{Label: "Goes to", Name: where, Note: "Away from home, this can be somebody else's computer."}}}
	if from != "" {
		q.Facts = append(q.Facts, AskFact{Label: "Saved on", Name: from})
	}
	return q
}

// firstUse says, for the item id used at place, whether its use waits for a
// question, and its name and where it was saved. It looks the item up in the
// vault: one it doesn't find asks (firstUseOf).
func (a *app) firstUse(id, place string) (name, from string, asks bool) {
	if id == "" {
		return "", "", false
	}
	it := secrets.Item{ID: id}
	found := false
	if v, err := a.vault(); err == nil {
		if items, err := v.ItemsRead(); err == nil {
			if i := slices.IndexFunc(items, func(x secrets.Item) bool { return x.ID == id }); i >= 0 {
				it, found = items[i], true
			}
		}
	}
	if !found {
		// Not read yet, as with the vault locked: the list says what it is.
		if i := slices.IndexFunc(a.st.Secrets.Items, func(x SecretItem) bool { return x.ID == id }); i >= 0 {
			x := a.st.Secrets.Items[i]
			it, found = secrets.Item{ID: id, Name: x.Name, Kind: x.Kind, Logins: x.Logins, Here: x.Here}, true
		}
	}
	if !found {
		it.Kind = secrets.Password
	}
	return a.firstUseOf(it, place)
}

// firstUseOf says whether the use of it at place, user@host[:port], "" where
// none is known, as for Type, waits for a question, and its name and where
// it was saved. It fails closed: a password asks unless this computer's disk
// notes it here (secretsused.go): its value as this computer's own, but at a
// login another computer added to it, or a yes, or a use, at place. Only a
// password asks, and not one kept on this computer only, nor any while
// syncing was never on here (syncingHere).
func (a *app) firstUseOf(it secrets.Item, place string) (name, from string, asks bool) {
	if it.ID == "" || it.Here || it.Kind != secrets.Password {
		return "", "", false
	}
	used, err := a.secretsUsedNow()
	switch {
	case errors.Is(err, errUsedNewer):
		// What was said yes to while this kakel runs holds.
	case err != nil:
		log.Printf("secrets: read where the passwords were used here: %v. Each asks before it is used", err)
	case !used.Synced && !a.syncingHere():
		return "", "", false
	}
	if err == nil || errors.Is(err, errUsedNewer) {
		same := func(l string) bool { return secrets.SameLogin(l, place) }
		at, noted := used.Items[it.ID]
		switch {
		case noted && (place == "" || slices.ContainsFunc(at, same)):
			return "", "", false
		case used.Own[it.ID] && place != "" && !slices.ContainsFunc(it.Logins, same):
			// This computer's own, at a login it is picked for now.
			return "", "", false
		}
	}
	a.secretsLocalRead()
	from = a.sync.local.Came[it.ID]
	if from == "" {
		from = a.sync.local.PlaceFrom[it.ID]
	}
	name = it.Name
	if name == "" {
		name = place
	}
	return name, from, true
}

// syncingHere says whether this computer has the synced secrets, as the
// network's own state on disk says, never a look: so where it can't be
// read, or the network can't be opened or is being recovered.
func (a *app) syncingHere() bool {
	switch {
	case a.net.m != nil:
		r, err := a.net.m.Roster()
		if err != nil {
			log.Printf("secrets: read whether this computer has the synced secrets: %v. Each password asks before it is used", err)
			return true
		}
		return r.Secrets != nil && slices.ContainsFunc(r.SecretsReaders(), func(rd network.SecretsReader) bool { return rd.Device == a.net.info.Device })
	case a.net.unread != "" || a.net.recover.r != nil:
		return true
	}
	return false
}

// secretUsedHere drops the notes of what came, for the items ids made or
// changed here. What lets them go without a question is noted with the
// items themselves, as they are saved (usedHere).
func (a *app) secretUsedHere(ids ...string) {
	for _, id := range ids {
		a.secretUsedAt(id, "", true)
	}
}

// secretUsedAt drops the note that the item id came, as it was used here at
// place, "" for none known, or made or changed here (all).
func (a *app) secretUsedAt(id, place string, all bool) {
	if id == "" {
		return
	}
	a.secretsLocalRead()
	l := &a.sync.local
	changed := false
	if _, came := l.Came[id]; came {
		delete(l.Came, id)
		changed = true
	}
	if places, ok := l.Places[id]; ok {
		left := slices.DeleteFunc(slices.Clone(places), func(p string) bool { return all || place != "" && secrets.SameLogin(p, place) })
		switch {
		case len(left) == len(places):
		case len(left) == 0:
			delete(l.Places, id)
			delete(l.PlaceFrom, id)
			changed = true
		default:
			l.Places[id] = left
			changed = true
		}
	}
	if changed {
		a.secretsLocalSave()
	}
}

// secretsCamePlaces notes the logins of passwords that another computer
// added, by item ID, each with the computer it came from where known: their
// first use here asks.
func (a *app) secretsCamePlaces(places map[string][]string, from map[string]string) {
	if len(places) == 0 {
		return
	}
	l := &a.sync.local
	if l.Places == nil {
		l.Places = map[string][]string{}
	}
	for id, logins := range places {
		for _, login := range logins {
			if !slices.ContainsFunc(l.Places[id], func(p string) bool { return secrets.SameLogin(p, login) }) {
				l.Places[id] = append(l.Places[id], login)
			}
		}
		if f := from[id]; f != "" {
			if l.PlaceFrom == nil {
				l.PlaceFrom = map[string]string{}
			}
			l.PlaceFrom[id] = f
		}
	}
}

// secretsPrune drops what the file notes of items that are gone.
func (a *app) secretsPrune(items []SecretItem) {
	if !a.st.Secrets.Open || len(a.sync.local.Came)+len(a.sync.local.Places) == 0 {
		return
	}
	here := map[string]bool{}
	for _, it := range items {
		here[it.ID] = true
	}
	changed := false
	for id := range a.sync.local.Came {
		if !here[id] {
			delete(a.sync.local.Came, id)
			changed = true
		}
	}
	for id := range a.sync.local.Places {
		if !here[id] {
			delete(a.sync.local.Places, id)
			delete(a.sync.local.PlaceFrom, id)
			changed = true
		}
	}
	if changed {
		a.secretsLocalSave()
	}
}

// savedPassword is the password the secrets keep for login, "" for none. Its
// first use here asks, and refused says the answer was no: it is "" then.
func (q asker) savedPassword(ctx context.Context, login string) (pass string, refused bool) {
	var id, name, from string
	var asks bool
	pass = q.inHand(ctx, func() string {
		v := q.a.vaultInHand()
		if v == nil {
			return ""
		}
		// One look: the item asked about is the one whose secret is sent.
		it, p, err := v.LoginFor(login)
		if err != nil {
			return ""
		}
		id = it.ID
		name, from, asks = q.a.firstUseOf(it, login)
		return p
	})
	if pass == "" || !asks {
		return pass, false
	}
	if !q.firstUseYes(ctx, id, name, login, login, from) {
		return "", true
	}
	return pass, false
}

// firstUseYes asks before the password id, called name, is used here for the
// first time, sent to where, and notes the yes for place, the login it signs
// in at.
func (q asker) firstUseYes(ctx context.Context, id, name, where, place, from string) bool {
	ans, err := q.a.ask(ctx, firstUseAsk(name, where, from))
	if err != nil || !ans.Yes {
		return false
	}
	q.a.usedAt(id, place)
	q.inHand(ctx, func() string { q.a.secretUsedAt(id, place, false); return "" })
	return true
}

// syncFile is the vault as a settling writes to it. Every settling writes
// what the others brought through it: a look's, and those of Remove, Keep
// here, Sync again and Put Back. What a write brings that is new here, a
// synced password or a login of one, is noted with the computer it came from,
// for the question before its first use to name. Whether it asks is not
// decided here: anything not noted as used here asks (secretsused.go).
type syncFile struct {
	*secrets.Vault
	a *app
	// had are the logins of the items as the view read last had them, and
	// as the writes since left them, by ID.
	had map[string][]string
	// items are, by synced record, the item each is in the file, as the
	// last write left them.
	items map[string]string
}

// syncFile wraps v for a settling.
func (a *app) syncFile(v *secrets.Vault) *syncFile { return &syncFile{Vault: v, a: a} }

// SyncedView implements netmember.SecretsFile, noting the logins it reads.
func (f *syncFile) SyncedView(network, device string) (secrets.SyncView, error) {
	view, err := f.Vault.SyncedView(network, device)
	if err == nil {
		f.had = make(map[string][]string, len(view.Items))
		for _, it := range view.Items {
			f.had[it.ID] = slices.Clone(it.Logins)
		}
	}
	return view, err
}

// ApplySync implements netmember.SecretsFile. Before the change is written,
// this computer's disk notes that syncing is on, and forgets what was noted
// of a value another computer changed (usedSettling): a note that can't be
// written leaves the change unwritten. After, it keeps which record each
// item noted is, and what came, for the question to say where it was saved.
func (f *syncFile) ApplySync(saves uint64, c secrets.SyncChange) error {
	if err := f.a.usedSettling(f.Vault, c); err != nil {
		log.Printf("secrets: note that syncing is on, before a settling writes: %v", err)
		return err
	}
	if err := f.Vault.ApplySync(saves, c); err != nil {
		return err
	}
	if len(c.State.Marks) > 0 {
		f.items = make(map[string]string, len(c.State.Marks))
		for _, mk := range c.State.Marks {
			f.items[mk.Record] = mk.Item
		}
		f.a.usedByRecord(c.State.Marks)
	}
	first := len(f.had) == 0
	came, places := map[string]bool{}, map[string][]string{}
	for _, e := range c.Put {
		had, known := f.had[e.ID]
		if f.had != nil {
			f.had[e.ID] = slices.Clone(e.Logins)
		}
		if first || e.Here || e.Kind != secrets.Password {
			continue
		}
		if !known {
			came[e.ID] = true
		}
		for _, l := range e.Logins {
			if !slices.ContainsFunc(had, func(h string) bool { return secrets.SameLogin(h, l) }) {
				places[e.ID] = append(places[e.ID], l)
			}
		}
	}
	for _, id := range c.Remove {
		delete(f.had, id)
	}
	if len(came)+len(places) > 0 {
		f.a.toLoop(func() { f.a.secretsCame(came, places) })
	}
	return nil
}

// secretsCame notes, on this computer's disk, the synced passwords that came
// and the logins new to them: each asks before its first use here. One made
// here before it came back is this computer's own, and asks nothing.
func (a *app) secretsCame(came map[string]bool, places map[string][]string) {
	a.secretsLocalRead()
	l := &a.sync.local
	for id := range came {
		if l.Mine[id] {
			delete(places, id)
			continue
		}
		if _, ok := l.Came[id]; ok {
			continue
		}
		if l.Came == nil {
			l.Came = map[string]string{}
		}
		l.Came[id] = ""
	}
	a.secretsCamePlaces(places, nil)
	a.secretsLocalSave()
}
