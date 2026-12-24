package app

import (
	"fmt"
	"log"
	"slices"
	"strings"
	"time"

	"github.com/marrasen/kakel/netmember"
	"github.com/marrasen/kakel/network"
	"github.com/marrasen/kakel/secrets"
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
	// Devices are the computers removed, by name, At when the first was,
	// and Last when the last was: one removed while the list is there adds
	// to it.
	Devices []string     `json:"devices"`
	At      time.Time    `json:"at"`
	Last    time.Time    `json:"last,omitzero"`
	Items   []changeItem `json:"items"`
	// Removed counts the removals, as two computers may share a name, and
	// Filled those whose items are on it; Gone are the records under
	// Recently deleted that were put on it once.
	Removed int      `json:"removed,omitempty"`
	Filled  int      `json:"filled,omitempty"`
	Gone    []string `json:"gone,omitempty"`
	// Wait says that the synced secrets aren't here yet, as on a computer
	// that recovered the network: the list is filled once they came.
	Wait bool `json:"wait,omitempty"`
	// Came says that it waited. A computer that recovered the network has
	// its secrets from the others, one after the other: what comes after the
	// list was filled is on it too, where it was made before.
	Came bool `json:"came,omitempty"`
}

// who are the computers removed, as said.
func (c *changeList) who() string { return words.And(c.Devices) }

// removals counts the removals the list is of: a list kept before Removed
// was counts its computers.
func (c *changeList) removals() int { return max(c.Removed, len(c.Devices)) }

// changeItem is an item on it, by ID: an item in the vault, or one under
// Recently deleted as goneID names it. Ticked says it is ticked off, By how:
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
	// Items are those on it: the SSH keys first, then those that sign in to
	// servers.
	Items []ChangeItem
	// Ticked are how many are ticked off, of Total.
	Ticked, Total int
}

// ChangeItem is an item on the list: About says who it signs in as, where,
// and when it was ticked off, or what changing it takes. Server says it signs
// in to a server, Key that it is an SSH key, and Gone that it is under
// Recently deleted, so there is nothing here to edit.
type ChangeItem struct {
	ID, Name, About           string
	Server, Key, Ticked, Gone bool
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

// goneID is the ID on the list of the item record, under Recently deleted.
func goneID(record string) string { return "gone:" + record }

// couldRead says whether the computers of the network could read it, here
// now: an item that syncs, or one kept on this computer only, which they may
// have kept a copy of. A note too large to sync never went.
func (a *app) couldRead(it SecretItem) bool {
	kind := (it.Kind == secrets.Password || it.Kind == secrets.Note || it.Kind == secrets.SSHKey) && it.File == ""
	return kind && !a.sync.told[it.ID]
}

// secretsCouldRead starts the list of what the computer called name could
// read, as it is removed, and asks the user to look at it: every item it could
// read, those under Recently deleted too. One removed while the list is there
// adds to it. It is called on the program's goroutine, once the removal
// stands.
func (a *app) secretsCouldRead(name string) { a.secretsCouldReadAs([]string{name}, false) }

// secretsCouldReadAs is secretsCouldRead for all of names, and wait says that the synced secrets
// come here later: the list is filled once they did (secretsCameHere).
func (a *app) secretsCouldReadAs(names []string, wait bool) {
	a.secretsLocalRead()
	// Asked for by hand from here on, not by a question before this one.
	a.sync.showChange = false
	c := a.sync.local.Change
	if c == nil {
		c = &changeList{At: time.Now(), Wait: wait}
		a.sync.local.Change = c
	} else {
		c.Last = time.Now()
		// What was changed since the list began, this one could read in its
		// new value: those changes come off again. One ticked by hand, as
		// not mattering, stays so.
		for i := range c.Items {
			if c.Items[i].Ticked && c.Items[i].By == "edit" {
				c.Items[i] = changeItem{ID: c.Items[i].ID}
			}
		}
	}
	c.Wait, c.Came = c.Wait || wait, c.Came || wait
	c.Removed = c.removals() + 1
	for _, name := range names {
		if !slices.Contains(c.Devices, name) {
			c.Devices = append(c.Devices, name)
		}
	}
	a.secretsChangeFill()
	a.secretsLocalSave()
	a.secretsSyncShown()
	// What was removed, it could read too: listed once Recently deleted is.
	a.recentlyDeleted()
	// The SSH keys first: one takes the most to change (#516).
	n, keys := len(c.Items), 0
	for _, it := range c.Items {
		if at := slices.IndexFunc(a.st.Secrets.Items, func(x SecretItem) bool { return x.ID == it.ID }); at >= 0 && a.st.Secrets.Items[at].Kind == secrets.SSHKey {
			keys++
		}
	}
	what, change := "your passwords, notes and SSH keys", "Change the important ones."
	switch {
	case keys > 0 && n > keys:
		what = "your " + words.Count(keys, "SSH key") + ", and " + words.ManyOf(n-keys, "password or note", "passwords and notes")
	case keys > 0:
		what = "your " + words.Count(keys, "SSH key")
	case n > 0:
		what = "your " + words.ManyOf(n, "password, note or SSH key", "passwords, notes and SSH keys")
	}
	if keys > 0 {
		change = "Replace the SSH keys first: make new ones, and take the old ones off your servers. Then change the important passwords."
	}
	// Only where somebody else may have it: one that only broke reads nothing
	// any more (#475).
	title, could := wordsAnd(names)+" is removed from ", "It could read "
	stolen := "If it was stolen or lost, or you don't know who has it now"
	broke := "If it only broke, and nobody else can have it"
	if len(names) > 1 {
		title, could = wordsAnd(names)+" are removed from ", "They could read "
		stolen = "If one was stolen or lost, or you don't know who has it now"
		broke = "If they only broke, and nobody else can have them"
	}
	q := Ask{Title: title + netName(a.net.info), Yes: "Show", No: "Close", Wide: true,
		Text: could + what + ". " + stolen + ", somebody else may read them too. " + change +
			"\n\n" + broke + ", there is nothing to change: tick All of them are changed in the list." +
			"\n\nSecrets keeps the list until you are done."}
	go func() {
		ans, err := a.ask(a.ctx, q)
		if err != nil || !ans.Yes {
			return
		}
		a.toLoop(a.showSecretsChange)
	}()
}

// secretsHad are the other computers that may open the synced secrets, as the
// program's goroutine knows it, when this one may too: for secretsReadersOf.
func (a *app) secretsHad() []string {
	if !a.sync.stand.Here {
		return nil
	}
	return readersBut(a.sync.stand.Readers, a.net.info.Device)
}

// secretsReadersOf are had and the other computers that m's roster lets open the
// synced secrets now, when it lets this one, me, too: each of them that goes
// could read them all. The roster in the store says it as it is when the change
// starts: what the last look saw, and the roster the page shows, may be from
// before one was given the key. It runs off the program's goroutine, before a
// change that may drop computers: a removal, a hub taken over, a split settled or
// a recovery.
func secretsReadersOf(m *netmember.Member, me string, had []string) []string {
	readers := slices.Clone(had)
	r, err := m.Roster()
	if err != nil {
		log.Printf("network: read who could open the synced secrets before the change: %v", err)
		return readers
	}
	var now []string
	for _, rd := range r.SecretsReaders() {
		now = append(now, rd.Device)
	}
	if slices.Contains(now, me) {
		readers = append(readers, readersBut(now, me)...)
	}
	return slices.Compact(slices.Sorted(slices.Values(readers)))
}

// goneFrom are those of ids that the roster of m names no more, off the
// program's goroutine.
func goneFrom(m *netmember.Member, ids []string) []string {
	r, err := m.Roster()
	if err != nil {
		log.Printf("network: read who is in the network after the change: %v", err)
		return nil
	}
	return slices.DeleteFunc(slices.Clone(ids), func(id string) bool { _, in := r.Device(id); return in })
}

// devicesOf are the IDs of ds.
func devicesOf(ds []network.Device) []string {
	var out []string
	for _, d := range ds {
		out = append(out, d.ID)
	}
	return out
}

// secretsGoneCouldRead starts the list of what those of gone, the computers that
// went out of the network, could read, for each that was among readers: the same
// list and question, however it went.
func (a *app) secretsGoneCouldRead(readers, gone []string) {
	a.secretsGoneCouldReadAs(readers, gone, false)
}

// secretsGoneCouldReadWait is secretsGoneCouldRead on a computer that the synced
// secrets come to after it, as one that recovered the network.
func (a *app) secretsGoneCouldReadWait(readers, gone []string) {
	a.secretsGoneCouldReadAs(readers, gone, true)
}

func (a *app) secretsGoneCouldReadAs(readers, gone []string, wait bool) {
	var read []string
	for _, id := range gone {
		if slices.Contains(readers, id) {
			read = append(read, a.kakelCalled(id))
		}
	}
	if len(read) > 0 {
		log.Printf("network: %s could open the synced passwords, notes and SSH keys before it went: Secrets lists them to change", wordsAnd(read))
		a.secretsCouldReadAs(read, wait)
	}
}

// secretsCameHere fills the list that waited for the synced secrets, once a
// settling after a sync with a hub left nothing waiting.
func (a *app) secretsCameHere() {
	a.secretsLocalRead()
	c := a.sync.local.Change
	if c == nil || !c.Wait || !a.netSynced1() {
		return
	}
	c.Wait = false
	a.secretsChangeFill()
	a.secretsLocalSave()
	a.secretsSyncShown()
}

// showSecretsChange opens Secrets on the list.
func (a *app) showSecretsChange() {
	a.showSecretsPane(func(string) {
		a.sync.showChange = true
		a.secretsSyncShown()
	})
}

// secretsChangeFill puts every item the removed computers could read on the
// list, while the secrets are open: those here, and those under Recently
// deleted, removed before the list began, once it is read. Those on it stay
// as they are.
func (a *app) secretsChangeFill() {
	c := a.sync.local.Change
	if c == nil || !a.st.Secrets.Open || c.Wait {
		return
	}
	on := map[string]bool{}
	for _, ci := range c.Items {
		on[ci.ID] = true
	}
	added := false
	add := func(id string) {
		if !on[id] {
			on[id] = true
			c.Items = append(c.Items, changeItem{ID: id})
			added = true
		}
	}
	last := c.Last
	if last.IsZero() {
		last = c.At
	}
	fill := c.removals() > c.Filled
	for _, it := range a.st.Secrets.Items {
		if a.couldRead(it) && (fill || c.Came && !it.Here && it.Made.Before(last)) {
			add(it.ID)
		}
	}
	if fill {
		c.Filled, added = c.removals(), true
	}
	// Removed before the last computer was: it could read them too.
	for _, d := range a.sync.deleted {
		if d.Gone.Before(last) && !slices.Contains(c.Gone, d.Record) {
			c.Gone = append(c.Gone, d.Record)
			add(goneID(d.Record))
		}
	}
	if added {
		a.secretsLocalSave()
	}
}

// secretsChangeState is the list as the window shows it, nil for none.
func (a *app) secretsChangeState() *SecretsChange {
	a.secretsLocalRead()
	c := a.sync.local.Change
	if c == nil || !a.st.Secrets.Open || c.Wait {
		return nil
	}
	a.secretsChangeFill()
	byID := map[string]SecretItem{}
	for _, it := range a.st.Secrets.Items {
		byID[it.ID] = it
	}
	gone := map[string]DeletedItem{}
	for _, d := range a.sync.deleted {
		gone[goneID(d.Record)] = d
	}
	out := &SecretsChange{Device: c.who()}
	for _, ci := range c.Items {
		it, ok := byID[ci.ID]
		if d, was := gone[ci.ID]; !ok && was {
			it, ok = SecretItem{ID: ci.ID, Name: d.Name}, true
		}
		if !ok {
			// Removed since, or put back under another ID: nobody signs
			// in with it here any more.
			continue
		}
		row := ChangeItem{ID: ci.ID, Name: it.Name, Ticked: ci.Ticked, Server: len(it.Logins) > 0, Key: it.Kind == secrets.SSHKey}
		about := it.User
		if row.Key {
			// Changing one takes a new key, put where this one signs in.
			about, row.Server = sshKeyChange, false
		}
		if _, was := gone[ci.ID]; was {
			about, row.Gone = "Recently deleted", true
		}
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
		// The SSH keys first: changing one takes the most.
		if x.Key != y.Key {
			if x.Key {
				return -1
			}
			return 1
		}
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

// secretsChangePutBack keeps the item record on the list as it is put back,
// now under its own ID, id, ticked or not as it was: the computer removed
// could read it, and it is here again to change.
func (a *app) secretsChangePutBack(record, id string) {
	a.secretsLocalRead()
	c := a.sync.local.Change
	if c == nil {
		return
	}
	i := slices.IndexFunc(c.Items, func(ci changeItem) bool { return ci.ID == goneID(record) })
	if i < 0 {
		return
	}
	if slices.ContainsFunc(c.Items, func(ci changeItem) bool { return ci.ID == id }) {
		c.Items = slices.Delete(c.Items, i, i+1)
	} else {
		c.Items[i].ID = id
	}
	a.secretsLocalSave()
	a.secretsSyncShown()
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
	for _, d := range a.sync.deleted {
		here[goneID(d.Record)] = true
	}
	for _, ci := range c.Items {
		if here[ci.ID] && !ci.Ticked {
			return
		}
	}
	a.sync.local.Change = nil
	a.worked("Every one is ticked off", fmt.Sprintf("Secrets no longer lists what %s could read.", c.who()), "")
}
