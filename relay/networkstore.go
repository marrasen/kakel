//go:build !js

package relay

import (
	"bufio"
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"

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
	// mostLogBytes how large records.log may grow before it is written
	// again with only what is held.
	mostLiveBytes = 64 << 20
	mostLogBytes  = 2 * mostLiveBytes
)

// errFull says the relay holds as much as it takes.
var errFull = errors.New("the network relay holds as much as it takes")

// rosterFile is roster.json.
type rosterFile struct {
	Rosters []network.SignedRoster `json:"rosters"`
	Vouch   *network.RecoveryVouch `json:"vouch,omitempty"`
}

// rosters is the chain the relay serves: every version it was given,
// each opened. Only when roster.json grows too large do the oldest go,
// never the vouched one or those after it (fit).
type rosters struct {
	signed []network.SignedRoster
	opened []*network.Roster
	vouch  *network.RecoveryVouch
	size   int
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
	return &rosters{signed: f.Rosters, opened: opened, vouch: f.Vouch, size: len(b)}, nil
}

// encode is roster.json's bytes for rs.
func (rs *rosters) encode() ([]byte, error) {
	return json.Marshal(rosterFile{Rosters: rs.signed, Vouch: rs.vouch})
}

// fit is roster.json's bytes for rs, at most most of them. When they
// come to more, the oldest versions go until they fit, but never the
// vouched version, those after it or the newest: a kakel that is behind
// still finds the version it holds while there is room. errFull says
// they do not fit even so.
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
	over, drop := len(body)-most, 0
	for drop < keep && over > 0 {
		b, err := json.Marshal(rs.signed[drop])
		if err != nil {
			return nil, err
		}
		over -= len(b) + 1
		drop++
	}
	if over > 0 {
		return nil, errFull
	}
	rs.signed, rs.opened = rs.signed[drop:], rs.opened[drop:]
	if body, err = rs.encode(); err == nil && len(body) > most {
		return nil, errFull
	}
	return body, err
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
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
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
	path     string
	file     logFile
	seq      uint64
	held     map[string]logLine
	heads    map[string]logLine
	live     int
	logBytes int
}

// readRecords reads records.log and opens it to add to. A last line cut
// short, by a crash part way through a write, is dropped.
func readRecords(path string) (*records, error) {
	rs := &records{path: path, held: map[string]logLine{}, heads: map[string]logLine{}}
	b, err := os.ReadFile(path)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}
	sc := bufio.NewScanner(bytes.NewReader(b))
	sc.Buffer(nil, 4*mostRecordBytes)
	for sc.Scan() {
		var l logLine
		if json.Unmarshal(sc.Bytes(), &l) != nil || l.Seq <= rs.seq {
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
			rs.live -= old.size()
		}
		rs.held[l.Record.ID] = l
	case l.Head != nil:
		if old, ok := rs.heads[l.Writer]; ok {
			rs.live -= old.size()
		}
		rs.heads[l.Writer] = l
	default:
		return
	}
	rs.live += l.size()
}

// lines are the lines held, in log order.
func (rs *records) lines() []logLine {
	out := make([]logLine, 0, len(rs.held)+len(rs.heads))
	for _, l := range rs.held {
		out = append(out, l)
	}
	for _, l := range rs.heads {
		out = append(out, l)
	}
	slices.SortFunc(out, func(a, b logLine) int {
		switch {
		case a.Seq < b.Seq:
			return -1
		case a.Seq > b.Seq:
			return 1
		}
		return 0
	})
	return out
}

// compact writes records.log again with only what is held, and opens it
// to add to.
func (rs *records) compact() error {
	if rs.file != nil {
		_ = rs.file.Close()
		rs.file = nil
	}
	var body bytes.Buffer
	for _, l := range rs.lines() {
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
	rs.file, rs.logBytes = f, body.Len()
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
		err = rs.file.Sync()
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
	if rs.logBytes > mostLogBytes || rs.logBytes > 2*rs.live+(1<<20) {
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
			rs.live -= l.size()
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
