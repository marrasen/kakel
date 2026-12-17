package netmember

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"maps"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/marrasen/kakel/network"
	"github.com/marrasen/kakel/relay"
)

// Sync keeps this kakel's copy of the network in step with a relay.
//
//   - Pull: the roster versions and the records the relay holds that
//     this kakel does not. A record is taken when it opens, is no older
//     than a head says, and is a later revision than the copy held.
//   - The outbox: this kakel's own edits, made while no relay answered
//     or not sent yet, go up, one record however many edits wait for
//     it, in as many pushes as it takes. A record the relay won't take
//     is set aside, and the others go (push.go). When the relay holds another kakel's edit past the
//     copy the first of them was made on, the two clash: the edit made
//     later in time wins (network.LaterEdit), and the other is said in
//     SyncReport.Lost, for the Window Log.
//   - A relay offering a record older than a writer's head says, or
//     holding back one a head names, is named (SyncReport.Stale).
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
	// Waiting counts the records whose edits are still in the outbox, but
	// for those set aside.
	Waiting int
	// Aside counts the records the relay won't take, set aside, and
	// AsideAgain is when the first is tried again (push.go). They were
	// logged already.
	Aside      int
	AsideAgain time.Time
	// Lost says each edit that lost to a later one, a sentence each, for
	// the Window Log.
	Lost []string
	// Stale names each record the relay offered older than a head says,
	// refused, and each it held back that a head names, a sentence each.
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

// add takes what a later try of the same sync did into rep.
func (rep *SyncReport) add(again SyncReport) {
	rep.Took, rep.Sent, rep.Refilled = rep.Took+again.Took, rep.Sent+again.Sent, rep.Refilled+again.Refilled
	rep.RosterRefilled = rep.RosterRefilled || again.RosterRefilled
	rep.Lost = append(rep.Lost, again.Lost...)
	if len(again.Stale) > 0 {
		// It names the same records each time.
		rep.Stale = again.Stale
	}
	rep.Mended = append(rep.Mended, again.Mended...)
	// Of the try cut off, only that: the last one says what is wrong now.
	rep.Problems = again.Problems
	rep.Relay, rep.Waiting = again.Relay, again.Waiting
	rep.Aside, rep.AsideAgain = again.Aside, again.AsideAgain
}

// SyncPart is Sync, and then, as after, as one Part: the sync starts over
// when it was cut off, and the report says what all the tries did. With an
// error, what is left to do is for a full sync.
func (m *Member) SyncPart(ctx context.Context, c *relay.NetworkClient, since uint64, after func(ctx context.Context)) (next uint64, rep SyncReport, err error) {
	next = since
	err = Part(ctx, syncWithin, c.Addr, func(ctx context.Context) error {
		var did SyncReport
		var err error
		next, did, err = m.Sync(ctx, c, next)
		rep.add(did)
		if ctx.Err() == nil && !stillBusy(err) {
			after(ctx)
		}
		if err == nil {
			// Cut short in after, which says nothing of it.
			err = ctx.Err()
		}
		return err
	})
	return next, rep, err
}

// pushRecords sends a push of records. Tests swap it to lose one.
var pushRecords = (*relay.NetworkClient).PushRecords

// mostRounds is how many times one sync goes over the outbox again,
// after a clash was settled or the relay turned a push away because it
// holds other revisions.
const mostRounds = 4

// Sync brings this kakel's copy and the relay c reaches into step, from
// the records' revision since; 0 reads everything the relay holds. It
// returns the revision to ask from next time: 0, for everything, when a
// relay that lost what it held was not given all of it back. The report
// says what it did even when it ends early with an error, as it does when
// ctx ends before all is done.
func (m *Member) Sync(ctx context.Context, c *relay.NetworkClient, since uint64) (next uint64, rep SyncReport, err error) {
	rep = SyncReport{Relay: c.Addr}
	defer func() {
		rep.Waiting = m.WaitingFor(c.Addr)
		rep.Aside, rep.AsideAgain = m.Aside(c.Addr)
	}()
	full := since == 0
	// Edits every relay took, and those only relays taken off the
	// roster wait for, leave the outbox first.
	if err := m.Store.Tidy(); err != nil {
		rep.Problems = append(rep.Problems, fmt.Sprintf("Couldn't tidy the outbox: %v.", err))
	}
	if err := m.syncRoster(ctx, c, full, &rep); err != nil {
		return since, rep, err
	}
	// A removal started a new epoch: its key, wrapped for this kakel.
	if err := m.fetchKeys(ctx, c); err != nil {
		rep.Problems = append(rep.Problems, fmt.Sprintf("Couldn't take the new data key from the relay at %s: %v.", c.Addr, err))
	}
	s := &syncer{m: m, c: c, rep: &rep, relayHas: map[string]network.Sealed{}, relayHeads: map[string]uint64{},
		junk: map[string]network.Sealed{}, stale: map[string]bool{}}
	defer s.logAside()
	if err := s.load(); err != nil {
		return since, rep, err
	}
	next, err = s.pull(ctx, since, &full)
	if err != nil {
		return since, rep, err
	}
	if full {
		// Only a full pull hands over every record the relay holds. One
		// that reads what changed lacks the rest, and would blame the
		// relay for records pulled before that this kakel couldn't open
		// yet.
		s.behind()
	}
	var errs []error
	if err := s.pushOutbox(ctx); err != nil {
		errs = append(errs, err)
	}
	if err := s.mend(ctx); err != nil {
		return notAll(since, full), rep, errors.Join(append(errs, err)...)
	}
	if full {
		if err := s.refill(ctx); err != nil {
			return 0, rep, errors.Join(append(errs, err)...)
		}
		if len(errs) == 0 {
			if err := s.nameOwn(ctx); err != nil {
				return next, rep, err
			}
		}
	}
	return next, rep, errors.Join(errs...)
}

// notAll is the revision to ask from after a sync from since that didn't
// finish: everything, when it found that the relay lost what it held.
func notAll(since uint64, full bool) uint64 {
	if full {
		return 0
	}
	return since
}

// Mend gives the network's first relay this kakel's roster back when it
// lost it, and reports whether it gave any (see MendOn).
func (m *Member) Mend(ctx context.Context) (bool, error) {
	c, err := m.Client()
	if err != nil {
		return false, err
	}
	defer c.Close()
	return m.MendOn(ctx, c)
}

// MendOn gives the relay c reaches this kakel's roster back when it lost
// it, and reports whether it gave any. A relay that lost its roster
// knows no kakel, and lets none open its control socket, so this is what
// a kakel does when it can't: once the relay holds the roster again, the
// next full Sync fills in the records.
func (m *Member) MendOn(ctx context.Context, c *relay.NetworkClient) (bool, error) {
	var rep SyncReport
	err := m.syncRoster(ctx, c, true, &rep)
	for _, s := range append(rep.Mended, rep.Problems...) {
		log.Printf("network: %s", s)
	}
	return rep.RosterRefilled, err
}

// Waiting counts the records whose edits wait in the outbox, for any
// relay.
func (m *Member) Waiting() int {
	out, err := m.Store.Outbox()
	if err != nil {
		return 0
	}
	return countIDs(out)
}

// WaitingFor counts the records whose edits wait for the relay at addr,
// but for those it won't take (Aside).
func (m *Member) WaitingFor(addr string) int {
	out, err := m.Store.OutboxFor(addr)
	if err != nil {
		return 0
	}
	return countIDs(slices.DeleteFunc(out, func(sl network.Sealed) bool { return m.aside[addr][sl.ID].edit }))
}

// countIDs counts the records edits are of.
func countIDs(out []network.Sealed) int {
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
	// stale are the records the relay offered older than a head says,
	// said already.
	stale map[string]bool
	// names are the kakels' names, for the sentences.
	names map[string]string
	// hist is every roster version held, and leftHeads every head held,
	// read once a record a removed kakel wrote is offered.
	hist      []*network.Roster
	leftHeads []network.SignedHead
	// taking are the records of the page being pulled that are to be kept
	// (keepTaken).
	taking []taking
	// owed says the relay took records of this kakel's that no head of its
	// own names there yet.
	owed bool
	// refused are the records set aside in this sync.
	refused []refusal
}

// taking is a record of the relay's to be kept, in the clear too, and
// what is said once it is, "" for nothing.
type taking struct {
	sl   network.Sealed
	rec  network.Record
	lost string
}

// keepTaken keeps the records taking.
func (s *syncer) keepTaken() {
	sls := make([]network.Sealed, len(s.taking))
	for i, t := range s.taking {
		sls[i] = t.sl
	}
	for i, err := range s.m.Store.PutRecords(sls) {
		t := s.taking[i]
		if err != nil {
			s.rep.Problems = append(s.rep.Problems, fmt.Sprintf("Couldn't keep %s from the relay: %v.", whatRecord(t.rec), err))
			continue
		}
		if t.lost != "" {
			s.rep.Lost = append(s.rep.Lost, t.lost)
		}
		s.rep.Took++
	}
	s.taking = nil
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
		s.keepTaken()
		since = p.Revision
		if !p.More {
			return since, nil
		}
	}
}

// queued reports whether an edit of id waits in the outbox for the
// relay synced with.
func (s *syncer) queued(id string) bool {
	yes, err := s.m.Store.QueuedFor(s.c.Addr, id)
	return err == nil && yes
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
// than a head says and is a later revision than the copy held. A record
// with edits of this kakel's waiting is left to the outbox, which
// settles a clash (pushOutbox).
func (s *syncer) take(sl network.Sealed) {
	if err := network.CheckSealed(s.r, sl); err != nil {
		if errors.Is(err, network.ErrUnknownWriter) {
			s.takeLeft(sl)
		}
		// Sealed by a device this roster does not know, or may not seal
		// it: a roster behind the relay's, sorted out next time.
		return
	}
	if _, have := s.ring[sl.Epoch]; !have {
		// Sealed under a key this kakel has not got yet.
		return
	}
	heldSl, heldRec, ok := s.held(sl.ID)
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
	// Checked even when it is the copy held: a relay serving the same
	// old copy again is still behind a head.
	if err := s.heads.Check(s.r, rec); err != nil {
		if ok && rec.Revision < heldRec.Revision && network.LaterEdit(rec, heldRec) && s.heads.Check(s.r, heldRec) == nil {
			// Not an old copy: an edit made apart from the copy held,
			// and later, each sent to a relay the other couldn't reach.
			s.clash(heldSl, heldRec, sl, rec)
			return
		}
		s.stale[sl.ID] = true
		if ok && s.heads.Check(s.r, heldRec) == nil && network.Newer(heldRec, rec) && s.away(rec) && !s.gaveBefore(rec) {
			// A relay that was away while the record changed, as the
			// home relay while picard took the edits: its heads are as
			// old as its copy, and this kakel holds the copy the newer
			// head names, which it gives the relay (refill).
			s.rep.Mended = append(s.rep.Mended, fmt.Sprintf("The relay at %s held revision %d of %s, from before a later edit: this kakel gives it its newer copy.",
				s.c.Addr, rec.Revision, whatRecord(rec)))
			return
		}
		s.rep.Stale = append(s.rep.Stale, fmt.Sprintf("The relay at %s offered revision %d of %s, older than a head says: refused (%v).",
			s.c.Addr, rec.Revision, whatRecord(rec), err))
		return
	}
	if ok && sameSealed(heldSl, sl) {
		return
	}
	if s.queued(sl.ID) {
		return
	}
	if ok && rec.Revision != heldRec.Revision && apart(heldRec, rec) {
		s.clash(heldSl, heldRec, sl, rec)
		return
	}
	if ok && !network.Newer(rec, heldRec) && (network.Newer(heldRec, rec) || sl.Epoch <= heldSl.Epoch) {
		// The copy held is the later revision: it goes up with the
		// refill. The same edit sealed again under a newer epoch is
		// taken: an admin sealed it so after a removal, and the copy
		// held may have been sealed by the kakel removed.
		return
	}
	t := taking{sl: sl, rec: rec}
	if ok && rec.Revision == heldRec.Revision && (rec.Writer != heldRec.Writer || rec.Time != heldRec.Time) {
		// Two edits at one revision, each sent to a relay the other
		// couldn't reach: the later one wins here, as on every kakel.
		// The same edit sealed again under a new epoch lost nothing.
		t.lost = s.lostWords(heldRec, rec)
	}
	s.taking = append(s.taking, t)
}

// apart reports whether a and b, two copies of a record at different
// revisions, were made apart rather than one on the other: the lower
// revision is the later edit. Edit times rise along a record's
// revisions (Member.Write), so a copy made on another is always later.
// Revision order alone would let a kakel that saved three times while
// one relay was away beat one edit made after them on the other.
func apart(a, b network.Record) bool {
	if a.Revision > b.Revision {
		a, b = b, a
	}
	return network.LaterEdit(a, b)
}

// clash settles two copies of a record made apart, the copy held and
// the relay's rel, each sent to a relay the other couldn't reach, as
// settle does: the later edit wins (network.LaterEdit). The kakel that
// wrote the winner signs it again one revision above the higher copy,
// keeping its edit time, and it waits in the outbox for every relay;
// so the relay holding the copy that lost has it written over, and the
// loser goes to the Window Log. Another kakel leaves the two be, never
// writing the loser over the winner (refill), until the winner's
// writer has: one kakel writes it again, not each, and the copy held
// stays as it is meanwhile.
func (s *syncer) clash(heldSl network.Sealed, heldRec network.Record, rel network.Sealed, relRec network.Record) {
	win, lose := heldRec, relRec
	if network.LaterEdit(relRec, heldRec) {
		win, lose = relRec, heldRec
	}
	if win.Writer != s.m.Info.Device {
		return
	}
	if _, err := s.resign(win, max(heldRec.Revision, relRec.Revision)+1, true); err != nil {
		s.rep.Problems = append(s.rep.Problems, fmt.Sprintf("The relay at %s holds a copy of %s made apart from this kakel's, and this kakel couldn't put the later one on top: %v.",
			s.c.Addr, whatRecord(win), err))
		return
	}
	s.rep.Lost = append(s.rep.Lost, s.lostWords(lose, win))
}

// gaveBefore reports whether a refill gave the relay synced with a
// copy of rec's record past rec already: offering rec again, it is no
// longer only away.
func (s *syncer) gaveBefore(rec network.Record) bool {
	return s.m.refilled[s.c.Addr][rec.ID] > rec.Revision
}

// away reports whether the relay synced with offers rec as a relay that
// was away while it changed: for each head naming a later revision of
// it, the relay holds an older head of that writer, its copy as old as
// the head beside it. A relay holding no head of the writer, or the
// newer one, is holding the record back, and is named.
func (s *syncer) away(rec network.Record) bool {
	for _, h := range s.heads {
		if h.Revisions[rec.ID] <= rec.Revision {
			continue
		}
		if seq := s.relayHeads[h.Writer]; seq == 0 || seq >= h.Seq {
			return false
		}
	}
	return true
}

// takeLeft keeps the relay's copy sl of a record a removed kakel wrote
// and no admin took over, when no copy of that record is held: an admin
// takes it over from the list of what removed kakels left
// (TakeOverRecord). It must open with a roster version that still lists
// its sealer, and the removed kakel's last head held here, checked
// against that version, must name it at its revision. A removed kakel's
// key, stolen, still signs: only what this kakel heard from it before
// the removal tells what it wrote then. A copy held is never replaced
// so: a removed kakel's key could otherwise undo an admin's take-over.
func (s *syncer) takeLeft(sl network.Sealed) {
	if _, have := s.ring[sl.Epoch]; !have {
		return
	}
	if _, ok, err := s.m.Store.Record(sl.ID); err != nil || ok {
		return
	}
	if s.hist == nil {
		hist, err := s.m.Store.History()
		if err != nil {
			return
		}
		heads, err := s.m.Store.Heads()
		if err != nil {
			return
		}
		s.hist, s.leftHeads = hist, heads
	}
	rec, now, ok := openLeft(s.r, s.hist, s.ring, sl)
	if !ok || now {
		return
	}
	if _, in := s.r.Device(rec.Writer); in {
		return
	}
	old, ok := listing(s.r, s.hist, sl)
	if !ok || !headNames(old, s.leftHeads, rec) {
		return
	}
	if err := s.m.Store.PutRecord(sl); err == nil {
		s.rep.Took++
	}
}

// headNames reports whether the head held of rec's writer, checked
// against old, a roster version that still lists that writer, names rec
// at its revision. A head the writer signed after it was removed never
// gets here: heads are kept only when they check against the roster held
// then.
func headNames(old *network.Roster, signed []network.SignedHead, rec network.Record) bool {
	for _, sh := range signed {
		h, err := network.OpenHead(old, sh)
		if err != nil || h.Writer != rec.Writer {
			continue
		}
		return h.Revisions[rec.ID] == rec.Revision
	}
	return false
}

// behind names, after a full pull, each record a head names at a later
// revision than this kakel holds, or that it lacks: the relay synced
// with held it back. A record the relay offered at that revision, which
// this kakel couldn't open yet, is not the relay's fault, and one said
// stale already is not said twice.
func (s *syncer) behind() {
	for _, l := range s.m.lags(s.r, s.ring, s.heads) {
		if s.stale[l.id] {
			continue
		}
		if rel, ok := s.relayHas[l.id]; ok && rel.Revision >= l.want {
			continue
		}
		s.stale[l.id] = true
		s.rep.Stale = append(s.rep.Stale, fmt.Sprintf("The relay at %s holds back %s: %s head names revision %d, and this kakel holds %s.",
			s.c.Addr, l.what, s.whose(l.writer, false), l.want, heldWords(l.held)))
	}
}

// heldWords says the revision held of a record, 0 for none.
func heldWords(rev uint64) string {
	if rev == 0 {
		return "none"
	}
	return fmt.Sprintf("revision %d", rev)
}

// lag is a record a head names at a later revision than the copy held.
type lag struct {
	id string
	// what names the record, as far as the copy held tells.
	what string
	// writer wrote the head, at revision want; held is the revision held,
	// 0 for none.
	writer     string
	want, held uint64
}

// lags lists the records heads names at a later revision than the copy
// held, or that no copy here holds (network.Heads.Missing). Only the
// head of a writer that may write the record counts, as in
// network.Heads.Check: a server's head naming a shared record says
// nothing. Of a record held by no copy only the kind of ID is known: an
// admin's head counts, and the head of the device whose own records
// have IDs like it.
func (m *Member) lags(r *network.Roster, ring network.Keyring, heads network.Heads) []lag {
	recs, err := m.Store.Records()
	if err != nil {
		return nil
	}
	held := map[string]uint64{}
	opened := map[string]network.Record{}
	for _, sl := range recs {
		held[sl.ID] = sl.Revision
		if _, rec, err := network.Unseal(r.Network, sl, ring); err == nil {
			opened[sl.ID] = rec
		}
	}
	writers := slices.Sorted(maps.Keys(heads))
	var out []lag
	for _, id := range heads.Missing(held) {
		rec, isOpen := opened[id]
		for _, w := range writers {
			want := heads[w].Revisions[id]
			if want <= held[id] {
				continue
			}
			if isOpen {
				probe := rec
				probe.Writer = w
				if network.Allowed(r, nil, probe) != nil {
					continue
				}
			} else if d, ok := r.Device(w); !ok || d.Role != network.RoleAdmin && !strings.HasPrefix(id, network.IDPrefix(w)) {
				continue
			}
			what := "record " + shortID(id)
			if isOpen {
				what = whatRecord(rec)
			}
			out = append(out, lag{id: id, what: what, writer: w, want: want, held: held[id]})
			break
		}
	}
	return out
}

// pending is one record's edits waiting in the outbox: all of them,
// oldest first, the newest, and base, the revision of the copy the
// first was made on.
type pending struct {
	edits []network.Sealed
	top   network.Sealed
	base  uint64
}

// pushOutbox sends this kakel's edits waiting, the newest of each
// record only, and then a new head of this kakel's. A relay copy past the
// copy the edits were made on is another kakel's edit: the two clash,
// and the edit made later wins (settle), once for each record in a
// sync. A relay copy that is one of the edits waiting was sent already,
// and its answer lost.
//
// A record the relay won't take is set aside, and its edits stay in the
// outbox (push.go). What each push gave leaves the outbox before the next
// goes up, so a stop between two sends nothing twice. The head goes with
// the last of those not refused before, as it names what went before: a stop before that leaves the
// relay a head that names too little, which the next one makes good.
func (s *syncer) pushOutbox(ctx context.Context) error {
	err := s.pushEdits(ctx)
	if s.owed && (err == nil || s.blames(err) != blamesRelay) {
		err = errors.Join(err, s.pushHead(ctx))
	}
	return err
}

// pushEdits is pushOutbox, but for a head still owed after it.
func (s *syncer) pushEdits(ctx context.Context) error {
	settled := map[string]bool{}
	for range mostRounds {
		out, err := s.m.Store.OutboxFor(s.c.Addr)
		if err != nil {
			return err
		}
		var order []string
		pend := map[string]*pending{}
		for _, sl := range out {
			p, ok := pend[sl.ID]
			if !ok {
				p = &pending{top: sl, base: sl.Revision - 1}
				pend[sl.ID] = p
				order = append(order, sl.ID)
			}
			p.edits = append(p.edits, sl)
			// Each edit is one revision up from the copy before, so the
			// lowest waiting is one above the copy they were made on.
			p.base = min(p.base, sl.Revision-1)
			if sl.Revision >= p.top.Revision {
				p.top = sl
			}
		}
		waits := map[string]bool{}
		for _, id := range order {
			waits[id] = true
		}
		s.keepAside(true, waits)
		again := false
		// up goes first, then retry, which the relay refused before.
		var up, retry []relay.PushedRecord
		for _, id := range order {
			p := pend[id]
			rel, known := s.relayHas[id]
			if known {
				if s.isOf(rel, p.edits) {
					// It took this edit already; its answer was lost.
					if err := s.m.Store.SentTo(s.c.Addr, rel); err != nil {
						s.rep.Problems = append(s.rep.Problems, fmt.Sprintf("Couldn't take a sent edit out of the outbox: %v.", err))
					}
					s.owed = true
					again = true
					continue
				}
				if rel.Revision > p.base && !s.stale[id] {
					if !settled[id] {
						settled[id] = true
						s.settle(p.top, rel)
						again = true
					}
					// Settled once in this sync already: it waits for the
					// next.
					continue
				}
			}
			base := p.base
			if known {
				base = rel.Revision
			}
			leave, refused := s.setAside(id, string(p.top.Sig))
			if leave {
				continue
			}
			top := p.top
			if top.Epoch != s.r.Epoch {
				// Sealed before the key changed: sealed again under the
				// new one, as the device that wrote it.
				if fresh, err := s.reseal(top); err == nil {
					top = fresh
				}
			}
			pr := relay.PushedRecord{Base: base, Sealed: top}
			if refused {
				retry = append(retry, pr)
			} else {
				up = append(up, pr)
			}
		}
		if again {
			continue
		}
		if len(up)+len(retry) == 0 {
			return nil
		}
		p := &pusher{s: s, took: s.editsWent, refuse: func(pr relay.PushedRecord, why string) {
			s.putAside(pr, string(pend[pr.Sealed.ID].top.Sig), why, true)
		}}
		parts := splitPush(up)
		last := len(parts) - 1
		for i, part := range append(parts, splitPush(retry)...) {
			var heads []network.SignedHead
			if i == last && len(p.clashed) == 0 && p.left == nil {
				var ids []string
				for _, pr := range part {
					ids = append(ids, pr.Sealed.ID)
				}
				head, err := s.nextHead(ids)
				if err != nil {
					return err
				}
				heads = append(heads, head)
			}
			went, err := p.send(ctx, part, heads)
			if err != nil {
				return fmt.Errorf("the relay at %s didn't take this kakel's edits: %w", s.c.Addr, err)
			}
			if went && len(heads) > 0 {
				s.headWent(heads[0])
			}
		}
		if p.left != nil {
			return fmt.Errorf("the relay at %s didn't take %d of this kakel's edits: %w", s.c.Addr, p.nLeft, p.left)
		}
		if len(p.clashed) == 0 {
			return nil
		}
		// Settled on the next round, against what it holds.
	}
	return fmt.Errorf("the relay at %s kept holding other revisions of this kakel's edits; they wait for the next sync", s.c.Addr)
}

// editsWent takes the edits in part, which the relay took, out of the
// outbox.
func (s *syncer) editsWent(part []relay.PushedRecord) {
	sls := make([]network.Sealed, len(part))
	for i, pr := range part {
		sls[i] = pr.Sealed
		s.relayHas[pr.Sealed.ID] = pr.Sealed
		delete(s.m.aside[s.c.Addr], pr.Sealed.ID)
	}
	if err := s.m.Store.SentTo(s.c.Addr, sls...); err != nil {
		s.rep.Problems = append(s.rep.Problems, fmt.Sprintf("Couldn't take a sent edit out of the outbox: %v.", err))
	}
	s.owed = true
	s.rep.Sent += len(part)
}

// isOf reports whether rel, the relay's copy of a record, is one of its
// edits waiting, or the newest of them sealed again under a new key, which
// is the copy held then.
func (s *syncer) isOf(rel network.Sealed, edits []network.Sealed) bool {
	if slices.ContainsFunc(edits, func(e network.Sealed) bool { return sameSealed(e, rel) }) {
		return true
	}
	held, ok, err := s.m.Store.Record(rel.ID)
	return err == nil && ok && sameSealed(held, rel) &&
		slices.ContainsFunc(edits, func(e network.Sealed) bool { return e.Revision == rel.Revision })
}

// settle decides a clash between this kakel's newest edit mine, waiting
// in the outbox, and the relay's copy theirs of the same record, past
// the copy the edits were made on. The edit made later in time wins
// (network.LaterEdit). When it is mine, it is signed again one revision
// above theirs, keeping its edit time, and waits alone in the outbox in
// place of the edits before it (network.Store.Settle): the next round
// pushes it on top of theirs, and if that push fails, the next sync
// still knows the copy it goes on, and sees a later edit on the relay
// as a clash. Theirs is said as lost. When theirs wins, it becomes the
// copy held, mine is said as lost and every edit of the record leaves
// the outbox. A copy that won't open loses to any edit.
func (s *syncer) settle(mine, theirs network.Sealed) {
	_, mineRec, err := network.Unseal(s.r.Network, mine, s.ring)
	if err != nil {
		s.rep.Problems = append(s.rep.Problems, fmt.Sprintf("An edit in the outbox won't open: %v.", err))
		return
	}
	theirRec, err := network.OpenRecord(s.r, s.ring, &mineRec, theirs)
	if err == nil && network.LaterEdit(theirRec, mineRec) {
		s.rep.Lost = append(s.rep.Lost, s.lostWords(mineRec, theirRec))
		if err := s.m.Store.GiveWay(theirs); err != nil {
			s.rep.Problems = append(s.rep.Problems, fmt.Sprintf("Couldn't keep %s from the relay: %v.", whatRecord(theirRec), err))
			return
		}
		if err := s.m.Store.Sent(mine); err != nil {
			s.rep.Problems = append(s.rep.Problems, fmt.Sprintf("Couldn't drop an edit that lost from the outbox: %v.", err))
		}
		return
	}
	if err == nil {
		s.rep.Lost = append(s.rep.Lost, s.lostWords(theirRec, mineRec))
	} else {
		s.rep.Mended = append(s.rep.Mended, fmt.Sprintf("The relay at %s held a copy of %s that won't open (%v): this kakel's edit goes over it.",
			s.c.Addr, whatRecord(mineRec), err))
	}
	if _, err := s.resign(mineRec, theirs.Revision+1, true); err != nil {
		s.rep.Problems = append(s.rep.Problems, fmt.Sprintf("Couldn't put this kakel's edit of %s on top of the relay's: %v.", whatRecord(mineRec), err))
	}
}

// mend writes over each copy on the relay that won't open, with the
// copy held: as it is when it is a higher revision, or signed again one
// revision above the junk when this kakel may write the record. Records
// with edits waiting were settled with the outbox. An error says the relay
// stopped answering, or ctx ended, before all were.
func (s *syncer) mend(ctx context.Context) error {
	for id, bad := range s.junk {
		if s.queued(id) {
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
		err := pushRecords(s.c, ctx, relay.RecordPush{Records: []relay.PushedRecord{{Base: bad.Revision, Sealed: up}}})
		if err != nil && !errors.Is(err, relay.ErrNetRefused) && !tooLarge(err) {
			return fmt.Errorf("the relay at %s holds copies that won't open, and didn't take this kakel's over them: %w", s.c.Addr, err)
		}
		if err != nil {
			s.rep.Mended = append(s.rep.Mended, fmt.Sprintf("The relay at %s holds a copy of %s that won't open, and didn't take this kakel's copy over it: %v.",
				s.c.Addr, whatRecord(heldRec), err))
			continue
		}
		s.relayHas[id] = up
		s.rep.Mended = append(s.rep.Mended, fmt.Sprintf("The relay at %s held a copy of %s that won't open: this kakel's copy went over it.",
			s.c.Addr, whatRecord(heldRec)))
	}
	return nil
}

// refill pushes back what the relay lacks of the copy held: each record
// it holds no copy of, or an older one, and each writer's head it holds
// an older one of. It runs after a full pull, when the relay's whole
// holding is known; a relay that restarted empty is filled again by
// whichever kakel reaches it first. An error says the relay stopped
// answering, or ctx ended, before it had all; what it took, it keeps. A
// record it won't take is set aside (push.go).
func (s *syncer) refill(ctx context.Context) error {
	recs, err := s.m.Store.Records()
	if err != nil {
		s.rep.Problems = append(s.rep.Problems, fmt.Sprintf("Couldn't read this kakel's copy: %v.", err))
		return nil
	}
	var up, retry []relay.PushedRecord
	lacking := map[string]bool{}
	for _, sl := range recs {
		rel, has := s.relayHas[sl.ID]
		if has && sameSealed(sl, rel) {
			continue
		}
		if s.queued(sl.ID) {
			continue
		}
		if _, bad := s.junk[sl.ID]; bad {
			continue
		}
		if sl.Epoch > s.r.Epoch || network.CheckSealed(s.r, sl) != nil {
			continue
		}
		base := uint64(0)
		if has {
			if sl.Revision == rel.Revision && sl.Epoch == rel.Epoch {
				s.split(rel)
				continue
			}
			if !(sl.Revision > rel.Revision || sl.Revision == rel.Revision && sl.Epoch > rel.Epoch) {
				continue
			}
			if sl.Revision > rel.Revision && s.apartFromHeld(sl, rel) {
				// The relay's copy was made apart from the copy held, and
				// later: it is never written over (clash).
				continue
			}
			base = rel.Revision
		}
		lacking[sl.ID] = true
		switch leave, refused := s.setAside(sl.ID, string(sl.Sig)); {
		case leave:
		case refused:
			retry = append(retry, relay.PushedRecord{Base: base, Sealed: sl})
		default:
			up = append(up, relay.PushedRecord{Base: base, Sealed: sl})
		}
	}
	s.keepAside(false, lacking)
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
	lacks := func(err error) error {
		return fmt.Errorf("the relay at %s lacks records this kakel holds, and has not taken them all back: %w", s.c.Addr, err)
	}
	p := &pusher{s: s, took: s.gave, refuse: func(pr relay.PushedRecord, why string) {
		s.putAside(pr, string(pr.Sealed.Sig), why, false)
	}}
	parts := splitPush(up)
	for i, part := range append(parts, splitPush(retry)...) {
		var last []network.SignedHead
		if i == len(parts)-1 && len(heads) == 1 {
			// The heads go last, as they name the records: a kakel that
			// syncs before all are there would take the relay for holding
			// some back.
			last = heads
		}
		went, err := p.send(ctx, part, last)
		if err != nil {
			return lacks(err)
		}
		if went && last != nil {
			heads = nil
		}
	}
	for _, pr := range p.clashed {
		s.rep.Problems = append(s.rep.Problems, fmt.Sprintf("The relay at %s didn't take back record %s: it holds another copy by now.", s.c.Addr, shortID(pr.Sealed.ID)))
	}
	// Each alone, as one may be as large as a push: it names everything
	// its writer wrote. One the relay won't take keeps none of the others
	// back.
	for _, sh := range heads {
		if err := pushRecords(s.c, ctx, relay.RecordPush{Heads: []network.SignedHead{sh}}); err != nil && s.blames(err) == blamesRelay {
			return lacks(err)
		}
	}
	if p.left != nil {
		return lacks(p.left)
	}
	return nil
}

// apartFromHeld reports whether the relay's copy rel was made apart
// from sl, the copy held, and later (apart). One that won't open is
// mended on its own.
func (s *syncer) apartFromHeld(sl, rel network.Sealed) bool {
	_, heldRec, err := network.Unseal(s.r.Network, sl, s.ring)
	if err != nil {
		return false
	}
	relRec, err := network.OpenRecord(s.r, s.ring, nil, rel)
	return err == nil && apart(heldRec, relRec)
}

// gave notes the records in part, which a refill gave the relay synced
// with, and those of them that went over an older copy (gaveBefore).
func (s *syncer) gave(part []relay.PushedRecord) {
	s.rep.Refilled += len(part)
	if s.m.refilled == nil {
		s.m.refilled = map[string]map[string]uint64{}
	}
	if s.m.refilled[s.c.Addr] == nil {
		s.m.refilled[s.c.Addr] = map[string]uint64{}
	}
	for _, pr := range part {
		delete(s.m.aside[s.c.Addr], pr.Sealed.ID)
		if pr.Base != 0 {
			s.m.refilled[s.c.Addr][pr.Sealed.ID] = pr.Sealed.Revision
		}
	}
}

// split settles a relay holding another copy of a record at the
// revision held: two edits of it went to two relays, each while the
// other relay was away. When the copy held wins (network.Newer, as take
// decides) and this kakel wrote it, it is written again one revision
// above the relay's, keeping its edit time, and waits in the outbox for
// every relay; so the relay holding the copy that lost has it written
// over, and every kakel ends up with the same. Only its writer does
// so, not every kakel that sees the two under its own name. When the
// relay's wins, take kept it already.
func (s *syncer) split(rel network.Sealed) {
	_, heldRec, ok := s.held(rel.ID)
	if !ok {
		return
	}
	relRec, err := network.OpenRecord(s.r, s.ring, nil, rel)
	if err != nil || !network.Newer(heldRec, relRec) {
		// Junk is mended on its own; a copy that wins was taken.
		return
	}
	if heldRec.Writer != s.m.Info.Device {
		// Its writer writes it again, when it syncs with this relay.
		return
	}
	if _, err := s.resign(heldRec, rel.Revision+1, true); err != nil {
		s.rep.Problems = append(s.rep.Problems, fmt.Sprintf("The relay at %s holds another copy of %s at the same revision, and this kakel may not write it again: %v.",
			s.c.Addr, whatRecord(heldRec), err))
		return
	}
	s.rep.Mended = append(s.rep.Mended, fmt.Sprintf("The relay at %s held another copy of %s at the same revision: this kakel's, made later, goes over it.",
		s.c.Addr, whatRecord(heldRec)))
}

// nextHead signs this kakel's next head, to go up with a push of the
// records sending: the revisions of the records it wrote last that the
// relay will hold once it takes the push (ownRevisions).
func (s *syncer) nextHead(sending []string) (network.SignedHead, error) {
	me := s.m.Info.Device
	revs, err := s.ownRevisions(sending)
	if err != nil {
		return network.SignedHead{}, err
	}
	seq := s.heads[me].Seq + 1
	if n := s.relayHeads[me]; n >= seq {
		seq = n + 1
	}
	return network.SignHead(s.r.Network, network.Head{Writer: me, Seq: seq, Revisions: revs}, s.m.Keys.Device)
}

// ownRevisions are the revisions of the records this kakel wrote last
// that the relay holds, once it has taken those sending. A record still
// waiting for it or set aside, and not in sending, is named as this
// kakel's head held names it, if at all: the copy held of it may yet lose
// a clash and give way, and a head naming it would then name more than any
// relay holds.
func (s *syncer) ownRevisions(sending []string) (map[string]uint64, error) {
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
	for _, id := range sending {
		delete(waiting, id)
	}
	prev := s.heads[me].Revisions
	revs := map[string]uint64{}
	for _, sl := range recs {
		if waiting[sl.ID] {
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

// wrote is who wrote a sealed copy of a record, by its signature.
type wrote struct{ sig, writer string }

// writer is who wrote sl, a copy held, "" when it won't open. It is
// remembered, as each head this kakel signs asks it of every record held.
func (s *syncer) writer(sl network.Sealed) string {
	if w, ok := s.m.writers[sl.ID]; ok && w.sig == string(sl.Sig) {
		return w.writer
	}
	_, rec, err := network.Unseal(s.r.Network, sl, s.ring)
	if err != nil {
		return ""
	}
	if s.m.writers == nil {
		s.m.writers = map[string]wrote{}
	}
	s.m.writers[sl.ID] = wrote{string(sl.Sig), rec.Writer}
	return rec.Writer
}

// resign signs rec again as this kakel's, at revision rev, seals it and
// keeps it as the copy held; with queue set, it waits in the outbox in
// place of the record's edits there.
// This kakel must be allowed to write it: a device seals again nothing
// of another's. An edit of this kakel's that won a clash (queue set)
// keeps its edit time, so it still counts as made when it was; a copy
// written again over junk is a new edit.
func (s *syncer) resign(rec network.Record, rev uint64, queue bool) (network.Sealed, error) {
	prev := rec
	next := rec
	next.Revision = rev
	if !queue {
		next.Time = max(time.Now().UnixMilli(), rec.Time+1)
	}
	next.Writer = s.m.Info.Device
	next.Body = slices.Clone(rec.Body)
	next.Unknown = slices.Clone(rec.Unknown)
	if err := network.Allowed(s.r, &prev, next); err != nil {
		return network.Sealed{}, err
	}
	sl, err := s.m.seal(s.r, next)
	if err != nil {
		return network.Sealed{}, err
	}
	if queue {
		// It may go below the copy held: that was this kakel's own edit,
		// never sent, on a copy the relay has gone past.
		if err := s.m.Store.Settle(sl); err != nil {
			return network.Sealed{}, err
		}
		return sl, nil
	}
	if err := s.m.Store.PutRecord(sl); err != nil {
		return network.Sealed{}, err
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
	network.KindPhone:         "the phone",
	network.KindPhoneSettings: "the phone settings",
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
	if relay.KeyRefused(err) {
		// It may have been away while this kakel replaced its keys.
		if tried, why := m.catchUpWithOld(ctx, c, rep); tried {
			if p, err = c.Rosters(ctx, after); err == nil {
				rep.Mended = append(rep.Mended, fmt.Sprintf("The relay at %s was away when this kakel's keys were replaced: "+
					"this kakel signed in with its old keys once to give it the roster versions it missed.", c.Addr))
			} else if why != nil {
				err = fmt.Errorf("%w (and with the old keys, kept for a relay that was away during a key replacement: %v)", err, why)
			} else {
				err = fmt.Errorf("%w (its old keys got in, but it still turns the keys in use away)", err)
			}
		}
	}
	if err != nil {
		return err
	}
	if bytes.Equal(c.Key, m.Keys.Device) {
		m.letsNewKeysIn(c.Addr)
	}
	if full {
		m.fillEarlier(p)
	}
	var errs []error
	for _, sr := range p.Rosters {
		err := m.takeRoster(ctx, sr, false)
		var wait *forkWaitsError
		if errors.As(err, &wait) {
			// Not taken now; the records are synced all the same.
			rep.Problems = append(rep.Problems, err.Error())
			break
		}
		if err != nil {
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
	parted := false
	if len(theirs) == 0 {
		push.Rosters = held
		if v, ok, err := m.Store.Vouch(); err == nil && ok {
			push.Vouch = &v
		}
	} else {
		last := theirs[len(theirs)-1]
		k := slices.IndexFunc(held, func(sr network.SignedRoster) bool { return bytes.Equal(sr.Data, last.Data) })
		if k < 0 {
			// It holds a chain that parted from the one held, as a relay
			// that was away while the recovery code took the network
			// back: it is given the chain held from where the two part,
			// and takes it only as network.Fork allows.
			k, parted = partedAt(held, theirs), true
		}
		if k < 0 || k == len(held)-1 {
			// It holds the newest held, or a chain this kakel can't follow
			// from: nothing to give.
			return false, nil
		}
		if push.Base, err = held[k].Version(); err != nil {
			return false, nil
		}
		push.Rosters = held[k+1:]
	}
	if _, err := c.PushRosters(ctx, push); err != nil {
		var ref *relay.NetRefusedError
		if parted && errors.As(err, &ref) {
			// Its chain wins, or neither may replace the other: the
			// versions it holds are checked as they are taken.
			return false, nil
		}
		return false, fmt.Errorf("the relay at %s lacks roster versions this kakel holds, and didn't take them back: %w", c.Addr, err)
	}
	return true, nil
}

// partedAt is the index in held of the newest version theirs holds too,
// where the two chains part; -1 when they share none.
func partedAt(held, theirs []network.SignedRoster) int {
	for k := len(held) - 1; k >= 0; k-- {
		if slices.ContainsFunc(theirs, func(sr network.SignedRoster) bool { return bytes.Equal(sr.Data, held[k].Data) }) {
			return k
		}
	}
	return -1
}

// takeRoster keeps a roster version from a relay or another kakel, along
// the chain held. One that would win a fork as the recovery key's is
// checked against the longest chain any relay in the roster holds
// first, so a relay that hides versions can't use a replaced recovery
// code to roll the network back. While any of them can't be read, the
// fork is not taken: it fails with a forkWaitsError, waits (WaitingFork)
// and is tried again on the next sync. In a meeting (meeting set), a
// fork is not checked at all while one waits already: the relays that
// can't be read would only hold the meeting up, and the syncs try again.
func (m *Member) takeRoster(ctx context.Context, sr network.SignedRoster, meeting bool) error {
	if parent, fork, err := m.Store.RecoveryFork(sr); err == nil && fork {
		if w := m.waiting(); meeting && w != nil {
			return &forkWaitsError{relays: w.relays, err: errors.New("it waits already")}
		}
		unread, err := m.widen(ctx, parent)
		if err != nil {
			return err
		}
		if len(unread) > 0 {
			m.noteWait(sr, parent, unread)
			relays := slices.Sorted(maps.Keys(unread))
			return &forkWaitsError{relays: relays, err: unread[relays[0]]}
		}
		// Every relay answered: the fork is taken or ruled out now,
		// and waits no more either way.
		defer m.dropWait(sr)
	}
	err := m.Store.PutRoster(sr)
	if errors.Is(err, network.ErrOlder) {
		return nil
	}
	if err == nil {
		m.dropWait(sr)
	}
	return err
}

// ForkWaitLong is how long a fork the recovery key signed waits on
// relays that can't be read before WaitingFork offers it to the user,
// to take anyway (TakeFork).
const ForkWaitLong = time.Hour

// nowIs is the clock SetNow set, nil for the wall clock. It is read
// from the app's goroutines while a test sets it, so it is atomic.
var nowIs atomic.Pointer[func() time.Time]

// Now is the time: the wall clock, or the one SetNow set.
func Now() time.Time {
	if f := nowIs.Load(); f != nil {
		return (*f)()
	}
	return time.Now()
}

// SetNow sets the clock Now reads, for the tests, and returns what
// puts the wall clock back.
func SetNow(f func() time.Time) (undo func()) {
	nowIs.Store(&f)
	return func() { nowIs.Store(nil) }
}

// forkWait is a fork the recovery key signed, not taken: the version
// sr, after parent, waiting since then on relays, which couldn't be
// read when it was last tried.
type forkWait struct {
	sr     network.SignedRoster
	parent uint64
	since  time.Time
	relays []string
}

// ForkWait is a fork the recovery key signed, waiting for the relays
// at Relays to be read, since Since.
type ForkWait struct {
	Relays []string
	Since  time.Time
}

// waiting is the fork waiting, nil for none.
func (m *Member) waiting() *forkWait {
	m.waitMu.Lock()
	defer m.waitMu.Unlock()
	return m.wait
}

// noteWait notes that sr, after parent, waits on the relays unread. A
// fork that waited already keeps the time it started waiting.
func (m *Member) noteWait(sr network.SignedRoster, parent uint64, unread map[string]error) {
	relays := slices.Sorted(maps.Keys(unread))
	m.waitMu.Lock()
	defer m.waitMu.Unlock()
	if m.wait != nil && bytes.Equal(m.wait.sr.Data, sr.Data) {
		m.wait.relays = relays
		return
	}
	m.wait = &forkWait{sr: sr, parent: parent, since: Now(), relays: relays}
}

// dropWait forgets the fork waiting when it is sr, taken now.
func (m *Member) dropWait(sr network.SignedRoster) {
	m.waitMu.Lock()
	defer m.waitMu.Unlock()
	if m.wait != nil && bytes.Equal(m.wait.sr.Data, sr.Data) {
		m.wait = nil
	}
}

// WaitingFork is the fork the recovery key signed that has waited
// ForkWaitLong or more on relays that can't be read, for Settings ›
// Network to offer: false when none has. A fork that is no fork any
// more, as the chain held moved on, is forgotten.
func (m *Member) WaitingFork() (ForkWait, bool) {
	w := m.waiting()
	if w == nil {
		return ForkWait{}, false
	}
	if _, fork, err := m.Store.RecoveryFork(w.sr); err != nil || !fork {
		m.dropWait(w.sr)
		return ForkWait{}, false
	}
	if Now().Sub(w.since) < ForkWaitLong {
		return ForkWait{}, false
	}
	return ForkWait{Relays: slices.Clone(w.relays), Since: w.since}, true
}

// ForkWaits reports whether a fork the recovery key signed waits, for
// however long.
func (m *Member) ForkWaits() bool { return m.waiting() != nil }

// TakeFork takes the fork waiting anyway, as the user asked once it
// waited ForkWaitLong: checked against the longest chain the relays
// that answer now hold, without the ones that don't. It returns the
// relays it went without. Nothing else ever takes a fork past a relay
// that can't be read.
func (m *Member) TakeFork(ctx context.Context) (without []string, err error) {
	w := m.waiting()
	if w == nil {
		return nil, errors.New("no recovery waits to be taken")
	}
	if _, fork, err := m.Store.RecoveryFork(w.sr); err != nil || !fork {
		m.dropWait(w.sr)
		return nil, errors.New("that recovery is no longer waiting")
	}
	r, err := m.Roster()
	if err != nil {
		return nil, err
	}
	var read []wider
	Aside(ctx, func() { read = m.readWider(ctx, r.Relays, w.parent) })
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	unread := m.keepWider(read)
	if err := m.Store.PutRoster(w.sr); err != nil {
		if errors.Is(err, network.ErrDropsCode) || errors.Is(err, network.ErrRosterFork) {
			// Ruled out by what the relays that answered hold: it
			// can never be taken, so it waits no more.
			m.dropWait(w.sr)
		}
		return slices.Sorted(maps.Keys(unread)), err
	}
	m.dropWait(w.sr)
	return slices.Sorted(maps.Keys(unread)), nil
}

// forkWaitsError says a roster version the recovery key signed, which
// would win a fork, is not taken yet: relays in the roster couldn't be
// read, and may hold the versions that rule it out.
type forkWaitsError struct {
	relays []string
	err    error
}

func (e *forkWaitsError) Error() string {
	return fmt.Sprintf("Can't check this roster against the relay at %s (%v); trying again later.", strings.Join(e.relays, " or "), e.err)
}

func (e *forkWaitsError) Unwrap() error { return e.err }

// widenEach is how long widen waits for each relay.
const widenEach = 10 * time.Second

// widen fetches the versions after parent from every relay in the
// roster, and keeps those that follow the chain held; a relay on the
// other side of a fork is read no further. It returns the relays that
// couldn't be read, by address, with why: a fork must not be taken
// without them, unless the user says so (TakeFork).
func (m *Member) widen(ctx context.Context, parent uint64) (map[string]error, error) {
	r, err := m.Roster()
	if err != nil {
		return nil, err
	}
	return m.keepWider(m.readWider(ctx, r.Relays, parent)), nil
}

// wider is what one relay holds after a version, or why it can't be read.
type wider struct {
	relay string
	pull  relay.RosterPull
	err   error
}

// readWider reads the versions after parent from each of rls, all at once:
// one that stalls keeps the others' from nobody.
func (m *Member) readWider(ctx context.Context, rls []network.Relay, parent uint64) []wider {
	out := make([]wider, len(rls))
	var wg sync.WaitGroup
	for i, rl := range rls {
		c := clientFor(rl, m.Keys.Device)
		wg.Go(func() {
			defer c.Close()
			each, cancel := context.WithTimeout(ctx, widenEach)
			defer cancel()
			p, err := c.Rosters(each, parent)
			out[i] = wider{rl.Address, p, err}
		})
	}
	wg.Wait()
	return out
}

// keepWider keeps what readWider read, and returns the relays it couldn't.
func (m *Member) keepWider(read []wider) map[string]error {
	unread := map[string]error{}
	for _, w := range read {
		if w.err != nil {
			unread[w.relay] = w.err
			continue
		}
		for _, sr := range w.pull.Rosters {
			if _, fork, err := m.Store.RecoveryFork(sr); err != nil || fork {
				break
			}
			if err := m.Store.PutRoster(sr); err != nil && !errors.Is(err, network.ErrOlder) {
				break
			}
		}
	}
	return unread
}
