package screen

import (
	"io"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/marrasen/kakel/ui"
	uiterm "github.com/marrasen/kakel/ui/term"
)

// endingProg prints what it is handed and ends when closed.
type endingProg struct {
	out  chan []byte
	gone chan struct{}
	once sync.Once
}

func (p *endingProg) Read(b []byte) (int, error) {
	select {
	case s := <-p.out:
		return copy(b, s), nil
	case <-p.gone:
		return 0, io.EOF
	}
}
func (p *endingProg) Write(b []byte) (int, error) { return len(b), nil }
func (p *endingProg) Resize(int, int) error       { return nil }
func (p *endingProg) Wait() error                 { <-p.gone; return nil }
func (p *endingProg) Close() error                { p.once.Do(func() { close(p.gone) }); return nil }

// A watcher far behind when its program ends is given the screen the
// program left by its reader, and again by CatchUp: its stream may have
// thrown the reader's copy away with the rest of what it could not send,
// and the screen is all that is left to send.
func TestTheScreenAProgramLeftIsGivenEachTimeAskedFor(t *testing.T) {
	prog := &endingProg{out: make(chan []byte), gone: make(chan struct{})}
	term, err := uiterm.New(uiterm.Config{Session: prog, Size: ui.Size{Cols: 20, Rows: 4}})
	if err != nil {
		t.Fatal(err)
	}
	term.Layout(ui.Size{Cols: 20, Rows: 4})
	defer term.Close()
	sess, err := Watch(term, func(int, int) {}, func() {})
	if err != nil {
		t.Fatal(err)
	}
	w := sess.(*watched)
	prog.out <- []byte("LAST")
	_ = prog.Close()
	for deadline := time.Now().Add(5 * time.Second); !term.Exited(); {
		if time.Now().After(deadline) {
			t.Fatal("the program never ended")
		}
		time.Sleep(5 * time.Millisecond)
	}
	// Fallen behind, so its reader catches up first.
	w.behind.Store(true)
	read, _ := io.ReadAll(sess)
	if !strings.Contains(string(read), "LAST") {
		t.Fatalf("the reader was not given the screen left: %q", read)
	}
	if last := w.CatchUp(); !strings.Contains(string(last), "LAST") {
		t.Fatalf("CatchUp after the reader gave %q", last)
	}
}
