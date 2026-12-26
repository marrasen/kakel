package app

import (
	"bufio"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"testing"

	"github.com/marrasen/kakel/internal/testport"
)

// heldPorts is how many ports the other process holds: a quarter of
// those testport gives, so a hub's port picked past testport would be
// one of them about once in four.
const heldPorts = 3000

// A hub's port in the tests is never one that testport gave a test in
// another process, which may have let it go to start its server on it
// again (#538): the test binary run again holds ports as such a test
// does, and none of the hub's ports picked meanwhile is among them.
func TestAHubsPortIsNoneATestElsewhereHolds(t *testing.T) {
	if n, _ := strconv.Atoi(os.Getenv("KAKEL_HOLD_PORTS")); n > 0 {
		var ports []string
		for range n {
			ports = append(ports, strconv.Itoa(testport.UDP(t)))
		}
		if _, err := os.Stdout.WriteString("held " + strings.Join(ports, " ") + "\n"); err != nil {
			t.Fatal(err)
		}
		// Held until the test that started this one is done with them.
		_, _ = bufio.NewReader(os.Stdin).ReadString('\n')
		return
	}
	if _, err := testport.Pick("udp"); err != nil {
		t.Skip(err)
	}
	cmd := exec.Command(os.Args[0], "-test.run=^TestAHubsPortIsNoneATestElsewhereHolds$")
	cmd.Env = append(os.Environ(), "KAKEL_HOLD_PORTS="+strconv.Itoa(heldPorts))
	in, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	cmd.Stderr = os.Stderr
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = in.Close()
		_ = cmd.Wait()
	})
	held := map[int]bool{}
	for r := bufio.NewScanner(out); len(held) == 0 && r.Scan(); {
		line, ok := strings.CutPrefix(r.Text(), "held ")
		if !ok {
			continue
		}
		for _, f := range strings.Fields(line) {
			p, err := strconv.Atoi(f)
			if err != nil {
				t.Fatalf("the other process said %q", line)
			}
			held[p] = true
		}
	}
	if len(held) != heldPorts {
		t.Fatalf("the other process holds %d ports, not %d", len(held), heldPorts)
	}
	for range 50 {
		p, err := pickHubPort()
		if err != nil {
			t.Fatal(err)
		}
		if held[p] {
			t.Fatalf("the hub was given port %d, which a test in another process holds", p)
		}
	}
}
