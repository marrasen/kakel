package app

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	jsonv2 "encoding/json/v2"

	"golang.org/x/crypto/ssh"

	"github.com/marrasen/kakel/machines"
	"github.com/marrasen/kakel/netmember"
	"github.com/marrasen/kakel/network"
	"github.com/marrasen/kakel/remote"
)

// Machines of one kakel (#354). A kakel shows a machine it saved to the
// others with Show to your kakels in the machine's gear menu, or kakel
// -serve -show on a server. That writes a device-machine record only it
// may write: the machine's name, address, port, user and the host keys
// this kakel knows for it. Every other kakel lists the machine under the
// showing kakel's card, faint while that kakel is away, and opens it
// through it: the showing kakel dials the machine's address and carries
// the bytes, and SSH runs end to end from the kakel using it, which signs
// in with its own keys and checks the host key the record gives. No
// password or private key leaves either kakel. The showing kakel carries
// streams only to the machines it shows, asked for by record, never to an
// address the other kakel names.
//
// A removed kakel's machines stay in the store: its own records keep it
// as their owner after an admin takes them over at the removal, and a
// removal by a server with the recovery code leaves every record it wrote
// as it was. Each kakel lists them grey, under LEFT BY REMOVED KAKELS,
// and an admin kakel deletes or takes over each one.

// The intents about machines of one kakel.
type (
	// ShowToKakels shows the saved machine Machine to the other kakels
	// of the network, reached through this one.
	ShowToKakels struct{ Machine machines.ID }
	// StopShowing stops showing the machine Machine to the other kakels.
	StopShowing struct{ Machine machines.ID }
	// DeleteLeft deletes the record Rec a removed kakel left.
	DeleteLeft struct{ Rec string }
	// TakeOverLeft keeps the record Rec a removed kakel left as a machine
	// shared with every kakel.
	TakeOverLeft struct{ Rec string }
	// DismissLost lets go of what a removed kakel's last head named that
	// no copy here holds, said under LEFT BY REMOVED KAKELS.
	DismissLost struct{ From string }
)

// shownDialPrefix starts the host a kakel asks another for a stream to,
// to reach a machine the other shows: the prefix and the record's ID.
// A kakel's own names for machines never start so.
const shownDialPrefix = "network-machine:"

// shownBody is a device-machine record's body.
type shownBody struct {
	// Machine is the showing kakel's own ID for the machine, in its
	// server list. Only that kakel reads it.
	Machine string `json:"machine"`
	Name    string `json:"name"`
	Address string `json:"address"`
	Port    int    `json:"port,omitempty"`
	User    string `json:"user,omitempty"`
	// HostKeys are the host keys the showing kakel knows for the
	// machine, as authorized_keys lines, so the kakel using it asks no
	// question.
	HostKeys []string `json:"hostKeys,omitempty"`
}

// same reports whether two bodies say the same.
func (b shownBody) same(o shownBody) bool {
	return b.Machine == o.Machine && b.Name == o.Name && b.Address == o.Address && b.Port == o.Port &&
		b.User == o.User && slices.Equal(b.HostKeys, o.HostKeys)
}

// shownMachine is a device-machine record, read.
type shownMachine struct {
	Rec, Owner string
	Body       shownBody
	Keys       []ssh.PublicKey
}

// leftMachine is a machine a removed kakel left.
type leftMachine struct {
	Rec, Kind, From string
	// Taken says an admin took the record over at the removal; one not
	// taken still names the removed kakel as its writer.
	Taken bool
	// Name, Address, Port and User are the machine's, and HostKeys the
	// keys a device-machine record gave.
	Name, Address, User string
	Port                int
	HostKeys            []string
}

// leftPrefix starts the ID a machine a removed kakel left goes by on its
// grey card. No machine is reached by it.
const leftPrefix = "left:"

// LeftID is the ID the grey card of the record rec a removed kakel left
// goes by.
func LeftID(rec string) machines.ID { return machines.ID(leftPrefix + rec) }

// IsLeft reports the record a grey card's ID names, and whether id is
// one.
func IsLeft(id machines.ID) (string, bool) {
	rec, ok := strings.CutPrefix(string(id), leftPrefix)
	return rec, ok && rec != ""
}

// lostPrefix starts the ID of the grey card saying what a removed
// kakel's last head named that no copy here holds.
const lostPrefix = "lost:"

// LostID is the ID of that card for the removed kakel from.
func LostID(from string) machines.ID { return machines.ID(lostPrefix + from) }

// IsLost reports the removed kakel a card's ID names, and whether id is
// one.
func IsLost(id machines.ID) (string, bool) {
	from, ok := strings.CutPrefix(string(id), lostPrefix)
	return from, ok && from != ""
}

// NetShown is a machine another kakel of the network shows, as the
// Machines pane lists it under that kakel's card.
type NetShown struct {
	ID            machines.ID
	Name, Address string
	// Kakel is the showing kakel's device ID, and KakelName its name.
	Kakel, KakelName string
}

// NetLeft is a machine a removed kakel left, or what its last head named
// that no copy here holds, as the Machines pane lists it, grey.
type NetLeft struct {
	ID            machines.ID
	Name, Address string
	// From is the removed kakel's name.
	From string
	// Note says more, as "Its records may be lost" for the Lost card.
	Note string
	// Lost says it is the card for records no copy here holds: its only
	// choice is Dismiss.
	Lost bool
}

// readShown reads the machines the kakels show, and those removed kakels
// left, from m's copy into snap. The caller holds the network's lock.
func readShown(m *netmember.Member, snap *sharedSnap) error {
	r, err := m.Roster()
	if err != nil {
		return err
	}
	recs, skipped, err := m.Opened(network.KindDeviceMachine)
	if err != nil {
		return err
	}
	snap.skipped += skipped
	for _, rec := range recs {
		if _, in := r.Device(rec.Owner); !in {
			// Left by a removed kakel: listed with the rest it left.
			continue
		}
		var b shownBody
		if err := jsonv2.Unmarshal(rec.Body, &b); err != nil {
			snap.skipped++
			continue
		}
		snap.shown = append(snap.shown, shownMachine{Rec: rec.ID, Owner: rec.Owner, Body: b, Keys: parseKeys(b.HostKeys)})
	}
	left, names, err := m.Orphans(network.KindMachine, network.KindDeviceMachine)
	if err != nil {
		return err
	}
	snap.leftNames = names
	for _, o := range left {
		lm := leftMachine{Rec: o.Record.ID, Kind: o.Record.Kind, From: o.From, Taken: o.Taken}
		if o.Record.Kind == network.KindDeviceMachine {
			var b shownBody
			if jsonv2.Unmarshal(o.Record.Body, &b) != nil {
				continue
			}
			lm.Name, lm.Address, lm.Port, lm.User, lm.HostKeys = b.Name, b.Address, b.Port, b.User, b.HostKeys
		} else {
			var b sharedBody
			if jsonv2.Unmarshal(o.Record.Body, &b) != nil {
				continue
			}
			lm.Name, lm.Address, lm.Port, lm.User = b.Name, b.Address, b.Port, b.User
		}
		snap.left = append(snap.left, lm)
	}
	return nil
}

// parseKeys reads authorized_keys lines, leaving out any that won't.
func parseKeys(lines []string) []ssh.PublicKey {
	var out []ssh.PublicKey
	for _, line := range lines {
		if pk, _, _, _, err := ssh.ParseAuthorizedKey([]byte(line)); err == nil {
			out = append(out, pk)
		}
	}
	return out
}

// netTakeShown takes the machines the kakels show, and those removed
// kakels left, as a read found them, on the program's goroutine.
func (a *app) netTakeShown(snap sharedSnap) {
	self := a.net.info.Device
	a.netsh.shown = map[string]shownMachine{}
	a.netsh.mine = map[string]shownMachine{}
	a.netsh.extra = nil
	for _, sm := range snap.shown {
		if sm.Owner != self {
			a.netsh.shown[string(machines.ShownID(sm.Owner, sm.Rec))] = sm
			continue
		}
		if have, ok := a.netsh.mine[sm.Body.Machine]; ok || sm.Body.Machine == "" {
			// Two records for one machine, from a show cut short: the
			// one with the lower ID stays, and the other goes.
			if ok && sm.Rec < have.Rec {
				a.netsh.mine[sm.Body.Machine], sm = sm, have
			}
			a.netsh.extra = append(a.netsh.extra, sm)
			continue
		}
		a.netsh.mine[sm.Body.Machine] = sm
	}
	a.netsh.left = snap.left
	a.netsh.leftNames = snap.leftNames
	a.putShownInBook()
	a.netShowSync()
	a.showNetwork()
}

// netDropShown lets go of the machines the kakels show, as this kakel
// leaves its network.
func (a *app) netDropShown() {
	a.netsh.shown, a.netsh.mine, a.netsh.extra, a.netsh.left, a.netsh.leftNames, a.netsh.lost = nil, nil, nil, nil, nil, nil
	if a.book != nil {
		a.book.SetShown(nil)
	}
}

// putShownInBook puts the machines the other kakels show in the server
// list, each reached through its kakel. One that doesn't check is left
// out and logged.
func (a *app) putShownInBook() {
	if a.book == nil {
		return
	}
	hosts := make([]remote.Host, 0, len(a.netsh.shown))
	for id, sm := range a.netsh.shown {
		h := remote.Host{ID: id, Name: sm.Body.Name, Address: sm.Body.Address, Port: sm.Body.Port, User: sm.Body.User,
			Via: remote.KakelViaPrefix + sm.Owner}
		if err := h.Validate(); err != nil {
			log.Printf("network: the machine %q %s shows is left out: %v", sm.Body.Name, a.netDeviceName(sm.Owner), err)
			continue
		}
		hosts = append(hosts, h)
	}
	a.book.SetShown(hosts)
}

// netDeviceName is what the kakel device is called here.
func (a *app) netDeviceName(device string) string {
	if n := a.kakelNameHere(device); n != "" {
		return n
	}
	if n := a.net.names[device]; n != "" {
		return n
	}
	if n := a.netsh.leftNames[device]; n != "" {
		return n
	}
	return "kakel " + network.IDPrefix(device)
}

// shownState is the machines the other kakels show, for the Machines
// pane, by kakel and name.
func (a *app) shownState() []NetShown {
	var out []NetShown
	for id, sm := range a.netsh.shown {
		out = append(out, NetShown{ID: machines.ID(id), Name: sm.Body.Name, Address: sm.Body.Address,
			Kakel: sm.Owner, KakelName: a.netDeviceName(sm.Owner)})
	}
	slices.SortFunc(out, func(x, y NetShown) int {
		if c := strings.Compare(x.KakelName, y.KakelName); c != 0 {
			return c
		}
		if c := strings.Compare(strings.ToLower(x.Name), strings.ToLower(y.Name)); c != 0 {
			return c
		}
		return strings.Compare(string(x.ID), string(y.ID))
	})
	return out
}

// showingState is this kakel's own machines it shows to the others.
func (a *app) showingState() []machines.ID {
	var out []machines.ID
	for id := range a.netsh.mine {
		out = append(out, machines.ID(id))
	}
	slices.Sort(out)
	return out
}

// leftState is what removed kakels left, for the Machines pane, grey.
func (a *app) leftState() []NetLeft {
	var out []NetLeft
	for _, lm := range a.netsh.left {
		addr := lm.Address
		if lm.Port != 0 && lm.Port != 22 {
			addr = net.JoinHostPort(lm.Address, strconv.Itoa(lm.Port))
		}
		out = append(out, NetLeft{ID: LeftID(lm.Rec), Name: lm.Name, Address: addr, From: a.netDeviceName(lm.From)})
	}
	for _, from := range slices.Sorted(mapsKeys(a.netsh.lost)) {
		name := a.netDeviceName(from)
		out = append(out, NetLeft{ID: LostID(from), Name: "Records not held here", From: name, Lost: true,
			Note: netmember.TakeOverWarning(name, a.netsh.lost[from])})
	}
	return out
}

// hostConfigShown has a dial to a machine another kakel shows check the
// host key that kakel's record gives.
func (a *app) hostConfigShown(h remote.Host, cfg *remote.Config) {
	sm, ok := a.netsh.shown[h.ID]
	if !ok {
		return
	}
	cfg.SharedKeys = shownKeys{kakel: a.netDeviceName(sm.Owner), keys: slices.Clone(sm.Keys)}
}

// shownKeys are the host keys a kakel's record gives for a machine it
// shows: one of them is taken with no question, and any other key is
// refused. A record with none leaves the check to known_hosts and the
// question, as for a machine of this kakel's own.
type shownKeys struct {
	kakel string
	keys  []ssh.PublicKey
}

// Known implements remote.SharedHostKeys.
func (k shownKeys) Known(string) []ssh.PublicKey { return k.keys }

// Learned implements remote.SharedHostKeys: only the showing kakel
// writes its record.
func (k shownKeys) Learned(hostname string, key ssh.PublicKey) {
	log.Printf("network: took the %s host key of %s here; only %s keeps the keys of the machines it shows for your other kakels", key.Type(), hostname, k.kakel)
}

// ChangedFix implements remote.KeyFixer: the showing kakel knows the
// machine's key.
func (k shownKeys) ChangedFix() string {
	return "If the machine was rebuilt, connect to it on " + k.kakel + " and take its new key there; " + k.kakel + " then gives it to your other kakels"
}

// shownDial is how a stream to the shown machine id goes out from the
// kakel showing it: the host to ask that kakel for, and true, or false
// when id is not a machine another kakel shows.
func (a *app) shownDial(id machines.ID) (string, bool) {
	sm, ok := a.netsh.shown[string(id)]
	if !ok {
		return "", false
	}
	return shownDialPrefix + sm.Rec, true
}

// dialShown dials, for another kakel of the network, the machine this
// kakel shows by the record rec: its own address and port, never one the
// other kakel names. A record this kakel doesn't hold, or that shows
// nothing any more, is refused.
func (a *app) dialShown(ctx context.Context, rec string) (net.Conn, error) {
	addr, err := onApp(a, func() (string, error) {
		for hostID, sm := range a.netsh.mine {
			if sm.Rec != rec {
				continue
			}
			h, ok := a.ownHost(hostID)
			if !ok || showable(h) != nil {
				break
			}
			log.Printf("network: carrying a stream to %s (%s) for another kakel of yours", h.Name, hostKeyName(h))
			return hostKeyName(h), nil
		}
		return "", errors.New("this kakel doesn't show that machine to your kakels any more")
	})
	if err != nil {
		return nil, err
	}
	var d net.Dialer
	return d.DialContext(ctx, "tcp", addr)
}

// ownHost is the machine with ID id that this kakel keeps for itself, in
// servers.json.
func (a *app) ownHost(id string) (remote.Host, bool) {
	if a.book == nil {
		return remote.Host{}, false
	}
	for _, h := range a.book.Own() {
		if h.ID == id {
			return h, true
		}
	}
	return remote.Host{}, false
}

// showable says why the saved machine h can't be shown to the other
// kakels, nil when it can.
func showable(h remote.Host) error {
	switch {
	case h.Window || h.Code != "":
		return fmt.Errorf("%s is another kakel: it joins your network as a kakel of its own", h.Name)
	case h.Via != "":
		return fmt.Errorf("%s is reached through another machine: only a machine this kakel reaches itself can be shown to your kakels", h.Name)
	}
	return nil
}

// shownBodyOf is the record body for showing h: what is saved for it,
// and the host keys this kakel knows for it.
func (a *app) shownBodyOf(h remote.Host) shownBody {
	b := shownBody{Machine: h.ID, Name: h.Name, Address: h.Address, Port: h.Port, User: h.User}
	keys, err := a.knownHostKeys(hostKeyName(h))
	if err != nil {
		log.Printf("network: read the host keys of %s to show it to your kakels: %v", h.Name, err)
	}
	for _, k := range keys {
		b.HostKeys = append(b.HostKeys, strings.TrimSpace(string(ssh.MarshalAuthorizedKey(k))))
	}
	slices.Sort(b.HostKeys)
	return b
}

// knownHostKeys are the host keys known_hosts holds for host, read again
// only once the file has changed.
func (a *app) knownHostKeys(host string) ([]ssh.PublicKey, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return nil, err
	}
	path := filepath.Join(home, ".ssh", "known_hosts")
	var stamp string
	if fi, err := os.Stat(path); err == nil {
		stamp = fi.ModTime().String() + "/" + strconv.FormatInt(fi.Size(), 10)
	}
	if stamp != a.netsh.knownStamp || a.netsh.knownKeys == nil {
		a.netsh.knownStamp, a.netsh.knownKeys = stamp, map[string][]ssh.PublicKey{}
	}
	if keys, ok := a.netsh.knownKeys[host]; ok {
		return keys, nil
	}
	keys, err := remote.KnownKeys([]string{path}, host)
	if err != nil {
		return nil, err
	}
	a.netsh.knownKeys[host] = keys
	return keys, nil
}

// netShowSync keeps this kakel's device-machine records in step with
// what it saved: a machine renamed or moved, or whose host key it
// learned, is written again; one removed, or changed so it can't be
// shown, stops being shown. It does nothing while a write is on its
// way: the read after it calls it again.
func (a *app) netShowSync() {
	if !a.netServes() || a.book == nil || a.netsh.writing > 0 {
		return
	}
	self := a.net.info.Device
	for _, hostID := range slices.Sorted(mapsKeys(a.netsh.mine)) {
		sm := a.netsh.mine[hostID]
		h, ok := a.ownHost(hostID)
		if why := showable(h); !ok || why != nil {
			if why == nil {
				why = errors.New("it is no longer saved on this kakel")
			}
			log.Printf("network: stopped showing %s to your kakels: %v", sm.Body.Name, why)
			a.stopShownRec(sm, nil)
			continue
		}
		if body := a.shownBodyOf(h); !body.same(sm.Body) {
			a.netWriteShown(sm.Rec, body, "show "+h.Name+" to your kakels as it is saved now", nil)
		}
	}
	for _, sm := range a.netsh.extra {
		a.netWrite("tidy the records of the machines shown to your kakels", func(m *netmember.Member) error {
			_, err := m.Write(sm.Rec, network.KindDeviceMachine, self, nil, true)
			return err
		})
	}
	a.netsh.extra = nil
}

// netWriteShown writes this kakel's device-machine record rec with body,
// then runs ok once it worked.
func (a *app) netWriteShown(rec string, body shownBody, what string, ok func()) {
	raw, err := jsonv2.Marshal(body)
	if err != nil {
		a.failed("Couldn't "+what, err.Error())
		// What a.netsh.mine holds already is put right by a read.
		a.netReadShared()
		return
	}
	self := a.net.info.Device
	a.netWriteThen(what, func(m *netmember.Member) error {
		_, err := m.Write(rec, network.KindDeviceMachine, self, raw, false)
		return err
	}, ok)
}

// showToKakels shows the saved machine id to the other kakels of the
// network.
func (a *app) showToKakels(id machines.ID) error {
	if !a.netServes() {
		return errNotInNetwork
	}
	h, ok := a.ownHost(string(id))
	if !ok {
		if remote.IsShared(string(id)) {
			return fmt.Errorf("%s is shared with your kakels already: each of them reaches it itself", a.machines.Name(id))
		}
		return errors.New("only a machine saved on this kakel can be shown to your kakels")
	}
	if err := showable(h); err != nil {
		return err
	}
	if _, ok := a.netsh.mine[h.ID]; ok {
		return nil
	}
	rec := network.NewOwnID(a.net.info.Device)
	name, body := h.Name, a.shownBodyOf(h)
	// In a.netsh.mine at once, as stopShownRec takes it out at once:
	// the other kakels may list it before the read after the write lands
	// here, and a second show asked meanwhile must not write it twice. A
	// write that fails is read back out.
	if a.netsh.mine == nil {
		a.netsh.mine = map[string]shownMachine{}
	}
	a.netsh.mine[h.ID] = shownMachine{Rec: rec, Owner: a.net.info.Device, Body: body, Keys: parseKeys(body.HostKeys)}
	a.netWriteShown(rec, body, "show "+name+" to your kakels", func() {
		a.worked("Showing "+name+" to your kakels",
			"Your other kakels list it under this kakel's card, and reach it through this kakel. They sign in with their own keys.", "")
	})
	a.showNetwork()
	return nil
}

// stopShowing stops showing the machine id to the other kakels.
func (a *app) stopShowing(id machines.ID) error {
	sm, ok := a.netsh.mine[string(id)]
	if !ok {
		return errors.New("this kakel doesn't show that machine to your kakels")
	}
	name := sm.Body.Name
	a.stopShownRec(sm, func() {
		a.worked("Stopped showing "+name, "Your other kakels don't list it any more, and this kakel carries no new connection to it for them.", "")
	})
	a.showNetwork()
	return nil
}

// stopShownRec stops showing the machine of this kakel's record sm: it
// is out of a.netsh.mine at once, so no stream to it is carried from
// now on (dialShown), and its record is deleted, then ok runs. The
// delete reaches the other kakels before the read after it lands here:
// left in mine until then, a kakel that saw it go could still be
// carried to it. A delete that fails is read back into mine.
func (a *app) stopShownRec(sm shownMachine, ok func()) {
	if have, in := a.netsh.mine[sm.Body.Machine]; in && have.Rec == sm.Rec {
		delete(a.netsh.mine, sm.Body.Machine)
	}
	self := a.net.info.Device
	a.netWriteThen("stop showing "+sm.Body.Name+" to your kakels", func(m *netmember.Member) error {
		_, err := m.Write(sm.Rec, network.KindDeviceMachine, self, nil, true)
		return err
	}, ok)
}

// errLeftByAdmin says only an admin kakel deletes or takes over what a
// removed kakel left.
var errLeftByAdmin = errors.New("only a laptop or desktop in your network deletes or takes over what a removed kakel left")

// leftOf is the machine a removed kakel left with record rec.
func (a *app) leftOf(rec string) (leftMachine, error) {
	for _, lm := range a.netsh.left {
		if lm.Rec == rec {
			return lm, nil
		}
	}
	return leftMachine{}, errors.New("that machine isn't listed any more")
}

// deleteLeft deletes the record rec a removed kakel left.
func (a *app) deleteLeft(rec string) error {
	lm, err := a.leftOf(rec)
	if err != nil {
		return err
	}
	if !a.netAdmin() {
		return errLeftByAdmin
	}
	owner := ""
	if lm.Kind == network.KindDeviceMachine {
		owner = lm.From
	}
	from := a.netDeviceName(lm.From)
	a.netWriteThen("delete "+lm.Name, func(m *netmember.Member) error {
		_, err := m.Write(lm.Rec, lm.Kind, owner, nil, true)
		return err
	}, func() {
		a.worked("Deleted "+lm.Name, "It came from "+from+", which was removed from the network. It is gone from all your kakels.", "")
	})
	return nil
}

// takeOverLeft keeps the machine a removed kakel left with record rec as
// a machine shared with every kakel. A shared machine it wrote last that
// no admin took over is signed again as this kakel's; a machine it
// showed becomes a shared machine of the same name, address and host
// keys, reached by each kakel itself, and its record is deleted.
func (a *app) takeOverLeft(rec string) error {
	lm, err := a.leftOf(rec)
	if err != nil {
		return err
	}
	if !a.netAdmin() {
		return errLeftByAdmin
	}
	from := a.netDeviceName(lm.From)
	done := func() {
		a.worked("Took over "+lm.Name, "It came from "+from+", which was removed. It is now shared with all your kakels.", "")
	}
	if lm.Kind == network.KindMachine {
		a.netWriteThen("take over "+lm.Name, func(m *netmember.Member) error { return m.TakeOverRecord(lm.Rec) }, done)
		return nil
	}
	name := lm.Name
	if a.book != nil {
		if _, clash := a.book.Lookup(name); clash {
			name = lm.Name + " (from " + from + ")"
		}
	}
	body, err := jsonv2.Marshal(sharedBody{Name: name, Address: lm.Address, Port: lm.Port, User: lm.User})
	if err != nil {
		return err
	}
	id := network.NewID()
	keys := parseKeys(lm.HostKeys)
	host := hostKeyName(remote.Host{Address: lm.Address, Port: lm.Port})
	a.netWriteThen("take over "+lm.Name, func(m *netmember.Member) error {
		if err := m.WriteShared(id, network.KindMachine, body); err != nil {
			return err
		}
		_, err := m.Write(lm.Rec, lm.Kind, lm.From, nil, true)
		return err
	}, func() {
		a.carryLeftKeys(host, keys)
		done()
	})
	return nil
}

// carryLeftKeys keeps keys, the host keys a removed kakel's record gave
// for host (host:port), as your kakels' shared keys for it, only when
// they keep none for it yet. A removed kakel may be stolen: its key must
// not join the keys of a machine your kakels reach already. When one is
// kept and differs, the first connect asks through known_hosts as usual.
func (a *app) carryLeftKeys(host string, keys []ssh.PublicKey) {
	if len(keys) == 0 {
		return
	}
	if have := (sharedKeysOf{a}).Known(host); len(have) > 0 {
		for _, k := range keys {
			if !slices.ContainsFunc(have, func(h ssh.PublicKey) bool { return string(h.Marshal()) == string(k.Marshal()) }) {
				log.Printf("network: your kakels keep a host key for %s already; the different one a removed kakel left is not added", host)
				break
			}
		}
		return
	}
	for _, k := range keys {
		a.netLearnKey(host, k)
	}
}

// dismissLost lets go of what the removed kakel from's last head named
// that no copy here holds.
func (a *app) dismissLost(from string) {
	delete(a.netsh.lost, from)
	a.showNetwork()
}

// noteLost keeps what the removed kakel device's last head named that
// no copy here holds, to say under LEFT BY REMOVED KAKELS until
// dismissed.
func (a *app) noteLost(device string, missing []string) {
	if len(missing) == 0 {
		return
	}
	if a.netsh.lost == nil {
		a.netsh.lost = map[string][]string{}
	}
	a.netsh.lost[device] = slices.Clone(missing)
}

// handleShown carries out an intent about machines of one kakel, and
// reports whether it was one.
func (a *app) handleShown(in any) bool {
	var err error
	var what string
	switch in := in.(type) {
	case ShowToKakels:
		what = "Couldn't show " + a.machines.Name(in.Machine) + " to your kakels"
		err = a.showToKakels(in.Machine)
	case StopShowing:
		what = "Couldn't stop showing " + a.machines.Name(in.Machine)
		err = a.stopShowing(in.Machine)
	case DeleteLeft:
		what = "Couldn't delete that machine"
		err = a.deleteLeft(in.Rec)
	case TakeOverLeft:
		what = "Couldn't take that machine over"
		err = a.takeOverLeft(in.Rec)
	case DismissLost:
		a.dismissLost(in.From)
	default:
		return false
	}
	if err != nil {
		a.failed(what, capital(err.Error()))
	}
	return true
}

// showWithin is how long kakel -serve -show waits for a network to be
// found before it gives up.
const showWithin = 2 * time.Minute

// showAsAsked shows the machines kakel -serve -show names, once the
// network has been read: saved ones by name, and addresses saved first.
// Given or not, they are the whole list: a machine this kakel shows that
// list no longer names stops being shown, so a kakel -serve started with
// no -show shows nothing.
func (a *app) showAsAsked(list string, since time.Time) {
	again := func(after time.Duration) {
		time.AfterFunc(after, func() {
			select {
			case a.events <- func() { a.showAsAsked(list, since) }:
			case <-a.ctx.Done():
			}
		})
	}
	if !a.netServes() || !a.netsh.read {
		if a.net.m == nil && list == "" {
			// In no network, and nothing to show.
			return
		}
		// A kakel joining waits for its approval as long as it takes;
		// one in no network gives up after a while.
		if a.net.m == nil && time.Since(since) > showWithin {
			a.sayShow("-show: this kakel is in no network, so nothing is shown")
			return
		}
		again(time.Second)
		return
	}
	if a.netsh.writing > 0 || a.netsh.reading {
		// a.netsh.mine is what the last read found: a write on its way,
		// or one in but not read back yet, is missing from it. Asked
		// now, a machine just shown would be shown twice and one the
		// list drops would go on being shown, so it waits for the read.
		again(50 * time.Millisecond)
		return
	}
	named := map[string]bool{}
	for _, item := range strings.Split(list, ",") {
		if item = strings.TrimSpace(item); item == "" {
			continue
		}
		id, err := a.savedForShow(item)
		if err == nil {
			named[string(id)] = true
			err = a.showToKakels(id)
		}
		if err != nil {
			a.sayShow(fmt.Sprintf("-show %s: %v", item, err))
			continue
		}
		log.Printf("-show %s: shown to your kakels", item)
	}
	for _, hostID := range slices.Sorted(mapsKeys(a.netsh.mine)) {
		if named[hostID] {
			continue
		}
		sm := a.netsh.mine[hostID]
		log.Printf("-show: %s is not named, so it is no longer shown to your kakels", sm.Body.Name)
		a.stopShownRec(sm, nil)
	}
}

// sayShow says line, about kakel -serve -show, in the log and where
// kakel -serve prints how to connect.
func (a *app) sayShow(line string) {
	log.Print(line)
	out := a.out
	if out == nil {
		out = os.Stdout
	}
	_, _ = fmt.Fprintln(out, line)
}

// looksLikeAddress reports whether item, given to -show, is an address
// rather than a name: it has a user (@), a port or IPv6 colon (:), or a
// dot, as a host name or an IPv4 address has.
func looksLikeAddress(item string) bool {
	if strings.ContainsAny(item, "@:.") {
		return true
	}
	_, err := netip.ParseAddr(strings.Trim(item, "[]"))
	return err == nil
}

// savedForShow is the saved machine item names, by name, or the machine
// saved at the address item gives as [user@]host[:port], saved first
// when none is. An item that is no saved machine's name and doesn't look
// like an address is refused.
func (a *app) savedForShow(item string) (machines.ID, error) {
	if a.book == nil {
		return "", errors.New("the server list could not be read")
	}
	if h, ok := a.book.Lookup(item); ok {
		return machines.ID(h.ID), nil
	}
	if !looksLikeAddress(item) {
		// A name, mistyped maybe: saving it would show every kakel a
		// machine that isn't there.
		return "", fmt.Errorf("no saved machine is called %s", item)
	}
	cfg, err := remote.ParseTarget(item)
	if err != nil {
		return "", err
	}
	for _, h := range a.book.Own() {
		if strings.EqualFold(h.Address, cfg.Host) && (h.Port == cfg.Port || h.Port == 0 && cfg.Port == 22 || cfg.Port == 0 && h.Port == 22) &&
			(cfg.User == "" || h.User == cfg.User) {
			return machines.ID(h.ID), nil
		}
	}
	name := cfg.Host
	if i := strings.IndexByte(name, '.'); i > 0 {
		name = name[:i]
	}
	h := remote.Host{Name: name, Address: cfg.Host, User: cfg.User}
	if cfg.Port != 22 {
		h.Port = cfg.Port
	}
	if err := a.book.Put(h, ""); err != nil {
		return "", err
	}
	a.st.Saved = a.book.Hosts()
	saved, ok := a.book.Lookup(name)
	if !ok {
		return "", errors.New("it was saved, but can't be found again")
	}
	return machines.ID(saved.ID), nil
}
