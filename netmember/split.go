package netmember

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"log"
	"maps"
	"slices"

	"github.com/marrasen/kakel/network"
)

// A split: two kakels signed different roster versions on the same one, as
// when each became the hub while the old one was dead. Neither side's
// version beats the other's by itself (network.Fork), so each kakel stays
// on the side it heard first. Only the recovery code settles it: a version
// signed with it where the two parted wins on both sides, by the rule they
// have (HealSplit). Once a side holds a version signed with the code, no
// other can take its place there, and those on the other side have to join
// again.

// What is kept of the other sides. There may be several: a stolen computer
// signs as many as it likes, also one after the other to hide the first. So
// each way seen is kept, and beside them everybody any of them ever took off
// or let in, which no later list takes back.
const (
	// mostSplit is how many versions are kept of each side, and
	// mostSplitBytes how large they may be together. What a side did beyond
	// them still counts in the lists.
	mostSplit      = 256
	mostSplitBytes = 4 << 20
	// mostSides is how many sides are kept.
	mostSides = 8
	// mostAdded is how many kakels let in are listed. Those taken off are
	// the network's own, so that list has an end of itself.
	mostAdded = 32
)

// splitKept is a roster that went other ways than this kakel's.
type splitKept struct {
	// Sides are the others, the first seen first.
	Sides []splitSide `json:"sides"`
	// Removed and Added are the IDs of the kakels that any version of any
	// side took off and let in, sorted.
	Removed []string `json:"removed,omitempty"`
	Added   []string `json:"added,omitempty"`
	// Who are the admin keys that did it, by the ID of who was taken off or
	// let in, each one the version the side parted after names: a key let in
	// on the side counts as the one that let it in.
	Who map[string][][]byte `json:"who,omitempty"`
	// More says that the lists, or the sides, aren't whole.
	More bool `json:"more,omitzero"`
	// Unread is a side whose versions don't reach back to one held here,
	// nil for none.
	Unread *splitUnread `json:"unread,omitempty"`
}

// splitUnread is a side that can't be read: its newest version, and the
// recovery key that counted here when it was seen. A version signed with the
// recovery code since settles it.
type splitUnread struct {
	Hash []byte `json:"hash"`
	Key  []byte `json:"key"`
}

// unread is whether a side that can't be read is there still, for a kakel
// that holds held.
func (sp *splitKept) unread(held []network.SignedRoster) bool {
	if sp.Unread == nil || len(held) == 0 {
		return false
	}
	now, err := openSigned(held[len(held)-1])
	return err == nil && now.IsRecoveryKey(sp.Unread.Key) && !slices.ContainsFunc(held, sp.Unread.is)
}

// is reports whether sr is the version u names.
func (u *splitUnread) is(sr network.SignedRoster) bool {
	sum := sha256.Sum256(sr.Data)
	return bytes.Equal(sum[:], u.Hash)
}

// splitSide is one other side: the versions after the one with the number
// Parent, which this kakel holds too.
type splitSide struct {
	Parent uint64                 `json:"parent"`
	Theirs []network.SignedRoster `json:"theirs"`
	// More says the side has versions after these, which aren't kept, and
	// Short that it has some that weren't handed over yet.
	More  bool `json:"more,omitzero"`
	Short bool `json:"short,omitzero"`
	// Last is the hash of the newest version seen of a side with More: what
	// is handed over next goes on from there.
	Last []byte `json:"last,omitempty"`
}

// tail is the part of rs, another kakel's versions in order, that goes on
// from the newest version seen of sd, and that version opened; nil when none
// does.
func (sd splitSide) tail(rs []network.SignedRoster) (*network.Roster, []network.SignedRoster) {
	for i, sr := range rs {
		sum := sha256.Sum256(sr.Data)
		if len(sd.Last) == 0 || !bytes.Equal(sum[:], sd.Last) {
			continue
		}
		at, err := openSigned(sr)
		if err != nil {
			return nil, nil
		}
		was, more := at, rs[i+1:]
		for j, next := range more {
			r, err := network.Verify(was, next)
			if err != nil {
				more = more[:j]
				break
			}
			was = r
		}
		return at, more
	}
	return nil, nil
}

// goesOn reports whether one of sd and b is the other, or goes on from it,
// and which is the longer.
func (sd splitSide) goesOn(b splitSide) (splitSide, bool) {
	n := min(len(sd.Theirs), len(b.Theirs))
	if sd.Parent != b.Parent || n == 0 || !bytes.Equal(sd.Theirs[n-1].Data, b.Theirs[n-1].Data) {
		return sd, false
	}
	if len(b.Theirs) > len(sd.Theirs) {
		sd, b = b, sd
	}
	if len(b.Theirs) == len(sd.Theirs) {
		sd.Short = sd.Short && b.Short
	}
	if len(sd.Last) == 0 {
		sd.Last = b.Last
	}
	sd.More = sd.More || b.More
	return sd, true
}

// saw adds the side sd, seen whole, to sp, and reports whether that says
// anything new. held is this kakel's own chain.
func (sp *splitKept) saw(sd splitSide, held []network.SignedRoster) bool {
	sd.sound(held)
	parent, _, open := sd.against(held)
	if !open {
		return false
	}
	// Sides that are none any more, as one the sheet settled, say nothing.
	if !slices.ContainsFunc(sp.Sides, func(x splitSide) bool { _, _, open := x.against(held); return open }) {
		*sp = splitKept{Unread: sp.Unread}
	}
	was, sides := *sp, len(sp.Sides)
	if sp.Unread != nil && slices.ContainsFunc(sd.Theirs, sp.Unread.is) {
		// Read in full now.
		sp.Unread = nil
	}
	sp.lists(parent, sd.Theirs)
	sd.cut()
	for i, x := range sp.Sides {
		if long, same := x.goesOn(sd); same {
			grew := len(long.Theirs) != len(x.Theirs) || long.More != x.More || long.Short != x.Short
			sp.Sides[i] = long
			return grew || !sp.says(was)
		}
	}
	sp.Sides = append(sp.Sides, sd)
	if sides >= mostSides {
		sp.forgetOne(held)
	}
	return true
}

// says reports whether sp lists the same as was.
func (sp *splitKept) says(was splitKept) bool {
	return sp.More == was.More && (sp.Unread == nil) == (was.Unread == nil) &&
		slices.Equal(sp.Removed, was.Removed) && slices.Equal(sp.Added, was.Added)
}

// lists adds whom the versions rs, after parent, took off and let in.
func (sp *splitKept) lists(parent *network.Roster, rs []network.SignedRoster) {
	removed, added := slices.Clone(sp.Removed), slices.Clone(sp.Added)
	who := maps.Clone(sp.Who)
	if who == nil {
		who = map[string][][]byte{}
	}
	by := func(id string, key []byte) {
		if !slices.ContainsFunc(who[id], func(k []byte) bool { return bytes.Equal(k, key) }) {
			who[id] = append(slices.Clone(who[id]), key)
		}
	}
	// from is the key of parent that each admin key came from.
	from := map[string][]byte{}
	was := parent
	for _, sr := range rs {
		r, err := openSigned(sr)
		if err != nil {
			return
		}
		key := []byte(sr.Signer)
		if k, ok := from[string(key)]; ok {
			key = k
		}
		for _, d := range r.Devices {
			if _, before := was.Device(d.ID); !before && len(d.Admin) > 0 {
				from[string(d.Admin)] = key
			}
		}
		for _, a := range r.Admins {
			if _, known := from[string(a)]; !known && !was.IsAdminKey(a) {
				from[string(a)] = key
			}
		}
		for _, d := range was.Devices {
			if _, before := parent.Device(d.ID); !before {
				continue
			}
			if _, in := r.Device(d.ID); !in {
				if !slices.Contains(removed, d.ID) {
					removed = append(removed, d.ID)
				}
				by(d.ID, key)
			}
		}
		for _, d := range r.Devices {
			if _, before := parent.Device(d.ID); before {
				continue
			}
			if !slices.Contains(added, d.ID) {
				if len(added) >= mostAdded {
					sp.More = true
					by("", key)
					continue
				}
				added = append(added, d.ID)
			}
			if _, before := was.Device(d.ID); !before {
				by(d.ID, key)
			}
		}
		was = r
	}
	slices.Sort(removed)
	slices.Sort(added)
	sp.Removed, sp.Added, sp.Who = removed, added, who
}

// forgetOne drops a side, as there are too many, and More says so. It is
// never one that took a kakel off while there is one that didn't, nor the
// first, nor the one that parted first, as the sheet signs there.
func (sp *splitKept) forgetOne(held []network.SignedRoster) {
	low := 0
	for i, x := range sp.Sides {
		if x.Parent < sp.Sides[low].Parent && x.heals(held) == nil {
			low = i
		}
	}
	at := -1
	for i, x := range sp.Sides {
		if i == 0 || i == low {
			continue
		}
		if at < 0 || !x.removes(held) {
			at = i
		}
	}
	sp.Sides, sp.More = slices.Delete(sp.Sides, at, at+1), true
}

// removes reports whether a version kept of sd takes a kakel off.
func (sd splitSide) removes(held []network.SignedRoster) bool {
	parent, _, _ := sd.against(held)
	if parent == nil {
		return false
	}
	var l splitKept
	l.lists(parent, sd.Theirs)
	return len(l.Removed) > 0
}

// sound keeps the versions of the side up to the first that doesn't follow
// the one before it: what comes after says nothing.
func (sd *splitSide) sound(held []network.SignedRoster) {
	at := (*network.Roster)(nil)
	for _, sr := range held {
		if r, err := openSigned(sr); err == nil && r.Version == sd.Parent {
			at = r
			break
		}
	}
	for i, sr := range sd.Theirs {
		next, err := network.Verify(at, sr)
		if err != nil {
			sd.Theirs = sd.Theirs[:i]
			return
		}
		at = next
	}
}

// cut keeps the first versions of the side.
func (sd *splitSide) cut() {
	size := 0
	for i, sr := range sd.Theirs {
		if size += len(sr.Data); i >= mostSplit || i > 0 && size > mostSplitBytes {
			sum := sha256.Sum256(sd.Theirs[len(sd.Theirs)-1].Data)
			sd.Last = sum[:]
			sd.Theirs, sd.More = sd.Theirs[:i], true
			return
		}
	}
}

// SplitSide is a split, for the user.
type SplitSide struct {
	// By is the kakel that signed the other side's first version, "" when
	// the roster ties its key to none, and Left that it is no kakel of this
	// one's side any more: a removed one may go on alone.
	By   string
	Left bool
	// Removed and Added are the kakels the other side took off, and let
	// in, as this side didn't.
	Removed, Added []string
	// OursRemoved and OursAdded are those this side took off and let in
	// since the two parted: they stay so.
	OursRemoved, OursAdded []string
	// More says the other side changed more than is listed here, and Unread
	// that a side can't be read in full, as its versions don't reach back to
	// where the two parted: whom it took off isn't known.
	More, Unread bool
	// Shown stands for all that is said here of the two sides: what is
	// signed to settle them has to be for this (TakeOverHub.Shown).
	Shown string
	// Heals says a version signed with the recovery code settles it, and
	// Key tells one split from another.
	Heals bool
	Key   string
}

// sawOther notes the other side of a split, when err says that one of rs,
// another kakel's versions in order, doesn't follow what this one holds. It
// reports whether rs reach back to a version known here. When they don't, that
// is noted too: nobody is told then that the other side took nobody off.
func (m *Member) sawOther(rs []network.SignedRoster, err error) (joins bool) {
	return m.sawUpTo(rs, 0, err)
}

// sawUpTo is sawOther for a side whose newest version has the number top, 0
// when that is the last of rs: it may have handed over only some.
func (m *Member) sawUpTo(rs []network.SignedRoster, top uint64, err error) (joins bool) {
	if !errors.Is(err, network.ErrRosterFork) && !errors.Is(err, network.ErrDropsCode) && !errors.Is(err, network.ErrRosterGap) || len(rs) == 0 {
		return true
	}
	held, herr := m.Store.Rosters(0)
	if herr != nil || len(held) == 0 {
		return true
	}
	first, ferr := openSigned(rs[0])
	if ferr != nil {
		return true
	}
	short := false
	if v, verr := rs[len(rs)-1].Version(); verr == nil && v < top {
		short = true
	}
	var sds []splitSide
	if k := partedAt(held, rs); k >= 0 {
		parent, perr := openSigned(held[k])
		if perr != nil {
			return true
		}
		i := slices.IndexFunc(rs, func(sr network.SignedRoster) bool { return bytes.Equal(sr.Data, held[k].Data) })
		sds = append(sds, splitSide{Parent: parent.Version, Theirs: rs[i+1:]})
	} else if i := slices.IndexFunc(held, func(sr network.SignedRoster) bool {
		sum := sha256.Sum256(sr.Data)
		return bytes.Equal(sum[:], first.Prev)
	}); i >= 0 {
		sds = append(sds, splitSide{Parent: first.Version - 1, Theirs: rs})
	} else if was := m.readHubs().Split; was != nil {
		// Handed over in parts, they go on from what is known of the side.
		for _, x := range was.Sides {
			if k := partedAt(x.Theirs, rs); k >= 0 && !x.More {
				i := slices.IndexFunc(rs, func(sr network.SignedRoster) bool { return bytes.Equal(sr.Data, x.Theirs[k].Data) })
				sds = append(sds, splitSide{Parent: x.Parent, Theirs: slices.Concat(x.Theirs[:k+1], rs[i+1:])})
			}
		}
	}
	for i := range sds {
		sds[i].Short = short
	}
	tails := false
	if was := m.readHubs().Split; was != nil && len(sds) == 0 {
		tails = slices.ContainsFunc(was.Sides, func(x splitSide) bool { at, _ := x.tail(rs); return at != nil })
	}
	mine, terr := openSigned(held[len(held)-1])
	if len(sds) == 0 && !tails && (terr != nil || first.Version > mine.Version+1 && errors.Is(err, network.ErrRosterGap)) {
		// This kakel may only be behind: the relays tell.
		return false
	}
	if err := m.changeHubs(func(kept *hubsKept) bool {
		sp := kept.Split
		if sp == nil {
			sp = &splitKept{}
		}
		grew := false
		for i := range sp.Sides {
			at, more := sp.Sides[i].tail(rs)
			if at == nil || !tails {
				continue
			}
			sp.lists(at, more)
			sum := sha256.Sum256(append(slices.Clone(rs[:1]), more...)[len(more)].Data)
			sp.Sides[i].Last, sp.Sides[i].Short, grew = sum[:], short, true
			if sp.Unread != nil && slices.ContainsFunc(more, sp.Unread.is) {
				sp.Unread = nil
			}
		}
		if len(sds) == 0 && !tails {
			sum := sha256.Sum256(rs[len(rs)-1].Data)
			if u := sp.Unread; u != nil && bytes.Equal(u.Hash, sum[:]) && bytes.Equal(u.Key, mine.RecoveryKey) {
				return false
			}
			sp.Unread, grew = &splitUnread{Hash: sum[:], Key: mine.RecoveryKey}, true
		}
		for _, sd := range sds {
			grew = sp.saw(sd, held) || grew
		}
		if grew {
			kept.Split = sp
		}
		return grew
	}); err != nil {
		log.Printf("network: keep that the roster went two ways: %v", err)
	}
	return len(sds) > 0 || tails
}

// against holds sd against the chain held: the version both hold, and the
// versions held after it. open says that neither side wins by itself, with
// the other side checked along its own chain.
func (sd splitSide) against(held []network.SignedRoster) (parent *network.Roster, ours []network.SignedRoster, open bool) {
	for i, sr := range held {
		r, err := openSigned(sr)
		if err != nil {
			return nil, nil, false
		}
		if r.Version == sd.Parent {
			parent, ours = r, held[i+1:]
			break
		}
	}
	if parent == nil || len(ours) == 0 || len(sd.Theirs) == 0 || bytes.Equal(ours[0].Data, sd.Theirs[0].Data) {
		return parent, ours, false
	}
	if _, err := network.Advance(parent, sd.Theirs); err != nil {
		return parent, ours, false
	}
	// The winning side is taken, or waits for the relays (takeRoster), and
	// the other takes this one's: no split.
	_, theirs := network.Fork(parent, ours, sd.Theirs[0])
	_, mine := network.Fork(parent, sd.Theirs, ours[0])
	return parent, ours, theirs != nil && mine != nil
}

// heals reports why a version the recovery code key signs at the height of
// the split wouldn't be taken by both, nil when it would.
func (sd splitSide) heals(held []network.SignedRoster) error {
	parent, ours, open := sd.against(held)
	if !open {
		return errNoSplit
	}
	if network.CheckDrop(parent, ours) != nil || network.CheckDrop(parent, sd.Theirs) != nil {
		return errCodeUsed
	}
	return nil
}

// where is the version to sign with the recovery code so that it wins over
// every side it can: the one the first of them parted after. It is nil, with
// the reason, when there is none.
func (sp *splitKept) where(held []network.SignedRoster) (*network.Roster, error) {
	var at *network.Roster
	why := errNoSplit
	for _, sd := range sp.Sides {
		err := sd.heals(held)
		if err != nil {
			if err != errNoSplit {
				why = err
			}
			continue
		}
		if parent, _, _ := sd.against(held); at == nil || parent.Version < at.Version {
			at = parent
		}
	}
	if at != nil {
		return at, nil
	}
	return nil, why
}

var (
	errNoSplit  = errors.New("the network didn't go two ways")
	errCodeUsed = errors.New("the recovery sheet was used on one side since the two parted, so it can't settle them any more: " +
		"have the computers of the side you give up leave the network, and join again")
	// ErrSplitChanged says the network isn't as it was shown.
	ErrSplitChanged = errors.New("the network changed since you looked, and using the sheet undoes some of that. See what it is now, and then try again")
	errOtherCode    = errors.New("that recovery code is not the one the network had when it went two ways")
)

// Split is what the other sides did of a roster that went two ways, or
// more, as long as it is so; false when none was seen. It names everybody any
// of them took off or let in, whatever they handed over since.
func (m *Member) Split() (SplitSide, bool) {
	sp := m.readHubs().Split
	if sp == nil {
		return SplitSide{}, false
	}
	held, err := m.Store.Rosters(0)
	if err != nil || len(held) == 0 {
		return SplitSide{}, false
	}
	now, err := openSigned(held[len(held)-1])
	if err != nil {
		return SplitSide{}, false
	}
	called := m.called()
	seen, parted := sp.seen(held)
	if !parted && !seen.Unread {
		return SplitSide{}, false
	}
	out := SplitSide{More: seen.More, Unread: seen.Unread, Shown: seen.String()}
	if !parted {
		out.Key = "unread " + string(now.RecoveryKey)
		return out, true
	}
	first := sp.Sides[slices.IndexFunc(sp.Sides, func(sd splitSide) bool { _, _, open := sd.against(held); return open })]
	parent, _, _ := first.against(held)
	_, herr := sp.where(held)
	out.Heals, out.Key = herr == nil, string(parent.Hash())+string(first.Theirs[0].Signer)
	for _, d := range parent.Devices {
		if len(d.Admin) > 0 && bytes.Equal(d.Admin, first.Theirs[0].Signer) {
			_, in := now.Device(d.ID)
			out.By, out.Left = called(d.ID), !in
		}
	}
	for _, id := range seen.Removed {
		if _, here := now.Device(id); here {
			out.Removed = append(out.Removed, called(id))
		}
	}
	for _, id := range seen.Added {
		if _, here := now.Device(id); !here {
			out.Added = append(out.Added, called(id))
		}
	}
	for _, id := range seen.OursRemoved {
		if _, here := now.Device(id); !here {
			out.OursRemoved = append(out.OursRemoved, called(id))
		}
	}
	for _, id := range seen.OursAdded {
		if _, here := now.Device(id); here {
			out.OursAdded = append(out.OursAdded, called(id))
		}
	}
	return out, true
}

// called is what a person calls a kakel, by its ID.
func (m *Member) called() func(id string) string {
	names := m.Names()
	return func(id string) string {
		if n := names[id]; n != "" {
			return n
		}
		return "kakel " + shortID(id)
	}
}

// splitSeen is whom a split's sides took off and let in, by ID, as it is
// shown before the recovery sheet signs: what is signed has to be for this.
// Each list only grows, and has an end. So somebody who hands over one way
// after another can't have it change for ever under the user's eyes.
type splitSeen struct {
	Removed     []string `json:"r,omitempty"`
	Added       []string `json:"a,omitempty"`
	OursRemoved []string `json:"or,omitempty"`
	OursAdded   []string `json:"oa,omitempty"`
	More        bool     `json:"m,omitzero"`
	Unread      bool     `json:"u,omitzero"`
}

func (s splitSeen) String() string { b, _ := json.Marshal(s); return string(b) }

// covers reports whether who saw shown, a splitSeen as a string, saw all
// that is in s.
func (s splitSeen) covers(shown string) bool {
	var was splitSeen
	if shown != "" && json.Unmarshal([]byte(shown), &was) != nil {
		return false
	}
	in := func(now, was []string) bool {
		return !slices.ContainsFunc(now, func(id string) bool { return !slices.Contains(was, id) })
	}
	return in(s.Removed, was.Removed) && in(s.Added, was.Added) && in(s.OursRemoved, was.OursRemoved) && in(s.OursAdded, was.OursAdded) &&
		(!s.More || was.More) && (!s.Unread || was.Unread)
}

// seen is what to show of sp for a kakel that holds held, and whether the
// roster went two ways still, as far as its sides can be read.
func (sp *splitKept) seen(held []network.SignedRoster) (out splitSeen, parted bool) {
	out.Unread = sp.unread(held)
	var low *network.Roster
	var ours []network.SignedRoster
	for _, sd := range sp.Sides {
		parent, after, open := sd.against(held)
		if !open {
			continue
		}
		out.More = out.More || sd.More || sd.Short
		if low == nil || parent.Version < low.Version {
			low, ours = parent, after
		}
	}
	if low == nil {
		return out, false
	}
	var mine splitKept
	mine.lists(low, ours)
	out.Removed, out.Added, out.More = sp.Removed, sp.Added, out.More || sp.More || mine.More
	out.OursRemoved, out.OursAdded = mine.Removed, mine.Added
	return out, true
}

// but is s without what only the keys did, on any side of sp.
func (s splitSeen) but(sp *splitKept, keys func(key []byte) bool) splitSeen {
	only := func(id string) bool {
		return len(sp.Who[id]) > 0 && !slices.ContainsFunc(sp.Who[id], func(k []byte) bool { return !keys(k) })
	}
	s.Removed = slices.DeleteFunc(slices.Clone(s.Removed), only)
	s.Added = slices.DeleteFunc(slices.Clone(s.Added), only)
	if len(sp.Sides) < mostSides && only("") {
		s.More = slices.ContainsFunc(sp.Sides, func(sd splitSide) bool { return sd.More || sd.Short })
	}
	return s
}

// HealSplit settles a split for this kakel's side with the recovery code,
// which is replaced as by TakeOverHub: what this side holds is signed
// again, where the two parted. The other side takes it as it hears of it,
// and what it changed since is gone. shown is the split the user saw
// (SplitSide.Shown): ErrSplitChanged says it is another by now, and nothing
// was signed.
func (m *Member) HealSplit(ctx context.Context, code network.RecoveryCode, shown string) error {
	return m.TakeOverHub(ctx, TakeOverHub{Code: &code, Shown: shown})
}
