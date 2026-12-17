//go:build !windows

package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// runInstallSh runs install.sh on a made-up system, as its uname and
// getconf tell of it, and returns what it printed, and the addresses it
// fetched. No archive is there to fetch, so it never installs.
func runInstallSh(t *testing.T, system, machine, bits string) (said, fetched string) {
	t.Helper()
	dir := t.TempDir()
	log := filepath.Join(dir, "fetched")
	for name, script := range map[string]string{
		"uname":   `case $1 in -s) echo "` + system + `" ;; -m) echo "` + machine + `" ;; esac`,
		"getconf": "echo " + bits,
		"curl": `for a; do :; done
echo "$a" >>"` + log + `"
case $a in
https://api.github.com/*) echo '  "tag_name": "v1.2.3",' ;;
*) exit 22 ;;
esac`,
	} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("#!/bin/sh\n"+script+"\n"), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	cmd := exec.Command("sh", "install.sh")
	cmd.Env = []string{"PATH=" + dir + ":" + os.Getenv("PATH"), "HOME=" + dir, "TMPDIR=" + dir}
	out, err := cmd.CombinedOutput()
	if err == nil {
		t.Fatalf("install.sh installed something:\n%s", out)
	}
	got, err := os.ReadFile(log)
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	return string(out), string(got)
}

// install.sh fetches the archive for the processor it runs on.
func TestInstallShPicksTheArchiveForTheProcessor(t *testing.T) {
	for machine, arch := range map[string]string{"x86_64": "amd64", "amd64": "amd64", "aarch64": "arm64", "arm64": "arm64"} {
		said, fetched := runInstallSh(t, "Linux", machine, "64")
		want := "/releases/download/v1.2.3/" + releaseName(arch)
		if !strings.Contains(fetched, want) {
			t.Errorf("on %s it fetched\n%s\nand not %s; it said:\n%s", machine, fetched, want, said)
		}
	}
}

// releaseName is the name of the archive for arch, as the Makefile writes it.
func releaseName(arch string) string { return "kakel_v1.2.3_linux_" + arch + ".tar.gz" }

// install.sh fetches nothing for a system with no release, and says why.
func TestInstallShRefusesOtherSystems(t *testing.T) {
	for _, c := range []struct{ system, machine, bits, want string }{
		{"Linux", "armv7l", "32", "this is Linux on armv7l"},
		{"Linux", "riscv64", "64", "this is Linux on riscv64"},
		{"Linux", "i686", "32", "this is Linux on i686"},
		{"Darwin", "arm64", "64", "this is Darwin on arm64"},
		{"Linux", "aarch64", "32", "this one is 32-bit"},
	} {
		said, fetched := runInstallSh(t, c.system, c.machine, c.bits)
		if !strings.Contains(said, c.want) || fetched != "" {
			t.Errorf("on %s %s, %s bits, it said %q and fetched %q", c.system, c.machine, c.bits, said, fetched)
		}
	}
}
