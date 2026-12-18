package app

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/marrasen/kakel/conf"
	"github.com/marrasen/kakel/internal/sysunit"
	"github.com/marrasen/kakel/netmember"
	"github.com/marrasen/kakel/relay"
	"github.com/marrasen/kakel/serve"
)

// ServiceName is the systemd user unit kakel -serve -install writes.
const ServiceName = "kakel.service"

// serviceSetup is what installing the service reaches outside kakel: a
// test gives its own, and never touches the computer's systemd.
type serviceSetup struct {
	// exe is the program the unit runs, unitDir where user units go,
	// and root kakel's private folder.
	exe, unitDir, root string
	// allowedAt is where the keys -allow names are kept.
	allowedAt string
	// systemctl runs systemctl --user with args, and returns what it
	// said.
	systemctl func(args ...string) (string, error)
	// lingers reports whether the user's services run while the user
	// is logged out.
	lingers func() (bool, error)
}

// InstallService lets in the keys -allow names, starts the join
// -network-join names, makes the hub -hub names and prints its line,
// writes the systemd user unit that runs kakel -serve with args, the
// command line less -install, -allow and -network-join, and starts it.
// It says on out what it did, and prints one sudo line when the service
// would stop as the user logs out.
func InstallService(out io.Writer, opts Options, args []string) error {
	if runtime.GOOS != "linux" {
		return errors.New("kakel -serve -install makes a systemd service, which is for Linux. On Windows, " +
			"turn the hub on in Settings › Network of the desktop's kakel, which stays in the tray")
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
	root, err := conf.Private()
	if err != nil {
		return err
	}
	allowedAt, err := serve.AuthorizedKeysPath()
	if err != nil {
		return err
	}
	return installService(out, opts, args, serviceSetup{exe: exe, unitDir: dir, root: root, allowedAt: allowedAt,
		systemctl: runSystemctl, lingers: userLingers})
}

func installService(out io.Writer, opts Options, args []string, s serviceSetup) error {
	if err := os.MkdirAll(s.unitDir, 0o755); err != nil {
		return err
	}
	if err := allowKeyFiles(s.allowedAt, opts.serve.allow); err != nil {
		return err
	}
	if opts.networkJoin != "" {
		ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
		defer cancel()
		if err := joinAtInstall(ctx, out, s.root, opts.networkJoin); err != nil {
			return err
		}
	}
	if opts.serve.hub != 0 {
		// Its line is made here, and printed where the user is: the
		// service finds the same at its start, and prints it no more.
		if err := hubAtInstall(out, s.root, opts.serve); err != nil {
			return err
		}
	}
	path := filepath.Join(s.unitDir, ServiceName)
	// Only the user may read it: -relay's URL holds the relay's secret
	if err := os.WriteFile(path, []byte(serviceUnit(s.exe, args)), 0o600); err != nil {
		return fmt.Errorf("write %s: %w", path, err)
	}
	if err := os.Chmod(path, 0o600); err != nil {
		return err
	}
	_, _ = fmt.Fprintf(out, "Wrote %s.\n", path)
	name := strings.TrimSuffix(ServiceName, ".service")
	for _, step := range [][]string{{"daemon-reload"}, {"enable", name}, {"restart", name}} {
		if said, err := s.systemctl(step...); err != nil {
			err = fmt.Errorf("systemctl --user %s: %w", strings.Join(step, " "), withSaid(err, said))
			log.Printf("kakel -serve -install: couldn't start the service: %v", err)
			_, _ = fmt.Fprintf(out, "\nCouldn't start it: %v.\n\nStart it now, and with the computer:\n\n"+
				"  systemctl --user daemon-reload\n  systemctl --user enable --now %s\n\n", err, name)
			sayLinger(out, s)
			return fmt.Errorf("kakel -serve -install: the service is written, but didn't start: %w", err)
		}
	}
	_, _ = fmt.Fprintf(out, "Started it, and it starts with the computer.\n\n")
	sayLinger(out, s)
	_, _ = fmt.Fprintf(out, "Read what it says:\n\n  journalctl --user -u %s\n", name)
	return nil
}

// sayLinger prints the one sudo line that keeps the user's services
// running after the user logs out, when they would stop, or when that
// can't be told.
func sayLinger(out io.Writer, s serviceSetup) {
	on, err := s.lingers()
	if err == nil && on {
		return
	}
	if err != nil {
		log.Printf("kakel -serve -install: couldn't tell whether the service keeps running after you log out: %v", err)
	}
	_, _ = fmt.Fprintf(out, "It stops when you log out. To keep it running, type this once:\n\n  %s\n\n", sysunit.Linger)
}

// withSaid adds what a command said to its error.
func withSaid(err error, said string) error {
	if said = strings.TrimSpace(said); said != "" {
		return fmt.Errorf("%w: %s", err, said)
	}
	return err
}

// runSystemctl runs systemctl --user with args.
func runSystemctl(args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	b, err := exec.CommandContext(ctx, "systemctl", append([]string{"--user"}, args...)...).CombinedOutput()
	return string(b), err
}

// userLingers asks logind whether this user's services run while the
// user is logged out.
func userLingers() (bool, error) {
	u, err := user.Current()
	if err != nil {
		return false, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	var stderr bytes.Buffer
	cmd := exec.CommandContext(ctx, "loginctl", "show-user", u.Username, "--property=Linger", "--value")
	cmd.Stderr = &stderr
	b, err := cmd.Output()
	if err != nil {
		return false, withSaid(err, stderr.String())
	}
	return strings.TrimSpace(string(b)) == "yes", nil
}

// hubAtInstall keeps what kakel -serve -hub is installed with in the
// hub's folder, makes its keys and claim token, and prints its line,
// unless a network has it already.
func hubAtInstall(out io.Writer, root string, o serveOptions) error {
	dir := filepath.Join(root, "hub")
	if err := keepHubFlags(dir, o); err != nil {
		return fmt.Errorf("-hub: couldn't keep the hub's settings: %w", err)
	}
	m, _ := netmember.Find(root)
	if m != nil && !m.Joined() {
		_, _ = fmt.Fprintln(out, "kakel is still joining its network: once it is in, kakel -hub-claim prints the line that adds its hub.")
		return nil
	}
	l, _, err := hubLineAt(root)
	switch {
	case errors.Is(err, relay.ErrHubClaimed):
		_, _ = fmt.Fprintf(out, "The hub on UDP port %d belongs to a network already.\n", o.hub)
		return nil
	case err != nil:
		return fmt.Errorf("-hub: %w", err)
	}
	printHubLine(out, l, m != nil)
	_, _ = fmt.Fprintln(out)
	return nil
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
