package app

import (
	"bytes"
	"cmp"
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

// Syncing the passwords, notes and SSH keys, in the app (#474;
// review/network-from-nothing-plan.md, "Syncing secrets"). One switch, in
// Secrets and in Settings › Network: Keep passwords, notes and SSH keys the same on my
// laptops and desktops. It is off until the user turns it on. A computer that
// turns it on where another has it on asks, and one that has them says yes,
// always by its user's hand: Refuse is what Enter does there.
//
// The settling (netmember.SettleSecrets) runs off the program's goroutine:
// at each unlock, after each edit, as records come (OnSecretsCame), after
// each sync, and as the roster changes (secretsLook). What it finds is said
// in a line under the switch, and in lines that ask for a look, each with its
// button. No secret, nor its name, is ever logged.

// SecretsSync is how syncing the passwords, notes and SSH keys stands on this computer.
type SecretsSync struct {
	// Shown says the switch is shown: this kakel is a laptop or desktop in a
	// network. On says it is on: this computer syncs them, or asks to.
	Shown, On bool
	// Syncs says this computer is let in: it syncs them now.
	Syncs bool
	// Locked says the secrets are locked, so the switch waits for them.
	Locked bool
	// Busy says what is being done about the switch, "" for nothing.
	Busy string
	// Line says how it stands, and Tone its tone: "good", "busy", "unsure"
	// or "" for neither. Words are the four words to pick on the other
	// computer while this one asks, "" for none.
	Line, Tone, Words string
	// News are lines that ask for a look, each with its button.
	News []SecretsNews
	// Others are the other computers that may open them, by name.
	Others []string
	// Kakels are the other kakels of the network, as Settings › Network
	// lists them under Passwords, notes and SSH keys, while this one syncs.
	Kakels []SecretsKakel
	// Count is how many passwords, notes and SSH keys sync.
	Count int
	// Twice are the items kept twice, both of each two, by ID: the list
	// shows only these after Show.
	Twice []string
	// Deleted is Recently deleted, as last listed, and Listed counts the
	// listings, so the page knows when one came.
	Deleted []DeletedItem
	Listed  uint64
	// Change is what a computer removed could read, to change, nil when
	// there is none. ShowChange asks the window to show it, until it says it
	// does (SecretsNewsSeen): the pane may only open now, or the list be made
	// a moment later.
	Change     *SecretsChange
	ShowChange bool
}

// SecretsNews is a line that asks for a look: Kind says which, Text what it
// says, and Button its button.
type SecretsNews struct {
	Kind, Text, Button string
}

// The kinds of SecretsNews.
const (
	// NewsTwice is the items kept twice: Show lists only those.
	NewsTwice = "twice"
	// NewsChange is the list of what a removed computer could read.
	NewsChange = "change"
	// NewsLook asks the user to look at who may open them (AgreeSecrets).
	NewsLook = "look"
)

// SecretsKakel is a kakel in Settings › Network's list under Passwords and
// notes: its name, what it says, in its tone, and whether it is a server.
type SecretsKakel struct {
	Name, Says, Tone string
	Server           bool
}

// DeletedItem is an item under Recently deleted.
type DeletedItem struct {
	// Record is what PutSecretBack takes.
	Record, Name, Kind string
	// Gone is when it was removed, From the computer it was removed on,
	// and Here says it was this one. Ends is when it is removed for good.
	Gone, Ends time.Time
	From       string
	Here       bool
}

// Intents about syncing the secrets.
type (
	// SecretsSyncOn turns the switch on: syncing starts, or this computer
	// asks the others.
	SecretsSyncOn struct{}
	// SecretsSyncOff turns it off on this computer.
	SecretsSyncOff struct{}
	// SecretsLookAgain is the user's look at who may open the synced
	// secrets, where this computer can't tell that they agreed.
	SecretsLookAgain struct{}
	// SecretsNewsSeen takes a line of news of Kind away.
	SecretsNewsSeen struct{ Kind string }
)

// secretsSync is the program's hold on syncing the secrets.
type secretsSync struct {
	// historyHere are the items whose earlier values stay on this computer
	// only, past the limits of the network's history, as the last look
	// found (#517).
	historyHere map[string]bool
	// showChange says the user asked for the list of what a removed computer
	// could read, and no window shows it yet.
	showChange bool
	// looking says a look runs (secretsLook), and again that another was
	// asked for meanwhile.
	looking, again bool
	// looked says a look has found how it stands.
	looked bool
	// What the last look found.
	stand   netmember.SecretsStand
	asks    []netmember.SecretsAsk
	refused string
	err     error
	// checked is when it last settled with nothing waiting.
	checked time.Time
	// busy is SecretsSync's.
	busy string
	// words are those of this computer's question, and fresh says its
	// vault key was made as it asked: its user is told to pick them then.
	words string
	fresh bool
	// asked are the questions to give the secrets put to the user, by
	// SecretsAsk.ID: each closes once the computer that asked is let in,
	// refused, or took it back, somewhere else too.
	asked map[string]*giveAsked
	// deciding are the questions that closed here, as their computer
	// doesn't ask any more, while what decided it isn't here yet.
	deciding []*giveAsked
	// writes are those of secrets-sync.json under way.
	writes localWrites
	// putting counts the saves of secrets under way, off the program's
	// goroutine (putSecret).
	putting int
	// refusedHere are the computers refused here, by device, until they
	// are let in somewhere else.
	refusedHere map[string]bool
	// twice and added are the news of the first settling, said until
	// seen: twice by name, as an item's ID changes as it moves.
	twice []string
	added int
	// split names the item changed on two computers, "" for none.
	split string
	// look says AgreeSecrets is wanted.
	look bool
	// had are the other computers that could open them before, so the line
	// can say "now" once they are gone.
	had []string
	// same is when each other computer last had the same ones, as far as
	// this one knows.
	same map[string]time.Time
	// told are the items too large to sync that were said.
	told map[string]bool
	// deleted and listed are SecretsSync's.
	deleted []DeletedItem
	listed  uint64
	// local is what is kept on disk (secretslocal.go).
	local secretsLocal
	read  bool
	// records are the synced records of the items, by item ID, and
	// handed is the list as the last look handed it in: what comes back
	// stamps the ticks made here that it held (SecretChange.Sent).
	handed network.SecretChange
	// listGone and listUnknown the records on the list gone for good and
	// unknown here, as the last settling found them: nil before one
	// (secretschange.go). listEarlier are the removals on it from before
	// what this computer's roster versions go back to. reminding are the
	// computers on the list asked about now.
	records                            map[string]string
	listGone, listUnknown, listEarlier []string
	reminding                          map[string]*reminder
	// toldTooLarge says the user was told that the list is too long to
	// sync.
	toldTooLarge bool
}

// secretsLooked is what a look found, off the program's goroutine.
type secretsLooked struct {
	stand   netmember.SecretsStand
	asks    []netmember.SecretsAsk
	refused string
	settled bool
	rep     netmember.SecretsReport
	err     error
	// large are the items too large to sync, by ID, each with its size.
	large map[string]int
	// names are the items' names after it, by ID.
	names map[string]string
	// unsent counts the records in the outbox after it, not yet taken by a
	// hub.
	unsent int
	// secretsWaiting counts, for each relay, the synced passwords, notes and SSH keys
	// waiting to go to it (Member.SecretsWaiting).
	secretsWaiting map[string]netmember.SecretsOwed
	// counts is a.net.counts as the look began.
	counts int
	// mended says that MendSecrets put an edit in the outbox.
	mended bool
	// tried are the passphrases of key files tried as the look began, and
	// stays says by ID which stay passphrases, and why (adoptKeyFiles).
	tried map[string]bool
	stays map[string]string
	// edits is heldKeys.edits as the look began: a change here since makes
	// what it found of the key files old.
	edits uint64
	// adopted counts the passphrases that became SSH keys, and the SSH keys
	// made one with others the same (JoinSameKeys).
	adopted int
}

// secretsLook looks again at how syncing stands, and settles the synced
// secrets where they are open here, off the program's goroutine.
func (a *app) secretsLook() {
	m := a.net.m
	if m == nil || !m.Joined() || a.net.info.Role != network.RoleAdmin {
		return
	}
	if a.sync.looking {
		a.sync.again = true
		return
	}
	a.sync.looking = true
	info := a.net.info
	var v *secrets.Vault
	if a.secrets != nil && a.st.Secrets.Open {
		v = a.secrets
	}
	counts := a.net.counts
	tried, edits := maps.Clone(a.heldKeys.tried), a.heldKeys.edits
	// The list as this computer knows it, a copy of its own: joined with
	// the others' as the look settles (secretschange.go).
	a.secretsLocalRead()
	list := a.changeSet().Tidy()
	a.sync.handed = list
	go func() {
		out := a.secretsLookOff(m, v, info, tried, list)
		out.counts, out.edits = counts, edits
		a.toLoop(func() { a.secretsLooked(m, out) })
	}()
}

// secretsLookOff is the part of secretsLook off the program's goroutine.
func (a *app) secretsLookOff(m *netmember.Member, v *secrets.Vault, info netmember.Info, tried map[string]bool, list network.SecretChange) secretsLooked {
	var out secretsLooked
	out.stand = m.SecretsNow()
	out.tried = tried
	if v != nil && out.stand.Here {
		u, err := unlockedOf(v, info)
		if err != nil {
			out.err = err
			log.Printf("network: settling the synced passwords, notes and SSH keys: %v", err)
		} else {
			// A new key that is due first: it is a change of the network,
			// made in its turn.
			_ = a.net.mu.Do(a.ctx, func(ctx context.Context) error {
				was := m.Waiting()
				if _, err := m.MendSecrets(ctx, u); err != nil && !errors.Is(err, netmember.ErrSecretsNew) {
					log.Printf("network: making the new key to the synced passwords, notes and SSH keys: %v", err)
				}
				// It may take the question to be let in back, in this
				// kakel's device record, for the next sync to send.
				out.mended = m.Waiting() > was
				return nil
			})
			// The passphrases of key files are SSH keys from here on: each
			// with the file kakel reads to sign in with it (#516).
			out.adopted, out.stays = a.adoptKeyFiles(v, tried)
			// What the others brought is noted as it is written (syncFile).
			out.rep, out.err = m.SettleSecretsList(u, a.syncFile(v), list)
			out.settled = out.err == nil
			// One key file's passphrase made an SSH key on two computers
			// at once is one SSH key, sent as such at the next look.
			if n, err := v.JoinSameKeys(); err != nil {
				log.Printf("secrets: making one of the SSH keys that are the same: %v", err)
			} else if n > 0 {
				log.Printf("secrets: %d SSH keys were the same as others, and are one with them now", n)
				out.adopted += n
			}
			items, _ := v.ItemsRead()
			out.large, out.names = map[string]int{}, map[string]string{}
			for _, it := range items {
				out.names[it.ID] = it.Name
			}
			for _, o := range out.rep.Out {
				if o.Why == netmember.NotSyncedLarge {
					value, _ := v.Peek(o.Item)
					out.large[o.Item] = len(value)
				}
			}
		}
		out.stand = m.SecretsNow()
	}
	// What waits to go to a hub: the line says "The same" only once
	// nothing does.
	out.unsent, out.secretsWaiting = m.Waiting(), m.SecretsWaiting()
	out.asks = m.SecretsAsks()
	out.refused, _ = m.SecretsRefused()
	return out
}

// secretsLooked takes what a look found, on the program's goroutine.
func (a *app) secretsLooked(m *netmember.Member, out secretsLooked) {
	a.sync.looking = false
	if a.sync.again {
		a.sync.again = false
		defer a.secretsLook()
	}
	if a.net.m != m {
		return
	}
	// What it found of a key file changed here meanwhile, as one written
	// after its passphrase was read, is found again by the look after.
	if out.stays != nil && out.edits == a.heldKeys.edits {
		h := &a.heldKeys
		if h.tried == nil {
			h.tried = map[string]bool{}
		}
		if h.stays == nil {
			h.stays = map[string]string{}
		}
		for id, why := range out.stays {
			h.tried[id], h.stays[id] = true, why
		}
	}
	a.secretsLocalRead()
	s := &a.sync
	s.looked, s.stand, s.asks = true, out.stand, out.asks
	// A refusal is said until the switch is turned on again, or this
	// computer is let in: the question it answered is taken back at once,
	// and with it what a look can find of the refusal.
	was := s.local.Refused
	switch {
	case out.stand.Here:
		s.local.Refused = ""
	case out.refused != "" && m.Told().SecretsAsk != nil:
		s.local.Refused = out.refused
	}
	if s.refused = s.local.Refused; s.refused != was {
		a.secretsLocalSave()
	}
	if others := readersBut(out.stand.Readers, a.net.info.Device); len(others) > 0 {
		s.had = others
	}
	// Counted off the program's goroutine: a sync that counted after the
	// look began may have been taken here first, and its count is as new.
	// A count kept since, by a sync, stands.
	if a.net.counts == out.counts {
		a.netWaiting(out.unsent, out.secretsWaiting)
	} else {
		out.unsent = a.net.waiting
	}
	// What the look put in the outbox goes now: nothing else asks for a sync.
	if out.rep.Sent > 0 || out.mended {
		a.netKickAll()
	}
	switch {
	case out.settled:
		s.err = nil
		if out.rep.Waiting == 0 && out.rep.WaitHere == 0 && !a.secretsUnsent() && a.secretsSetAside() == 0 {
			s.checked = time.Now()
			for _, id := range s.had {
				if a.net.online[id] {
					if s.same == nil {
						s.same = map[string]time.Time{}
					}
					s.same[id] = s.checked
				}
			}
		}
		a.secretsReported(out)
		a.historyStays(out.rep.HistoryHere)
		if r := out.rep; r.Added+r.Changed+r.Removed+r.PutBack+r.Joined+out.adopted > 0 {
			// What came is in the file: the list reads it again.
			a.showVault()
		}
		// The list, as the others have it too.
		a.secretsListCame(out.rep)
	case out.err != nil && !errors.Is(out.err, netmember.ErrSecretsOff) && !errors.Is(out.err, netmember.ErrNotReader):
		s.err = out.err
		s.look = errors.Is(out.err, netmember.ErrSecretsNew)
	}
	if out.stand.Unagreed {
		s.look = true
	}
	if !out.stand.Here {
		s.look = false
	}
	if s.words != "" && out.stand.Here {
		// Let in: the question is answered.
		s.words, s.fresh = "", false
		a.worked("Your passwords, notes and SSH keys are synced", "This computer has the same ones as your others now.", "")
	}
	if s.refused != "" && m.Told().SecretsAsk != nil && !out.stand.Here {
		a.secretsRefused(m)
	}
	if !out.stand.Here {
		// Syncing is off here: no settling comes to ask about the list,
		// so a question open as kakel ended is asked again now.
		a.remindChange()
	}
	for id := range s.refusedHere {
		// Refused here, and let in on another computer at the same time:
		// it is in, and the no said here is said to be over.
		if slices.Contains(out.stand.Readers, id) {
			delete(s.refusedHere, id)
			a.notify(a.kakelListed(id)+" gets your passwords, notes and SSH keys", "Another computer let it in after your no here. If that wasn't you, remove it from your network.", "")
		}
	}
	a.secretsAskGive(m)
	a.secretsSyncShown()
	a.showNetwork()
}

// secretsReported says what a settling did.
func (a *app) secretsReported(out secretsLooked) {
	s := &a.sync
	rep := out.rep
	if rep.KeptTwice > 0 {
		// Each item kept twice is named after its computer: both of each two
		// are listed under Show.
		s.twice = twiceNames(out.names, a.secretsDeviceNames())
		if rep.Added > 0 || rep.Joined > 0 {
			s.added += rep.Added
		} else if len(s.twice) > 0 {
			s.split = twiceOriginal(s.twice[len(s.twice)-1], a.secretsDeviceNames())
		}
	} else if rep.Added > 0 && s.added > 0 {
		s.added += rep.Added
	}
	for id, size := range out.large {
		if s.told[id] {
			continue
		}
		if s.told == nil {
			s.told = map[string]bool{}
		}
		s.told[id] = true
		name := cmp.Or(out.names[id], "A note")
		a.secretNotice(NoticePlain, name+" stays on this computer only",
			fmt.Sprintf("It is %s. Your other computers get notes of up to %d KiB.", sizeWords(size), network.MostSecretValue>>10),
			"secrets: a note too large to sync stays on this computer only")
	}
	if w := rep.Words(); w != "" {
		// Numbers alone: no name.
		log.Printf("network: the synced passwords, notes and SSH keys: %s", w)
	}
}

// sizeWords is n bytes in KiB, as a note's size is said.
func sizeWords(n int) string {
	return fmt.Sprintf("%d KiB", (n+1023)/1024)
}

// twiceNames are the items of names kept twice, both of each two: one named
// after a computer, as "GitHub (robin-laptop)", and the one of its name
// without.
func twiceNames(names map[string]string, computers []string) []string {
	byName := map[string]bool{}
	for _, n := range names {
		byName[n] = true
	}
	var out []string
	for _, n := range names {
		if o := twiceOriginal(n, computers); o != "" && byName[o] {
			out = append(out, o, n)
		}
	}
	slices.Sort(out)
	return slices.Compact(out)
}

// twiceOriginal is the name of the item that name, one named after a
// computer, was kept beside, "" where it is named after none.
func twiceOriginal(name string, computers []string) string {
	for _, c := range computers {
		if end := " (" + c + ")"; strings.HasSuffix(name, end) && len(name) > len(end) {
			return strings.TrimSuffix(name, end)
		}
	}
	return ""
}

// secretsDeviceNames are the names of the kakels of the network, this one's
// too.
func (a *app) secretsDeviceNames() []string {
	out := []string{a.net.info.DeviceName}
	if r := a.net.roster; r != nil {
		for _, d := range r.Devices {
			out = append(out, a.kakelListed(d.ID))
		}
	}
	return out
}

// readersBut are the readers but me.
func readersBut(readers []string, me string) []string {
	return slices.DeleteFunc(slices.Clone(readers), func(id string) bool { return id == me })
}

// netKickAll asks every hub for a sync, on the program's goroutine: what was
// just put in the outbox goes out.
func (a *app) netKickAll() {
	for _, st := range a.net.stays {
		select {
		case st.kick <- struct{}{}:
		default:
		}
	}
}

// secretsOpened is called as the secrets open: what changed while they were
// locked is settled.
func (a *app) secretsOpened() {
	a.heldKeys.tried, a.heldKeys.stays = nil, nil
	a.heldKeys.edits++
	a.secretsLook()
}

// secretsEdited is called after the user changed the vault file here: the
// change goes to the others. A passphrase of a key file is tried again.
func (a *app) secretsEdited() {
	a.heldKeys.tried, a.heldKeys.stays = nil, nil
	a.heldKeys.edits++
	a.secretsLook()
}

// secretsSyncShown publishes how syncing stands, in Secrets.
func (a *app) secretsSyncShown() {
	a.st.Secrets.Sync = a.secretsSyncState()
	a.secretsMarkItems()
}

// secretsMarkItems marks the items of a.st.Secrets that sync, and those that
// stay here as they can't.
func (a *app) secretsMarkItems() {
	sy := a.st.Secrets.Sync
	n := 0
	for i := range a.st.Secrets.Items {
		it := &a.st.Secrets.Items[i]
		it.Synced = sy.On && a.sync.stand.Here && syncsHere(*it) && !a.sync.told[it.ID]
		if it.Synced {
			n++
		}
		it.Stays = a.sync.told[it.ID]
	}
	a.st.Secrets.Sync.Count = n
}

// syncsHere reports whether it is of a kind that syncs: a password, a note or
// an SSH key that opens no key file here, and isn't kept on this computer
// only.
func syncsHere(it SecretItem) bool {
	return (it.Kind == secrets.Password || it.Kind == secrets.Note || it.Kind == secrets.SSHKey) && it.File == "" && !it.Here
}

// secretsSyncState is how syncing stands, for the window.
func (a *app) secretsSyncState() SecretsSync {
	var out SecretsSync
	m := a.net.m
	if m == nil || !m.Joined() || a.net.info.Role != network.RoleAdmin {
		return out
	}
	s := &a.sync
	out.Shown, out.Busy = true, s.busy
	out.Locked = a.secrets == nil || !a.st.Secrets.Open
	asking := m.Told().SecretsAsk != nil
	out.On = s.stand.Here || asking
	out.Syncs = s.stand.Here
	me := a.net.info.Device
	others := readersBut(s.stand.Readers, me)
	for _, id := range others {
		out.Others = append(out.Others, a.kakelListed(id))
	}
	laptops := a.secretsLaptops()
	if s.refused != "" && !asking {
		out.Line, out.Tone = a.kakelListed(s.refused)+" refused. Turn this on to ask again.", "unsure"
	}
	switch {
	case !s.looked:
	case asking:
		who := wordsOr(namesOf(a, others))
		if who == "" {
			who = "your other computer"
		}
		out.Line, out.Tone, out.Words = "Waiting for your yes on "+who+". Its secrets must be unlocked.", "busy", s.words
		if s.fresh {
			out.Line = "Waiting for your yes on " + who + ". Pick these words there:"
		} else if s.words != "" {
			out.Line = "Waiting for your yes on " + who + ". Its secrets must be unlocked. If it asks for words, pick these:"
		}
	case !s.stand.On && out.Line == "":
		out.Line = "A change on one comes to the others. Servers can't read them."
	case !s.stand.Here && out.Line == "":
		names := namesOf(a, others)
		has := "has"
		if len(names) > 1 {
			has = "have"
		}
		out.Line = wordsAnd(names) + " " + has + " this on. Turn it on here to have the same ones on both."
		if len(names) > 1 {
			out.Line = wordsAnd(names) + " " + has + " this on. Turn it on here to have the same ones on all."
		}
	case s.stand.Here:
		a.secretsLineOn(&out, others, laptops)
	}
	if s.err != nil && !errors.Is(s.err, netmember.ErrSecretsNew) && s.stand.Here {
		out.Line, out.Tone = capital(strings.TrimSuffix(secretsWhy(s.err), "."))+".", "unsure"
	}
	if s.look && s.stand.Here {
		out.News = append(out.News, SecretsNews{Kind: NewsLook, Text: "Syncing was stopped and started again. Look at which computers may open your passwords, notes and SSH keys.", Button: "Show"})
	}
	if len(s.twice) > 0 {
		switch {
		case s.added > 0:
			out.News = append(out.News, SecretsNews{Kind: NewsTwice, Text: fmt.Sprintf("%d added here, %s", s.added, itoa(len(s.twice)/2)+" kept twice"), Button: "Show"})
		case s.split != "":
			out.News = append(out.News, SecretsNews{Kind: NewsTwice, Text: s.split + " was changed on two computers. Both are kept.", Button: "Show"})
		default:
			out.News = append(out.News, SecretsNews{Kind: NewsTwice, Text: itoa(len(s.twice)/2) + " kept twice", Button: "Show"})
		}
		out.Twice = a.twiceIDs()
	}
	if c := a.secretsChangeState(); c != nil {
		out.Change = c
		out.News = append(out.News, SecretsNews{Kind: NewsChange,
			Text:   fmt.Sprintf("%s could read %d of these. %s ticked off.", c.Device, c.Total, isAre(c.Ticked)) + elsewhereSaid(c.Elsewhere),
			Button: "Show"})
	}
	out.ShowChange = s.showChange
	out.Deleted, out.Listed = s.deleted, s.listed
	if s.stand.Here {
		out.Kakels = a.secretsKakels(others)
	}
	return out
}

// secretsLineOn says how it stands while this computer syncs.
func (a *app) secretsLineOn(out *SecretsSync, others, laptops []string) {
	s := &a.sync
	switch {
	case len(others) == 0 && len(s.had) > 0 && !slices.ContainsFunc(s.had, func(id string) bool { return slices.Contains(laptops, id) }):
		out.Line = "Only this computer has them now."
	case len(others) == 0 && len(laptops) > 0:
		out.Line = "Only this computer has them so far. Turn this on in Secrets on " + wordsOr(namesOf(a, laptops)) + " too."
	case len(others) == 0:
		out.Line = "Only this computer has them so far."
	case out.Locked:
		out.Line = "Locked. Unlock to get what changed on " + wordsOr(namesOf(a, others)) + "."
	default:
		var away []string
		for _, id := range others {
			if !a.net.online[id] {
				away = append(away, id)
			}
		}
		if n := a.secretsSetAside(); n > 0 {
			// A change the hub set aside reaches no other computer through it.
			changes := "1 change"
			if n > 1 {
				changes = itoa(n) + " changes"
			}
			out.Line, out.Tone = "Not synced: the hub didn't take "+changes+". See the Window Log.", "unsure"
			return
		}
		if len(away) == 0 && !s.checked.IsZero() && !a.secretsUnsent() {
			out.Line, out.Tone = "The same on "+wordsAnd(namesOf(a, others))+". Checked "+dayAt(s.checked)+".", "good"
			return
		}
		if len(away) == 0 {
			out.Line, out.Tone = "Syncing with "+wordsAnd(namesOf(a, others))+"…", "busy"
			return
		}
		line := "Can't reach " + wordsAnd(namesOf(a, away)) + " now."
		if len(away) == 1 {
			if at, ok := s.same[away[0]]; ok {
				line += " It had the same ones " + dayAt(at) + "."
			}
			line += " Changes made here go there once it is back."
		} else {
			line += " Changes made here go there once they are back."
		}
		out.Line = line
	}
}

// secretsKakels are the other kakels, as Settings › Network lists them under
// Passwords, notes and SSH keys.
func (a *app) secretsKakels(others []string) []SecretsKakel {
	var out []SecretsKakel
	r := a.net.roster
	if r == nil {
		return nil
	}
	for _, d := range r.Devices {
		if d.ID == a.net.info.Device {
			continue
		}
		k := SecretsKakel{Name: a.kakelListed(d.ID)}
		switch {
		case d.Role != network.RoleAdmin:
			k.Says, k.Server = "A server: it can't read them.", true
		case !slices.Contains(others, d.ID):
			k.Says = "It doesn't have them. To give them to it, turn this on there, in Settings › Network. If it has no such switch, update kakel there."
		case !a.net.online[d.ID]:
			k.Says = "Can't be reached now."
			if at, ok := a.sync.same[d.ID]; ok {
				k.Says += " It had the same ones " + dayAt(at) + "."
			}
		case a.sync.checked.IsZero() || a.secretsSetAside() > 0:
			k.Says = "Has them."
		default:
			k.Says, k.Tone = "Has the same ones. Checked "+dayAt(a.sync.checked)+".", "good"
		}
		out = append(out, k)
	}
	slices.SortStableFunc(out, func(x, y SecretsKakel) int {
		if x.Server != y.Server {
			if y.Server {
				return -1
			}
			return 1
		}
		return strings.Compare(strings.ToLower(x.Name), strings.ToLower(y.Name))
	})
	return out
}

// twiceIDs are the items kept twice, by ID, as listed now.
func (a *app) twiceIDs() []string {
	var out []string
	for _, it := range a.st.Secrets.Items {
		if slices.Contains(a.sync.twice, it.Name) {
			out = append(out, it.ID)
		}
	}
	return out
}

// secretsLaptops are the other laptops and desktops of the network, by ID.
func (a *app) secretsLaptops() []string {
	var out []string
	if r := a.net.roster; r != nil {
		for _, d := range r.Devices {
			if d.ID != a.net.info.Device && d.Role == network.RoleAdmin {
				out = append(out, d.ID)
			}
		}
	}
	return out
}

// namesOf are the kakels of ids by name.
func namesOf(a *app, ids []string) []string {
	out := make([]string, 0, len(ids))
	for _, id := range ids {
		out = append(out, a.kakelListed(id))
	}
	slices.Sort(out)
	return out
}

// wordsOr is names joined by commas and a last or: "robin-laptop or
// robin-office".
func wordsOr(names []string) string {
	switch len(names) {
	case 0:
		return ""
	case 1:
		return names[0]
	}
	return strings.Join(names[:len(names)-1], ", ") + " or " + names[len(names)-1]
}

// dayAt says when t was: "today at 14:02", "yesterday at 18:40", or "17
// December at 09:12".
func dayAt(t time.Time) string {
	t = t.Local()
	now := time.Now()
	day := t.Format("2 January")
	switch now.Format(time.DateOnly) {
	case t.Format(time.DateOnly):
		day = "today"
	case t.AddDate(0, 0, 1).Format(time.DateOnly):
		day = "yesterday"
	}
	return day + " at " + t.Format("15:04")
}

// secretsSyncOn turns the switch on: starts syncing where nobody syncs, and
// asks the others where one does.
func (a *app) secretsSyncOn() {
	m := a.net.m
	if m == nil || a.sync.busy != "" {
		return
	}
	if a.secretsLocalRead(); a.sync.local.Refused != "" {
		a.sync.local.Refused = ""
		a.secretsLocalSave()
	}
	a.sync.refused = ""
	a.withSecrets("Couldn't sync your passwords, notes and SSH keys", func(v *secrets.Vault) error {
		if a.net.m != m {
			return nil
		}
		hadKey := a.net.info.VaultItem != ""
		u, err := a.netUnlocked(v, true)
		if err != nil {
			return err
		}
		shown := a.sync.stand
		if !a.sync.looked {
			shown = m.SecretsNow()
		}
		if shown.On && !shown.Here {
			a.secretsAsk(m, u, shown, !hadKey, v)
			return nil
		}
		go a.secretsTurnOnAsk(m, u, shown, v)
		return nil
	})
}

// secretsTurnOnAsk asks whether to turn syncing on, and does, naming who
// gets them, who can't read them, and the recovery sheet, which opens them
// too. It runs on a goroutine of its own.
func (a *app) secretsTurnOnAsk(m *netmember.Member, u netmember.Unlocked, shown netmember.SecretsStand, v *secrets.Vault) {
	// What would become SSH keys is found as a settling would find it, here,
	// off the program's goroutine: each key file is read and opened.
	adopt, _, err := v.KeyFilesToAdopt(nil)
	if err != nil {
		log.Printf("secrets: count the passphrases of key files that become SSH keys: %v", err)
	}
	q := make(chan Ask, 1)
	a.toLoop(func() { q <- a.turnOnAsk(adopt) })
	ans, err := a.ask(a.ctx, <-q)
	if err != nil || !ans.Yes {
		a.toLoop(func() { a.secretsSyncShown() })
		return
	}
	a.toLoop(func() {
		if a.net.m != m {
			return
		}
		a.sync.busy = "Turning it on…"
		a.secretsSyncShown()
		a.netStep(func(ctx context.Context) error {
			// What is here now was here before: none of it asks before it
			// is used (secretsused.go). Noted on the disk first, or not
			// turned on.
			if err := a.usedTurningOn(v); err != nil {
				return fmt.Errorf("couldn't note the passwords that are here already: %w", err)
			}
			return m.TurnOnSecrets(ctx, u, shown)
		}, func(err error) {
			a.sync.busy = ""
			switch {
			case errors.Is(err, netmember.ErrSecretsOn):
				// Another turned it on just now: this one asks.
				a.secretsAsk(m, u, m.SecretsNow(), false, v)
			case err != nil:
				a.failed("Couldn't sync your passwords, notes and SSH keys", secretsWhy(err))
			}
			a.secretsLook()
			a.secretsSyncShown()
		})
	})
}

// turnOnAsk is the question before syncing is turned on.
func (a *app) turnOnAsk(adopt int) Ask {
	var laptops, servers []string
	if r := a.net.roster; r != nil {
		for _, d := range r.Devices {
			if d.ID == a.net.info.Device {
				continue
			}
			if d.Role == network.RoleAdmin {
				laptops = append(laptops, a.kakelListed(d.ID))
			} else {
				servers = append(servers, a.kakelListed(d.ID))
			}
		}
	}
	slices.Sort(laptops)
	slices.Sort(servers)
	q := Ask{Title: "Keep passwords, notes and SSH keys the same?", Yes: "Turn On", Wide: true,
		Text: "What you save, change or remove on one then comes to the others."}
	if len(laptops) > 0 {
		q.Facts = append(q.Facts, AskFact{Label: "Gets them", Name: wordsAnd(laptops), Note: "Turn this on there too, then say yes here."})
	}
	if len(servers) == 1 {
		q.Facts = append(q.Facts, AskFact{Label: "Can't read them", Name: servers[0], Note: "It is a server."})
	} else if len(servers) > 1 {
		q.Facts = append(q.Facts, AskFact{Label: "Can't read them", Name: wordsAnd(servers), Note: "They are servers."})
	}
	// The SSH keys go too, each with its passphrase: those there are, and
	// the passphrases of key files that would become SSH keys, as adopt
	// counts them (#516). Those that stay passphrases aren't counted.
	keys := adopt
	for _, it := range a.st.Secrets.Items {
		if !it.Here && it.Kind == secrets.SSHKey {
			keys++
		}
	}
	if keys > 0 {
		q.Facts = append(q.Facts, AskFact{Label: "Go too", Name: words.Count(keys, "SSH key"),
			Note: "Each with its passphrase. To keep one on this computer only, choose Cancel, then Keep on this computer only in its ⋯ menu."})
	}
	q.Facts = append(q.Facts, AskFact{Label: "Opens them too", Name: "Your recovery sheet", Note: "Keep the paper where only you find it."})
	return q
}

// secretsAsk has this computer ask the others to let it in, as its user
// turned the switch on where another has it on. fresh says its vault key
// was made just now, so the other computer asks for the four words. v is
// the vault.
func (a *app) secretsAsk(m *netmember.Member, u netmember.Unlocked, shown netmember.SecretsStand, fresh bool, v *secrets.Vault) {
	a.sync.busy = "Asking…"
	a.secretsSyncShown()
	var said string
	a.netStep(func(ctx context.Context) (err error) {
		// What is here now was here before what the others give: none of it
		// asks before it is used (secretsused.go). Noted on the disk first,
		// or nothing is asked.
		if err := a.usedTurningOn(v); err != nil {
			return fmt.Errorf("couldn't note the passwords that are here already: %w", err)
		}
		said, err = m.AskSecrets(ctx, u, shown)
		return err
	}, func(err error) {
		a.sync.busy = ""
		switch {
		case errors.Is(err, netmember.ErrSecretsLook):
			a.failed("Who may open your passwords, notes and SSH keys changed", "Look again, and turn this on once more.")
		case err != nil:
			a.failed("Couldn't ask your other computers", secretsWhy(err))
		default:
			a.sync.words, a.sync.fresh = said, fresh
		}
		a.secretsLook()
		a.secretsSyncShown()
	})
}

// secretsRefused takes back this computer's question, which another refused.
func (a *app) secretsRefused(m *netmember.Member) {
	by := a.kakelListed(a.sync.refused)
	a.sync.words, a.sync.fresh = "", false
	log.Printf("network: %s refused to give this computer the synced passwords, notes and SSH keys", by)
	a.netStep(func(ctx context.Context) error { return m.AskRefused(ctx) }, func(err error) {
		if err != nil {
			log.Printf("network: take back the question to be let in to the synced passwords, notes and SSH keys: %v", err)
		}
		a.secretsSyncShown()
	})
}

// secretsSyncOff turns the switch off on this computer: it asks no more, or,
// syncing, its items stay as its own after a question.
func (a *app) secretsSyncOff() {
	m := a.net.m
	if m == nil || a.sync.busy != "" {
		return
	}
	if m.Told().SecretsAsk != nil {
		a.sync.words, a.sync.fresh = "", false
		a.sync.busy = "Turning it off…"
		a.netStep(func(ctx context.Context) error { return m.StopAsking(ctx) }, func(err error) {
			a.sync.busy = ""
			if err != nil {
				a.failed("Couldn't turn it off", secretsWhy(err))
			}
			a.secretsLook()
			a.secretsSyncShown()
		})
		return
	}
	if !a.sync.stand.Here {
		// No question, as after a refusal: the yes that came with the
		// last one goes all the same, so no later let-in syncs without
		// asking.
		a.netStep(func(ctx context.Context) error { return m.StopAsking(ctx) }, func(err error) {
			if err != nil {
				a.failed("Couldn't turn it off", secretsWhy(err))
			}
			a.secretsSyncShown()
		})
		return
	}
	a.withSecrets("Couldn't turn it off", func(v *secrets.Vault) error {
		u, err := a.netUnlocked(v, false)
		if err != nil {
			return err
		}
		others := namesOf(a, readersBut(a.sync.stand.Readers, a.net.info.Device))
		n := a.st.Secrets.Sync.Count
		q := Ask{Title: "Turn it off on this computer?", Yes: "Turn Off", Wide: true,
			Text: fmt.Sprintf("Your %s stay here.", secretsCounted(n))}
		switch len(others) {
		case 0:
		case 1:
			q.Text = fmt.Sprintf("Your %s stay here, and %s keeps its copies. What you change on one no longer reaches the other.",
				secretsCounted(n), others[0])
		default:
			q.Text = fmt.Sprintf("Your %s stay here, and %s keep their copies. What you change on one no longer reaches the others.",
				secretsCounted(n), wordsAnd(others))
		}
		go func() {
			ans, err := a.ask(a.ctx, q)
			a.toLoop(func() {
				if err != nil || !ans.Yes || a.net.m != m {
					a.secretsSyncShown()
					return
				}
				a.secretsTurnOff(m, u, v)
			})
		}()
		return nil
	})
}

// secretsCounted is n passwords, notes and SSH keys, as a sentence says them:
// with no number where there are none yet, not "your 0 passwords".
func secretsCounted(n int) string {
	if n == 0 {
		return "passwords, notes and SSH keys"
	}
	return words.ManyOf(n, "password, note or SSH key", "passwords, notes and SSH keys")
}

// secretsTurnOff takes this computer out of the synced secrets, and its
// items become its own.
func (a *app) secretsTurnOff(m *netmember.Member, u netmember.Unlocked, v *secrets.Vault) {
	a.sync.busy = "Turning it off…"
	a.secretsSyncShown()
	info := a.net.info
	a.netStep(func(ctx context.Context) error {
		if err := m.TurnOffSecrets(ctx, u); err != nil {
			return err
		}
		return v.StopSyncing(info.Network, info.Device)
	}, func(err error) {
		a.sync.busy = ""
		if err != nil {
			a.failed("Couldn't turn it off", secretsWhy(err))
		} else {
			a.sync.twice, a.sync.added, a.sync.split, a.sync.had = nil, 0, "", nil
		}
		a.secretsLook()
		a.secretsSyncShown()
	})
}

// secretsAskGive asks about each computer that asks to be let in, that wasn't
// asked about yet: only where this computer has the secrets, and they are
// open.
func (a *app) secretsAskGive(m *netmember.Member) {
	// Answered somewhere else, or taken back: the question closes, and a line
	// says so. Two computers may ask at once, and one answer is enough.
	for key, g := range a.sync.asked {
		if !slices.ContainsFunc(a.sync.asks, func(ask netmember.SecretsAsk) bool { return ask.ID() == key }) {
			g.done()
			delete(a.sync.asked, key)
			if !g.here {
				g.id, g.since = key, time.Now()
				a.sync.deciding = append(a.sync.deciding, g)
				time.AfterFunc(secretsDecideWait+time.Second, func() {
					a.toLoop(func() {
						if a.net.m == m {
							a.secretsDecided(m)
						}
					})
				})
			}
		}
	}
	a.secretsDecided(m)
	if !a.sync.stand.Here || a.sync.stand.Unagreed || a.secrets == nil || !a.st.Secrets.Open {
		return
	}
	for _, ask := range a.sync.asks {
		key := ask.ID()
		if _, asked := a.sync.asked[key]; asked {
			continue
		}
		if a.sync.asked == nil {
			a.sync.asked = map[string]*giveAsked{}
		}
		ctx, done := context.WithCancel(a.ctx)
		a.sync.asked[key] = &giveAsked{done: done, device: ask.Device, vault: ask.Vault.Key, name: a.kakelListed(ask.Device)}
		a.secretsGiveAsk(ctx, m, ask, key)
	}
}

// giveAsked is a question whether to give a computer the secrets, which asks
// with the vault key vault: done closes it, and here says it was answered
// here.
type giveAsked struct {
	done         context.CancelFunc
	device, name string
	vault        []byte
	here         bool
	// id is the question's (SecretsAsk.ID), and since when it was closed,
	// once it closed as its computer doesn't ask any more.
	id    string
	since time.Time
}

// secretsDecideWait is how long a question closed elsewhere waits for what
// decided it to come, before a line that is true either way says it is over.
var secretsDecideWait = 2 * time.Minute

// secretsDecided says, of each question that closed as its computer doesn't
// ask any more, what decided it once that is here: the roster lets it in, or
// a computer's record says it refused. The ask may go before either comes.
// One that waited secretsDecideWait is said to be over, either way.
func (a *app) secretsDecided(m *netmember.Member) {
	a.sync.deciding = slices.DeleteFunc(a.sync.deciding, func(g *giveAsked) bool {
		if _, refused := m.SecretsRefusedBy(g.id); refused {
			a.notify(g.name+" doesn't ask any more", "Another of your computers refused it.", "")
			return true
		}
		if a.secretsLetIn(g) {
			a.secretsAnsweredElsewhere(g)
			return true
		}
		if time.Since(g.since) >= secretsDecideWait {
			a.notify(g.name+" doesn't ask here any more", "Another of your computers answered it, or it took its question back.", "")
			return true
		}
		return false
	})
}

// secretsLetIn reports whether the roster lets the computer g asked about in
// to the secrets, with the key it asked with: one that reads them with
// another, as before it asked again, isn't.
func (a *app) secretsLetIn(g *giveAsked) bool {
	r := a.net.roster
	return r != nil && slices.ContainsFunc(r.SecretsReaders(), func(rd network.SecretsReader) bool {
		return rd.Device == g.device && bytes.Equal(rd.Vault.Key, g.vault)
	})
}

// secretsAnsweredElsewhere says that the question g closed, as another
// computer let its computer in.
func (a *app) secretsAnsweredElsewhere(g *giveAsked) {
	a.notify("Done: "+g.name+" gets your secrets", "Another of your computers let it in, so this one doesn't ask any more.", "")
}

// secretsGiveAsk asks whether to give the computer that asks the secrets:
// Refuse is what Enter does. With words it asks which it shows too.
func (a *app) secretsGiveAsk(ctx context.Context, m *netmember.Member, ask netmember.SecretsAsk, key string) {
	name := a.kakelListed(ask.Device)
	n := a.st.Secrets.Sync.Count
	gets := fmt.Sprintf("It gets your %s, and this computer gets those saved there.", secretsCounted(n))
	go func() {
		q := Ask{Title: "Give " + name + " your secrets?", Yes: "Allow", No: "Refuse", Careful: true, Wide: true}
		var right string
		if ask.Known {
			q.Text = gets + "\n\nIf you didn't just do this on " + name + ", choose Refuse, and remove it from your network."
		} else {
			// A button for each set, as the join asks: nothing is picked
			// as it opens, the right one is the yes, and Refuse has the
			// keyboard.
			right = ask.Words()
			sets, err := wordSets(right)
			if err != nil {
				a.toLoop(func() { a.failed("Couldn't ask about "+name, err.Error()) })
				return
			}
			q.Text = gets + " Which four words does " + name + " show? If it shows others, choose Refuse: somebody else may be asking in its name."
			q.Words, q.Wide = sets, false
		}
		if ask.Another {
			q.Text += "\n\nIt showed another key before. If you did not just do this, remove it."
		}
		ans, err := a.ask(ctx, q)
		a.toLoop(func() {
			if a.net.m != m {
				return
			}
			if g := a.sync.asked[key]; g != nil && ctx.Err() == nil && !a.gone {
				g.here = true
			}
			switch {
			case a.gone:
				// Closed as kakel quits: that is no answer, and it is asked
				// again the next time.
			case ctx.Err() != nil:
				// Answered somewhere else, or taken back (secretsAskGive).
			case errors.Is(err, errDeclined), err == nil && !ans.Yes:
				// Refuse, or the question closed, which is a no too: Refuse
				// is the default.
				a.secretsRefuse(m, ask)
			case err != nil:
				// Gone with its window: asked again at the next look.
				delete(a.sync.asked, key)
			case right == "" || len(ans.Answers) > 0 && ans.Answers[len(ans.Answers)-1] == right:
				a.secretsGive(m, ask, name)
			default:
				a.failed(name+" doesn't get your secrets", "Those are not the words it showed. If you didn't pick them by mistake, remove it from your network.")
				a.secretsRefuse(m, ask)
			}
		})
	}()
}

// errNoLongerAsks says that the computer a yes was for asks no more.
var errNoLongerAsks = errors.New("it no longer asks")

// secretsGive gives the computer that asked the secrets.
func (a *app) secretsGive(m *netmember.Member, ask netmember.SecretsAsk, name string) {
	a.withSecrets("Couldn't give "+name+" your secrets", func(v *secrets.Vault) error {
		u, err := a.netUnlocked(v, false)
		if err != nil {
			return err
		}
		a.netStep(func(ctx context.Context) error {
			// Only while it still asks this: another computer may have
			// refused it meanwhile, or it took the question back.
			if !slices.ContainsFunc(m.SecretsAsks(), func(a netmember.SecretsAsk) bool { return a.ID() == ask.ID() }) {
				return errNoLongerAsks
			}
			return m.GiveSecrets(ctx, u, ask.Device, ask.Vault)
		}, func(err error) {
			if errors.Is(err, errNoLongerAsks) {
				a.notify(name+" no longer asks", "Another computer answered it, or it took its question back.", "")
				a.secretsLook()
				return
			}
			if err != nil {
				a.failed("Couldn't give "+name+" your secrets", secretsWhy(err))
			} else {
				a.worked(name+" gets your passwords, notes and SSH keys", "", "")
			}
			a.secretsLook()
		})
		return nil
	})
}

// secretsRefuse refuses the computer that asked.
func (a *app) secretsRefuse(m *netmember.Member, ask netmember.SecretsAsk) {
	a.netStep(func(ctx context.Context) error { return m.RefuseSecrets(ctx, ask) }, func(err error) {
		if err != nil {
			log.Printf("network: tell the computer that asked that it was refused: %v", err)
		} else {
			if a.sync.refusedHere == nil {
				a.sync.refusedHere = map[string]bool{}
			}
			a.sync.refusedHere[ask.Device] = true
		}
		a.secretsLook()
	})
}

// secretsLookAgain asks whether the user knows all the computers that may
// open the synced secrets, where this one can't tell that they agreed, and
// says yes for them (AgreeSecrets).
func (a *app) secretsLookAgain() {
	m := a.net.m
	if m == nil {
		return
	}
	a.withSecrets("Couldn't sync your passwords, notes and SSH keys", func(v *secrets.Vault) error {
		u, err := a.netUnlocked(v, false)
		if err != nil {
			return err
		}
		shown := m.SecretsNow()
		var names []string
		for _, id := range shown.Readers {
			names = append(names, a.kakelListed(id))
		}
		slices.Sort(names)
		q := Ask{Title: "Do you know these computers?", Yes: "Allow", No: "Cancel", Careful: true, Wide: true,
			Text:  "Syncing your passwords, notes and SSH keys was stopped and started again, so this computer syncs none until you say yes. These may open them. If you don't know one, remove it from your network first.",
			Facts: []AskFact{{Label: "May open them", Name: wordsAnd(names)}}}
		go func() {
			ans, err := a.ask(a.ctx, q)
			a.toLoop(func() {
				if err != nil || !ans.Yes || a.net.m != m {
					return
				}
				a.netStep(func(ctx context.Context) error { return m.AgreeSecrets(ctx, u, shown) }, func(err error) {
					if err != nil {
						a.failed("Couldn't sync your passwords, notes and SSH keys", secretsWhy(err))
					} else {
						a.sync.look = false
					}
					a.secretsLook()
				})
			})
		}()
		return nil
	})
}

// handleSecretsSync handles the intents about syncing the secrets.
func (a *app) handleSecretsSync(in any) bool {
	switch in := in.(type) {
	case SecretsSyncOn:
		a.secretsSyncOn()
	case SecretsSyncOff:
		a.secretsSyncOff()
	case SecretsLookAgain:
		a.secretsLookAgain()
	case SecretsNewsSeen:
		switch in.Kind {
		case NewsTwice:
			a.sync.twice, a.sync.added, a.sync.split = nil, 0, ""
		case NewsChange:
			a.sync.showChange = false
			// The list was shown: its computers aren't asked about here
			// again.
			var keys []string
			for _, r := range a.changeOpen() {
				keys = append(keys, r.Key())
			}
			a.changeSeen(keys...)
		}
	case KeepSecretHere:
		a.keepSecretHere(in.ID, in.OthersKeep)
	case LetSecretSync:
		a.letSecretSync(in.ID, in.History)
	case ShowRecentlyDeleted:
		a.recentlyDeleted()
	case PutSecretBack:
		a.putSecretBack(in.Record)
	case TickSecretChange:
		a.tickSecretChange(in.ID, in.On)
	case TickAllSecretChanges:
		a.tickAllSecretChanges(in.Off)
	default:
		return false
	}
	a.secretsSyncShown()
	return true
}

// netWaiting keeps n, the records waiting to go to a hub, and secrets, the
// synced passwords, notes and SSH keys waiting for each, after a sync. Where the last
// of those went to the hubs reached, the synced secrets are looked at again:
// their line says "The same" from then on.
func (a *app) netWaiting(n int, secrets map[string]netmember.SecretsOwed) {
	was, refused := a.secretsUnsent(), a.secretsSetAside()
	a.net.waiting, a.net.secretsWaiting = n, secrets
	a.net.counts++
	switch now := a.secretsSetAside(); {
	case (was && !a.secretsUnsent() || refused > 0 && now == 0) && a.sync.stand.Here:
		a.secretsLook()
	case now != refused:
		// A hub set a change aside, or more of them: the line says so now.
		a.secretsSyncShown()
	}
}

// secretsUnsent reports whether a synced password or note waits to go to a
// hub that is reached. One waiting for a hub that is down doesn't count:
// that hub's own row says so, and the others have it.
func (a *app) secretsUnsent() bool {
	for addr, o := range a.net.secretsWaiting {
		if h := a.net.relays[addr]; len(o.Waiting) > 0 && h != nil && h.reached {
			return true
		}
	}
	return false
}

// secretsSetAside counts the synced passwords, notes and SSH keys a hub that is reached
// won't take (netmember.SecretsOwed.Aside), and no other hub that is reached
// has taken either: they reach no other computer, and the line says so, as
// the hub's own row does. One another hub took goes through that one.
func (a *app) secretsSetAside() int {
	var reached []netmember.SecretsOwed
	for addr, h := range a.net.relays {
		if h != nil && h.reached {
			reached = append(reached, a.net.secretsWaiting[addr])
		}
	}
	seen := map[string]bool{}
	n := 0
	for _, o := range reached {
		for _, id := range o.Aside {
			if seen[id] {
				continue
			}
			seen[id] = true
			took := slices.ContainsFunc(reached, func(r netmember.SecretsOwed) bool {
				return !slices.Contains(r.Waiting, id) && !slices.Contains(r.Aside, id)
			})
			if !took {
				n++
			}
		}
	}
	return n
}

// isAre is n with the verb it takes: "1 is", "3 are".
func isAre(n int) string {
	if n == 1 {
		return "1 is"
	}
	return itoa(n) + " are"
}

// elsewhereSaid says that n more on the list, not ticked off, are on the
// user's other computers: "" for none.
func elsewhereSaid(n int) string {
	if n == 0 {
		return ""
	}
	return " " + words.ManyOf(n, "more is", "more are") + " on your other computers."
}
