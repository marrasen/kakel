package app

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"time"

	"github.com/marrasen/kakel/conf"
	"github.com/marrasen/kakel/internal/sysunit"
	"github.com/marrasen/kakel/serve"
)

// ServiceName is the systemd user unit kakel -serve -install writes.
const ServiceName = "kakel.service"

// InstallService lets in the keys -allow names, starts the join -network-join names, writes the systemd user unit
// that runs kakel -serve with args, the command line less -install, -allow and -network-join, and says on out how to
// start it.
func InstallService(out io.Writer, opts Options, args []string) error {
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
	dir, err := sysunit.UserDir()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	allowedAt, err := serve.AuthorizedKeysPath()
	if err != nil {
		return err
	}
	if err := allowKeyFiles(allowedAt, opts.serve.allow); err != nil {
		return err
	}
	if opts.networkJoin != "" {
		root, err := conf.Private()
		if err != nil {
			return err
		}
		ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
		defer cancel()
		if err := joinAtInstall(ctx, out, root, opts.networkJoin); err != nil {
			return err
		}
	}
	path := filepath.Join(dir, ServiceName)
	// Only the user may read it: -relay's URL holds the relay's secret
	if err := os.WriteFile(path, []byte(serviceUnit(exe, args)), 0o600); err != nil {
		return fmt.Errorf("write %s: %w", path, err)
	}
	if err := os.Chmod(path, 0o600); err != nil {
		return err
	}
	_, err = fmt.Fprintf(out, "Wrote %s.\n\nStart it now, and with the computer:\n\n"+
		"  systemctl --user daemon-reload\n  systemctl --user enable --now kakel\n\n"+
		sysunit.LingerSteps+
		"Read the link to connect with:\n\n  journalctl --user -u kakel\n", path)
	return err
}

// serviceUnit is the unit that runs exe with args, less -install, -allow and -network-join.
func serviceUnit(exe string, args []string) string {
	return "[Unit]\nDescription=kakel, serving this computer's shells\n\n" +
		"[Service]\nExecStart=" + sysunit.ExecStart(exe, unitArgs(args)) + "\nRestart=on-failure\nRestartSec=5\n" +
		// A restart stops kakel alone: the holder and its shells go on
		"KillMode=process\n\n" +
		"[Install]\nWantedBy=default.target\n"
}

// unitArgs is args less -install, which the unit does not do again, -allow, whose keys are let in once rather than
// again at every start, and -network-join, whose invite is spent once the join starts at install.
func unitArgs(args []string) []string {
	return sysunit.Strip(args, []string{"install"}, []string{"allow", "network-join"})
}
