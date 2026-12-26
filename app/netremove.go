package app

import (
	"cmp"
	"context"
	"crypto/ed25519"
	"errors"
	"fmt"
	"log"
	"os"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/marrasen/kakel/machines"
	"github.com/marrasen/kakel/netmember"
	"github.com/marrasen/kakel/network"
	"github.com/marrasen/kakel/relay"
	"github.com/marrasen/kakel/secrets"
)

// Removing a kakel from the network, and replacing keys. Remove from
// network… on a kakel's card asks first, saying plainly what that kakel
// may already have read and reached, then unlocks the vault for the
// admin key, or asks for the recovery code where this kakel holds none
// or the kakel is the last laptop or desktop. The removed kakel is told
// by the relay, with proof it checks, and leaves: it says "This kakel
// was removed from Home", ends what it had open on your kakels, and
// forgets its copy and its keys.

// The removal and replacement intents.
type (
	// NetworkRemove removes the kakel of the network with device ID
	// Device, after asking.
	NetworkRemove struct{ Device string }
	// NetworkReplaceKeys gives this kakel new keys and a new admin key,
	// after asking.
	NetworkReplaceKeys struct{}
	// NetworkReplaceRelayCert has the relay at Relay make a new
	// certificate and pins it in the roster, after asking.
	NetworkReplaceRelayCert struct{ Relay string }
	// NetworkLeave removes this kakel's own copy of the network and its
	// keys, after asking. No relay needs to answer.
	NetworkLeave struct{}
)

// handleNetworkRemove carries out a removal or replacement intent, and
// reports whether it was one.
func (a *app) handleNetworkRemove(in any) bool {
	switch in := in.(type) {
	case NetworkRemove:
		a.networkRemove(in.Device)
	case NetworkReplaceKeys:
		a.networkReplaceKeys()
	case NetworkReplaceRelayCert:
		a.networkReplaceRelayCert(in.Relay)
	case NetworkLeave:
		a.networkLeave()
	default:
		return false
	}
	return true
}

// netKakelName is what the kakel d is called here: the name it kept
// from being saved here first, as its card shows it, then its own. One
// whose name isn't known has the same one everywhere.
func (a *app) netKakelName(d network.Device) string { return a.kakelCalled(d.ID) }

// kakelCalled is netKakelName by ID, also of one that was in the network
// before.
func (a *app) kakelCalled(id string) string { return cmp.Or(a.newsName(id), netmember.Nameless(id)) }

// kakelListed is kakelCalled for a list, or at the start of a sentence: the
// words for one with no name start with a capital.
func (a *app) kakelListed(id string) string {
	return cmp.Or(a.newsName(id), capital(netmember.Nameless(id)))
}

// removeCarryWait is how long removing a kakel waits for it to take the
// keys carried to it out.
var removeCarryWait = 10 * time.Second

// removeWords says, for the question, what the kakel called name, of
// role, may already have read and reached, and what removing it does.
// carried are the keys carried into its vault.
func removeWords(name string, role network.Role, carried []carriedRec) string {
	could := "open windows on your computers with Everything, and sign in to the shared machines that let it in"
	if role == network.RoleServer {
		could = "sign in to the shared machines it was let into, use your SSH agent while you were connected to it with forwarding on, " +
			"sign in with a key lent to it without asking or for 10 minutes, and use the ports of your computers it turned on"
	}
	s := fmt.Sprintf("%s could see your shared settings: your machines, their addresses, users, folders and host keys. "+
		"It could %s. What it copied, it keeps, removed or not.\n\n", name, could)
	s += "Once removed, it is shut out of the network, and can't read what changes after. " +
		"Its key is taken off the shared machines this kakel reaches, and your forwarded SSH agent stops answering it."
	if role == network.RoleAdmin {
		s += " It can't change who is in the network any more."
	}
	if len(carried) > 0 {
		s += "\n\nIt holds a copy of " + carriedWords(carried) + ". kakel asks it to delete that copy first, " +
			"if it can be reached, and takes the key off the list. Replace the key after: " + name + " may have kept a copy."
	}
	return s
}

// firstAnswer is what the first field of a question held.
func firstAnswer(ans AskAnswered) string {
	if len(ans.Answers) == 0 {
		return ""
	}
	return ans.Answers[0]
}

// capital starts s with a capital, as a sentence shown on its own.
func capital(s string) string {
	first, n := utf8.DecodeRuneInString(s)
	if n == 0 || first == utf8.RuneError {
		return s
	}
	return string(unicode.ToUpper(first)) + s[n:]
}

// lowerFirst is s with its first letter small, to go on in a sentence.
func lowerFirst(s string) string {
	first, n := utf8.DecodeRuneInString(s)
	if n == 0 || first == utf8.RuneError {
		return s
	}
	return string(unicode.ToLower(first)) + s[n:]
}

// netAdminKey is this kakel's admin key, out of the vault v, unlocked.
func (a *app) netAdminKey(v *secrets.Vault) (ed25519.PrivateKey, error) {
	return a.netAdminKeyBy(v.Secret)
}

// netAdminKeyBy is netAdminKey with the secret read by read.
func (a *app) netAdminKeyBy(read func(id string) (string, error)) (ed25519.PrivateKey, error) {
	item := a.net.info.AdminItem
	if item == "" {
		return nil, errors.New("this kakel holds no admin key for the network")
	}
	raw, err := read(item)
	if err != nil {
		return nil, err
	}
	return decodeAdmin(raw)
}

// phonesKeptWords says, for the question, which phones' keys the kakel
// called name keeps, and what that means once it is removed.
func phonesKeptWords(name string, phones []string, byCode bool) string {
	its, them := "the key of "+phones[0], "it"
	if len(phones) > 1 {
		its, them = "the keys of "+wordsAnd(phones), "them"
	}
	s := fmt.Sprintf("%s keeps %s, and whoever has %s can use %s. ", capital(name), its, name, them)
	if byCode {
		return s + "Give " + them + " a new key after, from a laptop or desktop: nobody can show the codes once " + name + " is gone."
	}
	return s + "With new keys, the old ones stop working as " + name + " goes, and kakel shows the new codes after, to scan."
}

// phonesMayHave says that the phones fresh may have the keys made for them
// already, as the removal that gives them isn't known to have gone
// through, and what to do then.
func phonesMayHave(fresh []phoneNew) string {
	var names []string
	for _, n := range fresh {
		names = append(names, n.name)
	}
	s := wordsAnd(names) + " may have its new key already, and its old codes be dead. "
	if len(names) > 1 {
		s = wordsAnd(names) + " may have their new keys already, and their old codes be dead. "
	}
	return s + "If tunnels stop, choose Show the codes again… under Phones once the hubs answer."
}

// phonesFreshFor makes a new key for each of the phones ids, called names,
// and puts it in v.
func (a *app) phonesFreshFor(v *secrets.Vault, ids, names []string) ([]phoneNew, error) {
	var out []phoneNew
	for i, id := range ids {
		n, err := a.phoneKeyMake(v, id, names[i])
		if err != nil {
			for _, n := range out {
				a.phoneItemsOff(n.name, []string{n.item})
			}
			return nil, err
		}
		out = append(out, n)
	}
	return out, nil
}

// phoneFate is what became of a key made for a phone: taken says the
// phone has it, and unused that no phone does. With neither, nobody knows
// yet, and the key stays until the clean-up finds out.
type phoneFate struct{ taken, unused bool }

// phonesFates is what became of the keys fresh after a removal that was
// to give them to their phones. A key m doesn't know its phone to have is
// asked about: the relay may have taken the version, and this kakel not
// have kept it.
func phonesFates(ctx context.Context, m *netmember.Member, fresh []phoneNew) []phoneFate {
	out, away := make([]phoneFate, len(fresh)), false
	for i, n := range fresh {
		if out[i].taken = phoneHasKey(m, n); out[i].taken || away {
			continue
		}
		out[i].taken, out[i].unused = phoneKeyAsked(ctx, m, n)
		// A relay that can't be asked is not asked about each.
		away = !out[i].taken && !out[i].unused
	}
	return out
}

// phonesRekeyed follows a removal that was to give the phones fresh, whose
// keys are in the secrets already, their new keys, and failed with err,
// nil when it stands. fates are what became of each key. Those that took
// them have their codes shown, one phone after the other.
func (a *app) phonesRekeyed(m *netmember.Member, fresh []phoneNew, fates []phoneFate, behind, err error) {
	l := &a.net.phoneList
	for _, n := range fresh {
		delete(l.making, n.id)
	}
	if len(fresh) == 0 || a.net.m != m || errors.Is(err, netmember.ErrUnsure) {
		// Not known yet: the keys stay, and the clean-up takes out those no
		// phone has in the end.
		return
	}
	a.phoneRosterNow(m)
	var names, unknown []string
	for i, n := range fresh {
		switch {
		case fates[i].taken:
			log.Printf("network: gave the phone %s a new key, which this kakel keeps", n.name)
			names = append(names, n.name)
			l.queue = append(l.queue, n)
		case fates[i].unused:
			a.phoneItemsOff(n.name, []string{n.item})
		default:
			unknown = append(unknown, n.name)
			log.Printf("network: the new key made for %s stays in your secrets until every hub says whether a phone has it", n.name)
		}
	}
	if len(unknown) > 0 && err == nil {
		has, key := "has a new key", "the new key"
		if len(unknown) > 1 {
			has, key = "have new keys", "the new keys"
		}
		a.failed("Not known yet whether "+wordsAnd(unknown)+" "+has, "kakel keeps "+key+" in your secrets until every hub says. Then choose Show the codes again… under Phones.")
	}
	if len(names) == 0 {
		return
	}
	if behind != nil {
		a.failed("The old phone keys still work on a hub", phoneBehindWords(behind))
	}
	a.phoneSend(m)
	a.handle(ShowSettings{Tab: SettingsTabNetwork})
	a.phoneShowQueued()
}

// netLetGo ends every connection here to the kakel device: it is not in
// the network any more. Its window, with the files, tunnels and servers
// that ride it, ends, a reconnect on its way or asked about stops, and
// a dial on its way is given up. With why set, the panes on it end
// saying why, with nothing to reconnect to: those that ended before
// too, which offered Reconnect.
func (a *app) netLetGo(device, why string) {
	if a.machines == nil {
		return
	}
	id := machines.NetID(device)
	delete(a.startReconnect, id)
	if why != "" {
		var ended []string
		name := a.machines.Name(id)
		if name == "" || name == string(id) {
			name = a.kakelCalled(device)
		}
		for i, p := range a.st.Panes {
			if p.Machine.Of(id) {
				a.removedFrom[p.ID] = why
				// Its tab keeps saying where it ran, once the machine is
				// gone from the list (#475).
				a.st.Panes[i].Gone = name
				if p.Ended {
					ended = append(ended, p.ID)
				}
			}
		}
		for _, pid := range ended {
			a.endPane(pid, true)
		}
	}
	m := a.machines.Get(id)
	if m.Window == nil && m.Dialing == nil && a.rejoins[id] == nil && m.Lost == nil {
		return
	}
	a.withdrawLost(id)
	if r := a.rejoins[id]; r != nil {
		// Not tried again: its panes end with the window.
		if r.start {
			a.machines.At(id).Dropped = false
		}
		a.giveUpRejoin(id)
	}
	if m.Dialing != nil {
		m.Dialing()
	}
	if m.Window != nil {
		if err := a.disconnectWindow(id); err != nil {
			log.Printf("network: end the window on %s, taken off the roster: %v", a.machines.Name(id), err)
		}
	}
}

// netRemoved lets go of the network m, which took this kakel out: what
// is open on its kakels ends, its copy and its keys are forgotten, and
// a notice says so.
func (a *app) netRemoved(m *netmember.Member) {
	if a.net.m != m {
		return
	}
	name := netName(a.net.info)
	a.netLeave(m, "was removed from "+name, false, func(stays []string) {
		body := "Another kakel of yours took it out of the network. Its copy of the network and its keys are forgotten; to come back, join with a new invite."
		if len(stays) > 0 {
			body = "Another kakel of yours took it out of the network. To come back, join with a new invite.\n\n" + strings.Join(stays, "\n\n")
		}
		a.post(Notice{Title: "This kakel was removed from " + name, Body: body, Kind: NoticeFailed, Key: netRemovedKey})
		a.net.removedSaid = true
	})
}

// netRemovedKey keys the notice that this kakel was removed from its network:
// it goes once this kakel is in one again (netTake).
const netRemovedKey = "net-removed"

// networkLeave asks, then removes this kakel's own copy of the network. It is
// the way out when nobody can remove this kakel, or tell it that it was
// removed: the others aren't asked, and nothing needs to answer.
func (a *app) networkLeave() {
	m, r := a.net.m, a.net.roster
	if m == nil {
		a.failed("Couldn't leave the network", errNotInNetwork.Error())
		return
	}
	name := netName(a.net.info)
	text, ends := a.leaveWords(name, r)
	a.askStays(Ask{Title: "Leave " + name + "?", Text: text, Yes: "Leave", No: "Cancel", Danger: true, Wide: true}, func(ans AskAnswered) {
		if !ans.Yes || a.net.m != m {
			return
		}
		a.secretsLeave(m, func() {
			if a.net.m != m {
				return
			}
			a.netLeave(m, "left "+name, true, func(stays []string) {
				switch {
				case len(stays) > 0:
					a.failed("Left "+name+", but not all of it is removed", strings.Join(stays, "\n\n"))
				case ends:
					a.worked("Left "+name, "Its copy, its keys and its hub are removed.", "")
				default:
					a.worked("Left "+name, "This kakel's copy and its keys are removed. To come back, join with a new invite.", "")
				}
			})
		})
	})
}

// leaveWords is what leaving the network called name means, r its roster, nil
// when that isn't known. ends says that nothing is left of the network then.
func (a *app) leaveWords(name string, r *network.Roster) (text string, ends bool) {
	parts := []string{"Removes this kakel's copy of " + name + " and its keys from this computer. Windows open on your other computers are closed. " +
		"To come back, join with a new invite."}
	say := func(s string) { parts = append(parts, s) }
	if r != nil {
		after := r.Next()
		_, listed := after.Drop(a.net.info.Device)
		_, named := a.hubNamed(r)
		hub := named || a.hub.srv != nil
		only := named && len(r.Relays) == 1
		laptops, last := after.AdminDevices() > 0, a.net.info.AdminItem != "" && after.AdminDevices() == 0
		phones := func(s string) string {
			if len(r.Phones) == 0 {
				return ""
			}
			return s
		}
		ends = only && listed && len(after.Devices) == 0
		switch {
		case ends:
			parts = []string{name + " ends: this is its last computer and its only hub. Its copy, its keys and its hub are removed from this computer. " +
				"Your recovery sheet can't bring it back" + phones(", and your phones can't connect any more") + "."}
		case only && !laptops:
			say(name + " ends: this is its last laptop or desktop and its only hub. Your recovery sheet can't bring it back" +
				phones(", and your phones can't connect any more") + ". Leave it on your servers too.")
		case only:
			say("This computer is the only hub of " + name + ", and the hub is removed too. Click Move the hub here… on another laptop or desktop first. " +
				"Without that, one of them has to become the hub with your recovery sheet" + phones(", and your phones need new codes") + ".")
		case hub:
			say("The hub on this computer is removed too, and with it every way through it.")
		}
		if listed && laptops {
			say("Your other computers still list this one: remove it there too.")
		}
		if last && !only {
			say("This is the last laptop or desktop in " + name + ": after this, only your recovery sheet can change the network.")
		}
	}
	if n := a.net.waiting; n > 0 && !ends {
		say(map[bool]string{true: "1 change made here was never sent, and is lost.", false: strconv.Itoa(n) + " changes made here were never sent, and are lost."}[n == 1])
	}
	if a.net.info.AdminItem != "" {
		if _, err := a.vaultOpen(); err != nil {
			log.Printf("network: leave %s: its keys would stay in the secrets: %v", name, err)
			say("Your secrets are locked: unlock them first, or the keys of " + name + " stay in them.")
		}
	}
	return strings.Join(parts, "\n\n"), ends
}

// netLeave lets go of the network m, and removes its copy and its keys. did
// is what this kakel did, as the windows that end say. own says that the user
// had it leave: the folder of its hub goes too then. What stays on this
// computer is said to done, each in words that say what to do.
func (a *app) netLeave(m *netmember.Member, did string, own bool, done func(stays []string)) {
	name, info, r := netName(a.net.info), m.Told(), a.net.roster
	why := func(dev string) string {
		far := "that kakel"
		if a.machines != nil {
			far = a.machines.Name(machines.NetID(dev))
		}
		return "This kakel " + did + ", so it may not reach " + far + " any more."
	}
	if r != nil {
		for _, d := range r.Devices {
			a.netLetGo(d.ID, why(d.ID))
		}
	}
	if a.machines != nil {
		// The kakels the roster held before, their windows too.
		var devs []string
		a.machines.Each(func(id machines.ID, _ *machines.Machine) {
			if dev, ok := id.NetDevice(); ok {
				devs = append(devs, dev)
			}
		})
		for _, dev := range devs {
			a.netLetGo(dev, why(dev))
		}
	}
	a.netDrop()
	var stays []string
	stay := func(what string, err error) {
		log.Printf("network: out of %s: %s (%v)", name, strings.ReplaceAll(what, "\n", " "), err)
		stays = append(stays, what)
	}
	a.netForget(m, func() {
		for _, dir := range a.hubLeft(info.Network) {
			err := errors.New("another kakel had this one leave")
			if own {
				if err = os.RemoveAll(dir); err == nil {
					log.Printf("hub: left %s, so its folder %s is deleted", name, dir)
					continue
				}
			}
			stay("The folder of its hub, with the hub's keys, is still there. Delete it yourself: "+dir, err)
		}
	}, func(err error) {
		if err != nil {
			stay("This kakel's copy of "+name+" is still there. Delete the folder yourself, with kakel closed: "+m.Dir, err)
		}
		if err := a.netKeysOff(info, r); err != nil {
			keys := "the network admin key"
			if r != nil && len(r.Phones) > 0 {
				keys += " and the phone keys"
			}
			stay("The keys of "+name+" are still in your secrets. Unlock those, and remove "+keys+" there.", err)
		}
		done(stays)
	})
}

// netForget removes the copy of the network m, which this kakel let go of
// (netDrop), runs also beside it, off the program's goroutine, and then done.
// Until then this kakel is in no network, and can't join or make another:
// whenOut has that wait.
func (a *app) netForget(m *netmember.Member, also func(), done func(err error)) {
	a.net.leaving = true
	a.netStep(func(context.Context) error {
		err := m.Leave()
		if errors.Is(err, netmember.ErrNotOurs) {
			// Nothing of m is left here.
			log.Printf("network: leave %s: %v", netName(m.Told()), err)
			err = nil
		}
		if also != nil {
			also()
		}
		return err
	}, func(err error) {
		a.net.leaving = false
		done(err)
		if then := a.net.whenOut; then != nil {
			a.net.whenOut = nil
			then()
		}
	})
	a.showNetwork()
}

// whenOut runs then once this kakel is out of the network it is leaving, and
// reports whether that is still to come.
func (a *app) whenOut(then func()) bool {
	if a.net.leaving {
		a.net.whenOut = then
	}
	return a.net.leaving
}

// netKeysOff takes the keys of the network that this kakel was in as info says
// out of the secrets: its admin key, this computer's vault keys, and those of its phones. r is the roster
// it held. A phone's key that another kakel of the network made, which shares
// these secrets, is that one's.
func (a *app) netKeysOff(info netmember.Info, r *network.Roster) error {
	if info.AdminItem == "" {
		// It was let in as a server, and kept none there.
		return nil
	}
	v, err := a.vaultOpen()
	if err != nil {
		return err
	}
	items, err := v.Items()
	if err != nil {
		return err
	}
	for _, it := range items {
		others := false
		if r != nil && it.Device != info.Device {
			_, others = r.Device(it.Device)
		}
		if it.ID != info.AdminItem && it.ID != info.NextAdminItem && (it.Kind != secrets.PhoneKey || it.Network != info.Network || others) {
			continue
		}
		if e := v.Remove(it.ID); e != nil && !errors.Is(e, secrets.ErrNoSuchItem) {
			err = errors.Join(err, fmt.Errorf("%s: %w", it.Name, e))
		}
	}
	for _, item := range vaultItems(info) {
		if item == "" {
			continue
		}
		if e := v.Remove(item); e != nil && !errors.Is(e, secrets.ErrNoSuchItem) {
			err = errors.Join(err, fmt.Errorf("the vault key: %w", e))
		}
	}
	a.showVault()
	return err
}

// netLeftovers does, on the program's goroutine, what a removal or key
// replacement that was cut short and finished later left: the new
// recovery code is shown, admin keys the roster doesn't name leave the
// vault, and new keys are served and reached with.
func (a *app) netLeftovers(m *netmember.Member, left netmember.Leftovers) {
	if code := left.Code.String(); left.HasCode && a.net.code != code && a.net.codeKept != code && a.steps.Made != "" && a.steps.At == StepRecovery {
		a.stepsSheet(left.Code)
	} else if left.HasCode && a.net.code != code && a.net.codeKept != code {
		log.Printf("network: a change signed with the recovery code was cut short, and went through; the new recovery code is shown in Settings › Network")
		a.net.code = left.Code.String()
		a.post(Notice{Title: "Save the new recovery code",
			Body: "kakel stopped before it could show it, and the change it belongs to went through: the old recovery code no longer works. The new one is in Settings › Network.",
			Kind: NoticePlain})
		a.showNetwork()
	}
	a.netDropLeftItems(left)
	if left.KeysReplaced && a.net.m == m {
		log.Printf("network: a key replacement cut short went through; this kakel's device key is now %s", m.Fingerprint())
		a.netUnserve()
		a.netTake(m)
	}
}

// netDropLeftItems takes out of the vault the admin and vault keys a removal or
// key replacement left that the roster will never name. It is safe
// whatever became of the network, so it runs even when the leftovers
// came too late for anything else.
func (a *app) netDropLeftItems(left netmember.Leftovers) {
	for _, item := range left.DropAdminItems {
		a.dropAdminItem(item)
	}
}

// finishKeysWithin is how long one try to finish a key replacement takes.
const finishKeysWithin = time.Minute

// netAskRemoval asks the relay, which refused this kakel, whether it was
// taken out of the network, and takes its proof when it was.
func (a *app) netAskRemoval(ctx context.Context, m *netmember.Member) {
	var left netmember.Leftovers
	var proof []network.SignedRoster
	err := a.net.mu.Do(ctx, func(ctx context.Context) (err error) {
		// A key replacement whose answer was lost is finished here: the
		// relay refuses the old keys once it holds the roster naming the
		// new, so no sync starts until this kakel moves to them.
		_ = netmember.Part(ctx, finishKeysWithin, "", func(ctx context.Context) error {
			m.FinishKeys(ctx)
			return nil
		})
		left = m.TakeLeftovers()
		proof, err = m.RemovalProof(ctx)
		return err
	})
	a.events <- func() {
		if a.net.m == m {
			a.netLeftovers(m, left)
		} else {
			a.netDropLeftItems(left)
		}
	}
	if err != nil || len(proof) == 0 {
		return
	}
	a.netTakeRemoval(ctx, m, proof)
}

// netTakeRemoval takes the relay's word that this kakel was removed,
// checked: the roster versions it sent must take it out.
func (a *app) netTakeRemoval(ctx context.Context, m *netmember.Member, proof []network.SignedRoster) {
	var removed bool
	err := a.net.mu.Do(ctx, func(ctx context.Context) error {
		return netmember.Part(ctx, time.Minute, "", func(ctx context.Context) (err error) {
			removed, err = m.TakeRemoval(ctx, proof)
			return err
		})
	})
	if err != nil {
		log.Printf("network: %v", err)
	}
	if removed {
		a.events <- func() { a.netRemoved(m) }
	}
}

// networkReplaceKeys asks, then gives this kakel new keys and a new
// admin key in the vault in place of the old.
func (a *app) networkReplaceKeys() {
	m := a.net.m
	what := "Couldn't replace this kakel's keys"
	switch {
	case m == nil || !m.Joined():
		a.failed(what, errNotInNetwork.Error())
		return
	case a.net.info.Role != network.RoleAdmin || a.net.info.AdminItem == "":
		a.failed(what, capital(netmember.ErrServerKeys.Error()))
		return
	case a.net.busy != "":
		a.failed(what, "Wait for "+a.net.busy+" to finish.")
		return
	}
	q := Ask{
		Title: "Replace this kakel's keys?",
		Text: "kakel makes new keys for this kakel, and a new admin key, and signs them into the roster in place of the old. " +
			"The old ones are refused from then on, and the network's data key is replaced too. " +
			"Your other computers follow with no question; windows open between them connect again.",
		Yes: "Replace keys", Icon: "key-round",
	}
	go func() {
		ans, err := a.ask(a.ctx, q)
		a.events <- func() {
			if err != nil || !ans.Yes || a.net.m != m {
				return
			}
			a.withSecrets(what, func(v *secrets.Vault) error {
				admin, err := a.netAdminKey(v)
				if err != nil {
					return err
				}
				return a.netReplaceKeys(m, v, admin)
			})
		}
	}()
}

// netReplaceKeys replaces this kakel's keys, the new admin key kept in
// the vault v first, and the old one taken out once the roster names
// the new.
func (a *app) netReplaceKeys(m *netmember.Member, v *secrets.Vault, admin ed25519.PrivateKey) error {
	newAdmin, err := netmember.NewAdminKey()
	if err != nil {
		return err
	}
	name := netName(a.net.info)
	it, err := v.Put(secrets.Item{Name: "Network admin key: " + name, Kind: secrets.NetworkAdminKey,
		Notes: "Signs which kakels are in the network " + name + "."}, encodeAdmin(newAdmin))
	if err != nil {
		return err
	}
	req := netmember.KeyReplacement{Unlocked: netmember.Unlocked{Admin: admin}, Admin: newAdmin, AdminItem: it.ID}
	if a.net.info.VaultItem != "" {
		req.Unlocked.Vault, req.Old = a.netVaultKeys(v)
		if req.Vault, req.VaultItem, err = a.vaultKeyMake(v); err != nil {
			return errors.Join(err, v.Remove(it.ID))
		}
	}
	old := a.net.info.AdminItem
	a.net.busy = "Replacing this kakel's keys…"
	a.showNetwork()
	var took bool
	a.netStep(func(ctx context.Context) error {
		var err error
		took, err = m.ReplaceKeysWith(ctx, req)
		if took {
			m.Change(func(i *netmember.Info) { i.AdminItem, i.NextAdminItem = it.ID, "" })
			if serr := m.Save(); serr != nil {
				err = errors.Join(err, serr)
			}
		}
		return err
	}, func(err error) {
		a.net.busy = ""
		if !took && errors.Is(err, netmember.ErrUnsure) {
			// The roster may name the new admin key: it stays in the
			// vault until a later refresh knows (netLeftovers).
			a.failed("Not known yet whether this kakel's keys were replaced", capital(err.Error()))
			return
		}
		if !took {
			a.dropNetItems(it.ID, req.VaultItem)
			a.failed("Couldn't replace this kakel's keys", capital(err.Error()))
			return
		}
		a.dropAdminItem(old)
		log.Printf("network: replaced this kakel's keys; its device key is now %s", m.Fingerprint())
		refused := "The old keys are refused."
		if away := m.OldKeysFor(); len(away) > 0 {
			// Each still lets the old device key in until it is reached.
			refused = oldKeysWords(a.relaysWhere(away))
			log.Printf("network: %s", refused)
		}
		if err != nil {
			a.failed("Replaced this kakel's keys, with trouble", capital(err.Error())+" "+refused)
		} else {
			a.worked("Replaced this kakel's keys", "Its device key is now "+m.Fingerprint()+". "+refused, "")
		}
		if a.net.m == m {
			// Its keys and device ID changed: served and reached again
			// with the new ones.
			a.netUnserve()
			a.netTake(m)
		}
	})
	return nil
}

// networkReplaceRelayCert asks, then has the relay at addr make a new
// certificate and pins it in the roster.
func (a *app) networkReplaceRelayCert(addr string) {
	m := a.net.m
	what := "Couldn't replace the hub's certificate"
	switch {
	case m == nil || !m.Joined():
		a.failed(what, errNotInNetwork.Error())
		return
	case a.net.info.Role != network.RoleAdmin || a.net.info.AdminItem == "":
		a.failed(what, "Only a laptop or desktop holding the network's admin key replaces the hub's certificate.")
		return
	case a.net.busy != "":
		a.failed(what, "Wait for "+a.net.busy+" to finish.")
		return
	}
	q := Ask{
		Title: "Replace the certificate of the hub at " + a.relayWhere(addr) + "?",
		Text: "The hub makes a new certificate, and this kakel signs its fingerprint into the roster in place of the old. " +
			"Your computers follow with no question. The old certificate keeps answering until every kakel has moved, or a week has passed.",
		Yes: "Replace certificate", Icon: "refresh-cw",
	}
	go func() {
		ans, err := a.ask(a.ctx, q)
		a.events <- func() {
			if err != nil || !ans.Yes || a.net.m != m {
				return
			}
			a.withSecrets(what, func(v *secrets.Vault) error {
				admin, err := a.netAdminKey(v)
				if err != nil {
					return err
				}
				a.net.busy = "Replacing the hub's certificate…"
				a.showNetwork()
				var pin []byte
				a.netStep(func(ctx context.Context) error {
					var err error
					pin, err = m.ReplaceRelayCert(ctx, addr, admin)
					return err
				}, func(err error) {
					a.net.busy = ""
					if err != nil {
						a.failed(what, capital(err.Error()))
						return
					}
					log.Printf("network: the certificate of the hub at %s is now %s", a.relayWhere(addr), relay.Fingerprint(pin))
					a.worked("Replaced the certificate of the hub at "+a.relayWhere(addr), "Its fingerprint is now "+relay.Fingerprint(pin)+".", "")
					if a.net.m == m {
						go a.netLocal(m)
					}
				})
				return nil
			})
		}
	}()
}

// oldKeysWords says that the relays at wheres, each as relayWhere says
// it, couldn't be reached and let a kakel's old keys in until they are.
// A hub with no public name is "the hub", never "the relay at the hub".
func oldKeysWords(wheres []string) string {
	named := make([]string, len(wheres))
	for i, w := range wheres {
		named[i] = "the hub at " + w
		if w == "the hub" {
			named[i] = w
		}
	}
	return capital(strings.Join(named, " and ")) + " couldn't be reached, and lets the old keys in until it is. " +
		"If it is gone for good, take it off the network."
}
