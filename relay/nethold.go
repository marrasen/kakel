//go:build !js

package relay

import (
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
			answerJSON(w, http.StatusServiceUnavailable, NetRefused{Why: "the recovery sheet is being used; try again in a moment", Newest: newest})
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
}

// mostLeftOut is how many of them are kept. Past it the first ones stay: who
// floods the relay pushes nobody off the list.
const mostLeftOut = 4096

// leaveOut notes the devices of gone, versions that go, that rs lists nowhere,
// and takes those off that the newest lists again.
func (rs *rosters) leaveOut(gone []*network.Roster) {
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
	for _, r := range gone {
		for _, d := range r.Devices {
			if !known[d.ID] && len(rs.left) < mostLeftOut {
				known[d.ID] = true
				rs.left = append(rs.left, leftOut{Device: d.ID, By: by})
			}
		}
	}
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
		s.logf("network relay: keep that %s was told of its removal: %v", network.IDPrefix(id), err)
		return
	}
	next.size = len(body)
	s.rosters = &next
}
