package network

import (
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"time"
)

// The store keeps in memory what is in its folders, so reading or
// changing one record costs the same however many there are. The files are
// as they always were, and stay the truth: a folder is listed again when
// its time of change isn't the one this store left it with, so what
// another process wrote, or an older kakel, is seen.
//
// Two changes within one tick of the disk's clock leave the same time. So
// a folder that changed just before it was looked at is listed once more
// when folderSettles has gone by, and any folder after folderEvery.
const (
	folderSettles = 2 * time.Second
	folderEvery   = time.Minute
)

// folder is what one of the store's folders holds, as last listed and as
// this store changed it since.
type folder struct {
	// changed is the folder's time of change as last looked at, looked
	// when that was, and listed when every name was last read.
	changed, looked, listed time.Time
	// seqs are the copies on disk of each key, lowest first: the last is
	// the one held, and those before it are a crash's, not yet removed.
	// The outbox has no keys, and all its files are under "".
	seqs map[string][]uint64
	// sealed, heads and took are what is in the files of records and the
	// outbox, of heads and of outsent, by name, as far as they were read.
	// This store uses no name twice, so a file read once is read again only
	// when another process changed the folder. Nothing in them is changed, and what is handed out is a copy.
	sealed map[string]Sealed
	heads  map[string]SignedHead
	took   map[string]map[string]uint64
	// headSeqs are the Seqs of the heads in heads, as far as they were
	// asked for: reading one means reading every revision the head names.
	headSeqs map[string]uint64
	// edits are the outbox's files by the record they are of.
	edits map[string][]uint64
}

// seqName is the name of the file of key with seq.
func seqName(key string, seq uint64) string {
	if key == "" {
		return fmt.Sprint(seq)
	}
	return key + "~" + fmt.Sprint(seq)
}

// folder is what d holds, listed again when it may have changed.
func (s *Store) folder(d string) (*folder, error) {
	info, err := os.Stat(filepath.Join(s.dir, d))
	if err != nil {
		return nil, fmt.Errorf("network: read the store: %w", err)
	}
	now := time.Now()
	f := s.folders[d]
	if f != nil && f.changed.Equal(info.ModTime()) && now.Sub(f.listed) < folderEvery {
		settled := f.looked.Sub(f.changed) >= folderSettles
		if settled || now.Sub(f.looked) < folderSettles {
			return f, nil
		}
	}
	if f != nil && !f.changed.Equal(info.ModTime()) {
		// Changed by another process, which may have used a name again.
		f = nil
	}
	names, err := s.names(d)
	if err != nil {
		return nil, err
	}
	next := &folder{changed: info.ModTime(), looked: now, listed: now, seqs: make(map[string][]uint64, len(names)),
		sealed: map[string]Sealed{}, heads: map[string]SignedHead{}, took: map[string]map[string]uint64{}, headSeqs: map[string]uint64{}, edits: map[string][]uint64{}}
	for _, n := range names {
		key, seq, ok := splitSeq(n)
		if !ok || seqName(key, seq) != n || (key == "") != (d == dirOutbox) {
			continue
		}
		next.seqs[key] = append(next.seqs[key], seq)
		s.seq = max(s.seq, seq)
		if f == nil {
			continue
		}
		if sl, ok := f.sealed[n]; ok {
			next.sealed[n] = sl
		}
		if h, ok := f.heads[n]; ok {
			next.heads[n] = h
		}
		if seq, ok := f.headSeqs[n]; ok {
			next.headSeqs[n] = seq
		}
		if t, ok := f.took[n]; ok {
			next.took[n] = t
		}
	}
	for _, seqs := range next.seqs {
		slices.Sort(seqs)
	}
	if d == dirOutbox {
		for _, seq := range next.seqs[""] {
			sl, err := fromFile(s, d, seqName("", seq), next.sealed)
			if err != nil {
				return nil, err
			}
			next.edits[sl.ID] = append(next.edits[sl.ID], seq)
		}
	}
	s.folders[d] = next
	return next, nil
}

// left notes the time of change this store's own change left d with.
func (s *Store) left(d string, f *folder) {
	info, err := os.Stat(filepath.Join(s.dir, d))
	if err != nil {
		delete(s.folders, d)
		return
	}
	f.changed, f.looked = info.ModTime(), time.Now()
}

// fromFile is what the file called name in d holds: as read before, by
// name, or read now.
func fromFile[T any](s *Store, d, name string, read map[string]T) (T, error) {
	if v, ok := read[name]; ok {
		return v, nil
	}
	var v T
	if err := s.read(d, name, &v); err != nil {
		return v, err
	}
	read[name] = v
	return v, nil
}

// newest is the name of the copy held of key in d.
func (s *Store) newest(d, key string) (name string, ok bool, err error) {
	f, err := s.folder(d)
	if err != nil {
		return "", false, err
	}
	seqs := f.seqs[key]
	if len(seqs) == 0 {
		return "", false, nil
	}
	return seqName(key, seqs[len(seqs)-1]), true, nil
}

// newestEach is the copy held of every key in d, by key, where read is
// what was read of d's files.
func newestEach[T any](s *Store, d string, read func(*folder) map[string]T, clone func(T) T) ([]T, error) {
	f, err := s.folder(d)
	if err != nil {
		return nil, err
	}
	out := make([]T, 0, len(f.seqs))
	for _, key := range slices.Sorted(maps.Keys(f.seqs)) {
		seqs := f.seqs[key]
		v, err := fromFile(s, d, seqName(key, seqs[len(seqs)-1]), read(f))
		if err != nil {
			return nil, err
		}
		out = append(out, clone(v))
	}
	return out, nil
}

// heldRecord is the copy held of the record id, the store's own.
func (s *Store) heldRecord(id string) (Sealed, bool, error) {
	name, ok, err := s.newest(dirRecords, id)
	if err != nil || !ok {
		return Sealed{}, false, err
	}
	sl, err := fromFile(s, dirRecords, name, s.folders[dirRecords].sealed)
	return sl, err == nil, err
}

// heldHeadSeq is the Seq of the head held of writer, 0 for none or one
// that can't be read.
func (s *Store) heldHeadSeq(writer string) (uint64, error) {
	name, ok, err := s.newest(dirHeads, writer)
	if err != nil || !ok {
		return 0, err
	}
	f := s.folders[dirHeads]
	if seq, ok := f.headSeqs[name]; ok {
		return seq, nil
	}
	held, err := fromFile(s, dirHeads, name, f.heads)
	if err != nil {
		return 0, err
	}
	if h, err := decodeHead(held.Data); err == nil {
		f.headSeqs[name] = h.Seq
	}
	return f.headSeqs[name], nil
}

// PutRecords is PutRecord for each of sls, which are of records of their
// own, and says how each went. The files are written several at a time,
// as most of the time goes to waiting for the disk.
func (s *Store) PutRecords(sls []Sealed) []error {
	errs := make([]error, len(sls))
	s.mu.Lock()
	defer s.mu.Unlock()
	for i, sl := range sls {
		errs[i] = s.mayPut(sl)
	}
	f, err := s.folder(dirRecords)
	if err != nil {
		for i := range errs {
			errs[i] = err
		}
		return errs
	}
	seqs := make([]uint64, len(sls))
	var all sync.WaitGroup
	places := make(chan struct{}, writesAtOnce)
	for i, sl := range sls {
		if errs[i] != nil {
			continue
		}
		s.seq++
		seqs[i] = s.seq
		places <- struct{}{}
		all.Go(func() {
			defer func() { <-places }()
			errs[i] = s.write(dirRecords, seqName(sl.ID, seqs[i]), sl)
		})
	}
	all.Wait()
	for i, sl := range sls {
		if seqs[i] == 0 || errs[i] != nil {
			continue
		}
		f.sealed[seqName(sl.ID, seqs[i])] = sl.clone()
		was := slices.Clone(f.seqs[sl.ID])
		f.seqs[sl.ID] = append(f.seqs[sl.ID], seqs[i])
		if len(was) > 0 {
			errs[i] = s.remove(dirRecords, f, sl.ID, was)
		}
	}
	s.left(dirRecords, f)
	for i, sl := range sls {
		if seqs[i] != 0 && errs[i] != nil {
			// The name was taken by another process, say: on its own it
			// finds one that isn't.
			delete(s.folders, dirRecords)
			errs[i] = s.putRecord(sl)
		}
	}
	return errs
}

// writesAtOnce is how many files PutRecords writes at a time.
const writesAtOnce = 16

// writeNext writes v as "<key>~<seq>" with the next sequence number,
// moving past numbers another process took, and removes the older
// copies of key. key is empty for the outbox, whose entries are all
// kept.
func (s *Store) writeNext(d, key string, v any) error {
	f, err := s.folder(d)
	if err != nil {
		return err
	}
	for range 100 {
		s.seq++
		name := seqName(key, s.seq)
		err := s.write(d, name, v)
		if errors.Is(err, fs.ErrExist) {
			continue
		}
		if err != nil {
			// It may be there all the same (newfile.Write): the folder is
			// listed again.
			delete(s.folders, d)
			return err
		}
		f.seqs[key] = append(f.seqs[key], s.seq)
		switch v := v.(type) {
		case Sealed:
			f.sealed[name] = v.clone()
		case SignedHead:
			f.heads[name] = v.clone()
		case map[string]uint64:
			f.took[name] = maps.Clone(v)
		}
		if d == dirOutbox {
			id := f.sealed[name].ID
			f.edits[id] = append(f.edits[id], s.seq)
			s.left(d, f)
			return nil
		}
		return s.remove(d, f, key, slices.Clone(f.seqs[key][:len(f.seqs[key])-1]))
	}
	return fmt.Errorf("network: no free name in %s", d)
}

// remove removes the files of key with the numbers seqs from d, which f
// is, and notes the time of change that leaves. One that is gone already is
// fine.
func (s *Store) remove(d string, f *folder, key string, seqs []uint64) error {
	var errs []error
	gone := make(map[uint64]bool, len(seqs))
	for _, seq := range seqs {
		name := seqName(key, seq)
		if err := os.Remove(s.path(d, name)); err != nil && !errors.Is(err, fs.ErrNotExist) {
			errs = append(errs, err)
			continue
		}
		gone[seq] = true
		if d == dirOutbox {
			id := f.sealed[name].ID
			if f.edits[id] = lessSeqs(f.edits[id], map[uint64]bool{seq: true}); len(f.edits[id]) == 0 {
				delete(f.edits, id)
			}
		}
		delete(f.sealed, name)
		delete(f.heads, name)
		delete(f.headSeqs, name)
		delete(f.took, name)
	}
	if len(gone) > 0 {
		if f.seqs[key] = lessSeqs(f.seqs[key], gone); len(f.seqs[key]) == 0 {
			delete(f.seqs, key)
		}
	}
	s.left(d, f)
	return errors.Join(errs...)
}

// lessSeqs is seqs without those in gone.
func lessSeqs(seqs []uint64, gone map[uint64]bool) []uint64 {
	return slices.DeleteFunc(seqs, func(q uint64) bool { return gone[q] })
}

// Outbox returns the edits waiting, oldest first.
func (s *Store) Outbox() ([]Sealed, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.outbox(nil)
}

// OutboxFor returns the edits waiting for the relay at addr, oldest
// first: those it has not taken yet.
func (s *Store) OutboxFor(addr string) ([]Sealed, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	took, err := s.sentTo(addr)
	if err != nil {
		return nil, err
	}
	return s.outbox(took)
}

// outbox is the edits waiting that are past what took says was taken.
func (s *Store) outbox(took map[string]uint64) ([]Sealed, error) {
	f, err := s.folder(dirOutbox)
	if err != nil {
		return nil, err
	}
	out := make([]Sealed, 0, len(f.seqs[""]))
	for _, seq := range f.seqs[""] {
		if sl := f.sealed[seqName("", seq)]; took[sl.ID] < sl.Revision {
			out = append(out, sl.clone())
		}
	}
	return out, nil
}

// QueuedFor reports whether an edit of the record id waits for the relay
// at addr.
func (s *Store) QueuedFor(addr, id string) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	f, err := s.folder(dirOutbox)
	if err != nil || len(f.edits[id]) == 0 {
		return false, err
	}
	took, err := s.sentTo(addr)
	if err != nil {
		return false, err
	}
	return slices.ContainsFunc(f.edits[id], func(seq uint64) bool { return f.sealed[seqName("", seq)].Revision > took[id] }), nil
}

// dropEdits takes the edits of the record id that gone picks out of the
// outbox.
func (s *Store) dropEdits(id string, gone func(seq uint64, sl Sealed) bool) error {
	f, err := s.folder(dirOutbox)
	if err != nil {
		return err
	}
	var seqs []uint64
	for _, seq := range f.edits[id] {
		if gone(seq, f.sealed[seqName("", seq)]) {
			seqs = append(seqs, seq)
		}
	}
	if len(seqs) == 0 {
		return nil
	}
	return s.remove(dirOutbox, f, "", seqs)
}

// sentTo is what the relay at addr took of the outbox: the revision of
// each record, by ID. It is the store's own.
func (s *Store) sentTo(addr string) (map[string]uint64, error) {
	name, ok, err := s.newest(dirOutSent, sentName(addr))
	if err != nil || !ok {
		return nil, err
	}
	took, err := fromFile(s, dirOutSent, name, s.folders[dirOutSent].took)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	return took, err
}

// SentTo notes that the relay at addr took each of sls. Once every relay
// the newest roster lists has one, the record's entries at its revision
// or lower leave the outbox.
func (s *Store) SentTo(addr string, sls ...Sealed) error {
	r, _, err := s.Roster()
	if err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if r != nil && len(r.Relays) == 1 && r.Relays[0].Address == addr {
		// No other relay waits for them. A crash before all are out leaves
		// edits this relay holds, as it says when they are sent again.
		return s.sentLocked(sls)
	}
	held, err := s.sentTo(addr)
	if err != nil {
		return err
	}
	took, news := maps.Clone(held), false
	if took == nil {
		took = map[string]uint64{}
	}
	for _, sl := range sls {
		if took[sl.ID] < sl.Revision {
			took[sl.ID], news = sl.Revision, true
		}
	}
	if news {
		if err := s.writeNext(dirOutSent, sentName(addr), took); err != nil {
			return err
		}
	}
	return s.tidyLocked(r)
}

// Sent takes an edit out of the outbox for every relay: every entry
// for its ID at its revision or lower.
func (s *Store) Sent(sl Sealed) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.sentLocked([]Sealed{sl})
}

func (s *Store) sentLocked(sls []Sealed) error {
	f, err := s.folder(dirOutbox)
	if err != nil {
		return err
	}
	var seqs []uint64
	for _, sl := range sls {
		for _, seq := range f.edits[sl.ID] {
			if f.sealed[seqName("", seq)].Revision <= sl.Revision {
				seqs = append(seqs, seq)
			}
		}
	}
	if len(seqs) == 0 {
		return nil
	}
	return s.remove(dirOutbox, f, "", seqs)
}

func (s *Store) tidyLocked(r *Roster) error {
	if r == nil || len(r.Relays) == 0 {
		return nil
	}
	f, err := s.folder(dirOutbox)
	if err != nil {
		return err
	}
	took := make([]map[string]uint64, len(r.Relays))
	for i, rl := range r.Relays {
		if took[i], err = s.sentTo(rl.Address); err != nil {
			return err
		}
	}
	var errs []error
	var gone []uint64
	for _, seq := range f.seqs[""] {
		q := f.sealed[seqName("", seq)]
		if !slices.ContainsFunc(took, func(t map[string]uint64) bool { return t[q.ID] < q.Revision }) {
			gone = append(gone, seq)
		}
	}
	if len(gone) > 0 {
		errs = append(errs, s.remove(dirOutbox, f, "", gone))
	}
	// What a relay took of a record that waits for nobody any more says
	// nothing: forgotten, so the files stay small.
	sent, err := s.folder(dirOutSent)
	if err != nil {
		return errors.Join(append(errs, err)...)
	}
	for _, key := range slices.Collect(maps.Keys(sent.seqs)) {
		if sent, err = s.folder(dirOutSent); err != nil {
			return errors.Join(append(errs, err)...)
		}
		seqs := sent.seqs[key]
		if len(seqs) == 0 {
			continue
		}
		t, err := fromFile(s, dirOutSent, seqName(key, seqs[len(seqs)-1]), sent.took)
		if err != nil {
			continue
		}
		left := maps.Clone(t)
		maps.DeleteFunc(left, func(id string, _ uint64) bool { return len(f.edits[id]) == 0 })
		switch {
		case len(left) == 0:
			errs = append(errs, s.remove(dirOutSent, sent, key, slices.Clone(seqs)))
		case len(left) != len(t):
			errs = append(errs, s.writeNext(dirOutSent, key, left))
		}
	}
	return errors.Join(errs...)
}

// clone is a copy of s that shares nothing with it.
func (s Sealed) clone() Sealed {
	s.Nonce, s.Box, s.Sig = slices.Clone(s.Nonce), slices.Clone(s.Box), slices.Clone(s.Sig)
	return s
}

func (s SignedHead) clone() SignedHead {
	return SignedHead{Data: slices.Clone(s.Data), Sig: slices.Clone(s.Sig)}
}
