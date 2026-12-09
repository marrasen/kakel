package app

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

// ServiceName is the systemd user unit kakel -serve -install writes.
const ServiceName = "kakel.service"

// InstallService writes the systemd user unit that runs kakel -serve with args, the command line less -install, and
// says on out how to start it.
func InstallService(out io.Writer, args []string) error {
	if runtime.GOOS != "linux" {
		return errors.New("kakel -serve -install writes a systemd unit, which is for Linux")
	}
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	if exe, err = filepath.EvalSymlinks(exe); err != nil {
		return err
	}
	dir, err := serviceDir()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	path := filepath.Join(dir, ServiceName)
	// 0600: -relay's URL holds the relay's secret
	if err := os.WriteFile(path, []byte(serviceUnit(exe, args)), 0o600); err != nil {
		return fmt.Errorf("write %s: %w", path, err)
	}
	_, err = fmt.Fprintf(out, "Wrote %s.\n\nStart it now, and with the computer:\n\n"+
		"  systemctl --user daemon-reload\n  systemctl --user enable --now kakel\n\n"+
		"Keep it running while you are logged out:\n\n  loginctl enable-linger\n\n"+
		"Read the link to connect with:\n\n  journalctl --user -u kakel\n", path)
	return err
}

// serviceDir is the folder systemd reads the user's units from.
func serviceDir() (string, error) {
	if d := os.Getenv("XDG_CONFIG_HOME"); filepath.IsAbs(d) {
		return filepath.Join(d, "systemd", "user"), nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".config", "systemd", "user"), nil
}

// serviceUnit is the unit that runs exe with args, without -install.
func serviceUnit(exe string, args []string) string {
	words := []string{unitQuote(exe)}
	for _, a := range args {
		if name, value, _ := strings.Cut(strings.TrimLeft(a, "-"), "="); strings.HasPrefix(a, "-") && name == "install" &&
			value != "false" {
			continue
		}
		words = append(words, unitQuote(a))
	}
	return "[Unit]\nDescription=kakel, serving this computer's shells\n" +
		"Wants=network-online.target\nAfter=network-online.target\n\n" +
		"[Service]\nExecStart=" + strings.Join(words, " ") + "\nRestart=on-failure\nRestartSec=5\n\n" +
		"[Install]\nWantedBy=default.target\n"
}

// unitQuote writes s as one word of a systemd command line.
func unitQuote(s string) string {
	r := strings.NewReplacer(`\`, `\\`, `"`, `\"`, "%", "%%", "$", "$$")
	return `"` + r.Replace(s) + `"`
}
