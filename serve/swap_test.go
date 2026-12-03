package serve

import (
	"fmt"
	"math/rand/v2"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/marrasen/kakel/grid"
	"github.com/marrasen/kakel/internal/slowlink"
	"github.com/marrasen/kakel/screen"
	"github.com/marrasen/kakel/session"
	"github.com/marrasen/kakel/ui"
	uiterm "github.com/marrasen/kakel/ui/term"
	"github.com/marrasen/kakel/vt"
)

// probeProg is a program whose output the test hands it, and which ends
// when closed, once what it was handed is read.
type probeProg struct {
	out  chan []byte
	left []byte
	gone chan struct{}
	once sync.Once
}

func (p *probeProg) Read(b []byte) (int, error) {
	if len(p.left) == 0 {
		select {
		case p.left = <-p.out:
		case <-p.gone:
			// What is left is read first.
			select {
			case p.left = <-p.out:
			default:
				return 0, os.ErrClosed
			}
		}
	}
	n := copy(b, p.left)
	p.left = p.left[n:]
	return n, nil
}
func (p *probeProg) Write(b []byte) (int, error) { return len(b), nil }
func (p *probeProg) Resize(int, int) error       { return nil }
func (p *probeProg) Wait() error                 { <-p.gone; return nil }
func (p *probeProg) Close() error                { p.once.Do(func() { close(p.gone) }); return nil }

func probeSaid(r *rand.Rand, cols, rows int) string {
	n := func(m int) int { return r.IntN(m) + 1 }
	pick := func(of ...string) string { return of[r.IntN(len(of))] }
	switch r.IntN(20) {
	case 0, 1, 2, 3:
		return strings.Repeat(pick("a", "word ", "漢", "é", "─"), n(2*cols))
	case 4, 5:
		return "\r\n"
	case 6:
		return fmt.Sprintf("\x1b[%d;%dH", n(rows), n(cols))
	case 7:
		return "\x1b[" + pick("0", "1", "4", "7", "31", "44", "38;5;99", "91", "39", "49") + "m"
	case 8:
		return fmt.Sprintf("\x1b[%d;%dr", n(rows/2), rows/2+n(rows/2))
	case 9:
		return "\x1b[r"
	case 10:
		return "\x1b[?" + pick("1", "25", "1000", "1002", "1006", "2004") + pick("h", "l")
	case 11:
		return "\x1b[?1049" + pick("h", "l")
	case 12:
		return pick("\x1b=", "\x1b>")
	case 13:
		return pick("\x1b]0;title one\x07", "\x1b]2;title två\x1b\\")
	case 14:
		return pick("\x1b7", "\x1b8")
	case 15:
		return "\x1b[" + pick("", "1", "2") + pick("J", "K")
	}
	return strings.Repeat("x", cols)
}

func probeCompare(host *uiterm.Terminal, client *vt.Terminal, cols, rows int) string {
	x := vt.New(cols, rows, vt.DefaultPalette(), 100, vt.Callbacks{})
	x.Adopt(cols, rows, []byte(host.Replay()))
	a, _ := x.Replay()
	b, _ := client.Replay()
	if a == b {
		return ""
	}
	ga := grid0(x, cols, rows)
	gb := grid0(client, cols, rows)
	return fmt.Sprintf("title %q vs %q, alt %v vs %v\nhost:\n%s\nclient:\n%s", x.Title(), client.Title(), x.Screenful().Alt, client.Screenful().Alt, ga, gb)
}

func grid0(t *vt.Terminal, cols, rows int) string {
	var s strings.Builder
	g := gridNew(cols, rows)
	t.RenderLive(g)
	for y := range rows {
		for x := range cols {
			c := g.At(x, y)
			if c.Rune == 0 {
				s.WriteByte(' ')
			} else {
				s.WriteRune(c.Rune)
			}
		}
		s.WriteByte('\n')
	}
	return s.String()
}

func probeRun(t *testing.T, seed uint64, exits bool) {
	const cols, rows = 60, 20
	prog := &probeProg{out: make(chan []byte, 4), gone: make(chan struct{})}
	term, err := uiterm.New(uiterm.Config{Session: prog, Size: ui.Size{Cols: cols, Rows: rows}})
	if err != nil {
		t.Fatal(err)
	}
	term.Layout(ui.Size{Cols: cols, Rows: rows})
	defer term.Close()
	attach := func(want Attached, c, r int) (session.Session, error) {
		return screen.Watch(term, func(int, int) {}, func() {})
	}
	_, w := overSlowLine(t, Config{Attach: attach}, slowlink.Line{Rate: 125_000, Delay: 75 * time.Millisecond})
	sess, err := w.Attach(Open{ID: "p"}, cols, rows)
	if err != nil {
		t.Fatal(err)
	}
	client := vt.New(cols, rows, vt.DefaultPalette(), 100, vt.Callbacks{})
	var cmu sync.Mutex
	got := 0
	go func() {
		buf := make([]byte, 4096)
		for {
			n, err := sess.Read(buf)
			cmu.Lock()
			_, _ = client.Write(buf[:n])
			got += n
			cmu.Unlock()
			if err != nil {
				return
			}
		}
	}()
	r := rand.New(rand.NewPCG(seed, 9))
	// About 2 MB, in chunks cut anywhere.
	var all strings.Builder
	for all.Len() < 2<<20 {
		all.WriteString(probeSaid(r, cols, rows))
	}
	s := all.String()
	for i := 0; i < len(s); {
		k := min(len(s)-i, r.IntN(8000)+1)
		prog.out <- []byte(s[i : i+k])
		i += k
	}
	// A last line, and then quiet.
	prog.out <- []byte("\r\nTHE END " + fmt.Sprint(seed))
	if exits {
		time.Sleep(20 * time.Millisecond)
		_ = prog.Close()
	}
	// Until the client shows what the host does, once the host shows the
	// end: as long as a slow machine takes, but never forever.
	end := "THE END " + fmt.Sprint(seed)
	deadline := time.Now().Add(30 * time.Second)
	for {
		cmu.Lock()
		d := probeCompare(term, client, cols, rows)
		n := got
		cmu.Unlock()
		if d == "" && strings.Contains(term.Replay(), end) {
			t.Logf("seed %d exits %v: alike, client got %d bytes", seed, exits, n)
			return
		}
		if time.Now().After(deadline) {
			t.Errorf("seed %d exits %v (client got %d bytes): differ:\n%s", seed, exits, n, d)
			return
		}
		time.Sleep(100 * time.Millisecond)
	}
}

// TestProbeSwapRunning floods a pane over a slow line, so its output is
// thrown away and the screen sent in its place, and checks the client
// ends on the host's screen.
func TestProbeSwapRunning(t *testing.T) {
	for seed := range uint64(4) {
		t.Run(fmt.Sprint(seed), func(t *testing.T) {
			t.Parallel()
			probeRun(t, seed, false)
		})
	}
}

// TestProbeSwapExits is the same with a program that exits as soon as
// it has written: the client must still get the screen it left, not
// stop on the output it had when it fell behind.
func TestProbeSwapExits(t *testing.T) {
	for seed := range uint64(4) {
		t.Run(fmt.Sprint(seed), func(t *testing.T) {
			t.Parallel()
			probeRun(t, seed, true)
		})
	}
}

func gridNew(cols, rows int) *grid.Grid {
	p := vt.DefaultPalette()
	return grid.New(cols, rows, p.FG, p.BG)
}
