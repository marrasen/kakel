package netmember

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/marrasen/kakel/network"
	"github.com/marrasen/kakel/relay"
)

// A push is taken whole or not at all. So what goes up is split into parts
// a relay takes, and when it refuses one, the part is halved until the
// record it won't take is alone. That one is set aside, and the rest go.
//
// Only a relay's word on a record sets it aside (blames). A network error,
// a relay that is busy, or one that turns this kakel away says nothing of
// the records: the sync ends, and they go up next time.
//
// What is set aside is only noted in memory. The edit stays in the outbox,
// and the copy in the store. It is tried again when the record or the
// roster changes, when kakel starts again, and every asideEvery.

// mostPart is how many records go up in one push, and partBytes about how
// many bytes: far below what a relay takes (relay.MostPushed and
// relay.MostPushBytes). On a slow line each push is over soon, and what it
// gave stays given if the next is cut off.
const (
	mostPart  = 500
	partBytes = 768 << 10
)

// Inside a relay's limits, whatever they come to be here.
var (
	_ [relay.MostPushed - mostPart]struct{}
	_ [relay.MostPushBytes - partBytes]struct{}
)

// asideEvery is how often a record set aside is tried again.
const asideEvery = time.Hour

// asideLine is how many records set aside one line of the log names.
const asideLine = 50

// aside is a record a relay refused, set aside.
type aside struct {
	// sig is the sealed copy's, or the newest edit's waiting, roster the
	// version held when it was refused, and at the time.
	sig    string
	roster uint64
	at     time.Time
	// why is what the relay said.
	why string
	// edit says an edit in the outbox waits, not a copy to give back.
	edit bool
}

// Aside is how many records the relay at addr refused, which are set aside
// now, and when the first of them is tried again.
func (m *Member) Aside(addr string) (n int, again time.Time) {
	for _, a := range m.aside[addr] {
		if at := a.at.Add(asideEvery); n == 0 || at.Before(again) {
			again = at
		}
		n++
	}
	return n, again
}

// setAside is the note of a record set aside for the relay synced with,
// and whether it is to be left there now: not when the record, whose
// signature is sig, or the roster changed, or it has waited asideEvery.
func (s *syncer) setAside(id, sig string) (leave, noted bool) {
	a, ok := s.m.aside[s.c.Addr][id]
	return ok && a.sig == sig && a.roster == s.r.Version && Now().Sub(a.at) < asideEvery, ok
}

// keepAside forgets the records set aside, of edits or of copies to give
// back, that are not among ids any more.
func (s *syncer) keepAside(edits bool, ids map[string]bool) {
	for id, a := range s.m.aside[s.c.Addr] {
		if a.edit == edits && !ids[id] {
			delete(s.m.aside[s.c.Addr], id)
		}
	}
}

// refusal is a record set aside in this sync, to be logged.
type refusal struct{ what, why string }

// putAside sets pr aside, as the relay synced with refused it with why.
// sig is as setAside's. It is logged once, unless it changed or the relay
// says something else.
func (s *syncer) putAside(pr relay.PushedRecord, sig, why string, edit bool) {
	if s.m.aside == nil {
		s.m.aside = map[string]map[string]aside{}
	}
	if s.m.aside[s.c.Addr] == nil {
		s.m.aside[s.c.Addr] = map[string]aside{}
	}
	id := pr.Sealed.ID
	if was, ok := s.m.aside[s.c.Addr][id]; !ok || was.sig != sig || was.why != why {
		kind := kindWords[pr.Sealed.Kind]
		if kind == "" {
			kind = fmt.Sprintf("the %q record", pr.Sealed.Kind)
		}
		s.refused = append(s.refused, refusal{kind + " " + id, why})
	}
	s.m.aside[s.c.Addr][id] = aside{sig: sig, roster: s.r.Version, at: Now(), why: why, edit: edit}
}

// logAside logs the records set aside in this sync, by kind and ID. They
// go straight to the log, as not every sync's report is read.
func (s *syncer) logAside() {
	by := map[string][]string{}
	var whys []string
	for _, r := range s.refused {
		if by[r.why] == nil {
			whys = append(whys, r.why)
		}
		by[r.why] = append(by[r.why], r.what)
	}
	s.refused = nil
	for _, why := range whys {
		for some := range slices.Chunk(by[why], asideLine) {
			log.Printf("network: the relay at %s didn't take %s (%s). Kept here, and tried again when it changes, when kakel starts again, and every hour",
				s.c.Addr, strings.Join(some, ", "), why)
		}
	}
}

// splitPush cuts up into parts a relay takes. A record larger than a relay
// takes goes in a part of its own, so its refusal holds up no other.
func splitPush(up []relay.PushedRecord) (parts [][]relay.PushedRecord) {
	from, size := 0, 0
	cut := func(to int) {
		if to > from {
			parts = append(parts, up[from:to])
		}
		from, size = to, 0
	}
	for i, pr := range up {
		n := pr.Size()
		large := len(pr.Sealed.Box) > relay.MostRecordBytes
		if large || i-from >= mostPart || size+n > partBytes {
			cut(i)
		}
		size += n
		if large {
			cut(i + 1)
		}
	}
	cut(len(up))
	return parts
}

// blame is what a push that failed says.
type blame int

const (
	// blamesRelay: the relay, the line or this kakel, and no record.
	blamesRelay blame = iota
	// blamesRecord: a record in it.
	blamesRecord
	// blamesFull: a record in it, for which the relay has no room.
	blamesFull
	// blamesSize: the push was too large, or was cut short on the way.
	// Of one record alone it can't be told which.
	blamesSize
	// blamesRoster: a record in it, as the relay sees it. But it holds
	// another roster than this kakel, so it may be wrong.
	blamesRoster
	// blamesCopy: the relay holds other copies of some.
	blamesCopy
)

// blames says what a push that failed with err is down to. What the relay
// says of the records comes as a *relay.NetRefusedError, from relays of
// every version; what it says of the caller, or of the request as a whole,
// is a *relay.NetStatusError.
func (s *syncer) blames(err error) blame {
	var ref *relay.NetRefusedError
	if errors.As(err, &ref) {
		switch ref.Status {
		case http.StatusConflict:
			if len(ref.Held) > 0 {
				return blamesCopy
			}
		case http.StatusInsufficientStorage:
			return blamesFull
		case http.StatusRequestEntityTooLarge:
			return blamesRecord
		case http.StatusBadRequest, http.StatusForbidden:
			if ref.Newest != 0 && ref.Newest != s.r.Version {
				return blamesRoster
			}
			return blamesRecord
		}
		return blamesRelay
	}
	if tooLarge(err) {
		return blamesSize
	}
	return blamesRelay
}

// tooLarge reports whether err is a relay, or a proxy before it, saying
// that a push is too large or was cut short.
func tooLarge(err error) bool {
	var st *relay.NetStatusError
	return errors.As(err, &st) && st.Status == http.StatusRequestEntityTooLarge
}

// pusher sends records to the relay synced with.
type pusher struct {
	s *syncer
	// took is called with the records of each push the relay took, and
	// refuse with each it won't take, and why.
	took   func([]relay.PushedRecord)
	refuse func(pr relay.PushedRecord, why string)
	// clashed are the records the relay holds another copy of, which
	// syncer.relayHas then has.
	clashed []relay.PushedRecord
	// full is the size of the smallest new record the relay had no room
	// for, 0 for none: it has none for a larger one either.
	full    int
	fullWhy string
	// left is why some records were neither taken nor refused, and nLeft
	// how many: they go up at the next sync.
	left  error
	nLeft int
}

// send sends part, with heads, which go up with all of it or not at all.
// It reports whether they went. An error says that the relay takes no more
// now.
func (p *pusher) send(ctx context.Context, part []relay.PushedRecord, heads []network.SignedHead) (headsWent bool, err error) {
	part = p.room(part)
	if len(part) == 0 {
		return false, nil
	}
	err = pushRecords(p.s.c, ctx, relay.RecordPush{Records: part, Heads: heads})
	if err == nil {
		p.took(part)
		return true, nil
	}
	why := p.s.blames(err)
	switch {
	case why == blamesRelay:
		return false, err
	case why == blamesCopy:
		var ref *relay.NetRefusedError
		errors.As(err, &ref)
		held := map[string]bool{}
		for _, h := range ref.Held {
			p.s.relayHas[h.ID], held[h.ID] = h, true
		}
		var rest []relay.PushedRecord
		for _, pr := range part {
			if held[pr.Sealed.ID] {
				p.clashed = append(p.clashed, pr)
			} else {
				rest = append(rest, pr)
			}
		}
		if len(rest) == len(part) {
			return false, err
		}
		_, err = p.send(ctx, rest, nil)
		return false, err
	case len(heads) > 0:
		// It may be a head it won't take: the records alone tell.
		_, err = p.send(ctx, part, nil)
		return false, err
	case len(part) == 1 && (why == blamesSize || why == blamesRoster):
		p.left = err
		p.nLeft++
		return false, nil
	case len(part) == 1:
		if why == blamesFull && part[0].Base == 0 {
			p.full, p.fullWhy = part[0].Size(), err.Error()
		}
		p.refuse(part[0], err.Error())
		return false, nil
	}
	if why == blamesFull {
		// Those it holds a copy of first, as they may take no more room,
		// and then the small ones: once one new one has no room, the rest
		// needn't be asked about.
		part = slices.Clone(part)
		slices.SortStableFunc(part, func(a, b relay.PushedRecord) int {
			if (a.Base == 0) != (b.Base == 0) {
				return cmp.Compare(b.Base, a.Base)
			}
			return cmp.Compare(a.Size(), b.Size())
		})
	}
	half := len(part) / 2
	if _, err := p.send(ctx, part[:half], nil); err != nil {
		return false, err
	}
	_, err = p.send(ctx, part[half:], nil)
	return false, err
}

// room is part without the new records a relay that is full has no room
// for, which are refused.
func (p *pusher) room(part []relay.PushedRecord) []relay.PushedRecord {
	if p.full == 0 {
		return part
	}
	var out []relay.PushedRecord
	for _, pr := range part {
		if pr.Base == 0 && pr.Size() >= p.full {
			p.refuse(pr, p.fullWhy)
		} else {
			out = append(out, pr)
		}
	}
	return out
}

// pushHead sends this kakel's next head on its own, when the relay took
// records with none (owed).
func (s *syncer) pushHead(ctx context.Context) error {
	head, err := s.nextHead(nil)
	if err != nil {
		return err
	}
	if err := pushRecords(s.c, ctx, relay.RecordPush{Heads: []network.SignedHead{head}}); err != nil {
		if s.blames(err) == blamesRelay {
			return fmt.Errorf("the relay at %s didn't take this kakel's head: %w", s.c.Addr, err)
		}
		s.rep.Problems = append(s.rep.Problems, fmt.Sprintf("The relay at %s didn't take this kakel's head: %v.", s.c.Addr, err))
		return nil
	}
	s.headWent(head)
	return nil
}

// headWent keeps this kakel's head head, which the relay took.
func (s *syncer) headWent(head network.SignedHead) {
	s.owed = false
	if err := s.m.Store.PutHead(head); err != nil && !errors.Is(err, network.ErrHeadOld) {
		s.rep.Problems = append(s.rep.Problems, fmt.Sprintf("Couldn't keep this kakel's head: %v.", err))
	}
	// Only now: a head the relay turned away names nothing it holds.
	if h, err := network.OpenHead(s.r, head); err == nil {
		_ = s.heads.Add(h)
		s.relayHeads[h.Writer] = h.Seq
	}
}

// nameOwn sends this kakel's head when the one held names less than what
// it wrote and the relay holds: a sync was cut off after the records went
// up and before the head did.
func (s *syncer) nameOwn(ctx context.Context) error {
	revs, err := s.ownRevisions(nil)
	if err != nil {
		return err
	}
	prev := s.heads[s.m.Info.Device].Revisions
	for id, rev := range revs {
		if rev > prev[id] {
			return s.pushHead(ctx)
		}
	}
	return nil
}
