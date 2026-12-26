package app

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"encoding/json/jsontext"
	jsonv2 "encoding/json/v2"
	"errors"
	"fmt"
	"log"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"

	"golang.org/x/crypto/ssh"

	"github.com/marrasen/kakel/machines"
	"github.com/marrasen/kakel/netmember"
	"github.com/marrasen/kakel/network"
	"github.com/marrasen/kakel/remote"
	"github.com/marrasen/kakel/settings"
)

// Shared machines (#353): machines shared with every kakel in the
// user's network. Each is a shared record in the network's store, never
// a line of servers.json, and stands in the server list beside this
// kakel's own (remote.Book.SetShared). Its record carries what every
// kakel needs: name, address, port, user, Via, Term, Setup, the folder
// it is in, by the folders' names, its profiles, where its files open
// and its locations. What belongs to one kakel is kept on it: the key
// files it signs in with, whether it forwards the agent and the shell
// its new terminal runs, in here.json beside the store, and its card's
// size in settings.json, by the machine's ID (netmachinefiles.go).
//
// Host keys are shared records too, one per host as the check names it
// (host:port): a key learned on one kakel is known on all, with no
// question, and a changed key is refused on all.
//
// Only an admin kakel writes them; the records are signed and sealed as
// netmember does every record. The program's goroutine never takes the
// network's lock, so records are read and written on goroutines of
// their own, and what they find comes back as an event.

// ShareMachine shares the saved server Machine with every kakel in the
// network: a new ID, its folder and profiles in the network's store, and
// every reference here moved to the new ID in one step.
type ShareMachine struct{ Machine machines.ID }

// KeepMachineHere keeps the shared machine Machine on this computer only:
// a new ID in servers.json, every reference moved, and its record
// deleted, so the other kakels no longer list it.
type KeepMachineHere struct{ Machine machines.ID }

// ForgetSharedHostKey forgets the host key the user's kakels keep for
// the shared machine Machine, so the next connection learns it again.
type ForgetSharedHostKey struct{ Machine machines.ID }

// sharedBody is a shared machine's record.
type sharedBody struct {
	Name    string `json:"name"`
	Address string `json:"address"`
	Port    int    `json:"port,omitempty"`
	User    string `json:"user,omitempty"`
	// Via is a shared machine's ID or a kakel's ("net:" and its device
	// ID), "" for none.
	Via   string `json:"via,omitempty"`
	Term  string `json:"term,omitempty"`
	Setup bool   `json:"shellSetup,omitempty"`
	// Folder is the folder it is in on the Machines pane, by the names
	// of the folders from the top; empty for none. By name, so a folder
	// one kakel has already is the one it goes in there.
	Folder []string `json:"folder,omitempty"`
	// Profiles are its profiles, their HostID left empty.
	Profiles []settings.Profile `json:"profiles,omitempty"`
	// FilesDefault is the folder its files open at, as settings.json
	// keeps it for a machine: "found:home", or "loc:" and a path.
	FilesDefault string `json:"filesDefault,omitempty"`
	// Locations are the folders saved for it alone, their Machine left
	// empty, and LocationOrder the order of its places, as settings.json
	// keeps them for a machine.
	Locations     []settings.Favourite `json:"locations,omitempty"`
	LocationOrder []string             `json:"locationOrder,omitempty"`
	// Unknown holds what a newer kakel wrote that this one does not
	// know, written back as it came.
	Unknown jsontext.Value `json:",embed"`
}

// hostKeyBody is a shared host key record: the keys the user's kakels
// know for a host, as authorized_keys lines.
type hostKeyBody struct {
	Host    string         `json:"host"`
	Keys    []string       `json:"keys"`
	Unknown jsontext.Value `json:",embed"`
}

// sharedMachine is a shared machine as read from the store.
type sharedMachine struct {
	// ID is its ID among the machines, remote.SharedPrefix and Rec,
	// the record's.
	ID, Rec string
	Body    sharedBody
}

// sharedKey is a host key record as read: its record and its keys.
// Recs are every record found for its host: one, unless an older kakel
// made one of its own with a random ID.
type sharedKey struct {
	Rec  string
	Recs []string
	Body hostKeyBody
	Keys []ssh.PublicKey
}

// hostKeyRec is the record ID of the host key record for host in the
// network: the same on every kakel, so two kakels that learn a key for
// one host at once write one record, and sync settles which edit wins.
func hostKeyRec(network, host string) string {
	sum := sha256.Sum256([]byte("kakel host key\x00" + network + "\x00" + host))
	return hex.EncodeToString(sum[:16])
}

// hereMachine is what this kakel alone keeps for a shared machine.
type hereMachine struct {
	Identities   []string `json:"identities,omitempty"`
	ForwardAgent bool     `json:"forwardAgent,omitempty"`
	// Shell is the profile its new terminal runs here, "" for the
	// account's own shell.
	Shell string `json:"shell,omitempty"`
}

// hereFile is here.json, in the network's folder: what this kakel alone
// keeps for the shared machines, by ID. Never synced.
type hereFile struct {
	Machines map[string]hereMachine `json:"machines,omitempty"`
	// Kakels are what this kakel alone keeps for the kakels of the
	// network, by device ID: the name a saved kakel moved to its card
	// had (#360), and whether it forwards its agent to each (#356).
	Kakels map[string]hereKakel `json:"kakels,omitempty"`
	// Waits are this kakel's own machines to share once nothing here uses
	// them, by ID (shareWaited).
	Waits []string `json:"waits,omitempty"`
}

const hereName = "here.json"

// sharedSnap is what a read of the store found.
type sharedSnap struct {
	machines []sharedMachine
	keys     map[string]sharedKey
	here     hereFile
	skipped  int
	// auth is the list of keys put on the shared machines (#356).
	auth authKeysBody
	// shown are the machines the kakels show (#354), left the machines
	// removed kakels left, and leftNames what those kakels were called.
	shown     []shownMachine
	left      []leftMachine
	leftNames map[string]string
	// served is how each other kakel was reached before it joined, by
	// device ID (#360).
	served map[string]netmember.Served
}

// netSharedHere is the program's hold on the shared machines.
type netSharedHere struct {
	// machines are the shared machines, by ID; here what this kakel
	// keeps for them alone.
	machines map[string]sharedMachine
	here     hereFile
	// keys are the shared host keys by host, read by dials on their own
	// goroutines.
	keys atomic.Pointer[map[string]sharedKey]
	// files is what the records say of the machines' files, read by
	// the file manager on its own goroutines.
	files atomic.Pointer[sharedFiles]
	// applied is the folder each machine's record last put it in here,
	// by ID: a folder is made for it only when its record says another.
	applied map[string][]string
	// reading says a read is on its way, again that another is wanted
	// after it, and writing how many writes are on their way: a read
	// started before a write lands is not taken.
	reading, again bool
	writing        int
	gen            uint64
	// offer says to offer to share this kakel's machines once the
	// first sync is through: "create" or "join".
	offer string
	// skipped is how many shared records the last read couldn't open,
	// to log a change once.
	skipped int
	// filesMoveTried are the shared machines whose folders netMoveOut
	// has tried to write to their record this run, by ID: a write that
	// fails is not tried again on every read.
	filesMoveTried map[string]bool
	// twinsAsked are the machines of this kakel's own already offered to
	// merge with a shared one they duplicate, by ID: asked once.
	twinsAsked map[string]bool
	// read says the store has been read since this kakel joined.
	read bool
	// shown are the machines the other kakels show, by their ID among
	// the machines; mine this kakel's own records, by the ID of the
	// machine each shows, and extra its records that show a machine
	// twice, to delete (#354).
	shown map[string]shownMachine
	mine  map[string]shownMachine
	extra []shownMachine
	// left are the machines removed kakels left, leftNames what those
	// kakels were called, and lost what their last heads named that no
	// copy here holds, by device, until dismissed.
	left      []leftMachine
	leftNames map[string]string
	lost      map[string][]string
	// knownKeys are the host keys known_hosts holds, by host, as the
	// file stood at knownStamp.
	knownKeys  map[string][]ssh.PublicKey
	knownStamp string
}

// netshReady makes the maps a.netsh writes into, where they are none.
func (a *app) netshReady() {
	if a.netsh.machines == nil {
		a.netsh.machines = map[string]sharedMachine{}
	}
	if a.netsh.applied == nil {
		a.netsh.applied = map[string][]string{}
	}
	if a.netsh.here.Machines == nil {
		a.netsh.here.Machines = map[string]hereMachine{}
	}
}

// sharedID is the ID among the machines of the shared record rec.
func sharedID(rec string) string { return remote.SharedPrefix + rec }

// netAdmin reports whether this kakel may write shared records: it is
// in a network, approved, as an admin.
func (a *app) netAdmin() bool {
	return a.net.cur.Load() != nil && a.net.info.Role == network.RoleAdmin
}

// errSharedByAdmin says this kakel may not change shared machines.
var errSharedByAdmin = errors.New("only a laptop or desktop in your network changes the machines shared with your computers")

// readShared reads the shared machines and host keys from m's copy.
// The caller holds the network's lock.
func readShared(m *netmember.Member) (sharedSnap, error) {
	snap := sharedSnap{keys: map[string]sharedKey{}}
	recs, skipped, err := m.Opened(network.KindMachine)
	if err != nil {
		return snap, err
	}
	snap.skipped += skipped
	for _, r := range recs {
		var b sharedBody
		if err := jsonv2.Unmarshal(r.Body, &b); err != nil {
			snap.skipped++
			continue
		}
		snap.machines = append(snap.machines, sharedMachine{ID: sharedID(r.ID), Rec: r.ID, Body: b})
	}
	keys, skipped, err := m.Opened(network.KindHostKey)
	if err != nil {
		return snap, err
	}
	snap.skipped += skipped
	for _, r := range keys {
		var b hostKeyBody
		if err := jsonv2.Unmarshal(r.Body, &b); err != nil || b.Host == "" {
			snap.skipped++
			continue
		}
		k := sharedKey{Rec: r.ID, Recs: []string{r.ID}, Body: b}
		for _, line := range b.Keys {
			if pk, _, _, _, err := ssh.ParseAuthorizedKey([]byte(line)); err == nil {
				k.Keys = append(k.Keys, pk)
			}
		}
		// Two records for one host, one made by an older kakel: the keys
		// of both count, and the one with the ID every kakel derives is
		// the one written.
		if have, ok := snap.keys[b.Host]; ok {
			k.Keys = append(k.Keys, have.Keys...)
			k.Recs = append(k.Recs, have.Recs...)
			if have.Rec == hostKeyRec(m.Told().Network, b.Host) {
				k.Rec, k.Body = have.Rec, have.Body
			}
		}
		snap.keys[b.Host] = k
	}
	snap.here = readHere(m)
	if snap.auth, err = readAuthKeys(m); err != nil {
		return snap, err
	}
	snap.served = m.Served()
	if err := readShown(m, &snap); err != nil {
		return snap, err
	}
	return snap, nil
}

// readHere reads here.json, empty when there is none or it won't read.
func readHere(m *netmember.Member) hereFile {
	var h hereFile
	raw, err := os.ReadFile(filepath.Join(m.Dir, hereName))
	if err == nil {
		if err := json.Unmarshal(raw, &h); err != nil {
			log.Printf("network: %s is damaged, so the key files kept for shared machines are forgotten: %v", filepath.Join(m.Dir, hereName), err)
		}
	}
	if h.Machines == nil {
		h.Machines = map[string]hereMachine{}
	}
	return h
}

// saveHere writes here.json.
func (a *app) saveHere() error {
	m := a.net.cur.Load()
	if m == nil {
		return errNotInNetwork
	}
	raw, err := json.MarshalIndent(a.netsh.here, "", "\t")
	if err != nil {
		return err
	}
	// A read already on its way holds the old here.json: it must not
	// put it back over this one.
	a.netsh.gen++
	path := filepath.Join(m.Dir, hereName)
	tmp := path + ".new"
	if err := os.WriteFile(tmp, raw, 0o600); err != nil {
		return err
	}
	return renameOver(tmp, path)
}

// netReadShared reads the shared machines again, off the program's
// goroutine, and takes what it finds. A read asked for while one is on
// its way runs after it.
func (a *app) netReadShared() {
	m := a.net.cur.Load()
	if m == nil {
		a.netTakeShared(nil, sharedSnap{})
		return
	}
	if a.netsh.reading {
		a.netsh.again = true
		return
	}
	a.netsh.reading = true
	gen := a.netsh.gen
	go func() {
		a.net.mu.Lock()
		snap, err := readShared(m)
		a.net.mu.Unlock()
		a.events <- func() {
			a.netsh.reading = false
			switch {
			case a.net.cur.Load() != m:
			case err != nil:
				log.Printf("network: read the shared machines: %v", err)
			case a.netsh.writing > 0 || a.netsh.gen != gen:
				// A write of this kakel's landed since, or is on its
				// way: what was read may not hold it. The write reads
				// again once it is in.
			default:
				a.netTakeShared(m, snap)
			}
			if a.netsh.again {
				a.netsh.again = false
				a.netReadShared()
			}
		}
	}()
}

// netTakeShared takes what a read of the store found, on the program's
// goroutine: the shared machines into the server list, their folders,
// profiles and host keys. A nil m takes them all away.
func (a *app) netTakeShared(m *netmember.Member, snap sharedSnap) {
	if m == nil {
		if a.netsh.machines == nil {
			return
		}
		a.netsh.machines, a.netsh.applied, a.netsh.here, a.netsh.offer = nil, nil, hereFile{}, ""
		a.netsh.read = false
		a.netsh.keys.Store(nil)
		a.netsh.files.Store(nil)
		a.net.keys.auth = authKeysBody{}
		a.netDropShown()
		if a.book != nil {
			a.book.SetShared(nil, nil)
			a.st.Saved = a.book.Hosts()
		}
		a.st.MachineFolders = a.foldersNow()
		a.sharedProfilesChanged()
		return
	}
	if snap.skipped != a.netsh.skipped && snap.skipped > 0 {
		log.Printf("network: %d shared records couldn't be opened here, and are left out", snap.skipped)
	}
	// Machines whose record went, as they were, for an admin kakel to
	// take its block off. Not when a record couldn't be opened: that
	// one may be among them, and still shared.
	var gone []remote.Host
	if a.netsh.read && snap.skipped == 0 && a.netAdmin() {
		in := map[string]bool{}
		for _, sm := range snap.machines {
			in[sm.ID] = true
		}
		for id, sm := range a.netsh.machines {
			if !in[id] && !a.net.keys.clearing[machines.ID(id)] {
				gone = append(gone, a.sharedHost(sm))
			}
		}
	}
	a.netsh.skipped = snap.skipped
	a.netsh.here = snap.here
	a.netshReady()
	// The names kept for kakels moved in come with here.json.
	a.netKakels()
	by := map[string]sharedMachine{}
	for _, sm := range snap.machines {
		by[sm.ID] = sm
	}
	a.netsh.machines = by
	a.netShellsGone()
	keys := snap.keys
	a.netsh.keys.Store(&keys)
	a.net.keys.auth = snap.auth
	a.netAuthDue()
	for _, h := range gone {
		a.netAuthGone(h, a.net.keys.machines[machines.ID(h.ID)])
	}
	a.putSharedInBook()
	a.netsh.read = true
	a.netTakeShown(snap)
	a.netMakeFolders()
	a.st.MachineFolders = a.foldersNow()
	a.sharedProfilesChanged()
	a.netMoveOut()
	// Offered once the first sync is through, and the recovery code is
	// put away: one question at a time.
	switch {
	case a.netsh.offer != "" && a.netSynced1() && a.net.code == "":
		offer := a.netsh.offer
		a.netsh.offer = ""
		a.offerToShare(offer == "join")
	case a.netsh.offer == "":
		// The share offer merges these too, so only once it is out of
		// the way.
		a.offerToMergeTwins()
	}
	a.stepsShare()
	a.netTellServed()
	a.offerToMoveIn(snap.served)
}

// sharedTwins are this kakel's own machines that duplicate a shared one,
// with its name, user, address and port, by ID, and the shared one each
// duplicates. One is left by a share that stopped between writing its
// record and moving what this kakel keeps, or a record that came back
// after Keep on this computer only, when another kakel's later edit won.
func (a *app) sharedTwins() (twins map[machines.ID]machines.ID, order []machines.ID) {
	if a.book == nil {
		return nil, nil
	}
	shared := a.book.Shared()
	twins = map[machines.ID]machines.ID{}
	for _, h := range a.book.Own() {
		i := slices.IndexFunc(shared, func(o remote.Host) bool {
			return strings.EqualFold(o.Name, h.Name) && sameMachine(o, h)
		})
		if i < 0 {
			continue
		}
		twins[machines.ID(h.ID)] = machines.ID(shared[i].ID)
		order = append(order, machines.ID(h.ID))
	}
	return twins, order
}

// offerToMergeTwins offers, once each, to merge each of this kakel's own
// machines that duplicates a shared one into it (sharedTwins): what
// this kakel keeps for it moves to the shared one, as a share that
// stopped half way would have done.
func (a *app) offerToMergeTwins() {
	if !a.netAdmin() {
		return
	}
	twins, order := a.sharedTwins()
	if a.netsh.twinsAsked == nil {
		a.netsh.twinsAsked = map[string]bool{}
	}
	order = slices.DeleteFunc(order, func(id machines.ID) bool { return a.netsh.twinsAsked[string(id)] })
	if len(order) == 0 {
		return
	}
	var ticks []string
	for _, id := range order {
		a.netsh.twinsAsked[string(id)] = true
		h, _ := a.book.LookupID(string(id))
		ticks = append(ticks, fmt.Sprintf("Merge %s (%s) into the shared one", h.Name, h.Target()))
	}
	ticked := make([]bool, len(ticks))
	for i := range ticked {
		ticked[i] = true
	}
	text := "These machines are both shared with your computers and kept on this computer only, under one name. " +
		"Each one ticked is merged into the shared one: what this kakel keeps for it moves there, and the copy kept here goes. " +
		"To keep one on this computer only after that, pick Keep on This Kakel Only in its gear menu."
	q := Ask{Title: "Merge these into the shared ones?", Text: text, Ticks: ticks, Ticked: ticked, Yes: "Merge Ticked", No: "Not Now", Icon: "git-merge"}
	ctx := a.ctx
	go func() {
		ans, err := a.ask(ctx, q)
		if err != nil {
			return
		}
		out := shareAnswer{Merge: map[machines.ID]machines.ID{}}
		for i, yes := range ans.Answers {
			if yes == "yes" && i < len(order) {
				out.Merge[order[i]] = twins[order[i]]
			}
		}
		if len(out.Merge) == 0 {
			return
		}
		select {
		case a.events <- func() { a.handle(out) }:
		case <-ctx.Done():
		}
	}()
}

// putSharedInBook puts the shared machines in the server list as they
// stand in a.netsh. One that doesn't check is left out and logged.
func (a *app) putSharedInBook() {
	if a.book == nil {
		return
	}
	hosts := make([]remote.Host, 0, len(a.netsh.machines))
	for _, sm := range a.netsh.machines {
		h := a.sharedHost(sm)
		if err := h.Validate(); err != nil {
			log.Printf("network: the shared machine %q is left out: %v", sm.Body.Name, err)
			continue
		}
		hosts = append(hosts, h)
	}
	a.book.SetShared(hosts, sharedWriter{a})
	a.st.Saved = a.book.Hosts()
}

// sharedHost is the shared machine sm as the server list holds it.
func (a *app) sharedHost(sm sharedMachine) remote.Host {
	b := sm.Body
	here := a.netsh.here.Machines[sm.ID]
	return remote.Host{ID: sm.ID, Name: b.Name, Address: b.Address, Port: b.Port, User: b.User, Via: b.Via,
		Term: b.Term, Setup: b.Setup, Identities: slices.Clone(here.Identities), ForwardAgent: here.ForwardAgent}
}

// sharedWriter writes changes to shared machines made through the
// server list. The Book calls it holding its lock, so it never calls
// the Book back.
type sharedWriter struct{ a *app }

// PutShared implements remote.SharedWriter. What this kakel alone keeps,
// its key files and whether it forwards the agent, is saved on any
// kakel; what every kakel shares only on an admin one, and its record is
// written only when some of that changed.
func (w sharedWriter) PutShared(h remote.Host) error {
	a := w.a
	a.netshReady()
	sm, ok := a.netsh.machines[h.ID]
	if !ok {
		return fmt.Errorf("%q is no longer shared with your computers", h.Name)
	}
	next := sm
	next.Body.Name, next.Body.Address, next.Body.Port, next.Body.User = h.Name, h.Address, h.Port, h.User
	next.Body.Via, next.Body.Term, next.Body.Setup = h.Via, h.Term, h.Setup
	b := sm.Body
	changed := b.Name != h.Name || b.Address != h.Address || b.Port != h.Port || b.User != h.User ||
		b.Via != h.Via || b.Term != h.Term || b.Setup != h.Setup
	if changed && !a.netAdmin() {
		return errSharedByAdmin
	}
	was, had := a.netsh.here.Machines[h.ID]
	here := hereMachine{Identities: slices.Clone(h.Identities), ForwardAgent: h.ForwardAgent, Shell: was.Shell}
	if !slices.Equal(here.Identities, was.Identities) || here.ForwardAgent != was.ForwardAgent {
		a.putHere(h.ID, here)
		if err := a.saveHere(); err != nil {
			if had {
				a.netsh.here.Machines[h.ID] = was
			} else {
				delete(a.netsh.here.Machines, h.ID)
			}
			return fmt.Errorf("keep the key files of %s on this kakel: %w", h.Name, err)
		}
	}
	if !changed {
		return nil
	}
	a.netsh.machines[h.ID] = next
	a.netWriteMachine(next, "save "+h.Name)
	return nil
}

// RemoveShared implements remote.SharedWriter. kakel's block comes off
// the machine first, reached under its ID while it is still there to
// connect to, so a kakel lost later keeps no key on it. Where it can't
// be reached the machine is still removed, and the user told kakel's
// keys may still be on it.
func (w sharedWriter) RemoveShared(h remote.Host) error {
	a := w.a
	if _, ok := a.netsh.machines[h.ID]; !ok {
		return fmt.Errorf("%q is no longer shared with your computers", h.Name)
	}
	if !a.netAdmin() {
		return errSharedByAdmin
	}
	id := machines.ID(h.ID)
	if a.net.keys.clearing[id] {
		return nil
	}
	if a.net.keys.clearing == nil {
		a.net.keys.clearing = map[machines.ID]bool{}
	}
	a.net.keys.clearing[id] = true
	finish := func(err error) {
		delete(a.net.keys.clearing, id)
		delete(a.net.keys.machines, id)
		if err != nil {
			a.failed("Removed "+h.Name+", but kakel's keys may still be on it",
				"kakel couldn't take your network's keys off "+h.Name+" in "+strconv.Itoa(authClearTries)+" tries: "+err.Error()+". "+handDelete)
		}
		sm, ok := a.netsh.machines[h.ID]
		if !ok {
			return
		}
		delete(a.netsh.machines, h.ID)
		if _, kept := a.netsh.here.Machines[h.ID]; kept {
			delete(a.netsh.here.Machines, h.ID)
			if err := a.saveHere(); err != nil {
				log.Printf("network: forget the key files of %s: %v", h.Name, err)
			}
		}
		a.netWrite("remove "+h.Name, func(m *netmember.Member) error {
			return m.DeleteShared(sm.Rec, network.KindMachine)
		})
	}
	// A twin, another shared machine on the same server and user, keeps
	// the same authorized_keys: its block stays.
	if a.sharedTwin(h, h.ID) {
		log.Printf("network: %s shares its server and user with another shared machine, so kakel's block stays there", h.Name)
		finish(nil)
		return nil
	}
	a.netAuthClearOn(id, h.Name, a.net.keys.machines[id], nil, finish)
	return nil
}

// sharedTwin reports whether a shared machine other than the one with
// ID skip has h's server, user and port: then it signs in with the same
// authorized_keys, which keeps kakel's block for it.
func (a *app) sharedTwin(h remote.Host, skip string) bool {
	for _, sm := range a.netsh.machines {
		if sm.ID != skip && sameMachine(a.sharedHost(sm), h) {
			return true
		}
	}
	return false
}

// netWriteMachine writes sm's record, saying what in a failure.
func (a *app) netWriteMachine(sm sharedMachine, what string) {
	body, err := jsonv2.Marshal(sm.Body)
	if err != nil {
		a.failed("Couldn't "+what, err.Error())
		return
	}
	a.netWrite(what, func(m *netmember.Member) error {
		return m.WriteShared(sm.Rec, network.KindMachine, body)
	})
}

// netWrite runs write on the network off the program's goroutine, then
// sends it to the relay. A failure is said, and logged; either way the
// shared machines are read again once it is done.
func (a *app) netWrite(what string, write func(m *netmember.Member) error) {
	a.netWriteThen(what, write, nil)
}

// netWriteThen is netWrite, and then ok on the program's goroutine once
// the write worked.
func (a *app) netWriteThen(what string, write func(m *netmember.Member) error, ok func()) {
	a.netWriteOr(what, write, ok, nil)
}

// netWriteOr is netWriteThen, with fail, when it isn't nil, taking a
// failure in place of saying it: for a write the user didn't ask for.
func (a *app) netWriteOr(what string, write func(m *netmember.Member) error, ok func(), fail func(error)) {
	m := a.net.cur.Load()
	if m == nil {
		if fail != nil {
			fail(errNotInNetwork)
			return
		}
		a.failed("Couldn't "+what, errNotInNetwork.Error())
		return
	}
	a.netsh.writing++
	a.netsh.gen++
	ctx := a.ctx
	go func() {
		a.net.mu.LockNow()
		err := write(m)
		a.net.mu.Unlock()
		a.events <- func() {
			a.netsh.writing--
			// A read that began before this write finished may hold the
			// store as it was before it: it is never taken (netReadShared).
			a.netsh.gen++
			switch {
			case err != nil && fail != nil:
				fail(err)
			case err != nil:
				a.failed("Couldn't "+what, err.Error())
			case ok != nil:
				ok()
			}
			a.netReadShared()
		}
		if err == nil {
			// Sent now, where the relay answers; the outbox keeps it
			// otherwise.
			a.netRefresh(ctx, m, nil, 0)
		}
	}()
}

// sharedKeysOf hands a dial the host keys the user's kakels keep.
type sharedKeysOf struct{ a *app }

// Known implements remote.SharedHostKeys.
func (k sharedKeysOf) Known(hostname string) []ssh.PublicKey {
	keys := k.a.netsh.keys.Load()
	if keys == nil {
		return nil
	}
	return slices.Clone((*keys)[hostname].Keys)
}

// Learned implements remote.SharedHostKeys: the key goes to every kakel,
// written on the program's goroutine.
func (k sharedKeysOf) Learned(hostname string, key ssh.PublicKey) {
	select {
	case k.a.events <- func() { k.a.netLearnKey(hostname, key) }:
	case <-k.a.ctx.Done():
	}
}

// hostConfig is what dials the saved machine h: the host keys the user's
// kakels keep, for a shared one.
func (a *app) hostConfig(h remote.Host) remote.Config {
	cfg := h.Config()
	if remote.IsShared(h.ID) && a.net.cur.Load() != nil {
		cfg.SharedKeys = sharedKeysOf{a}
		// Its own key first where kakel's block there holds it, and
		// only there, so a machine that doesn't hold it isn't asked one
		// key more against its limit of tries.
		if a.netKeyOn(h.ID) {
			cfg.First = a.deviceSigner()
		}
	}
	if _, _, ok := machines.ID(h.ID).Shown(); ok {
		a.hostConfigShown(h, &cfg)
	}
	return cfg
}

// netLearnKey keeps key for host for every kakel: a key a dial to a
// shared machine took here, by known_hosts or the user's yes.
func (a *app) netLearnKey(host string, key ssh.PublicKey) {
	a.netLearnKeys(host, []ssh.PublicKey{key})
}

// netShareHostKeys keeps, for every kakel, the host keys known_hosts
// holds for each machine of group, just shared: another kakel opens it
// with no host key question, before this one dials it again (S2).
// known_hosts is only read.
func (a *app) netShareHostKeys(group []remote.Host) {
	for _, h := range group {
		host := hostKeyName(h)
		keys, err := a.knownHostKeys(host)
		if err != nil {
			log.Printf("network: read the host keys of %s to keep them for your computers: %v", h.Name, err)
			continue
		}
		if len(keys) > 0 {
			a.netLearnKeys(host, keys)
		}
	}
}

// netLearnKeys keeps keys for host for every kakel, beside those kept
// already, in one write.
func (a *app) netLearnKeys(host string, keys []ssh.PublicKey) {
	all := a.netsh.keys.Load()
	var have sharedKey
	if all != nil {
		have = (*all)[host]
	}
	var add []ssh.PublicKey
	for _, key := range keys {
		known := func(k ssh.PublicKey) bool { return string(k.Marshal()) == string(key.Marshal()) }
		if !slices.ContainsFunc(have.Keys, known) && !slices.ContainsFunc(add, known) {
			add = append(add, key)
		}
	}
	if len(add) == 0 {
		return
	}
	if !a.netAdmin() {
		log.Printf("network: learned the host key of %s; only a laptop or desktop in your network keeps it for your other computers", host)
		return
	}
	if want := hostKeyRec(a.net.info.Network, host); have.Rec != want {
		// Written under the ID every kakel derives, with the keys of
		// any record an older kakel made.
		have.Rec = want
		have.Recs = append(slices.Clone(have.Recs), want)
		have.Body.Host = host
	}
	// Every key known for the host, from whichever record it came.
	have.Keys = append(slices.Clone(have.Keys), add...)
	have.Body.Keys = nil
	for _, k := range have.Keys {
		if line := strings.TrimSpace(string(ssh.MarshalAuthorizedKey(k))); !slices.Contains(have.Body.Keys, line) {
			have.Body.Keys = append(have.Body.Keys, line)
		}
	}
	next := map[string]sharedKey{}
	if all != nil {
		for h, k := range *all {
			next[h] = k
		}
	}
	next[host] = have
	a.netsh.keys.Store(&next)
	body, err := jsonv2.Marshal(have.Body)
	if err != nil {
		log.Printf("network: keep the host key of %s: %v", host, err)
		return
	}
	for _, key := range add {
		log.Printf("network: kept the %s host key of %s for your computers", key.Type(), host)
	}
	a.netWrite("keep the host key of "+host+" for your computers", func(m *netmember.Member) error {
		return m.WriteShared(have.Rec, network.KindHostKey, body)
	})
}

// hostKeyName is the name the host key check knows h by: host:port.
func hostKeyName(h remote.Host) string {
	port := h.Port
	if port == 0 {
		port = 22
	}
	return net.JoinHostPort(h.Address, strconv.Itoa(port))
}

// forgetSharedHostKey forgets the host key the user's kakels keep for
// the shared machine id.
func (a *app) forgetSharedHostKey(id machines.ID) error {
	sm, ok := a.netsh.machines[string(id)]
	if !ok {
		return errors.New("that machine is not shared with your computers")
	}
	if !a.netAdmin() {
		return errSharedByAdmin
	}
	host := hostKeyName(a.sharedHost(sm))
	keys := a.netsh.keys.Load()
	if keys == nil {
		return fmt.Errorf("your computers keep no host key for %s", sm.Body.Name)
	}
	have, ok := (*keys)[host]
	if !ok {
		return fmt.Errorf("your computers keep no host key for %s", sm.Body.Name)
	}
	next := map[string]sharedKey{}
	for h, k := range *keys {
		if h != host {
			next[h] = k
		}
	}
	a.netsh.keys.Store(&next)
	log.Printf("network: forgot the host key your computers keep for %s (%s), as asked", sm.Body.Name, host)
	recs := slices.Compact(slices.Sorted(slices.Values(append(slices.Clone(have.Recs), have.Rec))))
	a.netWrite("forget the host key of "+sm.Body.Name, func(m *netmember.Member) error {
		var problems []error
		for _, rec := range recs {
			if err := m.DeleteShared(rec, network.KindHostKey); err != nil {
				problems = append(problems, err)
			}
		}
		return errors.Join(problems...)
	})
	a.worked("Forgot the host key of "+sm.Body.Name, "The next connection learns it again, on any of your computers.", "")
	return nil
}

// handleShared carries out an intent about shared machines, and reports
// whether it was one.
func (a *app) handleShared(in any) bool {
	var err error
	var what string
	switch in := in.(type) {
	case ShareMachine:
		a.shareOrWait([]machines.ID{in.Machine})
	case KeepMachineHere:
		if a.shareWaits(in.Machine) {
			a.forgetWaits([]machines.ID{in.Machine})
			break
		}
		what = "Couldn't keep " + a.machines.Name(in.Machine) + " on this computer only"
		err = a.keepMachineHere(in.Machine)
	case ForgetSharedHostKey:
		what = "Couldn't forget the host key of " + a.machines.Name(in.Machine)
		err = a.forgetSharedHostKey(in.Machine)
	case shareAnswer:
		a.takeShareAnswer(in)
	case moveInAnswer:
		a.takeMoveInAnswer(in)
	default:
		return a.handleShown(in)
	}
	if err != nil {
		a.failed(what, err.Error())
	}
	return true
}

// inUse is why a machine can't take a new ID now, as busyOn says it.
type inUse struct{ why string }

func (e inUse) Error() string { return e.why }

// busyOn says why machine id can't take a new ID now: it is connected,
// or something is open on it, all of which goes by the ID it has. Its
// error is an inUse.
func (a *app) busyOn(id machines.ID) error {
	m := a.machines.Get(id)
	if m.Conn != nil || m.Window != nil || m.Dialing != nil {
		return inUse{fmt.Sprintf("disconnect %s first: its connection goes by the machine as it is saved now", a.machines.Name(id))}
	}
	for _, p := range a.st.Panes {
		if p.Machine == id && p.Kind != KindMachine {
			return inUse{fmt.Sprintf("close what is open on %s first: it goes by the machine as it is saved now", a.machines.Name(id))}
		}
	}
	return nil
}

// shareGroup is ids and every machine of this kakel's own that must be
// shared with them: the ones they are reached through, as a shared
// machine is reached only through a shared one, and the ones reached
// through them, as one of this kakel's own is never reached through a
// shared one. The ones reached through come after what they go
// through.
func shareGroup(own []remote.Host, ids []machines.ID) []remote.Host {
	in := map[string]bool{}
	for _, id := range ids {
		in[string(id)] = true
	}
	byID := map[string]remote.Host{}
	for _, h := range own {
		byID[h.ID] = h
	}
	for changed := true; changed; {
		changed = false
		for _, h := range own {
			// What it goes through, and what goes through it.
			if in[h.ID] && h.Via != "" && !in[h.Via] {
				if _, ok := byID[h.Via]; ok {
					in[h.Via], changed = true, true
				}
			}
			if !in[h.ID] && in[h.Via] {
				in[h.ID], changed = true, true
			}
		}
	}
	var out []remote.Host
	placed := map[string]bool{}
	for len(out) < len(in) {
		before := len(out)
		for _, h := range own {
			if in[h.ID] && !placed[h.ID] && (h.Via == "" || !in[h.Via] || placed[h.Via]) {
				out = append(out, h)
				placed[h.ID] = true
			}
		}
		if len(out) == before {
			break
		}
	}
	return out
}

// shareMachines shares the saved servers ids with every kakel in the
// network, with those that must go with them (shareGroup). Each gets a
// new random ID; its folder and profiles go in its record, and every
// other reference here moves to the new ID, before it leaves
// servers.json.
func (a *app) shareMachines(ids []machines.ID) error {
	group, err := a.toShare(ids)
	if err != nil {
		return err
	}
	// The new IDs first, so each Via names the new ID of what it goes
	// through.
	newIDs := map[string]string{}
	for _, h := range group {
		newIDs[h.ID] = network.NewID()
	}
	folders := a.settings.MachineFolders()
	profiles := a.settings.Profiles()
	filesDefault, locOrder, locations := a.settings.FilesDefault(), a.settings.LocationOrder(), a.settings.Locations()
	var made []sharedMachine
	for _, h := range group {
		b := sharedBody{Name: h.Name, Address: h.Address, Port: h.Port, User: h.User, Term: h.Term, Setup: h.Setup}
		if h.Via != "" {
			b.Via = sharedID(newIDs[h.Via])
		}
		b.Folder = folderPath(folders, folders.In[h.ID])
		for _, p := range profiles {
			if p.HostID == h.ID {
				p.HostID = ""
				b.Profiles = append(b.Profiles, p)
			}
		}
		// Where its files open and its locations go with it (S3).
		b.FilesDefault = filesDefault[h.ID]
		b.LocationOrder = slices.Clone(locOrder[h.ID])
		for _, l := range locations {
			if l.Machine == h.ID {
				l.Machine = ""
				b.Locations = append(b.Locations, l)
			}
		}
		made = append(made, sharedMachine{ID: sharedID(newIDs[h.ID]), Rec: newIDs[h.ID], Body: b})
	}
	// Written to the store first, off the program's goroutine: once
	// there, the rest follows here in one step.
	bodies := make([][]byte, len(made))
	for i, sm := range made {
		var err error
		if bodies[i], err = jsonv2.Marshal(sm.Body); err != nil {
			return err
		}
	}
	m := a.net.cur.Load()
	a.netsh.writing++
	a.netsh.gen++
	go func() {
		a.net.mu.LockNow()
		var err error
		for i, sm := range made {
			if err = m.WriteShared(sm.Rec, network.KindMachine, bodies[i]); err != nil {
				break
			}
		}
		a.net.mu.Unlock()
		a.events <- func() {
			a.netsh.writing--
			// As in netWriteThen: a read begun before this write finished
			// is never taken, and a fresh one is asked for.
			a.netsh.gen++
			if err != nil {
				a.failed("Couldn't share "+group[0].Name, err.Error())
				a.netReadShared()
				return
			}
			shared, err := a.sharedNow(m, group, made)
			var used inUse
			switch {
			case !shared && errors.As(err, &used):
				// Something opened on one meanwhile. Those not in use go on.
				a.shareOrWait(ids)
			case err != nil && !shared:
				a.failed("Couldn't share "+group[0].Name, err.Error())
			case err != nil:
				a.failed("Shared "+group[0].Name+", but not all went well", err.Error())
			}
			a.netReadShared()
		}
		if err == nil {
			a.netRefresh(a.ctx, m, nil, 0)
		}
	}()
	return nil
}

// toShare is the machines that are shared as ids are, with those that must
// go with them, or why they can't be now.
func (a *app) toShare(ids []machines.ID) ([]remote.Host, error) {
	if a.book == nil || a.settings == nil {
		return nil, errNoSettings
	}
	if !a.netAdmin() {
		return nil, errSharedByAdmin
	}
	for _, id := range ids {
		if remote.IsShared(string(id)) {
			return nil, fmt.Errorf("%s is shared with your computers already", a.machines.Name(id))
		}
		if _, ok := a.book.LookupID(string(id)); !ok {
			return nil, errors.New("save it first")
		}
	}
	group := shareGroup(a.book.Own(), ids)
	shared := a.book.Shared()
	for _, h := range group {
		if h.Window || h.Code != "" {
			return nil, remote.CheckShared(h, nil)
		}
		for _, o := range shared {
			if strings.EqualFold(o.Name, h.Name) {
				return nil, fmt.Errorf("a machine called %s is shared with your computers already: rename one first", o.Name)
			}
		}
	}
	// Last, so that one that waits can be shared once nothing uses it.
	for _, h := range group {
		if err := a.busyOn(machines.ID(h.ID)); err != nil {
			return nil, err
		}
	}
	return group, nil
}

// shareOrWait shares the machines ids: one that can't be doesn't stop the
// others. One in use now waits, and is shared by itself later (shareWaited).
func (a *app) shareOrWait(ids []machines.ID) {
	var now, later []machines.ID
	for _, id := range ids {
		var used inUse
		var kakel remote.KakelNotShared
		switch _, err := a.toShare([]machines.ID{id}); {
		case err == nil:
			now = append(now, id)
		case errors.As(err, &used):
			later = append(later, id)
		case errors.As(err, &kakel):
			a.kakelNotShared(id, kakel.Name)
		default:
			a.failed("Couldn't share "+a.machines.Name(id), err.Error()+". To try again, choose Share with your computers in its gear in Machines.")
		}
	}
	if len(later) > 0 {
		a.waitToShare(later)
	}
	if len(now) == 0 {
		return
	}
	if err := a.shareMachines(now); err != nil {
		a.failed("Couldn't share your machines", err.Error())
	}
}

// kakelNotShared says that the machine id isn't shared because kakel, itself
// or what it is reached through, is another kakel, and how that one joins.
func (a *app) kakelNotShared(id machines.ID, kakel string) {
	body := kakel + " is another kakel, so it joins your network itself. "
	if name := a.machines.Name(id); name != kakel {
		body = name + " is reached through " + kakel + ", which is another kakel. That one joins your network itself. "
	}
	a.post(Notice{Kind: NoticeFailed, Title: "Couldn't share " + a.machines.Name(id),
		Body: body + "If it isn't in your network yet, choose Add a computer… here. " +
			"Then open Settings › Network on " + kakel + ", choose Join a network and paste the line you get here.",
		Buttons: []NoticeButton{{Label: "Add a computer…", On: NetworkAddComputer{}}}})
}

// waitToShare has the machines ids, in use now, shared once they aren't, also
// after a restart, and says so.
func (a *app) waitToShare(ids []machines.ID) {
	var names []string
	for _, id := range ids {
		if !a.shareWaits(id) {
			a.netsh.here.Waits = append(a.netsh.here.Waits, string(id))
			names = append(names, a.machines.Name(id))
		}
	}
	if len(names) == 0 {
		return
	}
	a.saveWaits()
	it, is := "it", " is"
	if len(names) > 1 {
		it, is = "each", " are"
	}
	a.notice(NoticePlain, wordsAnd(names)+is+" shared later",
		"You use "+it+" now. kakel shares "+it+" with your other computers by itself, once you disconnect it and close what is open on it.", "")
}

// shareWaits reports whether the machine id waits to be shared.
func (a *app) shareWaits(id machines.ID) bool {
	return slices.Contains(a.netsh.here.Waits, string(id))
}

// forgetWaits has the machines ids no longer wait to be shared.
func (a *app) forgetWaits(ids []machines.ID) {
	a.netsh.here.Waits = slices.DeleteFunc(slices.Clone(a.netsh.here.Waits), func(id string) bool { return slices.Contains(ids, machines.ID(id)) })
	a.saveWaits()
}

func (a *app) saveWaits() {
	if err := a.saveHere(); err != nil {
		log.Printf("network: keep which machines wait to be shared: %v", err)
	}
	a.showNetwork()
}

// shareWaited shares the machines that waited and that nothing uses any
// more. It is looked at as anything changes.
func (a *app) shareWaited() {
	if len(a.netsh.here.Waits) == 0 || a.book == nil || !a.netAdmin() || !a.netsh.read || a.netsh.writing > 0 {
		return
	}
	var free []machines.ID
	for _, w := range a.netsh.here.Waits {
		id := machines.ID(w)
		if a.rejoins[id] != nil {
			// Its connection is being made again.
			continue
		}
		var used inUse
		if _, err := a.toShare([]machines.ID{id}); !errors.As(err, &used) {
			free = append(free, id)
		}
	}
	if len(free) == 0 {
		return
	}
	a.forgetWaits(free)
	// One removed since, or shared with another, has nothing to share.
	free = slices.DeleteFunc(free, func(id machines.ID) bool {
		_, ok := a.book.LookupID(string(id))
		return !ok || remote.IsShared(string(id))
	})
	if len(free) > 0 {
		a.shareOrWait(free)
	}
}

// waitsShown are the machines that wait to be shared, by name.
func (a *app) waitsShown() (out []NetStepMachine) {
	for _, id := range a.netsh.here.Waits {
		out = append(out, NetStepMachine{ID: id, Name: a.machines.Name(machines.ID(id))})
	}
	return out
}

// sharedNow moves what this kakel keeps for each machine of group to the
// shared machine made for it, its record written: every reference to
// the new ID, its profiles and folder into the record, and the machine
// out of servers.json. It reports whether they are shared now: when
// they can't take their new IDs, they stay on this computer only, and the
// records written for them are deleted.
func (a *app) sharedNow(m *netmember.Member, group []remote.Host, made []sharedMachine) (bool, error) {
	if a.net.cur.Load() != m {
		return false, errNotInNetwork
	}
	a.netshReady()
	// Looked at again: something may have opened on one while its record
	// was on its way.
	for _, h := range group {
		if err := a.busyOn(machines.ID(h.ID)); err != nil {
			a.unshare(made)
			return false, fmt.Errorf("%w. It stays on this computer only", err)
		}
	}
	// The shell each runs goes to here.json, never to settings.json under
	// its shared ID, where an older kakel would refuse the whole file. It
	// is in here.json under the shared ID before it leaves settings.json,
	// so a crash between the two loses nothing.
	shells := make([]string, len(group))
	anyHere := false
	for i, h := range group {
		shells[i] = a.settings.ServerShell(h.ID)
		here := hereMachine{Identities: slices.Clone(h.Identities), ForwardAgent: h.ForwardAgent}
		if hasSharedProfile(made[i], shells[i]) {
			here.Shell = shells[i]
		}
		a.putHere(made[i].ID, here)
		_, put := a.netsh.here.Machines[made[i].ID]
		anyHere = anyHere || put
	}
	// dropHeres takes what was put in here.json for the new IDs back out.
	dropHeres := func() []error {
		if !anyHere {
			return nil
		}
		for _, sm := range made {
			delete(a.netsh.here.Machines, sm.ID)
		}
		if err := a.saveHere(); err != nil {
			return []error{fmt.Errorf("take the key files kept for it back out of %s: %w", hereName, err)}
		}
		return nil
	}
	fail := func(problems []error) (bool, error) {
		a.unshare(made)
		a.reloadAfterMove()
		err := errors.Join(problems...)
		log.Printf("network: couldn't share %s, so it stays on this computer only: %v", group[0].Name, err)
		return false, fmt.Errorf("%w. Nothing was shared: it stays on this computer only", err)
	}
	if anyHere {
		if err := a.saveHere(); err != nil {
			// settings.json still holds each shell under its own ID, which
			// an older kakel reads: nothing is lost.
			for _, sm := range made {
				delete(a.netsh.here.Machines, sm.ID)
			}
			return fail([]error{fmt.Errorf("keep the shell and key files of %s on this kakel: %w", group[0].Name, err)})
		}
	}
	putShellsBack := func(upTo int) []error {
		var problems []error
		for j := range upTo {
			if shells[j] == "" {
				continue
			}
			if err := a.settings.PutServerShell(group[j].ID, shells[j]); err != nil {
				problems = append(problems, fmt.Errorf("put back the shell %s runs: %w", group[j].Name, err))
			}
		}
		return problems
	}
	// Out of settings.json before the move, so it never lands there under
	// the shared ID.
	for i, h := range group {
		if shells[i] == "" {
			continue
		}
		if shellLeavesSettings != nil {
			shellLeavesSettings()
		}
		if err := a.settings.PutServerShell(h.ID, ""); err != nil {
			problems := append([]error{fmt.Errorf("take the shell %s runs out of settings.json: %w", h.Name, err)}, putShellsBack(i)...)
			return fail(append(problems, dropHeres()...))
		}
	}
	// Every reference to the new IDs first. One that won't save stops it
	// all, before anything leaves servers.json.
	for i, h := range group {
		if err := a.settings.MoveMachineID(h.ID, made[i].ID); err != nil {
			problems := []error{fmt.Errorf("move what is kept for %s: %w", h.Name, err)}
			for j := i - 1; j >= 0; j-- {
				if err := a.settings.MoveMachineID(made[j].ID, group[j].ID); err != nil {
					problems = append(problems, fmt.Errorf("move what is kept for %s back: %w", group[j].Name, err))
				}
			}
			problems = append(problems, putShellsBack(len(group))...)
			return fail(append(problems, dropHeres()...))
		}
	}
	var names []string
	var problems []error
	for i, h := range group {
		sm := made[i]
		a.netsh.machines[sm.ID] = sm
		a.netsh.applied[sm.ID] = sm.Body.Folder
		names = append(names, h.Name)
	}
	// Its profiles and folder are in its record now, not settings.json.
	for _, sm := range made {
		if len(sm.Body.Profiles) > 0 {
			if err := a.settings.DropProfilesOn(sm.ID); err != nil {
				problems = append(problems, err)
			}
		}
	}
	if err := a.settings.EditMachineFolders(func(f *settings.MachineFolders) error {
		for _, sm := range made {
			delete(f.In, sm.ID)
		}
		return nil
	}); err != nil {
		problems = append(problems, err)
	}
	// Out of servers.json, the ones reached through others first.
	for i := len(group) - 1; i >= 0; i-- {
		if err := a.book.RemoveID(group[i].ID); err != nil {
			problems = append(problems, fmt.Errorf("take %s out of servers.json: %w", group[i].Name, err))
		}
	}
	a.putSharedInBook()
	a.netMoveOut()
	a.netShareHostKeys(group)
	a.reloadAfterMove()
	a.netReadShared()
	if err := errors.Join(problems...); err != nil {
		log.Printf("network: shared %s, but: %v", strings.Join(names, ", "), err)
		return true, err
	}
	log.Printf("network: shared %s with your computers", strings.Join(names, ", "))
	more := ""
	if len(names) > 1 {
		more = "With it: " + strings.Join(names[1:], ", ") + ", which it goes through or which go through it."
	}
	a.worked("Shared "+names[0]+" with your computers", more, "")
	return true, nil
}

// unshare deletes the records written for made, machines that stay on
// this kakel only after all.
func (a *app) unshare(made []sharedMachine) {
	a.netWrite("take back the records of "+made[0].Body.Name, func(m *netmember.Member) error {
		var problems []error
		for _, sm := range made {
			if err := m.DeleteShared(sm.Rec, network.KindMachine); err != nil {
				problems = append(problems, err)
			}
		}
		return errors.Join(problems...)
	})
}

// keepMachineHere keeps the shared machine id on this computer only: saved
// in servers.json under a new ID, with its folder, profiles and every
// reference moved there, and its record deleted, so the other kakels no
// longer list it.
// shellLeavesSettings, when a test sets it, runs as sharing or merging a
// machine is about to take the shell it runs out of settings.json.
var shellLeavesSettings func()

// keepFailsLate, when a test sets it, fails a Keep on this computer only
// after its shell and files are in settings.json.
var keepFailsLate func() error

func (a *app) keepMachineHere(id machines.ID) error {
	if a.book == nil || a.settings == nil {
		return errNoSettings
	}
	if !a.netAdmin() {
		return errSharedByAdmin
	}
	a.netshReady()
	sm, ok := a.netsh.machines[string(id)]
	if !ok {
		return errors.New("that machine is not shared with your computers")
	}
	if err := a.busyOn(id); err != nil {
		return err
	}
	h := a.sharedHost(sm)
	if h.Via != "" {
		return fmt.Errorf("%s is reached through %s, which your computers share: change how it is reached first", h.Name, a.machines.Name(machines.ID(h.Via)))
	}
	for _, o := range a.book.Hosts() {
		if o.Via == h.ID {
			return fmt.Errorf("%s is reached through %s: keep %s on this computer only first, or change how it is reached", o.Name, h.Name, o.Name)
		}
	}
	// Out of the shared ones here first, so its name is free to save.
	rest := slices.DeleteFunc(a.book.Shared(), func(o remote.Host) bool { return o.ID == h.ID })
	a.book.SetShared(rest, sharedWriter{a})
	local := h
	local.ID = ""
	if err := a.book.Put(local, ""); err != nil {
		a.putSharedInBook()
		return err
	}
	saved, ok := a.book.Lookup(h.Name)
	if !ok {
		a.putSharedInBook()
		return errors.New("it was saved, and isn't in servers.json")
	}
	// Its profiles first, so the shell its new terminal runs is one of
	// them as it moves. Every step has to work before its record goes:
	// otherwise it goes back to being shared, as it was.
	var problem error
	// A shell a kakel before this left in settings.json under its shared
	// ID goes: here.json keeps the one it runs, and moved to its new ID
	// it could name a profile it no longer has.
	if a.settings.ServerShell(sm.ID) != "" {
		if err := a.settings.PutServerShell(sm.ID, ""); err != nil {
			problem = fmt.Errorf("take its old shell out of settings.json: %w", err)
		}
	}
	moved, put := false, 0
	for _, p := range sm.Body.Profiles {
		if problem != nil {
			break
		}
		p.HostID = saved.ID
		if err := a.settings.PutProfile(p, nil); err != nil {
			problem = fmt.Errorf("keep the profile %s: %w", p.Name, err)
			break
		}
		put++
	}
	if problem == nil {
		if err := a.settings.MoveMachineID(sm.ID, saved.ID); err != nil {
			problem = err
		} else {
			moved = true
		}
	}
	// The shell it runs here, where its files open and its locations,
	// which its record and here.json kept, are settings.json's again.
	filesPut := false
	if problem == nil {
		filesPut = true
		problem = a.keepFilesHere(sm, saved.ID)
	}
	if problem == nil && keepFailsLate != nil {
		problem = keepFailsLate()
	}
	if problem == nil && len(sm.Body.Folder) > 0 {
		if err := a.settings.EditMachineFolders(func(f *settings.MachineFolders) error {
			// A path of blank names is no folder: it stays at the top.
			if at := makeFolders(f, sm.Body.Folder); at != "" {
				if f.In == nil {
					f.In = map[string]string{}
				}
				f.In[saved.ID] = at
			}
			return nil
		}); err != nil {
			problem = err
		}
	}
	if problem != nil {
		// What was put under its new ID goes first, its shell with its
		// profiles, and only then does the rest move back: otherwise its
		// shell and folders would move to its shared ID in settings.json,
		// which keeps neither.
		problems := []error{problem}
		if filesPut {
			if err := a.settings.DropFilesOn(saved.ID); err != nil {
				problems = append(problems, fmt.Errorf("take its folders back out of settings.json: %w", err))
			}
			if err := a.settings.PutServerShell(saved.ID, ""); err != nil {
				problems = append(problems, fmt.Errorf("take its shell back out of settings.json: %w", err))
			}
		}
		if put > 0 {
			if err := a.settings.DropProfilesOn(saved.ID); err != nil {
				problems = append(problems, fmt.Errorf("take its profiles back out of settings.json: %w", err))
			}
		}
		if moved {
			if err := a.settings.MoveMachineID(saved.ID, sm.ID); err != nil {
				problems = append(problems, fmt.Errorf("move what is kept for it back: %w", err))
			}
		}
		if err := a.book.RemoveID(saved.ID); err != nil {
			problems = append(problems, fmt.Errorf("take it back out of servers.json: %w", err))
		}
		a.putSharedInBook()
		a.reloadAfterMove()
		err := errors.Join(problems...)
		log.Printf("network: couldn't keep %s on this computer only, so it stays shared: %v", h.Name, err)
		return fmt.Errorf("%w. It stays shared with your computers", err)
	}
	delete(a.netsh.machines, sm.ID)
	delete(a.netsh.applied, sm.ID)
	if _, kept := a.netsh.here.Machines[sm.ID]; kept {
		delete(a.netsh.here.Machines, sm.ID)
		if err := a.saveHere(); err != nil {
			log.Printf("network: forget the key files of %s: %v", h.Name, err)
		}
	}
	a.netWrite("stop sharing "+h.Name, func(m *netmember.Member) error {
		return m.DeleteShared(sm.Rec, network.KindMachine)
	})
	// kakel no longer keeps the network's keys there: its block goes,
	// reached under the ID it is kept by now.
	w := a.net.keys.machines[id]
	delete(a.net.keys.machines, id)
	if a.sharedTwin(h, sm.ID) {
		log.Printf("network: %s shares its server and user with another shared machine, so kakel's block stays there", h.Name)
	} else {
		a.netAuthClear(machines.ID(saved.ID), h.Name, w)
	}
	a.reloadAfterMove()
	a.worked("Kept "+h.Name+" on this computer only", "Your other computers no longer list it, and kakel takes your network's keys off it.", "")
	return nil
}

// reloadAfterMove reads again what a move of machine IDs changed in
// settings.json and servers.json.
func (a *app) reloadAfterMove() {
	s := a.settings
	a.st.Saved = a.book.Hosts()
	a.st.SavedTunnels = s.Tunnels()
	a.st.SavedCommands = s.Commands()
	a.st.ServerShells = a.serverShellsNow()
	a.st.NoDisconnectAsk = noAskOf(s)
	a.st.ProfileOrder = s.ProfileOrder()
	a.st.FilesDefault = a.filesDefaultNow()
	a.st.Found = s.Found()
	a.st.SavedCopies = s.Copies()
	a.st.Layouts = s.Layouts()
	a.st.MachineFolders = a.foldersNow()
	a.sharedProfilesChanged()
	a.showFavourites()
}

// folderPath is the folder id by its names from the top, nil for none.
func folderPath(f settings.MachineFolders, id string) []string {
	var out []string
	for range len(f.Folders) + 1 {
		d, ok := f.Folder(id)
		if !ok {
			break
		}
		out = append(out, d.Name)
		id = d.Parent
	}
	slices.Reverse(out)
	return out
}

// folderAt is the folder at path, by names from the top, and whether
// there is one: "" for an empty path.
func folderAt(f settings.MachineFolders, path []string) (string, bool) {
	at := ""
	for _, name := range path {
		// A blank name is no folder, as for makeFolders.
		if name = strings.TrimSpace(name); name == "" {
			continue
		}
		i := slices.IndexFunc(f.Folders, func(d settings.MachineFolder) bool {
			return d.Parent == at && strings.EqualFold(d.Name, name)
		})
		if i < 0 {
			return "", false
		}
		at = f.Folders[i].ID
	}
	return at, true
}

// makeFolders makes what is missing of the folders at path in f, and
// returns the last one's ID: "" when every name is blank, as a blank
// name is no folder.
func makeFolders(f *settings.MachineFolders, path []string) string {
	at := ""
	for _, name := range path {
		name = strings.TrimSpace(name)
		if name == "" {
			continue
		}
		i := slices.IndexFunc(f.Folders, func(d settings.MachineFolder) bool {
			return d.Parent == at && strings.EqualFold(d.Name, name)
		})
		if i < 0 {
			d := settings.MachineFolder{ID: NewMachineFolderID(), Name: name, Parent: at}
			f.Folders = append(f.Folders, d)
			at = d.ID
			continue
		}
		at = f.Folders[i].ID
	}
	return at
}

// netMakeFolders makes, in settings.json, the folders the shared
// machines are in that this kakel has no folder of that name for yet:
// for each machine whose record puts it in another folder than it did
// when last taken, so a folder removed here is not made again.
func (a *app) netMakeFolders() {
	if a.settings == nil {
		return
	}
	if a.netsh.applied == nil {
		a.netsh.applied = map[string][]string{}
	}
	var want [][]string
	for id, sm := range a.netsh.machines {
		path := sm.Body.Folder
		if was, ok := a.netsh.applied[id]; ok && slices.Equal(was, path) {
			continue
		}
		a.netsh.applied[id] = slices.Clone(path)
		if len(path) > 0 {
			want = append(want, path)
		}
	}
	f := a.settings.MachineFolders()
	missing := slices.DeleteFunc(want, func(p []string) bool { _, ok := folderAt(f, p); return ok })
	if len(missing) == 0 {
		return
	}
	if err := a.settings.EditMachineFolders(func(f *settings.MachineFolders) error {
		for _, p := range missing {
			makeFolders(f, p)
		}
		return nil
	}); err != nil {
		a.failed("Couldn't make the folders your shared machines are in", err.Error())
	}
}

// foldersNow are the machine folders as the Machines pane shows them:
// settings.json's, with each shared machine in the folder its record
// names.
func (a *app) foldersNow() settings.MachineFolders {
	if a.settings == nil {
		return settings.MachineFolders{}
	}
	f := a.settings.MachineFolders()
	a.sharedIn(&f)
	return f
}

// sharedIn files each shared machine in f in the folder its record
// names, where f has that folder, and returns where it filed each.
func (a *app) sharedIn(f *settings.MachineFolders) map[string]string {
	put := map[string]string{}
	for id, sm := range a.netsh.machines {
		at, ok := folderAt(*f, sm.Body.Folder)
		if !ok || at == "" {
			delete(f.In, id)
			continue
		}
		if f.In == nil {
			f.In = map[string]string{}
		}
		f.In[id] = at
		put[id] = at
	}
	return put
}

// sharedMoved are the shared machines an edit of f moved to another
// folder than sharedIn put them in, with the folder they are in now by
// its names; and takes the shared machines out of f, as settings.json
// never holds where they are. A folder renamed or moved moves the
// machines in it too.
func (a *app) sharedMoved(f *settings.MachineFolders, put map[string]string, was settings.MachineFolders) map[string][]string {
	moved := map[string][]string{}
	for id := range a.netsh.machines {
		path := folderPath(*f, f.In[id])
		if f.In[id] != put[id] || !slices.Equal(path, folderPath(was, put[id])) {
			moved[id] = path
		}
		delete(f.In, id)
	}
	return moved
}

// writeMoved writes the folder each shared machine moved to in its
// record.
func (a *app) writeMoved(moved map[string][]string) {
	a.netshReady()
	for id, path := range moved {
		sm := a.netsh.machines[id]
		sm.Body.Folder = path
		a.netsh.machines[id] = sm
		a.netsh.applied[id] = slices.Clone(path)
		a.netWriteMachine(sm, "move "+sm.Body.Name)
	}
}

// profilesNow are the profiles: settings.json's, and each shared
// machine's from its record.
func (a *app) profilesNow() []settings.Profile {
	var out []settings.Profile
	if a.settings != nil {
		out = a.settings.Profiles()
	}
	for _, id := range slices.Sorted(mapsKeys(a.netsh.machines)) {
		for _, p := range a.netsh.machines[id].Body.Profiles {
			p.HostID = id
			out = append(out, p)
		}
	}
	return out
}

// mapsKeys are m's keys.
func mapsKeys[V any](m map[string]V) func(func(string) bool) {
	return func(yield func(string) bool) {
		for k := range m {
			if !yield(k) {
				return
			}
		}
	}
}

// sharedProfilesChanged takes the profiles again, after the shared
// machines changed.
func (a *app) sharedProfilesChanged() {
	a.st.Profiles = a.profilesNow()
	a.st.ServerShells = a.serverShellsNow()
	a.netFilesPublish()
	a.st.FilesDefault = a.filesDefaultNow()
	a.mergeShells()
}

// saveSharedProfile keeps p, a profile of a shared machine, in its
// record, giving a new one its ID.
func (a *app) saveSharedProfile(p settings.Profile) error {
	sm, ok := a.netsh.machines[p.HostID]
	if !ok {
		return errors.New("that machine is no longer shared with your computers")
	}
	if !a.netAdmin() {
		return errSharedByAdmin
	}
	if err := taken(a.st.Profiles, p); err != nil {
		return err
	}
	if p.ID == "" {
		p.ID = profileID(p.Name, a.st.Profiles)
	}
	p.HostID = ""
	ps := slices.Clone(sm.Body.Profiles)
	if i := slices.IndexFunc(ps, func(o settings.Profile) bool { return o.ID == p.ID }); i >= 0 {
		ps[i] = p
	} else {
		ps = append(ps, p)
	}
	sm.Body.Profiles = ps
	a.netsh.machines[sm.ID] = sm
	a.netWriteMachine(sm, "save the profile "+p.Name)
	a.sharedProfilesChanged()
	return nil
}

// removeSharedProfile takes the profile id out of the shared machine
// whose record holds it, and reports whether one does.
func (a *app) removeSharedProfile(id string) (bool, error) {
	for _, sm := range a.netsh.machines {
		i := slices.IndexFunc(sm.Body.Profiles, func(p settings.Profile) bool { return p.ID == id })
		if i < 0 {
			continue
		}
		if !a.netAdmin() {
			return true, errSharedByAdmin
		}
		sm.Body.Profiles = slices.Delete(slices.Clone(sm.Body.Profiles), i, i+1)
		a.netsh.machines[sm.ID] = sm
		a.netWriteMachine(sm, "remove the profile")
		// Its new terminal no longer runs the profile removed.
		if h, kept := a.netsh.here.Machines[sm.ID]; kept && h.Shell == id {
			h.Shell = ""
			a.putHere(sm.ID, h)
			if err := a.saveHere(); err != nil {
				log.Printf("network: forget the shell of the profile removed from %s: %v", sm.Body.Name, err)
			}
		}
		a.sharedProfilesChanged()
		return true, nil
	}
	return false, nil
}

// shareAnswer is the answer to the offer to share this kakel's machines
// (offerToShare): to share the machines Share, and to merge each of
// Merge, by its ID, with the shared machine Merge names.
type shareAnswer struct {
	Share []machines.ID
	Merge map[machines.ID]machines.ID
}

// sameMachine reports whether a and b are one machine: one user, address
// and port.
func sameMachine(a, b remote.Host) bool {
	port := func(p int) int {
		if p == 0 {
			return 22
		}
		return p
	}
	return strings.EqualFold(a.Address, b.Address) && a.User == b.User && port(a.Port) == port(b.Port)
}

// offerToShare asks, once a network is made or joined and its first sync
// is through, which of this kakel's own machines to share with the
// others, all ticked. On a join, a machine the network shares already,
// with its user, address and port, is offered to merge with that one
// instead.
func (a *app) offerToShare(join bool) {
	if a.book == nil || !a.netAdmin() {
		return
	}
	shared := a.book.Shared()
	var ticks []string
	var share []machines.ID
	merge := map[machines.ID]machines.ID{}
	var mergeOrder []machines.ID
	for _, h := range a.book.Own() {
		if h.Window || h.Code != "" {
			continue
		}
		if join {
			if i := slices.IndexFunc(shared, func(o remote.Host) bool { return sameMachine(o, h) }); i >= 0 {
				merge[machines.ID(h.ID)] = machines.ID(shared[i].ID)
				mergeOrder = append(mergeOrder, machines.ID(h.ID))
				continue
			}
		}
		share = append(share, machines.ID(h.ID))
	}
	if len(share)+len(mergeOrder) == 0 {
		return
	}
	for _, id := range mergeOrder {
		h, _ := a.book.LookupID(string(id))
		s, _ := a.book.LookupID(string(merge[id]))
		ticks = append(ticks, fmt.Sprintf("Merge %s with the shared %s (%s)", h.Name, s.Name, s.Target()))
	}
	for _, id := range share {
		h, _ := a.book.LookupID(string(id))
		ticks = append(ticks, fmt.Sprintf("Share %s (%s)", h.Name, h.Target()))
	}
	ticked := make([]bool, len(ticks))
	for i := range ticked {
		ticked[i] = true
	}
	text := "These machines are kept on this computer only. Each one ticked is shared with every kakel in " + netName(a.net.info) +
		", with its folder and profiles. Key files and passwords stay on this kakel."
	if len(mergeOrder) > 0 {
		text += " A machine merged takes the shared one's place here, with what this kakel keeps for it."
	}
	q := Ask{Title: "Share these with your computers?", Text: text, Ticks: ticks, Ticked: ticked, Yes: "Share Ticked", No: "Not Now", Icon: "share-2"}
	ctx := a.ctx
	go func() {
		ans, err := a.ask(ctx, q)
		if err != nil {
			return
		}
		out := shareAnswer{Merge: map[machines.ID]machines.ID{}}
		for i, yes := range ans.Answers {
			if yes != "yes" || i >= len(ticks) {
				continue
			}
			if i < len(mergeOrder) {
				out.Merge[mergeOrder[i]] = merge[mergeOrder[i]]
				continue
			}
			out.Share = append(out.Share, share[i-len(mergeOrder)])
		}
		select {
		case a.events <- func() { a.handle(out) }:
		case <-ctx.Done():
		}
	}()
}

// takeShareAnswer merges and shares what the offer's answer ticked.
func (a *app) takeShareAnswer(in shareAnswer) {
	for local, shared := range in.Merge {
		if err := a.mergeWithShared(local, shared); err != nil {
			a.failed("Couldn't merge "+a.machines.Name(local), err.Error())
		}
	}
	// Each machine shared once, though one may go with another.
	var share []machines.ID
	for _, id := range in.Share {
		if _, ok := a.book.LookupID(string(id)); ok && !remote.IsShared(string(id)) {
			share = append(share, id)
		}
	}
	if len(share) == 0 {
		return
	}
	a.shareOrWait(share)
}

// mergeWithShared makes the shared machine shared stand for local, one
// of this kakel's own that is the same machine: what this kakel keeps
// for local moves to shared, its profiles go in shared's record beside
// its own, and local leaves servers.json.
func (a *app) mergeWithShared(local, shared machines.ID) error {
	if a.book == nil || a.settings == nil {
		return errNoSettings
	}
	a.netshReady()
	sm, ok := a.netsh.machines[string(shared)]
	if !ok {
		return errors.New("that machine is no longer shared with your computers")
	}
	h, ok := a.book.LookupID(string(local))
	if !ok {
		return errors.New("it is no longer saved")
	}
	if err := a.busyOn(local); err != nil {
		return err
	}
	for _, o := range a.book.Own() {
		if o.Via == h.ID {
			return fmt.Errorf("%s is reached through %s: share it, or change how it is reached, first", o.Name, h.Name)
		}
	}
	var adds []settings.Profile
	had := false
	for _, p := range a.settings.Profiles() {
		// Profiles under the shared ID are left from a share that
		// stopped part way: they go to the record like local's.
		if p.HostID != h.ID && p.HostID != sm.ID {
			continue
		}
		had = true
		if slices.ContainsFunc(sm.Body.Profiles, func(o settings.Profile) bool { return strings.EqualFold(o.Name, p.Name) }) {
			continue
		}
		p.HostID = ""
		adds = append(adds, p)
	}
	// The shell it runs goes to here.json, never to settings.json under
	// the shared ID, where an older kakel would refuse the whole file:
	// as the record's profile of that name, unless this kakel runs one
	// there already. It is in here.json before it leaves settings.json,
	// so a crash between the two loses nothing.
	shell := a.settings.ServerShell(h.ID)
	var shellName string
	if i := slices.IndexFunc(a.settings.Profiles(), func(p settings.Profile) bool { return p.ID == shell && p.HostID == h.ID }); i >= 0 {
		shellName = a.settings.Profiles()[i].Name
	}
	profiles := sm.Body.Profiles
	if len(adds) > 0 {
		profiles = append(slices.Clone(profiles), adds...)
	}
	was, hadHere := a.netsh.here.Machines[sm.ID]
	here := was
	hereChanged := false
	if here.Shell == "" && shell != "" {
		if i := slices.IndexFunc(profiles, func(p settings.Profile) bool {
			return p.ID == shell || shellName != "" && strings.EqualFold(p.Name, shellName)
		}); i >= 0 {
			here.Shell, hereChanged = profiles[i].ID, true
		}
	}
	if len(h.Identities) > 0 || h.ForwardAgent {
		here.Identities, here.ForwardAgent = slices.Clone(h.Identities), h.ForwardAgent
		hereChanged = true
	}
	// putHereBack puts here.json as it was before the merge.
	putHereBack := func() error {
		if hadHere {
			a.netsh.here.Machines[sm.ID] = was
		} else {
			delete(a.netsh.here.Machines, sm.ID)
		}
		if err := a.saveHere(); err != nil {
			return fmt.Errorf("put back what %s kept for it: %w", hereName, err)
		}
		return nil
	}
	if hereChanged {
		a.putHere(sm.ID, here)
		if err := a.saveHere(); err != nil {
			// settings.json still holds the shell under its own ID, which
			// an older kakel reads: nothing is lost.
			if hadHere {
				a.netsh.here.Machines[sm.ID] = was
			} else {
				delete(a.netsh.here.Machines, sm.ID)
			}
			log.Printf("network: couldn't merge %s with the shared %s: keep its shell and key files on this kakel: %v", h.Name, sm.Body.Name, err)
			return fmt.Errorf("keep its shell and key files on this kakel: %w", err)
		}
	}
	if shell != "" {
		if shellLeavesSettings != nil {
			shellLeavesSettings()
		}
		if err := a.settings.PutServerShell(h.ID, ""); err != nil {
			err = fmt.Errorf("take the shell it runs out of settings.json: %w", err)
			if hereChanged {
				if back := putHereBack(); back != nil {
					err = errors.Join(err, back)
				}
			}
			log.Printf("network: couldn't merge %s with the shared %s: %v", h.Name, sm.Body.Name, err)
			return err
		}
	}
	if err := a.settings.MoveMachineID(h.ID, sm.ID); err != nil {
		if shell != "" {
			if back := a.settings.PutServerShell(h.ID, shell); back != nil {
				err = errors.Join(err, fmt.Errorf("put back the shell it runs: %w", back))
			}
		}
		if hereChanged {
			if back := putHereBack(); back != nil {
				err = errors.Join(err, back)
			}
		}
		log.Printf("network: couldn't merge %s with the shared %s: %v", h.Name, sm.Body.Name, err)
		return err
	}
	var problems []error
	// Its profiles are the record's now, those of the same name too.
	// Ones the record lacks leave settings.json only once the record
	// holds them: a write that fails keeps them here.
	dropProfiles := func() error { return a.settings.DropProfilesOn(sm.ID) }
	switch {
	case len(adds) > 0:
		sm.Body.Profiles = profiles
		a.netsh.machines[sm.ID] = sm
		what := "add the profiles of " + h.Name + " to the shared " + sm.Body.Name
		body, err := jsonv2.Marshal(sm.Body)
		if err != nil {
			problems = append(problems, err)
			break
		}
		a.netWriteThen(what, func(m *netmember.Member) error {
			return m.WriteShared(sm.Rec, network.KindMachine, body)
		}, func() {
			if err := dropProfiles(); err != nil {
				a.failed("Couldn't tidy the profiles of "+sm.Body.Name, err.Error())
			}
		})
	case had:
		if err := dropProfiles(); err != nil {
			problems = append(problems, err)
		}
	}
	// It is in the shared one's folder now.
	if err := a.settings.EditMachineFolders(func(f *settings.MachineFolders) error {
		delete(f.In, sm.ID)
		return nil
	}); err != nil {
		problems = append(problems, err)
	}
	if err := a.book.RemoveID(h.ID); err != nil {
		problems = append(problems, err)
	}
	a.putSharedInBook()
	// Its shell, where its files open and its locations, moved to the
	// shared ID, leave settings.json.
	a.netMoveOut()
	a.reloadAfterMove()
	if err := errors.Join(problems...); err != nil {
		log.Printf("network: merged %s with the shared %s, but: %v", h.Name, sm.Body.Name, err)
		return err
	}
	log.Printf("network: merged %s with the shared %s", h.Name, sm.Body.Name)
	a.worked("Merged "+h.Name+" with the shared "+sm.Body.Name, "", "")
	return nil
}
