package app

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/marrasen/kakel/netmember"
	"github.com/marrasen/kakel/relay"
)

// Where each phone comes in, for the Window Log: through which relay, and
// from which address. A phone has one tunnel on at a time, so it is in one
// place at a time, and each move gives a line. A code somebody else scanned
// shows as one phone going back and forth. The moves are kept on disk with
// the phones' last handshakes, so one made while kakel was closed, or that
// was not in the log yet as it closed, is told too.

// phonesSeenFile keeps the phones' last handshakes and moves, in the
// network's folder, so a relay or a kakel started again doesn't call a
// phone never connected, and knows where it was.
const phonesSeenFile = "phones-seen.json"

const (
	// phonesSeenMost is the largest phonesSeenFile read: far more than a
	// full network's phones take.
	phonesSeenMost = 4 << 20
	// phoneMovesMost is how many moves of a phone wait for its next line.
	// Two relays tell of 8 in a minute at most; one making them up can't
	// fill the memory, the file or the log.
	phoneMovesMost = 12
	// phoneAddrMost is how much is kept of an address, which is the relay's
	// word. The longest real one, an IPv6 address with a zone and a port,
	// is shorter.
	phoneAddrMost = 64
)

// phonePlace is where a phone came in: the relay, by address, the address
// the phone came from, and when, in Unix seconds by this computer's clock.
type phonePlace struct {
	Relay    string `json:"relay"`
	Endpoint string `json:"endpoint"`
	At       int64  `json:"at"`
}

func (p phonePlace) is(q phonePlace) bool { return p.Relay == q.Relay && p.Endpoint == q.Endpoint }

// phoneTold is what a relay last said of a phone: its handshake, by the
// relay's clock, from where, and when this kakel put it.
type phoneTold struct {
	Endpoint  string `json:"endpoint"`
	Handshake int64  `json:"handshake"`
	At        int64  `json:"at"`
}

// phoneMoves are a phone's moves.
type phoneMoves struct {
	// Told is what each relay last said, by its address: a relay says the
	// same again every 15 seconds, which is no news.
	Told map[string]phoneTold `json:"told,omitempty"`
	// Place is where the phone came in last, with no relay for a phone that
	// never did.
	Place phonePlace `json:"place"`
	// Unsaid are the moves the Window Log hasn't told yet, in the order
	// heard, From the place before them, and More how many past
	// phoneMovesMost were left out.
	Unsaid []phonePlace `json:"unsaid,omitempty"`
	From   phonePlace   `json:"from"`
	More   int          `json:"more,omitempty"`
	// Said is when the phone's last line was, in Unix seconds.
	Said int64 `json:"said,omitempty"`
}

// heard takes what the relay at addr said of the phone, and reports
// whether it was news. live says that the relay has spoken before on this
// connection: what it says then has just happened. The first time it may
// be long ago.
func (mv *phoneMoves) heard(addr string, st relay.PhoneStatus, live bool, now time.Time) bool {
	from := phoneAddrKept(st.Endpoint)
	was, known := mv.Told[addr]
	if from == "" || known && was.Handshake == st.Handshake && was.Endpoint == from {
		return false
	}
	at := now.Unix()
	if !live {
		at = min(at, st.Handshake)
		if was.Handshake == st.Handshake {
			// It moved after that handshake.
			at = max(at, min(was.At, now.Unix()))
		}
	}
	if mv.Told == nil {
		mv.Told = map[string]phoneTold{}
	}
	mv.Told[addr] = phoneTold{Endpoint: from, Handshake: st.Handshake, At: at}
	is := phonePlace{Relay: addr, Endpoint: from, At: at}
	// This computer's clock may have been set back since.
	mv.Place.At = min(mv.Place.At, now.Unix())
	if is.is(mv.Place) {
		mv.Place.At = max(mv.Place.At, at)
		return true
	}
	if len(mv.Unsaid) == 0 {
		mv.From = mv.Place
	}
	if len(mv.Unsaid) >= phoneMovesMost {
		// The first moves and the newest ones are kept.
		mv.Unsaid = slices.Delete(mv.Unsaid, phoneMovesMost/2, phoneMovesMost/2+1)
		mv.More++
	}
	mv.Unsaid = append(mv.Unsaid, is)
	// A relay that comes back later than the others may tell of a time
	// before the phone came to where it is.
	if at >= mv.Place.At {
		mv.Place = is
	}
	return true
}

// phoneMovesSay logs the phones' moves not told yet, and reports whether
// there were any. A phone has one line a minute at most: what it did
// meanwhile is in the next.
func (a *app) phoneMovesSay(now time.Time) bool {
	some := false
	for id, mv := range a.net.phoneList.moves {
		since := now.Sub(time.Unix(mv.Said, 0))
		if _, in := a.net.roster.Phone(id); !in || len(mv.Unsaid) == 0 || since >= 0 && since < phoneLogEvery {
			continue
		}
		log.Printf("network: the phone %s came in %s", a.phoneNameOf(id), a.phoneMovesWords(mv, now))
		mv.Unsaid, mv.From, mv.More, mv.Said = nil, phonePlace{}, 0, now.Unix()
		some = true
	}
	return some
}

// phoneMovesWords are mv's moves not told yet, after where the phone was
// before them, in the order they happened: "through home from 192.0.2.1:5
// at 14:02:10, then through picard from 192.0.2.9:7 at 14:03:05".
func (a *app) phoneMovesWords(mv *phoneMoves, now time.Time) string {
	places := slices.Clone(mv.Unsaid)
	if mv.From.Relay != "" {
		places = slices.Insert(places, 0, mv.From)
	}
	slices.SortStableFunc(places, func(x, y phonePlace) int { return int(min(max(x.At-y.At, -1), 1)) })
	says := make([]string, len(places))
	for i, p := range places {
		at := time.Unix(p.At, 0).In(now.Location())
		when := at.Format("at 15:04:05")
		if at.Format(time.DateOnly) != now.Format(time.DateOnly) {
			when = at.Format("on 2 Jan 2006 at 15:04:05")
		}
		says[i] = "through " + a.phoneRelayName(p.Relay) + " from " + phoneAddrSaid(p.Endpoint) + " " + when
	}
	out := strings.Join(says, ", then ")
	if mv.More > 0 {
		out += fmt.Sprintf(" (and %d more times between those)", mv.More)
	}
	return out
}

// phoneAddrKept is as much of the address addr as is kept.
func phoneAddrKept(addr string) string {
	return strings.ToValidUTF8(addr[:min(len(addr), phoneAddrMost)], "?")
}

// phoneKept is a phone in phonesSeenFile. An older kakel reads its last
// handshake alone.
type phoneKept struct {
	phoneSeen
	Moves *phoneMoves `json:"moves,omitempty"`
}

// readPhoneSeen reads phonesSeenFile in dir, nil for none.
func readPhoneSeen(dir string) (map[string]phoneKept, error) {
	f, err := os.Open(filepath.Join(dir, phonesSeenFile))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	b, err := io.ReadAll(io.LimitReader(f, phonesSeenMost+1))
	if err != nil {
		return nil, err
	}
	if len(b) > phonesSeenMost {
		return nil, fmt.Errorf("it is over %d bytes", phonesSeenMost)
	}
	var kept map[string]phoneKept
	if err := json.Unmarshal(b, &kept); err != nil {
		return nil, err
	}
	return kept, nil
}

// loadPhoneSeen is the phones' last handshakes and moves, as kept on disk.
func loadPhoneSeen(m *netmember.Member, now time.Time) (map[string]phoneSeen, map[string]*phoneMoves) {
	kept, err := readPhoneSeen(m.Dir)
	if err != nil {
		log.Printf("network: %s can't be read, so when and where your phones last connected is forgotten: %v", phonesSeenFile, err)
	}
	seen, moves := map[string]phoneSeen{}, map[string]*phoneMoves{}
	for id, k := range kept {
		seen[id] = k.phoneSeen
		mv := k.Moves
		if mv == nil {
			// Written by an older kakel, which kept no moves.
			mv = &phoneMoves{}
			if from := phoneAddrKept(k.Endpoint); k.Relay != "" && from != "" {
				at := min(k.At, now.Unix())
				mv.Place = phonePlace{Relay: k.Relay, Endpoint: from, At: at}
				mv.Told = map[string]phoneTold{k.Relay: {Endpoint: from, Handshake: k.Handshake, At: at}}
			}
		}
		if n := len(mv.Unsaid) - phoneMovesMost; n > 0 {
			mv.Unsaid, mv.More = mv.Unsaid[n:], mv.More+n
		}
		moves[id] = mv
	}
	return seen, moves
}

// savePhoneSeen keeps the phones' last handshakes and moves on disk, for
// this user alone.
func (a *app) savePhoneSeen(now time.Time) {
	m, l := a.net.m, &a.net.phoneList
	if m == nil {
		return
	}
	out := map[string]phoneKept{}
	for id, s := range l.seen {
		out[id] = phoneKept{phoneSeen: s, Moves: l.moves[id]}
	}
	// Another kakel on this folder may have heard of a phone later than
	// this one: that stays. A file that can't be read is written anew.
	theirs, _ := readPhoneSeen(m.Dir)
	for id, k := range theirs {
		if _, in := a.net.roster.Phone(id); !in || k.Moves == nil || k.Moves.Place.At > now.Unix() {
			continue
		}
		mine, in := out[id]
		switch {
		case !in:
			out[id] = k
		case mine.Moves == nil || k.Moves.Place.At > mine.Moves.Place.At:
			mine.Moves = k.Moves
			out[id] = mine
		}
	}
	b, err := json.Marshal(out)
	if err == nil {
		err = netmember.WriteWhole(filepath.Join(m.Dir, phonesSeenFile), b)
	}
	switch {
	case err == nil:
		l.seenErr = ""
	case err.Error() != l.seenErr:
		l.seenErr = err.Error()
		log.Printf("network: couldn't keep when and where your phones last connected: %v", err)
	}
}
