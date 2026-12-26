//go:build !js

package relay

import (
	"bytes"
	"cmp"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"path/filepath"
	"slices"
	"time"

	"github.com/marrasen/kakel/network"
)

// The recovery sheet signs on top of the newest version, so that everybody
// follows it as they follow any. Somebody with a stolen admin key could push a
// version a moment before each time, and be first for ever. So who proves to
// have the recovery code, by its key, may ask the relay to hold other pushes
// back while they read what it holds and sign on top of it. They wait then,
// and go on after. Nobody else can ask, and it ends by itself.

// holdFor is how long other pushes wait after the sheet's user read the
// roster, when nothing is signed.
const holdFor = 5 * time.Second

// holdMost is how long one push waits in all, as the sheet's user may read
// again, before it is told to come back.
const holdMost = 20 * time.Second

// mostHeldPer is how many pushes of one key wait at once.
const mostHeldPer = 4

// pushHold is a hold under way.
type pushHold struct {
	until time.Time
	// over is closed when it ends early, as what the sheet signed is taken.
	over chan struct{}
}

// holdLocked has the pushes of others wait, or wait longer.
func (s *NetworkServer) holdLocked(now time.Time) {
	if s.hold == nil || !now.Before(s.hold.until) {
		s.hold = &pushHold{over: make(chan struct{})}
	}
	s.hold.until = now.Add(holdFor)
}

// heldLocked reports whether what c pushes is to wait.
func (s *NetworkServer) heldLocked(c caller) bool {
	return !c.recovery && s.hold != nil && time.Now().Before(s.hold.until)
}

// heldWords tells who pushes that the sheet's user signs now.
const heldWords = "the recovery sheet is being used; try again in a moment"

// holdEndsLocked lets the pushes waiting go on.
func (s *NetworkServer) holdEndsLocked() {
	if s.hold != nil {
		close(s.hold.over)
		s.hold = nil
	}
}

// pushes reports whether a request to door changes the roster.
func pushes(door, method string) bool {
	return door == netRoster && method == http.MethodPut || (door == netMove || door == netTold) && method == http.MethodPost
}

// waitHold has c, about to push, wait while the sheet's user signs. It answers
// and returns false when that takes too long, or c has enough waiting.
func (s *NetworkServer) waitHold(w http.ResponseWriter, r *http.Request, c caller) bool {
	if c.recovery {
		return true
	}
	who := hex.EncodeToString(c.key)
	most := time.Now().Add(holdMost)
	counted := false
	defer func() {
		if counted {
			s.mu.Lock()
			if s.heldBy[who]--; s.heldBy[who] <= 0 {
				delete(s.heldBy, who)
			}
			s.mu.Unlock()
		}
	}()
	for {
		now := time.Now()
		s.mu.Lock()
		h := s.hold
		if h == nil || !now.Before(h.until) {
			s.mu.Unlock()
			return true
		}
		newest := s.rosters.newest().Version
		if !counted && s.heldBy[who] >= mostHeldPer || !now.Before(most) {
			s.mu.Unlock()
			answerJSON(w, http.StatusServiceUnavailable, NetRefused{Why: heldWords, Newest: newest})
			return false
		}
		if !counted {
			counted = true
			if s.heldBy == nil {
				s.heldBy = map[string]int{}
			}
			s.heldBy[who]++
		}
		until := h.until
		s.mu.Unlock()
		t := time.NewTimer(time.Until(until))
		select {
		case <-h.over:
		case <-t.C:
		case <-r.Context().Done():
			t.Stop()
			return false
		}
		t.Stop()
	}
}

// leftOut is a device that only versions the relay holds no more listed: a
// fork that the recovery code won dropped them, or there was no room for them.
// Its key may still ask why it isn't let in, and learns it from the version By,
// which the code signed, 0 when there is none to show.
type leftOut struct {
	Device string `json:"device"`
	By     uint64 `json:"by,omitzero"`
	// From is the computer that let it in, or let that one in, as far back as
	// the versions dropped went: "" when it was there from the start, and
	// looseKey when the version was signed with a key of no computer.
	From string `json:"from,omitzero"`
}

const looseKey = "-"

// mostLeftOut is how many of them are kept. Each takes some 110 bytes of
// roster.json, which always has room for them beside the sheet's version.
const mostLeftOut = 8192

// leaveOut notes the devices of gone, versions that go, that rs lists nowhere,
// and takes those off that the newest lists again. signed are the same
// versions, and before the one before them, nil for none.
//
// Past mostLeftOut, not all are kept. A stolen computer may have let in
// thousands that don't exist, so one is kept in turn of each that let some in:
// the user's own are few, and all stay.
func (rs *rosters) leaveOut(before *network.Roster, gone []*network.Roster, signed []network.SignedRoster) {
	newest := rs.newest()
	rs.left = slices.DeleteFunc(slices.Clone(rs.left), func(l leftOut) bool { _, in := newest.Device(l.Device); return in })
	if len(gone) == 0 {
		return
	}
	known := map[string]bool{}
	for _, l := range rs.left {
		known[l.Device] = true
	}
	for _, r := range rs.opened {
		for _, d := range r.Devices {
			known[d.ID] = true
		}
	}
	by := uint64(0)
	for i, r := range rs.opened {
		// The first the code signed after them: their own newest version names
		// the key it is signed with.
		if i > 0 && r.Version > gone[0].Version-1 && rs.opened[i-1].IsRecoveryKey(rs.signed[i].Signer) {
			by = r.Version
			break
		}
	}
	left := rs.left
	from := map[string]string{}
	for i, r := range gone {
		who := ""
		if before != nil && !before.IsRecoveryKey(signed[i].Signer) {
			who = looseKey
			if at := slices.IndexFunc(before.Devices, func(d network.Device) bool { return bytes.Equal(d.Admin, signed[i].Signer) }); at >= 0 {
				who = cmp.Or(from[before.Devices[at].ID], before.Devices[at].ID)
			}
		}
		was := map[string]bool{}
		if before != nil {
			for _, d := range before.Devices {
				was[d.ID] = true
			}
		}
		for _, d := range r.Devices {
			if _, seen := from[d.ID]; seen || was[d.ID] {
				continue
			}
			from[d.ID] = who
			if !known[d.ID] {
				left = append(left, leftOut{Device: d.ID, By: by, From: who})
			}
		}
		before = r
	}
	if before != nil && len(left) > len(rs.left) {
		rs.dropped = keptRun(before.Version, gone, signed, left[len(rs.left):])
	}
	rs.left = inTurn(left, mostLeftOut)
}

// droppedRun is the run of versions that the last fork the code won dropped,
// from the one after After, as far as one that let in a device left out. A
// kakel that one of them let in, and that never heard so, checks with them
// that it was let in (letInProof).
type droppedRun struct {
	After   uint64                 `json:"after"`
	Rosters []network.SignedRoster `json:"rosters"`
}

// mostDropped is how many bytes of versions a droppedRun keeps, from its start.
const mostDropped = 1 << 20

// keptRun is the droppedRun of gone, which followed version after, up to the
// last that lets in one of left, nil when it comes to more than mostDropped.
func keptRun(after uint64, gone []*network.Roster, signed []network.SignedRoster, left []leftOut) *droppedRun {
	// Looked up, not searched: there can be thousands of both.
	out := make(map[string]bool, len(left))
	for _, l := range left {
		out[l.Device] = true
	}
	end := 0
	for i, r := range gone {
		if slices.ContainsFunc(r.Devices, func(d network.Device) bool { return out[d.ID] }) {
			end = i + 1
		}
	}
	size := 0
	for _, sr := range signed[:end] {
		if size += len(sr.Data) + len(sr.Sig) + len(sr.Signer); size > mostDropped {
			return nil
		}
	}
	if end == 0 {
		return nil
	}
	return &droppedRun{After: after, Rosters: slices.Clone(signed[:end])}
}

// inTurn is left, at most most of them: one of each From in turn.
func inTurn(left []leftOut, most int) []leftOut {
	if len(left) <= most {
		return left
	}
	type place struct {
		at  int
		one leftOut
	}
	nth, places := map[string]int{}, make([]place, len(left))
	for i, l := range left {
		places[i] = place{nth[l.From], l}
		nth[l.From]++
	}
	slices.SortStableFunc(places, func(a, b place) int { return cmp.Compare(a.at, b.at) })
	out := make([]leftOut, most)
	for i := range out {
		out[i] = places[i].one
	}
	return out
}

// leftOutProof is the version that says why the device id isn't let in, as
// leaveOut noted it.
func (rs *rosters) leftOutProof(id string) (proof []network.SignedRoster, left bool) {
	i := slices.IndexFunc(rs.left, func(l leftOut) bool { return l.Device == id })
	if i < 0 {
		return nil, false
	}
	if at := rs.at(rs.left[i].By); at >= 0 {
		return []network.SignedRoster{rs.signed[at]}, true
	}
	return nil, true
}

// letInProof is, for the device id that only a version dropped since let in,
// what proves to one that holds version held that it was let in and left out:
// the versions after held up to the one the code signed, and the run dropped up
// to the first that lists it. Nil when the relay holds no such run or not
// held, or they come to more than mostProofFrom.
func (rs *rosters) letInProof(id string, held uint64) []network.SignedRoster {
	i := slices.IndexFunc(rs.left, func(l leftOut) bool { return l.Device == id })
	d := rs.dropped
	if i < 0 || d == nil || d.After < held {
		return nil
	}
	k, by := rs.at(held), rs.at(rs.left[i].By)
	if k < 0 || by <= k {
		return nil
	}
	lets := slices.IndexFunc(d.Rosters, func(sr network.SignedRoster) bool {
		sum := sha256.Sum256(sr.Data)
		r, err := network.Trust(sr, sum[:])
		if err != nil {
			return false
		}
		_, in := r.Device(id)
		return in
	})
	if lets < 0 {
		return nil
	}
	proof := append(slices.Clone(rs.signed[k+1:by+1]), d.Rosters[:lets+1]...)
	if proofSize(proof) > mostProofFrom {
		return nil
	}
	return proof
}

// proofSize is about how many bytes proof comes to.
func proofSize(proof []network.SignedRoster) int {
	size := 0
	for _, sr := range proof {
		size += len(sr.Data) + len(sr.Sig) + len(sr.Signer)
	}
	return size
}

// mostTold is how many devices told are kept, the newest.
const mostTold = 256

// told notes that the device id read the proof that it was removed.
func (s *NetworkServer) told(id string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	rs := s.rosters
	if rs.newest() == nil || slices.Contains(rs.told, id) {
		return
	}
	next := *rs
	next.told = append(slices.Clone(rs.told), id)
	next.told = next.told[max(0, len(next.told)-mostTold):]
	body, err := next.encode()
	if err == nil {
		err = writeWhole(filepath.Join(s.dir, RosterFile), body)
	}
	if err != nil {
		s.logf("hub: keep that %s was told of its removal: %v", network.IDPrefix(id), err)
		return
	}
	next.size = len(body)
	s.rosters = &next
}
