package app

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// With ufw on, the Network page says the line that lets the others in;
// kakel changes no firewall itself.
func TestUfwOnSaysTheLine(t *testing.T) {
	conf := filepath.Join(t.TempDir(), "ufw.conf")
	was := ufwConf
	ufwConf = conf
	t.Cleanup(func() { ufwConf = was })
	if err := os.WriteFile(conf, []byte("# ufw\nENABLED=no\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := hubFirewallCheck(t.Context(), 24873, false); len(got) != 0 {
		t.Fatalf("ufw off, it says %q", got)
	}
	if err := os.WriteFile(conf, []byte("# ufw\nENABLED=yes\nLOGLEVEL=low\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	got := hubFirewallCheck(t.Context(), 24873, false)
	if len(got) != 1 || !strings.HasSuffix(got[0], "sudo ufw allow 24873/udp") {
		t.Fatalf("ufw on, it says %q", got)
	}
	// On TCP too, the line lets both in.
	got = hubFirewallCheck(t.Context(), 24873, true)
	if len(got) != 1 || !strings.HasSuffix(got[0], "sudo ufw allow 24873") {
		t.Fatalf("ufw on and the hub on TCP too, it says %q", got)
	}
}
