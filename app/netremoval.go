package app

import (
	"context"
	"crypto/ecdh"
	"crypto/ed25519"
	"errors"
	"fmt"
	"log"
	"slices"
	"strconv"
	"strings"
	"sync"

	"github.com/marrasen/kakel/netmember"
	"github.com/marrasen/kakel/network"
	"github.com/marrasen/kakel/secrets"
	"github.com/marrasen/kakel/serve"
)

// The question that removes a kakel, or takes a hub off, stays open until
// that is done. The admin key does it as a rule. It may fail: somebody who has
// a computer of the user's has an admin key as well, and may work against it,
// and a dead server says no yes for the hub on it. Then the question folds a
// part open for the recovery sheet, which always does it while one live hub
// is reached (netmember/sheet.go): its field, and the list of everything in
// the network, which is what the sheet signs (sheetlist.go).

// removal is the removal of a kakel, or of a hub, that its user is asked
// about.
type removal struct {
	m *netmember.Member
	// d is the kakel, and addr the address of the hub or relay when there is
	// no kakel to remove. name is what either is called.
	d          network.Device
	addr, name string
	// ask is the question's ID, 0 once it is closed, and q the question as it
	// is asked again.
	ask uint64
	q   Ask
	// opened is the roster as it opened. byCode says no admin key can do it.
	opened *network.Roster
	byCode bool
	// phones are the phones to give new keys, when that is ticked, and came
	// what the kakel let in, each with a box to tick. also are those ticked,
	// by AskRow's ID.
	phones, names []string
	came          []netmember.Came
	also          []string
	// sheet says the part for the recovery sheet is open, and why says why.
	// forHub says that only what is ticked in came wants it: a hub goes.
	sheet, forHub bool
	why           string
	// look is the list the sheet signs, nil until the hubs were asked, and
	// mine what the user ticked or unticked in it, by the rows' IDs.
	look *netmember.SheetLook
	mine map[string]bool
}

// id is the ID that what is removed has in the list.
func (rm *removal) id() string {
	if rm.d.ID != "" {
		return rm.d.ID
	}
	return rm.addr
}

// newSheetWords end each reason for the recovery sheet.
const newSheetWords = " A new sheet replaces it, shown once."

// networkRemove asks whether to remove the kakel device, then removes it with
// the admin key from the vault, or with the recovery sheet.
func (a *app) networkRemove(device string) {
	m, r := a.net.m, a.net.roster
	what := "Couldn't remove that kakel"
	if m == nil || !m.Joined() || r == nil {
		a.failed(what, errNotInNetwork.Error())
		return
	}
	d, ok := r.Device(device)
	switch {
	case !ok:
		a.failed(what, capital(netmember.ErrNotListed.Error()))
		return
	case device == a.net.info.Device:
		a.failed(what, capital(netmember.ErrRemoveSelf.Error()))
		return
	case a.net.busy != "":
		a.failed(what, "Wait for "+a.net.busy+" to finish.")
		return
	}
	if a.hubRemoving(d) {
		return
	}
	a.removalAsk(&removal{m: m, d: d, name: a.netKakelName(d), opened: r})
}

// removalAsk opens the question that removes the kakel of rm.
func (a *app) removalAsk(rm *removal) {
	after := rm.opened.Next()
	after.Drop(rm.d.ID)
	rm.byCode = a.net.info.AdminItem == "" || after.AdminDevices() == 0
	name := rm.name
	var gave []string
	rm.came, gave = rm.m.CameBy(rm.d.ID)
	rm.phones, rm.names = a.phonesKept(rm.d.ID)
	for _, p := range rm.opened.Phones {
		// One whose codes it made, also when no record says it keeps them.
		if slices.Contains(gave, p.ID) && !slices.Contains(rm.phones, p.ID) {
			rm.phones, rm.names = append(rm.phones, p.ID), append(rm.names, a.phoneNameOf(p.ID))
		}
	}
	rm.q = Ask{
		Title: fmt.Sprintf("Remove %s from %s?", name, netName(a.net.info)),
		Text:  removeWords(name, rm.d.Role, a.net.keys.auth.Carried[rm.d.ID]),
		Facts: []AskFact{{Label: "Device key", Name: rm.d.Fingerprint(), Note: name + ", a " + roleWords(rm.d.Role)}},
		Yes:   "Remove", No: "Cancel", Danger: true, Wide: true,
		Later: AskPart{Prompt: "Recovery sheet"},
	}
	if len(rm.phones) > 0 {
		rm.q.Text += "\n\n" + phonesKeptWords(name, rm.names, a.net.info.AdminItem == "")
		if a.net.info.AdminItem == "" {
			rm.phones, rm.names = nil, nil
		} else {
			// Ticked as it opens: the keys are on the kakel being removed.
			rm.q.Ticks, rm.q.Ticked = []string{"Give " + wordsAnd(rm.names) + " new codes here"}, []bool{true}
		}
	}
	a.removalCame(rm)
	rm.ask = a.askStays(rm.q, func(ans AskAnswered) { a.removalAnswered(rm, ans) })
	loose, old := len(after.LooseKeys()), len(after.KeylessAdmins())
	switch {
	case a.net.info.AdminItem == "":
		a.removalSheet(rm, "This kakel holds no admin key, so your recovery sheet signs the removal.")
	case rm.byCode:
		a.removalSheet(rm, name+" is the last laptop or desktop: only your recovery sheet removes it.")
	case loose > old:
		a.removalSheet(rm, "An admin key that belongs to none of your computers can change the network. Only your recovery sheet takes it off. "+
			"Without the sheet, leave the field empty: "+name+" is removed, and that key stays.")
	}
}

// removalCame puts what the kakel let in into the question of rm, as rows to
// tick.
func (a *app) removalCame(rm *removal) {
	rm.q.List = AskPart{}
	if len(rm.came) == 0 {
		return
	}
	now := netmember.Now()
	for _, c := range rm.came {
		r := AskRow{ID: cameID(c), Label: "Remove " + a.kakelCalled(c.Device.ID) + " too"}
		if c.Relay != nil {
			r.Label = "Remove the hub at " + c.Relay.Where() + " too"
			if c.Relay.Hub != nil {
				r.Label = "Remove " + a.hubCalled(*c.Relay) + " too"
			}
		}
		var say []string
		if by := a.sheetBy(c.LetIn, rm.d.ID); c.LetIn.Stranger || len(c.LetIn.Line) > 0 && c.LetIn.Line[0] != rm.d.ID {
			say = append(say, "Let in by "+by+hubWhen(c.LetIn.At, now))
		} else if !c.LetIn.At.IsZero() {
			say = append(say, "Let in"+hubWhen(c.LetIn.At, now))
		}
		r.Detail, r.Ticked = sentences(say), slices.Contains(rm.also, r.ID)
		rm.q.List.Rows = append(rm.q.List.Rows, r)
	}
	rm.q.List.Text = a.kakelListed(rm.d.ID) + " let these into " + netName(a.net.info) + ". They stay, unless you tick them. " +
		"If somebody else had " + rm.name + ", remove those you don't know."
	rm.q.List.Open = !rm.sheet
}

// cameID is the ID of c's row: the list that the sheet signs has the same.
func cameID(c netmember.Came) string {
	if c.Relay != nil {
		return c.Relay.Address
	}
	return c.Device.ID
}

// runsHub reports whether a hub goes with the row id of rm.came.
func (rm *removal) runsHub(id string) bool {
	return slices.ContainsFunc(rm.opened.Relays, func(rl network.Relay) bool {
		return rl.Hub != nil && (rl.Address == id || rl.Hub.Device == id)
	})
}

// goesWith reports whether the row w is an address for phones that goes with
// the computer it goes to: the one that rm removes, or one of also.
func (rm *removal) goesWith(w netmember.SheetRow, also []string) bool {
	return w.Kind == netmember.SheetAddr && w.In && !w.Keep && w.Of != "" && (w.Of == rm.d.ID || slices.Contains(also, w.Of))
}

// removalChanges makes change to the question of rm, open or closed.
func (a *app) removalChanges(rm *removal, change func(q *Ask)) {
	change(&rm.q)
	a.askChanges(rm.ask, change)
}

// removalSays ends what the question of rm waits for, with what is wrong, ""
// for nothing.
func (a *app) removalSays(rm *removal, problem string) {
	a.removalChanges(rm, func(q *Ask) { q.Busy, q.Problem = "", problem })
}

// removalTicked takes the rows ticked in the part of rm's question that is
// open, and reports whether that folds the other part open: a hub that goes
// needs the sheet, and without it the admin key does again.
func (a *app) removalTicked(rm *removal, rows []string) bool {
	if !rm.sheet {
		rm.also = rows
		if !slices.ContainsFunc(rows, rm.runsHub) {
			return false
		}
		for _, id := range rows {
			rm.mine[id] = false
		}
		a.removalSheet(rm, "You ticked a hub, or a computer that runs one. Only your recovery sheet removes that together with "+rm.name+"."+newSheetWords)
		rm.forHub = true
		return true
	}
	if rm.look == nil {
		return false
	}
	for _, w := range rm.look.Rows {
		if keep := slices.Contains(rows, w.ID); !w.Fixed && w.ID != rm.id() && keep != w.Keep {
			rm.mine[w.ID] = keep
		}
	}
	sheetTicks(rm.look, rows)
	if was := rm.q.Later.Rows; len(was) > 0 {
		noted := a.secretsNoted(was, *rm.look, rm.id())
		a.removalChanges(rm, func(q *Ask) { q.Later.Rows = noted })
	}
	if !rm.forHub {
		return false
	}
	// A hub's row goes with its kakel's, so each is asked about.
	also := []string{}
	for _, c := range rm.came {
		if w := rm.look.Row(cameID(c)); w != nil && !w.Keep {
			also = append(also, w.ID)
		}
	}
	if slices.ContainsFunc(rm.look.Rows, func(w netmember.SheetRow) bool {
		its := w.ID == rm.id() || w.Hub.Hub != nil && w.Hub.Hub.Device == rm.d.ID || rm.goesWith(w, also)
		return w.In != w.Keep && !its && w.Kind != netmember.SheetKey && (!slices.Contains(also, w.ID) || rm.runsHub(w.ID))
	}) {
		return false
	}
	rm.sheet, rm.forHub, rm.look, rm.also, rm.mine = false, false, nil, also, nil
	a.removalCame(rm)
	list := rm.q.List
	a.removalChanges(rm, func(q *Ask) {
		q.Problem, q.List = "", list
		q.Later.Open, q.Later.Wait = false, false
	})
	return true
}

// removalSheet folds the part for the recovery sheet open in the question of
// rm, under why, and has the hubs asked for the list the sheet signs.
func (a *app) removalSheet(rm *removal, why string) {
	rm.sheet, rm.why, rm.look = true, why, nil
	if rm.mine == nil {
		rm.mine = map[string]bool{}
	}
	a.removalChanges(rm, func(q *Ask) {
		q.List.Open = false
		q.Later.Open, q.Later.Wait, q.Later.Rows = true, true, nil
		q.Later.Text = why + "\n\nkakel asks your hubs who is in the network…"
	})
	a.sheetLook(rm.m, "", func(look netmember.SheetLook, err error) { a.removalList(rm, look, err) })
}

// removalList shows look, the list the sheet signs, in the question of rm.
func (a *app) removalList(rm *removal, look netmember.SheetLook, err error) {
	if !rm.sheet {
		// It was taken back meanwhile.
		return
	}
	if err != nil {
		a.removalChanges(rm, func(q *Ask) { q.Later.Wait, q.Later.Text = false, rm.why })
		a.removalSays(rm, "The list of who is in the network can't be made: "+err.Error()+". Click Remove to try again.")
		return
	}
	for id, keep := range rm.mine {
		if w := look.Row(id); w != nil && !w.Fixed && (!keep || !w.Invite) {
			w.Keep = keep
		}
	}
	look.Drop(rm.id())
	rm.look = &look
	rows := a.sheetRows(look, rm.id(), netmember.Now())
	text := rm.why + "\n\nAfter this, your network is exactly this list. Ticked stays, and the rest is removed: untick what isn't yours."
	if s := a.sheetListWords(look, rm.d.ID); s != "" {
		text += "\n\n" + s
	}
	a.removalChanges(rm, func(q *Ask) { q.Later.Wait, q.Later.Text, q.Later.Rows = false, text, rows })
}

// removalAnswered takes an answer to the question of rm.
func (a *app) removalAnswered(rm *removal, ans AskAnswered) {
	i := slices.IndexFunc(a.st.Asks, func(q Ask) bool { return q.ID == rm.ask })
	switch {
	case !ans.Yes && !ans.Ticking:
		rm.ask = 0
		return
	case a.net.m != rm.m || i < 0 || a.st.Asks[i].Busy != "":
		return
	case rm.mine == nil:
		rm.mine = map[string]bool{}
	}
	a.removalChanges(rm, func(q *Ask) {
		// As ticked: the question is drawn afresh after the one that unlocks
		// the secrets.
		if len(ans.Answers) == len(q.Ticked) {
			q.Ticked = slices.Clone(q.Ticked)
			for i, s := range ans.Answers {
				q.Ticked[i] = s == "yes"
			}
		}
		for _, p := range []*AskPart{&q.List, &q.Later} {
			p.Rows = slices.Clone(p.Rows)
			for i := range p.Rows {
				if p.Open {
					p.Rows[i].Ticked = slices.Contains(ans.Rows, p.Rows[i].ID)
				}
			}
		}
	})
	if a.removalTicked(rm, ans.Rows) || ans.Ticking || a.st.Asks[i].Later.Open && a.st.Asks[i].Later.Wait {
		return
	}
	if a.net.busy != "" {
		a.removalSays(rm, "Wait for "+strings.TrimSuffix(a.net.busy, "…")+" to finish, and then try again.")
		return
	}
	var code *network.RecoveryCode
	if rm.sheet {
		if rm.look == nil {
			a.removalSays(rm, "")
			a.removalSheet(rm, rm.why)
			return
		}
		switch found, err := network.FindRecoveryCode(ans.Later); {
		case err == nil:
			code = &found
		case strings.TrimSpace(ans.Later) != "":
			a.removalSays(rm, "There is no recovery code in that: copy the whole sheet, or type its code.")
			return
		case rm.byCode || !a.removalByKey(rm):
			a.removalSays(rm, "Only your recovery sheet does that: copy the whole sheet into the field, or type its code.")
			return
		}
	}
	a.removalGo(rm, code, len(rm.phones) > 0 && len(ans.Answers) > 0 && ans.Answers[0] == "yes")
}

// removalByKey reports whether the admin key can do what is ticked in the
// sheet's list too, and notes whom it removes then: it puts nobody back, and
// takes no hub off, nor a phone, an address or a key.
func (a *app) removalByKey(rm *removal) bool {
	rm.also = nil
	for _, w := range rm.look.Rows {
		if w.Kind == netmember.SheetKakel && w.In && !w.Keep && w.ID != rm.id() && !rm.runsHub(w.ID) {
			rm.also = append(rm.also, w.ID)
		}
	}
	for _, w := range rm.look.Rows {
		switch {
		case w.In == w.Keep || w.ID == rm.id() || w.Kind == netmember.SheetKey || rm.goesWith(w, rm.also):
		case w.Kind == netmember.SheetHub && w.Hub.Hub != nil && w.Hub.Hub.Device == rm.d.ID && rm.d.ID != "":
		case w.Kind == netmember.SheetKakel && slices.Contains(rm.also, w.ID):
		default:
			return false
		}
	}
	return true
}

// removalGo carries rm out, with the recovery code, or the admin key when
// there is none. rekey gives its phones new keys too.
func (a *app) removalGo(rm *removal, code *network.RecoveryCode, rekey bool) {
	req := netmember.RemoveRequest{Device: rm.d.ID, Code: code}
	phones, names := rm.phones, rm.names
	if code != nil {
		look := *rm.look
		look.Rows = slices.Clone(look.Rows)
		req.Look = &look
		phones, names = nil, nil
		for i, id := range rm.phones {
			if w := look.Row(id); w != nil && w.Keep {
				phones, names = append(phones, id), append(names, rm.names[i])
			}
		}
	} else {
		for _, id := range rm.also {
			if _, hub := a.relayAt(id); hub {
				req.Relays = append(req.Relays, id)
			} else {
				req.Also = append(req.Also, id)
			}
		}
	}
	rekey = rekey && len(phones) > 0
	switch {
	case code == nil:
	case a.net.info.Role != network.RoleAdmin:
		// A server may not open the synced secrets, so it can't carry them over to
		// the new sheet.
		if req.Look.Top.Secrets != nil {
			a.removalEndsSyncing(rm, func() {
				req.EndSecrets = true
				a.netRemove(rm, req)
			})
			return
		}
		a.netRemove(rm, req)
		return
	case sheetLetsIn(*req.Look):
		a.removalLetsIn(rm, req, rekey, phones, names)
		return
	case !rekey:
		a.netRemove(rm, req)
		return
	}
	a.removalUnlocks(rm, req, rekey, phones, names, func() { a.removalSays(rm, "") })
}

// removalEndsSyncing asks whether to go on without the synced secrets, which the
// recovery sheet on a server does, and runs then after a yes. Where nobody is let
// in any more, only the sheet opens what there was, and no syncing ends.
func (a *app) removalEndsSyncing(rm *removal, then func()) {
	q := Ask{
		Title: "Turn off syncing for passwords, notes and SSH keys?",
		Text: "A server can't keep it on when it uses the recovery sheet. Syncing ends in the whole network, and each laptop and desktop keeps the copies it has. " +
			"What only a removed computer has is lost.",
		Yes: "Turn Off", No: "Cancel", Danger: true, Wide: true,
	}
	if readers := rm.look.Top.SecretsReaders(); len(readers) > 0 {
		var names []string
		for _, r := range readers {
			names = append(names, a.kakelCalled(r.Device))
		}
		q.Facts = []AskFact{{Label: "Synced by", Name: wordsAnd(names)}}
	} else {
		q.Title = "Lose the old synced passwords, notes and SSH keys?"
		q.Text = "No computer syncs them now, and only your recovery sheet still opens the old ones. A server can't carry them over to the new sheet, so they are lost for good. " +
			"To keep them, cancel, and use the sheet on a laptop or desktop. Each computer keeps the copies it has."
		q.Yes = "Lose Them"
	}
	a.removalAlso(rm, q, then)
}

// removalAlso asks q beside the question of rm, which waits, and runs then after a
// yes.
func (a *app) removalAlso(rm *removal, q Ask, then func()) {
	a.removalChanges(rm, func(q *Ask) { q.Busy, q.Problem = "Waiting for your answer…", "" })
	go func() {
		_, err := a.ask(context.Background(), q)
		a.events <- func() {
			switch {
			case err != nil:
				a.removalSays(rm, "")
			case a.net.m != rm.m:
				a.removalSays(rm, "This kakel left the network.")
			default:
				then()
			}
		}
	}()
}

// sheetLetsIn reports whether the recovery sheet, with look signed, has to let
// this computer in to the synced secrets, as none that is let in stays.
func sheetLetsIn(look netmember.SheetLook) bool {
	return look.Top.Secrets != nil && !slices.ContainsFunc(look.Rows, func(w netmember.SheetRow) bool {
		return w.Kind == netmember.SheetKakel && w.Secrets && !w.SecretsCome && w.Keep
	})
}

// removalLetsIn is removalUnlocks for a sheet that lets this computer in to the
// synced secrets. With the secrets locked, or gone, nobody could open the synced
// ones after it. So it asks then whether to go on: the sheet has to win for
// somebody who can't unlock them too.
func (a *app) removalLetsIn(rm *removal, req netmember.RemoveRequest, rekey bool, phones, names []string) {
	nobody := func(why error) {
		a.removalAlso(rm, nobodyAsk(why), func() {
			nobodySaid(why)
			req.Nobody = true
			a.netRemove(rm, req)
		})
	}
	if !rekey {
		if why := a.noSecretsKeys(); why != nil {
			nobody(why)
			return
		}
	}
	a.removalUnlocks(rm, req, rekey, phones, names, func() {
		if rekey {
			// The phones' new keys go into the secrets, so it needs them open.
			a.removalSays(rm, "")
			return
		}
		nobody(errSecretsLocked)
	})
}

// errSecretsLocked says that the secrets stayed locked as the sheet was used, and
// errSecretsGone that there are none.
var (
	errSecretsLocked = errors.New("its own secrets aren't open")
	errSecretsGone   = errors.New("it has no secrets any more")
	errAdminKeyGone  = errors.New("its admin key for the network isn't in its secrets")
)

// noSecretsKeys is why this computer can't be let in to the synced secrets, as far
// as that is known before its own secrets are unlocked: nil for nothing.
func (a *app) noSecretsKeys() error {
	if a.net.info.AdminItem == "" {
		return errAdminKeyGone
	}
	if v, err := a.vault(); err != nil {
		return fmt.Errorf("its own secrets can't be read: %w", err)
	} else if !v.Exists() {
		return errSecretsGone
	}
	return nil
}

// noKeysWhy is err, which netUnlocked gave, as noSecretsKeys says it.
func noKeysWhy(err error) error {
	if errors.Is(err, secrets.ErrNoSuchItem) {
		return errAdminKeyGone
	}
	return err
}

// nobodyAsk asks whether the sheet is used though nobody is left then who may open
// the synced secrets. why is why this computer can't be let in.
func nobodyAsk(why error) Ask {
	todo := "To have a computer open them, cancel, and use the recovery sheet on another laptop or desktop."
	if errors.Is(why, errSecretsLocked) {
		todo = "To have this computer open them, cancel, try again, and unlock your secrets."
	}
	return Ask{
		Title: "Go on without your synced passwords, notes and SSH keys?",
		Text: "No computer that stays may open them, and this one can't be let in, as " + strings.TrimSuffix(why.Error(), ".") + ". " +
			"Each computer keeps the copies it has, and the rest waits for your new recovery sheet, which still opens it. " + todo,
		Yes: "Go On Without", No: "Cancel", Danger: true, Wide: true,
	}
}

func nobodySaid(why error) {
	log.Printf("network: the recovery sheet is used, and nobody is let in to the synced secrets, as its user says: this computer can't be, as %v", why)
}

// sheetKeys are what the sheet takes to let this computer in to the synced secrets,
// nothing where that isn't needed, and whether its user goes on without.
type sheetKeys struct {
	netmember.Unlocked
	nobody bool
}

// sheetWithKeys runs then with what look, about to be signed, takes: where none of
// those who may open the synced secrets stays, it has the secrets unlocked, or asks
// whether to go on without (as removalLetsIn). what is the trouble to tell of. no is
// run when they turn that down.
func (a *app) sheetWithKeys(what string, look netmember.SheetLook, then func(k sheetKeys), no func()) {
	if !sheetLetsIn(look) {
		then(sheetKeys{})
		return
	}
	m := a.net.m
	nobody := func(why error) {
		go func() {
			ans, err := a.ask(a.ctx, nobodyAsk(why))
			a.toLoop(func() {
				if err != nil || !ans.Yes || a.net.m != m {
					no()
					return
				}
				nobodySaid(why)
				then(sheetKeys{nobody: true})
				a.showNetwork()
			})
		}()
	}
	if why := a.noSecretsKeys(); why != nil {
		nobody(why)
		return
	}
	a.withSecretsOr(what, func(v *secrets.Vault) error {
		if a.net.m != m {
			no()
			return nil
		}
		u, err := a.netUnlocked(v, true)
		if err != nil {
			log.Printf("network: the recovery sheet is used without this computer's keys: %v", err)
			nobody(noKeysWhy(err))
			return nil
		}
		then(sheetKeys{Unlocked: u})
		a.showNetwork()
		return nil
	}, func() { nobody(errSecretsLocked) })
}

// removalUnlocks carries out req for rm with what is in the secrets, unlocked,
// and runs not when they stay locked.
func (a *app) removalUnlocks(rm *removal, req netmember.RemoveRequest, rekey bool, phones, names []string, not func()) {
	a.removalChanges(rm, func(q *Ask) { q.Busy, q.Problem = "Unlock your secrets…", "" })
	a.withSecretsOr("Couldn't remove "+rm.name, func(v *secrets.Vault) error {
		err := func() (err error) {
			if a.net.m != rm.m {
				return errors.New("this kakel left the network")
			}
			goes := func() error {
				var fresh []phoneNew
				if rekey {
					if fresh, err = a.phonesFreshFor(v, phones, names); err != nil {
						return err
					}
					req.PhoneKeys = map[string][]byte{}
					for _, n := range fresh {
						req.PhoneKeys[n.id] = n.public
					}
				}
				a.netRemove(rm, req, fresh...)
				return nil
			}
			if req.Code == nil {
				if req.Admin, err = a.netAdminKey(v); err != nil {
					return err
				}
				req.Vault, req.OldVaults = a.netVaultKeys(v)
				return goes()
			}
			u, err := a.netUnlocked(v, sheetLetsIn(*req.Look))
			if err == nil {
				req.Admin, req.Vault, req.OldVaults = u.Admin, u.Vault, u.Old
				return goes()
			}
			log.Printf("network: the recovery sheet is used without this computer's keys: %v", err)
			if !sheetLetsIn(*req.Look) {
				return goes()
			}
			why := noKeysWhy(err)
			a.removalAlso(rm, nobodyAsk(why), func() {
				nobodySaid(why)
				req.Nobody = true
				if err := goes(); err != nil {
					a.removalSays(rm, capital(err.Error())+".")
				}
			})
			return nil
		}()
		if err != nil {
			a.removalSays(rm, capital(err.Error())+".")
		}
		return nil
	}, not)
}

// netRemove does what rm asks, as req says, off the program's goroutine, and
// says how it went. fresh are the keys req gives phones.
func (a *app) netRemove(rm *removal, req netmember.RemoveRequest, fresh ...phoneNew) {
	m := rm.m
	for _, n := range fresh {
		if a.net.phoneList.making == nil {
			a.net.phoneList.making = map[string]bool{}
		}
		a.net.phoneList.making[n.id] = true
	}
	a.net.busy = "Removing " + rm.name + "…"
	a.removalChanges(rm, func(q *Ask) { q.Busy, q.Problem = a.net.busy, "" })
	a.showNetwork()
	going := req.Also
	if rm.d.ID != "" {
		going = append([]string{rm.d.ID}, going...)
	}
	if req.Look != nil {
		for _, w := range req.Look.Rows {
			if w.Kind == netmember.SheetKakel && w.In && !w.Keep && !slices.Contains(going, w.ID) {
				going = append(going, w.ID)
			}
		}
	}
	takeOut := a.netCarriedOut(going)
	// Who could read the synced secrets before: each of them that goes
	// could read them all.
	// The roster in the store says it as it is when the removal starts: what
	// the last look saw, and the roster the page shows, may be from before one
	// was given the key.
	me := a.net.info.Device
	var readers []string
	if a.sync.stand.Here {
		readers = readersBut(a.sync.stand.Readers, me)
	}
	var out netmember.Removal
	var look *netmember.SheetLook
	var behind error
	var fates []phoneFate
	a.netStep(func(ctx context.Context) (err error) {
		takeOut(ctx)
		if r, rerr := m.Roster(); rerr == nil {
			var now []string
			for _, rd := range r.SecretsReaders() {
				now = append(now, rd.Device)
			}
			if slices.Contains(now, me) {
				readers = slices.Compact(slices.Sorted(slices.Values(append(readers, readersBut(now, me)...))))
			}
		} else {
			log.Printf("network: read who could open the synced secrets before the removal: %v", rerr)
		}
		switch {
		case rm.d.ID != "":
			out, err = m.Remove(ctx, req)
		case req.Look != nil:
			use := netmember.SheetUse{Look: *req.Look, Code: *req.Code, Old: rm.addr, EndSecrets: req.EndSecrets, Nobody: req.Nobody}
			if req.Admin != nil {
				use.Admin = req.Admin.Public().(ed25519.PublicKey)
			}
			if req.Vault != nil {
				use.Vaults = append([]*ecdh.PrivateKey{req.Vault}, req.OldVaults...)
				if vk, verr := m.VaultKeyOf(netmember.Unlocked{Admin: req.Admin, Vault: req.Vault}); verr == nil {
					use.IfNobody = &vk
				}
			}
			out, err = m.UseSheet(ctx, use)
		default:
			err = m.RemoveRelay(ctx, rm.addr, req.Admin)
		}
		if len(fresh) > 0 && !errors.Is(err, netmember.ErrUnsure) {
			fates = phonesFates(ctx, m, fresh)
			if slices.ContainsFunc(fates, func(f phoneFate) bool { return f.taken }) {
				behind = m.EveryRelayHolds(ctx)
			}
		}
		if err != nil && ctx.Err() == nil && (req.Code == nil || errors.Is(err, netmember.ErrSheetUsed)) {
			now, lerr := m.Look(ctx, "")
			if lerr != nil {
				log.Printf("network: make the list for the recovery sheet after the removal failed: %v", lerr)
			} else {
				look = &now
			}
		}
		return err
	}, func(err error) {
		a.net.busy = ""
		defer a.phonesRekeyed(m, fresh, fates, behind, err)
		if a.net.m == m && rm.d.ID == "" || err != nil {
			if r, rerr := m.Roster(); rerr == nil && a.net.m == m {
				a.netKnows(r, m.Names())
			}
		}
		if a.removalWent(rm, req, look, err) {
			return
		}
		switch {
		case errors.Is(err, netmember.ErrUnsure):
			why := capital(err.Error())
			if len(fresh) > 0 {
				why += ".\n\n" + phonesMayHave(fresh)
			}
			a.failed("Not known yet whether "+rm.name+" was removed", why)
		case err != nil:
			a.failed("Couldn't remove "+rm.name, capital(err.Error()))
		default:
			a.removalDone(rm, req, out)
			var read []string
			for _, d := range out.Gone {
				if slices.Contains(readers, d.ID) {
					read = append(read, a.kakelCalled(d.ID))
				}
			}
			if len(read) > 0 {
				a.secretsCouldRead(wordsAnd(read))
			}
			a.secretsLook()
		}
	})
}

// netCarriedOut has the keys carried to the kakels going taken out, while they
// may still be reached: once removed, they can't be asked anything. What it
// returns does that, off the program's goroutine.
func (a *app) netCarriedOut(going []string) func(ctx context.Context) {
	var asks []func(ctx context.Context)
	for _, id := range going {
		carried := a.net.keys.auth.Carried[id]
		if len(carried) == 0 {
			continue
		}
		sign, through, _ := a.netReach(id)
		if sign == nil {
			continue
		}
		name := a.kakelCalled(id)
		asks = append(asks, func(ctx context.Context) {
			if err := carryOver(ctx, sign, through, name, func(win *serve.Window) error {
				var errs []error
				for _, k := range carried {
					if err := win.CarryKey(serve.CarryDrop, nil, k.Print, ""); err != nil {
						errs = append(errs, fmt.Errorf("%s: %w", k.Print, err))
					} else {
						log.Printf("network: took the key %s out of %s's vault before removing it", k.Print, name)
					}
				}
				return errors.Join(errs...)
			}); err != nil {
				log.Printf("network: couldn't take the keys carried to %s out before removing it: %v", name, err)
			}
		})
	}
	return func(ctx context.Context) {
		if len(asks) == 0 {
			return
		}
		ctx, cancel := context.WithTimeout(ctx, removeCarryWait)
		defer cancel()
		// They ask the kakels removed, and touch nothing of the network.
		netmember.Aside(ctx, func() {
			var all sync.WaitGroup
			for _, ask := range asks {
				all.Go(func() { ask(ctx) })
			}
			all.Wait()
		})
	}
}

// removalWent takes how a removal of rm with req ended, with err, and reports
// whether the question goes on: it says what is wrong, and folds the part for
// the sheet open. look is the list then, nil when it wasn't made again.
func (a *app) removalWent(rm *removal, req netmember.RemoveRequest, look *netmember.SheetLook, err error) bool {
	if err == nil || errors.Is(err, netmember.ErrUnsure) || errors.Is(err, netmember.ErrNotListed) ||
		errors.Is(err, netmember.ErrRemoveSelf) || a.net.m != rm.m {
		if rm.ask != 0 {
			a.dropAsk(rm.ask)
			rm.ask = 0
		}
		return false
	}
	why := capital(err.Error()) + "."
	if look != nil && !look.Answered {
		why += " No hub of the network answers now. Try again once one does."
	}
	if rm.ask == 0 {
		// It was closed meanwhile: what is left to do is asked again.
		rm.q.Busy, rm.q.Problem = "", ""
		rm.ask = a.askStays(rm.q, func(ans AskAnswered) { a.removalAnswered(rm, ans) })
	}
	a.removalSays(rm, why)
	if look == nil || errors.Is(err, netmember.ErrIsHub) || !look.Answered && !rm.sheet {
		return true
	}
	if req.Code == nil {
		rm.why, rm.forHub = "Your recovery sheet removes "+rm.name+" whatever others do, as long as one hub answers."+newSheetWords, false
		if errors.Is(err, netmember.ErrContested) {
			rm.why = "Somebody may be working against this, with " + rm.name + " or another computer of yours. " + rm.why
		}
		for _, id := range rm.also {
			rm.mine[id] = false
		}
	}
	rm.sheet = true
	a.removalChanges(rm, func(q *Ask) { q.List.Open, q.Later.Open = false, true })
	a.removalList(rm, *look, nil)
	return true
}

// removalDone says what the removal of rm with req did, and follows it.
func (a *app) removalDone(rm *removal, req netmember.RemoveRequest, out netmember.Removal) {
	netw := netName(a.net.info)
	var gone, back, others []string
	for _, d := range out.Gone {
		gone = append(gone, a.kakelCalled(d.ID))
		log.Printf("network: removed %s (%s) from %s", gone[len(gone)-1], d.Fingerprint(), netw)
	}
	for _, d := range out.Back {
		back = append(back, a.kakelCalled(d.ID))
	}
	if rm.d.ID == "" {
		others = append(others, rm.name)
	}
	for _, addr := range req.Relays {
		others = append(others, "the hub at "+network.Relay{Address: addr}.Where())
	}
	if req.Look != nil {
		for _, w := range req.Look.Rows {
			switch {
			case w.In == w.Keep || w.ID == rm.addr || w.Kind == netmember.SheetKakel:
			case w.Kind == netmember.SheetPhone && w.Keep:
				back = append(back, a.phoneWas(w.ID))
			case w.Kind == netmember.SheetPhone:
				others = append(others, a.phoneWas(w.ID))
			case w.Kind == netmember.SheetKey:
				others = append(others, "an admin key that belonged to none of your computers")
			case w.Kind == netmember.SheetAddr && w.Keep:
				back = append(back, a.addrCalled(w.Addr))
			case w.Kind == netmember.SheetAddr && slices.ContainsFunc(req.Look.Rows, func(x netmember.SheetRow) bool {
				return x.Kind == netmember.SheetAddr && x.Keep && x.Addr.Addr == w.Addr.Addr
			}):
				// It is put back as it was, which says it.
			case w.Kind == netmember.SheetAddr:
				others = append(others, a.addrCalled(w.Addr))
			case w.Kind == netmember.SheetNames && w.Keep:
				back = append(back, "the names for the phones' addresses")
			case w.Kind == netmember.SheetNames:
				others = append(others, "the names for the phones' addresses")
			case w.Hub.Hub == nil:
				others = append(others, "the hub at "+w.Hub.Where())
			case !slices.ContainsFunc(out.Gone, func(d network.Device) bool { return d.ID == w.Hub.Hub.Device }):
				others = append(others, "the hub at "+w.Hub.Where())
			}
		}
	}
	for _, s := range others {
		log.Printf("network: removed %s from %s", s, netw)
	}
	for _, s := range back {
		log.Printf("network: put %s back in %s", s, netw)
	}
	title := "Removed " + wordsAnd(gone)
	if len(gone) == 0 {
		title = "Removed " + rm.name
	} else if len(gone) > 3 {
		title = "Removed " + gone[0] + " and " + strconv.Itoa(len(gone)-1) + " others"
	}
	var says []string
	say := func(format string, args ...any) { says = append(says, fmt.Sprintf(format, args...)) }
	if len(gone) > 0 {
		is, them := "is", "it"
		if len(gone) > 1 {
			is, them = "are", "them"
		}
		say("%s %s out of %s: the hub refuses %s, your kakels hang up on %s, and what changes from now on is sealed with a new key.", wordsAnd(gone), is, netw, them, them)
	} else {
		say("Your kakels use the other hubs now.")
	}
	if rm.d.ID == "" {
		others = others[1:]
	}
	if len(others) > 0 {
		say("Also removed: %s.", wordsAnd(others))
	}
	if len(back) > 0 {
		say("Put back: %s.", wordsAnd(back))
	}
	if s := a.lostWords(out.Lost); s != "" {
		says = append(says, s)
	}
	if req.Code == nil && rm.d.ID != "" {
		// Whom it let in since the question opened was in no list.
		var since []string
		came, _ := rm.m.CameBy(rm.d.ID)
		for _, c := range came {
			if c.Relay == nil && !slices.ContainsFunc(rm.came, func(x netmember.Came) bool { return cameID(x) == cameID(c) }) {
				since = append(since, a.kakelCalled(c.Device.ID))
			}
		}
		if len(since) > 0 {
			say("%s let in %s while you were looking. Remove %s too, if you don't know it.", a.kakelListed(rm.d.ID), wordsAnd(since), wordsAnd(since))
			log.Printf("network: %s let in %s while its removal was asked about", rm.name, wordsAnd(since))
		}
	}
	if w := netmember.TakeOverWarning(rm.name, out.Missing); w != "" {
		a.post(Notice{Title: "Some of " + rm.name + "'s records may be lost", Body: w, Kind: NoticeFailed})
		if n := a.newsName(rm.d.ID); n != "" {
			if a.netsh.leftNames == nil {
				a.netsh.leftNames = map[string]string{}
			}
			a.netsh.leftNames[rm.d.ID] = n
		}
		a.noteLost(rm.d.ID, out.Missing)
	}
	if out.Code != (network.RecoveryCode{}) {
		a.net.code, a.net.sheet = out.Code.String(), &newSheet{}
	}
	if len(out.Problems) > 0 {
		a.failed(title+", with trouble", strings.Join(append(says, "Not all went well:\n\n"+strings.Join(out.Problems, "\n")), " "))
	} else {
		a.worked(title, strings.Join(says, " "), "")
	}
	for i, d := range out.Gone {
		a.netLetGo(d.ID, capital(gone[i])+" was removed from "+netw+".")
		a.netCarriedGone(d.ID, gone[i])
	}
	if a.net.m == rm.m {
		go a.netLocal(rm.m)
	}
	a.netTell()
	a.netWake()
}
