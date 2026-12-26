package app

import (
	"bytes"
	"os"
	"path/filepath"
	"runtime"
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

// A kakel.service that kakel wrote, and its user changed after by hand, as
// with systemctl --user edit --full kakel (#577, 17): a changed Restart,
// RestartSec, KillMode or WantedBy makes it one to keep as kakel.service.bak.
// (Flags on ExecStart are kept, by keptFlags.) Each template kakel ever wrote,
// for the unit's own command line, is kakel's, and the one it writes now is
// the first of them.
func TestInstallKeepsAUnitWhoseValuesWereChangedByHand(t *testing.T) {
	root, units := netTemp(t), t.TempDir()
	var ran []string
	s := fakeService(t, root, units, &ran)
	path := filepath.Join(units, ServiceName)
	edited := "[Unit]\nDescription=" + serviceDescription + "\n\n" +
		"[Service]\nExecStart=" + sysunit.ExecStart(s.exe, []string{"-serve", "-port", "2222"}) + "\nRestart=always\nRestartSec=60\n" +
		"KillMode=control-group\n\n[Install]\nWantedBy=multi-user.target\n"
	if err := os.WriteFile(path, []byte(edited), 0o600); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if err := installService(t.Context(), &out, Options{serve: serveOptions{on: true, install: true, port: 2222}}, []string{"-serve", "-port", "2222", "-install"}, s); err != nil {
		t.Fatalf("%v\n%s", err, out.String())
	}
	b, _ := os.ReadFile(path)
	kept, _ := os.ReadFile(path + ".bak")
	if string(kept) != edited {
		t.Fatalf("the unit its user changed by hand was written over without a word: it printed\n%s\nand the unit is now\n%s", out.String(), b)
	}
}

// A kakel.service that is a link to a unit kept elsewhere, as in a dotfiles
// folder, written by hand (#577, 17): the link is kept as the .bak, and the
// file it leads to is left as it was. And in a folder that can't be written,
// nothing changes and it says so.
func TestInstallKeepsALinkedUnitAndStopsInAFolderItCantWrite(t *testing.T) {
	root, units := netTemp(t), t.TempDir()
	var ran []string
	s := fakeService(t, root, units, &ran)
	path := filepath.Join(units, ServiceName)
	dots := filepath.Join(t.TempDir(), "kakel.service")
	hand := "[Unit]\nDescription=Robin's own\n\n[Service]\nExecStart=/usr/local/bin/kakel -serve\n"
	if err := os.WriteFile(dots, []byte(hand), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(dots, path); err != nil {
		t.Fatal(err)
	}
	install := func() (string, error) {
		var out bytes.Buffer
		err := installService(t.Context(), &out, Options{serve: serveOptions{on: true, install: true, port: 2222}}, []string{"-serve", "-port", "2222", "-install"}, s)
		return out.String(), err
	}
	if said, err := install(); err != nil {
		t.Fatalf("%v\n%s", err, said)
	}
	if b, _ := os.ReadFile(dots); string(b) != hand {
		t.Fatalf("the file the link led to holds %q", b)
	}
	if to, err := os.Readlink(path + ".bak"); err != nil || to != dots {
		t.Fatalf("the .bak: %q %v", to, err)
	}

	if runtime.GOOS == "windows" {
		return // There, a folder's mode doesn't stop a write, nor is there systemd.
	}
	if err := os.WriteFile(path, []byte(hand), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(units, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(units, 0o700) })
	said, err := install()
	if err == nil || !bytes.Contains([]byte(err.Error()), []byte("nothing changed")) {
		t.Fatalf("in a folder it can't write: %v\n%s", err, said)
	}
	if b, _ := os.ReadFile(path); string(b) != hand {
		t.Fatalf("the unit holds %q", b)
	}
}

// The unit kakel writes now is the first of its templates, and every template
// is taken for kakel's own, also with a path that is quoted.
func TestEveryUnitKakelWroteIsItsOwn(t *testing.T) {
	exe, args := "/home/robin/my apps/kakel", []string{"-serve", "-port", "2222"}
	exec := sysunit.ExecStart(exe, args)
	if serviceUnit(exe, args) != unitTemplates(exec)[0] {
		t.Fatalf("serviceUnit writes\n%s\nand the first template is\n%s", serviceUnit(exe, args), unitTemplates(exec)[0])
	}
	for i, u := range unitTemplates(exec) {
		if !kakelsUnit(u) {
			t.Errorf("template %d isn't taken for kakel's:\n%s", i, u)
		}
		if kakelsUnit(strings.Replace(u, "RestartSec=5", "RestartSec=50", 1)) {
			t.Errorf("template %d with RestartSec changed is taken for kakel's", i)
		}
	}
}
