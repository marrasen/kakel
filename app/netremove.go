package app

import (
	"context"
	"crypto/ed25519"
	"errors"
	"fmt"
	"log"
	"net"
	"slices"
	"strings"
	"time"

	"github.com/marrasen/kakel/machines"
	"github.com/marrasen/kakel/netmember"
	"github.com/marrasen/kakel/network"
	"github.com/marrasen/kakel/relay"
	"github.com/marrasen/kakel/remote"
	"github.com/marrasen/kakel/secrets"
	"github.com/marrasen/kakel/serve"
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
	default:
		return false
	}
	return true
}

// netKakelName is what the kakel d is called here: the name it kept
// from being saved here first, as its card shows it, then its own.
func (a *app) netKakelName(d network.Device) string {
	if n := a.kakelNameHere(d.ID); n != "" {
		return n
	}
	if n := a.net.names[d.ID]; n != "" {
		return n
	}
	return "A " + roleWords(d.Role)
}

// removeCarryWait is how long removing a kakel waits for it to take the
// keys carried to it out.
var removeCarryWait = 10 * time.Second

// removeWords says, for the question, what the kakel called name, of
// role, may already have read and reached, and what removing it does.
// carried are the keys carried into its vault.
func removeWords(name string, role network.Role, carried []carriedRec) string {
	reached := "open windows with Everything on your kakels, and sign in to the shared machines that know its key"
	if role == network.RoleServer {
		reached = "sign in to the shared machines its key was given, use your SSH agent while one of your kakels was connected to it with forwarding on," +
			" sign in anywhere with a key lent to it Without asking or allowed anywhere for 10 minutes, and use the ports of your kakels it turned on"
	}
	s := fmt.Sprintf("Until now %s could read your network's shared settings: the machines, their addresses, users, folders and host keys. "+
		"It could %s. It may have copied any of that, and keeps what it copied: removing it can't take that back.\n\n", name, reached)
	s += "Once removed, the relay refuses it, your kakels hang up on it, and what changes after is sealed with a new key it never gets. " +
		"Its key is taken off the shared machines this kakel reaches, and a forwarded SSH agent no longer answers it."
	if role == network.RoleAdmin {
		s += " Its admin key can't change who is in the network any more."
	}
	if len(carried) > 0 {
		s += "\n\nIt holds a copy of " + carriedWords(carried) + ", carried to it. kakel asks it to take the copy out first, " +
			"if it can be reached, and takes the key off the list. Replace the key after: " + name + " may have kept a copy."
	}
	return s
}

// networkRemove asks whether to remove the kakel device, then removes
// it with the admin key from the vault, or with the recovery code.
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
	name := a.netKakelName(d)
	after := r.Next()
	after.Drop(device)
	byCode := a.net.info.AdminItem == "" || after.AdminDevices() == 0
	_, phones := a.phonesKept(d.ID)
	q := Ask{
		Title: fmt.Sprintf("Remove %s from %s?", name, netName(a.net.info)),
		Text:  removeWords(name, d.Role, a.net.keys.auth.Carried[d.ID]),
		Facts: []AskFact{{Label: "Device key", Name: d.Fingerprint(), Note: name + ", a " + roleWords(d.Role)}},
		Yes:   "Remove", No: "Cancel", Danger: true,
	}
	if len(phones) > 0 {
		q.Text += "\n\n" + phonesKeptWords(name, phones, byCode)
	}
	if len(phones) > 0 && !byCode {
		// Ticked as it opens: the keys are on the kakel being removed.
		q.Ticks, q.Ticked = []string{"Give them new keys here"}, []bool{true}
	}
	if byCode {
		q.Prompts, q.Secret = []string{"Recovery code"}, []bool{true}
		if a.net.info.AdminItem == "" {
			q.Small = []string{"This kakel holds no admin key, so the recovery code signs the removal. A new code replaces it, shown once."}
		} else {
			q.Small = []string{name + " is the last laptop or desktop: only the recovery code removes it. A new code replaces it, shown once."}
		}
	}
	go func() {
		ans, err := a.ask(a.ctx, q)
		a.events <- func() {
			if err != nil || !ans.Yes || a.net.m != m {
				return
			}
			what := "Couldn't remove " + name
			if byCode {
				code, err := network.ParseRecoveryCode(firstAnswer(ans))
				if err != nil {
					a.failed(what, "That is not a recovery code: check it for typing mistakes.")
					return
				}
				a.netRemove(m, d, name, netmember.RemoveRequest{Device: d.ID, Code: &code})
				return
			}
			a.withSecrets(what, func(v *secrets.Vault) error {
				admin, err := a.netAdminKey(v)
				if err != nil {
					return err
				}
				req := netmember.RemoveRequest{Device: d.ID, Admin: admin}
				if len(phones) == 0 || firstAnswer(ans) != "yes" {
					a.netRemove(m, d, name, req)
					return nil
				}
				fresh, err := a.phonesFresh(v, d.ID)
				if err != nil {
					return err
				}
				req.PhoneKeys = map[string][]byte{}
				for _, n := range fresh {
					req.PhoneKeys[n.id] = n.public
				}
				a.netRemove(m, d, name, req, fresh...)
				return nil
			})
		}
	}()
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
	if s == "" {
		return s
	}
	return strings.ToUpper(s[:1]) + s[1:]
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
	return s + "If tunnels stop, choose Show the codes again… under Phones once the relays answer."
}

// phonesFresh makes a new key for each phone whose key the kakel device
// keeps, and puts it in v.
func (a *app) phonesFresh(v *secrets.Vault, device string) ([]phoneNew, error) {
	ids, names := a.phonesKept(device)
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
			log.Printf("network: the new key made for %s stays in your secrets until every relay says whether a phone has it", n.name)
		}
	}
	if len(unknown) > 0 && err == nil {
		has, key := "has a new key", "the new key"
		if len(unknown) > 1 {
			has, key = "have new keys", "the new keys"
		}
		a.failed("Not known yet whether "+wordsAnd(unknown)+" "+has, "kakel keeps "+key+" in your secrets until every relay says. Then choose Show the codes again… under Phones.")
	}
	if len(names) == 0 {
		return
	}
	if behind != nil {
		a.failed("The old phone keys still work on a relay", phoneBehindWords(behind))
	}
	a.phoneSend(m)
	a.handle(ShowSettings{Tab: SettingsTabNetwork})
	a.phoneShowQueued()
}

// netRemove removes the kakel d, called name, off the program's
// goroutine, and says how it went. fresh are the keys req gives phones.
func (a *app) netRemove(m *netmember.Member, d network.Device, name string, req netmember.RemoveRequest, fresh ...phoneNew) {
	for _, n := range fresh {
		if a.net.phoneList.making == nil {
			a.net.phoneList.making = map[string]bool{}
		}
		a.net.phoneList.making[n.id] = true
	}
	a.net.busy = "Removing " + name + "…"
	a.showNetwork()
	var out netmember.Removal
	var behind error
	var fates []phoneFate
	// The keys carried to it are taken out first, while it may still be
	// reached: once removed, it can't be asked anything.
	carried := a.net.keys.auth.Carried[d.ID]
	var sign *remote.DeviceSignIn
	var through func(ctx context.Context) (net.Conn, error)
	if len(carried) > 0 {
		sign, through, _ = a.netReach(d.ID)
	}
	a.netStep(func(ctx context.Context) error {
		if sign != nil {
			out, cancel := context.WithTimeout(ctx, removeCarryWait)
			var err error
			// It asks the kakel removed, and touches nothing of the network.
			netmember.Aside(ctx, func() {
				err = carryOver(out, sign, through, name, func(win *serve.Window) error {
					var errs []error
					for _, k := range carried {
						if err := win.CarryKey(serve.CarryDrop, nil, k.Print, ""); err != nil {
							errs = append(errs, fmt.Errorf("%s: %w", k.Print, err))
						} else {
							log.Printf("network: took the key %s out of %s's vault before removing it", k.Print, name)
						}
					}
					return errors.Join(errs...)
				})
			})
			cancel()
			if err != nil {
				log.Printf("network: couldn't take the keys carried to %s out before removing it: %v", name, err)
			}
		}
		var err error
		out, err = m.Remove(ctx, req)
		if len(fresh) > 0 && !errors.Is(err, netmember.ErrUnsure) {
			fates = phonesFates(ctx, m, fresh)
			if slices.ContainsFunc(fates, func(f phoneFate) bool { return f.taken }) {
				behind = m.EveryRelayHolds(ctx)
			}
		}
		return err
	}, func(err error) {
		a.net.busy = ""
		defer a.phonesRekeyed(m, fresh, fates, behind, err)
		switch {
		case errors.Is(err, netmember.ErrUnsure):
			why := capital(err.Error())
			if len(fresh) > 0 {
				why += ".\n\n" + phonesMayHave(fresh)
			}
			a.failed("Not known yet whether "+name+" was removed", why)
			return
		case err != nil:
			a.failed("Couldn't remove "+name, capital(err.Error()))
			return
		}
		log.Printf("network: removed %s (%s) from %s", name, d.Fingerprint(), netName(a.net.info))
		if w := netmember.TakeOverWarning(name, out.Missing); w != "" {
			a.post(Notice{Title: "Some of " + name + "'s records may be lost", Body: w, Kind: NoticeFailed})
			if n := a.kakelNameHere(d.ID); n != "" || a.net.names[d.ID] != "" {
				if n == "" {
					n = a.net.names[d.ID]
				}
				if a.netsh.leftNames == nil {
					a.netsh.leftNames = map[string]string{}
				}
				a.netsh.leftNames[d.ID] = n
			}
			a.noteLost(d.ID, out.Missing)
		}
		if out.Code != (network.RecoveryCode{}) {
			a.net.code = out.Code.String()
		}
		if len(out.Problems) > 0 {
			a.failed("Removed "+name+", with trouble", name+" is out of "+netName(a.net.info)+
				", but not all went well:\n\n"+strings.Join(out.Problems, "\n"))
		} else {
			a.worked("Removed "+name, name+" is out of "+netName(a.net.info)+
				": the relay refuses it, your kakels hang up on it, and what changes from now on is sealed with a new key.", "")
		}
		a.netLetGo(d.ID, capital(name)+" was removed from "+netName(a.net.info)+".")
		a.netCarriedGone(d.ID, name)
		if a.net.m == m {
			go a.netLocal(m)
		}
	})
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
	if why != "" {
		var ended []string
		for _, p := range a.st.Panes {
			if p.Machine.Of(id) {
				a.removedFrom[p.ID] = why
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
	item := a.net.info.AdminItem
	why := func(dev string) string {
		far := "that kakel"
		if a.machines != nil {
			far = a.machines.Name(machines.NetID(dev))
		}
		return "This kakel was removed from " + name + ", so it may not reach " + far + " any more."
	}
	if r := a.net.roster; r != nil {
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
	go func() {
		a.net.mu.Lock()
		err := m.Leave()
		a.net.mu.Unlock()
		if err != nil {
			log.Printf("network: forget this kakel's copy of %s: %v", name, err)
		}
	}()
	a.dropAdminItem(item)
	a.post(Notice{Title: "This kakel was removed from " + name,
		Body: "Another kakel of yours took it out of the network. Its copy of the network and its keys are forgotten; to come back, join with a new invite.",
		Kind: NoticeFailed})
	a.showNetwork()
}

// netLeftovers does, on the program's goroutine, what a removal or key
// replacement that was cut short and finished later left: the new
// recovery code is shown, admin keys the roster doesn't name leave the
// vault, and new keys are served and reached with.
func (a *app) netLeftovers(m *netmember.Member, left netmember.Leftovers) {
	if left.HasCode && a.net.code != left.Code.String() {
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

// netDropLeftItems takes out of the vault the admin keys a removal or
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
			"Your other kakels follow with no question; windows open between them connect again.",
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
	old := a.net.info.AdminItem
	a.net.busy = "Replacing this kakel's keys…"
	a.showNetwork()
	var took bool
	a.netStep(func(ctx context.Context) error {
		var err error
		took, err = m.ReplaceKeys(ctx, admin, newAdmin, it.ID)
		if took {
			m.Info.AdminItem, m.Info.NextAdminItem = it.ID, ""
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
			_ = v.Remove(it.ID)
			a.showVault()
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
	what := "Couldn't replace the relay's certificate"
	switch {
	case m == nil || !m.Joined():
		a.failed(what, errNotInNetwork.Error())
		return
	case a.net.info.Role != network.RoleAdmin || a.net.info.AdminItem == "":
		a.failed(what, "Only a laptop or desktop holding the network's admin key replaces the relay's certificate.")
		return
	case a.net.busy != "":
		a.failed(what, "Wait for "+a.net.busy+" to finish.")
		return
	}
	q := Ask{
		Title: "Replace the certificate of the relay at " + a.relayWhere(addr) + "?",
		Text: "The relay makes a new certificate, and this kakel signs its fingerprint into the roster in place of the old. " +
			"Your kakels follow with no question. The old certificate keeps answering until every kakel has moved, or a week has passed.",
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
				a.net.busy = "Replacing the relay's certificate…"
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
					log.Printf("network: the certificate of the relay at %s is now %s", a.relayWhere(addr), relay.Fingerprint(pin))
					a.worked("Replaced the certificate of the relay at "+a.relayWhere(addr), "Its fingerprint is now "+relay.Fingerprint(pin)+".", "")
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
		named[i] = "the relay at " + w
		if w == "the hub" {
			named[i] = w
		}
	}
	return capital(strings.Join(named, " and ")) + " couldn't be reached, and lets the old keys in until it is. " +
		"If it is gone for good, take it off the network."
}
