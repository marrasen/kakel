package netmember

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/marrasen/kakel/network"
	"github.com/marrasen/kakel/relay"
)

// Sync keeps this kakel's copy of the network in step with a relay.
//
//   - Pull: the roster versions and the records the relay holds that
//     this kakel does not. A record is taken when it opens, is no older
//     than a head says, and is a later edit than the copy held.
//   - The outbox: this kakel's own edits, made while no relay answered
//     or not sent yet, go up, one push per record however many edits
//     wait for it. When the relay holds another revision, the later
//     edit wins (network.Newer); the other is said in SyncReport.Lost,
//     for the Window Log.
//   - A relay offering a record older than a writer's head says is
//     refused, and named (SyncReport.Stale).
//   - A relay that lost what it held, roster or records, gets this
//     kakel's copy back, with no click: whichever kakel of the network
//     reaches it first.
//   - A record on the relay that won't open (junk) is written over with
//     the copy held, on top of the junk's revision.
//
// A full sync (since 0) reads everything the relay holds; it is what
// runs each time the control socket opens, as only it can tell what a
// relay that restarted empty lacks. Later syncs ask only for what
// changed after the revision the last one returned.

// SyncReport says what one sync did, for the app to show and log.
type SyncReport struct {
	// Relay is the address of the relay synced with.
	Relay string
	// Took counts the records taken from the relay.
	Took int
	// Sent counts the records of this kakel's edits the relay took.
	Sent int
	// Waiting counts the records whose edits are still in the outbox.
	Waiting int
	// Lost says each edit that lost to a later one, a sentence each, for
	// the Window Log.
	Lost []string
	// Stale names each record the relay offered older than a head says,
	// refused, a sentence each.
	Stale []string
	// Mended says each record on the relay that won't open, and what
	// was done about it.
	Mended []string
	// Refilled counts the records pushed back to a relay that lacked
	// them, and RosterRefilled says it had lost the roster and took this
	// kakel's copy.
	Refilled       int
	RosterRefilled bool
	// Problems are other things that went wrong, a sentence each, for
	// the Window Log.
	Problems []string
}

// mostRefill is how many records go up in one push while a relay is
// filled again; a relay takes up to 1000 at once.
const mostRefill = 500

// mostRounds is how many times one sync pushes the outbox again after
// the relay turned it away because it holds other revisions.
const mostRounds = 4

// Sync brings this kakel's copy and the relay c reaches into step, from
// the records' revision since; 0 reads everything the relay holds. It
// returns the revision to ask from next time. The report says what it
// did even when it ends early with an error.
func (m *Member) Sync(ctx context.Context, c *relay.NetworkClient, since uint64) (next uint64, rep SyncReport, err error) {
	rep = SyncReport{Relay: c.Addr}
	defer func() { rep.Waiting = m.Waiting() }()
	full := since == 0
	if err := m.syncRoster(ctx, c, full, &rep); err != nil {
		return since, rep, err
	}
	s := &syncer{m: m, c: c, rep: &rep, relayHas: map[string]network.Sealed{}, relayHeads: map[string]uint64{}, junk: map[string]network.Sealed{}}
	if err := s.load(); err != nil {
		return since, rep, err
	}
	next, err = s.pull(ctx, since, &full)
	if err != nil {
		return since, rep, err
	}
	var errs []error
	if err := s.pushOutbox(ctx); err != nil {
		errs = append(errs, err)
	}
	s.mend(ctx)
	if full {
		s.refill(ctx)
	}
	return next, rep, errors.Join(errs...)
}

// Mend gives the network's first relay this kakel's roster back when it
// lost it, and reports whether it gave any. A relay that lost its roster
// knows no kakel, and lets none open its control socket, so this is what
// a kakel does when it can't: once the relay holds the roster again, the
// next full Sync fills in the records.
func (m *Member) Mend(ctx context.Context) (bool, error) {
	c, err := m.Client()
	if err != nil {
		return false, err
	}
	defer c.Close()
	var rep SyncReport
	err = m.syncRoster(ctx, c, true, &rep)
	return rep.RosterRefilled, err
}

// Waiting counts the records whose edits wait in the outbox.
func (m *Member) Waiting() int {
	out, err := m.Store.Outbox()
	if err != nil {
		return 0
	}
	ids := map[string]bool{}
	for _, sl := range out {
		ids[sl.ID] = true
	}
	return len(ids)
}

// syncer is one sync's work: the roster and keys it opens records with,
// and what it learnt of the relay.
type syncer struct {
	m    *Member
	c    *relay.NetworkClient
	rep  *SyncReport
	r    *network.Roster
	ring network.Keyring
	// heads are the heads held, opened.
	heads network.Heads
	// relayHas is the relay's copy of each record pulled, and relayHeads
	// the Seq of each writer's head it holds, as far as this sync read.
	relayHas   map[string]network.Sealed
	relayHeads map[string]uint64
	// junk are the relay's copies that won't open, by ID.
	junk map[string]network.Sealed
	// names are the kakels' names, for the sentences.
	names map[string]string
}

// load reads the roster, keys and heads held.
func (s *syncer) load() error {
	r, err := s.m.Roster()
	if err != nil {
		return err
	}
	ring, err := s.m.Store.Keyring(s.m.Keys.Box)
	if err != nil {
		return err
	}
	s.r, s.ring, s.heads, s.names = r, ring, network.Heads{}, s.m.Names()
	held, err := s.m.Store.Heads()
	if err != nil {
		return err
	}
	for _, sh := range held {
		if h, err := network.OpenHead(r, sh); err == nil {
			_ = s.heads.Add(h)
		}
	}
	return nil
}

// pull reads what changed on the relay after since, page by page, and
// takes what is newer. A relay whose revision went back lost what it
// held: it answers with everything, and full is set.
func (s *syncer) pull(ctx context.Context, since uint64, full *bool) (uint64, error) {
	first := true
	for {
		p, err := s.c.Records(ctx, since)
		if err != nil {
			return since, err
		}
		if first && since > 0 && p.Revision < since {
			// It restarted with less than it had: what came is all of it.
			*full = true
		}
		first = false
		for _, sh := range p.Heads {
			h, err := network.OpenHead(s.r, sh)
			if err != nil {
				continue
			}
			s.relayHeads[h.Writer] = max(s.relayHeads[h.Writer], h.Seq)
			if err := s.m.Store.PutHead(sh); err == nil {
				_ = s.heads.Add(h)
			}
		}
		for _, sl := range p.Records {
			s.relayHas[sl.ID] = sl
			s.take(sl)
		}
		since = p.Revision
		if !p.More {
			return since, nil
		}
	}
}

// queued is the newest edit of id in the outbox, and false when none is.
func (s *syncer) queued(id string) (network.Sealed, bool) {
	out, err := s.m.Store.Outbox()
	if err != nil {
		return network.Sealed{}, false
	}
	var top network.Sealed
	found := false
	for _, sl := range out {
		if sl.ID == id && (!found || sl.Revision >= top.Revision) {
			top, found = sl, true
		}
	}
	return top, found
}

// held is the copy held of id, opened, and false when there is none or
// it won't open.
func (s *syncer) held(id string) (network.Sealed, network.Record, bool) {
	sl, ok, err := s.m.Store.Record(id)
	if err != nil || !ok {
		return network.Sealed{}, network.Record{}, false
	}
	_, rec, err := network.Unseal(s.r.Network, sl, s.ring)
	if err != nil {
		return sl, network.Record{}, false
	}
	return sl, rec, true
}

// take takes the relay's copy sl of a record when it opens, is no older
// than a head says and is a later edit than the copy held. An edit of
// this kakel's waiting for the same record loses to it, and is said.
func (s *syncer) take(sl network.Sealed) {
	heldSl, heldRec, ok := s.held(sl.ID)
	if ok && sameSealed(heldSl, sl) {
		return
	}
	if network.CheckSealed(s.r, sl) != nil {
		// Sealed by a device this roster does not know, or may not seal
		// it: a roster behind the relay's, sorted out next time.
		return
	}
	if _, have := s.ring[sl.Epoch]; !have {
		// Sealed under a key this kakel has not got yet.
		return
	}
	var prev *network.Record
	if ok {
		prev = &heldRec
	}
	rec, err := network.OpenRecord(s.r, s.ring, prev, sl)
	switch {
	case errors.Is(err, network.ErrUnknownWriter):
		// Written by a device that has left: an admin takes it over.
		return
	case err != nil:
		s.junk[sl.ID] = sl
		return
	}
	if err := s.heads.Check(s.r, rec); err != nil {
		s.rep.Stale = append(s.rep.Stale, fmt.Sprintf("The relay at %s offered revision %d of %s, older than a head says: refused (%v).",
			s.c.Addr, rec.Revision, whatRecord(rec), err))
		return
	}
	if ok && !network.Newer(rec, heldRec) {
		// The copy held is the later edit: it goes up with the outbox, or
		// the refill.
		return
	}
	if q, waiting := s.queued(sl.ID); waiting {
		if _, mine, err := network.Unseal(s.r.Network, q, s.ring); err == nil {
			s.rep.Lost = append(s.rep.Lost, s.lostWords(mine, rec))
		}
		if err := s.m.Store.Sent(q); err != nil {
			s.rep.Problems = append(s.rep.Problems, fmt.Sprintf("Couldn't drop an edit that lost from the outbox: %v.", err))
		}
	}
	if err := s.m.Store.PutRecord(sl); err != nil {
		s.rep.Problems = append(s.rep.Problems, fmt.Sprintf("Couldn't keep %s from the relay: %v.", whatRecord(rec), err))
		return
	}
	s.rep.Took++
}

// pending is one record's edits waiting in the outbox: the newest, and
// the revision the relay is thought to hold under them.
type pending struct {
	base uint64
	top  network.Sealed
}

// pushOutbox sends this kakel's edits waiting, the newest of each
// record only, with a new head of this kakel's. When the relay holds
// other revisions of some, the later edit of each wins and the push is
// made again.
func (s *syncer) pushOutbox(ctx context.Context) error {
	for range mostRounds {
		out, err := s.m.Store.Outbox()
		if err != nil {
			return err
		}
		if len(out) == 0 {
			return nil
		}
		var order []string
		pend := map[string]*pending{}
		for _, sl := range out {
			p, ok := pend[sl.ID]
			if !ok {
				// Each edit is one revision up from the copy before, so
				// the first waiting is one above what the relay holds.
				p = &pending{base: sl.Revision - 1, top: sl}
				pend[sl.ID] = p
				order = append(order, sl.ID)
			}
			if sl.Revision >= p.top.Revision {
				p.top = sl
			}
		}
		// The relay holds a copy at or above an edit's revision already:
		// the later edit is settled first, as a push would be turned away.
		settled := false
		for _, id := range order {
			p := pend[id]
			if rel, ok := s.relayHas[id]; ok && rel.Revision >= p.top.Revision {
				s.settle(p.top, rel)
				settled = true
			}
		}
		if settled {
			continue
		}
		var push relay.RecordPush
		for _, id := range order {
			p := pend[id]
			if rel, ok := s.relayHas[id]; ok {
				p.base = rel.Revision
			}
			if p.top.Epoch != s.r.Epoch {
				// Sealed before the key changed: sealed again under the
				// new one, as the device that wrote it.
				if again, err := s.reseal(p.top); err == nil {
					p.top = again
				}
			}
			push.Records = append(push.Records, relay.PushedRecord{Base: p.base, Sealed: p.top})
		}
		head, err := s.nextHead()
		if err != nil {
			return err
		}
		push.Heads = []network.SignedHead{head}
		err = s.c.PushRecords(ctx, push)
		if err == nil {
			for _, id := range order {
				top := pend[id].top
				if err := s.m.Store.Sent(top); err != nil {
					s.rep.Problems = append(s.rep.Problems, fmt.Sprintf("Couldn't take a sent edit out of the outbox: %v.", err))
				}
				s.relayHas[id] = top
			}
			if err := s.m.Store.PutHead(head); err != nil && !errors.Is(err, network.ErrHeadOld) {
				s.rep.Problems = append(s.rep.Problems, fmt.Sprintf("Couldn't keep this kakel's head: %v.", err))
			}
			s.rep.Sent += len(order)
			return nil
		}
		var ref *relay.NetRefusedError
		if !errors.As(err, &ref) || !ref.Conflict() || len(ref.Held) == 0 {
			return fmt.Errorf("the relay at %s didn't take this kakel's edits: %w", s.c.Addr, err)
		}
		for _, h := range ref.Held {
			s.relayHas[h.ID] = h
			if p, ok := pend[h.ID]; ok {
				s.settle(p.top, h)
			}
		}
	}
	return fmt.Errorf("the relay at %s kept holding other revisions of this kakel's edits; they wait for the next sync", s.c.Addr)
}

// settle decides between this kakel's edit mine, waiting in the outbox,
// and the relay's copy theirs of the same record, which it holds in
// place of the copy the edit was made on. The later edit wins. When it
// is mine, it is signed again one revision above theirs, to go on top
// of it; theirs is said as lost. When it is theirs, mine is said as lost
// and leaves the outbox. A copy that won't open loses to any edit.
func (s *syncer) settle(mine, theirs network.Sealed) {
	if sameSealed(mine, theirs) {
		// It took the edit already; its answer was lost.
		_ = s.m.Store.Sent(mine)
		return
	}
	_, mineRec, err := network.Unseal(s.r.Network, mine, s.ring)
	if err != nil {
		s.rep.Problems = append(s.rep.Problems, fmt.Sprintf("An edit in the outbox won't open: %v.", err))
		return
	}
	theirRec, err := network.OpenRecord(s.r, s.ring, &mineRec, theirs)
	if err == nil && network.Newer(theirRec, mineRec) {
		s.rep.Lost = append(s.rep.Lost, s.lostWords(mineRec, theirRec))
		if err := s.m.Store.PutRecord(theirs); err != nil {
			s.rep.Problems = append(s.rep.Problems, fmt.Sprintf("Couldn't keep %s from the relay: %v.", whatRecord(theirRec), err))
		}
		_ = s.m.Store.Sent(mine)
		return
	}
	if err == nil {
		s.rep.Lost = append(s.rep.Lost, s.lostWords(theirRec, mineRec))
	} else {
		s.rep.Mended = append(s.rep.Mended, fmt.Sprintf("The relay at %s held a copy of %s that won't open (%v): this kakel's edit goes over it.",
			s.c.Addr, whatRecord(mineRec), err))
	}
	if mineRec.Revision <= theirs.Revision {
		if _, err := s.resign(mineRec, theirs.Revision+1, true); err != nil {
			s.rep.Problems = append(s.rep.Problems, fmt.Sprintf("Couldn't put this kakel's edit of %s on top of the relay's: %v.", whatRecord(mineRec), err))
		}
	}
}

// mend writes over each copy on the relay that won't open, with the
// copy held: as it is when it is a higher revision, or signed again one
// revision above the junk when this kakel may write the record. Records
// with edits waiting were settled with the outbox.
func (s *syncer) mend(ctx context.Context) {
	for id, bad := range s.junk {
		if _, waiting := s.queued(id); waiting {
			continue
		}
		heldSl, heldRec, ok := s.held(id)
		if !ok {
			s.rep.Mended = append(s.rep.Mended, fmt.Sprintf("The relay at %s holds a record %s that won't open, and this kakel has no copy of it to put in its place.",
				s.c.Addr, shortID(id)))
			continue
		}
		up := heldSl
		if heldSl.Revision <= bad.Revision || (heldSl.Revision == bad.Revision && heldSl.Epoch <= bad.Epoch) {
			again, err := s.resign(heldRec, bad.Revision+1, false)
			if err != nil {
				s.rep.Mended = append(s.rep.Mended, fmt.Sprintf("The relay at %s holds a copy of %s that won't open, and this kakel may not write it again: %v.",
					s.c.Addr, whatRecord(heldRec), err))
				continue
			}
			up = again
		}
		err := s.c.PushRecords(ctx, relay.RecordPush{Records: []relay.PushedRecord{{Base: bad.Revision, Sealed: up}}})
		if err != nil {
			s.rep.Mended = append(s.rep.Mended, fmt.Sprintf("The relay at %s holds a copy of %s that won't open, and didn't take this kakel's copy over it: %v.",
				s.c.Addr, whatRecord(heldRec), err))
			continue
		}
		s.relayHas[id] = up
		s.rep.Mended = append(s.rep.Mended, fmt.Sprintf("The relay at %s held a copy of %s that won't open: this kakel's copy went over it.",
			s.c.Addr, whatRecord(heldRec)))
	}
}

// refill pushes back what the relay lacks of the copy held: each record
// it holds no copy of, or an older one, and each writer's head it holds
// an older one of. It runs after a full pull, when the relay's whole
// holding is known; a relay that restarted empty is filled again by
// whichever kakel reaches it first.
func (s *syncer) refill(ctx context.Context) {
	recs, err := s.m.Store.Records()
	if err != nil {
		s.rep.Problems = append(s.rep.Problems, fmt.Sprintf("Couldn't read this kakel's copy: %v.", err))
		return
	}
	var up []relay.PushedRecord
	for _, sl := range recs {
		if _, waiting := s.queued(sl.ID); waiting {
			continue
		}
		if _, bad := s.junk[sl.ID]; bad {
			continue
		}
		if sl.Epoch > s.r.Epoch || network.CheckSealed(s.r, sl) != nil {
			continue
		}
		base := uint64(0)
		if rel, ok := s.relayHas[sl.ID]; ok {
			if !(sl.Revision > rel.Revision || sl.Revision == rel.Revision && sl.Epoch > rel.Epoch) {
				continue
			}
			base = rel.Revision
		}
		up = append(up, relay.PushedRecord{Base: base, Sealed: sl})
	}
	var heads []network.SignedHead
	held, err := s.m.Store.Heads()
	if err == nil {
		for _, sh := range held {
			h, err := network.OpenHead(s.r, sh)
			if err != nil || s.relayHeads[h.Writer] >= h.Seq {
				continue
			}
			heads = append(heads, sh)
		}
	}
	if len(up) == 0 && len(heads) == 0 {
		return
	}
	for len(up) > 0 || len(heads) > 0 {
		part := up[:min(len(up), mostRefill)]
		up = up[len(part):]
		push := relay.RecordPush{Records: part, Heads: heads}
		heads = nil
		if err := s.c.PushRecords(ctx, push); err == nil {
			s.rep.Refilled += len(part)
			continue
		}
		// One at a time, so one the relay won't take keeps none of the
		// others back.
		for _, pr := range push.Records {
			if err := s.c.PushRecords(ctx, relay.RecordPush{Records: []relay.PushedRecord{pr}}); err != nil {
				s.rep.Problems = append(s.rep.Problems, fmt.Sprintf("The relay at %s didn't take back record %s: %v.", s.c.Addr, shortID(pr.Sealed.ID), err))
				continue
			}
			s.rep.Refilled++
		}
		for _, sh := range push.Heads {
			_ = s.c.PushRecords(ctx, relay.RecordPush{Heads: []network.SignedHead{sh}})
		}
	}
}

// nextHead signs this kakel's next head: the revisions of the records
// it wrote last, as the copy held has them.
func (s *syncer) nextHead() (network.SignedHead, error) {
	me := s.m.Info.Device
	recs, err := s.m.Store.Records()
	if err != nil {
		return network.SignedHead{}, err
	}
	revs := map[string]uint64{}
	for _, sl := range recs {
		if _, rec, err := network.Unseal(s.r.Network, sl, s.ring); err == nil && rec.Writer == me {
			revs[sl.ID] = sl.Revision
		}
	}
	seq := uint64(1)
	if h, ok := s.heads[me]; ok {
		seq = h.Seq + 1
	}
	if n := s.relayHeads[me]; n >= seq {
		seq = n + 1
	}
	sh, err := network.SignHead(s.r.Network, network.Head{Writer: me, Seq: seq, Revisions: revs}, s.m.Keys.Device)
	if err != nil {
		return network.SignedHead{}, err
	}
	if h, err := network.OpenHead(s.r, sh); err == nil {
		_ = s.heads.Add(h)
	}
	return sh, nil
}

// resign signs rec again as this kakel's, at revision rev, seals it,
// keeps it as the copy held and, with queue set, puts it in the outbox.
// This kakel must be allowed to write it: a device seals again nothing
// of another's.
func (s *syncer) resign(rec network.Record, rev uint64, queue bool) (network.Sealed, error) {
	prev := rec
	next := rec
	next.Revision = rev
	next.Writer = s.m.Info.Device
	next.Time = time.Now().UnixMilli()
	next.Body = slices.Clone(rec.Body)
	next.Unknown = slices.Clone(rec.Unknown)
	if err := network.Allowed(s.r, &prev, next); err != nil {
		return network.Sealed{}, err
	}
	sl, err := s.m.seal(s.r, next)
	if err != nil {
		return network.Sealed{}, err
	}
	if err := s.m.Store.PutRecord(sl); err != nil {
		return network.Sealed{}, err
	}
	if queue {
		if err := s.m.Store.Queue(sl); err != nil {
			return network.Sealed{}, err
		}
	}
	return sl, nil
}

// reseal seals an edit of this kakel's again under the roster's epoch.
func (s *syncer) reseal(sl network.Sealed) (network.Sealed, error) {
	sr, _, err := network.Unseal(s.r.Network, sl, s.ring)
	if err != nil {
		return network.Sealed{}, err
	}
	key, ok := s.ring[s.r.Epoch]
	if !ok {
		return network.Sealed{}, network.ErrNoKey
	}
	again, err := network.Seal(s.r, sr, key, s.m.Info.Device, s.m.Keys.Device)
	if err != nil {
		return network.Sealed{}, err
	}
	if err := s.m.Store.PutRecord(again); err != nil {
		return network.Sealed{}, err
	}
	return again, nil
}

// lostWords says that the edit lost lost to the edit won, for the Window
// Log.
func (s *syncer) lostWords(lost, won network.Record) string {
	at := func(ms int64) string { return time.UnixMilli(ms).Format("2006-01-02 15:04:05") }
	return fmt.Sprintf("%s edit of %s (revision %d, %s) lost to %s later edit (revision %d, %s), which is kept.",
		s.whose(lost.Writer, true), whatRecord(lost), lost.Revision, at(lost.Time),
		s.whose(won.Writer, false), won.Revision, at(won.Time))
}

// whose names a writer's edit: "This kakel's", or "laptop's".
func (s *syncer) whose(writer string, first bool) string {
	if writer == s.m.Info.Device {
		if first {
			return "This kakel's"
		}
		return "this kakel's"
	}
	if n := s.names[writer]; n != "" {
		return n + "'s"
	}
	return "kakel " + shortID(writer) + "'s"
}

// kindWords are the record kinds in words.
var kindWords = map[string]string{
	network.KindMachine:       "the shared machine",
	network.KindFolder:        "the shared folder",
	network.KindHostKey:       "the host key",
	network.KindDevice:        "the kakel name",
	network.KindDeviceMachine: "the machine",
	network.KindLentKey:       "the lent key",
	network.KindPort:          "the port",
}

// whatRecord names a record: its kind, and its name where its body has
// one.
func whatRecord(rec network.Record) string {
	kind := kindWords[rec.Kind]
	if kind == "" {
		kind = "the " + rec.Kind + " record"
	}
	var b struct {
		Name string `json:"name"`
	}
	if json.Unmarshal(rec.Body, &b) == nil && strings.TrimSpace(b.Name) != "" {
		return fmt.Sprintf("%s %q", kind, strings.TrimSpace(b.Name))
	}
	return kind + " " + shortID(rec.ID)
}

// shortID is the start of an ID, enough to tell it apart in words.
func shortID(id string) string { return id[:min(len(id), 8)] }

// sameSealed reports whether a and b are the same sealed copy.
func sameSealed(a, b network.Sealed) bool {
	return a.ID == b.ID && a.Kind == b.Kind && a.Revision == b.Revision && a.Epoch == b.Epoch &&
		a.Sealer == b.Sealer && bytes.Equal(a.Nonce, b.Nonce) && bytes.Equal(a.Box, b.Box) && bytes.Equal(a.Sig, b.Sig)
}

// syncRoster brings the roster in step with the relay's: the versions
// it holds after the one held are taken, each checked along the chain
// held. A full one also fills in the versions before the first held,
// keeps the recovery code's vouch, and gives a relay that lost versions
// this kakel's back: all of them, with the vouch, to one that lost its
// roster.
func (m *Member) syncRoster(ctx context.Context, c *relay.NetworkClient, full bool, rep *SyncReport) error {
	r, err := m.Roster()
	if err != nil {
		return err
	}
	after := r.Version
	if full {
		after = 0
	}
	p, err := c.Rosters(ctx, after)
	if err != nil {
		return err
	}
	if full {
		m.fillEarlier(p)
	}
	var errs []error
	for _, sr := range p.Rosters {
		if err := m.takeRoster(ctx, sr); err != nil {
			errs = append(errs, fmt.Errorf("a roster version from the relay at %s doesn't check: %w", c.Addr, err))
			break
		}
	}
	if full {
		refilled, err := m.refillRoster(ctx, c, p.Rosters)
		rep.RosterRefilled = refilled
		if err != nil {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

// fillEarlier keeps the versions before the first held that the relay
// handed over, each the one the next names as Prev, and the recovery
// code's vouch when it is for a version now held.
func (m *Member) fillEarlier(p relay.RosterPull) {
	for i := len(p.Rosters) - 1; i >= 0; i-- {
		_ = m.Store.PutEarlier(p.Rosters[i])
	}
	if v := p.Vouch; v != nil {
		_ = m.Store.PutVouch(v.Version, v.Sig)
	}
}

// refillRoster gives the relay the versions held after the newest it
// holds, theirs, when it lost them: all of them, with the vouch, when it
// holds none. It reports whether it gave any.
func (m *Member) refillRoster(ctx context.Context, c *relay.NetworkClient, theirs []network.SignedRoster) (bool, error) {
	held, err := m.Store.Rosters(0)
	if err != nil || len(held) == 0 {
		return false, err
	}
	push := relay.RosterPush{}
	if len(theirs) == 0 {
		push.Rosters = held
		if v, ok, err := m.Store.Vouch(); err == nil && ok {
			push.Vouch = &v
		}
	} else {
		last := theirs[len(theirs)-1]
		k := slices.IndexFunc(held, func(sr network.SignedRoster) bool { return bytes.Equal(sr.Data, last.Data) })
		if k < 0 || k == len(held)-1 {
			// It holds the newest held, or a chain this kakel can't follow
			// from: nothing to give.
			return false, nil
		}
		if push.Base, err = last.Version(); err != nil {
			return false, nil
		}
		push.Rosters = held[k+1:]
	}
	if _, err := c.PushRosters(ctx, push); err != nil {
		return false, fmt.Errorf("the relay at %s lacks roster versions this kakel holds, and didn't take them back: %w", c.Addr, err)
	}
	return true, nil
}

// takeRoster keeps a roster version from a relay or another kakel, along
// the chain held. One that would win a fork as the recovery key's is
// checked against the longest chain any relay in the roster holds
// first, so a relay that hides versions can't use a replaced recovery
// code to roll the network back.
func (m *Member) takeRoster(ctx context.Context, sr network.SignedRoster) error {
	if parent, fork, err := m.Store.RecoveryFork(sr); err == nil && fork {
		m.widen(ctx, parent)
	}
	err := m.Store.PutRoster(sr)
	if errors.Is(err, network.ErrOlder) {
		return nil
	}
	return err
}

// widen fetches the versions after parent from every relay in the
// roster, and keeps those that follow the chain held; a relay on the
// other side of a fork is read no further.
func (m *Member) widen(ctx context.Context, parent uint64) {
	r, err := m.Roster()
	if err != nil {
		return
	}
	for _, rl := range r.Relays {
		c := clientFor(rl, m.Keys.Device)
		p, err := c.Rosters(ctx, parent)
		c.Close()
		if err != nil {
			continue
		}
		for _, sr := range p.Rosters {
			if _, fork, err := m.Store.RecoveryFork(sr); err != nil || fork {
				break
			}
			if err := m.Store.PutRoster(sr); err != nil && !errors.Is(err, network.ErrOlder) {
				break
			}
		}
	}
}
