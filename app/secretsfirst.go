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

// firstUse says, for the item id, whether its first use here waits for a
// question, and its name and where it was saved. Only a password that
// syncs and came from another computer does.
func (a *app) firstUse(id string) (name, from string, asks bool) {
	a.secretsLocalRead()
	from, came := a.sync.local.Came[id]
	if !came || a.sync.local.Mine[id] {
		return "", "", false
	}
	i := slices.IndexFunc(a.st.Secrets.Items, func(it SecretItem) bool { return it.ID == id })
	if i < 0 || a.st.Secrets.Items[i].Here {
		return "", "", false
	}
	return a.st.Secrets.Items[i].Name, from, true
}

// secretUsedHere notes that the item id was used here, with its user's yes,
// or made or changed here: it never asks again.
func (a *app) secretUsedHere(ids ...string) {
	a.secretsLocalRead()
	changed := false
	for _, id := range ids {
		if id == "" {
			continue
		}
		if _, came := a.sync.local.Came[id]; came {
			delete(a.sync.local.Came, id)
			changed = true
		}
		if a.sync.stand.Here && !a.sync.local.Mine[id] {
			if a.sync.local.Mine == nil {
				a.sync.local.Mine = map[string]bool{}
			}
			a.sync.local.Mine[id] = true
			changed = true
		}
	}
	if changed {
		a.secretsLocalSave()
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
	if !a.st.Secrets.Open || len(a.sync.local.Came)+len(a.sync.local.Mine) == 0 {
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
	if changed {
		a.secretsLocalSave()
	}
}

// loginItem is the saved password that signs in to login by itself, "" for
// none: the one PasswordFor gives.
func loginItem(v *secrets.Vault, login string) string {
	items, err := v.ItemsRead()
	if err != nil {
		return ""
	}
	for _, it := range items {
		if it.Kind == secrets.Password && slices.Contains(it.Logins, login) {
			return it.ID
		}
	}
	return ""
}

// savedPassword is the password the secrets keep for login, "" for none. Its
// first use here asks, and refused says the answer was no: it is "" then.
func (q asker) savedPassword(ctx context.Context, login string) (pass string, refused bool) {
	var id, name, from string
	var asks bool
	pass = q.inHand(ctx, func() string {
		p := q.a.passwordInHand(login)
		if p == "" {
			return ""
		}
		if v := q.a.vaultInHand(); v != nil {
			id = loginItem(v, login)
			name, from, asks = q.a.firstUse(id)
		}
		return p
	})
	if pass == "" || !asks {
		return pass, false
	}
	if !q.firstUseYes(ctx, id, name, login, from) {
		return "", true
	}
	return pass, false
}

// firstUseYes asks before the password id, called name, is used here for the
// first time, sent to where, and notes the yes.
func (q asker) firstUseYes(ctx context.Context, id, name, where, from string) bool {
	ans, err := q.a.ask(ctx, firstUseAsk(name, where, from))
	if err != nil || !ans.Yes {
		return false
	}
	q.inHand(ctx, func() string { q.a.secretUsedHere(id); return "" })
	return true
}
