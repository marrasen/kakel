package app

import (
	"context"
	"errors"
	"fmt"
	"log"
	"slices"
	"strings"
	"time"

	"github.com/marrasen/kakel/netmember"
	"github.com/marrasen/kakel/network"
	"github.com/marrasen/kakel/secrets"
)

// The question that removes a kakel stays open until the kakel is out. The
// admin key does it as a rule. It may fail: somebody who has a computer of
// the user's has an admin key as well, and may work against it. Then the
// question folds a field open for the recovery sheet, which always does it
// while one live hub is reached (netmember/sheet.go), and says what the sheet
// undoes.

// removal is the removal of a kakel that its user is asked about.
type removal struct {
	m    *netmember.Member
	d    network.Device
	name string
	// ask is the question's ID, 0 once it is closed, and q the question.
	ask uint64
	q   Ask
	// opened is the roster the user saw as it opened. since is the version
	// what the sheet signs goes on from, and shown what the user saw of a
	// split (netmember.RemoveRequest).
	opened *network.Roster
	since  []byte
	shown  string
	// phones are the phones to give new keys, when that is ticked, and came
	// what the kakel let in, each with a box to tick.
	phones, names []string
	came          []netmember.Came
	// sheet says the field for the recovery sheet is open, and why says why.
	sheet bool
	why   string
}

// cameLately is how long after a kakel let something in that is offered
// ticked, as it is removed. Of a computer stolen now, that is what whoever has
// it did. What came before is the user's own, as a rule: a laptop that is
// given away may have let in all the others.
const cameLately = 30 * 24 * time.Hour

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
	a.removalAsk(&removal{m: m, d: d, name: a.netKakelName(d), opened: r, since: r.Hash(), shown: a.splitShown()})
}

// removalAsk opens the question of rm.
func (a *app) removalAsk(rm *removal) {
	after := rm.opened.Next()
	after.Drop(rm.d.ID)
	byCode := a.net.info.AdminItem == "" || after.AdminDevices() == 0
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
	q := Ask{
		Title: fmt.Sprintf("Remove %s from %s?", name, netName(a.net.info)),
		Text:  removeWords(name, rm.d.Role, a.net.keys.auth.Carried[rm.d.ID]),
		Facts: []AskFact{{Label: "Device key", Name: rm.d.Fingerprint(), Note: name + ", a " + roleWords(rm.d.Role)}},
		Yes:   "Remove", No: "Cancel", Danger: true, Wide: true,
		Later: AskLater{Prompt: "Recovery sheet"},
	}
	if len(rm.phones) > 0 {
		q.Text += "\n\n" + phonesKeptWords(name, rm.names, a.net.info.AdminItem == "")
		if a.net.info.AdminItem == "" {
			rm.phones, rm.names = nil, nil
		} else {
			// Ticked as it opens: the keys are on the kakel being removed.
			q.Ticks, q.Ticked = []string{"Give them new keys here"}, []bool{true}
		}
	}
	if len(rm.came) > 0 {
		q.Text += "\n\n" + capital(name) + " let others into the network, or added a hub. If somebody else had " + name + ", they may be theirs: those ticked go with it."
	}
	for _, c := range rm.came {
		q.Ticks = append(q.Ticks, a.cameWords(c, netmember.Now()))
		q.Ticked = append(q.Ticked, !c.At.IsZero() && netmember.Now().Sub(c.At) < cameLately)
	}
	if byCode {
		why := name + " is the last laptop or desktop: only your recovery sheet removes it."
		if a.net.info.AdminItem == "" {
			why = "This kakel holds no admin key, so your recovery sheet signs the removal."
		}
		rm.sheet = true
		q.Later.Open, q.Later.Text = true, why+" A new sheet replaces it, shown once."
	}
	rm.q = q
	rm.ask = a.askStays(q, func(ans AskAnswered) { a.removalAnswered(rm, ans) })
	if byCode {
		// What the sheet undoes is asked for while the user reads.
		a.removalLook(rm, q.Later.Text, nil)
	}
}

// cameWords names c, what a kakel let in, and when, for its box to tick.
func (a *app) cameWords(c netmember.Came, now time.Time) string {
	s := "Remove "
	if c.Relay != nil && c.Relay.Hub != nil {
		s = "Take off " + a.hubCalled(*c.Relay)
	} else if c.Relay != nil {
		s = "Take off the relay at " + c.Relay.Where()
	} else {
		s += a.netKakelName(c.Device) + " too"
	}
	if c.At.IsZero() {
		return s
	}
	return s + ", here since " + hubSinceWords(c.At, now)
}

// removalAnswered takes an answer to the question of rm.
func (a *app) removalAnswered(rm *removal, ans AskAnswered) {
	if !ans.Yes {
		rm.ask = 0
		return
	}
	i := slices.IndexFunc(a.st.Asks, func(q Ask) bool { return q.ID == rm.ask })
	if a.net.m != rm.m || i < 0 || a.st.Asks[i].Busy != "" {
		return
	}
	says := func(problem string) { a.askChanges(rm.ask, func(q *Ask) { q.Busy, q.Problem = "", problem }) }
	if a.net.busy != "" {
		says("Wait for " + strings.TrimSuffix(a.net.busy, "…") + " to finish, and then try again.")
		return
	}
	ticked := func(i int) bool { return i < len(ans.Answers) && ans.Answers[i] == "yes" }
	first := 0
	if len(rm.phones) > 0 {
		first = 1
	}
	req := netmember.RemoveRequest{Device: rm.d.ID, Since: rm.since, Shown: rm.shown}
	hub := false
	for i, c := range rm.came {
		if !ticked(first + i) {
			continue
		}
		if c.Relay != nil {
			req.Relays = append(req.Relays, c.Relay.Address)
			hub = hub || c.Relay.Hub != nil
			continue
		}
		req.Also = append(req.Also, c.Device.ID)
		hub = hub || slices.ContainsFunc(rm.opened.Relays, func(rl network.Relay) bool { return rl.Hub != nil && rl.Hub.Device == c.Device.ID })
	}
	if now := a.net.roster; now != nil {
		// Whom it let in since the question opened goes too.
		came, _ := rm.m.CameBy(rm.d.ID)
		for _, c := range came {
			if _, before := rm.opened.Device(c.Device.ID); c.Relay == nil && !before && !slices.Contains(req.Also, c.Device.ID) {
				req.Also = append(req.Also, c.Device.ID)
			}
		}
	}
	if hub && !rm.sheet {
		// An admin key takes off no hub that doesn't say yes itself.
		rm.sheet = true
		a.removalLook(rm, "A hub goes with "+rm.name+", and only your recovery sheet takes a hub off that doesn't say yes to it itself. A new sheet replaces it, shown once.", req.Also)
		return
	}
	if rm.sheet {
		code, err := network.FindRecoveryCode(ans.Later)
		if err != nil {
			says("There is no recovery code in that: copy the whole sheet, or type its code.")
			return
		}
		req.Code = &code
	}
	rekey := len(rm.phones) > 0 && ticked(0)
	if req.Code != nil && !rekey {
		a.netRemove(rm, req)
		return
	}
	a.askChanges(rm.ask, func(q *Ask) { q.Busy, q.Problem = "Unlock your secrets…", "" })
	a.withSecretsOr("Couldn't remove "+rm.name, func(v *secrets.Vault) error {
		err := func() error {
			if a.net.m != rm.m {
				return errors.New("this kakel left the network")
			}
			if req.Code == nil {
				admin, err := a.netAdminKey(v)
				if err != nil {
					return err
				}
				req.Admin = admin
			}
			if !rekey {
				a.netRemove(rm, req)
				return nil
			}
			fresh, err := a.phonesFreshFor(v, rm.phones, rm.names)
			if err != nil {
				return err
			}
			req.PhoneKeys = map[string][]byte{}
			for _, n := range fresh {
				req.PhoneKeys[n.id] = n.public
			}
			a.netRemove(rm, req, fresh...)
			return nil
		}()
		if err != nil {
			says(capital(err.Error()) + ".")
		}
		return nil
	}, func() { says("") })
}

// removalLook asks the hubs what the sheet would undo, and opens the field
// for it in the question of rm, under why and the answer.
func (a *app) removalLook(rm *removal, why string, also []string) {
	var look netmember.SheetLook
	rm.why = why
	a.askChanges(rm.ask, func(q *Ask) {
		q.Problem, q.Later.Open, q.Later.Text = "", true, why+"\n\nkakel asks your hubs what the sheet would undo…"
	})
	a.netStep(func(ctx context.Context) (err error) {
		look, err = rm.m.BeforeSheet(ctx, rm.since, append([]string{rm.d.ID}, also...)...)
		return err
	}, func(err error) {
		if a.net.m != rm.m {
			return
		}
		if err != nil {
			log.Printf("network: look at what the hubs hold before the recovery sheet signs: %v", err)
			look.More = true
		}
		a.removalShows(rm, look)
	})
}

// removalShows says in the question of rm, over the field for the sheet, why
// the sheet is wanted and what look says it undoes.
func (a *app) removalShows(rm *removal, look netmember.SheetLook) {
	rm.shown = ""
	if look.Parted {
		rm.shown = look.Split.Shown
	}
	text := rm.why
	if s := a.sheetUndoes(rm, look); s != "" {
		text += "\n\n" + s
	}
	a.askChanges(rm.ask, func(q *Ask) { q.Later.Open, q.Later.Text = true, text })
}

// sheetUndoes says whom any side took off or let in, as the user is to know
// before the sheet signs, or that it can't be known, and why.
func (a *app) sheetUndoes(rm *removal, look netmember.SheetLook) string {
	var out []string
	say := func(format string, args ...any) { out = append(out, fmt.Sprintf(format, args...)) }
	both := func(who string, removed, added []string, then string) {
		switch {
		case len(removed) > 0 && len(added) > 0:
			say("%s removed %s, and let in %s. %s", who, wordsAnd(removed), wordsAnd(added), then)
		case len(removed) > 0:
			say("%s removed %s. %s", who, wordsAnd(removed), then)
		case len(added) > 0:
			say("%s let in %s. %s", who, wordsAnd(added), then)
		}
	}
	if now, err := rm.m.Roster(); err == nil {
		// What stands, as somebody else signed after it.
		var lost, got []string
		for _, d := range rm.opened.Devices {
			if _, in := now.Device(d.ID); !in && d.ID != rm.d.ID {
				lost = append(lost, a.netKakelName(d))
			}
		}
		for _, d := range now.Devices {
			if _, in := rm.opened.Device(d.ID); !in {
				got = append(got, a.netKakelName(d))
			}
		}
		lost = slices.DeleteFunc(lost, func(n string) bool { return slices.Contains(look.Removed, n) })
		got = slices.DeleteFunc(got, func(n string) bool { return slices.Contains(look.Added, n) })
		both("Since you opened this, your computers", lost, got, "That stays so.")
	}
	both("Since you opened this, an admin key", look.Removed, look.Added, "The sheet undoes what "+rm.name+" did of it.")
	if look.Parted {
		sp := look.Split
		both("On another side of the network, somebody", sp.Removed, sp.Added, "The sheet undoes that.")
		both("On this side, your computers", sp.OursRemoved, sp.OursAdded, "That stays so.")
		if sp.Unread {
			say("One side of the network can't be read in full, as what it handed over doesn't reach back to where the two parted. So kakel can't say whom it removed or let in.")
		}
		look.More = look.More || sp.More
	}
	if look.More {
		say("More was changed than is listed here, so look at who is in the network after.")
	}
	if len(look.Silent) > 0 {
		var names []string
		for _, rl := range look.Silent {
			if rl.Hub == nil || rl.Hub.Device != rm.d.ID {
				names = append(names, a.hubCalled(rl))
			}
		}
		if len(names) > 0 {
			say("%s can't be asked now, so kakel can't say what was changed there.", capital(wordsAnd(names)))
		}
	}
	return strings.Join(out, " ")
}

// removalWent takes how a removal of rm with req ended, with err, and reports
// whether the question goes on: it says what is wrong, and opens the field
// for the sheet. look is what the hubs held then.
func (a *app) removalWent(rm *removal, req netmember.RemoveRequest, look netmember.SheetLook, err error) bool {
	switch {
	case err == nil, errors.Is(err, netmember.ErrUnsure), errors.Is(err, netmember.ErrNotListed), errors.Is(err, netmember.ErrRemoveSelf),
		a.net.m != rm.m:
		if rm.ask != 0 {
			a.dropAsk(rm.ask)
			rm.ask = 0
		}
		return false
	}
	if rm.ask == 0 {
		// It was closed meanwhile: what is left to do is asked again.
		rm.ask = a.askStays(rm.q, func(ans AskAnswered) { a.removalAnswered(rm, ans) })
	}
	why := capital(err.Error()) + "."
	a.askChanges(rm.ask, func(q *Ask) { q.Busy, q.Problem = "", why })
	switch {
	case errors.Is(err, netmember.ErrIsHub):
		return true
	case !look.Answered:
		a.askChanges(rm.ask, func(q *Ask) {
			q.Problem += " No hub or relay of the network answers now. Try again once one does."
		})
		if !rm.sheet {
			return true
		}
	}
	if errors.Is(err, netmember.ErrSplitChanged) {
		if r, rerr := rm.m.Roster(); rerr == nil {
			rm.since = r.Hash()
		}
	}
	if req.Code == nil {
		rm.why = "Somebody may be working against this, with " + rm.name + " or another computer of yours. " +
			"Your recovery sheet removes " + rm.name + " whatever they do, as long as one hub answers. A new sheet replaces it, shown once."
	}
	rm.sheet = true
	a.removalShows(rm, look)
	return true
}
