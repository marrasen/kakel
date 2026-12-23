package app

import (
	"context"
	"slices"

	"github.com/marrasen/kakel/secrets"
)

// The first use of a synced password on this computer (#474). A login such as
// admin@10.0.0.30 can be another machine on another network: the address
// that was home where the password was saved may be somebody else's computer
// where this one is now. So a password that came from another computer is
// sent nowhere from this one before its user said yes, in a question that
// says where it goes. A sign-in that uses it by itself asks (Quick Connect,
// a saved server, an agent's or a tunnel's connection, all of which sign in
// through the asker), and so does a pick of it from the saved secrets, and
// Type. Once used here, it asks no more; what was made or changed here never
// asks.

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
// question, and its name and where it was saved. A password that syncs asks
// where it came from another computer and wasn't used here yet, and where
// place, user@host[:port], is one of its logins that another computer
// added and that wasn't used here yet: also once the password itself was. A
// place is "" where none is known, as for Type.
func (a *app) firstUse(id, place string) (name, from string, asks bool) {
	a.secretsLocalRead()
	i := slices.IndexFunc(a.st.Secrets.Items, func(it SecretItem) bool { return it.ID == id })
	if id == "" || i < 0 || a.st.Secrets.Items[i].Here {
		return "", "", false
	}
	from, came := a.sync.local.Came[id]
	newPlace := place != "" && slices.ContainsFunc(a.sync.local.Places[id], func(l string) bool { return secrets.SameLogin(l, place) })
	if (!came || a.sync.local.Mine[id]) && !newPlace {
		return "", "", false
	}
	if from == "" {
		from = a.sync.local.PlaceFrom[id]
	}
	return a.st.Secrets.Items[i].Name, from, true
}

// secretUsedHere notes that the items ids were made or changed here: none
// asks again, at any of their logins.
func (a *app) secretUsedHere(ids ...string) {
	for _, id := range ids {
		a.secretUsedAt(id, "", true)
	}
}

// secretUsedAt notes the user's yes to the item id, used at place, "" for
// none known, or that it was made or changed here (all): it asks no more
// there, and anywhere at all.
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
	if a.sync.stand.Here && !l.Mine[id] {
		if l.Mine == nil {
			l.Mine = map[string]bool{}
		}
		l.Mine[id] = true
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

// secretsAllMine notes every item here now as this computer's own, as
// syncing is turned on: they were here before.
func (a *app) secretsAllMine() {
	a.secretsLocalRead()
	if a.sync.local.Mine == nil {
		a.sync.local.Mine = map[string]bool{}
	}
	for _, it := range a.st.Secrets.Items {
		if !it.Here {
			a.sync.local.Mine[it.ID] = true
		}
	}
	a.secretsLocalSave()
}

// secretsPrune drops what the file notes of items that are gone.
func (a *app) secretsPrune(items []SecretItem) {
	if !a.st.Secrets.Open || len(a.sync.local.Came)+len(a.sync.local.Mine)+len(a.sync.local.Places) == 0 {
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
	for id := range a.sync.local.Mine {
		if !here[id] {
			delete(a.sync.local.Mine, id)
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
		name, from, asks = q.a.firstUse(id, login)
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
	q.inHand(ctx, func() string { q.a.secretUsedAt(id, place, false); return "" })
	return true
}
