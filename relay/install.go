//go:build !js

package relay

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/marrasen/kakel/internal/sysunit"
)

// UnitName is the systemd unit kakel -relay -install writes, unless
// -name gives another.
const UnitName = "kakel-relay"

// unitMark starts every unit kakel -relay -install writes. -install
// replaces only a unit that carries it, so it never writes over one
// made by hand.
const unitMark = "# Written by kakel -relay -install. It replaces this file when run again.\n"

// systemUnitDir is where systemd reads the machine's own units. A test
// sets another.
var systemUnitDir = "/etc/systemd/system"

// unitInstall is what -install was asked for.
type unitInstall struct {
	// name is the unit's name, without .service.
	name string
	// system writes a system unit, run as user, rather than the user's
	// own.
	system bool
	user   string
	// exe is the program the unit runs, and args the relay's command
	// line after it.
	exe  string
	args []string
}

// relayUnit is the text of the unit.
func relayUnit(u unitInstall) string {
	var b strings.Builder
	b.WriteString(unitMark)
	b.WriteString("[Unit]\nDescription=kakel relay\n")
	if u.system {
		// A user unit cannot wait for network-online.target: it is the
		// system manager's, and the user's manager never reaches it.
		b.WriteString("Wants=network-online.target\nAfter=network-online.target\n")
	}
	b.WriteString("\n[Service]\n")
	if u.system && u.user != "" {
		b.WriteString("User=" + u.user + "\n")
	}
	b.WriteString("ExecStart=" + sysunit.ExecStart(u.exe, u.args) + "\nRestart=on-failure\nRestartSec=5\n\n[Install]\n")
	if u.system {
		b.WriteString("WantedBy=multi-user.target\n")
	} else {
		b.WriteString("WantedBy=default.target\n")
	}
	return b.String()
}

// unitArgs is the relay's command line for the unit: args less what
// only -install takes, and -dir as dir, made absolute, so the unit finds
// the same files wherever it starts. args[0] is -relay, kept, or the
// program's own name, which the unit names already.
func unitArgs(args []string, dir string) []string {
	var out []string
	if len(args) > 0 && Asked(args) {
		out = append(out, args[0])
	}
	if len(args) > 0 {
		out = append(out, sysunit.Strip(args[1:], []string{"install", "system"}, []string{"name", "dir"})...)
	}
	return append(out, "-dir", dir)
}

// writeUnit writes the unit for u and says on out how to start it.
func writeUnit(out io.Writer, u unitInstall) error {
	if runtime.GOOS != "linux" {
		return errors.New("kakel -relay -install writes a systemd unit, which is for Linux")
	}
	dir := systemUnitDir
	if !u.system {
		var err error
		if dir, err = sysunit.UserDir(); err != nil {
			return err
		}
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	path := filepath.Join(dir, u.name+".service")
	old, err := os.ReadFile(path)
	switch {
	case err == nil && !bytes.HasPrefix(old, []byte(unitMark)):
		return fmt.Errorf("%s is there already, and kakel did not write it. Give -name for a unit of its own,"+
			" or add the options to its ExecStart line by hand", path)
	case err != nil && !errors.Is(err, fs.ErrNotExist):
		return err
	}
	if err := os.WriteFile(path, []byte(relayUnit(u)), 0o644); err != nil { //nolint:gosec // systemd reads it; it holds no secret
		return fmt.Errorf("write %s: %w", path, err)
	}
	if u.system {
		_, err = fmt.Fprintf(out, "Wrote %s.\n\nStart it now, and with the computer:\n\n"+
			"  sudo systemctl daemon-reload\n  sudo systemctl enable --now %s\n\n"+
			"Read its fingerprint and claim token:\n\n  sudo journalctl -u %s\n", path, u.name, u.name)
		return err
	}
	_, err = fmt.Fprintf(out, "Wrote %s.\n\nStart it now, and with the computer:\n\n"+
		"  systemctl --user daemon-reload\n  systemctl --user enable --now %s\n\n"+
		sysunit.LingerSteps+
		"Read its fingerprint and claim token:\n\n  journalctl --user -u %s\n", path, u.name, u.name)
	return err
}
