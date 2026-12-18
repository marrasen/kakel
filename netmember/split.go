package netmember

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"log"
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
	// More says that the lists, or the sides, aren't whole.
	More bool `json:"more,omitzero"`
}

// splitSide is one other side: the versions after the one with the number
// Parent, which this kakel holds too.
type splitSide struct {
	Parent uint64                 `json:"parent"`
	Theirs []network.SignedRoster `json:"theirs"`
	// More says the side has versions after these.
	More bool `json:"more,omitzero"`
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
		*sp = splitKept{}
	}
	was, sides := *sp, len(sp.Sides)
	sp.lists(parent, sd)
	sd.cut()
	for i, x := range sp.Sides {
		if long, same := x.goesOn(sd); same {
			grew := len(long.Theirs) != len(x.Theirs) || long.More != x.More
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
	return sp.More == was.More && slices.Equal(sp.Removed, was.Removed) && slices.Equal(sp.Added, was.Added)
}

// lists adds whom the versions of sd, after parent, took off and let in.
func (sp *splitKept) lists(parent *network.Roster, sd splitSide) {
	removed, added := slices.Clone(sp.Removed), slices.Clone(sp.Added)
	for _, sr := range sd.Theirs {
		r, err := openSigned(sr)
		if err != nil {
			return
		}
		for _, d := range parent.Devices {
			if _, in := r.Device(d.ID); !in && !slices.Contains(removed, d.ID) {
				removed = append(removed, d.ID)
			}
		}
		for _, d := range r.Devices {
			if _, before := parent.Device(d.ID); before || slices.Contains(added, d.ID) {
				continue
			}
			if len(added) >= mostAdded {
				sp.More = true
				continue
			}
			added = append(added, d.ID)
		}
	}
	slices.Sort(removed)
	slices.Sort(added)
	sp.Removed, sp.Added = removed, added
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
	l.lists(parent, sd)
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
	// More says the other side changed more than is listed here.
	More bool
	// Shown stands for all that is said here of the two sides: what is
	// signed to settle them has to be for this (TakeOverHub.Shown).
	Shown string
	// Heals says a version signed with the recovery code settles it, and
	// Key tells one split from another.
	Heals bool
	Key   string
}

// sawOther notes the other side of a split, when err says that one of rs,
// another kakel's versions in order, doesn't follow what this one holds.
func (m *Member) sawOther(rs []network.SignedRoster, err error) {
	if !errors.Is(err, network.ErrRosterFork) && !errors.Is(err, network.ErrDropsCode) && !errors.Is(err, network.ErrRosterGap) {
		return
	}
	held, herr := m.Store.Rosters(0)
	if herr != nil {
		return
	}
	var sds []splitSide
	if k := partedAt(held, rs); k >= 0 {
		parent, perr := openSigned(held[k])
		if perr != nil {
			return
		}
		i := slices.IndexFunc(rs, func(sr network.SignedRoster) bool { return bytes.Equal(sr.Data, held[k].Data) })
		sds = append(sds, splitSide{Parent: parent.Version, Theirs: rs[i+1:]})
	} else if was := m.readHubs().Split; was != nil {
		// Far ahead, a side hands over only its newest: they go on from what
		// is known of it.
		for _, x := range was.Sides {
			if k := partedAt(x.Theirs, rs); k >= 0 && !x.More {
				i := slices.IndexFunc(rs, func(sr network.SignedRoster) bool { return bytes.Equal(sr.Data, x.Theirs[k].Data) })
				sds = append(sds, splitSide{Parent: x.Parent, Theirs: slices.Concat(x.Theirs[:k+1], rs[i+1:])})
			}
		}
	}
	if len(sds) == 0 {
		return
	}
	if err := m.changeHubs(func(kept *hubsKept) bool {
		sp := kept.Split
		if sp == nil {
			sp = &splitKept{}
		}
		grew := false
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
	// ErrSplitChanged says the two sides aren't as they were shown.
	ErrSplitChanged = errors.New("the two sides of the network changed since you looked. Using the sheet undoes what the other side changed: see above what that is, and then try again")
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
	i := slices.IndexFunc(sp.Sides, func(sd splitSide) bool { _, _, open := sd.against(held); return open })
	if i < 0 {
		return SplitSide{}, false
	}
	first := sp.Sides[i]
	parent, _, _ := first.against(held)
	names := m.Names()
	called := func(id string) string {
		if n := names[id]; n != "" {
			return n
		}
		return "kakel " + shortID(id)
	}
	_, herr := sp.where(held)
	out := SplitSide{Heals: herr == nil, More: sp.More || slices.ContainsFunc(sp.Sides, func(sd splitSide) bool { return sd.More }),
		Key: string(parent.Hash()) + string(first.Theirs[0].Signer)}
	for _, d := range parent.Devices {
		if len(d.Admin) > 0 && bytes.Equal(d.Admin, first.Theirs[0].Signer) {
			_, in := now.Device(d.ID)
			out.By, out.Left = called(d.ID), !in
		}
	}
	for _, id := range sp.Removed {
		if _, here := now.Device(id); here {
			out.Removed = append(out.Removed, called(id))
		}
	}
	for _, id := range sp.Added {
		if _, here := now.Device(id); !here {
			out.Added = append(out.Added, called(id))
		}
	}
	out.Shown = sp.shown(held)
	return out, true
}

// shown stands for what is said of sp, and for this side's newest version:
// each of the two lists only grows, and has an end. So somebody who hands
// over one way after another can't have the split change for ever, under the
// user's eyes, and never be settled.
func (sp *splitKept) shown(held []network.SignedRoster) string {
	h := sha256.New()
	sum := sha256.Sum256(held[len(held)-1].Data)
	h.Write(sum[:])
	_, _ = fmt.Fprintf(h, "%q %q %v", sp.Removed, sp.Added, sp.More)
	return hex.EncodeToString(h.Sum(nil))
}

// splitParent is the version a split parted after, for one signed with the
// recovery code's key code to follow it and win on every side, and what the
// split is shown as now (SplitSide.Shown). errNoSplit says there is no
// split, and any other error why it can't be settled so.
func (m *Member) splitParent(code ed25519.PublicKey) (*network.Roster, string, error) {
	sp := m.readHubs().Split
	if sp == nil {
		return nil, "", errNoSplit
	}
	held, err := m.Store.Rosters(0)
	if err != nil {
		return nil, "", err
	}
	parent, err := sp.where(held)
	if err != nil {
		return nil, "", err
	}
	if !parent.IsRecoveryKey(code) {
		return nil, "", errOtherCode
	}
	return parent, sp.shown(held), nil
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
