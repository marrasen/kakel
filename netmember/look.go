package netmember

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"encoding/hex"
	"fmt"
	"log"
	"slices"
	"time"

	"github.com/marrasen/kakel/network"
	"github.com/marrasen/kakel/relay"
)

// The list that the recovery sheet signs (sheet.go): the whole network, with
// whom somebody took off lately, or let in on another side of it, beside it.

// SheetKind is what a row of the list is.
type SheetKind int

// The kinds of rows.
const (
	// SheetKakel is a kakel, and SheetPhone a phone.
	SheetKakel SheetKind = iota
	SheetPhone
	// SheetHub is a hub or a relay.
	SheetHub
	// SheetKey is an admin key that belongs to no kakel (network.LooseKeys).
	SheetKey
	// SheetAddr is an address that phones open, and where it goes, and
	// SheetNames that they may open them by name.
	SheetAddr
	SheetNames
)

// SheetRow is one row of the list: one thing that is in the network, or may
// be put back.
type SheetRow struct {
	// ID is the kakel's or the phone's, the hub's address, the key in hex, or
	// one made up for an address of the phones.
	ID     string
	Kind   SheetKind
	Device network.Device
	Phone  network.Phone
	Hub    network.Relay
	Key    ed25519.PublicKey
	Addr   network.PhoneAddr
	// Of is, for a key, the laptop or desktop it came with, in a network
	// made before the roster said whose each key is, and for an address the
	// computer it goes to. It goes with that one.
	Of string
	// Was says that it is how something in the network was before somebody
	// changed it: kept, it takes the place of what is there now.
	Was bool
	// Keep says it is in the network once the sheet signed: what its user
	// ticks. Fixed says that can't be changed: this kakel itself.
	Keep, Fixed bool
	// In says it is in the network now. Aside is one that isn't, as it was
	// let in on another side of a network that went two ways.
	In, Aside bool
	// Invite says it can't be put back: this kakel doesn't hold its keys, or
	// it was told that it was removed, and dropped them. It needs a new invite.
	// A hub has to be added again. With In, another side took it off.
	Invite bool
	// LetIn is who let it in, Changed who gave the phone new codes, or
	// changed where the hub is reached, or the address goes, last, and Off who
	// took it off. With
	// In, Off is somebody on another side.
	LetIn, Changed, Off SheetBy
	// Secrets says that it may open the synced secrets, and stays so when it is
	// kept, and Gave who let it, or changed that last.
	Secrets bool
	Gave    SheetBy
	// SecretsEnd says that it may open them now, and not after the sheet, kept or
	// not, as this kakel can't tell that the user let it in (sheetReaders).
	SecretsEnd bool
	// SecretsCome says, with Secrets, that the sheet lets it in, as no other that
	// may open the secrets stays (Ticked): the row of the computer it is used on.
	SecretsCome bool
	// ended is SecretsEnd as it was before SecretsCome.
	ended bool
	// Doubt is, in a recovery, why it is in the network and isn't ticked: the
	// kakel that another side took off, this one or the one that it came
	// through, "" for no doubt.
	Doubt string
}

// SheetBy is who did something, as far as the versions held tell.
type SheetBy struct {
	// Known says that somebody did.
	Known bool
	// Line is the kakel that did it, who let that one in, and so on.
	Line []string
	// Stranger says that an admin key of no kakel is in the line, and ByCode
	// that a recovery sheet signed it.
	Stranger, ByCode bool
	// At is when, zero unless it is truly known: what was in the network
	// before this kakel was came with it all at once.
	At time.Time
}

// Through reports whether id did it, or let in whoever did.
func (b SheetBy) Through(id string) bool { return id != "" && slices.Contains(b.Line, id) }

// SheetLook is the list.
type SheetLook struct {
	// Top is the version it was made of.
	Top  *network.Roster
	Rows []SheetRow
	// Split is the other side of a split, when Parted.
	Split  SplitSide
	Parted bool
	// Silent are the hubs that can't be read now, so what they hold isn't
	// known, and Answered says that some hub or relay could be.
	Silent   []network.Relay
	Answered bool
	// Refuse are, in a recovery, the hubs and relays that don't let its code in:
	// a newer one may have replaced it.
	Refuse []network.Relay
	// FromStart says that the versions held go back to the network's first: who
	// is in it with nobody to have let them in was in that.
	FromStart bool
	// More says that more were taken off, or let in aside, than are listed.
	More bool
	// Unknown are the names of the fields that this kakel doesn't know, which
	// a newer one wrote, or somebody to fill the network. No row can say what
	// they do, so the sheet leaves them out.
	Unknown []string
	// own is the laptop or desktop that the sheet is used on, where the network has
	// synced secrets: "" for none.
	own string
}

// Row is the row id, nil for none.
func (l *SheetLook) Row(id string) *SheetRow {
	for i := range l.Rows {
		if l.Rows[i].ID == id {
			return &l.Rows[i]
		}
	}
	return nil
}

// Drop unticks the rows ids.
func (l *SheetLook) Drop(ids ...string) {
	for _, id := range ids {
		if w := l.Row(id); w != nil && !w.Fixed {
			w.Keep = false
		}
	}
	l.Ticked()
}

// Ticked says anew, after a tick, what becomes of the synced secrets: where none of
// those who may open them stays, the sheet lets the computer in that it is used on,
// and its row says so. Call it after each change of Keep.
func (l *SheetLook) Ticked() {
	me := l.Row(l.own)
	if l.own == "" || me == nil {
		return
	}
	if me.SecretsCome {
		me.Secrets, me.SecretsEnd, me.SecretsCome = false, me.ended, false
	}
	if !slices.ContainsFunc(l.Rows, func(w SheetRow) bool { return w.Kind == SheetKakel && w.Keep && w.Secrets }) {
		me.ended = me.SecretsEnd
		me.Secrets, me.SecretsEnd, me.SecretsCome = true, false, true
	}
}

// ownComes reports whether the list says that the sheet lets the computer in that it
// is used on.
func (l *SheetLook) ownComes() bool {
	me := l.Row(l.own)
	return l.own != "" && me != nil && me.SecretsCome
}

const (
	// offLately is how long somebody taken off is listed, to be put back.
	offLately = 30 * 24 * time.Hour
	// mostOff is how many of them are listed, those that were in the network
	// the longest first: a stolen computer may let in and take off any number.
	mostOff = 32
)

// Look asks the hubs and relays, but the one at but, for what they hold, and
// lists the network as it is now.
func (m *Member) Look(ctx context.Context, but string) (SheetLook, error) {
	return m.lookAs(ctx, but, nil)
}

// lookAs is Look, asking with the recovery code's key code too, when it isn't
// nil: a kakel that isn't in the network yet is let in with that alone.
func (m *Member) lookAs(ctx context.Context, but string, code ed25519.PrivateKey) (SheetLook, error) {
	var out SheetLook
	rls, err := m.Relays()
	if err != nil {
		return out, err
	}
	rls = slices.DeleteFunc(rls, func(rl network.Relay) bool { return but != "" && rl.Address == but })
	held, rs, err := m.chain()
	if err != nil {
		return out, err
	}
	seen := m.read(ctx, rls, rs[len(rs)-1], held, code, nil)
	silent := askedFirst(rls)
	for _, w := range seen {
		if w.err != nil {
			if code != nil && relay.KeyRefused(w.err) {
				out.Refuse = append(out.Refuse, w.rl)
			}
			continue
		}
		out.Answered = true
		silent = slices.DeleteFunc(silent, func(rl network.Relay) bool { return bytes.Equal(rl.Pin, w.rl.Pin) })
		m.follow(w)
	}
	list, err := m.lookHeld()
	if err != nil {
		return out, err
	}
	list.Answered, list.Silent, list.Refuse = out.Answered, silent, out.Refuse
	list.told(seen)
	return list, nil
}

// doubt unticks, in the list of a recovery, each kakel that another side of the
// network took off, and what came in or was changed through it since the two
// parted. A computer that was removed goes on alone, and signs as long a list as
// it likes, so whose side the list goes by says nothing: its user has to say
// that one of them stays. It may be a thief who took a good one off. Then the
// row says who did.
func (m *Member) doubt(l *SheetLook) {
	defer l.Ticked()
	sp := m.readHubs().Split
	if sp == nil || !l.Parted {
		return
	}
	held, _, err := m.chain()
	if err != nil {
		return
	}
	var was *network.Roster
	for _, sd := range sp.Sides {
		if at, _, open := sd.against(held); open && (was == nil || at.Version < was.Version) {
			was = at
		}
	}
	if was == nil {
		return
	}
	off := func(w SheetRow) bool { return w.Kind == SheetKakel && w.In && !w.Fixed && w.Off.Known }
	for i := range l.Rows {
		w := &l.Rows[i]
		if !w.In || w.Fixed {
			continue
		}
		if off(*w) {
			w.Keep, w.Doubt = false, w.ID
			continue
		}
		if w.sameIn(was) {
			continue
		}
		for _, x := range l.Rows {
			if off(x) && (w.LetIn.Through(x.ID) || w.Changed.Through(x.ID)) {
				w.Keep, w.Doubt = false, x.ID
				break
			}
		}
	}
}

// sameIn reports whether what w is of was in r, as it is now.
func (w *SheetRow) sameIn(r *network.Roster) bool {
	switch w.Kind {
	case SheetKakel:
		_, in := r.Device(w.ID)
		return in
	case SheetPhone:
		p, in := r.Phone(w.ID)
		return in && bytes.Equal(p.WireGuard, w.Phone.WireGuard)
	case SheetHub:
		rl := r.RelayByPin(w.Hub.Pin)
		return rl != nil && rl.Address == w.Hub.Address
	case SheetKey:
		return r.IsAdminKey(w.Key)
	case SheetAddr:
		was, in := addrOf(r, addrKey(w.Addr))
		return in && samePhoneAddr(was, w.Addr)
	}
	return r.PhoneNames
}

// told marks the rows of the kakels that the hubs in read told of their
// removal, as those dropped their keys, and returns those that were to be put
// back. One that is in the network here, and that another side took off, needs
// a new invite too.
func (l *SheetLook) told(read []wider) (kept []string) {
	defer l.Ticked()
	l.Rows = slices.Clone(l.Rows)
	for _, w := range read {
		if w.err != nil {
			continue
		}
		for _, id := range w.pull.Told {
			r := l.Row(id)
			if r == nil || r.Kind != SheetKakel || r.Invite {
				continue
			}
			if r.In && r.Off.Known && !r.Fixed && !l.runsHub(id) {
				r.Keep, r.Invite = false, true
				for i := range l.Rows {
					if x := &l.Rows[i]; x.Of == id {
						x.Keep = false
					}
				}
			} else if !r.In {
				if r.Keep {
					kept = append(kept, r.ID)
				}
				r.Invite = true
			}
		}
	}
	return kept
}

// runsHub reports whether a hub of the list runs on the kakel id.
func (l *SheetLook) runsHub(id string) bool {
	return slices.ContainsFunc(l.Rows, func(x SheetRow) bool { return x.Hub.Hub != nil && x.Hub.Hub.Device == id })
}

// took unticks the kakels that somebody took off while the list was read, or on
// another side that nobody had seen, as a version in since or in read has it,
// and that a hub in read told so. A hub's word alone doesn't do it, or one of a
// thief's could have the sheet drop them all. One that runs a hub stays. held
// are the versions this kakel holds: those up to the list's say nothing.
func (l *SheetLook) took(read []wider, since, held []network.SignedRoster) (left []string) {
	defer l.Ticked()
	mine, top := map[string]bool{}, false
	for _, sr := range held {
		if r, err := openSigned(sr); err == nil && r.Version <= l.Top.Version {
			mine[string(sr.Data)] = true
			top = top || bytes.Equal(r.Hash(), l.Top.Hash())
		}
	}
	since = slices.Clone(since)
	for _, w := range read {
		if w.err == nil {
			since = append(since, w.pull.Rosters...)
		}
	}
	off := map[string]bool{}
	for _, sr := range since {
		if mine[string(sr.Data)] {
			continue
		}
		r, err := openSigned(sr)
		if err != nil || !top && r.Version <= l.Top.Version {
			continue
		}
		for _, d := range l.Top.Devices {
			if _, in := r.Device(d.ID); !in {
				off[d.ID] = true
			}
		}
	}
	for _, w := range read {
		if w.err != nil {
			continue
		}
		for _, id := range w.pull.Told {
			r := l.Row(id)
			if !off[id] || r == nil || !r.In || !r.Keep || r.Fixed || l.runsHub(id) {
				continue
			}
			r.Keep = false
			left = append(left, id)
		}
	}
	return left
}

// follow takes what the hub in w holds, as a sync does: the versions after
// the newest held, or what is to be said of another side.
func (m *Member) follow(w wider) {
	held, err := m.Store.Rosters(0)
	if err != nil || len(w.pull.Rosters) == 0 {
		return
	}
	k := partedAt(held, w.pull.Rosters)
	at := slices.IndexFunc(w.pull.Rosters, func(sr network.SignedRoster) bool { return k >= 0 && bytes.Equal(sr.Data, held[k].Data) })
	if at == len(w.pull.Rosters)-1 {
		return
	}
	if k < len(held)-1 {
		_ = m.sawOther(w.pull.Rosters, network.ErrRosterFork)
	}
	if _, _, err := m.keepPulled(w.pull, w.rl.Pin); err != nil {
		log.Printf("network: not all that %s holds is taken before the recovery sheet's list is shown: %v", w.rl.Where(), err)
	}
}

// lookHeld is the list as this kakel knows it, with nobody asked.
func (m *Member) lookHeld() (SheetLook, error) {
	var out SheetLook
	held, rs, err := m.chain()
	if err != nil {
		return out, err
	}
	top := rs[len(rs)-1]
	out.Top, out.FromStart = top, rs[0].Version == 1
	out.Split, out.Parted = m.Split()
	past := m.pastOf(held, rs)
	reads := m.sheetReaders(held, rs)
	now := top.SecretsReaders()
	if top.Secrets != nil && m.Info.Role == network.RoleAdmin {
		out.own = m.Info.Device
	}
	for _, d := range top.Devices {
		stays := slices.ContainsFunc(reads, func(r network.SecretsReader) bool { return r.Device == d.ID })
		ends := !stays && slices.ContainsFunc(now, func(r network.SecretsReader) bool { return r.Device == d.ID })
		out.Rows = append(out.Rows, SheetRow{Gave: past.secrets[d.ID], Secrets: stays, SecretsEnd: ends, ID: d.ID, Kind: SheetKakel, Device: d, In: true, Keep: true, Fixed: d.ID == m.Info.Device, LetIn: past.letIn[d.ID], Changed: past.changed[d.ID]})
	}
	for _, p := range top.Phones {
		out.Rows = append(out.Rows, SheetRow{ID: p.ID, Kind: SheetPhone, Phone: p, In: true, Keep: true, LetIn: past.letIn[p.ID], Changed: past.changed[p.ID]})
	}
	for _, rl := range top.Relays {
		out.Rows = append(out.Rows, SheetRow{ID: rl.Address, Kind: SheetHub, Hub: rl, In: true, Keep: true, LetIn: past.letIn[string(rl.Pin)], Changed: past.changed[string(rl.Pin)]})
	}
	for _, pa := range top.PhoneAddrs {
		id := addrRowID(pa)
		if out.Row(id) != nil {
			// Broken ones that say the same are one row, and go together.
			continue
		}
		w := SheetRow{ID: id, Kind: SheetAddr, Addr: pa, In: true, Keep: true, LetIn: past.letIn[id], Changed: past.changed[id]}
		if _, in := top.Device(pa.Device); in {
			w.Of = pa.Device
		}
		out.Rows = append(out.Rows, w)
	}
	if top.PhoneNames {
		out.Rows = append(out.Rows, SheetRow{ID: namesRowID, Kind: SheetNames, In: true, Keep: true, Changed: past.changed[namesRowID]})
	}
	loose := top.LooseKeys()
	for _, k := range loose {
		// In a network made before keys were tied, they are the user's own
		// laptops', which couldn't change it without them.
		w := SheetRow{ID: hex.EncodeToString(k), Kind: SheetKey, Key: k, In: true, Of: cameWith(rs, k), LetIn: past.letIn[string(k)]}
		if w.Keep = len(loose) <= len(top.KeylessAdmins()); w.Keep && w.Of != "" {
			_, w.Keep = top.Device(w.Of)
		}
		out.Rows = append(out.Rows, w)
	}
	// Each kind has a limit of its own: however many addresses somebody changed,
	// they push no computer off the list.
	listed := map[SheetKind]int{}
	off := slices.DeleteFunc(slices.Clone(past.off), func(w SheetRow) bool {
		listed[w.Kind]++
		return listed[w.Kind] > mostOff
	})
	out.More = len(off) < len(past.off)
	out.Rows = append(out.Rows, off...)
	if sp := m.readHubs().Split; sp != nil && out.Parted {
		m.lookAside(&out, sp, held)
		out.More = out.More || out.Split.More
	}
	// Those that a tick puts back may have some too.
	all := *top
	for _, w := range out.Rows {
		if !w.In {
			all.Devices = append(slices.Clip(all.Devices), w.Device)
			all.Phones = append(slices.Clip(all.Phones), w.Phone)
			all.PhoneAddrs = append(slices.Clip(all.PhoneAddrs), w.Addr)
		}
	}
	_, out.Unknown = all.WithoutUnknown()
	out.Ticked()
	return out, nil
}

// cameWith is the one kakel without a key of its own that came in the version
// the admin key k came in, "" when that isn't known.
func cameWith(rs []*network.Roster, k ed25519.PublicKey) string {
	i := slices.IndexFunc(rs, func(r *network.Roster) bool { return r.IsAdminKey(k) })
	if i < 0 {
		return ""
	}
	came := rs[i].KeylessAdmins()
	if i > 0 {
		came = slices.DeleteFunc(came, func(d network.Device) bool { _, before := rs[i-1].Device(d.ID); return before })
	}
	if len(came) != 1 {
		return ""
	}
	return came[0].ID
}

// namesRowID is the ID of the row that says phones may go by name.
const namesRowID = "phone names"

// addrRowID is the ID of the row of an address that phones open.
func addrRowID(a network.PhoneAddr) string { return "phone address " + addrKey(a) }

// past is who did what to the network, by the ID a kakel has now, a phone's
// ID, a hub's pin, an admin key, or the ID of an address' row.
type past struct {
	letIn, changed map[string]SheetBy
	// secrets is who said last whether a kakel may open the synced secrets.
	secrets map[string]SheetBy
	// off are the rows of those taken off lately and not let in again, since
	// the recovery sheet was used last: what that signed, its user saw.
	off []SheetRow
}

// pastOf reads the versions held, opened as rs.
func (m *Member) pastOf(held []network.SignedRoster, rs []*network.Roster) past {
	out := past{letIn: map[string]SheetBy{}, changed: map[string]SheetBy{}, secrets: map[string]SheetBy{}}
	same := sameKakels(rs, held)
	// This kakel heard each version after the one that let it in as it was
	// handed on. Those before came all at once, whenever they were signed.
	joined := m.joinedAt(rs, same)
	top, since := rs[len(rs)-1], map[string]int{}
	// setBy is who had each address go where it goes.
	setBy := map[string]SheetBy{}
	// A stolen computer can have thousands come and go: these are looked up,
	// not searched.
	still := idsOf(top)
	for _, p := range top.Phones {
		still[p.ID] = true
	}
	for i := 1; i < len(rs); i++ {
		by := m.signerLine(rs[i-1], held[i].Signer, out.letIn, same)
		if m.Told().Recovering {
			// It heard them all just now: the copies say when others did.
			by.At = m.heardAt(rs[i])
		} else if i > joined {
			by.At = m.Store.RosterAt(rs[i].Version)
		}
		if by.ByCode {
			out.off = nil
		}
		took := func(id string, w SheetRow) {
			if still[id] || !by.At.IsZero() && Now().Sub(by.At) > offLately {
				return
			}
			w.ID, w.LetIn, w.Off = id, out.letIn[id], by
			// Its row from an earlier time goes at the end: see lastOfEach.
			if !by.ByCode {
				out.off = append(out.off, w)
			}
		}
		lately := by.At.IsZero() || Now().Sub(by.At) <= offLately
		// was lists how an address was before this version, unless who changed
		// it had made it so, or is this computer's user.
		was := func(pa network.PhoneAddr, taken bool) {
			id := addrRowID(pa)
			author, known := setBy[id]
			own := known && slices.Equal(author.Line[:min(1, len(author.Line))], by.Line[:min(1, len(by.Line))]) && author.ByCode == by.ByCode && !author.Stranger && !by.Stranger
			mine := len(by.Line) > 0 && by.Line[0] == m.Info.Device
			if !lately || by.ByCode || !taken && (own || mine) {
				return
			}
			if now, in := addrOf(top, addrKey(pa)); in && samePhoneAddr(now, pa) {
				return
			}
			n := 0
			for _, x := range out.off {
				if x.Kind == SheetAddr && addrKey(x.Addr) == addrKey(pa) {
					if n++; samePhoneAddr(x.Addr, pa) {
						return
					}
				}
			}
			w := SheetRow{ID: fmt.Sprintf("%s, %d versions ago", id, len(rs)-i), Kind: SheetAddr, Addr: pa, Was: true, LetIn: author, Off: by}
			if _, in := top.Device(pa.Device); in {
				w.Of = pa.Device
			}
			out.off = append(out.off, w)
		}
		for _, k := range rs[i].LooseKeys() {
			if !rs[i-1].IsAdminKey(k) {
				out.letIn[string(k)] = by
			}
		}
		for _, n := range news(rs[i-1], rs[i], rs[i-1], held[i].Signer, same) {
			id := nowCalled(same, n.Device.ID)
			switch n.Kind {
			case NewsLetIn:
				out.letIn[id], since[id] = by, i
			case NewsRemoved:
				took(id, SheetRow{Kind: SheetKakel, Device: n.Device})
			case NewsHub, NewsRelay:
				switch n.Edit {
				case network.HubAdded, network.HubTaken, network.HubCert:
					out.letIn[string(n.Hub.Pin)] = by
				case network.HubElsewhere:
					out.changed[string(n.Hub.Pin)] = by
				case network.HubDropped:
					if top.RelayByPin(n.Old.Pin) != nil {
						out.changed[string(n.Old.Pin)] = by
						break
					}
					goes := n.Old.Hub != nil && slices.ContainsFunc(rs[i-1].Devices, func(d network.Device) bool {
						_, still := top.Device(d.ID)
						return d.ID == n.Old.Hub.Device && !still
					})
					if goes || !lately || by.ByCode || len(by.Line) > 0 && by.Line[0] == m.Info.Device {
						// Its computer's row says it, or this one's user did it.
						break
					}
					out.off = append(slices.DeleteFunc(out.off, func(x SheetRow) bool { return bytes.Equal(x.Hub.Pin, n.Old.Pin) }),
						SheetRow{ID: "off " + hex.EncodeToString(n.Old.Pin), Kind: SheetHub, Hub: n.Old, Invite: true, LetIn: out.letIn[string(n.Old.Pin)], Off: by})
				}
			case NewsLine, NewsKeys:
				out.changed[id] = by
			case NewsSecrets, NewsSecretsOff:
				out.secrets[id] = by
			case NewsAddrs, NewsAddrsChanged, NewsAddrsOff:
				for j, pa := range n.Addrs {
					id := addrRowID(pa)
					switch {
					case n.Follows:
						continue
					case n.Kind == NewsAddrsOff:
						was(pa, true)
					case n.Kind == NewsAddrsChanged:
						was(n.AddrsWas[j], false)
						out.changed[id] = by
					default:
						out.letIn[id] = by
						delete(out.changed, id)
					}
					setBy[id] = by
				}
			case NewsNames:
				out.changed[namesRowID] = by
			case NewsNamesOff:
				out.off = slices.DeleteFunc(out.off, func(x SheetRow) bool { return x.Kind == SheetNames })
				if !top.PhoneNames && lately && !by.ByCode {
					out.off = append(out.off, SheetRow{ID: namesRowID, Kind: SheetNames, Off: by})
				}
			case NewsPhoneUse, NewsPhoneBrowsers, NewsPhoneBrowsersOff, NewsPhonePIN, NewsPhonePINOff:
				for _, id := range n.Phones {
					if !n.Follows {
						out.changed[id] = by
					}
				}
			case NewsKakelHub, NewsKakelHubOff:
				if !n.Follows && len(n.Hub.Pin) > 0 {
					out.changed[string(n.Hub.Pin)] = by
				}
			case NewsPhones, NewsPhonesOff, NewsPhoneKeys:
				for _, id := range n.Phones {
					switch n.Kind {
					case NewsPhones:
						out.letIn[id], since[id] = by, i
					case NewsPhoneKeys:
						out.changed[id] = by
					default:
						p, _ := rs[i-1].Phone(id)
						took(id, SheetRow{Kind: SheetPhone, Phone: p})
					}
				}
			}
		}
	}
	out.off = lastOfEach(out.off)
	slices.SortStableFunc(out.off, func(a, b SheetRow) int { return since[a.ID] - since[b.ID] })
	return out
}

// lastOfEach is rows with only the last one of each kakel and phone, which can
// be let in and taken off again many times.
func lastOfEach(rows []SheetRow) []SheetRow {
	seen := map[string]bool{}
	var kept []SheetRow
	for _, w := range slices.Backward(rows) {
		if w.Kind == SheetKakel || w.Kind == SheetPhone {
			if seen[w.ID] {
				continue
			}
			seen[w.ID] = true
		}
		kept = append(kept, w)
	}
	slices.Reverse(kept)
	return kept
}

// joinedAt is the index in rs of the first version with this kakel in it, 0 for
// none.
func (m *Member) joinedAt(rs []*network.Roster, same map[string]string) int {
	return max(0, slices.IndexFunc(rs, func(r *network.Roster) bool {
		return slices.ContainsFunc(r.Devices, func(d network.Device) bool { return nowCalled(same, d.ID) == m.Info.Device })
	}))
}

// heardOf notes, in a recovery, that a kakel says it heard at at of the version
// with hash. Of several the latest counts, as what came lately is what its user
// has to look at. None is in the time to come.
func (m *Member) heardOf(hash string, at time.Time) {
	if hash == "" {
		return
	}
	if now := Now(); at.After(now) {
		at = now
	}
	m.heardMu.Lock()
	defer m.heardMu.Unlock()
	if m.heard == nil {
		m.heard = map[string]time.Time{}
	}
	if at.After(m.heard[hash]) {
		m.heard[hash] = at
	}
}

// heardAt is when the others heard of r, the zero time when none says so.
func (m *Member) heardAt(r *network.Roster) time.Time {
	m.heardMu.Lock()
	defer m.heardMu.Unlock()
	return m.heard[string(r.Hash())]
}

// signerLine is who holds the key signer in was: a kakel, with who let it in
// and so on, as letIn says, or a key that belongs to none. The line ends at
// this kakel: what it did is its user's, whoever let it in.
func (m *Member) signerLine(was *network.Roster, signer ed25519.PublicKey, letIn map[string]SheetBy, same map[string]string) SheetBy {
	by := SheetBy{Known: true}
	if id := signerOf(was, signer); id != "" {
		id = nowCalled(same, id)
		if id == m.Info.Device {
			by.Line = []string{id}
			return by
		}
		up := letIn[id]
		by.Line, by.Stranger = append([]string{id}, up.Line...), up.Stranger
		return by
	}
	if by.ByCode = was.IsRecoveryKey(signer); !by.ByCode {
		// Whoever added the key is behind what it signed.
		by.Stranger, by.Line = true, letIn[string(signer)].Line
	}
	return by
}

// lookAside adds what the other sides of sp did: whom they let in, to put
// them in here, and whom they took off.
func (m *Member) lookAside(out *SheetLook, sp *splitKept, held []network.SignedRoster) {
	row := func(id string) *SheetRow {
		if out.Row(id) == nil {
			out.Rows = append(out.Rows, SheetRow{ID: id, Kind: SheetKakel, Aside: true, Invite: true})
		}
		return out.Row(id)
	}
	aside := map[string]SheetBy{}
	for _, sd := range sp.Sides {
		was, _, open := sd.against(held)
		if !open {
			continue
		}
		for _, sr := range sd.Theirs {
			next, err := network.Verify(was, sr)
			if err != nil {
				break
			}
			by := m.signerLine(was, sr.Signer, aside, nil)
			for _, d := range next.Devices {
				if _, before := was.Device(d.ID); before {
					continue
				}
				aside[d.ID] = by
				if slices.Contains(sp.Added, d.ID) {
					if w := row(d.ID); w.Aside {
						w.Device, w.Invite, w.LetIn = d, false, by
					}
				}
			}
			for _, d := range was.Devices {
				if _, still := next.Device(d.ID); !still {
					if w := out.Row(d.ID); w != nil && !w.Off.Known {
						w.Off = by
					}
				}
			}
			was = next
		}
	}
	for _, id := range sp.Added {
		// Of some nothing is kept but the ID.
		row(id)
	}
	for _, id := range sp.Removed {
		if w := out.Row(id); w != nil && !w.Off.Known {
			w.Off = SheetBy{Known: true}
		}
	}
}
