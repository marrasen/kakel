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
// program left once, though both its reader and its stream ask for it
// at the same moment.
func TestTheScreenAProgramLeftIsGivenOnce(t *testing.T) {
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
	// Fallen behind, so its reader catches up too.
	w.behind.Store(true)
	var mu sync.Mutex
	var got strings.Builder
	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		last := w.CatchUp()
		mu.Lock()
		got.Write(last)
		mu.Unlock()
	}()
	go func() {
		defer wg.Done()
		b, _ := io.ReadAll(sess)
		mu.Lock()
		got.Write(b)
		mu.Unlock()
	}()
	wg.Wait()
	if n := strings.Count(got.String(), "LAST"); n != 1 {
		t.Fatalf("the screen left was given %d times: %q", n, got.String())
	}
}
