//go:build !js

package relay

import (
	"bytes"
	"cmp"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"iter"
	"os"
	"path/filepath"
	"slices"

	"github.com/marrasen/kakel/internal/unhurried"
	"github.com/marrasen/kakel/network"
)

// The files a network relay keeps in its -dir, beside its key.
const (
	// RosterFile holds every roster version the relay serves, and the
	// recovery vouch.
	RosterFile = "roster.json"
	// RecordsFile is the log of sealed records and heads pushed to it.
	RecordsFile = "records.log"
)

// Size limits, so one kakel cannot fill the relay's disk.
const (
	// mostRosterBytes is how large roster.json may grow.
	mostRosterBytes = 32 << 20
	// mostRecordBytes is how large one sealed record's box may be, and
	// mostRecords how many records the relay holds.
	mostRecordBytes = 256 << 10
	mostRecords     = 20000
	// mostLiveBytes is how much the records held may come to, and
	// mostLogBytes how large records.log may grow, about, before it is
	// written again with only what is held.
	mostLiveBytes = 64 << 20
	mostLogBytes  = 2 * mostLiveBytes
)

// errFull says the relay holds as much as it takes.
var errFull = errors.New("the hub holds as much as it takes")

// rosterFile is roster.json.
type rosterFile struct {
	Rosters []network.SignedRoster `json:"rosters"`
	Vouch   *network.RecoveryVouch `json:"vouch,omitempty"`
	// Left are devices that only versions dropped since listed.
	Left []leftOut `json:"left,omitempty"`
	// Told are RosterPull's.
	Told []string `json:"told,omitempty"`
	// Dropped is the run of versions the last fork dropped, as far as Left
	// needs it.
	Dropped *droppedRun `json:"dropped,omitempty"`
}

// rosters is the chain the relay serves: every version it was given,
// each opened. Only when roster.json grows too large do the oldest go,
// never the vouched one or those after it (fit).
type rosters struct {
	signed []network.SignedRoster
	opened []*network.Roster
	vouch  *network.RecoveryVouch
	left   []leftOut
	told   []string
	// dropped is what proves that one of left was let in.
	dropped *droppedRun
	size    int
}

// newest is the newest version held, nil on an empty relay.
func (rs *rosters) newest() *network.Roster {
	if len(rs.opened) == 0 {
		return nil
	}
	return rs.opened[len(rs.opened)-1]
}

// at is the index of version v, or -1.
func (rs *rosters) at(v uint64) int {
	if len(rs.opened) == 0 || v < rs.opened[0].Version || v > rs.newest().Version {
		return -1
	}
	return int(v - rs.opened[0].Version)
}

// openChain opens a chain the relay was given: the first version on its
// own signature (an empty relay takes the first roster pushed to it, and
// the kakels check it themselves), each after it as the next version.
func openChain(chain []network.SignedRoster) ([]*network.Roster, error) {
	if len(chain) == 0 {
		return nil, errors.New("no roster")
	}
	sum := sha256.Sum256(chain[0].Data)
	first, err := network.Trust(chain[0], sum[:])
	if err != nil {
		return nil, err
	}
	out := []*network.Roster{first}
	for _, s := range chain[1:] {
		next, err := network.Verify(out[len(out)-1], s)
		if err != nil {
			return nil, fmt.Errorf("roster version after %d: %w", out[len(out)-1].Version, err)
		}
		out = append(out, next)
	}
	return out, nil
}

// readRosters reads roster.json, or nothing when it is not there.
func readRosters(path string) (*rosters, error) {
	b, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return &rosters{}, nil
	}
	if err != nil {
		return nil, err
	}
	var f rosterFile
	if err := json.Unmarshal(b, &f); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	if len(f.Rosters) == 0 {
		return &rosters{}, nil
	}
	opened, err := openChain(f.Rosters)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return &rosters{signed: f.Rosters, opened: opened, vouch: f.Vouch, left: f.Left, told: f.Told, dropped: f.Dropped, size: len(b)}, nil
}

// encode is roster.json's bytes for rs.
func (rs *rosters) encode() ([]byte, error) {
	return json.Marshal(rosterFile{Rosters: rs.signed, Vouch: rs.vouch, Left: rs.left, Told: rs.told, Dropped: rs.dropped})
}

// fit is roster.json's bytes for rs, at most most of them. When they
// come to more, the oldest versions go until they fit, but never the
// vouched version, those after it or the newest: a kakel that is behind
// still finds the version it holds while there is room. With the code's
// version pushed comes the new code's vouch for it, so everything before
// it may go: that always fits, as the devices noted with it are bounded too
// (leaveOut). errFull says they do not fit even so.
func (rs *rosters) fit(most int) ([]byte, error) {
	body, err := rs.encode()
	if err != nil || len(body) <= most {
		return body, err
	}
	keep := len(rs.signed) - 1
	if rs.vouch != nil {
		if i := rs.at(rs.vouch.Version); i >= 0 {
			keep = i
		}
	}
	// Noting the devices of those that go takes room too, so it may take
	// another round. Each round begins from what rs was, to note them all.
	was := *rs
	for drop, over := 0, len(body)-most; over > 0; over = len(body) - most {
		for over > 0 {
			if drop >= keep {
				return nil, errFull
			}
			b, err := json.Marshal(was.signed[drop])
			if err != nil {
				return nil, err
			}
			over -= len(b) + 1
			drop++
		}
		rs.signed, rs.opened, rs.left = was.signed[drop:], was.opened[drop:], was.left
		rs.leaveOut(nil, was.opened[:drop], was.signed[:drop])
		if body, err = rs.encode(); err != nil {
			return nil, err
		}
	}
	return body, nil
}

// writeWhole puts body at path in one step: a crash leaves the old file
// or the new one, never half of one.
func writeWhole(path string, body []byte) error {
	tmp, err := os.CreateTemp(filepath.Dir(path), "."+filepath.Base(path)+".*")
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(tmp.Name()) }()
	if _, err := tmp.Write(body); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := unhurried.Sync(tmp); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmp.Name(), path); err != nil {
		return err
	}
	// The new name goes to the disk too, where a folder can be synced:
	// else a power cut could bring the old file back, without what was
	// added to the new one since.
	if d, err := os.Open(filepath.Dir(path)); err == nil {
		_ = unhurried.Sync(d)
		_ = d.Close()
	}
	return nil
}

// logLine is one line of records.log: a sealed record or a head, and
// its place in the log.
type logLine struct {
	Seq    uint64              `json:"seq"`
	Record *network.Sealed     `json:"record,omitempty"`
	Head   *network.SignedHead `json:"head,omitempty"`
	// Writer and HeadSeq are the head's, read when it was pushed.
	Writer  string `json:"writer,omitempty"`
	HeadSeq uint64 `json:"headSeq,omitempty"`
}

// size is what a line counts for toward the limits.
func (l logLine) size() int {
	n := 64
	if l.Record != nil {
		n += len(l.Record.Box) + len(l.Record.Nonce) + len(l.Record.ID) + len(l.Record.Kind)
	}
	if l.Head != nil {
		n += len(l.Head.Data) + len(l.Head.Sig)
	}
	return n
}

// logFile is the open records.log: an *os.File, or a test's stand-in.
type logFile interface {
	io.Writer
	Sync() error
	Truncate(size int64) error
	Close() error
}

// records is what records.log holds: the newest copy of each record and
// each writer's newest head, and the log's revision, which goes up by
// one with every line.
type records struct {
	path  string
	file  logFile
	seq   uint64
	held  map[string]logLine
	heads map[string]logLine
	// order is every line held, by revision, so a pull of what changed
	// reads only that (after). A line no longer held stays in its place,
	// emptied, and gone counts those, until they are half of it (let).
	order []logLine
	gone  int
	live  int
	// logBytes is how large the log is, and whole how large it was when
	// it was last written again with only what is held.
	logBytes, whole int
}

// readRecords reads records.log and opens it to add to. A last line cut
// short, by a crash part way through a write, is dropped.
func readRecords(path string) (*records, error) {
	rs := &records{path: path, held: map[string]logLine{}, heads: map[string]logLine{}}
	b, err := os.ReadFile(path)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}
	// However long a line is: the head of a kakel that wrote some 20,000
	// records comes to over 1 MiB.
	for line := range bytes.Lines(b) {
		var l logLine
		if json.Unmarshal(line, &l) != nil || l.Seq <= rs.seq {
			continue
		}
		rs.keep(l)
	}
	// Written again whole, which drops a torn line and what is no longer
	// held.
	if err := rs.compact(); err != nil {
		return nil, err
	}
	return rs, nil
}

// keep takes l as the newest copy of its record or head.
func (rs *records) keep(l logLine) {
	rs.seq = l.Seq
	switch {
	case l.Record != nil:
		if old, ok := rs.held[l.Record.ID]; ok {
			rs.let(old)
		}
		rs.held[l.Record.ID] = l
	case l.Head != nil:
		if old, ok := rs.heads[l.Writer]; ok {
			rs.let(old)
		}
		rs.heads[l.Writer] = l
	default:
		return
	}
	rs.order = append(rs.order, l)
	rs.live += l.size()
}

// let lets go of old, a line that was held.
func (rs *records) let(old logLine) {
	rs.live -= old.size()
	if i, ok := slices.BinarySearchFunc(rs.order, old.Seq, bySeq); ok {
		rs.order[i] = logLine{Seq: old.Seq}
		rs.gone++
	}
	if rs.gone > 64 && rs.gone > len(rs.order)/2 {
		rs.order = slices.DeleteFunc(rs.order, func(l logLine) bool { return !l.holds() })
		rs.gone = 0
	}
}

// bySeq orders a line against a revision.
func bySeq(l logLine, seq uint64) int { return cmp.Compare(l.Seq, seq) }

// holds reports whether l is a line held, not one emptied.
func (l logLine) holds() bool { return l.Record != nil || l.Head != nil }

// after are the lines held that changed after revision since, in log
// order.
func (rs *records) after(since uint64) iter.Seq[logLine] {
	from, _ := slices.BinarySearchFunc(rs.order, since+1, bySeq)
	return func(yield func(logLine) bool) {
		for _, l := range rs.order[from:] {
			if l.holds() && !yield(l) {
				return
			}
		}
	}
}

// compact writes records.log again with only what is held, and opens it
// to add to.
func (rs *records) compact() error {
	if rs.file != nil {
		_ = rs.file.Close()
		rs.file = nil
	}
	var body bytes.Buffer
	for l := range rs.after(0) {
		b, err := json.Marshal(l)
		if err != nil {
			return err
		}
		body.Write(b)
		body.WriteByte('\n')
	}
	if err := writeWhole(rs.path, body.Bytes()); err != nil {
		return fmt.Errorf("write %s: %w", rs.path, err)
	}
	f, err := os.OpenFile(rs.path, os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return err
	}
	rs.file, rs.logBytes, rs.whole = f, body.Len(), body.Len()
	return nil
}

// add writes lines to the log, each the next revision, and keeps them.
// A write that fails is cut off again, so a later line never follows
// half of one; when even that fails, the log is written again whole
// before the next add.
func (rs *records) add(lines []logLine) error {
	if rs.file == nil {
		if err := rs.compact(); err != nil {
			return err
		}
	}
	var body bytes.Buffer
	seq := rs.seq
	for i := range lines {
		seq++
		lines[i].Seq = seq
		b, err := json.Marshal(lines[i])
		if err != nil {
			return err
		}
		body.Write(b)
		body.WriteByte('\n')
	}
	_, err := rs.file.Write(body.Bytes())
	if err == nil {
		err = unhurried.Sync(rs.file)
	}
	if err != nil {
		if rs.file.Truncate(int64(rs.logBytes)) != nil {
			_ = rs.file.Close()
			rs.file = nil
		}
		return fmt.Errorf("write %s: %w", rs.path, err)
	}
	for _, l := range lines {
		rs.keep(l)
	}
	rs.logBytes += body.Len()
	// Once as much was added as it held when it was last written again:
	// so that work is shared out over the adds, however much is held.
	if added := rs.logBytes - rs.whole; added > rs.whole+(1<<20) || rs.logBytes > mostLogBytes && added > mostLogBytes/8 {
		// The lines are kept either way; when this fails, the file is
		// closed and the next add writes it again.
		_ = rs.compact()
	}
	return nil
}

// dropAbove lets go of the records sealed under an epoch after epoch,
// and writes the log again without them.
func (rs *records) dropAbove(epoch uint64) error {
	n := 0
	for id, l := range rs.held {
		if l.Record.Epoch > epoch {
			rs.let(l)
			delete(rs.held, id)
			n++
		}
	}
	if n == 0 {
		return nil
	}
	return rs.compact()
}

// close closes the log.
func (rs *records) close() {
	if rs.file != nil {
		_ = rs.file.Close()
		rs.file = nil
	}
}
