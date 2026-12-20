package network

import (
	"bytes"
	"cmp"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/marrasen/kakel/internal/newfile"
)

// The store keeps in memory what is in its folders, so reading or
// changing one record costs the same however many there are. The files are
// as they always were, and stay the truth: a folder is listed again when
// its mark (storelock.go) or its time of change says another process wrote
// there, and before every write that isn't the first on a list.
//
// A kakel from before the marks is known only by the folder's time, and two
// changes within one tick of the disk's clock leave the same. So a folder
// that changed just before it was looked at is listed once more when
// folderSettles has gone by, and any folder after folderEvery.
const (
	folderSettles = 2 * time.Second
	folderEvery   = time.Minute
)

// folder is what one of the store's folders holds, as last listed and as
// this store changed it since.
type folder struct {
	// mark is the folder's mark as it was listed or as this store left it.
	// changed is its time of change as last looked at, looked when that was,
	// and listed when every name was last read.
	mark                    uint64
	changed, looked, listed time.Time
	// ours says this store changed the folder since it was listed, gone that
	// a file in the list was gone, and loose that it was listed without the
	// lock.
	ours, gone, loose bool
	// files are the size and time of each file this store has read or
	// written, by name: another process may have used a name again.
	files map[string]fileIs
	// seqs are the copies on disk of each key, lowest first: the last is
	// the one held, and those before it are a crash's, not yet removed.
	// The outbox has no keys, and all its files are under "".
	seqs map[string][]uint64
	// sealed, heads and took are what is in the files of records and the
	// outbox, of heads and of outsent, by name, as far as they were read.
	// Nothing in them is changed, and what is handed out is a copy.
	sealed map[string]Sealed
	heads  map[string]SignedHead
	took   map[string]map[string]uint64
	// headSeqs are the Seqs of the heads in heads, as far as they were
	// asked for: reading one means reading every revision the head names.
	headSeqs map[string]uint64
	// edits are the outbox's files by the record they are of.
	edits map[string][]uint64
}

// fileIs is what tells a file from another under its name.
type fileIs struct {
	size int64
	at   time.Time
}

// entry is a file in a folder, by its name without .json.
type entry struct {
	name string
	de   os.DirEntry
}

// is is what e is now.
func (e entry) is() (fileIs, bool) {
	info, err := e.de.Info()
	if err != nil {
		return fileIs{}, false
	}
	return fileIs{info.Size(), info.ModTime()}, true
}

// look notes the folder's time of change.
func (f *folder) look(dir, d string) {
	f.looked = time.Now()
	if info, err := os.Stat(filepath.Join(dir, d)); err == nil {
		f.changed = info.ModTime()
	}
}

// seqName is the name of the file of key with seq.
func seqName(key string, seq uint64) string {
	if key == "" {
		return fmt.Sprint(seq)
	}
	return key + "~" + fmt.Sprint(seq)
}

// stands reports whether what f says of d still holds, where mark is d's
// mark now.
func (s *Store) stands(d string, f *folder, mark uint64) (bool, error) {
	if s.hold != nil && s.hold.listed[d] {
		return true, nil
	}
	info, err := os.Stat(filepath.Join(s.dir, d))
	if err != nil {
		return false, fmt.Errorf("network: read the store: %w", err)
	}
	now := time.Now()
	if f.gone || f.loose || f.mark != mark || !f.changed.Equal(info.ModTime()) || now.Sub(f.listed) >= folderEvery {
		return false, nil
	}
	if !f.ours && f.looked.Sub(f.changed) >= folderSettles {
		return true, nil
	}
	// Only a kakel from before the marks may have changed it unseen. A read
	// is as of a moment ago then; a write makes sure.
	return s.hold == nil && now.Sub(f.looked) < folderSettles, nil
}

// folder is what d holds, listed again when it may have changed.
func (s *Store) folder(d string) (*folder, error) {
	f := s.folders[d]
	mark := s.marksNow().markOf(d)
	if f != nil {
		ok, err := s.stands(d, f, mark)
		if err != nil {
			return nil, err
		}
		if ok {
			if s.hold != nil {
				s.hold.listed[d] = true
			}
			return f, nil
		}
	}
	if f != nil && s.sameNames(d, f, mark) {
		return f, nil
	}
	next := &folder{files: map[string]fileIs{}, sealed: map[string]Sealed{}, heads: map[string]SignedHead{},
		took: map[string]map[string]uint64{}, headSeqs: map[string]uint64{}, edits: map[string][]uint64{}}
	next.look(s.dir, d)
	next.listed = next.looked
	es, m, all, err := s.entries(d)
	if err != nil {
		return nil, err
	}
	next.mark, next.loose = m.markOf(d), !all
	next.seqs = make(map[string][]uint64, len(es))
	for _, e := range es {
		key, seq, ok := splitSeq(e.name)
		if !ok || seqName(key, seq) != e.name || (key == "") != (d == dirOutbox) {
			continue
		}
		next.seqs[key] = append(next.seqs[key], seq)
		s.seq = max(s.seq, seq)
		if f != nil {
			f.handOn(next, e)
		}
	}
	for _, seqs := range next.seqs {
		slices.Sort(seqs)
	}
	if d == dirOutbox {
		for _, seq := range next.seqs[""] {
			sl, err := fromFile(s, d, next, seqName("", seq), next.sealed)
			if err != nil {
				return nil, err
			}
			next.edits[sl.ID] = append(next.edits[sl.ID], seq)
		}
	}
	s.folders[d] = next
	if s.hold != nil {
		s.hold.listed[d] = true
	}
	return next, nil
}

// sameNames reports whether f still says what d holds, which only this store
// changed since it was listed, as far as its mark and time can tell. The
// names are read to make sure: a list of many is read in a moment, and
// sorted out in ten. The store's lock is held, or f is left as it is.
func (s *Store) sameNames(d string, f *folder, mark uint64) bool {
	if s.hold == nil || f.gone || f.loose || f.mark != mark || time.Since(f.listed) >= folderEvery {
		return false
	}
	was := f.changed
	// Whatever keeps this from making sure has it listed.
	f.gone = true
	if f.look(s.dir, d); !f.changed.Equal(was) {
		return false
	}
	dir, err := os.Open(filepath.Join(s.dir, d))
	if err != nil {
		return false
	}
	defer func() { _ = dir.Close() }()
	names, err := dir.Readdirnames(-1)
	if err != nil {
		return false
	}
	n := 0
	for _, full := range names {
		name, ok := strings.CutSuffix(full, ".json")
		key, seq, isSeq := splitSeq(name)
		if !ok || !isSeq || strings.HasPrefix(name, ".") {
			continue
		}
		if _, ok := slices.BinarySearch(f.seqs[key], seq); !ok {
			return false
		}
		n++
	}
	for _, seqs := range f.seqs {
		n -= len(seqs)
	}
	if n != 0 {
		return false
	}
	f.ours, f.gone = false, false
	s.hold.listed[d] = true
	return true
}

// handOn gives next what f read of the file e, when it is the same file
// still.
func (f *folder) handOn(next *folder, e entry) {
	was, ok := f.files[e.name]
	if !ok {
		return
	}
	if now, ok := e.is(); !ok || now.size != was.size || !now.at.Equal(was.at) {
		return
	}
	next.files[e.name] = was
	if v, ok := f.sealed[e.name]; ok {
		next.sealed[e.name] = v
	}
	if v, ok := f.heads[e.name]; ok {
		next.heads[e.name] = v
	}
	if v, ok := f.headSeqs[e.name]; ok {
		next.headSeqs[e.name] = v
	}
	if v, ok := f.took[e.name]; ok {
		next.took[e.name] = v
	}
}

// fromFile is what the file called name in d, which f is, holds: as read
// before, by name, or read now.
func fromFile[T any](s *Store, d string, f *folder, name string, read map[string]T) (T, error) {
	if v, ok := read[name]; ok {
		return v, nil
	}
	var v T
	info, err := os.Stat(s.path(d, name))
	if err != nil {
		return v, err
	}
	if err := s.read(d, name, &v); err != nil {
		return v, err
	}
	read[name], f.files[name] = v, fileIs{info.Size(), info.ModTime()}
	return v, nil
}

// wrote notes that the file called name in d, which f is, was written.
func (f *folder) wrote(s *Store, d, name string) {
	if info, err := os.Stat(s.path(d, name)); err == nil {
		f.files[name] = fileIs{info.Size(), info.ModTime()}
	}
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
		v, err := fromFile(s, d, f, seqName(key, seqs[len(seqs)-1]), read(f))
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
	f := s.folders[dirRecords]
	sl, err := fromFile(s, dirRecords, f, name, f.sealed)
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
	held, err := fromFile(s, dirHeads, f, name, f.heads)
	if err != nil {
		return 0, err
	}
	if h, err := decodeHead(held.Data); err == nil {
		f.headSeqs[name] = h.Seq
	}
	return f.headSeqs[name], nil
}

// PutRecords is PutRecord for each of sls, and says how each went.
func (s *Store) PutRecords(sls []Sealed) []error { return s.putRecords(sls, nil) }

// PutRecordsOver is PutRecords for copies that were each chosen over the
// copy held then: over are the signatures of those, empty for none held. One
// whose copy held is another by now is refused with ErrChanged.
func (s *Store) PutRecordsOver(sls []Sealed, over [][]byte) []error { return s.putRecords(sls, over) }

// putRecords writes the files several at a time, as most of the time goes to
// waiting for the disk. Others get the store in between, every putsFor.
func (s *Store) putRecords(sls []Sealed, over [][]byte) []error {
	errs := make([]error, len(sls))
	for at := 0; at < len(sls); {
		s.mu.Lock()
		from := at
		err := s.held(func() error {
			for began := time.Now(); at < len(sls) && time.Since(began) < putsFor; {
				n := s.putSome(sls[at:], errs[at:], func(i int) ([]byte, bool) {
					if over == nil {
						return nil, false
					}
					return over[at+i], true
				})
				at += n
			}
			return nil
		})
		s.mu.Unlock()
		if err != nil {
			for i := from; i < len(errs); i++ {
				errs[i] = err
			}
			return errs
		}
	}
	return errs
}

// putSome puts the first of sls at once, each of another record, and returns
// how many. over is the signature of the copy each goes over, if one is
// asked for.
func (s *Store) putSome(sls []Sealed, errs []error, over func(i int) ([]byte, bool)) int {
	n, in := 0, map[string]bool{}
	for n < len(sls) && n < putsAtOnce && !in[sls[n].ID] {
		in[sls[n].ID] = true
		n++
	}
	sls = sls[:n]
	seqs := make([]uint64, n)
	for i, sl := range sls {
		if errs[i] = s.mayPut(sl); errs[i] != nil {
			continue
		}
		if sig, asked := over(i); asked {
			if errs[i] = s.isStill(sl.ID, sig); errs[i] != nil {
				continue
			}
		}
		s.seq++
		seqs[i] = s.seq
	}
	if slices.Max(seqs) == 0 {
		return n
	}
	f, err := s.folder(dirRecords)
	if err == nil {
		err = s.touch(dirRecords)
	}
	if err != nil {
		for i := range sls {
			errs[i] = cmp.Or(errs[i], err)
		}
		return n
	}
	var all sync.WaitGroup
	places := make(chan struct{}, writesAtOnce)
	for i, sl := range sls {
		if seqs[i] == 0 {
			continue
		}
		places <- struct{}{}
		all.Go(func() {
			defer func() { <-places }()
			errs[i] = s.write(dirRecords, seqName(sl.ID, seqs[i]), sl)
		})
	}
	all.Wait()
	lost := false
	for i, sl := range sls {
		if seqs[i] == 0 {
			continue
		}
		if errs[i] != nil {
			lost = true
			continue
		}
		name := seqName(sl.ID, seqs[i])
		f.sealed[name] = sl.clone()
		f.wrote(s, dirRecords, name)
		was := slices.Clone(f.seqs[sl.ID])
		f.seqs[sl.ID] = append(f.seqs[sl.ID], seqs[i])
		if len(was) > 0 {
			errs[i] = s.remove(dirRecords, f, sl.ID, was)
		}
	}
	if lost {
		// The name was taken by a kakel from before the lock, say, or the file
		// is there all the same: the folder is listed again, and each tried on
		// its own.
		s.relist(dirRecords)
		for i, sl := range sls {
			if seqs[i] != 0 && errs[i] != nil {
				errs[i] = s.putRecord(sl)
			}
		}
	}
	return n
}

const (
	// writesAtOnce is how many files are written at a time, and putsAtOnce
	// how many records putSome puts.
	writesAtOnce = 16
	putsAtOnce   = 64
)

// relist has d listed again at its next use.
func (s *Store) relist(d string) {
	if f := s.folders[d]; f != nil {
		f.gone = true
	}
	if s.hold != nil {
		delete(s.hold.listed, d)
	}
}

// isStill fails with ErrChanged unless the copy held of id has the signature
// sig, or there is none and sig is empty.
func (s *Store) isStill(id string, sig []byte) error {
	held, _, err := s.heldRecord(id)
	if err == nil && !bytes.Equal(held.Sig, sig) {
		err = ErrChanged
	}
	return err
}

// writeNext writes v as "<key>~<seq>" with the next sequence number,
// moving past numbers another process took, and removes the older
// copies of key. key is empty for the outbox, whose entries are all
// kept. The store's lock is held.
func (s *Store) writeNext(d, key string, v any) error {
	f, err := s.folder(d)
	if err != nil {
		return err
	}
	if err := s.touch(d); err != nil {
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
			// It may be there all the same (newfile.Write).
			s.relist(d)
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
		f.wrote(s, d, name)
		if d == dirOutbox {
			id := f.sealed[name].ID
			f.edits[id] = append(f.edits[id], s.seq)
			return nil
		}
		return s.remove(d, f, key, slices.Clone(f.seqs[key][:len(f.seqs[key])-1]))
	}
	return fmt.Errorf("network: no free name in %s", d)
}

// remove removes the files of key with the numbers seqs from d, which f
// is. One that is gone already is fine. The store's lock is held.
func (s *Store) remove(d string, f *folder, key string, seqs []uint64) error {
	if len(seqs) == 0 {
		return nil
	}
	if err := s.touch(d); err != nil {
		return err
	}
	var errs []error
	gone := make(map[uint64]bool, len(seqs))
	for _, seq := range seqs {
		name := seqName(key, seq)
		if err := newfile.Remove(s.path(d, name)); err != nil && !errors.Is(err, fs.ErrNotExist) {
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
		delete(f.files, name)
	}
	if len(gone) > 0 {
		if f.seqs[key] = lessSeqs(f.seqs[key], gone); len(f.seqs[key]) == 0 {
			delete(f.seqs, key)
		}
	}
	return errors.Join(errs...)
}

// lessSeqs is seqs without those in gone.
func lessSeqs(seqs []uint64, gone map[uint64]bool) []uint64 {
	return slices.DeleteFunc(seqs, func(q uint64) bool { return gone[q] })
}

// Outbox returns the edits waiting, oldest first.
func (s *Store) Outbox() (out []Sealed, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	err = s.reading(func() error { out, err = s.outbox(nil); return err })
	return out, err
}

// OutboxFor returns the edits waiting for the relay at addr, oldest
// first: those it has not taken yet.
func (s *Store) OutboxFor(addr string) (out []Sealed, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	err = s.reading(func() error {
		took, err := s.sentTo(addr)
		if err == nil {
			out, err = s.outbox(took)
		}
		return err
	})
	return out, err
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
func (s *Store) QueuedFor(addr, id string) (yes bool, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	err = s.reading(func() error {
		f, err := s.folder(dirOutbox)
		if err != nil || len(f.edits[id]) == 0 {
			yes = false
			return err
		}
		took, err := s.sentTo(addr)
		yes = slices.ContainsFunc(f.edits[id], func(seq uint64) bool { return f.sealed[seqName("", seq)].Revision > took[id] })
		return err
	})
	return yes && err == nil, err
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
	f := s.folders[dirOutSent]
	return fromFile(s, dirOutSent, f, name, f.took)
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
	return s.held(func() error { return s.sentToLocked(r, addr, sls) })
}

func (s *Store) sentToLocked(r *Roster, addr string, sls []Sealed) error {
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
	return s.held(func() error { return s.sentLocked([]Sealed{sl}) })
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
		t, err := fromFile(s, dirOutSent, sent, seqName(key, seqs[len(seqs)-1]), sent.took)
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
