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
	words := []string{unitQuote(u.exe)}
	for _, a := range u.args {
		words = append(words, unitQuote(a))
	}
	var b strings.Builder
	b.WriteString(unitMark)
	b.WriteString("[Unit]\nDescription=kakel relay\nWants=network-online.target\nAfter=network-online.target\n\n")
	b.WriteString("[Service]\n")
	if u.system && u.user != "" {
		b.WriteString("User=" + u.user + "\n")
	}
	b.WriteString("ExecStart=" + strings.Join(words, " ") + "\nRestart=on-failure\nRestartSec=5\n\n[Install]\n")
	if u.system {
		b.WriteString("WantedBy=multi-user.target\n")
	} else {
		b.WriteString("WantedBy=default.target\n")
	}
	return b.String()
}

// unitQuote writes s as one word of a systemd command line.
func unitQuote(s string) string {
	r := strings.NewReplacer(`\`, `\\`, `"`, `\"`, "%", "%%", "$", "$$")
	return `"` + r.Replace(s) + `"`
}

// unitArgs is the relay's command line for the unit: args less what
// only -install takes, and -dir as dir, made absolute, so the unit finds
// the same files wherever it starts. args[0] is -relay, kept, or the
// program's own name, which the unit names already.
func unitArgs(args []string, dir string) []string {
	var out []string
	if Asked(args) {
		out = append(out, args[0])
	}
	for i := 1; i < len(args); i++ {
		a := args[i]
		name, _, eq := strings.Cut(strings.TrimLeft(a, "-"), "=")
		flag := strings.HasPrefix(a, "-")
		switch {
		case flag && (name == "install" || name == "system"):
		case flag && (name == "name" || name == "dir"):
			if !eq {
				i++
			}
		default:
			out = append(out, a)
		}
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
		if dir, err = userUnitDir(); err != nil {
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
		"Keep it running while you are logged out:\n\n  loginctl enable-linger\n\n"+
		"Read its fingerprint and claim token:\n\n  journalctl --user -u %s\n", path, u.name, u.name)
	return err
}

// userUnitDir is the folder systemd reads the user's units from.
func userUnitDir() (string, error) {
	if d := os.Getenv("XDG_CONFIG_HOME"); filepath.IsAbs(d) {
		return filepath.Join(d, "systemd", "user"), nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".config", "systemd", "user"), nil
}
