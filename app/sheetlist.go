package app

import (
	"cmp"
	"context"
	"log"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/marrasen/kakel/netmember"
	"github.com/marrasen/kakel/network"
)

// The list the recovery sheet signs, as its user reads it: every computer,
// hub and phone, ticked when it stays (netmember.SheetLook).

// sheetRows are the rows of look for a question. gone is the computer it
// removes, "" for none: what that one did is marked. In a recovery each row says
// who let it in and when, as the admin key of a computer that is lost may have
// let in anybody.
func (a *app) sheetRows(look netmember.SheetLook, gone string, now time.Time) []AskRow {
	var first, rest, off []AskRow
	recovers := a.net.recover.r != nil
	for _, kind := range []netmember.SheetKind{netmember.SheetKakel, netmember.SheetKey, netmember.SheetHub, netmember.SheetPhone, netmember.SheetAddr, netmember.SheetNames} {
		for _, w := range look.Rows {
			if w.Kind != kind {
				continue
			}
			r := AskRow{ID: w.ID, Ticked: w.Keep, Fixed: w.Fixed}
			var say []string
			marked := false
			mark := func(by netmember.SheetBy, what, when string) {
				odd := by.Known && (by.Stranger || by.Through(gone))
				marked = marked || odd
				if recovers && when == "" {
					when = ", nobody knows when"
				}
				if odd || recovers && by.Known {
					say = append(say, what+a.sheetBy(by, gone)+when)
				}
			}
			// from is who let it in, and who changed it since.
			from := func(nobody, let, change string) {
				mark(w.LetIn, let+" by ", hubWhen(w.LetIn.At, now))
				if recovers && !w.LetIn.Known && !w.Fixed {
					if look.FromStart {
						say = append(say, "In the network since it was made")
					} else {
						say = append(say, nobody)
					}
				}
				mark(w.Changed, change, hubWhen(w.Changed.At, now))
			}
			switch w.Kind {
			case netmember.SheetKakel:
				r.Label = a.kakelCalled(w.ID)
				if w.Fixed {
					r.Label += thisOne
				} else if w.Device.Role != "" {
					r.Label += ", " + roleWords(w.Device.Role)
				}
				from("Nobody knows who let it in", "Let in", "Its keys were changed by ")
				switch {
				case w.Fixed && look.Top.Secrets != nil && w.Device.Role == network.RoleAdmin:
					// What this says changes with the ticks of the others.
					r.Note = a.secretsNote(w, gone, now)
					marked = marked || w.SecretsEnd || w.SecretsCome
				case w.Secrets:
					say = append(say, secretsMayWords)
					mark(w.Gave, "Given them by ", hubWhen(w.Gave.At, now))
				case w.SecretsEnd:
					marked = true
					say = append(say, secretsEndWords)
					if w.Gave.Known {
						say = append(say, "Given them by "+a.sheetBy(w.Gave, gone)+hubWhen(w.Gave.At, now))
					}
				}
			case netmember.SheetPhone:
				r.Label = capital(a.phoneWas(w.ID)) + ", a phone"
				from("Nobody knows who added it", "Added", "New codes from ")
			case netmember.SheetHub:
				r.Label = "The hub at " + w.Hub.Where()
				if w.Hub.Hub != nil {
					r.Label = "The hub at " + w.Hub.Where()
					if d := w.Hub.Hub.Device; d != "" {
						r.Label, r.With = "The hub on "+a.kakelCalled(d), d
					}
				}
				from("Nobody knows who added it", "Added", "Its address was changed by ")
			case netmember.SheetAddr:
				r.Label, r.With = capital(a.addrCalled(w.Addr)), w.Of
				if w.Addr.Name != "" {
					say = append(say, "For phones, by the name "+w.Addr.Name)
				} else {
					say = append(say, "For phones")
				}
				from("Nobody knows who added it", "Added", "Changed by ")
			case netmember.SheetNames:
				r.Label = "Names for the phones' addresses"
				mark(w.Changed, "Turned on by ", hubWhen(w.Changed.At, now))
			case netmember.SheetKey:
				marked = true
				r.Label, r.With = "An unknown admin key", w.Of
				say = append(say, "It belongs to none of your computers, and whoever has it can change the network.")
				if w.LetIn.Known {
					say = append(say, "Added by "+a.sheetBy(w.LetIn, gone)+hubWhen(w.LetIn.At, now))
				}
				if old := look.Top.KeylessAdmins(); w.Of != "" {
					say = append(say, "It came with "+a.kakelCalled(w.Of)+", and goes with it.")
				} else if len(old) > 0 {
					var names []string
					for _, d := range old {
						names = append(names, a.kakelCalled(d.ID))
					}
					say = append(say, "It may be the key of "+strings.Join(names, " or ")+", which can't change the network without it.")
				}
			}
			switch {
			case w.ID == gone && gone != "":
				r.Fixed, say, marked = true, []string{"Removed from the network"}, true
			case !w.In:
				say = say[:0]
				switch {
				case w.Aside && w.LetIn.Known:
					say = append(say, "Let in by "+a.sheetBy(w.LetIn, gone)+" on the other side of the network")
				case w.Aside:
					say = append(say, "Let in on the other side of the network")
				case w.Kind == netmember.SheetNames:
					say = append(say, "Turned off by "+a.sheetBy(w.Off, gone)+hubWhen(w.Off.At, now))
				case w.Was && slices.ContainsFunc(look.Rows, func(x netmember.SheetRow) bool {
					return x.In && x.Kind == netmember.SheetAddr && x.Addr.Addr == w.Addr.Addr
				}):
					say = append(say, "It was so until "+a.sheetBy(w.Off, gone)+" changed it"+hubWhen(w.Off.At, now), "Tick to put it back as it was")
				case w.Off.Known:
					say = append(say, "Removed by "+a.sheetBy(w.Off, gone)+hubWhen(w.Off.At, now))
				}
				switch {
				case w.Invite && w.Kind == netmember.SheetHub:
					r.Fixed, r.With = true, ""
					say = append(say, "Add it again in Settings › Network to use it.")
				case w.Invite:
					r.Fixed = true
					say = append(say, "It needs a new invite to come back.")
				case w.Kind == netmember.SheetKakel && !w.Aside:
					// A thief may have it: what is said first is not to tick it (#475).
					say = append(say, "Leave it unticked if it was lost or stolen. Tick it only to put it back: if it stays away then, it needs a new invite.")
				}
			case w.Doubt != "" && w.Doubt != w.ID:
				marked = true
				r.Warn = "It came or was changed through " + a.kakelCalled(w.Doubt) + ", which the other side of the network removed. So it isn't ticked: tick it only if you know it."
			case w.Off.Known:
				marked = true
				if w.Doubt != "" {
					by := "The other side of the network removed it"
					if w.Off.ByCode || w.Off.Stranger || len(w.Off.Line) > 0 {
						by = "On the other side of the network it was removed by " + a.sheetBy(w.Off, gone) + hubWhen(w.Off.At, now)
					}
					r.Warn = by + ". So it isn't ticked: tick it only if you still have it."
				} else {
					say = append(say, "The other side of the network removed it")
				}
				if w.Invite {
					r.Fixed = true
					say = append(say, "It heard of that, so it needs a new invite to come back.")
				}
			}
			r.Detail = sentences(say)
			switch {
			case !w.In:
				off = append(off, r)
			case marked:
				first = append(first, r)
			default:
				rest = append(rest, r)
			}
		}
	}
	// The one it is about stands first of all.
	slices.SortStableFunc(first, func(x, y AskRow) int {
		return cmp.Compare(boolInt(y.ID == gone), boolInt(x.ID == gone))
	})
	head := func(rows []AskRow, s string) {
		if len(rows) > 0 {
			rows[0].Head = s
		}
	}
	head(first, "Look at these first")
	if len(first) > 0 {
		head(rest, "Also in the network")
	}
	head(off, "Not in the network now")
	rows := slices.Concat(first, rest, off)
	tellApart(rows, len(first)+len(rest), gone)
	return rows
}

// thisOne follows this computer's label in the list.
const thisOne = " (this computer)"

// tellApart says, of rows that have the same label, which is which: those
// before in are in the network, but for gone, which is on its way out, and the
// others not. A computer removed isn't to be taken for the one of its name in
// the network now, as a laptop stolen and joined again. Said first under it, as
// the label stays on one line. Where all of a name are in the network, nothing
// is said: it would be true of each.
func tellApart(rows []AskRow, in int, gone string) {
	stays := func(i int) bool { return i < in && (gone == "" || rows[i].ID != gone) }
	// A kakel's row is its name, then "(this computer)" or its role, as
	// sheetRows labels it: the name alone tells twins apart.
	key := func(r AskRow) string {
		l := strings.TrimSuffix(r.Label, thisOne)
		for _, role := range []network.Role{network.RoleAdmin, network.RoleServer} {
			l = strings.TrimSuffix(l, ", "+roleWords(role))
		}
		return l
	}
	count, there := map[string]int{}, map[string]int{}
	for i, r := range rows {
		count[key(r)]++
		if stays(i) {
			there[key(r)]++
		}
	}
	for i, r := range rows {
		k := key(r)
		name := k
		say := ""
		switch {
		case there[k] == 0 || there[k] == count[k]:
			continue
		case !stays(i):
			say = "Not the " + name + " in the network now."
		case there[k] == 1:
			say = "The " + name + " in the network now."
		default:
			say = "In the network now."
		}
		rows[i].Detail = strings.TrimSpace(say + " " + r.Detail)
	}
}

// secretsNote says what the sheet makes of the synced secrets on this computer, whose
// row is w.
func (a *app) secretsNote(w netmember.SheetRow, gone string, now time.Time) string {
	given := ""
	if odd := w.Gave.Stranger || w.Gave.Through(gone); w.Gave.Known && (odd || w.SecretsEnd) {
		given = "Given them by " + a.sheetBy(w.Gave, gone) + hubWhen(w.Gave.At, now)
	}
	say := ""
	switch {
	case w.SecretsCome:
		return sentences([]string{secretsComeWords})
	case w.Secrets:
		say = secretsMayWords
	case w.SecretsEnd:
		say = secretsEndWords
	default:
		return sentences([]string{secretsNotWords})
	}
	if given == "" {
		return sentences([]string{say})
	}
	return sentences([]string{say, given})
}

// secretsNoted is rows, with what the row of this computer says of the synced
// secrets as look has it now.
func (a *app) secretsNoted(rows []AskRow, look netmember.SheetLook, gone string) []AskRow {
	rows = slices.Clone(rows)
	for i := range rows {
		if w := look.Row(rows[i].ID); w != nil && rows[i].Note != "" {
			rows[i].Note = a.secretsNote(*w, gone, netmember.Now())
		}
	}
	return rows
}

const (
	secretsMayWords = "It may open your synced passwords, notes and SSH keys"
	secretsNotWords = "It may not open your synced passwords, notes and SSH keys"
	// secretsComeWords say that the sheet lets this computer in
	// (netmember.SheetRow.SecretsCome).
	secretsComeWords = "Your recovery sheet lets it open your synced passwords, notes and SSH keys, as no other computer that stays may open them"
)

// secretsEndWords say of a computer that stays in the network that the sheet
// ends its access to the synced secrets (netmember.SheetRow.SecretsEnd).
const secretsEndWords = "It loses your synced passwords, notes and SSH keys, as kakel can't tell whether you or somebody else let it in to them. " +
	"It keeps the copies it has. If it is yours, turn syncing on there again afterwards"

func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

// sentences are ss, each with a full stop, in one line.
func sentences(ss []string) string {
	out := make([]string, len(ss))
	for i, s := range ss {
		out[i] = strings.TrimSuffix(s, ".") + "."
	}
	return strings.Join(out, " ")
}

// sheetBy names who did something, and how that one came in, when that was
// through gone.
func (a *app) sheetBy(by netmember.SheetBy, gone string) string {
	who := "an admin key that belongs to none of your computers"
	switch {
	case by.ByCode:
		return "your recovery sheet"
	case by.Stranger && (len(by.Line) == 0 || !by.Through(gone)):
		return who
	case by.Stranger:
		return who + ", which " + a.kakelCalled(gone) + " added"
	case len(by.Line) == 0:
		return "another side of the network"
	case by.Line[0] == a.net.info.Device:
		return "this computer"
	}
	who = a.kakelCalled(by.Line[0])
	if by.Line[0] != gone && by.Through(gone) {
		return who + ", which came in through " + a.kakelCalled(gone) + ","
	}
	return who
}

// phoneWas is what the phone id is called, or was.
func (a *app) phoneWas(id string) string {
	if a.net.phoneNames[id].Name == "" && a.net.gone[id] != "" {
		return a.net.gone[id]
	}
	return a.phoneNameOf(id)
}

// hubWhen is when t was, to end a sentence with: "" when that isn't known.
func hubWhen(t, now time.Time) string {
	s := hubSinceWords(t, now)
	switch {
	case s == "":
		return ""
	case strings.Contains(s, " "):
		return " on " + s
	}
	return " at " + s
}

// sheetListWords say over the list what can't be known of the network. What
// the sheet signs is the list all the same.
func (a *app) sheetListWords(look netmember.SheetLook, gone string) string {
	var out []string
	if look.Parted {
		out = append(out, hubNetName(a.net.info.Name)+" went two ways, and this list is for both sides.")
		if a.net.recover.r != nil {
			out = append(out, "One of them may be the work of a computer that was removed or stolen, so look at who removed whom.")
		}
		if look.Split.Unread {
			out = append(out, "One side can't be read in full, so the list may lack computers let in there.")
		}
	}
	if len(look.Unknown) > 0 {
		out = append(out, hubNetName(a.net.info.Name)+" holds settings this version of kakel doesn't know. They are left out: "+unknownNames(look.Unknown)+".")
	}
	if a.net.recover.r != nil && look.Top != nil && look.Top.Secrets != nil {
		out = append(out, "Your recovery sheet lets this computer open your synced passwords, notes and SSH keys too.")
	}
	if look.More {
		out = append(out, "More computers were let in or removed than are listed here.")
	}
	var names []string
	for _, rl := range look.Silent {
		if rl.Hub == nil || rl.Hub.Device != gone || gone == "" {
			names = append(names, a.hubCalled(rl))
		}
	}
	if len(names) > 0 {
		out = append(out, startSentence(wordsAnd(names))+" can't be reached now, so changes made only there aren't listed.")
	}
	for _, rl := range look.Refuse {
		out = append(out, a.hubCalledFirst(rl)+" doesn't take this recovery sheet. It may know of a newer one: use the newest you have.")
	}
	return strings.Join(out, " ")
}

// unknownNames names the settings names for a sentence, the first few. Anybody
// with a computer in the network may have written them.
func unknownNames(names []string) string {
	const most = 4
	var out []string
	for _, n := range names[:min(len(names), most)] {
		out = append(out, strconv.Quote(cleanName(n, 30)))
	}
	if left := len(names) - most; left > 0 {
		out = append(out, strconv.Itoa(left)+" more")
	}
	return wordsAnd(out)
}

// sheetTicks puts the rows ticked, ids, in look.
func sheetTicks(look *netmember.SheetLook, ids []string) {
	for i := range look.Rows {
		if w := &look.Rows[i]; !w.Fixed {
			w.Keep = slices.Contains(ids, w.ID)
		}
	}
	look.Ticked()
}

// sheetListAsk shows what the sheet is about to sign, look, in a question of
// its own, when there is something to look at in it, and then goes on with
// what its user ticked. It is for a sheet given on a page, where the network
// is listed beside it. no is called when they turn it down.
func (a *app) sheetListAsk(look netmember.SheetLook, title, yes string, always bool, then func(look netmember.SheetLook), no func()) {
	rows := a.sheetRows(look, "", netmember.Now())
	if !always && !look.Parted && len(look.Unknown) == 0 && !slices.ContainsFunc(look.Rows, func(w netmember.SheetRow) bool {
		// What this computer took off itself is no news.
		return w.LetIn.Stranger || w.Changed.Stranger || w.Kind == netmember.SheetKey || w.SecretsEnd || w.SecretsCome ||
			!w.In && !(len(w.Off.Line) > 0 && w.Off.Line[0] == a.net.info.Device)
	}) {
		then(look)
		return
	}
	text := sheetListSays
	if s := a.sheetListWords(look, ""); s != "" {
		text += "\n\n" + s
	}
	a.sheetListShow(look, rows, title, yes, text, then, no)
}

// sheetListSays is what the list of who stays says first.
const sheetListSays = "Your recovery sheet signs this list. Ticked stays in the network, and the rest is removed."

// sheetListShow asks the question of sheetListAsk, with rows for look, and text
// over them, and returns the question's ID.
func (a *app) sheetListShow(look netmember.SheetLook, rows []AskRow, title, yes, text string, then func(look netmember.SheetLook), no func()) uint64 {
	m := a.net.m
	var id uint64
	id = a.askStays(Ask{Title: title, Yes: yes, Icon: "network", Wide: true, Later: AskPart{Open: true, Text: text, Rows: rows}}, func(ans AskAnswered) {
		switch {
		case ans.Ticking:
			// Kept, for rows that are named later (recoverNamed), with what this
			// computer's row says of the synced secrets as the ticks have it now.
			look.Rows = slices.Clone(look.Rows)
			sheetTicks(&look, ans.Rows)
			a.askChanges(id, func(q *Ask) {
				q.Later.Rows = a.secretsNoted(q.Later.Rows, look, "")
				for i := range q.Later.Rows {
					q.Later.Rows[i].Ticked = slices.Contains(ans.Rows, q.Later.Rows[i].ID)
				}
			})
			return
		case !ans.Yes || a.net.m != m:
			no()
			return
		}
		a.dropAsk(id)
		sheetTicks(&look, ans.Rows)
		then(look)
	})
	return id
}

// sheetLook has look made off the program's goroutine, with the hub at but not
// asked, and gives it to then.
func (a *app) sheetLook(m *netmember.Member, but string, then func(look netmember.SheetLook, err error)) {
	var look netmember.SheetLook
	a.netStep(func(ctx context.Context) (err error) {
		look, err = m.Look(ctx, but)
		return err
	}, func(err error) {
		if a.net.m == m {
			then(look, err)
		}
	})
}

// mostLostSaid is how many changes a notice names. The Window Log has all.
const mostLostSaid = 6

// lostWords say what was done to the network while the list was read, and
// isn't in it any more, "" for nothing. All of it is logged.
func (a *app) lostWords(lost netmember.Lost) string {
	var out []string
	if s := a.unknownLost(lost.Unknown); s != "" {
		log.Printf("network: %s", s)
		out = append(out, s)
	}
	left := 0
	for _, n := range lost.News {
		s := a.lostWord(n)
		log.Printf("network: %s Signed by %s.", s, cmp.Or(a.newsBy(n), "the recovery sheet"))
		if len(out) < mostLostSaid {
			out = append(out, s)
		} else {
			left++
		}
	}
	if left > 0 {
		out = append(out, "The Window Log has "+strconv.Itoa(left)+" more.")
	}
	if lost.More {
		out = append(out, "There were more changes than these.")
	}
	for _, id := range lost.Left {
		s := capital(a.kakelCalled(id)) + " was removed by somebody else, and heard of it. Invite it again."
		log.Printf("network: %s", s)
		out = append(out, s)
	}
	for _, id := range lost.Undone {
		who := "an admin key that belongs to none of your computers"
		if id != "" {
			who = a.kakelCalled(id)
		}
		s := "What else " + who + " changed is undone."
		log.Printf("network: %s", s)
		if len(out) < mostLostSaid+2 {
			out = append(out, s)
		}
	}
	return strings.Join(out, " ")
}

// unknownLost says that the settings names were left out of what the recovery
// sheet signed, "" for none.
func (a *app) unknownLost(names []string) string {
	if len(names) == 0 {
		return ""
	}
	return hubNetName(a.net.info.Name) + " held settings this version of kakel doesn't know. They were left out: " + unknownNames(names) + "."
}

// lostWord is one of them, with what to do.
func (a *app) lostWord(n netmember.News) string {
	then := " while you were looking. "
	if n.Before {
		// On another side of it, which nobody here had heard of.
		then = " on another side of the network. "
	}
	var phones []string
	for _, id := range n.Phones {
		phones = append(phones, a.phoneWas(id))
	}
	was := "was"
	if len(phones) > 1 {
		was = "were"
	}
	named := a.kakelListed(n.Device.ID)
	switch n.Kind {
	case netmember.NewsLetIn:
		return named + " was let in" + then + "Invite it again."
	case netmember.NewsKeys:
		return named + " got new keys" + then + "Invite it again."
	case netmember.NewsRemoved:
		return named + " was removed" + then + "It is in the network still: remove it again."
	case netmember.NewsPhones:
		return capital(wordsAnd(phones)) + " " + was + " added" + then + "Add " + wordsAnd(phones) + " again."
	case netmember.NewsPhonesOff:
		return capital(wordsAnd(phones)) + " " + was + " removed" + then + "Remove " + wordsAnd(phones) + " again."
	case netmember.NewsPhoneKeys:
		return capital(wordsAnd(phones)) + " got new codes" + then + "Make new codes again."
	case netmember.NewsPhoneUse:
		return "What " + wordsAnd(phones) + " may use in its browser was changed" + then + "Choose it again."
	case netmember.NewsPhoneBrowsers:
		return "A browser was paired with " + wordsAnd(phones) + then + "Pair it again."
	case netmember.NewsPhoneBrowsersOff:
		return "A browser of " + wordsAnd(phones) + " was removed" + then + "Remove it again."
	case netmember.NewsPhonePIN:
		return capital(wordsAnd(phones)) + "'s PIN was changed" + then + "Choose it again."
	case netmember.NewsPhonePINOff:
		return capital(wordsAnd(phones)) + "'s PIN was turned off" + then + "Turn it off again."
	case netmember.NewsKakelHub:
		return a.hubCalledFirst(n.Hub) + " was ticked to show kakel on your phones" + then + "Tick it again."
	case netmember.NewsKakelHubOff:
		return a.hubCalledFirst(n.Hub) + " stopped showing kakel on your phones" + then + "Untick it again."
	case netmember.NewsAddrs, netmember.NewsAddrsOff, netmember.NewsAddrsChanged:
		var addrs []string
		for _, pa := range n.Addrs {
			addrs = append(addrs, a.addrCalled(pa))
		}
		if len(addrs) > 1 {
			was = "were"
		} else {
			was = "was"
		}
		named := capital(wordsAnd(addrs)) + ", for phones, " + was
		switch n.Kind {
		case netmember.NewsAddrs:
			return named + " added" + then + "Add it again in Settings › Network."
		case netmember.NewsAddrsOff:
			return named + " removed" + then + "Remove it again in Settings › Network."
		}
		return named + " changed" + then + "Change it again in Settings › Network."
	case netmember.NewsNames:
		return "Names for the phones' addresses were turned on" + then + "Turn them on again."
	case netmember.NewsNamesOff:
		return "Names for the phones' addresses were turned off" + then + "Turn them off again."
	case netmember.NewsLine:
		return named + "'s keys were changed" + then + "They are as they were."
	case netmember.NewsAdminKey, netmember.NewsAdminKeyOff:
		return "An admin key that belongs to none of your computers was changed" + then + "It is as the list says."
	case netmember.NewsSheet:
		return "The recovery sheet was replaced" + then
	case netmember.NewsSecrets:
		return named + " was given your synced passwords, notes and SSH keys" + then + "Give them to it again."
	case netmember.NewsSecretsOff:
		return named + " left your synced passwords, notes and SSH keys" + then + "It may open them still."
	case netmember.NewsOther:
		return "Something that this kakel doesn't know was changed" + then + "It is as it was."
	}
	what := "The hub at " + n.Hub.Where()
	if n.Hub.Hub != nil {
		what = a.hubCalledFirst(n.Hub)
	}
	switch n.Edit {
	case network.HubDropped:
		return what + " was taken off" + then + "Take it off again."
	case network.HubElsewhere:
		return what + " got another address" + then + "Change it again."
	}
	return what + " was added" + then + "Add it again."
}

// sheetSaidLost says what was done to the network while the list was read,
// and isn't in it any more, if anything was.
func (a *app) sheetSaidLost(lost netmember.Lost) {
	if s := a.lostWords(lost); s != "" {
		title := hubNetName(a.net.info.Name) + " was changed while you were looking"
		if len(lost.News) == 0 && len(lost.Undone) == 0 && len(lost.Left) == 0 {
			title = "Not all of " + hubNetName(a.net.info.Name) + "'s settings were kept"
		} else if !slices.ContainsFunc(lost.News, func(n netmember.News) bool { return !n.Before }) && len(lost.Undone) == 0 && len(lost.Left) == 0 {
			title = "The other side of " + hubNetName(a.net.info.Name) + " had other changes"
		}
		a.failed(title, s)
	}
}
