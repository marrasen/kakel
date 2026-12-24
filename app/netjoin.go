package app

import (
	"cmp"
	"context"
	"crypto/ecdh"
	"crypto/ed25519"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/marrasen/kakel/netmember"
	"github.com/marrasen/kakel/network"
	"github.com/marrasen/kakel/relay"
	"github.com/marrasen/kakel/secrets"
)

// Join a network, in one page (review/network-from-nothing-plan.md, "The laptop,
// at home"): the invite, the passphrase for the secrets where there are none yet,
// and what this computer shares. Nothing is kept before the hub has answered. From
// then on the join is in its place on disk, and waits for somebody at a computer
// that is in: it ends by a yes, a no, Cancel, or with the invite. What was picked
// to share is done once this computer is in.

// What a join is done by.
type (
	// NetworkJoin joins the network an invite is to. Passphrase is the one
	// chosen for the secrets, when there are none yet. Use lets the other
	// computers use this one, and Unshared are the machines not to share, by
	// ID.
	NetworkJoin struct {
		Invite, Passphrase string
		Use                bool
		Unshared           []string
	}
	// NetworkJoinNote keeps what is typed and picked so far.
	NetworkJoinNote struct{ Draft JoinDraft }
	// NetworkJoinOpen shows Join a network with the invite in it. Link says that
	// a link from outside kakel brought it, as a web page can.
	NetworkJoinOpen struct {
		Invite string
		Link   bool
	}
	// NetworkCancelJoin stops a join, and forgets the keys made for it.
	NetworkCancelJoin struct{}
)

// JoinDraft is what is typed and picked in Join a network. It is kept in memory
// only, as an invite lets a computer ask to come in.
type JoinDraft struct {
	Invite string
	// Use and Unshared are NetworkJoin's.
	Use      bool
	Unshared []string
}

// NetJoin is Join a network, and, while a join waits, what there is to show of it.
type NetJoin struct {
	// Fills counts the times the page was filled from elsewhere, so that it is
	// shown anew.
	Fills uint64
	Draft JoinDraft
	// Link says that a link from outside brought the invite.
	Link bool
	// Pass says that there are no secrets yet, so that a passphrase is chosen,
	// and Locked that this page made them already.
	Pass, Locked bool
	// Machines are the saved machines to share, and Everything says that
	// Everything is on already.
	Machines   []NetStepMachine
	Everything bool
	// Asking says that the invite's network is being asked now, which Cancel
	// stops.
	Asking bool
	// Words are the four words to compare, while a join waits, "" where the
	// other computer doesn't know them: the fingerprint then. Until is when the
	// invite runs out.
	Words string
	Until time.Time
}

// JoinInvite is what an invite typed in Join a network is.
type JoinInvite struct {
	// Good says that it can be joined with now, and Server that it lets a server
	// in.
	Good, Server bool
	// Says is what there is to say under it, nothing while there is none.
	Says NetPhoneLine
}

// ReadInvite says what the invite typed is.
func ReadInvite(typed string, now time.Time) JoinInvite {
	if strings.TrimSpace(typed) == "" {
		return JoinInvite{}
	}
	nl, inv, err := netmember.ReadInvite(typed, now)
	if err != nil {
		return JoinInvite{Says: NetPhoneLine{Text: inSentence(err.Error()) + ".", Tone: "bad"}}
	}
	out := JoinInvite{Good: true, Server: inv.Role != network.RoleAdmin}
	whose := "An invite"
	if name := cleanName(nl.Name, 40); name != "" {
		whose += " to " + name
	}
	out.Says = NetPhoneLine{Text: whose + " for a " + roleWords(inv.Role) + ", good until " + time.Unix(inv.Expires, 0).Format("15:04") + ".", Tone: "good"}
	return out
}

// joinFile keeps what is left to do once a join is through, in the folder the
// networks are in.
const joinFile = "network-join.json"

// joinKept is joinFile. AdminItem and VaultItem are the admin key and the vault
// key made for a join that isn't through, by their IDs in the secrets. They
// outlive the rest of the file while the secrets are locked.
type joinKept struct {
	Network   string   `json:"network,omitempty"`
	Use       bool     `json:"use,omitzero"`
	Share     []string `json:"share,omitempty"`
	AdminItem string   `json:"adminItem,omitempty"`
	VaultItem string   `json:"vaultItem,omitempty"`
}

// joinHere is the program's hold on joining.
type joinHere struct {
	kept joinKept
	// draft is nil until something is typed or picked.
	draft *JoinDraft
	fills uint64
	// link says that a link from outside brought the invite in draft.
	link bool
	// locked says that Join made the secrets.
	locked bool
	// stop ends the join being made now.
	stop context.CancelFunc
	// typed says that kakel -serve was given the invite, so that it ends when
	// nobody lets it in.
	typed bool
	// told is the last cancelled join, that the other computer is told of still.
	told *withdrawing
}

// joinFresh is what Join a network starts with: as Create does.
func joinFresh() JoinDraft { return JoinDraft{Use: stepsFresh().Draft.Use} }

// joinDraft is what is typed and picked so far.
func (a *app) joinDraft() *JoinDraft {
	if a.join.draft == nil {
		d := joinFresh()
		a.join.draft = &d
	}
	return a.join.draft
}

// joinState is Join a network as shown.
func (a *app) joinState() NetJoin {
	j := &a.join
	out := NetJoin{Fills: j.fills, Link: j.link, Locked: j.locked, Asking: j.stop != nil, Draft: joinFresh()}
	if j.draft != nil {
		out.Draft = *j.draft
		out.Draft.Unshared = slices.Clone(j.draft.Unshared)
	}
	if m := a.net.m; m != nil {
		if w := a.net.info.Joining; w != nil {
			out.Words, out.Until = w.Words, time.Unix(w.Expires, 0)
		}
		return out
	}
	v, err := a.vault()
	out.Pass = j.locked || err == nil && !v.Exists()
	out.Machines, out.Everything = a.stepMachines(), a.serving.server != nil
	return out
}

// handleNetworkJoin carries out an intent about joining, and reports whether it
// was one.
func (a *app) handleNetworkJoin(in any) bool {
	switch in := in.(type) {
	case NetworkJoin:
		a.networkJoin(in)
	case NetworkJoinNote:
		if a.net.m == nil && a.net.busy == "" {
			a.joinTyped(in.Draft)
		}
	case NetworkJoinOpen:
		a.networkJoinOpen(in)
	case NetworkCancelJoin:
		a.networkCancelJoin()
	default:
		return false
	}
	return true
}

// joinTyped keeps what is typed and picked. An invite that is another than a link
// brought is the user's own.
func (a *app) joinTyped(d JoinDraft) {
	same := strings.TrimSpace(d.Invite) == strings.TrimSpace(a.joinDraft().Invite)
	a.join.link = a.join.link && same
	a.join.draft = &d
	if !same {
		// What went wrong was of the invite before.
		a.netProblem("join", nil)
		a.showNetwork()
	}
}

// joinWaitsWords is what is said to another invite while a join waits.
func (a *app) joinWaitsWords() string {
	return "This computer already waits to be let in to " + netName(a.net.info) + ". Choose Cancel in Settings › Network first."
}

// networkJoinOpen shows Join a network with an invite in it. It joins nothing:
// what this computer shares is said first, and only the button Join there joins.
func (a *app) networkJoinOpen(in NetworkJoinOpen) {
	const what = "Couldn't join a network"
	switch {
	case a.netUnread(what):
		return
	case a.net.m != nil && !a.net.m.Joined():
		a.failed(what, a.joinWaitsWords())
		return
	case a.net.m != nil:
		a.failed(what, "This computer is in a network already. Leave it first, in Settings › Network.")
		return
	case a.net.busy != "":
		a.failed(what, "kakel is busy: "+a.net.busy+" Open the invite again after that.")
		return
	}
	if err := a.netKept(); err != nil {
		a.failed(what, reason(err))
		return
	}
	a.stepsAside()
	a.netProblem("join", nil)
	a.joinDraft().Invite = strings.TrimSpace(in.Invite)
	a.join.link = in.Link
	a.join.fills++
}

// takeNetworkJoin shows Join a network with an invite from the command line or a
// link.
func (a *app) takeNetworkJoin(o Options) {
	a.handle(ShowSettings{Tab: SettingsTabNetwork})
	a.handle(NetworkJoinOpen{Invite: o.networkJoin, Link: !o.networkTyped})
}

// networkJoin joins the network an invite is to, and then waits for a yes there.
// A laptop or desktop joins with an admin key and a vault key of its own, made
// here and kept in the secrets, and taken out again when the join comes to
// nothing. The vault key comes with the join, so that the same yes covers it and
// the synced secrets can be given to this computer later.
func (a *app) networkJoin(in NetworkJoin) {
	if a.net.busy != "" || a.whenOut(func() { a.networkJoin(in) }) || a.netUnread("Couldn't join a network") {
		return
	}
	wrong := func(err error) { a.netProblem("join", err) }
	if a.net.m != nil && !a.net.m.Joined() {
		wrong(errors.New(a.joinWaitsWords()))
		return
	}
	if a.net.m != nil {
		wrong(netmember.ErrInNetwork)
		return
	}
	if err := a.netKept(); err != nil {
		wrong(err)
		return
	}
	a.stepsAside()
	in.Invite = strings.TrimSpace(in.Invite)
	a.joinTyped(JoinDraft{Invite: in.Invite, Use: in.Use, Unshared: in.Unshared})
	if in.Invite == "" {
		wrong(errors.New("paste the invite that the other computer shows"))
		return
	}
	nl, inv, err := netmember.ReadInvite(in.Invite, time.Now())
	if err != nil {
		wrong(err)
		return
	}
	root, err := a.networkRoot()
	if err != nil {
		wrong(err)
		return
	}
	wrong(nil)
	kept := joinKept{Network: inv.Network, Use: in.Use && a.serving.server == nil}
	if inv.Role == network.RoleAdmin {
		for _, o := range a.stepMachines() {
			if !slices.Contains(in.Unshared, o.ID) {
				kept.Share = append(kept.Share, o.ID)
			}
		}
	}
	req := netmember.JoinRequest{Link: in.Invite, DeviceName: deviceName()}
	if inv.Role != network.RoleAdmin {
		a.joinMake(root, req, nl, inv, kept)
		return
	}
	name := cmp.Or(nl.Name, "your network")
	a.createSecrets(secretsFor{what: "Couldn't join the network",
		stayed: "your secrets stayed locked, so this computer hasn't asked to join. Choose Join to try again",
		made:   func() { a.join.locked = true }}, in.Passphrase,
		func(err error) { wrong(err) }, func(v *secrets.Vault) error {
			a.net.busy = ""
			admin, it, vault, vaultItem, err := a.joinKeys(v, name)
			if err != nil {
				wrong(err)
				return nil
			}
			req.Admin, req.AdminItem = admin.Public().(ed25519.PublicKey), it
			req.Vault, req.VaultItem = vault.PublicKey(), vaultItem
			a.joinMake(root, req, nl, inv, kept)
			return nil
		})
}

// joinKeys are a new admin key and a new vault key for a network to join, kept
// in v. They are noted before they are used, so that those of a kakel that ended
// are found again: they go, as no network was asked with them.
func (a *app) joinKeys(v *secrets.Vault, name string) (admin ed25519.PrivateKey, item string, vault *ecdh.PrivateKey, vaultItem string, err error) {
	for _, old := range []string{a.join.kept.AdminItem, a.join.kept.VaultItem} {
		if old == "" {
			continue
		}
		if err := v.Remove(old); err != nil && !errors.Is(err, secrets.ErrNoSuchItem) {
			log.Printf("network: remove a key of a join that came to nothing: %v", err)
		}
	}
	a.join.kept.AdminItem, a.join.kept.VaultItem = "", ""
	if admin, err = netmember.NewAdminKey(); err != nil {
		a.joinKeep()
		return nil, "", nil, "", err
	}
	it, err := v.Put(secrets.Item{Name: "Network admin key: " + name, Kind: secrets.NetworkAdminKey,
		Notes: "Signs which kakels are in the network " + name + "."}, encodeAdmin(admin))
	if err != nil {
		a.joinKeep()
		return nil, "", nil, "", err
	}
	a.join.kept.AdminItem = it.ID
	a.joinKeep()
	if vault, vaultItem, err = a.vaultKeyMake(v); err != nil {
		a.dropAdminItem(it.ID)
		return nil, "", nil, "", err
	}
	a.join.kept.VaultItem = vaultItem
	a.joinKeep()
	return admin, it.ID, vault, vaultItem, nil
}

// joinMake asks the network inv is to, once everything it takes is there.
func (a *app) joinMake(root string, req netmember.JoinRequest, nl relay.NetworkLink, inv network.Invite, kept joinKept) {
	if a.net.m != nil || a.net.busy != "" {
		// Another way in was taken while the secrets were opened.
		a.dropJoinItems(req.AdminItem, req.VaultItem)
		return
	}
	kept.AdminItem, kept.VaultItem = req.AdminItem, req.VaultItem
	a.join.kept = kept
	a.joinKeep()
	a.net.busy = "Reaching " + inviteTo(nl) + "…"
	asking, stop := context.WithCancel(a.ctx)
	a.join.stop = stop
	var m *netmember.Member
	before := a.join.told
	a.join.told = nil
	a.netStep(func(ctx context.Context) (err error) {
		before.end()
		ctx, cancel := context.WithCancel(ctx)
		defer cancel()
		defer context.AfterFunc(asking, cancel)()
		m, err = netmember.Join(ctx, root, req, time.Now())
		return err
	}, func(err error) {
		stopped := asking.Err() != nil
		stop()
		a.join.stop = nil
		a.net.busy = ""
		if err == nil {
			a.netTake(m)
			if stopped {
				a.networkCancelJoin()
			}
			return
		}
		a.joinOver(req.AdminItem, req.VaultItem)
		if stopped {
			log.Printf("network: the join was cancelled")
			return
		}
		a.netProblem("join", joinFailed(err, inviteTo(nl)))
	})
}

// joinOver forgets a join that came to nothing, with its admin key and its vault
// keys. What was typed stays on the page.
func (a *app) joinOver(adminItem string, vaultItems ...string) {
	a.join.kept = joinKept{AdminItem: a.join.kept.AdminItem, VaultItem: a.join.kept.VaultItem}
	a.joinKeep()
	a.dropJoinItems(adminItem, vaultItems...)
}

// inviteTo is the network an invite is to, for a person.
func inviteTo(nl relay.NetworkLink) string { return cmp.Or(cleanName(nl.Name, 40), "the network") }

// joinFailed says why nothing came of a join, and what to do, to is the
// network's name.
func joinFailed(err error, to string) error {
	none, ok := errors.AsType[*netmember.NoAnswerError](err)
	if !ok {
		return err
	}
	log.Printf("network: %v", err)
	return errors.New(noAnswerWords(none.Invite, to))
}

// noAnswerWords says why nothing that the invite inv names may have answered, as
// far as the invite tells, and what to do.
func noAnswerWords(inv network.Invite, to string) string {
	home := inSentence(to) + " didn't answer. "
	var hub, tcp, outside bool
	var at []string
	for _, rl := range inv.Relays {
		if rl.Hub == nil {
			host, _, err := net.SplitHostPort(rl.Address)
			if err != nil {
				host = rl.Address
			}
			outside = outside || !network.PrivateHost(host)
			at = append(at, cleanName(rl.Address, 60))
			continue
		}
		hub, tcp = true, tcp || rl.Hub.TCP
		outside = outside || slices.ContainsFunc(rl.Hub.Hosts, func(h string) bool { return !network.PrivateHost(h) })
	}
	switch {
	case !outside && hub:
		home += "This invite works only on the network where its hub is, because the hub has no name or address on the internet yet. " +
			"Join while this computer is there. Or choose Set up away from home… on the hub's computer, and then make a new invite."
	case !outside:
		home += "This invite works only on the network where its hub is, at " + strings.Join(at, " and ") + ". Join while this computer is there."
	case hub && !tcp:
		home += "Either its hub is off, its port isn't forwarded, or this network blocks UDP. " +
			"Try once with this computer on your phone's hotspot: if that works, this network blocks UDP."
	case hub:
		home += "Either its hub is off, its port isn't forwarded, or this network blocks it. " +
			"Try once with this computer on your phone's hotspot: if that works, this network blocks it."
	default:
		home += "Either its hub at " + strings.Join(at, " and ") + " is off, or this network blocks it. " +
			"Try once with this computer on your phone's hotspot: if that works, this network blocks it."
	}
	return home + " The invite is good until " + time.Unix(inv.Expires, 0).Format("15:04") + "."
}

// joinPath is where what is left to do once a join is through is kept.
func (a *app) joinPath() (string, error) {
	root, err := a.networkRoot()
	return filepath.Join(root, joinFile), err
}

// joinKeep writes what is left to do, or takes the file away when there is
// nothing.
func (a *app) joinKeep() {
	path, err := a.joinPath()
	if err != nil {
		log.Printf("network: keep what to share: %v", err)
		return
	}
	k := a.join.kept
	if k.Network == "" && k.AdminItem == "" && k.VaultItem == "" {
		if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
			log.Printf("network: forget what to share: %v", err)
		}
		return
	}
	b, err := json.Marshal(k)
	if err == nil {
		err = os.MkdirAll(filepath.Dir(path), 0o700)
	}
	if err == nil {
		err = netmember.WriteWhole(path, b)
	}
	if err != nil {
		log.Printf("network: keep what to share: %v", err)
	}
}

// joinLoad reads what is left to do of a join as kakel starts, m being the
// network it is in or joining, nil for none, before it is taken.
func (a *app) joinLoad(m *netmember.Member) {
	path, err := a.joinPath()
	if err != nil || a.opts.serve.on {
		return
	}
	b, err := os.ReadFile(path)
	if err != nil {
		if !errors.Is(err, fs.ErrNotExist) {
			log.Printf("network: read what to share: %v", err)
		}
		return
	}
	k := &a.join.kept
	if err := json.Unmarshal(b, k); err != nil {
		log.Printf("network: %s is damaged, so nothing is shared by itself: %v", path, err)
		*k = joinKept{}
		return
	}
	switch {
	case m == nil || m.Told().Network != k.Network:
		// kakel ended before the network was asked, or the join came to
		// nothing.
		if m != nil && m.Info.AdminItem == k.AdminItem {
			k.AdminItem = ""
		}
		if m != nil && slices.Contains(vaultItems(m.Info), k.VaultItem) {
			k.VaultItem = ""
		}
		a.joinOver(k.AdminItem, k.VaultItem)
	case m.Joined():
		a.postAside(a.joinThrough)
	}
}

// joinThrough has what was picked in Join a network done, now that this computer
// is in: as the steps of Create do it.
func (a *app) joinThrough() {
	k := a.join.kept
	if a.net.m == nil || !a.net.m.Joined() || k.Network != a.net.m.Told().Network {
		return
	}
	a.join = joinHere{fills: a.join.fills, typed: a.join.typed}
	a.steps = stepsHere{seq: a.steps.seq, stepsKept: stepsKept{At: StepReady, Made: k.Network, Use: k.Use, Share: k.Share,
		AdminItem: a.steps.AdminItem}}
	a.stepsKeep()
	a.joinKeep()
	a.stepsFinish()
	a.stepsShare()
}

// networkCancelJoin stops a join, being made or waiting for a yes, and takes the
// admin key and the vault key made for it out of the secrets. The one that was
// asked is told.
func (a *app) networkCancelJoin() {
	if a.join.stop != nil {
		a.join.stop()
		return
	}
	m := a.net.m
	if m == nil || m.Joined() {
		return
	}
	if _, listed := m.Device(); listed {
		// Let in already, and only its key is on the way. Dropping now would
		// throw away a kakel the network counts in.
		return
	}
	a.netDrop()
	a.joinOver(m.Told().AdminItem, vaultItems(m.Told())...)
	a.netForget(m, nil, func(err error) {
		if err != nil {
			a.failed("Couldn't forget the join", err.Error())
		}
	})
	a.joinWithdraw(m)
}

// joinWithdraw tells the computer that was asked that the join of m is cancelled. It
// goes on trying for a while beside all else, as the hub may be away for a moment, and
// says so when nobody was told. A new join ends it (joinMake), and so does the end of
// kakel.
func (a *app) joinWithdraw(m *netmember.Member) {
	a.join.told.end()
	ctx, stop := context.WithCancel(a.ctx)
	w := &withdrawing{stop: stop, over: make(chan struct{})}
	a.join.told = w
	go func() {
		defer stop()
		err := m.KeepWithdrawing(ctx)
		close(w.over)
		if err == nil {
			return
		}
		log.Printf("network: cancel the join: %v", err)
		if ctx.Err() != nil {
			// A new join asks there now: what it says goes for that one.
			return
		}
		a.toLoop(func() {
			a.notify("The join is cancelled here", "The other computer may still ask about this one. Choose "+noneOfThese+
				" or Refuse there. If it let this computer in already, remove it there.", "")
		})
	}()
}

// withdrawing is a cancelled join that the other computer is still to hear of.
type withdrawing struct {
	stop context.CancelFunc
	over chan struct{}
}

// end stops it, and waits until it is over.
func (w *withdrawing) end() {
	if w != nil {
		w.stop()
		<-w.over
	}
}

// dropAdminItem takes an admin key made for a join that never happened, or
// another key of the network that nothing names, out of the secrets, when they
// open without asking. Until they do it is noted. Left in, it is harmless: no
// roster names it.
func (a *app) dropAdminItem(id string) { a.dropNoted(id, &a.join.kept.AdminItem) }

// dropJoinItems takes the admin key and the vault keys made for a join that
// never happened out of the secrets, as dropAdminItem does.
func (a *app) dropJoinItems(adminItem string, vaultItems ...string) {
	a.dropAdminItem(adminItem)
	for _, id := range vaultItems {
		a.dropNoted(id, &a.join.kept.VaultItem)
	}
}

// dropNoted takes the key id out of the secrets, and notes it in kept, a field
// of joinKept, while they don't open without asking.
func (a *app) dropNoted(id string, kept *string) {
	if id == "" {
		return
	}
	v, err := a.vaultOpen()
	if err == nil {
		err = v.Remove(id)
	}
	if err != nil && !errors.Is(err, secrets.ErrNoSuchItem) {
		log.Printf("network: a key that nothing uses stays in your secrets for now: %v", err)
		*kept = id
		a.joinKeep()
		return
	}
	if *kept == id {
		*kept = ""
		a.joinKeep()
	}
	a.showVault()
}

// joinAskEvery is how often a kakel asks the relay about a join: whether
// somebody took its invite, and whether it was let in itself. A
// variable for the tests, which join some hundred and fifty times: it is read on the
// program's own goroutine alone, as one that a test left may go on into the next.
var joinAskEvery = 2 * time.Second

// netAwaitApproval asks the relay each every (joinAskEvery) how this kakel's join
// stands, until it is over.
func (a *app) netAwaitApproval(ctx context.Context, m *netmember.Member, every time.Duration) {
	late := false
	for sleepFor(ctx, every) {
		if j := m.Joining(); j != nil && !late && !time.Now().Before(time.Unix(j.Expires, 0)) {
			// The page says so.
			late = true
			a.events <- a.showNetwork
		}
		a.net.mu.Lock()
		st, err := m.StandOfJoin(ctx, time.Now())
		over := joinEnded(m, &st)
		a.net.mu.Unlock()
		if err != nil {
			log.Printf("network: waiting to be let in: %v", err)
		}
		if st == netmember.JoinIn {
			a.events <- func() { a.netLetIn(m) }
			return
		}
		if over {
			a.events <- func() { a.netNotLetIn(m, st) }
			return
		}
	}
}

// joinEnded reports whether the join of m ended with nobody letting this computer in,
// as st says, and removes it then. Nothing but this very join is removed: one in its
// place is another kakel's on this computer, and st says so then.
func joinEnded(m *netmember.Member, st *netmember.JoinStand) bool {
	switch *st {
	case netmember.JoinRefused, netmember.JoinRanOut, netmember.JoinReplaced, netmember.JoinRemoved:
	default:
		return false
	}
	err := m.Leave()
	if errors.Is(err, netmember.ErrNotOurs) {
		*st = netmember.JoinReplaced
	} else if err != nil {
		log.Printf("network: forget the join: %v", err)
	}
	return true
}

// netLetIn goes on in the network m, which let this kakel in.
func (a *app) netLetIn(m *netmember.Member) {
	if a.net.m != m {
		return
	}
	to := netName(m.Told())
	if a.join.kept.Network != m.Told().Network && !a.opts.serve.on {
		// Nobody was asked what to share, as this join is of an older kakel.
		a.netsh.offer = "join"
	}
	a.sayServedNetwork("\n%s let this computer in. It is there as %s.\n%s\n", inSentence(to), m.Told().DeviceName, notLetInServer)
	a.netTake(m)
	a.unpost(joinFailedKey)
	a.worked("This computer is in "+to, "The others list it as "+m.Told().DeviceName+". "+notLetInThere, "")
	a.joinThrough()
	a.showNetwork()
}

// joinFailedKey keys the notice of a join that nobody let in: the next join
// that works takes it away.
const joinFailedKey = "join-failed"

// notLetInThere is what to do where this computer is in, and nobody let it in: the
// invite was swapped on its way for one to a network of somebody else's
// (network/joinwords.go).
const notLetInThere = "If you didn't let it in just now, leave the network."

// notLetInServer is notLetInThere on a server, which has no page to leave it on.
const notLetInServer = "If you didn't let it in just now, leave the network: type " + leaveCommand + " here."

// netNotLetIn ends the join of m, which nobody let in, or which was let in and
// removed again before it finished joining (netmember.JoinRemoved).
func (a *app) netNotLetIn(m *netmember.Member, st netmember.JoinStand) {
	a.joinOver(m.Told().AdminItem, vaultItems(m.Told())...)
	if a.net.m != m {
		return
	}
	a.netDrop()
	title, why := notLetInWords(m.Told(), st, m.RemovedByCode())
	if a.join.draft != nil {
		// It is used up.
		a.join.draft.Invite = ""
	}
	a.join.link = false
	a.join.fills++
	a.netProblem("join", errors.New(title+". "+why))
	// It goes once a join works (netLetIn).
	a.post(Notice{Title: title, Body: why, Kind: NoticeFailed, Key: joinFailedKey})
	a.sayServedNetwork("\n%s. %s\n", title, why)
	if a.net.serveWhenIn && a.join.typed && a.serving.server == nil {
		a.stopWith = fmt.Errorf("-network-join: %s", lowerFirst(title))
	} else if st == netmember.JoinReplaced {
		a.netReplaced()
	}
	a.showNetwork()
}

// inSentence is the network's name at the start of a sentence.
func inSentence(name string) string { return capital(name) }

// notLetInWords says how a join ended that nobody said yes to, and what to do.
// byCode says that the recovery sheet removed it (netmember.JoinRemoved).
func notLetInWords(i netmember.Info, st netmember.JoinStand, byCode bool) (title, why string) {
	switch st {
	case netmember.JoinReplaced:
		return "The join of " + netName(i) + " ended here",
			"Another kakel on this computer gave it up, or joins with a newer invite."
	case netmember.JoinRanOut:
		return "The invite ran out before anybody let this computer in",
			"Make a new invite on a computer that is in the network, and answer there when it asks."
	case netmember.JoinRemoved:
		if byCode {
			return "This kakel was removed from " + netName(i),
				"The recovery sheet removed it before it finished joining. To come back, join with a new invite."
		}
		return "This kakel was removed from " + netName(i),
			"Another kakel of yours let it in, and removed it before it finished joining. To come back, join with a new invite."
	}
	return inSentence(netName(i)) + " did not let this computer in",
		"Somebody said no there, or closed the invite. If that wasn't meant, make a new invite and try again."
}

// netWatchInvite asks the relay each every (joinAskEvery) whether a kakel sent
// its enrolment for the invite, until it runs out, and then asks the
// user whether to let it in.
func (a *app) netWatchInvite(ctx context.Context, m *netmember.Member, inv netmember.Invited, every time.Duration) {
	defer func() {
		a.events <- func() {
			if a.net.invite != nil && a.net.invite.Invite.ID() == inv.Invite.ID() && ctx.Err() == context.DeadlineExceeded {
				// Run out with nobody in: the page goes back.
				a.netInviteGone(m, inv)
				a.net.invite = nil
				a.showNetwork()
			}
		}
	}()
	for sleepFor(ctx, every) {
		var e netmember.Asking
		var ok bool
		err := a.net.mu.Do(ctx, func(ctx context.Context) (err error) {
			e, ok, err = m.Asked(ctx, inv.Invite, time.Now())
			return err
		})
		if errors.Is(err, netmember.ErrWithdrawn) {
			a.events <- func() {
				a.netInviteGone(m, inv)
				a.netInviteUsed(inv)
				a.notify("A computer asked to join, and cancelled", "Its invite is used up. Make a new one to let it in.", "")
				a.showNetwork()
			}
			return
		}
		if err != nil {
			log.Printf("network: the invite: %v", err)
			continue
		}
		if ok {
			a.events <- func() { a.netAskLetIn(m, inv, e) }
			return
		}
	}
}

// netInviteGone forgets an invite that nobody can come in with any more.
func (a *app) netInviteGone(m *netmember.Member, inv netmember.Invited) {
	if err := m.Store.ForgetInvite(inv.Invite.ID()); err != nil {
		log.Printf("network: %v", err)
	}
}

// netInvitesAgain goes on with the invites that were open as kakel was closed. The
// one made last is shown again, and a computer that asked already is asked about
// again, as it waits for an answer still.
func (a *app) netInvitesAgain(m *netmember.Member) {
	if m == nil || a.net.m != m || !m.Joined() || m.Info.Role != network.RoleAdmin {
		return
	}
	invites, asked, err := m.OpenInvites(time.Now())
	if err != nil {
		log.Printf("network: the invites made before: %v", err)
	}
	for _, inv := range invites {
		ctx, stop := context.WithDeadline(a.net.ctx, time.Unix(inv.Invite.Expires, 0))
		if !asked[inv.Invite.ID()] {
			if a.net.invite != nil {
				// One at a time: kakel ended as it made this one's follower.
				stop()
				a.netStep(func(ctx context.Context) error { return m.CloseInvite(ctx, inv.Invite.ID()) }, func(error) {})
				continue
			}
			a.net.invite, a.net.inviteMu = &inv, stop
		}
		every := joinAskEvery
		go func() {
			defer stop()
			a.netWatchInvite(ctx, m, inv, every)
		}()
	}
}

// netInviteUsed takes the page with the invite away, as it is used up.
func (a *app) netInviteUsed(inv netmember.Invited) {
	if a.net.invite != nil && a.net.invite.Invite.ID() == inv.Invite.ID() {
		a.net.invite = nil
		a.showNetwork()
	}
}

// noneOfThese is the answer that lets nobody in.
const noneOfThese = "None of these"

// letInAsk is the question whether to let the kakel that sent e in to the network
// to. With words, sets are those to pick from.
func letInAsk(to string, inv netmember.Invited, e netmember.Asking, name string, sets []string) Ask {
	q := Ask{Title: "Let " + name + " in?", Icon: "key-round",
		Text: fmt.Sprintf("It asks to join %s as a %s, with the invite you made at %s.", to, roleWords(e.Device.Role), inv.Made.Format("15:04"))}
	if len(sets) > 0 {
		q.Text += " Which four words does " + name + " show? All four must match."
		q.Words, q.No = sets, noneOfThese
		return q
	}
	q.Text += " It has an older kakel, so compare its device key with the one that " + name + " shows. " +
		"If " + name + " shows four words instead, refuse: somebody may be in between the two."
	q.Facts = []AskFact{{Label: "Device key", Name: e.Device.Fingerprint()}}
	q.Yes, q.No = "Let It In", "Refuse"
	return q
}

// notLetIn is what is said when nobody was let in, as the answer was a no to the
// kakel called name. A notice shows three lines of it.
func notLetIn(name string) (title, why string) {
	return name + " was not let in",
		"To try again, make a new invite, and send it another way, as by phone. Somebody may have changed this one."
}

// slipWords is what is said when other words than those the kakel sent were
// picked: most likely a slip. A notice shows three lines of it.
const slipWords = "Picked by mistake? Make a new invite, and try again. If the words really differed, send it another way, as by phone."

// netAskLetIn asks whether to let in the kakel that sent e. It is never let in
// without the user's yes, who picked the words it shows, or compared its
// fingerprint. The question goes when the invite runs out, and when the other
// computer cancels.
func (a *app) netAskLetIn(m *netmember.Member, inv netmember.Invited, e netmember.Asking) {
	if a.net.m != m || a.net.ctx == nil {
		return
	}
	a.netInviteUsed(inv)
	if r := a.net.roster; r != nil {
		if _, in := r.Device(e.Device.ID); in {
			// Let in just before kakel was closed.
			a.netInviteGone(m, inv)
			return
		}
	}
	name := cmp.Or(cleanName(e.Name, 40), "A computer")
	closes := func() {
		a.netStep(func(ctx context.Context) error { return m.CloseInvite(ctx, e.Invite) }, func(err error) {
			if err != nil {
				log.Printf("network: close the invite: %v", err)
			}
		})
	}
	var sets []string
	if e.Words != "" {
		var err error
		if sets, err = wordSets(e.Words); err != nil {
			closes()
			a.failed("Couldn't ask about "+name, err.Error())
			return
		}
	}
	q := letInAsk(netName(a.net.info), inv, e, name, sets)
	end := time.Unix(inv.Invite.Expires, 0)
	ctx, stop := context.WithCancelCause(a.net.ctx)
	ctx, cancel := context.WithDeadline(ctx, end)
	go a.netWatchTakenBack(ctx, m, e.Invite, joinAskEvery, func() { stop(netmember.ErrWithdrawn) })
	go func() {
		ans, err := a.ask(ctx, q)
		why := context.Cause(ctx)
		cancel()
		stop(nil)
		a.events <- func() {
			right := len(sets) == 0 || len(ans.Answers) == 1 && ans.Answers[0] == e.Words
			switch {
			case err == nil && right:
				a.netApprove(m, e, name, end, closes)
				return
			case errors.Is(why, netmember.ErrWithdrawn):
				a.netInviteGone(m, inv)
				a.notify(name+" asks no more", "The join was cancelled there. Make a new invite to let it in.", "")
				return
			case errors.Is(why, context.DeadlineExceeded):
				a.failed(name+" was not let in", "Its invite ran out before you answered. Make a new one to let it in.")
			case err != nil && !errors.Is(err, errDeclined):
				// This kakel ends, or left the network.
				return
			default:
				title, body := notLetIn(name)
				if err == nil {
					// Most likely a slip of the hand (#475).
					title, body = "Those are not the words that "+name+" sent", slipWords
				}
				a.failed(title, body)
			}
			closes()
		}
	}()
}

// wordSets are the four words among two other sets, in any order.
func wordSets(words string) ([]string, error) {
	sets, err := network.OtherWords(words, 2)
	if err != nil {
		return nil, err
	}
	sets = append(sets, words)
	at, err := network.Shuffled(len(sets))
	if err != nil {
		return nil, err
	}
	out := make([]string, len(sets))
	for i, to := range at {
		out[to] = sets[i]
	}
	return out, nil
}

// netWatchTakenBack calls gone once the kakel that used the invite id takes it
// back.
func (a *app) netWatchTakenBack(ctx context.Context, m *netmember.Member, id string, every time.Duration, gone func()) {
	for sleepFor(ctx, every) {
		back := false
		_ = a.net.mu.Do(ctx, func(ctx context.Context) error { back = m.TakenBack(ctx, id); return nil })
		if back {
			gone()
			return
		}
	}
}

// netApprove lets in the kakel that sent e, with the admin key from the
// vault, unlocked for it. end is when its invite runs out. closes closes the
// invite, so that the other one hears at once when nothing comes of it.
func (a *app) netApprove(m *netmember.Member, e netmember.Asking, name string, end time.Time, closes func()) {
	item := a.net.info.AdminItem
	what := "Couldn't let " + name + " in"
	if item == "" {
		closes()
		a.failed(what, "This kakel holds no admin key for the network, so it can't let anybody in.")
		return
	}
	a.withSecretsOr(what, func(v *secrets.Vault) error {
		raw, err := v.Secret(item)
		if err != nil {
			closes()
			return err
		}
		admin, err := decodeAdmin(raw)
		if err != nil {
			closes()
			return err
		}
		if time.Now().After(end.Add(netmember.ApproveLate)) {
			closes()
			return errors.New("its invite ran out before your secrets were open. Make a new one")
		}
		a.net.busy = "Letting " + name + " in…"
		back := false
		a.netStep(func(ctx context.Context) error {
			if m.TakenBack(ctx, e.Invite) {
				return netmember.ErrWithdrawn
			}
			if err := m.Approve(ctx, e.Enrolment, admin); err != nil {
				return err
			}
			back = m.TakenBack(ctx, e.Invite)
			return nil
		}, func(err error) {
			a.net.busy = ""
			r, rerr := m.Roster()
			in := false
			if rerr == nil {
				_, in = r.Device(e.Device.ID)
			}
			switch {
			case err != nil:
				if !in {
					closes()
				}
				a.failed(what, err.Error())
				return
			case back:
				a.failed(name+" was cancelled as it was let in", "It is in "+netName(a.net.info)+" all the same. Remove it under Your kakels, and make a new invite.")
			default:
				a.worked(name+" is in", "It is in "+netName(a.net.info)+" now.", "")
			}
			if a.net.m == m && rerr == nil {
				// The new roster, at once, rather than at the relay's word, and
				// as any other: who it lets in may connect from now on.
				names := m.Names()
				names[e.Device.ID] = name
				a.netKnows(r, names)
			}
		})
		return nil
	}, closes)
}

// joinAtInstall joins the network kakel -serve -network-join -install names,
// before the unit is written without the invite, and waits until somebody lets
// this computer in: here, where the user is, rather than in the journal. With an
// error nobody did, and nothing of the join is left. In the network already, it
// says so and joins nothing.
//
// waits is called before it waits: kakel goes on as its SSH connection ends, and what
// it prints then is read by nobody.
func joinAtInstall(ctx context.Context, out io.Writer, root, invite string, waits func()) error {
	if err := netmember.DropHalfJoined(root, time.Now()); err != nil {
		log.Printf("network: remove what a join cut short left: %v", err)
	}
	m, err := joinOnServer(ctx, out, root, invite)
	if err != nil || m.Joined() {
		return err
	}
	waits()
	sayWaiting(out, m, "Ctrl+C cancels it.")
	for sleepFor(ctx, joinAskEvery) {
		st, err := m.StandOfJoin(ctx, time.Now())
		if err != nil {
			log.Printf("network: waiting to be let in: %v", err)
		}
		if st == netmember.JoinIn {
			_, _ = fmt.Fprintf(out, "\n%s let this computer in. It is there as %s.\n%s\n\n", inSentence(netName(m.Told())), m.Told().DeviceName, notLetInServer)
			return nil
		}
		if joinEnded(m, &st) {
			title, why := notLetInWords(m.Told(), st, m.RemovedByCode())
			_, _ = fmt.Fprintf(out, "\n%s. %s\n\n", title, why)
			if st == netmember.JoinReplaced {
				return errors.New("-network-join: this join ended here, so this command set up no service")
			}
			if st == netmember.JoinRemoved {
				return errors.New("-network-join: this computer was let in and removed again, so no service was set up")
			}
			return errors.New("-network-join: nobody let this computer in, so no service was set up")
		}
	}
	// Stopped, as with Ctrl+C: the other computer is told. Somebody may have said
	// yes just before, or meanwhile: then the network lists this computer, and its
	// keys stay.
	back, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer cancel()
	in := func() bool {
		st, err := m.StandOfJoin(back, time.Now())
		if err != nil {
			log.Printf("network: the join that is stopped: %v", err)
		}
		_, listed := m.Device()
		return st == netmember.JoinIn || listed
	}
	was := in()
	var told error
	if !was {
		told = m.KeepWithdrawing(back)
		was = in()
	}
	if was {
		_, _ = fmt.Fprintf(out, "\n%s let this computer in just before you stopped. Run the same command again to set up the service, or remove it there.\n\n", inSentence(netName(m.Told())))
		return errors.New("-network-join: stopped, so no service was set up, but this computer is in the network")
	}
	if told != nil {
		log.Printf("network: cancel the join: %v", told)
		_, _ = fmt.Fprintf(out, "\nThe other computer wasn't told, and may still ask about this one. Choose %s there. If it let this computer in already, remove it there.\n\n", noneOfThese)
	}
	if err := m.Leave(); err != nil {
		log.Printf("network: forget the join: %v", err)
	}
	return errors.New("-network-join: stopped before anybody let this computer in, so no service was set up")
}

// joinOnServer is the join that invite starts on a server, or that it started
// before. One with another invite that still waits makes place for it.
func joinOnServer(ctx context.Context, out io.Writer, root, invite string) (*netmember.Member, error) {
	m, err := netmember.Find(root)
	if err != nil {
		return nil, fmt.Errorf("-network-join: %w", err)
	}
	if m != nil && !m.Joined() {
		// It may have been let in, or turned away, while no kakel ran.
		st, err := m.StandOfJoin(ctx, time.Now())
		if err != nil {
			log.Printf("network: the join started before: %v", err)
		}
		if _, listed := m.Device(); st == netmember.JoinWaits && (listed || sameInvite(m, invite)) {
			return m, nil
		}
		if st != netmember.JoinIn {
			// One that can't be joined with gives up nothing.
			if err := readsOnServer(invite); err != nil {
				return nil, err
			}
			_, _ = fmt.Fprintf(out, "An earlier join of %s is given up for this one.\n", netName(m.Told()))
			log.Printf("network: an earlier join of %s is given up for a new one", netName(m.Told()))
			// Removed first: a kakel that still waits with it sees that it was
			// given up here, and not that somebody said no.
			if err := m.Leave(); err != nil {
				return nil, fmt.Errorf("-network-join: %w", err)
			}
			if err := m.Withdraw(ctx); err != nil {
				log.Printf("network: cancel the earlier join: %v", err)
			}
			m = nil
		}
	}
	if m != nil {
		return m, inAlready(out, m, invite)
	}
	// A server holds no admin key: an invite for a laptop or desktop is
	// refused with words saying so.
	m, err = netmember.Join(ctx, root, netmember.JoinRequest{Link: invite, DeviceName: deviceName()}, time.Now())
	if err != nil {
		to := "the network"
		if nl, e := relay.ParseNetworkLink(strings.TrimSpace(invite)); e == nil {
			to = inviteTo(nl)
		}
		return nil, fmt.Errorf("-network-join: %w", joinFailed(err, to))
	}
	return m, nil
}

// inAlready answers -network-join on a computer that is in the network m: an invite to
// the same one isn't needed, and one to another is an error that says how to get there.
func inAlready(out io.Writer, m *netmember.Member, invite string) error {
	here := netName(m.Told())
	// One that ran out tells its network too.
	if nl, inv, err := netmember.ReadInvite(invite, time.Unix(0, 0)); err == nil && inv.Network != m.Told().Network {
		to := "another network"
		switch name := cleanName(nl.Name, 40); name {
		case "":
		case cleanName(m.Told().Name, 40):
			to += ", also called " + name
		default:
			to += ", " + name
		}
		return fmt.Errorf("-network-join: this computer is in the network %s, and the invite is to %s. "+
			"To go there, type %s here first, and then this command again", here, to, leaveCommand)
	}
	_, _ = fmt.Fprintf(out, "kakel is in the network %s already: -network-join is not needed again. To leave that network, type %s.\n", here, leaveCommand)
	return nil
}

// readsOnServer says why a server can't join with invite, nil when it may.
func readsOnServer(invite string) error {
	_, inv, err := netmember.ReadInvite(invite, time.Now())
	if err == nil && inv.Role != network.RoleServer {
		err = netmember.ErrServerInvite
	}
	if err != nil {
		return fmt.Errorf("-network-join: %w", err)
	}
	return nil
}

// sameInvite reports whether the join of m was made with invite, as a link or
// its one line.
func sameInvite(m *netmember.Member, invite string) bool {
	j := m.Joining()
	if j == nil {
		return false
	}
	_, got, err := netmember.ReadInvite(invite, time.Unix(0, 0))
	was, bad := network.ParseInvite(j.Invite)
	return err == nil && bad == nil && got.String() == was.String()
}

// joinNetworkHeadless joins the network kakel -serve -network-join names, or goes
// on waiting for a join started before, and prints what to compare. What came of it
// is printed as it comes (netLetIn, netNotLetIn).
func (a *app) joinNetworkHeadless(invite string) error {
	out := a.serveOut()
	if m := a.net.m; m != nil && (m.Joined() || sameInvite(m, invite)) {
		if m.Joined() {
			return inAlready(out, m, invite)
		}
		a.join.typed = true
		sayWaiting(out, m, waitsOn)
		return nil
	}
	root, err := a.networkRoot()
	if err != nil {
		return err
	}
	if a.net.m != nil {
		if err := readsOnServer(invite); err != nil {
			return err
		}
		a.netDrop()
	}
	m, err := joinOnServer(a.ctx, out, root, invite)
	if err != nil {
		return err
	}
	a.netTake(m)
	a.showNetwork()
	if !m.Joined() {
		a.join.typed = true
		sayWaiting(out, m, waitsOn)
	}
	return nil
}

// waitsOn is what Ctrl+C does to a join of kakel -serve: it isn't a Cancel, as
// what starts kakel again, as with the computer, stops it the same way.
const waitsOn = "You can stop kakel meanwhile: it goes on when you start it again."

// sayWaiting prints that a join waits for a yes, and what to compare there: the
// four words, each time on a line of their own, or the device key where the other
// kakel doesn't know them. stops says what stopping it does.
func sayWaiting(out io.Writer, m *netmember.Member, stops string) {
	i := m.Told()
	to := netName(i)
	if i.Joining == nil {
		return
	}
	until := time.Unix(i.Joining.Expires, 0).Format("15:04")
	_, _ = fmt.Fprintf(out, "\nThis computer asks to join %s as a %s, called %s.\n", to, roleWords(i.Role), i.DeviceName)
	if i.Joining.Words != "" {
		_, _ = fmt.Fprintf(out, "Pick these four words on the computer that made the invite. All four must match:\n\n  %s\n\n", i.Joining.Words)
		_, _ = fmt.Fprintf(out, "If they are not among those it shows, choose %s there.\n", noneOfThese)
	} else {
		_, _ = fmt.Fprintf(out, "Compare this device key with the one that the computer that made the invite shows:\n\n  %s\n\n", m.Fingerprint())
		_, _ = fmt.Fprintf(out, "If it asks about four words instead, choose %s there.\n", noneOfThese)
	}
	_, _ = fmt.Fprintf(out, "Waiting to be let in. The invite is good until %s. %s\n", until, stops)
}
