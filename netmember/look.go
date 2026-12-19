package netmember

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"encoding/hex"
	"log"
	"slices"
	"time"

	"github.com/marrasen/kakel/network"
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
)

// SheetRow is one row of the list: one thing that is in the network, or may
// be put back.
type SheetRow struct {
	// ID is the kakel's or the phone's, the hub's address, or the key in hex.
	ID     string
	Kind   SheetKind
	Device network.Device
	Phone  network.Phone
	Hub    network.Relay
	Key    ed25519.PublicKey
	// Of is, for a key, the laptop or desktop it came with, in a network
	// made before the roster said whose each key is. It goes with that one.
	Of string
	// Keep says it is in the network once the sheet signed: what its user
	// ticks. Fixed says that can't be changed: this kakel itself.
	Keep, Fixed bool
	// In says it is in the network now. Aside is one that isn't, as it was
	// let in on another side of a network that went two ways.
	In, Aside bool
	// Invite says it can't be put back, as this kakel doesn't hold its keys:
	// it needs a new invite.
	Invite bool
	// LetIn is who let it in, Changed who gave the phone new codes, or
	// changed where the hub is reached, last, and Off who took it off. With
	// In, Off is somebody on another side.
	LetIn, Changed, Off SheetBy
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
	// More says that more were taken off, or let in aside, than are listed.
	More bool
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
	seen := m.read(ctx, rls, rs[len(rs)-1], held, nil, nil)
	silent := askedFirst(rls)
	for _, w := range seen {
		if w.err != nil {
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
	list.Answered, list.Silent = out.Answered, silent
	return list, nil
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
	out.Top = top
	out.Split, out.Parted = m.Split()
	past := m.pastOf(held, rs)
	for _, d := range top.Devices {
		out.Rows = append(out.Rows, SheetRow{ID: d.ID, Kind: SheetKakel, Device: d, In: true, Keep: true, Fixed: d.ID == m.Info.Device, LetIn: past.letIn[d.ID]})
	}
	for _, p := range top.Phones {
		out.Rows = append(out.Rows, SheetRow{ID: p.ID, Kind: SheetPhone, Phone: p, In: true, Keep: true, LetIn: past.letIn[p.ID], Changed: past.changed[p.ID]})
	}
	for _, rl := range top.Relays {
		out.Rows = append(out.Rows, SheetRow{ID: rl.Address, Kind: SheetHub, Hub: rl, In: true, Keep: true, LetIn: past.letIn[string(rl.Pin)], Changed: past.changed[string(rl.Pin)]})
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
	off := past.off
	if len(off) > mostOff {
		off, out.More = off[:mostOff], true
	}
	out.Rows = append(out.Rows, off...)
	if sp := m.readHubs().Split; sp != nil && out.Parted {
		m.lookAside(&out, sp, held)
		out.More = out.More || out.Split.More
	}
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

// past is who did what to the network, by the ID a kakel has now, a phone's
// ID, a hub's pin or an admin key.
type past struct {
	letIn, changed map[string]SheetBy
	// off are the rows of those taken off lately and not let in again, since
	// the recovery sheet was used last: what that signed, its user saw.
	off []SheetRow
}

// pastOf reads the versions held, opened as rs.
func (m *Member) pastOf(held []network.SignedRoster, rs []*network.Roster) past {
	out := past{letIn: map[string]SheetBy{}, changed: map[string]SheetBy{}}
	same := sameKakels(rs, held)
	// This kakel heard each version after the one that let it in as it was
	// handed on. Those before came all at once, whenever they were signed.
	joined := max(0, slices.IndexFunc(rs, func(r *network.Roster) bool {
		return slices.ContainsFunc(r.Devices, func(d network.Device) bool { return nowCalled(same, d.ID) == m.Info.Device })
	}))
	top, since := rs[len(rs)-1], map[string]int{}
	for i := 1; i < len(rs); i++ {
		by := m.signerLine(rs[i-1], held[i].Signer, out.letIn, same)
		if i > joined {
			by.At = m.Store.RosterAt(rs[i].Version)
		}
		if by.ByCode {
			out.off = nil
		}
		took := func(id string, w SheetRow) {
			if _, in := top.Device(id); in || !by.At.IsZero() && Now().Sub(by.At) > offLately {
				return
			}
			if _, in := top.Phone(id); in {
				return
			}
			w.ID, w.LetIn, w.Off = id, out.letIn[id], by
			out.off = slices.DeleteFunc(out.off, func(x SheetRow) bool { return x.ID == id })
			if !by.ByCode {
				out.off = append(out.off, w)
			}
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
	slices.SortStableFunc(out.off, func(a, b SheetRow) int { return since[a.ID] - since[b.ID] })
	return out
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
