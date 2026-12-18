package netmember

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/hex"
	"errors"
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

// mostSplit is how many of the other side's versions are kept. Beyond it
// the list of what the other side did isn't whole, and says so
// (SplitSide.More).
const mostSplit = 256

// splitKept is the other side of a split: the versions after the one with
// the number Parent, which both sides hold.
type splitKept struct {
	Parent uint64                 `json:"parent"`
	Theirs []network.SignedRoster `json:"theirs"`
	// More says the other side has versions after these.
	More bool `json:"more,omitzero"`
}

// with is sp with what rs, the other side's versions after the parting,
// adds: of two that go the same way the longer is kept, as a kakel that is
// behind hands over a shorter one. Where they part again, rs is kept.
func (sp *splitKept) with(rs splitKept) splitKept {
	if sp == nil || sp.Parent != rs.Parent {
		return rs
	}
	n := min(len(sp.Theirs), len(rs.Theirs))
	if n > 0 && bytes.Equal(sp.Theirs[n-1].Data, rs.Theirs[n-1].Data) && len(sp.Theirs) >= len(rs.Theirs) {
		more := sp.More || rs.More
		rs = *sp
		rs.More = more
	}
	return rs
}

// cut keeps the first mostSplit of the other side's versions.
func (sp *splitKept) cut() {
	if len(sp.Theirs) > mostSplit {
		sp.Theirs, sp.More = sp.Theirs[:mostSplit], true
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
	var sp splitKept
	if k := partedAt(held, rs); k >= 0 {
		parent, perr := openSigned(held[k])
		if perr != nil {
			return
		}
		i := slices.IndexFunc(rs, func(sr network.SignedRoster) bool { return bytes.Equal(sr.Data, held[k].Data) })
		sp = splitKept{Parent: parent.Version, Theirs: rs[i+1:]}
	} else if was := m.readHubs().Split; was != nil && !was.More {
		// Far ahead, the other side hands over only its newest: they go on
		// from what is known of it.
		k := partedAt(was.Theirs, rs)
		if k < 0 {
			return
		}
		i := slices.IndexFunc(rs, func(sr network.SignedRoster) bool { return bytes.Equal(sr.Data, was.Theirs[k].Data) })
		sp = splitKept{Parent: was.Parent, Theirs: slices.Concat(was.Theirs[:k+1], rs[i+1:])}
	} else {
		return
	}
	sp.cut()
	if _, _, open := sp.against(held); !open {
		return
	}
	if err := m.changeHubs(func(kept *hubsKept) bool {
		sp = kept.Split.with(sp)
		if was := kept.Split; was != nil && len(was.Theirs) == len(sp.Theirs) && was.More == sp.More &&
			bytes.Equal(was.Theirs[len(was.Theirs)-1].Data, sp.Theirs[len(sp.Theirs)-1].Data) {
			return false
		}
		kept.Split = &sp
		return true
	}); err != nil {
		log.Printf("network: keep that the roster went two ways: %v", err)
	}
}

// against holds sp against the chain held: the version both hold, and the
// versions held after it. open says that neither side wins by itself, with
// the other side checked along its own chain.
func (sp *splitKept) against(held []network.SignedRoster) (parent *network.Roster, ours []network.SignedRoster, open bool) {
	for i, sr := range held {
		r, err := openSigned(sr)
		if err != nil {
			return nil, nil, false
		}
		if r.Version == sp.Parent {
			parent, ours = r, held[i+1:]
			break
		}
	}
	if parent == nil || len(ours) == 0 || len(sp.Theirs) == 0 || bytes.Equal(ours[0].Data, sp.Theirs[0].Data) {
		return parent, ours, false
	}
	if _, err := network.Advance(parent, sp.Theirs); err != nil {
		return parent, ours, false
	}
	// The winning side is taken, or waits for the relays (takeRoster), and
	// the other takes this one's: no split.
	_, theirs := network.Fork(parent, ours, sp.Theirs[0])
	_, mine := network.Fork(parent, sp.Theirs, ours[0])
	return parent, ours, theirs != nil && mine != nil
}

// heals reports why a version the recovery code key signs at the height of
// the split wouldn't be taken on both sides, nil when it would.
func (sp *splitKept) heals(parent *network.Roster, ours []network.SignedRoster) error {
	if err := network.CheckDrop(parent, ours); err != nil {
		return errCodeUsed
	}
	if err := network.CheckDrop(parent, sp.Theirs); err != nil {
		return errCodeUsed
	}
	return nil
}

var (
	errNoSplit  = errors.New("the network didn't go two ways")
	errCodeUsed = errors.New("the recovery sheet was used on one side since the two parted, so it can't settle them any more: " +
		"have the computers of the side you give up leave the network, and join again")
	// ErrSplitChanged says the two sides aren't as they were shown.
	ErrSplitChanged = errors.New("the two sides of the network changed since you looked. Using the sheet undoes what the other side changed: see above what that is, and then try again")
	errOtherCode    = errors.New("that recovery code is not the one the network had when it went two ways")
)

// Split is the other side of a roster that went two ways, as long as it is
// so; false when none was seen.
func (m *Member) Split() (SplitSide, bool) {
	sp := m.readHubs().Split
	if sp == nil {
		return SplitSide{}, false
	}
	held, err := m.Store.Rosters(0)
	if err != nil {
		return SplitSide{}, false
	}
	parent, ours, open := sp.against(held)
	if !open {
		return SplitSide{}, false
	}
	now, err := openSigned(ours[len(ours)-1])
	if err != nil {
		return SplitSide{}, false
	}
	last, err := openSigned(sp.Theirs[len(sp.Theirs)-1])
	if err != nil {
		return SplitSide{}, false
	}
	names := m.Names()
	called := func(id string) string {
		if n := names[id]; n != "" {
			return n
		}
		return "kakel " + shortID(id)
	}
	out := SplitSide{Heals: sp.heals(parent, ours) == nil, More: sp.More, Shown: sp.shown(ours), Key: string(parent.Hash()) + string(sp.Theirs[0].Signer)}
	for _, d := range parent.Devices {
		if len(d.Admin) > 0 && bytes.Equal(d.Admin, sp.Theirs[0].Signer) {
			_, in := now.Device(d.ID)
			out.By, out.Left = called(d.ID), !in
		}
		_, there := last.Device(d.ID)
		if _, here := now.Device(d.ID); here && !there {
			out.Removed = append(out.Removed, called(d.ID))
		}
	}
	for _, d := range last.Devices {
		_, before := parent.Device(d.ID)
		if _, here := now.Device(d.ID); !before && !here {
			out.Added = append(out.Added, called(d.ID))
		}
	}
	return out, true
}

// shown stands for what sp holds and ours, this side's versions.
func (sp *splitKept) shown(ours []network.SignedRoster) string {
	h := sha256.New()
	for _, sr := range [][]byte{ours[len(ours)-1].Data, sp.Theirs[len(sp.Theirs)-1].Data} {
		sum := sha256.Sum256(sr)
		h.Write(sum[:])
	}
	if sp.More {
		h.Write([]byte{1})
	}
	return hex.EncodeToString(h.Sum(nil))
}

// splitParent is the version a split parted after, for one signed with the
// recovery code's key code to follow it and win on both sides, and what the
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
	parent, ours, open := sp.against(held)
	if !open {
		return nil, "", errNoSplit
	}
	if err := sp.heals(parent, ours); err != nil {
		return nil, "", err
	}
	if !parent.IsRecoveryKey(code) {
		return nil, "", errOtherCode
	}
	return parent, sp.shown(ours), nil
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
