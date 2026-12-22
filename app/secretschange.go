package app

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/marrasen/kakel/words"
)

// The list after a computer that could read the synced secrets is removed
// (#474). It could read them all, and may be in a thief's hands: so the
// question that ends the removal says so, and Secrets keeps the list of them
// until the user is done. Changing one with Edit ticks it off, as the user
// changes it first where it is used, and then here; one that doesn't matter
// is ticked by hand. The list is on this computer's disk (secretslocal.go),
// by item IDs alone, so it is there after a restart too.

// changeList is the list as it is kept.
type changeList struct {
	// Device is the computer removed, by name, and At when.
	Device string       `json:"device"`
	At     time.Time    `json:"at"`
	Items  []changeItem `json:"items"`
}

// changeItem is an item on it, by ID. Ticked says it is ticked off, By how:
// "edit" by a change with Edit, "you" by hand, and At when.
type changeItem struct {
	ID     string    `json:"id"`
	Ticked bool      `json:"ticked,omitempty"`
	By     string    `json:"by,omitempty"`
	At     time.Time `json:"at,omitzero"`
}

// SecretsChange is the list, as the window shows it.
type SecretsChange struct {
	// Device is the computer removed.
	Device string
	// Items are those on it, those that sign in to servers first.
	Items []ChangeItem
	// Ticked are how many are ticked off, of Total.
	Ticked, Total int
}

// ChangeItem is an item on the list: About says who it signs in as, where,
// and when it was ticked off. Server says it signs in to a server.
type ChangeItem struct {
	ID, Name, About string
	Server, Ticked  bool
}

// Intents about the list.
type (
	// TickSecretChange ticks the item ID off, or on again.
	TickSecretChange struct {
		ID string
		On bool
	}
	// TickAllSecretChanges ticks every item off: the list ends.
	TickAllSecretChanges struct{}
	// ShowSecretsChange opens Secrets on the list.
	ShowSecretsChange struct{}
)

// secretsCouldRead starts the list of what the computer called name could
// read, as it is removed, and asks the user to look at it. It is called on the
// program's goroutine, once the removal stands.
func (a *app) secretsCouldRead(name string) {
	a.secretsLocalRead()
	var items []changeItem
	for _, it := range a.st.Secrets.Items {
		if syncsHere(it) {
			items = append(items, changeItem{ID: it.ID})
		}
	}
	if !a.st.Secrets.Open {
		// Locked: every item that may sync is on it, once they open.
		items = nil
	}
	a.sync.local.Change = &changeList{Device: name, At: time.Now(), Items: items}
	a.secretsLocalSave()
	a.secretsSyncShown()
	n := len(items)
	what := "your passwords and notes"
	if n > 0 {
		what = "your " + words.ManyOf(n, "password and note", "passwords and notes")
	}
	q := Ask{Title: name + " is removed from " + netName(a.net.info), Yes: "Show", No: "Close", Wide: true,
		Text: "It could read " + what + ". Change the important ones.\n\nSecrets keeps the list until you are done."}
	go func() {
		ans, err := a.ask(a.ctx, q)
		if err != nil || !ans.Yes {
			return
		}
		a.toLoop(a.showSecretsChange)
	}()
}

// showSecretsChange opens Secrets on the list.
func (a *app) showSecretsChange() {
	a.showSecretsPane(func(string) {
		a.secretsLocalRead()
		a.sync.local.Shows++
		a.secretsLocalSave()
		a.secretsSyncShown()
	})
}

// secretsChangeFill puts every item that syncs on a list started while the
// secrets were locked, once they open.
func (a *app) secretsChangeFill() {
	c := a.sync.local.Change
	if c == nil || len(c.Items) > 0 || !a.st.Secrets.Open {
		return
	}
	for _, it := range a.st.Secrets.Items {
		if syncsHere(it) {
			c.Items = append(c.Items, changeItem{ID: it.ID})
		}
	}
	if len(c.Items) > 0 {
		a.secretsLocalSave()
	}
}

// secretsChangeState is the list as the window shows it, nil for none.
func (a *app) secretsChangeState() *SecretsChange {
	a.secretsLocalRead()
	c := a.sync.local.Change
	if c == nil || !a.st.Secrets.Open {
		return nil
	}
	a.secretsChangeFill()
	byID := map[string]SecretItem{}
	for _, it := range a.st.Secrets.Items {
		byID[it.ID] = it
	}
	out := &SecretsChange{Device: c.Device}
	for _, ci := range c.Items {
		it, ok := byID[ci.ID]
		if !ok {
			// Removed since: nobody signs in with it any more.
			continue
		}
		row := ChangeItem{ID: ci.ID, Name: it.Name, Ticked: ci.Ticked, Server: len(it.Logins) > 0}
		about := it.User
		if row.Server {
			host := it.Logins[0]
			if at := strings.LastIndex(host, "@"); at >= 0 {
				host = host[at+1:]
			}
			about = strings.TrimSpace(it.User + " on " + host)
		}
		switch {
		case ci.Ticked && ci.By == "edit":
			about = joinDot(about, "changed "+dayAt(ci.At))
		case ci.Ticked:
			about = joinDot(about, "ticked by you")
		}
		row.About = about
		out.Items = append(out.Items, row)
		out.Total++
		if ci.Ticked {
			out.Ticked++
		}
	}
	slices.SortStableFunc(out.Items, func(x, y ChangeItem) int {
		if x.Server != y.Server {
			if x.Server {
				return -1
			}
			return 1
		}
		return strings.Compare(strings.ToLower(x.Name), strings.ToLower(y.Name))
	})
	return out
}

// joinDot is a and b, with a dot between where both say something.
func joinDot(a, b string) string {
	if a == "" {
		return b
	}
	return a + " · " + b
}

// tickSecretChange ticks the item id off the list, or on again, by hand.
func (a *app) tickSecretChange(id string, on bool) {
	a.secretsChangeTick(id, on, "you")
}

// secretsChanged ticks the item id off the list, as it was changed with Edit.
func (a *app) secretsChanged(id string) {
	a.secretsChangeTick(id, true, "edit")
}

// secretsChangeTick ticks the item id, on or off, by how; the list ends once
// all are ticked off.
func (a *app) secretsChangeTick(id string, on bool, by string) {
	a.secretsLocalRead()
	c := a.sync.local.Change
	if c == nil {
		return
	}
	i := slices.IndexFunc(c.Items, func(ci changeItem) bool { return ci.ID == id })
	if i < 0 {
		return
	}
	if !on {
		c.Items[i] = changeItem{ID: id}
	} else if !c.Items[i].Ticked || by == "edit" {
		c.Items[i] = changeItem{ID: id, Ticked: true, By: by, At: time.Now()}
	}
	a.secretsChangeEnd()
	a.secretsLocalSave()
}

// tickAllSecretChanges ticks every item off: the list ends.
func (a *app) tickAllSecretChanges() {
	a.secretsLocalRead()
	c := a.sync.local.Change
	if c == nil {
		return
	}
	for i := range c.Items {
		if !c.Items[i].Ticked {
			c.Items[i] = changeItem{ID: c.Items[i].ID, Ticked: true, By: "you", At: time.Now()}
		}
	}
	a.secretsChangeEnd()
	a.secretsLocalSave()
}

// secretsChangeEnd ends the list once each item on it that is still here is
// ticked off.
func (a *app) secretsChangeEnd() {
	c := a.sync.local.Change
	if c == nil {
		return
	}
	here := map[string]bool{}
	for _, it := range a.st.Secrets.Items {
		here[it.ID] = true
	}
	for _, ci := range c.Items {
		if here[ci.ID] && !ci.Ticked {
			return
		}
	}
	a.sync.local.Change = nil
	a.worked("Every one is ticked off", fmt.Sprintf("Secrets no longer lists what %s could read.", c.Device), "")
}
