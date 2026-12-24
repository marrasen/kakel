package app

import (
	"errors"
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
// (#474, #577). It could read them all, and may be in a thief's hands: so
// Secrets keeps the list of them until the user is done. Changing one with
// Edit ticks it off, as the user changes it first where it is used, and then
// here; one that doesn't matter is ticked by hand.
//
// Every computer that syncs the secrets has the same list: it is a record of
// its own, sealed with the secrets key, that holds the records' IDs and the
// ticks, never a name nor a value (network/secretchange.go). Each computer
// keeps its own copy in secrets-sync.json, with its ticks not sent yet, and
// hands it to each settling, which joins it with the others' copies. So a tick
// made on one shows on the others, and the list stays when the computer that
// removed is lost too. Each computer that hears of a removal, by its news or by
// making it, puts it on its copy; and each asks its user about it once.

// changeList is the list as a kakel kept it before lists were synced: on the
// computer that removed alone, by item ID. It is read, and carried over into
// the synced list at the first look with the secrets open (carryChange).
type changeList struct {
	Devices []string     `json:"devices"`
	At      time.Time    `json:"at"`
	Last    time.Time    `json:"last,omitzero"`
	Items   []changeItem `json:"items"`
	Removed int          `json:"removed,omitempty"`
	Filled  int          `json:"filled,omitempty"`
	Gone    []string     `json:"gone,omitempty"`
	Wait    bool         `json:"wait,omitempty"`
	Came    bool         `json:"came,omitempty"`
}

// changeItem is an item on a list kept before, by its ID in the vault, or
// goneID of its record. By is "edit" or "you".
type changeItem struct {
	ID     string    `json:"id"`
	Ticked bool      `json:"ticked,omitempty"`
	By     string    `json:"by,omitempty"`
	At     time.Time `json:"at,omitzero"`
}

// SecretsChange is the list, as the window shows it.
type SecretsChange struct {
	// Device is the computers removed.
	Device string
	// Items are those on it that are on this computer: the SSH keys first,
	// then those that sign in to servers.
	Items []ChangeItem
	// Ticked are how many are ticked off, of Total.
	Ticked, Total int
}

// ChangeItem is an item on the list: ID is its own, or goneID of its record
// under Recently deleted, About says who it
// signs in as, where, and when it was ticked off, or what changing it takes.
// Server says it signs in to a server, Key that it is an SSH key, and Gone that
// it is under Recently deleted, so there is nothing here to edit.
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
	// TickAllSecretChanges ticks every item off: the list ends, on all.
	TickAllSecretChanges struct{}
	// ShowSecretsChange opens Secrets on the list.
	ShowSecretsChange struct{}
)

// goneID is the ID on the list of the item record, under Recently deleted.
func goneID(record string) string { return "gone:" + record }

// recordOfRow is the record of the row id of the list: an item's, or one
// under Recently deleted (goneID).
func (a *app) recordOfRow(id string) string {
	if rec, ok := strings.CutPrefix(id, "gone:"); ok {
		return rec
	}
	return a.sync.records[id]
}

// removedKakel is a computer removed, by its device ID, "" where only its name
// is known, and its name.
type removedKakel struct{ ID, Name string }

// changeKey is how the list tells k from other computers removed.
func (k removedKakel) changeKey() string {
	return network.ChangeRemoved{Device: k.ID, Name: k.Name}.Key()
}

// changeOpen is the list open now, nil for none.
func (a *app) changeOpen() *network.ChangeList {
	a.secretsLocalRead()
	if c := a.sync.local.List; c != nil {
		return c.List
	}
	return nil
}

// secretsCouldRead starts the list of what the computer called name could
// read, as it is removed, where only its name is known.
func (a *app) secretsCouldRead(name string) { a.secretsCouldReadAs([]removedKakel{{Name: name}}) }

// secretsCouldReadAs puts the computers gone on the list, beginning one where
// there is none, and asks the user to look at it, once: every item they could
// read, those under Recently deleted too. One on the list already, or on one
// that ended, isn't put on again. It is called on the program's goroutine, once
// the removal stands.
func (a *app) secretsCouldReadAs(gone []removedKakel) {
	a.secretsLocalRead()
	// Asked for by hand from here on, not by a question before this one.
	a.sync.showChange = false
	c := network.SecretChange{}
	if a.sync.local.List != nil {
		c = *a.sync.local.List
	}
	l := c.List
	if l == nil {
		l = &network.ChangeList{ID: network.NewSecretID()}
	} else {
		cp := *l
		l = &cp
	}
	now := time.Now().UnixMilli()
	added := false
	for _, k := range gone {
		key := k.changeKey()
		if slices.Contains(c.Past, key) || slices.ContainsFunc(l.Removed, func(r network.ChangeRemoved) bool { return r.Key() == key }) {
			continue
		}
		l.Removed = append(slices.Clone(l.Removed), network.ChangeRemoved{Device: k.ID, Name: k.Name, At: now, Filled: true})
		added = true
	}
	if !added {
		a.remindChange()
		return
	}
	c.List = l
	c = c.Tidy()
	a.sync.local.List = &c
	a.secretsChangeFill()
	a.secretsLocalSave()
	a.secretsSyncShown()
	// What was removed, it could read too: listed once Recently deleted is.
	a.recentlyDeleted()
	a.remindChange()
	// The others get it with the next settling.
	a.secretsLook()
}

// remindChange asks the user about the computers on the list that this one
// didn't ask about yet: once on each computer, and not again once the user
// saw it, here or by opening the list.
func (a *app) remindChange() {
	l := a.changeOpen()
	if l == nil {
		return
	}
	var names, keys []string
	for _, r := range l.Removed {
		if slices.Contains(a.sync.local.Seen, r.Key()) || a.sync.reminding[r.Key()] {
			continue
		}
		names, keys = append(names, cmpName(r)), append(keys, r.Key())
	}
	if len(keys) == 0 {
		return
	}
	if a.sync.reminding == nil {
		a.sync.reminding = map[string]bool{}
	}
	for _, k := range keys {
		a.sync.reminding[k] = true
	}
	n, keyN := 0, 0
	if st := a.secretsChangeState(); st != nil {
		n = st.Total
		for _, it := range st.Items {
			if it.Key {
				keyN++
			}
		}
	}
	what, change := "your passwords, notes and SSH keys", "Change the important ones."
	switch {
	case keyN > 0 && n > keyN:
		what = "your " + words.Count(keyN, "SSH key") + ", and " + words.ManyOf(n-keyN, "password or note", "passwords and notes")
	case keyN > 0:
		what = "your " + words.Count(keyN, "SSH key")
	case n > 0:
		what = "your " + words.ManyOf(n, "password, note or SSH key", "passwords, notes and SSH keys")
	}
	if keyN > 0 {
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
			"\n\nSecrets keeps the list until you are done, on each of your computers that has them."}
	go func() {
		ans, err := a.ask(a.ctx, q)
		a.toLoop(func() {
			for _, k := range keys {
				delete(a.sync.reminding, k)
			}
			if err != nil && !errors.Is(err, errDeclined) {
				// kakel ends: asked again as it starts.
				return
			}
			a.changeSeen(keys...)
			if ans.Yes {
				a.showSecretsChange()
			}
		})
	}()
}

// cmpName is what the computer removed r is called.
func cmpName(r network.ChangeRemoved) string {
	if r.Name != "" {
		return r.Name
	}
	return netmember.Nameless(r.Device)
}

// changeSeen notes that the user saw the computers keys on the list: none of
// them is asked about here again.
func (a *app) changeSeen(keys ...string) {
	a.secretsLocalRead()
	l := &a.sync.local
	n := len(l.Seen)
	for _, k := range keys {
		if !slices.Contains(l.Seen, k) {
			l.Seen = append(l.Seen, k)
		}
	}
	if len(l.Seen) != n {
		a.secretsLocalSave()
	}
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
	r, err := m.Roster()
	if err != nil {
		log.Printf("network: read who could open the synced secrets before the change: %v", err)
		return slices.Clone(had)
	}
	return goneWatchOf(r, me, had).Readers
}

// devicesOf are the IDs of ds.
func devicesOf(ds []network.Device) []string {
	var out []string
	for _, d := range ds {
		out = append(out, d.ID)
	}
	return out
}

// secretsGoneCouldRead puts those of gone, the computers that went out of the
// network, that were among readers on the list: the same list and question,
// however it went.
func (a *app) secretsGoneCouldRead(readers, gone []string) {
	var read []removedKakel
	for _, id := range gone {
		if slices.Contains(readers, id) {
			read = append(read, removedKakel{ID: id, Name: a.kakelCalled(id)})
		}
	}
	if len(read) > 0 {
		var names []string
		for _, k := range read {
			names = append(names, k.Name)
		}
		log.Printf("network: %s could open the synced passwords, notes and SSH keys before it went: Secrets lists them to change", wordsAnd(names))
		a.secretsCouldReadAs(read)
	}
}

// secretsRemovedNews puts the computer d on the list, as the news says it was
// removed from the network: where it could open the synced secrets in was, and
// so could this one, and it didn't leave by itself. So each computer that syncs
// them has it, also where the one that removed it is lost before it sent the
// list.
func (a *app) secretsRemovedNews(was *network.Roster, n netmember.News) {
	if was == nil || n.By == n.Device.ID || n.Device.ID == a.net.info.Device {
		return
	}
	var readers []string
	for _, rd := range was.SecretsReaders() {
		readers = append(readers, rd.Device)
	}
	if !slices.Contains(readers, a.net.info.Device) || !slices.Contains(readers, n.Device.ID) {
		return
	}
	a.secretsGoneCouldRead(readers, []string{n.Device.ID})
}

// changeHas reports whether the computer id is on the list, or on one that
// ended: by its ID, and by its name where a list kept before named it so.
func (a *app) changeHas(id string) bool {
	a.secretsLocalRead()
	name := a.kakelCalled(id)
	if old := a.sync.local.Change; old != nil && slices.Contains(old.Devices, name) {
		return true
	}
	c := a.sync.local.List
	if c == nil {
		return false
	}
	keys := slices.Clone(c.Past)
	if c.List != nil {
		for _, r := range c.List.Removed {
			keys = append(keys, r.Key())
		}
	}
	return slices.Contains(keys, id) || slices.Contains(keys, removedKakel{Name: name}.changeKey())
}

// secretsListCame takes what a settling found of the list, on the program's
// goroutine: the others' copies joined with this one's, the record of each
// item, and which are gone for good. A list kept before is carried over, the
// items the computers removed could read are put on it, and one that is done
// ends. What changed here goes to the others at the next settling.
func (a *app) secretsListCame(rep netmember.SecretsReport) {
	a.secretsLocalRead()
	s := &a.sync
	s.records = rep.Records
	s.listGone, s.listUnknown = rep.List.Gone, rep.List.Unknown
	was := network.SecretChange{}
	if s.local.List != nil {
		was = *s.local.List
	}
	c := was
	if rep.List.List != nil {
		c = network.JoinChange(c, *rep.List.List)
	}
	if c.List != nil || len(c.Ended) > 0 {
		s.local.List = &c
	}
	a.carryChange()
	a.secretsChangeFill()
	a.editsCame()
	a.secretsChangeEnd()
	now := network.SecretChange{}
	if s.local.List != nil {
		now = *s.local.List
	}
	if !network.SameChange(network.NewChangeVersion(now, "-", "", 1), network.NewChangeVersion(was, "-", "", 1)) {
		a.secretsLocalSave()
	}
	if rep.List.List == nil || !network.SameChange(network.NewChangeVersion(now, "-", "", 1), network.NewChangeVersion(*rep.List.List, "-", "", 1)) {
		if now.List != nil || len(now.Ended) > 0 {
			// The others get what changed here.
			defer a.secretsLook()
		}
	}
	a.remindChange()
}

// carryChange carries a list kept before lists were synced over into the
// synced one, once the record of each item is known: what was ticked stays
// ticked, and the computers on it aren't asked about again.
func (a *app) carryChange() {
	s := &a.sync
	old := s.local.Change
	if old == nil || s.records == nil {
		return
	}
	l := &network.ChangeList{ID: network.NewSecretID()}
	at, last := old.At.UnixMilli(), old.Last.UnixMilli()
	if old.Last.IsZero() {
		last = at
	}
	var keys []string
	for i, name := range old.Devices {
		r := network.ChangeRemoved{Name: name, At: last, Filled: true}
		if i == 0 {
			r.At = at
		}
		// Its ID, where one kakel the network heard of has that name.
		var ids []string
		for id, n := range a.net.gone {
			if n == name {
				ids = append(ids, id)
			}
		}
		if len(ids) == 1 {
			r.Device = ids[0]
		}
		l.Removed = append(l.Removed, r)
		keys = append(keys, r.Key())
	}
	if len(l.Removed) == 0 {
		s.local.Change = nil
		return
	}
	for _, ci := range old.Items {
		rec, ok := strings.CutPrefix(ci.ID, "gone:")
		if !ok {
			rec = s.records[ci.ID]
		}
		if rec == "" {
			continue
		}
		l.Items = append(l.Items, rec)
		if ci.Ticked {
			l.SetTick(rec, true, ci.By == "edit", ci.At.UnixMilli())
		}
	}
	c := network.SecretChange{}
	if s.local.List != nil {
		c = *s.local.List
	}
	c = network.JoinChange(c, network.SecretChange{List: l})
	s.local.List, s.local.Change = &c, nil
	for _, k := range keys {
		if !slices.Contains(s.local.Seen, k) {
			s.local.Seen = append(s.local.Seen, k)
		}
	}
	log.Printf("secrets: the list of what a removed computer could read is carried over, to sync with the others")
}

// showSecretsChange opens Secrets on the list.
func (a *app) showSecretsChange() {
	a.showSecretsPane(func(string) {
		a.sync.showChange = true
		a.secretsSyncShown()
	})
}

// changeSyncs reports whether an item of kind syncs.
func changeSyncs(it SecretItem) bool {
	return (it.Kind == secrets.Password || it.Kind == secrets.Note || it.Kind == secrets.SSHKey) && it.File == ""
}

// secretsChangeFill puts on the list every item the computers removed could
// read, while the secrets are open and the record of each item is known: each
// synced record whose item was made by the time the last of them was removed, and
// each under Recently deleted removed by then. Those on it stay. So a
// computer whose secrets came only after the removal, as one that recovered
// the network, puts each on it as it comes. It reports whether it added any.
func (a *app) secretsChangeFill() bool {
	c := a.sync.local.List
	if c == nil || c.List == nil || !a.st.Secrets.Open || a.sync.records == nil {
		return false
	}
	var last int64
	for _, r := range c.List.Removed {
		last = max(last, r.At)
	}
	on := map[string]bool{}
	for _, id := range c.List.Items {
		on[id] = true
	}
	var add []string
	for _, it := range a.st.Secrets.Items {
		rec := a.sync.records[it.ID]
		if rec != "" && !on[rec] && changeSyncs(it) && (it.Made.IsZero() || it.Made.UnixMilli() <= last) {
			on[rec] = true
			add = append(add, rec)
		}
	}
	for _, d := range a.sync.deleted {
		if !on[d.Record] && d.Gone.UnixMilli() <= last {
			on[d.Record] = true
			add = append(add, d.Record)
		}
	}
	if len(add) == 0 {
		return false
	}
	l := *c.List
	l.Items = slices.Concat(l.Items, add)
	next := network.SecretChange{Ended: c.Ended, Past: c.Past, List: &l}
	next = next.Tidy()
	a.sync.local.List = &next
	return true
}

// itemsByRecord are the items here by their records' IDs.
func (a *app) itemsByRecord() map[string]SecretItem {
	byID := map[string]SecretItem{}
	for _, it := range a.st.Secrets.Items {
		byID[it.ID] = it
	}
	out := map[string]SecretItem{}
	for item, rec := range a.sync.records {
		if it, ok := byID[item]; ok {
			out[rec] = it
		}
	}
	return out
}

// secretsChangeState is the list as the window shows it, nil for none: the
// items on it that are on this computer, so what it counts is true here.
func (a *app) secretsChangeState() *SecretsChange {
	a.secretsLocalRead()
	if a.sync.local.List == nil || a.sync.local.List.List == nil || !a.st.Secrets.Open || a.sync.records == nil {
		return nil
	}
	if a.secretsChangeFill() {
		a.secretsLocalSave()
	}
	l := a.sync.local.List.List
	here := a.itemsByRecord()
	gone := map[string]DeletedItem{}
	for _, d := range a.sync.deleted {
		gone[d.Record] = d
	}
	var names []string
	for _, r := range l.Removed {
		names = append(names, cmpName(r))
	}
	out := &SecretsChange{Device: words.And(names)}
	for _, rec := range l.Items {
		it, ok := here[rec]
		d, was := gone[rec]
		deleted := !ok && was
		if deleted {
			it, ok = SecretItem{ID: goneID(rec), Name: d.Name}, true
		}
		if !ok {
			// Gone for good, or not on this computer: nobody signs in with
			// it here.
			continue
		}
		t, _ := l.Tick(rec)
		ticked := l.Ticked(rec)
		row := ChangeItem{ID: it.ID, Name: it.Name, Ticked: ticked, Server: len(it.Logins) > 0, Key: it.Kind == secrets.SSHKey}
		about := it.User
		if row.Key {
			// Changing one takes a new key, put where this one signs in.
			about, row.Server = sshKeyChange, false
		}
		if deleted {
			about, row.Gone, row.Server = "Recently deleted", true, false
		}
		if row.Server {
			host := it.Logins[0]
			if at := strings.LastIndex(host, "@"); at >= 0 {
				host = host[at+1:]
			}
			about = strings.TrimSpace(it.User + " on " + host)
		}
		switch {
		case ticked && t.Edit:
			about = joinDot(about, "changed "+dayAt(time.UnixMilli(t.At)))
		case ticked:
			about = joinDot(about, "ticked by you")
		}
		row.About = about
		out.Items = append(out.Items, row)
		out.Total++
		if ticked {
			out.Ticked++
		}
	}
	if out.Total == 0 {
		// None of them is on this computer: there is nothing to do here.
		return nil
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

// secretsChangePutBack is called as the item record is put back: it keeps its
// record, so it is on the list as it was, ticked or not.
func (a *app) secretsChangePutBack(record, id string) {
	if a.sync.records != nil {
		a.sync.records[id] = record
	}
	a.secretsSyncShown()
}

// joinDot is a and b, with a dot between where both say something.
func joinDot(a, b string) string {
	if a == "" {
		return b
	}
	return a + " · " + b
}

// tickSecretChange ticks the row id off the list, or on again, by hand.
func (a *app) tickSecretChange(id string, on bool) {
	if rec := a.recordOfRow(id); rec != "" {
		a.secretsChangeTick(rec, on, false)
	}
}

// secretsChanged ticks the item id off the list, as it was changed with Edit.
// One whose record isn't known here yet, or isn't on the list yet, waits for
// the next settling, which says it (editsCame).
func (a *app) secretsChanged(id string) {
	if a.changeOpen() == nil {
		return
	}
	a.secretsChangeFill()
	rec := a.recordOfRow(id)
	if c := a.sync.local.List; rec != "" && c.List != nil && slices.Contains(c.List.Items, rec) {
		a.secretsChangeTick(rec, true, true)
		return
	}
	if a.sync.edited == nil {
		a.sync.edited = map[string]int64{}
	}
	a.sync.edited[id] = time.Now().UnixMilli()
}

// editsCame ticks off the items changed with Edit before a settling said their
// records, now that one did.
func (a *app) editsCame() {
	c := a.sync.local.List
	for id, at := range a.sync.edited {
		rec := a.recordOfRow(id)
		if rec == "" {
			continue
		}
		delete(a.sync.edited, id)
		if c == nil || c.List == nil || !slices.Contains(c.List.Items, rec) {
			continue
		}
		l := *c.List
		l.SetTick(rec, true, true, at)
		next := network.SecretChange{Ended: c.Ended, Past: c.Past, List: &l}
		a.sync.local.List, c = &next, &next
	}
}

// secretsChangeTick ticks the item of the record id, on or off, by Edit where
// edit says so; the list ends once all are ticked off. The others get the tick
// at the next settling.
func (a *app) secretsChangeTick(id string, on, edit bool) {
	a.secretsLocalRead()
	c := a.sync.local.List
	if c == nil || c.List == nil || !slices.Contains(c.List.Items, id) {
		return
	}
	if on && !edit && c.List.Ticked(id) {
		return
	}
	l := *c.List
	l.SetTick(id, on, edit, time.Now().UnixMilli())
	next := network.SecretChange{Ended: c.Ended, Past: c.Past, List: &l}
	a.sync.local.List = &next
	a.secretsChangeEnd()
	a.secretsLocalSave()
	a.secretsLook()
}

// tickAllSecretChanges ticks every item off: the list ends, on each computer.
func (a *app) tickAllSecretChanges() {
	a.secretsLocalRead()
	c := a.sync.local.List
	if c == nil || c.List == nil {
		return
	}
	who := a.changeWho()
	next := *c
	next.End()
	a.sync.local.List = &next
	a.secretsLocalSave()
	a.secretsLook()
	a.worked("Every one is ticked off", fmt.Sprintf("Secrets no longer lists what %s could read.", who), "")
}

// changeWho says who is on the list.
func (a *app) changeWho() string {
	l := a.changeOpen()
	if l == nil {
		return ""
	}
	var names []string
	for _, r := range l.Removed {
		names = append(names, cmpName(r))
	}
	return words.And(names)
}

// secretsChangeEnd ends the list once each item on it is ticked off, or gone
// for good: an item that this computer doesn't know yet holds it, as another
// may have it still. It needs the records the last look found.
func (a *app) secretsChangeEnd() {
	c := a.sync.local.List
	if c == nil || c.List == nil || a.sync.records == nil {
		return
	}
	for _, id := range c.List.Items {
		if !c.List.Ticked(id) && !slices.Contains(a.sync.listGone, id) {
			return
		}
	}
	who := a.changeWho()
	next := *c
	next.End()
	a.sync.local.List = &next
	a.worked("Every one is ticked off", fmt.Sprintf("Secrets no longer lists what %s could read.", who), "")
}
