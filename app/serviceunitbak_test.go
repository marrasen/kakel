package app

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/marrasen/kakel/internal/sysunit"
)

// A kakel.service written by hand is kept as kakel.service.bak, said where,
// and the install goes on. An older .bak is never written over: the next one
// is numbered. One kakel wrote, by this version or an older one, makes none,
// and nor does one that isn't there (#577, 17).
func TestInstallKeepsAUnitWrittenByHand(t *testing.T) {
	root, units := netTemp(t), t.TempDir()
	var ran []string
	s := fakeService(t, root, units, &ran)
	path := filepath.Join(units, ServiceName)
	install := func() string {
		t.Helper()
		var out bytes.Buffer
		if err := installService(t.Context(), &out, Options{serve: serveOptions{on: true, install: true, port: 2222}}, []string{"-serve", "-port", "2222", "-install"}, s); err != nil {
			t.Fatalf("%v\n%s", err, out.String())
		}
		return out.String()
	}
	baks := func() []string {
		m, _ := filepath.Glob(path + ".bak*")
		return m
	}
	if said := install(); strings.Contains(said, ".bak") || len(baks()) > 0 {
		t.Fatalf("with no unit there, it printed:\n%s", said)
	}
	// Its own, and one an older kakel wrote, are written over quietly.
	older := "[Unit]\nDescription=" + serviceDescription + "\nWants=network-online.target\nAfter=network-online.target\n\n" +
		"[Service]\nExecStart=" + sysunit.ExecStart("/opt/kakel/kakel", []string{"-serve", "-port", "2222"}) + "\nRestart=on-failure\nRestartSec=5\n\n[Install]\nWantedBy=default.target\n"
	for _, own := range []string{"", older} {
		if own != "" {
			if err := os.WriteFile(path, []byte(own), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		if said := install(); strings.Contains(said, ".bak") || len(baks()) > 0 {
			t.Fatalf("over kakel's own unit, it printed:\n%s", said)
		}
	}
	hand := []string{
		"[Unit]\nDescription=Robin's shells\n\n[Service]\nExecStart=/usr/local/bin/kakel -serve\n",
		// kakel's, with a line added by hand.
		older + "[Service]\nEnvironment=LANG=sv_SE.UTF-8\n",
		"[Unit]\nDescription=A third\n",
	}
	want := []string{path + ".bak", path + ".bak.1", path + ".bak.2"}
	for i, h := range hand {
		if err := os.WriteFile(path, []byte(h), 0o600); err != nil {
			t.Fatal(err)
		}
		said := install()
		if !strings.Contains(said, "kept it as "+want[i]+".") {
			t.Fatalf("over a unit written by hand, it printed:\n%s", said)
		}
		for j := 0; j <= i; j++ {
			if b, err := os.ReadFile(want[j]); err != nil || string(b) != hand[j] {
				t.Fatalf("%s holds %q, %v", want[j], b, err)
			}
		}
		if b, _ := os.ReadFile(path); !kakelsUnit(string(b)) {
			t.Fatalf("the unit written is %q", b)
		}
	}
}
