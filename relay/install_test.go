//go:build !js

package relay

import (
	"bytes"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestRelayUnitText(t *testing.T) {
	args := unitArgs([]string{"-relay", "-listen", "127.0.0.1:8087", "-network-listen=:7443", "-install",
		"-system", "-name", "two", "-dir", "rel", "-trust-proxy", "10.0.0.2"}, "/srv/relay dir")
	want := []string{"-relay", "-listen", "127.0.0.1:8087", "-network-listen=:7443", "-trust-proxy", "10.0.0.2",
		"-dir", "/srv/relay dir"}
	if strings.Join(args, "|") != strings.Join(want, "|") {
		t.Errorf("args %q, want %q", args, want)
	}
	// A program of its own, as picard's, takes no -relay.
	if a := unitArgs([]string{"/home/m/kakel-relay", "-listen", "127.0.0.1:8087"}, "/d"); strings.Join(a, " ") != "-listen 127.0.0.1:8087 -dir /d" {
		t.Errorf("a program of its own: %q", a)
	}
	user := relayUnit(unitInstall{name: "kakel-relay", exe: "/opt/kakel 1/kakel", args: args})
	for _, w := range []string{unitMark, `ExecStart="/opt/kakel 1/kakel" "-relay" "-listen" "127.0.0.1:8087" "-network-listen=:7443"`,
		`"-dir" "/srv/relay dir"`, "Restart=on-failure", "WantedBy=default.target"} {
		if !strings.Contains(user, w) {
			t.Errorf("the user unit has no %q:\n%s", w, user)
		}
	}
	if strings.Contains(user, "User=") {
		t.Errorf("a user unit names a user:\n%s", user)
	}
	sys := relayUnit(unitInstall{name: "kakel-relay", system: true, user: "marras", exe: "/k", args: args})
	if !strings.Contains(sys, "User=marras\n") || !strings.Contains(sys, "WantedBy=multi-user.target") {
		t.Errorf("the system unit:\n%s", sys)
	}
	if strings.Contains(user, "network-online") || !strings.Contains(sys, "After=network-online.target\n") {
		t.Errorf("network-online.target belongs in the system unit alone:\n%s\n%s", user, sys)
	}
	// Values given with =, and flags with two dashes, go too.
	a := unitArgs([]string{"-relay", "-dir=rel", "--name=two", "--install", "-network-listen", ":7443", "--system"}, "/d")
	if strings.Join(a, " ") != "-relay -network-listen :7443 -dir /d" {
		t.Errorf("-dir=x and --name=x: %q", a)
	}
}

func TestInstallWritesTheUnit(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("systemd units are for Linux")
	}
	cfg, sysDir, dir := t.TempDir(), t.TempDir(), t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", cfg)
	t.Setenv("SUDO_USER", "")
	oldSys, oldExe := systemUnitDir, executable
	systemUnitDir = sysDir
	executable = func() (string, error) { return "/usr/local/bin/kakel", nil }
	t.Cleanup(func() { systemUnitDir, executable = oldSys, oldExe })

	var out bytes.Buffer
	if err := Main(t.Context(), []string{"-relay", "-network-listen", ":7443", "-dir", dir, "-install"}, dir, &out); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(cfg, "systemd", "user", "kakel-relay.service")
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(b), `ExecStart="/usr/local/bin/kakel" "-relay" "-network-listen" ":7443" "-dir" "`+dir+`"`) {
		t.Errorf("the unit:\n%s", b)
	}
	if !strings.Contains(out.String(), `sudo loginctl enable-linger "$USER"`) {
		t.Errorf("it gave no linger step:\n%s", out.String())
	}
	if !strings.Contains(out.String(), "systemctl --user enable --now kakel-relay") || !strings.Contains(out.String(), "journalctl --user -u kakel-relay") {
		t.Errorf("it said:\n%s", out.String())
	}
	if _, err := os.Stat(filepath.Join(dir, NetworkKeyFile)); err == nil {
		t.Error("-install started a relay")
	}
	// Run again with more, it replaces its own unit.
	out.Reset()
	if err := Main(t.Context(), []string{"-relay", "-listen", "127.0.0.1:8087", "-network-listen", ":7443", "-dir", dir, "-install"}, dir, &out); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(path); !strings.Contains(string(b), `"-listen" "127.0.0.1:8087"`) {
		t.Errorf("the unit was not replaced:\n%s", b)
	}
	// -install keeps -wireguard-listen, with its port as given.
	out.Reset()
	if err := Main(t.Context(), []string{"-relay", "-network-listen", ":7443", "-wireguard-listen", ":5432", "-dir", dir, "-install"}, dir, &out); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(path); !strings.Contains(string(b), `"-network-listen" ":7443" "-wireguard-listen" ":5432" "-dir"`) {
		t.Errorf("the unit lost -wireguard-listen:\n%s", b)
	}
	out.Reset()
	if err := Main(t.Context(), []string{"-relay", "-network-listen", ":7443", "-wireguard-listen", ":5432", "-network-quic", "-dir", dir, "-install"}, dir, &out); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(path); !strings.Contains(string(b), `"-wireguard-listen" ":5432" "-network-quic" "-dir"`) {
		t.Errorf("the unit lost -network-quic:\n%s", b)
	}
	if _, err := os.Stat(filepath.Join(dir, WireGuardKeyFile)); err == nil {
		t.Error("-install made a WireGuard key")
	}

	// A unit made by hand, as picard's, stays as it was.
	hand := []byte("[Service]\nExecStart=/home/m/kakel-relay/kakel-relay -listen 127.0.0.1:8087 -dir /home/m/kakel-relay\n")
	if err := os.WriteFile(filepath.Join(sysDir, "kakel-relay.service"), hand, 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("SUDO_USER", "marras")
	err = Main(t.Context(), []string{"-relay", "-network-listen", ":7443", "-dir", dir, "-install", "-system"}, dir, &out)
	if err == nil || !strings.Contains(err.Error(), "-name") {
		t.Errorf("a unit made by hand was written over: %v", err)
	}
	if b, _ := os.ReadFile(filepath.Join(sysDir, "kakel-relay.service")); !bytes.Equal(b, hand) {
		t.Errorf("the unit made by hand changed:\n%s", b)
	}
	// A second unit beside it, run as the user who ran sudo.
	out.Reset()
	if err := Main(t.Context(), []string{"-relay", "-network-listen", ":7443", "-dir", dir, "-install", "-system", "-name", "kakel-network-relay.service"}, dir, &out); err != nil {
		t.Fatal(err)
	}
	b, err = os.ReadFile(filepath.Join(sysDir, "kakel-network-relay.service"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(b), "User=marras\n") || !strings.Contains(out.String(), "sudo systemctl enable --now kakel-network-relay") {
		t.Errorf("the second unit:\n%s\nsaid:\n%s", b, out.String())
	}
	// Under sudo, the folder must be named: the default would be root's.
	if err := Main(t.Context(), []string{"-relay", "-network-listen", ":7443", "-install", "-system", "-name", "x"}, dir, &out); err == nil {
		t.Error("-system under sudo took no -dir")
	}
	// As root with no sudo, too.
	t.Setenv("SUDO_USER", "")
	err = Main(t.Context(), []string{"-relay", "-network-listen", ":7443", "-install", "-system", "-name", "x"}, dir, &out)
	if err == nil || !strings.Contains(err.Error(), "-dir") {
		t.Errorf("-system with no sudo took no -dir: %v", err)
	}
	if _, err := os.Stat(filepath.Join(sysDir, "x.service")); err == nil {
		t.Error("a unit was written with no -dir")
	}
	// What is done once is not put in a unit.
	for _, once := range []string{"-new-secret", "-network-claim"} {
		if err := Main(t.Context(), []string{"-relay", once, "-dir", dir, "-install", "-name", "y"}, dir, &out); err == nil {
			t.Errorf("%s went into a unit", once)
		}
	}
}

// An option that goes only with another is refused without it, as
// kakel -serve does: -name with no -install would start a relay in the
// foreground rather than write a unit.
func TestRelayOptionsGoWithTheirMode(t *testing.T) {
	dir := t.TempDir()
	for _, c := range []struct {
		args []string
		says string
	}{
		{[]string{"-relay", "-network-listen", "127.0.0.1:0", "-name", "foo"}, "-name goes with -install"},
		{[]string{"-relay", "-network-listen", "127.0.0.1:0", "-system"}, "-system goes with -install"},
		{[]string{"-relay", "-fingerprint", "SHA256:x"}, "-fingerprint goes with -check"},
		{[]string{"-relay", "-http", ":8080"}, "-http goes with -domain"},
		{[]string{"-relay", "-listen", "127.0.0.1:0", "-wireguard-listen", "127.0.0.1:0"}, "-wireguard-listen goes with -network-listen"},
		{[]string{"-relay", "-network-listen", "127.0.0.1:0", "-network-quic"}, "-network-quic goes with -wireguard-listen"},
	} {
		var out strings.Builder
		if err := Main(t.Context(), c.args, dir, &out); err == nil || !strings.Contains(err.Error(), c.says) {
			t.Errorf("%q: %v, want %q", c.args, err, c.says)
		}
	}
}
