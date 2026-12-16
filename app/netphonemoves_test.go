package app

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/marrasen/kakel/relay"
)

// movesTest is a network with the phone pixel, whose moves the test tells
// kakel of at times of its own.
type movesTest struct {
	listTest
	t          *testing.T
	start      time.Time
	home, pic  string // what the relays are called
	key        string
	relayClock time.Duration
}

func startMovesTest(t *testing.T) *movesTest {
	l := startListTest(t)
	p, _ := l.a.net.roster.Phone(l.id)
	m := &movesTest{listTest: l, t: t, start: time.Date(2026, 12, 16, 14, 0, 0, 0, time.Local), key: phoneKeyText(p.WireGuard),
		home: l.a.phoneRelayName(l.addr), pic: l.a.phoneRelayName(l.picard)}
	l.a.net.phoneList = phoneListHere{}
	return m
}

// tells has the relay at addr say, after has passed since the start, that
// the phone shook hands shook after it, from from.
func (m *movesTest) tells(addr, from string, shook, after time.Duration) {
	m.a.phoneStatus(addr, []relay.PhoneStatus{{ID: m.id, Key: m.key, Handshake: m.start.Add(shook + m.relayClock).Unix(), Endpoint: from}}, m.start.Add(after))
}

// again starts kakel again: what it holds of the phones is read from disk.
func (m *movesTest) again(after time.Duration) {
	l := &m.a.net.phoneList
	*l = phoneListHere{}
	l.seen, l.moves = loadPhoneSeen(m.a.net.m, m.start.Add(after))
}

// lines are the Window Log's lines of the phone's moves.
func (m *movesTest) lines() []string {
	var out []string
	for _, line := range strings.Split(m.said.String(), "\n") {
		if _, says, ok := strings.Cut(line, "the phone pixel came in "); ok {
			out = append(out, says)
		}
	}
	return out
}

func (m *movesTest) want(want ...string) {
	m.t.Helper()
	if got := m.lines(); strings.Join(got, "\n") != strings.Join(want, "\n") {
		m.t.Fatalf("the Window Log says\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

const (
	phoneAt = "192.0.2.1:5001"
	copyAt  = "198.51.100.9:7002"
)

// A copied code used through the other relay gives a line, though that
// relay never heard of the phone before, and one a minute at most as the
// two take turns; none of their moves is lost. A phone that stays gives
// none.
func TestACopiedCodeThroughTheOtherRelayIsLogged(t *testing.T) {
	m := startMovesTest(t)
	m.tells(m.addr, phoneAt, 0, 0)
	first := fmt.Sprintf("through %s from %s at 14:00:00", m.home, phoneAt)
	m.want(first)
	for s := 15; s <= 120; s += 15 {
		m.tells(m.addr, phoneAt, 0, time.Duration(s)*time.Second)
	}
	m.want(first)
	m.tells(m.picard, copyAt, 125*time.Second, 130*time.Second)
	second := fmt.Sprintf("through %s from %s at 14:00:00, then through %s from %s at 14:02:05", m.home, phoneAt, m.pic, copyAt)
	m.want(first, second)
	// The phone, the copy and the phone again, within the minute.
	m.tells(m.addr, phoneAt, 140*time.Second, 145*time.Second)
	m.tells(m.picard, copyAt, 150*time.Second, 160*time.Second)
	m.tells(m.addr, phoneAt, 170*time.Second, 175*time.Second)
	m.want(first, second)
	// Nothing new, but the minute is over.
	m.tells(m.addr, phoneAt, 170*time.Second, 191*time.Second)
	m.want(first, second, fmt.Sprintf("through %[2]s from %[4]s at 14:02:05, then through %[1]s from %[3]s at 14:02:25, then through %[2]s from %[4]s at 14:02:40, then through %[1]s from %[3]s at 14:02:55",
		m.home, m.pic, phoneAt, copyAt))
	m.tells(m.addr, phoneAt, 170*time.Second, 300*time.Second)
	if n := len(m.lines()); n != 3 {
		t.Fatalf("%d lines", n)
	}
}

// An address new since kakel was closed gives a line as it starts again,
// and so does a move it had not logged yet. What the relays say again
// gives none.
func TestPhoneMovesAreKnownAfterARestart(t *testing.T) {
	m := startMovesTest(t)
	m.tells(m.addr, phoneAt, 0, 0)
	m.tells(m.picard, phoneAt, -time.Hour, 0)
	n := len(m.lines())
	// Started again, with nothing new.
	m.again(time.Hour)
	m.tells(m.addr, phoneAt, 0, time.Hour)
	m.tells(m.picard, phoneAt, -time.Hour, time.Hour)
	before := len(m.lines())
	if before > n+1 { // The picard move of an hour before waited out the minute.
		t.Fatalf("%d lines more for nothing new:\n%s", before-n, strings.Join(m.lines(), "\n"))
	}
	m.again(2 * time.Hour)
	m.tells(m.addr, copyAt, 90*time.Minute, 2*time.Hour)
	got := m.lines()
	if want := fmt.Sprintf("through %s from %s at 14:00:00, then through %s from %s at 15:30:00", m.home, phoneAt, m.home, copyAt); len(got) != before+1 || got[before] != want {
		t.Fatalf("after a restart the Window Log says\n%s\nwant last\n%s", strings.Join(got, "\n"), want)
	}
	// A move in the minute after a line waits, and kakel is closed on it.
	m.tells(m.addr, phoneAt, 2*time.Hour+10*time.Second, 2*time.Hour+15*time.Second)
	if len(m.lines()) != before+1 {
		t.Fatal("two lines in a minute")
	}
	m.again(26 * time.Hour)
	m.tells(m.addr, phoneAt, 2*time.Hour+10*time.Second, 26*time.Hour)
	got = m.lines()
	if want := fmt.Sprintf("through %s from %s on 16 Dec 2026 at 15:30:00, then through %s from %s on 16 Dec 2026 at 16:00:15", m.home, copyAt, m.home, phoneAt); len(got) != before+2 || got[before+1] != want {
		t.Fatalf("the move kakel closed on is told as\n%s\nwant last\n%s", strings.Join(got, "\n"), want)
	}
}

// What the relays saw while kakel was closed is told in the order it
// happened, whichever relay speaks first; and a relay whose clock is wrong
// makes no more lines than the phone makes moves.
func TestPhoneMovesInOrder(t *testing.T) {
	m := startMovesTest(t)
	m.tells(m.picard, phoneAt, 0, 0)
	m.again(time.Hour)
	// The phone is back on picard since 14:50, and was on home at 14:30.
	m.tells(m.picard, phoneAt, 50*time.Minute, time.Hour)
	m.tells(m.addr, copyAt, 30*time.Minute, time.Hour)
	got := m.lines()
	if want := fmt.Sprintf("through %s from %s at 14:30:00, then through %s from %s at 14:50:00", m.home, copyAt, m.pic, phoneAt); len(got) != 2 || got[1] != want {
		t.Fatalf("told as\n%s\nwant last\n%s", strings.Join(got, "\n"), want)
	}
	if p := m.a.net.phoneList.moves[m.id].Place; p.Relay != m.picard {
		t.Fatalf("the phone is said to be at %+v", p)
	}
	// Home's clock is an hour behind: one move there, one line.
	m.relayClock = -time.Hour
	for i := range 10 {
		at := time.Hour + time.Duration(2+2*i)*time.Minute
		m.tells(m.addr, copyAt, at, at+5*time.Second)
	}
	if n := len(m.lines()); n != 3 {
		t.Fatalf("%d lines:\n%s", n, strings.Join(m.lines(), "\n"))
	}
}

// A relay making up moves fills neither the log nor what is kept, and the
// line says how many it leaves out.
func TestPhoneMovesAreBounded(t *testing.T) {
	m := startMovesTest(t)
	m.tells(m.addr, phoneAt, 0, 0)
	for i := range 500 {
		m.tells(m.addr, strings.Repeat("x", 5000)+fmt.Sprint(i), time.Second, time.Second)
		m.tells(m.addr, fmt.Sprintf("192.0.2.7:%d", i+1), time.Second, time.Second)
	}
	if n := len(m.lines()); n != 1 {
		t.Fatalf("%d lines in a second", n)
	}
	if n := len(m.a.net.phoneList.moves[m.id].Unsaid); n != phoneMovesMost {
		t.Fatalf("%d moves wait", n)
	}
	at := filepath.Join(m.a.net.m.Dir, phonesSeenFile)
	f, err := os.Stat(at)
	if err != nil || f.Size() > 8<<10 {
		t.Fatalf("the file is %v, %v", f, err)
	}
	if runtime.GOOS != "windows" && f.Mode().Perm() != 0o600 {
		t.Fatalf("others may read the file: %v", f.Mode())
	}
	m.tells(m.addr, "192.0.2.7:500", time.Second, time.Minute+time.Second)
	if got := m.lines(); len(got) != 2 || !strings.HasSuffix(got[1], "(and 988 more times between those)") || !strings.Contains(got[1], "192.0.2.7:500 at ") {
		t.Fatalf("the line is\n%s", strings.Join(got, "\n"))
	}
}

// A file that can't be read is said once, and the phone's next word gives a
// line; one an older kakel wrote is read, with no line for a phone that
// stayed; and of two kakels on one folder, the later word stays.
func TestPhonesSeenFile(t *testing.T) {
	m := startMovesTest(t)
	a, at := m.a, filepath.Join(m.a.net.m.Dir, phonesSeenFile)
	m.tells(m.addr, phoneAt, 0, 0)
	for i, bad := range []string{"", "{", `{"x": 5}`, `[]`, "null", strings.Repeat(" ", phonesSeenMost+1), `{"` + m.id + `":{"moves":{"told":null,"place":{"at":99999999999999},"unsaid":[{}],"more":-1}}}`} {
		must(t, os.WriteFile(at, []byte(bad), 0o600))
		m.again(time.Minute)
		before := len(m.lines())
		m.tells(m.addr, copyAt, time.Duration(2+i)*time.Hour, time.Duration(2+i)*time.Hour)
		if got := m.lines(); len(got) != before+1 || !strings.Contains(got[before], copyAt) {
			t.Fatalf("damage %d: the Window Log says %q", i, got[before:])
		}
	}
	if !m.said.has("phones-seen.json can't be read") {
		t.Fatal("the damage is not in the Window Log")
	}
	old := fmt.Sprintf(`{%q:{"key":%q,"relay":%q,"endpoint":%q,"handshake":%d,"at":%d}}`, m.id, m.key, m.addr, phoneAt, m.start.Unix(), m.start.Unix())
	must(t, os.WriteFile(at, []byte(old), 0o600))
	m.again(time.Hour)
	before := len(m.lines())
	m.tells(m.addr, phoneAt, 0, time.Hour)
	m.tells(m.addr, phoneAt, 2*time.Hour, 2*time.Hour)
	if got := m.lines(); len(got) != before {
		t.Fatalf("a phone that stayed: %q", got[before:])
	}
	m.tells(m.picard, copyAt, 3*time.Hour, 3*time.Hour)
	if got := m.lines(); len(got) != before+1 {
		t.Fatalf("after an older kakel's file: %q", got[before:])
	}
	// The other kakel heard of the phone at 18:00; this one, which did not,
	// writes after it.
	mine := a.net.phoneList
	m.again(4 * time.Hour)
	m.tells(m.addr, phoneAt, 4*time.Hour, 4*time.Hour)
	a.net.phoneList = mine
	a.savePhoneSeen(m.start.Add(5 * time.Hour))
	if _, moves := loadPhoneSeen(a.net.m, m.start.Add(5*time.Hour)); moves[m.id].Place.Relay != m.addr {
		t.Fatalf("the later word is lost: %+v", moves[m.id])
	}
}
