package app

import (
	"context"
	"errors"
	"fmt"
	"log"
	"maps"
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
// Secrets lists them until the user is done. Changing one with Edit ticks it
// off, as the user changes it first where it is used, and then here; one that
// doesn't matter is ticked by hand.
//
// Every computer that syncs the secrets has the same list: a record of its
// own, sealed with the secrets key, that holds the records' IDs, the computers
// removed and the ticks, never a name nor a value (network/secretchange.go).
// It only grows: whether a removal is done is worked out each time, from the
// ticks. Each computer keeps its own copy in secrets-sync.json, with its ticks
// not sent yet, and hands it to each settling, which puts it together with the
// others' copies, and with each item that the removed computer could read. So
// a tick made on one shows on the others, and the list stays when the computer
// that removed is lost too. Each computer that hears of a removal, by its news
// or by making it, puts it on its copy, and asks its user about it once.
//
// Where syncing is off, the list is the same thing kept on this computer
// alone: one a kakel kept before lists were synced, its items by their IDs in
// the vault.

// changeList is the list as a kakel kept it before lists were synced: on the
// computer that removed alone, by item ID. It is read, and carried over into
// the list at once (carryChange).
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
	// Elsewhere are how many more, not ticked off, this computer hasn't
	// got: the user's other computers have them.
	Elsewhere int
	// ByHand are how many of those ticked off were ticked by hand, not by
	// Edit: those All of them are changed ticks on again.
	ByHand int
}

// ChangeItem is an item on the list: ID is its own, or goneID of its record
// under Recently deleted, About says who it signs in as, where, and when it
// was ticked off, or what changing it takes. Server says it signs in to a
// server, Key that it is an SSH key, and Gone that it is under Recently
// deleted, so there is nothing here to edit.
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
	// TickAllSecretChanges ticks off every item this computer shows, or,
	// Off, ticks on again those of them ticked by hand.
	TickAllSecretChanges struct{ Off bool }
	// ShowSecretsChange opens Secrets on the list.
	ShowSecretsChange struct{}
)

// goneID is the ID on the list of the item record, under Recently deleted.
func goneID(record string) string { return "gone:" + record }

// removedKakel is a computer removed, by its device ID, "" where only its name
// is known, and its name.
type removedKakel struct{ ID, Name string }

// changeKey is how the list tells k from other computers removed.
func (k removedKakel) changeKey() string {
	return network.ChangeRemoved{Device: k.ID, Name: k.Name}.Key()
}

// changeSet is the list as this computer knows it, of the network it is in:
// each network has a list of its own, as the file goes by the vault, and the
// vault may go from one network to another.
func (a *app) changeSet() network.SecretChange {
	a.secretsLocalRead()
	return a.sync.local.Lists[a.net.info.Network]
}

// setChange keeps c as the list this computer knows, of the network it is in:
// not saved yet.
func (a *app) setChange(c network.SecretChange) {
	c = c.Tidy()
	net := a.net.info.Network
	if c.Empty() {
		delete(a.sync.local.Lists, net)
		return
	}
	if a.sync.local.Lists == nil {
		a.sync.local.Lists = map[string]network.SecretChange{}
	}
	a.sync.local.Lists[net] = c
}

// changeGone reports whether the record id is gone for good, as the last
// settling found: nothing is left to change.
func (a *app) changeGone(id string) bool { return slices.Contains(a.sync.listGone, id) }

// changeOpen are the removals on the list that aren't done, nil for none:
// where syncing is on here, also each that no settling put together with the
// others' copies yet, as this computer may lack items the others have.
func (a *app) changeOpen() []network.ChangeRemoved {
	a.carryChange()
	c := a.changeSet()
	out := c.Undone(a.changeGone)
	if a.sync.stand.Here {
		for _, r := range c.Open() {
			if !a.changeSettled(r.Key()) && !slices.ContainsFunc(out, func(o network.ChangeRemoved) bool { return o.Key() == r.Key() }) {
				out = append(out, r)
			}
		}
	}
	return out
}

// changeSettled reports whether a settling put the removal key together with
// the others' copies.
func (a *app) changeSettled(key string) bool { return slices.Contains(a.sync.local.Settled, key) }

// secretsCouldReadAs puts the computers gone on the list, and asks the user to
// look at it, once: every item they could read, those under Recently deleted
// too. One on it already isn't put on again. It is called on the program's
// goroutine, once the removal stands.
func (a *app) secretsCouldReadAs(gone []removedKakel) {
	a.carryChange()
	// Asked for by hand from here on, not by a question before this one.
	a.sync.showChange = false
	c := a.changeSet()
	now := time.Now().UnixMilli()
	var add network.SecretChange
	for _, k := range gone {
		if _, ok := c.Removal(k.changeKey()); ok {
			continue
		}
		add.Removed = append(add.Removed, network.ChangeRemoved{Device: k.ID, Name: k.Name, At: now})
	}
	if len(add.Removed) == 0 {
		a.remindChange()
		return
	}
	a.setChange(network.JoinChange(c, add))
	a.secretsLocalSave()
	a.secretsSyncShown()
	// What was removed, it could read too: listed once Recently deleted is.
	a.recentlyDeleted()
	a.remindChange()
	// What it could read the next settling finds, and the others get it.
	a.secretsLook()
}

// reminder is a question about the list, open now: of the removals keys.
// dropped says it was taken back, as those are done.
type reminder struct {
	keys    []string
	cancel  context.CancelFunc
	dropped bool
}

// remindChange asks the user about the removals on the list that aren't done
// and that this computer didn't ask about yet: once on each computer, and not
// again once the user saw it, here or by opening the list.
func (a *app) remindChange() {
	open := a.changeOpen()
	var names, keys []string
	for _, r := range network.ByWhen(open) {
		if slices.Contains(a.sync.local.Seen, r.Key()) || a.sync.reminding[r.Key()] != nil ||
			a.sync.stand.Here && !a.changeSettled(r.Key()) {
			// Asked once a settling says what it could read here.
			continue
		}
		names, keys = append(names, a.cmpName(r)), append(keys, r.Key())
	}
	if len(keys) == 0 {
		return
	}
	n, keyN, elsewhere := 0, 0, 0
	if st := a.secretsChangeState(); st != nil {
		n, elsewhere = st.Total, st.Elsewhere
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
	q := Ask{Title: title + netName(a.net.info), Yes: "Show", No: "Close", Wide: true}
	text := could + what + ". " + stolen + ", somebody else may read them too. " + change
	switch {
	case n > 0:
		text += "\n\n" + broke + ", there is nothing to change: tick All of them are changed in the list."
		if elsewhere > 0 {
			text += " " + words.ManyOf(elsewhere, "more is", "more are") + " on your other computers: tick those off there."
		}
		text += "\n\nSecrets keeps the list until you are done, on each of your computers that has them."
	default:
		// This computer has none of them, or doesn't know which yet:
		// there is no list here to show.
		q.Yes, q.No = "OK", ""
		text += "\n\n" + broke + ", there is nothing to change." +
			"\n\nSecrets lists them on each of your computers that has them, until you are done."
	}
	q.Text = text
	ctx, cancel := context.WithCancel(a.ctx)
	rm := &reminder{keys: keys, cancel: cancel}
	if a.sync.reminding == nil {
		a.sync.reminding = map[string]*reminder{}
	}
	for _, k := range keys {
		a.sync.reminding[k] = rm
	}
	go func() {
		ans, err := a.ask(ctx, q)
		a.toLoop(func() {
			cancel()
			for _, k := range keys {
				if a.sync.reminding[k] == rm {
					delete(a.sync.reminding, k)
				}
			}
			if err != nil && !errors.Is(err, errDeclined) && !rm.dropped {
				// kakel ends: asked again as it starts.
				return
			}
			a.changeSeen(keys...)
			if ans.Yes && q.No != "" {
				a.showSecretsChange()
			}
		})
	}()
}

// dropDoneAsks takes back each question about the list whose removals are
// all done now, here or on another computer: from the window, and from the
// questions waiting for one, as under kakel -serve.
func (a *app) dropDoneAsks() {
	if len(a.sync.reminding) == 0 {
		return
	}
	open := map[string]bool{}
	for _, r := range a.changeOpen() {
		open[r.Key()] = true
	}
	for _, rm := range a.sync.reminding {
		if rm.dropped || slices.ContainsFunc(rm.keys, func(k string) bool { return open[k] }) {
			continue
		}
		rm.dropped = true
		rm.cancel()
	}
}

// cmpName is what the computer removed r is called: with no name, one
// removed before what this computer's roster versions go back to is "a
// computer removed earlier", as no ID of it says anything here.
func (a *app) cmpName(r network.ChangeRemoved) string {
	switch {
	case r.Name != "":
		return r.Name
	case slices.Contains(a.sync.listEarlier, r.Key()):
		return "a computer removed earlier"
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

// changeHas reports whether the computer id is on the list, by its device ID:
// a list kept before named its computers by name alone, and another computer
// may have had that name, so no name hides one.
func (a *app) changeHas(id string) bool {
	_, ok := a.changeSet().Removal(id)
	return ok
}

// secretsListCame takes what a settling found of the list, on the program's
// goroutine: the others' copies with this one's, the record of each item, and
// which are gone for good. What changed here goes to the others at the next
// settling.
func (a *app) secretsListCame(rep netmember.SecretsReport) {
	a.carryChange()
	s := &a.sync
	s.records = rep.Records
	s.listGone, s.listUnknown, s.listEarlier = rep.List.Gone, rep.List.Unknown, rep.List.Earlier
	was := a.changeSet()
	c := was
	if rep.List.List != nil {
		c = network.JoinChange(c.Sent(s.handed, *rep.List.List), *rep.List.List)
	}
	a.setChange(c)
	a.rekeyChange()
	a.editsCame()
	now := a.changeSet()
	settled := false
	if rep.List.List != nil && !rep.List.Waits {
		for _, r := range rep.List.List.Removed {
			if !a.changeSettled(r.Key()) {
				s.local.Settled, settled = append(s.local.Settled, r.Key()), true
			}
		}
	}
	if !now.Same(was) || settled {
		a.secretsLocalSave()
	}
	if rep.List.List == nil && !now.Synced().Empty() || rep.List.List != nil && !now.Synced().Same(rep.List.List.Synced()) {
		// The others get what changed here.
		defer a.secretsLook()
	}
	if rep.List.TooLarge && !s.toldTooLarge {
		s.toldTooLarge = true
		a.secretNotice(NoticeFailed, "The list of what a removed computer could read is too long to sync",
			"What you tick off here stays on this computer. Tick it off on your other computers too.",
			"secrets: the list of what a removed computer could read is too long to sync")
	} else if !rep.List.TooLarge {
		s.toldTooLarge = false
	}
	a.remindChange()
	a.dropDoneAsks()
}

// rekeyChange gives the items on the list kept on this computer alone, by
// their IDs in the vault, their records, once a settling says them.
func (a *app) rekeyChange() {
	c := a.changeSet()
	for item, rec := range a.sync.records {
		if _, ok := c.Item(item); ok {
			c.Rekey(item, rec)
		}
	}
	a.setChange(c)
}

// carryChange carries a list kept before lists were synced over: its
// computers by name, its items by their records where they are known, and
// else by their IDs in the vault. What was ticked stays ticked, and the
// computers on it aren't asked about again.
func (a *app) carryChange() {
	a.secretsLocalRead()
	s := &a.sync
	old := s.local.Change
	if old == nil {
		return
	}
	s.local.Change = nil
	at, last := old.At.UnixMilli(), old.Last.UnixMilli()
	if old.Last.IsZero() {
		last = at
	}
	var c network.SecretChange
	var keys []string
	for i, name := range old.Devices {
		r := network.ChangeRemoved{Name: name, At: last}
		if i == 0 {
			r.At = at
		}
		c.Removed = append(c.Removed, r)
		keys = append(keys, r.Key())
	}
	if len(keys) == 0 {
		a.secretsLocalSave()
		return
	}
	for _, ci := range old.Items {
		id, ok := strings.CutPrefix(ci.ID, "gone:")
		if !ok {
			if rec := s.records[ci.ID]; rec != "" {
				id = rec
			}
		}
		c.Items = append(c.Items, network.ChangeItem{ID: id, Also: keys})
	}
	c = c.Tidy()
	for _, ci := range old.Items {
		if !ci.Ticked {
			continue
		}
		id, ok := strings.CutPrefix(ci.ID, "gone:")
		if !ok {
			if rec := s.records[ci.ID]; rec != "" {
				id = rec
			}
		}
		c.SetTick(id, true, ci.By == "edit", ci.At.Unix(), keys)
	}
	a.setChange(network.JoinChange(a.changeSet(), c))
	for _, k := range keys {
		if !slices.Contains(s.local.Seen, k) {
			s.local.Seen = append(s.local.Seen, k)
		}
	}
	a.secretsLocalSave()
	log.Printf("secrets: the list of what a removed computer could read is carried over")
}

// showSecretsChange opens Secrets on the list.
func (a *app) showSecretsChange() {
	a.showSecretsPane(func(string) {
		a.sync.showChange = true
		a.secretsSyncShown()
	})
}

// changeKeyOf is the ID on the list of the item, or row, id: its record's, an
// item's kept on this computer alone, or one under Recently deleted (goneID).
// "" where it isn't on the list.
func (a *app) changeKeyOf(id string) string {
	c := a.changeSet()
	if rec, ok := strings.CutPrefix(id, "gone:"); ok {
		id = rec
	} else if rec := a.sync.records[id]; rec != "" {
		if _, ok := c.Item(rec); ok {
			return rec
		}
	}
	if _, ok := c.Item(id); ok {
		return id
	}
	return ""
}

// changeHere are the items here by their IDs on the list: records, and the
// items kept on this computer alone by their own.
func (a *app) changeHere() map[string]SecretItem {
	out := map[string]SecretItem{}
	byID := map[string]SecretItem{}
	for _, it := range a.st.Secrets.Items {
		byID[it.ID] = it
		out[it.ID] = it
	}
	for item, rec := range a.sync.records {
		if it, ok := byID[item]; ok {
			out[rec] = it
		}
	}
	return out
}

// secretsChangeState is the list as the window shows it, nil for none: the
// items on it that are on this computer, and how many more aren't, of the
// removals that aren't done.
func (a *app) secretsChangeState() *SecretsChange {
	open := a.changeOpen()
	if len(open) == 0 || !a.st.Secrets.Open {
		return nil
	}
	c := a.changeSet()
	here := a.changeHere()
	gone := map[string]DeletedItem{}
	for _, d := range a.sync.deleted {
		gone[d.Record] = d
	}
	var names []string
	for _, r := range network.ByWhen(open) {
		names = append(names, a.cmpName(r))
	}
	out := &SecretsChange{Device: words.And(names)}
	for _, ci := range c.Items {
		if !slices.ContainsFunc(open, func(r network.ChangeRemoved) bool { return r.In(ci) }) || a.changeGone(ci.ID) {
			continue
		}
		ticked := ci.Done(open)
		it, ok := here[ci.ID]
		d, was := gone[ci.ID]
		deleted := !ok && was
		if deleted {
			it, ok = SecretItem{ID: goneID(ci.ID), Name: d.Name}, true
		}
		if !ok {
			// Not on this computer: another one has it.
			if !ticked {
				out.Elsewhere++
			}
			continue
		}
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
		case ticked && ci.ByEdit(open) && ci.At > 0:
			about = joinDot(about, "changed "+dayAt(time.Unix(ci.At, 0)))
		case ticked:
			about = joinDot(about, "ticked by you")
		}
		row.About = about
		out.Items = append(out.Items, row)
		out.Total++
		if ticked {
			out.Ticked++
			if !ci.ByEdit(open) {
				out.ByHand++
			}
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

// secretsChangePutBack is called as the item record is put back from
// Recently deleted: it keeps its record, so it is on the list as it was,
// ticked or not.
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

// coversOf are the removals open now that could read the item id: those a
// tick of it is for.
func (a *app) coversOf(id string) []string {
	it, ok := a.changeSet().Item(id)
	if !ok {
		return nil
	}
	return coversIn(a.changeOpen(), it)
}

// coversIn are those of open that could read it.
func coversIn(open []network.ChangeRemoved, it network.ChangeItem) []string {
	var out []string
	for _, r := range open {
		if r.In(it) {
			out = append(out, r.Key())
		}
	}
	return out
}

// tickSecretChange ticks the row id off the list, or on again, by hand.
func (a *app) tickSecretChange(id string, on bool) {
	if key := a.changeKeyOf(id); key != "" {
		a.secretsChangeTick(key, on, false)
	}
}

// secretsChanged ticks the item id off the list, as it was changed with Edit.
// One whose record isn't known here yet, or isn't on the list yet, waits for
// the next settling, which says it (editsCame).
func (a *app) secretsChanged(id string) {
	if len(a.changeOpen()) == 0 {
		return
	}
	if key := a.changeKeyOf(id); key != "" {
		a.secretsChangeTick(key, true, true)
		return
	}
	// Kept on the disk: kakel may end before the settling.
	if a.sync.local.Edited == nil {
		a.sync.local.Edited = map[string]int64{}
	}
	a.sync.local.Edited[id] = time.Now().Unix()
	a.secretsLocalSave()
}

// secretsPutBackOnList takes the tick of the item id back, as an earlier
// value of it was put back from History: it may be one a computer removed
// could read. It reports whether it was ticked.
func (a *app) secretsPutBackOnList(id string) bool {
	key := a.changeKeyOf(id)
	open := a.changeOpen()
	it, ok := a.changeSet().Item(key)
	if key == "" || !ok || !slices.ContainsFunc(open, func(r network.ChangeRemoved) bool { return r.In(it) && it.Covered(r) }) {
		return false
	}
	a.secretsChangeTick(key, false, false)
	return true
}

// editsCame ticks off the items changed with Edit before a settling said their
// records, now that one did.
func (a *app) editsCame() {
	for id, at := range a.sync.local.Edited {
		if a.sync.records[id] == "" {
			continue
		}
		delete(a.sync.local.Edited, id)
		key := a.changeKeyOf(id)
		if key == "" {
			continue
		}
		c := a.changeSet()
		c.SetTick(key, true, true, at, a.coversOf(key))
		a.setChange(c)
	}
}

// secretsChangeTick ticks the item of the ID key on the list, on or off, by
// Edit where edit says so: for each removal open now that could read it. The
// others get the tick at the next settling.
func (a *app) secretsChangeTick(key string, on, edit bool) {
	covers := a.coversOf(key)
	if on && len(covers) == 0 {
		return
	}
	wasOpen := len(a.changeOpen()) > 0
	who := a.changeWho()
	c := a.changeSet()
	c.SetTick(key, on, edit, time.Now().Unix(), covers)
	a.setChange(c)
	a.secretsLocalSave()
	a.changeDone(wasOpen, who)
	a.secretsLook()
}

// tickAllSecretChanges ticks off each item this computer shows, in one pass
// over the list: those it hasn't got are ticked off on the computers that have
// them. Off, it ticks on again those it shows that were ticked by hand, not
// by Edit, which changed them.
func (a *app) tickAllSecretChanges(off bool) {
	st := a.secretsChangeState()
	if st == nil {
		return
	}
	who := a.changeWho()
	open := a.changeOpen()
	c := a.changeSet()
	now := time.Now().Unix()
	// Each item for the removals that could read it: those alike in one go.
	byCovers := map[string][]string{}
	covers := map[string][]string{}
	for _, row := range st.Items {
		key := a.changeKeyOf(row.ID)
		it, ok := c.Item(key)
		if key == "" || !ok || row.Ticked == !off || off && it.ByEdit(open) {
			continue
		}
		cov := coversIn(open, it)
		k := strings.Join(cov, ",")
		byCovers[k], covers[k] = append(byCovers[k], key), cov
	}
	for _, k := range slices.Sorted(maps.Keys(byCovers)) {
		c.SetTicks(byCovers[k], !off, false, now, covers[k])
	}
	a.setChange(c)
	a.secretsLocalSave()
	a.secretsLook()
	if off {
		return
	}
	if !a.changeDone(true, who) {
		left := a.secretsChangeElsewhere()
		a.worked("Every one here is ticked off",
			words.ManyOf(left, "more is", "more are")+fmt.Sprintf(" on your other computers: %s there.", tickThem(left)), "")
	}
}

// tickThem asks the user to tick n off.
func tickThem(n int) string {
	if n == 1 {
		return "tick it off"
	}
	return "tick them off"
}

// secretsChangeElsewhere is how many items on the list, not ticked off, this
// computer hasn't got.
func (a *app) secretsChangeElsewhere() int {
	open := a.changeOpen()
	here := a.changeHere()
	gone := map[string]bool{}
	for _, d := range a.sync.deleted {
		gone[d.Record] = true
	}
	n := 0
	for _, it := range a.changeSet().Items {
		if _, ok := here[it.ID]; !ok && !gone[it.ID] && !a.changeGone(it.ID) && !it.Done(open) &&
			slices.ContainsFunc(open, func(r network.ChangeRemoved) bool { return r.In(it) }) {
			n++
		}
	}
	return n
}

// changeDone says so where the list, open before as wasOpen says, is done
// now, of the computers who; and reports whether it is.
func (a *app) changeDone(wasOpen bool, who string) bool {
	if len(a.changeOpen()) > 0 {
		return false
	}
	a.dropDoneAsks()
	if wasOpen {
		a.worked("Every one is ticked off", fmt.Sprintf("Secrets no longer lists what %s could read.", who), "")
	}
	return true
}

// changeWho says who is on the list.
func (a *app) changeWho() string {
	var names []string
	for _, r := range network.ByWhen(a.changeOpen()) {
		names = append(names, a.cmpName(r))
	}
	return words.And(names)
}
