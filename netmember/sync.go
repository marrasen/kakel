package netmember

import (
	"bytes"
	"context"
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
	// Relay is the address of the relay synced with, and Where where it
	// is for a person (network.Relay.Where): a hub's Address is made up.
	Relay, Where string
	// rosterCurrent says that this kakel took all the roster versions the
	// relay gave: the roster held is no older than the relay's.
	rosterCurrent bool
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
	rep.Relay, rep.Where, rep.Waiting = again.Relay, again.Where, again.Waiting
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
var pushRecords = func(c *relay.NetworkClient, ctx context.Context, p relay.RecordPush) error {
	if f := pushIs.Load(); f != nil {
		return (*f)(p, func() error { return c.PushRecords(ctx, p) })
	}
	return c.PushRecords(ctx, p)
}

var pushIs atomic.Pointer[func(p relay.RecordPush, send func() error) error]

// SetPush has every push of records go through f, for the tests, which sends
// it with send or says what came of it itself. It returns what undoes it.
func SetPush(f func(p relay.RecordPush, send func() error) error) (undo func()) {
	pushIs.Store(&f)
	return func() { pushIs.Store(nil) }
}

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
	where := m.relayAt(c.Addr, c.Pin).Where()
	rep = SyncReport{Relay: c.Addr, Where: where}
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
	// The roster is as the relay has it: a refused question's yes goes,
	// unless a computer let this one in meanwhile.
	m.refusalSettles()
	// A removal started a new epoch: its key, wrapped for this kakel.
	if err := m.fetchKeys(ctx, c); err != nil {
		rep.Problems = append(rep.Problems, fmt.Sprintf("Couldn't take the new data key from the hub at %s: %v.", where, err))
	}
	s := &syncer{m: m, c: c, where: where, rep: &rep, relayHas: map[string]network.Sealed{}, relayHeads: map[string]uint64{},
		relayOwn: map[string]uint64{}, left: map[string]uint64{}, junk: map[string]network.Sealed{}, stale: map[string]bool{}}
	defer s.logAside()
	if err := s.load(); err != nil {
		return since, rep, err
	}
	s.dropAboveRoster()
	next, err = s.pull(ctx, since, &full)
	if err != nil {
		return since, rep, err
	}
	s.noteUnread(full)
	if s.full = full; full {
		if _, has := s.relayHeads[m.Info.Device]; !has {
			s.sawHead(network.Head{Writer: m.Info.Device})
		}
		// Only a full pull hands over every record the relay holds. One
		// that reads what changed lacks the rest, and would blame the
		// relay for records pulled before that this kakel couldn't open
		// yet.
		s.behind()
	}
	// A change to this kakel's own device record that couldn't be written
	// before, as it lacked the data key it may hold now, goes with this push.
	m.catchUpDevice(s.r, s.ring)
	var errs []error
	if err := s.pushOutbox(ctx); err != nil {
		errs = append(errs, err)
	}
	if err := s.mend(ctx); err != nil {
		return notAll(since, full), rep, errors.Join(append(errs, err)...)
	}
	if full {
		err := s.refill(ctx)
		if err == nil || s.blames(err) != blamesRelay {
			// Last, when the relay holds all it will of what the head names.
			err = errors.Join(err, s.nameOwn(ctx))
		}
		if err != nil {
			return 0, rep, errors.Join(append(errs, err)...)
		}
	}
	if s.unkept != nil {
		// Asked for again, as nothing else would until the next full sync.
		return notAll(since, full), rep, errors.Join(append(errs, s.unkept)...)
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
	return len(recordIDs(out))
}

// WaitingFor counts the records whose edits wait for the relay at addr,
// but for those it won't take (Aside).
func (m *Member) WaitingFor(addr string) int {
	out, err := m.Store.OutboxFor(addr)
	if err != nil {
		return 0
	}
	return len(recordIDs(slices.DeleteFunc(out, func(sl network.Sealed) bool { return m.aside[addr][sl.ID].edit })))
}

// SecretsOwed is what a relay owes of the synced passwords, notes and SSH keys
// (network.KindSecret), by record: Waiting, those whose edits wait for it,
// and Aside, those it won't take (push.go), which wait too, and may never go.
type SecretsOwed struct{ Waiting, Aside []string }

// SecretsWaiting counts, for each relay of the roster, the synced passwords
// and notes it owes. A relay that owes none is left out.
func (m *Member) SecretsWaiting() map[string]SecretsOwed {
	r, err := m.Roster()
	if err != nil {
		return nil
	}
	var out map[string]SecretsOwed
	for _, rl := range r.Relays {
		box, err := m.Store.OutboxFor(rl.Address)
		if err != nil {
			continue
		}
		box = slices.DeleteFunc(box, func(sl network.Sealed) bool { return sl.Kind != network.KindSecret })
		var waiting, aside []network.Sealed
		for _, sl := range box {
			if m.aside[rl.Address][sl.ID].edit {
				aside = append(aside, sl)
			} else {
				waiting = append(waiting, sl)
			}
		}
		if o := (SecretsOwed{Waiting: recordIDs(waiting), Aside: recordIDs(aside)}); len(o.Waiting)+len(o.Aside) > 0 {
			if out == nil {
				out = map[string]SecretsOwed{}
			}
			out[rl.Address] = o
		}
	}
	return out
}

// recordIDs are the records edits are of, each once, in order.
func recordIDs(out []network.Sealed) []string {
	var ids []string
	for _, sl := range out {
		ids = append(ids, sl.ID)
	}
	slices.Sort(ids)
	return slices.Compact(ids)
}

// syncer is one sync's work: the roster and keys it opens records with,
// and what it learnt of the relay.
type syncer struct {
	m *Member
	c *relay.NetworkClient
	// where is where the relay is, for a person, in what is said: a
	// hub's c.Addr is made up (network.Relay.Where).
	where string
	rep   *SyncReport
	r     *network.Roster
	ring  network.Keyring
	// heads are the heads held, opened.
	heads network.Heads
	// relayHas is the relay's copy of each record pulled, and relayHeads
	// the Seq of each writer's head it holds, as far as this sync read.
	relayHas   map[string]network.Sealed
	relayHeads map[string]uint64
	// full says this sync read everything the relay holds, so what is not in
	// relayHas it lacks.
	full bool
	// relayOwn is what the relay's head of this kakel's own names, as far as
	// this sync read, and left the revisions it holds of the records it
	// neither took nor refused in this sync (heads.go).
	relayOwn map[string]uint64
	left     map[string]uint64
	// unkept is why something of the relay's, or settled here, couldn't be
	// kept, nil for nothing: the sync fails then, and is made again.
	unkept error
	// junk are the relay's copies that won't open, by ID.
	junk map[string]network.Sealed
	// above are the relay's copies of synced secrets sealed with a secrets key
	// above the roster's, pulled after the roster was taken: the roster may
	// have changed meanwhile, so it is taken again before they are called junk
	// (lookAgain).
	above []network.Sealed
	// stale are the records the relay offered older than a head says,
	// said already.
	stale map[string]bool
	// unread are the synced secrets of the relay's sealed with a data key this
	// kakel hasn't got, and read those it took a copy of, in this sync
	// (noteUnread).
	unread, read map[string]bool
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
	// disowned says a copy at a lower revision than this kakel's head names
	// won over this kakel's (disown).
	disowned bool
	// refused are the records set aside in this sync.
	refused []refusal
	// rescuing, when set, says that copies of the network are put together for
	// a recovery (rescue.go), where no writer may be left to settle anything.
	// It takes the highest revision seen of each record that has to be written
	// again, by ID.
	rescuing map[string]uint64
}

// taking is a record of the relay's to be kept, in the clear too, the
// signature of the copy held that it goes over, and what is said once it is
// kept, "" for nothing.
type taking struct {
	sl   network.Sealed
	rec  network.Record
	over []byte
	lost string
}

// keepTaken keeps the records taking.
func (s *syncer) keepTaken() {
	for try := 0; len(s.taking) > 0; try++ {
		now := s.taking
		s.taking = nil
		sls, over := make([]network.Sealed, len(now)), make([][]byte, len(now))
		for i, t := range now {
			sls[i], over[i] = t.sl, t.over
		}
		for i, err := range s.m.Store.PutRecordsOver(sls, over) {
			t := now[i]
			switch {
			case (errors.Is(err, network.ErrChanged) || errors.Is(err, network.ErrOlder)) && try < 3:
				// Another process on this copy changed it meanwhile: decided
				// again on what is held now.
				s.take(t.sl)
				continue
			case err != nil:
				s.cantKeep(whatRecord(t.rec), err)
				continue
			}
			if t.lost != "" {
				s.rep.Lost = append(s.rep.Lost, t.lost)
			}
			s.rep.Took++
		}
	}
}

// cantKeep says that what, which came from the relay, couldn't be kept, as
// err says.
func (s *syncer) cantKeep(what string, err error) {
	s.rep.Problems = append(s.rep.Problems, fmt.Sprintf("Couldn't keep %s from the hub: %v.", what, err))
	if s.unkept == nil {
		s.unkept = fmt.Errorf("couldn't keep all that came from the hub at %s: %w", s.where, err)
	}
}

// load reads the roster, keys and heads held.
func (s *syncer) load() error {
	r, err := s.m.Roster()
	if err != nil {
		return err
	}
	ring, err := s.m.Store.Keyring(s.m.keys().Box)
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
			s.sawHead(h)
			if err := s.m.Store.PutHead(sh); err == nil {
				_ = s.heads.Add(h)
			}
		}
		s.takePage(p.Records)
		since = p.Revision
		if !p.More {
			return since, nil
		}
	}
}

// takePage takes the records of one page (take).
func (s *syncer) takePage(page []network.Sealed) {
	had := map[string]uint64{}
	for _, sl := range page {
		if rev, twice := had[sl.ID]; twice {
			// No sound relay says one twice. The newest counts, in whatever
			// order they come.
			s.keepTaken()
			if sl.Revision < rev {
				continue
			}
		}
		had[sl.ID] = sl.Revision
		s.relayHas[sl.ID] = sl
		if a, ok := s.m.aside[s.c.Addr][sl.ID]; ok {
			a.base = sl.Revision
			s.m.aside[s.c.Addr][sl.ID] = a
		}
		s.take(sl)
	}
	s.keepTaken()
}

// queued reports whether an edit of id waits in the outbox for the
// relay synced with.
func (s *syncer) queued(id string) bool {
	yes, err := s.m.Store.QueuedFor(s.c.Addr, id)
	return err == nil && yes
}

// waitsOn reports whether the relay's copy rec is the one this kakel's edits
// waiting for it were made on, or a later one: it holds nothing back then, as
// the copy the head names is still to be sent.
func (s *syncer) waitsOn(rec network.Record) bool {
	if !s.queued(rec.ID) {
		return false
	}
	out, err := s.m.Store.OutboxFor(s.c.Addr)
	if err != nil {
		return false
	}
	for _, sl := range out {
		if sl.ID == rec.ID && sl.Revision <= rec.Revision+1 {
			return true
		}
	}
	return false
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
		s.unreadSecret(sl)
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
	if sl.Kind == network.KindSecret {
		// Settled only with the secrets open (secretrecords.go).
		s.readSecret(sl)
		s.keepBeside(heldSl, ok, sl)
		return
	}
	// Checked even when it is the copy held: a relay serving the same
	// old copy again is still behind a head.
	if err := s.heads.Check(s.r, rec); err != nil {
		if s.rescuing != nil && (!ok || network.Newer(rec, heldRec)) {
			// Older than its writer's last word on it, but there may be no
			// newer one left.
			s.rescuing[sl.ID] = max(s.rescuing[sl.ID], s.named(sl.ID))
			s.taking = append(s.taking, taking{sl: sl, rec: rec, over: heldSl.Sig})
			return
		}
		if ok && rec.Revision < heldRec.Revision && network.LaterEdit(rec, heldRec) && s.heads.Check(s.r, heldRec) == nil {
			// Not an old copy: an edit made apart from the copy held,
			// and later, each sent to a relay the other couldn't reach.
			s.clash(heldSl, heldRec, sl, rec)
			return
		}
		if s.waitsOn(rec) || ok && sameSealed(heldSl, sl) && s.beats(heldSl, s.named(sl.ID)) {
			return
		}
		s.stale[sl.ID] = true
		if _, refused := s.m.aside[s.c.Addr][sl.ID]; refused && ok && rec.Revision < heldRec.Revision {
			// It said that it won't take the newer copy (putAside): it hides
			// nothing.
			return
		}
		if ok && s.heads.Check(s.r, heldRec) == nil && network.Newer(heldRec, rec) && s.away(rec) && !s.gaveBefore(rec) {
			// A relay that was away while the record changed, as the
			// home relay while picard took the edits: its heads are as
			// old as its copy, and this kakel holds the copy the newer
			// head names, which it gives the relay (refill).
			s.rep.Mended = append(s.rep.Mended, fmt.Sprintf("The hub at %s held revision %d of %s, from before a later edit: this kakel gives it its newer copy.",
				s.where, rec.Revision, whatRecord(rec)))
			return
		}
		s.rep.Stale = append(s.rep.Stale, fmt.Sprintf("The hub at %s offered revision %d of %s, older than a head says: refused (%v).",
			s.where, rec.Revision, whatRecord(rec), err))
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
	t := taking{sl: sl, rec: rec, over: heldSl.Sig}
	if ok && rec.Revision == heldRec.Revision && (rec.Writer != heldRec.Writer || rec.Time != heldRec.Time) {
		// Two edits at one revision, each sent to a relay the other
		// couldn't reach: the later one wins here, as on every kakel.
		// The same edit sealed again under a new epoch lost nothing.
		t.lost = s.lostWords(heldRec, rec)
	}
	s.taking = append(s.taking, t)
}

// keepBeside keeps the relay's copy sl of a synced secret beside the copy held,
// heldSl when ok, to be settled with the secrets open (secretrecords.go). One
// settled before, or the copy held, isn't kept again.
func (s *syncer) keepBeside(heldSl network.Sealed, ok bool, sl network.Sealed) {
	if ok && sameSealed(heldSl, sl) {
		return
	}
	var prev *network.Record
	if ok {
		if _, rec, err := network.Unseal(s.r.Network, heldSl, s.ring); err == nil {
			prev = &rec
		}
	}
	rec, err := network.OpenRecord(s.r, s.ring, prev, sl)
	if err != nil {
		if !errors.Is(err, network.ErrNoKey) {
			s.junk[sl.ID] = sl
		}
		return
	}
	if s.aboveRoster(rec) {
		// The roster was taken before this copy was pulled: another kakel may
		// have made a new secrets key since. Looked at again (lookAgain).
		s.above = append(s.above, sl)
		return
	}
	s.putBeside(sl)
}

// lookAgain takes the roster again, and looks again at each copy pulled that is
// sealed with a secrets key above the roster that was taken before it (above).
// One the roster taken now has a key for is kept beside, as any other. One
// above this roster too is junk (review/secrets-versions.md, row 16): the
// roster was taken after the copy was pulled, so no such key is. Where the
// roster can't be taken now, each is kept beside, to wait: the next sync,
// whose roster comes after it, tells.
func (s *syncer) lookAgain(ctx context.Context) {
	if len(s.above) == 0 {
		return
	}
	above := s.above
	s.above = nil
	var again SyncReport
	err := s.m.syncRoster(ctx, s.c, false, &again)
	s.rep.Problems = append(s.rep.Problems, again.Problems...)
	s.rep.Mended = append(s.rep.Mended, again.Mended...)
	r, rerr := s.m.Roster()
	if err != nil || rerr != nil || !again.rosterCurrent {
		for _, sl := range above {
			s.putBeside(sl)
		}
		return
	}
	if err := s.m.fetchKeys(ctx, s.c); err != nil {
		s.rep.Problems = append(s.rep.Problems, fmt.Sprintf("Couldn't take the new data key from the hub at %s: %v.", s.where, err))
	}
	for _, sl := range above {
		_, rec, err := network.Unseal(r.Network, sl, s.ring)
		if err != nil {
			s.putBeside(sl)
			continue
		}
		if epoch, err := network.SecretEpoch(rec.Body); err == nil && aboveRoster(r, epoch) {
			s.junk[sl.ID] = sl
			continue
		}
		s.putBeside(sl)
	}
}

// aboveRoster reports whether rec, a synced secret, is sealed with a secrets
// key above the roster's, now that the roster is the relay's: no such key is,
// so it is junk, and never waits (review/secrets-versions.md, row 16).
func (s *syncer) aboveRoster(rec network.Record) bool {
	if !s.rep.rosterCurrent {
		return false
	}
	epoch, err := network.SecretEpoch(rec.Body)
	return err == nil && aboveRoster(s.r, epoch)
}

// dropAboveRoster stops the copies kept beside that are sealed with a secrets
// key above the roster's from waiting, now that the roster is the relay's
// (aboveRoster): each is logged by its record's ID alone. So they can't hold an
// item back, or count towards the most records, for ever.
func (s *syncer) dropAboveRoster() {
	if !s.rep.rosterCurrent || s.r.Secrets == nil {
		return
	}
	beside, err := s.m.Store.Beside()
	if err != nil {
		return
	}
	for _, id := range slices.Sorted(maps.Keys(beside)) {
		var drop []network.Sealed
		for _, sl := range beside[id] {
			if _, rec, err := network.Unseal(s.r.Network, sl, s.ring); err == nil && s.aboveRoster(rec) {
				drop = append(drop, sl)
			}
		}
		if len(drop) == 0 {
			continue
		}
		if err := s.m.Store.SettledBeside(id, drop); err != nil {
			s.cantKeep(recordWords(network.KindSecret, id), err)
			continue
		}
		log.Printf("network: a copy of the synced secret %s is sealed with a key the roster never had: it is not taken", id)
	}
}

// putBeside keeps sl beside the copy held (keepBeside).
func (s *syncer) putBeside(sl network.Sealed) {
	switch kept, err := s.m.Store.PutBeside(sl); {
	case err != nil:
		s.cantKeep(recordWords(sl.Kind, sl.ID), err)
	case kept:
		s.rep.Took++
		s.m.secretsCame()
	}
}

// beaten is a copy held, by its signature, that won a clash with another kakel's
// at revision upTo, higher than its own.
type beaten struct {
	sig  string
	upTo uint64
}

// beat notes that sl, the copy held, won a clash with a copy at revision upTo.
// A head may name that one: a relay that offers sl then hides nothing.
func (s *syncer) beat(sl network.Sealed, upTo uint64) {
	if s.m.beat == nil {
		s.m.beat = map[string]beaten{}
	}
	if b := s.m.beat[sl.ID]; b.sig == string(sl.Sig) {
		upTo = max(upTo, b.upTo)
	}
	s.m.beat[sl.ID] = beaten{sig: string(sl.Sig), upTo: upTo}
}

// beats reports whether sl won over a copy at revision rev or higher.
func (s *syncer) beats(sl network.Sealed, rev uint64) bool {
	b, ok := s.m.beat[sl.ID]
	return ok && b.sig == string(sl.Sig) && rev <= b.upTo
}

// heldBeats reports whether rel is the copy held, and won over one at
// revision rev or higher.
func (s *syncer) heldBeats(rel network.Sealed, rev uint64) bool {
	held, ok, err := s.m.Store.Record(rel.ID)
	return err == nil && ok && sameSealed(held, rel) && s.beats(held, rev)
}

// named is the highest revision of the record id a head held names.
func (s *syncer) named(id string) (rev uint64) {
	for _, h := range s.heads {
		rev = max(rev, h.Revisions[id])
	}
	return rev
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
	win, lose, heldWins := heldRec, relRec, true
	if network.LaterEdit(relRec, heldRec) {
		win, lose, heldWins = relRec, heldRec, false
	}
	if s.rescuing != nil {
		s.rescuing[win.ID] = max(s.rescuing[win.ID], heldRec.Revision, relRec.Revision)
		if !heldWins {
			if err := s.m.Store.GiveWay(rel, heldSl.Sig); err != nil {
				s.cantKeep(whatRecord(relRec), err)
				return
			}
		}
		s.rep.Lost = append(s.rep.Lost, s.lostWords(lose, win))
		return
	}
	if win.Writer != s.m.Info.Device {
		if heldWins && relRec.Revision > heldRec.Revision {
			s.beat(heldSl, relRec.Revision)
		}
		return
	}
	if _, err := s.resign(win, max(heldRec.Revision, relRec.Revision)+1, true, heldSl.Sig); errors.Is(err, network.ErrChanged) {
		s.unsettled(win, err)
		return
	} else if err != nil {
		s.rep.Problems = append(s.rep.Problems, fmt.Sprintf("The hub at %s holds a copy of %s made apart from this kakel's, and this kakel couldn't put the later one on top: %v.",
			s.where, whatRecord(win), err))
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
		s.unreadSecret(sl)
		return
	}
	if _, ok, err := s.m.Store.Record(sl.ID); err != nil || ok && sl.Kind != network.KindSecret {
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
	if sl.Kind == network.KindSecret {
		// Kept beside, also over a copy held, and settled with the secrets
		// open: by the removed kakel's last head, as here (row 28 of
		// review/secrets-versions.md).
		s.readSecret(sl)
		if held, ok, err := s.m.Store.Record(sl.ID); err == nil && !(ok && sameSealed(held, sl)) {
			s.putBeside(sl)
		}
		return
	}
	old, ok := listing(s.r, s.hist, sl)
	if !ok || !headNames(old, s.leftHeads, rec) {
		return
	}
	switch err := s.m.Store.PutRecordsOver([]network.Sealed{sl}, [][]byte{nil})[0]; {
	case err == nil:
		s.rep.Took++
	case !errors.Is(err, network.ErrChanged):
		s.cantKeep(whatRecord(rec), err)
	}
}

// unreadSecret notes sl, a copy of the relay's that this kakel can't open as
// it lacks its data key, where it is a synced secret (noteUnread).
func (s *syncer) unreadSecret(sl network.Sealed) {
	if sl.Kind != network.KindSecret {
		return
	}
	if s.unread == nil {
		s.unread = map[string]bool{}
	}
	s.unread[sl.ID] = true
}

// readSecret notes that a copy of the synced secret sl was taken (noteUnread).
func (s *syncer) readSecret(sl network.Sealed) {
	if s.read == nil {
		s.read = map[string]bool{}
	}
	s.read[sl.ID] = true
}

// noteUnread keeps, in the store, the synced secrets the relay holds that this
// kakel couldn't take as it lacks their data key: a kakel let in after a
// removal has only the newest, and the relay's copies are sealed with the one
// before until a kakel that has it seals them again. The settling waits for
// them before it makes a new record of an item that may be one of them
// (settling.behind). A full pull says all that is unread; one that reads what
// changed adds to it, and takes out what it took.
func (s *syncer) noteUnread(full bool) {
	was, err := s.m.Store.SecretsUnread()
	if err != nil {
		log.Printf("network: read which synced passwords, notes and SSH keys the hub holds can't be read yet: %v", err)
		return
	}
	now := make(map[string]int64, len(s.unread))
	for id, at := range was {
		if !full && !s.read[id] {
			now[id] = at
		}
	}
	for id := range s.unread {
		if s.read[id] {
			continue
		}
		if at, ok := was[id]; ok {
			now[id] = at
		} else {
			now[id] = Now().UnixMilli()
		}
	}
	if maps.Equal(now, was) || len(now) == 0 && len(was) == 0 {
		return
	}
	if err := s.m.Store.PutSecretsUnread(now); err != nil {
		log.Printf("network: note the synced passwords, notes and SSH keys the hub holds that can't be read yet: %v", err)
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
		if rel, ok := s.relayHas[l.id]; ok && (rel.Revision >= l.want || s.heldBeats(rel, l.want)) {
			continue
		}
		s.stale[l.id] = true
		s.rep.Stale = append(s.rep.Stale, fmt.Sprintf("The hub at %s holds back %s: %s head names revision %d, and this kakel holds %s.",
			s.where, l.what, s.whose(l.writer, false), l.want, heldWords(l.held)))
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
			what := "record " + id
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
// relay a head that names too little, which the next one makes good. In a full
// sync a head that can't go with them waits for the end (nameOwn), as the
// relay may be given the rest of what it names.
func (s *syncer) pushOutbox(ctx context.Context) error {
	err := s.pushEdits(ctx)
	if s.owed && !s.full && (err == nil || s.blames(err) != blamesRelay) {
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
			if on, ok := s.m.settledOn[sl.ID]; ok && on.sig == string(sl.Sig) {
				// The copy it was made on is lower than the revisions tell.
				// Forgotten as kakel starts again: the other kakel finds the
				// clash then (take).
				p.base = min(p.base, on.base)
			}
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
			// onTop says that the edit goes on the relay's copy as it is,
			// made on it here.
			onTop := false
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
				if rel.Revision > p.base && p.top.Kind == network.KindSecret {
					heldSl, ok, _ := s.m.Store.Record(id)
					switch {
					case ok && sameSealed(heldSl, rel) && heldSl.Sealer == s.m.Info.Device:
						// The relay holds this kakel's copy held: the edits
						// below it are sent, as it was made on them.
						for _, e := range p.edits {
							if err := s.m.Store.SentTo(s.c.Addr, e); err != nil {
								s.rep.Problems = append(s.rep.Problems, fmt.Sprintf("Couldn't take a sent edit out of the outbox: %v.", err))
							}
						}
						continue
					case ok && heldSl.Sealer == s.m.Info.Device && heldSl.Revision > rel.Revision && s.m.Store.BesideSettled(rel):
						// The relay's copy was settled here, and the copy held is
						// what came of it, which a stop kept out of the outbox:
						// it goes in this edit's place, on top of the relay's.
						// Not decided by the clock: it holds the relay's copy
						// already, which an older edit waiting here doesn't
						// (#575).
						p.top, onTop = heldSl, true
					default:
						// Another kakel's copy, past the one this edit was made
						// on: it waits beside, and the edit with it, until the
						// secrets are open (secretrecords.go). Never decided by
						// the clock, also where a head says the relay holds the
						// record back.
						s.keepBeside(heldSl, ok, rel)
						continue
					}
				}
				if rel.Revision > p.base && !s.stale[id] && !onTop {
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
		if err := s.disown(); err != nil {
			return err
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
			var head *heading
			if i == last && len(p.clashed) == 0 && p.left == nil {
				var err error
				if head, err = s.nextHead(sendingOf(part)); err != nil {
					return err
				}
				if head != nil && !(head.here && s.full) {
					heads = append(heads, head.signed)
				}
			}
			went, err := p.send(ctx, part, heads)
			if err != nil {
				return fmt.Errorf("the hub at %s didn't take this kakel's edits: %w", s.where, err)
			}
			if went && len(heads) > 0 {
				s.headWent(head)
			}
		}
		if p.left != nil {
			return fmt.Errorf("the hub at %s didn't take %d of this kakel's edits: %w", s.where, p.nLeft, p.left)
		}
		if len(p.clashed) == 0 {
			return nil
		}
		// Settled on the next round, against what it holds.
	}
	return fmt.Errorf("the hub at %s kept holding other revisions of this kakel's edits; they wait for the next sync", s.where)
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
// edits waiting, or one of them sealed again under a new key.
func (s *syncer) isOf(rel network.Sealed, edits []network.Sealed) bool {
	if slices.ContainsFunc(edits, func(e network.Sealed) bool { return sameSealed(e, rel) }) {
		return true
	}
	if !slices.ContainsFunc(edits, func(e network.Sealed) bool { return e.Revision == rel.Revision }) {
		return false
	}
	relRec, err := network.OpenRecord(s.r, s.ring, nil, rel)
	return err == nil && slices.ContainsFunc(edits, func(e network.Sealed) bool {
		_, rec, err := network.Unseal(s.r.Network, e, s.ring)
		return err == nil && rec.Revision == relRec.Revision && sameEdit(rec, relRec)
	})
}

// sameEdit reports whether a and b are one edit of a record, signed again at
// another revision, maybe.
func sameEdit(a, b network.Record) bool {
	return a.ID == b.ID && a.Writer == b.Writer && a.Time == b.Time && a.Deleted == b.Deleted && bytes.Equal(a.Body, b.Body)
}

// settle decides a clash between this kakel's newest edit mine, waiting
// in the outbox, and the relay's copy theirs of the same record, past
// the copy the edits were made on. The edit made later in time wins
// (network.LaterEdit). When it is mine, it is signed again one revision
// above theirs, unless it is above already, keeping its edit time, and waits alone in the outbox in
// place of the edits before it (network.Store.Settle): the next round
// pushes it on top of theirs, and if that push fails, the next sync
// still knows the copy it goes on, and sees a later edit on the relay
// as a clash. Theirs is said as lost. When theirs wins, it becomes the
// copy held, mine is said as lost and every edit of the record leaves
// the outbox. A copy that won't open loses to any edit.
//
// The copy held may be past mine. One this kakel wrote is its newest edit,
// which a stop kept out of the outbox, and goes in mine's place. Another
// kakel's was made on mine and came from another relay, so mine is no edit
// to put on top of anything any more: unless theirs goes over that one too,
// the relay needs mine no longer, and the copy held is settled with theirs as
// any other (clash, refill).
func (s *syncer) settle(mine, theirs network.Sealed) {
	_, mineRec, err := network.Unseal(s.r.Network, mine, s.ring)
	if err != nil {
		s.rep.Problems = append(s.rep.Problems, fmt.Sprintf("An edit of %s in the outbox won't open: %v.", recordWords(mine.Kind, mine.ID), err))
		return
	}
	heldSl, heldRec, ok := s.held(mine.ID)
	past := ok && network.Newer(heldRec, mineRec) && !sameEdit(heldRec, mineRec)
	if past && heldRec.Writer == s.m.Info.Device {
		mine, mineRec, past = heldSl, heldRec, false
	}
	theirRec, err := network.OpenRecord(s.r, s.ring, &mineRec, theirs)
	if past && (err != nil || !network.LaterEdit(theirRec, heldRec) || theirRec.Revision < heldRec.Revision) {
		if err := s.m.Store.SentTo(s.c.Addr, mine); err != nil {
			s.rep.Problems = append(s.rep.Problems, fmt.Sprintf("Couldn't take an edit of %s out of the outbox: %v.", whatRecord(mineRec), err))
		}
		if err == nil && network.LaterEdit(theirRec, mineRec) {
			s.rep.Lost = append(s.rep.Lost, s.lostWords(mineRec, theirRec))
		}
		return
	}
	if err == nil && (network.LaterEdit(theirRec, mineRec) || past) {
		switch err := s.m.Store.GiveWay(theirs, heldSl.Sig); {
		case errors.Is(err, network.ErrChanged):
			s.unsettled(mineRec, err)
		case err != nil:
			s.cantKeep(whatRecord(theirRec), err)
		case past:
			s.rep.Lost = append(s.rep.Lost, s.lostWords(heldRec, theirRec))
		case !sameEdit(theirRec, mineRec):
			s.rep.Lost = append(s.rep.Lost, s.lostWords(mineRec, theirRec))
		}
		if _, now, ok := s.held(mine.ID); ok && now.Revision < s.heads[s.m.Info.Device].Revisions[mine.ID] {
			s.disowned = true
		}
		return
	}
	var werr error
	if mineRec.Revision > theirs.Revision {
		// It goes on top as it is. Another relay may hold it already: signed
		// again at a lower revision, it would be older there than it was.
		if werr = s.m.Store.Settle(mine, heldSl.Sig); werr == nil {
			if s.m.settledOn == nil {
				s.m.settledOn = map[string]settledOn{}
			}
			s.m.settledOn[mine.ID] = settledOn{sig: string(mine.Sig), base: theirs.Revision}
		}
	} else {
		_, werr = s.resign(mineRec, theirs.Revision+1, true, heldSl.Sig)
	}
	if werr != nil {
		s.unsettled(mineRec, werr)
		return
	}
	if err != nil {
		s.rep.Mended = append(s.rep.Mended, fmt.Sprintf("The hub at %s held a copy of %s that won't open (%v): this kakel's edit goes over it.",
			s.where, whatRecord(mineRec), err))
	} else if !sameEdit(theirRec, mineRec) {
		s.rep.Lost = append(s.rep.Lost, s.lostWords(theirRec, mineRec))
	}
}

// settledOn is the revision of the copy an edit, by its signature, goes on.
type settledOn struct {
	sig  string
	base uint64
}

// unsettled says that this kakel's edit rec couldn't be settled with the
// relay's copy, as err says: it waits, and the sync is made again.
func (s *syncer) unsettled(rec network.Record, err error) {
	if s.unkept == nil {
		s.unkept = fmt.Errorf("an edit wasn't settled with the hub at %s: %w", s.where, err)
	}
	if errors.Is(err, network.ErrChanged) {
		// Another process on this copy made an edit meanwhile.
		return
	}
	s.rep.Problems = append(s.rep.Problems, fmt.Sprintf("Couldn't put this kakel's edit of %s on top of the hub's: %v.", whatRecord(rec), err))
}

// mend writes over each copy on the relay that won't open, with the
// copy held: as it is when it is a higher revision, or signed again one
// revision above the junk when this kakel may write the record. Records
// with edits waiting were settled with the outbox. An error says the relay
// stopped answering, or ctx ended, before all were.
func (s *syncer) mend(ctx context.Context) error {
	s.lookAgain(ctx)
	for id, bad := range s.junk {
		if s.queued(id) {
			continue
		}
		heldSl, heldRec, ok := s.held(id)
		if !ok {
			s.rep.Mended = append(s.rep.Mended, fmt.Sprintf("The hub at %s holds a copy of %s that won't open, and this kakel has none to put in its place.",
				s.where, recordWords(bad.Kind, id)))
			continue
		}
		up := heldSl
		if heldSl.Revision <= bad.Revision || (heldSl.Revision == bad.Revision && heldSl.Epoch <= bad.Epoch) {
			again, err := s.resign(heldRec, bad.Revision+1, false, heldSl.Sig)
			if errors.Is(err, network.ErrChanged) {
				s.unsettled(heldRec, err)
				continue
			}
			if err != nil {
				s.rep.Mended = append(s.rep.Mended, fmt.Sprintf("The hub at %s holds a copy of %s that won't open, and this kakel may not write it again: %v.",
					s.where, whatRecord(heldRec), err))
				continue
			}
			up = again
		}
		err := pushRecords(s.c, ctx, relay.RecordPush{Records: []relay.PushedRecord{{Base: bad.Revision, Sealed: up}}})
		if err != nil && !errors.Is(err, relay.ErrNetRefused) && !tooLarge(err) {
			return fmt.Errorf("the hub at %s holds copies that won't open, and didn't take this kakel's over them: %w", s.where, err)
		}
		if err != nil {
			s.rep.Mended = append(s.rep.Mended, fmt.Sprintf("The hub at %s holds a copy of %s that won't open, and didn't take this kakel's copy over it: %v.",
				s.where, whatRecord(heldRec), err))
			continue
		}
		s.relayHas[id] = up
		s.rep.Mended = append(s.rep.Mended, fmt.Sprintf("The hub at %s held a copy of %s that won't open: this kakel's copy went over it.",
			s.where, whatRecord(heldRec)))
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
		if has && sl.Kind == network.KindSecret && !(sl.Revision > rel.Revision && s.m.Store.BesideSettled(rel)) {
			// The relay's copy is settled with the secrets open: until it
			// is, nothing goes over it (secretrecords.go).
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
			if sl.Revision > rel.Revision && sl.Kind != network.KindSecret && s.apartFromHeld(sl, rel) {
				// The relay's copy was made apart from the copy held, and
				// later: it is never written over (clash). Not so a synced
				// secret's: the relay's copy was settled here, with the
				// secrets open, and the copy held is what came of it (above),
				// whatever the clock says. A page a stop kept out of the
				// outbox goes so over a later one that holds nothing it
				// doesn't, which settles to it and is never written again.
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
	var heads []*heading
	held, err := s.m.Store.Heads()
	if err == nil {
		for _, sh := range held {
			h, err := network.OpenHead(s.r, sh)
			if err != nil || s.relayHeads[h.Writer] >= h.Seq {
				continue
			}
			heads = append(heads, &heading{signed: sh, head: h})
		}
	}
	lacks := func(err error) error {
		return fmt.Errorf("the hub at %s lacks records this kakel holds, and has not taken them all back: %w", s.where, err)
	}
	p := &pusher{s: s, took: s.gave, refuse: func(pr relay.PushedRecord, why string) {
		s.putAside(pr, string(pr.Sealed.Sig), why, false)
	}}
	parts := splitPush(up)
	for i, part := range append(parts, splitPush(retry)...) {
		var last []network.SignedHead
		if i == len(parts)-1 && len(heads) == 1 && s.canName(heads[0].head, sendingOf(part)) {
			// The heads go last, as they name the records: a kakel that
			// syncs before all are there would take the relay for holding
			// some back.
			last = append(last, heads[0].signed)
		}
		went, err := p.send(ctx, part, last)
		if err != nil {
			return lacks(err)
		}
		if went && last != nil {
			s.sawHead(heads[0].head)
			heads = nil
		}
	}
	for _, pr := range p.clashed {
		s.rep.Problems = append(s.rep.Problems, fmt.Sprintf("The hub at %s didn't take back %s: it holds another copy by now.", s.where, recordWords(pr.Sealed.Kind, pr.Sealed.ID)))
	}
	// Each alone, as one may be as large as a push: it names everything
	// its writer wrote. One the relay won't take keeps none of the others
	// back. One that names what the relay lacks stays here until it has it
	// (heads.go).
	for _, h := range heads {
		if !s.canName(h.head, nil) {
			continue
		}
		err := pushRecords(s.c, ctx, relay.RecordPush{Heads: []network.SignedHead{h.signed}})
		if err == nil {
			s.sawHead(h.head)
		} else if s.blames(err) == blamesRelay {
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
		s.relayHas[pr.Sealed.ID] = pr.Sealed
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
	heldSl, heldRec, ok := s.held(rel.ID)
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
	if _, err := s.resign(heldRec, rel.Revision+1, true, heldSl.Sig); errors.Is(err, network.ErrChanged) {
		s.unsettled(heldRec, err)
		return
	} else if err != nil {
		s.rep.Problems = append(s.rep.Problems, fmt.Sprintf("The hub at %s holds another copy of %s at the same revision, and this kakel may not write it again: %v.",
			s.where, whatRecord(heldRec), err))
		return
	}
	s.rep.Mended = append(s.rep.Mended, fmt.Sprintf("The hub at %s held another copy of %s at the same revision: this kakel's, made later, goes over it.",
		s.where, whatRecord(heldRec)))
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
// keeps it over the copy held, whose signature is over; with queue set, it
// waits in the outbox in place of the record's edits there.
// This kakel must be allowed to write it: a device seals again nothing
// of another's. An edit of this kakel's that won a clash (queue set)
// keeps its edit time, so it still counts as made when it was; a copy
// written again over junk is a new edit.
func (s *syncer) resign(rec network.Record, rev uint64, queue bool, over []byte) (network.Sealed, error) {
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
	sl, err := s.m.sealWith(s.r, s.ring, next)
	if err != nil {
		return network.Sealed{}, err
	}
	if queue {
		// It may go below the copy held: that was this kakel's own edit,
		// never sent, on a copy the relay has gone past.
		if err := s.m.Store.Settle(sl, over); err != nil {
			return network.Sealed{}, err
		}
		return sl, nil
	}
	if err := s.m.Store.PutRecordsOver([]network.Sealed{sl}, [][]byte{over})[0]; err != nil {
		return network.Sealed{}, err
	}
	return sl, nil
}

// reseal seals an edit of this kakel's again under the roster's epoch.
func (s *syncer) reseal(sl network.Sealed) (network.Sealed, error) {
	sr, rec, err := network.Unseal(s.r.Network, sl, s.ring)
	if err != nil {
		return network.Sealed{}, err
	}
	key, ok := s.ring[s.r.Epoch]
	if !ok {
		return network.Sealed{}, network.ErrNoKey
	}
	again, err := network.Seal(s.r, sr, key, s.m.Info.Device, s.m.keys().Device)
	if err != nil {
		return network.Sealed{}, err
	}
	if heldSl, heldRec, ok := s.held(sl.ID); !ok || heldRec.Revision != rec.Revision || !sameEdit(heldRec, rec) {
		// Another kakel's edit is held by now.
		return again, nil
	} else if err := s.m.Store.PutRecordsOver([]network.Sealed{again}, [][]byte{heldSl.Sig})[0]; err != nil {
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
	network.KindPhoneLock:     "the phone's lock",
	network.KindPhoneUnlock:   "the phone's unlock",
	network.KindSecret:        "the synced secret",
}

// whatRecord names a record in a sentence: its kind and its ID. Never what
// its body says, its name either: the sentences go to the log, and a body may
// be a secret's.
func whatRecord(rec network.Record) string { return recordWords(rec.Kind, rec.ID) }

// recordWords names the record id, of kind, as whatRecord does.
func recordWords(kind, id string) string {
	words := kindWords[kind]
	if words == "" {
		words = fmt.Sprintf("the %q record", kind)
	}
	return words + " " + id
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
// held. Where the relay turns out to hold another history than this kakel,
// or an older one, it is a full one (goesElsewhere): the recovery sheet may
// have settled the network under the number this kakel holds. A full one also fills in the versions before the first held,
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
				rep.Mended = append(rep.Mended, fmt.Sprintf("The hub at %s was away when this kakel's keys were replaced: "+
					"this kakel signed in with its old keys once to give it the roster versions it missed.", m.relayAt(c.Addr, c.Pin).Where()))
			} else if why != nil {
				err = fmt.Errorf("%w (and with the old keys, kept for a hub that was away during a key replacement: %v)", err, why)
			} else {
				err = fmt.Errorf("%w (its old keys got in, but it still turns the keys in use away)", err)
			}
		}
	}
	if err != nil {
		return err
	}
	if bytes.Equal(c.Key, m.keys().Device) {
		m.letsNewKeysIn(c.Addr)
	}
	if !full && m.goesElsewhere(ctx, c, r, p) {
		if p, err = c.Rosters(ctx, 0); err != nil {
			return err
		}
		full = true
	}
	if full {
		m.fillEarlier(p)
	}
	var errs []error
	_, err = m.takeRun(ctx, p.Rosters, c.Pin, false)
	var wait *forkWaitsError
	switch {
	case err == nil:
		rep.rosterCurrent = true
	case ctx.Err() != nil:
		return ctx.Err()
	case errors.As(err, &wait) || hubWaits(err):
		// Not taken now; the records are synced all the same.
		rep.Problems = append(rep.Problems, err.Error())
	default:
		m.sawOther(p.Rosters, err)
		errs = append(errs, fmt.Errorf("a roster version from the hub at %s doesn't check: %w", m.relayAt(c.Addr, c.Pin).Where(), err))
	}
	m.keepVouch(ctx, c, p, full)
	if full {
		refilled, err := m.refillRoster(ctx, c, p.Rosters)
		rep.RosterRefilled = refilled
		if err != nil {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

// elsewhereAgain is how long a relay that was found to hold another history
// than this kakel isn't read in full again for that, while neither changed, and
// how long one that doesn't say what its newest version is isn't asked again.
const elsewhereAgain = 30 * time.Second

// goesElsewhere reports whether the relay c reaches, which gave p as what it
// holds after r, the newest held, holds another history, or lacks r. Nothing
// else tells: one that took another version of the same number, or a lower one,
// has nothing to give after it.
func (m *Member) goesElsewhere(ctx context.Context, c *relay.NetworkClient, r *network.Roster, p relay.RosterPull) bool {
	var theirs []byte
	switch {
	case len(p.Rosters) > 0:
		first, err := openSigned(p.Rosters[0])
		if err != nil || first.Version == r.Version+1 && bytes.Equal(first.Prev, r.Hash()) {
			return false
		}
		theirs = first.Hash()
	case p.Top != nil:
		if bytes.Equal(p.Top.Hash, r.Hash()) {
			return false
		}
		theirs = p.Top.Hash
	case r.Version < 2 || !m.lookAgain("top "+string(c.Pin), r.Hash()):
		return false
	default:
		// An older relay doesn't say.
		q, err := c.Rosters(ctx, r.Version-1)
		if err != nil {
			return false
		}
		if len(q.Rosters) > 0 {
			if at, err := openSigned(q.Rosters[0]); err != nil || bytes.Equal(at.Hash(), r.Hash()) {
				return false
			}
		}
	}
	return m.lookAgain("all "+string(c.Pin), append(r.Hash(), theirs...))
}

// lookAgain reports whether what is at what is to be looked at again: it is
// another than last time, or elsewhereAgain went by.
func (m *Member) lookAgain(what string, at []byte) bool {
	m.lookedMu.Lock()
	defer m.lookedMu.Unlock()
	if was, ok := m.looked[what]; ok && bytes.Equal(was.at, at) && Now().Sub(was.when) < elsewhereAgain {
		return false
	}
	if m.looked == nil {
		m.looked = map[string]lookedAt{}
	}
	m.looked[what] = lookedAt{at: slices.Clone(at), when: Now()}
	return true
}

// lookedAt is what was looked at, and when.
type lookedAt struct {
	at   []byte
	when time.Time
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
		// With the recovery sheet's version goes its vouch: without that, a
		// relay that has no room for them all lets none of the old ones go.
		if v, ok, err := m.Store.Vouch(); err == nil && ok && v.Version > push.Base {
			push.Vouch = &v
		}
	}
	if _, err := c.PushRosters(ctx, push); err != nil {
		var ref *relay.NetRefusedError
		if parted && errors.As(err, &ref) {
			// Its chain wins, or neither may replace the other: the
			// versions it holds are checked as they are taken.
			return false, nil
		}
		return false, fmt.Errorf("the hub at %s lacks roster versions this kakel holds, and didn't take them back: %w", m.relayAt(c.Addr, c.Pin).Where(), err)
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

// takeRun keeps roster versions from a relay or another kakel, in order, along
// the chain held, and returns how many it took. Those that would win a fork as
// the recovery key signed one of them (network.ForkRun) are
// checked against the longest chain any relay in the roster holds
// first, so a relay that hides versions can't use a replaced recovery
// code to roll the network back. While any of them can't be read, the
// fork is not taken: it fails with a forkWaitsError, waits (WaitingFork)
// and is tried again on the next sync. In a meeting (meeting set), a
// fork is not checked at all while one waits already: the relays that
// can't be read would only hold the meeting up, and the syncs try again.
// A hub that the fork drops may stay silent: after ForkWaitLong the fork
// is taken without it, so a dead hub holds nothing up. A plain relay that it
// drops holds nothing up at all, once a hub that it keeps answered (letGo). One that the fork keeps has to answer.
//
// from is the pin of the relay the versions came from, nil for none: who
// may name a hub (putRun).
func (m *Member) takeRun(ctx context.Context, rs []network.SignedRoster, from []byte, meeting bool) (int, error) {
	if len(rs) == 0 {
		return 0, nil
	}
	if parent, run, err := m.Store.RecoveryFork(rs...); err == nil && run != nil {
		if w := m.waiting(); meeting && w != nil {
			return 0, &forkWaitsError{relays: w.relays, shown: m.whereAll(w.relays), err: errors.New("it waits already")}
		}
		unread, err := m.widen(ctx, parent)
		if err != nil {
			return 0, err
		}
		sr := run[len(run)-1]
		m.letGo(sr, unread)
		if len(unread) > 0 {
			m.noteWait(run, parent, unread)
			relays := slices.Sorted(maps.Keys(unread))
			if !m.deadLong(sr, relays) {
				return 0, &forkWaitsError{relays: relays, shown: m.whereAll(relays), err: unread[relays[0]]}
			}
			log.Printf("network: took the roster the recovery code signed without the hub at %s, which it drops, "+
				"and which hasn't answered for an hour", strings.Join(m.whereAll(relays), " or "))
		}
		// Every relay answered: the fork is taken or ruled out now,
		// and waits no more either way.
		defer m.dropWait(sr)
	}
	took, err := m.putRun(rs, from)
	if took > 0 && m.ForkWaits() {
		// What waits may be among them, or ruled out by them.
		_ = m.waitingFork()
	}
	return took, err
}

// letGo takes the plain relays that the fork sr takes off out of unread, when
// a hub that it keeps was read: a stolen computer may have added any number of
// them, and each would hold its own removal up.
func (m *Member) letGo(sr network.SignedRoster, unread map[string]error) {
	r, err := m.Roster()
	if err != nil {
		return
	}
	next, err := openSigned(sr)
	if err != nil {
		return
	}
	stays := func(rl network.Relay) bool { return next.RelayByPin(rl.Pin) != nil }
	if !slices.ContainsFunc(r.Relays, func(rl network.Relay) bool { return rl.Hub != nil && unread[rl.Address] == nil && stays(rl) }) {
		return
	}
	for _, rl := range r.Relays {
		if rl.Hub == nil && !stays(rl) {
			delete(unread, rl.Address)
		}
	}
}

// deadLong reports whether the fork sr has waited ForkWaitLong, and only on
// hubs it drops, unread by address. A relay that is no hub is waited for
// until the user says otherwise (TakeFork).
func (m *Member) deadLong(sr network.SignedRoster, unread []string) bool {
	w := m.waitOf(sr)
	if w == nil || Now().Sub(w.since) < ForkWaitLong {
		return false
	}
	r, err := m.Roster()
	if err != nil {
		return false
	}
	next, err := openSigned(sr)
	if err != nil {
		return false
	}
	return !slices.ContainsFunc(r.Relays, func(rl network.Relay) bool {
		return slices.Contains(unread, rl.Address) && (rl.Hub == nil || next.RelayByPin(rl.Pin) != nil)
	})
}

// SettleFork tries the forks waiting once more, as no sync may bring them
// again while the hub they drop is dead: the oldest first, and each by its
// own hour. It reports whether one was taken.
func (m *Member) SettleFork(ctx context.Context) (bool, error) {
	var errs []error
	for _, w := range m.waitingAll() {
		if _, run, err := m.Store.RecoveryFork(w.run...); err != nil || run == nil {
			m.dropWait(w.sr())
			continue
		}
		_, err := m.takeRun(ctx, w.run, nil, false)
		var wait *forkWaitsError
		switch {
		case err == nil:
			return true, errors.Join(errs...)
		case errors.As(err, &wait):
		default:
			errs = append(errs, err)
		}
	}
	return false, errors.Join(errs...)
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

// forkWait is a fork the recovery key signed, not taken: the versions
// run, after parent, the last of which it signed, waiting since then on
// relays, which couldn't be read when it was last tried.
type forkWait struct {
	run    []network.SignedRoster
	parent uint64
	since  time.Time
	relays []string
}

// sr is the version the recovery key signed.
func (w *forkWait) sr() network.SignedRoster { return w.run[len(w.run)-1] }

// ForkWait is a fork the recovery key signed, waiting for the relays
// at Relays to be read, since Since.
type ForkWait struct {
	Relays []string
	Since  time.Time
}

// waitKept is a forkWait as hubsFile keeps it. Waited is how long it has
// been tried for: the time this kakel was off doesn't count, as nothing was
// tried then.
type waitKept struct {
	Roster network.SignedRoster `json:"roster"`
	// Before are the versions between Parent and Roster, none for most.
	Before []network.SignedRoster `json:"before,omitempty"`
	Parent uint64                 `json:"parent"`
	Waited time.Duration          `json:"waitedNs"`
	Relays []string               `json:"relays"`
}

// mostWaits is how many forks wait at once. One more is not noted, rather
// than an older one forgotten: that one's hour would start over, and two
// that take turns would never end.
const mostWaits = 8

// waiting is the fork that has waited longest, nil for none.
func (m *Member) waiting() *forkWait {
	if ws := m.waitingAll(); len(ws) > 0 {
		return ws[0]
	}
	return nil
}

// waitingAll are the forks waiting, the oldest first.
func (m *Member) waitingAll() []*forkWait {
	m.waitMu.Lock()
	defer m.waitMu.Unlock()
	return slices.Clone(m.waitingLocked())
}

// waitOf is how sr waits, nil when it doesn't.
func (m *Member) waitOf(sr network.SignedRoster) *forkWait {
	for _, w := range m.waitingAll() {
		if bytes.Equal(w.sr().Data, sr.Data) {
			return w
		}
	}
	return nil
}

// waitingLocked are the forks waiting with waitMu held: it reads what was
// kept the first time.
func (m *Member) waitingLocked() []*forkWait {
	if !m.waitsRead {
		m.waitsRead = true
		for _, w := range m.readHubs().Waits {
			if w.Waited >= 0 {
				m.waits = append(m.waits, &forkWait{run: append(slices.Clone(w.Before), w.Roster), parent: w.Parent, since: Now().Add(-w.Waited), relays: w.Relays})
			}
		}
	}
	return m.waits
}

// keepWaitsLocked keeps the forks waiting, or that none does, for the next
// start.
func (m *Member) keepWaitsLocked() {
	if err := m.changeHubs(func(k *hubsKept) bool {
		if len(m.waits) == 0 && len(k.Waits) == 0 {
			return false
		}
		k.Waits = nil
		for _, w := range m.waits {
			k.Waits = append(k.Waits, waitKept{Roster: w.sr(), Before: w.run[:len(w.run)-1], Parent: w.parent, Waited: max(0, Now().Sub(w.since)), Relays: w.relays})
		}
		return true
	}); err != nil {
		log.Printf("network: keep since when a recovery waits: %v", err)
	}
}

// noteWait notes that run, after parent, waits on the relays unread. Each
// fork has a clock of its own: one that waited already keeps the time it
// started waiting, also when another came meanwhile.
func (m *Member) noteWait(run []network.SignedRoster, parent uint64, unread map[string]error) {
	relays := slices.Sorted(maps.Keys(unread))
	m.waitMu.Lock()
	defer m.waitMu.Unlock()
	ws := m.waitingLocked()
	if i := slices.IndexFunc(ws, func(w *forkWait) bool { return bytes.Equal(w.sr().Data, run[len(run)-1].Data) }); i >= 0 {
		ws[i] = &forkWait{run: ws[i].run, parent: ws[i].parent, since: ws[i].since, relays: relays}
	} else {
		if len(ws) >= mostWaits {
			// Those ruled out meanwhile make room.
			m.waits = slices.DeleteFunc(ws, func(w *forkWait) bool {
				_, run, err := m.Store.RecoveryFork(w.run...)
				return err != nil || run == nil
			})
		}
		if len(m.waits) >= mostWaits {
			log.Printf("network: %d rosters the recovery code signed wait already, so one more is left until one of them is settled", mostWaits)
			return
		}
		m.waits = append(m.waits, &forkWait{run: slices.Clone(run), parent: parent, since: Now(), relays: relays})
	}
	m.keepWaitsLocked()
}

// dropWait forgets the fork sr, taken or ruled out now.
func (m *Member) dropWait(sr network.SignedRoster) {
	m.waitMu.Lock()
	defer m.waitMu.Unlock()
	ws := m.waitingLocked()
	if i := slices.IndexFunc(ws, func(w *forkWait) bool { return bytes.Equal(w.sr().Data, sr.Data) }); i >= 0 {
		m.waits = slices.Delete(ws, i, i+1)
		m.keepWaitsLocked()
	}
}

// waitingFork is the fork that has waited longest, nil for none. One that is
// no fork any more, as the chain held moved on, is forgotten.
func (m *Member) waitingFork() *forkWait {
	for _, w := range m.waitingAll() {
		if _, run, err := m.Store.RecoveryFork(w.run...); err == nil && run != nil {
			return w
		}
		m.dropWait(w.sr())
	}
	return nil
}

// WaitingFork is the fork the recovery key signed that has waited
// ForkWaitLong or more on relays that can't be read, for Settings ›
// Network to offer: false when none has. A fork that is no fork any
// more, as the chain held moved on, is forgotten.
func (m *Member) WaitingFork() (ForkWait, bool) {
	w := m.waitingFork()
	if w == nil {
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
// that can't be read and that it keeps.
func (m *Member) TakeFork(ctx context.Context) (without []string, err error) {
	if !m.ForkWaits() {
		return nil, errors.New("no recovery waits to be taken")
	}
	w := m.waitingFork()
	if w == nil {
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
	if _, err := m.Store.PutRun(w.run, nil); err != nil {
		if errors.Is(err, network.ErrDropsCode) || errors.Is(err, network.ErrRosterFork) {
			// Ruled out by what the relays that answered hold: it
			// can never be taken, so it waits no more.
			m.dropWait(w.sr())
		}
		return slices.Sorted(maps.Keys(unread)), err
	}
	m.dropWait(w.sr())
	return slices.Sorted(maps.Keys(unread)), nil
}

// forkWaitsError says a roster version the recovery key signed, which
// would win a fork, is not taken yet: relays in the roster couldn't be
// read, and may hold the versions that rule it out.
type forkWaitsError struct {
	// relays are their addresses, and shown where they are for a
	// person: a hub's address is made up (network.Relay.Where).
	relays, shown []string
	err           error
}

func (e *forkWaitsError) Error() string {
	return fmt.Sprintf("Can't check this roster against the hub at %s (%v); trying again later.", strings.Join(e.shown, " or "), e.err)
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
	rl   network.Relay
	pull relay.RosterPull
	err  error
	// at is when it was read, for the recovery sheet: what it holds back for
	// that (relay.RosterPull.Held) counts from then.
	at time.Time
}

// readWider reads the versions after parent from each of rls, all at once:
// one that stalls keeps the others' from nobody.
func (m *Member) readWider(ctx context.Context, rls []network.Relay, parent uint64) []wider {
	out := make([]wider, len(rls))
	var wg sync.WaitGroup
	for i, rl := range rls {
		c := m.clientAs(rl, m.keys().Device)
		wg.Go(func() {
			defer c.Close()
			each, cancel := context.WithTimeout(ctx, widenEach)
			defer cancel()
			p, err := c.Rosters(each, parent)
			out[i] = wider{rl: rl, pull: p, err: err}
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
			unread[w.rl.Address] = w.err
			continue
		}
		if _, run, err := m.Store.RecoveryFork(w.pull.Rosters...); err != nil || run != nil {
			continue
		}
		// What follows the chain held is kept, and the rest is another side.
		_, _ = m.putRun(w.pull.Rosters, w.rl.Pin)
	}
	return unread
}
