package netmember

import (
	"context"
	"errors"
	"fmt"
	"maps"

	"github.com/marrasen/kakel/network"
	"github.com/marrasen/kakel/relay"
)

// A head says which revision of each record its writer wrote last, so a
// relay that serves an older one, or leaves one out, is found out. A relay
// must then hold what its heads name: else every kakel that reads it takes it
// for hiding a record it only refused.
//
// So no head goes to a relay that lacks something the head names, as far as
// this kakel knows (lacks). Another kakel's head waits until the relay has it
// all. Of this kakel's own there are two kinds:
//
//   - Its head, which names everything it wrote that some relay took. It is
//     kept, and goes to every relay that holds what it names.
//   - A head for one relay alone, which names what that relay holds. It goes
//     to a relay that refused something, so whoever reads only that one is
//     still told when it hides or rolls back any of the others, or a
//     deletion. It is not kept here.
//
// The second names less, so it must never take the place of the first where
// a kakel holds that: a head replaces one with a lower Seq. Its Seq lies
// between that of the head the relay holds and that of this kakel's head,
// and headStep leaves the room. Once the relay has taken what it refused, this
// kakel's head goes there, and takes its place.

// headStep is how far apart the Seqs of this kakel's heads are, at least.
const headStep = 1000

// nextSeq is the Seq of this kakel's next head, when last is the highest it
// knows of. It goes by the clock, so no two heads get the same one, even after
// a push whose answer was lost and a restart: a kakel that held the one would
// never take the other, and blame a relay for what that one names.
func nextSeq(last uint64) uint64 {
	last += headStep
	if now := uint64(max(Now().UnixMilli(), 0)); now < network.MaxRevision/2/headStep {
		last = max(last, now*headStep)
	}
	return last
}

// heading is a head, signed.
type heading struct {
	signed network.SignedHead
	head   network.Head
	// here says it is for the relay synced with alone.
	here bool
}

// sendingOf are the revisions of the records in part, by ID.
func sendingOf(part []relay.PushedRecord) map[string]uint64 {
	out := make(map[string]uint64, len(part))
	for _, pr := range part {
		out[pr.Sealed.ID] = pr.Sealed.Revision
	}
	return out
}

// sawHead notes that the relay synced with holds the head h.
func (s *syncer) sawHead(h network.Head) {
	if h.Seq < s.relayHeads[h.Writer] {
		return
	}
	s.relayHeads[h.Writer] = h.Seq
	if h.Writer != s.m.Info.Device {
		return
	}
	s.relayOwn = h.Revisions
	if s.m.headAt == nil {
		s.m.headAt = map[string]uint64{}
	}
	s.m.headAt[s.c.Addr] = h.Seq
}

// lacks reports whether the relay synced with is known not to hold the
// record id at rev or later, once it has taken those sending, and the
// revision it does hold then, 0 for none.
func (s *syncer) lacks(id string, rev uint64, sending map[string]uint64) (holds uint64, lacks bool) {
	if r, ok := sending[id]; ok {
		return r, r < rev
	}
	if sl, ok := s.relayHas[id]; ok {
		return sl.Revision, sl.Revision < rev
	}
	if s.full {
		return 0, true
	}
	if a, ok := s.m.aside[s.c.Addr][id]; ok {
		return a.base, a.base < rev
	}
	if r, ok := s.left[id]; ok {
		return r, r < rev
	}
	return rev, false
}

// canName reports whether the relay may be given h, with those sending.
func (s *syncer) canName(h network.Head, sending map[string]uint64) bool {
	for id, rev := range h.Revisions {
		if _, no := s.lacks(id, rev, sending); no {
			return false
		}
	}
	return true
}

// nextHead signs this kakel's next head, to go up with a push of the
// records sending: the revisions of the records it wrote last that the
// relay will hold once it takes the push (ownRevisions). It is for that
// relay alone when the relay lacks something this kakel's head names. It is
// nil when there can't be one now.
func (s *syncer) nextHead(sending map[string]uint64) (*heading, error) {
	me := s.m.Info.Device
	revs, here, err := s.namesHere(sending)
	if err != nil {
		return nil, err
	}
	at, known := s.relayHeads[me]
	if !known {
		at, known = s.m.headAt[s.c.Addr]
	}
	own := s.heads[me].Seq
	if !here {
		return s.sign(network.Head{Writer: me, Seq: nextSeq(max(own, at)), Revisions: revs}, false)
	}
	if !known && !s.full {
		// A head with a Seq the relay is past would do nothing.
		return nil, nil
	}
	seq := at + 1
	if seq >= own {
		if !s.canName(s.heads[me], sending) {
			// After headStep heads for this relay alone. A later one would
			// take the place of this kakel's, which names more.
			return nil, nil
		}
		// No room below this kakel's head: the next one is signed first. It
		// names nothing of those sending, which the relay may yet refuse.
		all, err := s.ownRevisions(nil)
		if err != nil {
			return nil, err
		}
		seq = max(own, at) + 1
		next, err := s.sign(network.Head{Writer: me, Seq: nextSeq(max(own, at)), Revisions: all}, false)
		if err != nil {
			return nil, err
		}
		if err := s.keepHead(next); err != nil {
			return nil, err
		}
	}
	return s.sign(network.Head{Writer: me, Seq: seq, Revisions: revs}, true)
}

func (s *syncer) sign(h network.Head, here bool) (*heading, error) {
	sh, err := network.SignHead(s.r.Network, h, s.m.Keys.Device)
	if err != nil {
		return nil, err
	}
	return &heading{signed: sh, head: h, here: here}, nil
}

// keepHead keeps h, this kakel's, as the head held.
func (s *syncer) keepHead(h *heading) error {
	if err := s.m.Store.PutHead(h.signed); err != nil && !errors.Is(err, network.ErrHeadOld) {
		return err
	}
	_ = s.heads.Add(h.head)
	return nil
}

// disown signs this kakel's next head, once a copy it gave way to is at a lower
// revision than its head names: several edits of one record here lost to one
// made later elsewhere. By the old head every relay offering that copy would
// be behind.
func (s *syncer) disown() error {
	if !s.disowned {
		return nil
	}
	s.disowned = false
	me := s.m.Info.Device
	revs, err := s.ownRevisions(nil)
	if err != nil {
		return err
	}
	h, err := s.sign(network.Head{Writer: me, Seq: nextSeq(max(s.heads[me].Seq, s.relayHeads[me])), Revisions: revs}, false)
	if err != nil {
		return err
	}
	return s.keepHead(h)
}

// namesHere is what a head of this kakel's may name on the relay synced with
// once it has taken those sending, and whether that is less than this
// kakel's head would name.
func (s *syncer) namesHere(sending map[string]uint64) (revs map[string]uint64, less bool, err error) {
	if revs, err = s.ownRevisions(sending); err != nil {
		return nil, false, err
	}
	for id, rev := range maps.Clone(revs) {
		holds, no := s.lacks(id, rev, sending)
		if !no {
			continue
		}
		less = true
		if revs[id] = holds; holds == 0 {
			delete(revs, id)
		}
	}
	return revs, less, nil
}

// ownRevisions are the revisions of the records this kakel wrote last
// that the relay holds, once it has taken those sending. A record still
// waiting for it or set aside, and not in sending, is named as this
// kakel's head held names it, if at all: the copy held of it may yet lose
// a clash and give way, and a head naming it would then name more than any
// relay holds.
func (s *syncer) ownRevisions(sending map[string]uint64) (map[string]uint64, error) {
	me := s.m.Info.Device
	recs, err := s.m.Store.Records()
	if err != nil {
		return nil, err
	}
	out, err := s.m.Store.OutboxFor(s.c.Addr)
	if err != nil {
		return nil, err
	}
	waiting := map[string]bool{}
	for _, sl := range out {
		waiting[sl.ID] = true
	}
	for id := range s.m.aside[s.c.Addr] {
		waiting[id] = true
	}
	prev := s.heads[me].Revisions
	revs := map[string]uint64{}
	for _, sl := range recs {
		rev, sent := sending[sl.ID]
		if waiting[sl.ID] && !(sent && rev == sl.Revision) {
			if rev, ok := prev[sl.ID]; ok {
				revs[sl.ID] = rev
			}
			continue
		}
		if s.writer(sl) == me {
			revs[sl.ID] = sl.Revision
		}
	}
	return revs, nil
}

// pushHead sends this kakel's next head on its own, when the relay took
// records with none (owed).
func (s *syncer) pushHead(ctx context.Context) error {
	h, err := s.nextHead(nil)
	if err != nil || h == nil {
		return err
	}
	if err := pushRecords(s.c, ctx, relay.RecordPush{Heads: []network.SignedHead{h.signed}}); err != nil {
		if s.blames(err) == blamesRelay {
			return fmt.Errorf("the relay at %s didn't take this kakel's head: %w", s.c.Addr, err)
		}
		s.rep.Problems = append(s.rep.Problems, fmt.Sprintf("The relay at %s didn't take this kakel's head: %v.", s.c.Addr, err))
		return nil
	}
	s.headWent(h)
	return nil
}

// headWent notes that the relay took this kakel's head h, and keeps it,
// unless it is for that relay alone. Only now: a head the relay turned away
// names nothing it holds.
func (s *syncer) headWent(h *heading) {
	s.owed = false
	s.sawHead(h.head)
	if h.here {
		return
	}
	if err := s.keepHead(h); err != nil {
		s.rep.Problems = append(s.rep.Problems, fmt.Sprintf("Couldn't keep this kakel's head: %v.", err))
	}
}

// nameOwn sends this kakel's head, at the end of a full sync, when the one
// the relay holds names less than it may: the relay was given records with
// none, or it has taken what it refused before, or a sync was cut off after
// the records went up and before the head did.
func (s *syncer) nameOwn(ctx context.Context) error {
	revs, _, err := s.namesHere(nil)
	if err != nil {
		return err
	}
	for id, rev := range revs {
		if rev > s.relayOwn[id] {
			return s.pushHead(ctx)
		}
	}
	return nil
}
