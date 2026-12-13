package agentsock

import (
	"io"
	"net"
	"os"
	"path/filepath"
	"testing"

	"golang.org/x/crypto/ssh/agent"
)

// The agent opened for a program knows which program it is.
func TestTheSocketKnowsItsProgram(t *testing.T) {
	quick(t)
	path := filepath.Join(t.TempDir(), "a.sock")
	ln, err := Listen(path)
	if err != nil {
		t.Fatal(err)
	}
	got := make(chan Peer, 1)
	s := ServeFor(ln, func(p Peer) (io.ReadWriteCloser, error) {
		got <- p
		a, b := net.Pipe()
		go func() { _ = agent.ServeAgent(agent.NewKeyring(), b) }()
		return a, nil
	}, nil)
	defer func() { _ = s.Close() }()
	c, err := net.Dial("unix", path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = c.Close() }()
	if _, err := agent.NewClient(c).List(); err != nil {
		t.Fatal(err)
	}
	p := <-got
	if p.PID != os.Getpid() || len(p.Command) == 0 {
		t.Fatalf("the program is %+v, want this test, process %d", p, os.Getpid())
	}
}
